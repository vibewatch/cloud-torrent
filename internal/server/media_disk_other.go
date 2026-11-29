//go:build windows

package server

func availableDiskBytes(_ string) (uint64, bool) {
	return 0, false
}
