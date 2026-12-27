package av1

import (
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// alloc gives n elements from a in m, or from the Go heap when m is nil.
// E holds no pointers. The elements are zero unless uninit.
func alloc[E any](m *pagemem.Memory, a *pagemem.Arena, n int, uninit bool) []E {
	if m == nil {
		return make([]E, n)
	}
	var z E
	size := uint64(n) * uint64(unsafe.Sizeof(z))
	if size >= 1<<31 {
		panic(pagemem.ErrOutOfMemory)
	}
	if a.Memory() != m {
		a.Init(m)
	}
	align := uint32(max(unsafe.Alignof(z), 64))
	var ref pagemem.Ref
	if uninit {
		ref = a.AllocUninit(uint32(max(size, 1)), align)
	} else {
		ref = a.Alloc(uint32(max(size, 1)), align)
	}
	return unsafe.Slice((*E)(m.Ptr(ref)), n)
}

func resetArena(a *pagemem.Arena) {
	if a.Memory() != nil {
		a.Reset()
	}
}

// asBytes is the bytes of s.
func asBytes[T pixel](s []T) []byte {
	var z T
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(s))), len(s)*int(unsafe.Sizeof(z)))
}

// bytePixels reports whether samples are bytes, which they are for 8-bit
// frames.
func bytePixels[T pixel]() bool {
	var z T
	return unsafe.Sizeof(z) == 1
}
