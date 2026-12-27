package h264

import "github.com/samyfodil/avrid/kern"

// dbCache is what deblocking a macroblock reads: the coefficient counts,
// reference pictures and motion of its 4×4 blocks and of the column left
// of it and row above, laid out as the decoding caches are.
type dbCache struct {
	nz       [40]uint8
	ref      [2][40]int32
	mv       [2][40]mvec
	cbp      int
	top      int
	left     [2]int // the macroblocks left of the top and bottom halves
	topType  uint32
	leftType [2]uint32
}

// deblockMB filters macroblock (x, y) (8.7), as FFmpeg's loop_filter,
// fill_filter_caches and ff_h264_filter_mb do.
func (d *Decoder) deblockMB(x, y int) {
	if d.pixShift == 0 {
		deblockMB[uint8](d, x, y)
	} else {
		deblockMB[uint16](d, x, y)
	}
}

// planeOffsets is mbPlanes for macroblock (x, y).
func (d *Decoder) planeOffsets(x, y int, field bool) (off, stride [3]int) {
	for c := range 3 {
		st := d.cur.stride[c] >> d.pixShift
		mw, mh := 16, 16
		if c > 0 {
			mw, mh = d.cw, d.ch
		}
		if field {
			off[c] = ((y&^1)*mh+(y&1))*st + x*mw
			stride[c] = 2 * st
		} else {
			off[c] = y*mh*st + x*mw
			stride[c] = st
		}
	}
	return
}

func listUsed(t uint32, l int) bool {
	return t&(uint32(mbP0L0|mbP1L0)<<(2*l)) != 0
}

// fillDeblock is FFmpeg's fill_filter_caches, less its shortcut for
// macroblocks whose QP is too low for any filtering.
func (d *Decoder) fillDeblock(c *dbCache, a, x, y int, typ uint32, field bool) {
	s := &d.s
	cur := d.cur
	w := d.mbW
	top := a - w
	if field {
		top -= w
	}
	left := [2]int{a - 1, a - 1}
	if d.mbaffFrame {
		if y&1 == 0 && field && top >= 0 && cur.mbType[top]&mbInterlaced == 0 {
			top += w
		}
		if x > 0 && (cur.mbType[a-1]&mbInterlaced != 0) != field {
			if y&1 == 1 {
				left[0] -= w
			} else {
				left[1] += w
			}
		}
	}
	c.top, c.left = top, left
	c.topType, c.leftType = 0, [2]uint32{}
	if top >= 0 {
		if st := d.sliceTable[top]; st >= 0 && (s.sh.deblock != 2 || st == s.num) {
			c.topType = cur.mbType[top]
		}
	}
	if x > 0 {
		if st := d.sliceTable[left[1]]; st >= 0 && (s.sh.deblock != 2 || st == s.num) {
			c.leftType = [2]uint32{cur.mbType[left[0]], cur.mbType[left[1]]}
		}
	}
	if typ&mbIntra != 0 {
		return
	}
	base := 2
	if d.mbaffFrame && field {
		base = 20
	}
	for l := range s.sh.listCount {
		r2f := &d.ref2frm[s.num&31][l]
		rc, mc := &c.ref[l], &c.mv[l]
		if listUsed(c.topType, l) {
			t2f := &d.ref2frm[d.sliceTable[top]&31][l]
			copy(mc[c8(0, -1):c8(4, -1)], cur.mv[l][top*16+12:top*16+16])
			r0 := t2f[base+int(cur.ref[l][top*4+2])]
			r1 := t2f[base+int(cur.ref[l][top*4+3])]
			row := rc[c8(0, -1):c8(4, -1)]
			row[0], row[1], row[2], row[3] = r0, r0, r1, r1
		} else {
			for i := range 4 {
				mc[c8(i, -1)] = mvec{}
				rc[c8(i, -1)] = refUnused
			}
		}
		if (typ^c.leftType[0])&mbInterlaced == 0 {
			if listUsed(c.leftType[0], l) {
				la := left[0]
				l2f := &d.ref2frm[d.sliceTable[la]&31][l]
				for i := range 4 {
					mc[c8(-1, i)] = cur.mv[l][la*16+i*4+3]
					rc[c8(-1, i)] = l2f[base+int(cur.ref[l][la*4+1+i/2*2])]
				}
			} else {
				for i := range 4 {
					mc[c8(-1, i)] = mvec{}
					rc[c8(-1, i)] = refUnused
				}
			}
		}
		if !listUsed(typ, l) {
			for j := range 4 {
				for i := range 4 {
					mc[c8(i, j)] = mvec{}
					rc[c8(i, j)] = refUnused
				}
			}
			continue
		}
		mvs := cur.mv[l][a*16 : a*16+16]
		refs := cur.ref[l][a*4 : a*4+4]
		for j := range 4 {
			copy(mc[c8(0, j):c8(4, j)], mvs[j*4:j*4+4])
			r0 := r2f[base+int(refs[j/2*2])]
			r1 := r2f[base+int(refs[j/2*2+1])]
			row := rc[c8(0, j):c8(4, j)]
			row[0], row[1], row[2], row[3] = r0, r0, r1, r1
		}
	}
	nz := d.nzTab[a*48:]
	for j := range 4 {
		copy(c.nz[c8(0, j):c8(4, j)], nz[j*4:j*4+4])
	}
	c.cbp = int(d.cbpTab[a])
	if c.topType != 0 {
		copy(c.nz[c8(0, -1):c8(4, -1)], d.nzTab[top*48+12:top*48+16])
	}
	if c.leftType[0] != 0 {
		for i := range 4 {
			c.nz[c8(-1, i)] = d.nzTab[left[0]*48+i*4+3]
		}
	}
	if !d.pps.cabac && d.pps.transform8x8 {
		bit := func(cbp, b int) uint8 { return uint8(cbp >> (12 + b) & 1) }
		if c.topType&mb8x8DCT != 0 {
			cbp := int(d.cbpTab[top])
			c.nz[c8(0, -1)], c.nz[c8(1, -1)] = bit(cbp, 2), bit(cbp, 2)
			c.nz[c8(2, -1)], c.nz[c8(3, -1)] = bit(cbp, 3), bit(cbp, 3)
		}
		if c.leftType[0]&mb8x8DCT != 0 {
			v := bit(int(d.cbpTab[left[0]]), 1)
			c.nz[c8(-1, 0)], c.nz[c8(-1, 1)] = v, v
		}
		if c.leftType[1]&mb8x8DCT != 0 {
			v := bit(int(d.cbpTab[left[1]]), 3)
			c.nz[c8(-1, 2)], c.nz[c8(-1, 3)] = v, v
		}
		if typ&mb8x8DCT != 0 {
			for b := range 4 {
				v := bit(c.cbp, b)
				bx, by := (b&1)*2, (b>>1)*2
				c.nz[c8(bx, by)], c.nz[c8(bx+1, by)] = v, v
				c.nz[c8(bx, by+1)], c.nz[c8(bx+1, by+1)] = v, v
			}
		}
	}
}

func deblockMB[T pixel](d *Decoder, x, y int) {
	s := &d.s
	a := x + y*d.mbW
	cur := d.cur
	typ := cur.mbType[a]
	field := d.structure != picFrame || d.mbaffFrame && typ&mbInterlaced != 0
	c := &d.db
	d.fillDeblock(c, a, x, y, typ, field)
	off, stride := d.planeOffsets(x, y, field)
	var planes [3][]T
	for p := range 3 {
		planes[p] = planeAs[T](cur, p)
	}
	qp := int(d.qpTab[a])
	cqp := [2]int{d.chromaQP(0, qp), d.chromaQP(1, qp)}
	mvyLimit := 4
	if typ&mbInterlaced != 0 {
		mvyLimit = 2
	}
	bdOff := 6 * (d.bitDepth - 8)
	f := filter{a: s.sh.alphaOff - bdOff, b: s.sh.betaOff - bdOff, bd: d.bitDepth, max: int32(1)<<d.bitDepth - 1}
	chroma := d.chroma != 0
	firstDone := false
	if d.mbaffFrame && (typ^c.leftType[0])&mbInterlaced != 0 && c.leftType[0] != 0 {
		firstDone = true
		mbaffLeftEdge(d, c, planes, off, stride, y, typ, field, qp, &f)
	}
	for dir := range 2 {
		deblockDir(d, c, planes, off, stride, a, y, typ, mvyLimit, firstDone && dir == 0, chroma, dir, qp, cqp, &f)
	}
}

// filter holds what the edge filters of a macroblock share.
type filter struct {
	a, b int // the slice's filter offsets less the bit depth's QP offset
	bd   int
	max  int32
}

// params gives alpha, beta and the tc0 row for an average qp (8.7.2.2).
func (f *filter) params(qp int) (alpha, beta int32, tc0 *[3]uint8, ok bool) {
	ia := qp + f.a
	ib := qp + f.b
	ia = min(max(ia, 0), 51)
	ib = min(max(ib, 0), 51)
	alpha, beta = int32(alphaTable[ia]), int32(betaTable[ib])
	if alpha == 0 || beta == 0 {
		return 0, 0, nil, false
	}
	return alpha << (f.bd - 8), beta << (f.bd - 8), &tc0Table[ia], true
}

// lumaEdge filters a luma edge (8.7.2.3, 8.7.2.4): xs steps across it,
// ys along it, n samples per boundary strength, bS[i*bsi] being that of
// the i-th group. intra selects the strong filter where bS[0] is 4.
func lumaEdge[T pixel](p []T, o, xs, ys, n int, bS []int16, bsi int, qp int, intra bool, f *filter) {
	alpha, beta, tc0, ok := f.params(qp)
	if !ok {
		return
	}
	if p8, ok := bytesOf(p); ok {
		if bS[0] == 4 && intra {
			kern.H264LumaEdgeIntra(p8, o, xs, ys, 4*n, int(alpha), int(beta))
			return
		}
		if n == 4 {
			tc := tcOf(bS, bsi, tc0)
			kern.H264LumaEdge(p8, o, xs, ys, int(alpha), int(beta), &tc)
			return
		}
	}
	if bS[0] == 4 && intra {
		for k := range 4 * n {
			q := o + k*ys
			p0, p1, p2 := int32(p[q-xs]), int32(p[q-2*xs]), int32(p[q-3*xs])
			q0, q1, q2 := int32(p[q]), int32(p[q+xs]), int32(p[q+2*xs])
			if abs32(p0-q0) >= alpha || abs32(p1-p0) >= beta || abs32(q1-q0) >= beta {
				continue
			}
			if abs32(p0-q0) < alpha>>2+2 {
				if abs32(p2-p0) < beta {
					p3 := int32(p[q-4*xs])
					p[q-xs] = T((p2 + 2*p1 + 2*p0 + 2*q0 + q1 + 4) >> 3)
					p[q-2*xs] = T((p2 + p1 + p0 + q0 + 2) >> 2)
					p[q-3*xs] = T((2*p3 + 3*p2 + p1 + p0 + q0 + 4) >> 3)
				} else {
					p[q-xs] = T((2*p1 + p0 + q1 + 2) >> 2)
				}
				if abs32(q2-q0) < beta {
					q3 := int32(p[q+3*xs])
					p[q] = T((p1 + 2*p0 + 2*q0 + 2*q1 + q2 + 4) >> 3)
					p[q+xs] = T((p0 + q0 + q1 + q2 + 2) >> 2)
					p[q+2*xs] = T((2*q3 + 3*q2 + q1 + q0 + p0 + 4) >> 3)
				} else {
					p[q] = T((2*q1 + q0 + p1 + 2) >> 2)
				}
			} else {
				p[q-xs] = T((2*p1 + p0 + q1 + 2) >> 2)
				p[q] = T((2*q1 + q0 + p1 + 2) >> 2)
			}
		}
		return
	}
	for i := range 4 {
		b := bS[i*bsi]
		if b == 0 || b > 3 {
			continue
		}
		tco := int32(tc0[b-1]) << (f.bd - 8)
		for k := range n {
			q := o + (i*n+k)*ys
			p0, p1, p2 := int32(p[q-xs]), int32(p[q-2*xs]), int32(p[q-3*xs])
			q0, q1, q2 := int32(p[q]), int32(p[q+xs]), int32(p[q+2*xs])
			if abs32(p0-q0) >= alpha || abs32(p1-p0) >= beta || abs32(q1-q0) >= beta {
				continue
			}
			tc := tco
			if abs32(p2-p0) < beta {
				if tco != 0 {
					p[q-2*xs] = T(p1 + clamp32((p2+(p0+q0+1)>>1)>>1-p1, -tco, tco))
				}
				tc++
			}
			if abs32(q2-q0) < beta {
				if tco != 0 {
					p[q+xs] = T(q1 + clamp32((q2+(p0+q0+1)>>1)>>1-q1, -tco, tco))
				}
				tc++
			}
			delta := clamp32(((q0-p0)*4+(p1-q1)+4)>>3, -tc, tc)
			p[q-xs] = T(clip(p0+delta, f.max))
			p[q] = T(clip(q0-delta, f.max))
		}
	}
}

// chromaEdge filters a chroma edge of 4:2:0 or 4:2:2 (8.7.2.3, 8.7.2.4).
func chromaEdge[T pixel](p []T, o, xs, ys, n int, bS []int16, bsi int, qp int, intra bool, f *filter) {
	alpha, beta, tc0, ok := f.params(qp)
	if !ok {
		return
	}
	if p8, ok := bytesOf(p); ok {
		if bS[0] == 4 && intra {
			kern.H264ChromaEdgeIntra(p8, o, xs, ys, 4*n, int(alpha), int(beta))
			return
		}
		tc := tcOf(bS, bsi, tc0)
		kern.H264ChromaEdge(p8, o, xs, ys, n, int(alpha), int(beta), &tc)
		return
	}
	if bS[0] == 4 && intra {
		for k := range 4 * n {
			q := o + k*ys
			p0, p1 := int32(p[q-xs]), int32(p[q-2*xs])
			q0, q1 := int32(p[q]), int32(p[q+xs])
			if abs32(p0-q0) < alpha && abs32(p1-p0) < beta && abs32(q1-q0) < beta {
				p[q-xs] = T((2*p1 + p0 + q1 + 2) >> 2)
				p[q] = T((2*q1 + q0 + p1 + 2) >> 2)
			}
		}
		return
	}
	for i := range 4 {
		b := bS[i*bsi]
		if b == 0 || b > 3 {
			continue
		}
		tc := int32(tc0[b-1])<<(f.bd-8) + 1
		for k := range n {
			q := o + (i*n+k)*ys
			p0, p1 := int32(p[q-xs]), int32(p[q-2*xs])
			q0, q1 := int32(p[q]), int32(p[q+xs])
			if abs32(p0-q0) < alpha && abs32(p1-p0) < beta && abs32(q1-q0) < beta {
				delta := clamp32(((q0-p0)*4+(p1-q1)+4)>>3, -tc, tc)
				p[q-xs] = T(clip(p0+delta, f.max))
				p[q] = T(clip(q0-delta, f.max))
			}
		}
	}
}

// tcOf gives the tc0 of each group of an 8-bit edge, -1 where it is not
// filtered, as FFmpeg's filter_mb_edgev passes them.
func tcOf(bS []int16, bsi int, tc0 *[3]uint8) [4]int8 {
	var tc [4]int8
	for i := range tc {
		b := bS[i*bsi]
		if b == 0 || b > 3 {
			tc[i] = -1
		} else {
			tc[i] = int8(tc0[b-1])
		}
	}
	return tc
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func clamp32(v, lo, hi int32) int32 { return min(max(v, lo), hi) }

// checkMV is FFmpeg's check_mv: whether blocks b and bn differ in their
// references or motion enough for bS 1 (8.7.2.1).
func (d *Decoder) checkMV(c *dbCache, b, bn, limit int) bool {
	r, m := &c.ref, &c.mv
	mvDiff := func(l0, l1 int) bool {
		dx := int(m[l0][b][0]) - int(m[l1][bn][0])
		dy := int(m[l0][b][1]) - int(m[l1][bn][1])
		return dx+3 >= 7 || dx+3 < 0 || abs(dy) >= limit
	}
	v := r[0][b] != r[0][bn]
	if !v && r[0][b] != refUnused {
		v = mvDiff(0, 0)
	}
	if d.s.sh.listCount == 2 {
		if !v {
			v = r[1][b] != r[1][bn] || mvDiff(1, 1)
		}
		if v {
			if r[0][b] != r[1][bn] || r[1][b] != r[0][bn] {
				return true
			}
			return mvDiff(0, 1) || mvDiff(1, 0)
		}
	}
	return v
}

var maskEdgeTab = [2][8]uint8{{0, 3, 3, 3, 1, 1, 1, 1}, {0, 3, 1, 1, 3, 3, 3, 3}}

// deblockDir filters the edges of one direction (0 vertical, 1
// horizontal), as FFmpeg's filter_mb_dir does.
func deblockDir[T pixel](d *Decoder, c *dbCache, planes [3][]T, off, stride [3]int, a, y int, typ uint32, mvyLimit int, firstDone, chroma bool, dir, qp int, cqp [2]int, f *filter) {
	cur := d.cur
	chroma444 := d.chroma == 3
	chroma422 := d.chroma == 2
	mbm := c.left[0]
	mbmType := c.leftType[0]
	step := 1
	if dir == 1 {
		mbm, mbmType = c.top, c.topType
		step = 8
	}
	maskEdge := int(maskEdgeTab[dir][(typ>>3)&7])
	edges := 4
	if maskEdge == 3 && c.cbp&15 == 0 {
		edges = 1
	}
	maskPar0 := typ & (mb16x16 | mb8x16>>dir)
	var bS [4]int16
	edgeAt := func(p, k int) int { // offset of the edge k samples in
		if dir == 0 {
			return off[p] + k
		}
		return off[p] + k*stride[p]
	}
	filterLuma := func(p int, o int, q int, intra bool) {
		if dir == 0 {
			lumaEdge(planes[p], o, 1, stride[p], 4, bS[:], 1, q, intra, f)
		} else {
			lumaEdge(planes[p], o, stride[p], 1, 4, bS[:], 1, q, intra, f)
		}
	}
	filterChroma := func(p int, o int, q int, intra bool) {
		if dir == 0 {
			n := 2
			if chroma422 {
				n = 4
			}
			chromaEdge(planes[p], o, 1, stride[p], n, bS[:], 1, q, intra, f)
		} else {
			chromaEdge(planes[p], o, stride[p], 1, 2, bS[:], 1, q, intra, f)
		}
	}
	if mbmType != 0 && !firstDone {
		if d.mbaffFrame && dir == 1 && y&1 == 0 && (mbmType&^typ)&mbInterlaced != 0 {
			// The top edge of a frame macroblock under a field pair is
			// filtered once for each field.
			mbn := a - 2*d.mbW
			for j := range 2 {
				nt := cur.mbType[mbn]
				if (typ|nt)&mbIntra != 0 {
					bS = [4]int16{3, 3, 3, 3}
				} else if !d.pps.cabac && nt&mb8x8DCT != 0 {
					cbp := int(d.cbpTab[mbn])
					for i := range 4 {
						bit := 0x4000
						if i >= 2 {
							bit = 0x8000
						}
						bS[i] = 1
						if cbp&bit != 0 || c.nz[c8(i, 0)] != 0 {
							bS[i] = 2
						}
					}
				} else {
					for i := range 4 {
						bS[i] = 1
						if c.nz[c8(i, 0)]|d.nzTab[mbn*48+12+i] != 0 {
							bS[i] = 2
						}
					}
				}
				nq := int(d.qpTab[mbn])
				q := (qp + nq + 1) >> 1
				lumaEdge(planes[0], off[0]+j*stride[0], 2*stride[0], 1, 4, bS[:], 1, q, false, f)
				if chroma {
					for k := range 2 {
						cq := (cqp[k] + d.chromaQP(k, nq) + 1) >> 1
						o := off[1+k] + j*stride[1+k]
						if chroma444 {
							lumaEdge(planes[1+k], o, 2*stride[1+k], 1, 4, bS[:], 1, cq, false, f)
						} else {
							chromaEdge(planes[1+k], o, 2*stride[1+k], 1, 2, bS[:], 1, cq, false, f)
						}
					}
				}
				mbn += d.mbW
			}
		} else {
			if (typ|mbmType)&mbIntra != 0 {
				bS = [4]int16{3, 3, 3, 3}
				if (typ|mbmType)&mbInterlaced == 0 || (d.mbaffFrame || d.structure != picFrame) && dir == 0 {
					bS = [4]int16{4, 4, 4, 4}
				}
			} else {
				mvDone := false
				if dir == 1 && d.mbaffFrame && (typ^mbmType)&mbInterlaced != 0 {
					bS = [4]int16{1, 1, 1, 1}
					mvDone = true
				} else if maskPar0 != 0 && mbmType&(mb16x16|mb8x16>>dir) != 0 {
					v := int16(0)
					if d.checkMV(c, c8(0, 0), c8(0, 0)-step, mvyLimit) {
						v = 1
					}
					bS = [4]int16{v, v, v, v}
					mvDone = true
				}
				for i := range 4 {
					b := c8(0, i)
					if dir == 1 {
						b = c8(i, 0)
					}
					bn := b - step
					if c.nz[b]|c.nz[bn] != 0 {
						bS[i] = 2
					} else if !mvDone {
						bS[i] = 0
						if d.checkMV(c, b, bn, mvyLimit) {
							bS[i] = 1
						}
					}
				}
			}
			if bS[0]+bS[1]+bS[2]+bS[3] != 0 {
				nq := int(d.qpTab[mbm])
				q := (qp + nq + 1) >> 1
				filterLuma(0, edgeAt(0, 0), q, true)
				if chroma {
					for k := range 2 {
						cq := (cqp[k] + d.chromaQP(k, nq) + 1) >> 1
						if chroma444 {
							filterLuma(1+k, edgeAt(1+k, 0), cq, true)
						} else {
							filterChroma(1+k, edgeAt(1+k, 0), cq, true)
						}
					}
				}
			}
		}
	}
	for edge := 1; edge < edges; edge++ {
		deblockEdge := typ&mb8x8DCT == 0 || edge&1 == 0
		if !deblockEdge && (!chroma422 || dir == 0) {
			continue
		}
		if typ&mbIntra != 0 {
			bS = [4]int16{3, 3, 3, 3}
		} else {
			mvDone := false
			if edge&maskEdge != 0 {
				bS = [4]int16{}
				mvDone = true
			} else if maskPar0 != 0 {
				b := c8(edge, 0)
				if dir == 1 {
					b = c8(0, edge)
				}
				v := int16(0)
				if d.checkMV(c, b, b-step, mvyLimit) {
					v = 1
				}
				bS = [4]int16{v, v, v, v}
				mvDone = true
			}
			for i := range 4 {
				b := c8(edge, i)
				if dir == 1 {
					b = c8(i, edge)
				}
				bn := b - step
				if c.nz[b]|c.nz[bn] != 0 {
					bS[i] = 2
				} else if !mvDone {
					bS[i] = 0
					if d.checkMV(c, b, bn, mvyLimit) {
						bS[i] = 1
					}
				}
			}
			if bS[0]+bS[1]+bS[2]+bS[3] == 0 {
				continue
			}
		}
		if dir == 0 {
			filterLuma(0, edgeAt(0, 4*edge), qp, false)
			if chroma {
				for k := range 2 {
					if chroma444 {
						filterLuma(1+k, edgeAt(1+k, 4*edge), cqp[k], false)
					} else if edge&1 == 0 {
						filterChroma(1+k, edgeAt(1+k, 2*edge), cqp[k], false)
					}
				}
			}
			continue
		}
		if chroma422 {
			if deblockEdge {
				filterLuma(0, edgeAt(0, 4*edge), qp, false)
			}
			if chroma {
				for k := range 2 {
					filterChroma(1+k, edgeAt(1+k, 4*edge), cqp[k], false)
				}
			}
			continue
		}
		filterLuma(0, edgeAt(0, 4*edge), qp, false)
		if chroma {
			for k := range 2 {
				if chroma444 {
					filterLuma(1+k, edgeAt(1+k, 4*edge), cqp[k], false)
				} else if edge&1 == 0 {
					filterChroma(1+k, edgeAt(1+k, 2*edge), cqp[k], false)
				}
			}
		}
	}
}

// mbaffLeftEdge filters the left edge of an MBAFF macroblock whose left
// pair has the other field decoding mode: 8 strengths and 2 QPs, as the
// first part of FFmpeg's ff_h264_filter_mb does.
func mbaffLeftEdge[T pixel](d *Decoder, c *dbCache, planes [3][]T, off, stride [3]int, y int, typ uint32, field bool, qp int, f *filter) {
	var bS [8]int16
	if typ&mbIntra != 0 {
		bS = [8]int16{4, 4, 4, 4, 4, 4, 4, 4}
	} else {
		offTab := [2][2][8]uint8{
			{{3, 3, 3, 3, 7, 7, 7, 7}, {11, 11, 11, 11, 15, 15, 15, 15}},
			{{3, 7, 11, 15, 3, 7, 11, 15}, {3, 7, 11, 15, 3, 7, 11, 15}},
		}
		fi := 0
		if field {
			fi = 1
		}
		ot := &offTab[fi][y&1]
		for i := range 8 {
			j := i & 1
			if field {
				j = i >> 2
			}
			mbn := c.left[j]
			nt := c.leftType[j]
			if nt&mbIntra != 0 {
				bS[i] = 4
				continue
			}
			var nnz bool
			if !d.pps.cabac && nt&mb8x8DCT != 0 {
				sel := y & 1
				if field {
					sel = i & 2
				}
				bit := 2
				if sel != 0 {
					bit = 8
				}
				nnz = int(d.cbpTab[mbn])&(bit<<12) != 0
			} else {
				nnz = d.nzTab[mbn*48+int(ot[i])] != 0
			}
			bS[i] = 1
			if c.nz[c8(0, i>>1)] != 0 || nnz {
				bS[i] = 2
			}
		}
	}
	q0, q1 := int(d.qpTab[c.left[0]]), int(d.qpTab[c.left[1]])
	qps := [2]int{(qp + q0 + 1) >> 1, (qp + q1 + 1) >> 1}
	var cq [2][2]int
	for k := range 2 {
		m := d.chromaQP(k, qp)
		cq[k] = [2]int{(m + d.chromaQP(k, q0) + 1) >> 1, (m + d.chromaQP(k, q1) + 1) >> 1}
	}
	chroma := d.chroma != 0
	if field {
		for h := range 2 {
			lumaEdge(planes[0], off[0]+8*h*stride[0], 1, stride[0], 2, bS[4*h:], 1, qps[h], true, f)
			if !chroma {
				continue
			}
			for k := range 2 {
				p := planes[1+k]
				switch d.chroma {
				case 3:
					lumaEdge(p, off[1+k]+8*h*stride[1+k], 1, stride[1+k], 2, bS[4*h:], 1, cq[k][h], true, f)
				case 2:
					chromaEdge(p, off[1+k]+8*h*stride[1+k], 1, stride[1+k], 2, bS[4*h:], 1, cq[k][h], true, f)
				default:
					chromaEdge(p, off[1+k]+4*h*stride[1+k], 1, stride[1+k], 1, bS[4*h:], 1, cq[k][h], true, f)
				}
			}
		}
		return
	}
	for h := range 2 {
		lumaEdge(planes[0], off[0]+h*stride[0], 1, 2*stride[0], 2, bS[h:], 2, qps[h], true, f)
		if !chroma {
			continue
		}
		for k := range 2 {
			p := planes[1+k]
			o := off[1+k] + h*stride[1+k]
			switch d.chroma {
			case 3:
				lumaEdge(p, o, 1, 2*stride[1+k], 2, bS[h:], 2, cq[k][h], true, f)
			case 2:
				chromaEdge(p, o, 1, 2*stride[1+k], 2, bS[h:], 2, cq[k][h], true, f)
			default:
				chromaEdge(p, o, 1, 2*stride[1+k], 1, bS[h:], 2, cq[k][h], true, f)
			}
		}
	}
}
