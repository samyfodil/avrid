package font

// digest is a filter of glyphs, HarfBuzz's set digest: a bit per glyph
// id, the id shifted three ways, modulo 64. A glyph not in it is not in
// the set; one in it may be.
type digest [3]uint64

var digestShifts = [3]uint{0, 4, 9}

func (d *digest) add(g int) {
	for i, s := range digestShifts {
		d[i] |= 1 << (uint(g>>s) & 63)
	}
}

func (d *digest) addRange(a, b int) {
	for i, s := range digestShifts {
		lo, hi := a>>s, b>>s
		if hi-lo >= 63 {
			d[i] = ^uint64(0)
			continue
		}
		for v := lo; v <= hi; v++ {
			d[i] |= 1 << (uint(v) & 63)
		}
	}
}

func (d *digest) may(g int) bool {
	for i, s := range digestShifts {
		if d[i]&(1<<(uint(g>>s)&63)) == 0 {
			return false
		}
	}
	return true
}

func (d *digest) intersects(o *digest) bool {
	return d[0]&o[0] != 0 && d[1]&o[1] != 0 && d[2]&o[2] != 0
}

func (d *digest) addCoverage(c []byte) {
	n := u16(c, 2)
	switch u16(c, 0) {
	case 1:
		n = min(n, (len(c)-4)/2)
		for k := range n {
			d.add(u16(c, 4+2*k))
		}
	case 2:
		n = min(n, (len(c)-4)/6)
		for k := range n {
			d.addRange(u16(c, 4+6*k), u16(c, 6+6*k))
		}
	}
}

// lookupDigest is a filter of the glyphs lookup lk of table GSUB, or GPOS
// if gpos, may apply at.
func lookupDigest(lk []byte, gpos bool) digest {
	var d digest
	typ := u16(lk, 0)
	for k := range min(u16(lk, 4), (len(lk)-6)/2) {
		st := sub(lk, u16(lk, 6+2*k))
		t := typ
		if gpos && t == 9 || !gpos && t == 7 {
			if u16(st, 0) != 1 {
				continue
			}
			t = u16(st, 2)
			st = sub(st, u32(st, 4))
		}
		if st == nil {
			continue
		}
		context := gpos && t == 7 || !gpos && t == 5
		chain := gpos && t == 8 || !gpos && t == 6
		switch {
		case context && u16(st, 0) == 3:
			d.addCoverage(sub(st, u16(st, 6)))
		case chain && u16(st, 0) == 3:
			nb := u16(st, 2)
			d.addCoverage(sub(st, u16(st, 6+2*nb)))
		default:
			d.addCoverage(sub(st, u16(st, 2)))
		}
	}
	return d
}
