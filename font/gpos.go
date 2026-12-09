package font

// Pair kerning from the GPOS table's kern feature, which HarfBuzz, and so
// Chrome, applies in place of the kern table when a font has it. Lookups
// are walked at query time: each adds the adjustment of its first subtable
// that covers the pair.

// u16 is the big-endian uint16 at off in b, or 0 past its end.
func u16(b []byte, off int) int {
	if off < 0 || off+2 > len(b) {
		return 0
	}
	return int(b[off])<<8 | int(b[off+1])
}

// sub is b from off, or nil past its end.
func sub(b []byte, off int) []byte {
	if off <= 0 || off >= len(b) {
		return nil
	}
	return b[off:]
}

// pairSub is a pair adjustment subtable of lookup lookup.
type pairSub struct {
	st     []byte
	lookup int
}

// maxKernSubtables bounds the pair subtables a font may have.
const maxKernSubtables = 256

// parseGPOS finds the pair adjustment subtables of the kern feature.
func (f *Font) parseGPOS(t []byte) {
	if u16(t, 0) != 1 {
		return
	}
	features, lookups := sub(t, u16(t, 6)), sub(t, u16(t, 8))
	nl := u16(lookups, 0)
	seen := map[int]bool{}
	var order []int
	for i := range u16(features, 0) {
		rec := 2 + 6*i
		if string(features[rec:min(rec+4, len(features))]) != "kern" {
			continue
		}
		feat := sub(features, u16(features, rec+4))
		for j := range u16(feat, 2) {
			if l := u16(feat, 4+2*j); l < nl && !seen[l] {
				seen[l] = true
				order = append(order, l)
			}
		}
	}
	sortInts(order)
	for _, l := range order {
		lk := sub(lookups, u16(lookups, 2+2*l))
		typ := u16(lk, 0)
		for k := range u16(lk, 4) {
			st := sub(lk, u16(lk, 6+2*k))
			if typ == 9 && u16(st, 0) == 1 && u16(st, 2) == 2 {
				off := u16(st, 4)<<16 | u16(st, 6)
				st = sub(st, off)
			} else if typ != 2 {
				continue
			}
			if st != nil && len(f.pairs) < maxKernSubtables {
				f.pairs = append(f.pairs, pairSub{st, l})
			}
		}
	}
	f.gposKern = len(order) > 0
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// coverage is g's index in coverage table c, or -1.
func coverage(c []byte, g int) int {
	n := u16(c, 2)
	switch u16(c, 0) {
	case 1:
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			switch v := u16(c, 4+2*m); {
			case v == g:
				return m
			case v < g:
				lo = m + 1
			default:
				hi = m
			}
		}
	case 2:
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			r := 4 + 6*m
			switch {
			case g < u16(c, r):
				hi = m
			case g > u16(c, r+2):
				lo = m + 1
			default:
				return u16(c, r+4) + g - u16(c, r)
			}
		}
	}
	return -1
}

// class is g's class in class definition table c.
func class(c []byte, g int) int {
	switch u16(c, 0) {
	case 1:
		start := u16(c, 2)
		if g >= start && g-start < u16(c, 4) {
			return u16(c, 6+2*(g-start))
		}
	case 2:
		lo, hi := 0, u16(c, 2)
		for lo < hi {
			m := (lo + hi) / 2
			r := 4 + 6*m
			switch {
			case g < u16(c, r):
				hi = m
			case g > u16(c, r+2):
				lo = m + 1
			default:
				return u16(c, r+4)
			}
		}
	}
	return 0
}

// valueSize is the size of a value record of format vf.
func valueSize(vf int) int {
	n := 0
	for v := vf & 0xff; v != 0; v &= v - 1 {
		n += 2
	}
	return n
}

// xAdvance is the x advance adjustment of the value record of format vf at
// off in b.
func xAdvance(b []byte, off, vf int) int {
	if vf&4 == 0 {
		return 0
	}
	if vf&1 != 0 {
		off += 2
	}
	if vf&2 != 0 {
		off += 2
	}
	return int(int16(u16(b, off)))
}

// gposPair is the kern feature's adjustment between glyphs a and b.
func (f *Font) gposPair(a, b int) int {
	sum, done := 0, -1
	for _, p := range f.pairs {
		if p.lookup == done {
			continue
		}
		if v, ok := pairValue(p.st, a, b); ok {
			sum, done = sum+v, p.lookup
		}
	}
	return sum
}

// pairValue is pair subtable st's adjustment between glyphs a and b, and
// whether it covers the pair.
func pairValue(st []byte, a, b int) (int, bool) {
	ci := coverage(sub(st, u16(st, 2)), a)
	if ci < 0 {
		return 0, false
	}
	vf1, vf2 := u16(st, 4), u16(st, 6)
	s1, s2 := valueSize(vf1), valueSize(vf2)
	switch u16(st, 0) {
	case 1:
		if ci >= u16(st, 8) {
			return 0, false
		}
		set := sub(st, u16(st, 10+2*ci))
		rec := 2 + s1 + s2
		lo, hi := 0, u16(set, 0)
		for lo < hi {
			m := (lo + hi) / 2
			p := 2 + rec*m
			switch v := u16(set, p); {
			case v == b:
				return xAdvance(set, p+2, vf1), true
			case v < b:
				lo = m + 1
			default:
				hi = m
			}
		}
	case 2:
		c1 := class(sub(st, u16(st, 8)), a)
		c2 := class(sub(st, u16(st, 10)), b)
		n1, n2 := u16(st, 12), u16(st, 14)
		if c1 >= n1 || c2 >= n2 {
			return 0, false
		}
		return xAdvance(st, 16+(c1*n2+c2)*(s1+s2), vf1), true
	}
	return 0, false
}
