package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func benchmarkEngine(b *testing.B, files, piecesPerFile int) *Engine {
	b.Helper()
	e := testEngine(b, testConfig(b))
	info := metainfo.Info{
		Name: "benchmark", PieceLength: 16384,
		Pieces: make([]byte, files*piecesPerFile*20),
	}
	for i := range files {
		info.Files = append(info.Files, metainfo.FileInfo{
			Length: int64(piecesPerFile * 16384), Path: []string{fmt.Sprintf("%05d.bin", i)},
		})
	}
	data, err := bencode.Marshal(info)
	if err != nil {
		b.Fatal(err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
	if err != nil {
		b.Fatal(err)
	}
	spec.DisableInitialPieceCheck = true
	if err := e.NewTorrent(spec); err != nil {
		b.Fatal(err)
	}
	e.GetTorrents()
	return e
}

func BenchmarkGetTorrents(b *testing.B) {
	for _, shape := range []struct {
		name           string
		files, perFile int
	}{{"LargeFile", 1, 8192}, {"ManyFiles", 512, 4}} {
		b.Run(shape.name, func(b *testing.B) {
			e := benchmarkEngine(b, shape.files, shape.perFile)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				e.GetTorrents()
			}
		})
	}
}

func BenchmarkGetTorrentSummaries(b *testing.B) {
	for _, shape := range []struct {
		name           string
		files, perFile int
	}{{"LargeFile", 1, 8192}, {"ManyFiles", 512, 4}} {
		b.Run(shape.name, func(b *testing.B) {
			e := benchmarkEngine(b, shape.files, shape.perFile)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				e.GetTorrentSummaries()
			}
		})
	}
}

func BenchmarkGetTorrentFiles(b *testing.B) {
	e := benchmarkEngine(b, 512, 4)
	hash := ""
	for key := range e.GetTorrentSummaries() {
		hash = key
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := e.GetTorrentFiles(hash); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadinessViaSnapshot(b *testing.B) {
	e := benchmarkEngine(b, 512, 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		snapshotReady(e, "benchmark/00511.bin")
	}
}

func BenchmarkFilesReady(b *testing.B) {
	e := benchmarkEngine(b, 512, 4)
	names := []string{"benchmark/00511.bin"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		e.FilesReady(names)
	}
}

func snapshotReady(e *Engine, name string) bool {
	for _, t := range e.GetTorrents() {
		for _, f := range t.Files {
			if (f.Path == name || strings.HasPrefix(f.Path, name+"/")) && f.Downloaded < f.Size {
				return false
			}
		}
	}
	return true
}
