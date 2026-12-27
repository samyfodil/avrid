package h264

// Direct prediction of B macroblocks (8.4.1.2), as FFmpeg's h264_direct.c
// does it.

// scaleFactor is get_scale_factor: DistScaleFactor for list 0 reference
// i.
func (d *Decoder) scaleFactor(poc, poc1, i int) int {
	r := &d.s.refList[0][i]
	td := clip8(poc1 - r.poc)
	if td == 0 || r.pic != nil && r.pic.long {
		return 256
	}
	tb := clip8(poc - r.poc)
	tx := (16384 + abs(td)>>1) / td
	return min(max((tb*tx+32)>>6, -1024), 1023)
}

// distScaleFactor is ff_h264_direct_dist_scale_factor.
func (d *Decoder) distScaleFactor() {
	s := &d.s
	cur := d.cur
	poc := cur.poc
	if d.structure != picFrame {
		poc = cur.fieldPoc[0]
		if d.structure == picBottom {
			poc = cur.fieldPoc[1]
		}
	}
	poc1 := s.refList[1][0].poc
	if d.mbaffFrame {
		for f := range 2 {
			p, p1 := cur.fieldPoc[f], s.refList[1][0].pic.fieldPoc[f]
			for i := range 2 * s.sh.refCount[0] {
				s.distScaleField[f][i^f] = d.scaleFactor(p, p1, i+16)
			}
		}
	}
	for i := range s.sh.refCount[0] {
		s.distScale[i] = d.scaleFactor(poc, poc1, i)
	}
}

// fillColMap is fill_colmap: which list 0 index each reference of the
// colocated picture is.
func (d *Decoder) fillColMap(m *[2][48]int, l, field, colField int, mbafi bool) {
	s := &d.s
	ref1 := s.refList[1][0].pic
	start, end := 0, s.sh.refCount[0]
	if mbafi {
		start, end = 16, 16+2*s.sh.refCount[0]
	}
	interl := mbafi || d.structure != picFrame
	m[l] = [48]int{}
	for rfield := range 2 {
		for old := range ref1.refCount[colField][l] {
			poc := ref1.refPoc[colField][l][old]
			if !interl {
				poc |= 3
			} else if poc&3 == 3 {
				poc = poc&^3 + rfield + 1
			}
			for j := start; j < end; j++ {
				r := &s.refList[0][j]
				if r.pic == nil || 4*r.pic.frameNum+r.structure&3 != poc {
					continue
				}
				cur := j
				if mbafi {
					cur = (j - 16) ^ field
				}
				if ref1.mbaff {
					m[l][2*old+(rfield^field)+16] = cur
				}
				if rfield == field || !interl {
					m[l][old] = cur
				}
				break
			}
		}
	}
}

// directRefInit is ff_h264_direct_ref_list_init.
func (d *Decoder) directRefInit() {
	s := &d.s
	sh := &s.sh
	cur := d.cur
	sidx := d.structure&1 ^ 1
	for l := range sh.listCount {
		cur.refCount[sidx][l] = sh.refCount[l]
		for j := range sh.refCount[l] {
			r := &s.refList[l][j]
			cur.refPoc[sidx][l][j] = 0
			if r.pic != nil {
				cur.refPoc[sidx][l][j] = 4*r.pic.frameNum + r.structure&3
			}
		}
	}
	if d.structure == picFrame {
		cur.refCount[1] = cur.refCount[0]
		cur.refPoc[1] = cur.refPoc[0]
	}
	if d.curSlice == 0 {
		cur.mbaff = d.mbaffFrame
	}
	s.colFieldOff = 0
	if sh.listCount != 2 || sh.refCount[1] == 0 || s.refList[1][0].pic == nil {
		return
	}
	ref1 := &s.refList[1][0]
	ref1sidx := ref1.structure&1 ^ 1
	if d.structure == picFrame {
		cp := ref1.pic.fieldPoc
		if cp[0] == intMax && cp[1] == intMax {
			s.colParity = 1
		} else {
			s.colParity = 0
			if abs(cp[0]-cur.poc) >= abs(cp[1]-cur.poc) {
				s.colParity = 1
			}
		}
		sidx, ref1sidx = s.colParity, s.colParity
	} else if d.structure&ref1.structure == 0 && !ref1.pic.mbaff {
		s.colFieldOff = 2*ref1.structure - 3
	}
	if sh.nos != sliceB || sh.directSpatial {
		return
	}
	for l := range 2 {
		d.fillColMap(&s.mapCol, l, sidx, ref1sidx, false)
		if d.mbaffFrame {
			for f := range 2 {
				d.fillColMap(&s.mapColField[f], l, f, f, true)
			}
		}
	}
}

const mb16x16OrIntra = mb16x16 | mbIntra

// colocated says where the motion of the colocated macroblock is, for
// the three ways a frame or field macroblock meets a frame or field one,
// as FFmpeg's l1ref and l1mv pointers and their strides do.
type colocated struct {
	pic  *picture
	xy   int
	mode int // colSame, colFieldOfFrame or colFrameOfField
	odd  bool
}

const (
	colSame         = iota // b8_stride 2
	colFieldOfFrame        // a frame macroblock whose colocated one is a field one: b8_stride 0
	colFrameOfField        // a field macroblock whose colocated pair is frame coded
)

// ref8 is l1ref[l][x8 + y8*b8_stride].
func (c *colocated) ref8(l, x8, y8, mbW int) int {
	switch c.mode {
	case colFieldOfFrame:
		o := 0
		if c.odd {
			o = 2
		}
		return int(c.pic.ref[l][c.xy*4+o+x8])
	case colFrameOfField:
		if y8 == 0 {
			return int(c.pic.ref[l][c.xy*4+x8])
		}
		return int(c.pic.ref[l][(c.xy+mbW)*4+2+x8])
	}
	return int(c.pic.ref[l][c.xy*4+2*y8+x8])
}

// mv8 is l1mv[l][x8*3 + y8*b4_stride], the motion used for the 8×8 block
// (x8, y8) when the current and colocated macroblocks differ in being
// field or frame ones.
func (c *colocated) mv8(l, x8, y8, mbW int) mvec {
	switch c.mode {
	case colFieldOfFrame:
		row := y8
		if c.odd {
			row += 2
		}
		return c.pic.mv[l][c.xy*16+row*4+3*x8]
	case colFrameOfField:
		if y8 == 0 {
			return c.pic.mv[l][c.xy*16+3*x8]
		}
		return c.pic.mv[l][(c.xy+mbW)*16+2*4+3*x8]
	}
	return c.pic.mv[l][c.xy*16+y8*4+3*x8]
}

// mv4 is the motion of 4×4 block (x, y) of a colocated macroblock of the
// same kind as the current one.
func (c *colocated) mv4(l, x, y int) mvec { return c.pic.mv[l][c.xy*16+y*4+x] }

// colocate finds the colocated macroblock and sets the macroblock and
// sub-macroblock types it gives, for both kinds of direct prediction.
func (d *Decoder) colocate(typ *uint32, sub *uint32, spatial bool) (c colocated, colType [2]uint32) {
	s := &d.s
	ref1 := s.refList[1][0].pic
	c.pic = ref1
	c.xy = s.addr
	isB8 := *typ&mb8x8 != 0
	w := d.mbW
	if ref1.mbType[s.addr]&mbInterlaced != 0 {
		if *typ&mbInterlaced == 0 {
			c.xy = s.mbX + (s.mbY&^1+s.colParity)*w
			c.mode = colFieldOfFrame
			c.odd = s.mbY&1 == 1
		} else {
			c.xy += w * s.colFieldOff
		}
	} else if *typ&mbInterlaced != 0 {
		c.xy = s.mbX + (s.mbY&^1)*w
		c.mode = colFrameOfField
		colType[0], colType[1] = ref1.mbType[c.xy], ref1.mbType[c.xy+w]
		if colType[0]&mbInterlaced != colType[1]&mbInterlaced {
			colType[0] &^= mbInterlaced
			colType[1] &^= mbInterlaced
		}
		if spatial {
			*sub |= mb16x16 | mbDirect2
		} else {
			*sub = mb16x16 | mbP0L0 | mbP0L1 | mbDirect2
		}
		if colType[0]&mb16x16OrIntra != 0 && colType[1]&mb16x16OrIntra != 0 && !isB8 {
			*typ |= mb16x8 | mbDirect2
		} else {
			*typ |= mb8x8
		}
		if !spatial {
			*typ |= mbL0L1
		}
		return c, colType
	}
	colType[0] = ref1.mbType[c.xy]
	colType[1] = colType[0]
	if spatial {
		*sub |= mb16x16 | mbDirect2
	} else {
		*sub = mb16x16 | mbP0L0 | mbP0L1 | mbDirect2
	}
	switch {
	case !isB8 && colType[0]&mb16x16OrIntra != 0:
		*typ |= mb16x16 | mbDirect2
		if !spatial {
			*typ |= mbP0L0 | mbP0L1
		}
	case !isB8 && colType[0]&(mb16x8|mb8x16) != 0:
		*typ |= mbDirect2 | colType[0]&(mb16x8|mb8x16)
		if !spatial {
			*typ |= mbL0L1
		}
	default:
		if !d.sps.direct8x8 {
			if spatial {
				*sub += mb8x8 - mb16x16
			} else {
				*sub = mb8x8 | mbP0L0 | mbP0L1 | mbDirect2
			}
		}
		*typ |= mb8x8
		if !spatial {
			*typ |= mbL0L1
		}
	}
	return c, colType
}

// predDirect predicts the motion of a B_Skip or B_Direct_16x16
// macroblock, or of the direct sub-macroblocks of a B_8x8 one, as
// ff_h264_pred_direct_motion does, and gives the macroblock type that
// results.
func (d *Decoder) predDirect(typ uint32) uint32 {
	s := &d.s
	if s.refList[1][0].pic == nil {
		s.directType = typ
		return typ
	}
	if s.sh.directSpatial {
		typ = d.spatialDirect(typ)
	} else {
		typ = d.temporalDirect(typ)
	}
	s.directType = typ
	return typ
}

func absLE1(v mvec) bool { return v[0] >= -1 && v[0] <= 1 && v[1] >= -1 && v[1] <= 1 }

func (d *Decoder) spatialDirect(typ uint32) uint32 {
	s := &d.s
	isB8 := typ&mb8x8 != 0
	sub := uint32(mbL0L1)
	var ref [2]int
	var mv [2]mvec
	for l := range 2 {
		rc, mc := &s.refCache[l], &s.mvCache[l]
		left, top := int(rc[c8(-1, 0)]), int(rc[c8(0, -1)])
		refc, c := int(rc[c8(4, -1)]), mc[c8(4, -1)]
		if refc == refNA {
			refc, c = int(rc[c8(-1, -1)]), mc[c8(-1, -1)]
		}
		r := int(min(uint32(left), uint32(top), uint32(refc)))
		ref[l] = int(int32(uint32(r)))
		if ref[l] >= 0 {
			a, b := mc[c8(-1, 0)], mc[c8(0, -1)]
			match := nb(left == ref[l]) + nb(top == ref[l]) + nb(refc == ref[l])
			switch {
			case match > 1:
				mv[l] = mvec{mid(a[0], b[0], c[0]), mid(a[1], b[1], c[1])}
			case left == ref[l]:
				mv[l] = a
			case top == ref[l]:
				mv[l] = b
			default:
				mv[l] = c
			}
		} else {
			mask := ^uint32(mbL0 << (2 * l))
			mv[l] = mvec{}
			ref[l] = -1
			if !isB8 {
				typ &= mask
			}
			sub &= mask
		}
	}
	if ref[0] < 0 && ref[1] < 0 {
		ref[0], ref[1] = 0, 0
		if !isB8 {
			typ |= mbL0L1
		}
		sub |= mbL0L1
	}
	const partBits = mb8x8 | mb16x8 | mb8x16 | mbP1L0 | mbP1L1
	if !isB8 && mv[0] == (mvec{}) && mv[1] == (mvec{}) {
		for l := range 2 {
			s.fillRef(l, c8(0, 0), 4, 4, ref[l])
			s.fillMV(l, c8(0, 0), 4, 4, mvec{})
		}
		return typ&^partBits | mb16x16 | mbDirect2
	}

	c, colType := d.colocate(&typ, &sub, true)
	long := c.pic.long
	if typ&mbInterlaced != colType[0]&mbInterlaced {
		n := 0
		for i8 := range 4 {
			x8, y8 := i8&1, i8>>1
			if isB8 && s.sub[i8]&mbDirect2 == 0 {
				continue
			}
			s.sub[i8] = sub
			b := int(scan8[4*i8])
			s.fillRef(0, b, 2, 2, ref[0])
			s.fillRef(1, b, 2, 2, ref[1])
			a, bb := mv[0], mv[1]
			if colType[y8]&mbIntra == 0 && !long {
				r0 := c.ref8(0, x8, y8, d.mbW)
				if r0 == 0 && absLE1(c.mv8(0, x8, y8, d.mbW)) ||
					r0 < 0 && c.ref8(1, x8, y8, d.mbW) == 0 && absLE1(c.mv8(1, x8, y8, d.mbW)) {
					a, bb = mvec{}, mvec{}
					if ref[0] > 0 {
						a = mv[0]
					}
					if ref[1] > 0 {
						bb = mv[1]
					}
					n++
				}
			}
			s.fillMV(0, b, 2, 2, a)
			s.fillMV(1, b, 2, 2, bb)
		}
		if !isB8 && n&3 == 0 {
			typ = typ&^partBits | mb16x16 | mbDirect2
		}
		return typ
	}
	if typ&mb16x16 != 0 {
		s.fillRef(0, c8(0, 0), 4, 4, ref[0])
		s.fillRef(1, c8(0, 0), 4, 4, ref[1])
		a, b := mv[0], mv[1]
		if colType[0]&mbIntra == 0 && !long {
			r0 := c.ref8(0, 0, 0, d.mbW)
			if r0 == 0 && absLE1(c.mv4(0, 0, 0)) ||
				r0 < 0 && c.ref8(1, 0, 0, d.mbW) == 0 && absLE1(c.mv4(1, 0, 0)) && uint(d.x264Build) > 33 {
				a, b = mvec{}, mvec{}
				if ref[0] > 0 {
					a = mv[0]
				}
				if ref[1] > 0 {
					b = mv[1]
				}
			}
		}
		s.fillMV(0, c8(0, 0), 4, 4, a)
		s.fillMV(1, c8(0, 0), 4, 4, b)
		return typ
	}
	n := 0
	for i8 := range 4 {
		x8, y8 := i8&1, i8>>1
		if isB8 && s.sub[i8]&mbDirect2 == 0 {
			continue
		}
		s.sub[i8] = sub
		b := int(scan8[4*i8])
		s.fillMV(0, b, 2, 2, mv[0])
		s.fillMV(1, b, 2, 2, mv[1])
		s.fillRef(0, b, 2, 2, ref[0])
		s.fillRef(1, b, 2, 2, ref[1])
		if colType[0]&mbIntra != 0 || long {
			continue
		}
		r0 := c.ref8(0, x8, y8, d.mbW)
		if !(r0 == 0 || r0 < 0 && c.ref8(1, x8, y8, d.mbW) == 0 && uint(d.x264Build) > 33) {
			continue
		}
		ll := 1
		if r0 == 0 {
			ll = 0
		}
		if sub&mb16x16 != 0 {
			if absLE1(c.mv4(ll, 3*x8, 3*y8)) {
				if ref[0] == 0 {
					s.fillMV(0, b, 2, 2, mvec{})
				}
				if ref[1] == 0 {
					s.fillMV(1, b, 2, 2, mvec{})
				}
				n += 4
			}
			continue
		}
		m := 0
		for i4 := range 4 {
			if absLE1(c.mv4(ll, 2*x8+i4&1, 2*y8+i4>>1)) {
				k := int(scan8[4*i8+i4])
				if ref[0] == 0 {
					s.mvCache[0][k] = mvec{}
				}
				if ref[1] == 0 {
					s.mvCache[1][k] = mvec{}
				}
				m++
			}
		}
		if m&3 == 0 {
			s.sub[i8] = s.sub[i8] - mb8x8 + mb16x16
		}
		n += m
	}
	if !isB8 && n&15 == 0 {
		typ = typ&^partBits | mb16x16 | mbDirect2
	}
	return typ
}

func (d *Decoder) temporalDirect(typ uint32) uint32 {
	s := &d.s
	isB8 := typ&mb8x8 != 0
	var sub uint32
	c, colType := d.colocate(&typ, &sub, false)
	mapCol, dist := &s.mapCol, &s.distScale
	if d.mbaffFrame && typ&mbInterlaced != 0 {
		mapCol, dist = &s.mapColField[s.mbY&1], &s.distScaleField[s.mbY&1]
	}
	refOff := 0
	if c.pic.mbaff && colType[0]&mbInterlaced != 0 {
		refOff = 16
	}
	// colRef is the list 0 index and the list whose motion a colocated
	// 8×8 block with these references predicts from.
	colRef := func(r0, r1 int) (int, int) {
		if r0 >= 0 {
			return mapCol[0][min(r0+refOff, 47)], 0
		}
		return mapCol[1][min(max(r1+refOff, 0), 47)], 1
	}
	if typ&mbInterlaced != colType[0]&mbInterlaced {
		yShift := 0
		if typ&mbInterlaced == 0 {
			yShift = 2
		}
		for i8 := range 4 {
			x8, y8 := i8&1, i8>>1
			if isB8 && s.sub[i8]&mbDirect2 == 0 {
				continue
			}
			s.sub[i8] = sub
			b := int(scan8[4*i8])
			s.fillRef(1, b, 2, 2, 0)
			if colType[y8]&mbIntra != 0 {
				s.fillRef(0, b, 2, 2, 0)
				s.fillMV(0, b, 2, 2, mvec{})
				s.fillMV(1, b, 2, 2, mvec{})
				continue
			}
			ref0, l := colRef(c.ref8(0, x8, y8, d.mbW), c.ref8(1, x8, y8, d.mbW))
			scale := dist[ref0&31]
			s.fillRef(0, b, 2, 2, ref0)
			mc := c.mv8(l, x8, y8, d.mbW)
			myCol := int(mc[1]) * (1 << yShift) / 2
			mx := (scale*int(mc[0]) + 128) >> 8
			my := (scale*myCol + 128) >> 8
			s.fillMV(0, b, 2, 2, mvec{int16(mx), int16(my)})
			s.fillMV(1, b, 2, 2, mvec{int16(mx - int(mc[0])), int16(my - myCol)})
		}
		return typ
	}
	if typ&mb16x16 != 0 {
		s.fillRef(1, c8(0, 0), 4, 4, 0)
		ref := 0
		var mv0, mv1 mvec
		if colType[0]&mbIntra == 0 {
			ref0, l := colRef(c.ref8(0, 0, 0, d.mbW), c.ref8(1, 0, 0, d.mbW))
			scale := dist[ref0&31]
			mc := c.mv4(l, 0, 0)
			mx := (scale*int(mc[0]) + 128) >> 8
			my := (scale*int(mc[1]) + 128) >> 8
			ref = ref0
			mv0 = mvec{int16(mx), int16(my)}
			mv1 = mvec{int16(mx - int(mc[0])), int16(my - int(mc[1]))}
		}
		s.fillRef(0, c8(0, 0), 4, 4, ref)
		s.fillMV(0, c8(0, 0), 4, 4, mv0)
		s.fillMV(1, c8(0, 0), 4, 4, mv1)
		return typ
	}
	for i8 := range 4 {
		x8, y8 := i8&1, i8>>1
		if isB8 && s.sub[i8]&mbDirect2 == 0 {
			continue
		}
		s.sub[i8] = sub
		b := int(scan8[4*i8])
		s.fillRef(1, b, 2, 2, 0)
		if colType[0]&mbIntra != 0 {
			s.fillRef(0, b, 2, 2, 0)
			s.fillMV(0, b, 2, 2, mvec{})
			s.fillMV(1, b, 2, 2, mvec{})
			continue
		}
		ref0, l := colRef(c.ref8(0, x8, y8, d.mbW), c.ref8(1, x8, y8, d.mbW))
		scale := dist[ref0&31]
		s.fillRef(0, b, 2, 2, ref0)
		if sub&mb16x16 != 0 {
			mc := c.mv4(l, 3*x8, 3*y8)
			mx := (scale*int(mc[0]) + 128) >> 8
			my := (scale*int(mc[1]) + 128) >> 8
			s.fillMV(0, b, 2, 2, mvec{int16(mx), int16(my)})
			s.fillMV(1, b, 2, 2, mvec{int16(mx - int(mc[0])), int16(my - int(mc[1]))})
			continue
		}
		for i4 := range 4 {
			mc := c.mv4(l, 2*x8+i4&1, 2*y8+i4>>1)
			k := int(scan8[4*i8+i4])
			m0 := mvec{int16((scale*int(mc[0]) + 128) >> 8), int16((scale*int(mc[1]) + 128) >> 8)}
			s.mvCache[0][k] = m0
			s.mvCache[1][k] = mvec{m0[0] - mc[0], m0[1] - mc[1]}
		}
	}
	return typ
}
