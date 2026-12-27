package video

import (
	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/vp8"
)

// codec decodes a track's frames in decode order, and gives the pictures
// they complete in the order they show.
type codec interface {
	// decode decodes the data of frame tag; output then gives the
	// pictures it completed.
	decode(data []byte, tag int) error
	// flush completes the pictures held back to be reordered, at the end
	// of the track.
	flush()
	outputs() int
	output(i int) *frame
	// reset forgets the pictures and the stream, before a seek.
	reset()
	// release frees the decoder's memory.
	release()
}

// frame is a picture a codec completed, valid until it decodes again:
// samples are bytes at depth 8, little-endian 16-bit words otherwise.
type frame struct {
	y, u, v          []byte
	yStride, cStride int
	w, h             int
	chroma           int // 1 for 4:2:0, 2 for 4:2:2, 3 for 4:4:4
	depth            int
	tag              int
	matrix           *kern.YUVMatrix
	uv, msb          bool // as hw.go's copyHW takes them
}

func newCodec(f *media.File, t *media.Track, mem *pagemem.Memory) codec {
	switch t.Codec {
	case media.VP8:
		c := &vp8Codec{matrix: Matrix(t.Color)}
		c.a.Init(mem)
		c.dec.Arena = &c.a
		return c
	case media.H264:
		c := &h264Codec{track: t, guess: f.Container != ""}
		c.dec.Memory = mem
		c.dec.MaxBitDepth = 12
		if len(t.Private) > 0 && c.dec.Configure(t.Private) != nil {
			return nil
		}
		return c
	}
	return nil
}

type vp8Codec struct {
	a      pagemem.Arena
	dec    vp8.Decoder
	mbs    int // the decoder's size in macroblocks, 0 before a key frame
	out    frame
	n      int
	matrix *kern.YUVMatrix
}

func (c *vp8Codec) decode(data []byte, tag int) error {
	c.n = 0
	// A key frame of another size takes pictures of its own.
	if len(data) >= 10 && data[0]&1 == 0 {
		if h, err := vp8.ParseKeyHeader(data); err == nil {
			if mbs := (h.W+15)>>4<<16 | (h.H+15)>>4; mbs != c.mbs {
				c.a.Reset()
				c.dec = vp8.Decoder{Arena: &c.a}
				c.mbs = mbs
			}
		}
	}
	fr, show, err := c.dec.Decode(data)
	if err != nil {
		return err
	}
	if show {
		c.out = frame{y: fr.Y, u: fr.U, v: fr.V, yStride: fr.YStride, cStride: fr.CStride, w: fr.W, h: fr.H, chroma: 1, depth: 8, tag: tag, matrix: c.matrix}
		c.n = 1
	}
	return nil
}

func (c *vp8Codec) flush()            { c.n = 0 }
func (c *vp8Codec) outputs() int      { return c.n }
func (c *vp8Codec) output(int) *frame { return &c.out }
func (c *vp8Codec) reset()            { c.n = 0 }
func (c *vp8Codec) release() {
	c.a.Reset()
	c.dec = vp8.Decoder{Arena: &c.a}
	c.mbs, c.n = 0, 0
}

type h264Codec struct {
	dec   h264.Decoder
	track *media.Track
	guess bool
	out   frame
}

func (c *h264Codec) decode(data []byte, tag int) error {
	return c.dec.Decode(data, int64(tag))
}

func (c *h264Codec) flush()       { c.dec.Flush() }
func (c *h264Codec) outputs() int { return c.dec.Frames() }
func (c *h264Codec) reset()       { c.dec.Reset() }

func (c *h264Codec) release() {
	c.dec.Release()
	if len(c.track.Private) > 0 {
		c.dec.Configure(c.track.Private)
	}
}

func (c *h264Codec) output(i int) *frame {
	f := c.dec.Frame(i)
	chroma := max(f.ChromaFormat, 1)
	c.out = frame{y: f.CodedY, u: f.CodedU, v: f.CodedV, yStride: f.YStride, cStride: f.CStride, w: f.W, h: f.H, chroma: chroma, depth: f.BitDepth, tag: int(f.Tag), matrix: h264Matrix(f.Colour, chroma, c.track, c.guess)}
	return &c.out
}

// h264Matrix is the libyuv matrix Chrome converts an H.264 frame of
// colour c with, as FFmpegVideoDecoder::OnNewFrame picks its color space:
// BT.709 for an RGB matrix outside 4:4:4; the colour of the VUI if it
// makes a color space; full-range BT.601 for a VUI with only the
// full-range flag; else the track's, which FFmpegDemuxer, for a file
// not played through a MediaSource (guess), takes from the height when
// neither container nor VUI gives one (AVStreamToVideoDecoderConfig).
func h264Matrix(c h264.Colour, chroma int, t *media.Track, guess bool) *kern.YUVMatrix {
	vui := media.Color{Primaries: uint8(c.Primaries), Transfer: uint8(c.Transfer), Matrix: uint8(c.Matrix), Range: 1}
	if c.FullRange {
		vui.Range = 2
	}
	switch {
	case c.Matrix == 0 && chroma != 3:
		return &kern.YUVH709
	case c.Primaries != 2 || c.Transfer != 2 || c.Matrix != 2:
		if valid(vui) && c.Matrix == 0 {
			return &kern.YUVGBR
		}
		if valid(vui) {
			return Matrix(vui)
		}
	case c.FullRange:
		return &kern.YUVJPEG
	}
	if !guess {
		return Matrix(t.Color)
	}
	// FFmpegDemuxer's config has the VUI's colour when the container has
	// none.
	cfg := t.Color
	if cfg == (media.Color{}) {
		cfg = vui
	}
	if cfg.Primaries == 2 && cfg.Transfer == 2 && cfg.Matrix == 2 {
		if t.Height >= 720 {
			return &kern.YUVH709
		}
		return &kern.YUVI601
	}
	return Matrix(cfg)
}
