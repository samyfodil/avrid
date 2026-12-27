package opus

// bandCtx is libopus's band_ctx for decoding, with the scratch the
// recursion needs.
type bandCtx struct {
	rd              *rangeDecoder
	i               int
	intensity       int
	spread          int
	tfChange        int
	remainingBits   int
	seed            uint32
	disableInv      bool
	avoidSplitNoise bool
	iy              [176]int
	tmp             [176]float32
}

func lcgRand(seed uint32) uint32 { return 1664525*seed + 1013904223 }

func fracMul16(a, b int) int { return (16384 + int(int32(int16(a))*int32(int16(b)))) >> 15 }

// bitexactCos is bitexact_cos.
func bitexactCos(x int) int {
	tmp := (4096 + int(int32(int16(x))*int32(int16(x)))) >> 13
	x2 := int(int16(tmp))
	x2 = (32767 - x2) + fracMul16(x2, -7651+fracMul16(x2, 8277+fracMul16(-626, x2)))
	return 1 + int(int16(x2))
}

// bitexactLog2tan is bitexact_log2tan.
func bitexactLog2tan(isin, icos int) int {
	lc := ilog(uint32(icos))
	ls := ilog(uint32(isin))
	icos <<= 15 - lc
	isin <<= 15 - ls
	return (ls-lc)*(1<<11) + fracMul16(isin, fracMul16(isin, -2597)+7932) - fracMul16(icos, fracMul16(icos, -2597)+7932)
}

// isqrt32 is isqrt32.
func isqrt32(v uint32) uint32 {
	var g uint32
	bshift := (ilog(v) - 1) >> 1
	b := uint32(1) << uint(bshift)
	for {
		t := (g<<1 + b) << uint(bshift)
		if t <= v {
			g += b
			v -= t
		}
		b >>= 1
		bshift--
		if bshift < 0 {
			break
		}
	}
	return g
}

var exp2Table8 = [8]int{16384, 17866, 19483, 21247, 23170, 25267, 27554, 30048}

// computeQn is compute_qn.
func computeQn(n, b, offset, pulseCap int, stereo bool) int {
	n2 := 2*n - 1
	if stereo && n == 2 {
		n2--
	}
	qb := (b + n2*offset) / n2
	qb = min(b-pulseCap-(4<<bitRes), qb)
	qb = min(8<<bitRes, qb)
	if qb < (1 << bitRes >> 1) {
		return 1
	}
	qn := exp2Table8[qb&7] >> (14 - qb>>bitRes)
	return (qn + 1) >> 1 << 1
}

// split is libopus's split_ctx.
type split struct {
	inv                        bool
	imid, iside, delta, itheta int
	qalloc                     int
}

// computeTheta is compute_theta, decoding.
func (ctx *bandCtx) computeTheta(sp *split, n int, b *int, bb, b0, lm int, stereo bool, fill *int) {
	rd := ctx.rd
	i := ctx.i
	pulseCap := int(logN400[i]) + lm*(1<<bitRes)
	offset := pulseCap >> 1
	if stereo && n == 2 {
		offset -= qthetaOffsetTP
	} else {
		offset -= qthetaOffset
	}
	qn := computeQn(n, *b, offset, pulseCap, stereo)
	if stereo && i >= ctx.intensity {
		qn = 1
	}
	itheta := 0
	inv := false
	tell := int(rd.tellFrac())
	if qn != 1 {
		switch {
		case stereo && n > 2:
			const p0 = 3
			x0 := qn / 2
			ft := p0*(x0+1) + x0
			fs := int(rd.decode(uint32(ft)))
			var x int
			if fs < (x0+1)*p0 {
				x = fs / p0
			} else {
				x = x0 + 1 + (fs - (x0+1)*p0)
			}
			var fl, fh int
			if x <= x0 {
				fl, fh = p0*x, p0*(x+1)
			} else {
				fl, fh = (x-1-x0)+(x0+1)*p0, (x-x0)+(x0+1)*p0
			}
			rd.update(uint32(fl), uint32(fh), uint32(ft))
			itheta = x
		case b0 > 1 || stereo:
			itheta = int(rd.uint(uint32(qn + 1)))
		default:
			ft := ((qn >> 1) + 1) * ((qn >> 1) + 1)
			fm := int(rd.decode(uint32(ft)))
			var fs, fl int
			if fm < ((qn>>1)*((qn>>1)+1))>>1 {
				itheta = int(isqrt32(8*uint32(fm)+1)-1) >> 1
				fs = itheta + 1
				fl = itheta * (itheta + 1) >> 1
			} else {
				itheta = (2*(qn+1) - int(isqrt32(8*uint32(ft-fm-1)+1))) >> 1
				fs = qn + 1 - itheta
				fl = ft - ((qn + 1 - itheta) * (qn + 2 - itheta) >> 1)
			}
			rd.update(uint32(fl), uint32(fl+fs), uint32(ft))
		}
		itheta = udiv(itheta*16384, qn)
	} else if stereo {
		if *b > 2<<bitRes && ctx.remainingBits > 2<<bitRes {
			inv = rd.bitLogp(2)
		}
		if ctx.disableInv {
			inv = false
		}
		itheta = 0
	}
	qalloc := int(rd.tellFrac()) - tell
	*b -= qalloc
	var imid, iside, delta int
	switch itheta {
	case 0:
		imid, iside = 32767, 0
		*fill &= 1<<bb - 1
		delta = -16384
	case 16384:
		imid, iside = 0, 32767
		*fill &= (1<<bb - 1) << bb
		delta = 16384
	default:
		imid = bitexactCos(itheta)
		iside = bitexactCos(16384 - itheta)
		delta = fracMul16((n-1)<<7, bitexactLog2tan(iside, imid))
	}
	*sp = split{inv, imid, iside, delta, itheta, qalloc}
}

// bandN1 is quant_band_n1, decoding.
func (ctx *bandCtx) bandN1(x, y []float32, lowbandOut []float32) uint {
	for c := range 1 + b2i(y != nil) {
		sign := uint32(0)
		if ctx.remainingBits >= 1<<bitRes {
			sign = ctx.rd.bits(1)
			ctx.remainingBits -= 1 << bitRes
		}
		v := float32(1)
		if sign != 0 {
			v = -1
		}
		if c == 0 {
			x[0] = v
		} else {
			y[0] = v
		}
	}
	if lowbandOut != nil {
		lowbandOut[0] = x[0]
	}
	return 1
}

// partition is quant_partition, decoding.
func (ctx *bandCtx) partition(x []float32, n, b, bb int, lowband []float32, lm int, gain float32, fill int) uint {
	b0 := bb
	var cm uint
	cache := pulseCache(ctx.i, lm)
	if lm != -1 && b > int(cache[cache[0]])+12 && n > 2 {
		var sp split
		n >>= 1
		y := x[n:]
		lm--
		if bb == 1 {
			fill = fill&1 | fill<<1
		}
		bb = (bb + 1) >> 1
		ctx.computeTheta(&sp, n, &b, bb, b0, lm, false, &fill)
		mid := float32(1.0/32768) * float32(sp.imid)
		side := float32(1.0/32768) * float32(sp.iside)
		delta := sp.delta
		if b0 > 1 && sp.itheta&0x3fff != 0 {
			if sp.itheta > 8192 {
				delta -= delta >> (4 - lm)
			} else {
				delta = min(0, delta+(n<<bitRes>>(5-lm)))
			}
		}
		mbits := max(0, min(b, (b-delta)/2))
		sbits := b - mbits
		ctx.remainingBits -= sp.qalloc
		var next []float32
		if lowband != nil {
			next = lowband[n:]
		}
		rebalance := ctx.remainingBits
		if mbits >= sbits {
			cm = ctx.partition(x, n, mbits, bb, lowband, lm, float32(gain*mid), fill)
			rebalance = mbits - (rebalance - ctx.remainingBits)
			if rebalance > 3<<bitRes && sp.itheta != 0 {
				sbits += rebalance - 3<<bitRes
			}
			cm |= ctx.partition(y, n, sbits, bb, next, lm, float32(gain*side), fill>>bb) << (b0 >> 1)
		} else {
			cm = ctx.partition(y, n, sbits, bb, next, lm, float32(gain*side), fill>>bb) << (b0 >> 1)
			rebalance = sbits - (rebalance - ctx.remainingBits)
			if rebalance > 3<<bitRes && sp.itheta != 16384 {
				mbits += rebalance - 3<<bitRes
			}
			cm |= ctx.partition(x, n, mbits, bb, lowband, lm, float32(gain*mid), fill)
		}
		return cm
	}
	q := bits2pulses(ctx.i, lm, b)
	curr := pulses2bits(ctx.i, lm, q)
	ctx.remainingBits -= curr
	for ctx.remainingBits < 0 && q > 0 {
		ctx.remainingBits += curr
		q--
		curr = pulses2bits(ctx.i, lm, q)
		ctx.remainingBits -= curr
	}
	if q != 0 {
		return algUnquant(x, n, getPulses(q), ctx.spread, bb, ctx.rd, gain, ctx.iy[:])
	}
	mask := uint(1)<<bb - 1
	fill &= int(mask)
	if fill == 0 {
		clear(x[:n])
		return 0
	}
	if lowband == nil {
		for j := range n {
			ctx.seed = lcgRand(ctx.seed)
			x[j] = float32(int32(ctx.seed) >> 20)
		}
		cm = mask
	} else {
		for j := range n {
			ctx.seed = lcgRand(ctx.seed)
			tmp := float32(1.0 / 256)
			if ctx.seed&0x8000 == 0 {
				tmp = -tmp
			}
			x[j] = lowband[j] + tmp
		}
		cm = uint(fill)
	}
	renormalise(x, n, gain)
	return cm
}

var bitInterleave = [16]int{0, 1, 1, 1, 2, 3, 3, 3, 2, 3, 3, 3, 2, 3, 3, 3}
var bitDeinterleave = [16]uint{0x00, 0x03, 0x0C, 0x0F, 0x30, 0x33, 0x3C, 0x3F, 0xC0, 0xC3, 0xCC, 0xCF, 0xF0, 0xF3, 0xFC, 0xFF}
var orderyTable = [30]int{1, 0, 3, 0, 2, 1, 7, 0, 4, 3, 6, 1, 5, 2, 15, 0, 8, 7, 12, 3, 11, 4, 14, 1, 9, 6, 13, 2, 10, 5}

// haar1 is haar1.
func haar1(x []float32, n0, stride int) {
	n0 >>= 1
	const s = float32(.70710678)
	for i := range stride {
		for j := range n0 {
			a, b := stride*2*j+i, stride*(2*j+1)+i
			t1 := float32(s * x[a])
			t2 := float32(s * x[b])
			x[a] = t1 + t2
			x[b] = t1 - t2
		}
	}
}

func (ctx *bandCtx) deinterleave(x []float32, n0, stride int, hadamard bool) {
	n := n0 * stride
	tmp := ctx.tmp[:n]
	if hadamard {
		ord := orderyTable[stride-2:]
		for i := range stride {
			for j := range n0 {
				tmp[ord[i]*n0+j] = x[j*stride+i]
			}
		}
	} else {
		for i := range stride {
			for j := range n0 {
				tmp[i*n0+j] = x[j*stride+i]
			}
		}
	}
	copy(x, tmp)
}

func (ctx *bandCtx) interleave(x []float32, n0, stride int, hadamard bool) {
	n := n0 * stride
	tmp := ctx.tmp[:n]
	if hadamard {
		ord := orderyTable[stride-2:]
		for i := range stride {
			for j := range n0 {
				tmp[j*stride+i] = x[ord[i]*n0+j]
			}
		}
	} else {
		for i := range stride {
			for j := range n0 {
				tmp[j*stride+i] = x[i*n0+j]
			}
		}
	}
	copy(x, tmp)
}

// band is quant_band, decoding.
func (ctx *bandCtx) band(x []float32, n, b, bb int, lowband []float32, lm int, lowbandOut []float32, gain float32, scratch []float32, fill int) uint {
	n0 := n
	nb := n
	b0 := bb
	longBlocks := b0 == 1
	nb = udiv(nb, bb)
	if n == 1 {
		return ctx.bandN1(x, nil, lowbandOut)
	}
	tfChange := ctx.tfChange
	recombine := 0
	if tfChange > 0 {
		recombine = tfChange
	}
	if scratch != nil && lowband != nil && (recombine != 0 || (nb&1 == 0 && tfChange < 0) || b0 > 1) {
		copy(scratch[:n], lowband[:n])
		lowband = scratch
	}
	for k := range recombine {
		if lowband != nil {
			haar1(lowband, n>>k, 1<<k)
		}
		fill = bitInterleave[fill&0xF] | bitInterleave[fill>>4]<<2
	}
	bb >>= recombine
	nb <<= recombine
	timeDivide := 0
	for nb&1 == 0 && tfChange < 0 {
		if lowband != nil {
			haar1(lowband, nb, bb)
		}
		fill |= fill << bb
		bb <<= 1
		nb >>= 1
		timeDivide++
		tfChange++
	}
	b0 = bb
	nb0 := nb
	if b0 > 1 && lowband != nil {
		ctx.deinterleave(lowband, nb>>recombine, b0<<recombine, longBlocks)
	}
	cm := ctx.partition(x, n, b, bb, lowband, lm, gain, fill)
	if b0 > 1 {
		ctx.interleave(x, nb>>recombine, b0<<recombine, longBlocks)
	}
	nb = nb0
	bb = b0
	for range timeDivide {
		bb >>= 1
		nb <<= 1
		cm |= cm >> bb
		haar1(x, nb, bb)
	}
	for k := range recombine {
		cm = bitDeinterleave[cm]
		haar1(x, n0>>k, 1<<k)
	}
	bb <<= recombine
	if lowbandOut != nil {
		s := sqrtf(float32(n0))
		for j := range n0 {
			lowbandOut[j] = float32(s * x[j])
		}
	}
	return cm & (1<<bb - 1)
}

// bandStereo is quant_band_stereo, decoding.
func (ctx *bandCtx) bandStereo(x, y []float32, n, b, bb int, lowband []float32, lm int, lowbandOut, scratch []float32, fill int) uint {
	if n == 1 {
		return ctx.bandN1(x, y, lowbandOut)
	}
	origFill := fill
	var sp split
	ctx.computeTheta(&sp, n, &b, bb, bb, lm, true, &fill)
	mid := float32(1.0/32768) * float32(sp.imid)
	side := float32(1.0/32768) * float32(sp.iside)
	var cm uint
	if n == 2 {
		mbits := b
		sbits := 0
		if sp.itheta != 0 && sp.itheta != 16384 {
			sbits = 1 << bitRes
		}
		mbits -= sbits
		c := sp.itheta > 8192
		ctx.remainingBits -= sp.qalloc + sbits
		x2, y2 := x, y
		if c {
			x2, y2 = y, x
		}
		sign := 0
		if sbits != 0 {
			sign = int(ctx.rd.bits(1))
		}
		sign = 1 - 2*sign
		cm = ctx.band(x2, n, mbits, bb, lowband, lm, lowbandOut, 1, scratch, origFill)
		y2[0] = float32(-sign) * x2[1]
		y2[1] = float32(sign) * x2[0]
		x[0] = float32(mid * x[0])
		x[1] = float32(mid * x[1])
		y[0] = float32(side * y[0])
		y[1] = float32(side * y[1])
		t := x[0]
		x[0] = t - y[0]
		y[0] = t + y[0]
		t = x[1]
		x[1] = t - y[1]
		y[1] = t + y[1]
	} else {
		mbits := max(0, min(b, (b-sp.delta)/2))
		sbits := b - mbits
		ctx.remainingBits -= sp.qalloc
		rebalance := ctx.remainingBits
		if mbits >= sbits {
			cm = ctx.band(x, n, mbits, bb, lowband, lm, lowbandOut, 1, scratch, fill)
			rebalance = mbits - (rebalance - ctx.remainingBits)
			if rebalance > 3<<bitRes && sp.itheta != 0 {
				sbits += rebalance - 3<<bitRes
			}
			cm |= ctx.band(y, n, sbits, bb, nil, lm, nil, side, nil, fill>>bb)
		} else {
			cm = ctx.band(y, n, sbits, bb, nil, lm, nil, side, nil, fill>>bb)
			rebalance = sbits - (rebalance - ctx.remainingBits)
			if rebalance > 3<<bitRes && sp.itheta != 16384 {
				mbits += rebalance - 3<<bitRes
			}
			cm |= ctx.band(x, n, mbits, bb, lowband, lm, lowbandOut, 1, scratch, fill)
		}
	}
	if n != 2 {
		stereoMerge(x, y, mid, n)
	}
	if sp.inv {
		for j := range n {
			y[j] = -y[j]
		}
	}
	return cm
}

// stereoMerge is stereo_merge.
func stereoMerge(x, y []float32, mid float32, n int) {
	xp, side := dualInnerProd(y, x, y, n)
	xp = float32(mid * xp)
	mm := float32(mid * mid)
	el := float32(mm+side) - float32(2*xp)
	er := float32(mm+side) + float32(2*xp)
	if er < 6e-4 || el < 6e-4 {
		copy(y[:n], x[:n])
		return
	}
	lgain := rsqrt(el)
	rgain := rsqrt(er)
	for j := range n {
		l := float32(mid * x[j])
		r := y[j]
		x[j] = lgain * (l - r)
		y[j] = rgain * (l + r)
	}
}

// allBands is quant_all_bands, decoding the bands start..end of x (and
// y, for stereo) with norm (2*624 values) for folding.
func (ctx *bandCtx) allBands(start, end int, x, y []float32, collapse []uint8, a *alloc, shortBlocks bool, spread int, tfRes *[21]int, totalBits, lm int, norm []float32) {
	m := 1 << lm
	bb := 1
	if shortBlocks {
		bb = m
	}
	c := 1
	if y != nil {
		c = 2
	}
	normOffset := m * int(eband5ms[start])
	norm1 := norm
	norm2 := norm[m*int(eband5ms[nbEBands-1])-normOffset:]
	scratch := x[m*int(eband5ms[effEBands-1]):]
	lowbandOffset := 0
	updateLowband := true
	dualStereo := a.dualStereo != 0
	balance := a.balance
	ctx.intensity = a.intensity
	ctx.spread = spread
	ctx.avoidSplitNoise = bb > 1
	for i := start; i < end; i++ {
		ctx.i = i
		last := i == end-1
		lo := m * int(eband5ms[i])
		n := m*int(eband5ms[i+1]) - lo
		xb := x[lo:]
		var yb []float32
		if y != nil {
			yb = y[lo:]
		}
		tell := int(ctx.rd.tellFrac())
		if i != start {
			balance -= tell
		}
		remaining := totalBits - tell - 1
		ctx.remainingBits = remaining
		b := 0
		if i <= a.codedBands-1 {
			cb := balance / min(3, a.codedBands-i)
			b = max(0, min(16383, min(remaining+1, a.pulses[i]+cb)))
		}
		if (lo-n >= m*int(eband5ms[start]) || i == start+1) && (updateLowband || lowbandOffset == 0) {
			lowbandOffset = i
		}
		if i == start+1 {
			n1 := m * int(eband5ms[start+1]-eband5ms[start])
			n2 := m * int(eband5ms[start+2]-eband5ms[start+1])
			if n2 > n1 {
				copy(norm1[n1:n2], norm1[2*n1-n2:n1])
				if dualStereo {
					copy(norm2[n1:n2], norm2[2*n1-n2:n1])
				}
			}
		}
		ctx.tfChange = tfRes[i]
		sc := scratch
		if last {
			sc = nil
		}
		effLowband := -1
		var xcm, ycm uint
		if lowbandOffset != 0 && (spread != 3 || bb > 1 || ctx.tfChange < 0) {
			effLowband = max(0, m*int(eband5ms[lowbandOffset])-normOffset-n)
			foldStart := lowbandOffset
			for {
				foldStart--
				if m*int(eband5ms[foldStart]) <= effLowband+normOffset {
					break
				}
			}
			foldEnd := lowbandOffset - 1
			for {
				foldEnd++
				if !(foldEnd < i && m*int(eband5ms[foldEnd]) < effLowband+normOffset+n) {
					break
				}
			}
			for f := foldStart; ; {
				xcm |= uint(collapse[f*c])
				ycm |= uint(collapse[f*c+c-1])
				if f++; f >= foldEnd {
					break
				}
			}
		} else {
			xcm = 1<<bb - 1
			ycm = xcm
		}
		if dualStereo && i == a.intensity {
			dualStereo = false
			for j := range lo - normOffset {
				norm1[j] = .5 * (norm1[j] + norm2[j])
			}
		}
		var out1, out2, low1, low2 []float32
		if !last {
			out1 = norm1[lo-normOffset:]
			out2 = norm2[lo-normOffset:]
		}
		if effLowband != -1 {
			low1 = norm1[effLowband:]
			low2 = norm2[effLowband:]
		}
		switch {
		case dualStereo:
			xcm = ctx.band(xb, n, b/2, bb, low1, lm, out1, 1, sc, int(xcm))
			ycm = ctx.band(yb, n, b/2, bb, low2, lm, out2, 1, sc, int(ycm))
		case yb != nil:
			xcm = ctx.bandStereo(xb, yb, n, b, bb, low1, lm, out1, sc, int(xcm|ycm))
			ycm = xcm
		default:
			xcm = ctx.band(xb, n, b, bb, low1, lm, out1, 1, sc, int(xcm|ycm))
			ycm = xcm
		}
		collapse[i*c] = uint8(xcm)
		collapse[i*c+c-1] = uint8(ycm)
		balance += a.pulses[i] + tell
		updateLowband = b > n<<bitRes
		ctx.avoidSplitNoise = false
	}
}

// antiCollapse is anti_collapse, decoding.
func antiCollapse(x []float32, collapse []uint8, lm, c, size, start, end int, logE, prev1, prev2 *[42]float32, pulses *[21]int, seed uint32) {
	for i := start; i < end; i++ {
		n0 := int(eband5ms[i+1] - eband5ms[i])
		depth := udiv(1+pulses[i], n0) >> lm
		thresh := float32(.5 * float32(glibcExp(0.6931471805599453094*float64(float32(-.125*float32(depth))))))
		sqrt1 := rsqrt(float32(n0 << lm))
		for ch := range c {
			p1 := prev1[ch*nbEBands+i]
			p2 := prev2[ch*nbEBands+i]
			if c == 1 {
				p1 = fmax(p1, prev1[nbEBands+i])
				p2 = fmax(p2, prev2[nbEBands+i])
			}
			ediff := logE[ch*nbEBands+i] - fmin(p1, p2)
			ediff = fmax(0, ediff)
			r := float32(2 * float32(glibcExp(0.6931471805599453094*float64(-ediff))))
			if lm == 3 {
				r = float32(r * 1.41421356)
			}
			r = fmin(thresh, r)
			r = float32(r * sqrt1)
			xb := x[ch*size+int(eband5ms[i])<<lm:]
			renorm := false
			for k := range 1 << lm {
				if collapse[i*c+ch]&(1<<k) == 0 {
					for j := range n0 {
						seed = lcgRand(seed)
						if seed&0x8000 != 0 {
							xb[j<<lm+k] = r
						} else {
							xb[j<<lm+k] = -r
						}
					}
					renorm = true
				}
			}
			if renorm {
				renormalise(xb, n0<<lm, 1)
			}
		}
	}
}

// denormalise is denormalise_bands.
func denormalise(x, freq []float32, logE []float32, start, end, m, downsample int, silence bool) {
	n := m * shortMdctSize
	bound := m * int(eband5ms[end])
	if downsample != 1 {
		bound = min(bound, n/downsample)
	}
	if silence {
		bound, start, end = 0, 0, 0
	}
	lo := m * int(eband5ms[start])
	clear(freq[:lo])
	f := lo
	for i := start; i < end; i++ {
		lg := logE[i] + eMeans[i]
		g := float32(glibcExp(0.6931471805599453094 * float64(fmin(32, lg))))
		for j := m * int(eband5ms[i]); j < m*int(eband5ms[i+1]); j++ {
			freq[f] = float32(x[j] * g)
			f++
		}
	}
	clear(freq[bound:n])
}
