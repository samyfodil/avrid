package pagemem

import "unsafe"

// Vec is a growable array of T stored in an arena. T must hold no Go pointers
// (no pointers, slices, strings, maps or interfaces): elements live in page
// memory, which the GC does not scan, and are what assembly kernels read.
//
// Growing copies the elements to a new, larger allocation; the old one is
// reclaimed when the arena resets. Views returned by Slice and At are invalid
// after the next call that grows the Vec.
type Vec[T any] struct {
	a      *Arena
	p      unsafe.Pointer // element 0, in page memory
	ref    Ref
	n, cap uint32
	alone  bool // grows in page runs of its own once runAlone bytes (GrowAlone)
	ownRun bool // the buffer is such a run
}

// runAlone is the size from which a GrowAlone vector's buffer is a page run of
// its own.
const runAlone = 2 * PageSize

// GrowAlone has v, once its buffer reaches runAlone bytes, grow into page runs
// of its own and give back the pages of each it outgrows, rather than leave
// every buffer it outgrew in the arena as a vector does, which for one grown by
// doubling to many megabytes is as many again. v must then not be copied, nor a
// pointer into it kept, across a growth.
func (v *Vec[T]) GrowAlone() { v.alone = true }

// Fit gives back the pages of a GrowAlone vector's buffer past its elements,
// for a vector built once and then only read.
func (v *Vec[T]) Fit() {
	if !v.ownRun {
		return
	}
	sz, _ := layout[T]()
	v.cap = min(v.cap, v.a.shrinkRun(v.ref, v.n*sz)/sz)
}

// Free gives back the pages of a GrowAlone vector's own buffer and leaves it
// empty; a buffer in the arena's shared pages stays until the arena resets.
func (v *Vec[T]) Free() {
	if v.ownRun {
		v.a.shrinkRun(v.ref, 0)
	}
	*v = Vec[T]{a: v.a, alone: v.alone}
}

// MakeVecAlone is MakeVec for a GrowAlone vector, which Free can give back.
func MakeVecAlone[T any](a *Arena, n int) Vec[T] {
	v := Vec[T]{a: a, alone: true}
	v.grow(uint32(max(n, 1)))
	clear(unsafe.Slice(v.ptr(0), v.cap))
	v.n = uint32(n)
	return v
}

// NewVec returns an empty Vec with room for capacity elements.
func NewVec[T any](a *Arena, capacity int) Vec[T] {
	v := Vec[T]{a: a}
	v.grow(uint32(max(capacity, 8)))
	return v
}

// NewVecAlone returns an empty GrowAlone vector with room for capacity
// elements, whose buffer, of runAlone bytes or more, Free can give back.
func NewVecAlone[T any](a *Arena, capacity int) Vec[T] {
	v := Vec[T]{a: a, alone: true}
	v.grow(uint32(max(capacity, 8)))
	return v
}

// MakeVec returns a Vec of n zero elements.
func MakeVec[T any](a *Arena, n int) Vec[T] {
	sz, al := layout[T]()
	c := uint32(max(n, 1))
	r := a.Alloc(c*sz, al)
	return Vec[T]{a: a, p: a.m.Ptr(r), ref: r, n: uint32(n), cap: c}
}

func layout[T any]() (size, align uint32) {
	var z T
	return uint32(unsafe.Sizeof(z)), uint32(max(unsafe.Alignof(z), 1))
}

func (v *Vec[T]) grow(c uint32) {
	sz, al := layout[T]()
	var r Ref
	own := v.alone && c*sz >= runAlone
	if own {
		r = v.a.allocRun(c*sz, al)
	} else {
		r = v.a.AllocUninit(c*sz, al)
	}
	if v.n > 0 {
		copy(v.a.m.Slice(r, v.n*sz), v.a.m.Slice(v.ref, v.n*sz))
	}
	if v.ownRun {
		v.a.shrinkRun(v.ref, 0)
	}
	v.ref, v.cap, v.p, v.ownRun = r, c, v.a.m.Ptr(r), own
}

func (v *Vec[T]) ptr(i uint32) *T {
	sz, _ := layout[T]()
	return (*T)(unsafe.Add(v.p, i*sz))
}

func (v *Vec[T]) Len() int { return int(v.n) }

// Ref is the offset of element 0.
func (v *Vec[T]) Ref() Ref { return v.ref }

// Cap is the number of elements v has room for; 0 for a Vec not yet made.
func (v *Vec[T]) Cap() int { return int(v.cap) }

func (v *Vec[T]) Push(x T) {
	if v.n == v.cap {
		v.grow(2 * v.cap)
	}
	*v.ptr(v.n) = x
	v.n++
}

// AppendSlice appends copies of xs (which may not alias the Vec).
func (v *Vec[T]) AppendSlice(xs []T) {
	if len(xs) == 0 {
		return
	}
	need := v.n + uint32(len(xs))
	if need > v.cap {
		v.grow(max(2*v.cap, need))
	}
	copy(unsafe.Slice(v.ptr(v.n), len(xs)), xs)
	v.n = need
}

// At points at element i.
func (v *Vec[T]) At(i int) *T {
	if uint(i) >= uint(v.n) {
		panic("pagemem: Vec index out of range")
	}
	return v.ptr(uint32(i))
}

// Last points at the last element.
func (v *Vec[T]) Last() *T { return v.At(int(v.n) - 1) }

// Resize sets the length to n, zeroing the elements it adds.
func (v *Vec[T]) Resize(n int) {
	if uint32(n) > v.cap {
		v.grow(max(2*v.cap, uint32(n)))
	}
	if uint32(n) > v.n {
		clear(unsafe.Slice(v.ptr(v.n), uint32(n)-v.n))
	}
	v.n = uint32(n)
}

// Truncate shortens the Vec to n elements.
func (v *Vec[T]) Truncate(n int) {
	if uint(n) > uint(v.n) {
		panic("pagemem: Vec truncate past length")
	}
	v.n = uint32(n)
}

// From views the elements from i on in place, as a Vec that copies them
// if it grows.
func (v *Vec[T]) From(i int) Vec[T] {
	if uint(i) > uint(v.n) {
		panic("pagemem: Vec index out of range")
	}
	if i == int(v.n) {
		return Vec[T]{a: v.a}
	}
	sz, _ := layout[T]()
	n := v.n - uint32(i)
	return Vec[T]{a: v.a, p: unsafe.Pointer(v.ptr(uint32(i))), ref: v.ref + uint32(i)*sz, n: n, cap: n}
}

// Slice views the elements in place.
func (v *Vec[T]) Slice() []T {
	if v.n == 0 {
		return nil
	}
	return unsafe.Slice(v.ptr(0), v.n)
}
