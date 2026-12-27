package h265

import "errors"

// ErrStream is a stream that does not parse as H.265.
var ErrStream = errors.New("h265: invalid stream")

// reader reads the bits of a NAL unit's payload, skipping its emulation
// prevention bytes (7.4.2), and counts those it skipped.
type reader struct {
	b    []byte
	i    int // the next byte
	bit  int // bits read of b[i]
	zero int // zero bytes before b[i]
	epb  int // emulation prevention bytes skipped
	bad  bool
}

func (r *reader) u(n int) uint32 {
	var v uint32
	for range n {
		if r.bit == 0 && r.zero >= 2 && r.i < len(r.b) && r.b[r.i] == 3 {
			r.i++
			r.zero = 0
			r.epb++
		}
		if r.i >= len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | uint32(r.b[r.i]>>(7-r.bit)&1)
		if r.bit++; r.bit == 8 {
			if r.b[r.i] == 0 {
				r.zero++
			} else {
				r.zero = 0
			}
			r.i++
			r.bit = 0
		}
	}
	return v
}

func (r *reader) flag() bool { return r.u(1) == 1 }

func (r *reader) skip(n int) {
	for n > 0 && !r.bad {
		k := min(n, 32)
		r.u(k)
		n -= k
	}
}

// ue is ue(v), at most 2^32-2.
func (r *reader) ue() int {
	z := 0
	for r.u(1) == 0 {
		if z++; z > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return int(uint32(1)<<z - 1 + r.u(z))
}

func (r *reader) se() int {
	v := r.ue()
	if v&1 == 1 {
		return (v + 1) / 2
	}
	return -v / 2
}

// in reads ue(v) and checks it is in [lo, hi], giving lo where not.
func (r *reader) in(lo, hi int) int {
	v := r.ue()
	if v < lo || v > hi {
		r.bad = true
		return lo
	}
	return v
}

// sin reads se(v) and checks it is in [lo, hi], giving lo where not.
func (r *reader) sin(lo, hi int) int {
	v := r.se()
	if v < lo || v > hi {
		r.bad = true
		return lo
	}
	return v
}

// moreData is more_rbsp_data(): whether bits are left before the
// rbsp_stop_one_bit.
func (r *reader) moreData() bool {
	last := len(r.b) - 1
	for last >= 0 && r.b[last] == 0 {
		last--
	}
	if last < 0 || r.bad {
		return false
	}
	stop := 7
	for r.b[last]>>(7-stop)&1 == 0 {
		stop--
	}
	return r.i < last || r.i == last && r.bit < stop
}

// aligned is whether the next bit starts a byte.
func (r *reader) aligned() bool { return r.bit == 0 }

// ceilLog2 is Ceil(Log2(n)).
func ceilLog2(n int) int {
	k := 0
	for 1<<k < n {
		k++
	}
	return k
}
