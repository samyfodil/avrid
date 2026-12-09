package pagemem

// Page runs. Memory hands out contiguous runs of pages to arenas and takes them
// back. All bookkeeping lives in the memory itself, in a 16-byte header at
// the start of each run, so it costs the Go heap nothing:
//
//   - A free run's header links it into the free list, which is sorted by
//     address with adjacent runs merged: {next, n, clean}.
//   - An arena's run header links it to the arena's previous run: {prev, n}.
//
// Links are page index + 1, so 0 ends a list. A run's first 16 bytes are
// always bookkeeping, never data; "clean" (reads as zero) describes the rest.

const runHeader = 16

// Free run header fields.
const (
	freeNext  = 0
	freeN     = 4
	freeClean = 8
)

// minCommit is the smallest batch the allocator commits at once (1 MiB), so a
// growing page does not pay one mprotect per arena refill.
const minCommit = 16

func pageOff(page uint32) Ref { return page * PageSize }

type freeRun struct {
	start, n, next uint32
	clean          bool
}

func (m *Memory) readFree(link uint32) freeRun {
	h := pageOff(link - 1)
	return freeRun{start: link - 1, n: m.U32(h + freeN), next: m.U32(h + freeNext), clean: m.U32(h+freeClean) != 0}
}

func (m *Memory) writeFree(r freeRun) {
	h := pageOff(r.start)
	m.SetU32(h+freeNext, r.next)
	m.SetU32(h+freeN, r.n)
	var c uint32
	if r.clean {
		c = 1
	}
	m.SetU32(h+freeClean, c)
}

// setNext points the list entry before a run (prev, or the list head when
// prev is 0) at link.
func (m *Memory) setNext(prev, link uint32) {
	if prev == 0 {
		m.free = link
	} else {
		m.SetU32(pageOff(prev-1)+freeNext, link)
	}
}

// allocPages hands out n contiguous pages: a returned run first (first fit),
// else the untouched committed tail, committing more in growing batches. clean
// reports that the pages past the run header read as zero.
func (m *Memory) allocPages(n uint32) (start uint32, clean bool, err error) {
	prev := uint32(0)
	for link := m.free; link != 0; {
		r := m.readFree(link)
		if r.n < n {
			prev, link = link, r.next
			continue
		}
		next := r.next
		end := r.start + n
		if r.n > n {
			rest := freeRun{start: end, n: r.n - n, next: r.next, clean: r.clean}
			m.writeFree(rest)
			next = rest.start + 1
			end++
		}
		m.touched = max(m.touched, end)
		m.setNext(prev, next)
		return r.start, r.clean, nil
	}
	if need := n - min(n, m.pages-m.used); need > 0 {
		batch := max(need, minCommit, m.pages/2)
		if _, ok := m.Grow(min(batch, m.max-m.pages)); !ok || m.pages-m.used < n {
			return 0, false, ErrOutOfMemory
		}
	}
	start = m.used
	m.used += n
	m.touched = m.used
	return start, true, nil
}

// freePages returns a run of written pages to the free list, merging it with
// its neighbours.
func (m *Memory) freePages(start, n uint32) {
	prev, next := uint32(0), m.free
	for next != 0 && next-1 < start {
		prev, next = next, m.readFree(next).next
	}
	r := freeRun{start: start, n: n, next: next}
	if next != 0 && start+n == next-1 {
		nr := m.readFree(next)
		r.n += nr.n
		r.next = nr.next
	}
	if prev != 0 {
		if pr := m.readFree(prev); pr.start+pr.n == start {
			pr.n += r.n
			pr.next = r.next
			pr.clean = false
			m.writeFree(pr)
			return
		}
	}
	m.writeFree(r)
	m.setNext(prev, start+1)
}

// Trim gives the physical memory behind free pages back to the OS. They read
// as zero when next touched, apart from the run headers rewritten here.
func (m *Memory) Trim() error {
	for link := m.free; link != 0; {
		r := m.readFree(link)
		if !r.clean {
			lo, hi := uint64(pageOff(r.start)), uint64(pageOff(r.start+r.n))
			if err := discard(m.all[lo:hi]); err != nil {
				return err
			}
			r.clean = true
			m.writeFree(r)
		}
		link = r.next
	}
	return nil
}

// Discard lets the system take the memory behind the whole pages of
// [r, r+n), as a compositor drops the tiles far from its viewport. What
// they hold afterwards is undefined; where the system cannot drop pages
// they are left as they are.
func (m *Memory) Discard(r Ref, n uint32) {
	ps := uint64(sysPageSize)
	lo, hi := (uint64(r)+ps-1)&^(ps-1), (uint64(r)+uint64(n))&^(ps-1)
	if lo < hi {
		drop(m.all[lo:hi])
	}
}

// Recycle takes back every page handed out, as if every arena had been reset,
// so the Memory can serve another page. The first keep bytes stay resident;
// the OS may take the rest when it needs memory, and until it does, reusing
// them costs no page faults either. Arenas zero the pages as they hand them
// out again.
func (m *Memory) Recycle(keep uint64) error {
	if k := min(m.used, uint32(keep/PageSize)); m.touched > k {
		if err := lazyFree(m.all[pageOff(k):pageOff(m.touched)]); err != nil {
			return err
		}
	}
	m.touched = 0
	m.free = 0
	if m.used > 0 {
		m.writeFree(freeRun{start: 0, n: m.used})
		m.free = 1
	}
	return nil
}

// freeRuns lists the free list (for tests and debugging).
func (m *Memory) freeRuns() []freeRun {
	var rs []freeRun
	for link := m.free; link != 0; {
		r := m.readFree(link)
		rs = append(rs, r)
		link = r.next
	}
	return rs
}

// Room reports the memory still free, in bytes: in all, and the most in one
// run, the largest single allocation that can succeed.
func (m *Memory) Room() (total, largest uint64) {
	top := uint64(m.max - m.used)
	total, largest = top, top
	for link := m.free; link != 0; {
		r := m.readFree(link)
		total += uint64(r.n)
		largest = max(largest, uint64(r.n))
		link = r.next
	}
	return total * PageSize, largest * PageSize
}
