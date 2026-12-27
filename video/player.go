// Package video decodes the pictures of a video track for the times a
// video element shows them, as Chrome's VideoRendererImpl hands frames
// to its compositor.
package video

import (
	"errors"
	"sort"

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
	at     int // the shown frame whose picture pic is, -1 for none
	pic    vp8.Frame
	err    error
	// Decoded counts the frames decoded.
	Decoded int
}

// NewPlayer is a player of track ti of f, keeping its pictures in mem,
// or nil if its frames do not decode here.
func NewPlayer(f *media.File, ti int, mem *pagemem.Memory) *Player {
	t := &f.Tracks[ti]
	if t.Kind != media.Video || !Plays(t.Codec) {
		return nil
	}
	p := &Player{at: -1, matrix: Matrix(t.Color)}
	for _, fr := range f.Frames {
		if fr.Track == ti {
			p.frames = append(p.frames, fr)
		}
	}
	for i, fr := range p.frames {
		// RFC 6386 9.1: the frame tag's show_frame bit.
		if len(fr.Data) >= 3 && fr.Data[0]&0x10 != 0 {
			p.shown = append(p.shown, int32(i))
		}
	}
	sort.SliceStable(p.shown, func(a, b int) bool { return p.frames[p.shown[a]].PTS < p.frames[p.shown[b]].PTS })
	p.arena.Init(mem)
	p.dec.Arena = &p.arena
	return p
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
	p.mbs, p.next, p.at = 0, 0, -1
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

// Err is the decode error that stopped the player, if any.
func (p *Player) Err() error { return p.err }

// Picture decodes shown frame i, from the key frame before it if it is
// not ahead of what the player decoded last; false if it does not decode
// or the player stopped.
func (p *Player) Picture(i int) (Picture, bool) {
	if i < 0 || i >= len(p.shown) {
		return Picture{}, false
	}
	if i == p.at {
		return p.picture(), true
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
		p.next = key
	}
	p.at = -1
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
				}
			}
		}
		fr, show, err := p.dec.Decode(data)
		p.Decoded++
		if err != nil {
			p.err = ErrDecode
			return Picture{}, false
		}
		if show && p.next-1 == target {
			p.pic, p.at = fr, i
		}
	}
	if p.at != i {
		return Picture{}, false
	}
	return p.picture(), true
}

func (p *Player) picture() Picture {
	f := &p.pic
	return Picture{Y: f.Y, U: f.U, V: f.V, YStride: f.YStride, CStride: f.CStride, W: f.W, H: f.H, Matrix: p.matrix, Index: p.at, PTS: p.PTS(p.at)}
}
