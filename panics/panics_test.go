//go:build unix

package panics

import (
	"errors"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// TestFault checks a fault at an address no page is mapped readable at
// is an error on a goroutine Go starts, not the end of the process.
func TestFault(t *testing.T) {
	m, err := syscall.Mmap(-1, 0, syscall.Getpagesize(), syscall.PROT_NONE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		t.Skip(err)
	}
	defer syscall.Munmap(m)
	p := unsafe.Pointer(unsafe.SliceData(m))
	got := make(chan error, 1)
	Go(func() { got <- errors.New(string(rune(*(*byte)(p)))) }, func(err error) { got <- err })
	err = <-got
	var e *Error
	var re runtime.Error
	if !errors.As(err, &e) || !errors.As(err, &re) {
		t.Fatalf("got %v, want an *Error of a runtime error", err)
	}
}
