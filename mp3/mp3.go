// Package mp3 decodes MPEG-1, 2 and 2.5 audio layers I, II and III as
// FFmpeg's fixed-point mp3 decoder (libavcodec mpegaudiodec_fixed.c)
// does, bit for bit: Chrome decodes MP3 with it, into 16-bit samples.
package mp3

import "errors"

// ErrData is a packet the decoder rejects, as AVERROR_INVALIDDATA.
var ErrData = errors.New("mp3: invalid data")

// padding is AV_INPUT_BUFFER_PADDING_SIZE, the zeros after a packet.
const padding = 64

type granule struct {
	scfsi             int
	part23Length      int
	bigValues         int
	globalGain        int
	scalefacCompress  int
	blockType         int
	switchPoint       int
	tableSelect       [3]int
	subblockGain      [3]int
	scalefacScale     int
	count1TableSelect int
	regionSize        [3]int
	preflag           int
	shortStart        int
	longEnd           int
	scaleFactors      [40]uint8
	sbHybrid          [576]int32
}

// Decoder is MPADecodeContext.
type Decoder struct {
	// MPA_DECODE_HEADER
	frameSize, errorProtection, layer, sampleRate, sampleRateIndex int
	bitRate, nbChannels, mode, modeExt, lsf                        int

	lastBuf     [lastBufSize + padding]byte
	lastBufSize int
	extrasize   int
	gb, inGb    bitReader
	synthBuf    [2][1024]int32
	synthOff    [2]int
	sbSamples   [2][36 * sbLimit]int32
	mdctBuf     [2][sbLimit * 18]int32
	granules    [2][2]granule
	dither      int32
	exponents   [576]int16
	tmp         [576]int32

	rate    int // AVCodecContext.sample_rate once a frame decodes
	pkt     []byte
	pcm     [2][]int16
	pending error
}

// NewDecoder makes a decoder, as decode_init does.
func NewDecoder() *Decoder { return &Decoder{} }

// Reset forgets the stream, as flush does.
func (d *Decoder) Reset() {
	d.synthBuf = [2][1024]int32{}
	d.mdctBuf = [2][sbLimit * 18]int32{}
	d.lastBufSize = 0
	d.dither = 0
	d.pending = nil
}

// Rate is the sample rate of the last frame decoded.
func (d *Decoder) Rate() int { return d.rate }

// Decode decodes the frames packet p holds, as avcodec_send_packet and
// avcodec_receive_frame do: their samples, one slice per channel, which
// stay valid until the next call; none if p holds no frame. On an error
// after some frames, it gives those and returns the error next time, as
// Chrome stops at the frame that fails.
func (d *Decoder) Decode(p []byte) ([][]int16, error) {
	if err := d.pending; err != nil {
		d.pending = nil
		return nil, err
	}
	d.pkt = append(append(d.pkt[:0], p...), make([]byte, padding)...)
	d.pcm[0], d.pcm[1] = d.pcm[0][:0], d.pcm[1][:0]
	ch := 0
	for off := 0; off < len(p); {
		n, got, err := d.decodeFrame(d.pkt[off:], len(p)-off, ch)
		if err != nil {
			if ch == 0 {
				return nil, err
			}
			d.pending = err
			break
		}
		if got {
			ch = d.nbChannels
		}
		off += n
	}
	if ch == 0 {
		return nil, nil
	}
	return d.pcm[:ch], nil
}

// errChannels ends a packet whose frames change channels; Chrome stops
// at such a frame.
var errChannels = errors.New("mp3: channels change")

// decodeFrame is decode_frame on the n bytes of buf, which padding
// follows: the bytes it takes and whether it gave a frame.
func (d *Decoder) decodeFrame(buf []byte, n, channels int) (int, bool, error) {
	size, skipped := n, 0
	for size > 0 && buf[skipped] == 0 {
		size--
		skipped++
	}
	buf = buf[skipped:]
	if size < 4 {
		return 0, false, ErrData
	}
	h := uint32(buf[0])<<24 | uint32(buf[1])<<16 | uint32(buf[2])<<8 | uint32(buf[3])
	if h>>8 == 'T'<<16|'A'<<8|'G' {
		return size + skipped, false, nil
	}
	switch d.decodeHeader(h) {
	case -1:
		return 0, false, ErrData
	case 1:
		d.frameSize = -1
		return 0, false, ErrData
	}
	if channels != 0 && channels != d.nbChannels {
		return 0, false, errChannels
	}
	if d.frameSize <= 0 {
		return 0, false, ErrData
	}
	size = min(size, d.frameSize)
	if d.decodeMP(buf, size) < 0 {
		if size == n {
			return 0, false, ErrData
		}
		d.frameSize = 0
		return size + skipped, false, nil
	}
	d.rate = d.sampleRate
	d.frameSize = 0
	return size + skipped, true, nil
}

// decodeHeader is avpriv_mpegaudio_decode_header: -1 for no header, 1
// for free format.
func (d *Decoder) decodeHeader(h uint32) int {
	if h&0xffe00000 != 0xffe00000 || h&(3<<19) == 1<<19 || h&(3<<17) == 0 ||
		h&(0xf<<12) == 0xf<<12 || h&(3<<10) == 3<<10 {
		return -1
	}
	mpeg25 := 0
	if h&(1<<20) != 0 {
		d.lsf = int(h>>19&1) ^ 1
	} else {
		d.lsf, mpeg25 = 1, 1
	}
	d.layer = 4 - int(h>>17&3)
	sri := int(h >> 10 & 3)
	rate := freqTab[sri] >> (d.lsf + mpeg25)
	d.sampleRateIndex = sri + 3*(d.lsf+mpeg25)
	d.errorProtection = int(h>>16&1) ^ 1
	d.sampleRate = rate
	bri, pad := int(h>>12&15), int(h>>9&1)
	d.mode, d.modeExt = int(h>>6&3), int(h>>4&3)
	d.nbChannels = 2
	if d.mode == modeMono {
		d.nbChannels = 1
	}
	if bri == 0 {
		return 1
	}
	fs := bitrateTab[d.lsf][d.layer-1][bri]
	d.bitRate = fs * 1000
	switch d.layer {
	case 1:
		fs = (fs*12000/rate + pad) * 4
	case 2:
		fs = fs*144000/rate + pad
	default:
		fs = fs*144000/(rate<<d.lsf) + pad
	}
	d.frameSize = fs
	return 0
}

// decodeMP is mp_decode_frame on the size bytes of the frame at buf.
func (d *Decoder) decodeMP(buf []byte, size int) int {
	d.gb.init(buf[4:], (size-4)*8)
	if d.errorProtection != 0 {
		d.gb.bits(16)
	}
	var frames, samples int
	switch d.layer {
	case 1:
		samples, frames = 384, d.layer1()
	case 2:
		samples, frames = 1152, d.layer2()
	default:
		samples = 1152 >> d.lsf
		frames = d.layer3()
		d.lastBufSize = 0
		if d.inGb.ok {
			d.gb.align()
			i := d.gb.left()>>3 - d.extrasize
			if i >= 0 && i <= backstepSize {
				o := d.gb.index >> 3
				copy(d.lastBuf[:i], d.gb.buf[o:o+i])
				d.lastBufSize = i
			}
			d.gb = d.inGb
			d.inGb.ok = false
			d.extrasize = 0
		}
		d.gb.align()
		i := d.gb.left()>>3 - d.extrasize
		if i < 0 || i > backstepSize || frames < 0 {
			i = min(backstepSize, size-4)
		}
		copy(d.lastBuf[d.lastBufSize:], d.gb.buf[size-4-i:size-4])
		d.lastBufSize += i
	}
	if frames < 0 {
		return frames
	}
	for ch := 0; ch < d.nbChannels; ch++ {
		o := len(d.pcm[ch])
		d.pcm[ch] = grow(d.pcm[ch], samples)
		out := d.pcm[ch][o:]
		for i := 0; i < frames; i++ {
			off := d.synthOff[ch]
			buf := d.synthBuf[ch][off:]
			dct32(buf, d.sbSamples[ch][i*sbLimit:])
			applyWindow(buf, &d.dither, out[i*32:], 1)
			d.synthOff[ch] = (off - 32) & 511
		}
	}
	return frames
}

func grow(s []int16, n int) []int16 {
	if len(s)+n > cap(s) {
		t := make([]int16, len(s), 2*cap(s)+n)
		copy(t, s)
		s = t
	}
	return s[:len(s)+n]
}
