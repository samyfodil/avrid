package pagemem

import (
	"math/rand/v2"
	"testing"
)

// Random allocate/reset traffic over several arenas: every live allocation
// keeps its bytes, fresh memory reads as zero, and the free list stays
// sorted, merged and disjoint from live runs.
func TestAllocatorStress(t *testing.T) {
	for seed := range uint64(20) {
		rng := rand.New(rand.NewPCG(seed, 1))
		m, err := New(512 * PageSize)
		if err != nil {
			t.Fatal(err)
		}
		type alloc struct {
			ref  Ref
			size uint32
			tag  byte
		}
		arenas := make([]*Arena, 4)
		live := make([][]alloc, len(arenas))
		for i := range arenas {
			arenas[i] = NewArena(m)
		}
		check := func(step int) {
			for i := range arenas {
				for _, al := range live[i] {
					for _, b := range m.Slice(al.ref, al.size) {
						if b != al.tag {
							t.Fatalf("seed %d step %d: arena %d allocation at %d lost its bytes", seed, step, i, al.ref)
						}
					}
				}
			}
			owned := map[uint32]bool{}
			for _, a := range arenas {
				for link := a.head; link != 0; link = m.U32(pageOff(link-1) + arenaPrev) {
					for p := link - 1; p < link-1+m.U32(pageOff(link-1)+arenaN); p++ {
						owned[p] = true
					}
				}
			}
			prevEnd := int64(-1)
			for _, r := range m.freeRuns() {
				if int64(r.start) <= prevEnd {
					t.Fatalf("seed %d step %d: free list unsorted or unmerged: %+v", seed, step, m.freeRuns())
				}
				for p := r.start; p < r.start+r.n; p++ {
					if owned[p] {
						t.Fatalf("seed %d step %d: page %d both free and owned", seed, step, p)
					}
				}
				prevEnd = int64(r.start + r.n)
			}
		}
		for step := range 400 {
			i := rng.IntN(len(arenas))
			switch {
			case rng.IntN(10) == 0:
				arenas[i].Reset()
				live[i] = live[i][:0]
			case rng.IntN(20) == 0:
				if err := m.Trim(); err != nil {
					t.Fatal(err)
				}
			case rng.IntN(40) == 0:
				if err := m.Recycle(uint64(rng.IntN(8)) * PageSize); err != nil {
					t.Fatal(err)
				}
				for k := range arenas {
					arenas[k].Init(m)
					live[k] = live[k][:0]
				}
			default:
				size := uint32(1 + rng.IntN(3*PageSize))
				if rng.IntN(4) != 0 {
					size = uint32(1 + rng.IntN(512))
				}
				ref := arenas[i].Alloc(size, 1<<rng.IntN(5))
				buf := m.Slice(ref, size)
				for _, b := range buf {
					if b != 0 {
						t.Fatalf("seed %d step %d: Alloc returned non-zero memory", seed, step)
					}
				}
				tag := byte(1 + rng.IntN(255))
				for k := range buf {
					buf[k] = tag
				}
				live[i] = append(live[i], alloc{ref, size, tag})
			}
			check(step)
		}
		m.Close()
	}
}

func TestArenaRelease(t *testing.T) {
	m, err := New(256 * PageSize)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := NewArena(m)
	keep := a.Alloc(100, 8)
	m.SetU32(keep, 0xdeadbeef)
	mark := a.Mark()
	pages := a.Pages()
	a.Alloc(10, 1)
	a.Alloc(3*PageSize, 16) // a new run
	a.Alloc(40*PageSize, 16)
	a.Release(mark)
	if a.Pages() != pages {
		t.Fatalf("%d pages after release, %d before", a.Pages(), pages)
	}
	r := a.Alloc(64, 8)
	if r != (keep+100+7)&^7 {
		t.Fatalf("allocation after release at %d, want right after the kept one at %d", r, keep)
	}
	for _, b := range m.Slice(r, 64) {
		if b != 0 {
			t.Fatal("reused memory not zeroed")
		}
	}
	if m.U32(keep) != 0xdeadbeef {
		t.Fatal("kept allocation clobbered")
	}
	a.Release(Mark{})
	if a.Pages() != 0 {
		t.Fatal("release to the empty mark kept pages")
	}
}
