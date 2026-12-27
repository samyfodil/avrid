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
	if mp3Tag(b, p, m).tag && m.layer == 3 {
		return true
	}
	h2, ok := be32(b, p+m.size)
	return !ok && p+m.size == len(b) || ok && h2&mpaSameMask == h&mpaSameMask || mp3Chain(b[p:]) >= 7
}

// mp3Chain is how many frames follow each other from the start of b, as
// mp3_read_probe counts them: up to one whose bytes hold the header more
// than twice.
func mp3Chain(b []byte) int {
	n := 0
	for p := 0; p+4 < len(b); n++ {
		h, _ := be32(b, p)
		m, ok := parseMPA(h)
		if !ok {
			break
		}
		emu := 0
		for q := p + 4; q < min(p+m.size, len(b)-4); q++ {
			if v, _ := be32(b, q); v&mpaSameMask == h&mpaSameMask {
				emu++
			}
		}
		if emu > 2 {
			break
		}
		if p+m.size > len(b)-4 {
			return n + 1
		}
		p += m.size
	}
	return n
}

// probeFrames is how many frames FFmpeg reads probing a raw audio stream
// (AVFormatContext.max_ts_probe), whose average bit rate gives its
// duration when nothing else does.
const probeFrames = 50

// openMP3 demuxes an MPEG audio file as FFmpeg's mp3 demuxer and
// mpegaudio parser do: its duration from a Xing, Info or VBRI tag's frame
// count, less LAME's encoder delay and padding, or else from the file's
// size at the average bit rate of the frames probed; its packets, a frame
// each with the bytes before it, and the samples LAME's delay and padding
// trim from them.
func openMP3(b []byte) (*File, error) {
	start := id3v2End(b)
	h, _ := be32(b, start)
	first, ok := parseMPA(h)
	if !ok {
		return nil, ErrFormat
	}
	spf := first.samples()
	var tags mp3Tags
	if first.layer == 3 {
		tags = mp3Tag(b, start, first)
	}
	frames := tags.frames
	data := start
	if tags.frames > 0 || tags.size > 0 {
		data += first.size
	}
	// Junk before the first two frames in a row, as mp3_read_header skips
	// it; running out of file looking for them fails.
	for i := 0; i < 64*1024; i++ {
		h, ok := be32(b, data+i)
		if !ok {
			return nil, ErrFormat
		}
		m, ok := parseMPA(h)
		if !ok {
			continue
		}
		if h2, ok := be32(b, data+i+m.size); ok && h2&mpaSameMask == h&mpaSameMask {
			if _, ok := parseMPA(h2); ok {
				data += i
				break
			}
		}
	}
	f := &File{Container: "mp3", Tracks: []Track{{Number: 1, Kind: Audio, Codec: MP3, Default: true}}}
	at := func(n int64) Time { return Time((n*1e6 + int64(first.rate)/2) / int64(first.rate)) }
	var heads []mpaHeader
	var offs []int
	for p := data; p+4 <= len(b); {
		h, _ := be32(b, p)
		m, ok := parseMPA(h)
		if !ok || p+m.size > len(b) || m.size < 4 {
			break
		}
		heads, offs = append(heads, m), append(offs, p)
		p += m.size
	}
	f.Frames = mp3Packets(b, data, first.rate, tags)
	t := &f.Tracks[0]
	t.Codec, t.Rate, t.Channels = mp3Stream(f.Frames)
	var dur Time
	if frames > 0 {
		dur = at(int64(frames)*int64(spf) - int64(tags.startPad) - int64(tags.endPad))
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

// mp3Packets splits the frames from data on into packets as the
// mpegaudio parser does: each runs from the end of the one before to the
// end of the next frame, the last frame cut short included, and trailing
// bytes with no frame are dropped. The first packet skips LAME's encoder
// delay and the decoder's, and those past the stream's last sample are
// padded off, as read_frame_internal has the decoder do.
func mp3Packets(b []byte, data, rate int, tags mp3Tags) []Frame {
	var frames []Frame
	var n int64
	at := func(n int64) Time { return Time((n*1e6 + int64(rate)/2) / int64(rate)) }
	for from := data; from < len(b); {
		h := -1
		var m mpaHeader
		for i := from; i+4 <= len(b); i++ {
			v, _ := be32(b, i)
			if mm, ok := parseMPA(v); ok && mm.size >= 4 {
				h, m = i, mm
				break
			}
		}
		if h < 0 {
			break
		}
		end := min(h+m.size, len(b))
		k := int64(m.samples())
		pts := at(n)
		fr := Frame{PTS: pts, DTS: pts, Dur: at(n+k) - pts, Key: true, Data: b[from:end]}
		if n == 0 && tags.startSkip > 0 {
			fr.Trim, fr.Skip = true, uint32(tags.startSkip)
		}
		if tags.firstDiscard != 0 && n+k >= tags.firstDiscard && n < tags.lastDiscard {
			fr.Trim, fr.Pad = true, uint32(min(n+k-tags.firstDiscard, k))
		}
		frames = append(frames, fr)
		n += k
		from = end
	}
	return frames
}

// mp3Stream is the codec, rate and channels the stream of MP3 packets
// frames has once avformat_find_stream_info has read its probe: those of
// the last header the mpegaudio parser takes in them, one once its
// header_count passes 0, or 1 for a layer other than the codec's so far;
// the count starts again past junk between frames and a change of
// version, layer or rate. Decoding the first packet gives its frame's.
func mp3Stream(frames []Frame) (Codec, int, int) {
	codec, layer := MP3, 3
	var rate, channels, count int
	var last uint32
	for i, fr := range frames[:min(len(frames), probeFrames)] {
		j := 0
		var h uint32
		var m mpaHeader
		for ; j+4 <= len(fr.Data); j++ {
			v, _ := be32(fr.Data, j)
			if mm, ok := parseMPA(v); ok && mm.size >= 4 {
				h, m = v, mm
				break
			}
		}
		if j >= 2 {
			count = -2
		}
		const same = 0xffe00000 | 3<<19 | 3<<17 | 3<<10
		if last != 0 && h&same != last&same {
			count = -3
		}
		last = h
		count++
		threshold := 0
		if m.layer != layer {
			threshold = 1
		}
		if count > threshold || i == 0 {
			rate, channels = m.rate, m.channels
		}
		if count > threshold {
			layer = m.layer
		}
	}
	if layer != 3 {
		codec = invalidCodec
	}
	return codec, rate, channels
}

// mp3Tags is what the tag in an MPEG audio file's first frame says, as
// mp3_parse_vbr_tags reads it.
type mp3Tags struct {
	// tag is whether the frame holds a Xing, Info or VBRI tag; frames
	// and size are the stream's frame count and size it gives, 0 if
	// none.
	tag          bool
	frames       int
	size         int
	startPad     int
	endPad       int
	startSkip    int
	firstDiscard int64
	lastDiscard  int64
}

// mp3Tag reads the Xing, Info or VBRI tag in the frame at b[base:],
// whose header is m, as mp3_parse_info_tag and mp3_parse_vbri_tag do:
// the stream's frame count and size, unless a size smaller than the file
// shows another file follows; and LAME's encoder delay and padding,
// which the decoder's 529 samples of delay add to.
func mp3Tag(b []byte, base int, m mpaHeader) mp3Tags {
	var t mp3Tags
	off := 4 + 32
	switch {
	case m.lsf && m.channels == 1:
		off = 4 + 9
	case m.lsf || m.channels == 1:
		off = 4 + 17
	}
	r := &rd{b: b[base:]}
	r.skip(off)
	if v := string(r.take(4)); v == "Xing" || v == "Info" {
		t.tag = true
		flags := r.u32()
		if flags&1 != 0 {
			t.frames = int(r.u32())
		}
		if flags&2 != 0 {
			t.size = int(r.u32())
		}
		if fsize := len(b) - base - 4; fsize > 0 && t.size > 0 {
			lo, hi := min(fsize, t.size), max(fsize, t.size)
			if fsize > t.size && hi-lo > lo>>4 {
				t.frames = 0
			}
		}
		if flags&4 != 0 {
			r.skip(100)
		}
		if flags&8 != 0 {
			r.skip(4)
		}
		version := r.take(9)
		r.skip(1 + 1 + 4 + 2 + 2 + 1 + 1)
		pads := r.take(3)
		if !r.short && (string(version[:4]) == "LAME" || string(version[:4]) == "Lavf" || string(version[:4]) == "Lavc") {
			v := int(pads[0])<<16 | int(pads[1])<<8 | int(pads[2])
			t.startPad, t.endPad = v>>12, v&4095
			t.startSkip = t.startPad + 528 + 1
			if t.frames > 0 {
				spf := int64(m.samples())
				t.firstDiscard = int64(-t.endPad+528+1) + int64(t.frames)*spf
				t.lastDiscard = int64(t.frames) * spf
			}
		}
	}
	r = &rd{b: b[base:]}
	r.skip(4 + 32)
	if string(r.take(4)) == "VBRI" && r.u16() == 1 {
		r.skip(4)
		size, frames := r.u32(), r.u32()
		if !r.short {
			t.tag, t.size, t.frames = true, int(size), int(frames)
		}
	}
	return t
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

// adtsResync is where adts_aac_resync finds the next 12-bit sync word
// from p on, -1 if none.
func adtsResync(b []byte, p int) int {
	for q := p; q+1 < len(b); q++ {
		if b[q] == 0xFF && b[q+1]&0xF0 == 0xF0 {
			return q
		}
	}
	return -1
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
		if !ok && p+10 <= len(b) && !(b[p] == 0xFF && b[p+1]&0xF0 == 0xF0) {
			// adts_aac_read_packet skips ID3v2 tags between frames, and
			// resyncs past other data from the 10 bytes it read.
			if n := id3v2End(b[p:]); n > 0 {
				p += n
				continue
			}
			if p = adtsResync(b, p+10); p >= 0 {
				continue
			}
		}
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
