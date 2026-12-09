package brotli

import "math/bits"

// A code is a canonical prefix code's decoding table, indexed by the next
// root bits of input (codes are packed MSB first, so they are stored
// bit-reversed). An entry is value<<16 | flags: the low 4 bits are the code
// length to consume and hufLink marks a link to a subtable at value whose
// index width is in bits 5-8. Codes are always complete, so every entry is
// set.
type code struct {
	tab  []uint32
	root uint
}

const (
	hufLink = 1 << 4
	maxRoot = 8
)

// sym decodes one symbol of c. The caller has refilled.
func (r *bitReader) sym(c *code) uint32 {
	e := c.tab[r.bits&(1<<c.root-1)]
	if e&hufLink != 0 {
		r.bits >>= c.root
		r.nb -= c.root
		e = c.tab[e>>16+uint32(r.bits&(1<<((e>>5)&15)-1))]
	}
	n := uint(e & 15)
	r.bits >>= n
	r.nb -= n
	return e >> 16
}

// alloc extends the table pool by n entries and returns them.
func (d *decoder) alloc(n int) []uint32 {
	if len(d.pool)+n > cap(d.pool) {
		p := make([]uint32, len(d.pool), 2*cap(d.pool)+n)
		copy(p, d.pool)
		d.pool = p
	}
	d.pool = d.pool[:len(d.pool)+n]
	return d.pool[len(d.pool)-n:]
}

// single is the code of one symbol, which takes no bits.
func (d *decoder) single(sym uint32) code {
	t := d.alloc(1)
	t[0] = sym << 16
	return code{tab: t}
}

// build makes the table for the complete code with lengths lens (0: unused
// symbol). Subtables are sized as in zlib, as wide as the longer codes under
// their root prefix need.
func (d *decoder) build(lens []uint8) code {
	var count [16]uint16
	maxLen := uint(0)
	for _, l := range lens {
		count[l]++
		maxLen = max(maxLen, uint(l))
	}
	count[0] = 0
	var offs [16]uint16
	for l := 1; l < 15; l++ {
		offs[l+1] = offs[l] + count[l]
	}
	sorted := d.sorted[:]
	for s, l := range lens {
		if l != 0 {
			sorted[offs[l]] = uint16(s)
			offs[l]++
		}
	}
	root := min(maxRoot, maxLen)
	start := len(d.pool)
	d.alloc(1 << root)
	left := count
	var next uint16
	var sub, width uint
	cur := ^uint32(0)
	i := 0
	for l := uint(1); l <= maxLen; l++ {
		for range count[l] {
			sym := uint32(sorted[i])
			i++
			rev := uint32(bits.Reverse16(next) >> (16 - l))
			next++
			tab := d.pool[start:]
			if l <= root {
				for j := rev; j < 1<<root; j += 1 << l {
					tab[j] = sym<<16 | uint32(l)
				}
				left[l]--
				continue
			}
			if p := rev & (1<<root - 1); p != cur {
				cur = p
				width = l - root
				free := 1 << width
				for width+root < maxLen {
					free -= int(left[width+root])
					if free <= 0 {
						break
					}
					width++
					free <<= 1
				}
				sub = uint(len(d.pool) - start)
				d.alloc(1 << width)
				tab = d.pool[start:]
				tab[p] = uint32(sub)<<16 | uint32(width)<<5 | hufLink
			}
			for j := rev >> root; j < 1<<width; j += 1 << (l - root) {
				tab[sub+uint(j)] = sym<<16 | uint32(l-root)
			}
			left[l]--
		}
		next <<= 1
	}
	return code{tab: d.pool[start:len(d.pool):len(d.pool)], root: root}
}

// clCode decodes the code lengths of the code length code: 2 to 4 bits,
// peeked 4 at a time, give value<<3 | bits.
var clCode = func() (t [16]uint8) {
	for p := range t {
		switch {
		case p&3 == 0:
			t[p] = 0<<3 | 2
		case p&3 == 1:
			t[p] = 4<<3 | 2
		case p&3 == 2:
			t[p] = 3<<3 | 2
		case p&4 == 0:
			t[p] = 2<<3 | 3
		case p&8 == 0:
			t[p] = 1<<3 | 4
		default:
			t[p] = 5<<3 | 4
		}
	}
	return t
}()

var clOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// readCode reads a prefix code over an alphabet of n symbols.
func (d *decoder) readCode(n int) (code, error) {
	r := &d.r
	r.refill()
	hskip := r.take(2)
	lens := d.lens[:n]
	clear(lens)
	if hskip == 1 {
		nsym := int(r.take(2)) + 1
		w := uint(bits.Len(uint(n - 1)))
		var syms [4]uint32
		for i := range nsym {
			s := r.take(w)
			if int(s) >= n {
				return code{}, errFormat
			}
			for _, p := range syms[:i] {
				if p == s {
					return code{}, errFormat
				}
			}
			syms[i] = s
		}
		switch nsym {
		case 1:
			return d.single(syms[0]), nil
		case 2:
			lens[syms[0]], lens[syms[1]] = 1, 1
		case 3:
			lens[syms[0]], lens[syms[1]], lens[syms[2]] = 1, 2, 2
		default:
			if r.take(1) == 0 {
				lens[syms[0]], lens[syms[1]], lens[syms[2]], lens[syms[3]] = 2, 2, 2, 2
			} else {
				lens[syms[0]], lens[syms[1]], lens[syms[2]], lens[syms[3]] = 1, 2, 3, 3
			}
		}
		return d.build(lens), nil
	}

	var cl [18]uint8
	space, num := 32, 0
	var last uint32
	for _, s := range clOrder[hskip:] {
		r.refill()
		e := clCode[r.bits&15]
		r.take(uint(e & 7))
		v := e >> 3
		cl[s] = v
		if v != 0 {
			space -= 32 >> v
			num++
			last = uint32(s)
			if space <= 0 {
				break
			}
		}
	}
	if r.overrun() {
		return code{}, errTruncated
	}
	var clc code
	switch {
	case num == 1:
		clc = d.single(last)
	case space == 0:
		clc = d.build(cl[:])
	default:
		return code{}, errFormat
	}

	space = 32768
	prev, repeat, repeatLen := uint8(8), 0, uint8(0)
	for s := 0; s < n && space > 0; {
		r.refill()
		c := r.sym(&clc)
		if c < 16 {
			repeat = 0
			lens[s] = uint8(c)
			if c != 0 {
				prev = uint8(c)
				space -= 32768 >> c
			}
			s++
			continue
		}
		extra, l := uint(2), prev
		if c == 17 {
			extra, l = 3, 0
		}
		if repeatLen != l {
			repeat, repeatLen = 0, l
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += int(r.take(extra)) + 3
		delta := repeat - old
		if s+delta > n {
			return code{}, errFormat
		}
		for i := range delta {
			lens[s+i] = l
		}
		s += delta
		if l != 0 {
			space -= delta << (15 - l)
		}
	}
	if r.overrun() {
		return code{}, errTruncated
	}
	if space != 0 {
		return code{}, errFormat
	}
	d.pool = d.pool[:len(d.pool)-len(clc.tab)]
	return d.build(lens), nil
}
