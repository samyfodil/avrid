package opus

import "math"

var (
	plcHarmAttQ15         = [2]int32{32440, 31130}
	plcRandAttenuateVQ15  = [2]int32{31130, 26214}
	plcRandAttenuateUVQ15 = [2]int32{32440, 29491}
)

// plcReset is silk_PLC_Reset.
func (c *silkChannel) plcReset() {
	c.plc.pitchLQ8 = int32(c.frameLength) << (8 - 1)
	c.plc.prevGainQ16 = [2]int32{1 << 16, 1 << 16}
	c.plc.subfrLength = 20
	c.plc.nbSubfr = 2
}

// runPLC is silk_PLC: concealment of a lost frame into frame, or the update
// of the concealment state from a decoded one.
func (c *silkChannel) runPLC(ctl *silkFrameControl, frame []int16, lost bool, sc *silkScratch) {
	if c.fsKHz != c.plc.fsKHz {
		c.plcReset()
		c.plc.fsKHz = c.fsKHz
	}
	if lost {
		c.plcConceal(ctl, frame, sc)
		c.lossCnt++
		return
	}
	c.plcUpdate(ctl)
}

// plcUpdate is silk_PLC_update.
func (c *silkChannel) plcUpdate(ctl *silkFrameControl) {
	p := &c.plc
	c.prevSignalType = int(c.indices.signalType)
	ltpGainQ14 := int32(0)
	if c.indices.signalType == typeVoiced {
		for j := 0; j*c.subfrLength < ctl.pitchL[c.nbSubfr-1]; j++ {
			if j == c.nbSubfr {
				break
			}
			t := int32(0)
			for i := 0; i < ltpOrder; i++ {
				t += int32(ctl.ltpCoefQ14[(c.nbSubfr-1-j)*ltpOrder+i])
			}
			if t > ltpGainQ14 {
				ltpGainQ14 = t
				copy(p.ltpCoefQ14[:], ctl.ltpCoefQ14[(c.nbSubfr-1-j)*ltpOrder:])
				p.pitchLQ8 = int32(ctl.pitchL[c.nbSubfr-1-j]) << 8
			}
		}
		p.ltpCoefQ14 = [ltpOrder]int16{}
		p.ltpCoefQ14[ltpOrder/2] = int16(ltpGainQ14)
		if ltpGainQ14 < 11469 { // V_PITCH_GAIN_START_MIN_Q14
			scaleQ10 := int32(11469<<10) / max(ltpGainQ14, 1)
			for i := range p.ltpCoefQ14 {
				p.ltpCoefQ14[i] = int16(smulbb(int32(p.ltpCoefQ14[i]), scaleQ10) >> 10)
			}
		} else if ltpGainQ14 > 15565 { // V_PITCH_GAIN_START_MAX_Q14
			scaleQ14 := int32(15565<<14) / max(ltpGainQ14, 1)
			for i := range p.ltpCoefQ14 {
				p.ltpCoefQ14[i] = int16(smulbb(int32(p.ltpCoefQ14[i]), scaleQ14) >> 14)
			}
		}
	} else {
		p.pitchLQ8 = int32(c.fsKHz*18) << 8
		p.ltpCoefQ14 = [ltpOrder]int16{}
	}
	copy(p.prevLPCQ12[:c.lpcOrder], ctl.predCoefQ12[1][:c.lpcOrder])
	p.prevLTPScaleQ14 = int16(ctl.ltpScaleQ14)
	p.prevGainQ16[0] = ctl.gainsQ16[c.nbSubfr-2]
	p.prevGainQ16[1] = ctl.gainsQ16[c.nbSubfr-1]
	p.subfrLength = c.subfrLength
	p.nbSubfr = c.nbSubfr
}

// plcEnergy is silk_PLC_energy.
func (c *silkChannel) plcEnergy(prevGainQ10 *[2]int32, sc *silkScratch) (e1 int32, s1 int, e2 int32, s2 int) {
	buf := sc.excBuf[:2*c.subfrLength]
	for k := 0; k < 2; k++ {
		for i := 0; i < c.subfrLength; i++ {
			buf[k*c.subfrLength+i] = int16(sat16(smulww(c.excQ14[i+(k+c.nbSubfr-2)*c.subfrLength], prevGainQ10[k]) >> 8))
		}
	}
	e1, s1 = sumSqrShift(buf[:c.subfrLength])
	e2, s2 = sumSqrShift(buf[c.subfrLength:])
	return
}

// plcConceal is silk_PLC_conceal.
func (c *silkChannel) plcConceal(ctl *silkFrameControl, frame []int16, sc *silkScratch) {
	p := &c.plc
	sLTPQ14 := sc.sLTPQ15[:c.ltpMemLength+c.frameLength]
	sLTP := sc.sLTP[:c.ltpMemLength]
	order := c.lpcOrder

	prevGainQ10 := [2]int32{p.prevGainQ16[0] >> 6, p.prevGainQ16[1] >> 6}
	if c.firstFrameAfterReset {
		p.prevLPCQ12 = [maxLPCOrder]int16{}
	}
	e1, s1, e2, s2 := c.plcEnergy(&prevGainQ10, sc)
	var randBuf []int32
	if e1>>uint(s2) < e2>>uint(s1) {
		randBuf = c.excQ14[max(0, (p.nbSubfr-1)*p.subfrLength-128):]
	} else {
		randBuf = c.excQ14[max(0, p.nbSubfr*p.subfrLength-128):]
	}

	bQ14 := &p.ltpCoefQ14
	randScaleQ14 := p.randScaleQ14
	att := min(1, c.lossCnt)
	harmGainQ15 := plcHarmAttQ15[att]
	randGainQ15 := plcRandAttenuateUVQ15[att]
	if c.prevSignalType == typeVoiced {
		randGainQ15 = plcRandAttenuateVQ15[att]
	}

	bwexpander(p.prevLPCQ12[:order], 64881) // SILK_FIX_CONST(BWE_COEF, 16)
	var aQ12 [maxLPCOrder]int16
	copy(aQ12[:order], p.prevLPCQ12[:order])

	if c.lossCnt == 0 {
		randScaleQ14 = 1 << 14
		if c.prevSignalType == typeVoiced {
			for i := 0; i < ltpOrder; i++ {
				randScaleQ14 -= bQ14[i]
			}
			randScaleQ14 = max(3277, randScaleQ14)
			randScaleQ14 = int16(smulbb(int32(randScaleQ14), int32(p.prevLTPScaleQ14)) >> 14)
		} else {
			invGainQ30 := lpcInversePredGain(p.prevLPCQ12[:order])
			down := min(1<<30>>3, invGainQ30) // LOG2_INV_LPC_GAIN_HIGH_THRES
			down = max(1<<30>>8, down)        // LOG2_INV_LPC_GAIN_LOW_THRES
			down <<= 3
			randGainQ15 = smulwb(down, randGainQ15) >> 14
		}
	}

	seed := p.randSeed
	lag := int(rshiftRound(p.pitchLQ8, 8))
	ltpIdx := c.ltpMemLength

	idx := c.ltpMemLength - lag - order - ltpOrder/2
	lpcAnalysisFilter(sLTP[idx:], c.outBuf[idx:], aQ12[:order], order)
	invGainQ30 := inverse32VarQ(p.prevGainQ16[1], 46)
	invGainQ30 = min(invGainQ30, math.MaxInt32>>1)
	for i := idx + order; i < c.ltpMemLength; i++ {
		sLTPQ14[i] = smulwb(invGainQ30, int32(sLTP[i]))
	}

	for k := 0; k < c.nbSubfr; k++ {
		q := ltpIdx - lag + ltpOrder/2
		for i := 0; i < c.subfrLength; i++ {
			pred := int32(2)
			pred = smlawb(pred, sLTPQ14[q], int32(bQ14[0]))
			pred = smlawb(pred, sLTPQ14[q-1], int32(bQ14[1]))
			pred = smlawb(pred, sLTPQ14[q-2], int32(bQ14[2]))
			pred = smlawb(pred, sLTPQ14[q-3], int32(bQ14[3]))
			pred = smlawb(pred, sLTPQ14[q-4], int32(bQ14[4]))
			q++
			seed = silkRand(seed)
			r := seed >> 25 & 127
			sLTPQ14[ltpIdx] = smlawb(pred, randBuf[r], int32(randScaleQ14)) << 2
			ltpIdx++
		}
		for j := range bQ14 {
			bQ14[j] = int16(smulbb(harmGainQ15, int32(bQ14[j])) >> 15)
		}
		randScaleQ14 = int16(smulbb(int32(randScaleQ14), randGainQ15) >> 15)
		p.pitchLQ8 = smlawb(p.pitchLQ8, p.pitchLQ8, 655) // PITCH_DRIFT_FAC_Q16
		p.pitchLQ8 = min(p.pitchLQ8, int32(18*c.fsKHz)<<8)
		lag = int(rshiftRound(p.pitchLQ8, 8))
	}

	sLPC := sLTPQ14[c.ltpMemLength-maxLPCOrder:]
	copy(sLPC[:maxLPCOrder], c.sLPCQ14Buf[:])
	for i := 0; i < c.frameLength; i++ {
		pred := int32(order >> 1)
		s := sLPC[i : i+maxLPCOrder]
		for j := 0; j < order; j++ {
			pred = smlawb(pred, s[maxLPCOrder-1-j], int32(aQ12[j]))
		}
		sLPC[maxLPCOrder+i] = addSat32(sLPC[maxLPCOrder+i], lshiftSat32(pred, 4))
		frame[i] = int16(sat16(rshiftRound(smulww(sLPC[maxLPCOrder+i], prevGainQ10[1]), 8)))
	}
	copy(c.sLPCQ14Buf[:], sLPC[c.frameLength:c.frameLength+maxLPCOrder])

	p.randSeed = seed
	p.randScaleQ14 = randScaleQ14
	for i := range ctl.pitchL {
		ctl.pitchL[i] = lag
	}
}

// plcGlueFrames is silk_PLC_glue_frames: a decoded frame after lost
// ones faded in from the energy of the concealment.
func (c *silkChannel) plcGlueFrames(frame []int16) {
	p := &c.plc
	if c.lossCnt != 0 {
		p.concEnergy, p.concEnergyShift = sumSqrShift(frame)
		p.lastFrameLost = true
		return
	}
	if p.lastFrameLost {
		energy, shift := sumSqrShift(frame)
		if shift > p.concEnergyShift {
			p.concEnergy >>= uint(shift - p.concEnergyShift)
		} else if shift < p.concEnergyShift {
			energy >>= uint(p.concEnergyShift - shift)
		}
		if energy > p.concEnergy {
			lz := clz32(p.concEnergy) - 1
			p.concEnergy <<= uint(lz)
			energy >>= uint(max(24-lz, 0))
			fracQ24 := p.concEnergy / max(energy, 1)
			gainQ16 := sqrtApprox(fracQ24) << 4
			slopeQ16 := (1<<16 - gainQ16) / int32(len(frame))
			slopeQ16 <<= 2
			for i := range frame {
				frame[i] = int16(smulwb(gainQ16, int32(frame[i])))
				gainQ16 += slopeQ16
				if gainQ16 > 1<<16 {
					break
				}
			}
		}
	}
	p.lastFrameLost = false
}

// cngReset is silk_CNG_Reset.
func (c *silkChannel) cngReset() {
	step := int32(math.MaxInt16) / int32(c.lpcOrder+1)
	acc := int32(0)
	for i := 0; i < c.lpcOrder; i++ {
		acc += step
		c.cng.smthNLSFQ15[i] = int16(acc)
	}
	c.cng.smthGainQ16 = 0
	c.cng.randSeed = 3176576
}

// cngApply is silk_CNG: the comfort noise estimate updated from a
// decoded frame, and added to a lost one.
func (c *silkChannel) cngApply(ctl *silkFrameControl, frame []int16, sc *silkScratch) {
	g := &c.cng
	if c.fsKHz != g.fsKHz {
		c.cngReset()
		g.fsKHz = c.fsKHz
	}
	order := c.lpcOrder
	if c.lossCnt == 0 && c.prevSignalType == typeNoVoiceActivity {
		for i := 0; i < order; i++ {
			g.smthNLSFQ15[i] += int16(smulwb(int32(c.prevNLSFQ15[i])-int32(g.smthNLSFQ15[i]), 16348)) // CNG_NLSF_SMTH_Q16
		}
		maxGain := int32(0)
		subfr := 0
		for i := 0; i < c.nbSubfr; i++ {
			if ctl.gainsQ16[i] > maxGain {
				maxGain = ctl.gainsQ16[i]
				subfr = i
			}
		}
		n := (c.nbSubfr - 1) * c.subfrLength
		copy(g.excBufQ14[c.subfrLength:c.subfrLength+n], g.excBufQ14[:n])
		copy(g.excBufQ14[:c.subfrLength], c.excQ14[subfr*c.subfrLength:])
		for i := 0; i < c.nbSubfr; i++ {
			g.smthGainQ16 += smulwb(ctl.gainsQ16[i]-g.smthGainQ16, 4634) // CNG_GAIN_SMTH_Q16
			if smulww(g.smthGainQ16, 46396) > ctl.gainsQ16[i] {          // CNG_GAIN_SMTH_THRESHOLD_Q16
				g.smthGainQ16 = ctl.gainsQ16[i]
			}
		}
	}

	if c.lossCnt == 0 {
		clear(g.synthState[:order])
		return
	}
	length := len(frame)
	sig := sc.cngSig[:length+maxLPCOrder]
	gainQ16 := smulww(int32(c.plc.randScaleQ14), c.plc.prevGainQ16[1])
	if gainQ16 >= 1<<21 || g.smthGainQ16 > 1<<23 {
		gainQ16 = smultt(gainQ16, gainQ16)
		gainQ16 = smultt(g.smthGainQ16, g.smthGainQ16) - gainQ16<<5
		gainQ16 = sqrtApprox(gainQ16) << 16
	} else {
		gainQ16 = smulww(gainQ16, gainQ16)
		gainQ16 = smulww(g.smthGainQ16, g.smthGainQ16) - gainQ16<<5
		gainQ16 = sqrtApprox(gainQ16) << 8
	}
	gainQ10 := gainQ16 >> 6

	// silk_CNG_exc
	mask := int32(255) // CNG_BUF_MASK_MAX
	for mask > int32(length) {
		mask >>= 1
	}
	seed := g.randSeed
	for i := 0; i < length; i++ {
		seed = silkRand(seed)
		sig[maxLPCOrder+i] = g.excBufQ14[seed>>24&mask]
	}
	g.randSeed = seed

	var aQ12 [maxLPCOrder]int16
	nlsf2a(aQ12[:order], g.smthNLSFQ15[:order], order)
	copy(sig[:maxLPCOrder], g.synthState[:])
	for i := 0; i < length; i++ {
		pred := int32(order >> 1)
		s := sig[i : i+maxLPCOrder]
		for j := 0; j < order; j++ {
			pred = smlawb(pred, s[maxLPCOrder-1-j], int32(aQ12[j]))
		}
		sig[maxLPCOrder+i] = addSat32(sig[maxLPCOrder+i], lshiftSat32(pred, 4))
		frame[i] = int16(sat16(int32(frame[i]) + sat16(rshiftRound(smulww(sig[maxLPCOrder+i], gainQ10), 8))))
	}
	copy(g.synthState[:], sig[length:length+maxLPCOrder])
}
