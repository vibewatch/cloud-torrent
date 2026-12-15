//go:build windows

package server

func availableDiskBytes(_ string) (uint64, bool) {
	return 0, false
}

func diskSpaceBytes(_ string) (uint64, uint64, bool) {
	return 0, 0, false
}
