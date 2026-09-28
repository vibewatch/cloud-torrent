package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/metainfo"
)

func testReconciledAcquisition(t *testing.T) (*Server, *mediaLibraryManager, string) {
	t.Helper()
	s, m := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	meta, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	hash := meta.HashInfoBytes().HexString()
	if err := m.recordAcquisition(mediaAcquisition{ID: "acquisition", InfoHash: hash}, false, func() error {
		if w := request(s, "POST", "/api/torrentfile", string(data)); w.Code != 200 {
			return errors.New(w.Body.String())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m.reconcile(context.Background())
	id := stableMediaItemID(hash, "sample/film.mp4")
	if _, exists := m.item(id); !exists {
		t.Fatal("acquisition was not reconciled")
	}
	return s, m, id
}

func TestMediaReconcileDoesNotRewriteUnchangedLibrary(t *testing.T) {
	_, m, id := testReconciledAcquisition(t)
	before, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	item, _ := m.item(id)
	revision := m.reviewVersion()
	lastSeen := m.acquisitions["acquisition"].LastSeenAt
	writes := 0
	for range 5 {
		m.reconcile(context.Background())
		after, err := os.Stat(m.path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(before, after) {
			writes++
		}
		before = after
	}
	t.Logf("unchanged reconciliation: %d snapshot rewrites across 5 polls", writes)
	if writes != 0 {
		t.Errorf("idle library was rewritten %d times", writes)
	}
	current, _ := m.item(id)
	if !current.UpdatedAt.Equal(item.UpdatedAt) || m.reviewVersion() != revision {
		t.Error("unchanged reconciliation altered visible item state")
	}
	if !m.acquisitions["acquisition"].LastSeenAt.After(lastSeen) {
		t.Error("in-memory acquisition observation stopped advancing")
	}
}

func TestMediaReconcilePersistsPreviewChanges(t *testing.T) {
	_, m, id := testReconciledAcquisition(t)
	revision := m.reviewVersion()
	item, _ := m.item(id)
	directory := filepath.Join(m.previewRoot, id)
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= mediaPreviewCount; index++ {
		if err := os.WriteFile(filepath.Join(directory, previewFileName(index)), []byte("webp"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m.reconcile(context.Background())
	data, err := os.ReadFile(m.path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot mediaLibrarySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	updated := snapshot.Items[id]
	if updated.PreviewCount != 12 || updated.PreviewState != "ready" || !updated.UpdatedAt.After(item.UpdatedAt) || m.reviewVersion() <= revision {
		t.Fatalf("real preview changes were not persisted: %+v", updated)
	}
}

func TestMediaReconcileRetriesFailedSaveWithoutAnotherChange(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("Canceled%t", canceled), func(t *testing.T) {
			_, m, id := testReconciledAcquisition(t)
			target := m.path
			blocked := filepath.Join(t.TempDir(), "blocked")
			if err := os.Mkdir(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			directory := filepath.Join(m.previewRoot, id)
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "03.webp"), []byte("webp"), 0600); err != nil {
				t.Fatal(err)
			}
			m.path = blocked
			m.reconcile(context.Background())
			if !m.reconcileDirty {
				t.Fatal("failed snapshot was not retained for retry")
			}
			m.path = target
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if canceled {
				cancel()
			}
			m.reconcile(ctx)
			data, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			var snapshot mediaLibrarySnapshot
			if err := json.Unmarshal(data, &snapshot); err != nil {
				t.Fatal(err)
			}
			if m.reconcileDirty || snapshot.Items[id].PreviewCount != 1 {
				t.Fatal("unchanged state prevented persistence recovery")
			}
			before, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			m.reconcile(context.Background())
			after, err := os.Stat(target)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("successful recovery kept rewriting the snapshot")
			}
		})
	}
}

func TestMediaReconcileMetadataPendingDoesNotRewrite(t *testing.T) {
	s, m := testMediaLibrary(t)
	hash := strings.Repeat("b", 40)
	if err := m.recordAcquisition(mediaAcquisition{ID: "pending", InfoHash: hash}, false, func() error {
		return s.engine.NewMagnet("magnet:?xt=urn:btih:" + hash)
	}); err != nil {
		t.Fatal(err)
	}
	m.reconcile(context.Background())
	before, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	m.reconcile(context.Background())
	after, err := os.Stat(m.path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("metadata waiting alone rewrote the snapshot")
	}
}

func TestAvailablePreviewsMatchFileChecksAndTrackRemoval(t *testing.T) {
	m := &mediaLibraryManager{previewRoot: t.TempDir()}
	directory := filepath.Join(m.previewRoot, "item")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.webp", "07.webp", "12.webp", "00.webp", "13.webp", "1.webp", "13.WEBP", "03.webp.tmp", "aa.webp"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("webp"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(directory, "04.webp"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := m.availablePreviewIndices("item"); !reflect.DeepEqual(got, []int{1, 7, 12}) || !reflect.DeepEqual(got, m.statPreviewIndices("item")) {
		t.Fatalf("non-preview files counted or wrong order: %v", got)
	}
	if err := os.Remove(filepath.Join(directory, "01.webp")); err != nil {
		t.Fatal(err)
	}
	if got := m.availablePreviewIndices("item"); !reflect.DeepEqual(got, []int{7, 12}) {
		t.Fatalf("deleted image was cached as available: %v", got)
	}
	if got := m.availablePreviewIndices("missing"); len(got) != 0 {
		t.Fatalf("missing previews: %v", got)
	}
	t.Run("Symlinks", func(t *testing.T) {
		if err := os.Symlink("07.webp", filepath.Join(directory, "02.webp")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink("missing.webp", filepath.Join(directory, "03.webp")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("04.webp", filepath.Join(directory, "05.webp")); err != nil {
			t.Fatal(err)
		}
		if got := m.availablePreviewIndices("item"); !reflect.DeepEqual(got, []int{2, 7, 12}) || !reflect.DeepEqual(got, m.statPreviewIndices("item")) {
			t.Fatalf("symlink behavior changed: %v", got)
		}
	})
}

func TestAvailablePreviewsRespectFilesystemCaseSensitivity(t *testing.T) {
	m := &mediaLibraryManager{previewRoot: t.TempDir()}
	directory := filepath.Join(m.previewRoot, "item")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "07.WEBP"), []byte("webp"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, want := m.availablePreviewIndices("item"), m.statPreviewIndices("item"); !reflect.DeepEqual(got, want) {
		t.Fatalf("filesystem case behavior changed: got %v, want %v", got, want)
	}
}

func TestAvailablePreviewsFallbackWithoutDirectoryReadPermission(t *testing.T) {
	m := &mediaLibraryManager{previewRoot: t.TempDir()}
	directory := filepath.Join(m.previewRoot, "item")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "07.webp"), []byte("webp"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0111); err != nil {
		t.Skipf("directory permissions unavailable: %v", err)
	}
	defer os.Chmod(directory, 0700)
	if _, err := os.ReadDir(directory); err == nil {
		t.Skip("current user can bypass directory read permissions")
	}
	if got := m.availablePreviewIndices("item"); !reflect.DeepEqual(got, []int{7}) {
		t.Fatalf("readable known preview was lost: %v", got)
	}
}

func BenchmarkAvailablePreviewIndices(b *testing.B) {
	for _, count := range []int{0, 3, 12} {
		b.Run(fmt.Sprintf("Images%d", count), func(b *testing.B) {
			m := &mediaLibraryManager{previewRoot: b.TempDir()}
			if count > 0 {
				directory := filepath.Join(m.previewRoot, "item")
				if err := os.Mkdir(directory, 0700); err != nil {
					b.Fatal(err)
				}
				for index := 1; index <= count; index++ {
					if err := os.WriteFile(filepath.Join(directory, previewFileName(index)), []byte("webp"), 0600); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				if len(m.availablePreviewIndices("item")) != count {
					b.Fatal("incorrect preview count")
				}
			}
		})
	}
}
