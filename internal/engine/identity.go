package engine

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

func normalizeInfoHash(value string) (string, error) {
	if len(value) != 40 && len(value) != 64 {
		return "", errors.New("infohash must contain 40 hexadecimal characters for v1 or 64 for v2")
	}
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return "", errors.New("invalid hexadecimal infohash")
	}
	return hex.EncodeToString(decoded), nil
}

func validateTorrentIdentity(spec *torrent.TorrentSpec) error {
	if spec.InfoHash == (metainfo.Hash{}) && !spec.InfoHashV2.Ok {
		return errors.New("torrent must have a v1 or v2 infohash")
	}
	if spec.InfoHashV2.Ok {
		short := *spec.InfoHashV2.Value.ToShort()
		if short == (metainfo.Hash{}) {
			return errors.New("torrent v2 short infohash must be nonzero")
		}
		if spec.InfoHash == short {
			return errors.New("torrent v1 and v2 short infohashes must be distinct")
		}
	}
	return nil
}

func specInfoHashes(spec *torrent.TorrentSpec) []string {
	var hashes []string
	if spec.InfoHash != (metainfo.Hash{}) {
		hashes = append(hashes, spec.InfoHash.HexString())
	}
	if spec.InfoHashV2.Ok {
		hashes = append(hashes, spec.InfoHashV2.Value.HexString())
	}
	return hashes
}

func validateInfoHashes(expected, actual *torrent.TorrentSpec) error {
	hashes := specInfoHashes(actual)
	for _, hash := range specInfoHashes(expected) {
		if !slices.Contains(hashes, hash) {
			return errors.New("torrent infohash does not match metadata")
		}
	}
	return nil
}

func (e *Engine) lookupIdentityLocked(hash string) (*Torrent, error) {
	var short metainfo.Hash
	if err := short.FromHexString(hash[:40]); err != nil {
		return nil, err
	}
	source, ok := e.client.Torrent(short)
	if !ok {
		return nil, nil
	}
	for _, entry := range e.ts {
		if entry.t != source {
			continue
		}
		spec, err := torrent.TorrentSpecFromMagnetUri(entry.magnet)
		if err != nil {
			return nil, err
		}
		if source.Info() != nil {
			mi := source.Metainfo()
			spec, err = torrent.TorrentSpecFromMetaInfoErr(&mi)
			if err != nil {
				return nil, err
			}
		}
		if !slices.Contains(specInfoHashes(spec), hash) {
			return nil, fmt.Errorf("torrent infohash %s conflicts with an existing short hash", hash)
		}
		return entry, nil
	}
	return nil, errors.New("torrent engine returned an unmanaged torrent")
}
