package server

import (
	"errors"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

func linkArchivedVideo(sourceDirectory, sourceName string, sourceInfo os.FileInfo, root *os.Root, name string) (bool, error) {
	sourceRoot, err := openDownloadRoot(sourceDirectory, sourceName)
	if err != nil {
		return false, err
	}
	defer sourceRoot.Close()
	srcParent, err := sourceRoot.Open(path.Dir(sourceName))
	if err != nil {
		return false, err
	}
	defer srcParent.Close()
	dstParent, err := root.Open(path.Dir(name))
	if err != nil {
		return false, err
	}
	defer dstParent.Close()
	// Link directly from the verified source directory fd with flags=0 so Linux
	// never follows symlinks, never overwrites an existing target, and succeeds
	// without elevated privileges on the same filesystem mount.
	err = unix.Linkat(int(srcParent.Fd()), path.Base(sourceName), int(dstParent.Fd()), path.Base(name), 0)
	switch {
	case err == nil:
		linked, openErr := root.Open(name)
		if openErr != nil {
			_ = root.Remove(name)
			return false, openErr
		}
		linkedInfo, statErr := linked.Stat()
		linked.Close()
		if statErr != nil || !os.SameFile(sourceInfo, linkedInfo) {
			_ = root.Remove(name)
			return false, errors.Join(errors.New("source changed while linking"), statErr)
		}
		return true, nil
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.EPERM),
		errors.Is(err, unix.ENOENT), errors.Is(err, unix.EEXIST), errors.Is(err, unix.EMLINK):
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
