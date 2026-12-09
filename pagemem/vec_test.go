package pagemem

import "testing"

type rec struct {
	A uint32
	B float32
	C uint8
}

func TestVecGrowsInArena(t *testing.T) {
	m, _ := New(64 * PageSize)
	defer m.Close()
	a := NewArena(m)
	v := NewVec[rec](a, 2)
	for i := range 10000 {
		v.Push(rec{uint32(i), float32(i) / 2, uint8(i)})
	}
	if v.Len() != 10000 || v.At(9999).A != 9999 || v.Slice()[1234].B != 617 {
		t.Fatal("contents lost across growth")
	}
	v.Truncate(3)
	v.AppendSlice([]rec{{A: 7}, {A: 8}})
	if v.Len() != 5 || v.Last().A != 8 {
		t.Fatalf("len %d last %d", v.Len(), v.Last().A)
	}
	z := MakeVec[uint32](a, 100)
	for _, x := range z.Slice() {
		if x != 0 {
			t.Fatal("MakeVec not zeroed")
		}
	}
	if n := testing.AllocsPerRun(10, func() {
		w := NewVec[rec](a, 1)
		for i := range 1000 {
			w.Push(rec{A: uint32(i)})
		}
	}); n != 0 {
		t.Fatalf("Vec use allocated %v times on the Go heap", n)
	}
}

// TestVecGrowAloneGivesBackWhatItOutgrows checks that a GrowAlone vector grown
// by doubling to megabytes keeps its contents and holds about its own buffer's
// pages, where a vector grown in the arena holds about as many again in the
// buffers it outgrew, and that its arena still frees every page on Reset.
func TestVecGrowAloneGivesBackWhatItOutgrows(t *testing.T) {
	const n = 1 << 18 // 4 MiB of 16-byte elements
	grow := func(alone bool) (pages uint32) {
		m, _ := New(1024 * PageSize)
		defer m.Close()
		a := NewArena(m)
		v := NewVec[[2]uint64](a, 8)
		if alone {
			v.GrowAlone()
		}
		for i := range n {
			v.Push([2]uint64{uint64(i), ^uint64(i)})
		}
		for i := range n {
			if x := *v.At(i); x[0] != uint64(i) || x[1] != ^uint64(i) {
				t.Fatalf("alone %v: element %d is %v", alone, i, x)
			}
		}
		pages = a.Pages()
		a.Reset()
		if again := NewArena(m); again.Pages() != 0 {
			t.Fatal("a fresh arena holds pages")
		}
		if total, _ := m.Room(); total < uint64(pages)*PageSize {
			t.Fatalf("alone %v: Reset gave back %d bytes of the %d pages held", alone, total, pages)
		}
		return pages
	}
	buf := uint32(n * 16 / PageSize)
	if p := grow(true); p > buf+16 { // its run's header page, and the first page of each run it outgrew
		t.Fatalf("a GrowAlone vector of %d pages holds %d", buf, p)
	}
	if p := grow(false); p < buf+buf/2 {
		t.Fatalf("a vector grown in the arena holds %d pages, expected the buffers it outgrew too (%d for its own)", p, buf)
	}
}

func TestVecFitGivesBackTheRoomPastItsElements(t *testing.T) {
	m, _ := New(1024 * PageSize)
	defer m.Close()
	a := NewArena(m)
	v := NewVec[[2]uint64](a, 8)
	v.GrowAlone()
	// The elements reach into the sixth page of the run of nine the buffer
	// grew to.
	const n = 5*PageSize/16 + 3
	for i := range n {
		v.Push([2]uint64{uint64(i), ^uint64(i)})
	}
	before := a.Pages()
	v.Fit()
	if got := a.Pages(); got != before-3 {
		t.Fatalf("%d pages after Fit, %d before; want the 3 past the elements given back", got, before)
	}
	for i := range n {
		if x := *v.At(i); x[0] != uint64(i) || x[1] != ^uint64(i) {
			t.Fatalf("element %d is %v after Fit", i, x)
		}
	}
	v.Push([2]uint64{1, 2})
	if x := *v.At(n); x != [2]uint64{1, 2} || *v.At(0) != [2]uint64{0, ^uint64(0)} {
		t.Fatal("a fitted vector grows wrong")
	}
}
