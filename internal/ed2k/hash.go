package ed2k

import (
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/md4"
)

const (
	// PartSize is the standard eDonkey2000 / eMule 9,500 KiB chunk size (9,728,000 bytes).
	PartSize int64 = 9500 * 1024
	// BlockSize is the standard eDonkey2000 / eMule 180 KiB transfer sub-block size (184,320 bytes).
	BlockSize int64 = 180 * 1024
)

// EmptyMD4 is MD4("") = 31d6cfe0d16ae931b73c59d7e0c089c0, used for trailing
// zero-length parts when a file size is an exact multiple of PartSize.
var EmptyMD4 = [16]byte{
	0x31, 0xd6, 0xcf, 0xe0, 0xd1, 0x6a, 0xe9, 0x31,
	0xb7, 0x3c, 0x59, 0xd7, 0xe0, 0xc0, 0x89, 0xc0,
}

// MD4Sum computes the 16-byte MD4 digest of data.
func MD4Sum(data []byte) [16]byte {
	h := md4.New()
	_, _ = h.Write(data)
	var out [16]byte
	copy(out[:], h.Sum(nil))
	return out
}

// DataPartCount returns the number of non-empty 9,728,000-byte data parts on disk.
func DataPartCount(fileSize int64) int {
	if fileSize <= 0 {
		return 0
	}
	return int((fileSize + PartSize - 1) / PartSize)
}

// WirePartCount returns the classic eDonkey2000 part count (fileSize / PartSize + 1),
// which includes a trailing zero-length part when fileSize is an exact multiple of PartSize.
func WirePartCount(fileSize int64) int {
	if fileSize <= 0 {
		return 0
	}
	return int(fileSize/PartSize) + 1
}

// PartRange returns the [start, end) byte bounds for data part index.
func PartRange(fileSize int64, partIndex int) (start, end int64) {
	start = int64(partIndex) * PartSize
	if start >= fileSize {
		return fileSize, fileSize
	}
	end = min(start+PartSize, fileSize)
	return start, end
}

// ComputeHashes computes both the root eD2K FileHash and the per-part MD4 hashes
// for an arbitrary reader of known length.
func ComputeHashes(r io.Reader, fileSize int64) (fileHash [16]byte, dataPartHashes [][16]byte, wireHashes [][16]byte, err error) {
	if fileSize <= 0 {
		return EmptyMD4, nil, nil, errors.New("file size must be positive")
	}
	dataParts := DataPartCount(fileSize)
	dataPartHashes = make([][16]byte, dataParts)
	buf := make([]byte, 256*1024)
	for i := range dataParts {
		start, end := PartRange(fileSize, i)
		partLen := end - start
		h := md4.New()
		remaining := partLen
		for remaining > 0 {
			toRead := int64(len(buf))
			if remaining < toRead {
				toRead = remaining
			}
			n, rErr := io.ReadFull(r, buf[:toRead])
			if rErr != nil {
				return [16]byte{}, nil, nil, rErr
			}
			_, _ = h.Write(buf[:n])
			remaining -= int64(n)
		}
		copy(dataPartHashes[i][:], h.Sum(nil))
	}
	if fileSize < PartSize {
		return dataPartHashes[0], dataPartHashes, nil, nil
	}
	wireHashes = make([][16]byte, 0, WirePartCount(fileSize))
	wireHashes = append(wireHashes, dataPartHashes...)
	if fileSize%PartSize == 0 {
		wireHashes = append(wireHashes, EmptyMD4)
	}
	root := md4.New()
	for _, ph := range wireHashes {
		_, _ = root.Write(ph[:])
	}
	copy(fileHash[:], root.Sum(nil))
	return fileHash, dataPartHashes, wireHashes, nil
}

// VerifyHashSet validates a received part-hash list against fileSize and fileHash,
// returning the normalized non-empty data-part hashes (length == DataPartCount(fileSize)).
func VerifyHashSet(fileSize int64, fileHash [16]byte, candidate [][16]byte) ([][16]byte, error) {
	if fileSize <= 0 {
		return nil, errors.New("invalid file size")
	}
	dataParts := DataPartCount(fileSize)
	if fileSize < PartSize {
		if len(candidate) == 0 || (len(candidate) == 1 && candidate[0] == fileHash) {
			return [][16]byte{fileHash}, nil
		}
		return nil, errors.New("single-part ed2k hashset does not match file hash")
	}

	wireParts := WirePartCount(fileSize)
	// Case 1: Standard eDonkey2000 OP_HASHSETANSWER (includes trailing EmptyMD4 when fileSize % PartSize == 0).
	if len(candidate) == wireParts {
		if fileSize%PartSize == 0 && candidate[len(candidate)-1] != EmptyMD4 {
			return nil, errors.New("invalid trailing empty-part MD4 in ed2k hashset")
		}
		if rootMD4(candidate) == fileHash {
			out := make([][16]byte, dataParts)
			copy(out, candidate[:dataParts])
			return out, nil
		}
	}
	// Case 2: Non-empty data-part hashes only (e.g. from compact p= link parameter when fileSize % PartSize == 0).
	if len(candidate) == dataParts {
		if rootMD4(candidate) == fileHash {
			out := make([][16]byte, dataParts)
			copy(out, candidate)
			return out, nil
		}
		if fileSize%PartSize == 0 {
			withEmpty := make([][16]byte, dataParts+1)
			copy(withEmpty, candidate)
			withEmpty[dataParts] = EmptyMD4
			if rootMD4(withEmpty) == fileHash {
				out := make([][16]byte, dataParts)
				copy(out, candidate)
				return out, nil
			}
		}
		if fileSize == PartSize && candidate[0] == fileHash {
			return [][16]byte{fileHash}, nil
		}
	}
	return nil, fmt.Errorf("ed2k hashset digest mismatch (got %d hashes for %d bytes)", len(candidate), fileSize)
}

// WireHashesFromDataParts expands normalized non-empty data-part hashes into the
// wire format expected by OP_HASHSETANSWER.
func WireHashesFromDataParts(fileSize int64, dataPartHashes [][16]byte) [][16]byte {
	if fileSize < PartSize {
		return nil
	}
	out := make([][16]byte, len(dataPartHashes))
	copy(out, dataPartHashes)
	if fileSize%PartSize == 0 {
		out = append(out, EmptyMD4)
	}
	return out
}

func rootMD4(hashes [][16]byte) [16]byte {
	h := md4.New()
	for _, ph := range hashes {
		_, _ = h.Write(ph[:])
	}
	var out [16]byte
	copy(out[:], h.Sum(nil))
	return out
}

// VerifyPartReader verifies that the partIndex slice in r matches expectedHash.
func VerifyPartReader(r io.ReaderAt, fileSize int64, partIndex int, expectedHash [16]byte) (bool, error) {
	start, end := PartRange(fileSize, partIndex)
	partLen := end - start
	if partLen <= 0 {
		return false, errors.New("part index out of range")
	}
	sr := io.NewSectionReader(r, start, partLen)
	h := md4.New()
	if _, err := io.Copy(h, sr); err != nil {
		return false, err
	}
	var sum [16]byte
	copy(sum[:], h.Sum(nil))
	return sum == expectedHash, nil
}
