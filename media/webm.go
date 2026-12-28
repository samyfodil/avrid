package media

import (
	"encoding/binary"
	"math"
)

// Matroska element IDs (https://www.matroska.org/technical/elements.html).
const (
	idEBML            = 0x1A45DFA3
	idDocType         = 0x4282
	idSegment         = 0x18538067
	idInfo            = 0x1549A966
	idTimecodeScale   = 0x2AD7B1
	idDuration        = 0x4489
	idTracks          = 0x1654AE6B
	idTrackEntry      = 0xAE
	idTrackNumber     = 0xD7
	idTrackType       = 0x83
	idFlagEnabled     = 0xB9
	idFlagDefault     = 0x88
	idDefaultDuration = 0x23E383
	idCodecID         = 0x86
	idCodecPrivate    = 0x63A2
	idCodecDelay      = 0x56AA
	idName            = 0x536E
	idLanguage        = 0x22B59C
	idVideo           = 0xE0
	idPixelWidth      = 0xB0
	idPixelHeight     = 0xBA
	idDisplayWidth    = 0x54B0
	idDisplayHeight   = 0x54BA
	idDisplayUnit     = 0x54B2
	idColour          = 0x55B0
	idMatrixCoeffs    = 0x55B1
	idRange           = 0x55B9
	idTransferChars   = 0x55BA
	idPrimaries       = 0x55BB
	idAudio           = 0xE1
	idSampling        = 0xB5
	idChannels        = 0x9F
	idBitDepth        = 0x6264
	idContentEncs     = 0x6D80
	idCluster         = 0x1F43B675
	idTimecode        = 0xE7
	idSimpleBlock     = 0xA3
	idBlockGroup      = 0xA0
	idBlock           = 0xA1
	idBlockDuration   = 0x9B
	idReferenceBlock  = 0xFB
	idDiscardPadding  = 0x75A2
	idAlphaMode       = 0x53C0
	idBlockAdditions  = 0x75A1
	idBlockMore       = 0xA6
	idBlockAddID      = 0xEE
	idBlockAdditional = 0xA5
)

// webmColour is a Colour element's color space, as WebMColourParser
// reads it.
func webmColour(b []byte) Color {
	c := Color{Primaries: 2, Transfer: 2, Matrix: 2}
	ebmlEach(b, func(id uint32, v []byte) {
		n := min(ebmlUint(v), 255)
		switch id {
		case idMatrixCoeffs:
			c.Matrix = uint8(n)
		case idRange:
			c.Range = uint8(n)
		case idTransferChars:
			c.Transfer = uint8(n)
		case idPrimaries:
			c.Primaries = uint8(n)
		}
	})
	return c
}

// unknownSize is an element size of all ones, which live streams give
// segments and clusters whose end they do not know.
const unknownSize = -1

// ebmlVint reads an EBML variable-size integer at b: its value, its
// length, and whether it is all ones; n is 0 if b is too short, -1 if it
// is no integer.
func ebmlVint(b []byte, keepMarker bool) (v int64, n int, ones bool) {
	if len(b) == 0 {
		return 0, 0, false
	}
	l := 1
	for m := byte(0x80); l <= 8 && b[0]&m == 0; m >>= 1 {
		l++
	}
	if l > 8 {
		return 0, -1, false
	}
	if len(b) < l {
		return 0, 0, false
	}
	first := b[0]
	if !keepMarker {
		first &= 0xFF >> l
	}
	v = int64(first)
	all := first == 0xFF>>l
	for i := 1; i < l; i++ {
		v = v<<8 | int64(b[i])
		all = all && b[i] == 0xFF
	}
	return v, l, all
}

// ebmlHeader reads the ID and size of the element at b: n is the header's
// length, 0 if b is too short, -1 if b is no element.
func ebmlHeader(b []byte) (id uint32, size int64, n int) {
	v, l, _ := ebmlVint(b, true)
	if l <= 0 {
		return 0, 0, l
	}
	if l > 4 {
		return 0, 0, -1
	}
	s, m, ones := ebmlVint(b[l:], false)
	if m <= 0 {
		return 0, 0, m
	}
	if ones {
		s = unknownSize
	}
	return uint32(v), s, l + m
}

// ebmlUint and ebmlFloat read unsigned integer and float element data.
func ebmlUint(b []byte) uint64 {
	var v uint64
	for _, c := range b[:min(len(b), 8)] {
		v = v<<8 | uint64(c)
	}
	return v
}

func ebmlFloat(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}

// ebmlEach calls f with each child element of data b, stopping at one cut
// short.
func ebmlEach(b []byte, f func(id uint32, data []byte)) {
	for len(b) > 0 {
		id, size, n := ebmlHeader(b)
		if n <= 0 || size < 0 || int64(len(b)-n) < size {
			return
		}
		f(id, b[n:n+int(size)])
		b = b[n+int(size):]
	}
}

// webmParser reads a WebM byte stream as it arrives: the header, then the
// segment's info and tracks, then clusters of blocks, each block handed
// on once all of it is there.
type webmParser struct {
	buf   []byte
	state int
	// segEnd and clusterEnd are where the segment and the open cluster
	// end in buf, or unknownSize.
	segEnd, clusterEnd int64
	inCluster          bool
	clusterTime        int64
	hasClusterTime     bool

	scale    int64 // nanoseconds per timecode tick
	duration float64
	tracks   []Track
	byNumber map[int]int
	gotInfo  bool
	gotTrack bool

	frames []Frame
	// last is each track's last block, held until the next one gives its
	// duration.
	last map[int]int
	err  bool
}

const (
	webmHeader = iota
	webmSegment
	webmBody
)

func newWebMParser() *webmParser {
	return &webmParser{scale: 1000000, duration: -1, byNumber: map[int]int{}, last: map[int]int{}, segEnd: unknownSize, clusterEnd: unknownSize}
}

// append parses what of b, added to what came before, it can; false is a
// stream that is no WebM.
func (p *webmParser) append(b []byte) bool {
	p.buf = append(p.buf, b...)
	off := 0
	for !p.err {
		n := p.step(p.buf[off:], int64(off))
		if n == 0 {
			break
		}
		off += n
	}
	if off > 0 {
		p.buf = append(p.buf[:0], p.buf[off:]...)
		p.segEnd = shift(p.segEnd, off)
		p.clusterEnd = shift(p.clusterEnd, off)
	}
	return !p.err
}

func shift(end int64, by int) int64 {
	if end == unknownSize {
		return end
	}
	return end - int64(by)
}

// step parses one element at b, which starts at offset at of buf: what it
// consumed, 0 if it needs more bytes.
func (p *webmParser) step(b []byte, at int64) int {
	if p.inCluster && p.clusterEnd != unknownSize && at >= p.clusterEnd {
		p.inCluster = false
	}
	id, size, n := ebmlHeader(b)
	if n < 0 {
		p.err = true
		return 0
	}
	if n == 0 {
		return 0
	}
	whole := func() []byte {
		if size < 0 || int64(len(b)-n) < size {
			return nil
		}
		return b[n : n+int(size)]
	}
	switch p.state {
	case webmHeader:
		if id != idEBML {
			p.err = true
			return 0
		}
		d := whole()
		if d == nil {
			if size < 0 {
				p.err = true
			}
			return 0
		}
		doc := ""
		ebmlEach(d, func(id uint32, v []byte) {
			if id == idDocType {
				doc = string(v)
			}
		})
		if doc != "webm" && doc != "matroska" {
			p.err = true
			return 0
		}
		p.state = webmSegment
		return n + int(size)
	case webmSegment:
		if id != idSegment {
			// Void and other top-level elements before the segment.
			d := whole()
			if d == nil {
				if size < 0 {
					p.err = true
				}
				return 0
			}
			return n + int(size)
		}
		p.state = webmBody
		if size != unknownSize {
			p.segEnd = at + int64(n) + size
		}
		return n
	}
	switch id {
	case idCluster:
		if !p.gotTrack {
			p.err = true
			return 0
		}
		p.inCluster, p.hasClusterTime = true, false
		p.clusterEnd = unknownSize
		if size != unknownSize {
			p.clusterEnd = at + int64(n) + size
		}
		return n
	case idSegment:
		p.err = true
		return 0
	}
	if p.inCluster && size == unknownSize {
		p.err = true
		return 0
	}
	d := whole()
	if d == nil {
		return 0
	}
	switch id {
	case idInfo:
		p.info(d)
	case idTracks:
		p.readTracks(d)
	case idTimecode:
		if p.inCluster {
			p.clusterTime, p.hasClusterTime = int64(ebmlUint(d)), true
		}
	case idSimpleBlock:
		if p.inCluster {
			p.block(d, true, -1, 0, false, nil)
		}
	case idBlockGroup:
		if p.inCluster {
			p.group(d)
		}
	}
	return n + int(size)
}

func (p *webmParser) info(d []byte) {
	p.gotInfo = true
	ebmlEach(d, func(id uint32, v []byte) {
		switch id {
		case idTimecodeScale:
			if s := int64(ebmlUint(v)); s > 0 {
				p.scale = s
			}
		case idDuration:
			if f := ebmlFloat(v); f > 0 && !math.IsInf(f, 0) {
				p.duration = f
			}
		}
	})
}

func (p *webmParser) readTracks(d []byte) {
	p.gotTrack = true
	ebmlEach(d, func(id uint32, e []byte) {
		if id != idTrackEntry {
			return
		}
		t := Track{Default: true, Lang: "eng", duration: NoTime}
		typ := 0
		var codec string
		dispW, dispH, unit := 0, 0, 0
		ebmlEach(e, func(id uint32, v []byte) {
			switch id {
			case idTrackNumber:
				t.Number = int(ebmlUint(v))
			case idTrackType:
				typ = int(ebmlUint(v))
			case idFlagDefault:
				t.Default = ebmlUint(v) != 0
			case idDefaultDuration:
				t.duration = Time(ebmlUint(v) / 1000)
			case idCodecID:
				codec = string(v)
			case idCodecPrivate:
				t.Private = v
			case idCodecDelay:
				t.Delay = Time(ebmlUint(v) / 1000)
			case idName:
				t.Name = string(v)
			case idLanguage:
				t.Lang = string(v)
			case idContentEncs:
				t.Encrypted = true
			case idVideo:
				ebmlEach(v, func(id uint32, v []byte) {
					switch id {
					case idPixelWidth:
						t.CodedW = int(ebmlUint(v))
					case idPixelHeight:
						t.CodedH = int(ebmlUint(v))
					case idDisplayWidth:
						dispW = int(ebmlUint(v))
					case idDisplayHeight:
						dispH = int(ebmlUint(v))
					case idDisplayUnit:
						unit = int(ebmlUint(v))
					case idColour:
						t.Color = webmColour(v)
					case idAlphaMode:
						t.alphaMode = ebmlUint(v)
					}
				})
			case idAudio:
				t.Channels = 1
				ebmlEach(v, func(id uint32, v []byte) {
					switch id {
					case idSampling:
						t.Rate = int(ebmlFloat(v))
					case idChannels:
						t.Channels = int(ebmlUint(v))
					case idBitDepth:
						t.Bits = int(ebmlUint(v))
					}
				})
			}
		})
		switch typ {
		case 1:
			t.Kind = Video
		case 2:
			t.Kind = Audio
		case 0x11:
			t.Kind = Text
		default:
			return
		}
		t.Codec = webmCodec(codec)
		// matroska_parse_tracks tags a stream alpha_mode 1 for any
		// AlphaMode but 0.
		t.Alpha = t.alphaMode != 0
		t.Width, t.Height = t.CodedW, t.CodedH
		if unit == 0 && dispW > 0 && dispH > 0 {
			t.Width, t.Height = dispW, dispH
		}
		if t.Number <= 0 {
			return
		}
		if _, dup := p.byNumber[t.Number]; dup {
			p.err = true
			return
		}
		p.byNumber[t.Number] = len(p.tracks)
		p.tracks = append(p.tracks, t)
	})
}

// webmCodec is the codec of a Matroska CodecID.
func webmCodec(id string) Codec {
	switch id {
	case "V_VP8":
		return VP8
	case "V_VP9":
		return VP9
	case "V_AV1":
		return AV1
	case "V_MPEG4/ISO/AVC":
		return H264
	case "V_MPEGH/ISO/HEVC":
		return HEVC
	case "V_THEORA":
		return Theora
	case "A_OPUS":
		return Opus
	case "A_VORBIS":
		return Vorbis
	case "A_FLAC":
		return FLAC
	case "A_AAC":
		return MPEG4AAC
	case "A_MPEG/L3":
		return MP3
	case "A_AC3":
		return AC3
	case "A_EAC3":
		return EAC3
	case "A_PCM/INT/LIT", "A_PCM/FLOAT/IEEE":
		return PCM
	}
	return invalidCodec
}

func (p *webmParser) group(d []byte) {
	var block, alpha []byte
	dur := int64(-1)
	ref := false
	var discard int64
	ebmlEach(d, func(id uint32, v []byte) {
		switch id {
		case idBlock:
			block = v
		case idBlockAdditions:
			alpha = blockAlpha(v)
		case idBlockDuration:
			dur = int64(ebmlUint(v))
		case idReferenceBlock:
			ref = true
		case idDiscardPadding:
			var s int64
			for i, c := range v[:min(len(v), 8)] {
				if i == 0 {
					s = int64(int8(c))
				} else {
					s = s<<8 | int64(c)
				}
			}
			discard = s
		}
	})
	if block != nil {
		p.block(block, !ref, dur, discard, true, alpha)
	}
}

// blockAlpha is the alpha channel among BlockAdditions b: FFmpegDemuxer
// takes the packet's first BlockAdditional side data, which
// matroska_parse_frame gives the first BlockMore with data, as alpha if
// its BlockAddID, 1 by default, is 1.
func blockAlpha(b []byte) []byte {
	var alpha []byte
	done := false
	ebmlEach(b, func(id uint32, v []byte) {
		if id != idBlockMore || done {
			return
		}
		add, data := uint64(1), []byte(nil)
		ebmlEach(v, func(id uint32, v []byte) {
			switch id {
			case idBlockAddID:
				add = ebmlUint(v)
			case idBlockAdditional:
				data = v
			}
		})
		if len(data) == 0 {
			return
		}
		done = true
		if add == 1 {
			alpha = data
		}
	})
	return alpha
}

// block reads a block: track number, timecode relative to its cluster,
// flags, then one frame or a lace of them.
func (p *webmParser) block(b []byte, key bool, dur, discard int64, inGroup bool, alpha []byte) {
	num, n, _ := ebmlVint(b, false)
	if n <= 0 || len(b) < n+3 || !p.hasClusterTime {
		p.err = true
		return
	}
	ti, ok := p.byNumber[int(num)]
	if !ok {
		return
	}
	rel := int64(int16(binary.BigEndian.Uint16(b[n:])))
	flags := b[n+2]
	if !inGroup {
		key = flags&0x80 != 0
	}
	var one [1][]byte
	frames := one[:]
	if mode := flags >> 1 & 3; mode == 0 {
		one[0] = b[n+3:]
	} else {
		frames = lace(b[n+3:], mode)
	}
	if frames == nil {
		p.err = true
		return
	}
	ts := Time((p.clusterTime + rel) * p.scale / 1000)
	t := &p.tracks[ti]
	var each Time = NoTime
	if dur >= 0 {
		each = Time(dur * p.scale / 1000 / int64(len(frames)))
	} else if t.duration != NoTime {
		each = t.duration
	}
	if i, ok := p.last[ti]; ok && p.frames[i].Dur == NoTime {
		if d := ts - p.frames[i].PTS; d > 0 {
			p.frames[i].Dur = d
		}
	}
	for i, f := range frames {
		fr := Frame{Track: ti, PTS: ts, DTS: ts, Dur: each, Key: key, Data: f, Alpha: alpha}
		if each != NoTime {
			fr.PTS += Time(i) * each
			fr.DTS = fr.PTS
		}
		if discard != 0 {
			// matroska_parse_frame gives each frame of the lace the
			// block's padding, in samples.
			fr.Trim = true
			if n := rescaleRnd(discard, int64(t.Rate), 1e9); n > 0 {
				fr.Pad = uint32(n)
			} else {
				fr.Skip = uint32(-n)
			}
		}
		p.last[ti] = len(p.frames)
		p.frames = append(p.frames, fr)
	}
}

// lace splits a block's data into its frames by lacing mode: none, Xiph,
// fixed-size or EBML.
func lace(b []byte, mode byte) [][]byte {
	if mode == 0 {
		return [][]byte{b}
	}
	if len(b) < 1 {
		return nil
	}
	count := int(b[0]) + 1
	b = b[1:]
	sizes := make([]int, count)
	switch mode {
	case 1:
		for i := 0; i < count-1; i++ {
			s := 0
			for {
				if len(b) == 0 {
					return nil
				}
				c := b[0]
				b = b[1:]
				s += int(c)
				if c != 255 {
					break
				}
			}
			sizes[i] = s
		}
	case 2:
		if len(b)%count != 0 {
			return nil
		}
		for i := range sizes {
			sizes[i] = len(b) / count
		}
		goto split
	case 3:
		first, n, _ := ebmlVint(b, false)
		if n <= 0 {
			return nil
		}
		b = b[n:]
		sizes[0] = int(first)
		for i := 1; i < count-1; i++ {
			raw, n, _ := ebmlVint(b, false)
			if n <= 0 {
				return nil
			}
			b = b[n:]
			bias := int64(1)<<(7*n-1) - 1
			sizes[i] = sizes[i-1] + int(raw-bias)
			if sizes[i] < 0 {
				return nil
			}
		}
	}
	{
		used := 0
		for _, s := range sizes[:count-1] {
			used += s
		}
		if used > len(b) || used < 0 {
			return nil
		}
		sizes[count-1] = len(b) - used
	}
split:
	out := make([][]byte, count)
	for i, s := range sizes {
		if s > len(b) {
			return nil
		}
		out[i] = b[:s:s]
		b = b[s:]
	}
	return out
}

// end finishes the stream: the last block of each track lasts as long as
// the one before it did.
func (p *webmParser) end() {
	prev := map[int]Time{}
	for i := range p.frames {
		f := &p.frames[i]
		if f.Dur == NoTime {
			if d, ok := prev[f.Track]; ok {
				f.Dur = d
			} else {
				f.Dur = 0
			}
		}
		prev[f.Track] = f.Dur
	}
}

func openWebM(b []byte) (*File, error) {
	p := newWebMParser()
	if !p.append(b) || !p.gotTrack {
		return nil, ErrFormat
	}
	p.end()
	f := &File{Container: "webm", Tracks: p.tracks, Frames: p.frames}
	container := NoTime
	if p.duration > 0 {
		container = Time(p.duration * float64(p.scale) / 1000)
	}
	f.finish(container, 0)
	return f, nil
}
