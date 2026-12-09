package font

// Marks placed without GPOS, as HarfBuzz's fallback positioning places
// them: around the base glyph's ink by their combining class.

// Combining classes.
const (
	cccAttachedBelowLeft  = 200
	cccAttachedBelow      = 202
	cccAttachedAbove      = 214
	cccAttachedAboveRight = 216
	cccBelowLeft          = 218
	cccBelow              = 220
	cccBelowRight         = 222
	cccAboveLeft          = 228
	cccAbove              = 230
	cccAboveRight         = 232
	cccDoubleBelow        = 233
	cccDoubleAbove        = 234
)

func recategorize(u rune, c uint8) uint8 {
	if c >= 200 {
		return c
	}
	if u&^0xff == 0xe00 {
		if c == 0 {
			switch u {
			case 0xe31, 0xe34, 0xe35, 0xe36, 0xe37, 0xe47, 0xe4c, 0xe4d, 0xe4e:
				c = cccAboveRight
			case 0xeb1, 0xeb4, 0xeb5, 0xeb6, 0xeb7, 0xebb, 0xecc, 0xecd:
				c = cccAbove
			case 0xebc:
				c = cccBelow
			}
		} else if u == 0xe3a {
			c = cccBelowRight
		}
	}
	switch c {
	case 22, 15, 16, 17, 23, 18, 19, 20, 21, 24, 25:
		return cccBelow
	case 13:
		return cccAttachedAbove
	case 10:
		return cccAboveRight
	case 11, 14:
		return cccAboveLeft
	case 26:
		return cccAbove
	case 28, 29, 31, 32, 27, 34, 35, 36:
		return cccAbove
	case 30, 33:
		return cccBelow
	case 3:
		return cccBelowRight
	case 107:
		return cccAboveRight
	case 118:
		return cccBelow
	case 122:
		return cccAbove
	case 129:
		return cccBelow
	case 132:
		return cccAbove
	case 131:
		return cccBelow
	}
	return c
}

func (s *Shaper) recategorizeMarks() {
	b := &s.b
	for i := range b.n {
		if g := &b.info[i]; g.gc == gcMn {
			g.ccc = recategorize(g.cp, g.ccc)
		}
	}
}

// extents is a glyph's ink box: its left edge, top, width and (negative)
// height.
type extents struct{ x, y, w, h float32 }

// glyphExtents is glyph g's ink box scaled by scale, as HarfBuzz measures
// it: from the glyf table, its left edge at the left side bearing, or from
// a CFF glyph's points.
func (f *Font) glyphExtents(g uint16, scale float32) (extents, bool) {
	if f.cff != nil {
		lo, hi, ok := f.cffBounds(g)
		if !ok {
			return extents{}, false
		}
		if lo[0] >= hi[0] || lo[1] >= hi[1] {
			return extents{}, true
		}
		return extents{float32(lo[0] * scale), float32(hi[1] * scale), float32((hi[0] - lo[0]) * scale), float32((lo[1] - hi[1]) * scale)}, true
	}
	if int(g) >= f.numGlyphs || f.glyf == nil {
		return extents{}, false
	}
	d := f.glyphData(g)
	if len(d) < 10 || int16(be.Uint16(d)) == 0 {
		return extents{}, true
	}
	x0, y0 := int(int16(be.Uint16(d[2:]))), int(int16(be.Uint16(d[4:])))
	x1, y1 := int(int16(be.Uint16(d[6:]))), int(int16(be.Uint16(d[8:])))
	lsb := min(x0, x1)
	if int(g) < f.numHMetrics {
		lsb = int(int16(be.Uint16(f.hmtx[4*int(g)+2:])))
	} else if o := 4*f.numHMetrics + 2*(int(g)-f.numHMetrics); o+2 <= len(f.hmtx) {
		lsb = int(int16(be.Uint16(f.hmtx[o:])))
	}
	return extents{float32(float32(lsb) * scale), float32(float32(max(y0, y1)) * scale),
		float32(float32(max(x0, x1)-min(x0, x1)) * scale), float32(float32(min(y0, y1)-max(y0, y1)) * scale)}, true
}

// fallbackMarks places the marks of each cluster around its base.
func (s *Shaper) fallbackMarks(f *Font, o ShapeOptions, adv func(uint16) float32, adjust bool) {
	b := &s.b
	start := 0
	for i := 1; i < b.n; i++ {
		if g := &b.info[i]; !g.isUnicodeMark() && g.uflags&upHidden == 0 && !g.ignorable() {
			s.markCluster(f, o, adv, start, i, adjust)
			start = i
		}
	}
	s.markCluster(f, o, adv, start, b.n, adjust)
}

func (s *Shaper) markCluster(f *Font, o ShapeOptions, adv func(uint16) float32, start, end int, adjust bool) {
	if end-start < 2 {
		return
	}
	info := s.b.info
	for i := start; i < end; i++ {
		if info[i].isUnicodeMark() {
			continue
		}
		j := i + 1
		for ; j < end; j++ {
			if info[j].uflags&upHidden != 0 || info[j].ignorable() {
				continue
			}
			if !info[j].isUnicodeMark() {
				break
			}
		}
		s.aroundBase(f, o, adv, i, j, adjust)
		i = j - 1
	}
}

func (s *Shaper) aroundBase(f *Font, o ShapeOptions, adv func(uint16) float32, base, end int, adjust bool) {
	b := &s.b
	info, pos := b.info, b.pos
	be, ok := f.glyphExtents(uint16(info[base].cp), o.Scale)
	if !ok {
		for i := base + 1; i < end; i++ {
			if info[i].gc == gcMn {
				if adjust {
					pos[i].xOff -= pos[i].xAdv
					pos[i].yOff -= pos[i].yAdv
				}
				pos[i].xAdv, pos[i].yAdv = 0, 0
			}
		}
		return
	}
	be.y += pos[base].yOff
	be.x = pos[base].xOff
	be.w = adv(uint16(info[base].cp))
	ligID := info[base].ligID()
	nComps := int(info[base].ligNumComps())
	var xOff, yOff float32
	if !b.rtl {
		xOff, yOff = -pos[base].xAdv, -pos[base].yAdv
	}
	comp, cluster := be, be
	lastComp, lastClass := -1, uint8(255)
	for i := base + 1; i < end; i++ {
		c := info[i].ccc
		if !info[i].isUnicodeMark() {
			c = 0
		}
		if c == 0 {
			if !b.rtl {
				xOff -= pos[i].xAdv
				yOff -= pos[i].yAdv
			} else {
				xOff += pos[i].xAdv
				yOff += pos[i].yAdv
			}
			continue
		}
		if nComps > 1 {
			k := int(info[i].ligComp()) - 1
			if ligID == 0 || ligID != info[i].ligID() || k >= nComps {
				k = nComps - 1
			}
			if lastComp != k {
				lastComp, lastClass, comp = k, 255, be
				if !o.RTL {
					comp.x += float32(float32(k)*comp.w) / float32(nComps)
				} else {
					comp.x += float32(float32(nComps-1-k)*comp.w) / float32(nComps)
				}
				comp.w /= float32(nComps)
			}
		}
		if lastClass != c {
			lastClass, cluster = c, comp
		}
		s.placeMark(f, o, &cluster, i, c)
		pos[i].xAdv, pos[i].yAdv = 0, 0
		pos[i].xOff += xOff
		pos[i].yOff += yOff
	}
}

func (s *Shaper) placeMark(f *Font, o ShapeOptions, be *extents, i int, c uint8) {
	b := &s.b
	me, ok := f.glyphExtents(uint16(b.info[i].cp), o.Scale)
	if !ok {
		return
	}
	gap := float32(f.UnitsPerEm*o.Scale) / 16
	p := &b.pos[i]
	p.xOff, p.yOff = 0, 0
	switch c {
	case cccDoubleBelow, cccDoubleAbove:
		if b.rtl {
			p.xOff = be.x - me.w/2 - me.x
		} else {
			p.xOff = be.x + be.w - me.w/2 - me.x
		}
	default:
		p.xOff = be.x + (be.w-me.w)/2 - me.x
	case cccAttachedBelowLeft, cccBelowLeft, cccAboveLeft:
		p.xOff = be.x - me.x
	case cccAttachedAboveRight, cccBelowRight, cccAboveRight:
		p.xOff = be.x + be.w - me.w - me.x
	}
	switch c {
	case cccDoubleBelow, cccBelowLeft, cccBelow, cccBelowRight, cccAttachedBelowLeft, cccAttachedBelow:
		if c != cccAttachedBelowLeft && c != cccAttachedBelow {
			be.h -= gap
		}
		p.yOff = be.y + be.h - me.y
		if (gap > 0) == (p.yOff > 0) {
			be.h -= p.yOff
			p.yOff = 0
		}
		be.h += me.h
	case cccDoubleAbove, cccAboveLeft, cccAbove, cccAboveRight, cccAttachedAbove, cccAttachedAboveRight:
		if c != cccAttachedAbove && c != cccAttachedAboveRight {
			be.y += gap
			be.h -= gap
		}
		p.yOff = be.y - me.y - me.h
		if (gap > 0) != (p.yOff > 0) {
			corr := -p.yOff / 2
			be.y += corr
			be.h -= corr
			p.yOff += corr
		}
		be.y -= me.h
		be.h += me.h
	}
}
