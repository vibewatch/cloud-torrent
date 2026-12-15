package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"
)

type traceKey struct{}
type traceContext struct {
	requestID, traceID, spanID, parentID string
	flags                                string
	logger                               *slog.Logger
}

type requestMetrics struct {
	total, active, failed, panics, slow atomic.Int64
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, errors.New("log-level must be one of debug, info, warn, error")
	}
}

func newEventLogger(levelStr, formatStr, version string, out io.Writer) (*slog.Logger, slog.Level, error) {
	level, err := parseLogLevel(levelStr)
	if err != nil {
		return nil, slog.LevelInfo, err
	}
	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	switch strings.ToLower(strings.TrimSpace(formatStr)) {
	case "", "json":
		handler = slog.NewJSONHandler(out, opts)
	case "text":
		handler = slog.NewTextHandler(out, opts)
	default:
		return nil, slog.LevelInfo, errors.New("log-format must be json or text")
	}
	attrs := []any{slog.String("service", "cloud-torrent")}
	if version != "" {
		attrs = append(attrs, slog.String("version", version))
	}
	return slog.New(handler).With(attrs...), level, nil
}

// stdLogBridge forwards legacy stdlib log.Printf calls into the unified slog stream
// so production logs never mix unstructured timestamped lines with JSON records.
type stdLogBridge struct {
	logger *slog.Logger
}

func (b *stdLogBridge) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if msg == "" || b.logger == nil {
		return len(p), nil
	}
	level := slog.LevelInfo
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "panic") {
		level = slog.LevelWarn
	}
	b.logger.LogAttrs(context.Background(), level, msg, slog.String("source", "runtime"))
	return len(p), nil
}

var traceparentPattern = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$`)

func childTrace(ctx context.Context) traceContext {
	parent, _ := ctx.Value(traceKey{}).(traceContext)
	child := traceContext{requestID: parent.requestID, traceID: parent.traceID, parentID: parent.spanID,
		spanID: randomID()[:16], flags: parent.flags, logger: parent.logger}
	if child.traceID == "" {
		child.traceID = randomID()
	}
	if child.logger == nil {
		child.logger = slog.Default()
	}
	if child.flags == "" {
		child.flags = "01"
	}
	return child
}

func (trace traceContext) attributes() []slog.Attr {
	return []slog.Attr{slog.String("request_id", trace.requestID), slog.String("trace_id", trace.traceID),
		slog.String("span_id", trace.spanID), slog.String("parent_span_id", trace.parentID)}
}

func startOperation(ctx context.Context, operation string, attributes ...slog.Attr) (context.Context, func(error)) {
	trace := childTrace(ctx)
	ctx = context.WithValue(ctx, traceKey{}, trace)
	attributes = append(trace.attributes(), append([]slog.Attr{slog.String("operation", operation)}, attributes...)...)
	started := time.Now()
	trace.logger.LogAttrs(ctx, slog.LevelInfo, "operation_started", attributes...)
	return ctx, func(err error) {
		outcome, level := "ok", slog.LevelInfo
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			outcome, level = "timeout", slog.LevelError
		} else if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			outcome = "canceled"
		} else if err != nil {
			outcome, level = "error", slog.LevelError
		}
		trace.logger.LogAttrs(ctx, level, "operation_finished",
			append(attributes, slog.String("outcome", outcome), slog.Int64("duration_ms", time.Since(started).Milliseconds()))...)
	}
}

func (s *Server) operation(ctx context.Context, name string, attributes ...slog.Attr) (context.Context, func(error)) {
	if s.eventLog != nil {
		parent, _ := ctx.Value(traceKey{}).(traceContext)
		parent.logger = s.eventLog
		ctx = context.WithValue(ctx, traceKey{}, parent)
	}
	return startOperation(ctx, name, attributes...)
}

type observedResponse struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *observedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *observedResponse) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.ResponseWriter.WriteHeader(status)
	if status >= 200 || status == http.StatusSwitchingProtocols {
		w.status = status
	}
}
func (w *observedResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(data)
	w.bytes += int64(n)
	return n, err
}
func (w *observedResponse) ReadFrom(reader io.Reader) (int64, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if target, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err := target.ReadFrom(reader)
		w.bytes += n
		return n, err
	}
	return io.Copy(struct{ io.Writer }{w}, reader)
}
func (w *observedResponse) FlushError() error {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}
func (w *observedResponse) Flush() { _ = w.FlushError() }

func (s *Server) observeHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trace := childTrace(r.Context())
		trace.requestID = randomID()
		if s.eventLog != nil {
			trace.logger = s.eventLog
		}
		if parts := traceparentPattern.FindStringSubmatch(r.Header.Get("traceparent")); len(r.Header.Values("traceparent")) == 1 && len(parts) == 4 &&
			parts[1] != strings.Repeat("0", 32) && parts[2] != strings.Repeat("0", 16) {
			trace.traceID, trace.parentID, trace.flags = parts[1], parts[2], parts[3]
		}
		r = r.WithContext(context.WithValue(r.Context(), traceKey{}, trace))
		w.Header().Set("X-Request-ID", trace.requestID)
		w.Header().Set("Traceparent", "00-"+trace.traceID+"-"+trace.spanID+"-"+trace.flags)
		response := &observedResponse{ResponseWriter: w}
		started := time.Now()
		s.requests.total.Add(1)
		s.requests.active.Add(1)
		defer func() {
			failure := recover()
			aborted := failure == http.ErrAbortHandler
			panicked := failure != nil && !aborted
			if panicked {
				s.requests.panics.Add(1)
				trace.logger.LogAttrs(r.Context(), slog.LevelError, "http_panic",
					append(trace.attributes(), slog.String("route", requestRoute(r.URL.Path)), slog.String("stack", string(debug.Stack())))...)
				if response.status == 0 {
					for _, header := range []string{"Content-Encoding", "Content-Length", "Content-Range", "Content-Disposition", "ETag", "Last-Modified"} {
						w.Header().Del(header)
					}
					w.Header().Set("Cache-Control", "no-store")
					http.Error(response, "Internal server error", http.StatusInternalServerError)
				} else {
					aborted = true
				}
			}
			status := response.status
			if status == 0 && !aborted {
				status = http.StatusOK
			}
			failed := status >= 500 || panicked
			if failed {
				s.requests.failed.Add(1)
			}
			s.requests.active.Add(-1)
			outcome := "ok"
			if status >= 400 {
				outcome = "error"
			}
			elapsed := time.Since(started)
			route := requestRoute(r.URL.Path)
			interrupted := aborted || r.Context().Err() != nil
			if interrupted {
				outcome = "aborted"
			}
			s.metrics.observeHTTP(r.Method, route, status, response.bytes, elapsed, interrupted)
			slow := elapsed >= slowHTTPRequestThreshold && !isStreamingOrLongRoute(route) && !interrupted
			if slow {
				s.requests.slow.Add(1)
				trace.logger.LogAttrs(r.Context(), slog.LevelWarn, "slow_http_request", append(trace.attributes(),
					slog.String("method", r.Method), slog.String("route", route), slog.Int("status", status),
					slog.Int64("duration_ms", elapsed.Milliseconds()), slog.Int64("bytes", response.bytes))...)
			}
			if s.Log || status >= 400 || panicked || interrupted {
				level := slog.LevelInfo
				if failed {
					level = slog.LevelError
				} else if status >= 400 || interrupted {
					level = slog.LevelWarn
				}
				trace.logger.LogAttrs(r.Context(), level, "http_request", append(trace.attributes(),
					slog.String("method", r.Method), slog.String("route", route), slog.Int("status", status),
					slog.String("outcome", outcome), slog.Int64("bytes", response.bytes),
					slog.Int64("duration_ms", elapsed.Milliseconds()))...)
			}
			if aborted {
				panic(http.ErrAbortHandler)
			}
		}()
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			controller := http.NewResponseController(response)
			_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
			defer func() {
				if response.status < 400 && r.Context().Err() == nil {
					_ = controller.SetReadDeadline(time.Time{})
				}
			}()
		}
		next.ServeHTTP(response, r)
	})
}

// Route templates never contain query strings, filenames, media IDs, or arbitrary caller input.
func requestRoute(value string) string {
	switch value {
	case "/", "/healthz", "/readyz", "/metrics", "/api/state", "/api/health", "/api/diagnostics",
		"/api/telemetry", "/api/telemetry/summary", "/api/library", "/api/library/move",
		"/api/storage/overview", "/api/storage/cleanup",
		"/api/search", "/api/search/options", "/api/search/probe", "/api/movies", "/api/series",
		"/api/movies/poster", "/api/catalog/downloads", "/api/catalog/metadata", "/api/catalog/refresh", "/api/acquisitions",
		"/api/watchlist", "/api/integrations", "/api/integrations/test", "/api/integrations/notifications/test",
		"/api/network/status", "/api/network/refresh", "/api/subscriptions", "/api/subscriptions/run", "/api/watch-history",
		"/api/media-library", "/api/media-library/batch-enrich", "/api/torrent/files", "/api/configure", "/api/url", "/api/http", "/api/ed2k", "/api/magnet",
		"/api/torrentfile", "/api/torrent", "/api/torrents", "/api/file", "/api/selection",
		"/api/media/info", "/api/media/prepare", "/api/media/subtitles", "/api/media/sidecar", "/api/media/diagnostic":
		return value
	}
	for _, prefix := range []string{"/api/media-library/", "/api/media/jobs/", "/api/media/shares/", "/api/media/trickplay/", "/api/media/offline-pack/", "/api/stream/", "/api/torrents/", "/api/share/", "/api/profiles/", "/api/fleet/", "/api/batch-list/", "/api/auth/", "/api/subtitles/", "/share/", "/download/", "/media/", "/app/", "/fonts/", "/licenses/"} {
		if strings.HasPrefix(value, prefix) {
			return prefix + "{resource}"
		}
	}
	return "/{unknown}"
}
