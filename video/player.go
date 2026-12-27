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
	"github.com/samyfodil/avrid/vp8"
)

// ErrDecode is a frame the decoder could not decode, which stops the
// video where it is, as Chrome's pipeline stops with a decode error.
var ErrDecode = errors.New("video: decode error")

// Plays reports whether frames of codec c decode here.
func Plays(c media.Codec) bool { return c == media.VP8 }

// Picture is a decoded picture: I420 planes, valid until the player
// decodes again, its pixel size, and the matrix that converts it.
type Picture struct {
	Y, U, V          []byte
	YStride, CStride int
	W, H             int
	Matrix           *kern.YUVMatrix
	// Index is the frame's among those the track shows, in time order.
	Index int
	// PTS is the frame's presentation time.
	PTS media.Time
}

// Player is a video track's decoder and the pictures it gives for times.
type Player struct {
	frames []media.Frame // the track's, in decode order
	shown  []int32       // the frames the decoder shows, in time order
	matrix *kern.YUVMatrix
	arena  pagemem.Arena
	dec    vp8.Decoder
	mbs    int // the decoder's size in macroblocks, 0 before a key frame
	next   int // the next frame to decode
	last   int // the last shown frame decoded, -1 for none
	// held are the pictures of the shown frames last decoded and asked
	// for, shown frame i's at i%len(held).
	held [maxHeld]held
	err  error
	// Decoded counts the frames decoded.
	Decoded int
}

// NewPlayer is a player of track ti of f, keeping its pictures in mem,
// or nil if its frames do not decode here.
// maxHeld is how many decoded pictures a Player keeps: VideoRendererImpl
// keeps limits::kMaxVideoFrames.
const maxHeld = 4

type held struct {
	i       int // the shown frame's index, -1 for none
	y, u, v []byte
	w, h    int
}

func NewPlayer(f *media.File, ti int, mem *pagemem.Memory) *Player {
	t := &f.Tracks[ti]
	if t.Kind != media.Video || !Plays(t.Codec) {
		return nil
	}
	p := &Player{last: -1, matrix: Matrix(t.Color)}
	p.drop()
	p.add(f.Frames, ti)
	p.arena.Init(mem)
	p.dec.Arena = &p.arena
	return p
}

func (p *Player) add(fs []media.Frame, ti int) {
	from := len(p.frames)
	for _, fr := range fs {
		if fr.Track == ti {
			p.frames = append(p.frames, fr)
		}
	}
	k := len(p.shown)
	for i := from; i < len(p.frames); i++ {
		// RFC 6386 9.1: the frame tag's show_frame bit.
		if d := p.frames[i].Data; len(d) >= 3 && d[0]&0x10 != 0 {
			p.shown = append(p.shown, int32(i))
		}
	}
	sort.SliceStable(p.shown[k:], func(a, b int) bool { return p.frames[p.shown[k+a]].PTS < p.frames[p.shown[k+b]].PTS })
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
	p.add(rest, ti)
	return true
}

// Matrix is the libyuv matrix Chrome converts a picture of color space
// c with: VideoColorSpace::ToGfxColorSpace gives none unless primaries,
// transfer and matrix are all known, and PaintCanvasVideoRenderer takes
// BT.601 for none.
func Matrix(c media.Color) *kern.YUVMatrix {
	known := func(v uint8) bool { return v != 2 && v != 3 && v != 0 && v < 23 }
	if !known(c.Primaries) || !known(c.Transfer) || c.Matrix == 2 || c.Matrix == 3 || c.Matrix > 14 {
		return &kern.YUVI601
	}
	full := c.Range == 2
	switch c.Matrix {
	case 1:
		if full {
			return &kern.YUVF709
		}
		return &kern.YUVH709
	case 9:
		if full {
			return &kern.YUVV2020
		}
		return &kern.YUV2020
	}
	if full {
		return &kern.YUVJPEG
	}
	return &kern.YUVI601
}

// Close frees the player's pictures.
func (p *Player) Close() {
	p.arena.Reset()
	p.dec = vp8.Decoder{Arena: &p.arena}
	p.mbs, p.next, p.last = 0, 0, -1
	p.drop()
}

func (p *Player) drop() {
	for k := range p.held {
		p.held[k] = held{i: -1}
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

// KeyStart is the first shown frame of those decoded from the key frame
// shown frame i is decoded from.
func (p *Player) KeyStart(i int) int {
	key := int(p.shown[i])
	for key > 0 && !p.frames[key].Key {
		key--
	}
	return sort.Search(len(p.shown), func(j int) bool { return int(p.shown[j]) >= key })
}

// Err is the decode error that stopped the player, if any.
func (p *Player) Err() error { return p.err }

// Picture decodes shown frame i, from the key frame before it if it is
// not ahead of what the player decoded last; false if it does not decode
// or the player stopped.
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
	key := target
	for key > 0 && !p.frames[key].Key {
		key--
	}
	if target < p.next || p.next <= key || p.mbs == 0 {
		p.next, p.last = key, -1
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

// decode decodes the frames from p.next up to shown frame i, keeping the
// pictures of the shown frames from from on.
func (p *Player) decode(i, from int) {
	target := int(p.shown[i])
	for p.next <= target {
		data := p.frames[p.next].Data
		p.next++
		// A key frame of another size takes pictures of its own.
		if len(data) >= 10 && data[0]&1 == 0 {
			if h, err := vp8.ParseKeyHeader(data); err == nil {
				if mbs := (h.W+15)>>4<<16 | (h.H+15)>>4; mbs != p.mbs {
					p.arena.Reset()
					p.dec = vp8.Decoder{Arena: &p.arena}
					p.mbs = mbs
					p.drop()
				}
			}
		}
		fr, show, err := p.dec.Decode(data)
		p.Decoded++
		if err != nil {
			p.err = ErrDecode
			return
		}
		if !show {
			continue
		}
		k := sort.Search(len(p.shown), func(k int) bool { return int(p.shown[k]) >= p.next-1 })
		if k == len(p.shown) || int(p.shown[k]) != p.next-1 {
			continue
		}
		p.last = k
		if k >= from {
			p.hold(k, &fr)
		}
	}
}

// hold copies the picture of shown frame k out of the decoder's buffers.
func (p *Player) hold(k int, fr *vp8.Frame) {
	h := &p.held[k%maxHeld]
	cw, ch := (fr.W+1)/2, (fr.H+1)/2
	if h.y == nil || h.w != fr.W || h.h != fr.H {
		m := p.arena.Memory()
		h.y = unsafe.Slice((*byte)(m.Ptr(p.arena.AllocUninit(uint32(fr.W*fr.H), 1))), fr.W*fr.H)
		h.u = unsafe.Slice((*byte)(m.Ptr(p.arena.AllocUninit(uint32(cw*ch), 1))), cw*ch)
		h.v = unsafe.Slice((*byte)(m.Ptr(p.arena.AllocUninit(uint32(cw*ch), 1))), cw*ch)
		h.w, h.h = fr.W, fr.H
	}
	h.i = k
	for y := range fr.H {
		copy(h.y[y*fr.W:(y+1)*fr.W], fr.Y[y*fr.YStride:])
	}
	for y := range ch {
		copy(h.u[y*cw:(y+1)*cw], fr.U[y*fr.CStride:])
		copy(h.v[y*cw:(y+1)*cw], fr.V[y*fr.CStride:])
	}
}

func (p *Player) picture(h *held) Picture {
	return Picture{Y: h.y, U: h.u, V: h.v, YStride: h.w, CStride: (h.w + 1) / 2, W: h.w, H: h.h, Matrix: p.matrix, Index: h.i, PTS: p.PTS(h.i)}
}
