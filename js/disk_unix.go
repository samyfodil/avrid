//go:build linux || darwin

package js

import "golang.org/x/sys/unix"

// diskSize is the size of the disk that holds path, bytes, 0 if unknown.
func diskSize(path string) uint64 {
	var s unix.Statfs_t
	if unix.Statfs(path, &s) != nil {
		return 0
	}
	return uint64(s.Bsize) * s.Blocks
}
