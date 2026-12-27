package opus

const (
	combMinPeriod = 15
	verySmall     = float32(1e-30)
	preemph       = float32(0.85000610)
	sigScale      = float32(1.0 / 32768)
)

var combGains = [3][3]float32{
	{0.3066406250, 0.2170410156, 0.1296386719},
	{0.4638671875, 0.2680664062, 0},
	{0.7998046875, 0.1000976562, 0},
}

// celtDecoder is libopus's CELTDecoder for the 48 kHz mode, decoding
// at 48 kHz.
type celtDecoder struct {
	channels, streamChannels int
	start, end               int
	disableInv               bool

	rng              uint32
	err              bool
	lastPitchIndex   int
	lossDuration     int
	skipPLC          bool
	pfPeriod         int
	pfPeriodOld      int
	pfGain           float32
	pfGainOld        float32
	pfTapset         int
	pfTapsetOld      int
	prefilterAndFold bool
	preemphMem       [2]float32
	mem              [2][decodeBufferSize + overlap]float32
	lpc              [2][celtLPCOrder]float32
	oldBandE         [2 * nbEBands]float32
	oldLogE          [2 * nbEBands]float32
	oldLogE2         [2 * nbEBands]float32
	backgroundLogE   [2 * nbEBands]float32

	rd       rangeDecoder
	x        [2 * 960]float32
	freq     [960]float32
	norm     [2 * 624]float32
	collapse [2 * nbEBands]uint8
	bands    bandCtx
	alloc    alloc
	plc      plcScratch
}

func (st *celtDecoder) init(channels int) {
	*st = celtDecoder{}
	st.channels, st.streamChannels = channels, channels
	st.end = effEBands
	st.disableInv = channels == 1
	st.reset()
}

// reset is OPUS_RESET_STATE.
func (st *celtDecoder) reset() {
	st.rng = 0
	st.err = false
	st.lastPitchIndex = 0
	st.lossDuration = 0
	st.pfPeriod, st.pfPeriodOld = 0, 0
	st.pfGain, st.pfGainOld = 0, 0
	st.pfTapset, st.pfTapsetOld = 0, 0
	st.prefilterAndFold = false
	st.preemphMem = [2]float32{}
	st.mem = [2][decodeBufferSize + overlap]float32{}
	st.lpc = [2][celtLPCOrder]float32{}
	st.oldBandE = [2 * nbEBands]float32{}
	st.backgroundLogE = [2 * nbEBands]float32{}
	for i := range st.oldLogE {
		st.oldLogE[i] = -28
		st.oldLogE2[i] = -28
	}
	st.skipPLC = true
}

func (st *celtDecoder) memSlices() [2][]float32 {
	var m [2][]float32
	for c := range st.channels {
		m[c] = st.mem[c][:]
	}
	return m
}

// comb is comb_filter, in place on x[off:off+n], with comb_filter_const_sse
// for the constant part.
func comb(x []float32, off, t0, t1, n int, g0, g1 float32, tap0, tap1 int, ovl int) {
	if g0 == 0 && g1 == 0 {
		return
	}
	t0 = max(t0, combMinPeriod)
	t1 = max(t1, combMinPeriod)
	g00 := float32(g0 * combGains[tap0][0])
	g01 := float32(g0 * combGains[tap0][1])
	g02 := float32(g0 * combGains[tap0][2])
	g10 := float32(g1 * combGains[tap1][0])
	g11 := float32(g1 * combGains[tap1][1])
	g12 := float32(g1 * combGains[tap1][2])
	x1 := x[off-t1+1]
	x2 := x[off-t1]
	x3 := x[off-t1-1]
	x4 := x[off-t1-2]
	if g0 == g1 && t0 == t1 && tap0 == tap1 {
		ovl = 0
	}
	i := 0
	for ; i < ovl; i++ {
		p := off + i
		x0 := x[p-t1+2]
		f := float32(window120[i] * window120[i])
		nf := 1 - f
		y := x[p] + float32(float32(nf*g00)*x[p-t0])
		y += float32(float32(nf*g01) * (x[p-t0+1] + x[p-t0-1]))
		y += float32(float32(nf*g02) * (x[p-t0+2] + x[p-t0-2]))
		y += float32(float32(f*g10) * x2)
		y += float32(float32(f*g11) * (x1 + x3))
		y += float32(float32(f*g12) * (x0 + x4))
		x[p] = y
		x4, x3, x2, x1 = x3, x2, x1, x0
	}
	if g1 == 0 {
		return
	}
	for ; i < n; i++ {
		p := off + i
		a := x[p] + float32(g10*x[p-t1])
		b := float32(g11*(x[p-t1+1]+x[p-t1-1])) + float32(g12*(x[p-t1+2]+x[p-t1-2]))
		x[p] = a + b
	}
}

// prefilterFold is prefilter_and_fold.
func (st *celtDecoder) prefilterFold(n int) {
	etmp := st.plc.etmp[:]
	for c := range st.channels {
		m := st.mem[c][:]
		src := decodeBufferSize - n
		combInto(etmp, m, src, st.pfPeriod, -st.pfGainOld, -st.pfGain, st.pfTapset)
		for i := range overlap / 2 {
			m[src+i] = float32(window120[i]*etmp[overlap-1-i]) + float32(window120[overlap-i-1]*etmp[i])
		}
	}
}

// combInto is prefilter_and_fold's comb_filter: out of place, over the
// overlap only, with no window, so only the constant filter of gain g
// runs.
func combInto(y []float32, x []float32, off, t1 int, g0, g float32, tap int) {
	if (g0 == 0 && g == 0) || g == 0 {
		copy(y, x[off:off+overlap])
		return
	}
	t1 = max(t1, combMinPeriod)
	g10 := float32(g * combGains[tap][0])
	g11 := float32(g * combGains[tap][1])
	g12 := float32(g * combGains[tap][2])
	for i := range overlap {
		p := off + i
		a := x[p] + float32(g10*x[p-t1])
		b := float32(g11*(x[p-t1+1]+x[p-t1-1])) + float32(g12*(x[p-t1+2]+x[p-t1-2]))
		y[i] = a + b
	}
}

// deemphasis is deemphasis at 48 kHz, into interleaved pcm.
func (st *celtDecoder) deemphasis(n int, pcm []float32, accum bool) {
	cc := st.channels
	for c := range cc {
		x := st.mem[c][decodeBufferSize-n:]
		m := st.preemphMem[c]
		if accum {
			for j := range n {
				tmp := float32(x[j]+m) + verySmall
				m = float32(preemph * tmp)
				pcm[j*cc+c] += float32(sigScale * tmp)
			}
		} else {
			for j := range n {
				tmp := float32(x[j]+verySmall) + m
				m = float32(preemph * tmp)
				pcm[j*cc+c] = float32(sigScale * tmp)
			}
		}
		st.preemphMem[c] = m
	}
}

// synthesis is celt_synthesis.
func (st *celtDecoder) synthesis(start, effEnd, c int, transient bool, lm int, silence bool) {
	cc := st.channels
	n := shortMdctSize << lm
	m := 1 << lm
	b, nb, shift := 1, shortMdctSize<<lm, maxLM-lm
	if transient {
		b, nb, shift = m, shortMdctSize, maxLM
	}
	freq := st.freq[:n]
	base := decodeBufferSize - n
	switch {
	case cc == 2 && c == 1:
		denormalise(st.x[:], freq, st.oldBandE[:], start, effEnd, m, 1, silence)
		freq2 := st.mem[1][base+overlap/2:]
		copy(freq2[:n], freq)
		for k := range b {
			imdct(freq2[k:], st.mem[0][base+nb*k:], shift, b)
		}
		for k := range b {
			imdct(freq[k:], st.mem[1][base+nb*k:], shift, b)
		}
	case cc == 1 && c == 2:
		freq2 := st.mem[0][base+overlap/2:]
		denormalise(st.x[:], freq, st.oldBandE[:], start, effEnd, m, 1, silence)
		denormalise(st.x[n:], freq2, st.oldBandE[nbEBands:], start, effEnd, m, 1, silence)
		for i := range n {
			freq[i] = float32(.5*freq[i]) + float32(.5*freq2[i])
		}
		for k := range b {
			imdct(freq[k:], st.mem[0][base+nb*k:], shift, b)
		}
	default:
		for ch := range cc {
			denormalise(st.x[ch*n:], freq, st.oldBandE[ch*nbEBands:], start, effEnd, m, 1, silence)
			for k := range b {
				imdct(freq[k:], st.mem[ch][base+nb*k:], shift, b)
			}
		}
	}
}

// lost is celt_decode_lost.
func (st *celtDecoder) lost(n, lm int) {
	c := st.channels
	mem := st.memSlices()
	lossDuration := st.lossDuration
	start := st.start
	if lossDuration >= 40 || start != 0 || st.skipPLC {
		end := st.end
		effEnd := max(start, min(end, effEBands))
		for ch := range c {
			copy(mem[ch][:decodeBufferSize-n+overlap], mem[ch][n:])
		}
		if st.prefilterAndFold {
			st.prefilterFold(n)
		}
		decay := float32(.5)
		if lossDuration == 0 {
			decay = 1.5
		}
		for ch := range c {
			for i := start; i < end; i++ {
				k := ch*nbEBands + i
				st.oldBandE[k] = fmax(st.backgroundLogE[k], st.oldBandE[k]-decay)
			}
		}
		seed := st.rng
		for ch := range c {
			for i := start; i < effEnd; i++ {
				boffs := n*ch + int(eband5ms[i])<<lm
				blen := int(eband5ms[i+1]-eband5ms[i]) << lm
				for j := range blen {
					seed = lcgRand(seed)
					st.x[boffs+j] = float32(int32(seed) >> 20)
				}
				renormalise(st.x[boffs:], blen, 1)
			}
		}
		st.rng = seed
		st.synthesis(start, effEnd, c, false, lm, false)
		st.prefilterAndFold = false
		st.skipPLC = true
	} else {
		fade := float32(1)
		var pitch int
		if lossDuration == 0 {
			pitch = plcPitch(mem, c, &st.plc)
			st.lastPitchIndex = pitch
		} else {
			pitch = st.lastPitchIndex
			fade = .8
		}
		excLen := min(2*pitch, maxPeriod)
		s := &st.plc
		exc := s.exc[:]
		for ch := range c {
			buf := mem[ch]
			copy(exc, buf[decodeBufferSize-maxPeriod-celtLPCOrder:decodeBufferSize])
			e := exc[celtLPCOrder:]
			if lossDuration == 0 {
				var ac [celtLPCOrder + 1]float32
				autocorr(e, ac[:], window120[:], overlap, celtLPCOrder, maxPeriod, s.xx[:])
				ac[0] = float32(ac[0] * 1.0001)
				k := lagWindow
				for i := 1; i <= celtLPCOrder; i++ {
					ac[i] -= float32(float32(float32(ac[i]*k)*float32(i)) * float32(i))
				}
				lpcFromAC(st.lpc[ch][:], ac[:], celtLPCOrder)
			}
			fir(exc, celtLPCOrder+maxPeriod-excLen, st.lpc[ch][:], s.fir[:], excLen, celtLPCOrder, s.rnum[:])
			copy(e[maxPeriod-excLen:maxPeriod], s.fir[:excLen])
			e1, e2 := float32(1), float32(1)
			dl := excLen >> 1
			for i := range dl {
				v := e[maxPeriod-dl+i]
				e1 += float32(v * v)
				v = e[maxPeriod-2*dl+i]
				e2 += float32(v * v)
			}
			e1 = fmin(e1, e2)
			decay := sqrtf(e1 / e2)
			copy(buf[:decodeBufferSize-n], buf[n:decodeBufferSize])
			exOff := maxPeriod - pitch
			exLen := n + overlap
			att := float32(fade * decay)
			var s1 float32
			for i, j := 0, 0; i < exLen; i, j = i+1, j+1 {
				if j >= pitch {
					j -= pitch
					att = float32(att * decay)
				}
				buf[decodeBufferSize-n+i] = float32(att * e[exOff+j])
				t := buf[decodeBufferSize-maxPeriod-n+exOff+j]
				s1 += float32(t * t)
			}
			var lpcMem [celtLPCOrder]float32
			for i := range celtLPCOrder {
				lpcMem[i] = buf[decodeBufferSize-n-1-i]
			}
			iir(buf[decodeBufferSize-n:], st.lpc[ch][:], exLen, celtLPCOrder, lpcMem[:], s.rnum[:], s.iirY[:])
			var s2 float32
			for i := range exLen {
				t := buf[decodeBufferSize-n+i]
				s2 += float32(t * t)
			}
			if !(s1 > float32(.2*s2)) {
				clear(buf[decodeBufferSize-n : decodeBufferSize-n+exLen])
			} else if s1 < s2 {
				ratio := sqrtf((s1 + 1) / (s2 + 1))
				for i := range overlap {
					g := 1 - float32(window120[i]*(1-ratio))
					buf[decodeBufferSize-n+i] = float32(g * buf[decodeBufferSize-n+i])
				}
				for i := overlap; i < exLen; i++ {
					buf[decodeBufferSize-n+i] = float32(ratio * buf[decodeBufferSize-n+i])
				}
			}
		}
		st.prefilterAndFold = true
	}
	st.lossDuration = min(10000, lossDuration+1<<lm)
}

// lagWindow is (0.008f*0.008f) as C folds it in float.
var lagWindow = func() float32 { k := float32(.008); return k * k }()

// tfDecode is tf_decode.
func tfDecode(start, end int, transient bool, tfRes *[nbEBands]int, lm int, rd *rangeDecoder) {
	budget := uint32(rd.storage) * 8
	tell := uint32(rd.tell())
	logp := uint32(4)
	tr := 0
	if transient {
		logp = 2
		tr = 1
	}
	rsv := uint32(0)
	if lm > 0 && tell+logp+1 <= budget {
		rsv = 1
	}
	budget -= rsv
	changed, curr := 0, 0
	for i := start; i < end; i++ {
		if tell+logp <= budget {
			curr ^= b2i(rd.bitLogp(uint(logp)))
			tell = uint32(rd.tell())
			changed |= curr
		}
		tfRes[i] = curr
		logp = 5
		if transient {
			logp = 4
		}
	}
	sel := 0
	t := tfSelectTable[lm*8:]
	if rsv != 0 && t[4*tr+changed] != t[4*tr+2+changed] {
		sel = b2i(rd.bitLogp(1))
	}
	for i := start; i < end; i++ {
		tfRes[i] = int(t[4*tr+2*sel+tfRes[i]])
	}
}

// decode is celt_decode_with_ec: frameSize samples per channel of data
// into interleaved pcm, added to it when accum is set. rd, when not nil,
// is the range decoder SILK left off with.
func (st *celtDecoder) decode(data []byte, pcm []float32, frameSize int, rd *rangeDecoder, accum bool) (int, error) {
	cc := st.channels
	c := st.streamChannels
	start, end := st.start, st.end
	lm := 0
	for lm = 0; lm <= maxLM; lm++ {
		if shortMdctSize<<lm == frameSize {
			break
		}
	}
	if lm > maxLM {
		return 0, ErrBadArg
	}
	m := 1 << lm
	if len(data) > 1275 {
		return 0, ErrBadArg
	}
	n := m * shortMdctSize
	effEnd := min(end, effEBands)
	if len(data) <= 1 {
		st.lost(n, lm)
		st.deemphasis(n, pcm, accum)
		return frameSize, nil
	}
	if st.lossDuration == 0 {
		st.skipPLC = false
	}
	if rd == nil {
		st.rd.init(data)
		rd = &st.rd
	}
	if c == 1 {
		for i := range nbEBands {
			st.oldBandE[i] = fmax(st.oldBandE[i], st.oldBandE[nbEBands+i])
		}
	}
	totalBits := len(data) * 8
	tell := rd.tell()
	silence := false
	if tell >= totalBits {
		silence = true
	} else if tell == 1 {
		silence = rd.bitLogp(15)
	}
	if silence {
		tell = len(data) * 8
		rd.nbitsTot += tell - rd.tell()
	}
	var pfGain float32
	pfPitch, pfTapset := 0, 0
	if start == 0 && tell+16 <= totalBits {
		if rd.bitLogp(1) {
			octave := int(rd.uint(6))
			pfPitch = 16<<octave + int(rd.bits(uint(4+octave))) - 1
			qg := int(rd.bits(3))
			if rd.tell()+2 <= totalBits {
				pfTapset = rd.icdf(tapsetICDF, 2)
			}
			pfGain = float32(.09375 * float32(qg+1))
		}
		tell = rd.tell()
	}
	transient := false
	if lm > 0 && tell+3 <= totalBits {
		transient = rd.bitLogp(3)
		tell = rd.tell()
	}
	intra := false
	if tell+3 <= totalBits {
		intra = rd.bitLogp(3)
	}
	if !intra && st.lossDuration != 0 {
		missing := min(10, st.lossDuration>>lm)
		var safety float32
		switch lm {
		case 0:
			safety = 1.5
		case 1:
			safety = .5
		}
		for ch := range 2 {
			for i := start; i < end; i++ {
				k := ch*nbEBands + i
				if st.oldBandE[k] < fmax(st.oldLogE[k], st.oldLogE2[k]) {
					e0, e1, e2 := st.oldBandE[k], st.oldLogE[k], st.oldLogE2[k]
					slope := fmax(e1-e0, float32(.5*(e2-e0)))
					slope = fmin(slope, 2)
					e0 -= fmax(0, float32(float32(1+missing)*slope))
					st.oldBandE[k] = fmax(-20, e0)
				} else {
					st.oldBandE[k] = fmin(fmin(st.oldBandE[k], st.oldLogE[k]), st.oldLogE2[k])
				}
				st.oldBandE[k] -= safety
			}
		}
	}
	unquantCoarse(start, end, &st.oldBandE, intra, rd, c, lm)
	var tfRes [nbEBands]int
	tfDecode(start, end, transient, &tfRes, lm, rd)
	tell = rd.tell()
	spread := spreadNormal
	if tell+4 <= totalBits {
		spread = rd.icdf(spreadICDF, 5)
	}
	var caps, offsets [nbEBands]int
	initCaps(&caps, lm, c)
	dynallocLogp := 6
	totalBits <<= bitRes
	tellf := int(rd.tellFrac())
	for i := start; i < end; i++ {
		width := c * int(eband5ms[i+1]-eband5ms[i]) << lm
		quanta := min(width<<bitRes, max(6<<bitRes, width))
		loopLogp := dynallocLogp
		boost := 0
		for tellf+loopLogp<<bitRes < totalBits && boost < caps[i] {
			flag := rd.bitLogp(uint(loopLogp))
			tellf = int(rd.tellFrac())
			if !flag {
				break
			}
			boost += quanta
			totalBits -= quanta
			loopLogp = 1
		}
		offsets[i] = boost
		if boost > 0 {
			dynallocLogp = max(2, dynallocLogp-1)
		}
	}
	allocTrim := 5
	if tellf+6<<bitRes <= totalBits {
		allocTrim = rd.icdf(trimICDF, 7)
	}
	bits := len(data)*8<<bitRes - int(rd.tellFrac()) - 1
	antiCollapseRsv := 0
	if transient && lm >= 2 && bits >= (lm+2)<<bitRes {
		antiCollapseRsv = 1 << bitRes
	}
	bits -= antiCollapseRsv
	a := &st.alloc
	a.compute(start, end, &offsets, &caps, allocTrim, bits, c, lm, rd)
	unquantFine(start, end, &st.oldBandE, &a.ebits, rd, c)
	for ch := range cc {
		copy(st.mem[ch][:decodeBufferSize-n+overlap], st.mem[ch][n:])
	}
	ctx := &st.bands
	ctx.rd = rd
	ctx.seed = st.rng
	ctx.disableInv = st.disableInv
	var y []float32
	if c == 2 {
		y = st.x[n : 2*n]
	}
	ctx.allBands(start, end, st.x[:n], y, st.collapse[:], a, transient, spread, &tfRes, len(data)*(8<<bitRes)-antiCollapseRsv, lm, st.norm[:])
	st.rng = ctx.seed
	antiCollapseOn := false
	if antiCollapseRsv > 0 {
		antiCollapseOn = rd.bits(1) != 0
	}
	unquantFinalise(start, end, &st.oldBandE, &a.ebits, &a.finePriority, len(data)*8-rd.tell(), rd, c)
	if antiCollapseOn {
		antiCollapse(st.x[:], st.collapse[:], lm, c, n, start, end, &st.oldBandE, &st.oldLogE, &st.oldLogE2, &a.pulses, st.rng)
	}
	if silence {
		for i := range c * nbEBands {
			st.oldBandE[i] = -28
		}
	}
	if st.prefilterAndFold {
		st.prefilterFold(n)
	}
	st.synthesis(start, effEnd, c, transient, lm, silence)
	base := decodeBufferSize - n
	for ch := range cc {
		st.pfPeriod = max(st.pfPeriod, combMinPeriod)
		st.pfPeriodOld = max(st.pfPeriodOld, combMinPeriod)
		comb(st.mem[ch][:], base, st.pfPeriodOld, st.pfPeriod, shortMdctSize, st.pfGainOld, st.pfGain, st.pfTapsetOld, st.pfTapset, overlap)
		if lm != 0 {
			comb(st.mem[ch][:], base+shortMdctSize, st.pfPeriod, pfPitch, n-shortMdctSize, st.pfGain, pfGain, st.pfTapset, pfTapset, overlap)
		}
	}
	st.pfPeriodOld, st.pfGainOld, st.pfTapsetOld = st.pfPeriod, st.pfGain, st.pfTapset
	st.pfPeriod, st.pfGain, st.pfTapset = pfPitch, pfGain, pfTapset
	if lm != 0 {
		st.pfPeriodOld, st.pfGainOld, st.pfTapsetOld = st.pfPeriod, st.pfGain, st.pfTapset
	}
	if c == 1 {
		copy(st.oldBandE[nbEBands:], st.oldBandE[:nbEBands])
	}
	if !transient {
		st.oldLogE2 = st.oldLogE
		st.oldLogE = st.oldBandE
	} else {
		for i := range st.oldLogE {
			st.oldLogE[i] = fmin(st.oldLogE[i], st.oldBandE[i])
		}
	}
	inc := float32(min(160, st.lossDuration+m)) * float32(0.001)
	for i := range st.backgroundLogE {
		st.backgroundLogE[i] = fmin(st.backgroundLogE[i]+inc, st.oldBandE[i])
	}
	for ch := range 2 {
		for i := range start {
			st.oldBandE[ch*nbEBands+i] = 0
			st.oldLogE[ch*nbEBands+i], st.oldLogE2[ch*nbEBands+i] = -28, -28
		}
		for i := end; i < nbEBands; i++ {
			st.oldBandE[ch*nbEBands+i] = 0
			st.oldLogE[ch*nbEBands+i], st.oldLogE2[ch*nbEBands+i] = -28, -28
		}
	}
	st.rng = rd.rng
	st.deemphasis(n, pcm, accum)
	st.lossDuration = 0
	st.prefilterAndFold = false
	if rd.tell() > 8*len(data) {
		return 0, ErrInternal
	}
	if rd.err {
		st.err = true
	}
	return frameSize, nil
}
