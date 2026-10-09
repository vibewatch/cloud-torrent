package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func acquireStateLock(directory string) (*os.File, error) {
	path := filepath.Join(directory, ".lock")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("torrent state lock must be a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	file, openErr := root.OpenFile(".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err = errors.Join(openErr, root.Close()); err != nil {
		if file != nil {
			err = errors.Join(err, file.Close())
		}
		return nil, err
	}
	if err := lockStateFile(file); err != nil {
		return nil, errors.Join(fmt.Errorf("torrent state directory is already in use or cannot be locked: %w", err), file.Close())
	}
	return file, nil
}
