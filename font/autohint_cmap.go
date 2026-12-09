package font

// ahCharmap matches skrifa's Charmap: the cmap subtable it picks and how it maps
// and enumerates characters.
type ahCharmap struct {
	sub       []byte // the subtable, to the end of the cmap table
	format    int    // 4 or 12; 0 for none
	symbol    bool
	numGlyphs uint32
}

func newAhCharmap(cmap []byte, numGlyphs int) ahCharmap {
	m := ahCharmap{numGlyphs: uint32(numGlyphs)}
	if len(cmap) < 4 {
		return m
	}
	const (
		kindNone = iota
		kindBMP
		kindFull
		kindSymbol
	)
	kind := kindNone
	n := int(be.Uint16(cmap[2:]))
	if 4+8*n > len(cmap) {
		return m
	}
	for i := n - 1; i >= 0; i-- {
		rec := cmap[4+8*i:]
		pid, eid, off := be.Uint16(rec), be.Uint16(rec[2:]), be.Uint32(rec[4:])
		var k int
		switch {
		case pid == 3 && eid == 0:
			k = kindSymbol
		case pid == 3 && eid == 10, pid == 0 && eid == 4:
			k = kindFull
		case pid == 0 && eid == 5:
			continue
		case pid == 2, pid == 0, pid == 3 && eid == 1:
			k = kindBMP
		default:
			continue
		}
		if off == 0 || uint64(off)+2 > uint64(len(cmap)) {
			continue
		}
		sub := cmap[off:]
		format := int(be.Uint16(sub))
		if format == 4 && len(sub) < 16 || format == 12 && len(sub) < 16 || format != 4 && format != 12 {
			continue
		}
		if k > kind {
			kind = k
			m.sub, m.format, m.symbol = sub, format, k == kindSymbol
		}
	}
	return m
}

// cmap4 arrays: end codes, start codes, deltas, range offsets; each empty
// when it does not fit, as read-fonts reads them.
func (m *ahCharmap) cmap4() (segs int, end, start, delta, ro, gids []byte) {
	segs = int(be.Uint16(m.sub[6:])) / 2
	arr := func(off int) []byte {
		if off+2*segs > len(m.sub) {
			return nil
		}
		return m.sub[off : off+2*segs]
	}
	end = arr(14)
	start = arr(16 + 2*segs)
	delta = arr(16 + 4*segs)
	ro = arr(16 + 6*segs)
	if g := 16 + 8*segs; g <= len(m.sub) {
		gids = m.sub[g : g+(len(m.sub)-g)/2*2]
	}
	return
}

func ahU16(a []byte, i int) (uint16, bool) {
	if 2*i+2 > len(a) {
		return 0, false
	}
	return be.Uint16(a[2*i:]), true
}

func (m *ahCharmap) cmap4Glyph(cp uint16, i int, startCode uint16, delta, ro, gids []byte) (uint32, bool) {
	d, ok := ahU16(delta, i)
	if !ok {
		return 0, false
	}
	r, ok := ahU16(ro, i)
	if !ok {
		return 0, false
	}
	if r == 0 {
		return uint32(uint16(int32(cp) + int32(int16(d)))), true
	}
	off := int(r)/2 + int(cp-startCode)
	off = max(off-(len(ro)/2-i), 0)
	g, ok := ahU16(gids, off)
	if !ok || g == 0 {
		return 0, false
	}
	return uint32(uint16(int32(g) + int32(int16(d)))), true
}

func (m *ahCharmap) groups12() []byte {
	n := uint64(be.Uint32(m.sub[12:]))
	if 16+12*n > uint64(len(m.sub)) {
		return nil
	}
	return m.sub[16 : 16+12*n]
}

func (m *ahCharmap) mapImpl(cp uint32) (uint32, bool) {
	var g uint32
	switch m.format {
	case 4:
		if cp > 0xFFFF {
			return 0, false
		}
		segs, end, start, delta, ro, gids := m.cmap4()
		c := uint16(cp)
		lo, hi := 0, segs
		found := false
		for lo < hi {
			i := (lo + hi) / 2
			s, ok := ahU16(start, i)
			if !ok {
				return 0, false
			}
			if c < s {
				hi = i
				continue
			}
			e, ok := ahU16(end, i)
			if !ok {
				return 0, false
			}
			if c > e {
				lo = i + 1
				continue
			}
			var gok bool
			if g, gok = m.cmap4Glyph(c, i, s, delta, ro, gids); !gok {
				return 0, false
			}
			found = true
			break
		}
		if !found {
			return 0, false
		}
	case 12:
		gr := m.groups12()
		lo, hi := 0, len(gr)/12
		found := false
		for lo < hi {
			i := (lo + hi) / 2
			s, e := be.Uint32(gr[12*i:]), be.Uint32(gr[12*i+4:])
			if cp < s {
				hi = i
			} else if cp > e {
				lo = i + 1
			} else {
				g = be.Uint32(gr[12*i+8:]) + (cp - s)
				found = true
				break
			}
		}
		if !found {
			return 0, false
		}
	default:
		return 0, false
	}
	return g, g != 0
}

func (m *ahCharmap) lookup(r rune) (uint32, bool) {
	cp := uint32(r)
	if g, ok := m.mapImpl(cp); ok {
		return g, true
	}
	if m.symbol && cp <= 0xFF {
		return m.mapImpl(cp + 0xF000)
	}
	return 0, false
}

// each calls fn for every mapping in the order skrifa's Mappings yields
// them, skipping glyph 0.
func (m *ahCharmap) each(fn func(cp, g uint32)) {
	switch m.format {
	case 4:
		segs, end, start, delta, ro, gids := m.cmap4()
		rng := func(i int) (uint32, uint32, bool) {
			s, ok1 := ahU16(start, i)
			e, ok2 := ahU16(end, i)
			return uint32(s), uint32(e) + 1, ok1 && ok2
		}
		cs, ce, ok := rng(0)
		if !ok {
			cs, ce = 0, 0
		}
		curStart := uint16(cs)
		for i := 0; ; {
			for cp := cs; cp < ce; cp++ {
				if g, ok := m.cmap4Glyph(uint16(cp), i, curStart, delta, ro, gids); ok && g != 0 {
					fn(cp, g)
				}
			}
			cs = ce
			i++
			if i >= segs {
				return
			}
			ns, ne, ok := rng(i)
			if !ok {
				return
			}
			cs, ce = max(ns, cs), max(ne, ce)
			curStart = uint16(cs)
		}
	case 12:
		gr := m.groups12()
		group := func(i int) (s, e uint64, start, ref uint32) {
			start = be.Uint32(gr[12*i:])
			e = uint64(be.Uint32(gr[12*i+4:])) + 1
			ref = be.Uint32(gr[12*i+8:])
			lim := uint64(m.numGlyphs) - min(uint64(m.numGlyphs), uint64(ref)) + uint64(start)
			e = min(lim, min(e, 0x10FFFF))
			return uint64(start), e, start, ref
		}
		n := len(gr) / 12
		if n == 0 {
			return
		}
		s, e, start, ref := group(0)
		for i := 0; ; {
			for cp := s; cp < e; cp++ {
				if g := ref + (uint32(cp) - start); g != 0 {
					fn(uint32(cp), g)
				}
			}
			i++
			if i >= n {
				return
			}
			ns, ne, nstart, nref := group(i)
			if ns < e {
				ns = e
			}
			s, e, start, ref = ns, ne, nstart, nref
		}
	}
}
