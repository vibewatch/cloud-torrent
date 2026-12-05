package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/missinggo/v2"
	"github.com/go-quicktest/qt"

	"github.com/anacrolix/torrent/metainfo"
)

func TestReleaseCompletedFilesWaitsForBoundaryPiecesAndSurvivesRestore(t *testing.T) {
	testFileIoImplementations(t, func(t *testing.T, backend fileIo) {
		base := t.TempDir()
		completion := NewMapPieceCompletion()
		client := NewFileOpts(NewFileClientOpts{
			ClientBaseDir: base, UsePartFiles: g.Some(false),
			PieceCompletion: completion, ReleaseCompletedFiles: true,
		})
		t.Cleanup(func() { _ = client.Close() })
		info := &metainfo.Info{
			Name: "shared", PieceLength: 4, Pieces: make([]byte, 40),
			Files: []metainfo.FileInfo{
				{Path: []string{"first.bin"}, Length: 3},
				{Path: []string{"second.bin"}, Length: 5},
			},
		}
		store, err := client.OpenTorrent(context.Background(), info, metainfo.Hash{})
		qt.Assert(t, qt.IsNil(err))
		t.Cleanup(func() { _ = store.Close() })
		impl := store.Piece(info.Piece(0)).(*filePieceImpl).t
		qt.Assert(t, qt.IsNil(impl.io.Close()))
		impl.io = backend
		for i, data := range []string{"abcd", "efgh"} {
			_, err := store.Piece(info.Piece(i)).WriteAt([]byte(data), 0)
			qt.Assert(t, qt.IsNil(err))
		}
		firstName := filepath.Join(base, "shared", "first.bin")
		secondName := filepath.Join(base, "shared", "second.bin")
		firstFD := cachedStorageFile(backend, firstName)
		secondFD := cachedStorageFile(backend, secondName)
		qt.Assert(t, qt.IsNotNil(firstFD))
		qt.Assert(t, qt.IsNotNil(secondFD))

		qt.Assert(t, qt.IsNil(store.Piece(info.Piece(0)).MarkComplete()))
		_, err = firstFD.Stat()
		qt.Assert(t, qt.IsTrue(errors.Is(err, os.ErrClosed)))
		_, err = secondFD.Stat()
		qt.Assert(t, qt.IsNil(err))
		qt.Assert(t, qt.Equals(cachedStorageFile(backend, secondName), secondFD))
		qt.Assert(t, qt.IsNil(store.Piece(info.Piece(1)).MarkComplete()))
		_, err = secondFD.Stat()
		qt.Assert(t, qt.IsTrue(errors.Is(err, os.ErrClosed)))

		for i, want := range []string{"abcd", "efgh"} {
			var data bytes.Buffer
			_, err := store.Piece(info.Piece(i)).(io.WriterTo).WriteTo(&data)
			qt.Assert(t, qt.IsNil(err))
			qt.Assert(t, qt.Equals(data.String(), want))
		}
		qt.Assert(t, qt.IsNil(cachedStorageFile(backend, firstName)))
		qt.Assert(t, qt.IsNil(cachedStorageFile(backend, secondName)))
		piece := store.Piece(info.Piece(0))
		qt.Assert(t, qt.IsNil(piece.MarkNotComplete()))
		_, err = piece.WriteAt([]byte("abcd"), 0)
		qt.Assert(t, qt.IsNil(err))
		firstFD = cachedStorageFile(backend, firstName)
		secondFD = cachedStorageFile(backend, secondName)
		qt.Assert(t, qt.IsNotNil(firstFD))
		qt.Assert(t, qt.IsNotNil(secondFD))
		qt.Assert(t, qt.IsNil(piece.MarkComplete()))
		for _, fd := range []*os.File{firstFD, secondFD} {
			_, err = fd.Stat()
			qt.Assert(t, qt.IsTrue(errors.Is(err, os.ErrClosed)))
		}
		qt.Assert(t, qt.IsNil(store.Close()))

		restored, err := client.OpenTorrent(context.Background(), info, metainfo.Hash{})
		qt.Assert(t, qt.IsNil(err))
		t.Cleanup(func() { _ = restored.Close() })
		restoredIO := restored.Piece(info.Piece(0)).(*filePieceImpl).t.io
		for i, want := range []string{"abcd", "efgh"} {
			var data bytes.Buffer
			_, err := restored.Piece(info.Piece(i)).(io.WriterTo).WriteTo(&data)
			qt.Assert(t, qt.IsNil(err))
			qt.Assert(t, qt.Equals(data.String(), want))
		}
		qt.Assert(t, qt.IsNil(cachedStorageFile(restoredIO, firstName)))
		qt.Assert(t, qt.IsNil(cachedStorageFile(restoredIO, secondName)))
	})
}

func TestShortFile(t *testing.T) {
	td := t.TempDir()
	s := NewFile(td)
	defer s.Close()
	info := &metainfo.Info{
		Name:        "a",
		Length:      2,
		PieceLength: missinggo.MiB,
		Pieces:      make([]byte, 20),
	}
	ts, err := s.OpenTorrent(context.Background(), info, metainfo.Hash{})
	qt.Assert(t, qt.IsNil(err))
	defer ts.Close()
	f, err := os.Create(filepath.Join(td, "a"))
	qt.Assert(t, qt.IsNil(err))
	err = f.Truncate(1)
	qt.Assert(t, qt.IsNil(err))
	f.Close()
	var buf bytes.Buffer
	p := info.Piece(0)
	n, err := io.Copy(&buf, io.NewSectionReader(ts.Piece(p), 0, p.Length()))
	qt.Check(t, qt.Equals(n, int64(1)))
	switch err {
	case nil, io.EOF:
	default:
		t.Fatalf("unexpected error: %v", err)
	}
}

// The memory mapped implementation faults when a mapped file is replaced or
// truncated by something else, so clients that share their files with another
// writer need a way to ask for the classic one.
func TestDisableMmapSelectsTheClassicFileIo(t *testing.T) {
	if _, ok := (NewFileClientOpts{DisableMmap: true}).fileIo().(*classicFileIo); !ok {
		t.Fatalf("DisableMmap gives %T, want the classic file io", (NewFileClientOpts{DisableMmap: true}).fileIo())
	}
	def := NewFileClientOpts{}.fileIo()
	if _, ok := def.(*classicFileIo); ok != (os.Getenv("TORRENT_STORAGE_DEFAULT_FILE_IO") == "classic") {
		t.Fatalf("default file io is %T, which does not follow TORRENT_STORAGE_DEFAULT_FILE_IO=%q",
			def, os.Getenv("TORRENT_STORAGE_DEFAULT_FILE_IO"))
	}
}

// Pieces spanning an empty file in the middle of a torrent are written and read like any other.
func TestPiecesSpanningEmptyFile(t *testing.T) {
	for _, disableMmap := range []bool{false, true} {
		t.Run(fmt.Sprintf("DisableMmap=%v", disableMmap), func(t *testing.T) {
			info := &metainfo.Info{
				Name:        "t",
				PieceLength: 4,
				Pieces:      make([]byte, 20*4),
				Files: []metainfo.FileInfo{
					{Path: []string{"a"}, Length: 6},
					{Path: []string{"empty"}, Length: 0},
					{Path: []string{"b"}, Length: 10},
				},
			}
			dir := t.TempDir()
			s := NewFileOpts(NewFileClientOpts{
				ClientBaseDir:   dir,
				PieceCompletion: NewMapPieceCompletion(),
				DisableMmap:     disableMmap,
			})
			defer s.Close()
			tor, err := s.OpenTorrent(context.Background(), info, metainfo.Hash{})
			qt.Assert(t, qt.IsNil(err))
			defer tor.Close()
			data := []byte("abcdefghijklmnop")
			for i := range 4 {
				p := tor.Piece(info.Piece(i))
				_, err := p.WriteAt(data[i*4:i*4+4], 0)
				qt.Assert(t, qt.IsNil(err), qt.Commentf("piece %v", i))
				qt.Assert(t, qt.IsNil(p.MarkComplete()))
			}
			for i := range 4 {
				p := tor.Piece(info.Piece(i))
				b := make([]byte, 4)
				_, err := p.ReadAt(b, 0)
				qt.Check(t, qt.IsNil(err), qt.Commentf("piece %v", i))
				qt.Check(t, qt.Equals(string(b), string(data[i*4:i*4+4])))
				var buf bytes.Buffer
				_, err = p.(io.WriterTo).WriteTo(&buf)
				qt.Check(t, qt.IsNil(err))
				qt.Check(t, qt.Equals(buf.String(), string(data[i*4:i*4+4])))
			}
			// The empty file is there, and no part file was made for it.
			fi, err := os.Stat(filepath.Join(dir, "t", "empty"))
			qt.Assert(t, qt.IsNil(err))
			qt.Check(t, qt.Equals(fi.Size(), int64(0)))
			_, err = os.Stat(filepath.Join(dir, "t", "empty.part"))
			qt.Check(t, qt.ErrorIs(err, os.ErrNotExist))
		})
	}
}
