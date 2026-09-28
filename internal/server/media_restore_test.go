package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func legacyArchiveFixture(t *testing.T) (*Server, *mediaLibraryManager, mediaLibraryItem) {
	t.Helper()
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	name := "Cloud Torrent/legacy/movie.mp4"
	writeMediaFixture(t, library, name, "legacy video bytes")
	writeMediaFixture(t, library, "Cloud Torrent/legacy/movie.en.srt", "legacy subtitle")
	writeMediaFixture(t, library, "Cloud Torrent/legacy/unrelated.txt", "untouched")
	info, err := os.Stat(filepath.Join(library, name))
	if err != nil {
		t.Fatal(err)
	}
	subtitle, err := os.Stat(filepath.Join(library, "Cloud Torrent/legacy/movie.en.srt"))
	if err != nil {
		t.Fatal(err)
	}
	sourceTime := info.ModTime().Add(-time.Hour)
	item := mediaLibraryItem{
		ID: "legacy", Origin: "library", FileName: "movie.mp4", Size: info.Size(), Path: name,
		DeletePath: "Cloud Torrent/legacy", DownloadDirectory: library, FileModifiedAt: info.ModTime(),
		Decision: "kept", DeleteState: "active", ContentState: "ready", PreviewState: "pending",
		Archive: &mediaArchive{
			SourceDirectory: download, SourcePath: "category/Film/movie.mp4", SourceModifiedAt: sourceTime,
			Directory: library, Path: name, SourceRemoved: true,
			Subtitles: []archiveSubtitle{{SourcePath: "category/Film/movie.en.srt",
				Path: "Cloud Torrent/legacy/movie.en.srt", Size: subtitle.Size(), ModifiedAt: subtitle.ModTime()}},
		},
	}
	m.items[item.ID] = item
	if err := m.saveLocked(); err != nil {
		t.Fatal(err)
	}
	return s, m, item
}

func TestRestoreLegacyArchivesPreservesPathsIdentityAndNonmedia(t *testing.T) {
	s, m, before := legacyArchiveFixture(t)
	original, err := os.ReadFile(m.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.restoreLegacyArchives(context.Background()); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(filepath.Join(filepath.Dir(m.path), "media-library.before-keep-import.json"))
	if err != nil || string(backup) != string(original) {
		t.Fatal("pre-migration backup missing or changed:", err)
	}
	after, ok := m.item(before.ID)
	if !ok || after.Archive != nil || after.ImportRequested || after.Decision != "undecided" ||
		after.Path != before.Archive.SourcePath || after.DownloadDirectory != s.engine.Config().DownloadDirectory {
		t.Fatalf("restored identity/state incorrect: %+v", after)
	}
	for _, name := range []string{before.Archive.SourcePath, before.Archive.Subtitles[0].SourcePath} {
		if _, err := os.Stat(filepath.Join(after.DownloadDirectory, name)); err != nil {
			t.Fatal("original path missing:", err)
		}
	}
	if !after.FileModifiedAt.Equal(before.Archive.SourceModifiedAt) {
		t.Fatal("original modification time was not restored")
	}
	if _, err := os.Stat(filepath.Join(before.DownloadDirectory, before.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy archive not reclaimed:", err)
	}
	if data, err := os.ReadFile(filepath.Join(before.DownloadDirectory, "Cloud Torrent/legacy/unrelated.txt")); err != nil || string(data) != "untouched" {
		t.Fatal("migration touched non-media:", err)
	}
	for range 2 {
		if err := m.restoreLegacyArchives(context.Background()); err != nil {
			t.Fatal("restoration not idempotent:", err)
		}
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	items := discoverMedia(t, m)
	if len(items) != 1 || items[0].ID != before.ID || items[0].StorageState != "staged" {
		t.Fatalf("restored media reimported or duplicated: %+v", items)
	}
}

func TestRestoreLegacyArchivesProtectsConflictAndRetries(t *testing.T) {
	_, m, item := legacyArchiveFixture(t)
	writeMediaFixture(t, item.Archive.SourceDirectory, item.Archive.SourcePath, "unrelated original")
	if err := m.restoreLegacyArchives(context.Background()); err == nil {
		t.Fatal("restoration accepted conflicting original")
	}
	if data, err := os.ReadFile(filepath.Join(item.Archive.SourceDirectory, item.Archive.SourcePath)); err != nil || string(data) != "unrelated original" {
		t.Fatal("original overwritten:", err)
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal("conflict destroyed archived media:", err)
	}
	if err := os.Remove(filepath.Join(item.Archive.SourceDirectory, item.Archive.SourcePath)); err != nil {
		t.Fatal(err)
	}
	if err := m.restoreLegacyArchives(context.Background()); err != nil {
		t.Fatal("restoration retry failed:", err)
	}
}

func TestRestoreLegacyArchivesResumesAfterPublicationAndCleanup(t *testing.T) {
	for _, checkpoint := range []bool{false, true} {
		t.Run(map[bool]string{false: "published", true: "checkpointed"}[checkpoint], func(t *testing.T) {
			s, m, item := legacyArchiveFixture(t)
			plan := item.Archive
			info, err := restoreArchivedFile(context.Background(), plan.Directory, plan.Path, plan.SourceDirectory,
				plan.SourcePath, item.Size, item.FileModifiedAt, plan.SourceModifiedAt, false)
			if err != nil {
				t.Fatal(err)
			}
			if checkpoint {
				for _, subtitle := range plan.Subtitles {
					if _, err := restoreArchivedFile(context.Background(), plan.Directory, subtitle.Path, plan.SourceDirectory,
						subtitle.SourcePath, subtitle.Size, time.Time{}, subtitle.ModifiedAt, false); err != nil {
						t.Fatal(err)
					}
				}
				item.DownloadDirectory, item.Path, item.FileModifiedAt = plan.SourceDirectory, plan.SourcePath, info.ModTime()
				if err := os.Remove(filepath.Join(plan.Directory, plan.Path)); err != nil {
					t.Fatal(err)
				}
			}
			item.Archive.Restoring = true
			m.items[item.ID] = item
			if err := m.saveLocked(); err != nil {
				t.Fatal(err)
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			if err := reloaded.restoreLegacyArchives(context.Background()); err != nil {
				t.Fatal("interrupted restoration did not recover:", err)
			}
		})
	}
}

func TestRestoreLegacyArchivesRejectsInvalidBackup(t *testing.T) {
	_, m, item := legacyArchiveFixture(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(m.path), "media-library.before-keep-import.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.restoreLegacyArchives(context.Background()); err == nil {
		t.Fatal("partial backup accepted")
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal("archive changed despite invalid backup:", err)
	}
}

func TestRestoreLegacyArchivesReportsMissingArchive(t *testing.T) {
	_, m, item := legacyArchiveFixture(t)
	if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal(err)
	}
	if err := m.restoreLegacyArchives(context.Background()); err == nil {
		t.Fatal("missing original and archive reported successful restoration")
	}
	if m.items[item.ID].Archive == nil {
		t.Fatal("failed restoration lost its recovery record")
	}
}

func TestRestoreLegacyArchivesResumesWithIndependentCopy(t *testing.T) {
	s, m, item := legacyArchiveFixture(t)
	plan := item.Archive
	plan.RestoreModifiedAt = item.FileModifiedAt
	writeMediaFixture(t, plan.SourceDirectory, plan.SourcePath, "legacy video bytes")
	info, err := restoreArchivedFile(context.Background(), plan.Directory, plan.Path, plan.SourceDirectory,
		plan.SourcePath, item.Size, item.FileModifiedAt, plan.SourceModifiedAt, false)
	if err != nil {
		t.Fatal(err)
	}
	item.DownloadDirectory, item.Path, item.FileModifiedAt = plan.SourceDirectory, plan.SourcePath, info.ModTime()
	plan.Restoring = true
	m.items[item.ID] = item
	if err := m.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := reloaded.restoreLegacyArchives(context.Background()); err != nil {
		t.Fatal("copy-path checkpoint lost original archive timestamp:", err)
	}
}
