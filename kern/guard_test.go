//go:build unix

package kern

import (
	"syscall"
	"testing"
)

// guarded returns n bytes that end where an unreadable page begins, so a
// kernel that reads or writes one byte past them faults.
func guarded(t testing.TB, n int) []byte {
	m, page := guardMap(t, n)
	end := len(m) - page
	if err := syscall.Mprotect(m[end:], syscall.PROT_NONE); err != nil {
		t.Fatal(err)
	}
	return m[end-n : end : end]
}

// guardedFront returns n bytes that start where an unreadable page ends.
func guardedFront(t testing.TB, n int) []byte {
	m, page := guardMap(t, n)
	if err := syscall.Mprotect(m[:page], syscall.PROT_NONE); err != nil {
		t.Fatal(err)
	}
	return m[page : page+n : page+n]
}

func guardMap(t testing.TB, n int) ([]byte, int) {
	page := syscall.Getpagesize()
	m, err := syscall.Mmap(-1, 0, (n+page-1)/page*page+page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Munmap(m) })
	return m, page
}
