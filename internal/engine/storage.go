package engine

import (
	"context"
	"log"
	"sync"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

type validatedStorage struct {
	storage.ClientImplCloser
	mu       sync.Mutex
	rejected map[metainfo.Hash]chan error
}

func (s *validatedStorage) rejection(hash metainfo.Hash) chan error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rejected == nil {
		s.rejected = make(map[metainfo.Hash]chan error)
	}
	if s.rejected[hash] == nil {
		s.rejected[hash] = make(chan error, 1)
	}
	return s.rejected[hash]
}

func (s *validatedStorage) forgetRejection(hash metainfo.Hash, channel chan error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rejected[hash] == channel {
		delete(s.rejected, hash)
	}
}

func (s *validatedStorage) OpenTorrent(ctx context.Context, info *metainfo.Info, hash metainfo.Hash) (storage.TorrentImpl, error) {
	// Async magnet metadata opens storage before the engine's GotInfo watcher.
	if err := validateInfoPaths(info); err != nil {
		log.Printf("Reject torrent metadata before opening storage: %v", err)
		// Storage runs under the torrent client's lock; notify without taking
		// the engine lock or blocking repeated delivery of the same rejection.
		select {
		case s.rejection(hash) <- err:
		default:
		}
		return storage.TorrentImpl{}, err
	}
	return s.ClientImplCloser.OpenTorrent(ctx, info, hash)
}
