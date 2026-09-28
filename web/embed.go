package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed assets/*
var staticFiles embed.FS

var hashedAsset = regexp.MustCompile(`^app/.+-[A-Za-z0-9_-]{8}\.(js|css|woff2)$`)

var staticHandler = sync.OnceValue(func() http.Handler {
	assets, err := fs.Sub(staticFiles, "assets")
	if err != nil {
		panic(err)
	}
	return &assetServer{assets: assets, files: http.FileServer(http.FS(assets))}
})

// FileSystemHandler serves the frontend embedded in the application binary.
func FileSystemHandler() http.Handler {
	return staticHandler()
}

type assetServer struct {
	assets fs.FS
	files  http.Handler
	cache  sync.Map
}

type assetEncoding struct {
	etag        string
	gzipETag    string
	contentType string
	compressed  []byte
}

func (s *assetServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || strings.HasSuffix(r.URL.Path, "/index.html") ||
		r.URL.Path != "/" && strings.HasSuffix(r.URL.Path, "/") {
		s.files.ServeHTTP(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	cached, ok := s.cache.Load(name)
	if !ok {
		info, err := fs.Stat(s.assets, name)
		if err != nil || !info.Mode().IsRegular() {
			s.files.ServeHTTP(w, r)
			return
		}
		// Only existing embedded files enter the cache, and concurrent first requests share the work.
		cached, _ = s.cache.LoadOrStore(name, sync.OnceValues(func() (*assetEncoding, error) {
			return s.encode(name)
		}))
	}
	asset, err := cached.(func() (*assetEncoding, error))()
	if err != nil {
		log.Printf("Prepare embedded asset %s: %v", name, err)
		http.Error(w, "Unable to load application asset", http.StatusInternalServerError)
		return
	}
	if hashedAsset.MatchString(name) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("ETag", asset.etag)
	if len(asset.compressed) > 0 {
		w.Header().Add("Vary", "Accept-Encoding")
		if acceptsGzip(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Type", asset.contentType)
			w.Header().Set("Content-Length", strconv.Itoa(len(asset.compressed)))
			w.Header().Set("ETag", asset.gzipETag)
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(asset.compressed))
			return
		}
	}
	s.files.ServeHTTP(w, r)
}

func (s *assetServer) encode(name string) (*assetEncoding, error) {
	data, err := fs.ReadFile(s.assets, name)
	if err != nil {
		return nil, err
	}
	asset := &assetEncoding{etag: fmt.Sprintf(`"%x"`, sha256.Sum256(data))}
	extension := path.Ext(name)
	switch extension {
	case ".js", ".css", ".html", ".svg", ".json":
		if len(data) < 1024 {
			return asset, nil
		}
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		if _, err := writer.Write(data); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		if compressed.Len() < len(data) {
			asset.compressed = compressed.Bytes()
			asset.gzipETag = fmt.Sprintf(`"%x"`, sha256.Sum256(asset.compressed))
			asset.contentType = mime.TypeByExtension(extension)
		}
	}
	return asset, nil
}

func acceptsGzip(header string) bool {
	gzipQuality, wildcardQuality := -1.0, -1.0
	for _, entry := range strings.Split(header, ",") {
		parts := strings.Split(entry, ";")
		encoding := strings.ToLower(strings.TrimSpace(parts[0]))
		if encoding != "gzip" && encoding != "*" {
			continue
		}
		quality := 1.0
		for _, parameter := range parts[1:] {
			key, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
			if strings.EqualFold(strings.TrimSpace(key), "q") {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if !found || err != nil || !(parsed >= 0 && parsed <= 1) {
					quality = 0
				} else {
					quality = parsed
				}
			}
		}
		if encoding == "gzip" {
			gzipQuality = max(gzipQuality, quality)
		} else {
			wildcardQuality = max(wildcardQuality, quality)
		}
	}
	return gzipQuality > 0 || gzipQuality < 0 && wildcardQuality > 0
}
