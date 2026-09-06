//go:build linux || darwin

package server

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestDownloadsRejectNamedPipes(t *testing.T) {
	s := testServer(t)
	directory := s.engine.Config().DownloadDirectory
	if err := syscall.Mkfifo(filepath.Join(directory, "pipe.mp4"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := openDownloadRoot(directory, "pipe.mp4")
	if err == nil {
		root.Close()
		t.Fatal("named pipe accepted: opening it would block file and media handlers")
	}
	s.media = &mediaManager{available: true}
	for _, requestCase := range []struct{ method, target, body string }{
		{"GET", "/download/pipe.mp4", ""},
		{"HEAD", "/download/pipe.mp4", ""},
		{"DELETE", "/download/pipe.mp4", ""},
		{"GET", "/api/library?path=pipe.mp4", ""},
		{"GET", "/api/media/info?path=pipe.mp4", ""},
		{"POST", "/api/media/prepare", `{"path":"pipe.mp4"}`},
	} {
		w := request(s, requestCase.method, requestCase.target, requestCase.body)
		if w.Code != 404 {
			t.Errorf("%s %s: got %d, want 404", requestCase.method, requestCase.target, w.Code)
		}
	}
}
