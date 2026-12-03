package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	moviePosterCacheTTL = 30 * 24 * time.Hour
	maxPosterFallbacks  = 512
)

type moviePosterCacheMeta struct {
	ContentType string    `json:"contentType"`
	Source      string    `json:"source,omitempty"`
	ETag        string    `json:"etag,omitempty"`
	SavedAt     time.Time `json:"savedAt"`
}

func (s *Server) posterCacheDir() string {
	if s.CatalogPath != "" {
		return filepath.Join(filepath.Dir(s.CatalogPath), "poster-cache")
	}
	if s.ConfigPath != "" {
		return filepath.Join(filepath.Dir(s.ConfigPath), "poster-cache")
	}
	return ""
}

func (s *Server) readCachedMoviePoster(key string) ([]byte, http.Header, bool) {
	dir := s.posterCacheDir()
	if dir == "" {
		return nil, nil, false
	}
	sum := sha256.Sum256([]byte(key))
	base := filepath.Join(dir, hex.EncodeToString(sum[:]))
	metaBytes, err := os.ReadFile(base + ".json")
	if err != nil {
		return nil, nil, false
	}
	var meta moviePosterCacheMeta
	if json.Unmarshal(metaBytes, &meta) != nil || meta.ContentType == "" ||
		meta.SavedAt.IsZero() || time.Since(meta.SavedAt) > moviePosterCacheTTL {
		return nil, nil, false
	}
	data, err := os.ReadFile(base + ".img")
	if err != nil || len(data) == 0 || len(data) > maxMoviePoster {
		return nil, nil, false
	}
	headers := make(http.Header)
	headers.Set("Content-Type", meta.ContentType)
	if meta.Source != "" {
		headers.Set("X-Poster-Source", meta.Source)
	}
	if meta.ETag != "" {
		headers.Set("ETag", meta.ETag)
	}
	return data, headers, true
}

func (s *Server) writeCachedMoviePoster(key string, data []byte, headers http.Header) {
	dir := s.posterCacheDir()
	if dir == "" || len(data) == 0 || len(data) > maxMoviePoster {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	sum := sha256.Sum256([]byte(key))
	base := filepath.Join(dir, hex.EncodeToString(sum[:]))
	meta := moviePosterCacheMeta{
		ContentType: headers.Get("Content-Type"),
		Source:      headers.Get("X-Poster-Source"),
		ETag:        headers.Get("ETag"),
		SavedAt:     time.Now().UTC(),
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return
	}
	if err := writePrivateFileAtomic(base+".img", data); err != nil {
		return
	}
	_ = writePrivateFileAtomic(base+".json", metaBytes)
}

type moviePosterSource struct {
	url  string
	name string
}

type moviePosterFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	data    []byte
	headers http.Header
	err     error
}

func (s *Server) fetchMoviePoster(ctx context.Context, id, kind, primary string) ([]byte, http.Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	imdb, _, _ := strings.Cut(id, ":")
	key := kind + ":" + imdb + ":" + primary

	s.posterMu.Lock()
	flight, exists := s.posterFlights[key]
	if exists {
		flight.waiters++
		s.posterMu.Unlock()
	} else {
		flightCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		flight = &moviePosterFlight{done: make(chan struct{}), cancel: cancel, waiters: 1}
		if s.posterFlights == nil {
			s.posterFlights = make(map[string]*moviePosterFlight)
		}
		s.posterFlights[key] = flight
		s.posterMu.Unlock()
		go func() {
			defer cancel()
			defer func() {
				s.posterMu.Lock()
				if s.posterFlights[key] == flight {
					delete(s.posterFlights, key)
				}
				s.posterMu.Unlock()
				close(flight.done)
			}()
			flight.data, flight.headers, flight.err = s.loadMoviePoster(flightCtx, key, imdb, kind, primary)
		}()
	}

	select {
	case <-flight.done:
		if flight.err != nil {
			return nil, nil, flight.err
		}
		return flight.data, flight.headers.Clone(), nil
	case <-ctx.Done():
		s.posterMu.Lock()
		flight.waiters--
		if flight.waiters == 0 {
			if s.posterFlights[key] == flight {
				delete(s.posterFlights, key)
			}
			flight.cancel()
		}
		s.posterMu.Unlock()
		return nil, nil, ctx.Err()
	}
}

func (s *Server) loadMoviePoster(ctx context.Context, key, imdb, kind, primary string) ([]byte, http.Header, error) {
	if data, headers, ok := s.readCachedMoviePoster(key); ok {
		return data, headers, nil
	}
	s.posterMu.Lock()
	cached, ok := s.posterFallbacks[key]
	s.posterMu.Unlock()
	if ok {
		data, headers, err := s.fetchPosterImage(ctx, cached.url)
		if err == nil {
			headers.Set("X-Poster-Source", cached.name)
			s.writeCachedMoviePoster(key, data, headers)
			return data, headers, nil
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		s.posterMu.Lock()
		delete(s.posterFallbacks, key)
		s.posterMu.Unlock()
	}
	primaryContext, cancel := context.WithTimeout(ctx, 3*time.Second)
	data, headers, primaryErr := s.fetchPosterImage(primaryContext, primary)
	cancel()
	if primaryErr == nil {
		s.writeCachedMoviePoster(key, data, headers)
		return data, headers, nil
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	fallback, err := s.lookupPosterFallback(ctx, imdb, kind)
	if err != nil {
		return nil, nil, errors.Join(primaryErr, err)
	}
	data, headers, err = s.fetchPosterImage(ctx, fallback.url)
	if err != nil {
		return nil, nil, errors.Join(primaryErr, err)
	}
	s.posterMu.Lock()
	if s.posterFallbacks == nil {
		s.posterFallbacks = make(map[string]moviePosterSource)
	}
	if _, exists := s.posterFallbacks[key]; !exists && len(s.posterFallbacks) >= maxPosterFallbacks {
		for oldKey := range s.posterFallbacks {
			delete(s.posterFallbacks, oldKey)
			break
		}
	}
	s.posterFallbacks[key] = fallback
	s.posterMu.Unlock()
	headers.Set("X-Poster-Source", fallback.name)
	s.writeCachedMoviePoster(key, data, headers)
	log.Printf("Movie poster %q (%s): primary source unavailable; using %s", imdb, kind, fallback.name)
	return data, headers, nil
}

var doubanPosterHosts = []string{
	"img1.doubanio.com", "img2.doubanio.com", "img3.doubanio.com",
	"img4.doubanio.com", "img5.doubanio.com", "img6.doubanio.com",
	"img7.doubanio.com", "img8.doubanio.com", "img9.doubanio.com",
}

func (s *Server) fetchPosterImage(ctx context.Context, address string) ([]byte, http.Header, error) {
	allowedHosts := append([]string{
		"yts.gg", "img.yts.gg", "images.metahub.space", "live.metahub.space", "static.tvmaze.com",
		"image.tmdb.org", "lain.bgm.tv", "m.media-amazon.com",
	}, doubanPosterHosts...)
	data, headers, status, err := s.fetchProviderData(ctx, address, maxMoviePoster, allowedHosts...)
	if err != nil {
		return nil, nil, err
	}
	if status != http.StatusOK {
		return nil, nil, fmt.Errorf("poster returned HTTP %d", status)
	}
	contentType, _, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil || (contentType != "image/jpeg" && contentType != "image/png" &&
		contentType != "image/webp" && contentType != "image/avif") {
		return nil, nil, errors.New("invalid movie poster")
	}
	headers.Set("Content-Type", contentType)
	return data, headers, nil
}

func (s *Server) lookupPosterFallback(ctx context.Context, imdb, kind string) (moviePosterSource, error) {
	if !metadataIMDbID.MatchString(imdb) {
		return moviePosterSource{}, errors.New("poster fallback requires an IMDb identity")
	}
	if kind == "series" {
		data, err := s.fetchProviderBytes(ctx, "https://api.tvmaze.com/lookup/shows?imdb="+url.QueryEscape(imdb),
			maxSearchResponseBytes, "api.tvmaze.com")
		if err != nil {
			return moviePosterSource{}, fmt.Errorf("TVmaze cover lookup: %w", err)
		}
		var show struct {
			Externals struct {
				IMDb string `json:"imdb"`
			} `json:"externals"`
			Image struct {
				Medium string `json:"medium"`
			} `json:"image"`
		}
		if json.Unmarshal(data, &show) == nil && show.Externals.IMDb == imdb &&
			exactProviderURL(show.Image.Medium, "static.tvmaze.com") {
			return moviePosterSource{url: show.Image.Medium, name: "TVmaze"}, nil
		}
		return moviePosterSource{}, errors.New("TVmaze has no matching cover")
	}
	data, err := s.fetchProviderBytes(ctx, ytsAPIBase+"?"+url.Values{
		"query_term": {imdb}, "limit": {"1"},
	}.Encode(), maxSearchResponseBytes, "movies-api.accel.li")
	if err != nil {
		return moviePosterSource{}, fmt.Errorf("YTS cover lookup: %w", err)
	}
	var response struct {
		Status string `json:"status"`
		Data   struct {
			Movies []ytsFeedMovie `json:"movies"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) == nil && response.Status == "ok" {
		for _, movie := range response.Data.Movies {
			if strings.EqualFold(movie.IMDB, imdb) && exactProviderURL(movie.MediumCover, "yts.gg", "img.yts.gg") {
				return moviePosterSource{url: movie.MediumCover, name: "YTS"}, nil
			}
		}
	}
	return moviePosterSource{}, errors.New("YTS has no matching cover")
}
