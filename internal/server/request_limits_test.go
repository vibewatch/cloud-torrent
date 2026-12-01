package server

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"
)

func TestMutationBodyDeadlineStopsSlowClients(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.ReadAll(r.Body); err != nil {
					http.Error(w, "Request body timed out", http.StatusRequestTimeout)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})
			server := httptest.NewServer(withRequestBodyDeadline(handler, 50*time.Millisecond))
			defer server.Close()
			connection, err := net.DialTimeout("tcp", strings.TrimPrefix(server.URL, "http://"), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			connection.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := io.WriteString(connection, method+" /api/configure HTTP/1.1\r\nHost: localhost\r\nContent-Length: 100\r\n\r\n{"); err != nil {
				t.Fatal(err)
			}
			response, err := http.ReadResponse(bufio.NewReader(connection), nil)
			if err != nil {
				t.Fatal("body timeout did not produce an HTTP response:", err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusRequestTimeout {
				t.Fatal("slow body was not rejected:", response.Status)
			}
		})
	}
}

func TestBodyDeadlineDoesNotLimitStreamingResponses(t *testing.T) {
	server := httptest.NewServer(withRequestBodyDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(30 * time.Millisecond)
		w.Write([]byte("media content"))
	}), time.Millisecond))
	defer server.Close()
	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != "media content" {
		t.Fatalf("streaming response deadline changed: %q %v", data, err)
	}
}

func TestBodyDeadlinePreservesKeepAliveAfterCompleteRequest(t *testing.T) {
	server := httptest.NewServer(withRequestBodyDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		w.Write([]byte("ok"))
	}), 30*time.Millisecond))
	defer server.Close()
	client := server.Client()
	response, err := client.Post(server.URL, "text/plain", strings.NewReader("complete"))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	time.Sleep(60 * time.Millisecond)
	reused := false
	req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("next"))
	if err != nil {
		t.Fatal(err)
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused },
	}))
	response, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if !reused {
		t.Fatal("finished body's deadline closed the keep-alive connection")
	}
}

func TestObserveHTTPPreservesUnreadBodyDrainDeadline(t *testing.T) {
	srv := &Server{}
	handler := srv.observeHTTP(withRequestBodyDeadline(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Authentication required", http.StatusUnauthorized)
	}), 50*time.Millisecond))
	ts := httptest.NewServer(handler)
	defer ts.Close()

	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(ts.URL, "http://"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "POST /api/configure HTTP/1.1\r\nHost: localhost\r\nContent-Length: 4096\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("ReadResponse: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	// Because the handler rejected early without reading the 4096-byte body and the client
	// stalls, net/http must abort draining after the 50ms read deadline rather than hanging.
	buf := make([]byte, 1)
	if _, err := reader.Read(buf); err != io.EOF {
		t.Fatalf("expected server to close stalled unread body connection after deadline, got err=%v", err)
	}
}

