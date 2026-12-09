package pagemem

import "golang.org/x/sys/unix"

// discard drops the physical pages behind b. On Linux, MADV_DONTNEED on
// private anonymous memory guarantees they read as zero afterwards.
func discard(b []byte) error { return unix.Madvise(b, unix.MADV_DONTNEED) }

// lazyFree lets the OS take the pages behind b when it needs memory. Until it
// does, writing them again costs no fault and no zeroing. Their contents are
// undefined. Kernels before 4.5 lack MADV_FREE and get discard instead.
func lazyFree(b []byte) error {
	if err := unix.Madvise(b, unix.MADV_FREE); err != unix.EINVAL {
		return err
	}
	return discard(b)
}
