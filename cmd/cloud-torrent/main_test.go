package main

import (
	"regexp"
	"testing"

	"github.com/jpillora/cloud-torrent/internal/server"
	"github.com/jpillora/opts"
)

func TestApplicationVersionPolicy(t *testing.T) {
	if !regexp.MustCompile(`^0\.1\.(0|[1-9][0-9]*)$`).MatchString(version) {
		t.Fatalf("application version must follow the patch-only 0.1.N policy: %q", version)
	}
}

func TestCLIEnvironmentAndFlagPrecedence(t *testing.T) {
	t.Setenv("TITLE", "Environment instance")
	t.Setenv("PORT", "43148")
	t.Setenv("AUTH", "test-user:test-password")
	s := server.Server{Title: "Cloud Torrent", Port: 3000}
	_, err := opts.New(&s).ParseArgsError([]string{"cloud-torrent"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Environment instance" || s.Port != 43148 || s.Auth != "test-user:test-password" {
		t.Fatal("documented TITLE, PORT, or AUTH environment variables were ignored")
	}
	_, err = opts.New(&s).ParseArgsError([]string{"cloud-torrent", "--title", "Flag instance", "--port", "43149", "--auth", "other:test", "-r", "server.crt"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Flag instance" || s.Port != 43149 || s.Auth != "other:test" || s.CertPath != "server.crt" {
		t.Fatal("explicit flags did not override environment defaults or the certificate shortcut was ignored")
	}
}

func TestInvalidEnvironmentPortIsRejected(t *testing.T) {
	t.Setenv("PORT", "not-a-port")
	s := server.Server{Port: 3000}
	if _, err := opts.New(&s).ParseArgsError([]string{"cloud-torrent"}); err == nil {
		t.Fatal("invalid environment port silently fell back to the default")
	}
}
