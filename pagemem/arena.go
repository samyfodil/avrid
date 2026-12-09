package pagemem

// Arena is a bump allocator over page runs taken from one Memory. Each data
// lifetime of a page (document, style, frame, scratch) has its own Arena, and
// Reset frees everything that lifetime allocated at once. The arena's runs
// are chained through their headers in page memory (see alloc.go).
//
// Allocation failures panic with ErrOutOfMemory; the page's top-level entry
// point recovers it and fails the page, not the process.
type Arena struct {
	m        *Memory
	head     uint32 // latest run (page index + 1; 0: none)
	cur, end Ref
	clean    bool // the current run reads as zero past cur
}

// Arena run header fields.
const (
	arenaPrev = 0
	arenaN    = 4
)

func NewArena(m *Memory) *Arena { return &Arena{m: m} }

// Init sets up an Arena value in place (one embedded in another struct).
func (a *Arena) Init(m *Memory) { *a = Arena{m: m} }

func (a *Arena) Memory() *Memory { return a.m }

// Alloc returns size zeroed bytes aligned to align (a power of two). Pages
// still untouched since they were committed are already zero and are not
// cleared again.
func (a *Arena) Alloc(size, align uint32) Ref {
	off := a.AllocUninit(size, align)
	if !a.clean {
		clear(a.m.Slice(off, size))
	}
	return off
}

// AllocUninit is Alloc without the zeroing guarantee, for memory the caller
// overwrites in full (a framebuffer).
func (a *Arena) AllocUninit(size, align uint32) Ref {
	off := (a.cur + align - 1) &^ (align - 1)
	if a.head == 0 || uint64(off)+uint64(size) > uint64(a.end) {
		off = a.refill(size, align)
	}
	a.cur = off + size
	return off
}

func (a *Arena) refill(size, align uint32) Ref {
	n := uint32((uint64(size) + uint64(align) + runHeader + PageSize - 1) / PageSize)
	start, clean, err := a.m.allocPages(n)
	if err != nil {
		panic(err)
	}
	h := pageOff(start)
	a.m.SetU32(h+arenaPrev, a.head)
	a.m.SetU32(h+arenaN, n)
	a.head, a.clean = start+1, clean
	a.end = pageOff(start + n)
	return (h + runHeader + align - 1) &^ (align - 1)
}

// allocRun returns size bytes aligned to align at the start of a page run of
// their own, chained to the arena's runs as refill's are, so that Reset and
// Release free it; the arena's current run is left as it was.
func (a *Arena) allocRun(size, align uint32) Ref {
	n := uint32((uint64(size) + uint64(align) + runHeader + PageSize - 1) / PageSize)
	start, _, err := a.m.allocPages(n)
	if err != nil {
		panic(err)
	}
	h := pageOff(start)
	a.m.SetU32(h+arenaPrev, a.head)
	a.m.SetU32(h+arenaN, n)
	a.head = start + 1
	return (h + runHeader + align - 1) &^ (align - 1)
}

// shrinkRun gives back to the Memory every page of the run allocRun
// returned r at past its first size bytes, and returns how many bytes from r
// the run keeps. The first page, its header, stays chained, so marks and
// Reset see the chain they knew.
func (a *Arena) shrinkRun(r Ref, size uint32) uint32 {
	start := r / PageSize
	h := pageOff(start)
	keep := max(uint32((uint64(r-h)+uint64(size)+PageSize-1)/PageSize), 1)
	if n := a.m.U32(h + arenaN); n > keep {
		a.m.freePages(start+keep, n-keep)
		a.m.SetU32(h+arenaN, keep)
	}
	return pageOff(start+keep) - r
}

// Extend grows the allocation [r, r+size) by extra bytes in place, if it is
// the arena's latest and the current run has room. The new bytes are not
// zeroed.
func (a *Arena) Extend(r Ref, size, extra uint32) bool {
	if r == 0 || r+size != a.cur || uint64(a.cur)+uint64(extra) > uint64(a.end) {
		return false
	}
	a.cur += extra
	return true
}

// Bytes allocates a copy of b.
func (a *Arena) Bytes(b []byte) Ref {
	if len(b) == 0 {
		return 0
	}
	off := a.AllocUninit(uint32(len(b)), 1)
	copy(a.m.Slice(off, uint32(len(b))), b)
	return off
}

// Reset returns every page the arena holds to its Memory.
func (a *Arena) Reset() {
	for link := a.head; link != 0; {
		h := pageOff(link - 1)
		prev, n := a.m.U32(h+arenaPrev), a.m.U32(h+arenaN)
		a.m.freePages(link-1, n)
		link = prev
	}
	a.head, a.cur, a.end, a.clean = 0, 0, 0, false
}

// Pages is how many pages the arena holds.
func (a *Arena) Pages() uint32 {
	var total uint32
	for link := a.head; link != 0; {
		h := pageOff(link - 1)
		total += a.m.U32(h + arenaN)
		link = a.m.U32(h + arenaPrev)
	}
	return total
}

// Mark is an arena position that Release rolls back to.
type Mark struct {
	head     uint32
	cur, end Ref
}

func (a *Arena) Mark() Mark { return Mark{a.head, a.cur, a.end} }

// Release frees everything allocated since m was taken. Refs into that
// memory are dead.
func (a *Arena) Release(m Mark) {
	for a.head != m.head && a.head != 0 {
		h := pageOff(a.head - 1)
		prev, n := a.m.U32(h+arenaPrev), a.m.U32(h+arenaN)
		a.m.freePages(a.head-1, n)
		a.head = prev
	}
	a.cur, a.end, a.clean = m.cur, m.end, false
}
