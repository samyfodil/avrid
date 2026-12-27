package av1

// warpModel is warpParams of the block warp process (7.11.3.5) with the
// alpha, beta, gamma and delta its setup shear process (7.11.3.6) gives.
type warpModel struct {
	params                    [6]int32
	alpha, beta, gamma, delta int
}

// newWarpModel runs the setup shear process (7.11.3.6) on params, which
// are LocalWarpParams or gm_params[refFrame]; valid is warpValid.
func newWarpModel(params *[6]int32) (m warpModel, valid bool) {
	m.params = *params
	m.alpha, m.beta, m.gamma, m.delta, valid = Shear(params)
	return
}

// blockWarp is the block warp process (7.11.3.5) for the 8×8 section
// (i8, j8) of the w×h block whose top-left sample is (x, y) in a plane
// with subsampling subX, subY, as dav1d's warp_affine and
// warp_affine_8x8_c / warp_affine_8x8t_c compute it. m must be valid.
// pred has stride w.
func blockWarp[T pixel](pred []int32, w, h int, ref *refPlane[T], m *warpModel, x, y, i8, j8, subX, subY int, r interRound) {
	p := &m.params
	srcX := int64((x + j8*8 + 4) << subX)
	srcY := int64((y + i8*8 + 4) << subY)
	dstX := int64(p[2])*srcX + int64(p[3])*srcY + int64(p[0])
	dstY := int64(p[4])*srcX + int64(p[5])*srcY + int64(p[1])
	x4 := dstX >> subX
	y4 := dstY >> subY
	ix4, sx4 := int(x4>>16), int(x4&0xffff)
	iy4, sy4 := int(y4>>16), int(y4&0xffff)

	var mid [15 * 8]int32
	lastX, lastY := ref.lastX, ref.lastY
	rnd0, sh0 := int32(1)<<r.round0>>1, uint(r.round0)
	for i1 := -7; i1 < 8; i1++ {
		yy := mcClip3(0, lastY, iy4+i1)
		row := ref.pix[yy*ref.stride : yy*ref.stride+lastX+1]
		inside := ix4-7 >= 0 && ix4+7 <= lastX
		for i2 := -4; i2 < 4; i2++ {
			sx := sx4 + m.alpha*i2 + m.beta*i1
			f := &warpedFilters[(sx+512)>>10+64]
			x0 := ix4 + i2 - 3
			var sum int32
			if inside {
				src := row[x0 : x0+8 : x0+8]
				sum = int32(f[0])*int32(src[0]) + int32(f[1])*int32(src[1]) +
					int32(f[2])*int32(src[2]) + int32(f[3])*int32(src[3]) +
					int32(f[4])*int32(src[4]) + int32(f[5])*int32(src[5]) +
					int32(f[6])*int32(src[6]) + int32(f[7])*int32(src[7])
			} else {
				for t := range 8 {
					sum += int32(f[t]) * int32(row[mcClip3(0, lastX, x0+t)])
				}
			}
			mid[(i1+7)*8+i2+4] = (sum + rnd0) >> sh0
		}
	}

	rnd1, sh1 := int32(1)<<r.round1>>1, uint(r.round1)
	endI, endJ := min(4, h-i8*8-4), min(4, w-j8*8-4)
	for i1 := -4; i1 < endI; i1++ {
		out := pred[(i8*8+i1+4)*w+j8*8:]
		for i2 := -4; i2 < endJ; i2++ {
			sy := sy4 + m.gamma*i2 + m.delta*i1
			f := &warpedFilters[(sy+512)>>10+64]
			c := mid[(i1+4)*8+i2+4:]
			sum := int32(f[0])*c[0] + int32(f[1])*c[8] + int32(f[2])*c[16] +
				int32(f[3])*c[24] + int32(f[4])*c[32] + int32(f[5])*c[40] +
				int32(f[6])*c[48] + int32(f[7])*c[56]
			out[i2+4] = (sum + rnd1) >> sh1
		}
	}
}

// warpPredict is step 12 of 7.11.3.1: blockWarp for every 8×8 section of
// the w×h block, as dav1d's warp_affine loops over them.
func warpPredict[T pixel](pred []int32, w, h int, ref *refPlane[T], m *warpModel, x, y, subX, subY int, r interRound) {
	for i8 := 0; i8 <= (h-1)>>3; i8++ {
		for j8 := 0; j8 <= (w-1)>>3; j8++ {
			blockWarp(pred, w, h, ref, m, x, y, i8, j8, subX, subY, r)
		}
	}
}

// warpEstimation is the warp estimation process (7.11.3.8), as dav1d's
// dav1d_find_affine_int computes it. cands is CandList[0..NumSamples-1]
// of the find warp samples process (7.10.4.1), miRow, miCol and miSize
// locate the block and (mvRow, mvCol) is Mv[0]. It returns LocalWarpParams
// and LocalValid; the caller still runs the setup shear process on them
// (step 3 of 7.11.3.1).
func warpEstimation(cands [][4]int, miRow, miCol, miSize, mvRow, mvCol int) (params [6]int32, valid bool) {
	var a00, a01, a11, bx0, bx1, by0, by1 int64
	w4 := int(num4x4BlocksWide[miSize])
	h4 := int(num4x4BlocksHigh[miSize])
	midY := miRow*4 + h4*2 - 1
	midX := miCol*4 + w4*2 - 1
	suy, sux := midY*8, midX*8
	duy, dux := suy+mvRow, sux+mvCol
	for _, c := range cands {
		sy, sx := c[0]-suy, c[1]-sux
		dy, dx := c[2]-duy, c[3]-dux
		if abs(sx-dx) < 256 && abs(sy-dy) < 256 {
			a00 += lsProduct(sx, sx) + 8
			a01 += lsProduct(sx, sy) + 4
			a11 += lsProduct(sy, sy) + 8
			bx0 += lsProduct(sx, dx) + 8
			bx1 += lsProduct(sy, dx) + 4
			by0 += lsProduct(sx, dy) + 4
			by1 += lsProduct(sy, dy) + 8
		}
	}
	det := a00*a11 - a01*a01
	if det == 0 {
		return params, false
	}
	divFactor, divShift := resolveDivisor(uint64(max(det, -det)))
	if det < 0 {
		divFactor = -divFactor
	}
	divShift -= 16
	if divShift < 0 {
		divFactor <<= -divShift
		divShift = 0
	}
	params[2] = warpDivide(a11*bx0-a01*bx1, divFactor, divShift, 1<<16)
	params[3] = warpDivide(-a01*bx0+a00*bx1, divFactor, divShift, 0)
	params[4] = warpDivide(a11*by0-a01*by1, divFactor, divShift, 0)
	params[5] = warpDivide(-a01*by0+a00*by1, divFactor, divShift, 1<<16)
	vx := int64(mvCol)<<13 - (int64(midX)*(int64(params[2])-1<<16) + int64(midY)*int64(params[3]))
	vy := int64(mvRow)<<13 - (int64(midX)*int64(params[4]) + int64(midY)*(int64(params[5])-1<<16))
	params[0] = int32(min(max(vx, -1<<23), 1<<23-1))
	params[1] = int32(min(max(vy, -1<<23), 1<<23-1))
	return params, true
}

func lsProduct(a, b int) int64 {
	return int64(a)*int64(b)>>2 + int64(a) + int64(b)
}

// warpDivide is diag (center 1<<16) and nondiag (center 0) of 7.11.3.8.
func warpDivide(v, divFactor int64, divShift int, center int64) int32 {
	q := round2Signed64(v*divFactor, divShift)
	return int32(min(max(q, center-(1<<13)+1), center+(1<<13)-1))
}
