package engine

import (
	"math"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
)

type Torrent struct {
	InfoHash           string
	Protocol           string `json:",omitempty"`
	Name               string
	RootPath           string `json:",omitempty"`
	Loaded             bool
	Downloaded         int64
	Size               int64
	Files              []*File `json:",omitempty"`
	FileCount          int
	Started            bool
	Review             bool
	Active             bool
	Queued             bool
	CompletedAt        int64
	Dropped            bool
	Percent            float32
	DownloadRate       float32
	UploadRate         float32
	Uploaded           int64
	ActivePeers        int
	TotalPeers         int
	ETASeconds         int64
	SelectedSize       int64
	SelectedDownloaded int64
	Ready              bool
	SelectedReady      bool
	Status             string
	PausedReason       string `json:",omitempty"`
	StallCount         int    `json:",omitempty"`
	QueueOrder         uint64 `json:",omitempty"`
	ArchiveState       string `json:",omitempty"`
	ArchiveError       string `json:",omitempty"`
	Error              string
	t                  *torrent.Torrent
	ext                *externalTransfer
	sampledAt          time.Time
	sampledDownload    int64
	sampledUpload      int64
	uploadedBase       int64
	allFiles           bool
	selected           map[string]bool
	queueOrder         uint64
	writeGeneration    uint64
	magnet             string
	verified           bool
	metadataReady      bool
	sizeUnknown        bool
	metadataErr        error
	metadataStartedAt  time.Time
	activeSince        time.Time
	lastProgressAt     time.Time
	lastProgressBytes  int64
	slowSince          time.Time
	cooldownUntil      time.Time
}

func (t *Torrent) resetStallState() {
	t.metadataStartedAt = time.Time{}
	t.activeSince = time.Time{}
	t.lastProgressAt = time.Time{}
	t.lastProgressBytes = 0
	t.slowSince = time.Time{}
	t.StallCount = 0
	t.cooldownUntil = time.Time{}
}

type File struct {
	Path       string
	Size       int64
	Chunks     int
	Completed  int
	Downloaded int64
	Started    bool
	Selected   bool
	Percent    float32
	Ready      bool
	f          *torrent.File
}

// Update must only be called while the owning engine is locked.
func (t *Torrent) Update(source *torrent.Torrent) {
	if t.ext != nil {
		t.updateFromExternal()
		return
	}
	t.Protocol = ProtocolBitTorrent
	t.updateTransfer(source)
	if !t.Loaded {
		return
	}
	files := source.Files()
	t.FileCount = len(files)
	t.updateFiles(source, files)
}

func (t *Torrent) updateFiles(source *torrent.Torrent, files []*torrent.File) {
	if len(t.Files) != len(files) {
		t.Files = make([]*File, len(files))
	}
	lastPiece, lastComplete := -1, false
	for i, sourceFile := range files {
		f := t.Files[i]
		if f == nil {
			f = &File{Path: sourceFile.Path()}
			t.Files[i] = f
		}
		f.Size, f.Downloaded = sourceFile.Length(), sourceFile.BytesCompleted()
		f.Chunks, f.Completed = 0, 0
		if f.Size > 0 {
			begin, end := sourceFile.BeginPieceIndex(), sourceFile.EndPieceIndex()
			f.Chunks = end - begin
			// Read states without allocating per-file slices. Adjacent files
			// can share their boundary piece, which only needs one lookup.
			for piece := begin; piece < end; piece++ {
				if piece != lastPiece {
					lastPiece, lastComplete = piece, source.PieceState(piece).Complete
				}
				if lastComplete {
					f.Completed++
				}
			}
		}
		f.Percent = percent(f.Downloaded, f.Size)
		f.Ready = t.metadataReady && f.Completed == f.Chunks
		f.Selected = t.allFiles || t.selected[f.Path]
		f.Started = t.Started && f.Selected
		f.f = sourceFile
	}
}

func topPathSegment(p string) string {
	if slash := strings.IndexByte(p, '/'); slash >= 0 {
		return p[:slash]
	}
	return p
}

func (t *Torrent) rootPathLocked() string {
	if t.ext != nil {
		snap := t.ext.snapshot()
		if !snap.loaded || snap.path == "" {
			return ""
		}
		return topPathSegment(snap.path)
	}
	if t.t == nil || t.t.Info() == nil {
		return ""
	}
	if files := t.t.Files(); len(files) > 0 {
		return topPathSegment(files[0].Path())
	}
	return t.t.Name()
}

func (t *Torrent) updateTransfer(source *torrent.Torrent) {
	t.Name = source.Name()
	t.Loaded = source.Info() != nil
	t.t = source
	stats := source.Stats()
	t.updateStats(time.Now(), &stats)
	if !t.Loaded {
		t.RootPath = ""
		return
	}
	t.Size = source.Length()
	t.sizeUnknown = false
	t.verified = t.metadataReady && source.Complete().Bool()
	files := source.Files()
	t.FileCount = len(files)
	if len(files) > 0 {
		t.RootPath = topPathSegment(files[0].Path())
	} else {
		t.RootPath = t.Name
	}
	downloaded := source.BytesCompleted()
	t.Percent = percent(downloaded, t.Size)
	t.Downloaded = downloaded
}

// updateSummary refreshes transfer-level counters without walking every piece
// and file. Partial selections still refresh the selected files needed for ETA.
func (t *Torrent) updateSummary(source *torrent.Torrent) {
	if t.ext != nil {
		t.updateFromExternal()
		return
	}
	t.Protocol = ProtocolBitTorrent
	t.updateTransfer(source)
	if !t.Loaded {
		return
	}
	files := source.Files()
	t.FileCount = len(files)
	if len(t.Files) != len(files) {
		t.updateFiles(source, files)
		return
	}
	if !t.allFiles {
		for _, f := range t.Files {
			if t.selected[f.Path] {
				f.Downloaded = f.f.BytesCompleted()
				f.Percent = percent(f.Downloaded, f.Size)
				f.Ready = t.metadataReady && fileReady(source, f.f)
			}
		}
	}
}

const rateSampleInterval = time.Second

func (t *Torrent) updateStats(now time.Time, stats *torrent.TorrentStats) {
	t.ActivePeers, t.TotalPeers = stats.ActivePeers, stats.TotalPeers
	downloaded, uploaded := stats.BytesReadUsefulData.Int64(), stats.BytesWrittenData.Int64()
	t.Uploaded = addUploaded(t.uploadedBase, uploaded)
	t.sampleRates(now, downloaded, uploaded)
}

// Counters are separate from completion and snapshots: verification isn't a
// network transfer, and frequent API reads must not reset the sampling window.
func (t *Torrent) sampleRates(now time.Time, downloaded, uploaded int64) {
	reset := t.sampledAt.IsZero() || now.Before(t.sampledAt) ||
		downloaded < t.sampledDownload || uploaded < t.sampledUpload ||
		!t.Started || t.Error != ""
	elapsed := now.Sub(t.sampledAt)
	if !reset && elapsed < rateSampleInterval {
		return
	}
	t.DownloadRate, t.UploadRate = 0, 0
	if !reset {
		t.DownloadRate = float32(float64(downloaded-t.sampledDownload) / elapsed.Seconds())
		t.UploadRate = float32(float64(uploaded-t.sampledUpload) / elapsed.Seconds())
	}
	t.sampledAt, t.sampledDownload, t.sampledUpload = now, downloaded, uploaded
}

func addUploaded(base, session int64) int64 {
	if session > math.MaxInt64-base {
		return math.MaxInt64
	}
	return base + session
}

func (t *Torrent) uploadedTotal() int64 {
	if t.ext != nil {
		return addUploaded(t.uploadedBase, t.ext.sessionUploaded())
	}
	stats := t.t.Stats()
	return addUploaded(t.uploadedBase, stats.BytesWrittenData.Int64())
}

func (t *Torrent) updateDiagnostics(config Config) {
	t.SelectedSize, t.SelectedDownloaded = 0, 0
	selectedFiles := len(t.Files)
	selectedReady := t.verified
	if t.allFiles {
		t.SelectedSize, t.SelectedDownloaded = t.Size, t.Downloaded
	} else {
		selectedFiles = 0
		selectedReady = true
		for _, f := range t.Files {
			if t.selected[f.Path] {
				selectedFiles++
				t.SelectedSize += f.Size
				t.SelectedDownloaded += f.Downloaded
				selectedReady = selectedReady && f.Ready
			}
		}
	}
	t.Ready, t.SelectedReady = t.Loaded && t.verified, t.Loaded && selectedFiles > 0 && selectedReady
	t.ETASeconds = -1
	switch {
	case t.Error != "":
		t.Status = "error"
	case t.Review && !t.Loaded:
		t.Status = "review-metadata"
	case t.Review:
		t.Status = "review"
	case !t.Started:
		t.Status = "paused"
	case !t.Loaded:
		t.Status = "metadata"
	case t.Queued:
		t.Status = "queued"
	case t.verified:
		t.Status = "complete"
		t.ETASeconds = 0
		if config.EnableUpload && config.EnableSeeding && t.Protocol != ProtocolHTTP {
			t.Status = "seeding"
		}
	case selectedFiles > 0 && selectedReady:
		t.Status = "selected-complete"
		t.ETASeconds = 0
	case selectedFiles > 0 && !t.sizeUnknown && t.SelectedDownloaded >= t.SelectedSize:
		t.Status = "checking"
	default:
		t.Status = "waiting"
		if t.DownloadRate > 0 {
			t.Status = "downloading"
			if !t.sizeUnknown && t.SelectedSize > t.SelectedDownloaded {
				seconds := math.Ceil(float64(t.SelectedSize-t.SelectedDownloaded) / float64(t.DownloadRate))
				if seconds > 0 && seconds < float64(math.MaxInt64) {
					t.ETASeconds = int64(seconds)
				}
			}
		}
	}
	if !t.Started || t.Error != "" || !t.Loaded {
		t.DownloadRate, t.UploadRate = 0, 0
	}
	if !t.Active {
		t.DownloadRate = 0
	}
	if !config.EnableUpload || (!t.Active && !(t.Started && t.SelectedReady && config.EnableSeeding)) {
		t.UploadRate = 0
	}
}

func percent(n, total int64) float32 {
	if total == 0 {
		return 100
	}
	if total < 0 || n <= 0 {
		return 0
	}
	if n >= total {
		return 100
	}
	return float32(int64(float64(n)/float64(total)*10000)) / 100
}
