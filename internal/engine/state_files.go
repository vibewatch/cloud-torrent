package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var pieceVerificationFiles = []string{
	".torrent.db",
	".torrent.db-wal",
	".torrent.db-shm",
	".torrent.db-journal",
	".torrent.bolt.db",
}

func openStateFile(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file, not a symlink", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errors.Join(fmt.Errorf("state file changed while opening %s", path), err, file.Close())
	}
	return file, nil
}

func readStateFile(path string) ([]byte, error) {
	file, err := openStateFile(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(file)
	return data, errors.Join(err, file.Close())
}

func writeStateFile(directory, name string, data []byte, replace bool) error {
	file, err := os.CreateTemp(directory, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	destination := filepath.Join(directory, name)
	err = publishStateFile(file.Name(), destination, replace)
	if err != nil {
		return err
	}
	return syncStateDirectory(directory)
}

func preparePieceStateDirectory(directory, downloadDirectory string) (string, error) {
	parent, err := prepareStateDirectory(filepath.Join(directory, "pieces"))
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(downloadDirectory))
	return prepareStateDirectory(filepath.Join(parent, hex.EncodeToString(hash[:])))
}
