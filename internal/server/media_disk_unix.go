//go:build !windows

package server

import "syscall"

func availableDiskBytes(dir string) (uint64, bool) {
	free, _, ok := diskSpaceBytes(dir)
	return free, ok
}

func diskSpaceBytes(dir string) (free uint64, total uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Bsize <= 0 {
		return 0, 0, false
	}
	bsize := uint64(st.Bsize)
	return st.Bavail * bsize, st.Blocks * bsize, true
}
