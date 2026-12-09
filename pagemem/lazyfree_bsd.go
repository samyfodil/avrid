//go:build darwin || freebsd

package pagemem

import "golang.org/x/sys/unix"

// lazyFree lets the OS take the pages behind b when it needs memory. Until it
// does, writing them again costs no fault and no zeroing. Their contents are
// undefined.
func lazyFree(b []byte) error { return unix.Madvise(b, unix.MADV_FREE) }
