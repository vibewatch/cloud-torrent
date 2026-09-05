package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed assets/*
var staticFiles embed.FS

// FileSystemHandler serves the frontend embedded in the application binary.
func FileSystemHandler() http.Handler {
	fs, err := fs.Sub(staticFiles, "assets")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(fs))
}
