//go:build !unix && !windows

package engine

import (
	"errors"
	"os"
)

func lockStateFile(*os.File) error {
	return errors.New("persistent torrent state locking is unsupported on this platform")
}
