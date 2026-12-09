// Package pagemem is a page's linear memory: one contiguous address range,
// reserved up front and committed in 64 KiB pages by Grow, like a Wasm memory.
// Everything a page owns (DOM, styles, layout, paint commands, framebuffer)
// lives here and is addressed by uint32 offsets. Nothing in it is a Go pointer,
// so the Go GC never scans it and assembly kernels can write it freely.
//
// The base address never moves: Grow only commits more of the reservation, so
// a kernel running on another goroutine stays valid across a Grow.
package pagemem

import (
	"errors"
	"fmt"
	"unsafe"
)

// PageSize is the unit Grow commits, the same as a Wasm page.
const PageSize = 64 << 10

// Ref is an offset into a Memory. 0 is the null Ref: no allocation returns it.
type Ref = uint32

// MaxBytes is the largest memory a uint32 Ref can address.
const MaxBytes = 1 << 32

var ErrOutOfMemory = errors.New("pagemem: page memory limit reached")

// Memory is one page's linear memory.
type Memory struct {
	all   []byte // the whole reservation; only all[:pages*PageSize] is accessible
	base  unsafe.Pointer
	pages uint32 // committed
	used  uint32 // pages [0, used) have been handed out; [used, pages) are untouched zeros
	max   uint32
	free  uint32 // first returned page run (page index + 1; 0: none), see alloc.go
	// pages [touched, used) have not been written since the last Recycle
	touched uint32
}

// New reserves maxBytes (rounded up to whole pages) and commits nothing.
func New(maxBytes int) (*Memory, error) {
	if maxBytes <= 0 || maxBytes > MaxBytes {
		return nil, fmt.Errorf("pagemem: max %d out of range", maxBytes)
	}
	max := uint32((uint64(maxBytes) + PageSize - 1) / PageSize)
	all, err := reserve(int(max) * PageSize)
	if err != nil {
		return nil, err
	}
	return &Memory{all: all, base: unsafe.Pointer(unsafe.SliceData(all)), max: max}, nil
}

// Close releases the reservation. The Memory and every Ref into it are dead.
func (m *Memory) Close() error {
	if m.all == nil {
		return nil
	}
	err := release(m.all)
	m.all, m.base, m.pages = nil, nil, 0
	return err
}

// Max is the reservation's size in bytes, the most the Memory can grow to.
func (m *Memory) Max() uint64 { return uint64(m.max) * PageSize }

// Pages is the committed size in pages.
func (m *Memory) Pages() uint32 { return m.pages }

// Size is the committed size in bytes.
func (m *Memory) Size() uint64 { return uint64(m.pages) * PageSize }

// Grow commits delta more pages and returns the previous size in pages. The
// arenas allocate from committed pages they have not used yet before growing
// further, so a Memory used through arenas should not also be written directly.
func (m *Memory) Grow(delta uint32) (prev uint32, ok bool) {
	prev = m.pages
	if delta == 0 {
		return prev, true
	}
	if delta > m.max-m.pages {
		return prev, false
	}
	lo, hi := uint64(m.pages)*PageSize, uint64(m.pages+delta)*PageSize
	if err := commit(m.all[lo:hi]); err != nil {
		return prev, false
	}
	m.pages += delta
	return prev, true
}

// Bytes returns the committed memory. Writes through it write the page.
func (m *Memory) Bytes() []byte { return m.all[:m.Size()] }

// Slice returns [off, off+n) of the committed memory, panicking if any of it
// is outside. This is the one bounds check a kernel call gets.
func (m *Memory) Slice(off Ref, n uint32) []byte {
	end := uint64(off) + uint64(n)
	if end > m.Size() {
		panic(fmt.Sprintf("pagemem: [%d, %d) outside %d committed bytes", off, end, m.Size()))
	}
	return m.all[off:end:end]
}

// Ptr is the address of off. Valid for the Memory's lifetime.
func (m *Memory) Ptr(off Ref) unsafe.Pointer { return unsafe.Add(m.base, off) }

func (m *Memory) U8(off Ref) uint8          { return *(*uint8)(m.Ptr(off)) }
func (m *Memory) SetU8(off Ref, v uint8)    { *(*uint8)(m.Ptr(off)) = v }
func (m *Memory) U16(off Ref) uint16        { return *(*uint16)(m.Ptr(off)) }
func (m *Memory) SetU16(off Ref, v uint16)  { *(*uint16)(m.Ptr(off)) = v }
func (m *Memory) U32(off Ref) uint32        { return *(*uint32)(m.Ptr(off)) }
func (m *Memory) SetU32(off Ref, v uint32)  { *(*uint32)(m.Ptr(off)) = v }
func (m *Memory) F32(off Ref) float32       { return *(*float32)(m.Ptr(off)) }
func (m *Memory) SetF32(off Ref, v float32) { *(*float32)(m.Ptr(off)) = v }
