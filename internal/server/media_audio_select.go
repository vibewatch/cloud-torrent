package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"log"
	"math/bits"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const (
	maxMatroskaTracksBytes = 1 << 20  // 1 MiB safety cap for Matroska Tracks element
	maxMP4MoovBytes        = 32 << 20 // 32 MiB safety cap for MP4 moov atom
)

func parseAudioTrackQuery(r *http.Request) (int, bool) {
	if r == nil || r.URL.Query().Get("save") == "1" {
		return 0, false
	}
	raw := strings.TrimSpace(r.URL.Query().Get("audio"))
	if raw == "" {
		return 0, false
	}
	idx, err := strconv.Atoi(raw)
	if err != nil || idx < 0 || idx > 255 {
		return 0, false
	}
	return idx, true
}

func wrapAudioSelectedContent(rs io.ReadSeeker, size int64, fileName string, targetStreamIndex int) (io.ReadSeeker, bool) {
	if rs == nil || size <= 32 || targetStreamIndex < 0 {
		return rs, false
	}
	ext := strings.ToLower(path.Ext(fileName))
	var (
		patchOffset int64
		patchBytes  []byte
		ok          bool
	)
	switch ext {
	case ".mkv", ".webm", ".mka":
		patchOffset, patchBytes, ok = buildMatroskaAudioTrackPatch(rs, size, targetStreamIndex)
	case ".mp4", ".m4v", ".mov":
		patchOffset, patchBytes, ok = buildMP4AudioTrackPatch(rs, size, targetStreamIndex)
	}
	_, _ = rs.Seek(0, io.SeekStart)
	if !ok || len(patchBytes) == 0 {
		log.Printf("[playback] native-audio-patch unavailable file=%q stream=%d", fileName, targetStreamIndex)
		return rs, false
	}
	return &overlayReadSeeker{
		base:        rs,
		size:        size,
		patchOffset: patchOffset,
		patch:       patchBytes,
	}, true
}

type overlayReadSeeker struct {
	base        io.ReadSeeker
	size        int64
	pos         int64
	patchOffset int64
	patch       []byte
}

func (o *overlayReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = o.pos + offset
	case io.SeekEnd:
		target = o.size + offset
	default:
		return o.pos, errors.New("invalid seek whence")
	}
	if target < 0 {
		return o.pos, errors.New("negative seek position")
	}
	actual, err := o.base.Seek(target, io.SeekStart)
	if err != nil {
		return o.pos, err
	}
	o.pos = actual
	return actual, nil
}

func (o *overlayReadSeeker) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	startPos := o.pos
	n, err := o.base.Read(p)
	if n > 0 {
		o.pos = startPos + int64(n)
		readEnd := o.pos
		patchEnd := o.patchOffset + int64(len(o.patch))
		overlapStart := max(startPos, o.patchOffset)
		overlapEnd := min(readEnd, patchEnd)
		if overlapStart < overlapEnd {
			dstOff := int(overlapStart - startPos)
			srcOff := int(overlapStart - o.patchOffset)
			span := int(overlapEnd - overlapStart)
			copy(p[dstOff:dstOff+span], o.patch[srcOff:srcOff+span])
		}
	}
	return n, err
}

func readEBMLVint(buf []byte, pos int, keepMarker bool) (val uint64, next int, unknown bool, ok bool) {
	if pos < 0 || pos >= len(buf) {
		return 0, 0, false, false
	}
	b0 := buf[pos]
	if b0 == 0 {
		return 0, 0, false, false
	}
	length := bits.LeadingZeros8(b0) + 1
	if pos+length > len(buf) {
		return 0, 0, false, false
	}
	if keepMarker {
		val = uint64(b0)
	} else {
		marker := byte(0x80 >> (length - 1))
		val = uint64(b0 & (marker - 1))
	}
	for i := 1; i < length; i++ {
		val = (val << 8) | uint64(buf[pos+i])
	}
	if !keepMarker {
		allOnes := (uint64(1) << (7 * length)) - 1
		unknown = val == allOnes
	}
	return val, pos + length, unknown, true
}

func readAtOffset(rs io.ReadSeeker, offset int64, buf []byte) (int, error) {
	if _, err := rs.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(rs, buf)
}

func buildMatroskaAudioTrackPatch(rs io.ReadSeeker, fileSize int64, targetStreamIndex int) (int64, []byte, bool) {
	headLen := int(min(fileSize, int64(256)))
	head := make([]byte, headLen)
	if _, err := readAtOffset(rs, 0, head); err != nil {
		return 0, nil, false
	}
	ebmlID, p, _, ok := readEBMLVint(head, 0, true)
	if !ok || ebmlID != 0x1A45DFA3 {
		return 0, nil, false
	}
	ebmlSize, p, ebmlUnknown, ok := readEBMLVint(head, p, false)
	if !ok || ebmlUnknown || ebmlSize > uint64(fileSize-int64(p)) {
		return 0, nil, false
	}
	segStart := int64(p) + int64(ebmlSize)
	if fileSize-segStart < 16 {
		return 0, nil, false
	}
	var segHdr [16]byte
	n, err := readAtOffset(rs, segStart, segHdr[:int(min(int64(len(segHdr)), fileSize-segStart))])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, nil, false
	}
	segID, sp, _, ok := readEBMLVint(segHdr[:n], 0, true)
	if !ok || segID != 0x18538067 {
		return 0, nil, false
	}
	segSize, sp, segUnknown, ok := readEBMLVint(segHdr[:n], sp, false)
	if !ok {
		return 0, nil, false
	}
	cursor := segStart + int64(sp)
	segEnd := fileSize
	if !segUnknown && segSize < uint64(segEnd-cursor) {
		segEnd = cursor + int64(segSize)
	}

	var hdrBuf [16]byte
	for elems := 0; elems < 48 && cursor+2 < segEnd; elems++ {
		want := int(min(int64(len(hdrBuf)), segEnd-cursor))
		if _, err := readAtOffset(rs, cursor, hdrBuf[:want]); err != nil {
			return 0, nil, false
		}
		eid, ep, _, ok := readEBMLVint(hdrBuf[:want], 0, true)
		if !ok {
			return 0, nil, false
		}
		esize, ep, eUnknown, ok := readEBMLVint(hdrBuf[:want], ep, false)
		if !ok {
			return 0, nil, false
		}
		// Stop before media clusters; Tracks always precedes Cluster in seekable Matroska/WebM files.
		if eid == 0x1F43B675 || eUnknown {
			return 0, nil, false
		}
		bodyStart := cursor + int64(ep)
		if esize > uint64(segEnd-bodyStart) {
			return 0, nil, false
		}
		bodyEnd := bodyStart + int64(esize)
		if eid == 0x1654AE6B {
			if esize < 8 || esize > maxMatroskaTracksBytes {
				return 0, nil, false
			}
			payload := make([]byte, int(esize))
			if _, err := readAtOffset(rs, bodyStart, payload); err != nil {
				return 0, nil, false
			}
			patched, ok := reorderMatroskaTracksPayload(payload, targetStreamIndex)
			if !ok {
				return 0, nil, false
			}
			return bodyStart, patched, true
		}
		cursor = bodyEnd
	}
	return 0, nil, false
}

func reorderMatroskaTracksPayload(payload []byte, targetStreamIndex int) ([]byte, bool) {
	out := bytes.Clone(payload)
	childrenStart := 0
	tracksCRCValOff := -1
	if cid, np, cUnknown, ok := readEBMLVint(out, 0, true); ok && !cUnknown && cid == 0xBF {
		csize, dataStart, sizeUnknown, ok := readEBMLVint(out, np, false)
		if !ok || sizeUnknown || csize > uint64(len(out)-dataStart) {
			return nil, false
		}
		if csize == 4 {
			tracksCRCValOff = dataStart
		}
		childrenStart = dataStart + int(csize)
	}

	type mkvChild struct {
		raw       []byte
		isAudio   bool
		streamIdx int
	}
	var children []mkvChild
	streamIdx := 0
	audioCount := 0
	foundTarget := false

	for q := childrenStart; q < len(out); {
		cid, nq, _, ok := readEBMLVint(out, q, true)
		if !ok {
			return nil, false
		}
		csize, dataStart, sizeUnknown, ok := readEBMLVint(out, nq, false)
		if !ok || sizeUnknown || csize > uint64(len(out)-dataStart) {
			return nil, false
		}
		childEnd := dataStart + int(csize)
		rawChild := bytes.Clone(out[q:childEnd])
		if cid == 0xAE {
			hdrLen := dataStart - q
			entryCRCValOff := -1
			r := hdrLen
			if ecid, nr, _, ok := readEBMLVint(rawChild, r, true); ok && ecid == 0xBF {
				ecsize, edata, eunk, ok := readEBMLVint(rawChild, nr, false)
				if !ok || eunk || ecsize > uint64(len(rawChild)-edata) {
					return nil, false
				}
				if ecsize == 4 {
					entryCRCValOff = edata
				}
				r = edata + int(ecsize)
			}
			entryCRCBodyStart := r
			trackType := -1
			flagDefaultOff := -1
			flagEnabledOff := -1
			for r < len(rawChild) {
				scid, nr, _, ok := readEBMLVint(rawChild, r, true)
				if !ok {
					return nil, false
				}
				scsize, sdata, sunk, ok := readEBMLVint(rawChild, nr, false)
				if !ok || sunk || scsize > uint64(len(rawChild)-sdata) {
					return nil, false
				}
				if scsize == 1 {
					switch scid {
					case 0x83:
						trackType = int(rawChild[sdata])
					case 0x88:
						flagDefaultOff = sdata
					case 0xB9:
						flagEnabledOff = sdata
					}
				}
				r = sdata + int(scsize)
			}
			isAudio := trackType == 2
			if isAudio {
				audioCount++
				if streamIdx == targetStreamIndex {
					foundTarget = true
					if flagDefaultOff >= 0 {
						rawChild[flagDefaultOff] = 1
					}
					if flagEnabledOff >= 0 {
						rawChild[flagEnabledOff] = 1
					}
				} else if flagDefaultOff >= 0 {
					rawChild[flagDefaultOff] = 0
				}
				if entryCRCValOff >= 0 {
					crc := crc32.ChecksumIEEE(rawChild[entryCRCBodyStart:])
					binary.LittleEndian.PutUint32(rawChild[entryCRCValOff:entryCRCValOff+4], crc)
				}
			}
			children = append(children, mkvChild{raw: rawChild, isAudio: isAudio, streamIdx: streamIdx})
			streamIdx++
		} else {
			children = append(children, mkvChild{raw: rawChild, streamIdx: -1})
		}
		q = childEnd
	}
	if audioCount < 2 || !foundTarget {
		return nil, false
	}

	firstAudioSlot := -1
	var selected mkvChild
	var otherAudios []mkvChild
	var nonAudios []mkvChild
	beforeFirstAudio := 0
	for i, ch := range children {
		if ch.isAudio {
			if firstAudioSlot < 0 {
				firstAudioSlot = i
			}
			if ch.streamIdx == targetStreamIndex {
				selected = ch
			} else {
				otherAudios = append(otherAudios, ch)
			}
		} else {
			if firstAudioSlot < 0 {
				beforeFirstAudio++
			}
			nonAudios = append(nonAudios, ch)
		}
	}

	writePos := childrenStart
	appendChild := func(ch mkvChild) {
		copy(out[writePos:writePos+len(ch.raw)], ch.raw)
		writePos += len(ch.raw)
	}
	for _, ch := range nonAudios[:beforeFirstAudio] {
		appendChild(ch)
	}
	appendChild(selected)
	for _, ch := range otherAudios {
		appendChild(ch)
	}
	for _, ch := range nonAudios[beforeFirstAudio:] {
		appendChild(ch)
	}
	if writePos != len(out) {
		return nil, false
	}
	if tracksCRCValOff >= 0 {
		crc := crc32.ChecksumIEEE(out[childrenStart:])
		binary.LittleEndian.PutUint32(out[tracksCRCValOff:tracksCRCValOff+4], crc)
	}
	return out, true
}

func buildMP4AudioTrackPatch(rs io.ReadSeeker, fileSize int64, targetStreamIndex int) (int64, []byte, bool) {
	var hdr [16]byte
	cursor := int64(0)
	for boxes := 0; boxes < 64 && cursor+8 <= fileSize; boxes++ {
		want := int(min(int64(len(hdr)), fileSize-cursor))
		if _, err := readAtOffset(rs, cursor, hdr[:want]); err != nil {
			return 0, nil, false
		}
		size32 := binary.BigEndian.Uint32(hdr[0:4])
		boxType := string(hdr[4:8])
		hdrLen := int64(8)
		boxSize := int64(size32)
		if size32 == 1 {
			if want < 16 {
				return 0, nil, false
			}
			u64 := binary.BigEndian.Uint64(hdr[8:16])
			if u64 > uint64(fileSize-cursor) {
				return 0, nil, false
			}
			boxSize = int64(u64)
			hdrLen = 16
		} else if size32 == 0 {
			boxSize = fileSize - cursor
		}
		if boxSize < hdrLen || cursor+boxSize > fileSize {
			return 0, nil, false
		}
		if boxType == "moov" {
			bodyStart := cursor + hdrLen
			bodyLen := boxSize - hdrLen
			if bodyLen < 16 || bodyLen > maxMP4MoovBytes {
				return 0, nil, false
			}
			payload := make([]byte, int(bodyLen))
			if _, err := readAtOffset(rs, bodyStart, payload); err != nil {
				return 0, nil, false
			}
			patched, ok := reorderMP4MoovPayload(payload, targetStreamIndex)
			if !ok {
				return 0, nil, false
			}
			return bodyStart, patched, true
		}
		cursor += boxSize
	}
	return 0, nil, false
}

func parseMP4BoxHeader(buf []byte, pos int) (boxType string, hdrLen int, totalLen int, ok bool) {
	if pos+8 > len(buf) {
		return "", 0, 0, false
	}
	size32 := binary.BigEndian.Uint32(buf[pos : pos+4])
	boxType = string(buf[pos+4 : pos+8])
	hdrLen = 8
	totalLen = int(size32)
	if size32 == 1 {
		if pos+16 > len(buf) {
			return "", 0, 0, false
		}
		u64 := binary.BigEndian.Uint64(buf[pos+8 : pos+16])
		if u64 > uint64(len(buf)-pos) {
			return "", 0, 0, false
		}
		hdrLen = 16
		totalLen = int(u64)
	} else if size32 == 0 {
		totalLen = len(buf) - pos
	}
	if totalLen < hdrLen || pos+totalLen > len(buf) {
		return "", 0, 0, false
	}
	return boxType, hdrLen, totalLen, true
}

func reorderMP4MoovPayload(payload []byte, targetStreamIndex int) ([]byte, bool) {
	type mp4Child struct {
		raw       []byte
		isAudio   bool
		streamIdx int
	}
	var children []mp4Child
	streamIdx := 0
	audioCount := 0
	foundTarget := false

	for q := 0; q < len(payload); {
		btype, hdrLen, totalLen, ok := parseMP4BoxHeader(payload, q)
		if !ok {
			return nil, false
		}
		rawChild := bytes.Clone(payload[q : q+totalLen])
		if btype == "trak" {
			isAudio := false
			tkhdFlagsOff := -1
			for r := hdrLen; r < len(rawChild); {
				tbType, tbHdr, tbLen, ok := parseMP4BoxHeader(rawChild, r)
				if !ok {
					return nil, false
				}
				if tbType == "tkhd" && tbLen >= tbHdr+4 {
					tkhdFlagsOff = r + tbHdr + 1 // 24-bit flags follow 1-byte version
				} else if tbType == "mdia" {
					for m := r + tbHdr; m < r+tbLen; {
						mbType, mbHdr, mbLen, ok := parseMP4BoxHeader(rawChild[:r+tbLen], m)
						if !ok {
							return nil, false
						}
						if mbType == "hdlr" && mbLen >= mbHdr+12 {
							if string(rawChild[m+mbHdr+8:m+mbHdr+12]) == "soun" {
								isAudio = true
							}
						}
						m += mbLen
					}
				}
				r += tbLen
			}
			if isAudio {
				audioCount++
				if streamIdx == targetStreamIndex {
					foundTarget = true
					if tkhdFlagsOff >= 0 {
						rawChild[tkhdFlagsOff+2] |= 0x03 // Track_enabled | Track_in_movie
					}
				} else if tkhdFlagsOff >= 0 {
					rawChild[tkhdFlagsOff+2] &^= 0x03
				}
			}
			children = append(children, mp4Child{raw: rawChild, isAudio: isAudio, streamIdx: streamIdx})
			streamIdx++
		} else {
			children = append(children, mp4Child{raw: rawChild, streamIdx: -1})
		}
		q += totalLen
	}
	if audioCount < 2 || !foundTarget {
		return nil, false
	}

	firstAudioSlot := -1
	var selected mp4Child
	var otherAudios []mp4Child
	var nonAudios []mp4Child
	beforeFirstAudio := 0
	for i, ch := range children {
		if ch.isAudio {
			if firstAudioSlot < 0 {
				firstAudioSlot = i
			}
			if ch.streamIdx == targetStreamIndex {
				selected = ch
			} else {
				otherAudios = append(otherAudios, ch)
			}
		} else {
			if firstAudioSlot < 0 {
				beforeFirstAudio++
			}
			nonAudios = append(nonAudios, ch)
		}
	}

	out := make([]byte, len(payload))
	writePos := 0
	appendChild := func(ch mp4Child) {
		copy(out[writePos:writePos+len(ch.raw)], ch.raw)
		writePos += len(ch.raw)
	}
	for _, ch := range nonAudios[:beforeFirstAudio] {
		appendChild(ch)
	}
	appendChild(selected)
	for _, ch := range otherAudios {
		appendChild(ch)
	}
	for _, ch := range nonAudios[beforeFirstAudio:] {
		appendChild(ch)
	}
	if writePos != len(out) {
		return nil, false
	}
	return out, true
}
