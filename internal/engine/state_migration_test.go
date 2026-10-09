package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

func legacyStateFixture(t *testing.T, config Config) []byte {
	t.Helper()
	directory := filepath.Join(config.DownloadDirectory, ".cloud-torrent")
	requireOK(t, os.MkdirAll(directory, 0700))
	data, err := json.Marshal(savedState{Version: 2, Torrents: []savedTorrent{}})
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(directory, "state.json"), data, 0600))
	return data
}

func TestLegacyStateMigrationPreservesSessionAndVerification(t *testing.T) {
	config := testConfig(t)
	original := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, original.NewTorrent(spec))
	requireOK(t, original.StartFile(hash, "sample/second.bin"))
	requireOK(t, original.StopTorrent(hash))
	pending := strings.Repeat("7", 40)
	requireOK(t, original.NewMagnetWithOptions("magnet:?xt=urn:btih:"+pending, AddOptions{Review: true}))
	original.mut.Lock()
	original.ts[hash].uploadedBase = 4567
	original.mut.Unlock()
	requireOK(t, original.Close())
	before, err := loadState(config.StateDirectory, config.DownloadDirectory)
	requireOK(t, err)
	legacy := filepath.Join(config.DownloadDirectory, ".cloud-torrent")
	requireOK(t, os.MkdirAll(filepath.Join(legacy, "deleting"), 0700))
	requireOK(t, os.Rename(filepath.Join(config.StateDirectory, "state.json"), filepath.Join(legacy, "state.json")))
	requireOK(t, os.WriteFile(filepath.Join(legacy, "deleting", "held.bin"), []byte("quarantined content"), 0600))
	requireOK(t, os.WriteFile(filepath.Join(legacy, "unrelated.txt"), []byte("keep"), 0600))
	requireOK(t, os.MkdirAll(filepath.Join(config.DownloadDirectory, "sample"), 0700))
	requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, "sample", "first.bin"), make([]byte, 16384), 0600))
	completion, err := storage.NewDefaultPieceCompletionForDir(config.DownloadDirectory)
	requireOK(t, err)
	key := metainfo.PieceKey{InfoHash: spec.InfoHash, Index: 0}
	requireOK(t, completion.Set(key, generics.Some(true)))
	requireOK(t, completion.Close())

	config.StateDirectory = filepath.Join(testDirectory(t), "state")
	directory, err := prepareStateDirectory(config.StateDirectory)
	requireOK(t, err)
	requireOK(t, migrateLegacyState(directory, config.DownloadDirectory))
	after, err := loadState(directory, config.DownloadDirectory)
	requireOK(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("migration changed saved task identity, metadata, selection or counters: before=%+v after=%+v", before, after)
	}
	for _, name := range legacyStateFiles {
		if _, err := os.Lstat(filepath.Join(config.DownloadDirectory, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("persistent state remains in downloads: %s, %v", name, err)
		}
	}
	for _, name := range []string{".cloud-torrent/deleting/held.bin", ".cloud-torrent/unrelated.txt", "sample/first.bin"} {
		if _, err := os.Stat(filepath.Join(config.DownloadDirectory, name)); err != nil {
			t.Fatalf("migration moved payload or unrelated content: %s, %v", name, err)
		}
	}
	pieces, err := preparePieceStateDirectory(directory, config.DownloadDirectory)
	requireOK(t, err)
	completion, err = storage.NewDefaultPieceCompletionForDir(pieces)
	requireOK(t, err)
	verified, err := completion.Get(key)
	requireOK(t, err)
	requireOK(t, completion.Close())
	if !verified.Ok || !verified.Complete {
		t.Fatal("migration discarded verified pieces")
	}
	restored := testEngine(t, config)
	torrents := restored.GetTorrents()
	if len(torrents) != 2 || torrents[hash].Started || !torrents[hash].Loaded ||
		torrents[hash].Files[0].Selected || !torrents[hash].Files[1].Selected ||
		torrents[hash].Uploaded != 4567 || !torrents[pending].Review {
		t.Fatalf("migrated engine did not restore session: loaded=%+v pending=%+v", torrents[hash], torrents[pending])
	}
	requireOK(t, restored.Close())
	restarted := testEngine(t, config)
	if len(restarted.GetTorrents()) != 2 {
		t.Fatal("second startup lost migrated session")
	}
}

func TestLegacyStateMigrationResumesInterruptedCopyAndCleanup(t *testing.T) {
	for _, phase := range []string{"copy", "cleanup"} {
		t.Run(phase, func(t *testing.T) {
			config := testConfig(t)
			legacyStateFixture(t, config)
			requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, ".torrent.bolt.db"), []byte("piece state"), 0600))
			directory, err := prepareStateDirectory(config.StateDirectory)
			requireOK(t, err)
			_, err = preparePieceStateDirectory(directory, config.DownloadDirectory)
			requireOK(t, err)
			migration := stateMigration{Version: 1, DownloadDirectory: config.DownloadDirectory}
			for _, name := range []string{".cloud-torrent/state.json", ".torrent.bolt.db"} {
				entry, err := inspectMigrationFile(config.DownloadDirectory, name)
				requireOK(t, err)
				migration.Files = append(migration.Files, entry)
			}
			requireOK(t, saveMigration(directory, migration, false))
			requireOK(t, copyMigrationFile(directory, config.DownloadDirectory, migration.Files[0]))
			if phase == "cleanup" {
				requireOK(t, copyMigrationFile(directory, config.DownloadDirectory, migration.Files[1]))
				requireOK(t, os.Remove(filepath.Join(config.DownloadDirectory, migration.Files[0].Source)))
			}
			requireOK(t, migrateLegacyState(directory, config.DownloadDirectory))
			requireOK(t, migrateLegacyState(directory, config.DownloadDirectory))
			for _, entry := range migration.Files {
				actual, err := inspectMigrationFile(directory, migrationTarget(entry.Source, config.DownloadDirectory))
				requireOK(t, err)
				if actual.SHA256 != entry.SHA256 || actual.Size != entry.Size {
					t.Fatal("interrupted migration changed content")
				}
			}
		})
	}
}

func TestLegacyStateMigrationRefusesConflictingDestinations(t *testing.T) {
	for _, name := range []string{".cloud-torrent/state.json", ".torrent.db", ".torrent.bolt.db"} {
		t.Run(name, func(t *testing.T) {
			config := testConfig(t)
			before := legacyStateFixture(t, config)
			if name != ".cloud-torrent/state.json" {
				requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, name), []byte("old cache"), 0600))
			}
			directory, err := prepareStateDirectory(config.StateDirectory)
			requireOK(t, err)
			_, err = preparePieceStateDirectory(directory, config.DownloadDirectory)
			requireOK(t, err)
			target := filepath.Join(directory, migrationTarget(name, config.DownloadDirectory))
			requireOK(t, os.WriteFile(target, []byte("existing destination"), 0600))
			if err := migrateLegacyState(directory, config.DownloadDirectory); err == nil {
				t.Fatal("migration overwrote a conflicting destination")
			}
			original, err := os.ReadFile(filepath.Join(config.DownloadDirectory, ".cloud-torrent/state.json"))
			requireOK(t, err)
			if !bytes.Equal(before, original) {
				t.Fatal("conflicting migration changed legacy state")
			}
			actual, err := os.ReadFile(target)
			requireOK(t, err)
			if string(actual) != "existing destination" {
				t.Fatal("conflicting destination was overwritten")
			}
			if _, err := os.Stat(filepath.Join(directory, migrationFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("conflict was recorded as an accepted migration")
			}
		})
	}
}

func TestLegacyStateMigrationRejectsCorruptAndSymlinkSources(t *testing.T) {
	for _, scenario := range []string{"corrupt", "snapshot-link", "directory-link", "database-link"} {
		t.Run(scenario, func(t *testing.T) {
			config := testConfig(t)
			before := legacyStateFixture(t, config)
			source := filepath.Join(config.DownloadDirectory, ".cloud-torrent", "state.json")
			external := filepath.Join(testDirectory(t), "state.json")
			requireOK(t, os.WriteFile(external, before, 0600))
			switch scenario {
			case "corrupt":
				requireOK(t, os.WriteFile(source, []byte("{"), 0600))
			case "snapshot-link":
				requireOK(t, os.Remove(source))
				requireOK(t, os.Symlink(external, source))
			case "directory-link":
				parent := filepath.Dir(source)
				requireOK(t, os.Rename(parent, parent+".real"))
				requireOK(t, os.Symlink(filepath.Dir(external), parent))
			case "database-link":
				requireOK(t, os.Symlink(external, filepath.Join(config.DownloadDirectory, ".torrent.db")))
			}
			engine := New()
			if err := engine.Configure(config); err == nil {
				engine.Close()
				t.Fatal("invalid legacy source was accepted")
			}
			if _, err := os.Lstat(source); err != nil {
				t.Fatal("failed migration removed source")
			}
			actual, err := os.ReadFile(external)
			requireOK(t, err)
			if !bytes.Equal(actual, before) {
				t.Fatal("migration changed external content")
			}
		})
	}
}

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

func TestCompletedMigrationRejectsReappearingLegacyState(t *testing.T) {
	config := testConfig(t)
	data := legacyStateFixture(t, config)
	directory, err := prepareStateDirectory(config.StateDirectory)
	requireOK(t, err)
	requireOK(t, migrateLegacyState(directory, config.DownloadDirectory))
	source := filepath.Join(config.DownloadDirectory, ".cloud-torrent/state.json")
	requireOK(t, os.WriteFile(source, data, 0600))
	if err := migrateLegacyState(directory, config.DownloadDirectory); err == nil {
		t.Fatal("recreated legacy state was silently ignored")
	}
	actual, err := os.ReadFile(source)
	requireOK(t, err)
	if !bytes.Equal(actual, data) {
		t.Fatal("conflicting legacy session was modified")
	}
}

func TestMigrationJournalBindsLegacySessionBeforeFirstSave(t *testing.T) {
	config := testConfig(t)
	legacyStateFixture(t, config)
	hash := strings.Repeat("9", 40)
	data, err := json.Marshal(savedState{Version: 2, Torrents: []savedTorrent{{
		InfoHash: hash, Magnet: "magnet:?xt=urn:btih:" + hash,
	}}})
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, ".cloud-torrent/state.json"), data, 0600))
	directory, err := prepareStateDirectory(config.StateDirectory)
	requireOK(t, err)
	requireOK(t, migrateLegacyState(directory, config.DownloadDirectory))
	if _, err := loadState(directory, testDirectory(t)); err == nil {
		t.Fatal("interrupted first startup allowed migrated tasks to attach to another download root")
	}
	records, err := loadState(directory, config.DownloadDirectory)
	requireOK(t, err)
	if len(records) != 1 || records[0].InfoHash != hash {
		t.Fatal("migration binding lost the legacy task")
	}
}
