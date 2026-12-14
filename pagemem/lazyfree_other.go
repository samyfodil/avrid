//go:build !linux && !darwin && !freebsd && !windows

package pagemem

// lazyFree is only a hint; without MADV_FREE the pages stay resident.
func lazyFree(b []byte) error { return nil }
