package opus

import "math"

const (
	f20  = 960
	f10  = 480
	f5   = 240
	f2_5 = 120
	// maxFrame is 120 ms at 48 kHz, the most a packet holds.
	maxFrame = 5760
)

// streamDecoder is libopus's OpusDecoder at 48 kHz.
type streamDecoder struct {
	channels   int
	decodeGain int
	silk       silkDecoder
	celt       celtDecoder
	ctl        silkControl

	streamChannels     int
	bandwidth          int
	mode               int
	prevMode           int
	frameSize          int
	prevRedundancy     bool
	lastPacketDuration int
	softclipMem        [2]float32
	rangeFinal         uint32

	rd        rangeDecoder
	pp        parsedPacket
	silkOut   [2 * f20]int16
	pcmSilk   [2 * f10]float32
	transCELT [2 * f5]float32
	transSILK [2 * f5]float32
	redundant [2 * f5]float32
}

// init is opus_decoder_init at 48 kHz.
func (st *streamDecoder) init(channels int) {
	st.channels = channels
	st.decodeGain = 0
	st.ctl = silkControl{apiRate: 48000, channelsAPI: channels}
	st.silk.init()
	st.celt.init(channels)
	st.resetFields()
}

func (st *streamDecoder) resetFields() {
	st.streamChannels = st.channels
	st.bandwidth, st.mode, st.prevMode = 0, 0, 0
	st.frameSize = 48000 / 400
	st.prevRedundancy = false
	st.lastPacketDuration = 0
	st.softclipMem = [2]float32{}
	st.rangeFinal = 0
}

// reset is OPUS_RESET_STATE.
func (st *streamDecoder) reset() {
	st.resetFields()
	st.celt.reset()
	st.silk.reset()
}

// smoothFade is smooth_fade at 48 kHz.
func smoothFade(in1, in2, out []float32, n, channels int) {
	for c := range channels {
		for i := range n {
			w := float32(window120[i] * window120[i])
			k := i*channels + c
			out[k] = float32(w*in2[k]) + float32((1-w)*in1[k])
		}
	}
}

// decodeFrame is opus_decode_frame; data nil (or of one byte) is a
// lost frame.
func (st *streamDecoder) decodeFrame(data []byte, pcm []float32, frameSize int) (int, error) {
	ch := st.channels
	if frameSize < f2_5 {
		return 0, ErrBufferTooSmall
	}
	frameSize = min(frameSize, maxFrame)
	if len(data) <= 1 {
		data = nil
		frameSize = min(frameSize, st.frameSize)
	}
	var audiosize, mode, bandwidth int
	if data != nil {
		audiosize, mode, bandwidth = st.frameSize, st.mode, st.bandwidth
		st.rd.init(data)
	} else {
		audiosize = frameSize
		mode = st.prevMode
		if st.prevRedundancy {
			mode = modeCELT
		}
		if mode == 0 {
			clear(pcm[:audiosize*ch])
			return audiosize, nil
		}
		if audiosize > f20 {
			for audiosize > 0 {
				n, err := st.decodeFrame(nil, pcm, min(audiosize, f20))
				if err != nil {
					return 0, err
				}
				pcm = pcm[n*ch:]
				audiosize -= n
			}
			return frameSize, nil
		} else if audiosize < f20 {
			if audiosize > f10 {
				audiosize = f10
			} else if mode != modeSILK && audiosize > f5 && audiosize < f10 {
				audiosize = f5
			}
		}
	}
	celtAccum := mode != modeCELT
	transition := false
	if data != nil && st.prevMode > 0 && (mode == modeCELT && st.prevMode != modeCELT && !st.prevRedundancy ||
		mode != modeCELT && st.prevMode == modeCELT) {
		transition = true
	}
	var trans []float32
	if transition && mode == modeCELT {
		trans = st.transCELT[:]
		st.decodeFrame(nil, trans, min(f5, audiosize))
	}
	if audiosize > frameSize {
		return 0, ErrBadArg
	}
	frameSize = audiosize
	if mode != modeCELT {
		tooSmall := frameSize < f10
		out := pcm
		if tooSmall {
			out = st.pcmSilk[:]
		}
		if st.prevMode == modeCELT {
			st.silk.reset()
		}
		st.ctl.payloadMs = max(10, 1000*audiosize/48000)
		if data != nil {
			st.ctl.channelsInternal = st.streamChannels
			switch {
			case mode == modeSILK && bandwidth == bandNarrow:
				st.ctl.internalRate = 8000
			case mode == modeSILK && bandwidth == bandMedium:
				st.ctl.internalRate = 12000
			default:
				st.ctl.internalRate = 16000
			}
		}
		lost := 0
		if data == nil {
			lost = 1
		}
		decoded := 0
		for {
			n, ret := st.silk.decode(&st.ctl, lost, decoded == 0, &st.rd, st.silkOut[:])
			if ret != 0 {
				if lost == 0 {
					return 0, ErrInternal
				}
				n = frameSize
				clear(out[:min(len(out), n*ch)])
			} else {
				for i, v := range st.silkOut[:n*ch] {
					out[i] = float32(v) * sigScale
				}
			}
			decoded += n
			if decoded >= frameSize {
				break
			}
			out = out[n*ch:]
		}
		if tooSmall {
			copy(pcm[:frameSize*ch], st.pcmSilk[:])
		}
	}
	n := len(data)
	redundancy, celtToSilk := false, false
	redundancyBytes := 0
	hybrid := 0
	if mode == modeHybrid {
		hybrid = 1
	}
	if mode != modeCELT && data != nil && st.rd.tell()+17+20*hybrid <= 8*n {
		redundancy = mode != modeHybrid || st.rd.bitLogp(12)
		if redundancy {
			celtToSilk = st.rd.bitLogp(1)
			if mode == modeHybrid {
				redundancyBytes = int(st.rd.uint(256)) + 2
			} else {
				redundancyBytes = n - (st.rd.tell()+7)>>3
			}
			n -= redundancyBytes
			if n*8 < st.rd.tell() {
				n, redundancyBytes, redundancy = 0, 0, false
			}
			st.rd.storage -= uint32(redundancyBytes)
		}
	}
	startBand := 0
	if mode != modeCELT {
		startBand = 17
	}
	if redundancy {
		transition = false
	}
	if transition && mode != modeCELT {
		trans = st.transSILK[:]
		st.decodeFrame(nil, trans, min(f5, audiosize))
	}
	if bandwidth != 0 {
		switch bandwidth {
		case bandNarrow:
			st.celt.end = 13
		case bandMedium, bandWide:
			st.celt.end = 17
		case bandSuperWide:
			st.celt.end = 19
		default:
			st.celt.end = 21
		}
	}
	st.celt.streamChannels = st.streamChannels
	var redundantRng uint32
	red := st.redundant[:f5*ch]
	if redundancy && celtToSilk {
		st.celt.start = 0
		st.celt.decode(data[n:n+redundancyBytes], red, f5, nil, false)
		redundantRng = st.celt.rng
	}
	st.celt.start = startBand
	var celtErr error
	if mode != modeSILK {
		if mode != st.prevMode && st.prevMode > 0 && !st.prevRedundancy {
			st.celt.reset()
		}
		var d []byte
		if data != nil {
			d = data[:max(n, 0)]
		}
		_, celtErr = st.celt.decode(d, pcm, min(f20, frameSize), &st.rd, celtAccum)
	} else {
		if !celtAccum {
			clear(pcm[:frameSize*ch])
		}
		if st.prevMode == modeHybrid && !(redundancy && celtToSilk && st.prevRedundancy) {
			st.celt.start = 0
			st.celt.decode(silenceFrame[:], pcm, f2_5, nil, celtAccum)
		}
	}
	if redundancy && !celtToSilk {
		st.celt.reset()
		st.celt.start = 0
		st.celt.decode(data[n:n+redundancyBytes], red, f5, nil, false)
		redundantRng = st.celt.rng
		o := ch * (frameSize - f2_5)
		smoothFade(pcm[o:], red[ch*f2_5:], pcm[o:], f2_5, ch)
	}
	if redundancy && celtToSilk && (st.prevMode != modeSILK || st.prevRedundancy) {
		copy(pcm[:f2_5*ch], red[:f2_5*ch])
		smoothFade(red[ch*f2_5:], pcm[ch*f2_5:], pcm[ch*f2_5:], f2_5, ch)
	}
	if transition {
		if audiosize >= f5 {
			copy(pcm[:ch*f2_5], trans[:ch*f2_5])
			smoothFade(trans[ch*f2_5:], pcm[ch*f2_5:], pcm[ch*f2_5:], f2_5, ch)
		} else {
			smoothFade(trans, pcm, pcm, f2_5, ch)
		}
	}
	if st.decodeGain != 0 {
		g := float32(glibcExp(0.6931471805599453094 * float64(float32(float32(6.48814081e-4)*float32(st.decodeGain)))))
		for i := range pcm[:frameSize*ch] {
			pcm[i] = float32(pcm[i] * g)
		}
	}
	if len(data) <= 1 {
		st.rangeFinal = 0
	} else {
		st.rangeFinal = st.rd.rng ^ redundantRng
	}
	st.prevMode = mode
	st.prevRedundancy = redundancy && !celtToSilk
	if celtErr != nil {
		return 0, celtErr
	}
	return audiosize, nil
}

var silenceFrame = [2]byte{0xff, 0xff}

// decodeNative is opus_decode_native without FEC: pkt (self-delimited
// unless last) into interleaved pcm, returning the samples and the
// bytes of pkt it took.
func (st *streamDecoder) decodeNative(pkt []byte, pcm []float32, frameSize int, selfDelimited, softClip bool) (int, int, error) {
	ch := st.channels
	if len(pkt) == 0 {
		if frameSize%(48000/400) != 0 {
			return 0, 0, ErrBadArg
		}
		count := 0
		for count < frameSize {
			n, err := st.decodeFrame(nil, pcm[count*ch:], frameSize-count)
			if err != nil {
				return 0, 0, err
			}
			count += n
		}
		st.lastPacketDuration = count
		return count, 0, nil
	}
	toc := pkt[0]
	p := &st.pp
	if err := parsePacket(pkt, selfDelimited, p); err != nil {
		return 0, 0, err
	}
	pfs := samplesPerFrame(toc, 48000)
	if p.count*pfs > frameSize {
		return 0, 0, ErrBufferTooSmall
	}
	st.mode = packetMode(toc)
	st.bandwidth = packetBandwidth(toc)
	st.frameSize = pfs
	st.streamChannels = packetChannels(toc)
	n := 0
	off := p.payload
	for i := range p.count {
		ret, err := st.decodeFrame(pkt[off:off+p.size[i]], pcm[n*ch:], frameSize-n)
		if err != nil {
			return 0, 0, err
		}
		off += p.size[i]
		n += ret
	}
	st.lastPacketDuration = n
	if softClip {
		softClipPCM(pcm[:n*ch], n, ch, &st.softclipMem)
	} else {
		st.softclipMem = [2]float32{}
	}
	return n, p.end, nil
}

// softClipPCM is opus_pcm_soft_clip.
func softClipPCM(x []float32, n, c int, mem *[2]float32) {
	if c < 1 || n < 1 {
		return
	}
	for i := range x[:n*c] {
		x[i] = fmax(-2, fmin(2, x[i]))
	}
	for ch := range c {
		a := mem[ch]
		at := func(i int) *float32 { return &x[i*c+ch] }
		for i := range n {
			v := at(i)
			if float32(*v*a) >= 0 {
				break
			}
			*v = *v + float32(float32(a**v)**v)
		}
		curr := 0
		x0 := *at(0)
		for {
			i := curr
			for ; i < n; i++ {
				if v := *at(i); v > 1 || v < -1 {
					break
				}
			}
			if i == n {
				a = 0
				break
			}
			peak := i
			start, end := i, i
			maxval := float32(math.Abs(float64(*at(i))))
			for start > 0 && float32(*at(i)**at(start - 1)) >= 0 {
				start--
			}
			for end < n && float32(*at(i)**at(end)) >= 0 {
				if v := float32(math.Abs(float64(*at(end)))); v > maxval {
					maxval = v
					peak = end
				}
				end++
			}
			special := start == 0 && float32(*at(i)**at(0)) >= 0
			a = (maxval - 1) / float32(maxval*maxval)
			a += float32(a * 2.4e-7)
			if *at(i) > 0 {
				a = -a
			}
			for k := start; k < end; k++ {
				v := at(k)
				*v = *v + float32(float32(a**v)**v)
			}
			if special && peak >= 2 {
				offset := x0 - *at(0)
				delta := offset / float32(peak)
				for k := curr; k < peak; k++ {
					offset -= delta
					v := at(k)
					*v += offset
					*v = fmax(-1, fmin(1, *v))
				}
			}
			curr = end
			if curr == n {
				break
			}
		}
		mem[ch] = a
	}
}
