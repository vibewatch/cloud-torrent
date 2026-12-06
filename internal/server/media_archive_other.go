//go:build !linux

package server

import "os"

func linkArchivedVideo(sourceDirectory, sourceName string, sourceInfo os.FileInfo, root *os.Root, name string) (bool, error) {
	return false, nil
}

func publishArchiveCopy(root *os.Root, temporary, name string) error {
	return root.Link(temporary, name)
}
