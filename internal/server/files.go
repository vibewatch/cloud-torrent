package server

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const fileNumberLimit = 10000
const deletingDirectory = ".cloud-torrent/deleting"
const cleanupRetryAttempts = 6
const cleanupRetryDelay = 500 * time.Millisecond

var errInvalidDownload = errors.New("download is not a regular file or directory")

type fsNode struct {
	Name      string
	Size      int64
	Modified  time.Time
	Directory bool
	Children  []*fsNode
	Truncated bool `json:",omitempty"`
}

func validDownloadPath(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.Contains(name, "\\") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func openDownloadRoot(directory, name string) (*os.Root, error) {
	if !validDownloadPath(name) {
		return nil, errors.New("invalid download path")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	// Exclude symlinks to private state and special files before opening them:
	// opening a named pipe can block indefinitely, even on a cancelled request.
	prefix := ""
	for _, part := range strings.Split(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			root.Close()
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			root.Close()
			return nil, errInvalidDownload
		}
	}
	return root, nil
}

func listFiles(directory string) (*fsNode, error) {
	return listFilesWithin(directory, fileNumberLimit)
}

func listFilesWithin(directory string, budget int) (*fsNode, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	remaining := budget
	truncated := false
	var walk func(string) (*fsNode, error)
	walk = func(name string) (*fsNode, error) {
		file, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		node := &fsNode{Name: info.Name(), Size: info.Size(), Modified: info.ModTime(), Directory: info.IsDir()}
		if !info.IsDir() {
			return node, nil
		}
		node.Size = 0
		node.Children = []*fsNode{}
		for {
			if remaining <= 0 {
				truncated = true
				break
			}
			entries, err := file.ReadDir(min(128, remaining))
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			// Include hidden and skipped entries in the enumeration budget.
			remaining -= len(entries)
			for _, entry := range entries {
				if !validDownloadPath(entry.Name()) || entry.Type()&os.ModeSymlink != 0 ||
					(!entry.IsDir() && !entry.Type().IsRegular()) {
					continue
				}
				child, err := walk(path.Join(name, entry.Name()))
				if errors.Is(err, os.ErrNotExist) {
					continue // A completed deletion can race the read-only listing.
				}
				if err != nil {
					return nil, err
				}
				node.Size += child.Size
				node.Children = append(node.Children, child)
			}
			if errors.Is(err, io.EOF) {
				break
			}
		}
		return node, nil
	}
	result, err := walk(".")
	if result != nil {
		result.Truncated = truncated
	}
	return result, err
}

func overlapsPath(file, name string) bool {
	return file == name || strings.HasPrefix(file, name+"/")
}

func quarantineDownload(root *os.Root, name string) (string, error) {
	for _, directory := range []string{".cloud-torrent", deletingDirectory} {
		if err := root.Mkdir(directory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		info, err := root.Lstat(directory)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("download cleanup directory is not a real directory")
		}
	}
	for range 3 {
		var value [16]byte
		if _, err := rand.Read(value[:]); err != nil {
			return "", err
		}
		quarantine := path.Join(deletingDirectory, hex.EncodeToString(value[:]))
		if err := root.Rename(name, quarantine); err == nil {
			return quarantine, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("unable to allocate download cleanup path")
}

func cleanupQuarantinedDownloads(directory string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(deletingDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("download cleanup directory is not a real directory")
	}
	cleanup, err := root.Open(deletingDirectory)
	if err != nil {
		return err
	}
	entries, readErr := cleanup.ReadDir(-1)
	closeErr := cleanup.Close()
	if readErr != nil || closeErr != nil {
		return errors.Join(readErr, closeErr)
	}
	for _, entry := range entries {
		if err := root.RemoveAll(path.Join(deletingDirectory, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) scheduleQuarantineCleanup(directory string) {
	directory = filepath.Clean(directory)
	s.cleanupMu.Lock()
	if s.cleanupRetries == nil {
		s.cleanupRetries = make(map[string]struct{})
	}
	if _, pending := s.cleanupRetries[directory]; pending {
		s.cleanupMu.Unlock()
		return
	}
	s.cleanupRetries[directory] = struct{}{}
	s.cleanupMu.Unlock()
	go func() {
		delay := cleanupRetryDelay
		for attempt := 0; attempt < cleanupRetryAttempts; attempt++ {
			timer := time.NewTimer(delay)
			<-timer.C
			s.opMu.Lock()
			err := cleanupQuarantinedDownloads(directory)
			finished := err == nil || attempt == cleanupRetryAttempts-1
			if finished {
				// Retire atomically with cleanup so a later failed deletion
				// cannot have its retry coalesced into an exiting worker.
				s.cleanupMu.Lock()
				delete(s.cleanupRetries, directory)
				s.cleanupMu.Unlock()
			}
			s.opMu.Unlock()
			if err == nil {
				return
			}
			if finished {
				log.Printf("Retry quarantined download cleanup: %v", err)
				return
			}
			delay *= 2
		}
	}()
}

func (s *Server) downloadReady(name string) bool {
	return s.engine.FilesReady([]string{name})[name] && !s.engine.FilesIncomplete([]string{name})[name]
}

func (s *Server) purgeTorrent(hash string) error {
	s.opMu.Lock()
	paths, err := s.engine.PurgeTorrent(hash)
	if err == nil && s.media != nil {
		for _, p := range paths {
			if validDownloadPath(p) {
				s.media.releaseReferences(p)
			}
		}
	}
	s.opMu.Unlock()
	if err != nil || len(paths) == 0 {
		return err
	}
	ancestorDirs := make(map[string]struct{})
	var firstErr error
	for _, p := range paths {
		if !validDownloadPath(p) {
			continue
		}
		var removeErr error
		if s.mediaLibrary != nil {
			_, removeErr = s.mediaLibrary.deletePath(p, false, "")
		} else {
			s.opMu.Lock()
			_, removeErr = s.deleteDownload(p, false)
			s.opMu.Unlock()
		}
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) && firstErr == nil {
			firstErr = removeErr
		}
		for dir := path.Dir(p); dir != "." && dir != "/" && dir != "" && validDownloadPath(dir); dir = path.Dir(dir) {
			ancestorDirs[dir] = struct{}{}
		}
	}
	if len(ancestorDirs) > 0 {
		dirs := make([]string, 0, len(ancestorDirs))
		for dir := range ancestorDirs {
			dirs = append(dirs, dir)
		}
		slices.SortFunc(dirs, func(a, b string) int {
			if diff := strings.Count(b, "/") - strings.Count(a, "/"); diff != 0 {
				return diff
			}
			return strings.Compare(a, b)
		})
		s.opMu.Lock()
		for _, dir := range dirs {
			_ = s.deleteEmptyFolder(dir)
		}
		s.opMu.Unlock()
	}
	return firstErr
}

var mediaTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime",
	".webm": "video/webm", ".mkv": "video/x-matroska", ".avi": "video/x-msvideo",
	".wmv": "video/x-ms-wmv", ".mpg": "video/mpeg", ".mpeg": "video/mpeg",
	".ts": "video/mp2t", ".m2ts": "video/mp2t", ".mts": "video/mp2t",
	".ogv": "video/ogg", ".flv": "video/x-flv", ".3gp": "video/3gpp",
	".rmvb": "video/vnd.rn-realvideo", ".rm": "video/vnd.rn-realvideo", ".divx": "video/x-msvideo",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".m4b": "audio/mp4", ".mka": "audio/x-matroska", ".weba": "audio/webm",
	".flac": "audio/flac", ".wav": "audio/wav", ".ogg": "audio/ogg",
	".oga": "audio/ogg", ".opus": "audio/ogg", ".wma": "audio/x-ms-wma",
	".aiff": "audio/aiff", ".aif": "audio/aiff", ".ac3": "audio/ac3",
	".aifc": "audio/aiff", ".mp2": "audio/mpeg", ".amr": "audio/amr",
	".ape": "audio/x-ape", ".vob": "video/mpeg", ".3g2": "video/3gpp2",
}

var (
	errDownloadBusy   = errors.New("download is in use")
	errTorrentPending = errors.New("a pending torrent may still use these files")
	errFolderNotEmpty = errors.New("folder is no longer empty; its contents were not deleted")
	errNotFolder      = errors.New("download is not a folder")
)

func (s *Server) emptyParentHeader(w http.ResponseWriter, name, directory string, itemIDs ...string) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	parent := path.Dir(name)
	if !validDownloadPath(parent) || !s.mediaDirectoryAvailable(directory) {
		return
	}
	root, err := openDownloadRoot(directory, parent)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("Check empty download parent: %v", err)
		return
	}
	defer root.Close()
	folder, err := root.Open(parent)
	if err != nil {
		log.Printf("Open download parent: %v", err)
		return
	}
	defer folder.Close()
	entries, err := folder.ReadDir(1)
	if len(entries) == 0 && errors.Is(err, io.EOF) {
		w.Header().Set("X-Cloud-Torrent-Empty-Parent", url.PathEscape(parent))
		if directory != s.engine.Config().DownloadDirectory && len(itemIDs) == 1 {
			w.Header().Set("X-Cloud-Torrent-Empty-Parent-Item", itemIDs[0])
		}
	} else if err != nil && !errors.Is(err, io.EOF) {
		log.Printf("Read download parent: %v", err)
	}
}

// Unlike ordinary deletion, this operation must never recursively remove contents.
func (s *Server) deleteEmptyFolder(name string) error {
	if s.engine.FileBusy(name) || (s.media != nil && s.media.references(name)) {
		return errDownloadBusy
	}
	root, err := openDownloadRoot(s.engine.Config().DownloadDirectory, name)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errNotFolder
	}
	if err := root.Remove(name); errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
		return errFolderNotEmpty
	} else if err != nil {
		return err
	}
	_ = s.engine.ClearIncomplete(name)
	return nil
}

func (s *Server) deleteDownload(name string, removeTorrents bool) (bool, error) {
	if !removeTorrents && (s.engine.FileBusy(name) || (s.media != nil && s.media.references(name))) {
		return false, errDownloadBusy
	}
	root, err := openDownloadRoot(s.engine.Config().DownloadDirectory, name)
	if err != nil {
		return false, err
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		return false, err
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil || closeErr != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		return false, errors.New("not a regular download")
	}
	deleteName := name
	if removeTorrents {
		blocked, err := s.engine.DeleteTorrentsUsing(name)
		if err != nil {
			return false, fmt.Errorf("remove associated torrents: %w", err)
		}
		if blocked {
			return false, errTorrentPending
		}
		if s.media != nil {
			s.media.releaseReferences(name)
		}
		quarantine, err := quarantineDownload(root, name)
		if err != nil {
			if removeErr := root.RemoveAll(name); removeErr == nil {
				if _, cleanupErr := s.engine.DeleteTorrentsUsing(name); cleanupErr != nil {
					log.Printf("Remove torrents after direct delete of %s: %v", name, cleanupErr)
				}
				_ = s.engine.ClearIncomplete(name)
				s.removeWatchHistoryDeleted(nil, []string{name})
				return false, nil
			} else {
				return false, fmt.Errorf("quarantine download: %v; direct delete: %w", err, removeErr)
			}
		}
		if _, cleanupErr := s.engine.DeleteTorrentsUsing(name); cleanupErr != nil {
			log.Printf("Remove torrents after quarantining %s: %v", name, cleanupErr)
		}
		deleteName = quarantine
	}
	if err := root.RemoveAll(deleteName); err != nil {
		if removeTorrents {
			_ = s.engine.ClearIncomplete(name)
			s.removeWatchHistoryDeleted(nil, []string{name})
			s.scheduleQuarantineCleanup(s.engine.Config().DownloadDirectory)
			return true, nil
		}
		return false, fmt.Errorf("delete download: %w", err)
	}
	_ = s.engine.ClearIncomplete(name)
	s.removeWatchHistoryDeleted(nil, []string{name})
	return false, nil
}

func (s *Server) serveFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodDelete {
		methodError(w, "GET, HEAD, DELETE")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/download/")
	if !validDownloadPath(name) {
		http.Error(w, "Invalid download path", http.StatusBadRequest)
		return
	}
	removeTorrents := r.Method == http.MethodDelete && r.URL.Query().Get("removeTorrents") == "1"
	if r.Method == http.MethodDelete {
		var pending bool
		var err error
		directory := s.engine.Config().DownloadDirectory
		emptyOnly := r.URL.Query().Get("emptyOnly") == "1"
		if emptyOnly {
			s.opMu.Lock()
			err = s.deleteEmptyFolder(name)
			s.opMu.Unlock()
		} else if s.mediaLibrary != nil {
			pending, err = s.mediaLibrary.deletePath(name, removeTorrents, "")
		} else {
			s.opMu.Lock()
			pending, err = s.deleteDownload(name, removeTorrents)
			s.opMu.Unlock()
		}
		if err == nil && !emptyOnly {
			s.emptyParentHeader(w, name, directory)
		}
		switch {
		case errors.Is(err, errFolderNotEmpty), errors.Is(err, errNotFolder):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case errors.Is(err, errDownloadBusy):
			http.Error(w, "Remove the associated torrent and close its player before deleting these files", http.StatusConflict)
			return
		case errors.Is(err, errTorrentPending):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case errors.Is(err, os.ErrNotExist), errors.Is(err, errInvalidDownload):
			http.NotFound(w, r)
			return
		case err != nil:
			http.Error(w, "Unable to delete download", http.StatusInternalServerError)
			log.Printf("Delete download: %v", err)
			return
		case pending:
			w.Header().Set("X-Cloud-Torrent-Cleanup", "pending")
			w.WriteHeader(http.StatusAccepted)
			return
		default:
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	s.serveDownload(w, r, name, "")
}

func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, name, itemID string) {
	s.opMu.Lock()
	directory := s.engine.Config().DownloadDirectory
	var expected *mediaLibraryItem
	locked := true
	defer func() {
		if locked {
			s.opMu.Unlock()
		}
	}()
	if itemID != "" {
		item, exists := s.mediaLibrary.item(itemID)
		if !exists {
			http.NotFound(w, r)
			return
		}
		if err := s.mediaLibrary.checkDirectory(item); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if item.ContentState != "ready" || item.DeleteState != "active" {
			http.Error(w, "Media is not available for playback", http.StatusConflict)
			return
		}
		name = item.Path
		directory = item.DownloadDirectory
		expected = &item
	}
	root, err := openDownloadRoot(directory, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	info, err := file.Stat()
	if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		file.Close()
		http.Error(w, "Not a regular download", http.StatusBadRequest)
		return
	}
	defer file.Close()
	if expected != nil && !expected.FileModifiedAt.IsZero() &&
		(info.Size() != expected.Size || !info.ModTime().Equal(expected.FileModifiedAt)) {
		http.Error(w, "Media file changed; waiting for library discovery", http.StatusConflict)
		return
	}
	if !s.mediaFileReady(directory, name) {
		http.Error(w, "This download is not complete yet", http.StatusConflict)
		return
	}
	s.opMu.Unlock()
	locked = false
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "private, no-cache")
	if info.IsDir() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name() + ".zip"}))
		if r.Method == http.MethodHead {
			return
		}
		if err := zipDirectory(r, w, root, name); err != nil {
			log.Printf("Stream archive: %v", err)
			// Headers may already be sent. Abort instead of delivering a valid-looking partial ZIP.
			panic(http.ErrAbortHandler)
		}
		return
	}
	contentType := mediaTypes[strings.ToLower(path.Ext(name))]
	disposition := "inline"
	if contentType == "" {
		contentType, disposition = "application/octet-stream", "attachment"
	}
	if r.URL.Query().Get("save") == "1" {
		disposition = "attachment"
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": info.Name()}))
	var content io.ReadSeeker = file
	etag := fmt.Sprintf(`"%x-%x"`, info.ModTime().UnixNano(), info.Size())
	if audioIdx, ok := parseAudioTrackQuery(r); ok {
		if wrapped, patched := wrapAudioSelectedContent(file, info.Size(), info.Name(), audioIdx); patched {
			content = wrapped
			etag = fmt.Sprintf(`"%x-%x-a%d"`, info.ModTime().UnixNano(), info.Size(), audioIdx)
		}
	}
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, info.Name(), info.ModTime(), content)
}

func zipDirectory(r *http.Request, w io.Writer, root *os.Root, directory string) error {
	archive := zip.NewWriter(w)
	err := fs.WalkDir(root.FS(), directory, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := r.Context().Err(); err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = strings.TrimPrefix(name, path.Dir(directory)+"/")
		if path.Dir(directory) == "." {
			header.Name = name
		}
		if info.IsDir() {
			header.Name += "/"
		}
		header.Method = zip.Store // Media is already compressed.
		writer, err := archive.CreateHeader(header)
		if err != nil || info.IsDir() {
			return err
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		defer file.Close()
		if _, err := io.Copy(writer, file); err != nil {
			return fmt.Errorf("archive entry: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return archive.Close()
}
