package torrent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetainfoSourceRejectsOversizedResponses(t *testing.T) {
	for _, length := range []bool{false, true} {
		t.Run(map[bool]string{false: "chunked-string", true: "content-length"}[length], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if length {
					w.Header().Set("Content-Length", "9000000")
				}
				w.Write([]byte("d4:info9000000:"))
			}))
			defer server.Close()
			_, err := getTorrentSource(context.Background(), server.URL, server.Client())
			if err == nil || !strings.Contains(err.Error(), "exceed") {
				t.Fatalf("oversized metainfo was not rejected before allocation: %v", err)
			}
		})
	}
}

func TestMetainfoSourceHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := getTorrentSource(ctx, "http://127.0.0.1:1/", &http.Client{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("source lost cancellation: %v", err)
	}
}

func TestMetainfoSourceLimitsAggregateChunkedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		io.WriteString(w, "d7:comment4194304:")
		io.WriteString(w, strings.Repeat("x", 4<<20))
		io.WriteString(w, "10:created by4194304:")
		io.WriteString(w, strings.Repeat("y", 4<<20))
		io.WriteString(w, "e")
	}))
	defer server.Close()
	if _, err := getTorrentSource(context.Background(), server.URL, server.Client()); err == nil {
		t.Fatal("aggregate metainfo above 8 MiB was accepted")
	}
}

type metainfoDeadlineTransport struct{ t *testing.T }

func (transport metainfoDeadlineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	deadline, ok := req.Context().Deadline()
	if !ok || time.Until(deadline) > 30*time.Second || time.Until(deadline) <= 0 {
		transport.t.Error("metainfo source has no bounded request deadline")
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("d7:comment5:smalle")),
	}, nil
}

func TestMetainfoSourceBoundsDeadlineAndAcceptsSmallResponse(t *testing.T) {
	client := &http.Client{Transport: metainfoDeadlineTransport{t}}
	info, err := getTorrentSource(context.Background(), "http://example.com/source", client)
	if err != nil || info.Comment != "small" {
		t.Fatalf("valid small metainfo rejected: %#v %v", info, err)
	}
}
