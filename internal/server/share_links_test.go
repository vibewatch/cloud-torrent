package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShareLinksLifecycleAndIsolation(t *testing.T) {
	srv, m := testMediaLibrary(t)
	srv.Auth = "admin:secret123"
	handler := srv.handler()

	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	movieDir := filepath.Join(library, "Movies")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatal(err)
	}
	videoBytes := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if err := os.WriteFile(filepath.Join(movieDir, "Demo.2025.mp4"), videoBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "Demo.2025.zh.srt"), []byte("1\n00:00:01,000 --> 00:00:03,000\n你好世界\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	items := discoverMedia(t, m)
	if len(items) == 0 {
		t.Fatal("expected discovered media item")
	}
	itemID := items[0].ID

	// 1. Unauthenticated private API must still be rejected.
	recUnauth := httptest.NewRecorder()
	handler.ServeHTTP(recUnauth, httptest.NewRequest(http.MethodGet, "/api/media/shares", nil))
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/media/shares = %d, want 401", recUnauth.Code)
	}

	// 2. Create share link with maxViews=2.
	body := bytes.NewBufferString(`{"itemId":"` + itemID + `","ttlSeconds":3600,"maxViews":2}`)
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/media/share", body)
	reqCreate.SetBasicAuth("admin", "secret123")
	recCreate := httptest.NewRecorder()
	handler.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusOK {
		t.Fatalf("POST /api/media/share status = %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created struct {
		Share      mediaShareLink `json:"share"`
		SharePath  string         `json:"sharePath"`
		StreamPath string         `json:"streamPath"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode share response: %v", err)
	}
	if created.Share.Token == "" || !strings.HasPrefix(created.SharePath, "/share/") {
		t.Fatalf("unexpected share response: %+v", created)
	}

	// 3. Public share HTML page works without Basic Auth and contains <video> + <track>.
	recPage := httptest.NewRecorder()
	handler.ServeHTTP(recPage, httptest.NewRequest(http.MethodGet, created.SharePath, nil))
	if recPage.Code != http.StatusOK || !strings.Contains(recPage.Body.String(), "<video") || !strings.Contains(recPage.Body.String(), "Demo.2025.zh.srt") {
		t.Fatalf("public share page failed: status=%d body=%s", recPage.Code, recPage.Body.String())
	}

	// 4. Public /api/share/{token}/info returns metadata + sidecars without leaking paths.
	recInfo := httptest.NewRecorder()
	handler.ServeHTTP(recInfo, httptest.NewRequest(http.MethodGet, "/api/share/"+created.Share.Token+"/info", nil))
	if recInfo.Code != http.StatusOK || !strings.Contains(recInfo.Body.String(), "Demo.2025.zh.srt") {
		t.Fatalf("public share info failed: status=%d body=%s", recInfo.Code, recInfo.Body.String())
	}

	// 5. Public sidecar returns VTT and blocks path traversal.
	recSub := httptest.NewRecorder()
	handler.ServeHTTP(recSub, httptest.NewRequest(http.MethodGet, "/api/share/"+created.Share.Token+"/sidecar?name=Demo.2025.zh.srt", nil))
	if recSub.Code != http.StatusOK || !strings.Contains(recSub.Body.String(), "你好世界") {
		t.Fatalf("public sidecar failed: status=%d body=%s", recSub.Code, recSub.Body.String())
	}
	recSubBad := httptest.NewRecorder()
	handler.ServeHTTP(recSubBad, httptest.NewRequest(http.MethodGet, "/api/share/"+created.Share.Token+"/sidecar?name=../etc/passwd", nil))
	if recSubBad.Code != http.StatusBadRequest {
		t.Fatalf("traversal sidecar = %d, want 400", recSubBad.Code)
	}

	// 6. Public stream supports HTTP 206 Partial Content without auth and enforces maxViews=2.
	for i := 1; i <= 2; i++ {
		reqStream := httptest.NewRequest(http.MethodGet, created.StreamPath, nil)
		reqStream.Header.Set("Range", "bytes=0-9")
		recStream := httptest.NewRecorder()
		handler.ServeHTTP(recStream, reqStream)
		if recStream.Code != http.StatusPartialContent || recStream.Body.String() != "0123456789" {
			t.Fatalf("stream view %d = %d body=%q", i, recStream.Code, recStream.Body.String())
		}
	}
	// 3rd view must be blocked because maxViews=2 was reached!
	recOver := httptest.NewRecorder()
	handler.ServeHTTP(recOver, httptest.NewRequest(http.MethodGet, created.StreamPath, nil))
	if recOver.Code != http.StatusNotFound {
		t.Fatalf("stream over maxViews = %d, want 404", recOver.Code)
	}

	// 7. Create another share link, verify persistence & DELETE revocation.
	reqCreate2 := httptest.NewRequest(http.MethodPost, "/api/media/share", bytes.NewBufferString(`{"itemId":"`+itemID+`","ttlSeconds":3600}`))
	reqCreate2.SetBasicAuth("admin", "secret123")
	recCreate2 := httptest.NewRecorder()
	handler.ServeHTTP(recCreate2, reqCreate2)
	var created2 struct {
		Share mediaShareLink `json:"share"`
	}
	_ = json.Unmarshal(recCreate2.Body.Bytes(), &created2)

	reqDel := httptest.NewRequest(http.MethodDelete, "/api/media/shares/"+created2.Share.ID, nil)
	reqDel.SetBasicAuth("admin", "secret123")
	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE share = %d: %s", recDel.Code, recDel.Body.String())
	}
	recAfterDel := httptest.NewRecorder()
	handler.ServeHTTP(recAfterDel, httptest.NewRequest(http.MethodGet, "/share/"+created2.Share.Token, nil))
	if recAfterDel.Code != http.StatusNotFound {
		t.Fatalf("revoked share page = %d, want 404", recAfterDel.Code)
	}

	// 8. Verify expiry check helper.
	expired := mediaShareLink{ExpiresAt: time.Now().Unix() - 5}
	if !expired.isExpired(time.Now().Unix()) {
		t.Fatal("expected expired link to report isExpired=true")
	}
}

func TestTorrentStreamUnknownHash(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/torrents/deadbeef/stream", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown torrent stream = %d, want 404", rec.Code)
	}
}
