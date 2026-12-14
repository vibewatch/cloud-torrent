package server

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	junkClipNameRe = regexp.MustCompile(`(?i)(^|[._\-\s/\\])(sample|trailer|featurette|extras?|etrg|rarbg\.com|yts\.mx)([._\-\s/\\]|$)`)
	junkFileExts   = map[string]bool{
		".txt": true, ".nfo": true, ".url": true, ".jpg": true, ".jpeg": true,
		".png": true, ".gif": true, ".sfv": true, ".md5": true, ".exe": true,
		".html": true, ".htm": true,
	}
)

type junkCandidate struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"` // "empty_dir" | "sample_clip" | "release_junk"
	Size   int64  `json:"size"`
	Reason string `json:"reason"`
}

func (s *Server) protectedDownloadTopRoots() map[string]bool {
	protected := map[string]bool{".cloud-torrent": true}
	if s.engine == nil {
		return protected
	}
	for hash, t := range s.engine.GetTorrentSummaries() {
		if t == nil {
			continue
		}
		if rp := strings.Trim(t.RootPath, "/"); rp != "" {
			protected[strings.Split(rp, "/")[0]] = true
		}
		if files, err := s.engine.GetTorrentFiles(hash); err == nil {
			for _, f := range files {
				if p := strings.Trim(f.Path, "/"); p != "" {
					protected[strings.Split(p, "/")[0]] = true
				}
			}
		}
	}
	return protected
}

func isMainMediaFile(rel string, size int64) bool {
	ext := strings.ToLower(filepath.Ext(rel))
	if mediaTypes[ext] == "" {
		return false
	}
	if junkClipNameRe.MatchString(rel) && size < 150<<20 {
		return false
	}
	return true
}

func (s *Server) scanDownloadJunk() ([]junkCandidate, int64) {
	if s.engine == nil {
		return nil, 0
	}
	dlRoot := s.engine.Config().DownloadDirectory
	if dlRoot == "" {
		return nil, 0
	}
	protected := s.protectedDownloadTopRoots()
	entries, err := os.ReadDir(dlRoot)
	if err != nil {
		return nil, 0
	}
	candidates := make([]junkCandidate, 0)
	var totalBytes int64

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || protected[name] {
			continue
		}
		full := filepath.Join(dlRoot, name)
		if !entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			if junkFileExts[ext] {
				candidates = append(candidates, junkCandidate{
					Path: name, Kind: "release_junk", Size: info.Size(), Reason: "Release metadata/text file",
				})
				totalBytes += info.Size()
			} else if mediaTypes[ext] != "" && !isMainMediaFile(name, info.Size()) {
				candidates = append(candidates, junkCandidate{
					Path: name, Kind: "sample_clip", Size: info.Size(), Reason: "Leftover sample/trailer clip",
				})
				totalBytes += info.Size()
			}
			continue
		}

		// Directory: protect the entire subtree if ANY unimported main video/audio file remains inside!
		hasMainMedia := false
		var subtreeSize int64
		fileCount := 0
		hasSample := false
		_ = filepath.WalkDir(full, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			fileCount++
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(dlRoot, p)
			subtreeSize += info.Size()
			if isMainMediaFile(filepath.ToSlash(rel), info.Size()) {
				hasMainMedia = true
				return fs.SkipAll
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if mediaTypes[ext] != "" {
				hasSample = true
			}
			return nil
		})
		if hasMainMedia {
			continue
		}
		kind := "empty_dir"
		reason := "Empty folder left after import"
		if fileCount > 0 {
			if hasSample {
				kind = "sample_clip"
				reason = "Folder contains only sample/trailer/release junk"
			} else {
				kind = "release_junk"
				reason = "Folder contains only NFO/text/image leftovers"
			}
		}
		candidates = append(candidates, junkCandidate{
			Path:   name,
			Kind:   kind,
			Size:   subtreeSize,
			Reason: reason,
		})
		totalBytes += subtreeSize
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Size != candidates[j].Size {
			return candidates[i].Size > candidates[j].Size
		}
		return candidates[i].Path < candidates[j].Path
	})
	return candidates, totalBytes
}

func (s *Server) serveStorageJunkAPI(w http.ResponseWriter, r *http.Request, action string) {
	switch action {
	case "junk-preview":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		items, total := s.scanDownloadJunk()
		writeJSON(w, map[string]any{
			"items":      items,
			"count":      len(items),
			"totalBytes": total,
		})
	case "junk-clean":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		var req struct {
			Confirm bool     `json:"confirm"`
			Paths   []string `json:"paths"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "Invalid junk cleanup payload", http.StatusBadRequest)
			return
		}
		if !req.Confirm {
			http.Error(w, "Explicit confirmation (confirm: true) is required", http.StatusBadRequest)
			return
		}
		// Re-scan live safe candidates right before deleting (TOCTOU safe!).
		live, _ := s.scanDownloadJunk()
		allowed := make(map[string]junkCandidate, len(live))
		for _, c := range live {
			allowed[c.Path] = c
		}
		dlRoot := s.engine.Config().DownloadDirectory
		deleted := make([]string, 0, len(req.Paths))
		failed := make(map[string]string)
		var freedBytes int64
		for _, raw := range req.Paths {
			p := strings.TrimSpace(raw)
			cand, ok := allowed[p]
			if !ok || strings.ContainsAny(p, `/\`) || p == "." || p == ".." {
				failed[p] = "Path is protected or no longer eligible for junk cleanup"
				continue
			}
			full := filepath.Join(dlRoot, p)
			if err := os.RemoveAll(full); err != nil {
				failed[p] = err.Error()
				continue
			}
			deleted = append(deleted, p)
			freedBytes += cand.Size
		}
		if len(deleted) > 0 {
			s.recordAudit(r, "junk_sweep", map[string]any{"count": len(deleted), "freedBytes": freedBytes})
		}
		writeJSON(w, map[string]any{
			"deleted":    deleted,
			"freedBytes": freedBytes,
			"failed":     failed,
		})
	default:
		http.NotFound(w, r)
	}
}
