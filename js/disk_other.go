//go:build !linux && !darwin && !windows

package js

func diskSize(string) uint64 { return 0 }
