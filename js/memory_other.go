//go:build !linux && !darwin && !windows

package js

func physicalMemory() uint64 { return 0 }
