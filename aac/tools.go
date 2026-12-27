package aac

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// applyMS is apply_mid_side_stereo.
func applyMS(e *element) {
	s := &e.ch[0].ics
	off := s.swbOffset
	c0, c1 := e.ch[0].coeffs[:], e.ch[1].coeffs[:]
	base := 0
	for g := 0; g < s.numWindowGroups; g++ {
		for sfb := 0; sfb < e.maxSFBSte; sfb++ {
			idx := g*e.maxSFBSte + sfb
			if e.msMask[idx] && e.ch[0].bandType[idx] < noiseBT && e.ch[1].bandType[idx] < noiseBT {
				a, b := int(off[sfb]), int(off[sfb+1])
				for w := 0; w < s.groupLen[g]; w++ {
					o := base + w*128
					butterflies(c0[o+a:o+b], c1[o+a:o+b])
				}
			}
		}
		base += s.groupLen[g] * 128
	}
}

// applyIS is apply_intensity_stereo.
func applyIS(e *element, msPresent int) {
	s := &e.ch[1].ics
	ch1 := &e.ch[1]
	off := s.swbOffset
	c0, c1 := e.ch[0].coeffs[:], ch1.coeffs[:]
	base := 0
	for g := 0; g < s.numWindowGroups; g++ {
		for sfb := 0; sfb < s.maxSFB; sfb++ {
			idx := g*s.maxSFB + sfb
			bt := ch1.bandType[idx]
			if bt != intensityBT && bt != intensityBT2 {
				continue
			}
			c := -1 + 2*(int(bt)-14)
			if msPresent != 0 && e.msMask[idx] {
				c = -c
			}
			scale := float32(c) * ch1.sf[idx]
			a, b := int(off[sfb]), int(off[sfb+1])
			for w := 0; w < s.groupLen[g]; w++ {
				o := base + w*128
				vectorFmulScalar(c1[o+a:o+b], c0[o+a:o+b], scale)
			}
		}
		base += s.groupLen[g] * 128
	}
}

// applyTNS is apply_tns, decode false for LTP's forward filter.
func applyTNS(coef []float32, t *tnsData, s *ics, decode bool) {
	mmm := min(s.tnsMaxBands, s.maxSFB)
	if mmm == 0 {
		return
	}
	var lpc [20]float32
	var tmp [21]float32
	for w := 0; w < s.numWindows; w++ {
		bottom := s.numSWB
		for f := 0; f < t.nFilt[w]; f++ {
			top := bottom
			bottom = max(0, top-t.length[w][f])
			order := t.order[w][f]
			if order == 0 {
				continue
			}
			lpcCoefs(t.coef[w][f][:order], lpc[:order])
			start := int(s.swbOffset[min(bottom, mmm)])
			end := int(s.swbOffset[min(top, mmm)])
			size := end - start
			if size <= 0 {
				continue
			}
			inc := 1
			if t.direction[w][f] {
				inc = -1
				start = end - 1
			}
			start += w * 128
			if decode {
				for m := 0; m < size; m, start = m+1, start+inc {
					for i := 1; i <= min(m, order); i++ {
						coef[start] -= float32(coef[start-i*inc] * lpc[i-1])
					}
				}
			} else {
				for m := 0; m < size; m, start = m+1, start+inc {
					tmp[0] = coef[start]
					for i := 1; i <= min(m, order); i++ {
						coef[start] += float32(tmp[i] * lpc[i-1])
					}
					for i := order; i > 0; i-- {
						tmp[i] = tmp[i-1]
					}
				}
			}
		}
	}
}

// lpcCoefs is compute_lpc_coefs on reflection coefficients, unnormalized,
// in place.
func lpcCoefs(refl, lpc []float32) {
	for i := range refl {
		r := -refl[i]
		lpc[i] = r
		for j := 0; j < (i+1)>>1; j++ {
			f, b := lpc[j], lpc[i-1-j]
			lpc[j] = f + float32(r*b)
			lpc[i-1-j] = b + float32(r*f)
		}
	}
}

func flt16Round(x float32) float32 {
	return math.Float32frombits((math.Float32bits(x) + 0x8000) & 0xffff0000)
}

// flt16Even keeps FFmpeg's flt16_even, which rounds on bit 0, not 16.
func flt16Even(x float32) float32 {
	i := math.Float32bits(x)
	return math.Float32frombits((i + 0x7fff + i&1) & 0xffff0000)
}

func flt16Trunc(x float32) float32 {
	return math.Float32frombits(math.Float32bits(x) & 0xffff0000)
}

// predict is the AAC Main backward-adaptive predictor of one bin
// (predict in aacdec_float_prediction.h).
func predict(ps *predictorState, coef *float32, output bool) {
	const a, alpha = float32(0.953125), float32(0.90625)
	r0, r1 := ps.r0, ps.r1
	cor0, cor1 := ps.cor0, ps.cor1
	var0, var1 := ps.var0, ps.var1
	var k1, k2 float32
	if var0 > 1 {
		k1 = cor0 * flt16Even(a/var0)
	}
	if var1 > 1 {
		k2 = cor1 * flt16Even(a/var1)
	}
	pv := flt16Round(float32(k1*r0) + float32(k2*r1))
	if output {
		*coef += pv
	}
	e0 := *coef
	e1 := e0 - float32(k1*r0)
	ps.cor1 = flt16Trunc(float32(alpha*cor1) + float32(r1*e1))
	ps.var1 = flt16Trunc(float32(alpha*var1) + float32(0.5*(float32(r1*r1)+float32(e1*e1))))
	ps.cor0 = flt16Trunc(float32(alpha*cor0) + float32(r0*e0))
	ps.var0 = flt16Trunc(float32(alpha*var0) + float32(0.5*(float32(r0*r0)+float32(e0*e0))))
	ps.r1 = flt16Trunc(a * (r0 - float32(k1*e0)))
	ps.r0 = flt16Trunc(a * e0)
}

func resetPredictors(p []predictorState) {
	for i := range p {
		p[i] = predictorState{var0: 1, var1: 1}
	}
}

// applyPrediction is apply_prediction.
func (d *Decoder) applyPrediction(c *channel) {
	if c.pred == nil {
		c.pred = new([672]predictorState)
	}
	s := &c.ics
	if !s.predictorInit {
		resetPredictors(c.pred[:])
		s.predictorInit = true
	}
	if s.windowSequence[0] == eightShort {
		resetPredictors(c.pred[:])
		return
	}
	for sfb := 0; sfb < int(predSFBMax[d.oc[1].m4ac.samplingIndex]); sfb++ {
		for k := int(s.swbOffset[sfb]); k < int(s.swbOffset[sfb+1]); k++ {
			predict(&c.pred[k], &c.coeffs[k], s.predictorPresent && s.predictionUsed[sfb])
		}
	}
	if s.predictorReset != 0 {
		for i := s.predictorReset - 1; i < len(c.pred); i += 30 {
			c.pred[i] = predictorState{var0: 1, var1: 1}
		}
	}
}

// ltpWindows is the long and short windows of ics's current or previous
// window shape.
func ltpWindows(kb bool) (long, short []float32) {
	if kb {
		return kbd1024, kbd128
	}
	return sine1024, sine128
}

// applyLTP is apply_ltp: the prediction from the past output, windowed,
// transformed and filtered, added to the bands it is used in.
func (d *Decoder) applyLTP(c *channel) {
	l := &c.ics.ltp
	s := &c.ics
	if s.windowSequence[0] == eightShort {
		return
	}
	pred := c.output[:2048]
	n := 2048
	if l.lag < 1024 {
		n = l.lag + 1024
	}
	for i := 0; i < n; i++ {
		pred[i] = c.ltpState[i+2048-l.lag] * l.coef
	}
	clear(pred[n:])
	lw, sw := ltpWindows(s.useKBWindow[0])
	lwp, swp := ltpWindows(s.useKBWindow[1])
	if s.windowSequence[0] != longStop {
		vectorFmul(pred[:1024], pred[:1024], lwp)
	} else {
		clear(pred[:448])
		vectorFmul(pred[448:576], pred[448:576], swp)
	}
	if s.windowSequence[0] != longStart {
		vectorFmulReverse(pred[1024:], pred[1024:], lw)
	} else {
		vectorFmulReverse(pred[1024+448:1024+576], pred[1024+448:1024+576], sw)
		clear(pred[1024+576:])
	}
	freq := d.bufMDCT[:1024]
	d.mdctLTP.transform(freq, pred)
	if c.tns.present {
		applyTNS(freq, &c.tns, s, false)
	}
	for sfb := 0; sfb < min(s.maxSFB, maxLTPLongSFB); sfb++ {
		if l.used[sfb] {
			for i := int(s.swbOffset[sfb]); i < int(s.swbOffset[sfb+1]); i++ {
				c.coeffs[i] += freq[i]
			}
		}
	}
}

// updateLTP is update_ltp: the frame's output and the aliased half of the
// next one into the LTP history.
func (d *Decoder) updateLTP(c *channel) {
	s := &c.ics
	saved := c.saved[:]
	sl := c.coeffs[:]
	buf := d.bufMDCT[:]
	lw, sw := ltpWindows(s.useKBWindow[0])
	switch s.windowSequence[0] {
	case eightShort:
		copy(sl[:512], saved[:512])
		clear(sl[576:1024])
		vectorFmulReverse(sl[448:512], buf[960:1024], sw[64:128])
		for i := 0; i < 64; i++ {
			sl[i+512] = buf[1023-i] * sw[63-i]
		}
	case longStart:
		copy(sl[:448], buf[512:960])
		clear(sl[576:1024])
		vectorFmulReverse(sl[448:512], buf[960:1024], sw[64:128])
		for i := 0; i < 64; i++ {
			sl[i+512] = buf[1023-i] * sw[63-i]
		}
	default:
		vectorFmulReverse(sl[:512], buf[512:1024], lw[512:1024])
		for i := 0; i < 512; i++ {
			sl[i+512] = buf[1023-i] * lw[511-i]
		}
	}
	copy(c.ltpState[:1024], c.ltpState[1024:2048])
	copy(c.ltpState[1024:2048], c.output[:1024])
	copy(c.ltpState[2048:], sl[:1024])
}

// applyDependentCoupling is apply_dependent_coupling.
func (d *Decoder) applyDependentCoupling(target *channel, cce *element, index int) {
	if d.oc[1].m4ac.objectType == aotLTP {
		return
	}
	s := &cce.ch[0].ics
	off := s.swbOffset
	dst, src := target.coeffs[:], cce.ch[0].coeffs[:]
	base, idx := 0, 0
	for g := 0; g < s.numWindowGroups; g++ {
		for i := 0; i < s.maxSFB; i, idx = i+1, idx+1 {
			if cce.ch[0].bandType[idx] == zeroBT {
				continue
			}
			gain := cce.coup.gain[index][idx]
			for w := 0; w < s.groupLen[g]; w++ {
				o := base + w*128
				for k := int(off[i]); k < int(off[i+1]); k++ {
					dst[o+k] += float32(gain * src[o+k])
				}
			}
		}
		base += s.groupLen[g] * 128
	}
}

// applyIndependentCoupling is apply_independent_coupling.
func (d *Decoder) applyIndependentCoupling(target *channel, cce *element, index int) {
	n := 1024
	if d.oc[1].m4ac.sbr == 1 {
		n = 2048
	}
	vectorFmacScalar(target.output[:n], cce.ch[0].output[:n], cce.coup.gain[index][0])
}

// Coupling points.
const (
	beforeTNS = iota
	betweenTNSAndIMDCT
	_
	afterIMDCT
)

var cceScale = [4]float32{1.09050773266525765921, 1.18920711500272106672, math.Sqrt2, 2}

// cceGain is GET_GAIN, glibc's powf.
func cceGain(scale float32, g int) float32 {
	return kern.Powf(scale, float32(-g))
}

// decodeCCE is decode_cce.
func (d *Decoder) decodeCCE(r *bitReader, e *element) error {
	c := &e.ch[0]
	cp := &e.coup
	numGain := 0
	cp.point = 2 * int(r.bit())
	cp.numCoupled = int(r.bits(3))
	for i := 0; i <= cp.numCoupled; i++ {
		numGain++
		if r.flag() {
			cp.typ[i] = typeCPE
		} else {
			cp.typ[i] = typeSCE
		}
		cp.idSelect[i] = int(r.bits(4))
		if cp.typ[i] == typeCPE {
			cp.chSelect[i] = int(r.bits(2))
			if cp.chSelect[i] == 3 {
				numGain++
			}
		} else {
			cp.chSelect[i] = 2
		}
	}
	if r.flag() || cp.point>>1 != 0 {
		cp.point++
	}
	sign := r.flag()
	scale := cceScale[r.bits(2)]
	if err := d.decodeICS(c, r, false); err != nil {
		return err
	}
	for i := 0; i < numGain; i++ {
		idx := 0
		cge := true
		gain := 0
		cache := float32(1)
		if i != 0 {
			if cp.point != afterIMDCT {
				cge = r.flag()
			}
			if cge {
				gain = scalefactorVLC.decode(r) - 60
			}
			cache = cceGain(scale, gain)
		}
		if cp.point == afterIMDCT {
			cp.gain[i][0] = cache
			continue
		}
		for g := 0; g < c.ics.numWindowGroups; g++ {
			for sfb := 0; sfb < c.ics.maxSFB; sfb, idx = sfb+1, idx+1 {
				if c.bandType[idx] == zeroBT {
					continue
				}
				if !cge {
					if t := scalefactorVLC.decode(r) - 60; t != 0 {
						s := float32(1)
						gain += t
						t = gain
						if sign {
							s -= float32(2 * (t & 1))
							t >>= 1
						}
						cache = cceGain(scale, t) * s
					}
				}
				cp.gain[i][idx] = cache
			}
		}
	}
	return nil
}
