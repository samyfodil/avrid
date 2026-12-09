//go:build unix

package pagemem

import "golang.org/x/sys/unix"

var sysPageSize = unix.Getpagesize()

func reserve(n int) ([]byte, error) {
	return unix.Mmap(-1, 0, n, unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON|noReserve)
}

func commit(b []byte) error  { return unix.Mprotect(b, unix.PROT_READ|unix.PROT_WRITE) }
func release(b []byte) error { return unix.Munmap(b) }

func drop(b []byte) { discard(b) }
