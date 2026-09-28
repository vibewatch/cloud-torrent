//go:build !linux

package server

import "os"

func linkArchivedVideo(source *os.File, root *os.Root, name string) (bool, error) {
	return false, nil
}

func publishArchiveCopy(root *os.Root, temporary, name string) error {
	return root.Link(temporary, name)
}
