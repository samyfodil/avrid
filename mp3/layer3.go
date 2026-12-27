package mp3

func regionOffset2Size(g *granule) {
	g.regionSize[2] = 576 / 2
	j := 0
	for i := 0; i < 3; i++ {
		k := min(g.regionSize[i], g.bigValues)
		g.regionSize[i] = k - j
		j = k
	}
}

func (d *Decoder) initShortRegion(g *granule) {
	switch {
	case g.blockType == 2 && d.sampleRateIndex != 8:
		g.regionSize[0] = 36 / 2
	case g.blockType == 2:
		g.regionSize[0] = 72 / 2
	case d.sampleRateIndex <= 2:
		g.regionSize[0] = 36 / 2
	case d.sampleRateIndex != 8:
		g.regionSize[0] = 54 / 2
	default:
		g.regionSize[0] = 108 / 2
	}
	g.regionSize[1] = 576 / 2
}

func (d *Decoder) initLongRegion(g *granule, ra1, ra2 int) {
	g.regionSize[0] = int(bandIndexLong[d.sampleRateIndex][ra1+1])
	g.regionSize[1] = int(bandIndexLong[d.sampleRateIndex][min(ra1+ra2+2, 22)])
}

func (d *Decoder) computeBandIndexes(g *granule) {
	switch {
	case g.blockType != 2:
		g.shortStart, g.longEnd = 13, 22
	case g.switchPoint == 0:
		g.shortStart, g.longEnd = 0, 0
	case d.sampleRateIndex <= 2:
		g.shortStart, g.longEnd = 3, 8
	default:
		g.shortStart, g.longEnd = 3, 6
	}
}

func split(sf *int, n int) int {
	var dst int
	switch n {
	case 3:
		m := *sf * 171 >> 9
		dst, *sf = *sf-3*m, m
	case 4:
		dst, *sf = *sf&3, *sf>>2
	case 5:
		m := *sf * 205 >> 10
		dst, *sf = *sf-5*m, m
	case 6:
		m := *sf * 171 >> 10
		dst, *sf = *sf-6*m, m
	}
	return dst
}

func lsfSfExpand(slen *[4]int, sf, n1, n2, n3 int) {
	slen[3] = split(&sf, n3)
	slen[2] = split(&sf, n2)
	slen[1] = split(&sf, n1)
	slen[0] = sf
}

func (d *Decoder) exponentsFromScaleFactors(g *granule) {
	e := d.exponents[:]
	p := 0
	gain := g.globalGain - 210
	shift := uint(g.scalefacScale + 1)
	bstab := &bandSizeLong[d.sampleRateIndex]
	pt := &pretab[g.preflag]
	for i := 0; i < g.longEnd; i++ {
		v0 := int16(gain - (int(g.scaleFactors[i])+int(pt[i]))<<shift + 400)
		for j := int(bstab[i]); j > 0; j-- {
			e[p] = v0
			p++
		}
	}
	if g.shortStart < 13 {
		bstab := &bandSizeShort[d.sampleRateIndex]
		gains := [3]int{gain - g.subblockGain[0]<<3, gain - g.subblockGain[1]<<3, gain - g.subblockGain[2]<<3}
		k := g.longEnd
		for i := g.shortStart; i < 13; i++ {
			n := int(bstab[i])
			for l := 0; l < 3; l++ {
				v0 := int16(gains[l] - int(g.scaleFactors[k])<<shift + 400)
				k++
				for j := n; j > 0; j-- {
					e[p] = v0
					p++
				}
			}
		}
	}
}

func (d *Decoder) switchBuffer(pos, endPos, endPos2 *int) {
	if d.inGb.ok && *pos >= d.gb.size-d.extrasize*8 {
		d.gb = d.inGb
		d.inGb.ok = false
		d.extrasize = 0
		d.gb.skipLong(*pos - *endPos)
		*endPos2 += d.gb.index - *pos
		*endPos = *endPos2
		*pos = d.gb.index
	}
}

// l3Unscale is value^(4/3) * 2^(exponent/4) in FRAC_BITS.
func l3Unscale(value, exponent int) int32 {
	i := 4*value + exponent&3
	e := int(table43Exp[i]) - exponent>>2
	if uint(e) > 31 {
		return 0
	}
	m := table43Value[i]
	return int32((m + 1<<e>>1) >> e)
}

// flipSign is READ_FLIP_SIGN.
func (d *Decoder) flipSign(v uint32) int32 {
	s := -int32(d.gb.bit())
	return int32(v) ^ s - s
}

func (d *Decoder) bigValue(v, exponent int, linbits uint) int32 {
	if v < 15 {
		return d.flipSign(expvalTable[exponent][v])
	}
	r := l3Unscale(v+d.gb.bitsz(linbits), exponent)
	if d.gb.bit() != 0 {
		r = -r
	}
	return r
}

var quadIdx = [16]int{3, 3, 2, 2, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0}

func (d *Decoder) huffmanDecode(g *granule, endPos2 int) {
	gb := &d.gb
	sb := g.sbHybrid[:]
	endPos := min(endPos2, gb.size-d.extrasize*8)
	s := 0
	for i := 0; i < 3; i++ {
		j := g.regionSize[i]
		if j == 0 {
			continue
		}
		k := g.tableSelect[i]
		l, linbits := huffData[k][0], uint(huffData[k][1])
		if l == 0 {
			clear(sb[s : s+2*j])
			s += 2 * j
			continue
		}
		t := huffVLC[l]
		for ; j > 0; j-- {
			if pos := gb.index; pos >= endPos {
				d.switchBuffer(&pos, &endPos, &endPos2)
				if pos >= endPos {
					break
				}
			}
			y := gb.vlc(t, 7, 3)
			if y == 0 {
				sb[s], sb[s+1] = 0, 0
				s += 2
				continue
			}
			exponent := int(d.exponents[s])
			x := y >> 5
			if y&16 != 0 {
				y &= 15
				sb[s] = d.bigValue(x, exponent, linbits)
				sb[s+1] = d.bigValue(y, exponent, linbits)
			} else {
				y &= 15
				nz := 0
				if y != 0 {
					nz = 1
				}
				sb[s+nz] = d.bigValue(x+y, exponent, linbits)
				sb[s+1-nz] = 0
			}
			s += 2
		}
	}

	quad := quadVLC[g.count1TableSelect]
	qbits := uint(6 - 2*g.count1TableSelect)
	lastPos := 0
	for s <= 572 {
		pos := gb.index
		if pos >= endPos {
			if pos > endPos2 && lastPos != 0 {
				// Some encoders give too short a part2_3_length: go
				// back into the data.
				s -= 4
				gb.skipLong(lastPos - pos)
				break
			}
			d.switchBuffer(&pos, &endPos, &endPos2)
			if pos >= endPos {
				break
			}
		}
		lastPos = pos
		code := gb.vlc(quad, qbits, 1)
		sb[s], sb[s+1], sb[s+2], sb[s+3] = 0, 0, 0, 0
		for code != 0 {
			idx := quadIdx[code]
			p := s + idx
			code ^= 8 >> idx
			sb[p] = d.flipSign(expTable[d.exponents[p]])
		}
		s += 4
	}
	bitsLeft := endPos2 - gb.index
	clear(sb[s:])
	gb.skipLong(bitsLeft)
	i := gb.index
	d.switchBuffer(&i, &endPos, &endPos2)
}

// reorderBlock puts short blocks from bitstream to interleaved order.
func (d *Decoder) reorderBlock(g *granule) {
	if g.blockType != 2 {
		return
	}
	p := 0
	if g.switchPoint != 0 {
		p = 36
		if d.sampleRateIndex == 8 {
			p = 72
		}
	}
	sb, tmp := g.sbHybrid[:], d.tmp[:]
	for i := g.shortStart; i < 13; i++ {
		n := int(bandSizeShort[d.sampleRateIndex][i])
		p1, t := p, 0
		for j := n; j > 0; j-- {
			tmp[t], tmp[t+1], tmp[t+2] = sb[p], sb[p+n], sb[p+2*n]
			t += 3
			p++
		}
		p += 2 * n
		copy(sb[p1:p1+3*n], tmp[:3*n])
	}
}

func msBand(a, b []int32) {
	for j := range a {
		t0, t1 := a[j], b[j]
		a[j] = mull(t0+t1, isqrt2, fracBits)
		b[j] = mull(t0-t1, isqrt2, fracBits)
	}
}

func isBand(a, b []int32, v1, v2 int32) {
	for j := range a {
		t0 := a[j]
		a[j] = mull(t0, v1, fracBits)
		b[j] = mull(t0, v2, fracBits)
	}
}

func nonZero(b []int32) bool {
	for _, v := range b {
		if v != 0 {
			return true
		}
	}
	return false
}

func (d *Decoder) computeStereo(g0, g1 *granule) {
	ms := d.modeExt&modeExtMS != 0
	if d.modeExt&modeExtI == 0 {
		if ms {
			// The 1/sqrt(2) is in the global gain.
			for i := range g0.sbHybrid {
				t0, t1 := g0.sbHybrid[i], g1.sbHybrid[i]
				g0.sbHybrid[i], g1.sbHybrid[i] = t0+t1, t0-t1
			}
		}
		return
	}
	isTab, sfMax := &isTable, 7
	if d.lsf != 0 {
		isTab, sfMax = &isTableLSF[g1.scalefacCompress&1], 16
	}
	t := 576
	var nzShort [3]bool
	k := (13-g1.shortStart)*3 + g1.longEnd - 3
	for i := 12; i >= g1.shortStart; i-- {
		// The last band takes the scale factor before.
		if i != 11 {
			k -= 3
		}
		n := int(bandSizeShort[d.sampleRateIndex][i])
		for l := 2; l >= 0; l-- {
			t -= n
			a, b := g0.sbHybrid[t:t+n], g1.sbHybrid[t:t+n]
			found := nzShort[l]
			if !found && nonZero(b) {
				nzShort[l], found = true, true
			}
			if !found {
				if sf := int(g1.scaleFactors[k+l]); sf < sfMax {
					isBand(a, b, isTab[0][sf], isTab[1][sf])
					continue
				}
			}
			if ms {
				msBand(a, b)
			}
		}
	}
	nz := nzShort[0] || nzShort[1] || nzShort[2]
	for i := g1.longEnd - 1; i >= 0; i-- {
		n := int(bandSizeLong[d.sampleRateIndex][i])
		t -= n
		a, b := g0.sbHybrid[t:t+n], g1.sbHybrid[t:t+n]
		found := nz
		if !found && nonZero(b) {
			nz, found = true, true
		}
		if !found {
			k := min(i, 20)
			if sf := int(g1.scaleFactors[k]); sf < sfMax {
				isBand(a, b, isTab[0][sf], isTab[1][sf])
				continue
			}
		}
		if ms {
			msBand(a, b)
		}
	}
}

func antialias(g *granule) {
	n := sbLimit - 1
	if g.blockType == 2 {
		if g.switchPoint == 0 {
			return
		}
		n = 1
	}
	sb := g.sbHybrid[:]
	for p := 18; p <= 18*n; p += 18 {
		for j := 0; j < 8; j++ {
			c := &csaTable[j]
			t0, t1 := sb[p-1-j], sb[p+j]
			t2 := mulh(t0+t1, int32(c[0]))
			sb[p-1-j] = 4 * (t2 - mulh(t1, int32(c[2])))
			sb[p+j] = 4 * (t2 + mulh(t0, int32(c[3])))
		}
	}
}

// computeIMDCT writes granule g's 18 rows of subband samples to sb.
func (d *Decoder) computeIMDCT(g *granule, sb, mdct []int32) {
	h := g.sbHybrid[:]
	p := 576
	for p >= 36 {
		p -= 6
		if h[p]|h[p+1]|h[p+2]|h[p+3]|h[p+4]|h[p+5] != 0 {
			break
		}
	}
	sblimit := p/18 + 1
	longEnd := sblimit
	if g.blockType == 2 {
		longEnd = 0
		if g.switchPoint != 0 {
			longEnd = 2
		}
	}
	imdct36Blocks(sb, mdct, h, longEnd, g.switchPoint != 0, g.blockType)

	buf := 4*18*(longEnd>>2) + longEnd&3
	next := func(j int) {
		if j&3 != 3 {
			buf++
		} else {
			buf += 4*18 - 3
		}
	}
	var out2 [12]int32
	ptr := 18 * longEnd
	for j := longEnd; j < sblimit; j++ {
		win := &mdctWin[2+4&-(j&1)]
		o := j
		for i := 0; i < 6; i++ {
			sb[o] = mdct[buf+4*i]
			o += sbLimit
		}
		imdct12(&out2, h[ptr:])
		for i := 0; i < 6; i++ {
			sb[o] = mulh(out2[i], win[i]) + mdct[buf+4*(i+6)]
			mdct[buf+4*(i+12)] = mulh(out2[i+6], win[i+6])
			o += sbLimit
		}
		imdct12(&out2, h[ptr+1:])
		for i := 0; i < 6; i++ {
			sb[o] = mulh(out2[i], win[i]) + mdct[buf+4*(i+12)]
			mdct[buf+4*i] = mulh(out2[i+6], win[i+6])
			o += sbLimit
		}
		imdct12(&out2, h[ptr+2:])
		for i := 0; i < 6; i++ {
			mdct[buf+4*i] = mulh(out2[i], win[i]) + mdct[buf+4*i]
			mdct[buf+4*(i+6)] = mulh(out2[i+6], win[i+6])
			mdct[buf+4*(i+12)] = 0
		}
		ptr += 18
		next(j)
	}
	for j := sblimit; j < sbLimit; j++ {
		o := j
		for i := 0; i < 18; i++ {
			sb[o] = mdct[buf+4*i]
			mdct[buf+4*i] = 0
			o += sbLimit
		}
		next(j)
	}
}

// layer3 is mp_decode_layer3: the rows of subband samples it makes, or
// -1.
func (d *Decoder) layer3() int {
	gb := &d.gb
	var granules, mainDataBegin int
	if d.lsf != 0 {
		mainDataBegin = gb.bits(8)
		gb.skip(d.nbChannels)
		granules = 1
	} else {
		mainDataBegin = gb.bits(9)
		if d.nbChannels == 2 {
			gb.skip(3)
		} else {
			gb.skip(5)
		}
		granules = 2
		for ch := 0; ch < d.nbChannels; ch++ {
			d.granules[ch][0].scfsi = 0
			d.granules[ch][1].scfsi = gb.bits(4)
		}
	}

	for gr := 0; gr < granules; gr++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			g := &d.granules[ch][gr]
			g.part23Length = gb.bits(12)
			g.bigValues = gb.bits(9)
			if g.bigValues > 288 {
				return -1
			}
			g.globalGain = gb.bits(8)
			// MS stereo alone folds its 1/sqrt(2) into the gain.
			if d.modeExt&(modeExtMS|modeExtI) == modeExtMS {
				g.globalGain -= 2
			}
			if d.lsf != 0 {
				g.scalefacCompress = gb.bits(9)
			} else {
				g.scalefacCompress = gb.bits(4)
			}
			if gb.bit() != 0 {
				g.blockType = gb.bits(2)
				if g.blockType == 0 {
					return -1
				}
				g.switchPoint = gb.bit()
				for i := 0; i < 2; i++ {
					g.tableSelect[i] = gb.bits(5)
				}
				for i := 0; i < 3; i++ {
					g.subblockGain[i] = gb.bits(3)
				}
				d.initShortRegion(g)
			} else {
				g.blockType, g.switchPoint = 0, 0
				for i := 0; i < 3; i++ {
					g.tableSelect[i] = gb.bits(5)
				}
				ra1 := gb.bits(4)
				ra2 := gb.bits(3)
				d.initLongRegion(g, ra1, ra2)
			}
			regionOffset2Size(g)
			d.computeBandIndexes(g)
			g.preflag = 0
			if d.lsf == 0 {
				g.preflag = gb.bit()
			}
			g.scalefacScale = gb.bit()
			g.count1TableSelect = gb.bit()
		}
	}

	ptr := gb.index >> 3
	d.extrasize = min(max(gb.left()>>3-d.extrasize, 0), max(0, lastBufSize-d.lastBufSize))
	copy(d.lastBuf[d.lastBufSize:], gb.buf[ptr:ptr+d.extrasize])
	d.inGb = *gb
	gb.init(d.lastBuf[:], (d.lastBufSize+d.extrasize)*8)
	d.lastBufSize <<= 3
	gr := 0
	for ; gr < granules && d.lastBufSize>>3 < mainDataBegin; gr++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			g := &d.granules[ch][gr]
			d.lastBufSize += g.part23Length
			clear(g.sbHybrid[:])
			d.computeIMDCT(g, d.sbSamples[ch][18*gr*sbLimit:], d.mdctBuf[ch][:])
		}
	}
	skip := d.lastBufSize - 8*mainDataBegin
	if skip >= gb.size-d.extrasize*8 && d.inGb.ok {
		d.inGb.skipLong(skip - gb.size + d.extrasize*8)
		*gb = d.inGb
		d.inGb.ok = false
		d.extrasize = 0
	} else {
		gb.skipLong(skip)
	}

	for ; gr < granules; gr++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			g := &d.granules[ch][gr]
			pos := gb.index
			if d.lsf == 0 {
				d.scaleFactors1(g, ch)
			} else {
				d.scaleFactorsLSF(g, ch)
			}
			d.exponentsFromScaleFactors(g)
			d.huffmanDecode(g, pos+g.part23Length)
		}
		if d.mode == modeJStereo {
			d.computeStereo(&d.granules[0][gr], &d.granules[1][gr])
		}
		for ch := 0; ch < d.nbChannels; ch++ {
			g := &d.granules[ch][gr]
			d.reorderBlock(g)
			antialias(g)
			d.computeIMDCT(g, d.sbSamples[ch][18*gr*sbLimit:], d.mdctBuf[ch][:])
		}
	}
	return granules * 18
}

func (d *Decoder) readScaleFactors(sf []uint8, n int, slen uint) {
	for i := range sf[:n] {
		sf[i] = uint8(d.gb.bitsz(slen))
	}
}

// scaleFactors1 reads MPEG-1 scale factors.
func (d *Decoder) scaleFactors1(g *granule, ch int) {
	slen1, slen2 := uint(slenTable[0][g.scalefacCompress]), uint(slenTable[1][g.scalefacCompress])
	sf := g.scaleFactors[:]
	if g.blockType == 2 {
		n := 18
		if g.switchPoint != 0 {
			n = 17
		}
		d.readScaleFactors(sf, n, slen1)
		d.readScaleFactors(sf[n:], 18, slen2)
		clear(sf[n+18 : n+21])
		return
	}
	sc := &d.granules[ch][0].scaleFactors
	j := 0
	for k := 0; k < 4; k++ {
		n := 5
		if k == 0 {
			n = 6
		}
		if g.scfsi&(8>>k) == 0 {
			slen := slen2
			if k < 2 {
				slen = slen1
			}
			d.readScaleFactors(sf[j:], n, slen)
		} else {
			copy(sf[j:j+n], sc[j:j+n])
		}
		j += n
	}
	sf[j] = 0
}

// scaleFactorsLSF reads MPEG-2 scale factors.
func (d *Decoder) scaleFactorsLSF(g *granule, ch int) {
	tindex := 0
	if g.blockType == 2 {
		tindex = 1
		if g.switchPoint != 0 {
			tindex = 2
		}
	}
	var slen [4]int
	var tindex2 int
	sf := g.scalefacCompress
	switch {
	case d.modeExt&modeExtI != 0 && ch == 1:
		sf >>= 1
		switch {
		case sf < 180:
			lsfSfExpand(&slen, sf, 6, 6, 0)
			tindex2 = 3
		case sf < 244:
			lsfSfExpand(&slen, sf-180, 4, 4, 0)
			tindex2 = 4
		default:
			lsfSfExpand(&slen, sf-244, 3, 0, 0)
			tindex2 = 5
		}
	case sf < 400:
		lsfSfExpand(&slen, sf, 5, 4, 4)
	case sf < 500:
		lsfSfExpand(&slen, sf-400, 5, 4, 0)
		tindex2 = 1
	default:
		lsfSfExpand(&slen, sf-500, 3, 0, 0)
		tindex2 = 2
		g.preflag = 1
	}
	j := 0
	for k := 0; k < 4; k++ {
		n := int(lsfNsfTable[tindex2][tindex][k])
		d.readScaleFactors(g.scaleFactors[j:], n, uint(slen[k]))
		j += n
	}
	clear(g.scaleFactors[j:])
}
