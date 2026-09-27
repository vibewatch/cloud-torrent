package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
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
	if len(assets) < 5 {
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
