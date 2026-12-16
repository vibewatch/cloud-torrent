package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func resolvedDirectory(name string) (string, error) {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	current := absolute
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			suffix, err := filepath.Rel(current, absolute)
			return filepath.Join(resolved, suffix), err
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(current) == current {
			return "", err
		}
		current = filepath.Dir(current)
	}
}

func directoriesOverlap(left, right string) bool {
	return left == right || strings.HasPrefix(left, right+string(filepath.Separator)) ||
		strings.HasPrefix(right, left+string(filepath.Separator)) || left == string(filepath.Separator) || right == string(filepath.Separator)
}

var blockedSystemRootPrefixes = []string{
	"/etc",
	"/private/etc",
	"/proc",
	"/sys",
	"/dev",
	"/boot",
	"/root",
	"/bin",
	"/sbin",
	"/usr",
	"/lib",
	"/lib64",
	"/run",
	"/var/run",
}

var blockedSensitiveSegments = map[string]bool{
	".ssh":    true,
	".aws":    true,
	".gnupg":  true,
	".kube":   true,
	".docker": true,
	".config": true,
}

func pathWithinRoot(candidate, root string) bool {
	c := filepath.Clean(candidate)
	r := filepath.Clean(root)
	if r == string(filepath.Separator) {
		return true
	}
	return c == r || strings.HasPrefix(c, r+string(filepath.Separator))
}

func isSensitiveHostDirectory(resolvedPath string) bool {
	clean := filepath.Clean(resolvedPath)
	if clean == "" || clean == string(filepath.Separator) {
		return true
	}
	if vol := filepath.VolumeName(clean); vol != "" && clean == vol+string(filepath.Separator) {
		return true
	}
	slashed := filepath.ToSlash(clean)
	for _, prefix := range blockedSystemRootPrefixes {
		if slashed == prefix || strings.HasPrefix(slashed, prefix+"/") {
			return true
		}
	}
	for _, seg := range strings.Split(slashed, "/") {
		if blockedSensitiveSegments[strings.ToLower(seg)] {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if resolvedHome, err := resolvedDirectory(home); err == nil && clean == filepath.Clean(resolvedHome) {
			return true
		}
	}
	return false
}

func parseAllowedStorageRoots(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		resolved, err := resolvedDirectory(p)
		if err != nil {
			return nil, fmt.Errorf("allowed storage root %q: %w", p, err)
		}
		if isSensitiveHostDirectory(resolved) {
			return nil, fmt.Errorf("allowed storage root %q cannot target a sensitive system or home directory", p)
		}
		out = append(out, resolved)
	}
	return out, nil
}

func (s *Server) enforceStoragePathPolicy(candidate engine.Config, fromAPI bool) error {
	download, err := resolvedDirectory(candidate.DownloadDirectory)
	if err != nil {
		return fmt.Errorf("resolve download directory: %w", err)
	}
	if isSensitiveHostDirectory(download) {
		return errors.New("download directory cannot point to a sensitive system or home directory")
	}
	resolvedMedia := make([]string, 0, len(candidate.MediaDirectories))
	for index, md := range candidate.MediaDirectories {
		root, err := resolvedDirectory(md.Path)
		if err != nil {
			return fmt.Errorf("resolve media directory %d: %w", index+1, err)
		}
		if isSensitiveHostDirectory(root) {
			return fmt.Errorf("media directory %d cannot point to a sensitive system or home directory", index+1)
		}
		resolvedMedia = append(resolvedMedia, root)
	}
	if fromAPI && s.LockStoragePaths && s.engine != nil {
		old := s.engine.Config()
		oldDownload, _ := resolvedDirectory(old.DownloadDirectory)
		if oldDownload != "" && download != oldDownload {
			return errors.New("changing the download directory is disabled by server storage policy")
		}
		oldMedia := make([]string, 0, len(old.MediaDirectories))
		for _, md := range old.MediaDirectories {
			if r, err := resolvedDirectory(md.Path); err == nil {
				oldMedia = append(oldMedia, r)
			}
		}
		for _, r := range resolvedMedia {
			if !slices.Contains(oldMedia, r) {
				return errors.New("adding or changing media directory paths is disabled by server storage policy")
			}
		}
	}
	if strings.TrimSpace(s.AllowedStorageRoots) != "" {
		allowed, err := parseAllowedStorageRoots(s.AllowedStorageRoots)
		if err != nil {
			return err
		}
		if len(allowed) > 0 {
			okDownload := false
			for _, root := range allowed {
				if pathWithinRoot(download, root) {
					okDownload = true
					break
				}
			}
			if !okDownload {
				return errors.New("download directory must stay within the configured allowed storage roots")
			}
			for index, mRoot := range resolvedMedia {
				okMedia := false
				for _, root := range allowed {
					if pathWithinRoot(mRoot, root) {
						okMedia = true
						break
					}
				}
				if !okMedia {
					return fmt.Errorf("media directory %d must stay within the configured allowed storage roots", index+1)
				}
			}
		}
	}
	return nil
}

func normalizeMediaDirectories(config *engine.Config, configurationDirectory string) error {
	if len(config.MediaDirectories) > 32 {
		return errors.New("at most 32 media directories are supported")
	}
	download, err := resolvedDirectory(config.DownloadDirectory)
	if err != nil {
		return fmt.Errorf("resolve download directory: %w", err)
	}
	if isSensitiveHostDirectory(download) {
		return errors.New("download directory cannot point to a sensitive system or home directory")
	}
	configuration, err := resolvedDirectory(configurationDirectory)
	if err != nil {
		return fmt.Errorf("resolve configuration directory: %w", err)
	}
	if directoriesOverlap(configuration, download) {
		return errors.New("configuration and download directories must be separate, not inside each other")
	}
	roots := config.MediaRoots()
	for index, name := range roots {
		if strings.TrimSpace(name) == "" {
			return errors.New("media directory cannot be empty")
		}
		root, err := resolvedDirectory(name)
		if err != nil {
			return fmt.Errorf("resolve media directory %d: %w", index+1, err)
		}
		if isSensitiveHostDirectory(root) {
			return fmt.Errorf("media directory %d cannot point to a sensitive system or home directory", index+1)
		}
		if directoriesOverlap(root, download) {
			return errors.New("media directories must be separate from the download directory, not inside it or its parents")
		}
		if directoriesOverlap(root, configuration) {
			return errors.New("media directories must be separate from the configuration directory, not inside it or its parents")
		}
		for _, previous := range roots[:index] {
			if directoriesOverlap(root, previous) {
				return errors.New("media directories must not duplicate or contain each other")
			}
		}
		roots[index] = root
	}
	defaultRoot := ""
	if config.DefaultMediaDirectory != "" {
		defaultRoot, err = resolvedDirectory(config.DefaultMediaDirectory)
		if err != nil || !slices.Contains(roots, defaultRoot) {
			return errors.New("default media directory must be one of the configured media locations")
		}
	} else if len(roots) != 0 {
		defaultRoot = roots[0]
	}
	config.MediaDirectories = slices.Clone(config.MediaDirectories)
	for index, root := range roots {
		name := strings.TrimSpace(config.MediaDirectories[index].Name)
		if name == "" {
			name = filepath.Base(root)
		}
		if len(name) > 240 {
			return errors.New("media location name is too long")
		}
		config.MediaDirectories[index] = engine.MediaDirectory{Name: name, Path: root}
		if err := os.MkdirAll(root, 0o700); err != nil {
			return fmt.Errorf("create media directory %d: %w", index+1, err)
		}
		if root == defaultRoot {
			if err := probeWritableDirectory(root); err != nil {
				return fmt.Errorf("the default media directory must be writable: %w", err)
			}
		} else {
			directory, err := os.Open(root)
			if err != nil {
				return fmt.Errorf("open media directory %d: %w", index+1, err)
			}
			_, err = directory.Readdirnames(1)
			directory.Close()
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("read media directory %d: %w", index+1, err)
			}
		}
	}
	config.DefaultMediaDirectory = defaultRoot
	return nil
}

func (s *Server) mediaDirectoryAvailable(directory string) bool {
	config := s.engine.Config()
	return directory == config.DownloadDirectory || slices.Contains(config.MediaRoots(), directory)
}

func (s *Server) mediaFileReady(directory, name string) bool {
	return directory != s.engine.Config().DownloadDirectory || s.downloadReady(name)
}

func (s *Server) mediaReference(directory, name string) string {
	if directory == s.engine.Config().DownloadDirectory {
		return name
	}
	return filepath.Join(directory, filepath.FromSlash(name))
}

func (s *Server) serveMediaEmptyParent(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodDelete {
		methodError(w, "DELETE")
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mediaLibrary.mu.Lock()
	item, exists := s.mediaLibrary.items[id]
	s.mediaLibrary.mu.Unlock()
	parent := path.Dir(item.DeletePath)
	if !exists || item.DeleteState != "deleted" || !validDownloadPath(parent) {
		http.NotFound(w, r)
		return
	}
	if !s.mediaDirectoryAvailable(item.DownloadDirectory) {
		http.Error(w, "Media directory is no longer configured", http.StatusConflict)
		return
	}
	root, err := openDownloadRoot(item.DownloadDirectory, parent)
	if err == nil {
		info, statErr := root.Stat(parent)
		if statErr != nil {
			err = statErr
		} else if !info.IsDir() {
			err = errNotFolder
		} else {
			err = root.Remove(parent)
		}
		root.Close()
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EEXIST), errors.Is(err, errNotFolder):
		http.Error(w, errFolderNotEmpty.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, "Unable to delete empty media folder", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
