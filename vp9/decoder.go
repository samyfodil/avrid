// Package vp9 decodes VP9 video as libvpx, which Chrome decodes it with
// (VpxVideoDecoder), does: the same samples, the same frames shown, the
// same streams refused.
package vp9

import (
	"errors"
	"runtime"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

var (
	// ErrFormat is data that is not VP9 or that breaks its rules where
	// libvpx gives up on it (VPX_CODEC_CORRUPT_FRAME and the like).
	ErrFormat = errors.New("vp9: invalid data")
	// ErrUnsupported is a stream libvpx does not decode
	// (VPX_CODEC_UNSUP_BITSTREAM).
	ErrUnsupported = errors.New("vp9: unsupported stream")
	// ErrTooLarge is a frame larger than the decoder takes.
	ErrTooLarge = errors.New("vp9: frame too large")
)

// MaxPixels bounds the frames the decoder takes: Chrome's software
// decoders take none larger than 8192×4352 (kDefaultSwDecodeSizeMax).
const MaxPixels = 8192 * 4352

// maxDim is the largest width or height libvpx takes as Chrome builds it
// (DECODE_WIDTH_LIMIT and DECODE_HEIGHT_LIMIT).
const maxDim = 16384

// Frame is a decoded frame. Samples are bytes where BitDepth is 8 and
// little-endian 16-bit words otherwise. The planes start at the frame's
// top-left sample; U and V are subsampled by SubX and SubY. A frame is
// valid until the next call to Decode.
type Frame struct {
	Y, U, V    []byte
	YStride    int // in bytes
	CStride    int
	W, H       int
	SubX, SubY int
	BitDepth   int
	// ColorSpace is the bitstream's color_space (vpx_color_space_t), and
	// FullRange its color_range.
	ColorSpace int
	FullRange  bool
	Tag        int64
	Key        bool
	// Slot is the buffer the frame is in, which an Accelerator decoded it
	// into; its planes are then nil, and RenderW and RenderH its
	// render_size.
	Slot             int
	RenderW, RenderH int
}

// ChromaFormat is the frame's chroma format as H.264 numbers them: 1
// 4:2:0, 2 4:2:2, 3 4:4:4, and 0 for 4:4:0, which has no number there.
func (f *Frame) ChromaFormat() int {
	switch {
	case f.SubX == 1 && f.SubY == 1:
		return 1
	case f.SubX == 1:
		return 2
	case f.SubY == 0:
		return 3
	}
	return 0
}

const (
	numRefs = 8
	numBufs = numRefs + 4
)

type mv struct{ row, col int16 }

type mvRef struct {
	ref [2]int8
	mv  [2]mv
}

// frameBuf is a frame buffer, libvpx's RefCntBuffer.
type frameBuf struct {
	arena   pagemem.Arena
	mem     []byte // where the planes and motion vectors are
	planes  [3][]byte
	stride  [3]int // in samples
	w, h    int
	cw, ch  int // chroma crop size
	alW     int // the width aligned to 8, y_width
	alH     int
	depth   int
	ssx     int
	ssy     int
	cs      int
	full    bool
	renderW int // with an Accelerator, render_size
	renderH int
	mvs     []mvRef
	refs    int
	key     bool
	shown   bool
	tag     int64
	capSize int
}

// Decoder decodes a VP9 stream frame by frame.
type Decoder struct {
	// Memory, if set, is where the decoder keeps its frames and tables,
	// which hold no Go pointers.
	Memory *pagemem.Memory
	// Accel, if set, decodes the frames, the decoder only parsing their
	// headers and keeping the reference slots.
	Accel Accelerator
	hw    hwState
	ctxA  pagemem.Arena // tables of the frame size

	maxPixels int

	h              header
	seg            segmentation
	lfDeltaEnabled bool
	refDeltas      [4]int
	modeDeltas     [2]int
	fc             probs
	ctxs           [4]probs
	ctxReady       [4]bool
	counts         counts
	dq             [8][2][2]int32 // by segment, luma or chroma, DC or AC

	started       bool
	needResync    bool
	lastFrameType int
	lastIntraOnly bool
	lastShow      bool
	lastW, lastH  int
	usePrevMVs    bool

	bufs   [numBufs]frameBuf
	refMap [numRefs]int
	cur    int
	prev   int // the buffer of the last frame decoded, prev_frame
	out    int // the buffer shown by the last Decode, or -1
	tag    int64

	miCols, miRows int
	sbCols, sbRows int
	aboveCtx       [3][]uint8
	aboveSeg       []uint8
	mis            []modeInfo
	grid           []int32
	segMaps        [2][]uint8 // current, last

	tiles []tile
	scale [3]scaleFactors
}

func (d *Decoder) init() {
	if !d.started && !d.needResync {
		d.needResync = true
		for i := range d.refMap {
			d.refMap[i] = -1
		}
		d.cur, d.prev, d.out = -1, -1, -1
	}
}

// Decode decodes one frame or superframe, as libvpx's decoder_decode,
// with tag for the frame it shows.
func (d *Decoder) Decode(data []byte, tag int64) (err error) {
	d.init()
	d.out = -1
	d.tag = tag
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok && errors.Is(e, pagemem.ErrOutOfMemory) {
				err = ErrTooLarge
				return
			}
			if _, ok := r.(runtime.Error); ok {
				err = ErrFormat
				return
			}
			panic(r)
		}
	}()
	return d.decode(data)
}

func (d *Decoder) decode(data []byte) error {
	var sizes [8]int
	n, err := parseSuperframe(data, &sizes)
	if err != nil {
		return err
	}
	if n > 0 {
		off := 0
		for i := range n {
			if sizes[i] > len(data)-off {
				return ErrFormat
			}
			if _, err := d.decodeOne(data[off : off+sizes[i]]); err != nil {
				return err
			}
			off += sizes[i]
		}
	} else {
		off := 0
		for off < len(data) {
			end, err := d.decodeOne(data[off:])
			if err != nil {
				return err
			}
			off += end
			for off < len(data) && data[off] == 0 {
				off++
			}
		}
	}
	if d.cur >= 0 && d.h.show {
		d.out = d.cur
	}
	return nil
}

// parseSuperframe is vp9_parse_superframe_index.
func parseSuperframe(data []byte, sizes *[8]int) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	m := data[len(data)-1]
	if m&0xe0 != 0xc0 {
		return 0, nil
	}
	frames := int(m&7) + 1
	mag := int(m>>3&3) + 1
	sz := 2 + mag*frames
	if len(data) < sz || data[len(data)-sz] != m {
		return 0, ErrFormat
	}
	x := data[len(data)-sz+1:]
	for i := range frames {
		v := 0
		for j := range mag {
			v |= int(x[0]) << (8 * j)
			x = x[1:]
		}
		sizes[i] = v
	}
	return frames, nil
}

// Shows reports whether decoding packet data gives a frame to show, as
// vp9_get_raw_frame does after decoder_decode: whether the last frame of
// a superframe, or the packet's frame, is shown or shows an existing one.
func Shows(data []byte) bool {
	var sizes [8]int
	n, err := parseSuperframe(data, &sizes)
	if err != nil {
		return false
	}
	if n > 0 {
		off := 0
		for i := range n - 1 {
			off += sizes[i]
		}
		if off >= len(data) {
			return false
		}
		data = data[off:]
	}
	if len(data) == 0 {
		return false
	}
	r := bitReader{buf: data}
	r.lit(2)
	if r.bit()|r.bit()<<1 == 3 {
		r.bit()
	}
	if r.bit() != 0 {
		return true
	}
	r.bit()
	return r.bit() != 0 && !r.err
}

// peek is decoder_peek_si_internal: whether data starts a stream, a key
// frame or an intra-only one.
func peek(data []byte) error {
	if len(data) < 1 {
		return ErrUnsupported
	}
	r := bitReader{buf: data}
	marker := r.lit(2)
	profile := r.bit() | r.bit()<<1
	if profile > 2 {
		profile += r.bit()
	}
	if marker != 2 || profile > 3 {
		return ErrUnsupported
	}
	if r.bit() != 0 {
		return ErrFormat
	}
	if len(data) < 10 {
		return ErrUnsupported
	}
	key := r.bit() == 0
	show := r.bit() != 0
	errorRes := r.bit() != 0
	if key {
		if r.lit(24) != 0x498342 {
			return ErrUnsupported
		}
		return peekColor(&r, profile)
	}
	intraOnly := false
	if !show {
		intraOnly = r.bit() != 0
	}
	if !intraOnly {
		return ErrFormat
	}
	if !errorRes {
		r.lit(2)
	}
	if r.lit(24) != 0x498342 {
		return ErrUnsupported
	}
	if profile > 0 {
		if err := peekColor(&r, profile); err != nil {
			return err
		}
		if len(data) < 11 {
			return ErrUnsupported
		}
	}
	return nil
}

// peekColor is parse_bitdepth_colorspace_sampling.
func peekColor(r *bitReader, profile int) error {
	if profile >= 2 {
		r.bit()
	}
	if r.lit(3) != 7 {
		r.bit()
		if profile == 1 || profile == 3 {
			if ssx, ssy := r.bit(), r.bit(); ssx == 1 && ssy == 1 {
				return ErrUnsupported
			}
			if r.bit() != 0 {
				return ErrUnsupported
			}
		}
		return nil
	}
	if profile == 1 || profile == 3 {
		if r.bit() != 0 {
			return ErrUnsupported
		}
		return nil
	}
	return ErrUnsupported
}

// decodeOne decodes a frame, as decode_one and vp9_receive_compressed_data,
// and returns where its data ends.
func (d *Decoder) decodeOne(data []byte) (int, error) {
	if !d.started {
		if err := peek(data); err != nil {
			return 0, err
		}
		d.started = true
	}
	end, err := d.decodeFrame(data)
	if err != nil {
		d.needResync = true
		return 0, err
	}
	d.swapBuffers()
	if !d.h.showExisting {
		d.lastShow = d.h.show
		d.prev = d.cur
		if d.seg.enabled {
			d.segMaps[0], d.segMaps[1] = d.segMaps[1], d.segMaps[0]
		}
	}
	d.lastW, d.lastH = d.h.w, d.h.h
	return end, nil
}

// swapBuffers is swap_frame_buffers.
func (d *Decoder) swapBuffers() {
	for i := range d.refMap {
		if d.h.refresh&(1<<i) == 0 {
			continue
		}
		if old := d.refMap[i]; old >= 0 {
			d.bufs[old].refs--
		}
		d.refMap[i] = d.cur
		d.bufs[d.cur].refs++
	}
}

// decodeFrame is vp9_decode_frame.
func (d *Decoder) decodeFrame(data []byte) (int, error) {
	h := &d.h
	r := bitReader{buf: data}
	if err := d.readUncompressed(&r); err != nil {
		return 0, err
	}
	if r.err {
		return 0, ErrFormat
	}
	if h.showExisting {
		d.cur = d.refMap[h.existing]
		d.bufs[d.cur].tag = d.tag
		if d.Accel != nil && !d.hw.decoded[d.cur] {
			h.show = false
		}
		if h.profile <= 2 {
			return 1, nil
		}
		return 2, nil
	}
	if d.Accel != nil {
		return d.accelFrame(data, r.bytes())
	}
	data = data[r.bytes():]
	if h.firstSize > len(data) {
		return 0, ErrFormat
	}
	d.usePrevMVs = !h.errorRes && h.w == d.lastW && h.h == d.lastH && !d.lastIntraOnly && d.lastShow && d.lastFrameType != keyFrame && d.prev >= 0
	if !d.ctxReady[h.ctxIdx] {
		return 0, ErrFormat
	}
	d.fc = d.ctxs[h.ctxIdx]
	d.setupDequant()
	if err := d.readCompressed(data[:h.firstSize]); err != nil {
		return 0, err
	}
	if !h.intraOnlyFrame() {
		for i := range 3 {
			b := &d.bufs[d.refMap[h.refIdx[i]]]
			d.scale[i] = newScale(b.w, b.h, h.w, h.h)
		}
	}
	cur := &d.bufs[d.cur]
	cur.key = h.frameType == keyFrame
	cur.tag = d.tag
	d.counts = counts{}
	end, err := d.decodeTiles(data[h.firstSize:])
	if err != nil {
		return 0, err
	}
	if h.lfLevel != 0 {
		d.loopFilter()
	}
	if !h.errorRes && !h.parallel {
		d.adaptCoef()
		if !h.intraOnlyFrame() {
			d.adaptMode()
			d.adaptMV()
		}
	}
	if h.refreshCtx {
		d.ctxs[h.ctxIdx] = d.fc
	}
	return r.bytes() + h.firstSize + end, nil
}

// resize is resize_context_buffers.
func (d *Decoder) resize(w, h int) error {
	if w > maxDim || h > maxDim || w*h > d.maxPix() {
		return ErrTooLarge
	}
	if w == d.h.w && h == d.h.h && d.mis != nil {
		return nil
	}
	d.h.w, d.h.h = w, h
	d.miCols, d.miRows = (w+7)>>3, (h+7)>>3
	d.sbCols, d.sbRows = (d.miCols+7)>>3, (d.miRows+7)>>3
	if d.Accel != nil {
		return nil
	}
	if d.Memory != nil {
		if d.ctxA.Memory() == nil {
			d.ctxA.Init(d.Memory)
		}
		d.ctxA.Reset()
	}
	n := d.miCols * d.miRows
	for i := range d.aboveCtx {
		d.aboveCtx[i] = allocSlice[uint8](d, &d.ctxA, 16*d.sbCols)
	}
	d.aboveSeg = allocSlice[uint8](d, &d.ctxA, 8*d.sbCols)
	d.mis = allocSlice[modeInfo](d, &d.ctxA, n)
	d.grid = allocSlice[int32](d, &d.ctxA, n)
	d.segMaps[0] = allocSlice[uint8](d, &d.ctxA, n)
	d.segMaps[1] = allocSlice[uint8](d, &d.ctxA, n)
	return nil
}

func (d *Decoder) maxPix() int {
	if d.maxPixels > 0 {
		return d.maxPixels
	}
	return MaxPixels
}

func allocSlice[T any](d *Decoder, a *pagemem.Arena, n int) []T {
	if d.Memory == nil {
		return make([]T, n)
	}
	var z T
	size := uint64(n) * uint64(unsafe.Sizeof(z))
	if size >= 1<<31 {
		panic(pagemem.ErrOutOfMemory)
	}
	if a.Memory() == nil {
		a.Init(d.Memory)
	}
	ref := a.Alloc(uint32(max(size, 1)), uint32(max(unsafe.Alignof(z), 8)))
	return unsafe.Slice((*T)(d.Memory.Ptr(ref)), n)
}

// allocCur takes a free buffer for the frame being decoded and sizes it,
// as get_free_fb and vpx_realloc_frame_buffer.
func (d *Decoder) allocCur() error {
	h := &d.h
	if d.cur < 0 || d.bufs[d.cur].refs > 0 || d.cur == d.out {
		d.cur = -1
		for i := range d.bufs {
			if d.bufs[i].refs == 0 && i != d.out {
				d.cur = i
				break
			}
		}
		if d.cur < 0 {
			return ErrFormat
		}
	}
	b := &d.bufs[d.cur]
	if d.Accel != nil {
		b.w, b.h, b.renderW, b.renderH = h.w, h.h, h.renderW, h.renderH
		b.depth, b.ssx, b.ssy = h.depth, h.ssx, h.ssy
		b.cs, b.full = h.colorSpace, h.fullRange
		return nil
	}
	alW, alH := (h.w+7)&^7, (h.h+7)&^7
	sbW, sbH := d.sbCols*64, d.sbRows*64
	ps := 1
	if h.depth > 8 {
		ps = 2
	}
	cStride, cRows := sbW>>h.ssx, sbH>>h.ssy
	lum := sbW * sbH * ps
	chr := cStride * cRows * ps
	mvBytes := d.miCols * d.miRows * int(unsafe.Sizeof(mvRef{}))
	size := lum + 2*chr + mvBytes + 64
	if size > b.capSize {
		if d.Memory == nil {
			b.mem = make([]byte, size)
		} else {
			if b.arena.Memory() == nil {
				b.arena.Init(d.Memory)
			}
			b.arena.Reset()
			if size >= 1<<31 {
				panic(pagemem.ErrOutOfMemory)
			}
			ref := b.arena.AllocUninit(uint32(size), 64)
			b.mem = unsafe.Slice((*byte)(d.Memory.Ptr(ref)), size)
		}
		b.capSize = size
	}
	b.planes[0] = b.mem[:lum]
	b.planes[1] = b.mem[lum : lum+chr]
	b.planes[2] = b.mem[lum+chr : lum+2*chr]
	mvMem := b.mem[lum+2*chr:]
	off := (8 - int(uintptr(unsafe.Pointer(&mvMem[0])))&7) & 7
	b.mvs = unsafe.Slice((*mvRef)(unsafe.Pointer(&mvMem[off])), d.miCols*d.miRows)
	b.stride = [3]int{sbW, cStride, cStride}
	b.w, b.h = h.w, h.h
	b.cw, b.ch = (h.w+h.ssx)>>h.ssx, (h.h+h.ssy)>>h.ssy
	b.alW, b.alH = alW, alH
	b.depth, b.ssx, b.ssy = h.depth, h.ssx, h.ssy
	b.cs, b.full = h.colorSpace, h.fullRange
	return nil
}

// Frames is how many frames the last Decode showed, none or one.
func (d *Decoder) Frames() int {
	if d.out < 0 {
		return 0
	}
	return 1
}

// Frame is the frame the last Decode showed.
func (d *Decoder) Frame(int) Frame {
	b := &d.bufs[d.out]
	ps := 1
	if b.depth > 8 {
		ps = 2
	}
	return Frame{
		Y: b.planes[0], U: b.planes[1], V: b.planes[2],
		YStride: b.stride[0] * ps, CStride: b.stride[1] * ps,
		W: b.w, H: b.h, SubX: b.ssx, SubY: b.ssy, BitDepth: b.depth,
		ColorSpace: b.cs, FullRange: b.full, Tag: b.tag, Key: b.key,
		Slot: d.out, RenderW: b.renderW, RenderH: b.renderH,
	}
}

// Reset forgets the stream, as Chrome does on a seek by closing and
// reopening its libvpx context.
func (d *Decoder) Reset() {
	var s savedArenas
	d.saveArenas(&s)
	m, max, tiles, acc := d.Memory, d.maxPixels, d.tiles, d.Accel
	*d = Decoder{Memory: m, maxPixels: max, tiles: tiles, Accel: acc}
	d.restoreArenas(&s)
}

// Release frees the decoder's memory and forgets everything.
func (d *Decoder) Release() {
	for i := range d.bufs {
		if d.bufs[i].arena.Memory() != nil {
			d.bufs[i].arena.Reset()
		}
	}
	if d.ctxA.Memory() != nil {
		d.ctxA.Reset()
	}
	m, max := d.Memory, d.maxPixels
	*d = Decoder{Memory: m, maxPixels: max}
}

type savedArenas struct {
	bufs [numBufs]struct {
		a    pagemem.Arena
		mem  []byte
		size int
	}
	ctx pagemem.Arena
}

func (d *Decoder) saveArenas(s *savedArenas) {
	s.ctx = d.ctxA
	for i := range d.bufs {
		b := &d.bufs[i]
		s.bufs[i].a, s.bufs[i].mem, s.bufs[i].size = b.arena, b.mem, b.capSize
	}
}

func (d *Decoder) restoreArenas(s *savedArenas) {
	d.ctxA = s.ctx
	if d.ctxA.Memory() != nil {
		d.ctxA.Reset()
	}
	for i := range d.bufs {
		b := &d.bufs[i]
		b.arena, b.mem, b.capSize = s.bufs[i].a, s.bufs[i].mem, s.bufs[i].size
	}
}

func pix[T pixel](b []byte) []T {
	var z T
	n := len(b) / int(unsafe.Sizeof(z))
	if n == 0 {
		return nil
	}
	return unsafe.Slice((*T)(unsafe.Pointer(&b[0])), n)
}
