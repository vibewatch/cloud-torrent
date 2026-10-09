package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func TestInitialStorageUsesSeparateAbsoluteDirectories(t *testing.T) {
	base := t.TempDir()
	s := &Server{ConfigPath: filepath.Join(base, "config", "cloud-torrent.json")}
	config, err := s.initialConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	if config.DownloadDirectory != filepath.Join(base, "downloads") || config.MediaDirectories[0].Path != filepath.Join(base, "media") ||
		config.StateDirectory != filepath.Join(base, "config", "state") {
		t.Fatalf("unexpected defaults: %+v", config)
	}
	if err := normalizeMediaDirectories(&config, filepath.Dir(s.ConfigPath)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{s.ConfigPath, config.DownloadDirectory, config.MediaDirectories[0].Path, config.DefaultMediaDirectory} {
		if !filepath.IsAbs(path) {
			t.Fatalf("relative storage path: %s", path)
		}
	}
}

func TestCatalogStorageMustStayInsideConfigurationDirectory(t *testing.T) {
	base := t.TempDir()
	configuration := filepath.Join(base, "config")
	if err := os.MkdirAll(configuration, 0700); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(base, "downloads")
	if err := os.MkdirAll(external, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(configuration, "external")
	if err := os.Symlink(external, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(external, "catalog.json"), filepath.Join(alias, "catalog.json")} {
		s := &Server{ConfigPath: filepath.Join(configuration, "cloud-torrent.json"), CatalogPath: path}
		if _, err := s.initialConfiguration(); err == nil {
			t.Fatalf("catalog escaped configuration directory: %s", path)
		}
	}
	s := &Server{ConfigPath: filepath.Join(configuration, "cloud-torrent.json"), CatalogPath: filepath.Join(configuration, "custom.json")}
	if _, err := s.initialConfiguration(); err != nil {
		t.Fatal(err)
	}
	outsideAlias := filepath.Join(external, "catalog.json")
	if err := os.Symlink(filepath.Join(configuration, "custom.json"), outsideAlias); err != nil {
		t.Fatal(err)
	}
	// Resolve an outside alias before publication can replace the alias itself.
	if err := os.WriteFile(filepath.Join(configuration, "custom.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	s.CatalogPath = outsideAlias
	if _, err := s.initialConfiguration(); err != nil || s.CatalogPath != filepath.Join(configuration, "custom.json") {
		t.Fatalf("catalog publication retained an outside alias: %s, %v", s.CatalogPath, err)
	}
	if err := os.Symlink(outsideAlias, filepath.Join(configuration, releaseCatalogFile)); err != nil {
		t.Fatal(err)
	}
	s.CatalogPath = ""
	if _, err := s.initialConfiguration(); err != nil || s.CatalogPath != filepath.Join(configuration, "custom.json") {
		t.Fatalf("default catalog alias was not resolved inside configuration: %s, %v", s.CatalogPath, err)
	}
}

func TestRuntimeTorrentStatePathIsDerivedAndNotUserConfiguration(t *testing.T) {
	s := testServer(t)
	config := s.engine.Config()
	expected := filepath.Join(filepath.Dir(s.ConfigPath), "state")
	if config.StateDirectory != expected {
		t.Fatalf("state path = %s, want %s", config.StateDirectory, expected)
	}
	data, err := os.ReadFile(s.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "StateDirectory") {
		t.Fatal("runtime state path became an editable configuration field")
	}
	entries, err := os.ReadDir(config.DownloadDirectory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == ".cloud-torrent" || strings.HasPrefix(entry.Name(), ".torrent.") {
			t.Fatalf("fresh installation put metadata in downloads: %s", entry.Name())
		}
	}
}
func TestInitialStorageFlagsAndSavedConfigurationPrecedence(t *testing.T) {
	base := t.TempDir()
	s := &Server{
		ConfigPath:        filepath.Join(base, "config", "cloud-torrent.json"),
		DownloadDirectory: filepath.Join(base, "custom-downloads"), MediaDirectory: filepath.Join(base, "custom-media"),
	}
	config, err := s.initialConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	if config.DownloadDirectory != s.DownloadDirectory || config.MediaDirectories[0].Path != s.MediaDirectory {
		t.Fatal("initial storage flags were ignored")
	}
	if err := os.WriteFile(s.ConfigPath, []byte(`{"DownloadDirectory":"/saved/downloads","MediaDirectories":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err = s.initialConfiguration()
	if err != nil || config.DownloadDirectory != "/saved/downloads" || len(config.MediaDirectories) != 0 {
		t.Fatalf("saved storage configuration was overridden: %+v, %v", config, err)
	}
	if err := os.WriteFile(s.ConfigPath, []byte(`{"DownloadDirectory":"/saved/downloads"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err = s.initialConfiguration()
	if err != nil || config.MediaDirectories != nil {
		t.Fatalf("legacy configuration unexpectedly enabled media import: %+v, %v", config, err)
	}
}

func TestStorageNormalizesLegacyRelativePaths(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	if err := os.Mkdir("config", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("config", "cloud-torrent.json"), []byte(`{
		"DownloadDirectory":"./downloads","MediaDirectories":[{"Name":"Media","Path":"./media"}],
		"DefaultMediaDirectory":"./media"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{ConfigPath: filepath.Join("config", "cloud-torrent.json"), CatalogPath: filepath.Join("config", "catalog.json")}
	config, err := s.initialConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	config.DownloadDirectory, err = filepath.Abs(config.DownloadDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if err := normalizeMediaDirectories(&config, filepath.Dir(s.ConfigPath)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{s.ConfigPath, s.CatalogPath, config.DownloadDirectory, config.MediaDirectories[0].Path, config.DefaultMediaDirectory} {
		if !filepath.IsAbs(path) || !strings.HasPrefix(path, base+string(filepath.Separator)) {
			t.Fatalf("relative or relocated storage path: %s", path)
		}
	}
}

func TestStorageRejectsConfigurationOverlapsWithoutChangingSavedSettings(t *testing.T) {
	s := testServer(t)
	before, err := os.ReadFile(s.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(s.ConfigPath)
	for _, path := range []string{root, filepath.Join(root, "nested"), filepath.Dir(root)} {
		for _, kind := range []string{"downloads", "media"} {
			config := s.engine.Config()
			if kind == "downloads" {
				config.DownloadDirectory = path
			} else {
				config.MediaDirectories = []engine.MediaDirectory{{Name: "Bad", Path: path}}
				config.DefaultMediaDirectory = ""
			}
			if err := s.reconfigure(config); err == nil {
				t.Fatalf("accepted overlapping %s directory %s", kind, path)
			}
		}
	}
	after, err := os.ReadFile(s.ConfigPath)
	if err != nil || string(after) != string(before) {
		t.Fatal("invalid paths changed saved configuration")
	}
	alias := filepath.Join(t.TempDir(), "configuration-alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	config := s.engine.Config()
	config.DownloadDirectory = alias
	if err := s.reconfigure(config); err == nil {
		t.Fatal("accepted symlink alias of the configuration directory")
	}
}

func TestInitialStorageReportsLegacyLayoutInsteadOfIgnoringIt(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "cloud-torrent.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Server{ConfigPath: filepath.Join(base, "config", "cloud-torrent.json")}
	if _, err := s.initialConfiguration(); err == nil || !strings.Contains(err.Error(), "legacy cloud-torrent.json") {
		t.Fatalf("legacy settings were silently ignored: %v", err)
	}
}

func TestExplicitMediaRootRelocationPreservesIdentityAndPreviews(t *testing.T) {
	s, manager := testMediaLibrary(t)
	oldRoot := filepath.Join(filepath.Dir(s.ConfigPath), "media")
	writeMediaFixture(t, oldRoot, "film/feature.mp4", "original media")
	writeMediaFixture(t, oldRoot, "film/notes.txt", "preserved document")
	legacy := s.engine.Config()
	legacy.MediaDirectories = []engine.MediaDirectory{{Name: "Media", Path: oldRoot}}
	legacy.DefaultMediaDirectory = oldRoot
	if err := s.engine.Configure(legacy); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, manager)
	before := discoverMedia(t, manager)[0]
	if err := manager.setDecision(before.ID, "kept"); err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= mediaPreviewCount; index++ {
		writeMediaFixture(t, manager.previewRoot, filepath.Join(before.ID, fmt.Sprintf("%02d.webp", index)), "cached preview")
	}
	newRoot := filepath.Join(t.TempDir(), "media")
	if err := os.Rename(oldRoot, newRoot); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(manager.path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot mediaLibrarySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	stored := snapshot.Items[before.ID]
	stored.DownloadDirectory = newRoot
	snapshot.Items[before.ID] = stored
	data, err = json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manager.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	configureMediaStorage(t, s, newRoot)
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaLibrary = reloaded
	discoverMedia(t, reloaded)
	items := discoverMedia(t, reloaded)
	if len(items) != 1 || items[0].ID != before.ID || items[0].Decision != "kept" ||
		!items[0].FileModifiedAt.Equal(before.FileModifiedAt) || items[0].PreviewCount != mediaPreviewCount {
		t.Fatalf("relocation changed media identity/review/cache: %+v", items)
	}
	if response := request(s, "GET", "/api/media-library/"+before.ID+"/content", ""); response.Code != 200 || response.Body.String() != "original media" {
		t.Fatal("relocated item no longer serves its original content")
	}
	if _, err := os.Stat(filepath.Join(newRoot, "film", "notes.txt")); err != nil {
		t.Fatal("relocation lost non-media contents")
	}
}
