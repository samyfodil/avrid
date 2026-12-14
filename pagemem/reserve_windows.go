package pagemem

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows charges committed memory against the system's commit limit
// whether or not it is touched, so the reservation is address space only
// and Grow commits it, as mmap and mprotect do elsewhere.

var sysPageSize = windows.Getpagesize()

func reserve(n int) ([]byte, error) {
	p, err := windows.VirtualAlloc(0, uintptr(n), windows.MEM_RESERVE, windows.PAGE_NOACCESS)
	if err != nil {
		return nil, err
	}
	return unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), n), nil
}

func addr(b []byte) uintptr { return uintptr(unsafe.Pointer(unsafe.SliceData(b))) }

func commit(b []byte) error {
	_, err := windows.VirtualAlloc(addr(b), uintptr(len(b)), windows.MEM_COMMIT, windows.PAGE_READWRITE)
	return err
}

func release(b []byte) error { return windows.VirtualFree(addr(b), 0, windows.MEM_RELEASE) }

// discard decommits the pages behind b and commits them again: they read as
// zero, and hold no memory until touched.
func discard(b []byte) error {
	if err := windows.VirtualFree(addr(b), uintptr(len(b)), windows.MEM_DECOMMIT); err != nil {
		return err
	}
	return commit(b)
}

func drop(b []byte) { discard(b) }

// lazyFree lets the OS take the pages behind b when it needs memory, without
// writing them to the paging file. Their contents are undefined.
func lazyFree(b []byte) error {
	_, err := windows.VirtualAlloc(addr(b), uintptr(len(b)), windows.MEM_RESET, windows.PAGE_READWRITE)
	return err
}
