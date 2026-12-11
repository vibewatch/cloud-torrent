package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func buildTestSubtitleZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUnpackOnlineSubtitleArchiveRanksChineseTracks(t *testing.T) {
	rawZip := buildTestSubtitleZip(t, map[string]string{
		"__MACOSX/._Movie.chs.srt": "garbage",
		"01-English.srt":           "1\n00:00:01,000 --> 00:00:03,000\nEnglish line\n",
		"02-Traditional.cht.srt":   "1\n00:00:01,000 --> 00:00:03,000\n繁體中文\n",
		"03-Movie.chs&eng.ass":     "[Script Info]\nScriptType: v4.00+\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,简体双语字幕\n",
		"04-Movie.chs.forced.srt":  "1\n00:00:01,000 --> 00:00:03,000\nForced\n",
	})
	unpacked, format, err := unpackOnlineSubtitleArchive(rawZip, "srt")
	if err != nil {
		t.Fatalf("unpack failed: %v", err)
	}
	if format != "ass" {
		t.Fatalf("expected bilingual .ass track to win, got format=%q content=%q", format, string(unpacked))
	}
	if !strings.Contains(string(unpacked), "简体双语字幕") {
		t.Fatalf("expected Simplified bilingual content, got %q", string(unpacked))
	}
}

func TestServeOnlineSubtitleSavePersistsUTF8Sidecar(t *testing.T) {
	s := testServer(t)
	dlDir := s.engine.Config().DownloadDirectory
	videoRel := "Sample.Movie.2026.mkv"
	if err := os.WriteFile(filepath.Join(dlDir, videoRel), []byte("fake-mkv"), 0o644); err != nil {
		t.Fatal(err)
	}

	srtBody := "1\r\n00:00:01,000 --> 00:00:04,000\r\n你好世界\r\n"
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(srtBody)),
			Request:    r,
		}, nil
	})}
	token := s.registerSubtitleDownloadToken("https://dl.opensubtitles.org/sub/12345.srt", "srt", "dl.opensubtitles.org")

	saveOnce := func() (int, string, string) {
		payload := `{"id":"` + token + `","path":"` + videoRel + `","langCode":"zh-CN"}`
		req := httptest.NewRequest(http.MethodPost, "/api/subtitles/save", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		s.serveSubtitlesAPI(rec, req, "save")
		var resp struct {
			SavedPath string `json:"savedPath"`
			FileName  string `json:"fileName"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return rec.Code, resp.SavedPath, resp.FileName
	}

	code1, saved1, name1 := saveOnce()
	if code1 != http.StatusOK || name1 != "Sample.Movie.2026.zh-CN.srt" {
		t.Fatalf("first save failed: code=%d saved=%q name=%q", code1, saved1, name1)
	}
	disk1, err := os.ReadFile(filepath.Join(dlDir, saved1))
	if err != nil || !strings.Contains(string(disk1), "你好世界") || strings.Contains(string(disk1), "\r\n") {
		t.Fatalf("saved sidecar content unexpected: err=%v content=%q", err, string(disk1))
	}

	// Second save must not clobber existing sidecar; should increment to .2.srt.
	code2, saved2, name2 := saveOnce()
	if code2 != http.StatusOK || name2 != "Sample.Movie.2026.zh-CN.2.srt" || saved2 == saved1 {
		t.Fatalf("second save should allocate unique filename: code=%d saved=%q name=%q", code2, saved2, name2)
	}
}

func TestOutboundProxyValidationMaskingAndSave(t *testing.T) {
	if _, err := validateOutboundProxyURL("ftp://127.0.0.1:21"); err == nil {
		t.Fatal("expected ftp scheme to be rejected")
	}
	if _, err := validateOutboundProxyURL("http://proxy.local/path"); err == nil {
		t.Fatal("expected proxy URL with path/missing port to be rejected")
	}
	clean, err := validateOutboundProxyURL("SOCKS5H://alice:s3cr3t@127.0.0.1:1080")
	if err != nil || clean != "socks5h://alice:s3cr3t@127.0.0.1:1080" {
		t.Fatalf("expected valid socks5h URL, got clean=%q err=%v", clean, err)
	}
	masked := maskOutboundProxyPreview(clean)
	if strings.Contains(masked, "s3cr3t") || !strings.Contains(masked, "alice:") || !strings.Contains(masked, "127.0.0.1:1080") {
		t.Fatalf("expected password to be masked, got %q", masked)
	}

	s := testServer(t)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/integrations", strings.NewReader(body))
		rec := httptest.NewRecorder()
		s.serveIntegrations(rec, req)
		return rec
	}

	if rec := post(`{"outboundProxy":"socks5h://bob:pass123@127.0.0.1:1080"}`); rec.Code != http.StatusOK {
		t.Fatalf("save outboundProxy failed: %d %s", rec.Code, rec.Body.String())
	} else if strings.Contains(rec.Body.String(), "pass123") || !strings.Contains(rec.Body.String(), "127.0.0.1:1080") {
		t.Fatalf("response leaked password or omitted preview: %s", rec.Body.String())
	}

	if rec := post(`{"clearOutboundProxy":true}`); rec.Code != http.StatusOK {
		t.Fatalf("clear outboundProxy failed: %d %s", rec.Code, rec.Body.String())
	} else if s.effectiveOutboundProxy() != "" {
		t.Fatalf("expected empty outbound proxy after clear, got %q", s.effectiveOutboundProxy())
	}
}

func TestChineseMetadataNegativeCooldownShortCircuitsRepeatedMisses(t *testing.T) {
	s := testServer(t)
	s.CatalogPath = filepath.Join(t.TempDir(), "catalog.json")
	var calls atomic.Int32
	fetch := func(context.Context) (chineseMetadataEntry, error) {
		calls.Add(1)
		return chineseMetadataEntry{}, errors.New("TMDB metadata: provider host cooling down")
	}

	if _, err := s.loadChineseMetadataKey(context.Background(), "tt9999999", fetch); err == nil {
		t.Fatal("expected cooldown error")
	}
	if _, err := s.loadChineseMetadataKey(context.Background(), "tt9999999", fetch); err == nil {
		t.Fatal("expected cached cooldown error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected second request during cooldown to short-circuit, got %d upstream calls", got)
	}

	s.clearChineseMetadataFailures()
	if _, err := s.loadChineseMetadataKey(context.Background(), "tt9999999", fetch); err == nil {
		t.Fatal("expected error after clearing negative cache")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected retry after clearChineseMetadataFailures, got %d calls", got)
	}
}

func TestNotificationWebhookDoesNotFollowRedirects(t *testing.T) {
	s := testServer(t)
	var redirectTargetHit atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "evil.example" {
			redirectTargetHit.Add(1)
		}
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": {"https://evil.example/steal"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    r,
		}, nil
	})}
	err := s.sendGenericWebhook(context.Background(), "https://hooks.example.com/notify", "top-secret", notificationEvent{
		Event: "download.completed",
		Title: "Test",
	})
	if err == nil {
		t.Fatal("expected 302 redirect on webhook POST to return non-2xx error")
	}
	if redirectTargetHit.Load() != 0 {
		t.Fatal("webhook POST followed redirect and leaked signature to redirect target")
	}
}
