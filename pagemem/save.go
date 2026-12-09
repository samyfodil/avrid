package pagemem

// Saved is a copy of what an arena held, which Restore puts back.
type Saved struct {
	mark Mark
	runs Vec[savedRun]
}

// savedRun is n bytes of a run at at, copied to copy.
type savedRun struct{ at, n, copy Ref }

// Save copies what a holds into arena into, which keeps the copy until it
// resets.
func (a *Arena) Save(into *Arena) Saved {
	s := Saved{mark: a.Mark(), runs: NewVec[savedRun](into, 4)}
	for link := a.head; link != 0; {
		h := pageOff(link - 1)
		prev, n := a.m.U32(h+arenaPrev), a.m.U32(h+arenaN)
		end := h + n*PageSize
		if link == a.head {
			end = a.cur
		}
		c := into.AllocUninit(end-h, 8)
		copy(a.m.Slice(c, end-h), a.m.Slice(h, end-h))
		s.runs.Push(savedRun{h, end - h, c})
		link = prev
	}
	return s
}

// Restore gives a back what it held when s was saved, as it was then,
// freeing what it allocated since. a must not have been reset since.
func (a *Arena) Restore(s *Saved) {
	a.Release(s.mark)
	for _, r := range s.runs.Slice() {
		copy(a.m.Slice(r.at, r.n), a.m.Slice(r.copy, r.n))
	}
}
