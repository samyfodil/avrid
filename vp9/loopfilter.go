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
	scratch [512]byte // the loop filter kernel's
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

// lpf4, lpf8 and lpf16 are vpx_lpf_*_4, _8 and _16 (mb_lpf_*_edge_w)
// and their highbd forms: across steps over the edge, along steps along
// its n samples.
func lpf4[T pixel](s []T, o, across, along, n int, t *lfThresh, bd int, sc *[512]byte) {
	lpfKind(s, o, across, along, n, 4, t, bd, sc)
}

func lpf8[T pixel](s []T, o, across, along, n int, t *lfThresh, bd int, sc *[512]byte) {
	lpfKind(s, o, across, along, n, 8, t, bd, sc)
}

func lpf16[T pixel](s []T, o, across, along, n int, t *lfThresh, bd int, sc *[512]byte) {
	lpfKind(s, o, across, along, n, 16, t, bd, sc)
}

func lpfKind[T pixel](s []T, o, across, along, n, kind int, t *lfThresh, bd int, sc *[512]byte) {
	if b, ok := bytesOf(s); ok {
		kern.VP9LoopFilter(b, o, across, along, n, kind, t.lim, t.mblim, t.hev, (*[256]byte)(sc[:256]))
		return
	}
	w, _ := wordsOf(s)
	kern.VP9LoopFilter16(w, o, across, along, n, kind, t.lim, t.mblim, t.hev, bd, sc)
}
