package opus

// decodeFrame is silk_decode_frame: one 10 or 20 ms frame of the channel
// into out, which holds its frame length, decoded or, when lost,
// concealed. It returns the frame length.
func (c *silkChannel) decodeFrame(rd *rangeDecoder, out []int16, lost, cond int, sc *silkScratch) int {
	l := c.frameLength
	ctl := &sc.ctl
	*ctl = silkFrameControl{}
	if lost == silkDecodeNormal || (lost == silkDecodeLBRR && c.lbrrFlags[c.nFramesDecoded]) {
		pulses := sc.pulses[:]
		c.decodeIndices(rd, c.nFramesDecoded, lost != silkDecodeNormal, cond)
		silkDecodePulses(rd, pulses, int(c.indices.signalType), int(c.indices.quantOffsetType), l)
		c.decodeParameters(ctl, cond)
		c.decodeCore(ctl, out, pulses, sc)
		c.updateOutBuf(out)
		c.runPLC(ctl, out, false, sc)
		c.lossCnt = 0
		c.prevSignalType = int(c.indices.signalType)
		c.firstFrameAfterReset = false
	} else {
		c.runPLC(ctl, out, true, sc)
		c.updateOutBuf(out)
	}
	c.cngApply(ctl, out, sc)
	c.plcGlueFrames(out)
	c.lagPrev = ctl.pitchL[c.nbSubfr-1]
	return l
}

func (c *silkChannel) updateOutBuf(out []int16) {
	mv := c.ltpMemLength - c.frameLength
	copy(c.outBuf[:mv], c.outBuf[c.frameLength:c.frameLength+mv])
	copy(c.outBuf[mv:mv+c.frameLength], out)
}

// decodeIndices is silk_decode_indices: the side information of frame
// frameIndex.
func (c *silkChannel) decodeIndices(rd *rangeDecoder, frameIndex int, decodeLBRR bool, cond int) {
	ind := &c.indices
	var ix int
	if decodeLBRR || c.vadFlags[frameIndex] {
		ix = rd.icdf(silkTypeOffsetVADICDF[:], 8) + 2
	} else {
		ix = rd.icdf(silkTypeOffsetNoVADICDF[:], 8)
	}
	ind.signalType = int8(ix >> 1)
	ind.quantOffsetType = int8(ix & 1)

	if cond == codeConditionally {
		ind.gainsIndices[0] = int8(rd.icdf(silkDeltaGainICDF[:], 8))
	} else {
		ind.gainsIndices[0] = int8(rd.icdf(silkGainICDF[ind.signalType][:], 8) << 3)
		ind.gainsIndices[0] += int8(rd.icdf(silkUniform8ICDF[:], 8))
	}
	for i := 1; i < c.nbSubfr; i++ {
		ind.gainsIndices[i] = int8(rd.icdf(silkDeltaGainICDF[:], 8))
	}

	cb := c.nlsfCB
	ind.nlsfIndices[0] = int8(rd.icdf(cb.cb1ICDF[int(ind.signalType>>1)*cb.nVectors:], 8))
	var ecIx [maxLPCOrder]int16
	var predQ8 [maxLPCOrder]uint8
	nlsfUnpack(ecIx[:], predQ8[:], cb, int(ind.nlsfIndices[0]))
	for i := 0; i < cb.order; i++ {
		ix := rd.icdf(cb.ecICDF[ecIx[i]:], 8)
		if ix == 0 {
			ix -= rd.icdf(silkNLSFExtICDF[:], 8)
		} else if ix == 2*nlsfQuantMaxAmplitude {
			ix += rd.icdf(silkNLSFExtICDF[:], 8)
		}
		ind.nlsfIndices[i+1] = int8(ix - nlsfQuantMaxAmplitude)
	}
	if c.nbSubfr == maxNbSubfr {
		ind.nlsfInterpCoefQ2 = int8(rd.icdf(silkNLSFInterpolationFactorICDF[:], 8))
	} else {
		ind.nlsfInterpCoefQ2 = 4
	}

	if ind.signalType == typeVoiced {
		absolute := true
		if cond == codeConditionally && c.ecPrevSignalType == typeVoiced {
			delta := int16(rd.icdf(silkPitchDeltaICDF[:], 8))
			if delta > 0 {
				ind.lagIndex = c.ecPrevLagIndex + delta - 9
				absolute = false
			}
		}
		if absolute {
			ind.lagIndex = int16(rd.icdf(silkPitchLagICDF[:], 8) * (c.fsKHz >> 1))
			ind.lagIndex += int16(rd.icdf(c.pitchLagLowBitsICDF, 8))
		}
		c.ecPrevLagIndex = ind.lagIndex
		ind.contourIndex = int8(rd.icdf(c.pitchContourICDF, 8))
		ind.perIndex = int8(rd.icdf(silkLTPPerIndexICDF[:], 8))
		gainICDF := silkLTPGainICDF(int(ind.perIndex))
		for k := 0; k < c.nbSubfr; k++ {
			ind.ltpIndex[k] = int8(rd.icdf(gainICDF, 8))
		}
		if cond == codeIndependently {
			ind.ltpScaleIndex = int8(rd.icdf(silkLTPScaleICDF[:], 8))
		} else {
			ind.ltpScaleIndex = 0
		}
	}
	c.ecPrevSignalType = int(ind.signalType)
	ind.seed = int8(rd.icdf(silkUniform4ICDF[:], 8))
}

// silkLTPGainICDF is silk_LTP_gain_iCDF_ptrs.
func silkLTPGainICDF(per int) []uint8 {
	switch per {
	case 0:
		return silkLTPGainICDF0[:]
	case 1:
		return silkLTPGainICDF1[:]
	}
	return silkLTPGainICDF2[:]
}

// silkLTPVQ is silk_LTP_vq_ptrs_Q7.
func silkLTPVQ(per int) []int8 {
	switch per {
	case 0:
		return silkLTPGainVQ0[:]
	case 1:
		return silkLTPGainVQ1[:]
	}
	return silkLTPGainVQ2[:]
}

const (
	shellCodecFrameLength = 16
	silkMaxPulses         = 16
)

// silkDecodePulses is silk_decode_pulses: the excitation pulses of a frame
// of frameLength, into pulses, which holds frameLength rounded up to 16.
func silkDecodePulses(rd *rangeDecoder, pulses []int16, signalType, quantOffsetType, frameLength int) {
	var sumPulses, nLshifts [maxFrameLength / shellCodecFrameLength]int
	rateLevel := rd.icdf(silkRateLevelsICDF[signalType>>1][:], 8)
	iter := frameLength >> 4
	if iter*shellCodecFrameLength < frameLength {
		iter++
	}
	cdf := silkPulsesPerBlockICDF[rateLevel][:]
	for i := 0; i < iter; i++ {
		nLshifts[i] = 0
		sumPulses[i] = rd.icdf(cdf, 8)
		for sumPulses[i] == silkMaxPulses+1 {
			nLshifts[i]++
			t := silkPulsesPerBlockICDF[9][:]
			if nLshifts[i] == 10 {
				t = t[1:]
			}
			sumPulses[i] = rd.icdf(t, 8)
		}
	}
	for i := 0; i < iter; i++ {
		p := pulses[i*shellCodecFrameLength : (i+1)*shellCodecFrameLength]
		if sumPulses[i] > 0 {
			shellDecoder(p, rd, sumPulses[i])
		} else {
			clear(p)
		}
	}
	for i := 0; i < iter; i++ {
		if nLshifts[i] == 0 {
			continue
		}
		p := pulses[i*shellCodecFrameLength : (i+1)*shellCodecFrameLength]
		for k := range p {
			q := int32(p[k])
			for j := 0; j < nLshifts[i]; j++ {
				q = q<<1 + int32(rd.icdf(silkLSBICDF[:], 8))
			}
			p[k] = int16(q)
		}
		sumPulses[i] |= nLshifts[i] << 5
	}
	decodeSigns(rd, pulses, frameLength, signalType, quantOffsetType, sumPulses[:])
}

// decodeSplit is decode_split.
func decodeSplit(rd *rangeDecoder, p int, table []uint8) (int16, int16) {
	if p <= 0 {
		return 0, 0
	}
	c1 := rd.icdf(table[silkShellCodeTableOffsets[p]:], 8)
	return int16(c1), int16(p - c1)
}

// shellDecoder is silk_shell_decoder: 16 pulses that sum to pulses4.
func shellDecoder(out []int16, rd *rangeDecoder, pulses4 int) {
	var p3 [2]int16
	var p2 [4]int16
	var p1 [8]int16
	t0, t1, t2, t3 := silkShellCodeTable0[:], silkShellCodeTable1[:], silkShellCodeTable2[:], silkShellCodeTable3[:]
	p3[0], p3[1] = decodeSplit(rd, pulses4, t3)
	p2[0], p2[1] = decodeSplit(rd, int(p3[0]), t2)
	p1[0], p1[1] = decodeSplit(rd, int(p2[0]), t1)
	out[0], out[1] = decodeSplit(rd, int(p1[0]), t0)
	out[2], out[3] = decodeSplit(rd, int(p1[1]), t0)
	p1[2], p1[3] = decodeSplit(rd, int(p2[1]), t1)
	out[4], out[5] = decodeSplit(rd, int(p1[2]), t0)
	out[6], out[7] = decodeSplit(rd, int(p1[3]), t0)
	p2[2], p2[3] = decodeSplit(rd, int(p3[1]), t2)
	p1[4], p1[5] = decodeSplit(rd, int(p2[2]), t1)
	out[8], out[9] = decodeSplit(rd, int(p1[4]), t0)
	out[10], out[11] = decodeSplit(rd, int(p1[5]), t0)
	p1[6], p1[7] = decodeSplit(rd, int(p2[3]), t1)
	out[12], out[13] = decodeSplit(rd, int(p1[6]), t0)
	out[14], out[15] = decodeSplit(rd, int(p1[7]), t0)
}

// decodeSigns is silk_decode_signs.
func decodeSigns(rd *rangeDecoder, pulses []int16, length, signalType, quantOffsetType int, sumPulses []int) {
	var icdf [2]uint8
	t := silkSignICDF[7*(quantOffsetType+signalType<<1):]
	length = (length + shellCodecFrameLength/2) >> 4
	for i := 0; i < length; i++ {
		p := sumPulses[i]
		if p <= 0 {
			continue
		}
		icdf[0] = t[min(p&0x1f, 6)]
		q := pulses[i*shellCodecFrameLength : (i+1)*shellCodecFrameLength]
		for j := range q {
			if q[j] > 0 {
				q[j] *= int16(rd.icdf(icdf[:], 8)<<1 - 1)
			}
		}
	}
}

// decodeParameters is silk_decode_parameters.
func (c *silkChannel) decodeParameters(ctl *silkFrameControl, cond int) {
	ind := &c.indices
	gainsDequant(&ctl.gainsQ16, &ind.gainsIndices, &c.lastGainIndex, cond == codeConditionally, c.nbSubfr)

	var nlsf, nlsf0 [maxLPCOrder]int16
	nlsfDecode(nlsf[:], &ind.nlsfIndices, c.nlsfCB)
	order := c.lpcOrder
	nlsf2a(ctl.predCoefQ12[1][:order], nlsf[:order], order)
	if c.firstFrameAfterReset {
		ind.nlsfInterpCoefQ2 = 4
	}
	if ind.nlsfInterpCoefQ2 < 4 {
		for i := 0; i < order; i++ {
			nlsf0[i] = c.prevNLSFQ15[i] + int16(int32(ind.nlsfInterpCoefQ2)*(int32(nlsf[i])-int32(c.prevNLSFQ15[i]))>>2)
		}
		nlsf2a(ctl.predCoefQ12[0][:order], nlsf0[:order], order)
	} else {
		copy(ctl.predCoefQ12[0][:order], ctl.predCoefQ12[1][:order])
	}
	copy(c.prevNLSFQ15[:order], nlsf[:order])
	if c.lossCnt != 0 {
		bwexpander(ctl.predCoefQ12[0][:order], 63570) // BWE_AFTER_LOSS_Q16
		bwexpander(ctl.predCoefQ12[1][:order], 63570)
	}

	if ind.signalType == typeVoiced {
		decodePitch(ind.lagIndex, int(ind.contourIndex), ctl.pitchL[:c.nbSubfr], c.fsKHz)
		cbk := silkLTPVQ(int(ind.perIndex))
		for k := 0; k < c.nbSubfr; k++ {
			ix := int(ind.ltpIndex[k])
			for i := 0; i < ltpOrder; i++ {
				ctl.ltpCoefQ14[k*ltpOrder+i] = int16(cbk[ix*ltpOrder+i]) << 7
			}
		}
		ctl.ltpScaleQ14 = silkLTPScalesTableQ14[ind.ltpScaleIndex]
	} else {
		clear(ctl.pitchL[:c.nbSubfr])
		clear(ctl.ltpCoefQ14[:ltpOrder*c.nbSubfr])
		ind.perIndex = 0
		ctl.ltpScaleQ14 = 0
	}
}

// gainsDequant is silk_gains_dequant.
func gainsDequant(gainQ16 *[maxNbSubfr]int32, ind *[maxNbSubfr]int8, prevInd *int8, conditional bool, nbSubfr int) {
	const (
		offset      = (2*128)/6 + 16*128                    // OFFSET
		invScaleQ16 = (65536 * (((88 - 2) * 128) / 6)) / 63 // INV_SCALE_Q16
	)
	for k := 0; k < nbSubfr; k++ {
		prev := int(*prevInd)
		if k == 0 && !conditional {
			prev = max(int(ind[k]), prev-16)
		} else {
			t := int(ind[k]) - 4
			threshold := 2*36 - 64 + prev
			if t > threshold {
				prev += t<<1 - threshold
			} else {
				prev += t
			}
		}
		*prevInd = int8(limitInt(int(int8(prev)), 0, 63))
		gainQ16[k] = log2lin(min(smulwb(invScaleQ16, int32(*prevInd))+offset, 3967))
	}
}

// decodePitch is silk_decode_pitch.
func decodePitch(lagIndex int16, contourIndex int, pitchLags []int, fsKHz int) {
	var cb []int8
	var cbkSize int
	nbSubfr := len(pitchLags)
	if fsKHz == 8 {
		if nbSubfr == maxNbSubfr {
			cb, cbkSize = silkCBLagsStage2[:], 11
		} else {
			cb, cbkSize = silkCBLagsStage210ms[:], 3
		}
	} else {
		if nbSubfr == maxNbSubfr {
			cb, cbkSize = silkCBLagsStage3[:], 34
		} else {
			cb, cbkSize = silkCBLagsStage310ms[:], 12
		}
	}
	minLag := 2 * fsKHz
	maxLag := 18 * fsKHz
	lag := minLag + int(lagIndex)
	for k := range pitchLags {
		pitchLags[k] = limitInt(lag+int(cb[k*cbkSize+contourIndex]), minLag, maxLag)
	}
}

// decodeCore is silk_decode_core: the inverse noise-shaping quantizer,
// LTP and LPC synthesis of a frame into xq.
func (c *silkChannel) decodeCore(ctl *silkFrameControl, xq []int16, pulses []int16, sc *silkScratch) {
	ind := &c.indices
	sLTP := sc.sLTP[:c.ltpMemLength]
	sLTPQ15 := sc.sLTPQ15[:c.ltpMemLength+c.frameLength]
	resQ14 := sc.resQ14[:c.subfrLength]
	sLPCQ14 := sc.sLPCQ14[:c.subfrLength+maxLPCOrder]

	offsetQ10 := silkQuantizationOffsetsQ10[ind.signalType>>1][ind.quantOffsetType]
	interpolate := ind.nlsfInterpCoefQ2 < 1<<2

	seed := int32(ind.seed)
	for i := 0; i < c.frameLength; i++ {
		seed = silkRand(seed)
		e := int32(pulses[i]) << 14
		if e > 0 {
			e -= 80 << 4 // QUANT_LEVEL_ADJUST_Q10
		} else if e < 0 {
			e += 80 << 4
		}
		e += offsetQ10 << 4
		if seed < 0 {
			e = -e
		}
		c.excQ14[i] = e
		seed += int32(pulses[i])
	}

	copy(sLPCQ14[:maxLPCOrder], c.sLPCQ14Buf[:])
	exc := c.excQ14[:]
	out := xq
	ltpIdx := c.ltpMemLength
	order := c.lpcOrder
	lag := 0
	for k := 0; k < c.nbSubfr; k++ {
		res := resQ14
		var aQ12 [maxLPCOrder]int16
		copy(aQ12[:order], ctl.predCoefQ12[k>>1][:order])
		bQ14 := ctl.ltpCoefQ14[k*ltpOrder : (k+1)*ltpOrder]
		signalType := int(ind.signalType)

		gainQ10 := ctl.gainsQ16[k] >> 6
		invGainQ31 := inverse32VarQ(ctl.gainsQ16[k], 47)

		gainAdjQ16 := int32(1 << 16)
		if ctl.gainsQ16[k] != c.prevGainQ16 {
			gainAdjQ16 = div32VarQ(c.prevGainQ16, ctl.gainsQ16[k], 16)
			for i := 0; i < maxLPCOrder; i++ {
				sLPCQ14[i] = smulww(gainAdjQ16, sLPCQ14[i])
			}
		}
		c.prevGainQ16 = ctl.gainsQ16[k]

		if c.lossCnt != 0 && c.prevSignalType == typeVoiced && ind.signalType != typeVoiced && k < maxNbSubfr/2 {
			clear(bQ14)
			bQ14[ltpOrder/2] = 4096 // SILK_FIX_CONST(0.25, 14)
			signalType = typeVoiced
			ctl.pitchL[k] = c.lagPrev
		}

		if signalType == typeVoiced {
			lag = ctl.pitchL[k]
			if k == 0 || (k == 2 && interpolate) {
				start := c.ltpMemLength - lag - order - ltpOrder/2
				if k == 2 {
					copy(c.outBuf[c.ltpMemLength:], xq[:2*c.subfrLength])
				}
				lpcAnalysisFilter(sLTP[start:], c.outBuf[start+k*c.subfrLength:], aQ12[:order], order)
				if k == 0 {
					invGainQ31 = smulwb(invGainQ31, ctl.ltpScaleQ14) << 2
				}
				for i := 0; i < lag+ltpOrder/2; i++ {
					sLTPQ15[ltpIdx-i-1] = smulwb(invGainQ31, int32(sLTP[c.ltpMemLength-i-1]))
				}
			} else if gainAdjQ16 != 1<<16 {
				for i := 0; i < lag+ltpOrder/2; i++ {
					sLTPQ15[ltpIdx-i-1] = smulww(gainAdjQ16, sLTPQ15[ltpIdx-i-1])
				}
			}
		}

		if signalType == typeVoiced {
			p := ltpIdx - lag + ltpOrder/2
			for i := 0; i < c.subfrLength; i++ {
				pred := int32(2)
				pred = smlawb(pred, sLTPQ15[p], int32(bQ14[0]))
				pred = smlawb(pred, sLTPQ15[p-1], int32(bQ14[1]))
				pred = smlawb(pred, sLTPQ15[p-2], int32(bQ14[2]))
				pred = smlawb(pred, sLTPQ15[p-3], int32(bQ14[3]))
				pred = smlawb(pred, sLTPQ15[p-4], int32(bQ14[4]))
				p++
				res[i] = exc[i] + pred<<1
				sLTPQ15[ltpIdx] = res[i] << 1
				ltpIdx++
			}
		} else {
			res = exc[:c.subfrLength]
		}

		for i := 0; i < c.subfrLength; i++ {
			pred := int32(order >> 1)
			s := sLPCQ14[i : i+maxLPCOrder]
			for j := 0; j < order; j++ {
				pred = smlawb(pred, s[maxLPCOrder-1-j], int32(aQ12[j]))
			}
			sLPCQ14[maxLPCOrder+i] = addSat32(res[i], lshiftSat32(pred, 4))
			out[i] = int16(sat16(rshiftRound(smulww(sLPCQ14[maxLPCOrder+i], gainQ10), 8)))
		}
		copy(sLPCQ14[:maxLPCOrder], sLPCQ14[c.subfrLength:c.subfrLength+maxLPCOrder])
		exc = exc[c.subfrLength:]
		out = out[c.subfrLength:]
	}
	copy(c.sLPCQ14Buf[:], sLPCQ14[:maxLPCOrder])
}
