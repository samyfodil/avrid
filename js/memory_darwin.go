package js

import "golang.org/x/sys/unix"

// physicalMemory is the device's physical memory, bytes, 0 if unknown.
func physicalMemory() uint64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return n
}
