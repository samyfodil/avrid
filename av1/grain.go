package av1

const (
	grainW  = 82
	grainH  = 73
	fgBlock = 32
)

// grainScratch holds what film grain synthesis builds for a frame: the
// grain templates of 7.18.3.3 and the scaling tables of 7.18.3.4, the
// latter with an entry for every sample value as dav1d's
// generate_scaling makes them. Its zero value is ready to use.
type grainScratch struct {
	grain   [3][grainH][grainW]int16
	scaling [3][4096]uint8
}

// grainActive reports whether film grain changes a frame with params fg,
// as dav1d's has_grain decides it: with no scaling points, only
// chroma_scaling_from_luma with clip_to_restricted_range does, by
// clipping the chroma.
func grainActive(fg *FilmGrain) bool {
	return fg.ApplyGrain && (fg.NumYPoints > 0 || fg.NumCbPoints > 0 || fg.NumCrPoints > 0 ||
		fg.ClipToRestrictedRange && fg.ChromaScalingFromLuma)
}

// applyGrain writes to dst the frame src with film grain added (7.18.3),
// as dav1d's dav1d_apply_grain does it: in stripes of 32 luma rows,
// copying the planes the grain leaves alone. w and h are the frame's
// upscaled width and height, matrix its matrix_coefficients. Planes are
// indexed Y, U, V; with mono only Y is read or written. dst may be src:
// each stripe's chroma, which reads the stripe's luma, goes before its
// luma, as in the specification.
func applyGrain[T pixel](s *grainScratch, fg *FilmGrain, dst [3][]T, dstStride [3]int,
	src [3][]T, srcStride [3]int, w, h, subX, subY int, mono bool, bitDepth, matrix int) {
	s.prepare(fg, subX, subY, mono, bitDepth)
	if fg.NumYPoints == 0 {
		copyGrainPlane(dst[0], dstStride[0], src[0], srcStride[0], w, h)
	}
	cw, ch := (w+subX)>>subX, (h+subY)>>subY
	if !mono && !fg.ChromaScalingFromLuma {
		if fg.NumCbPoints == 0 {
			copyGrainPlane(dst[1], dstStride[1], src[1], srcStride[1], cw, ch)
		}
		if fg.NumCrPoints == 0 {
			copyGrainPlane(dst[2], dstStride[2], src[2], srcStride[2], cw, ch)
		}
	}

	c := grainClip{depth: bitDepth, max: 1<<bitDepth - 1, shift: fg.ScalingShift, gmin: -128 << (bitDepth - 8)}
	c.gmax = -c.gmin - 1
	c.hiY, c.hiC = c.max, c.max
	if fg.ClipToRestrictedRange {
		c.lo, c.hiY, c.hiC = 16<<(bitDepth-8), 235<<(bitDepth-8), 240<<(bitDepth-8)
		if matrix == mcIdentity {
			c.hiC = c.hiY
		}
	}
	chroma := !mono && (fg.NumCbPoints > 0 || fg.NumCrPoints > 0 || fg.ChromaScalingFromLuma)
	for row := 0; row*fgBlock < h; row++ {
		bh := min(h-row*fgBlock, fgBlock)
		if chroma {
			cbh := (bh + subY) >> subY
			luma := src[0][row*fgBlock*srcStride[0]:]
			for pl := 1; pl < 3; pl++ {
				if !fg.ChromaScalingFromLuma && (pl == 1 && fg.NumCbPoints == 0 || pl == 2 && fg.NumCrPoints == 0) {
					continue
				}
				off := row * fgBlock >> subY
				grainStripe(s, fg, &c, pl, subX, subY, dst[pl][off*dstStride[pl]:], dstStride[pl],
					src[pl][off*srcStride[pl]:], srcStride[pl], luma, srcStride[0], cw, w, cbh, row)
			}
		}
		if fg.NumYPoints > 0 {
			off := row * fgBlock
			grainStripe(s, fg, &c, 0, 0, 0, dst[0][off*dstStride[0]:], dstStride[0],
				src[0][off*srcStride[0]:], srcStride[0], nil, 0, w, w, bh, row)
		}
	}
}

func copyGrainPlane[T pixel](dst []T, ds int, src []T, ss, w, h int) {
	for y := range h {
		copy(dst[y*ds:y*ds+w], src[y*ss:y*ss+w])
	}
}

// grainClip holds a frame's sample and grain ranges.
type grainClip struct {
	depth, lo, hiY, hiC, max int
	gmin, gmax               int
	shift                    int
}

// grainRandom is the random number process (7.18.3.2).
func grainRandom(state *uint32, bits int) int {
	r := *state
	bit := (r ^ r>>1 ^ r>>3 ^ r>>12) & 1
	r = r>>1 | bit<<15
	*state = r
	return int(r >> (16 - bits) & (1<<bits - 1))
}

func grainRound2(x, n int) int {
	return (x + (1 << n >> 1)) >> n
}

// prepare generates the grain templates and scaling tables a frame needs
// (7.18.3.3, 7.18.3.4), as dav1d's dav1d_prep_grain does.
func (s *grainScratch) prepare(fg *FilmGrain, subX, subY int, mono bool, bitDepth int) {
	gmin := -128 << (bitDepth - 8)
	shift := 12 - bitDepth + fg.GrainScaleShift
	s.generate(0, uint32(fg.Seed), shift, 0, 0, gmin, fg)
	if !mono {
		if fg.NumCbPoints > 0 || fg.ChromaScalingFromLuma {
			s.generate(1, uint32(fg.Seed)^0xb524, shift, subX, subY, gmin, fg)
		}
		if fg.NumCrPoints > 0 || fg.ChromaScalingFromLuma {
			s.generate(2, uint32(fg.Seed)^0x49d8, shift, subX, subY, gmin, fg)
		}
	}
	if fg.NumYPoints > 0 || fg.ChromaScalingFromLuma {
		genScaling(&s.scaling[0], fg.PointYValue[:fg.NumYPoints], fg.PointYScaling[:fg.NumYPoints], bitDepth)
	}
	if fg.NumCbPoints > 0 {
		genScaling(&s.scaling[1], fg.PointCbValue[:fg.NumCbPoints], fg.PointCbScaling[:fg.NumCbPoints], bitDepth)
	}
	if fg.NumCrPoints > 0 {
		genScaling(&s.scaling[2], fg.PointCrValue[:fg.NumCrPoints], fg.PointCrScaling[:fg.NumCrPoints], bitDepth)
	}
}

// generate makes the grain template of plane pl: white noise run through
// the auto-regressive filter, with the luma grain's contribution for
// chroma (7.18.3.3), as dav1d's generate_grain_y_c and
// generate_grain_uv_c do. dav1d always makes the luma template, where
// the specification leaves it zero without luma points: chroma reads it
// only with luma points.
func (s *grainScratch) generate(pl int, seed uint32, shift, subX, subY, gmin int, fg *FilmGrain) {
	g := &s.grain[pl]
	gw, gh := grainW, grainH
	if subX == 1 {
		gw = 44
	}
	if subY == 1 {
		gh = 38
	}
	for y := range gh {
		row := g[y][:gw]
		for x := range row {
			row[x] = int16(grainRound2(int(gaussianSequence[grainRandom(&seed, 11)]), shift))
		}
	}
	var coeffs []int8
	switch pl {
	case 0:
		coeffs = fg.ArCoeffsY[:]
	case 1:
		coeffs = fg.ArCoeffsCb[:]
	default:
		coeffs = fg.ArCoeffsCr[:]
	}
	lag := fg.ArCoeffLag
	luma := pl > 0 && fg.NumYPoints > 0
	gy := &s.grain[0]
	for y := 3; y < gh; y++ {
		for x := 3; x < gw-3; x++ {
			sum, pos := 0, 0
			for dy := -lag; dy <= 0; dy++ {
				r := &g[y+dy]
				for dx := -lag; dx <= lag; dx++ {
					if dy == 0 && dx == 0 {
						break
					}
					sum += int(coeffs[pos]) * int(r[x+dx])
					pos++
				}
			}
			if luma {
				lx, ly := (x-3)<<subX+3, (y-3)<<subY+3
				l := 0
				for i := 0; i <= subY; i++ {
					for j := 0; j <= subX; j++ {
						l += int(gy[ly+i][lx+j])
					}
				}
				sum += grainRound2(l, subX+subY) * int(coeffs[pos])
			}
			g[y][x] = int16(min(max(int(g[y][x])+grainRound2(sum, fg.ArCoeffShift), gmin), -gmin-1))
		}
	}
}

// genScaling fills sc for every sample value of the bit depth from the
// piecewise linear function through points (xs, ys) (7.18.3.4), as
// dav1d's generate_scaling does without assembly: above 8 bits it
// interpolates between the 8-bit entries, which gives the values of the
// specification's scale_lut.
func genScaling(sc *[4096]uint8, xs, ys []uint8, bitDepth int) {
	sh := bitDepth - 8
	size := 1 << bitDepth
	n := len(xs)
	if n == 0 {
		clear(sc[:size])
		return
	}
	for i := range int(xs[0]) << sh {
		sc[i] = ys[0]
	}
	for i := range n - 1 {
		bx, by := int(xs[i]), int(ys[i])
		dx, dy := int(xs[i+1])-bx, int(ys[i+1])-by
		delta := dy * ((0x10000 + dx>>1) / dx)
		d := 0x8000
		for x := range dx {
			sc[(bx+x)<<sh] = uint8(by + d>>16)
			d += delta
		}
	}
	for i := int(xs[n-1]) << sh; i < size; i++ {
		sc[i] = ys[n-1]
	}
	if sh == 0 {
		return
	}
	pad := 1 << sh
	for i := range n - 1 {
		bx, ex := int(xs[i])<<sh, int(xs[i+1])<<sh
		for x := bx; x < ex; x += pad {
			base := int(sc[x])
			step := int(sc[x+pad]) - base
			r := pad >> 1
			for k := 1; k < pad; k++ {
				r += step
				sc[x+k] = uint8(base + r>>sh)
			}
		}
	}
}

// grainWeights are the overlap blending weights, by subsampling and by
// distance into the block.
var grainWeights = [2][2][2]int{{{27, 17}, {17, 27}}, {{23, 22}}}

// grainStripe adds grain to the bh rows of plane pl that stripe row (32
// luma rows) covers, pw samples wide, as dav1d's fgy_32x32xn_c (luma)
// and fguv_32x32xn_c (chroma) do: 32x32 luma blocks at random offsets
// into the template, blended with the blocks left and above where they
// overlap. Chroma reads the stripe's luma, lw samples wide; at an odd
// width the last chroma column averages the last luma sample with
// itself, as dav1d pads it.
func grainStripe[T pixel](s *grainScratch, fg *FilmGrain, c *grainClip, pl, sx, sy int,
	dst []T, ds int, src []T, ss int, luma []T, ls int, pw, lw, bh, row int) {
	rows := 1
	if fg.Overlap && row > 0 {
		rows = 2
	}
	var seed [2]uint32
	for i := range rows {
		r := row - i
		seed[i] = uint32(fg.Seed) ^ uint32((r*37+178)&0xff)<<8 ^ uint32((r*173+105)&0xff)
	}
	g := &s.grain[pl]
	sc := &s.scaling[pl]
	hi := c.hiY
	if pl > 0 {
		hi = c.hiC
		if fg.ChromaScalingFromLuma {
			sc = &s.scaling[0]
		}
	}
	u := uvNoise{cfl: fg.ChromaScalingFromLuma, max: c.max}
	switch pl {
	case 1:
		u.mult, u.lumaMult, u.offset = fg.CbMult-128, fg.CbLumaMult-128, (fg.CbOffset-256)<<(c.depth-8)
	case 2:
		u.mult, u.lumaMult, u.offset = fg.CrMult-128, fg.CrLumaMult-128, (fg.CrOffset-256)<<(c.depth-8)
	}
	bs, bsy := fgBlock>>sx, fgBlock>>sy
	wh, wv := &grainWeights[sx], &grainWeights[sy]
	var offs [2][2]int
	var rowBuf [fgBlock]int16
	for bx := 0; bx < pw; bx += bs {
		bw := min(bs, pw-bx)
		if fg.Overlap && bx > 0 {
			for i := range rows {
				offs[1][i] = offs[0][i]
			}
		}
		for i := range rows {
			offs[0][i] = grainRandom(&seed[i], 8)
		}
		ystart, xstart := 0, 0
		if fg.Overlap && row > 0 {
			ystart = min(2>>sy, bh)
		}
		if fg.Overlap && bx > 0 {
			xstart = min(2>>sx, bw)
		}
		var ox, oy [2][2]int
		for i := range 2 {
			for j := range 2 {
				ox[i][j] = 3 + (2>>sx)*(3+offs[i][j]>>4) + bs*i
				oy[i][j] = 3 + (2>>sy)*(3+offs[i][j]&15) + bsy*j
			}
		}
		for y := range bh {
			gr := g[oy[0][0]+y][ox[0][0] : ox[0][0]+bw]
			if y < ystart || xstart > 0 {
				buf := rowBuf[:bw]
				copy(buf, gr)
				for x := range xstart {
					buf[x] = int16(c.blend(int(g[oy[1][0]+y][ox[1][0]+x]), int(buf[x]), &wh[x]))
				}
				if y < ystart {
					for x := range buf {
						top := int(g[oy[0][1]+y][ox[0][1]+x])
						if x < xstart {
							top = c.blend(int(g[oy[1][1]+y][ox[1][1]+x]), top, &wh[x])
						}
						buf[x] = int16(c.blend(top, int(buf[x]), &wv[y]))
					}
				}
				gr = buf
			}
			sr := src[y*ss+bx : y*ss+bx+bw]
			dr := dst[y*ds+bx : y*ds+bx+bw]
			if pl == 0 {
				addNoiseY(dr, sr, gr, sc, c.shift, c.lo, hi)
			} else {
				l := (y<<sy)*ls + bx<<sx
				addNoiseUV(dr, sr, luma[l:(y<<sy)*ls+lw], gr, sc, sx, &u, c.shift, c.lo, hi)
			}
		}
	}
}

// addNoiseY adds the grain gr to a row of luma samples.
func addNoiseY[T pixel](dr, sr []T, gr []int16, sc *[4096]uint8, shift, lo, hi int) {
	sr, dr = sr[:len(gr)], dr[:len(gr)]
	rnd := 1 << shift >> 1
	for x, g := range gr {
		v := int(sr[x])
		v += (int(sc[v&4095])*int(g) + rnd) >> shift
		dr[x] = T(min(max(v, lo), hi))
	}
}

// uvNoise is how a chroma plane's grain is scaled: by the co-located luma
// alone (cfl), or by luma and chroma mixed.
type uvNoise struct {
	cfl                    bool
	mult, lumaMult, offset int
	max                    int
}

// addNoiseUV adds the grain gr to a row of chroma samples, scaled by the
// luma row lr that starts at the row's first co-located luma sample.
func addNoiseUV[T pixel](dr, sr, lr []T, gr []int16, sc *[4096]uint8, sx int, u *uvNoise, shift, lo, hi int) {
	n := len(gr)
	sr, dr = sr[:n], dr[:n]
	rnd := 1 << shift >> 1
	var buf [fgBlock]int32
	avg := buf[:n]
	if sx == 0 {
		lr = lr[:n]
		for x := range avg {
			avg[x] = int32(lr[x])
		}
	} else {
		last := len(lr) - 1
		for x := range avg {
			avg[x] = (int32(lr[2*x]) + int32(lr[min(2*x+1, last)]) + 1) >> 1
		}
	}
	if u.cfl {
		for x, g := range gr {
			v := int(sr[x])
			v += (int(sc[avg[x]&4095])*int(g) + rnd) >> shift
			dr[x] = T(min(max(v, lo), hi))
		}
		return
	}
	mult, lumaMult, offset, mx := u.mult, u.lumaMult, u.offset, u.max
	for x, g := range gr {
		v := int(sr[x])
		val := min(max((int(avg[x])*lumaMult+v*mult)>>6+offset, 0), mx)
		v += (int(sc[val&4095])*int(g) + rnd) >> shift
		dr[x] = T(min(max(v, lo), hi))
	}
}

// blend mixes the grain of a block with that of the block before it.
func (c *grainClip) blend(old, cur int, w *[2]int) int {
	return min(max(grainRound2(old*w[0]+cur*w[1], 5), c.gmin), c.gmax)
}
