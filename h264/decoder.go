// Package h264 decodes H.264 (ITU-T H.264 | ISO/IEC 14496-10) video as
// FFmpeg's h264 decoder, which Chrome decodes it with, does: the same
// samples and the same pictures in the same order.
package h264

import (
	"bytes"
	"errors"
	"math/bits"
	"runtime"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

var (
	// ErrFormat is data that is not H.264 or that breaks its rules where
	// FFmpeg gives up on it.
	ErrFormat = errors.New("h264: invalid data")
	// ErrUnsupported is a stream FFmpeg's decoder does not decode.
	ErrUnsupported = errors.New("h264: unsupported stream")
	// ErrTooLarge is a picture larger than the decoder takes.
	ErrTooLarge = errors.New("h264: picture too large")
	// ErrFrameSize is a picture FFmpeg decodes that is larger than
	// Chrome's video frames are.
	ErrFrameSize = errors.New("h264: picture too large for a video frame")
	// ErrNoFrame is an access unit with no picture to decode, as FFmpeg's
	// "no frame!".
	ErrNoFrame = errors.New("h264: no frame")
	// ErrMarking is a picture whose reference marking failed, given by the
	// call after the one that decoded it, as Chrome's frame threads give
	// it with the next packet.
	ErrMarking = errors.New("h264: invalid reference marking")
)

// Colour is the colour description of a stream's VUI (E.2.1), with the
// values of an SPS without one: unspecified, studio range.
type Colour struct {
	Primaries, Transfer, Matrix int
	FullRange                   bool
}

// Frame is a decoded picture in output order. Samples are bytes where
// BitDepth is 8 and little-endian 16-bit words otherwise; Y is the luma
// plane, U and V the chroma ones at the resolution ChromaFormat gives (1
// 4:2:0, 2 4:2:2, 3 4:4:4; a monochrome stream gives 4:2:0 frames with
// grey chroma, as FFmpeg does). The planes start at the top-left sample of
// the cropped picture. A frame is valid until the next call to Decode or
// Flush.
type Frame struct {
	Y, U, V []byte
	// CodedY, CodedU and CodedV are the planes of the same size from the
	// coded picture's top-left sample, which Chrome shows: it wraps the
	// buffer it gave FFmpeg, without the offsets of the crop
	// (FFmpegVideoDecoder::OnNewFrame).
	CodedY, CodedU, CodedV []byte
	YStride, CStride       int // in bytes
	W, H                   int
	ChromaFormat           int
	BitDepth               int
	Colour                 Colour
	SarNum, SarDen         int
	// Tag is the tag of the Decode call the picture started in.
	Tag int64
	// Key is whether the picture is an IDR picture.
	Key bool
	// Slot is the picture's slot, which an Accelerator decoded it into.
	Slot int
	// OneField is a frame of which only one field was decoded: the
	// Decoder copied it into the other, unless an Accelerator decoded it.
	OneField bool
}

// maxPics is FFmpeg's H264_MAX_PICTURE_COUNT.
const maxPics = 36

// Decoder decodes an H.264 stream access unit by access unit. Its zero
// value takes Annex B byte streams; Configure sets it up for the
// length-prefixed samples of MP4.
type Decoder struct {
	// Memory, if set, is where the decoder keeps its pictures and tables,
	// which hold no Go pointers. A new picture format takes the other of
	// two arenas, so the pictures of the old one that the change outputs
	// stay whole while the new one fills.
	Memory *pagemem.Memory
	arenas [2]pagemem.Arena
	arena  int
	swaps  int // arena changes in this Decode

	// MaxBitDepth, if set, refuses pictures of deeper samples, as Chrome's
	// FFmpegVideoDecoder::GetVideoBuffer refuses FFmpeg's formats past
	// 12 bits.
	MaxBitDepth int

	// Accel, if set, decodes the pictures in place of the Decoder.
	Accel    Accelerator
	accelErr error
	accelOn  bool // a picture started on Accel and not ended
	nal      []byte
	pp       PictureParams
	sp       SliceParams

	maxPixels int // the most samples a picture has, any number if 0
	nalLen    int // the length prefix of NAL units in bytes, 0 for Annex B
	nalOdd    int // the parity of the address of the slice's NAL unit
	spss      [32]sps
	ppss      [256]pps
	rbsp      []byte    // copies of the access unit's NAL units, as FFmpeg's rbsp_buffer
	nals      []nalUnit // the access unit's NAL units
	psBuf     []byte    // the parameter sets of a configuration record
	// lenient decodes on past the errors that Chrome's AV_EF_EXPLODE
	// makes fatal, as FFmpeg's own default does.
	lenient bool
	pending error // a reference marking error, given with the next access unit

	sh  sliceHeader
	tag int64

	// The active parameter sets and the sizes they give.
	sps       sps
	pps       *pps
	hasSPS    bool
	mbW, mbH  int // in frame macroblocks
	chroma    int // ChromaArrayType
	bitDepth  int
	pixShift  int // 1 for 16-bit samples
	cw, ch    int // chroma macroblock size: 8×8, 8×16 or 16×16
	planeSize [3]int

	pics     [maxPics]picture
	cur      *picture
	shortRef [33]*picture
	nShort   int
	longRef  [32]*picture
	nLong    int
	delayed  [18]*picture
	out      [18]*picture // pictures to give in order
	nOut     int
	nextOut  *picture
	frameOut *picture

	firstField    bool
	missingFields int
	structure     int
	droppable     bool
	curSlice      int
	hasSlice      bool
	idrCleared    bool
	picIDR        bool
	nalType       int
	mmcoReset     bool
	mmco          [66]mmcoOp
	nMMCO         int
	explicitMk    bool
	poc           pocState
	hasBFrames    int
	lastPocs      [16]int
	nextOutPoc    int
	started       bool
	frameRecov    uint8 // FFmpeg's frame_recovered
	recoveryFrame int
	validRecovery bool
	hasRecovery   bool
	seiRecovery   int // recovery_frame_cnt of the access unit's recovery point SEI, or -1
	x264Build     int // the x264 build the stream says it comes from, or -1
	picType       int

	mbaffFrame bool
	defaultRef [2]ref
	nonGray    bool // an I slice has been decoded

	// Per macroblock of the current picture, as FFmpeg's slice_table,
	// qscale_table, cbp_table, non_zero_count, intra4x4_pred_mode,
	// chroma_pred_mode_table, mvd_table and direct_table.
	sliceTable []int32
	qpTab      []uint8
	cbpTab     []uint16
	nzTab      []uint8
	i4Tab      []int8
	chromaTab  []uint8
	mvdTab     [][2]uint8
	dirTab     []uint8
	ref2frm    [32][2][64]int32 // FFmpeg's ref2frm, for each slice number modulo 32

	s  slice // the slice being decoded
	dq *dequant
	mc mcTmp
	db dbCache
}

type pocState struct {
	frameNum, prevFrameNum             int
	frameNumOffset, prevFrameNumOffset int
	pocLsb, prevPocLsb                 int
	pocMsb, prevPocMsb                 int
	deltaPocBottom                     int32
	deltaPoc                           [2]int32
}

const intMin = -1 << 31

func (d *Decoder) init() {
	if !d.started {
		d.started = true
		d.x264Build = -1
		d.reset()
	}
}

// reset is FFmpeg's h264_init_context and ff_h264_flush_change for a new
// stream.
func (d *Decoder) reset() {
	d.poc = pocState{prevPocMsb: 1 << 16, prevPocLsb: -1, prevFrameNum: -1}
	d.nextOutPoc = intMin
	for i := range d.lastPocs {
		d.lastPocs[i] = intMin
	}
	d.mmcoReset = true
	d.recoveryFrame = -1
	d.frameRecov = 0
	d.seiRecovery = -1
}

// Configure takes an AVCDecoderConfigurationRecord (avcC): the length of
// the NAL unit prefixes of the samples to come and the parameter sets.
func (d *Decoder) Configure(avcC []byte) error {
	if len(avcC) < 7 || avcC[0] != 1 {
		return ErrFormat
	}
	d.init()
	n := int(avcC[4]&3) + 1
	if n == 3 {
		return ErrFormat
	}
	p := avcC[5:]
	for set := range 2 {
		if len(p) == 0 {
			break
		}
		count := int(p[0])
		if set == 0 {
			count &= 31
		}
		p = p[1:]
		for range count {
			if len(p) < 2 {
				return ErrFormat
			}
			l := int(p[0])<<8 | int(p[1])
			if l > len(p)-2 {
				return ErrFormat
			}
			if l > 0 {
				d.paramSet(p[2 : 2+l])
			}
			p = p[2+l:]
		}
	}
	d.nalLen = n
	return nil
}

// paramSet decodes an SPS or PPS NAL unit outside a sample.
func (d *Decoder) paramSet(nal []byte) {
	rbsp, n := unescape(&d.psBuf, nal[1:])
	var r bitReader
	r.init(rbsp)
	r.setEnd(max(n, 0))
	switch nal[0] & 31 {
	case 6:
		d.decodeSEI(rbsp[:max(n, 0)/8])
	case 7:
		d.decodeSPS(&r)
	case 8:
		d.decodePPS(&r)
	}
}

func (d *Decoder) decodeSPS(r *bitReader) {
	var s sps
	if !parseSPS(r, &s) {
		return
	}
	if d.spss[s.id] != s {
		for i := range d.ppss {
			if d.ppss[i].valid && d.ppss[i].spsID == s.id {
				d.ppss[i].valid = false
			}
		}
		d.spss[s.id] = s
	}
}

// decodePPS decodes a PPS, refusing one FFmpeg's
// ff_h264_decode_picture_parameter_set fails.
func (d *Decoder) decodePPS(r *bitReader) error {
	var p pps
	if !parsePPS(r, &p, &d.spss) {
		return ErrFormat
	}
	d.ppss[p.id] = p
	return nil
}

// Decode decodes an access unit: one sample of an MP4 track, length
// prefixed as Configure says, or Annex B data. The pictures it completes
// in output order are then given by Frame; tag is given with those that
// start in it.
func (d *Decoder) Decode(au []byte, tag int64) (err error) {
	d.init()
	d.nOut = 0
	d.swaps = 0
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(runtime.Error); !ok && r != pagemem.ErrOutOfMemory {
				panic(r)
			}
			if r == pagemem.ErrOutOfMemory {
				err = ErrTooLarge
			} else {
				err = ErrFormat
			}
			d.recoverState()
		}
	}()
	d.tag = tag
	d.accelErr = nil
	if err := d.decodeAU(au); err != nil {
		return err
	}
	return d.accelErr
}

// recoverState drops the picture being decoded after a failure inside it.
func (d *Decoder) recoverState() {
	if d.cur != nil {
		d.cur.reference &^= picFrame
		d.cur = nil
	}
	d.firstField = false
	d.curSlice = 0
}

func (d *Decoder) decodeAU(au []byte) error {
	d.hasSlice = false
	d.nalType = 0
	d.idrCleared = false
	d.curSlice = 0
	if !d.firstField {
		d.cur = nil
		d.seiRecovery = -1
	}
	if err := d.pending; err != nil {
		d.pending = nil
		return err
	}
	if err := d.split(au); err != nil {
		return err
	}
	needed := d.lastNeeded()
	late := false
	var err error
	for i := range d.nals {
		n := &d.nals[i]
		e := d.decodeNAL(n, late)
		// A frame thread's setup ends with the first slice of the picture
		// once the units it needs are in, and an SEI after that is late
		// (decode_nal_units).
		if t := n.data[0] & 31; (t == 1 || t == 5) && d.curSlice == 1 && i >= needed && d.cur != nil {
			late = true
		}
		if e == nil {
			continue
		}
		// Chrome sets AV_EF_EXPLODE (ApplyCodecContextSecuritySettings), so
		// decode_nal_units gives up on the access unit at its first error.
		if d.explode() {
			d.recoverState()
			return e
		}
		if err == nil {
			err = e
		}
	}
	if d.cur == nil || !d.hasSlice {
		if err != nil {
			return err
		}
		return ErrNoFrame
	}
	// With frame threads the marking of a picture happens as the next
	// packet is submitted (ff_h264_update_thread_context), whose
	// avcodec_send_packet then fails.
	if !d.fieldEnd() && d.explode() {
		d.pending = ErrMarking
	}
	if d.nextOut != nil {
		d.finalize(d.nextOut)
	}
	return nil
}

// explode is whether errors are fatal as Chrome's AV_EF_EXPLODE makes
// them: for the decoder's own decoding, not an Accelerator's.
func (d *Decoder) explode() bool { return !d.lenient && d.Accel == nil }

// nalUnit is a NAL unit as ff_h2645_packet_split leaves it.
type nalUnit struct {
	// data is the unit from its header byte on, its emulation prevention
	// bytes removed, followed by what follows it in FFmpeg's memory, which
	// a damaged slice reads on into: the rest of the packet for a unit
	// read in place, the copies of the packet's later units for a copy.
	data []byte
	raw  []byte // the unit as the packet has it
	bits int    // the bits before its stop bit (get_bit_length)
	odd  int    // the parity of data's address in FFmpeg's memory
}

var zeroZero = []byte{0, 0}

// split divides an access unit into NAL units as ff_h2645_packet_split
// does with the small padding of Chrome's checked bitstream reader
// (Chromium's h264dec.c leaves UNCHECKED_BITSTREAM_READER off): a unit
// without emulation prevention bytes is read in place, the others from
// copies one after another in d.rbsp, each followed by zeros the next copy
// overwrites. Past the packet are the zeros av_packet_ref pads Chrome's
// packets with, which the readers give past the end of their slices.
func (d *Decoder) split(au []byte) error {
	d.nals = d.nals[:0]
	if cap(d.rbsp) < len(au)+64 {
		d.rbsp = make([]byte, len(au)+len(au)/2+64)
	}
	rb := d.rbsp[:cap(d.rbsp)]
	off, pos, next := 0, 0, len(au)
	if d.nalLen > 0 {
		next = 0
	}
	for len(au)-pos >= 4 {
		var length int
		if pos == next {
			left := len(au) - pos
			if left <= d.nalLen {
				return ErrFormat
			}
			for i := range d.nalLen {
				length = length<<8 | int(au[pos+i])
			}
			if length <= 0 || length > left-d.nalLen {
				return ErrFormat
			}
			pos += d.nalLen
			next = pos + length
		} else {
			// find_next_start_code, then the skip to the unit.
			i := next - pos
			if pos+3 < next {
				i = 0
				for pos+i+3 < next && (au[pos+i] != 0 || au[pos+i+1] != 0 || au[pos+i+2] != 1) {
					i++
				}
				i += 3
			}
			if i < 0 {
				pos = len(au)
			} else {
				pos = min(pos+i, len(au))
			}
			if pos == len(au) {
				if len(d.nals) > 0 {
					return nil
				}
				return ErrFormat
			}
			if pos >= next {
				if pos > next {
					pos = len(au)
				}
				continue
			}
			length = min(len(au)-pos, next-pos)
		}
		start := pos
		src := au[pos : pos+length]
		data, size, used := au[start:], length, length
		i, c := firstStartOrEscape(src)
		if c == 1 {
			size, used = i, i
		} else if c == 3 {
			// ff_h2645_extract_rbsp's copy, which ends at a start code.
			dst := rb[off:]
			si, di := i, copy(dst, src[:i])
			for si+2 < length {
				j := bytes.Index(src[si:length], zeroZero)
				if j < 0 || si+j+2 >= length {
					break
				}
				k := si + j
				switch c := src[k+2]; {
				case c == 1 || c == 2:
					di += copy(dst[di:], src[si:k])
					si, length = k, k
				case c == 0:
					di += copy(dst[di:], src[si:k+1])
					si = k + 1
				default:
					di += copy(dst[di:], src[si:k+2])
					si = k + 2
					if c == 3 {
						si++
					}
				}
			}
			di += copy(dst[di:], src[si:length])
			si = max(si, length)
			clear(dst[di:min(di+64, len(dst))])
			data, size, used = dst, di, si
			off += si
		}
		pos = start + used
		skipZeros := !(len(au)-pos >= 4 && au[pos] == 0 && au[pos+1] == 0 && au[pos+2] == 1 && au[pos+3] == 0xe0)
		nb := bitLength(data[:size], skipZeros)
		if size <= 0 || nb <= 0 || data[0]&0x80 != 0 {
			continue
		}
		// Chrome's packets, and FFmpeg's copies, start at even addresses.
		odd := start & 1
		if &data[0] != &au[start] {
			odd = (off - used) & 1
		}
		d.nals = append(d.nals, nalUnit{data: data, raw: au[start:pos], bits: nb, odd: odd})
	}
	return nil
}

// firstStartOrEscape finds where ff_h2645_extract_rbsp's scan stops: the
// first 00 00 01 or 00 00 03 in b, giving its offset and last byte, or 0
// for none.
func firstStartOrEscape(b []byte) (int, byte) {
	for i := 0; ; i++ {
		j := bytes.Index(b[i:], zeroZero)
		if j < 0 || i+j+2 >= len(b) {
			return len(b), 0
		}
		i += j
		if c := b[i+2]; c == 1 || c == 3 {
			return i, c
		}
	}
}

// bitLength is get_bit_length: the bits of a NAL unit before its stop
// bit, its trailing zero bytes left out where skipZeros.
func bitLength(b []byte, skipZeros bool) int {
	n := len(b)
	for skipZeros && n > 0 && b[n-1] == 0 {
		n--
	}
	if n == 0 {
		return 0
	}
	if n == 1 {
		return 8
	}
	t := 0
	if v := b[n-1]; v != 0 {
		t = bits.TrailingZeros8(v) + 1
	}
	return n*8 - t
}

// lastNeeded is get_last_needed_nal: the last NAL unit a frame thread
// needs before the next may start.
func (d *Decoder) lastNeeded() int {
	needed, first := 0, 0
	for i := range d.nals {
		n := &d.nals[i]
		switch typ := int(n.data[0] & 31); typ {
		case 7, 8:
			needed = i
		case 1, 2, 5:
			var r bitReader
			r.init(n.data[1:])
			r.setEnd(n.bits - 8)
			if r.ue() == 0 || first == 0 || first != typ {
				needed = i
			}
			if first == 0 {
				first = typ
			}
		}
	}
	return needed
}

func (d *Decoder) decodeNAL(n *nalUnit, late bool) error {
	nal := n.data
	refIdc := int(nal[0] >> 5 & 3)
	typ := int(nal[0] & 31)
	var r bitReader
	r.init(nal[1:])
	r.setEnd(n.bits - 8)
	switch typ {
	case 5, 1:
		if typ == 5 {
			if n.bits > 8 && nal[1]&0xfc == 0x98 {
				// "Invalid inter IDR frame", fatal whatever the error
				// recognition.
				d.nextOutPoc = intMin
				return ErrFormat
			}
			if !d.idrCleared {
				d.idr()
			}
			d.idrCleared = true
			d.hasRecovery = true
		}
		d.hasSlice = true
		d.nalType = typ
		d.nal, d.nalOdd = n.raw, n.odd
		return d.slice(&r, typ, refIdc)
	case 6:
		if late {
			return nil
		}
		return d.decodeSEI(nal[1 : 1+(n.bits-8)/8])
	case 7:
		d.decodeSPS(&r)
	case 8:
		return d.decodePPS(&r)
	}
	return nil
}

// idr is FFmpeg's idr(): an IDR picture empties the references.
func (d *Decoder) idr() {
	d.removeAllRefs()
	d.poc.prevFrameNum, d.poc.prevFrameNumOffset = 0, 0
	d.poc.prevPocMsb, d.poc.prevPocLsb = 1<<16, -1
	for i := range d.lastPocs {
		d.lastPocs[i] = intMin
	}
}

// Flush gives, through Frame, the pictures still waiting to be output, at
// the end of a stream; the decoder then starts over with the next IDR
// picture. Its error is ErrMarking for a last picture whose reference
// marking failed, which Chrome's frame threads give as the end of the
// stream is sent.
func (d *Decoder) Flush() error {
	d.init()
	d.nOut = 0
	err := d.pending
	d.pending = nil
	if err == nil {
		d.drain()
	}
	d.removeAllRefs()
	d.reset()
	return err
}

// drain outputs the pictures waiting, as send_next_delayed_frame does.
func (d *Decoder) drain() {
	d.cur = nil
	d.firstField = false
	for d.delayed[0] != nil {
		out, idx := d.delayed[0], 0
		for i := 1; d.delayed[i] != nil && !d.delayed[i].key && !d.delayed[i].mmcoReset; i++ {
			if d.delayed[i].poc < out.poc {
				out, idx = d.delayed[i], i
			}
		}
		copy(d.delayed[idx:], d.delayed[idx+1:])
		d.delayed[len(d.delayed)-1] = nil
		out.reference &^= delayedRef
		d.frameRecov |= out.recovered
		out.recovered |= d.frameRecov & recoveredSEI
		if out.recovered != 0 || outputCorrupt {
			d.finalize(out)
		}
	}
}

// Frames is how many pictures the last Decode or Flush completed.
func (d *Decoder) Frames() int { return d.nOut }

// Frame gives the ith picture the last Decode or Flush completed.
func (d *Decoder) Frame(i int) Frame {
	f := d.out[i].frame()
	f.Slot = d.slot(d.out[i])
	return f
}

func (d *Decoder) finalize(p *picture) {
	p.oneField = p.fieldPoc[0] == intMax || p.fieldPoc[1] == intMax
	if p.oneField && p.buf != nil {
		p.duplicateField()
	}
	if d.nOut < len(d.out) {
		d.out[d.nOut] = p
		d.nOut++
	}
}

const intMax = 1<<31 - 1

func allocSlice[T any](d *Decoder, n int) []T {
	if d.Memory == nil {
		return make([]T, n)
	}
	var z T
	size := uint64(n) * uint64(unsafe.Sizeof(z))
	if size >= 1<<31 {
		panic(pagemem.ErrOutOfMemory)
	}
	a := &d.arenas[d.arena]
	if a.Memory() == nil {
		a.Init(d.Memory)
	}
	ref := a.Alloc(uint32(size), uint32(max(unsafe.Alignof(z), 1)))
	return unsafe.Slice((*T)(d.Memory.Ptr(ref)), n)
}

// newArena moves the decoder's pictures and tables to its other arena,
// emptied, after a change of picture format. A second change in one Decode
// takes back the arena of the pictures the first output, so they go.
func (d *Decoder) newArena() {
	if d.Memory == nil {
		return
	}
	if d.swaps++; d.swaps > 1 {
		d.nOut = 0
	}
	d.arena ^= 1
	d.arenas[d.arena].Reset()
	for i := range d.pics {
		d.pics[i].present = false
	}
	d.sliceTable = nil
	d.dq = nil
}

// Reset drops the pictures and all the decoder knows of the stream but its
// parameter sets, as FFmpeg's h264_decode_flush does when Chrome seeks.
func (d *Decoder) Reset() {
	d.init()
	d.nOut = 0
	d.delayed = [len(d.delayed)]*picture{}
	for i := range d.pics {
		d.pics[i].reference = 0
	}
	d.removeAllRefs()
	d.reset()
	d.cur, d.nextOut = nil, nil
	d.firstField = false
	d.curSlice = 0
	d.pending = nil
	d.nonGray = false
}

// Release frees the decoder's memory and forgets everything.
func (d *Decoder) Release() {
	m, depth, max, accel := d.Memory, d.MaxBitDepth, d.maxPixels, d.Accel
	for i := range d.arenas {
		if d.arenas[i].Memory() != nil {
			d.arenas[i].Reset()
		}
	}
	*d = Decoder{Memory: m, MaxBitDepth: depth, maxPixels: max, Accel: accel, lenient: d.lenient}
}
