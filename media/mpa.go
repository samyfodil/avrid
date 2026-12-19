package media

// id3v2End is where the ID3v2 tags at the start of b end, as FFmpeg skips
// them before probing any format (ff_id3v2_read_dict, consecutive tags
// included).
func id3v2End(b []byte) int {
	p := 0
	for p+10 <= len(b) && string(b[p:p+3]) == "ID3" && b[p+3] != 0xFF && b[p+4] != 0xFF &&
		b[p+6]&0x80 == 0 && b[p+7]&0x80 == 0 && b[p+8]&0x80 == 0 && b[p+9]&0x80 == 0 {
		size := int(b[p+6])<<21 | int(b[p+7])<<14 | int(b[p+8])<<7 | int(b[p+9])
		n := 10 + size
		if b[p+5]&0x10 != 0 {
			n += 10
		}
		if p+n > len(b) {
			return len(b)
		}
		p += n
	}
	return p
}

// mpaHeader is an MPEG audio frame header, as avpriv_mpegaudio_decode_header
// reads it.
type mpaHeader struct {
	lsf, mpeg25 bool
	layer       int
	rate        int
	bitRate     int
	size        int
	channels    int
}

var (
	mpaRates   = [3]int{44100, 48000, 32000}
	mpaBitRate = [2][3][15]int{
		{
			{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
			{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
		},
		{
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		},
	}
)

// mpaSameMask is the bits of a header that the frames of a stream share
// (MP3_MASK).
const mpaSameMask = 0xFFFE0CCF

func parseMPA(h uint32) (mpaHeader, bool) {
	var m mpaHeader
	if h&0xFFE00000 != 0xFFE00000 || h>>17&3 == 0 || h>>12&15 == 15 || h>>10&3 == 3 || h>>12&15 == 0 {
		return m, false
	}
	switch h >> 19 & 3 {
	case 0:
		m.lsf, m.mpeg25 = true, true
	case 1:
		return m, false
	case 2:
		m.lsf = true
	}
	m.layer = 4 - int(h>>17&3)
	m.rate = mpaRates[h>>10&3]
	if m.lsf {
		m.rate /= 2
		if m.mpeg25 {
			m.rate /= 2
		}
	}
	lsf := 0
	if m.lsf {
		lsf = 1
	}
	m.bitRate = mpaBitRate[lsf][m.layer-1][h>>12&15] * 1000
	pad := int(h >> 9 & 1)
	switch m.layer {
	case 1:
		m.size = (12*m.bitRate/m.rate + pad) * 4
	case 2:
		m.size = 144*m.bitRate/m.rate + pad
	default:
		m.size = 144*m.bitRate/(m.rate<<lsf) + pad
	}
	m.channels = 2
	if h>>6&3 == 3 {
		m.channels = 1
	}
	return m, true
}

// samples is how many samples a frame holds.
func (m mpaHeader) samples() int {
	switch {
	case m.layer == 1:
		return 384
	case m.layer == 3 && m.lsf:
		return 576
	}
	return 1152
}

func be32(b []byte, p int) (uint32, bool) {
	if p < 0 || p+4 > len(b) {
		return 0, false
	}
	return uint32(b[p])<<24 | uint32(b[p+1])<<16 | uint32(b[p+2])<<8 | uint32(b[p+3]), true
}

// sniffMP3 is whether b, past its ID3v2 tags, starts with MPEG audio
// frames: a Xing, Info or VBRI tag, or two frames in a row.
func sniffMP3(b []byte) bool {
	p := id3v2End(b)
	h, ok := be32(b, p)
	m, ok2 := parseMPA(h)
	if !ok || !ok2 {
		return false
	}
	if _, _, _, tag := mp3Tag(b[p:], m); tag && m.layer == 3 {
		return true
	}
	h2, ok := be32(b, p+m.size)
	return !ok && p+m.size == len(b) || ok && h2&mpaSameMask == h&mpaSameMask
}

// probeFrames is how many frames FFmpeg reads probing a raw audio stream
// (AVFormatContext.max_ts_probe), whose average bit rate gives its
// duration when nothing else does.
const probeFrames = 50

// openMP3 demuxes an MPEG audio file as FFmpeg's mp3 demuxer does: its
// duration from a Xing, Info or VBRI tag's frame count, less LAME's
// encoder delay and padding, or else from the file's size at the average
// bit rate of the frames probed.
func openMP3(b []byte) (*File, error) {
	start := id3v2End(b)
	h, _ := be32(b, start)
	first, ok := parseMPA(h)
	if !ok {
		return nil, ErrFormat
	}
	spf := first.samples()
	frames, startPad, endPad, isTag := -1, 0, 0, false
	if first.layer == 3 {
		frames, startPad, endPad, isTag = mp3Tag(b[start:], first)
	}
	data := start
	if isTag {
		data += first.size
	}
	// Junk before the first two frames in a row, as mp3_read_header skips.
	for i := 0; i < 64*1024 && data+i+4 <= len(b); i++ {
		h, _ := be32(b, data+i)
		m, ok := parseMPA(h)
		if !ok {
			continue
		}
		if h2, ok := be32(b, data+i+m.size); ok && h2&mpaSameMask == h&mpaSameMask {
			data += i
			break
		}
	}
	f := &File{Container: "mp3", Tracks: []Track{{Number: 1, Kind: Audio, Codec: MP3, Default: true, Rate: first.rate, Channels: first.channels}}}
	if first.layer != 3 {
		f.Tracks[0].Codec = invalidCodec
	}
	at := func(n int64) Time { return Time((n*1e6 + int64(first.rate)/2) / int64(first.rate)) }
	var n int64
	var heads []mpaHeader
	var offs []int
	for p := data; p+4 <= len(b); {
		h, _ := be32(b, p)
		m, ok := parseMPA(h)
		if !ok || p+m.size > len(b) || m.size < 4 {
			break
		}
		heads, offs = append(heads, m), append(offs, p)
		pts := at(n)
		k := int64(m.samples())
		f.Frames = append(f.Frames, Frame{PTS: pts, DTS: pts, Dur: at(n+k) - pts, Key: true, Data: b[p : p+m.size]})
		n += k
		p += m.size
	}
	var dur Time
	if frames > 0 {
		dur = at(int64(frames)*int64(spf) - int64(startPad) - int64(endPad))
	} else {
		// mpegaudio_parser averages the bit rates of the headers in the
		// 1024-byte packets mp3_read_packet reads, until the probe has
		// its frames.
		upto := len(heads)
		if len(heads) > probeFrames {
			end := offs[probeFrames-1] + heads[probeFrames-1].size
			read := data + (end-data+1023)/1024*1024
			upto = 0
			for upto < len(heads) && offs[upto]+4 <= read {
				upto++
			}
		}
		rates := make([]int, upto)
		for i := range rates {
			rates[i] = heads[i].bitRate
		}
		dur = sizeDuration(int64(len(b)-data), averageRate(rates), 14112000)
	}
	f.finish(dur, 0)
	f.Start = 0
	return f, nil
}

// mp3Tag reads the Xing, Info or VBRI tag in the first frame of b, whose
// header is m: the stream's frame count (-1 if it gives none), LAME's
// encoder delay and padding, and whether the frame is a tag.
func mp3Tag(b []byte, m mpaHeader) (frames, startPad, endPad int, tag bool) {
	off := 4 + 32
	switch {
	case m.lsf && m.channels == 1:
		off = 4 + 9
	case m.lsf || m.channels == 1:
		off = 4 + 17
	}
	r := &rd{b: b}
	r.skip(off)
	v := string(r.take(4))
	if v == "Xing" || v == "Info" {
		frames = -1
		flags := r.u32()
		if flags&1 != 0 {
			frames = int(r.u32())
		}
		if flags&2 != 0 {
			r.skip(4)
		}
		if flags&4 != 0 {
			r.skip(100)
		}
		if flags&8 != 0 {
			r.skip(4)
		}
		version := string(r.take(9))
		r.skip(1 + 1 + 4 + 2 + 2 + 1 + 1)
		pads := r.take(3)
		if !r.short && len(version) >= 4 && (version[:4] == "LAME" || version[:4] == "Lavf" || version[:4] == "Lavc") {
			v := int(pads[0])<<16 | int(pads[1])<<8 | int(pads[2])
			startPad, endPad = v>>12, v&4095
		}
		return frames, startPad, endPad, true
	}
	r = &rd{b: b}
	r.skip(4 + 32)
	if string(r.take(4)) == "VBRI" && r.u16() == 1 {
		r.skip(4 + 4)
		if n := r.u32(); !r.short {
			return int(n), 0, 0, true
		}
	}
	return -1, 0, 0, false
}

// averageRate is the running average of bit rates FFmpeg's audio parsers
// keep, in integers: avctx->bit_rate += (rate - avctx->bit_rate) / n.
func averageRate(rates []int) int64 {
	var avg int64
	for i, r := range rates {
		avg += (int64(r) - avg) / int64(i+1)
	}
	return avg
}

// sizeDuration is how long size bytes last at bitRate, in a stream of
// time base 1/scale, as estimate_timings_from_bit_rate gives it, or NoTime
// without a rate.
func sizeDuration(size, bitRate, scale int64) Time {
	if bitRate <= 0 || size <= 0 {
		return NoTime
	}
	ticks := (size*8*scale + bitRate/2) / bitRate
	return rescale(ticks, scale)
}

// adtsRates are the sampling frequencies an ADTS header indexes.
var adtsRates = [...]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

type adtsHeader struct {
	size, rate, samples, channels, profile int
}

func parseADTS(b []byte, p int) (adtsHeader, bool) {
	var a adtsHeader
	if p < 0 || p+7 > len(b) || b[p] != 0xFF || b[p+1]&0xF6 != 0xF0 {
		return a, false
	}
	ri := int(b[p+2] >> 2 & 15)
	if ri >= len(adtsRates) {
		return a, false
	}
	a.profile = int(b[p+2] >> 6)
	a.rate = adtsRates[ri]
	a.channels = int(b[p+2]&1)<<2 | int(b[p+3]>>6)
	a.size = int(b[p+3]&3)<<11 | int(b[p+4])<<3 | int(b[p+5]>>5)
	a.samples = (int(b[p+6]&3) + 1) * 1024
	if a.size < 7 {
		return a, false
	}
	return a, true
}

// sniffADTS is whether b, past its ID3v2 tags, starts with two ADTS
// frames in a row.
func sniffADTS(b []byte) bool {
	p := id3v2End(b)
	a, ok := parseADTS(b, p)
	if !ok {
		return false
	}
	_, ok = parseADTS(b, p+a.size)
	return ok || p+a.size == len(b)
}

// openADTS demuxes raw AAC in ADTS frames, whose duration FFmpeg only
// estimates: the file's size at the average bit rate of its first frames
// (adts_aac_read_header, aac_ac3_parser).
func openADTS(b []byte) (*File, error) {
	start := id3v2End(b)
	first, ok := parseADTS(b, start)
	if !ok {
		return nil, ErrFormat
	}
	f := &File{Container: "aac", Tracks: []Track{{Number: 1, Kind: Audio, Codec: MPEG4AAC, Default: true, Rate: first.rate, Channels: first.channels}}}
	var rates []int
	var n int64
	at := func(n int64) Time { return Time((n*1e6 + int64(first.rate)/2) / int64(first.rate)) }
	for p := start; ; {
		a, ok := parseADTS(b, p)
		if !ok || p+a.size > len(b) {
			break
		}
		if len(rates) < probeFrames {
			rates = append(rates, a.size*8*a.rate/a.samples)
		}
		pts := at(n)
		f.Frames = append(f.Frames, Frame{PTS: pts, DTS: pts, Dur: at(n+int64(a.samples)) - pts, Key: true, Data: b[p : p+a.size]})
		n += int64(a.samples)
		p += a.size
	}
	f.finish(sizeDuration(int64(len(b)-start), averageRate(rates), 28224000), 0)
	return f, nil
}
