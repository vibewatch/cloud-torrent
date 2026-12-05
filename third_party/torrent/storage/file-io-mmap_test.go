package storage

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-quicktest/qt"
)

func testFileIoImplementations(t *testing.T, run func(*testing.T, fileIo)) {
	t.Helper()
	for _, impl := range []struct {
		name string
		new  func() fileIo
	}{
		{"classic", newClassicFileIo},
		{"mmap", func() fileIo { return &mmapFileIo{modes: defaultFileModes} }},
	} {
		t.Run(impl.name, func(t *testing.T) {
			backend := impl.new()
			t.Cleanup(func() { qt.Check(t, qt.IsNil(backend.Close())) })
			run(t, backend)
		})
	}
}

func storageHandleFile(handle any) *os.File {
	switch h := handle.(type) {
	case classicFileWriter:
		return h.File
	case classicFileReader:
		return h.File
	case *classicBorrowedFileReader:
		return h.f
	case *mmapSharedFileHandle:
		return h.f.f
	case *mmapFileHandle:
		return h.shared.f.f
	case *os.File:
		return h
	default:
		panic("unexpected storage handle")
	}
}

func cachedStorageFile(backend fileIo, name string) *os.File {
	switch b := backend.(type) {
	case *classicFileIo:
		if f := b.writers[name]; f != nil {
			return f.File
		}
	case *mmapFileIo:
		if f := b.paths[name]; f != nil {
			return f.f
		}
	}
	return nil
}

func TestCompletedFileReleasesResourcesAfterReadersFinish(t *testing.T) {
	testFileIoImplementations(t, func(t *testing.T, backend fileIo) {
		name := filepath.Join(t.TempDir(), "complete.bin")
		writer, err := backend.openForWrite(name, 5)
		qt.Assert(t, qt.IsNil(err))
		t.Cleanup(func() { _ = writer.Close() })
		fd := storageHandleFile(writer)
		_, err = writer.WriteAt([]byte("hello"), 0)
		qt.Assert(t, qt.IsNil(err))
		qt.Assert(t, qt.IsNil(writer.Close()))
		qt.Assert(t, qt.Equals(cachedStorageFile(backend, name), fd))

		reader, err := backend.openForRead(name)
		qt.Assert(t, qt.IsNil(err))
		t.Cleanup(func() { _ = reader.Close() })
		qt.Assert(t, qt.IsNil(backend.setFileComplete(name, true)))
		qt.Assert(t, qt.IsNil(cachedStorageFile(backend, name)))
		_, err = fd.Stat()
		qt.Assert(t, qt.IsNil(err))
		data, err := io.ReadAll(reader)
		qt.Assert(t, qt.IsNil(err))
		qt.Assert(t, qt.DeepEquals(data, []byte("hello")))
		qt.Assert(t, qt.IsNil(reader.Close()))
		_, err = fd.Stat()
		qt.Assert(t, qt.IsTrue(errors.Is(err, os.ErrClosed)))

		seed, err := backend.openForSharedRead(name)
		qt.Assert(t, qt.IsNil(err))
		t.Cleanup(func() { _ = seed.Close() })
		seedFD := storageHandleFile(seed)
		buf := make([]byte, 5)
		n, err := seed.ReadAt(buf, 0)
		qt.Assert(t, qt.IsTrue(err == nil || err == io.EOF))
		qt.Assert(t, qt.Equals(n, 5))
		qt.Assert(t, qt.DeepEquals(buf, []byte("hello")))
		qt.Assert(t, qt.IsNil(seed.Close()))
		qt.Assert(t, qt.IsNil(cachedStorageFile(backend, name)))
		_, err = seedFD.Stat()
		qt.Assert(t, qt.IsTrue(errors.Is(err, os.ErrClosed)))

		qt.Assert(t, qt.IsNil(backend.setFileComplete(name, false)))
		retry, err := backend.openForWrite(name, 5)
		qt.Assert(t, qt.IsNil(err))
		t.Cleanup(func() { _ = retry.Close() })
		_, err = retry.WriteAt([]byte("world"), 0)
		qt.Assert(t, qt.IsNil(err))
		qt.Assert(t, qt.IsNil(retry.Close()))
		retryFD := storageHandleFile(retry)
		qt.Assert(t, qt.Equals(cachedStorageFile(backend, name), retryFD))
		qt.Assert(t, qt.IsNil(backend.setFileComplete(name, true)))
		_, err = retryFD.Stat()
		qt.Assert(t, qt.IsTrue(errors.Is(err, os.ErrClosed)))
		data, err = os.ReadFile(name)
		qt.Assert(t, qt.IsNil(err))
		qt.Assert(t, qt.DeepEquals(data, []byte("world")))
	})
}

// Note this is AI slop with some modifications. Test if writes to mmap without sync or flush are
// detected by a subsequent seek data. It would appear they are since the mmap is created from the
// file descriptor used for the seek, and probably because we're in the same process so MAP_SHARED
// kicks in.
func TestFileIoImplementationsSeekDataDetection(t *testing.T) {
	testData := []byte{0x42}
	writeOffset := int64(1234567) // Large enough for sparse files to kick in.
	const fileSize = 12345678

	implementations := []struct {
		name   string
		fileIo fileIo
	}{
		{"classic", newClassicFileIo()},
		{"mmap", &mmapFileIo{}},
	}

	for _, impl := range implementations {
		t.Run(impl.name, func(t *testing.T) {
			// Create temporary directory and file
			tempDir := t.TempDir()
			// Close the fileIo after TempDir is registered so this cleanup runs
			// first (LIFO), releasing mmap handles before TempDir removal.
			t.Cleanup(func() { impl.fileIo.Close() })
			t.Logf("tempDir: %s", tempDir)
			testFile := filepath.Join(tempDir, "test.dat")

			// Create empty file
			f, err := os.Create(testFile)
			qt.Assert(t, qt.IsNil(err))
			f.Close()

			// Open for write and write a byte without flushing
			writer, err := impl.fileIo.openForWrite(testFile, fileSize)
			qt.Assert(t, qt.IsNil(err))

			_, err = writer.WriteAt(testData, writeOffset)
			qt.Assert(t, qt.IsNil(err))

			// Close writer (but note: we didn't call flush)
			err = writer.Close()
			qt.Assert(t, qt.IsNil(err))

			// Open for read and test seekData detection
			reader, err := impl.fileIo.openForRead(testFile)
			qt.Assert(t, qt.IsNil(err))
			defer reader.Close()

			// Use seekDataOrEof to detect data
			dataPos, err := reader.seekDataOrEof(writeOffset)
			qt.Assert(t, qt.IsNil(err))
			qt.Assert(t, qt.Equals(dataPos, writeOffset))

			var buf bytes.Buffer
			written, err := reader.writeToN(&buf, 1)
			qt.Assert(t, qt.IsNil(err))
			qt.Assert(t, qt.Equals(written, 1))
			qt.Assert(t, qt.DeepEquals(buf.Bytes(), testData))
		})
	}
}
