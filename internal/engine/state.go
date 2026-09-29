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
	Version  int            `json:"version"`
	Torrents []savedTorrent `json:"torrents"`
}

func prepareStateDirectory(root string) (string, error) {
	if err := os.MkdirAll(root, 0750); err != nil {
		return "", err
	}
	dir := filepath.Join(root, ".cloud-torrent")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("torrent state directory must be a real directory")
	}
	return dir, nil
}

func loadState(dir string) ([]savedTorrent, error) {
	path := filepath.Join(dir, "state.json")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("torrent state must be a regular file")
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state savedState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("reading torrent state: %w", err)
	}
	if state.Version != 1 && state.Version != 2 {
		return nil, fmt.Errorf("unsupported torrent state version %d", state.Version)
	}
	return state.Torrents, nil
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
	seen := make(map[string]bool)
	for _, record := range records {
		if record.Uploaded < 0 {
			return errors.New("negative uploaded total in torrent state")
		}
		if record.CompletedAt < 0 {
			return errors.New("negative completion timestamp in torrent state")
		}
		if record.Review && record.Started {
			return errors.New("review torrent cannot be started in torrent state")
		}
		if _, err := normalizeInfoHash(record.InfoHash); err != nil {
			return err
		}
		spec, err := record.spec()
		if err != nil {
			return fmt.Errorf("invalid saved torrent %s: %w", record.InfoHash, err)
		}
		for _, hash := range specInfoHashes(spec) {
			short := hash[:40]
			if seen[short] {
				return errors.New("duplicate or colliding torrent identity in state")
			}
			seen[short] = true
		}
	}
	return nil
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
	if err := validateRecords(records); err != nil {
		return err
	}
	// Keep the replacement on the same filesystem so rename is atomic.
	file, err := os.CreateTemp(e.cacheDir, ".state-")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = json.NewEncoder(file).Encode(savedState{Version: 2, Torrents: records}); err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(name, filepath.Join(e.cacheDir, "state.json")); err != nil {
		return err
	}
	return nil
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
