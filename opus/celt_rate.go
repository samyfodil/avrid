package opus

// The CELT mode of Opus: 48 kHz, 960-sample frames, 120-sample overlap.
const (
	nbEBands       = 21
	effEBands      = 21
	shortMdctSize  = 120
	maxLM          = 3
	overlap        = 120
	nbAllocVectors = 11
	maxFineBits    = 8
	fineOffset     = 21
	qthetaOffset   = 4
	qthetaOffsetTP = 16
	logMaxPseudo   = 6
	allocSteps     = 6
)

var pvqURow = [15]int{0, 176, 351, 525, 698, 870, 1041, 1131, 1178, 1207, 1226, 1240, 1248, 1254, 1257}

// pvqU is CELT_PVQ_U_ROW[n][k].
func pvqUAt(n, k int) uint32 { return pvqU[pvqURow[n]+k] }

// pvqUnk is CELT_PVQ_U(n, k).
func pvqUnk(n, k int) uint32 { return pvqUAt(min(n, k), max(n, k)) }

// pvqV is CELT_PVQ_V(n, k), the number of PVQ codewords of n
// dimensions and k pulses.
func pvqV(n, k int) uint32 { return pvqUnk(n, k) + pvqUnk(n, k+1) }

// getPulses is get_pulses.
func getPulses(i int) int {
	if i < 8 {
		return i
	}
	return (8 + i&7) << (i>>3 - 1)
}

// pulseCache is the pulse cache row of a band at LM, as bits2pulses
// takes it.
func pulseCache(band, lm int) []uint8 {
	return cacheBits50[cacheIndex50[(lm+1)*nbEBands+band]:]
}

// bits2pulses is bits2pulses.
func bits2pulses(band, lm, bits int) int {
	cache := pulseCache(band, lm)
	lo, hi := 0, int(cache[0])
	bits--
	for range logMaxPseudo {
		mid := (lo + hi + 1) >> 1
		if int(cache[mid]) >= bits {
			hi = mid
		} else {
			lo = mid
		}
	}
	l := -1
	if lo != 0 {
		l = int(cache[lo])
	}
	if bits-l <= int(cache[hi])-bits {
		return lo
	}
	return hi
}

// pulses2bits is pulses2bits.
func pulses2bits(band, lm, pulses int) int {
	if pulses == 0 {
		return 0
	}
	return int(pulseCache(band, lm)[pulses]) + 1
}

// initCaps is init_caps.
func initCaps(cap *[nbEBands]int, lm, c int) {
	for i := range nbEBands {
		n := int(eband5ms[i+1]-eband5ms[i]) << lm
		cap[i] = (int(cacheCaps50[nbEBands*(2*lm+c-1)+i]) + 64) * c * n >> 2
	}
}

// udiv is celt_udiv on the 32-bit values C converts its operands to.
func udiv(n, d int) int { return int(int32(uint32(int32(n)) / uint32(int32(d)))) }

// alloc is what clt_compute_allocation decides for a frame.
type alloc struct {
	pulses, ebits, finePriority [nbEBands]int
	intensity, dualStereo       int
	balance                     int
	codedBands                  int
	bits1, bits2, thresh, trim  [nbEBands]int
}

// computeAllocation is clt_compute_allocation, decoding the skip,
// intensity and dual stereo decisions from rd.
func (a *alloc) compute(start, end int, offsets, cap *[nbEBands]int, allocTrim, total, c, lm int, rd *rangeDecoder) int {
	total = max(total, 0)
	skipStart := start
	skipRsv := 0
	if total >= 1<<bitRes {
		skipRsv = 1 << bitRes
	}
	total -= skipRsv
	intensityRsv, dualRsv := 0, 0
	if c == 2 {
		intensityRsv = int(log2FracTable[end-start])
		if intensityRsv > total {
			intensityRsv = 0
		} else {
			total -= intensityRsv
			if total >= 1<<bitRes {
				dualRsv = 1 << bitRes
			}
			total -= dualRsv
		}
	}
	bits1, bits2, thresh, trim := &a.bits1, &a.bits2, &a.thresh, &a.trim
	for j := start; j < end; j++ {
		n := int(eband5ms[j+1] - eband5ms[j])
		thresh[j] = max(c<<bitRes, (3*n<<lm<<bitRes)>>4)
		trim[j] = c * n * (allocTrim - 5 - lm) * (end - j - 1) * (1 << (lm + bitRes)) >> 6
		if n<<lm == 1 {
			trim[j] -= c << bitRes
		}
	}
	lo, hi := 1, nbAllocVectors-1
	for {
		done := false
		psum := 0
		mid := (lo + hi) >> 1
		for j := end - 1; j >= start; j-- {
			n := int(eband5ms[j+1] - eband5ms[j])
			b := c * n * int(bandAllocation[mid*nbEBands+j]) << lm >> 2
			if b > 0 {
				b = max(0, b+trim[j])
			}
			b += offsets[j]
			if b >= thresh[j] || done {
				done = true
				psum += min(b, cap[j])
			} else if b >= c<<bitRes {
				psum += c << bitRes
			}
		}
		if psum > total {
			hi = mid - 1
		} else {
			lo = mid + 1
		}
		if lo > hi {
			break
		}
	}
	hi = lo
	lo--
	for j := start; j < end; j++ {
		n := int(eband5ms[j+1] - eband5ms[j])
		b1 := c * n * int(bandAllocation[lo*nbEBands+j]) << lm >> 2
		var b2 int
		if hi >= nbAllocVectors {
			b2 = cap[j]
		} else {
			b2 = c * n * int(bandAllocation[hi*nbEBands+j]) << lm >> 2
		}
		if b1 > 0 {
			b1 = max(0, b1+trim[j])
		}
		if b2 > 0 {
			b2 = max(0, b2+trim[j])
		}
		if lo > 0 {
			b1 += offsets[j]
		}
		b2 += offsets[j]
		if offsets[j] > 0 {
			skipStart = j
		}
		bits1[j] = b1
		bits2[j] = max(0, b2-b1)
	}
	return a.interp(start, end, skipStart, cap, total, skipRsv, intensityRsv, dualRsv, c, lm, rd)
}

// interp is interp_bits2pulses.
func (a *alloc) interp(start, end, skipStart int, cap *[nbEBands]int, total, skipRsv, intensityRsv, dualRsv, c, lm int, rd *rangeDecoder) int {
	bits1, bits2, thresh := &a.bits1, &a.bits2, &a.thresh
	bits, ebits, fine := &a.pulses, &a.ebits, &a.finePriority
	allocFloor := c << bitRes
	stereo := 0
	if c > 1 {
		stereo = 1
	}
	logM := lm << bitRes
	lo, hi := 0, 1<<allocSteps
	for range allocSteps {
		mid := (lo + hi) >> 1
		psum := 0
		done := false
		for j := end - 1; j >= start; j-- {
			tmp := bits1[j] + (mid * bits2[j] >> allocSteps)
			if tmp >= thresh[j] || done {
				done = true
				psum += min(tmp, cap[j])
			} else if tmp >= allocFloor {
				psum += allocFloor
			}
		}
		if psum > total {
			hi = mid
		} else {
			lo = mid
		}
	}
	psum := 0
	done := false
	for j := end - 1; j >= start; j-- {
		tmp := bits1[j] + (lo * bits2[j] >> allocSteps)
		if tmp < thresh[j] && !done {
			if tmp >= allocFloor {
				tmp = allocFloor
			} else {
				tmp = 0
			}
		} else {
			done = true
		}
		tmp = min(tmp, cap[j])
		bits[j] = tmp
		psum += tmp
	}
	codedBands := end
	for ; ; codedBands-- {
		j := codedBands - 1
		if j <= skipStart {
			total += skipRsv
			break
		}
		// C's 32-bit arithmetic, which wraps on a negative left.
		left := int32(total - psum)
		percoeff := int32(uint32(left) / uint32(eband5ms[codedBands]-eband5ms[start]))
		left -= int32(eband5ms[codedBands]-eband5ms[start]) * percoeff
		rem := max(left-int32(eband5ms[j]-eband5ms[start]), 0)
		bandWidth := int32(eband5ms[codedBands] - eband5ms[j])
		bandBits := int(int32(bits[j]) + percoeff*bandWidth + rem)
		if bandBits >= max(thresh[j], allocFloor+(1<<bitRes)) {
			if rd.bitLogp(1) {
				break
			}
			psum += 1 << bitRes
			bandBits -= 1 << bitRes
		}
		psum -= bits[j] + intensityRsv
		if intensityRsv > 0 {
			intensityRsv = int(log2FracTable[j-start])
		}
		psum += intensityRsv
		if bandBits >= allocFloor {
			psum += allocFloor
			bits[j] = allocFloor
		} else {
			bits[j] = 0
		}
	}
	if intensityRsv > 0 {
		a.intensity = start + int(rd.uint(uint32(codedBands+1-start)))
	} else {
		a.intensity = 0
	}
	if a.intensity <= start {
		total += dualRsv
		dualRsv = 0
	}
	if dualRsv > 0 {
		a.dualStereo = b2i(rd.bitLogp(1))
	} else {
		a.dualStereo = 0
	}
	left := int32(total - psum)
	percoeff := int32(uint32(left) / uint32(eband5ms[codedBands]-eband5ms[start]))
	left -= int32(eband5ms[codedBands]-eband5ms[start]) * percoeff
	for j := start; j < codedBands; j++ {
		bits[j] = int(int32(bits[j]) + percoeff*int32(eband5ms[j+1]-eband5ms[j]))
	}
	for j := start; j < codedBands; j++ {
		tmp := min(left, int32(eband5ms[j+1]-eband5ms[j]))
		bits[j] += int(tmp)
		left -= tmp
	}
	balance := 0
	j := start
	for ; j < codedBands; j++ {
		n0 := int(eband5ms[j+1] - eband5ms[j])
		n := n0 << lm
		bit := bits[j] + balance
		var excess int
		if n > 1 {
			excess = max(bit-cap[j], 0)
			bits[j] = bit - excess
			den := c * n
			if c == 2 && n > 2 && a.dualStereo == 0 && j < a.intensity {
				den++
			}
			nclogn := den * (int(logN400[j]) + logM)
			offset := nclogn>>1 - den*fineOffset
			if n == 2 {
				offset += den << bitRes >> 2
			}
			if bits[j]+offset < den*2<<bitRes {
				offset += nclogn >> 2
			} else if bits[j]+offset < den*3<<bitRes {
				offset += nclogn >> 3
			}
			ebits[j] = max(0, bits[j]+offset+(den<<(bitRes-1)))
			ebits[j] = udiv(ebits[j], den) >> bitRes
			if c*ebits[j] > bits[j]>>bitRes {
				ebits[j] = bits[j] >> stereo >> bitRes
			}
			ebits[j] = min(ebits[j], maxFineBits)
			fine[j] = b2i(ebits[j]*(den<<bitRes) >= bits[j]+offset)
			bits[j] -= c * ebits[j] << bitRes
		} else {
			excess = max(0, bit-(c<<bitRes))
			bits[j] = bit - excess
			ebits[j] = 0
			fine[j] = 1
		}
		if excess > 0 {
			extraFine := min(excess>>(stereo+bitRes), maxFineBits-ebits[j])
			ebits[j] += extraFine
			extraBits := extraFine * c << bitRes
			fine[j] = b2i(extraBits >= excess-balance)
			excess -= extraBits
		}
		balance = excess
	}
	a.balance = balance
	for ; j < end; j++ {
		ebits[j] = bits[j] >> stereo >> bitRes
		bits[j] = 0
		fine[j] = b2i(ebits[j] < 1)
	}
	a.codedBands = codedBands
	return codedBands
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
