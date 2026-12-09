package pagemem

import "testing"

// TestSaveRestore changes and allocates past a save, across runs, and
// finds the arena as it was saved after Restore, twice.
func TestSaveRestore(t *testing.T) {
	m, err := New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	a, b := NewArena(m), NewArena(m)
	var refs []Ref
	for i := range 40 {
		r := a.Alloc(10<<10, 8)
		m.Slice(r, 10<<10)[0] = byte(i)
		refs = append(refs, r)
	}
	s := a.Save(b)
	for range 2 {
		for _, r := range refs {
			m.Slice(r, 10<<10)[0] = 0xff
		}
		for range 30 {
			a.Alloc(20<<10, 8)
		}
		a.Restore(&s)
		for i, r := range refs {
			if got := m.Slice(r, 10<<10)[0]; got != byte(i) {
				t.Fatalf("allocation %d holds %d", i, got)
			}
		}
		if next := a.Alloc(8, 8); next <= refs[len(refs)-1] {
			t.Fatalf("allocated at %d, before the last saved allocation %d", next, refs[len(refs)-1])
		}
	}
}
