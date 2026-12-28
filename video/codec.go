package video

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/samyfodil/avrid/av1"
	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/vp8"
	"github.com/samyfodil/avrid/vp9"
)

// codec decodes a track's frames in decode order, and gives the pictures
// they complete in the order they show.
type codec interface {
	// decode decodes the data of frame tag; output then gives the
	// pictures it completed.
	decode(data []byte, tag int) error
	// flush completes the pictures held back to be reordered, at the end
	// of the track.
	flush() error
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
	// a is the alpha plane, rows aStride apart, nil for an opaque frame.
	a       []byte
	aStride int
}

// alphaCodec is a codec that also decodes the alpha channels of a track
// with alpha: setAlpha gives it the alpha data of the frame it decodes
// next.
type alphaCodec interface {
	setAlpha(data []byte)
}

func newCodec(f *media.File, t *media.Track, mem *pagemem.Memory) codec {
	switch t.Codec {
	case media.VP8:
		c := &vp8Codec{matrix: Matrix(t.Color)}
		c.main.init(mem)
		if t.Alpha {
			c.alpha = &vp8Stream{}
			c.alpha.init(mem)
		}
		return c
	case media.VP9:
		c := &vp9Codec{cfg: t.Color}
		c.dec.Memory = mem
		if t.Alpha {
			c.alpha = &vp9.Decoder{Memory: mem}
		}
		return c
	case media.AV1:
		c := &av1Codec{cfg: t.Color}
		c.dec.Memory = mem
		c.dec.MaxPixels = av1MaxPixels
		c.dec.FrameThreads = av1FrameThreads(t.CodedH)
		return c
	case media.H264:
		c := &h264Codec{track: t, guess: f.Container != "", threads: h264FrameThreads(t.CodedW, t.CodedH)}
		c.dec.Memory = mem
		c.dec.MaxBitDepth = 12
		if len(t.Private) > 0 && c.dec.Configure(t.Private) != nil {
			return nil
		}
		return c
	}
	return nil
}

// vp8Stream is a VP8 decoder whose pictures a key frame of another size
// replaces.
type vp8Stream struct {
	a   pagemem.Arena
	dec vp8.Decoder
	mbs int // the decoder's size in macroblocks, 0 before a key frame
}

func (s *vp8Stream) init(mem *pagemem.Memory) {
	s.a.Init(mem)
	s.dec.Arena = &s.a
}

func (s *vp8Stream) decode(data []byte) (vp8.Frame, bool, error) {
	if len(data) >= 10 && data[0]&1 == 0 {
		if h, err := vp8.ParseKeyHeader(data); err == nil {
			if mbs := (h.W+15)>>4<<16 | (h.H+15)>>4; mbs != s.mbs {
				s.release()
				s.mbs = mbs
			}
		}
	}
	return s.dec.Decode(data)
}

func (s *vp8Stream) release() {
	s.a.Reset()
	s.dec = vp8.Decoder{Arena: &s.a}
	s.mbs = 0
}

// vp8Codec decodes VP8, with a second decoder for the alpha channel of a
// track with alpha, as VpxVideoDecoder does.
type vp8Codec struct {
	main      vp8Stream
	alpha     *vp8Stream
	alphaData []byte
	out       frame
	n         int
	matrix    *kern.YUVMatrix
}

func (c *vp8Codec) setAlpha(data []byte) { c.alphaData = data }

func (c *vp8Codec) decode(data []byte, tag int) error {
	c.n = 0
	fr, show, err := c.main.decode(data)
	if err != nil {
		return err
	}
	if !show {
		return nil
	}
	c.out = frame{y: fr.Y, u: fr.U, v: fr.V, yStride: fr.YStride, cStride: fr.CStride, w: fr.W, h: fr.H, chroma: 1, depth: 8, tag: tag, matrix: c.matrix}
	if c.alpha != nil && len(c.alphaData) > 0 {
		a, show, err := c.alpha.decode(c.alphaData)
		if err != nil {
			return err
		}
		if !show {
			return nil
		}
		if a.W != fr.W || a.H != fr.H {
			return errFormat
		}
		c.out.a, c.out.aStride = a.Y, a.YStride
	}
	c.n = 1
	return nil
}

func (c *vp8Codec) flush() error      { c.n = 0; return nil }
func (c *vp8Codec) outputs() int      { return c.n }
func (c *vp8Codec) output(int) *frame { return &c.out }
func (c *vp8Codec) reset()            { c.n = 0 }
func (c *vp8Codec) release() {
	c.main.release()
	if c.alpha != nil {
		c.alpha.release()
	}
	c.n = 0
}

// errFormat is a frame Chrome's decoder decodes but has no pixel format
// for.
var errFormat = errors.New("video: no pixel format")

// vp9Codec decodes VP9, with a second decoder for the alpha channel of a
// track with alpha, as VpxVideoDecoder does.
type vp9Codec struct {
	dec       vp9.Decoder
	alpha     *vp9.Decoder
	alphaData []byte
	cfg       media.Color
	out       frame
	n         int
}

func (c *vp9Codec) setAlpha(data []byte) { c.alphaData = data }

func (c *vp9Codec) decode(data []byte, tag int) error {
	c.n = 0
	if err := c.dec.Decode(data, int64(tag)); err != nil {
		return err
	}
	if c.dec.Frames() == 0 {
		return nil
	}
	f := c.dec.Frame(0)
	chroma := f.ChromaFormat()
	if chroma == 0 {
		// VpxVideoDecoder::CopyVpxImageToVideoFrame has no pixel format
		// for 4:4:0.
		return errFormat
	}
	c.out = frame{y: f.Y, u: f.U, v: f.V, yStride: f.YStride, cStride: f.CStride, w: f.W, h: f.H, chroma: chroma, depth: f.BitDepth, tag: int(f.Tag), matrix: vp9Matrix(&f, c.cfg)}
	if c.alpha != nil && len(c.alphaData) > 0 {
		// VpxVideoDecoder::DecodeAlphaPlane: no frame without an alpha
		// picture, and alpha only on 8-bit 4:2:0, the one format it
		// wraps with an alpha plane.
		if err := c.alpha.Decode(c.alphaData, int64(tag)); err != nil {
			return err
		}
		if c.alpha.Frames() == 0 {
			return nil
		}
		a := c.alpha.Frame(0)
		if a.W != f.W || a.H != f.H || chroma != 1 || f.BitDepth != 8 {
			return errFormat
		}
		c.out.a, c.out.aStride = a.Y, a.YStride
	}
	c.n = 1
	return nil
}

func (c *vp9Codec) flush() error      { c.n = 0; return nil }
func (c *vp9Codec) outputs() int      { return c.n }
func (c *vp9Codec) output(int) *frame { return &c.out }

func (c *vp9Codec) reset() {
	c.dec.Reset()
	if c.alpha != nil {
		c.alpha.Reset()
	}
	c.n = 0
}

func (c *vp9Codec) release() {
	c.dec.Release()
	if c.alpha != nil {
		c.alpha.Release()
	}
	c.n = 0
}

// vp9Matrix is the libyuv matrix Chrome converts VP9 frame f with.
func vp9Matrix(f *vp9.Frame, cfg media.Color) *kern.YUVMatrix {
	return Matrix(VP9Color(f, cfg))
}

// VP9Color is the color space Chrome gives VP9 frame f of a track whose
// config has color space cfg: VpxVideoDecoder::VpxDecode, and VP9Decoder
// for hardware, give it the config's if that makes one, else the one its
// color_space and color_range make.
func VP9Color(f *vp9.Frame, cfg media.Color) media.Color {
	if valid(cfg) {
		return cfg
	}
	c := media.Color{Range: 1}
	if f.FullRange {
		c.Range = 2
	}
	switch f.ColorSpace {
	case 1, 3: // VPX_CS_BT_601, VPX_CS_SMPTE_170
		c.Primaries, c.Transfer, c.Matrix = 6, 6, 6
	case 2: // VPX_CS_BT_709
		c.Primaries, c.Transfer, c.Matrix = 1, 1, 1
	case 4: // VPX_CS_SMPTE_240
		c.Primaries, c.Transfer, c.Matrix = 7, 7, 7
	case 5: // VPX_CS_BT_2020
		c.Primaries, c.Transfer, c.Matrix = 9, 1, 9
		switch {
		case f.BitDepth >= 12:
			c.Transfer = 15
		case f.BitDepth >= 10:
			c.Transfer = 14
		}
	case 7: // VPX_CS_SRGB
		c.Primaries, c.Transfer, c.Matrix = 1, 13, 0
	}
	return c
}

// av1MaxPixels is the frame size Dav1dVideoDecoder has dav1d refuse
// beyond: limits::kMaxCanvas.
const av1MaxPixels = 1<<29 - 1

// NumCPU is the processor count Chrome sizes decoder threads by,
// base::SysInfo::NumberOfProcessors. Tests whose references Chrome gave
// on another machine set it to that machine's.
var NumCPU = runtime.NumCPU

// av1FrameThreads is how many frames dav1d decodes at once for a track
// coded height high, as Dav1dVideoDecoder::Initialize sets its threads:
// GetDecoderThreadCounts, GetRecommendedThreadCount, then dav1d's
// get_num_threads, ceil(sqrt(n_threads)) frames.
func av1FrameThreads(height int) int {
	tile, frame := 2, 2
	switch {
	case height >= 700:
		tile, frame = 4, 3
	case height >= 300:
		tile, frame = 3, 2
	}
	n := min(max(min(frame*(tile+1), NumCPU()), 2), 16)
	fc := 1
	for fc*fc < n {
		fc++
	}
	return fc
}

// av1Codec decodes AV1 as Dav1dVideoDecoder has dav1d decode it.
type av1Codec struct {
	dec     av1.Decoder
	cfg     media.Color
	out     frame
	drained bool
	// grey is a row of mid-grey chroma for monochrome pictures, which
	// Dav1dVideoDecoder gives 4:2:0 planes of 1<<(depth-1).
	grey      []byte
	greyDepth int
}

func (c *av1Codec) decode(data []byte, tag int) error {
	return c.dec.Decode(data, int64(tag))
}

func (c *av1Codec) flush() error {
	c.dec.Flush()
	c.drained = true
	return nil
}

func (c *av1Codec) outputs() int { return c.dec.Frames() }

func (c *av1Codec) reset() {
	c.dec.Reset()
	c.drained = false
}

func (c *av1Codec) release() { c.dec.Release() }

func (c *av1Codec) produced() bool { return c.drained || c.dec.Submitted > c.dec.FrameThreads }

// failure is what Dav1dVideoDecoder::DecodeBuffer logs when dav1d fails
// frame fr: the error dav1d_send_data returns, ERANGE for a frame over
// the size limit and EINVAL for the rest, and the buffer
// (DecoderBuffer::AsHumanReadableString).
func (c *av1Codec) failure(err error, fr *media.Frame) string {
	code := -22
	if err == av1.ErrTooLarge {
		code = -34
	}
	key := 0
	if fr.Key {
		key = 1
	}
	dur := fr.Dur
	if dur == 0 {
		// FFmpegDemuxer gives a packet without a duration none.
		dur = media.NoTime
	}
	return fmt.Sprintf("dav1d_send_data() failed with error %d on {timestamp=%d duration=%d size=%d is_key_frame=%d encrypted=0}", code, int64(fr.PTS), int64(dur), len(fr.Data), key)
}

func (c *av1Codec) output(i int) *frame {
	f := c.dec.Frame(i)
	c.out = frame{y: f.Y, u: f.U, v: f.V, yStride: f.YStride, cStride: f.CStride, w: f.W, h: f.H, chroma: f.ChromaFormat, depth: f.BitDepth, tag: int(f.Tag), matrix: av1Matrix(f.Colour, c.cfg)}
	if f.ChromaFormat == 0 {
		g := c.greyRow(f.W, f.BitDepth)
		c.out.u, c.out.v, c.out.cStride, c.out.chroma = g, g, 0, 1
	}
	return &c.out
}

// greyRow is a row of (w+1)/2 mid-grey chroma samples at depth.
func (c *av1Codec) greyRow(w, depth int) []byte {
	n := (w + 1) / 2
	if depth > 8 {
		n *= 2
	}
	if len(c.grey) < n || c.greyDepth != depth {
		c.grey = make([]byte, n)
		c.greyDepth = depth
		if depth == 8 {
			for i := range c.grey {
				c.grey[i] = 128
			}
		} else {
			g := 1 << (depth - 1)
			for i := 0; i < n; i += 2 {
				c.grey[i], c.grey[i+1] = byte(g), byte(g>>8)
			}
		}
	}
	return c.grey[:n]
}

// av1Matrix is the libyuv matrix Chrome converts an AV1 picture with:
// Dav1dVideoDecoder::DecodeBuffer takes the sequence header's color space
// if it makes one, else the config's.
func av1Matrix(c av1.Colour, cfg media.Color) *kern.YUVMatrix {
	hdr := media.Color{Primaries: uint8(c.Primaries), Transfer: uint8(c.Transfer), Matrix: uint8(c.Matrix), Range: 1}
	if c.FullRange {
		hdr.Range = 2
	}
	if valid(hdr) {
		return Matrix(hdr)
	}
	return Matrix(cfg)
}

// hwMatrix is the libyuv matrix Chrome converts picture p of track t
// from a hardware decoder with.
func hwMatrix(p *HWPicture, t *media.Track, guess bool) *kern.YUVMatrix {
	if t.Codec != media.AV1 {
		return h264Matrix(p.Colour, p.Chroma, t, guess)
	}
	// AV1Decoder::DecodeInternal takes the sequence header's color space
	// where it specifies any of primaries, transfer and matrix, else the
	// config's.
	c := media.Color{Primaries: uint8(p.Colour.Primaries), Transfer: uint8(p.Colour.Transfer), Matrix: uint8(p.Colour.Matrix), Range: 1}
	if p.Colour.FullRange {
		c.Range = 2
	}
	if c.Primaries == 2 && c.Transfer == 2 && c.Matrix == 2 {
		c = t.Color
	}
	return Matrix(c)
}

// InitFails is whether Chrome's decoder for t fails to initialize, which
// fails the video once its pipeline starts: FFmpegVideoDecoder has
// avcodec_open2 size an H.264 decoder to the size the container gives,
// which fails where av_image_check_size refuses it (ff_set_dimensions).
func InitFails(t *media.Track) bool {
	return t.Codec == media.H264 && t.CodedW > 0 && t.CodedH > 0 && !h264.ImageSizeOK(t.CodedW, t.CodedH)
}

// h264FrameThreads is the frame threads FFmpegVideoDecoder has FFmpeg
// decode a w×h track with (GetFFmpegVideoDecoderThreadCount).
func h264FrameThreads(w, h int) int {
	return min(max(min(w*h*3/1920/1080, NumCPU()), 2), 16)
}

// h264Codec decodes H.264 as FFmpegVideoDecoder has FFmpeg decode it,
// with frame threads: a packet's error is given as the packet threads-1
// later is sent, and its pictures and those of the packets between never
// come out.
type h264Codec struct {
	dec     h264.Decoder
	track   *media.Track
	guess   bool
	out     frame
	threads int
	failed  error // the error the threads have yet to give
	wait    int   // the packets until they give it
}

func (c *h264Codec) decode(data []byte, tag int) error {
	if c.failed != nil {
		if c.wait--; c.wait > 0 {
			return nil
		}
		return c.failed
	}
	err := c.dec.Decode(data, int64(tag))
	// A picture's reference marking is done as the next packet is
	// submitted (ff_h264_update_thread_context), which fails at once.
	if err == nil || err == h264.ErrMarking {
		return err
	}
	c.failed, c.wait = err, c.threads-1
	return nil
}

// flush drains the decoder at the end of the stream. An error the
// threads still hold comes from avcodec_receive_frame then, which
// FFmpegVideoDecoder logs only at debug level.
func (c *h264Codec) flush() error {
	if c.failed != nil {
		return c.failed
	}
	return c.dec.Flush()
}

func (c *h264Codec) outputs() int {
	if c.failed != nil {
		return 0
	}
	return c.dec.Frames()
}

func (c *h264Codec) reset() {
	c.dec.Reset()
	c.failed = nil
}

// failure is what FFmpegVideoDecoder::FFmpegDecode logs when
// avcodec_send_packet fails sending frame fr. A picture too large for a
// VideoFrame fails in OnNewFrame instead, which logs nothing.
func (c *h264Codec) failure(err error, fr *media.Frame) string {
	if err == h264.ErrFrameSize {
		return ""
	}
	key := 0
	if fr.Key {
		key = 1
	}
	dur := fr.Dur
	if dur == 0 {
		dur = media.NoTime
	}
	return fmt.Sprintf("Failed to send video packet for decoding: {timestamp=%d duration=%d size=%d is_key_frame=%d encrypted=0}", int64(fr.PTS), int64(dur), len(fr.Data), key)
}

func (c *h264Codec) release() {
	c.dec.Release()
	c.failed = nil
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
