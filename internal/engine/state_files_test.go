package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

func TestStateDirectoryLocksAndBindsSavedSession(t *testing.T) {
	config := testConfig(t)
	engine := testEngine(t, config)
	requireOK(t, engine.NewMagnet("magnet:?xt=urn:btih:"+strings.Repeat("8", 40)))
	another := config
	another.IncomingPort = freePort(t)
	second := New()
	if err := second.Configure(another); err == nil {
		second.Close()
		t.Fatal("two engines accepted the same state directory")
	}
	requireOK(t, engine.Close())
	another.DownloadDirectory = testDirectory(t)
	if err := second.Configure(another); err == nil {
		second.Close()
		t.Fatal("saved tasks silently attached to a different payload root")
	}
	requireOK(t, second.Configure(config))
	requireOK(t, second.Close())
}

func TestPieceVerificationStateIsIsolatedPerDownloadRoot(t *testing.T) {
	config := testConfig(t)
	first, err := preparePieceStateDirectory(config.StateDirectory, config.DownloadDirectory)
	requireOK(t, err)
	completion, err := storage.NewDefaultPieceCompletionForDir(first)
	requireOK(t, err)
	key := metainfo.PieceKey{InfoHash: metainfo.HashBytes([]byte("identity")), Index: 1}
	requireOK(t, completion.Set(key, generics.Some(true)))
	requireOK(t, completion.Close())
	other, err := preparePieceStateDirectory(config.StateDirectory, testDirectory(t))
	requireOK(t, err)
	completion, err = storage.NewDefaultPieceCompletionForDir(other)
	requireOK(t, err)
	state, err := completion.Get(key)
	requireOK(t, err)
	requireOK(t, completion.Close())
	if state.Ok && state.Complete {
		t.Fatal("another download root inherited trusted verification bits")
	}
}

func TestPieceVerificationFailureNeverFallsBackToMemory(t *testing.T) {
	config := testConfig(t)
	engine := testEngine(t, config)
	requireOK(t, engine.Close())
	directory, err := preparePieceStateDirectory(config.StateDirectory, config.DownloadDirectory)
	requireOK(t, err)
	entries, err := os.ReadDir(directory)
	requireOK(t, err)
	var database string
	for _, entry := range entries {
		if entry.Name() == ".torrent.db" || entry.Name() == ".torrent.bolt.db" {
			database = filepath.Join(directory, entry.Name())
		}
	}
	if database == "" {
		t.Fatal("persistent piece database was not created")
	}
	requireOK(t, os.WriteFile(database, []byte("invalid database"), 0600))
	restored := New()
	if err := restored.Configure(config); err == nil {
		restored.Close()
		t.Fatal("corrupt persistent verification state silently fell back to memory")
	}
}
