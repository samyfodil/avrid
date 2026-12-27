package av1

import (
	"errors"
	"unsafe"
)

// ErrNoFrame is the error of Frame past Frames.
var ErrNoFrame = errors.New("av1: no frame")

// Colour is the colour description of a sequence header (6.4.2).
type Colour struct {
	Primaries, Transfer, Matrix int
	FullRange                   bool
}

// Image is a decoded frame in output order, as dav1d outputs it. Samples
// are bytes where BitDepth is 8 and little-endian 16-bit words otherwise;
// U and V are nil for a monochrome stream. ChromaFormat is 0 for
// monochrome, 1 4:2:0, 2 4:2:2 and 3 4:4:4. An Image is valid until the
// next call to Decode, Flush or Reset.
type Image struct {
	Y, U, V          []byte
	YStride, CStride int // in bytes
	W, H             int // UpscaledWidth and FrameHeight
	RenderW, RenderH int
	ChromaFormat     int
	BitDepth         int
	Colour           Colour
	Tag              int64
	Key              bool
}

// Decoder decodes an AV1 stream temporal unit by temporal unit in
// software, giving the frames dav1d gives.
type Decoder struct {
	// MaxPixels, if set, refuses larger frames.
	MaxPixels int

	// noGrain outputs frames without film grain, as dav1d's md5 muxer
	// does.
	noGrain bool

	p    Parser
	d8   *dec[uint8]
	d16  *dec[uint16]
	tag  int64
	out  []Image
	held int
}

type dec[T pixel] struct {
	f     frameDec[T]
	t     tileDec[T]
	slots [numRefFrames]*picture[T]
	pool  []*picture[T]
	out   []*picture[T]
	grain grainScratch

	held   *picture[T]
	heldTU int
}

// Decode decodes a temporal unit, tagging the frames it outputs with tag.
func (d *Decoder) Decode(data []byte, tag int64) error {
	d.release()
	d.tag = tag
	d.p.MaxPixels = d.MaxPixels
	err := d.p.Parse(data, d.frame)
	if d.d8 != nil {
		d.d8.flushHeld(d)
	}
	if d.d16 != nil {
		d.d16.flushHeld(d)
	}
	return err
}

// Frames is how many frames the last Decode output.
func (d *Decoder) Frames() int { return len(d.out) }

// Frame is the ith frame the last Decode output.
func (d *Decoder) Frame(i int) Image { return d.out[i] }

// Flush ends the stream; the frames are all output as they decode.
func (d *Decoder) Flush() { d.release() }

// Reset drops the references and the stream state, keeping memory.
func (d *Decoder) Reset() {
	d.release()
	d.p.Reset()
	if d.d8 != nil {
		d.d8.dropSlots()
	}
	if d.d16 != nil {
		d.d16.dropSlots()
	}
}

func (d *Decoder) release() {
	d.out = d.out[:0]
	if d.d8 != nil {
		d.d8.releaseOut()
	}
	if d.d16 != nil {
		d.d16.releaseOut()
	}
}

func (d *Decoder) frame(fr *Frame) error {
	if d.p.Seq.Color.BitDepth > 8 {
		if d.d16 == nil {
			d.d16 = new(dec[uint16])
		}
		if fr.NewSequence && d.d8 != nil {
			d.d8.dropSlots()
		}
		return decodeFrame(d, d.d16, fr)
	}
	if d.d8 == nil {
		d.d8 = new(dec[uint8])
	}
	if fr.NewSequence && d.d16 != nil {
		d.d16.dropSlots()
	}
	return decodeFrame(d, d.d8, fr)
}

func (dc *dec[T]) dropSlots() {
	dc.drop()
	for i, p := range dc.slots {
		if p != nil {
			p.refs--
			dc.slots[i] = nil
		}
	}
}

func (dc *dec[T]) releaseOut() {
	for _, p := range dc.out {
		p.refs--
	}
	dc.out = dc.out[:0]
}

func (dc *dec[T]) setSlot(i int, p *picture[T]) {
	p.refs++
	if o := dc.slots[i]; o != nil {
		o.refs--
	}
	dc.slots[i] = p
}

func (dc *dec[T]) newPic() *picture[T] {
	for _, p := range dc.pool {
		if p.refs == 0 {
			return p
		}
	}
	p := new(picture[T])
	dc.pool = append(dc.pool, p)
	return p
}

func decodeFrame[T pixel](d *Decoder, dc *dec[T], fr *Frame) error {
	h := fr.Header
	if fr.NewSequence {
		dc.dropSlots()
	}
	if fr.ShowExisting {
		p := dc.slots[fr.Slot]
		if p == nil {
			return ErrFormat
		}
		dc.show(d, p, fr)
		if p.hdr.FrameType == KeyFrame {
			for i := range dc.slots {
				dc.setSlot(i, p)
			}
		}
		return nil
	}
	f := &dc.f
	if !h.FrameIsIntra() {
		for i := range refsPerFrame {
			r := dc.slots[h.RefFrameIdx[i]]
			if r == nil || r.bitDepth != d.p.Seq.Color.BitDepth || r.subX != d.p.Seq.Color.SubX || r.subY != d.p.Seq.Color.SubY {
				return ErrFormat
			}
			if 2*h.FrameWidth < r.w || 2*h.FrameHeight < r.h || h.FrameWidth > 16*r.w || h.FrameHeight > 16*r.h {
				return ErrFormat
			}
			f.refs[i] = r
			f.scale[i] = newMvScale(r.w, r.h, h.FrameWidth, h.FrameHeight)
		}
	}
	f.setup(&d.p.Seq, h)
	if h.PrimaryRefFrame == primaryRefNone {
		f.cdf = defaultCdfs
		f.cdf.initCoef(h.Quant.BaseQIdx)
		f.prevSegIDs = nil
	} else {
		prev := dc.slots[h.RefFrameIdx[h.PrimaryRefFrame]]
		if prev == nil {
			return ErrFormat
		}
		f.cdf = prev.cdf
		f.cdf.clearCounts()
		f.prevSegIDs = nil
		if h.Seg.Enabled && prev.miRows == f.miRows && prev.miCols == f.miCols {
			f.prevSegIDs = prev.segIDs
		}
	}
	if h.UseRefFrameMvs {
		f.motionFieldEstimation()
	}
	f.savedCdf = f.cdf
	t := &dc.t
	t.f = f
	ti := &h.Tile
	for _, tile := range fr.Tiles {
		t.cdf = f.cdf
		t.cdf.intraFrameYMode = defaultCdfs.intraFrameYMode
		sbShift := 4
		if d.p.Seq.Use128 {
			sbShift = 5
		}
		t.miRowStart = ti.RowStartSb[tile.Row] << sbShift
		t.miRowEnd = min(ti.RowStartSb[tile.Row+1]<<sbShift, f.miRows)
		t.miColStart = ti.ColStartSb[tile.Col] << sbShift
		t.miColEnd = min(ti.ColStartSb[tile.Col+1]<<sbShift, f.miCols)
		t.currentQIndex = h.Quant.BaseQIdx
		t.s.init(tile.Data, h.DisableCdfUpdate)
		if err := t.decodeTile(); err != nil {
			return err
		}
		if tile.Row*ti.Cols+tile.Col == ti.ContextUpdateTileID {
			f.savedCdf = t.cdf
		}
	}
	p := dc.newPic()
	if !h.DisableFrameEndUpdateCdf {
		f.cdf = f.savedCdf
	}
	p.cdf = f.cdf
	f.postFilter(p)
	p.hdr = *h
	p.miRows, p.miCols = f.miRows, f.miCols
	p.subX, p.subY = f.subX, f.subY
	p.bitDepth = f.bitDepth
	p.numPlanes = f.numPlanes
	p.w, p.h = h.UpscaledWidth, h.FrameHeight
	f.storeMotionField(p)
	f.storeSegIDs(p)
	for i := range dc.slots {
		if h.RefreshFrameFlags>>i&1 != 0 {
			dc.setSlot(i, p)
		}
	}
	if h.ShowFrame {
		dc.show(d, p, fr)
	}
	return nil
}

// show outputs a frame shown, as dav1d outputs the highest spatial layer
// of each temporal unit (output_picture_ready, all_layers 0): a frame of
// a lower layer waits for one of a higher layer of its temporal unit, and
// goes out if none comes before the next temporal unit or the end of the
// data.
func (dc *dec[T]) show(d *Decoder, p *picture[T], fr *Frame) {
	if dc.held != nil && dc.heldTU != fr.TemporalUnit {
		dc.output(d, dc.held)
	}
	dc.drop()
	if fr.Highest {
		dc.output(d, p)
		return
	}
	p.refs++
	dc.held, dc.heldTU = p, fr.TemporalUnit
}

func (dc *dec[T]) drop() {
	if dc.held != nil {
		dc.held.refs--
		dc.held = nil
	}
}

func (dc *dec[T]) flushHeld(d *Decoder) {
	if dc.held != nil {
		dc.output(d, dc.held)
		dc.drop()
	}
}

// storeSegIDs saves SegmentIds (7.20), which are PrevSegmentIds where
// the frame does not update the map (7.4).
func (f *frameDec[T]) storeSegIDs(p *picture[T]) {
	n := f.miRows * f.miCols
	p.segIDs = resize(p.segIDs, n)
	h := f.h
	if h.Seg.Enabled && !h.Seg.UpdateMap {
		if f.prevSegIDs != nil {
			copy(p.segIDs, f.prevSegIDs)
		} else {
			clear(p.segIDs)
		}
		return
	}
	for i, idx := range f.grid {
		p.segIDs[i] = f.blocks[idx].segID
	}
}

func (dc *dec[T]) output(d *Decoder, p *picture[T]) {
	h := &p.hdr
	c := &d.p.Seq.Color
	if !d.noGrain && grainActive(&h.FilmGrain) {
		p.refs++
		g := dc.newPic()
		p.refs--
		g.alloc(p.w, p.h, p.subX, p.subY, p.numPlanes)
		applyGrain(&dc.grain, &h.FilmGrain, g.planes(), g.stride, p.planes(), p.stride,
			p.w, p.h, p.subX, p.subY, p.numPlanes == 1, p.bitDepth, c.Matrix)
		g.w, g.h, g.subX, g.subY, g.numPlanes, g.bitDepth = p.w, p.h, p.subX, p.subY, p.numPlanes, p.bitDepth
		p = g
	}
	p.refs++
	dc.out = append(dc.out, p)
	img := Image{
		W: p.w, H: p.h, RenderW: h.RenderWidth, RenderH: h.RenderHeight,
		BitDepth: p.bitDepth, Tag: d.tag, Key: h.FrameType == KeyFrame,
		Colour: Colour{Primaries: c.Primaries, Transfer: c.Transfer, Matrix: c.Matrix, FullRange: c.FullRange},
	}
	switch {
	case p.numPlanes == 1:
		img.ChromaFormat = 0
	case p.subX == 1 && p.subY == 1:
		img.ChromaFormat = 1
	case p.subX == 1:
		img.ChromaFormat = 2
	default:
		img.ChromaFormat = 3
	}
	var z T
	sz := int(unsafe.Sizeof(z))
	bytes := func(i int) []byte {
		s := p.buf[p.off[i] : p.off[i]+p.size[i]]
		return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*sz)
	}
	img.Y, img.YStride = bytes(0), p.stride[0]*sz
	if p.numPlanes > 1 {
		img.U, img.V, img.CStride = bytes(1), bytes(2), p.stride[1]*sz
	}
	d.out = append(d.out, img)
}
