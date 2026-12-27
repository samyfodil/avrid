package media

import (
	"encoding/binary"
	"math/bits"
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
	boxes(b, 0, func(x box) bool {
		switch x.typ {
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
			if t := p.trak(x.data); t != nil {
				p.tracks = append(p.tracks, t)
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
				t.frames = append(t.frames, fr)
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
