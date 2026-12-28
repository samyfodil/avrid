// Package video decodes the pictures of a video track for the times a
// video element shows them, as Chrome's VideoRendererImpl hands frames
// to its compositor.
package video

import (
	"errors"
	"sort"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/vp9"
)

// ErrDecode is a frame the decoder could not decode, which stops the
// video where it is, as Chrome's pipeline stops with a decode error.
var ErrDecode = errors.New("video: decode error")

// ErrFirstDecode is a decode error before the decoder gave any picture:
// Chrome's DecoderStream then looks for another decoder to fall back to
// (kFallbackAfterDecodeError), and fails once it finds none, after the
// pipeline started rather than as a decode error.
var ErrFirstDecode = errors.New("video: decode error before a picture")

// Plays reports whether frames of codec c decode here.
func Plays(c media.Codec) bool {
	return c == media.VP8 || c == media.VP9 || c == media.H264 || c == media.AV1
}

// ValidSize is whether VideoDecoderConfig::IsValidConfig takes the
// sizes of track t, where the container gives them: within
// limits::kMaxDimension, and limits::kMaxCanvas in area. A demuxer
// leaves out a track it does not take.
func ValidSize(t *media.Track) bool {
	ok := func(w, h int) bool { return w <= 1<<15-1 && h <= 1<<15-1 && w*h <= 1<<29-1 }
	return ok(t.Width, t.Height) && ok(t.CodedW, t.CodedH)
}

// Picture is a decoded picture, valid until the player decodes again: its
// planes, of 8-bit samples or little-endian 16-bit ones where Depth is
// more, its pixel size, and the matrix that converts it.
type Picture struct {
	Y, U, V          []byte
	YStride, CStride int // in bytes
	W, H             int
	// Chroma is 1 for 4:2:0, 2 for 4:2:2 and 3 for 4:4:4.
	Chroma, Depth int
	Matrix        *kern.YUVMatrix
	// A is the alpha plane, rows AStride bytes apart, nil for an opaque
	// picture.
	A       []byte
	AStride int
	// Index is the frame's among those the track shows, in time order.
	Index int
	// PTS is the frame's presentation time.
	PTS media.Time
}

// Player is a video track's decoder and the pictures it gives for times.
type Player struct {
	frames []media.Frame // the track's, in decode order
	shown  []int32       // the frames the decoder shows, in time order
	rank   []int32       // each frame's index in shown, -1 if not shown
	arena  pagemem.Arena // the held pictures
	dec    codec
	alpha  alphaCodec // dec, if the track has alpha
	next   int        // the next frame to decode
	key    int        // the key frame the decoder started from, -1 before one
	last   int        // the last shown frame the decoder gave, -1 for none
	ended  bool       // the decoder gave the pictures it held back at the end
	more   bool       // more frames may follow, which the decoder waits for
	// gave is whether the decoder gave a picture since the player was
	// made, DecoderStream's decoder_produced_a_frame_.
	gave bool
	// rest are the decoders DecoderSelector has yet to try.
	rest []func() codec
	// log is the first error a decoder logged.
	log string
	// held are the pictures of the shown frames last decoded and asked
	// for, shown frame i's at i%len(held).
	held [maxHeld]held
	err  error
	// Decoded counts the frames decoded.
	Decoded int
}

// maxHeld is how many decoded pictures a Player keeps: VideoRendererImpl
// keeps limits::kMaxVideoFrames.
const maxHeld = 4

type held struct {
	i       int // the shown frame's index, -1 for none
	buf     []byte
	y, u, v []byte
	yStride int
	cStride int
	w, h    int
	chroma  int
	depth   int
	matrix  *kern.YUVMatrix
	a       []byte // nil for an opaque picture
}

// NewPlayer is a player of track ti of f, keeping its pictures in mem,
// or nil if its frames do not decode here. It decodes in software.
func NewPlayer(f *media.File, ti int, mem *pagemem.Memory) *Player {
	return NewPlayerOn(f, ti, mem, HWOff)
}

// NewPlayerOn is NewPlayer decoding on hardware as mode has it.
func NewPlayerOn(f *media.File, ti int, mem *pagemem.Memory, mode HWMode) *Player {
	t := &f.Tracks[ti]
	if t.Kind != media.Video || !PlaysOn(t, mode) {
		return nil
	}
	p := &Player{key: -1, last: -1, rest: decoders(f, t, mem, mode)}
	if !p.selectDecoder() {
		return nil
	}
	p.attach()
	if a, ok := p.dec.(alphaCodec); ok && t.Alpha {
		p.alpha = a
	}
	p.drop()
	p.add(f.Frames, ti, t.Codec)
	p.arena.Init(mem)
	return p
}

func (p *Player) add(fs []media.Frame, ti int, c media.Codec) {
	from := len(p.frames)
	for _, fr := range fs {
		if fr.Track == ti {
			p.frames = append(p.frames, fr)
		}
	}
	k := len(p.shown)
	for i := from; i < len(p.frames); i++ {
		if shows(c, p.frames[i].Data) {
			p.shown = append(p.shown, int32(i))
		}
	}
	sort.SliceStable(p.shown[k:], func(a, b int) bool { return p.frames[p.shown[k+a]].PTS < p.frames[p.shown[k+b]].PTS })
	for len(p.rank) < len(p.frames) {
		p.rank = append(p.rank, -1)
	}
	for j := k; j < len(p.shown); j++ {
		p.rank[p.shown[j]] = int32(j)
	}
}

// shows is whether a frame of codec c with data d is shown: for VP8 the
// frame tag's show_frame bit (RFC 6386 9.1), for VP9 whether libvpx gives
// a frame for the packet; an H.264 sample is a picture, shown at its
// time.
func shows(c media.Codec, d []byte) bool {
	switch c {
	case media.VP8:
		return len(d) >= 3 && d[0]&0x10 != 0
	case media.VP9:
		return vp9.Shows(d)
	}
	return true
}

// Extend has p play the frames of f's track ti, as a MediaSource's buffers
// grow, keeping what it decoded: it is false, changing nothing, unless
// they are p's followed by frames shown after p's.
func (p *Player) Extend(f *media.File, ti int) bool {
	n := 0
	for i := range f.Frames {
		fr := &f.Frames[i]
		if fr.Track != ti {
			continue
		}
		if n == len(p.frames) {
			if len(p.shown) > 0 && fr.PTS <= p.frames[p.shown[len(p.shown)-1]].PTS {
				return false
			}
			continue
		}
		old := &p.frames[n]
		if fr.PTS != old.PTS || len(fr.Data) != len(old.Data) || len(fr.Data) > 0 && &fr.Data[0] != &old.Data[0] {
			return false
		}
		n++
	}
	if n < len(p.frames) {
		return false
	}
	var rest []media.Frame
	for i := range f.Frames {
		if f.Frames[i].Track == ti {
			if n == 0 {
				rest = f.Frames[i:]
				break
			}
			n--
		}
	}
	p.add(rest, ti, f.Tracks[ti].Codec)
	if p.ended {
		// The decoder gave up what it held back: it starts again.
		p.key, p.last, p.ended = -1, -1, false
	}
	return true
}

// Append has p play frames fs of f's track ti too, the next of the file
// as it is demuxed while it arrives; more is whether more may follow, till
// which the decoder keeps the pictures it holds back rather than giving
// them up at the end.
func (p *Player) Append(f *media.File, fs []media.Frame, ti int, more bool) {
	k := len(p.shown)
	p.add(fs, ti, f.Tracks[ti].Codec)
	if k > 0 && k < len(p.shown) {
		// Frames reordered across the frames appended go where their times
		// put them, and the pictures held from there on are let go.
		j := k
		first := p.frames[p.shown[k]].PTS
		for j > 0 && p.frames[p.shown[j-1]].PTS > first {
			j--
		}
		if j < k {
			sort.SliceStable(p.shown[j:], func(a, b int) bool { return p.frames[p.shown[j+a]].PTS < p.frames[p.shown[j+b]].PTS })
			for i := j; i < len(p.shown); i++ {
				p.rank[p.shown[i]] = int32(i)
			}
			for i := range p.held {
				if p.held[i].i >= j {
					p.held[i].i = -1
				}
			}
			if p.last >= j {
				p.key = -1
			}
		}
	}
	p.more = more
	if p.ended && len(fs) > 0 {
		p.key, p.last, p.ended = -1, -1, false
	}
}

// Matrix is the libyuv matrix Chrome converts a picture of color space
// c with: VideoColorSpace::ToGfxColorSpace gives none unless primaries,
// transfer and matrix are all known, and PaintCanvasVideoRenderer takes
// BT.601 for none and for the matrices ColorSpace::ToSkYUVColorSpace
// gives libyuv no constants for (GetYuvContantsForColorSpace).
func Matrix(c media.Color) *kern.YUVMatrix {
	if !valid(c) {
		return &kern.YUVI601
	}
	full := c.Range == 2
	switch c.Matrix {
	case 0:
		return &kern.YUVGBR
	case 1:
		if full {
			return &kern.YUVF709
		}
		return &kern.YUVH709
	case 5, 6:
		if full {
			return &kern.YUVJPEG
		}
	case 9:
		if full {
			return &kern.YUVV2020
		}
		return &kern.YUV2020
	}
	return &kern.YUVI601
}

// valid is whether VideoColorSpace::ToGfxColorSpace makes a color space
// of c.
func valid(c media.Color) bool {
	known := func(v uint8) bool { return v != 2 && v != 3 && v != 0 && v < 23 }
	return known(c.Primaries) && known(c.Transfer) && c.Matrix != 2 && c.Matrix != 3 && c.Matrix <= 14
}

// Close frees the player's pictures.
func (p *Player) Close() {
	p.dec.release()
	p.arena.Reset()
	p.next, p.key, p.last, p.ended = 0, -1, -1, false
	for k := range p.held {
		p.held[k] = held{i: -1}
	}
}

func (p *Player) drop() {
	for k := range p.held {
		p.held[k].i = -1
	}
}

// Frames is how many frames the track shows.
func (p *Player) Frames() int { return len(p.shown) }

// PTS is the presentation time of shown frame i.
func (p *Player) PTS(i int) media.Time { return p.frames[p.shown[i]].PTS }

// End is when shown frame i stops showing: when the next starts, or
// after its duration for the last.
func (p *Player) End(i int) media.Time {
	if i+1 < len(p.shown) {
		return p.PTS(i + 1)
	}
	return p.PTS(i) + p.frames[p.shown[i]].Dur
}

// At is the shown frame at time t: the last to start by t, or the first
// if none has.
func (p *Player) At(t media.Time) int {
	i := sort.Search(len(p.shown), func(i int) bool { return p.PTS(i) > t })
	return max(i-1, 0)
}

// Covering is the shown frame that covers most of the interval [a, b),
// as VideoRendererAlgorithm::FindBestFrameByCoverage picks one, the
// earliest of those that cover as much; the last frame past the end.
func (p *Player) Covering(a, b media.Time) int {
	best, most := p.At(a), media.Time(-1)
	for i := best; i < len(p.shown) && p.PTS(i) < b; i++ {
		c := min(p.End(i), b) - max(p.PTS(i), a)
		if c > most {
			best, most = i, c
		}
	}
	return best
}

// keyOf is the key frame frame i is decoded from: the last at or before
// it whose time is not after its, as the demuxer seeks to the key frame
// before a time. An open GOP's leading pictures, which follow their key
// frame but show before it, decode from the key frame before.
func (p *Player) keyOf(i int) int {
	t := p.frames[i].PTS
	for i > 0 && (!p.frames[i].Key || p.frames[i].PTS > t) {
		i--
	}
	return i
}

// KeyStart is the first shown frame of the run of those decoded from the
// key frame shown frame i is decoded from that ends with i.
func (p *Player) KeyStart(i int) int {
	key := int32(p.keyOf(int(p.shown[i])))
	for i > 0 && p.shown[i-1] >= key {
		i--
	}
	return i
}

// Err is the decode error that stopped the player, if any.
func (p *Player) Err() error { return p.err }

// Picture decodes shown frame i, from the key frame before it unless the
// decoder is on its way to it; false if it does not decode or the player
// stopped.
func (p *Player) Picture(i int) (Picture, bool) {
	if i < 0 || i >= len(p.shown) {
		return Picture{}, false
	}
	if h := &p.held[i%maxHeld]; h.i == i {
		return p.picture(h), true
	}
	if p.err != nil {
		return Picture{}, false
	}
	target := int(p.shown[i])
	key := p.keyOf(target)
	if p.key < 0 || target < p.key || i <= p.last || p.next <= key {
		// A seek: Chrome resets the decoder and decodes from the key
		// frame the demuxer seeks to.
		p.dec.reset()
		p.next, p.key, p.last, p.ended = key, key, -1, false
	}
	p.decode(i, i)
	if h := &p.held[i%maxHeld]; h.i == i {
		return p.picture(h), true
	}
	return Picture{}, false
}

// Ahead decodes the shown frames up to j that follow those decoded, as
// VideoRendererImpl reads ahead of the frame it shows, and keeps their
// pictures; it is false if one fails to decode.
func (p *Player) Ahead(j int) bool {
	j = min(j, len(p.shown)-1)
	if p.err == nil && p.last >= 0 && j > p.last {
		p.decode(j, p.last+1)
	}
	return p.err == nil
}

// decode decodes frames until the decoder gives shown frame i or the
// track ends, keeping the pictures of the shown frames from from on.
func (p *Player) decode(i, from int) {
	d, delays := p.dec.(delayer)
	for p.last < i && !p.ended {
		var err error
		if p.next == len(p.frames) {
			if p.more {
				return
			}
			err = p.dec.flush()
			p.ended = true
		} else {
			data := p.frames[p.next].Data
			if p.alpha != nil {
				p.alpha.setAlpha(p.frames[p.next].Alpha)
			}
			p.next++
			err = p.dec.decode(data, p.next-1)
			p.Decoded++
			if f, ok := p.dec.(failer); ok && err != nil {
				err = &LoggedError{Log: f.failure(err, &p.frames[p.next-1]), Err: err}
			}
		}
		if err != nil {
			if p.fallBack(err) {
				continue
			}
			p.err = ErrDecode
			if !p.gave && !(delays && d.produced()) {
				p.err = ErrFirstDecode
			}
			return
		}
		for o := range p.dec.outputs() {
			fr := p.dec.output(o)
			p.gave = p.gave || !delays || d.produced()
			if fr.tag < 0 || fr.tag >= len(p.rank) || p.rank[fr.tag] < 0 {
				continue
			}
			k := int(p.rank[fr.tag])
			p.last = k
			if k >= from && !p.hold(k, fr) {
				p.err = ErrDecode
				return
			}
		}
	}
}

// failer is a codec whose decode errors Chrome's decoder logs: failure
// is the message of err, met decoding frame fr.
type failer interface {
	failure(err error, fr *media.Frame) string
}

// delayer is a codec Chrome's decoder holds pictures back in, as dav1d's
// frame threads do: produced reports whether it gave one yet.
type delayer interface {
	produced() bool
}

// hold copies the picture of shown frame k out of the decoder's buffers;
// false if page memory has no room for it, which fails the video as a
// decoder out of memory does, not the page.
func (p *Player) hold(k int, fr *frame) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if e, isErr := r.(error); !isErr || !errors.Is(e, pagemem.ErrOutOfMemory) {
				panic(r)
			}
			ok = false
		}
	}()
	h := &p.held[k%maxHeld]
	bps := 1
	if fr.depth > 8 {
		bps = 2
	}
	cw, ch := (fr.w+1)/2, (fr.h+1)/2
	switch fr.chroma {
	case 2:
		ch = fr.h
	case 3:
		cw, ch = fr.w, fr.h
	}
	ys, cs := fr.w*bps, cw*bps
	n := ys*fr.h + 2*cs*ch
	an := 0
	if fr.a != nil {
		an = fr.w * fr.h
	}
	n += an
	if len(h.buf) < n {
		// Grown by half again, so a track whose size changes back and
		// forth takes little more memory than its largest picture.
		c := max(n, len(h.buf)*3/2)
		h.buf = unsafe.Slice((*byte)(p.arena.Memory().Ptr(p.arena.AllocUninit(uint32(c), 16))), c)
	}
	h.y = h.buf[:ys*fr.h]
	h.u = h.buf[ys*fr.h : ys*fr.h+cs*ch]
	h.v = h.buf[ys*fr.h+cs*ch : n-an]
	h.a = nil
	if fr.a != nil {
		h.a = h.buf[n-an : n]
		for y := range fr.h {
			copy(h.a[y*fr.w:(y+1)*fr.w], fr.a[y*fr.aStride:])
		}
	}
	h.i, h.w, h.h, h.yStride, h.cStride = k, fr.w, fr.h, ys, cs
	h.chroma, h.depth, h.matrix = fr.chroma, fr.depth, fr.matrix
	if fr.uv || fr.msb {
		copyHW(h, fr, cw, ch)
		return true
	}
	for y := range fr.h {
		copy(h.y[y*ys:(y+1)*ys], fr.y[y*fr.yStride:])
	}
	for y := range ch {
		copy(h.u[y*cs:(y+1)*cs], fr.u[y*fr.cStride:])
		copy(h.v[y*cs:(y+1)*cs], fr.v[y*fr.cStride:])
	}
	return true
}

func (p *Player) picture(h *held) Picture {
	return Picture{Y: h.y, U: h.u, V: h.v, YStride: h.yStride, CStride: h.cStride, W: h.w, H: h.h, Chroma: h.chroma, Depth: h.depth, Matrix: h.matrix, A: h.a, AStride: h.w, Index: h.i, PTS: p.PTS(h.i)}
}
