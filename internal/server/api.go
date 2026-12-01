package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/jpillora/cloud-torrent/internal/engine"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
)

const maxRequestBytes = 8 << 20

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, "/api/")
	switch {
	case action == "state":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		s.statsMu.RLock()
		system := s.system
		s.statsMu.RUnlock()
		config := s.engine.Config()
		filesMode := r.URL.Query().Get("files")
		if filesMode != "" && filesMode != "0" && filesMode != "1" {
			http.Error(w, "files must be 0 or 1", http.StatusBadRequest)
			return
		}
		torrentFilesMode := r.URL.Query().Get("torrentFiles")
		if torrentFilesMode != "" && torrentFilesMode != "0" && torrentFilesMode != "1" {
			http.Error(w, "torrentFiles must be 0 or 1", http.StatusBadRequest)
			return
		}
		var files *fsNode
		if filesMode != "0" {
			var err error
			files, err = listFiles(config.DownloadDirectory)
			if err != nil {
				http.Error(w, "Unable to list downloads: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		var torrents map[string]*engine.Torrent
		if torrentFilesMode == "0" {
			torrents = s.engine.GetTorrentSummaries()
		} else {
			torrents = s.engine.GetTorrents()
		}
		if s.mediaLibrary != nil {
			s.mediaLibrary.annotateArchiveState(torrents)
		}
		writeJSON(w, struct {
			Config       engine.Config
			Storage      struct{ ConfigDirectory string }
			Downloads    *fsNode `json:",omitempty"`
			Torrents     map[string]*engine.Torrent
			Stats        any
			Media        any
			Capabilities struct{ Library, TransferFiles bool }
			Health       healthReport
		}{config, struct{ ConfigDirectory string }{filepath.Dir(s.ConfigPath)}, files, torrents,
			struct {
				Title, Version, Runtime string
				Uptime                  time.Time
				System                  stats
			}{s.Title, s.version, strings.TrimPrefix(runtime.Version(), "go"), s.started, system},
			struct {
				Available      bool
				ReviewRevision uint64
			}{s.media != nil && s.media.available, s.mediaLibrary.reviewVersion()},
			struct{ Library, TransferFiles bool }{true, true}, s.health()})
		return
	case action == "torrent/files":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		files, err := s.engine.GetTorrentFiles(r.URL.Query().Get("hash"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		writeJSON(w, files)
		return
	case action == "library":
		s.serveLibrary(w, r)
		return
	case action == "health":
		s.serveHealth(w, r)
		return
	case action == "diagnostics":
		s.serveDiagnostics(w, r)
		return
	case action == "search":
		s.serveSearch(w, r)
		return
	case action == "search/probe":
		s.serveSearchProbe(w, r)
		return
	case action == "movies":
		s.serveMovies(w, r)
		return
	case action == "series":
		s.serveSeries(w, r)
		return
	case action == "acquisitions":
		s.serveAcquisitions(w, r)
		return
	case action == "media-library":
		s.serveMediaLibrary(w, r, "")
		return
	case strings.HasPrefix(action, "media-library/"):
		s.serveMediaLibrary(w, r, strings.TrimPrefix(action, "media-library/"))
		return
	case action == "movies/poster":
		s.serveMoviePoster(w, r)
		return
	case action == "catalog/downloads":
		s.serveCatalogDownloads(w, r)
		return
	case action == "catalog/refresh":
		s.serveCatalogRefresh(w, r)
		return
	case action == "catalog/metadata":
		s.serveCatalogMetadata(w, r)
		return
	case action == "watchlist":
		s.serveWatchlist(w, r)
		return
	case action == "integrations":
		s.serveIntegrations(w, r)
		return
	case action == "integrations/test":
		s.serveIntegrationsTest(w, r)
		return
	case action == "watch-history":
		s.serveWatchHistory(w, r)
		return
	case strings.HasPrefix(action, "stream/"):
		s.serveStreamDownload(w, r, strings.TrimPrefix(action, "stream/"))
		return
	case strings.HasPrefix(action, "subtitles/"):
		s.serveSubtitlesAPI(w, r, strings.TrimPrefix(action, "subtitles/"))
		return
	case strings.HasPrefix(action, "media/"):
		s.mediaAPI(w, r, strings.TrimPrefix(action, "media/"))
		return
	}
	switch action {
	case "configure", "url", "http", "ed2k", "magnet", "torrentfile", "torrent", "torrents", "file", "selection":
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			http.Error(w, "Request body timed out", http.StatusRequestTimeout)
		} else {
			http.Error(w, "Request body is too large or unreadable", http.StatusRequestEntityTooLarge)
		}
		return
	}
	review := false
	if action == "url" || action == "http" || action == "ed2k" || action == "magnet" || action == "torrentfile" {
		values := r.URL.Query()["review"]
		if len(values) > 1 {
			http.Error(w, "review must appear once", http.StatusBadRequest)
			return
		}
		value := ""
		if len(values) == 1 {
			value = values[0]
		}
		switch value {
		case "", "0":
		case "1":
			review = true
		default:
			http.Error(w, "review must be 0 or 1", http.StatusBadRequest)
			return
		}
	}
	switch action {
	case "url":
		protocol, err := s.addSmartURL(r.Context(), string(data), review)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Transfer-Protocol", protocol)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "OK")
		return
	case "http":
		if err := s.addExplicitHTTP(r.Context(), string(data), review); err != nil {
			http.Error(w, "Download HTTP: "+err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Transfer-Protocol", engine.ProtocolHTTP)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "OK")
		return
	case "ed2k":
		if err := s.addED2KPayload(r.Context(), string(data), review); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Transfer-Protocol", engine.ProtocolED2K)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "OK")
		return
	}
	if action == "torrents" {
		values := r.URL.Query()["unfinished"]
		if len(values) > 1 || len(values) == 1 && values[0] != "0" && values[0] != "1" {
			http.Error(w, "unfinished must be 0 or 1 and appear once", http.StatusBadRequest)
			return
		}
		if len(values) == 1 && values[0] == "1" {
			action = "unfinished-torrents"
		}
	}
	if action == "torrent" && strings.HasPrefix(strings.TrimSpace(string(data)), "purge:") {
		trimmedCmd := strings.TrimSpace(string(data))
		if err := s.purgeTorrent(strings.TrimSpace(strings.TrimPrefix(trimmedCmd, "purge:"))); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "OK")
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.mutate(action, data, review); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "OK")
}

func (s *Server) mutate(action string, data []byte, review bool) error {
	switch action {
	case "torrents", "unfinished-torrents":
		command := strings.TrimSpace(string(data))
		if command != "start" && command != "stop" {
			return errors.New("bulk command must be start or stop")
		}
		if action == "unfinished-torrents" {
			return s.engine.SetUnfinishedStarted(command == "start")
		}
		return s.engine.SetAllStarted(command == "start")
	case "configure":
		c := s.engine.Config()
		if err := decodeConfiguration(data, &c); err != nil {
			return err
		}
		return s.reconfigure(c)
	case "magnet":
		var magnets []string
		for _, line := range strings.Split(string(data), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				magnets = append(magnets, trimmed)
			}
		}
		if len(magnets) == 0 {
			return s.engine.NewMagnetWithOptions("", engine.AddOptions{Review: review})
		}
		if len(magnets) > maxBatchTransferURLs {
			return fmt.Errorf("batch magnet submission cannot exceed %d URIs", maxBatchTransferURLs)
		}
		for _, uri := range magnets {
			if err := s.engine.NewMagnetWithOptions(uri, engine.AddOptions{Review: review}); err != nil {
				return err
			}
		}
		return nil
	case "torrentfile":
		info, err := metainfo.Load(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("invalid torrent file: %w", err)
		}
		spec, err := torrent.TorrentSpecFromMetaInfoErr(info)
		if err != nil {
			return fmt.Errorf("invalid torrent metadata: %w", err)
		}
		return s.engine.NewTorrentWithOptions(spec, engine.AddOptions{Review: review})
	case "selection":
		var selection struct {
			InfoHash       string   `json:"infoHash"`
			All            bool     `json:"all"`
			Files          []string `json:"files"`
			FileIndices    []int    `json:"fileIndices"`
			ExcludeIndices []int    `json:"excludeIndices"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&selection); err != nil {
			return fmt.Errorf("invalid file selection: %w", err)
		}
		if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			return errors.New("invalid file selection: expected one JSON object")
		}
		if selection.InfoHash == "" {
			return errors.New("file selection requires an infohash")
		}
		return s.engine.ConfirmSelection(selection.InfoHash, engine.Selection{
			All: selection.All, Files: selection.Files,
			FileIndices: selection.FileIndices, ExcludeIndices: selection.ExcludeIndices,
		})
	case "torrent":
		command, hash, ok := strings.Cut(strings.TrimSpace(string(data)), ":")
		if !ok {
			return errors.New("expected command:infohash")
		}
		hash = strings.TrimSpace(hash)
		switch command {
		case "start":
			return s.engine.StartTorrent(hash)
		case "stop":
			return s.engine.StopTorrent(hash)
		case "delete":
			return s.engine.DeleteTorrent(hash)
		}
	case "file":
		parts := strings.SplitN(string(data), ":", 3)
		if len(parts) != 3 {
			return errors.New("expected command:infohash:path")
		}
		switch parts[0] {
		case "start":
			return s.engine.StartFile(parts[1], parts[2])
		case "stop":
			return s.engine.StopFile(parts[1], parts[2])
		}
	}
	return errors.New("unknown command")
}

func (s *Server) fetchRemote(ctx context.Context, address string, limit int64) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("use a public HTTP or HTTPS URL without credentials")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	req.Header.Set("User-Agent", "Cloud-Torrent")
	resp, err := s.remote.Do(req)
	if err != nil {
		return nil, errors.New("remote request failed (only public internet addresses are allowed)")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("remote server returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New("unable to read remote response")
	}
	if int64(len(data)) > limit {
		return nil, errors.New("remote response exceeds size limit")
	}
	return data, nil
}

func remoteClient() *http.Client {
	transport := &http.Transport{
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns: 10, IdleConnTimeout: 30 * time.Second,
		DialContext: netpolicy.DialContext,
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return errors.New("invalid redirect")
			}
			return nil
		}}
}
