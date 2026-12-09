//go:build unix && !linux

package pagemem

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// discard drops the physical pages behind b. Elsewhere (macOS included)
// MADV_DONTNEED is only advice and the old bytes can survive, so map fresh
// anonymous memory over the range instead: it reads as zero, and the old pages
// are released.
func discard(b []byte) error {
	_, err := unix.MmapPtr(-1, 0, unsafe.Pointer(unsafe.SliceData(b)), uintptr(len(b)),
		unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON|unix.MAP_FIXED)
	return err
}
