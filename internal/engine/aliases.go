package engine

import (
	"bytes"
	"errors"
	"slices"

	"github.com/anacrolix/torrent"
)

func (e *Engine) reconcileAliasesLocked() error {
	for _, entry := range e.ts {
		spec, err := entryMetadataSpec(entry)
		if err != nil {
			entry.Error, entry.Started, entry.metadataReady = err.Error(), false, false
			if e.client != nil {
				e.applyLocked(entry)
			}
			continue
		}
		if spec != nil {
			if err := e.mergeKnownAliasesLocked(entry, spec); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) mergeAliasesLocked(keep *Torrent) error {
	spec, err := entryMetadataSpec(keep)
	if err != nil || spec == nil {
		return err
	}
	return e.mergeKnownAliasesLocked(keep, spec)
}

func entryMetadataSpec(keep *Torrent) (*torrent.TorrentSpec, error) {
	if keep.ext != nil || keep.t == nil || keep.t.Info() == nil {
		return nil, nil
	}
	mi := keep.t.Metainfo()
	if err := validateInfo(mi.InfoBytes); err != nil {
		return nil, err
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&mi)
	if err != nil {
		return nil, err
	}
	expected, err := torrent.TorrentSpecFromMagnetUri(keep.magnet)
	if err != nil {
		return nil, err
	}
	if err := validateInfoHashes(expected, spec); err != nil {
		return nil, err
	}
	return spec, nil
}

func (e *Engine) mergeKnownAliasesLocked(keep *Torrent, spec *torrent.TorrentSpec) error {
	hashes := specInfoHashes(spec)
	var duplicates []*Torrent
	for _, other := range e.ts {
		if other == keep || !slices.Contains(hashes, other.InfoHash) {
			continue
		}
		if other.ext != nil {
			return errors.New("torrent metadata conflicts with an existing external transfer")
		}
		if other.t == nil {
			continue
		}
		if other.t.Info() != nil && !bytes.Equal(other.t.Metainfo().InfoBytes, spec.InfoBytes) {
			return errors.New("conflicting metadata for the same torrent identity")
		}
		duplicates = append(duplicates, other)
	}
	if len(duplicates) == 0 {
		keep.metadataReady = true
		return nil
	}

	before := *keep
	contributors := append([]*Torrent{keep}, duplicates...)
	started := false
	for _, entry := range contributors {
		started = started || entry.Started
		original, err := torrent.TorrentSpecFromMagnetUri(entry.magnet)
		if err != nil {
			return err
		}
		spec.Trackers = append(spec.Trackers, original.Trackers...)
		spec.Webseeds = append(spec.Webseeds, original.Webseeds...)
		spec.Sources = append(spec.Sources, original.Sources...)
		spec.PeerAddrs = append(spec.PeerAddrs, original.PeerAddrs...)
	}
	review, queueOrder, completedAt := mergedLifecycle(contributors, started)
	allFiles, selected := false, make(map[string]bool)
	for _, entry := range contributors {
		// A paused duplicate must not expand an active partial selection.
		if started && !entry.Started {
			continue
		}
		allFiles = allFiles || entry.allFiles
		for name, enabled := range entry.selected {
			if enabled {
				selected[name] = true
			}
		}
	}
	keep.Started, keep.Review = started, review
	keep.allFiles, keep.selected = allFiles, selected
	keep.queueOrder, keep.CompletedAt = queueOrder, completedAt
	keep.metadataReady = true
	keep.magnet = specMagnet(spec)
	uploaded := make([]int64, len(duplicates))
	for i, other := range duplicates {
		uploaded[i] = other.uploadedTotal()
		keep.uploadedBase = addUploaded(keep.uploadedBase, uploaded[i])
		delete(e.ts, other.InfoHash)
	}
	// Checkpoint the consolidated selection before releasing duplicate handles.
	if err := e.saveLocked(); err != nil {
		*keep = before
		for _, other := range duplicates {
			e.ts[other.InfoHash] = other
		}
		return err
	}
	if e.client == nil {
		return nil
	}
	keep.t.DisallowDataDownload()
	keep.t.DisallowDataUpload()
	for i, other := range duplicates {
		if err := keep.t.DropDuplicate(other.t); err != nil {
			return err
		}
		keep.uploadedBase = addUploaded(keep.uploadedBase, other.uploadedTotal()-uploaded[i])
	}
	if err := keep.t.MergeSpec(spec); err != nil {
		return err
	}
	e.scheduleLocked(true)
	return nil
}

func mergedLifecycle(contributors []*Torrent, started bool) (review bool, queueOrder uint64, completedAt int64) {
	review = true
	completionKnown := true
	for _, entry := range contributors {
		review = review && entry.Review
		if started && !entry.Started {
			continue
		}
		if entry.queueOrder != 0 && (queueOrder == 0 || entry.queueOrder < queueOrder) {
			queueOrder = entry.queueOrder
		}
		if entry.CompletedAt == 0 {
			completionKnown = false
		} else if entry.CompletedAt > completedAt {
			completedAt = entry.CompletedAt
		}
	}
	if !completionKnown {
		completedAt = 0
	}
	return review && !started, queueOrder, completedAt
}
