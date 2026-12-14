package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	autoReplaceMaxAttempts = 2
	autoReplaceCooldown    = 15 * time.Minute
)

type autoReplaceRecord struct {
	Attempts  int
	LastTried time.Time
}

type releaseHint struct {
	Title   string
	Year    int
	Quality string
	Codec   string
}

func extractReleaseHint(name string) (releaseHint, bool) {
	cleaned := strings.TrimSpace(name)
	if cleaned == "" {
		return releaseHint{}, false
	}
	// Strip common indexer prefixes like "www.UIndex.org - " or "www.Torrenting.com - "
	if idx := strings.Index(cleaned, " - "); idx > 0 && strings.Contains(strings.ToLower(cleaned[:idx]), "www.") {
		cleaned = strings.TrimSpace(cleaned[idx+3:])
	}
	loc := batchYearPattern.FindStringIndex(cleaned)
	if loc == nil {
		return releaseHint{}, false
	}
	year, err := strconv.Atoi(cleaned[loc[0]:loc[1]])
	if err != nil {
		return releaseHint{}, false
	}
	title := strings.Join(normBatchTokens(cleaned[:loc[0]]), " ")
	if title == "" {
		return releaseHint{}, false
	}
	nl := strings.ToLower(cleaned)
	qual := "1080p"
	if strings.Contains(nl, "2160p") || strings.Contains(nl, "4k") {
		qual = "2160p"
	} else if strings.Contains(nl, "720p") {
		qual = "720p"
	}
	codec := "x265"
	if strings.Contains(nl, "x264") || strings.Contains(nl, "h264") || strings.Contains(nl, "h.264") {
		codec = "x264"
	}
	return releaseHint{
		Title:   title,
		Year:    year,
		Quality: qual,
		Codec:   codec,
	}, true
}

func (s *Server) replaceTorrentSource(ctx context.Context, hash string) (*batchMatchedCandidate, error) {
	summaries := s.engine.GetTorrentSummaries()
	cur, ok := summaries[hash]
	if !ok || cur == nil {
		return nil, errors.New("torrent not found")
	}
	hint, ok := extractReleaseHint(cur.Name)
	if !ok {
		return nil, errors.New("cannot infer movie title and year from torrent name")
	}
	rules := batchSearchRules{
		Quality:            hint.Quality,
		Codec:              hint.Codec,
		MaxSizeGiB:         3.0,
		MinSizeMiB:         400,
		PreferYTS:          true,
		ExcludeForeignDubs: true,
	}
	if hint.Quality == "2160p" {
		rules.MaxSizeGiB = 12.0
	}
	exclude := map[string]bool{strings.ToLower(hash): true}
	for h := range summaries {
		exclude[strings.ToLower(h)] = true
	}
	best := s.searchBestForFilm(ctx, hint.Title, hint.Year, rules, exclude)
	if best == nil {
		return nil, errors.New("no healthier alternate source found matching title, year, quality and codec")
	}
	if _, err := s.addSmartURL(ctx, best.Magnet, false); err != nil {
		return nil, err
	}
	_ = s.engine.DeleteTorrent(hash)
	s.recordTransferHistory(transferHistoryEntry{
		InfoHash: hash,
		Name:     cur.Name,
		Protocol: cur.Protocol,
		Size:     cur.Size,
		Outcome:  "replaced",
		Detail:   "Swapped to " + best.Name,
	})
	return best, nil
}

func (s *Server) autoReplaceSweep(ctx context.Context, now time.Time) int {
	if s.engine == nil || !s.engine.Ready() {
		return 0
	}
	cfg := s.engine.Config()
	if !cfg.AutoReplaceStalled {
		return 0
	}
	summaries := s.engine.GetTorrentSummaries()
	swapped := 0
	for hash, t := range summaries {
		if t == nil || t.Review || t.SelectedReady {
			continue
		}
		isDeadMeta := strings.Contains(strings.ToLower(t.Error), "metadata timeout")
		isChronicStall := t.StallCount >= 3 && t.Started && !t.SelectedReady && t.Percent < 50
		if !isDeadMeta && !isChronicStall {
			continue
		}
		hint, ok := extractReleaseHint(t.Name)
		if !ok {
			continue
		}
		key := hint.Title + ":" + strconv.Itoa(hint.Year)
		s.autoReplaceMu.Lock()
		if s.autoReplaceState == nil {
			s.autoReplaceState = make(map[string]autoReplaceRecord)
		}
		rec := s.autoReplaceState[key]
		if rec.Attempts >= autoReplaceMaxAttempts || (!rec.LastTried.IsZero() && now.Sub(rec.LastTried) < autoReplaceCooldown) {
			s.autoReplaceMu.Unlock()
			continue
		}
		rec.Attempts++
		rec.LastTried = now
		s.autoReplaceState[key] = rec
		s.autoReplaceMu.Unlock()

		swapCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		best, err := s.replaceTorrentSource(swapCtx, hash)
		cancel()
		if err != nil {
			log.Printf("[auto-replace] no replacement found for %q (attempt %d/%d): %v", t.Name, rec.Attempts, autoReplaceMaxAttempts, err)
			continue
		}
		swapped++
		log.Printf("[auto-replace] swapped %q -> %q (seeders=%d)", t.Name, best.Name, best.Seeders)
	}
	return swapped
}

func (s *Server) runAutoReplaceStalledWorker(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.autoReplaceSweep(ctx, now)
		}
	}
}

func (s *Server) serveTorrentReplaceSource(w http.ResponseWriter, r *http.Request, hash string) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.enforceAdminProfile(w, r) {
		return
	}
	best, err := s.replaceTorrentSource(r.Context(), strings.TrimSpace(hash))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.recordAudit(r, "replace_torrent_source", map[string]any{"oldHash": hash, "newHash": best.InfoHash, "name": best.Name})
	writeJSON(w, map[string]any{
		"replaced":    hash,
		"replacement": best,
	})
}
