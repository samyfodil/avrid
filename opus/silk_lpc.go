package opus

import "math"

// silkNLSFCodebook is silk_NLSF_CB_struct.
type silkNLSFCodebook struct {
	nVectors           int
	order              int
	quantStepSizeQ16   int32
	invQuantStepSizeQ6 int32
	cb1NLSFQ8          []uint8
	cb1WghtQ9          []int16
	cb1ICDF            []uint8
	predQ8             []uint8
	ecSel              []uint8
	ecICDF             []uint8
	deltaMinQ15        []int16
}

var silkNLSFCBNBMB = silkNLSFCodebook{
	nVectors:           32,
	order:              10,
	quantStepSizeQ16:   11796, // SILK_FIX_CONST(0.18, 16)
	invQuantStepSizeQ6: 356,   // SILK_FIX_CONST(1.0/0.18, 6)
	cb1NLSFQ8:          silkNLSFCB1NBMBQ8[:],
	cb1WghtQ9:          silkNLSFCB1NBMBWghtQ9[:],
	cb1ICDF:            silkNLSFCB1ICDFNBMB[:],
	predQ8:             silkNLSFPredNBMBQ8[:],
	ecSel:              silkNLSFCB2SelectNBMB[:],
	ecICDF:             silkNLSFCB2ICDFNBMB[:],
	deltaMinQ15:        silkNLSFDeltaMinNBMBQ15[:],
}

var silkNLSFCBWB = silkNLSFCodebook{
	nVectors:           32,
	order:              16,
	quantStepSizeQ16:   9830, // SILK_FIX_CONST(0.15, 16)
	invQuantStepSizeQ6: 427,  // SILK_FIX_CONST(1.0/0.15, 6)
	cb1NLSFQ8:          silkNLSFCB1WBQ8[:],
	cb1WghtQ9:          silkNLSFCB1WBWghtQ9[:],
	cb1ICDF:            silkNLSFCB1ICDFWB[:],
	predQ8:             silkNLSFPredWBQ8[:],
	ecSel:              silkNLSFCB2SelectWB[:],
	ecICDF:             silkNLSFCB2ICDFWB[:],
	deltaMinQ15:        silkNLSFDeltaMinWBQ15[:],
}

// nlsfUnpack is silk_NLSF_unpack: the entropy table offsets and
// predictor of the first-stage vector cb1.
func nlsfUnpack(ecIx []int16, predQ8 []uint8, cb *silkNLSFCodebook, cb1 int) {
	sel := cb.ecSel[cb1*cb.order/2:]
	for i := 0; i < cb.order; i += 2 {
		entry := sel[i/2]
		ecIx[i] = int16(int(entry>>1&7) * (2*nlsfQuantMaxAmplitude + 1))
		predQ8[i] = cb.predQ8[i+int(entry&1)*(cb.order-1)]
		ecIx[i+1] = int16(int(entry>>5&7) * (2*nlsfQuantMaxAmplitude + 1))
		predQ8[i+1] = cb.predQ8[i+int(entry>>4&1)*(cb.order-1)+1]
	}
}

const nlsfQuantMaxAmplitude = 4

// nlsfDecode is silk_NLSF_decode.
func nlsfDecode(nlsfQ15 []int16, indices *[maxLPCOrder + 1]int8, cb *silkNLSFCodebook) {
	var predQ8 [maxLPCOrder]uint8
	var ecIx [maxLPCOrder]int16
	var resQ10 [maxLPCOrder]int16
	cb1 := int(indices[0])
	nlsfUnpack(ecIx[:], predQ8[:], cb, cb1)

	// silk_NLSF_residual_dequant
	outQ10 := int32(0)
	for i := cb.order - 1; i >= 0; i-- {
		predQ10 := smulbb(outQ10, int32(int16(predQ8[i]))) >> 8
		outQ10 = int32(indices[i+1]) << 10
		if outQ10 > 0 {
			outQ10 -= 102 // SILK_FIX_CONST(NLSF_QUANT_LEVEL_ADJ, 10)
		} else if outQ10 < 0 {
			outQ10 += 102
		}
		outQ10 = smlawb(predQ10, outQ10, cb.quantStepSizeQ16)
		resQ10[i] = int16(outQ10)
	}

	el := cb.cb1NLSFQ8[cb1*cb.order:]
	w := cb.cb1WghtQ9[cb1*cb.order:]
	for i := 0; i < cb.order; i++ {
		t := (int32(resQ10[i])<<14)/int32(w[i]) + int32(int16(el[i]))<<7
		nlsfQ15[i] = int16(limit32(t, 0, 32767))
	}
	nlsfStabilize(nlsfQ15[:cb.order], cb.deltaMinQ15)
}

// nlsfStabilize is silk_NLSF_stabilize: NLSFs moved apart by at least
// deltaMin, and from the borders.
func nlsfStabilize(nlsf []int16, deltaMin []int16) {
	l := len(nlsf)
	loops := 0
	for ; loops < 20; loops++ {
		minDiff := int32(nlsf[0]) - int32(deltaMin[0])
		I := 0
		for i := 1; i <= l-1; i++ {
			diff := int32(nlsf[i]) - (int32(nlsf[i-1]) + int32(deltaMin[i]))
			if diff < minDiff {
				minDiff = diff
				I = i
			}
		}
		diff := 1<<15 - (int32(nlsf[l-1]) + int32(deltaMin[l]))
		if diff < minDiff {
			minDiff = diff
			I = l
		}
		if minDiff >= 0 {
			return
		}
		switch I {
		case 0:
			nlsf[0] = deltaMin[0]
		case l:
			nlsf[l-1] = int16(1<<15 - int32(deltaMin[l]))
		default:
			minCenter := int32(0)
			for k := 0; k < I; k++ {
				minCenter += int32(deltaMin[k])
			}
			minCenter += int32(deltaMin[I]) >> 1
			maxCenter := int32(1 << 15)
			for k := l; k > I; k-- {
				maxCenter -= int32(deltaMin[k])
			}
			maxCenter -= int32(deltaMin[I]) >> 1
			center := int16(limit32(rshiftRound(int32(nlsf[I-1])+int32(nlsf[I]), 1), minCenter, maxCenter))
			nlsf[I-1] = center - deltaMin[I]>>1
			nlsf[I] = nlsf[I-1] + deltaMin[I]
		}
	}
	if loops == 20 {
		// silk_insertion_sort_increasing_all_values_int16
		for i := 1; i < l; i++ {
			v := nlsf[i]
			j := i - 1
			for ; j >= 0 && v < nlsf[j]; j-- {
				nlsf[j+1] = nlsf[j]
			}
			nlsf[j+1] = v
		}
		nlsf[0] = max(nlsf[0], deltaMin[0])
		for i := 1; i < l; i++ {
			nlsf[i] = int16(max(int32(nlsf[i]), sat16(int32(nlsf[i-1])+int32(deltaMin[i]))))
		}
		nlsf[l-1] = int16(min(int32(nlsf[l-1]), 1<<15-int32(deltaMin[l])))
		for i := l - 2; i >= 0; i-- {
			nlsf[i] = int16(min(int32(nlsf[i]), int32(nlsf[i+1])-int32(deltaMin[i+1])))
		}
	}
}

const (
	maxLPCOrder = 16
	nlsf2aQA    = 16
)

var (
	nlsf2aOrdering16 = [16]uint8{0, 15, 8, 7, 4, 11, 12, 3, 2, 13, 10, 5, 6, 9, 14, 1}
	nlsf2aOrdering10 = [10]uint8{0, 9, 6, 3, 4, 5, 8, 1, 2, 7}
)

// nlsf2aFindPoly is silk_NLSF2A_find_poly.
func nlsf2aFindPoly(out []int32, cLSF []int32, dd int) {
	out[0] = 1 << nlsf2aQA
	out[1] = -cLSF[0]
	for k := 1; k < dd; k++ {
		ftmp := cLSF[2*k]
		out[k+1] = out[k-1]<<1 - int32(rshiftRound64(int64(ftmp)*int64(out[k]), nlsf2aQA))
		for n := k; n > 1; n-- {
			out[n] += out[n-2] - int32(rshiftRound64(int64(ftmp)*int64(out[n-1]), nlsf2aQA))
		}
		out[1] -= ftmp
	}
}

// nlsf2a is silk_NLSF2A: the Q12 whitening filter of d (10 or 16)
// normalized line spectral frequencies in Q15.
func nlsf2a(aQ12 []int16, nlsf []int16, d int) {
	ordering := nlsf2aOrdering10[:]
	if d == 16 {
		ordering = nlsf2aOrdering16[:]
	}
	var cosLSF [maxLPCOrder]int32
	for k := 0; k < d; k++ {
		fInt := int32(nlsf[k]) >> (15 - 7)
		fFrac := int32(nlsf[k]) - fInt<<(15-7)
		cosVal := silkLSFCosTabQ12[fInt]
		delta := silkLSFCosTabQ12[fInt+1] - cosVal
		cosLSF[ordering[k]] = rshiftRound(cosVal<<8+delta*fFrac, 20-nlsf2aQA)
	}
	dd := d >> 1
	var p, q [maxLPCOrder/2 + 1]int32
	nlsf2aFindPoly(p[:], cosLSF[0:], dd)
	nlsf2aFindPoly(q[:], cosLSF[1:], dd)
	var a32 [maxLPCOrder]int32
	for k := 0; k < dd; k++ {
		ptmp := p[k+1] + p[k]
		qtmp := q[k+1] - q[k]
		a32[k] = -qtmp - ptmp
		a32[d-k-1] = qtmp - ptmp
	}
	lpcFit(aQ12[:d], a32[:d], 12, nlsf2aQA+1)
	for i := 0; lpcInversePredGain(aQ12[:d]) == 0 && i < 16; i++ {
		bwexpander32(a32[:d], 65536-int32(2)<<uint(i))
		for k := 0; k < d; k++ {
			aQ12[k] = int16(rshiftRound(a32[k], nlsf2aQA+1-12))
		}
	}
}

// lpcFit is silk_LPC_fit: aIn in Q qin made to fit in int16 at Q qout.
func lpcFit(aOut []int16, aIn []int32, qout, qin uint) {
	d := len(aIn)
	idx := 0
	i := 0
	for ; i < 10; i++ {
		maxabs := int32(0)
		for k := 0; k < d; k++ {
			if a := abs32(aIn[k]); a > maxabs {
				maxabs = a
				idx = k
			}
		}
		maxabs = rshiftRound(maxabs, qin-qout)
		if maxabs <= math.MaxInt16 {
			break
		}
		maxabs = min(maxabs, 163838)
		chirpQ16 := 65470 - ((maxabs - math.MaxInt16) << 14 / (maxabs * int32(idx+1) >> 2)) // SILK_FIX_CONST(0.999, 16)
		bwexpander32(aIn, chirpQ16)
	}
	if i == 10 {
		for k := 0; k < d; k++ {
			aOut[k] = int16(sat16(rshiftRound(aIn[k], qin-qout)))
			aIn[k] = int32(aOut[k]) << (qin - qout)
		}
		return
	}
	for k := 0; k < d; k++ {
		aOut[k] = int16(rshiftRound(aIn[k], qin-qout))
	}
}

const lpcInvQA = 24

// lpcInversePredGain is silk_LPC_inverse_pred_gain: the inverse
// prediction gain of aQ12 in Q30, or 0 if the filter is unstable.
func lpcInversePredGain(aQ12 []int16) int32 {
	var a [maxLPCOrder]int32
	dc := int32(0)
	for k, v := range aQ12 {
		dc += int32(v)
		a[k] = int32(v) << (lpcInvQA - 12)
	}
	if dc >= 4096 {
		return 0
	}
	return lpcInversePredGainQA(a[:len(aQ12)])
}

// lpcInversePredGainQA is LPC_inverse_pred_gain_QA_c.
func lpcInversePredGainQA(a []int32) int32 {
	const aLimit = 16773022   // SILK_FIX_CONST(0.99975, QA)
	const minInvGain = 107374 // SILK_FIX_CONST(1.0/MAX_PREDICTION_POWER_GAIN, 30)
	invGainQ30 := int32(1 << 30)
	k := len(a) - 1
	for ; k > 0; k-- {
		if a[k] > aLimit || a[k] < -aLimit {
			return 0
		}
		rcQ31 := -(a[k] << (31 - lpcInvQA))
		rcMult1Q30 := 1<<30 - smmul(rcQ31, rcQ31)
		invGainQ30 = smmul(invGainQ30, rcMult1Q30) << 2
		if invGainQ30 < minInvGain {
			return 0
		}
		mult2Q := 32 - clz32(abs32(rcMult1Q30))
		rcMult2 := inverse32VarQ(rcMult1Q30, int(mult2Q)+30)
		for n := 0; n < (k+1)>>1; n++ {
			tmp1 := a[n]
			tmp2 := a[k-n-1]
			t := rshiftRound64(int64(subSat32(tmp1, int32(rshiftRound64(int64(tmp2)*int64(rcQ31), 31))))*int64(rcMult2), uint(mult2Q))
			if t > math.MaxInt32 || t < math.MinInt32 {
				return 0
			}
			a[n] = int32(t)
			t = rshiftRound64(int64(subSat32(tmp2, int32(rshiftRound64(int64(tmp1)*int64(rcQ31), 31))))*int64(rcMult2), uint(mult2Q))
			if t > math.MaxInt32 || t < math.MinInt32 {
				return 0
			}
			a[k-n-1] = int32(t)
		}
	}
	if a[k] > aLimit || a[k] < -aLimit {
		return 0
	}
	rcQ31 := -(a[0] << (31 - lpcInvQA))
	rcMult1Q30 := 1<<30 - smmul(rcQ31, rcQ31)
	invGainQ30 = smmul(invGainQ30, rcMult1Q30) << 2
	if invGainQ30 < minInvGain {
		return 0
	}
	return invGainQ30
}

// bwexpander is silk_bwexpander: the AR filter ar chirped by chirpQ16.
func bwexpander(ar []int16, chirpQ16 int32) {
	d := len(ar)
	chirpMinusOne := chirpQ16 - 65536
	for i := 0; i < d-1; i++ {
		ar[i] = int16(rshiftRound(chirpQ16*int32(ar[i]), 16))
		chirpQ16 += rshiftRound(chirpQ16*chirpMinusOne, 16)
	}
	ar[d-1] = int16(rshiftRound(chirpQ16*int32(ar[d-1]), 16))
}

// bwexpander32 is silk_bwexpander_32.
func bwexpander32(ar []int32, chirpQ16 int32) {
	d := len(ar)
	chirpMinusOne := chirpQ16 - 65536
	for i := 0; i < d-1; i++ {
		ar[i] = smulww(chirpQ16, ar[i])
		chirpQ16 += rshiftRound(chirpQ16*chirpMinusOne, 16)
	}
	ar[d-1] = smulww(chirpQ16, ar[d-1])
}

// lpcAnalysisFilter is silk_LPC_analysis_filter: out[i] is in[i] less
// its prediction from the d samples before it by b, for d <= i <
// len(out); out[:d] is zero.
func lpcAnalysisFilter(out, in []int16, b []int16, d int) {
	n := len(out)
	for ix := d; ix < n; ix++ {
		p := in[ix-d : ix]
		acc := int32(0)
		for j := 0; j < d; j++ {
			acc = smlabb(acc, int32(p[d-1-j]), int32(b[j]))
		}
		acc = int32(in[ix])<<12 - acc
		out[ix] = int16(sat16(rshiftRound(acc, 12)))
	}
	clear(out[:d])
}
