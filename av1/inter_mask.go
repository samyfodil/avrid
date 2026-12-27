package av1

// obmcMask is get_obmc_mask (7.11.3.9).
func obmcMask(length int) []uint8 {
	switch length {
	case 2:
		return obmcMask2[:]
	case 4:
		return obmcMask4[:]
	case 8:
		return obmcMask8[:]
	case 16:
		return obmcMask16[:]
	}
	return obmcMask32[:]
}

// overlapBlend is steps 7 and 8 of predict_overlap (7.11.3.9) and the
// overlap blending process (7.11.3.10), as dav1d's blend_h_c and
// blend_v_c: obmcPred, the predW×predH output of blockInterPrediction
// (stride predW), is clipped with Clip1 and blended into dst, the region
// at (predX, predY). above is pass 0 (blend from above, weights
// get_obmc_mask(predH) by row); otherwise pass 1 (from the left, weights
// get_obmc_mask(predW) by column).
func overlapBlend[T pixel](dst []T, dstStride int, obmcPred []int32, predW, predH int, above bool, bitDepth int) {
	maxV := int32(1)<<bitDepth - 1
	if above {
		mask := obmcMask(predH)
		for i := range predH {
			d := dst[i*dstStride : i*dstStride+predW]
			o := obmcPred[i*predW : i*predW+predW]
			m := int32(mask[i])
			for j := range d {
				ov := min(max(o[j], 0), maxV)
				d[j] = T((m*int32(d[j]) + (64-m)*ov + 32) >> 6)
			}
		}
		return
	}
	mask := obmcMask(predW)[:predW]
	for i := range predH {
		d := dst[i*dstStride : i*dstStride+predW]
		o := obmcPred[i*predW : i*predW+predW]
		for j := range d {
			m := int32(mask[j])
			ov := min(max(o[j], 0), maxV)
			d[j] = T((m*int32(d[j]) + (64-m)*ov + 32) >> 6)
		}
	}
}

// wedgeMasks is WedgeMasks of the wedge mask process (7.11.3.11):
// wedgeMasks[bsize][wedge_sign][wedge_index] is the mask of a
// Block_Width×Block_Height block with stride Block_Width, nil where
// Wedge_Bits[bsize] is 0. The process's Mask is this slice.
var wedgeMasks = initWedgeMasks()

// initWedgeMasks is initialise_wedge_mask_table (7.11.3.11).
func initWedgeMasks() (t [blockSizes][2][16][]uint8) {
	const n = 64
	var master [6][n][n]uint8
	for j := range n {
		shift := n / 4
		for i := 0; i < n; i += 2 {
			master[wedgeOblique63][i][j] = wedgeMasterObliqueEven[mcClip3(0, n-1, j-shift)]
			shift--
			master[wedgeOblique63][i+1][j] = wedgeMasterObliqueOdd[mcClip3(0, n-1, j-shift)]
			master[wedgeVertical][i][j] = wedgeMasterVertical[j]
			master[wedgeVertical][i+1][j] = wedgeMasterVertical[j]
		}
	}
	for i := range n {
		for j := range n {
			msk := master[wedgeOblique63][i][j]
			master[wedgeOblique27][j][i] = msk
			master[wedgeOblique117][i][n-1-j] = 64 - msk
			master[wedgeOblique153][n-1-j][i] = 64 - msk
			master[wedgeHorizontal][j][i] = master[wedgeVertical][i][j]
		}
	}
	size := 0
	for bs := block8x8; bs < blockSizes; bs++ {
		if wedgeBits[bs] > 0 {
			size += 2 * 16 * 16 * int(num4x4BlocksWide[bs]) * int(num4x4BlocksHigh[bs])
		}
	}
	buf := make([]uint8, size)
	for bs := block8x8; bs < blockSizes; bs++ {
		if wedgeBits[bs] == 0 {
			continue
		}
		w, h := 4*int(num4x4BlocksWide[bs]), 4*int(num4x4BlocksHigh[bs])
		shape := 2
		if h > w {
			shape = 0
		} else if h < w {
			shape = 1
		}
		for wedge := range 16 {
			cb := &wedgeCodebook[shape][wedge]
			dir := cb[0]
			xoff := n/2 - (int(cb[1])*w)>>3
			yoff := n/2 - (int(cb[2])*h)>>3
			sum := 0
			for i := range w {
				sum += int(master[dir][yoff][xoff+i])
			}
			for i := 1; i < h; i++ {
				sum += int(master[dir][yoff+i][xoff])
			}
			avg := (sum + (w+h-1)/2) / (w + h - 1)
			flip := 0
			if avg < 32 {
				flip = 1
			}
			m0, m1 := buf[:w*h:w*h], buf[w*h:2*w*h:2*w*h]
			buf = buf[2*w*h:]
			for i := range h {
				for j := range w {
					v := master[dir][yoff+i][xoff+j]
					m0[i*w+j] = v
					m1[i*w+j] = 64 - v
				}
			}
			t[bs][flip][wedge] = m0
			t[bs][1-flip][wedge] = m1
		}
	}
	return
}

// diffWeightMask is the difference weight mask process (7.11.3.12), as
// dav1d's w_mask_c derives its weights: it fills mask (stride w) from the
// w×h luma predictions p0 and p1 (stride w); maskType is mask_type.
func diffWeightMask(mask []uint8, p0, p1 []int32, w, h int, maskType bool, r interRound, bitDepth int) {
	sh := uint(bitDepth - 8 + r.postRound)
	rnd := int32(1) << sh >> 1
	for i := range h {
		mk := mask[i*w : i*w+w]
		a := p0[i*w : i*w+w]
		b := p1[i*w : i*w+w]
		for j := range mk {
			diff := a[j] - b[j]
			if diff < 0 {
				diff = -diff
			}
			m := min(38+((diff+rnd)>>sh)/16, 64)
			if maskType {
				m = 64 - m
			}
			mk[j] = uint8(m)
		}
	}
}

// interIntraMask is the intra mode variant mask process (7.11.3.13): it
// fills mask (stride w) for interintra_mode mode and the w×h block of the
// current plane.
func interIntraMask(mask []uint8, mode, w, h int) {
	scale := 128 / max(h, w)
	for i := range h {
		row := mask[i*w : i*w+w]
		switch mode {
		case iiVPred:
			for j := range row {
				row[j] = iiWeights1d[i*scale]
			}
		case iiHPred:
			for j := range row {
				row[j] = iiWeights1d[j*scale]
			}
		case iiSmoothPred:
			for j := range row {
				row[j] = iiWeights1d[min(i, j)*scale]
			}
		default:
			for j := range row {
				row[j] = 32
			}
		}
	}
}

// maskBlend is the mask blend process (7.11.3.14) for a compound
// prediction (interintra 0), as dav1d's mask_c: dst gets
// Clip1(Round2(m*p0 + (64-m)*p1, 6 + InterPostRound)) with m the mask
// sample, or in a subsampled plane (subX, subY) the rounded average of the
// 2 or 4 luma mask samples. mask has stride maskStride; p0 and p1 are w×h
// with stride w.
func maskBlend[T pixel](dst []T, dstStride int, p0, p1 []int32, mask []uint8, maskStride, w, h, subX, subY int, r interRound, bitDepth int) {
	maxV := int32(1)<<bitDepth - 1
	sh := uint(6 + r.postRound)
	rnd := int32(1) << sh >> 1
	for y := range h {
		d := dst[y*dstStride : y*dstStride+w]
		a := p0[y*w : y*w+w]
		b := p1[y*w : y*w+w]
		switch {
		case subX == 0 && subY == 0:
			mk := mask[y*maskStride : y*maskStride+w]
			for x := range d {
				m := int32(mk[x])
				d[x] = T(min(max((m*a[x]+(64-m)*b[x]+rnd)>>sh, 0), maxV))
			}
		case subX != 0 && subY == 0:
			mk := mask[y*maskStride : y*maskStride+2*w]
			for x := range d {
				m := (int32(mk[2*x]) + int32(mk[2*x+1]) + 1) >> 1
				d[x] = T(min(max((m*a[x]+(64-m)*b[x]+rnd)>>sh, 0), maxV))
			}
		default:
			m0 := mask[2*y*maskStride : 2*y*maskStride+2*w]
			m1 := mask[(2*y+1)*maskStride : (2*y+1)*maskStride+2*w]
			for x := range d {
				m := (int32(m0[2*x]) + int32(m0[2*x+1]) + int32(m1[2*x]) + int32(m1[2*x+1]) + 2) >> 2
				d[x] = T(min(max((m*a[x]+(64-m)*b[x]+rnd)>>sh, 0), maxV))
			}
		}
	}
}

// maskBlendInterIntra is the mask blend process (7.11.3.14) for
// interintra, as dav1d's blend_c: dst holds the intra prediction (pred1)
// and gets Round2(m*pred1 + (64-m)*Clip1(Round2(p0, InterPostRound)), 6)
// for the w×h inter prediction p0 (stride w). For wedge_interintra mask
// is the luma wedge mask and subX, subY the plane's subsampling; otherwise
// it is the plane's interIntraMask and subX = subY = 0.
func maskBlendInterIntra[T pixel](dst []T, dstStride int, p0 []int32, mask []uint8, maskStride, w, h, subX, subY int, r interRound, bitDepth int) {
	maxV := int32(1)<<bitDepth - 1
	sh := uint(r.postRound)
	rnd := int32(1) << sh >> 1
	for y := range h {
		d := dst[y*dstStride : y*dstStride+w]
		a := p0[y*w : y*w+w]
		switch {
		case subX == 0 && subY == 0:
			mk := mask[y*maskStride : y*maskStride+w]
			for x := range d {
				m := int32(mk[x])
				pv := min(max((a[x]+rnd)>>sh, 0), maxV)
				d[x] = T((m*int32(d[x]) + (64-m)*pv + 32) >> 6)
			}
		case subX != 0 && subY == 0:
			mk := mask[y*maskStride : y*maskStride+2*w]
			for x := range d {
				m := (int32(mk[2*x]) + int32(mk[2*x+1]) + 1) >> 1
				pv := min(max((a[x]+rnd)>>sh, 0), maxV)
				d[x] = T((m*int32(d[x]) + (64-m)*pv + 32) >> 6)
			}
		default:
			m0 := mask[2*y*maskStride : 2*y*maskStride+2*w]
			m1 := mask[(2*y+1)*maskStride : (2*y+1)*maskStride+2*w]
			for x := range d {
				m := (int32(m0[2*x]) + int32(m0[2*x+1]) + int32(m1[2*x]) + int32(m1[2*x+1]) + 2) >> 2
				pv := min(max((a[x]+rnd)>>sh, 0), maxV)
				d[x] = T((m*int32(d[x]) + (64-m)*pv + 32) >> 6)
			}
		}
	}
}
