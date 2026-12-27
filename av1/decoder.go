package av1

import (
	"errors"
	"runtime"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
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
	// Submitted counts the frames decoded or shown again since the
	// decoder was made or reset, as dav1d submits them to its frame
	// threads.
	Submitted int
	// FrameThreads is how many frames dav1d decodes at once (its n_fc).
	// It outputs a frame as the one FrameThreads later is submitted, or
	// as it drains, which for a stream with spatial layers changes the
	// frames it outputs (output_picture_ready). Up to 1, it outputs
	// frames as they decode.
	FrameThreads int

	// Memory, if set, is where the decoder keeps its frames and tables.
	Memory *pagemem.Memory

	// noGrain outputs frames without film grain, as dav1d's md5 muxer
	// does.
	noGrain bool

	p   Parser
	d8  *dec[uint8]
	d16 *dec[uint16]
	tag int64
	out []Image
}

type dec[T pixel] struct {
	f     frameDec[T]
	t     tileDec[T]
	slots [numRefFrames]*picture[T]
	pool  []*picture[T]
	out   []*picture[T]
	grain grainScratch

	// pipe is the frames submitted to dav1d's frame threads that it has
	// not output yet, oldest first, and cache the frame of a stream
	// with spatial layers that waits for the next (c->cache).
	pipe  []piped[T]
	cache piped[T]
}

// piped is a frame on its way out, with the tag of the temporal unit that
// decoded or showed it again (dav1d's picture props).
type piped[T pixel] struct {
	p       *picture[T]
	tag     int64
	visible bool
}

// Decode decodes a temporal unit, tagging the frames it outputs with tag.
func (d *Decoder) Decode(data []byte, tag int64) (err error) {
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
	return d.decode(data, tag)
}

func (d *Decoder) decode(data []byte, tag int64) error {
	d.release()
	d.tag = tag
	d.p.MaxPixels = d.MaxPixels
	err := d.p.Parse(data, d.frame)
	if d.FrameThreads <= 1 {
		// dav1d_get_picture drains the cache with one frame thread.
		d.drainCache()
	}
	return err
}

func (d *Decoder) drainCache() {
	if d.d8 != nil {
		d.d8.drainCache(d)
	}
	if d.d16 != nil {
		d.d16.drainCache(d)
	}
}

// Frames is how many frames the last Decode output.
func (d *Decoder) Frames() int { return len(d.out) }

// Frame is the ith frame the last Decode output.
func (d *Decoder) Frame(i int) Image { return d.out[i] }

// Flush ends the stream, outputting the frames held back, as dav1d
// drains (drain_picture).
func (d *Decoder) Flush() {
	d.release()
	if d.d8 != nil {
		d.d8.drain(d)
	}
	if d.d16 != nil {
		d.d16.drain(d)
	}
}

// Reset drops the references and the stream state, keeping memory.
func (d *Decoder) Reset() {
	d.release()
	d.p.Reset()
	d.Submitted = 0
	if d.d8 != nil {
		d.d8.dropSlots()
		d.d8.dropPipe()
	}
	if d.d16 != nil {
		d.d16.dropSlots()
		d.d16.dropPipe()
	}
}

// Release frees the decoder's memory and forgets the stream.
func (d *Decoder) Release() {
	if d.d8 != nil {
		d.d8.free()
	}
	if d.d16 != nil {
		d.d16.free()
	}
	*d = Decoder{MaxPixels: d.MaxPixels, FrameThreads: d.FrameThreads, Memory: d.Memory, noGrain: d.noGrain}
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
	err := d.decodeFrame(fr)
	if err == nil {
		d.Submitted++
	}
	return err
}

func (d *Decoder) decodeFrame(fr *Frame) error {
	if d.p.Seq.Color.BitDepth > 8 {
		if d.d16 == nil {
			d.d16 = new(dec[uint16])
			d.d16.f.mem = d.Memory
		}
		if fr.NewSequence && d.d8 != nil {
			d.d8.dropSlots()
		}
		return decodeFrame(d, d.d16, fr)
	}
	if d.d8 == nil {
		d.d8 = new(dec[uint8])
		d.d8.f.mem = d.Memory
	}
	if fr.NewSequence && d.d16 != nil {
		d.d16.dropSlots()
	}
	return decodeFrame(d, d.d8, fr)
}

// free gives the memory of every picture and table back.
func (dc *dec[T]) free() {
	for _, p := range dc.pool {
		p.free()
	}
	dc.f.free()
}

func (dc *dec[T]) dropSlots() {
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
		dc.submit(d, p, true)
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
	p.allocInfo(d.Memory, f.miRows, f.miCols)
	f.storeMotionField(p)
	f.storeSegIDs(p)
	for i := range dc.slots {
		if h.RefreshFrameFlags>>i&1 != 0 {
			dc.setSlot(i, p)
		}
	}
	p.newTU = fr.NewTU
	p.color = d.p.Seq.Color
	dc.submit(d, p, h.ShowFrame)
	return nil
}

// submit hands frame p, decoded or shown again, to dav1d's frame
// threads: with FrameThreads of them, it comes out as the one
// FrameThreads later is submitted. A stream without spatial layers
// skips the wait, which changes no output unless the stream gains
// layers within FrameThreads frames.
func (dc *dec[T]) submit(d *Decoder, p *picture[T], visible bool) {
	q := piped[T]{p, d.tag, visible}
	if d.FrameThreads <= 1 || len(dc.pipe) == 0 && dc.cache.p == nil && d.p.MaxSpatialID == 0 {
		if visible {
			dc.arrive(d, q)
		}
		return
	}
	if len(dc.pipe) >= d.FrameThreads {
		o := dc.pipe[0]
		copy(dc.pipe, dc.pipe[1:])
		dc.pipe = dc.pipe[:len(dc.pipe)-1]
		if o.visible {
			dc.arrive(d, o)
		}
		o.p.refs--
	}
	p.refs++
	dc.pipe = append(dc.pipe, q)
}

// arrive outputs frame q as it leaves dav1d's frame threads, as
// output_picture_ready and output_image do with all_layers 0 in the dav1d
// Chrome 143 bundles: with spatial layers, the frame waits for the next,
// and goes out then if it is of the highest layer or the next starts a
// temporal unit, else is dropped.
func (dc *dec[T]) arrive(d *Decoder, q piped[T]) {
	max := d.p.MaxSpatialID
	if max == 0 {
		dc.output(d, q.p, q.tag)
		return
	}
	if c := dc.cache.p; c != nil {
		if c.hdr.SpatialID == max || q.p.newTU {
			dc.output(d, c, dc.cache.tag)
		}
		c.refs--
	}
	q.p.refs++
	dc.cache = q
}

// drainCache outputs the frame waiting for the next, as dav1d does as it
// drains, if the stream still has spatial layers.
func (dc *dec[T]) drainCache(d *Decoder) {
	if c := dc.cache.p; c != nil && d.p.MaxSpatialID > 0 {
		dc.output(d, c, dc.cache.tag)
		c.refs--
		dc.cache = piped[T]{}
	}
}

func (dc *dec[T]) drain(d *Decoder) {
	for _, q := range dc.pipe {
		if q.visible {
			dc.arrive(d, q)
		}
		q.p.refs--
	}
	dc.pipe = dc.pipe[:0]
	dc.drainCache(d)
}

func (dc *dec[T]) dropPipe() {
	for _, q := range dc.pipe {
		q.p.refs--
	}
	dc.pipe = dc.pipe[:0]
	if dc.cache.p != nil {
		dc.cache.p.refs--
		dc.cache = piped[T]{}
	}
}

// storeSegIDs saves SegmentIds (7.20), which are PrevSegmentIds where
// the frame does not update the map (7.4).
func (f *frameDec[T]) storeSegIDs(p *picture[T]) {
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

func (dc *dec[T]) output(d *Decoder, p *picture[T], tag int64) {
	h := &p.hdr
	c := &p.color
	if !d.noGrain && grainActive(&h.FilmGrain) {
		p.refs++
		g := dc.newPic()
		p.refs--
		g.alloc(d.Memory, p.w, p.h, p.subX, p.subY, p.numPlanes)
		applyGrain(&dc.grain, &h.FilmGrain, g.planes(), g.stride, p.planes(), p.stride,
			p.w, p.h, p.subX, p.subY, p.numPlanes == 1, p.bitDepth, c.Matrix)
		g.w, g.h, g.subX, g.subY, g.numPlanes, g.bitDepth = p.w, p.h, p.subX, p.subY, p.numPlanes, p.bitDepth
		p = g
	}
	p.refs++
	dc.out = append(dc.out, p)
	img := Image{
		W: p.w, H: p.h, RenderW: h.RenderWidth, RenderH: h.RenderHeight,
		BitDepth: p.bitDepth, Tag: tag, Key: h.FrameType == KeyFrame,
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
