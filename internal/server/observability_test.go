package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/web"
)

func observedServer() (*Server, *bytes.Buffer) {
	output := new(bytes.Buffer)
	return &Server{Log: true, eventLog: slog.New(slog.NewJSONHandler(output, nil))}, output
}

func TestHTTPTraceContextAndSanitizedLogs(t *testing.T) {
	s, logs := observedServer()
	incoming := "00-" + strings.Repeat("a", 32) + "-" + strings.Repeat("b", 16) + "-00"
	handler := s.observeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trace := r.Context().Value(traceKey{}).(traceContext)
		if trace.requestID != w.Header().Get("X-Request-ID") || trace.parentID != strings.Repeat("b", 16) {
			t.Fatalf("incorrect request context: %+v", trace)
		}
		ctx, finish := startOperation(context.WithoutCancel(r.Context()), "test.operation")
		child := ctx.Value(traceKey{}).(traceContext)
		if child.traceID != trace.traceID || child.parentID != trace.spanID || child.requestID != trace.requestID || child.spanID == trace.spanID {
			t.Fatal("background operation lost parent correlation")
		}
		finish(errors.New("private-error"))
		http.Error(w, "private-body", 502)
	}))
	ids := make(map[string]bool)
	for range 2 {
		r := httptest.NewRequest("GET", "/download/private-filename?magnet=private-query", nil)
		r.SetBasicAuth("private-user", "private-password")
		r.Header.Set("X-Request-ID", "private-forged-id")
		r.Header.Set("traceparent", incoming)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		id := w.Header().Get("X-Request-ID")
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) || ids[id] {
			t.Fatalf("invalid or reused server request ID %q", id)
		}
		ids[id] = true
		if !strings.HasPrefix(w.Header().Get("traceparent"), "00-"+strings.Repeat("a", 32)+"-") ||
			!strings.HasSuffix(w.Header().Get("traceparent"), "-00") {
			t.Fatal("valid incoming context or sampling flag lost")
		}
	}
	if strings.Contains(logs.String(), "private-") || !strings.Contains(logs.String(), "/download/{resource}") {
		t.Fatalf("unsafe or missing route template: %s", logs)
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("not structured JSON: %s", line)
		}
	}
	if s.requests.total.Load() != 2 || s.requests.active.Load() != 0 || s.requests.failed.Load() != 2 {
		t.Fatal("incorrect request metrics")
	}
}

func TestHTTPInvalidTraceContext(t *testing.T) {
	for _, incoming := range []string{"", "private-context", "00-" + strings.Repeat("0", 32) + "-123456789abcdef0-01",
		"00-" + strings.Repeat("a", 32) + "-" + strings.Repeat("0", 16) + "-01",
		"01-" + strings.Repeat("a", 32) + "-123456789abcdef0-01",
		"00-" + strings.Repeat("A", 32) + "-123456789abcdef0-01"} {
		t.Run(incoming, func(t *testing.T) {
			s, _ := observedServer()
			r := httptest.NewRequest("GET", "/healthz", nil)
			r.Header.Set("traceparent", incoming)
			w := httptest.NewRecorder()
			s.handler().ServeHTTP(w, r)
			if !traceparentPattern.MatchString(w.Header().Get("traceparent")) || w.Header().Get("traceparent") == incoming {
				t.Fatal("invalid context was not replaced")
			}
		})
	}
}

func TestHTTPPanicBoundary(t *testing.T) {
	for _, committed := range []bool{false, true} {
		s, logs := observedServer()
		w := httptest.NewRecorder()
		var failure any
		func() {
			defer func() { failure = recover() }()
			s.observeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if committed {
					w.Write([]byte("prefix"))
				} else {
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Content-Length", "12345")
					w.Header().Set("Cache-Control", "public, max-age=31536000")
				}
				panic("private-panic")
			})).ServeHTTP(w, httptest.NewRequest("GET", "/api/state", nil))
		}()
		if committed {
			if failure != http.ErrAbortHandler || w.Body.String() != "prefix" {
				t.Fatalf("committed stream was not aborted cleanly: %v %s", failure, w.Body)
			}
		} else if failure != nil || w.Code != 500 || w.Body.String() != "Internal server error\n" ||
			w.Header().Get("Content-Encoding") != "" || w.Header().Get("Content-Length") != "" ||
			w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unsafe panic response: %v %d %v %s", failure, w.Code, w.Header(), w.Body)
		}
		if strings.Contains(logs.String(), "private-panic") || s.requests.panics.Load() != 1 || s.requests.failed.Load() != 1 || s.requests.active.Load() != 0 {
			t.Fatal("panic logging or accounting failed")
		}
	}
}

func TestHTTPAbortedStreamAndConcurrentRequests(t *testing.T) {
	s, _ := observedServer()
	server := httptest.NewUnstartedServer(s.observeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/abort" {
			w.Write([]byte("partial"))
			http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(204)
	})))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.Start()
	defer server.Close()
	response, err := server.Client().Get(server.URL + "/abort")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if string(body) != "partial" || err == nil {
		t.Fatalf("stream silently succeeded after abort: %q %v", body, err)
	}
	var group sync.WaitGroup
	for range 25 {
		group.Go(func() {
			response, err := server.Client().Get(server.URL + "/healthz")
			if err != nil {
				t.Error(err)
				return
			}
			response.Body.Close()
		})
	}
	group.Wait()
	if s.requests.total.Load() != 26 || s.requests.active.Load() != 0 || s.requests.panics.Load() != 0 {
		t.Fatal("abort or concurrent accounting failed")
	}
}

type controlledResponse struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
	headers   []int
	readFrom  bool
}

func (w *controlledResponse) WriteHeader(status int) {
	w.headers = append(w.headers, status)
	if status >= 200 {
		w.ResponseRecorder.WriteHeader(status)
	}
}
func (w *controlledResponse) SetReadDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}
func (w *controlledResponse) ReadFrom(r io.Reader) (int64, error) {
	w.readFrom = true
	return w.Body.ReadFrom(r)
}

func TestHTTPResponseControllerAndAccounting(t *testing.T) {
	target := &controlledResponse{ResponseRecorder: httptest.NewRecorder()}
	w := &observedResponse{ResponseWriter: target}
	w.WriteHeader(103)
	w.WriteHeader(200)
	w.WriteHeader(500)
	n, err := w.ReadFrom(strings.NewReader("stream"))
	if err != nil || n != 6 || w.bytes != 6 || w.status != 200 || !target.readFrom ||
		len(target.headers) != 2 || target.headers[0] != 103 || target.headers[1] != 200 {
		t.Fatal("informational response or streaming accounting failed")
	}
	if err := http.NewResponseController(w).Flush(); err != nil || !target.Flushed {
		t.Fatal("flush was not forwarded")
	}
	s, _ := observedServer()
	target = &controlledResponse{ResponseRecorder: httptest.NewRecorder()}
	s.observeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	})).ServeHTTP(target, httptest.NewRequest("POST", "/api/acquisitions", strings.NewReader("{}")))
	if len(target.deadlines) != 2 || time.Until(target.deadlines[0]) < 29*time.Second || !target.deadlines[1].IsZero() {
		t.Fatal("body deadline was not applied and reset through ResponseController")
	}
	fallback := &observedResponse{ResponseWriter: httptest.NewRecorder()}
	if n, err := fallback.ReadFrom(strings.NewReader("fallback")); err != nil || n != 8 || fallback.bytes != 8 {
		t.Fatal("ReadFrom fallback lost accounting")
	}
}

func TestHTTPMiddlewarePreservesEmbeddedAssetContracts(t *testing.T) {
	s, _ := observedServer()
	s.static = web.FileSystemHandler()
	handler := s.handler()
	index := httptest.NewRecorder()
	handler.ServeHTTP(index, httptest.NewRequest("GET", "/", nil))
	match := regexp.MustCompile(`src="(/app/[^"]+\.js)"`).FindStringSubmatch(index.Body.String())
	if len(match) < 2 {
		t.Fatalf("missing embedded app script in index: %s", index.Body.String())
	}
	assetPath := match[1]
	get := func(method string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, assetPath, nil)
		for name, value := range headers {
			r.Header.Set(name, value)
		}

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	gzip := get("GET", map[string]string{"Accept-Encoding": "gzip"})
	if gzip.Code != 200 || gzip.Header().Get("Content-Encoding") != "gzip" || gzip.Body.Len() < 1000 {
		t.Fatal("compressed asset delivery failed")
	}
	unchanged := get("GET", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": gzip.Header().Get("ETag")})
	head := get("HEAD", map[string]string{"Accept-Encoding": "gzip"})
	partial := get("GET", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-9"})
	if unchanged.Code != 304 || unchanged.Body.Len() != 0 || head.Code != 200 || head.Body.Len() != 0 ||
		head.Header().Get("Content-Length") != gzip.Header().Get("Content-Length") ||
		partial.Code != 206 || !bytes.Equal(partial.Body.Bytes(), gzip.Body.Bytes()[:10]) {
		t.Fatal("conditional, HEAD, or range response changed")
	}
}

func TestOperationOutcomes(t *testing.T) {
	for _, outcome := range []string{"ok", "error", "canceled", "timeout"} {
		t.Run(outcome, func(t *testing.T) {
			s, output := observedServer()
			ctx := context.Background()
			var failure error
			switch outcome {
			case "error":
				failure = errors.New("private-error")
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "timeout":
				failure = context.DeadlineExceeded
			}
			_, finish := s.operation(ctx, "test.operation")
			finish(failure)
			if !strings.Contains(output.String(), `"outcome":"`+outcome+`"`) || strings.Contains(output.String(), "private-error") {
				t.Fatalf("wrong operation result: %s", output)
			}
		})
	}
}

func TestMediaFailureTraceRetainsRequestCorrelation(t *testing.T) {
	s, output := observedServer()
	ctx := context.WithValue(context.Background(), traceKey{}, traceContext{
		requestID: strings.Repeat("a", 32), traceID: strings.Repeat("b", 32),
		spanID: strings.Repeat("c", 16), logger: s.eventLog,
	})
	ctx, cancel := context.WithCancel(ctx)
	job := &mediaJob{ID: randomID(), Status: "starting", cancel: cancel, done: make(chan struct{})}
	m := &mediaManager{ffmpeg: filepath.Join(t.TempDir(), "missing-ffmpeg"), jobs: map[string]*mediaJob{job.ID: job}}
	m.run(ctx, job, "", nil, nil)
	if job.Status != "failed" {
		t.Fatal("expected conversion launch failure")
	}
	for _, value := range []string{`"operation":"media.convert"`, `"outcome":"error"`,
		`"request_id":"` + strings.Repeat("a", 32) + `"`, `"parent_span_id":"` + strings.Repeat("c", 16) + `"`} {
		if !strings.Contains(output.String(), value) {
			t.Fatalf("missing %s in conversion trace: %s", value, output)
		}
	}
}

func TestPreviewFailureTraceAndState(t *testing.T) {
	s, m := testMediaLibrary(t)
	logger, output := observedServer()
	s.eventLog = logger.eventLog
	id := randomID()
	m.items[id] = mediaLibraryItem{ID: id, Path: "missing.mp4", DeleteState: "active", ContentState: "ready", PreviewState: "pending"}
	m.generatePreviews(context.Background(), id)
	if m.items[id].PreviewState != "error" || !strings.Contains(output.String(), `"operation":"preview.generate"`) ||
		!strings.Contains(output.String(), `"outcome":"error"`) || !strings.Contains(output.String(), `"item_id":"`+id+`"`) {
		t.Fatalf("preview failure did not update state and trace: %s", output)
	}
}

func TestHTTPInvalidStatusPanicsBeforeCommit(t *testing.T) {
	s, _ := observedServer()
	w := httptest.NewRecorder()
	s.observeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(42)
	})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 500 || s.requests.panics.Load() != 1 {
		t.Fatal("invalid status did not produce a safe pre-commit error")
	}
}

func TestHTTPCancellationLogsWithoutAccessLogging(t *testing.T) {
	s, output := observedServer()
	s.Log = false
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	s.observeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).
		ServeHTTP(w, httptest.NewRequest("GET", "/", nil).WithContext(ctx))
	if !strings.Contains(output.String(), `"outcome":"aborted"`) || s.requests.active.Load() != 0 || s.requests.panics.Load() != 0 {
		t.Fatalf("client cancellation lost without access logs: %s", output)
	}
}
