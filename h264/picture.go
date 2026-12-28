package h264

import (
	"math/bits"
	"unsafe"
)

// delayedRef marks a picture kept only to be output, FFmpeg's
// DELAYED_PIC_REF.
const delayedRef = 4

type mvec [2]int16

// format is what a picture's SPS says of its samples.
type format struct {
	mbW, mbH       int
	chroma         int // chroma_format_idc
	bitDepth       int
	cropL, cropR   int
	cropT, cropB   int
	colour         Colour
	sarNum, sarDen int
}

// picture is a decoded frame or field pair, with what decoding later
// pictures needs of it.
type picture struct {
	f       format
	buf     []byte
	off     [3]int // where each plane starts in buf
	stride  [3]int // in bytes
	planeH  [3]int
	mv      [2][]mvec // 16 a macroblock, in raster order
	ref     [2][]int8 // 4 a macroblock
	mbType  []uint32
	present bool // buffers allocated for f

	reference  int  // picTop, picBottom and delayedRef bits
	gray       bool // a grey gap frame, or predicted from one
	long       bool
	frameNum   int
	picID      int
	poc        int
	fieldPoc   [2]int
	key        bool
	mmcoReset  bool
	refCount   [2][2]int     // [field][list]
	refPoc     [2][2][32]int // FFmpeg's ref_poc: 4*frame_num + parity bits
	mbaff      bool
	fieldPic   bool
	invalidGap bool
	tag        int64
	bType      bool // FFmpeg's pict_type == B
	iType      bool // and == I
	recovered  uint8
	oneField   bool
}

// How a picture comes to be recovered: decoded after an IDR picture, at
// or after a recovery point SEI, or by FFmpeg's guess that an I picture
// is a random access point.
const (
	recoveredIDR = 1 << iota
	recoveredSEI
	recoveredHeuristic
)

func (f *format) same(g *format) bool {
	return f.mbW == g.mbW && f.mbH == g.mbH && f.chroma == g.chroma && f.bitDepth == g.bitDepth
}

func (d *Decoder) allocPicture(p *picture, f format) {
	if d.Accel != nil {
		p.f, p.present = f, true
		return
	}
	if p.present && p.f.same(&f) {
		p.f = f
		return
	}
	ps := 1
	if f.bitDepth > 8 {
		ps = 2
	}
	w, h := f.mbW*16, f.mbH*16
	cw, ch := w/2, h/2
	switch f.chroma {
	case 2:
		ch = h
	case 3:
		cw, ch = w, h
	}
	// Each plane gets a spare row so 16-byte reads at its end stay in buf.
	ys, cs := w*ps, cw*ps
	p.off = [3]int{0, ys * (h + 1), ys*(h+1) + cs*(ch+1)}
	p.stride = [3]int{ys, cs, cs}
	p.planeH = [3]int{h, ch, ch}
	p.buf = allocSlice[byte](d, p.off[2]+cs*(ch+1))
	mbs := f.mbW * f.mbH
	for l := range 2 {
		p.mv[l] = allocSlice[mvec](d, mbs*16)
		p.ref[l] = allocSlice[int8](d, mbs*4)
	}
	p.mbType = allocSlice[uint32](d, mbs)
	p.f = f
	p.present = true
}

// planeAs gives plane c of p as samples of type T.
func planeAs[T pixel](p *picture, c int) []T {
	var z T
	b := p.buf[p.off[c] : p.off[c]+p.stride[c]*(p.planeH[c]+1)]
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(b))), len(b)/int(unsafe.Sizeof(z)))
}

func (p *picture) frame() Frame {
	f := &p.f
	ps := 1
	if f.bitDepth > 8 {
		ps = 2
	}
	cf := f.chroma
	sx, sy := 1, 1
	switch cf {
	case 0, 1:
		cf, sx, sy = 1, 2, 2
	case 2:
		sx = 2
	}
	cl := alignedCropLeft(f.cropL, sx, ps)
	w := f.mbW*16 - cl - f.cropR
	h := f.mbH*16 - f.cropT - f.cropB
	plane := func(c, x, y, w, h int) []byte {
		if p.buf == nil {
			return nil
		}
		o := p.off[c] + y*p.stride[c] + x*ps
		return p.buf[o : o+(h-1)*p.stride[c]+w*ps]
	}
	cw, ch := (w+sx-1)/sx, (h+sy-1)/sy
	return Frame{
		Y:            plane(0, cl, f.cropT, w, h),
		U:            plane(1, cl/sx, f.cropT/sy, cw, ch),
		V:            plane(2, cl/sx, f.cropT/sy, cw, ch),
		CodedY:       plane(0, 0, 0, w, h),
		CodedU:       plane(1, 0, 0, cw, ch),
		CodedV:       plane(2, 0, 0, cw, ch),
		YStride:      p.stride[0],
		CStride:      p.stride[1],
		W:            w,
		H:            h,
		ChromaFormat: cf,
		BitDepth:     f.bitDepth,
		Colour:       f.colour,
		SarNum:       f.sarNum,
		SarDen:       f.sarDen,
		Tag:          p.tag,
		Key:          p.key,
		OneField:     p.oneField,
	}
}

// duplicateField fills the field of a frame that was never decoded with
// the other, as FFmpeg's finalize_frame does.
func (p *picture) duplicateField() {
	field := 0
	if p.fieldPoc[0] == intMax {
		field = 1
	}
	for c := range 3 {
		s := p.stride[c]
		for y := 0; y+1 < p.planeH[c]; y += 2 {
			src := p.off[c] + (y+field)*s
			dst := p.off[c] + (y+field^1)*s
			copy(p.buf[dst:dst+s], p.buf[src:src+s])
		}
	}
}

// alignedCropLeft is the left crop FFmpeg's av_frame_apply_cropping keeps
// when its caller does not allow unaligned planes, as neither Chrome nor
// the ffmpeg tool does: a crop that would leave a plane less than 32-byte
// aligned is rounded down, so the leftmost columns stay visible. Chrome's
// frame buffers and strides are 32-byte aligned, so only the left crop
// decides the alignment.
func alignedCropLeft(cl, sx, ps int) int {
	if cl == 0 {
		return 0
	}
	minLog2 := 5
	for _, off := range [2]int{cl * ps, cl / sx * ps} {
		if off != 0 {
			minLog2 = min(minLog2, bits.TrailingZeros(uint(off)))
		}
	}
	if minLog2 < 5 {
		cl &^= 1<<(5+bits.TrailingZeros(uint(cl))-minLog2) - 1
	}
	return cl
}
