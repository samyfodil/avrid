package opus

const (
	resamplerMaxBatch    = 10 * 16 // RESAMPLER_MAX_BATCH_SIZE_MS at the highest SILK rate
	resamplerOrderFIR12  = 8
	resamplerMaxFIROrder = 36
)

// silk_resampler's resampler_function.
const (
	resamplerCopy = iota
	resamplerUp2HQ
	resamplerIIRFIR
	resamplerDownFIR
)

// resamplerDelayDec is delay_matrix_dec: the input delay from 8, 12 and
// 16 kHz to 8, 12, 16, 24 and 48 kHz.
var resamplerDelayDec = [3][5]int{
	{4, 0, 2, 0, 0},
	{0, 9, 4, 7, 4},
	{0, 3, 12, 7, 7},
}

var (
	resamplerUp2HQ0 = [3]int32{1746, 14986, 39083 - 65536}
	resamplerUp2HQ1 = [3]int32{6854, 25769, 55542 - 65536}
)

// silkResampler is silk_resampler_state_struct, as the decoder uses it.
// sFIR16 and sFIR32 are the two views of the C's union.
type silkResampler struct {
	sIIR        [6]int32
	sFIR32      [resamplerMaxFIROrder]int32
	sFIR16      [resamplerOrderFIR12]int16
	delayBuf    [48]int16
	function    int
	batchSize   int
	invRatioQ16 int32
	firOrder    int
	firFracs    int
	fsInKHz     int
	fsOutKHz    int
	inputDelay  int
	coefs       []int16
}

// resamplerRateID is rateID: 8, 12, 16, 24 and 48 kHz as 0 to 4.
func resamplerRateID(r int) int {
	gt16, gt24 := 0, 0
	if r > 16000 {
		gt16 = 1
	}
	if r > 24000 {
		gt24 = 1
	}
	return (r>>12-gt16)>>uint(gt24) - 1
}

// init is silk_resampler_init for the decoder.
func (s *silkResampler) init(fsIn, fsOut int) int {
	*s = silkResampler{}
	switch fsIn {
	case 8000, 12000, 16000:
	default:
		return -1
	}
	switch fsOut {
	case 8000, 12000, 16000, 24000, 48000:
	default:
		return -1
	}
	s.inputDelay = resamplerDelayDec[resamplerRateID(fsIn)][resamplerRateID(fsOut)]
	s.fsInKHz = fsIn / 1000
	s.fsOutKHz = fsOut / 1000
	s.batchSize = s.fsInKHz * 10
	up2x := 0
	switch {
	case fsOut > fsIn:
		if fsOut == 2*fsIn {
			s.function = resamplerUp2HQ
		} else {
			s.function = resamplerIIRFIR
			up2x = 1
		}
	case fsOut < fsIn:
		s.function = resamplerDownFIR
		switch {
		case fsOut*4 == fsIn*3:
			s.firFracs, s.firOrder, s.coefs = 3, 18, silkResampler34Coefs[:]
		case fsOut*3 == fsIn*2:
			s.firFracs, s.firOrder, s.coefs = 2, 18, silkResampler23Coefs[:]
		case fsOut*2 == fsIn:
			s.firFracs, s.firOrder, s.coefs = 1, 24, silkResampler12Coefs[:]
		default:
			return -1
		}
	default:
		s.function = resamplerCopy
	}
	s.invRatioQ16 = int32(fsIn<<uint(14+up2x)/fsOut) << 2
	for smulww(s.invRatioQ16, int32(fsOut)) < int32(fsIn<<uint(up2x)) {
		s.invRatioQ16++
	}
	return 0
}

// resample is silk_resampler: in, at least 1 ms, to out at the output
// rate, delayed by the state's input delay.
func (s *silkResampler) resample(out, in []int16, sc *silkScratch) int {
	fsIn, fsOut := s.fsInKHz, s.fsOutKHz
	if fsIn == 0 || len(in) < fsIn || len(out) < fsOut {
		return -1
	}
	n := fsIn - s.inputDelay
	copy(s.delayBuf[s.inputDelay:fsIn], in[:n])
	rest := in[n : len(in)-s.inputDelay]
	switch s.function {
	case resamplerUp2HQ:
		up2HQ(&s.sIIR, out, s.delayBuf[:fsIn])
		up2HQ(&s.sIIR, out[fsOut:], rest)
	case resamplerIIRFIR:
		s.iirFIR(out[:fsOut], s.delayBuf[:fsIn], sc)
		s.iirFIR(out[fsOut:], rest, sc)
	case resamplerDownFIR:
		s.downFIR(out[:fsOut], s.delayBuf[:fsIn], sc)
		s.downFIR(out[fsOut:], rest, sc)
	default:
		copy(out[:fsIn], s.delayBuf[:fsIn])
		copy(out[fsOut:], rest)
	}
	copy(s.delayBuf[:s.inputDelay], in[len(in)-s.inputDelay:])
	return 0
}

// up2HQ is silk_resampler_private_up2_HQ: in upsampled by 2 into out by
// allpass filters.
func up2HQ(st *[6]int32, out, in []int16) {
	n := min(len(in), len(out)/2)
	for k := 0; k < n; k++ {
		in32 := int32(in[k]) << 10

		y := in32 - st[0]
		x := smulwb(y, resamplerUp2HQ0[0])
		o1 := st[0] + x
		st[0] = in32 + x
		y = o1 - st[1]
		x = smulwb(y, resamplerUp2HQ0[1])
		o2 := st[1] + x
		st[1] = o1 + x
		y = o2 - st[2]
		x = smlawb(y, y, resamplerUp2HQ0[2])
		o1 = st[2] + x
		st[2] = o2 + x
		out[2*k] = int16(sat16(rshiftRound(o1, 10)))

		y = in32 - st[3]
		x = smulwb(y, resamplerUp2HQ1[0])
		o1 = st[3] + x
		st[3] = in32 + x
		y = o1 - st[4]
		x = smulwb(y, resamplerUp2HQ1[1])
		o2 = st[4] + x
		st[4] = o1 + x
		y = o2 - st[5]
		x = smlawb(y, y, resamplerUp2HQ1[2])
		o1 = st[5] + x
		st[5] = o2 + x
		out[2*k+1] = int16(sat16(rshiftRound(o1, 10)))
	}
}

// iirFIR is silk_resampler_private_IIR_FIR: upsampling by 2 then
// fractional FIR interpolation.
func (s *silkResampler) iirFIR(out, in []int16, sc *silkScratch) {
	buf := sc.resIIR[:2*s.batchSize+resamplerOrderFIR12]
	copy(buf, s.sFIR16[:])
	inc := s.invRatioQ16
	o := 0
	nIn := 0
	for {
		nIn = min(len(in), s.batchSize)
		up2HQ(&s.sIIR, buf[resamplerOrderFIR12:], in[:nIn])
		maxIndex := int32(nIn) << (16 + 1)
		for idx := int32(0); idx < maxIndex && o < len(out); idx += inc {
			t := smulwb(idx&0xffff, 12)
			b := buf[idx>>16:]
			r := smulbb(int32(b[0]), int32(silkResamplerFracFIR12[t][0]))
			r = smlabb(r, int32(b[1]), int32(silkResamplerFracFIR12[t][1]))
			r = smlabb(r, int32(b[2]), int32(silkResamplerFracFIR12[t][2]))
			r = smlabb(r, int32(b[3]), int32(silkResamplerFracFIR12[t][3]))
			r = smlabb(r, int32(b[4]), int32(silkResamplerFracFIR12[11-t][3]))
			r = smlabb(r, int32(b[5]), int32(silkResamplerFracFIR12[11-t][2]))
			r = smlabb(r, int32(b[6]), int32(silkResamplerFracFIR12[11-t][1]))
			r = smlabb(r, int32(b[7]), int32(silkResamplerFracFIR12[11-t][0]))
			out[o] = int16(sat16(rshiftRound(r, 15)))
			o++
		}
		in = in[nIn:]
		if len(in) == 0 {
			break
		}
		copy(buf, buf[nIn<<1:nIn<<1+resamplerOrderFIR12])
	}
	copy(s.sFIR16[:], buf[nIn<<1:nIn<<1+resamplerOrderFIR12])
}

// ar2 is silk_resampler_private_AR2.
func ar2(st *[6]int32, outQ8 []int32, in []int16, aQ14 []int16) {
	for k := range in {
		o := st[0] + int32(in[k])<<8
		outQ8[k] = o
		o <<= 2
		st[0] = smlawb(st[1], o, int32(aQ14[0]))
		st[1] = smulwb(o, int32(aQ14[1]))
	}
}

// downFIR is silk_resampler_private_down_FIR: a second-order AR filter
// then FIR interpolation.
func (s *silkResampler) downFIR(out, in []int16, sc *silkScratch) {
	order := s.firOrder
	buf := sc.resDown[:s.batchSize+order]
	copy(buf, s.sFIR32[:order])
	coefs := s.coefs[2:]
	inc := s.invRatioQ16
	o := 0
	nIn := 0
	for {
		nIn = min(len(in), s.batchSize)
		ar2(&s.sIIR, buf[order:], in[:nIn], s.coefs)
		maxIndex := int32(nIn) << 16
		for idx := int32(0); idx < maxIndex && o < len(out); idx += inc {
			b := buf[idx>>16:]
			var r int32
			switch order {
			case 18:
				f := smulwb(idx&0xffff, int32(s.firFracs))
				c := coefs[9*f:]
				r = smulwb(b[0], int32(c[0]))
				for j := 1; j < 9; j++ {
					r = smlawb(r, b[j], int32(c[j]))
				}
				c = coefs[9*(int32(s.firFracs)-1-f):]
				for j := 0; j < 9; j++ {
					r = smlawb(r, b[17-j], int32(c[j]))
				}
			default:
				h := order / 2
				r = smulwb(b[0]+b[order-1], int32(coefs[0]))
				for j := 1; j < h; j++ {
					r = smlawb(r, b[j]+b[order-1-j], int32(coefs[j]))
				}
			}
			out[o] = int16(sat16(rshiftRound(r, 6)))
			o++
		}
		in = in[nIn:]
		if len(in) <= 1 {
			break
		}
		copy(buf, buf[nIn:nIn+order])
	}
	copy(s.sFIR32[:order], buf[nIn:nIn+order])
}
