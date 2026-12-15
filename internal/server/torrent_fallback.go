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
	Title     string
	Year      int
	MediaType string // "movie" | "series"
	Season    int
	Episode   int
	Quality   string
	Codec     string
}

type sourceSwapRecord struct {
	OldHash     string `json:"oldHash"`
	NewHash     string `json:"newHash"`
	OldName     string `json:"oldName"`
	NewName     string `json:"newName"`
	OldPaused   bool   `json:"oldPaused"`
	OldReason   string `json:"oldReason,omitempty"`
	SwapReason  string `json:"swapReason,omitempty"`
	SwappedAt   int64  `json:"swappedAt"`
}

func extractReleaseHint(name string) (releaseHint, bool) {
	cleaned := strings.TrimSpace(name)
	if cleaned == "" || batchBadTokensRe.MatchString(cleaned) {
		return releaseHint{}, false
	}
	// Strip common indexer prefixes like "www.UIndex.org - " or "www.Torrenting.com - "
	if idx := strings.Index(cleaned, " - "); idx > 0 && strings.Contains(strings.ToLower(cleaned[:idx]), "www.") {
		cleaned = strings.TrimSpace(cleaned[idx+3:])
	}
	mediaType := "movie"
	season, episode := 0, 0
	var titlePart string
	year := 0
	if epLoc := batchEpisodeCodeRe.FindStringSubmatchIndex(cleaned); epLoc != nil {
		mediaType = "series"
		season, _ = strconv.Atoi(cleaned[epLoc[2]:epLoc[3]])
		episode, _ = strconv.Atoi(cleaned[epLoc[4]:epLoc[5]])
		titlePart = cleaned[:epLoc[0]]
		if yLoc := batchYearPattern.FindStringIndex(titlePart); yLoc != nil {
			year, _ = strconv.Atoi(titlePart[yLoc[0]:yLoc[1]])
			titlePart = titlePart[:yLoc[0]]
		}
	} else {
		loc := batchYearPattern.FindStringIndex(cleaned)
		if loc == nil {
			return releaseHint{}, false
		}
		var err error
		year, err = strconv.Atoi(cleaned[loc[0]:loc[1]])
		if err != nil {
			return releaseHint{}, false
		}
		titlePart = cleaned[:loc[0]]
	}
	title := strings.Join(normBatchTokens(titlePart), " ")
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
		Title:     title,
		Year:      year,
		MediaType: mediaType,
		Season:    season,
		Episode:   episode,
		Quality:   qual,
		Codec:     codec,
	}, true
}

func candidateMatchesHint(hint releaseHint, candidateName string) bool {
	if batchBadTokensRe.MatchString(candidateName) {
		return false
	}
	if hint.MediaType == "series" {
		m := batchEpisodeCodeRe.FindStringSubmatch(candidateName)
		if m == nil {
			return false
		}
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		if s != hint.Season || e != hint.Episode {
			return false
		}
		epLoc := batchEpisodeCodeRe.FindStringIndex(candidateName)
		candToks := normBatchTokens(candidateName[:epLoc[0]])
		wantToks := normBatchTokens(hint.Title)
		if len(candToks) < len(wantToks) {
			return false
		}
		for i, wt := range wantToks {
			if candToks[i] != wt {
				return false
			}
		}
		return true
	}
	if batchTVEpRe.MatchString(candidateName) {
		return false
	}
	return strictTitleYearMatch(hint.Title, hint.Year, candidateName)
}

func (s *Server) replaceTorrentSource(ctx context.Context, hash string) (*batchMatchedCandidate, error) {
	return s.replaceTorrentSourceWithMode(ctx, hash, false, "manual_swap")
}

func (s *Server) replaceTorrentSourceWithMode(ctx context.Context, hash string, automatic bool, reason string) (*batchMatchedCandidate, error) {
	summaries := s.engine.GetTorrentSummaries()
	cur, ok := summaries[hash]
	if !ok || cur == nil {
		return nil, errors.New("torrent not found")
	}
	// Never automatically replace manually paused or disk-protected transfers.
	if automatic && (!cur.Started || cur.PausedReason == "manual" || cur.PausedReason == "disk" || cur.PausedReason == "replaced") {
		return nil, errors.New("paused transfer is protected from automatic replacement")
	}
	hint, ok := extractReleaseHint(cur.Name)
	if !ok {
		return nil, errors.New("cannot infer verified video title and year from torrent name")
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
	if best == nil || !candidateMatchesHint(hint, best.Name) {
		return nil, errors.New("no verified video alternate source found matching title, year, media type, quality and codec")
	}
	oldPaused := !cur.Started
	oldReason := cur.PausedReason
	if _, err := s.addSmartURL(ctx, best.Magnet, false); err != nil {
		// Original torrent, partial files, and pause state remain completely untouched.
		return nil, err
	}
	newHash := best.InfoHash
	// Preserve original task and partial files by pausing it with reason "replaced" instead of deleting/purging.
	if err := s.engine.StopTorrentWithReason(hash, "replaced"); err != nil {
		log.Printf("[replace-source] warning pausing original %s: %v", hash, err)
	}
	rec := sourceSwapRecord{
		OldHash:    hash,
		NewHash:    newHash,
		OldName:    cur.Name,
		NewName:    best.Name,
		OldPaused:  oldPaused,
		OldReason:  oldReason,
		SwapReason: reason,
		SwappedAt:  time.Now().Unix(),
	}
	s.swapRecordsMu.Lock()
	if s.swapRecords == nil {
		s.swapRecords = make(map[string]sourceSwapRecord)
	}
	if newHash != "" {
		s.swapRecords[strings.ToLower(newHash)] = rec
	}
	s.swapRecords[strings.ToLower(hash)] = rec
	s.swapRecordsMu.Unlock()

	s.recordTransferHistory(transferHistoryEntry{
		InfoHash: hash,
		Name:     cur.Name,
		Protocol: cur.Protocol,
		Size:     cur.Size,
		Outcome:  "replaced",
		Detail:   "Reversible swap (" + reason + ") -> " + best.Name + " [original preserved]",
	})
	return best, nil
}

func (s *Server) rollbackTorrentSource(hash string) (*sourceSwapRecord, error) {
	key := strings.ToLower(strings.TrimSpace(hash))
	s.swapRecordsMu.Lock()
	rec, ok := s.swapRecords[key]
	s.swapRecordsMu.Unlock()
	if !ok {
		return nil, errors.New("no reversible source swap found for this torrent")
	}
	summaries := s.engine.GetTorrentSummaries()
	if _, exists := summaries[rec.OldHash]; !exists {
		return nil, errors.New("original torrent is no longer present")
	}
	// Remove replacement task entry (never purging original partial files).
	if rec.NewHash != "" {
		if _, exists := summaries[rec.NewHash]; exists {
			_ = s.engine.DeleteTorrent(rec.NewHash)
		}
	}
	// Restore original task state (resume if it was running, or restore manual pause).
	if rec.OldPaused {
		reason := rec.OldReason
		if reason == "" {
			reason = "manual"
		}
		if err := s.engine.StopTorrentWithReason(rec.OldHash, reason); err != nil {
			return nil, err
		}
	} else {
		if err := s.engine.StartTorrent(rec.OldHash); err != nil {
			return nil, err
		}
	}
	s.swapRecordsMu.Lock()
	delete(s.swapRecords, strings.ToLower(rec.NewHash))
	delete(s.swapRecords, strings.ToLower(rec.OldHash))
	s.swapRecordsMu.Unlock()

	s.recordTransferHistory(transferHistoryEntry{
		InfoHash: rec.OldHash,
		Name:     rec.OldName,
		Outcome:  "rolled_back",
		Detail:   "Restored original source; removed replacement " + rec.NewName,
	})
	return &rec, nil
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
		if t == nil || t.Review || t.SelectedReady || !t.Started {
			continue
		}
		if t.PausedReason == "manual" || t.PausedReason == "disk" || t.PausedReason == "replaced" {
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

		swapReason := "chronic_stall"
		if isDeadMeta {
			swapReason = "metadata_timeout"
		}
		swapCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		best, err := s.replaceTorrentSourceWithMode(swapCtx, hash, true, swapReason)
		cancel()
		if err != nil {
			log.Printf("[auto-replace] no replacement found for %q (attempt %d/%d): %v", t.Name, rec.Attempts, autoReplaceMaxAttempts, err)
			continue
		}
		swapped++
		log.Printf("[auto-replace] swapped %q -> %q (seeders=%d, reversible)", t.Name, best.Name, best.Seeders)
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
	trimmed := strings.TrimSpace(hash)
	best, err := s.replaceTorrentSourceWithMode(r.Context(), trimmed, false, "manual_swap")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.recordAudit(r, "replace_torrent_source", map[string]any{"oldHash": trimmed, "newHash": best.InfoHash, "name": best.Name, "reversible": true})
	writeJSON(w, map[string]any{
		"replaced":          trimmed,
		"replacement":       best,
		"reversible":        true,
		"originalPreserved": true,
	})
}

func (s *Server) serveTorrentRollbackSource(w http.ResponseWriter, r *http.Request, hash string) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.enforceAdminProfile(w, r) {
		return
	}
	trimmed := strings.TrimSpace(hash)
	rec, err := s.rollbackTorrentSource(trimmed)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.recordAudit(r, "rollback_torrent_source", map[string]any{"oldHash": rec.OldHash, "newHash": rec.NewHash})
	writeJSON(w, map[string]any{
		"restored": rec.OldHash,
		"removed":  rec.NewHash,
		"record":   rec,
	})
}

func (s *Server) serveTorrentPrioritize(w http.ResponseWriter, r *http.Request, hash string) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.enforceAdminProfile(w, r) {
		return
	}
	trimmed := strings.TrimSpace(hash)
	if trimmed == "" {
		http.Error(w, "Missing torrent infohash", http.StatusBadRequest)
		return
	}
	if err := s.engine.PrioritizeTorrent(trimmed); err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "missing torrent"):
			http.Error(w, msg, http.StatusNotFound)
		case strings.Contains(msg, "already complete"), strings.Contains(msg, "choose files"):
			http.Error(w, msg, http.StatusConflict)
		default:
			http.Error(w, msg, http.StatusBadRequest)
		}
		return
	}
	s.recordAudit(r, "prioritize_torrent", map[string]any{"infoHash": trimmed})
	writeJSON(w, map[string]any{
		"ok":         true,
		"infoHash":   trimmed,
		"queueOrder": 1,
	})
}

