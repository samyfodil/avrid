// Package h264 decodes H.264 (ITU-T H.264 | ISO/IEC 14496-10) video as
// FFmpeg's h264 decoder, which Chrome decodes it with, does: the same
// samples and the same pictures in the same order.
package h264

import (
	"errors"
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
	// ErrNoFrame is an access unit with no picture to decode, as FFmpeg's
	// "no frame!".
	ErrNoFrame = errors.New("h264: no frame")
)

// MaxPixels bounds the pictures the decoder takes: Chrome's software
// decoders take none larger than 8192×4352 (kDefaultSwDecodeSizeMax).
const MaxPixels = 8192 * 4352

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

	maxPixels int
	nalLen    int // the length prefix of NAL units in bytes, 0 for Annex B
	spss      [32]sps
	ppss      [256]pps
	rbsp      []byte
	sh        sliceHeader
	tag       int64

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

	err error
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
	switch nal[0] & 31 {
	case 6:
		d.decodeSEI(nal[1:])
	case 7:
		d.decodeSPS(nal[1:])
	case 8:
		d.decodePPS(nal[1:])
	}
}

func (d *Decoder) decodeSPS(b []byte) {
	var r bitReader
	rbsp, n := unescape(&d.rbsp, b)
	r.init(rbsp)
	r.end = max(n, 0)
	var s sps
	if !parseSPS(&r, &s) {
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

func (d *Decoder) decodePPS(b []byte) {
	var r bitReader
	rbsp, n := unescape(&d.rbsp, b)
	r.init(rbsp)
	r.end = n
	var p pps
	if parsePPS(&r, &p, &d.spss) {
		d.ppss[p.id] = p
	}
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
	var err error
	for p := au; len(p) > 0; {
		var nal []byte
		if d.nalLen > 0 {
			if len(p) < d.nalLen {
				break
			}
			n := 0
			for i := range d.nalLen {
				n = n<<8 | int(p[i])
			}
			p = p[d.nalLen:]
			if n > len(p) {
				// ff_h2645_packet_split: a NAL unit longer than the
				// packet ends the split.
				if d.curSlice == 0 && !d.hasSlice {
					return ErrFormat
				}
				break
			}
			nal, p = p[:n], p[n:]
		} else {
			nal, p = nextAnnexB(p)
		}
		if len(nal) == 0 {
			continue
		}
		if e := d.decodeNAL(nal); e != nil && err == nil {
			err = e
		}
	}
	if d.cur == nil || !d.hasSlice {
		if err != nil {
			return err
		}
		return ErrNoFrame
	}
	d.fieldEnd()
	if d.nextOut != nil {
		d.finalize(d.nextOut)
	}
	return nil
}

// nextAnnexB splits the first NAL unit off an Annex B byte stream.
func nextAnnexB(p []byte) (nal, rest []byte) {
	i := 0
	for i+2 < len(p) && !(p[i] == 0 && p[i+1] == 0 && p[i+2] == 1) {
		i++
	}
	if i+2 >= len(p) {
		return nil, nil
	}
	p = p[i+3:]
	j := 0
	for j+2 < len(p) && !(p[j] == 0 && p[j+1] == 0 && (p[j+2] == 1 || p[j+2] == 0)) {
		j++
	}
	if j+2 >= len(p) {
		j = len(p)
	}
	return p[:j], p[j:]
}

func (d *Decoder) decodeNAL(nal []byte) error {
	if nal[0]&0x80 != 0 {
		return nil
	}
	refIdc := int(nal[0] >> 5 & 3)
	typ := int(nal[0] & 31)
	switch typ {
	case 5, 1:
		if typ == 5 {
			if !d.idrCleared {
				d.idr()
			}
			d.idrCleared = true
			d.hasRecovery = true
		}
		d.hasSlice = true
		d.nalType = typ
		rbsp, n := unescape(&d.rbsp, nal[1:])
		var r bitReader
		r.init(rbsp)
		r.end = n
		d.nal = nal
		return d.slice(&r, typ, refIdc)
	case 7:
		d.decodeSPS(nal[1:])
	case 8:
		d.decodePPS(nal[1:])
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
// picture.
func (d *Decoder) Flush() {
	d.init()
	d.nOut = 0
	d.drain()
	d.removeAllRefs()
	d.reset()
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
}

// Release frees the decoder's memory and forgets everything.
func (d *Decoder) Release() {
	m, depth, max, accel := d.Memory, d.MaxBitDepth, d.maxPixels, d.Accel
	for i := range d.arenas {
		if d.arenas[i].Memory() != nil {
			d.arenas[i].Reset()
		}
	}
	*d = Decoder{Memory: m, MaxBitDepth: depth, maxPixels: max, Accel: accel}
}
