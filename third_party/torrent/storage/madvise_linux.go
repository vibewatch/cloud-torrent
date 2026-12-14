//go:build linux

package storage

import "syscall"

func madviseDontNeed(b []byte) {
	if len(b) == 0 {
		return
	}
	_ = syscall.Madvise(b, syscall.MADV_DONTNEED)
}
