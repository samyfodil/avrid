// Package vp8 decodes VP8 (RFC 6386): the key and inter frames of a video
// stream, as libvpx decodes them, to the sample, and the key frame of a
// lossy WebP image, as libwebp does.
package vp8

import (
	"encoding/binary"
	"errors"
	"runtime"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

var (
	// ErrFormat is a frame that is not VP8 or breaks its rules.
	ErrFormat = errors.New("vp8: corrupt frame")
	// ErrTruncated is a frame whose data ends early.
	ErrTruncated = errors.New("vp8: truncated frame")
	// ErrNoKeyFrame is an inter frame with no key frame before it.
	ErrNoKeyFrame = errors.New("vp8: no key frame to start from")
	// ErrTooLarge is a video frame whose pictures the arena has no room
	// for. libvpx takes any frame 14 bits give the size of, and Chrome
	// holds VP8 to no smaller size (VpxVideoDecoder).
	ErrTooLarge = errors.New("vp8: frame too large")
)

// Frame is a decoded picture: 8-bit Y samples, and U and V at half the
// width and height, rounded up.
type Frame struct {
	Y, U, V          []byte // from the top-left sample, rows YStride and CStride apart
	YStride, CStride int
	W, H             int
}

// Header is what a key frame's header says of the stream.
type Header struct {
	W, H           int
	HScale, VScale int // the upscaling the encoder asks for, which decoders leave to their callers
	// ColorSpace and Clamping are the frame header's color_space and
	// clamping_type bits.
	ColorSpace, Clamping int
}

// Decoder decodes the frames of a VP8 stream in order. Its zero value is
// ready to use.
type Decoder struct {
	// Arena, if set, is where the decoder keeps its pictures and tables,
	// which hold no Go pointers.
	Arena *pagemem.Arena
	// WebP decodes a key frame as libwebp decodes a lossy WebP image's,
	// which differs from libvpx where a stream breaks its rules: the
	// quantizer and filter levels are clamped once, a block whose
	// coefficients are all zero counts as skipped, a partition's size
	// runs no further than the data, and reading past any partition's end
	// fails the image.
	WebP bool

	maxPixels int // the most samples a frame has, any number if 0
	hdr       Header
	keyed     bool
	mbw, mbh  int
	border    int
	pics      [4]picture
	last      int // the pictures the references are, -1 for none
	golden    int
	altref    int
	cur       int

	fc, saved entropy
	f         frameHeader
	seg       segmentation
	lfDelta   lfDeltas
	sharp     int
	signBias  [4]bool

	mbs    []mbInfo // (mbw+1)×(mbh+1), with a row above and a column left of the frame
	subs   []mvec   // 16 vectors a macroblock, for split ones
	segMap []uint8
	upNz   []uint8
	upNzY2 []uint8
	upPred []uint8
	w      *work
	fp     boolDec
	op     [8]boolDec
	err    error // the first corruption found in the frame
}

// picture is a decoded frame with borders around its planes.
type picture struct {
	buf     []byte
	y, u, v plane
	used    bool
}

// plane is a plane of a picture: sample (0, 0) is buf[off], rows stride
// apart, w×h samples (the macroblock-aligned size), border more around.
type plane struct {
	buf         []byte
	off, stride int
	w, h        int
}

type entropy struct {
	coef   [4][8][3][11]uint8
	ymode  [4]uint8
	uvmode [3]uint8
	mv     [2][mvProbs]uint8
}

type segmentation struct {
	enabled, updateMap, absDelta bool
	quant, lf                    [4]int
	prob                         [3]uint8
}

type lfDeltas struct {
	enabled   bool
	ref, mode [4]int
}

// frameHeader is the header of the frame being decoded.
type frameHeader struct {
	key, show      bool
	bilinear, full bool
	simple         bool
	level          int
	quant          [4][3][2]int32 // segment, Y1/Y2/UV, DC/AC
	nPart          int
	useSkip        bool
	skipProb       uint8
	intraProb      uint8
	lastProb       uint8
	goldenProb     uint8
	refreshGolden  bool
	refreshAlt     bool
	copyGolden     int
	copyAlt        int
	refreshEntropy bool
	refreshLast    bool
	filters        [4][4][4]filterParams // segment, reference, mode
}

type filterParams struct {
	limit, ilevel, hev uint8
}

// mvec is a motion vector in eighths of a luma sample, always even: the
// quarter samples of the bitstream doubled, as libvpx keeps them.
type mvec struct{ y, x int16 }

// mbInfo is what a macroblock's neighbors and the loop filter use of it.
type mbInfo struct {
	mv    mvec
	ref   uint8 // refIntra, refLast, refGolden or refAlt
	mode  uint8
	split bool
	inner bool // its inner edges are filtered
	lf    filterParams
}

const (
	refIntra = iota
	refLast
	refGolden
	refAlt
)

// Macroblock modes: the intra ones, then the inter ones.
const (
	modeDC = iota
	modeTM
	modeV
	modeH
	modeB
	modeZero
	modeNearest
	modeNear
	modeNew
	modeSplit
)

// work is the decoder's fixed-size working state.
type work struct {
	// coeff holds a macroblock's 16 Y, 4 U and 4 V blocks, then Y2.
	coeff [25 * 16]int16
	// emu holds a block of a reference with the samples outside it
	// extended, for vectors pointing out of its borders.
	emu [21 * 21]byte
	tmp [21 * 16]byte
}

// Header is what the last key frame said of the stream.
func (d *Decoder) Header() Header { return d.hdr }

// Decode decodes the next frame of the stream and reports whether it is
// shown, as frames are but those coded to be only referred to. The frame
// is valid until the next call. Where the stream is corrupt, Decode fails
// and the decoder needs a key frame to go on.
func (d *Decoder) Decode(b []byte) (fr Frame, show bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			d.keyed = false
			fr, show, err = Frame{}, false, ErrFormat
			if e, ok := r.(error); ok && errors.Is(e, pagemem.ErrOutOfMemory) && !d.WebP {
				d.mbs = nil
				err = ErrTooLarge
				return
			}
			if _, ok := r.(runtime.Error); !ok {
				panic(r)
			}
		}
	}()
	if err := d.decode(b); err != nil {
		d.keyed = false
		return Frame{}, false, err
	}
	p := &d.pics[d.cur]
	return d.frame(p), d.f.show, nil
}

func (d *Decoder) frame(p *picture) Frame {
	w, h := d.hdr.W, d.hdr.H
	cw, ch := (w+1)>>1, (h+1)>>1
	return Frame{
		Y:       p.y.buf[p.y.off : p.y.off+(h-1)*p.y.stride+w],
		U:       p.u.buf[p.u.off : p.u.off+(ch-1)*p.u.stride+cw],
		V:       p.v.buf[p.v.off : p.v.off+(ch-1)*p.v.stride+cw],
		YStride: p.y.stride, CStride: p.u.stride,
		W: w, H: h,
	}
}

// ParseKeyHeader reads the size of the key frame b starts with.
func ParseKeyHeader(b []byte) (Header, error) {
	if len(b) < 10 {
		return Header{}, ErrTruncated
	}
	if b[0]&1 != 0 || b[3] != 0x9d || b[4] != 0x01 || b[5] != 0x2a {
		return Header{}, ErrFormat
	}
	h := Header{
		W:      int(binary.LittleEndian.Uint16(b[6:]) & 0x3fff),
		H:      int(binary.LittleEndian.Uint16(b[8:]) & 0x3fff),
		HScale: int(b[7] >> 6),
		VScale: int(b[9] >> 6),
	}
	if h.W == 0 || h.H == 0 {
		return Header{}, ErrFormat
	}
	return h, nil
}

func (d *Decoder) decode(b []byte) error {
	if len(b) < 3 {
		return ErrTruncated
	}
	tag := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
	f := &d.f
	*f = frameHeader{key: tag&1 == 0, show: tag>>4&1 != 0}
	version := int(tag >> 1 & 7)
	part := int(tag >> 5)
	if d.WebP && (version > 3 || !f.show) {
		return ErrFormat
	}
	// vp8_setup_version: versions 4 to 7 decode as 0.
	f.bilinear = version >= 1 && version <= 3
	f.full = version == 3
	if f.key {
		h, err := ParseKeyHeader(b)
		if err != nil {
			return err
		}
		b = b[10:]
		if err := d.resize(h); err != nil {
			return err
		}
	} else {
		if !d.keyed || d.WebP {
			return ErrNoKeyFrame
		}
		b = b[3:]
	}
	if part > len(b) {
		return ErrTruncated
	}
	d.err = nil
	if err := d.headers(b[:part], b[part:]); err != nil {
		return err
	}
	d.cur = d.freePicture()
	if d.cur < 0 {
		return ErrFormat
	}
	d.frameRows()
	if d.err != nil {
		return d.err
	}
	if d.f.level != 0 {
		d.loopFilter()
	}
	if !d.WebP {
		d.extend(&d.pics[d.cur])
	}
	d.refresh()
	if !f.refreshEntropy {
		d.fc = d.saved
	}
	d.keyed = true
	return nil
}

// resize sets the decoder up for key frames of size h.
func (d *Decoder) resize(h Header) error {
	if d.maxPixels > 0 && h.W*h.H > d.maxPixels {
		return ErrTooLarge
	}
	mbw, mbh := (h.W+15)>>4, (h.H+15)>>4
	if d.w == nil {
		d.w = allocOf[work](d)
	}
	if mbw != d.mbw || mbh != d.mbh || d.mbs == nil {
		d.mbw, d.mbh = mbw, mbh
		d.border = 32
		if d.WebP {
			d.border = 4
		}
		d.pics = [4]picture{}
		d.mbs = allocSlice[mbInfo](d, (mbw+1)*(mbh+1))
		d.subs = allocSlice[mvec](d, 16*mbw*mbh)
		d.segMap = allocSlice[uint8](d, mbw*mbh)
		d.upNz = allocSlice[uint8](d, mbw)
		d.upNzY2 = allocSlice[uint8](d, mbw)
		d.upPred = allocSlice[uint8](d, 4*mbw)
	}
	d.hdr = h
	d.last, d.golden, d.altref = -1, -1, -1
	return nil
}

// freePicture is a picture no reference is, allocated the first time:
// there is always one, of the four.
func (d *Decoder) freePicture() int {
	for i := range d.pics {
		if i == d.last || i == d.golden || i == d.altref {
			continue
		}
		p := &d.pics[i]
		if p.buf == nil {
			d.allocPicture(p)
		}
		return i
	}
	return -1
}

func (d *Decoder) allocPicture(p *picture) {
	b := d.border
	yw, yh := 16*d.mbw, 16*d.mbh
	cw, ch := yw/2, yh/2
	ys, cs := yw+2*b, cw+2*b
	ysize, csize := ys*(yh+2*b), cs*(ch+2*b)
	p.buf = allocSlice[byte](d, ysize+2*csize)
	p.y = plane{buf: p.buf[:ysize], off: b*ys + b, stride: ys, w: yw, h: yh}
	p.u = plane{buf: p.buf[ysize : ysize+csize], off: b*cs + b, stride: cs, w: cw, h: ch}
	p.v = plane{buf: p.buf[ysize+csize:], off: b*cs + b, stride: cs, w: cw, h: ch}
}

// refresh updates the references after a frame, as libvpx's
// swap_frame_buffers: the copies first, the alternate's before the
// golden's, which takes the alternate as it is then.
func (d *Decoder) refresh() {
	f := &d.f
	if f.key {
		d.last, d.golden, d.altref = d.cur, d.cur, d.cur
		return
	}
	switch f.copyAlt {
	case 1:
		d.altref = d.last
	case 2:
		d.altref = d.golden
	}
	switch f.copyGolden {
	case 1:
		d.golden = d.last
	case 2:
		d.golden = d.altref
	}
	if f.refreshGolden {
		d.golden = d.cur
	}
	if f.refreshAlt {
		d.altref = d.cur
	}
	if f.refreshLast {
		d.last = d.cur
	}
}

// extend repeats a picture's edge samples into its borders, for the
// vectors of later frames to point into.
func (d *Decoder) extend(p *picture) {
	for _, pl := range [3]*plane{&p.y, &p.u, &p.v} {
		b := d.border
		for y := range pl.h {
			row := pl.buf[pl.off+y*pl.stride-b : pl.off+y*pl.stride+pl.w+b]
			l, r := row[b], row[b+pl.w-1]
			for i := range b {
				row[i] = l
				row[b+pl.w+i] = r
			}
		}
		first := pl.buf[pl.off-b : pl.off+pl.w+b]
		last := pl.buf[pl.off+(pl.h-1)*pl.stride-b : pl.off+(pl.h-1)*pl.stride+pl.w+b]
		for i := 1; i <= b; i++ {
			copy(pl.buf[pl.off-i*pl.stride-b:], first)
			copy(pl.buf[pl.off+(pl.h-1+i)*pl.stride-b:], last)
		}
	}
}

func allocSlice[T any](d *Decoder, n int) []T {
	if d.Arena == nil {
		return make([]T, n)
	}
	var z T
	size := int64(n) * int64(unsafe.Sizeof(z))
	if size > 1<<31 {
		panic(pagemem.ErrOutOfMemory)
	}
	ref := d.Arena.Alloc(uint32(size), uint32(max(unsafe.Alignof(z), 1)))
	return unsafe.Slice((*T)(d.Arena.Memory().Ptr(ref)), n)
}

func allocOf[T any](d *Decoder) *T {
	return &allocSlice[T](d, 1)[0]
}
