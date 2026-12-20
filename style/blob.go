package style

import (
	"bytes"
	"hash/maphash"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// blobTable finds the records styles point to (shadows, filters, grid
// tracks...) by their bytes, so that a value computed again gets the ref
// it had: its style then interns to the record it had too.
type blobTable struct {
	arena *pagemem.Arena // the table's
	slots pagemem.Vec[blob]
	n     int
}

type blob struct {
	hash      uint64
	ref, size uint32
}

func newBlobTable(a *pagemem.Arena) blobTable {
	return blobTable{arena: a, slots: pagemem.MakeVec[blob](a, 64)}
}

// alloc allocates a record of size bytes, for kept once written.
func (a *applier) alloc(size uint32) pagemem.Ref {
	a.mark = a.arena.Mark()
	return a.arena.Alloc(size, 4)
}

// zoomShadows is shadow list ref, inherited, with its lengths scaled by f
// into the element's zoom.
func (a *applier) zoomShadows(ref pagemem.Ref, f float32) pagemem.Ref {
	if ref == 0 || a.arena == nil {
		return ref
	}
	m := a.arena.Memory()
	n := m.U32(ref)
	size := 4 + n*uint32(unsafe.Sizeof(Shadow{}))
	to := a.alloc(size)
	m = a.arena.Memory()
	copy(m.Slice(to, size), m.Slice(ref, size))
	for i := range Shadows(m, to) {
		sh := &Shadows(m, to)[i]
		sh.X, sh.Y, sh.Blur, sh.Spread = sh.X*f, sh.Y*f, sh.Blur*f, sh.Spread*f
	}
	return a.kept(to, size)
}

// kept is ref, the record of size bytes alloc gave, or the equal record
// kept before, ref then freed.
func (a *applier) kept(ref pagemem.Ref, size uint32) pagemem.Ref {
	t := a.blobs
	if t == nil {
		return ref
	}
	m := a.arena.Memory()
	b := m.Slice(ref, size)
	h := maphash.Bytes(scopeSeed, b) | 1
	if e := t.find(h, size, b, m); e.hash != 0 {
		a.arena.Release(a.mark)
		return e.ref
	}
	if 2*(t.n+1) > t.slots.Len() {
		t.grow()
	}
	*t.find(h, size, b, m) = blob{h, ref, size}
	t.n++
	return ref
}

// find is the slot of the record of b, or the empty one it goes in.
func (t *blobTable) find(h uint64, size uint32, b []byte, m *pagemem.Memory) *blob {
	s := t.slots.Slice()
	mask := uint64(len(s) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		e := &s[i]
		if e.hash == 0 || e.hash == h && e.size == size && bytes.Equal(m.Slice(e.ref, size), b) {
			return e
		}
	}
}

func (t *blobTable) grow() {
	old := t.slots.Slice()
	t.slots = pagemem.MakeVec[blob](t.arena, 2*len(old))
	s := t.slots.Slice()
	mask := uint64(len(s) - 1)
	for _, e := range old {
		if e.hash == 0 {
			continue
		}
		i := e.hash & mask
		for s[i].hash != 0 {
			i = (i + 1) & mask
		}
		s[i] = e
	}
}
