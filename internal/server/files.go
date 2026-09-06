package server

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

const fileNumberLimit = 10000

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
		if err != nil || info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			root.Close()
			return nil, errors.New("download does not exist or is not a regular file or directory")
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

func (s *Server) downloadReady(name string) bool {
	return s.engine.FilesReady([]string{name})[name]
}

var mediaTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime",
	".webm": "video/webm", ".mkv": "video/x-matroska", ".avi": "video/x-msvideo",
	".wmv": "video/x-ms-wmv", ".mpg": "video/mpeg", ".mpeg": "video/mpeg",
	".ts": "video/mp2t", ".m2ts": "video/mp2t", ".mts": "video/mp2t",
	".ogv": "video/ogg", ".flv": "video/x-flv", ".3gp": "video/3gpp",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".m4b": "audio/mp4", ".mka": "audio/x-matroska", ".weba": "audio/webm",
	".flac": "audio/flac", ".wav": "audio/wav", ".ogg": "audio/ogg",
	".oga": "audio/ogg", ".opus": "audio/ogg", ".wma": "audio/x-ms-wma",
	".aiff": "audio/aiff", ".aif": "audio/aiff", ".ac3": "audio/ac3",
	".aifc": "audio/aiff", ".mp2": "audio/mpeg", ".amr": "audio/amr",
	".ape": "audio/x-ape", ".vob": "video/mpeg", ".3g2": "video/3gpp2",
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
	if r.Method == http.MethodDelete {
		s.opMu.Lock()
		defer s.opMu.Unlock()
		if s.engine.FileBusy(name) || (s.media != nil && s.media.references(name)) {
			http.Error(w, "Remove the associated torrent and close its player before deleting these files", http.StatusConflict)
			return
		}
	}
	root, err := openDownloadRoot(s.engine.Config().DownloadDirectory, name)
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
	if r.Method == http.MethodDelete {
		file.Close()
		if err := root.RemoveAll(name); err != nil {
			http.Error(w, "Unable to delete download", http.StatusInternalServerError)
			log.Printf("Delete download: %v", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	defer file.Close()
	if !s.downloadReady(name) {
		http.Error(w, "This download is not complete yet", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "private, no-cache")
	if info.IsDir() {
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
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": info.Name()}))
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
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
