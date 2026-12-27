package vp9

import "github.com/samyfodil/avrid/kern"

type lfThresh struct {
	lim, mblim, hev int
}

// lfState is the frame's loop filter levels and thresholds,
// vp9_loop_filter_frame_init and update_sharpness.
type lfState struct {
	thr     [maxLFLvl + 1]lfThresh
	lvl     [8][4][2]uint8
	scratch [256]byte // the loop filter kernel's
}

func (d *Decoder) lfInit(s *lfState) {
	h := &d.h
	sh := h.sharpness
	for l := range s.thr {
		lim := l >> (b2i(sh > 0) + b2i(sh > 4))
		if sh > 0 {
			lim = min(lim, 9-sh)
		}
		lim = max(lim, 1)
		s.thr[l] = lfThresh{lim: lim, mblim: 2*(l+2) + lim, hev: l >> 4}
	}
	scale := 1 << (h.lfLevel >> 5)
	for seg := range 8 {
		lvl := h.lfLevel
		if d.seg.active(seg, segAltLF) {
			v := d.seg.data[seg][segAltLF]
			if !d.seg.absDelta {
				v += h.lfLevel
			}
			lvl = min(max(v, 0), maxLFLvl)
		}
		if !d.lfDeltaEnabled {
			for r := range s.lvl[seg] {
				s.lvl[seg][r] = [2]uint8{uint8(lvl), uint8(lvl)}
			}
			continue
		}
		s.lvl[seg][0][0] = uint8(min(max(lvl+d.refDeltas[0]*scale, 0), maxLFLvl))
		for r := 1; r < 4; r++ {
			for m := range 2 {
				s.lvl[seg][r][m] = uint8(min(max(lvl+d.refDeltas[r]*scale+d.modeDeltas[m]*scale, 0), maxLFLvl))
			}
		}
	}
}

// level is get_filter_level.
func (s *lfState) level(mi *modeInfo) uint8 {
	m := 0
	if mi.mode == nearestMV || mi.mode == nearMV || mi.mode == newMV {
		m = 1
	}
	return s.lvl[mi.segID][mi.ref[0]][m]
}

// loopFilter filters the frame superblock by superblock in raster order,
// as vp9_loop_filter_rows does.
func (d *Decoder) loopFilter() {
	var s lfState
	d.lfInit(&s)
	if d.h.depth > 8 {
		lfFrame[uint16](d, &s)
	} else {
		lfFrame[uint8](d, &s)
	}
}

type lfMasks struct {
	v16, v8, v4, h16, h8, h4, in4 [8]uint32
	lfl                           [64]uint8
}

func lfFrame[T pixel](d *Decoder, s *lfState) {
	f := planesOf[T](&d.bufs[d.cur])
	var m lfMasks
	for miRow := 0; miRow < d.miRows; miRow += 8 {
		for miCol := 0; miCol < d.miCols; miCol += 8 {
			for p := range 3 {
				lfPlane(d, s, &f, &m, p, miRow, miCol)
			}
		}
	}
}

// lfPlane filters one plane of a superblock. The masks are those of
// vp9_filter_block_plane_non420; luma, and chroma in 4:2:0 and 4:4:4, take
// the paths of vp9_filter_block_plane_ss00 and _ss11, which filter vertical
// edges two rows at a time and give a 16-wide edge spanning both rows the
// first row's level.
func lfPlane[T pixel](d *Decoder, s *lfState, f *planes[T], m *lfMasks, p, miRow, miCol int) {
	ssx, ssy := 0, 0
	if p > 0 {
		ssx, ssy = d.h.ssx, d.h.ssy
	}
	*m = lfMasks{}
	for r := 0; r < 8 && miRow+r < d.miRows; r += 1 << ssy {
		g := r >> ssy
		for c := 0; c < 8 && miCol+c < d.miCols; c += 1 << ssx {
			mi := &d.mis[d.grid[(miRow+r)*d.miCols+miCol+c]]
			bs := mi.sbType
			skip := mi.skip && mi.inter()
			edgeLeft := bs == block4x4 || bs == block4x8 || c&int(num8x8Wide[bs]-1) == 0
			edgeAbove := bs == block4x4 || bs == block8x4 || r&int(num8x8High[bs]-1) == 0
			skipC := skip && !edgeLeft
			skipR := skip && !edgeAbove
			tx := uint8(0)
			if p == 0 {
				tx = mi.txSize
			} else if bs >= block8x8 {
				tx = uvTxSizeLookup[bs][mi.txSize][ssx][ssy]
			}
			borderC := ssx != 0 && miCol+c == d.miCols-1
			borderR := ssy != 0 && miRow+r == d.miRows-1
			col := c >> ssx
			bit := uint32(1) << col
			l := s.level(mi)
			m.lfl[g<<3+col] = l
			if l == 0 {
				continue
			}
			switch {
			case tx == 3 || tx == 2:
				sub := 1
				if tx == 3 {
					sub = 3
				}
				if !skipC && col&sub == 0 {
					if !borderC {
						m.v16[g] |= bit
					} else {
						m.v8[g] |= bit
					}
				}
				if !skipR && g&sub == 0 {
					if !borderR {
						m.h16[g] |= bit
					} else {
						m.h8[g] |= bit
					}
				}
			default:
				if !skipC {
					if tx == 1 || col&3 == 0 {
						m.v8[g] |= bit
					} else {
						m.v4[g] |= bit
					}
				}
				if !skipR {
					if tx == 1 || g&3 == 0 {
						m.h8[g] |= bit
					} else {
						m.h4[g] |= bit
					}
				}
				if !skip && tx == 0 && !borderC {
					m.in4[g] |= bit
				}
			}
		}
	}
	if miCol == 0 {
		for g := range 8 {
			m.v16[g] &^= 1
			m.v8[g] &^= 1
			m.v4[g] &^= 1
		}
	}
	px, py := (miCol*8)>>ssx, (miRow*8)>>ssy
	buf, stride := f.p[p], f.stride[p]
	bd := d.h.depth
	groups := (8 + (1<<ssy - 1)) >> ssy
	paired := p == 0 || ssx == ssy
	for g := 0; g < groups; g++ {
		base := (py+8*g)*stride + px
		if paired && g&1 == 0 {
			lfVertPair(buf, base, stride, m, g, s, bd)
			g++
			continue
		}
		mask := m.v16[g] | m.v8[g] | m.v4[g] | m.in4[g]
		for col := 0; mask != 0; col, mask = col+1, mask>>1 {
			t := &s.thr[m.lfl[g<<3+col]]
			o := base + 8*col
			switch bit := uint32(1) << col; {
			case m.v16[g]&bit != 0:
				lpf16(buf, o, 1, stride, 8, t, bd, &s.scratch)
			case m.v8[g]&bit != 0:
				lpf8(buf, o, 1, stride, 8, t, bd, &s.scratch)
			case m.v4[g]&bit != 0:
				lpf4(buf, o, 1, stride, 8, t, bd, &s.scratch)
			}
			if m.in4[g]>>col&1 != 0 {
				lpf4(buf, o+4, 1, stride, 8, t, bd, &s.scratch)
			}
		}
	}
	for g := 0; g < groups; g++ {
		r := g << ssy
		if miRow+r >= d.miRows {
			break
		}
		in4 := m.in4[g]
		if ssy != 0 && miRow+r == d.miRows-1 {
			in4 = 0
		}
		m16, m8, m4 := m.h16[g], m.h8[g], m.h4[g]
		if miRow+r == 0 {
			m16, m8, m4 = 0, 0, 0
		}
		lfHoriz(buf, (py+8*g)*stride+px, stride, m16, m8, m4, in4, s, m.lfl[g<<3:g<<3+8], bd)
	}
}

// lfVertPair is filter_selectively_vert_row2 for rows g and g+1.
func lfVertPair[T pixel](buf []T, base, stride int, m *lfMasks, g int, s *lfState, bd int) {
	all := m.v16[g] | m.v8[g] | m.v4[g] | m.in4[g] | m.v16[g+1] | m.v8[g+1] | m.v4[g+1] | m.in4[g+1]
	for col := 0; all>>col != 0; col++ {
		bit := uint32(1) << col
		o := [2]int{base + 8*col, base + 8*stride + 8*col}
		t := [2]*lfThresh{&s.thr[m.lfl[g<<3+col]], &s.thr[m.lfl[(g+1)<<3+col]]}
		if m.v16[g]&bit != 0 && m.v16[g+1]&bit != 0 {
			lpf16(buf, o[0], 1, stride, 16, t[0], bd, &s.scratch)
		}
		for k := range 2 {
			r := g + k
			switch {
			case m.v16[r]&bit != 0:
				if m.v16[g+1-k]&bit == 0 {
					lpf16(buf, o[k], 1, stride, 8, t[k], bd, &s.scratch)
				}
			case m.v8[r]&bit != 0:
				lpf8(buf, o[k], 1, stride, 8, t[k], bd, &s.scratch)
			case m.v4[r]&bit != 0:
				lpf4(buf, o[k], 1, stride, 8, t[k], bd, &s.scratch)
			}
		}
		for k := range 2 {
			if m.in4[g+k]&bit != 0 {
				lpf4(buf, o[k]+4, 1, stride, 8, t[k], bd, &s.scratch)
			}
		}
	}
}

// lfHoriz is filter_selectively_horiz.
func lfHoriz[T pixel](buf []T, o, stride int, m16, m8, m4, in4 uint32, s *lfState, lfl []uint8, bd int) {
	col := 0
	for mask := m16 | m8 | m4 | in4; mask != 0; {
		n := 1
		if mask&1 != 0 {
			t := &s.thr[lfl[col]]
			switch {
			case m16&1 != 0:
				if m16&3 == 3 {
					lpf16(buf, o, stride, 1, 16, t, bd, &s.scratch)
					n = 2
				} else {
					lpf16(buf, o, stride, 1, 8, t, bd, &s.scratch)
				}
			case m8&1 != 0 || m4&1 != 0:
				lpf := lpf4[T]
				pair := m4&3 == 3
				if m8&1 != 0 {
					lpf = lpf8[T]
					pair = m8&3 == 3
				}
				lpf(buf, o, stride, 1, 8, t, bd, &s.scratch)
				if in4&1 != 0 {
					lpf4(buf, o+4*stride, stride, 1, 8, t, bd, &s.scratch)
				}
				if pair {
					t2 := &s.thr[lfl[col+1]]
					lpf(buf, o+8, stride, 1, 8, t2, bd, &s.scratch)
					if in4&2 != 0 {
						lpf4(buf, o+8+4*stride, stride, 1, 8, t2, bd, &s.scratch)
					}
					n = 2
				}
			default:
				lpf4(buf, o+4*stride, stride, 1, 8, t, bd, &s.scratch)
			}
		}
		o += 8 * n
		col += n
		mask >>= n
		m16 >>= n
		m8 >>= n
		m4 >>= n
		in4 >>= n
	}
}

func clampS(v, lo, hi int) int { return min(max(v, lo), hi) }

// filterMask, flat and hev are filter_mask, flat_mask4/5 and hev_mask
// and their highbd forms.
func filterMask[T pixel](s []T, o, a int, t *lfThresh, shift int) bool {
	lim, blim := t.lim<<shift, t.mblim<<shift
	p3, p2, p1, p0 := int(s[o-4*a]), int(s[o-3*a]), int(s[o-2*a]), int(s[o-a])
	q0, q1, q2, q3 := int(s[o]), int(s[o+a]), int(s[o+2*a]), int(s[o+3*a])
	return abs(p3-p2) <= lim && abs(p2-p1) <= lim && abs(p1-p0) <= lim &&
		abs(q1-q0) <= lim && abs(q2-q1) <= lim && abs(q3-q2) <= lim &&
		abs(p0-q0)*2+abs(p1-q1)/2 <= blim
}

func flat[T pixel](s []T, o, a, from, to, shift int) bool {
	th := 1 << shift
	p0, q0 := int(s[o-a]), int(s[o])
	for k := from; k <= to; k++ {
		if abs(int(s[o-(k+1)*a])-p0) > th || abs(int(s[o+k*a])-q0) > th {
			return false
		}
	}
	return true
}

func filter4[T pixel](s []T, o, a int, t *lfThresh, shift int) {
	off := 0x80 << shift
	lo, hi := -off, off-1
	ps1, ps0 := int(s[o-2*a])-off, int(s[o-a])-off
	qs0, qs1 := int(s[o])-off, int(s[o+a])-off
	th := t.hev << shift
	hev := abs(ps1-ps0) > th || abs(qs1-qs0) > th
	f := 0
	if hev {
		f = clampS(ps1-qs1, lo, hi)
	}
	f = clampS(f+3*(qs0-ps0), lo, hi)
	f1 := clampS(f+4, lo, hi) >> 3
	f2 := clampS(f+3, lo, hi) >> 3
	s[o] = T(clampS(qs0-f1, lo, hi) + off)
	s[o-a] = T(clampS(ps0+f2, lo, hi) + off)
	if !hev {
		f = (f1 + 1) >> 1
		s[o+a] = T(clampS(qs1-f, lo, hi) + off)
		s[o-2*a] = T(clampS(ps1+f, lo, hi) + off)
	}
}

func filter8[T pixel](s []T, o, a int) {
	p3, p2, p1, p0 := int(s[o-4*a]), int(s[o-3*a]), int(s[o-2*a]), int(s[o-a])
	q0, q1, q2, q3 := int(s[o]), int(s[o+a]), int(s[o+2*a]), int(s[o+3*a])
	s[o-3*a] = T((p3 + p3 + p3 + 2*p2 + p1 + p0 + q0 + 4) >> 3)
	s[o-2*a] = T((p3 + p3 + p2 + 2*p1 + p0 + q0 + q1 + 4) >> 3)
	s[o-a] = T((p3 + p2 + p1 + 2*p0 + q0 + q1 + q2 + 4) >> 3)
	s[o] = T((p2 + p1 + p0 + 2*q0 + q1 + q2 + q3 + 4) >> 3)
	s[o+a] = T((p1 + p0 + q0 + 2*q1 + q2 + q3 + q3 + 4) >> 3)
	s[o+2*a] = T((p0 + q0 + q1 + 2*q2 + q3 + q3 + q3 + 4) >> 3)
}

func filter16[T pixel](s []T, o, a int) {
	var v [16]int
	for k := range 8 {
		v[7-k] = int(s[o-(k+1)*a])
		v[8+k] = int(s[o+k*a])
	}
	// Each output is the rounded mean of a 15-tap window, the edge
	// samples repeated past the end, with the centre sample counted twice.
	w := 7 * v[0]
	for j := 1; j <= 8; j++ {
		w += v[j]
	}
	for i := 1; i < 15; i++ {
		out := T((w + v[i] + 8) >> 4)
		if i < 8 {
			s[o-(8-i)*a] = out
		} else {
			s[o+(i-8)*a] = out
		}
		w += v[min(i+8, 15)] - v[max(i-7, 0)]
	}
}

// lpf4, lpf8 and lpf16 are vpx_lpf_*_4, _8 and _16 (mb_lpf_*_edge_w):
// across steps over the edge, along steps along its n samples.
func lpf4[T pixel](s []T, o, across, along, n int, t *lfThresh, bd int, sc *[256]byte) {
	if b, ok := bytesOf(s); ok {
		kern.VP9LoopFilter(b, o, across, along, n, 4, t.lim, t.mblim, t.hev, sc)
		return
	}
	shift := bd - 8
	for range n {
		if filterMask(s, o, across, t, shift) {
			filter4(s, o, across, t, shift)
		}
		o += along
	}
}

func lpf8[T pixel](s []T, o, across, along, n int, t *lfThresh, bd int, sc *[256]byte) {
	if b, ok := bytesOf(s); ok {
		kern.VP9LoopFilter(b, o, across, along, n, 8, t.lim, t.mblim, t.hev, sc)
		return
	}
	shift := bd - 8
	for range n {
		if filterMask(s, o, across, t, shift) {
			if flat(s, o, across, 1, 3, shift) {
				filter8(s, o, across)
			} else {
				filter4(s, o, across, t, shift)
			}
		}
		o += along
	}
}

func lpf16[T pixel](s []T, o, across, along, n int, t *lfThresh, bd int, sc *[256]byte) {
	if b, ok := bytesOf(s); ok {
		kern.VP9LoopFilter(b, o, across, along, n, 16, t.lim, t.mblim, t.hev, sc)
		return
	}
	shift := bd - 8
	for range n {
		if filterMask(s, o, across, t, shift) {
			switch {
			case !flat(s, o, across, 1, 3, shift):
				filter4(s, o, across, t, shift)
			case flat(s, o, across, 4, 7, shift):
				filter16(s, o, across)
			default:
				filter8(s, o, across)
			}
		}
		o += along
	}
}
