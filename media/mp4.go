package media

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
	"sort"
)

// rd reads big-endian fields from b, giving zeros past its end, which
// it notes in short.
type rd struct {
	b     []byte
	p     int
	short bool
}

func (r *rd) take(n int) []byte {
	if n < 0 || r.p+n > len(r.b) || r.p+n < r.p {
		r.short = true
		r.p = len(r.b)
		return nil
	}
	v := r.b[r.p : r.p+n]
	r.p += n
	return v
}
func (r *rd) skip(n int) { r.take(n) }
func (r *rd) u8() uint8 {
	if v := r.take(1); v != nil {
		return v[0]
	}
	return 0
}
func (r *rd) u16() uint16 {
	if v := r.take(2); v != nil {
		return binary.BigEndian.Uint16(v)
	}
	return 0
}
func (r *rd) u32() uint32 {
	if v := r.take(4); v != nil {
		return binary.BigEndian.Uint32(v)
	}
	return 0
}
func (r *rd) u64() uint64 {
	if v := r.take(8); v != nil {
		return binary.BigEndian.Uint64(v)
	}
	return 0
}
func (r *rd) left() int { return len(r.b) - r.p }

// box is one ISO BMFF box: its type, its contents and where they start in
// the file.
type box struct {
	typ  string
	data []byte
	at   int
}

// boxes calls f with each box in b, which starts at offset at of the file,
// stopping at the first malformed one. A box of size 0 runs to the end.
func boxes(b []byte, at int, f func(box) bool) {
	for p := 0; p+8 <= len(b); {
		size := int64(binary.BigEndian.Uint32(b[p:]))
		typ := string(b[p+4 : p+8])
		h := 8
		switch size {
		case 1:
			if p+16 > len(b) {
				return
			}
			size, h = int64(binary.BigEndian.Uint64(b[p+8:])), 16
		case 0:
			size = int64(len(b) - p)
		}
		if size < int64(h) || size > int64(len(b)-p) {
			return
		}
		if !f(box{typ, b[p+h : p+int(size)], at + p + h}) {
			return
		}
		p += int(size)
	}
}

// child is the first box of type typ in b, or nil.
func child(b []byte, typ string) []byte {
	var found []byte
	boxes(b, 0, func(x box) bool {
		if x.typ == typ {
			found = x.data
			return false
		}
		return true
	})
	return found
}

// mp4Edit is an edit list entry: a segment of the movie's timeline, in its
// timescale, and where in the track's media it starts, -1 for an empty one.
type mp4Edit struct {
	dur, media int64
}

// mp4Track is a track of an MP4 file as it is read.
type mp4Track struct {
	Track
	id        uint32
	timescale int64
	mdhdDur   int64
	edits     []mp4Edit
	stbl      []byte
	// Fragments' defaults, from the track's trex, and where its next
	// fragment's decode times start.
	defDur, defSize, defFlags uint32
	next                      int64
	fragEnd                   int64
	fragmented                bool
	paspW, paspH              int64 // the pixel aspect ratio of the pasp box, 0 without one
	// mseColor is the color space MP4StreamParser gives the track.
	mseColor Color
	frames   []Frame
	ok       bool
	// edited is whether mov_fix_index rearranged an audio track's
	// samples, leaving skip as its skip_samples; trakSMPB and moovSMPB
	// are the encoder delays of iTunSMPB tags in its udta and in the
	// movie's after it.
	edited             bool
	skip               int64
	trakSMPB, moovSMPB int64
}

// mp4Parser reads an MP4 (ISO BMFF) file: its movie box's tracks and their
// sample tables, and its movie fragments, as FFmpeg's mov demuxer does for
// Chrome.
type mp4Parser struct {
	file       []byte
	movieScale int64
	movieDur   int64
	tracks     []*mp4Track
	fragmented bool
	gotMoov    bool
}

func openMP4(b []byte) (*File, error) {
	p := &mp4Parser{file: b}
	var moofs []box
	boxes(b, 0, func(x box) bool {
		switch x.typ {
		case "moov":
			if !p.gotMoov {
				p.moov(x.data)
				p.gotMoov = true
			}
		case "moof":
			moofs = append(moofs, x)
		}
		return true
	})
	if !p.gotMoov {
		return nil, ErrFormat
	}
	for _, t := range p.tracks {
		if t.ok && t.stbl != nil {
			p.samples(t)
		}
	}
	for _, m := range moofs {
		p.moof(m)
	}
	f := &File{Container: "mp4"}
	var streams Time
	for _, t := range p.tracks {
		if !t.ok {
			continue
		}
		if t.Codec == H264 {
			t.avcSize()
		}
		if t.Kind == Audio {
			t.trimStart()
		}
		i := len(f.Tracks)
		f.Tracks = append(f.Tracks, t.Track)
		for _, fr := range t.frames {
			fr.Track = i
			f.Frames = append(f.Frames, fr)
		}
		streams = max(streams, p.trackDuration(t))
	}
	if len(f.Tracks) == 0 {
		return nil, ErrFormat
	}
	container := streams
	if !p.fragmented && p.movieScale > 0 {
		// mov_read_mvhd gives the movie's duration as the file's, unless
		// it is fragmented.
		container = rescale(p.movieDur, p.movieScale)
	}
	f.finish(container, streams)
	return f, nil
}

// trimStart has the decoder skip what FFmpeg's mov demuxer has it skip
// at the start of audio track t, on its first frame as
// read_frame_internal puts it on the first packet: mov_read_header gives
// AAC its start_pad, the encoder delay of an iTunSMPB tag after the
// track or else what mov_fix_index skips; other codecs keep the
// skip_samples of mov_fix_index.
func (t *mp4Track) trimStart() {
	s := t.skip
	if t.Codec == MPEG4AAC || t.Codec == MPEG2AAC {
		if !t.edited {
			s = t.trakSMPB
		}
		if t.moovSMPB > 0 {
			s = t.moovSMPB
		}
	}
	if n := int32(s); n > 0 && len(t.frames) > 0 {
		t.frames[0].Trim, t.frames[0].Skip = true, uint32(n)
	}
}

// rescale is v, in units of 1/scale s, in microseconds, rounded to the
// nearest as av_rescale_q does.
func rescale(v, scale int64) Time {
	if scale <= 0 {
		return 0
	}
	q, r := v/scale*1e6, v%scale*1e6
	h := scale / 2
	if r >= 0 {
		return Time(q + (r+h)/scale)
	}
	return Time(q + (r-h)/scale)
}

// trackDuration is how long track t plays: its edits' segments, or else
// its fragments' or media's end.
func (p *mp4Parser) trackDuration(t *mp4Track) Time {
	if len(t.edits) > 0 && p.movieScale > 0 {
		var d int64
		for _, e := range t.edits {
			d += e.dur
		}
		if d > 0 {
			return rescale(d, p.movieScale)
		}
	}
	if t.fragmented {
		return rescale(t.fragEnd-t.shift(p.movieScale), t.timescale)
	}
	return rescale(t.mdhdDur, t.timescale)
}

// shift is how much of track t's media time comes before its timeline's
// start: its first edit's media time, less its empty edits.
func (t *mp4Track) shift(movieScale int64) int64 {
	var empty int64
	for _, e := range t.edits {
		if e.media == -1 {
			if movieScale > 0 {
				empty += e.dur * t.timescale / movieScale
			}
			continue
		}
		return e.media - empty
	}
	return -empty
}

func (p *mp4Parser) moov(b []byte) {
	var last *mp4Track
	boxes(b, 0, func(x box) bool {
		switch x.typ {
		case "udta", "meta":
			// mov_read_custom gives an iTunSMPB tag to the last track read.
			if d := iTunSMPB(x); last != nil && d > 0 {
				last.moovSMPB = d
			}
		case "mvhd":
			r := &rd{b: x.data}
			if r.u8() == 1 {
				r.skip(3 + 16)
				p.movieScale = int64(r.u32())
				p.movieDur = int64(r.u64())
			} else {
				r.skip(3 + 8)
				p.movieScale = int64(r.u32())
				p.movieDur = int64(r.u32())
			}
		case "trak":
			last = p.trak(x.data)
			if last != nil {
				p.tracks = append(p.tracks, last)
			}
		case "mvex":
			p.fragmented = true
			boxes(x.data, 0, func(y box) bool {
				if y.typ == "trex" {
					r := &rd{b: y.data}
					r.skip(4)
					id := r.u32()
					r.skip(4)
					dur, size, flags := r.u32(), r.u32(), r.u32()
					if t := p.track(id); t != nil && !r.short {
						t.defDur, t.defSize, t.defFlags = dur, size, flags
					}
				}
				return true
			})
		}
		return true
	})
}

func (p *mp4Parser) track(id uint32) *mp4Track {
	for _, t := range p.tracks {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (p *mp4Parser) trak(b []byte) *mp4Track {
	t := &mp4Track{}
	t.Default = true
	if d := child(b, "tkhd"); d != nil {
		r := &rd{b: d}
		v := r.u8()
		flags := uint32(r.u8())<<16 | uint32(r.u16())
		t.Default = flags&1 != 0
		if v == 1 {
			r.skip(16)
		} else {
			r.skip(8)
		}
		t.id = r.u32()
	}
	if elst := child(child(b, "edts"), "elst"); elst != nil {
		r := &rd{b: elst}
		v := r.u8()
		r.skip(3)
		n := int(r.u32())
		for i := 0; i < n && !r.short; i++ {
			var e mp4Edit
			if v == 1 {
				e.dur, e.media = int64(r.u64()), int64(r.u64())
			} else {
				e.dur, e.media = int64(r.u32()), int64(int32(r.u32()))
			}
			r.skip(4)
			if !r.short {
				t.edits = append(t.edits, e)
			}
		}
	}
	boxes(b, 0, func(x box) bool {
		if d := iTunSMPB(x); d > 0 {
			t.trakSMPB = d
		}
		return true
	})
	mdia := child(b, "mdia")
	if d := child(mdia, "mdhd"); d != nil {
		r := &rd{b: d}
		if r.u8() == 1 {
			r.skip(3 + 16)
			t.timescale = int64(r.u32())
			t.mdhdDur = int64(r.u64())
		} else {
			r.skip(3 + 8)
			t.timescale = int64(r.u32())
			t.mdhdDur = int64(r.u32())
		}
		lang := r.u16()
		if lang != 0 && lang != 0x7FFF {
			t.Lang = string([]byte{byte(lang>>10&31) + 0x60, byte(lang>>5&31) + 0x60, byte(lang&31) + 0x60})
		}
	}
	if t.timescale <= 0 {
		return nil
	}
	handler := ""
	if d := child(mdia, "hdlr"); len(d) >= 12 {
		handler = string(d[8:12])
	}
	t.stbl = child(child(mdia, "minf"), "stbl")
	stsd := child(t.stbl, "stsd")
	if len(stsd) < 8 {
		return t
	}
	var entry box
	boxes(stsd[8:], 0, func(x box) bool {
		entry = x
		return false
	})
	switch handler {
	case "vide":
		t.Kind = Video
		t.video(entry)
	case "soun":
		t.Kind = Audio
		t.audio(entry)
	default:
		return t
	}
	t.ok = t.Codec != invalidCodec
	return t
}

// iTunSMPB is the encoder delay the last iTunes iTunSMPB tag in box x, a
// udta or meta box, gives, as mov_read_custom reads it: 0 if none does.
func iTunSMPB(x box) int64 { return smpbIn(x, 0) }

func smpbIn(x box, depth int) int64 {
	b := x.data
	switch x.typ {
	case "----":
		return smpbDelay(b)
	case "meta":
		// mov_read_meta reads its boxes from its hdlr box on, whether or
		// not it has a version and flags.
		i := 0
		for len(b)-i > 8 && string(b[i:i+4]) != "hdlr" {
			i += 4
		}
		if len(b)-i <= 8 || i == 0 {
			return 0
		}
		b = b[i-4:]
	case "udta", "ilst":
	default:
		return 0
	}
	var d int64
	if depth < 3 {
		boxes(b, 0, func(y box) bool {
			if v := smpbIn(y, depth+1); v > 0 {
				d = v
			}
			return true
		})
	}
	return d
}

// smpbDelay is the encoder delay custom tag b, a ---- box's contents,
// gives, as mov_read_custom reads its mean, name and data boxes: the
// priming of an iTunSMPB tag, if above 0 and below 16384.
func smpbDelay(b []byte) int64 {
	var mean, name, val []byte
	p := 0
tags:
	for range 3 {
		if len(b)-p <= 12 {
			break
		}
		n := int64(binary.BigEndian.Uint32(b[p:]))
		tag := string(b[p+4 : p+8])
		p += 12
		if n < 12 || n-12 > int64(len(b)-p) {
			break
		}
		n -= 12
		var v *[]byte
		switch {
		case tag == "mean":
			v = &mean
		case tag == "name":
			v = &name
		case tag == "data" && n > 4:
			p, n = p+4, n-4
			v = &val
		default:
			break tags
		}
		if *v != nil {
			break
		}
		*v = b[p : p+int(n)]
		p += int(n)
	}
	if mean == nil || name == nil || val == nil || string(cString(name)) != "iTunSMPB" {
		return 0
	}
	// sscanf(val, "%*X %X %X %X") must fill all three.
	s := cString(val)
	var f [4]int32
	for i := range f {
		var ok bool
		if f[i], s, ok = scanHex(s); !ok {
			return 0
		}
	}
	if f[1] > 0 && f[1] < 16384 {
		return int64(f[1])
	}
	return 0
}

// cString is b up to its first NUL.
func cString(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// scanHex reads a hex number from s as glibc's scanf reads %X into an
// int: spaces, a sign, a 0x and at least one digit. It gives the rest of
// s.
func scanHex(s []byte) (int32, []byte, bool) {
	s = bytes.TrimLeft(s, " \t\n\v\f\r")
	neg := len(s) > 0 && s[0] == '-'
	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		s = s[1:]
	}
	if len(s) > 2 && s[0] == '0' && s[1]|0x20 == 'x' && hexDigit(s[2]) >= 0 {
		s = s[2:]
	}
	var v uint64
	n := 0
	for ; n < len(s) && hexDigit(s[n]) >= 0; n++ {
		if v > math.MaxUint64>>4 {
			v = math.MaxUint64
		} else {
			v = v<<4 | uint64(hexDigit(s[n]))
		}
	}
	if n == 0 {
		return 0, s, false
	}
	if neg {
		v = -v
	}
	return int32(uint32(v)), s[n:], true
}

func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return -1
}

// original is the format an encrypted sample entry's sinf box names, with
// the entry's own boxes.
func original(typ string, b []byte, skip int) (string, bool) {
	if typ != "encv" && typ != "enca" || len(b) < skip {
		return typ, false
	}
	if frma := child(child(b[skip:], "sinf"), "frma"); len(frma) >= 4 {
		return string(frma[:4]), true
	}
	return typ, true
}

func (t *mp4Track) video(e box) {
	const fixed = 78
	if len(e.data) < fixed {
		return
	}
	typ, enc := original(e.typ, e.data, fixed)
	t.Encrypted = enc
	t.CodedW = int(binary.BigEndian.Uint16(e.data[24:]))
	t.CodedH = int(binary.BigEndian.Uint16(e.data[26:]))
	t.Width, t.Height = t.CodedW, t.CodedH
	ext := e.data[fixed:]
	switch typ {
	case "avc1", "avc3":
		t.Codec, t.Private = H264, child(ext, "avcC")
	case "hvc1", "hev1":
		t.Codec, t.Private = HEVC, child(ext, "hvcC")
	case "dvh1", "dvhe", "dva1", "dvav":
		t.Codec = DolbyVision
	case "vp08":
		t.Codec, t.Private = VP8, child(ext, "vpcC")
	case "vp09":
		t.Codec, t.Private = VP9, child(ext, "vpcC")
	case "av01":
		t.Codec, t.Private = AV1, child(ext, "av1C")
	}
	if t.Codec == VP9 || t.Codec == AV1 {
		t.vpColor(ext)
	}
	if pasp := child(ext, "pasp"); len(pasp) >= 8 {
		t.paspW, t.paspH = int64(binary.BigEndian.Uint32(pasp)), int64(binary.BigEndian.Uint32(pasp[4:]))
		t.Width, t.Height = naturalSize(t.CodedW, t.CodedH, t.paspW, t.paspH)
	}
}

// vpColor sets the color space of a VP9 or AV1 track from the boxes of its
// sample entry, ext: FFmpeg's mov demuxer takes it from the vpcC box of
// version 1 (mov_read_vpcc) and from an nclx or nclc colr box
// (mov_read_colr), the later box winning; MP4StreamParser from the vpcC
// box, then an nclx colr box (VideoSampleEntry::Parse).
func (t *mp4Track) vpColor(ext []byte) {
	known := func(v uint16) uint8 {
		if v > 255 {
			return 2
		}
		return uint8(v)
	}
	var colr *Color
	boxes(ext, 0, func(x box) bool {
		d := x.data
		switch x.typ {
		case "vpcC":
			if len(d) < 10 {
				break
			}
			c := Color{Primaries: d[7], Transfer: d[8], Matrix: d[9], Range: 1}
			if d[6]&1 != 0 {
				c.Range = 2
			}
			t.mseColor = c
			if d[0] == 1 {
				t.Color = c
			}
		case "colr":
			if len(d) < 10 || string(d[:4]) != "nclx" && string(d[:4]) != "nclc" {
				break
			}
			c := Color{Primaries: known(binary.BigEndian.Uint16(d[4:])), Transfer: known(binary.BigEndian.Uint16(d[6:])), Matrix: known(binary.BigEndian.Uint16(d[8:])), Range: t.Color.Range}
			if string(d[:4]) == "nclx" && len(d) >= 11 {
				c.Range = 1
				if d[10]&0x80 != 0 {
					c.Range = 2
				}
				m := c
				colr = &m
			}
			t.Color = c
		}
		return true
	})
	if colr != nil {
		t.mseColor = *colr
	}
}

// avcSize sizes an H.264 track as Chrome shows the pictures FFmpeg
// decodes for it (FFmpegVideoDecoder::OnNewFrame): those of its first
// SPS, cropped, but for a left crop that would leave the planes unaligned,
// which av_frame_apply_cropping rounds down; widened or heightened by the
// container's pixel aspect ratio, or else the VUI's.
func (t *mp4Track) avcSize() {
	c := t.Private
	if len(c) < 9 || c[5]&0x1f == 0 {
		return
	}
	n := int(binary.BigEndian.Uint16(c[6:]))
	if n < 2 || n > len(c)-8 {
		return
	}
	s, _, ok := parseH264SPS(c[9 : 8+n])
	if !ok {
		return
	}
	x, _, w, h, ok := s.visibleRect()
	if !ok {
		return
	}
	if x > 0 {
		sx, ps := 1, 1
		if s.chromaArray == 1 || s.chromaArray == 2 {
			sx = 2
		}
		if s.bitDepth > 8 {
			ps = 2
		}
		minLog2 := 5
		for _, off := range [2]int{x * ps, x / sx * ps} {
			if off != 0 {
				minLog2 = min(minLog2, bits.TrailingZeros(uint(off)))
			}
		}
		if minLog2 < 5 {
			cx := x &^ (1<<(5+bits.TrailingZeros(uint(x))-minLog2) - 1)
			w += x - cx
		}
	}
	pw, ph := t.paspW, t.paspH
	if pw <= 0 || ph <= 0 {
		pw, ph = int64(s.sarW), int64(s.sarH)
	}
	t.Width, t.Height = naturalSize(w, h, pw, ph)
}

// naturalSize is a picture of w by h with pixels num/den as wide as they
// are high, as media::GetNaturalSize gives it: widened, or heightened.
func naturalSize(w, h int, num, den int64) (int, int) {
	if num <= 0 || den <= 0 || num == den {
		return w, h
	}
	if num > den {
		return int((int64(w)*num + den/2) / den), h
	}
	return w, int((int64(h)*den + num/2) / num)
}

func (t *mp4Track) audio(e box) {
	const fixed = 28
	if len(e.data) < fixed {
		return
	}
	typ, enc := original(e.typ, e.data, fixed)
	t.Encrypted = enc
	t.Channels = int(binary.BigEndian.Uint16(e.data[16:]))
	t.Bits = int(binary.BigEndian.Uint16(e.data[18:]))
	t.Rate = int(binary.BigEndian.Uint32(e.data[24:]) >> 16)
	ext := e.data[fixed:]
	switch v := binary.BigEndian.Uint16(e.data[8:]); v {
	case 1:
		ext = e.data[min(len(e.data), fixed+16):]
	case 2:
		ext = e.data[min(len(e.data), fixed+36):]
	}
	switch typ {
	case "mp4a":
		t.Codec, t.Private = esdsCodec(child(ext, "esds"))
	case "Opus":
		t.Codec, t.Private = Opus, child(ext, "dOps")
	case "fLaC":
		t.Codec, t.Private = FLAC, child(ext, "dfLa")
	case ".mp3":
		t.Codec = MP3
	case "ac-3":
		t.Codec = AC3
	case "ec-3":
		t.Codec = EAC3
	case "ac-4":
		t.Codec = AC4
	case "lpcm", "ipcm", "fpcm", "sowt", "twos":
		t.Codec = PCM
	}
}

// esdsCodec is the codec an esds box's decoder config names by its
// objectTypeIndication, with its decoder-specific info.
func esdsCodec(b []byte) (Codec, []byte) {
	if len(b) < 4 {
		return invalidCodec, nil
	}
	r := &rd{b: b[4:]}
	desc := func() (tag byte, n int) {
		tag = r.u8()
		for i := 0; i < 4; i++ {
			c := r.u8()
			n = n<<7 | int(c&0x7F)
			if c&0x80 == 0 {
				break
			}
		}
		return tag, n
	}
	if tag, _ := desc(); tag != 3 {
		return invalidCodec, nil
	}
	r.skip(2)
	flags := r.u8()
	if flags&0x80 != 0 {
		r.skip(2)
	}
	if flags&0x40 != 0 {
		r.skip(int(r.u8()))
	}
	if flags&0x20 != 0 {
		r.skip(2)
	}
	if tag, _ := desc(); tag != 4 {
		return invalidCodec, nil
	}
	oti := r.u8()
	r.skip(12)
	var info []byte
	if tag, n := desc(); tag == 5 {
		info = r.take(min(n, r.left()))
	}
	switch oti {
	case 0x40:
		return MPEG4AAC, info
	case 0x66, 0x67, 0x68:
		return MPEG2AAC, info
	case 0x69, 0x6B:
		return MP3, info
	case 0xA5:
		return AC3, info
	case 0xA6:
		return EAC3, info
	}
	return invalidCodec, nil
}

// samples reads track t's sample table into its frames.
func (p *mp4Parser) samples(t *mp4Track) {
	stbl := t.stbl
	r := &rd{b: child(stbl, "stsz")}
	r.skip(4)
	constant, n := r.u32(), int(r.u32())
	if r.short {
		r = &rd{b: child(stbl, "stz2")}
		r.skip(7)
		bits := r.u8()
		n = int(r.u32())
		if bits != 4 && bits != 8 && bits != 16 || n > r.left()*8/int(bits) {
			return
		}
		sizes := make([]uint32, n)
		for i := range sizes {
			switch bits {
			case 4:
				v := r.b[r.p+i/2]
				if i%2 == 0 {
					sizes[i] = uint32(v >> 4)
				} else {
					sizes[i] = uint32(v & 15)
				}
			case 8:
				sizes[i] = uint32(r.b[r.p+i])
			case 16:
				sizes[i] = uint32(binary.BigEndian.Uint16(r.b[r.p+2*i:]))
			}
		}
		p.table(t, sizes)
		return
	}
	// Each sample is a byte at least, and its size a word unless they
	// share one.
	if constant == 0 && n > r.left()/4 || n > len(p.file) {
		return
	}
	sizes := make([]uint32, n)
	for i := range sizes {
		if constant != 0 {
			sizes[i] = constant
		} else {
			sizes[i] = r.u32()
		}
	}
	p.table(t, sizes)
}

func (p *mp4Parser) table(t *mp4Track, sizes []uint32) {
	stbl := t.stbl
	var offsets []int64
	if r := (&rd{b: child(stbl, "stco")}); len(r.b) > 0 {
		r.skip(4)
		n := int(r.u32())
		for i := 0; i < n && !r.short; i++ {
			offsets = append(offsets, int64(r.u32()))
		}
	} else if r := (&rd{b: child(stbl, "co64")}); len(r.b) > 0 {
		r.skip(4)
		n := int(r.u32())
		for i := 0; i < n && !r.short; i++ {
			offsets = append(offsets, int64(r.u64()))
		}
	}
	type stscEntry struct{ first, per uint32 }
	var stsc []stscEntry
	if r := (&rd{b: child(stbl, "stsc")}); len(r.b) > 0 {
		r.skip(4)
		n := int(r.u32())
		for i := 0; i < n && !r.short; i++ {
			e := stscEntry{r.u32(), r.u32()}
			r.skip(4)
			if !r.short {
				stsc = append(stsc, e)
			}
		}
	}
	var sync map[uint32]bool
	if r := (&rd{b: child(stbl, "stss")}); len(r.b) > 0 {
		r.skip(4)
		n := int(r.u32())
		sync = map[uint32]bool{}
		for i := 0; i < n && !r.short; i++ {
			sync[r.u32()] = true
		}
	}
	stts := &rd{b: child(stbl, "stts")}
	stts.skip(4)
	sttsLeft := stts.u32()
	var sttsCount, sttsDelta uint32
	ctts := &rd{b: child(stbl, "ctts")}
	ctts.skip(4)
	cttsLeft := ctts.u32()
	var cttsCount uint32
	var cttsOff int32

	shift := t.shift(p.movieScale)
	// mov_build_index keeps a sample per chunk of uncompressed audio
	// whose stts gives every sample a tick, which this does not follow.
	edit := t.Kind == Audio && len(t.edits) > 0 && (sttsLeft != 1 || len(stts.b) < 16 || binary.BigEndian.Uint32(stts.b[12:]) != 1)
	var ticks []mp4Tick
	var dts int64
	sample := 0
	for c, si := 0, 0; c < len(offsets) && sample < len(sizes); c++ {
		for si+1 < len(stsc) && uint32(c+1) >= stsc[si+1].first {
			si++
		}
		if len(stsc) == 0 {
			return
		}
		off := offsets[c]
		for k := uint32(0); k < stsc[si].per && sample < len(sizes); k++ {
			for sttsCount == 0 && sttsLeft > 0 && !stts.short {
				sttsCount, sttsDelta = stts.u32(), stts.u32()
				sttsLeft--
			}
			for cttsCount == 0 && cttsLeft > 0 && !ctts.short {
				cttsCount, cttsOff = ctts.u32(), int32(ctts.u32())
				cttsLeft--
			}
			size := int64(sizes[sample])
			cts := dts + int64(cttsOff)
			pts := rescale(cts-shift, t.timescale)
			fr := Frame{PTS: pts, DTS: rescale(dts-shift, t.timescale), Dur: rescale(int64(sttsDelta), t.timescale),
				Key: sync == nil || sync[uint32(sample+1)]}
			if off >= 0 && off+size <= int64(len(p.file)) {
				fr.Data = p.file[off : off+size]
			}
			if fr.Data != nil || edit {
				t.frames = append(t.frames, fr)
			}
			if edit {
				ticks = append(ticks, mp4Tick{dts, sttsDelta})
			}
			off += size
			dts += int64(sttsDelta)
			sample++
			if sttsCount > 0 {
				sttsCount--
			}
			if cttsCount > 0 {
				cttsCount--
			}
		}
	}
	t.next = dts
	if edit {
		p.editAudio(t, ticks)
	}
}

// mp4Tick is when a sample of a track's table is decoded and how long it
// lasts, in the track's timescale.
type mp4Tick struct {
	dts int64
	dur uint32
}

// editAudio rearranges the frames of audio track t, ticks giving their
// times, by its edit list as mov_fix_index does with advanced_editlist
// on: each edit takes the frames from a second before its start to the
// first that reaches its end, those wholly outside it to be decoded and
// dropped (Discard), and the first edit has the samples before its start
// skipped (t.skip). The frames' times become those mov_fix_index and
// mov_finalize_packet give the packets. It ignores ctts, which audio
// does not have.
func (p *mp4Parser) editAudio(t *mp4Track, ticks []mp4Tick) {
	old := t.frames
	if len(old) == 0 {
		return
	}
	t.frames, t.edited = nil, true
	ms := p.movieScale
	if ms <= 0 || ms > math.MaxInt32 {
		// mov_read_mvhd takes a timescale it cannot use for 1.
		ms = 1
	}
	// Edits may take frames more than once; the frames they take are
	// bounded, where mov_fix_index runs out of memory.
	var (
		ts    []int64
		durs  []uint32 // the time-to-sample entries mov_fix_index adds
		lead  []int64  // the frames dropped before an edit's start
		next  int      // tts_index_old, which no edit resets
		end   int64
		edits int
	)
	trims := t.Codec != Vorbis
	for _, e := range t.edits {
		dur := rescaleRnd(e.dur, t.timescale, ms)
		if uint64(dur)+uint64(e.media) > math.MaxInt64 {
			dur = 0
		}
		at := end
		end += dur
		if edits == 0 && e.media == -1 {
			continue
		}
		edits++
		started := false
		lead = lead[:0]
		for i := prevSample(old, ticks, max(e.media-t.timescale, ticks[0].dts)); i < len(old) && len(t.frames) < 2*len(old)+1<<16; i++ {
			fd := dur
			if i+1 < len(old) {
				fd = ticks[i+1].dts - ticks[i].dts
			}
			cts := ticks[i].dts
			if next < len(ticks) {
				durs = append(durs, ticks[next].dur)
				next++
			}
			fr := old[i]
			in := true
			switch {
			case cts >= e.media && cts < dur+e.media:
			case edits == 1 && trims && cts < e.media && cts+fd > e.media:
				t.skip += e.media - cts
				at -= e.media - cts
			default:
				fr.Discard, in = true, false
				if !started {
					lead = append(lead, fd)
					if edits == 1 && trims {
						t.skip += fd
					}
				}
			}
			if in && !started {
				// fix_index_entry_timestamps: the frames dropped before
				// the start end where it starts.
				started = true
				back := at
				for k := len(lead) - 1; k >= 0; k-- {
					back -= lead[k]
					ts[len(ts)-len(lead)+k] = back
				}
			}
			t.frames, ts = append(t.frames, fr), append(ts, at)
			if started {
				at += fd
			}
			if cts+fd >= dur+e.media {
				break
			}
		}
	}
	stDur := t.mdhdDur
	if t.next > 0 {
		stDur = min(stDur, t.next)
	}
	stDur = min(stDur, end)
	for j := range t.frames {
		fr := &t.frames[j]
		var d int64
		if j < len(durs) {
			d = int64(durs[j])
		}
		if d == 0 {
			n := stDur
			if j+1 < len(ts) {
				n = ts[j+1]
			}
			if n >= ts[j] {
				d = n - ts[j]
			}
		}
		fr.PTS = rescale(ts[j], t.timescale)
		fr.DTS, fr.Dur = fr.PTS, rescale(d, t.timescale)
		if ts[j] < 0 {
			fr.Early = fr.Dur - rescale(d+ts[j], t.timescale)
		}
	}
	t.frames = slices.DeleteFunc(t.frames, func(fr Frame) bool { return fr.Data == nil })
}

// prevSample is the frame an edit from ts takes frames from, as
// find_prev_closest_index finds it: the last key frame decoded at or
// before ts, or else the last frame, or else the first.
func prevSample(frames []Frame, ticks []mp4Tick, ts int64) int {
	last := sort.Search(len(ticks), func(i int) bool { return ticks[i].dts > ts }) - 1
	i := last
	for i >= 0 && !frames[i].Key {
		i--
	}
	keyless := i < 0
	if keyless {
		i = last
	}
	if i < 0 {
		return 0
	}
	for k := i; k > 0 && ticks[k].dts == ticks[k-1].dts; k-- {
		if keyless || frames[k-1].Key {
			i = k - 1
		}
	}
	return i
}

// Fragment flags (ISO/IEC 14496-12 8.8.7, 8.8.8).
const (
	tfhdBaseOffset = 0x1
	tfhdDescIndex  = 0x2
	tfhdDefDur     = 0x8
	tfhdDefSize    = 0x10
	tfhdDefFlags   = 0x20
	tfhdBaseIsMoof = 0x20000
	trunDataOffset = 0x1
	trunFirstFlags = 0x4
	trunDur        = 0x100
	trunSize       = 0x200
	trunFlags      = 0x400
	trunCTS        = 0x800
	sampleNonSync  = 0x10000
)

// moof reads the samples of movie fragment m into its tracks' frames.
func (p *mp4Parser) moof(m box) {
	moofStart := int64(m.at - 8)
	base := moofStart
	boxes(m.data, m.at, func(x box) bool {
		if x.typ != "traf" {
			return true
		}
		var (
			t                         *mp4Track
			flags                     uint32
			defDur, defSize, defFlags uint32
			decode                    = int64(-1)
		)
		boxes(x.data, x.at, func(y box) bool {
			r := &rd{b: y.data}
			switch y.typ {
			case "tfhd":
				flags = uint32(r.u8())<<24 | uint32(r.u8())<<16 | uint32(r.u16())
				t = p.track(r.u32())
				if t == nil {
					return false
				}
				defDur, defSize, defFlags = t.defDur, t.defSize, t.defFlags
				switch {
				case flags&tfhdBaseOffset != 0:
					base = int64(r.u64())
				case flags&tfhdBaseIsMoof != 0:
					base = moofStart
				}
				if flags&tfhdDescIndex != 0 {
					r.skip(4)
				}
				if flags&tfhdDefDur != 0 {
					defDur = r.u32()
				}
				if flags&tfhdDefSize != 0 {
					defSize = r.u32()
				}
				if flags&tfhdDefFlags != 0 {
					defFlags = r.u32()
				}
			case "tfdt":
				if r.u8() == 1 {
					r.skip(3)
					decode = int64(r.u64())
				} else {
					r.skip(3)
					decode = int64(r.u32())
				}
			case "trun":
				if t == nil || !t.ok {
					return false
				}
				if decode >= 0 {
					t.next, decode = decode, -1
				}
				base = p.trun(t, r, base, defDur, defSize, defFlags)
			}
			return true
		})
		return true
	})
}

// trun reads the samples of a track run whose data starts at base unless
// it gives its own offset, returning where its data ends.
func (p *mp4Parser) trun(t *mp4Track, r *rd, base int64, defDur, defSize, defFlags uint32) int64 {
	r.skip(1)
	flags := uint32(r.u8())<<16 | uint32(r.u16())
	n := int(r.u32())
	off := base
	if flags&trunDataOffset != 0 {
		off = base + int64(int32(r.u32()))
	}
	first := defFlags
	if flags&trunFirstFlags != 0 {
		first = r.u32()
	}
	shift := t.shift(p.movieScale)
	t.fragmented = true
	// A run cannot hold more samples than the file has bytes, nor any
	// past its end.
	n = min(n, len(p.file))
	for i := 0; i < n && !r.short && off <= int64(len(p.file)); i++ {
		dur, size, sf := defDur, defSize, defFlags
		if i == 0 {
			sf = first
		}
		var cts int64
		if flags&trunDur != 0 {
			dur = r.u32()
		}
		if flags&trunSize != 0 {
			size = r.u32()
		}
		if flags&trunFlags != 0 {
			sf = r.u32()
		}
		if flags&trunCTS != 0 {
			cts = int64(int32(r.u32()))
		}
		if r.short {
			break
		}
		fr := Frame{PTS: rescale(t.next+cts-shift, t.timescale), DTS: rescale(t.next-shift, t.timescale), Dur: rescale(int64(dur), t.timescale), Key: sf&sampleNonSync == 0}
		if off >= 0 && off+int64(size) <= int64(len(p.file)) {
			fr.Data = p.file[off : off+int64(size)]
			t.frames = append(t.frames, fr)
		}
		off += int64(size)
		t.next += int64(dur)
	}
	t.fragEnd = max(t.fragEnd, t.next)
	return off
}
