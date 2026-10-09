//go:build !windows

package engine

import (
	"errors"
	"os"
)

func syncStateDirectory(directory string) error {
	file, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func publishStateFile(source, destination string, replace bool) error {
	if replace {
		return os.Rename(source, destination)
	}
	// Hard-link publication refuses an existing destination without a race.
	return os.Link(source, destination)
}
