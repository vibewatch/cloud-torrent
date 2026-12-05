package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestEmbeddedReactAssets(t *testing.T) {
	handler := FileSystemHandler()
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		return response
	}
	index := get("/")
	if index.Code != http.StatusOK || !strings.Contains(index.Body.String(), `id="root"`) {
		t.Fatalf("missing React entry: %d %s", index.Code, index.Body)
	}
	assets := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(index.Body.String(), -1)
	if len(assets) < 3 {
		t.Fatal("production entry must include local scripts, styles and icon")
	}
	for _, asset := range assets {
		path := asset[1]
		if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.HasPrefix(path, "/src/") {
			t.Errorf("entry references a non-production or external asset: %s", path)
			continue
		}
		response := get(path)
		if response.Code != http.StatusOK || response.Body.Len() == 0 {
			t.Errorf("missing embedded asset %s: %d", path, response.Code)
		}
		if strings.HasSuffix(path, ".js") && !strings.Contains(response.Header().Get("Content-Type"), "javascript") {
			t.Errorf("module %s has invalid content type: %s", path, response.Header().Get("Content-Type"))
		}
	}
	for _, path := range []string{"/src/main.tsx", "/js/app.js"} {
		if response := get(path); response.Code != http.StatusNotFound {
			t.Errorf("obsolete or uncompiled frontend %s is exposed: %d", path, response.Code)
		}
	}
}

func staticRequest(method, path string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	FileSystemHandler().ServeHTTP(response, request)
	return response
}

func videoJSAssetPath(t *testing.T) string {
	t.Helper()
	matches, err := fs.Glob(staticFiles, "assets/app/videojs-*.js")
	if err != nil || len(matches) == 0 {
		t.Fatalf("missing embedded Video.js 10 runtime chunk: err=%v matches=%v", err, matches)
	}
	return strings.TrimPrefix(matches[0], "assets")
}

func TestEmbeddedCompressionAndCaching(t *testing.T) {
	index := staticRequest("GET", "/", nil)
	paths := []string{"/", videoJSAssetPath(t), "/app/controls.js"}
	for _, match := range regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(index.Body.String(), -1) {
		paths = append(paths, match[1])
	}
	modules, err := fs.Glob(staticFiles, "assets/app/*.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, module := range modules {
		paths = append(paths, strings.TrimPrefix(module, "assets"))
	}
	var originalBytes, wireBytes int
	seen := make(map[string]bool)
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		t.Run(path, func(t *testing.T) {
			plain := staticRequest("GET", path, nil)
			gzipped := staticRequest("GET", path, map[string]string{"Accept-Encoding": "gzip, br"})
			if plain.Code != 200 || gzipped.Code != 200 || plain.Header().Get("ETag") == "" {
				t.Fatalf("asset unavailable or missing validator: plain=%d gzip=%d headers=%v", plain.Code, gzipped.Code, plain.Header())
			}
			wantCache := "no-cache"
			if hashedAsset.MatchString(strings.TrimPrefix(path, "/")) {
				wantCache = "public, max-age=31536000, immutable"
			}
			if gzipped.Header().Get("Cache-Control") != wantCache {
				t.Fatalf("cache policy: %v, want %s", gzipped.Header(), wantCache)
			}
			if gzipped.Header().Get("Content-Type") != plain.Header().Get("Content-Type") {
				t.Fatalf("encoding changed MIME type: %v vs %v", gzipped.Header(), plain.Header())
			}
			if gzipped.Header().Get("Content-Encoding") == "gzip" {
				reader, err := gzip.NewReader(bytes.NewReader(gzipped.Body.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := io.ReadAll(reader)
				reader.Close()
				if err != nil || !bytes.Equal(decoded, plain.Body.Bytes()) {
					t.Fatalf("compression changed asset: %v", err)
				}
				if gzipped.Body.Len() >= plain.Body.Len() || gzipped.Header().Get("ETag") == plain.Header().Get("ETag") ||
					gzipped.Header().Get("Vary") != "Accept-Encoding" {
					t.Fatalf("invalid encoded representation: plain=%v gzip=%v", plain.Header(), gzipped.Header())
				}
			} else if !bytes.Equal(gzipped.Body.Bytes(), plain.Body.Bytes()) {
				t.Fatal("identity representation changed")
			}
			for _, encoding := range []string{"identity", "gzip"} {
				cached := plain
				if encoding == "gzip" {
					cached = gzipped
				}
				headers := map[string]string{"Accept-Encoding": encoding, "If-None-Match": cached.Header().Get("ETag")}
				revalidated := staticRequest("GET", path, headers)
				if revalidated.Code != http.StatusNotModified || revalidated.Body.Len() != 0 {
					t.Fatalf("unchanged %s asset was retransmitted: %d", encoding, revalidated.Code)
				}
				headers["If-None-Match"] = `"obsolete-version"`
				if changed := staticRequest("GET", path, headers); changed.Code != http.StatusOK {
					t.Fatalf("new version was not served: %d", changed.Code)
				}
				delete(headers, "If-None-Match")
				head := staticRequest("HEAD", path, headers)
				if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(cached.Body.Len()) {
					t.Fatalf("HEAD representation mismatch: %d %v", head.Code, head.Header())
				}
			}
			originalBytes += plain.Body.Len()
			wireBytes += gzipped.Body.Len()
		})
	}
	if wireBytes*2 >= originalBytes {
		t.Fatalf("startup assets must shrink by at least 50%%: %d -> %d bytes", originalBytes, wireBytes)
	}
	t.Logf("Frontend scripts/styles and entry assets: %d -> %d bytes (%.1f%% smaller)", originalBytes, wireBytes, 100*(1-float64(wireBytes)/float64(originalBytes)))
}

func TestGzipNegotiation(t *testing.T) {
	assetPath := videoJSAssetPath(t)
	for header, want := range map[string]bool{
		"": false, "br": false, "gzip": true, "br, gzip;q=0.5": true, "GZip ; q=1": true,
		"gzip;q=0": false, "*;q=1": true, "gzip;q=0, *;q=1": false,
		"gzip;q=0.5, *;q=0": true, "gzip;q=invalid": false, "gzip;q=NaN": false,
		"gzip;q=2": false, "gzip;q=-1": false, "gzip;q": false, "identity": false,
	} {
		t.Run(header, func(t *testing.T) {
			response := staticRequest("GET", assetPath, map[string]string{"Accept-Encoding": header})
			if got := response.Header().Get("Content-Encoding") == "gzip"; got != want {
				t.Fatalf("encoding for %q: got %v, want %v", header, got, want)
			}
			if response.Header().Get("Vary") != "Accept-Encoding" {
				t.Fatal("both representations must vary on Accept-Encoding")
			}
		})
	}
}

func TestEmbeddedRangesAndRedirects(t *testing.T) {
	assetPath := videoJSAssetPath(t)
	for _, encoding := range []string{"identity", "gzip"} {
		full := staticRequest("GET", assetPath, map[string]string{"Accept-Encoding": encoding})
		headers := map[string]string{"Accept-Encoding": encoding, "Range": "bytes=0-99", "If-Range": full.Header().Get("ETag")}
		partial := staticRequest("GET", assetPath, headers)
		if partial.Code != http.StatusPartialContent || !bytes.Equal(partial.Body.Bytes(), full.Body.Bytes()[:100]) {
			t.Fatalf("%s byte range mismatch: %d", encoding, partial.Code)
		}
		headers["If-Range"] = `"old-representation"`
		if stale := staticRequest("GET", assetPath, headers); stale.Code != http.StatusOK || stale.Body.Len() != full.Body.Len() {
			t.Fatal("stale If-Range must receive the complete new representation")
		}
		headers["If-Range"] = full.Header().Get("ETag")
		headers["Range"] = "bytes=99999999-"
		if invalid := staticRequest("GET", assetPath, headers); invalid.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("invalid range: %d", invalid.Code)
		}
	}
	for path, code := range map[string]int{
		"/index.html": 301, "/app": 301, assetPath + "/": 301,
		"/missing.js": 404, "/src/main.tsx": 404,
	} {
		response := staticRequest("GET", path, map[string]string{"Accept-Encoding": "gzip"})
		if response.Code != code || response.Header().Get("Content-Encoding") != "" {
			t.Fatalf("redirect/error behavior for %s: %d %v", path, response.Code, response.Header())
		}
	}
}

func TestEmbeddedCompressionConcurrentFirstRequests(t *testing.T) {
	assetPath := videoJSAssetPath(t)
	assets, err := fs.Sub(staticFiles, "assets")
	if err != nil {
		t.Fatal(err)
	}
	server := &assetServer{assets: assets, files: http.FileServer(http.FS(assets))}
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			request := httptest.NewRequest("GET", assetPath, nil)
			request.Header.Set("Accept-Encoding", "gzip")
			response := httptest.NewRecorder()
			server.ServeHTTP(response, request)
			if response.Code != 200 || response.Header().Get("Content-Encoding") != "gzip" {
				t.Errorf("concurrent compression failed: %d", response.Code)
			}
		})
	}
	workers.Wait()
}
