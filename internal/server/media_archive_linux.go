package server

import (
	"errors"
	"fmt"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

func linkArchivedVideo(source *os.File, root *os.Root, name string) (bool, error) {
	parent, err := root.Open(path.Dir(name))
	if err != nil {
		return false, err
	}
	defer parent.Close()
	err = unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", source.Fd()),
		int(parent.Fd()), path.Base(name), unix.AT_SYMLINK_FOLLOW)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.EPERM),
		errors.Is(err, unix.ENOENT), errors.Is(err, unix.EEXIST):
		return false, nil
	default:
		return false, err
	}
}

func publishArchiveCopy(root *os.Root, temporary, name string) error {
	parent, err := root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer parent.Close()
	err = unix.Renameat2(int(parent.Fd()), path.Base(temporary), int(parent.Fd()), path.Base(name), unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return root.Link(temporary, name)
	}
	return err
}
