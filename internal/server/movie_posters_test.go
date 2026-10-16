package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMoviePosterFallbackAndReuse(t *testing.T) {
	for _, kind := range []string{"movie", "series"} {
		t.Run(kind, func(t *testing.T) {
			s := testServer(t)
			id := "tt0000001"
			release := movieRelease{ID: id, posterURL: "https://images.metahub.space/poster/small/" + id + "/img"}
			s.movies = []movieRelease{release}
			if kind == "series" {
				release.ID += ":4:2"
				s.series = []movieRelease{release}
			}
			primary, lookups, images := 0, 0, 0
			response := func(status int, body, contentType string) *http.Response {
				return &http.Response{StatusCode: status,
					Header: http.Header{"Content-Type": []string{contentType}},
					Body:   io.NopCloser(strings.NewReader(body))}
			}
			s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "images.metahub.space":
					primary++
					return response(http.StatusBadGateway, "offline", "text/plain"), nil
				case "movies-api.accel.li":
					lookups++
					if r.URL.Query().Get("query_term") != id {
						t.Fatalf("incorrect movie lookup: %s", r.URL)
					}
					return response(200, `{"status":"ok","data":{"movies":[{"imdb_code":"tt0000001","medium_cover_image":"https://yts.gg/cover.jpg"}]}}`, "application/json"), nil
				case "yts.gg":
					result := response(http.StatusMovedPermanently, "", "text/plain")
					result.Header.Set("Location", "https://img.yts.gg/cover.jpg")
					return result, nil
				case "api.tvmaze.com":
					if r.URL.Path == "/lookup/shows" {
						lookups++
						if r.URL.Query().Get("imdb") != id {
							t.Fatalf("episode identity was not reduced to its show: %s", r.URL)
						}
						result := response(http.StatusMovedPermanently, "", "text/plain")
						result.Header.Set("Location", "https://api.tvmaze.com/shows/1")
						return result, nil
					}
					return response(200, `{"externals":{"imdb":"tt0000001"},"image":{"medium":"https://static.tvmaze.com/cover.jpg"}}`, "application/json"), nil
				case "img.yts.gg", "static.tvmaze.com":
					images++
					return response(200, "cover fixture", "image/jpeg"), nil
				default:
					return nil, fmt.Errorf("unexpected poster host %q", r.URL.Host)
				}
			})}
			for range 2 {
				w := request(s, http.MethodGet, "/api/movies/poster?id="+release.ID+"&kind="+kind, "")
				source := "YTS"
				if kind == "series" {
					source = "TVmaze"
				}
				if w.Code != 200 || w.Body.String() != "cover fixture" || w.Header().Get("Content-Type") != "image/jpeg" ||
					w.Header().Get("X-Poster-Source") != source || w.Header().Get("Cache-Control") != "public, max-age=86400" {
					t.Fatalf("fallback failed: status=%d headers=%v body=%q", w.Code, w.Header(), w.Body)
				}
			}
			if primary != 1 || lookups != 1 || images != 2 {
				t.Fatalf("working cover source was not reused: primary=%d lookups=%d images=%d", primary, lookups, images)
			}
		})
	}
}

func TestPosterFallbackRejectsWrongIdentityAndUntrustedImageURLs(t *testing.T) {
	for _, kind := range []string{"movie", "series"} {
		for _, invalid := range []string{"identity", "url"} {
			t.Run(kind+"/"+invalid, func(t *testing.T) {
				s := testServer(t)
				id, image := "tt0000001", "https://static.tvmaze.com/cover.jpg"
				if kind == "movie" {
					image = "https://img.yts.gg/cover.jpg"
				}
				if invalid == "identity" {
					id = "tt0000002"
				} else {
					image = "https://127.0.0.1/cover.jpg"
				}
				s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host != "api.tvmaze.com" && r.URL.Host != "movies-api.accel.li" {
						t.Fatalf("lookup escaped the provider allowlist: %s", r.URL)
					}
					var value any = map[string]any{"externals": map[string]string{"imdb": id}, "image": map[string]string{"medium": image}}
					if kind == "movie" {
						value = map[string]any{"status": "ok", "data": map[string]any{"movies": []map[string]string{{
							"imdb_code": id, "medium_cover_image": image,
						}}}}
					}
					data, err := json.Marshal(value)
					if err != nil {
						t.Fatal(err)
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
						Body: io.NopCloser(strings.NewReader(string(data)))}, nil
				})}
				if _, err := s.lookupPosterFallback(context.Background(), "tt0000001", kind); err == nil {
					t.Fatal("accepted an unrelated title or an untrusted image URL")
				}
			})
		}
	}
}

func TestCanceledPosterDoesNotStartFallbackLookup(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("canceled poster requested %s", r.URL)
		return nil, context.Canceled
	})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := s.fetchMoviePoster(ctx, "tt0000001", "movie", "https://images.metahub.space/cover.jpg")
	if err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if len(s.posterFallbacks) != 0 || len(s.providerSlots) != 0 {
		t.Fatal("canceled request retained fallback state or provider capacity")
	}
}

func TestCatalogCollectionLeavesCapacityForInteractivePosters(t *testing.T) {
	s := testServer(t)
	started := make(chan struct{}, maxProviderRequests)
	finish := make(chan struct{})
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), catalogProviderRequest{}, true))
	var workers sync.WaitGroup
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "catalog.example" {
			started <- struct{}{}
			select {
			case <-finish:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/jpeg"}},
			Body: io.NopCloser(strings.NewReader("cover fixture"))}, nil
	})}
	defer func() {
		cancel()
		close(finish)
		workers.Wait()
		if len(s.providerSlots) != 0 || len(s.catalogProviderSlots) != 0 {
			t.Error("provider capacity leaked after collection cancellation")
		}
	}()
	for range maxProviderRequests {
		workers.Go(func() {
			_, _, _, _ = s.fetchProviderData(ctx, "https://catalog.example/feed", 1024, "catalog.example")
		})
	}
	for range maxCatalogProviderRequests {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("catalog requests did not reach their budget")
		}
	}
	foreground, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	data, _, err := s.fetchMoviePoster(foreground, "tt0000001", "movie", "https://images.metahub.space/cover.jpg")
	if err != nil || string(data) != "cover fixture" {
		t.Fatalf("background collection starved an interactive cover: %q %v", data, err)
	}
	if len(s.providerSlots) != maxCatalogProviderRequests || len(s.catalogProviderSlots) != maxCatalogProviderRequests {
		t.Fatal("catalog requests exceeded the reserved background budget")
	}
}
