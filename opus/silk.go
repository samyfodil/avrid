package opus

// silk_Decode's error codes.
const (
	silkDecInvalidSamplingFrequency = -200
	silkDecPayloadError             = -202
	silkDecInvalidFrameSize         = -203
)

// silk_Decode's lostFlag.
const (
	silkDecodeNormal = 0
	silkPacketLost   = 1
	silkDecodeLBRR   = 2
)

const (
	maxFramesPerPacket = 3
	maxNbSubfr         = 4
	maxFrameLength     = 320
	maxSubFrameLength  = 80
	ltpOrder           = 5

	typeNoVoiceActivity = 0
	typeUnvoiced        = 1
	typeVoiced          = 2

	codeIndependently             = 0
	codeIndependentlyNoLTPScaling = 1
	codeConditionally             = 2
)

// silkControl is silk_DecControlStruct.
type silkControl struct {
	channelsAPI, channelsInternal int
	apiRate, internalRate         int
	payloadMs                     int
	prevPitchLag                  int
}

// silkIndices is SideInfoIndices.
type silkIndices struct {
	gainsIndices     [maxNbSubfr]int8
	ltpIndex         [maxNbSubfr]int8
	nlsfIndices      [maxLPCOrder + 1]int8
	lagIndex         int16
	contourIndex     int8
	signalType       int8
	quantOffsetType  int8
	nlsfInterpCoefQ2 int8
	perIndex         int8
	ltpScaleIndex    int8
	seed             int8
}

// silkPLCState is silk_PLC_struct.
type silkPLCState struct {
	pitchLQ8        int32
	ltpCoefQ14      [ltpOrder]int16
	prevLPCQ12      [maxLPCOrder]int16
	lastFrameLost   bool
	randSeed        int32
	randScaleQ14    int16
	concEnergy      int32
	concEnergyShift int
	prevLTPScaleQ14 int16
	prevGainQ16     [2]int32
	fsKHz           int
	nbSubfr         int
	subfrLength     int
}

// silkCNGState is silk_CNG_struct.
type silkCNGState struct {
	excBufQ14   [maxFrameLength]int32
	smthNLSFQ15 [maxLPCOrder]int16
	synthState  [maxLPCOrder]int32
	smthGainQ16 int32
	randSeed    int32
	fsKHz       int
}

// silkChannel is silk_decoder_state, one channel's decoder.
type silkChannel struct {
	prevGainQ16          int32
	excQ14               [maxFrameLength]int32
	sLPCQ14Buf           [maxLPCOrder]int32
	outBuf               [maxFrameLength + 2*maxSubFrameLength]int16
	lagPrev              int
	lastGainIndex        int8
	fsKHz                int
	fsAPIHz              int
	nbSubfr              int
	frameLength          int
	subfrLength          int
	ltpMemLength         int
	lpcOrder             int
	prevNLSFQ15          [maxLPCOrder]int16
	firstFrameAfterReset bool
	pitchLagLowBitsICDF  []uint8
	pitchContourICDF     []uint8
	nFramesDecoded       int
	nFramesPerPacket     int
	ecPrevSignalType     int
	ecPrevLagIndex       int16
	vadFlags             [maxFramesPerPacket]bool
	lbrrFlag             bool
	lbrrFlags            [maxFramesPerPacket]bool
	resampler            silkResampler
	nlsfCB               *silkNLSFCodebook
	indices              silkIndices
	cng                  silkCNGState
	lossCnt              int
	prevSignalType       int
	plc                  silkPLCState
}

// silkFrameControl is silk_decoder_control.
type silkFrameControl struct {
	pitchL      [maxNbSubfr]int
	gainsQ16    [maxNbSubfr]int32
	predCoefQ12 [2][maxLPCOrder]int16
	ltpCoefQ14  [ltpOrder * maxNbSubfr]int16
	ltpScaleQ14 int32
}

// silkStereoState is stereo_dec_state.
type silkStereoState struct {
	predPrevQ13 [2]int16
	sMid        [2]int16
	sSide       [2]int16
}

// silkScratch holds the work buffers libopus takes from the stack.
type silkScratch struct {
	ctl     silkFrameControl
	pulses  [maxFrameLength]int16
	out1    [2][maxFrameLength + 2]int16
	out2    [3 * maxFrameLength]int16
	sLTP    [maxFrameLength]int16
	sLTPQ15 [2 * maxFrameLength]int32
	resQ14  [maxSubFrameLength]int32
	sLPCQ14 [maxSubFrameLength + maxLPCOrder]int32
	excBuf  [2 * maxSubFrameLength]int16
	cngSig  [maxFrameLength + maxLPCOrder]int32
	resIIR  [2*resamplerMaxBatch + resamplerOrderFIR12]int16
	resDown [resamplerMaxBatch + resamplerMaxFIROrder]int32
}

// silkDecoder is libopus's silk_decoder: the SILK decoder of both
// channels.
type silkDecoder struct {
	channels             [2]silkChannel
	stereo               silkStereoState
	nChannelsAPI         int
	nChannelsInternal    int
	prevDecodeOnlyMiddle bool
	scratch              silkScratch
}

// init is silk_InitDecoder, on a decoder as opus_decoder_init leaves it.
func (s *silkDecoder) init() {
	s.nChannelsAPI = 0
	s.nChannelsInternal = 0
	s.reset()
}

// reset is silk_ResetDecoder.
func (s *silkDecoder) reset() {
	for n := range s.channels {
		s.channels[n].init()
	}
	s.stereo = silkStereoState{}
	s.prevDecodeOnlyMiddle = false
}

// init is silk_init_decoder, and silk_reset_decoder, which clears the
// same state when the decoder has no OSCE.
func (c *silkChannel) init() {
	*c = silkChannel{}
	c.firstFrameAfterReset = true
	c.prevGainQ16 = 65536
	c.cngReset()
	c.plcReset()
}

// setFs is silk_decoder_set_fs.
func (c *silkChannel) setFs(fsKHz, fsAPIHz int) int {
	ret := 0
	c.subfrLength = 5 * fsKHz
	frameLength := c.nbSubfr * c.subfrLength
	if c.fsKHz != fsKHz || c.fsAPIHz != fsAPIHz {
		ret += c.resampler.init(1000*fsKHz, fsAPIHz)
		c.fsAPIHz = fsAPIHz
	}
	if c.fsKHz != fsKHz || frameLength != c.frameLength {
		if fsKHz == 8 {
			if c.nbSubfr == maxNbSubfr {
				c.pitchContourICDF = silkPitchContourNBICDF[:]
			} else {
				c.pitchContourICDF = silkPitchContour10msNBICDF[:]
			}
		} else {
			if c.nbSubfr == maxNbSubfr {
				c.pitchContourICDF = silkPitchContourICDF[:]
			} else {
				c.pitchContourICDF = silkPitchContour10msICDF[:]
			}
		}
		if c.fsKHz != fsKHz {
			c.ltpMemLength = 20 * fsKHz
			if fsKHz == 8 || fsKHz == 12 {
				c.lpcOrder = 10
				c.nlsfCB = &silkNLSFCBNBMB
			} else {
				c.lpcOrder = maxLPCOrder
				c.nlsfCB = &silkNLSFCBWB
			}
			switch fsKHz {
			case 16:
				c.pitchLagLowBitsICDF = silkUniform8ICDF[:]
			case 12:
				c.pitchLagLowBitsICDF = silkUniform6ICDF[:]
			default:
				c.pitchLagLowBitsICDF = silkUniform4ICDF[:]
			}
			c.firstFrameAfterReset = true
			c.lagPrev = 100
			c.lastGainIndex = 10
			c.prevSignalType = typeNoVoiceActivity
			c.outBuf = [len(c.outBuf)]int16{}
			c.sLPCQ14Buf = [maxLPCOrder]int32{}
		}
		c.fsKHz = fsKHz
		c.frameLength = frameLength
	}
	return ret
}

// decode is silk_Decode: lost is lostFlag (0 decode, 1 conceal, 2 FEC),
// newPacket is newPacketFlag. It writes the frame's samples to out,
// interleaved, ctl.channelsAPI channels at ctl.apiRate, as the int16
// values libopus converts with INT16TORES, and returns their count per
// channel (nSamplesOut) and silk_Decode's return code (0, or a SILK_DEC_*
// error, negative). out must hold 20 ms at ctl.apiRate for
// ctl.channelsAPI channels.
func (s *silkDecoder) decode(ctl *silkControl, lost int, newPacket bool, rd *rangeDecoder, out []int16) (n, ret int) {
	if ctl.channelsInternal < 1 || ctl.channelsInternal > 2 || ctl.channelsAPI < 1 || ctl.channelsAPI > 2 || lost < 0 || lost > 2 {
		return 0, silkDecPayloadError
	}
	switch ctl.apiRate {
	case 8000, 12000, 16000, 24000, 48000:
	default:
		return 0, silkDecInvalidSamplingFrequency
	}
	ch := &s.channels
	decodeOnlyMiddle := false
	var msPredQ13 [2]int32

	if newPacket {
		for n := 0; n < ctl.channelsInternal; n++ {
			ch[n].nFramesDecoded = 0
		}
	}
	if ctl.channelsInternal > s.nChannelsInternal {
		ch[1].init()
	}
	stereoToMono := ctl.channelsInternal == 1 && s.nChannelsInternal == 2 && ctl.internalRate == 1000*ch[0].fsKHz
	if ch[0].nFramesDecoded == 0 {
		for n := 0; n < ctl.channelsInternal; n++ {
			switch ctl.payloadMs {
			case 0, 10:
				ch[n].nFramesPerPacket = 1
				ch[n].nbSubfr = 2
			case 20:
				ch[n].nFramesPerPacket = 1
				ch[n].nbSubfr = 4
			case 40:
				ch[n].nFramesPerPacket = 2
				ch[n].nbSubfr = 4
			case 60:
				ch[n].nFramesPerPacket = 3
				ch[n].nbSubfr = 4
			default:
				return 0, silkDecInvalidFrameSize
			}
			fsKHzDec := ctl.internalRate>>10 + 1
			if fsKHzDec != 8 && fsKHzDec != 12 && fsKHzDec != 16 {
				return 0, silkDecInvalidSamplingFrequency
			}
			ret += ch[n].setFs(fsKHzDec, ctl.apiRate)
		}
	}
	// libopus would decode a channel it never set up (one that a change
	// to stereo in the middle of a packet left at frame length 0), and
	// index its frame flags past their end after three frames of a packet.
	for n := 0; n < ctl.channelsInternal; n++ {
		if ch[n].frameLength == 0 || ch[n].frameLength != ch[0].frameLength || ch[n].fsKHz != ch[0].fsKHz {
			return 0, silkDecPayloadError
		}
		if lost != silkPacketLost && ch[n].nFramesDecoded >= maxFramesPerPacket {
			return 0, silkDecPayloadError
		}
	}
	if len(out) < ch[0].frameLength*ctl.apiRate/(ch[0].fsKHz*1000)*ctl.channelsAPI {
		return 0, silkDecPayloadError
	}

	if ctl.channelsAPI == 2 && ctl.channelsInternal == 2 && (s.nChannelsAPI == 1 || s.nChannelsInternal == 1) {
		s.stereo.predPrevQ13 = [2]int16{}
		s.stereo.sSide = [2]int16{}
		ch[1].resampler = ch[0].resampler
	}
	s.nChannelsAPI = ctl.channelsAPI
	s.nChannelsInternal = ctl.channelsInternal

	if lost != silkPacketLost && ch[0].nFramesDecoded == 0 {
		for n := 0; n < ctl.channelsInternal; n++ {
			for i := 0; i < ch[n].nFramesPerPacket; i++ {
				ch[n].vadFlags[i] = rd.bitLogp(1)
			}
			ch[n].lbrrFlag = rd.bitLogp(1)
		}
		for n := 0; n < ctl.channelsInternal; n++ {
			ch[n].lbrrFlags = [maxFramesPerPacket]bool{}
			if !ch[n].lbrrFlag {
				continue
			}
			if ch[n].nFramesPerPacket == 1 {
				ch[n].lbrrFlags[0] = true
				continue
			}
			icdf := silkLBRRFlags2ICDF[:]
			if ch[n].nFramesPerPacket == 3 {
				icdf = silkLBRRFlags3ICDF[:]
			}
			sym := rd.icdf(icdf, 8) + 1
			for i := 0; i < ch[n].nFramesPerPacket; i++ {
				ch[n].lbrrFlags[i] = sym>>uint(i)&1 != 0
			}
		}
		if lost == silkDecodeNormal {
			// Skip the LBRR data.
			for i := 0; i < ch[0].nFramesPerPacket; i++ {
				for n := 0; n < ctl.channelsInternal; n++ {
					if !ch[n].lbrrFlags[i] {
						continue
					}
					if ctl.channelsInternal == 2 && n == 0 {
						stereoDecodePred(rd, &msPredQ13)
						if !ch[1].lbrrFlags[i] {
							decodeOnlyMiddle = stereoDecodeMidOnly(rd)
						}
					}
					cond := codeIndependently
					if i > 0 && ch[n].lbrrFlags[i-1] {
						cond = codeConditionally
					}
					ch[n].decodeIndices(rd, i, true, cond)
					silkDecodePulses(rd, s.scratch.pulses[:], int(ch[n].indices.signalType), int(ch[n].indices.quantOffsetType), ch[n].frameLength)
				}
			}
		}
	}

	if ctl.channelsInternal == 2 {
		fi := ch[0].nFramesDecoded
		if lost == silkDecodeNormal || (lost == silkDecodeLBRR && ch[0].lbrrFlags[fi]) {
			stereoDecodePred(rd, &msPredQ13)
			if (lost == silkDecodeNormal && !ch[1].vadFlags[fi]) || (lost == silkDecodeLBRR && !ch[1].lbrrFlags[fi]) {
				decodeOnlyMiddle = stereoDecodeMidOnly(rd)
			} else {
				decodeOnlyMiddle = false
			}
		} else {
			msPredQ13 = [2]int32{int32(s.stereo.predPrevQ13[0]), int32(s.stereo.predPrevQ13[1])}
		}
	}

	if ctl.channelsInternal == 2 && !decodeOnlyMiddle && s.prevDecodeOnlyMiddle {
		c := &ch[1]
		c.outBuf = [len(c.outBuf)]int16{}
		c.sLPCQ14Buf = [maxLPCOrder]int32{}
		c.lagPrev = 100
		c.lastGainIndex = 10
		c.prevSignalType = typeNoVoiceActivity
		c.firstFrameAfterReset = true
	}

	var hasSide bool
	if lost == silkDecodeNormal {
		hasSide = !decodeOnlyMiddle
	} else {
		hasSide = !s.prevDecodeOnlyMiddle ||
			(ctl.channelsInternal == 2 && lost == silkDecodeLBRR && ch[1].lbrrFlags[ch[1].nFramesDecoded])
	}

	out1 := &s.scratch.out1
	nDec := 0
	for n := 0; n < ctl.channelsInternal; n++ {
		if n == 0 || hasSide {
			fi := ch[0].nFramesDecoded - n
			var cond int
			switch {
			case fi <= 0:
				cond = codeIndependently
			case lost == silkDecodeLBRR:
				cond = codeIndependently
				if ch[n].lbrrFlags[fi-1] {
					cond = codeConditionally
				}
			case n > 0 && s.prevDecodeOnlyMiddle:
				cond = codeIndependentlyNoLTPScaling
			default:
				cond = codeConditionally
			}
			nDec = ch[n].decodeFrame(rd, out1[n][2:2+ch[n].frameLength], lost, cond, &s.scratch)
		} else {
			clear(out1[n][2 : 2+nDec])
		}
		ch[n].nFramesDecoded++
	}

	if ctl.channelsAPI == 2 && ctl.channelsInternal == 2 {
		stereoMSToLR(&s.stereo, out1[0][:nDec+2], out1[1][:nDec+2], &msPredQ13, ch[0].fsKHz)
	} else {
		copy(out1[0][:2], s.stereo.sMid[:])
		copy(s.stereo.sMid[:], out1[0][nDec:nDec+2])
	}

	nOut := nDec * ctl.apiRate / (ch[0].fsKHz * 1000)
	out2 := s.scratch.out2[:nOut]
	for n := 0; n < min(ctl.channelsAPI, ctl.channelsInternal); n++ {
		ret += ch[n].resampler.resample(out2, out1[n][1:1+nDec], &s.scratch)
		if ctl.channelsAPI == 2 {
			for i, v := range out2 {
				out[n+2*i] = v
			}
		} else {
			copy(out[:nOut], out2)
		}
	}
	if ctl.channelsAPI == 2 && ctl.channelsInternal == 1 {
		if stereoToMono {
			ret += ch[1].resampler.resample(out2, out1[0][1:1+nDec], &s.scratch)
			for i, v := range out2 {
				out[1+2*i] = v
			}
		} else {
			for i := 0; i < nOut; i++ {
				out[1+2*i] = out[2*i]
			}
		}
	}

	if ch[0].prevSignalType == typeVoiced {
		ctl.prevPitchLag = ch[0].lagPrev * [3]int{6, 4, 3}[(ch[0].fsKHz-8)>>2]
	} else {
		ctl.prevPitchLag = 0
	}

	if lost == silkPacketLost {
		for i := 0; i < s.nChannelsInternal; i++ {
			ch[i].lastGainIndex = 10
		}
	} else {
		s.prevDecodeOnlyMiddle = decodeOnlyMiddle
	}
	return nOut, ret
}

// stereoDecodePred is silk_stereo_decode_pred.
func stereoDecodePred(rd *rangeDecoder, predQ13 *[2]int32) {
	var ix [2][3]int
	n := rd.icdf(silkStereoPredJointICDF[:], 8)
	ix[0][2] = n / 5
	ix[1][2] = n - 5*ix[0][2]
	for n := 0; n < 2; n++ {
		ix[n][0] = rd.icdf(silkUniform3ICDF[:], 8)
		ix[n][1] = rd.icdf(silkUniform5ICDF[:], 8)
	}
	for n := 0; n < 2; n++ {
		ix[n][0] += 3 * ix[n][2]
		low := int32(silkStereoPredQuantQ13[ix[n][0]])
		step := smulwb(int32(silkStereoPredQuantQ13[ix[n][0]+1])-low, 6554) // SILK_FIX_CONST(0.5/STEREO_QUANT_SUB_STEPS, 16)
		predQ13[n] = smlabb(low, step, int32(2*ix[n][1]+1))
	}
	predQ13[0] -= predQ13[1]
}

// stereoDecodeMidOnly is silk_stereo_decode_mid_only.
func stereoDecodeMidOnly(rd *rangeDecoder) bool {
	return rd.icdf(silkStereoOnlyCodeMidICDF[:], 8) != 0
}

// stereoMSToLR is silk_stereo_MS_to_LR: x1 and x2, two samples of
// history then the frame, from mid and side to left and right.
func stereoMSToLR(st *silkStereoState, x1, x2 []int16, predQ13 *[2]int32, fsKHz int) {
	frameLength := len(x1) - 2
	copy(x1[:2], st.sMid[:])
	copy(x2[:2], st.sSide[:])
	copy(st.sMid[:], x1[frameLength:])
	copy(st.sSide[:], x2[frameLength:])

	pred0 := int32(st.predPrevQ13[0])
	pred1 := int32(st.predPrevQ13[1])
	interp := 8 * fsKHz
	denomQ16 := int32(1<<16) / int32(interp)
	delta0 := rshiftRound(smulbb(predQ13[0]-pred0, denomQ16), 16)
	delta1 := rshiftRound(smulbb(predQ13[1]-pred1, denomQ16), 16)
	for n := 0; n < frameLength; n++ {
		if n < interp {
			pred0 += delta0
			pred1 += delta1
		} else if n == interp {
			pred0 = predQ13[0]
			pred1 = predQ13[1]
		}
		sum := (int32(x1[n]) + int32(x1[n+2]) + int32(x1[n+1])<<1) << 9
		sum = smlawb(int32(x2[n+1])<<8, sum, pred0)
		sum = smlawb(sum, int32(x1[n+1])<<11, pred1)
		x2[n+1] = int16(sat16(rshiftRound(sum, 8)))
	}
	st.predPrevQ13 = [2]int16{int16(predQ13[0]), int16(predQ13[1])}
	for n := 0; n < frameLength; n++ {
		sum := int32(x1[n+1]) + int32(x2[n+1])
		diff := int32(x1[n+1]) - int32(x2[n+1])
		x1[n+1] = int16(sat16(sum))
		x2[n+1] = int16(sat16(diff))
	}
}
