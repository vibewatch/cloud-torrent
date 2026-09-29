package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	httpTracker "github.com/anacrolix/torrent/tracker/http"
)

func TestEmbeddedHTTPDestinationsCannotReachPrivateServices(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("torrent-controlled URL reached a private service")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer internal.Close()
	config := (Config{}).clientConfig()
	response, err := (&http.Client{Transport: config.WebTransport, Timeout: time.Second}).Get(internal.URL)
	if response != nil {
		response.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "private or reserved") {
		t.Fatalf("configured webseed transport reached private metadata/webseed destination: %v", err)
	}
	for _, tracker := range []bool{false, true} {
		dial := config.HTTPDialContext
		if tracker {
			dial = config.TrackerDialContext
		}

		if dial == nil {
			t.Fatal("torrent HTTP policy is not configured")
		}
		client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DialContext: dial}}
		response, err := client.Get(internal.URL)
		if response != nil {
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
		}
		client.CloseIdleConnections()
		if err == nil || !strings.Contains(err.Error(), "private or reserved") {
			t.Fatalf("private metadata/webseed/tracker request was not refused: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if connection, err := dial(ctx, "tcp", "127.0.0.1:80"); err == nil {
			connection.Close()
			t.Fatal("cancelled private connection succeeded")
		}
	}
}

func TestTrackerRejectsUntrustedTLSCertificates(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("d8:intervali60e5:peers0:e"))
	}))
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := httpTracker.NewClient(target, httpTracker.NewClientOpts{})
	defer client.Close()
	_, err = client.Announce(context.Background(), httpTracker.AnnounceRequest{}, httpTracker.AnnounceOpt{})
	var untrusted x509.UnknownAuthorityError
	if !errors.As(err, &untrusted) {
		t.Fatalf("untrusted tracker certificate was not rejected: %v", err)
	}
}
