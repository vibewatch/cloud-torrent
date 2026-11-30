package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

type savedTorrent struct {
	InfoHash    string          `json:"infoHash"`
	Magnet      string          `json:"magnet"`
	MetaInfo    []byte          `json:"metainfo,omitempty"`
	Started     bool            `json:"started"`
	Review      bool            `json:"review,omitempty"`
	AllFiles    bool            `json:"allFiles"`
	Files       map[string]bool `json:"files,omitempty"`
	QueueOrder  uint64          `json:"queueOrder,omitempty"`
	CompletedAt int64           `json:"completedAt,omitempty"`
	Uploaded    int64           `json:"uploaded,omitempty"`
}

type savedState struct {
	Version           int             `json:"version"`
	DownloadDirectory string          `json:"downloadDirectory,omitempty"`
	Torrents          []savedTorrent  `json:"torrents"`
	Transfers         []savedTransfer `json:"transfers,omitempty"`
	IncompleteFiles   []string        `json:"incompleteFiles,omitempty"`
}

func validStateRelativePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
		return false
	}
	for _, component := range strings.Split(p, "/") {
		if component == "" || component == "." || component == ".." ||
			strings.ContainsAny(component, "/\\:\x00") ||
			strings.EqualFold(component, ".cloud-torrent") {
			return false
		}
	}
	return true
}

func prepareStateDirectory(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("torrent state directory must be a real directory")
	}
	if err := syncStateDirectory(filepath.Dir(dir)); err != nil {
		return "", err
	}
	return dir, nil
}

func loadState(dir, downloadDirectory string) ([]savedTorrent, error) {
	records, _, err := loadFullState(dir, downloadDirectory)
	return records, err
}

func loadFullState(dir, downloadDirectory string) ([]savedTorrent, map[string]bool, error) {
	records, _, incomplete, err := loadFullStateAll(dir, downloadDirectory)
	return records, incomplete, err
}

func loadFullStateAll(dir, downloadDirectory string) ([]savedTorrent, []savedTransfer, map[string]bool, error) {
	path := filepath.Join(dir, "state.json")
	data, err := readStateFile(path)
	if os.IsNotExist(err) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	var state savedState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, nil, nil, fmt.Errorf("reading torrent state: %w", err)
	}
	if state.Version != 1 && state.Version != 2 {
		return nil, nil, nil, fmt.Errorf("unsupported torrent state version %d", state.Version)
	}
	if state.DownloadDirectory != "" && state.DownloadDirectory != downloadDirectory && (len(state.Torrents) != 0 || len(state.Transfers) != 0) {
		return nil, nil, nil, errors.New("saved torrents belong to a different download directory; restore the original path before starting")
	}
	var incomplete map[string]bool
	if state.DownloadDirectory == "" || state.DownloadDirectory == downloadDirectory {
		for _, item := range state.IncompleteFiles {
			if validStateRelativePath(item) {
				if incomplete == nil {
					incomplete = make(map[string]bool, len(state.IncompleteFiles))
				}
				incomplete[item] = true
			}
		}
	}
	return state.Torrents, state.Transfers, incomplete, nil
}

func (s savedTorrent) spec() (*torrent.TorrentSpec, error) {
	spec, err := torrent.TorrentSpecFromMagnetUri(s.Magnet)
	if err != nil {
		return nil, err
	}
	if err := validateTorrentIdentity(spec); err != nil {
		return nil, err
	}
	if !slices.Contains(specInfoHashes(spec), s.InfoHash) {
		return nil, errors.New("torrent state infohash does not match magnet")
	}
	if len(s.MetaInfo) != 0 {
		mi, err := metainfo.Load(bytes.NewReader(s.MetaInfo))
		if err != nil {
			return nil, err
		}
		if err := validateInfo(mi.InfoBytes); err != nil {
			return nil, err
		}
		loaded, err := torrent.TorrentSpecFromMetaInfoErr(mi)
		if err != nil {
			return nil, err
		}
		if err := validateInfoHashes(spec, loaded); err != nil {
			return nil, err
		}
		loaded.Sources, loaded.PeerAddrs = spec.Sources, spec.PeerAddrs
		spec = loaded
	}
	if err := validateTorrentIdentity(spec); err != nil {
		return nil, err
	}
	if !slices.Contains(specInfoHashes(spec), s.InfoHash) {
		return nil, errors.New("torrent state infohash does not match metadata")
	}
	return spec, nil
}

func validateRecords(records []savedTorrent) error {
	_, err := validateRecordsWithSet(records)
	return err
}

func validateRecordsWithSet(records []savedTorrent) (map[string]bool, error) {
	seen := make(map[string]bool)
	for _, record := range records {
		if record.Uploaded < 0 {
			return nil, errors.New("negative uploaded total in torrent state")
		}
		if record.CompletedAt < 0 {
			return nil, errors.New("negative completion timestamp in torrent state")
		}
		if record.Review && record.Started {
			return nil, errors.New("review torrent cannot be started in torrent state")
		}
		if _, err := normalizeInfoHash(record.InfoHash); err != nil {
			return nil, err
		}
		spec, err := record.spec()
		if err != nil {
			return nil, fmt.Errorf("invalid saved torrent %s: %w", record.InfoHash, err)
		}
		for _, hash := range specInfoHashes(spec) {
			short := hash[:40]
			if seen[short] {
				return nil, errors.New("duplicate or colliding torrent identity in state")
			}
			seen[short] = true
		}
	}
	return seen, nil
}

func specMagnet(spec *torrent.TorrentSpec) string {
	m := metainfo.MagnetV2{DisplayName: spec.DisplayName, V2InfoHash: spec.InfoHashV2,
		Params: make(url.Values)}
	if spec.InfoHash != (metainfo.Hash{}) {
		m.InfoHash.Set(spec.InfoHash)
	}
	for _, tier := range spec.Trackers {
		m.Trackers = append(m.Trackers, tier...)
	}
	m.Params["ws"], m.Params["xs"], m.Params["x.pe"] = spec.Webseeds, spec.Sources, spec.PeerAddrs
	return m.String()
}

func (e *Engine) recordsLocked() ([]savedTorrent, error) {
	records := make([]savedTorrent, 0, len(e.ts))
	for _, t := range e.ts {
		if t.ext != nil {
			continue
		}
		var metadata []byte
		if t.metadataReady {
			var err error
			metadata, err = metainfoBytes(t.t)
			if err != nil {
				return nil, err
			}
		}
		records = append(records, savedTorrent{InfoHash: t.InfoHash, Magnet: t.magnet,
			MetaInfo: metadata, Started: t.Started, Review: t.Review, AllFiles: t.allFiles,
			Files: t.selected, QueueOrder: t.queueOrder, CompletedAt: t.CompletedAt,
			Uploaded: t.uploadedTotal()})
	}
	sort.Slice(records, func(i, j int) bool { return records[i].InfoHash < records[j].InfoHash })
	return records, nil
}

func (e *Engine) saveLocked() error {
	records, err := e.recordsLocked()
	if err != nil {
		return err
	}
	seenShort, err := validateRecordsWithSet(records)
	if err != nil {
		return err
	}
	transfers := e.transferRecordsLocked()
	if err := validateSavedTransfers(transfers, seenShort); err != nil {
		return err
	}
	var incomplete []string
	for item, active := range e.incomplete {
		if active && validStateRelativePath(item) {
			incomplete = append(incomplete, item)
		}
	}
	sort.Strings(incomplete)
	data, err := json.Marshal(savedState{
		Version:           2,
		DownloadDirectory: e.config.DownloadDirectory,
		Torrents:          records,
		Transfers:         transfers,
		IncompleteFiles:   incomplete,
	})
	if err != nil {
		return err
	}
	return writeStateFile(e.cacheDir, "state.json", append(data, '\n'), true)
}

func validateInfo(data []byte) error {
	var info metainfo.Info
	if err := bencode.Unmarshal(data, &info); err != nil {
		return fmt.Errorf("invalid torrent metadata: %w", err)
	}
	return validateInfoPaths(&info)
}

func validateInfoPaths(info *metainfo.Info) error {
	validComponent := func(component string) bool {
		return component != "" && component != "." && component != ".." &&
			!strings.ContainsAny(component, "/\\:\x00") &&
			!strings.EqualFold(component, ".cloud-torrent")
	}
	if !validComponent(info.BestName()) {
		return errors.New("invalid or reserved torrent name")
	}
	if info.HasV2() {
		if err := info.FileTree.Validate(); err != nil {
			return fmt.Errorf("invalid v2 file tree: %w", err)
		}
	}
	for _, file := range info.UpvertedFiles() {
		for _, component := range file.BestPath() {
			if !validComponent(component) {
				return errors.New("invalid or reserved torrent file path")
			}
		}
	}
	return nil
}
