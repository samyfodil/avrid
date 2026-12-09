package pagemem

import (
	"errors"
	"testing"
)

func TestGrowCommitsAndKeepsBase(t *testing.T) {
	m, err := New(8 * PageSize)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	base := m.base
	if prev, ok := m.Grow(2); !ok || prev != 0 {
		t.Fatalf("Grow(2) = %d, %v", prev, ok)
	}
	m.SetU32(2*PageSize-4, 0xdeadbeef)
	if prev, ok := m.Grow(6); !ok || prev != 2 {
		t.Fatalf("Grow(6) = %d, %v", prev, ok)
	}
	if m.base != base || m.U32(2*PageSize-4) != 0xdeadbeef {
		t.Fatal("grow moved or lost memory")
	}
	if _, ok := m.Grow(1); ok {
		t.Fatal("grew past max")
	}
}

func TestSliceBounds(t *testing.T) {
	m, _ := New(PageSize)
	defer m.Close()
	m.Grow(1)
	defer func() {
		if recover() == nil {
			t.Fatal("no panic past committed size")
		}
	}()
	m.Slice(PageSize-1, 2)
}

func TestArenaResetReusesPages(t *testing.T) {
	m, _ := New(16 * PageSize)
	defer m.Close()
	doc, frame := NewArena(m), NewArena(m)
	d := doc.Alloc(100, 8)
	if d == 0 {
		t.Fatal("null ref")
	}
	frame.Alloc(3*PageSize, 8)
	used := m.Pages()
	frame.Reset()
	frame.Alloc(3*PageSize, 8)
	if m.Pages() != used {
		t.Fatalf("reset pages not reused: %d -> %d", used, m.Pages())
	}
	frame.Reset()
	if err := m.Trim(); err != nil {
		t.Fatal(err)
	}
	r := doc.Alloc(16, 16)
	if r%16 != 0 || m.U32(r) != 0 {
		t.Fatal("bad alignment or not zeroed")
	}
}

func TestArenaOOMPanics(t *testing.T) {
	m, _ := New(2 * PageSize)
	defer m.Close()
	a := NewArena(m)
	defer func() {
		if err, _ := recover().(error); !errors.Is(err, ErrOutOfMemory) {
			t.Fatalf("recovered %v", err)
		}
	}()
	a.Alloc(3*PageSize, 8)
}

func TestFreeRunsMerge(t *testing.T) {
	m, _ := New(16 * PageSize)
	defer m.Close()
	m.Grow(6)
	m.freePages(0, 2)
	m.freePages(4, 2)
	m.freePages(2, 2)
	if rs := m.freeRuns(); len(rs) != 1 || rs[0] != (freeRun{start: 0, n: 6}) {
		t.Fatalf("free = %+v", rs)
	}
	// Splitting a run keeps the remainder linked.
	if start, _, err := m.allocPages(2); err != nil || start != 0 {
		t.Fatalf("allocPages = %d, %v", start, err)
	}
	if rs := m.freeRuns(); len(rs) != 1 || rs[0].start != 2 || rs[0].n != 4 {
		t.Fatalf("after split: %+v", rs)
	}
}

// Fresh pages are not cleared again; reused ones are, unless Trim discarded them.
func TestAllocZeroesOnlyDirtyPages(t *testing.T) {
	m, _ := New(64 * PageSize)
	defer m.Close()
	a := NewArena(m)
	r := a.Alloc(64, 8)
	if !a.clean {
		t.Fatal("first run should be clean")
	}
	m.Slice(r, 64)[0] = 0xaa
	a.Reset()
	r = a.Alloc(64, 8)
	if a.clean || m.U8(r) != 0 {
		t.Fatalf("reused run: clean=%v byte=%#x", a.clean, m.U8(r))
	}
	m.Slice(r, 64)[0] = 0xbb
	a.Reset()
	if err := m.Trim(); err != nil {
		t.Fatal(err)
	}
	r = a.Alloc(64, 8)
	if !a.clean || m.U8(r) != 0 {
		t.Fatalf("trimmed run: clean=%v byte=%#x", a.clean, m.U8(r))
	}
}

func TestCommitsInBatches(t *testing.T) {
	m, _ := New(1024 * PageSize)
	defer m.Close()
	a := NewArena(m)
	for range 10 {
		a.Alloc(PageSize/2, 8)
	}
	if m.Pages() != minCommit {
		t.Fatalf("committed %d pages, want one batch of %d", m.Pages(), minCommit)
	}
}

func TestRoom(t *testing.T) {
	m, err := New(64 * PageSize)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if total, largest := m.Room(); total != 64*PageSize || largest != 64*PageSize {
		t.Fatalf("empty: %d, %d", total, largest)
	}
	a, b := NewArena(m), NewArena(m)
	a.Alloc(10*PageSize, 8)
	b.Alloc(PageSize, 8)
	a.Reset()
	total, largest := m.Room()
	if total+uint64(b.Pages())*PageSize != 64*PageSize || largest >= total || largest < 40*PageSize {
		t.Fatalf("after a reset: %d in all, %d in one run, %d pages held", total, largest, b.Pages())
	}
}
