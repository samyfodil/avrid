package h264

// trAvail is whether the top-right samples of each 4×4 block, in
// decoding order, lie inside the macroblock and are decoded before it: 1
// for yes, 2 where they lie in the macroblock above, 3 above and right.
var trAvail = [16]uint8{2, 2, 1, 0, 2, 3, 1, 0, 1, 1, 1, 0, 1, 0, 1, 0}

// mbPlanes gives where the macroblock being decoded starts in each plane
// of the current picture, and the distance between its rows, in samples.
func (d *Decoder) mbPlanes() (off [3]int, stride [3]int) {
	s := &d.s
	cur := d.cur
	field := d.structure != picFrame || s.mbField
	for c := range 3 {
		st := cur.stride[c] >> d.pixShift
		mw, mh := 16, 16
		if c > 0 {
			mw, mh = d.cw, d.ch
		}
		if field {
			off[c] = ((s.mbY&^1)*mh+(s.mbY&1))*st + s.mbX*mw
			stride[c] = 2 * st
		} else {
			off[c] = s.mbY*mh*st + s.mbX*mw
			stride[c] = st
		}
	}
	return
}

// reconstruct predicts the macroblock decoded and adds its residual.
func (d *Decoder) reconstruct() {
	if d.pixShift == 0 {
		reconMB[uint8](d)
	} else {
		reconMB[uint16](d)
	}
}

func reconMB[T pixel](d *Decoder) {
	s := &d.s
	off, stride := d.mbPlanes()
	max := int32(1)<<d.bitDepth - 1
	var planes [3][]T
	for c := range 3 {
		planes[c] = planeAs[T](d.cur, c)
	}
	nPlanes := 1
	if d.chroma == 3 {
		nPlanes = 3
	}
	// FFmpeg's hl_decode_mb_444 and hl_decode_mb_internal: transform bypass
	// follows QP'Y alone, and High 4:4:4 Predictive adds the residual of
	// vertical and horizontal intra prediction sample by sample.
	bypass := d.sps.bypass && s.qp == 0
	dpcm := bypass && d.sps.profile == 244
	if s.typ&mbIntra != 0 {
		for p := range nPlanes {
			if bypass {
				intraBypass(d, planes[p], off[p], stride[p], p, dpcm)
			} else {
				intraLuma(d, planes[p], off[p], stride[p], p, max)
			}
		}
		if d.chroma == 1 || d.chroma == 2 {
			for c := 1; c < 3; c++ {
				if s.chromaMode == pred8Plane {
					predPlane(planes[c], off[c], stride[c], 8, d.ch, max)
				} else {
					predFlat(planes[c], off[c], stride[c], 8, d.ch, s.chromaMode, d.bitDepth, true)
				}
			}
		}
	} else {
		interMB(d, planes, off, stride, max)
		for p := range nPlanes {
			if bypass {
				residualBypass(d, planes[p], off[p], stride[p], p)
			} else {
				residualLuma(d, planes[p], off[p], stride[p], p, max)
			}
		}
	}
	switch {
	case d.chroma == 0:
		v := T(1 << (d.bitDepth - 1))
		for c := 1; c < 3; c++ {
			fill(planes[c], off[c], stride[c], 8, 8, v)
		}
	case d.chroma == 3:
	case bypass:
		chromaBypass(d, planes, off, stride, dpcm && s.typ&mbIntra != 0)
	default:
		residualChroma(d, planes, off, stride, max)
	}
}

// intraBypass is intraLuma in transform bypass.
func intraBypass[T pixel](d *Decoder, dst []T, o, stride, p int, dpcm bool) {
	s := &d.s
	coef := s.coef[p][:]
	switch {
	case s.typ&mbIntra4x4 != 0 && s.typ&mb8x8DCT != 0:
		// pred8x8l_add before x264 build 151 starts from the unfiltered
		// neighbours, pred8x8l_filter_add after it from the prediction.
		old := d.x264Build >= 0 && d.x264Build < 151
		for i := range 4 {
			bx, by := int(blkX[4*i]), int(blkY[4*i])
			bo := o + by*4*stride + bx*4
			hasT := by > 0 || s.topSamples
			hasL := bx > 0 || s.leftSamples
			var hasTL, hasTR bool
			switch i {
			case 0:
				hasTL, hasTR = s.topLeftSamples, s.topSamples
			case 1:
				hasTL, hasTR = s.topSamples, s.topRightSamples
			case 2:
				hasTL, hasTR = s.leftSamples, true
			case 3:
				hasTL, hasTR = true, false
			}
			mode := int(s.i4Mode[4*i])
			c := coef[i*64 : i*64+64]
			if dpcm && mode <= 1 {
				if !old {
					pred8x8l(dst, bo, stride, mode, hasTL, hasTR, hasT, hasL, d.bitDepth)
				}
				dpcmAdd(dst, bo, stride, c, 8, mode == 0, !old)
				continue
			}
			pred8x8l(dst, bo, stride, mode, hasTL, hasTR, hasT, hasL, d.bitDepth)
			if s.nzCache[p][scan8[4*i]] != 0 {
				addPixels(dst, bo, stride, c, 8)
			}
		}
	case s.typ&mbIntra4x4 != 0:
		for i := range 16 {
			bo := o + int(blkY[i])*4*stride + int(blkX[i])*4
			mode := int(s.i4Mode[i])
			c := coef[i*16 : i*16+16]
			if dpcm && mode <= 1 {
				dpcmAdd(dst, bo, stride, c, 4, mode == 0, false)
				continue
			}
			var tr bool
			switch trAvail[i] {
			case 1:
				tr = true
			case 2:
				tr = s.topSamples
			case 3:
				tr = s.topRightSamples
			}
			pred4x4(dst, bo, stride, mode, tr, d.bitDepth)
			if s.nzCache[p][scan8[i]] != 0 {
				addPixels(dst, bo, stride, c, 4)
			}
		}
	default:
		if s.i16Mode == pred8Plane {
			predPlane(dst, o, stride, 16, 16, int32(1)<<d.bitDepth-1)
		} else {
			predFlat(dst, o, stride, 16, 16, s.i16Mode, d.bitDepth, false)
		}
		dc := &s.dc[p]
		for i := range 16 {
			bx, by := int(blkX[i]), int(blkY[i])
			c := coef[i*16 : i*16+16]
			c[0] = dc[by*4+bx]
			bo := o + by*4*stride + bx*4
			switch {
			case dpcm && (s.i16Mode == pred8V || s.i16Mode == pred8H):
				dpcmAdd(dst, bo, stride, c, 4, s.i16Mode == pred8V, false)
			case s.nzCache[p][scan8[i]] != 0 || c[0] != 0:
				addPixels(dst, bo, stride, c, 4)
			}
		}
	}
}

// residualBypass is residualLuma in transform bypass.
func residualBypass[T pixel](d *Decoder, dst []T, o, stride, p int) {
	s := &d.s
	if s.cbp&15 == 0 {
		return
	}
	coef := s.coef[p][:]
	n, step := 4, 1
	if s.typ&mb8x8DCT != 0 {
		n, step = 8, 4
	}
	for i := 0; i < 16; i += step {
		if s.nzCache[p][scan8[i]] == 0 {
			continue
		}
		bo := o + int(blkY[i])*4*stride + int(blkX[i])*4
		addPixels(dst, bo, stride, coef[i*16:i*16+n*n], n)
	}
}

// chromaBypass is residualChroma in transform bypass.
func chromaBypass[T pixel](d *Decoder, planes [3][]T, off, stride [3]int, dpcm bool) {
	s := &d.s
	if s.cbp&0x30 == 0 {
		return
	}
	nb := 4
	if d.chroma == 2 {
		nb = 8
	}
	dpcm = dpcm && (s.chromaMode == pred8V || s.chromaMode == pred8H)
	for c := range 2 {
		dc := &s.dc[1+c]
		coef := s.coef[1+c][:]
		for b := range nb {
			blk := coef[b*16 : b*16+16]
			blk[0] = dc[b]
			bo := off[1+c] + (b>>1)*4*stride[1+c] + (b&1)*4
			switch {
			case dpcm:
				dpcmAdd(planes[1+c], bo, stride[1+c], blk, 4, s.chromaMode == pred8V, false)
			case s.nzCache[1+c][c8(b&1, b>>1)] != 0 || blk[0] != 0:
				addPixels(planes[1+c], bo, stride[1+c], blk, 4)
			}
		}
	}
}

// addPixels adds an n×n residual as it is, without clipping, as FFmpeg's
// ff_h264_add_pixels4 and ff_h264_add_pixels8 do.
func addPixels[T pixel](dst []T, o, stride int, c []int32, n int) {
	for y := range n {
		row := dst[o+y*stride : o+y*stride+n]
		for x := range row {
			row[x] += T(c[y*n+x])
		}
	}
}

// dpcmAdd adds an n×n residual to samples predicted from the reconstructed
// sample above (vertical) or to their left, as FFmpeg's
// pred4x4_vertical_add and its kin do. fromPred starts from the block's own
// first row or column, already predicted, rather than the samples outside.
func dpcmAdd[T pixel](dst []T, o, stride int, c []int32, n int, vertical, fromPred bool) {
	if vertical {
		start := o - stride
		if fromPred {
			start = o
		}
		for x := range n {
			v := dst[start+x]
			for y := range n {
				v += T(c[y*n+x])
				dst[o+y*stride+x] = v
			}
		}
		return
	}
	for y := range n {
		start := o + y*stride - 1
		if fromPred {
			start++
		}
		v := dst[start]
		for x := range n {
			v += T(c[y*n+x])
			dst[o+y*stride+x] = v
		}
	}
}

// intraLuma predicts and reconstructs plane p of an intra macroblock as
// luma is.
func intraLuma[T pixel](d *Decoder, dst []T, o, stride, p int, max int32) {
	s := &d.s
	coef := s.coef[p][:]
	switch {
	case s.typ&mbIntra4x4 != 0 && s.typ&mb8x8DCT != 0:
		for i := range 4 {
			bx, by := int(blkX[4*i]), int(blkY[4*i])
			bo := o + by*4*stride + bx*4
			hasT := by > 0 || s.topSamples
			hasL := bx > 0 || by == 0 && s.leftSamplesTop || by > 0 && s.leftSamplesBot
			var hasTL, hasTR bool
			switch i {
			case 0:
				hasTL, hasTR = s.topLeftSamples, s.topSamples
			case 1:
				hasTL, hasTR = s.topSamples, s.topRightSamples
			case 2:
				hasTL, hasTR = s.leftSamplesBot, true
			case 3:
				hasTL, hasTR = true, false
			}
			pred8x8l(dst, bo, stride, int(s.i4Mode[4*i]), hasTL, hasTR, hasT, hasL, d.bitDepth)
			if s.nzCache[p][scan8[4*i]] != 0 {
				idct8Add(dst, bo, stride, coef[i*64:i*64+64], max)
			}
		}
	case s.typ&mbIntra4x4 != 0:
		for i := range 16 {
			bo := o + int(blkY[i])*4*stride + int(blkX[i])*4
			var tr bool
			switch trAvail[i] {
			case 1:
				tr = true
			case 2:
				tr = s.topSamples
			case 3:
				tr = s.topRightSamples
			}
			pred4x4(dst, bo, stride, int(s.i4Mode[i]), tr, d.bitDepth)
			if s.nzCache[p][scan8[i]] != 0 {
				idct4Add(dst, bo, stride, coef[i*16:i*16+16], max)
			}
		}
	default:
		if s.i16Mode == pred8Plane {
			predPlane(dst, o, stride, 16, 16, max)
		} else {
			predFlat(dst, o, stride, 16, 16, s.i16Mode, d.bitDepth, false)
		}
		dc := &s.dc[p]
		lumaDC(dc, d.dq.dq4[s.listOf(p)][d.planeQP(p)][0])
		for i := range 16 {
			bx, by := int(blkX[i]), int(blkY[i])
			b := coef[i*16 : i*16+16]
			b[0] = dc[by*4+bx]
			bo := o + by*4*stride + bx*4
			if s.nzCache[p][scan8[i]] != 0 {
				idct4Add(dst, bo, stride, b, max)
			} else if b[0] != 0 {
				idct4DCAdd(dst, bo, stride, b[0], max)
			}
		}
	}
}

// planeQP is QP' of plane p of the macroblock being decoded.
func (d *Decoder) planeQP(p int) int {
	if p == 0 {
		return d.s.qp
	}
	return d.s.qpc[p-1]
}

// residualLuma adds the residual of plane p of an inter macroblock.
func residualLuma[T pixel](d *Decoder, dst []T, o, stride, p int, max int32) {
	s := &d.s
	if s.cbp&15 == 0 {
		return
	}
	coef := s.coef[p][:]
	if s.typ&mb8x8DCT != 0 {
		for i := range 4 {
			if s.cbp&(1<<i) == 0 {
				continue
			}
			bo := o + int(blkY[4*i])*4*stride + int(blkX[4*i])*4
			idct8Add(dst, bo, stride, coef[i*64:i*64+64], max)
		}
		return
	}
	for i := range 16 {
		if s.nzCache[p][scan8[i]] == 0 {
			continue
		}
		bo := o + int(blkY[i])*4*stride + int(blkX[i])*4
		idct4Add(dst, bo, stride, coef[i*16:i*16+16], max)
	}
}

// residualChroma adds the chroma residual of 4:2:0 and 4:2:2.
func residualChroma[T pixel](d *Decoder, planes [3][]T, off, stride [3]int, max int32) {
	s := &d.s
	if s.cbp&0x30 == 0 {
		return
	}
	nb := 4
	if d.chroma == 2 {
		nb = 8
	}
	for c := range 2 {
		dc := &s.dc[1+c]
		list := s.listOf(1 + c)
		if d.chroma == 1 {
			chromaDC420(dc, d.dq.dq4[list][s.qpc[c]][0])
		} else {
			chromaDC422(dc, d.dq.dq4[list][s.qpc[c]+3][0])
		}
		coef := s.coef[1+c][:]
		for b := range nb {
			blk := coef[b*16 : b*16+16]
			blk[0] = dc[b]
			bo := off[1+c] + (b>>1)*4*stride[1+c] + (b&1)*4
			if s.nzCache[1+c][c8(b&1, b>>1)] != 0 {
				idct4Add(planes[1+c], bo, stride[1+c], blk, max)
			} else if blk[0] != 0 {
				idct4DCAdd(planes[1+c], bo, stride[1+c], blk[0], max)
			}
		}
	}
}

// pcm stores the samples of an I_PCM macroblock.
func (d *Decoder) pcm(r *bitReader) {
	if d.pixShift == 0 {
		pcmMB[uint8](d, r)
	} else {
		pcmMB[uint16](d, r)
	}
}

func pcmMB[T pixel](d *Decoder, r *bitReader) {
	off, stride := d.mbPlanes()
	bd := d.bitDepth
	for y := range 16 {
		row := planeAs[T](d.cur, 0)[off[0]+y*stride[0]:]
		for x := range 16 {
			row[x] = T(r.u(bd))
		}
	}
	for c := 1; c < 3; c++ {
		p := planeAs[T](d.cur, c)
		if d.chroma == 0 {
			fill(p, off[c], stride[c], 8, 8, T(1<<(bd-1)))
			continue
		}
		for y := range d.ch {
			row := p[off[c]+y*stride[c]:]
			for x := range d.cw {
				row[x] = T(r.u(bd))
			}
		}
	}
}
