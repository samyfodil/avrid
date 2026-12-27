package video

import (
	"errors"
	"sync/atomic"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
)

// HWMode is when players decode on hardware, where an Accelerator is set.
type HWMode uint8

const (
	// HWAuto decodes a track on hardware where it is at least
	// softwareCutoff lines high, as Chrome's DecoderSelector prefers
	// platform decoders from there and software ones below
	// (ResolutionBasedDecoderPriority).
	HWAuto HWMode = iota
	// HWOn decodes every track the hardware takes on it.
	HWOn
	// HWOff decodes in software, as Chrome does with
	// --disable-accelerated-video-decode.
	HWOff
)

// softwareCutoff is DecoderSelector's kSoftwareDecoderHeightCutoff.
const softwareCutoff = 360

// An Accelerator is a machine's hardware video decoders, which a host
// sets with SetAccelerator.
type Accelerator interface {
	// Decoder is a decoder of track t's frames, or an error if the
	// hardware does not decode them.
	Decoder(t *media.Track) (HWDecoder, error)
	// Decodes reports whether the hardware decodes codec c in profile, a
	// codec string's profile_idc, as Chrome's supported profiles cache
	// says it for canPlayType.
	Decodes(c media.Codec, profile int) bool
}

// A HWDecoder decodes a track's frames on hardware, as a codec does: in
// decode order, giving the pictures it completes in the order they show.
type HWDecoder interface {
	// Decode decodes the data of frame tag, shown at pts.
	Decode(data []byte, tag int, pts media.Time) error
	// Flush completes the pictures held back, at the end of the track.
	Flush() error
	// Pictures is how many pictures the last Decode or Flush completed,
	// and Picture gives them.
	Pictures() int
	Picture(i int) HWPicture
	// Reset forgets the pictures and the stream, before a seek.
	Reset()
	// Close frees the decoder.
	Close()
}

// HWPicture is a picture a HWDecoder completed, valid until it decodes
// again: its luma plane, and its chroma planes, or Cb and Cr samples
// interleaved in U, as NV12 and P010 have them, where V is nil. Samples
// are bytes at depth 8 and little-endian 16-bit words otherwise.
type HWPicture struct {
	Y, U, V          []byte
	YStride, CStride int
	W, H             int
	Chroma, Depth    int // as frame has them
	// MSB is set where 16-bit samples hold their value in their high
	// bits, as P010's do.
	MSB bool
	Tag int
	// Colour is the colour description of the stream's VUI.
	Colour h264.Colour
	// Color, where set, is the color space to convert the picture with in
	// place of Colour's, as a decoder that gives one has it.
	Color media.Color
}

var accelerator atomic.Pointer[Accelerator]

// SetAccelerator has players decode on a, as their HWMode allows; nil
// leaves them to software.
func SetAccelerator(a Accelerator) {
	if a == nil {
		accelerator.Store(nil)
		return
	}
	accelerator.Store(&a)
}

func current() Accelerator {
	if a := accelerator.Load(); a != nil {
		return *a
	}
	return nil
}

// HWDecodes reports whether the hardware decodes codec c in profile, as
// mode lets players use it.
func HWDecodes(mode HWMode, c media.Codec, profile int) bool {
	a := current()
	return a != nil && mode != HWOff && a.Decodes(c, profile)
}

// Platform is what the hardware decodes, as mode lets players use it, for
// media.CanPlayTypeOn.
func Platform(mode HWMode) media.Platform {
	if current() == nil || mode == HWOff {
		return nil
	}
	return func(c media.Codec, profile int) bool { return HWDecodes(mode, c, profile) }
}

// PlaysOn reports whether track t's frames decode here, in software or on
// hardware as mode has it.
func PlaysOn(t *media.Track, mode HWMode) bool {
	return Plays(t.Codec) || HWDecodes(mode, t.Codec, TrackProfile(t))
}

// TrackProfile is the profile of a track's decoder configuration: an avcC's
// AVCProfileIndication, an hvcC's general_profile_idc, a vpcC's profile or
// an av1C's seq_profile; -1 if it has none.
func TrackProfile(t *media.Track) int {
	switch c := t.Private; {
	case t.Codec == media.H264 && len(c) > 1:
		return int(c[1])
	case t.Codec == media.HEVC && len(c) > 1:
		return int(c[1] & 31)
	case t.Codec == media.VP9 && len(c) > 4:
		return int(c[4])
	case t.Codec == media.AV1 && len(c) > 1:
		return int(c[1] >> 5)
	}
	return -1
}

// errHW is a hardware decoder that would not open again.
var errHW = errors.New("video: hardware decoder failed")

// A LoggedError is a decoder's failure that Chrome's decoder logs as an
// error before it fails the decode, as VaapiVideoDecoder::SetErrorState
// does: Log is the message.
type LoggedError struct {
	Log string
	Err error
}

func (e *LoggedError) Error() string { return e.Log + ": " + e.Err.Error() }
func (e *LoggedError) Unwrap() error { return e.Err }

// decoders is what decodes track t, in the order DecoderSelector tries
// its decoders: on hardware as mode has it, and in software. Each is nil
// where it does not take the track.
func decoders(f *media.File, t *media.Track, mem *pagemem.Memory, mode HWMode) []func() codec {
	soft := func() codec { return newCodec(f, t, mem) }
	if t.Alpha {
		// Chrome's platform decoders take no alpha channel; VpxVideoDecoder
		// decodes a track with alpha.
		return []func() codec{soft}
	}
	hw := func() codec {
		a := current()
		if a == nil || mode == HWOff {
			return nil
		}
		d, err := a.Decoder(t)
		if err != nil {
			return nil
		}
		return &hwCodec{hw: d, accel: a, track: t, guess: f.Container != ""}
	}
	if mode == HWAuto && t.Height < softwareCutoff {
		return []func() codec{soft, hw}
	}
	return []func() codec{hw, soft}
}

// selectDecoder has the player decode with the first of the decoders
// left that takes the track, as DecoderSelector::SelectDecoder goes on
// from those it tried; false if none does.
func (p *Player) selectDecoder() bool {
	for len(p.rest) > 0 {
		c := p.rest[0]()
		p.rest = p.rest[1:]
		if c != nil {
			p.dec = c
			return true
		}
	}
	return false
}

type hwCodec struct {
	hw     HWDecoder
	frames *[]media.Frame // the player's, which tags index
	accel  Accelerator
	track  *media.Track
	guess  bool
	out    frame
}

func (c *hwCodec) decode(data []byte, tag int) error {
	if c.hw == nil {
		hw, err := c.accel.Decoder(c.track)
		if err != nil {
			return errHW
		}
		c.hw = hw
	}
	var pts media.Time
	if c.frames != nil && tag < len(*c.frames) {
		pts = (*c.frames)[tag].PTS
	}
	return c.hw.Decode(data, tag, pts)
}

func (c *hwCodec) flush() error {
	if c.hw == nil {
		return nil
	}
	return c.hw.Flush()
}

func (c *hwCodec) outputs() int {
	if c.hw == nil {
		return 0
	}
	return c.hw.Pictures()
}

func (c *hwCodec) output(i int) *frame {
	p := c.hw.Picture(i)
	m := Matrix(p.Color)
	if p.Color == (media.Color{}) {
		m = h264Matrix(p.Colour, p.Chroma, c.track, c.guess)
	}
	c.out = frame{y: p.Y, u: p.U, v: p.V, yStride: p.YStride, cStride: p.CStride, w: p.W, h: p.H, chroma: p.Chroma, depth: p.Depth, tag: p.Tag,
		uv: p.V == nil, msb: p.MSB, matrix: m}
	return &c.out
}

func (c *hwCodec) reset() {
	if c.hw != nil {
		c.hw.Reset()
	}
}

func (c *hwCodec) release() {
	if c.hw != nil {
		c.hw.Close()
		c.hw = nil
	}
}

// attach gives a hardware decoder the times of p's frames.
func (p *Player) attach() {
	if h, ok := p.dec.(*hwCodec); ok {
		h.frames = &p.frames
	}
}

// fallBack moves a player whose decoder failed with err to the next
// decoder that takes the track, decoding again from the key frame it
// started from, as DecoderStream::OnDecodeDone falls back to the next
// decoder (kFallbackAfterDecodeError) and re-sends its pending_buffers_.
// It does so only while the decoder has given no picture
// (decoder_produced_a_frame_): after that, or with no decoder left, the
// failure is the pipeline's decode error, and fallBack is false.
func (p *Player) fallBack(err error) bool {
	if le := (*LoggedError)(nil); errors.As(err, &le) && p.log == "" {
		p.log = le.Log
	}
	if p.gave || p.key < 0 {
		return false
	}
	old := p.dec
	old.release()
	if !p.selectDecoder() {
		return false
	}
	p.attach()
	p.Decoded -= p.next - p.key
	p.next, p.last, p.ended = p.key, -1, false
	return true
}

// ErrMessage is the detail of the MediaError a decode error gives: the
// first error the decoders logged, which BatchingMediaLog keeps
// (cached_media_error_for_message_), else DecoderStream's own, which it
// logs only for ErrDecode.
func (p *Player) ErrMessage() string {
	if p.log != "" || p.err == ErrFirstDecode {
		return p.log
	}
	return "video decode error!"
}

// copyHW copies the picture of fr, whose chroma is interleaved or whose
// samples are in their high bits, into h's planes, cw×ch samples of
// chroma.
func copyHW(h *held, fr *frame, cw, ch int) {
	shift := 0
	if fr.msb {
		shift = 16 - fr.depth
	}
	if fr.depth > 8 {
		for y := range fr.h {
			copy16(h.y[y*h.yStride:(y+1)*h.yStride], fr.y[y*fr.yStride:], shift)
		}
	} else {
		for y := range fr.h {
			copy(h.y[y*h.yStride:(y+1)*h.yStride], fr.y[y*fr.yStride:])
		}
	}
	for y := range ch {
		u, v := h.u[y*h.cStride:(y+1)*h.cStride], h.v[y*h.cStride:(y+1)*h.cStride]
		if !fr.uv {
			copy16(u, fr.u[y*fr.cStride:], shift)
			copy16(v, fr.v[y*fr.cStride:], shift)
			continue
		}
		src := fr.u[y*fr.cStride:]
		if fr.depth == 8 {
			src = src[:2*cw]
			for x := range cw {
				u[x], v[x] = src[2*x], src[2*x+1]
			}
			continue
		}
		src = src[:4*cw]
		for x := range cw {
			a := uint16(src[4*x]) | uint16(src[4*x+1])<<8
			b := uint16(src[4*x+2]) | uint16(src[4*x+3])<<8
			a, b = a>>shift, b>>shift
			u[2*x], u[2*x+1] = byte(a), byte(a>>8)
			v[2*x], v[2*x+1] = byte(b), byte(b>>8)
		}
	}
}

// copy16 copies little-endian 16-bit samples shifted right by shift.
func copy16(dst, src []byte, shift int) {
	if shift == 0 {
		copy(dst, src)
		return
	}
	src = src[:len(dst)]
	for i := 0; i+1 < len(dst); i += 2 {
		s := (uint16(src[i]) | uint16(src[i+1])<<8) >> shift
		dst[i], dst[i+1] = byte(s), byte(s>>8)
	}
}
