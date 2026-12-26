package kern

import (
	"testing"
	"unsafe"
)

// guardedWords is guarded, or guardedFront with front, for n uint32s.
func guardedWords(t *testing.T, n int, front bool) []uint32 {
	b := guarded(t, 4*n)
	if front {
		b = guardedFront(t, 4*n)
	}
	return unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(b))), n)
}
