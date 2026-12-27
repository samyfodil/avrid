package h264

// dequant holds LevelScale for each scaling list and QP'(8.5.9), shifted
// as FFmpeg's dequant4_coeff and dequant8_coeff are: a level times it,
// plus 32, shifted right by 6, is the scaled coefficient.
type dequant struct {
	key dequantKey
	dq4 [6][88][16]int32
	dq8 [6][88][64]int32
}

type dequantKey struct {
	s4       [6][16]uint8
	s8       [6][64]uint8
	bitDepth int
	bypass   bool
	eight    bool
}

func (d *Decoder) setupDequant() {
	k := dequantKey{s4: d.pps.scaling4, s8: d.pps.scaling8, bitDepth: d.bitDepth, bypass: d.sps.bypass, eight: d.pps.transform8x8}
	if d.dq != nil && d.dq.key == k {
		return
	}
	if d.dq == nil {
		d.dq = allocOf[dequant](d)
	}
	q := d.dq
	q.key = k
	maxQP := 51 + 6*(d.bitDepth-8)
	for i := range 6 {
		for qp := 0; qp <= maxQP; qp++ {
			for x := range 16 {
				q.dq4[i][qp][x] = levelScale4[qp%6][class4(x)] * int32(k.s4[i][x]) << (qp/6 + 2)
			}
			for x := range 64 {
				q.dq8[i][qp][x] = levelScale8[qp%6][class8(x)] * int32(k.s8[i][x]) << (qp / 6)
			}
		}
		if k.bypass {
			for x := range 16 {
				q.dq4[i][0][x] = 1 << 6
			}
			for x := range 64 {
				q.dq8[i][0][x] = 1 << 6
			}
		}
	}
}

func allocOf[T any](d *Decoder) *T {
	return &allocSlice[T](d, 1)[0]
}

// scans gives the 4×4 and 8×8 scans of the macroblock being decoded.
func (d *Decoder) scans() (*[16]uint8, *[64]uint8) {
	if d.structure != picFrame || d.s.mbField {
		return &field4, &field8
	}
	return &zigzag4, &zigzag8
}

// readResidual reads the residual of a macroblock (7.3.5.3) and scales
// its coefficients.
func (d *Decoder) readResidual(r *bitReader, cabac bool) bool {
	if cabac {
		return d.cabacResidual()
	}
	s := &d.s
	if !d.lumaCavlc(r, 0, s.qp) {
		return false
	}
	switch d.chroma {
	case 3:
		return d.lumaCavlc(r, 1, s.qpc[0]) && d.lumaCavlc(r, 2, s.qpc[1])
	case 1, 2:
		return d.chromaCavlc(r)
	}
	return true
}

// listOf is the scaling list of plane p: intra or inter, then Y, Cb, Cr.
func (s *slice) listOf(p int) int {
	if s.typ&mbIntra != 0 {
		return p
	}
	return 3 + p
}

// lumaCavlc reads the residual_luma of plane p (Y, or Cb or Cr of 4:4:4).
func (d *Decoder) lumaCavlc(r *bitReader, p, qp int) bool {
	s := &d.s
	scan, scan8x8 := d.scans()
	list := s.listOf(p)
	dq4 := &d.dq.dq4[list][qp]
	coef := &s.coef[p]
	var lv [16]int32
	var pos [16]uint8
	if s.typ&mbIntra16x16 != 0 {
		dc := &s.dc[p]
		*dc = [16]int32{}
		n := cavlcBlock(r, s.predNZ(p, c8(0, 0)), 16, &lv, &pos)
		if n < 0 {
			return false
		}
		for i := range n {
			dc[scan[pos[i]]] = lv[i]
		}
		s.dcNZ[p] = n
		for i := range 16 {
			blk := coef[i*16 : i*16+16]
			clear(blk)
			idx := int(scan8[i])
			if s.cbp&15 == 0 {
				s.nzCache[p][idx] = 0
				continue
			}
			n := cavlcBlock(r, s.predNZ(p, idx), 15, &lv, &pos)
			if n < 0 {
				return false
			}
			for j := range n {
				x := scan[pos[j]+1]
				blk[x] = (lv[j]*dq4[x] + 32) >> 6
			}
			s.nzCache[p][idx] = uint8(n)
		}
		return true
	}
	// The 8×8 coded blocks FFmpeg's deblocking takes from cbp_table for a
	// CAVLC macroblock with the 8×8 transform, as decode_luma_residual
	// gives them, quirks included.
	newCBP := 0
	defer func() {
		if p == 0 {
			s.cbpHi |= newCBP << 12
		}
	}()
	for i8 := range 4 {
		if s.cbp&(1<<i8) == 0 {
			for i := range 4 {
				s.nzCache[p][scan8[4*i8+i]] = 0
			}
			continue
		}
		if s.typ&mb8x8DCT != 0 {
			dq8 := &d.dq.dq8[list][qp]
			blk := coef[i8*64 : i8*64+64]
			clear(blk)
			for i := range 4 {
				idx := int(scan8[4*i8+i])
				n := cavlcBlock(r, s.predNZ(p, idx), 16, &lv, &pos)
				if n < 0 {
					return false
				}
				for j := range n {
					x := scan8x8[4*int(pos[j])+i]
					blk[x] = (lv[j]*dq8[x] + 32) >> 6
				}
				s.nzCache[p][idx] = uint8(n)
			}
			// The first block's count becomes the 8×8 block's.
			nz := &s.nzCache[p]
			b := int(scan8[4*i8])
			nz[b] += nz[b+1] + nz[b+8] + nz[b+9]
			if nz[b] != 0 {
				newCBP |= 1 << i8
			}
			continue
		}
		for i := range 4 {
			b := 4*i8 + i
			blk := coef[b*16 : b*16+16]
			clear(blk)
			idx := int(scan8[b])
			n := cavlcBlock(r, s.predNZ(p, idx), 16, &lv, &pos)
			if n < 0 {
				return false
			}
			for j := range n {
				x := scan[pos[j]]
				blk[x] = (lv[j]*dq4[x] + 32) >> 6
			}
			s.nzCache[p][idx] = uint8(n)
			newCBP |= n << i8
		}
	}
	return true
}

// chroma422DCScan is the order of the coefficients of a 4:2:2 chroma DC
// block (8.5.11.1), as raster indices of its 2×4 matrix.
var chroma422DCScan = [8]uint8{0, 2, 1, 4, 6, 3, 5, 7}

// chromaCavlc reads the chroma DC and AC residuals of 4:2:0 and 4:2:2.
func (d *Decoder) chromaCavlc(r *bitReader) bool {
	s := &d.s
	var lv [16]int32
	var pos [16]uint8
	nb := 4
	if d.chroma == 2 {
		nb = 8
	}
	for c := range 2 {
		dc := &s.dc[1+c]
		*dc = [16]int32{}
		s.dcNZ[1+c] = 0
		if s.cbp&0x30 == 0 {
			continue
		}
		var n int
		if d.chroma == 1 {
			n = cavlcBlock(r, -1, 4, &lv, &pos)
			for i := range max(n, 0) {
				dc[pos[i]] = lv[i]
			}
		} else {
			n = cavlcBlock(r, -2, 8, &lv, &pos)
			for i := range max(n, 0) {
				dc[chroma422DCScan[pos[i]]] = lv[i]
			}
		}
		if n < 0 {
			return false
		}
		s.dcNZ[1+c] = n
	}
	scan, _ := d.scans()
	for c := range 2 {
		list := s.listOf(1 + c)
		dq4 := &d.dq.dq4[list][s.qpc[c]]
		coef := &s.coef[1+c]
		for b := range nb {
			blk := coef[b*16 : b*16+16]
			clear(blk)
			idx := c8(b&1, b>>1)
			if s.cbp&0x20 == 0 {
				s.nzCache[1+c][idx] = 0
				continue
			}
			n := cavlcBlock(r, s.predNZ(1+c, idx), 15, &lv, &pos)
			if n < 0 {
				return false
			}
			for j := range n {
				x := scan[pos[j]+1]
				blk[x] = (lv[j]*dq4[x] + 32) >> 6
			}
			s.nzCache[1+c][idx] = uint8(n)
		}
	}
	return true
}
