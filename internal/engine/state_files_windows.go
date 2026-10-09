package engine

import (
	"os"

	"golang.org/x/sys/windows"
)

func syncStateDirectory(directory string) error {
	// Windows publication uses MoveFileEx write-through; directory fsync is unsupported.
	file, err := os.Open(directory)
	if err != nil {
		return err
	}
	return file.Close()
}

func publishStateFile(source, destination string, replace bool) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(from, to, flags)
}
