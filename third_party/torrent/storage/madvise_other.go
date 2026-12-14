//go:build !linux

package storage

func madviseDontNeed([]byte) {}
