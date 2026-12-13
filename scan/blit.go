package scan

// a8 matches SkA8_Blitter with an opaque src-over paint, clipped to the buffer.
// Skia only clips when the path is not inside the clip, but within the
// buffer the results are the same, and outside it Skia would not write.
//
// With lowp set, partial coverage blends as Skia's raster pipeline blitter
// does instead. Only a pixel blitted twice can tell the two apart; the tests
// use it because their reference masks come from that blitter.
//
// Coordinates are the path's, the buffer's first pixel at (ox, oy).
type a8 struct {
	buf          []byte
	w, h, stride int32
	ox, oy       int32
	lowp         bool
	// argb, if set, takes the blits instead of buf, stride then counting
	// its pixels.
	argb *argb
	// two, if set, is laid out as buf and marks with 1 each pixel whose
	// only blit was blitAntiH2's, which a legacy blitter blends its own
	// way.
	two []byte
	// wrapped says Skia blits through an SkRectClipBlitter, as it does a
	// path the clip cuts left or right, whose blitAntiH2 is two
	// blitAntiH.
	wrapped bool
	// starts, if set, is laid out as buf and marks with 1 the first pixel
	// of each run of pixels a blit covers, from which a shader blitter
	// shades the run: of those that start in the buffer, which may be a
	// window onto the canvas Skia blits.
	starts []byte
	// sink, if set, takes the blits, clipped to the buffer, instead of
	// buf.
	sink Blitter
}

// Blitter takes the blits Skia's scan converters make as they fill a
// path, in the path's pixels, as an SkBlitter under them would. A run
// of BlitAntiH is one run of an SkBlitter's runs, and BlitMask one row
// of an A8 mask.
type Blitter interface {
	BlitH(x, y, n int32)
	BlitAntiH(x, y, n int32, a uint8)
	BlitV(x, y, h int32, a uint8)
	BlitRect(x, y, w, h int32)
	BlitAntiH2(x, y int32, a0, a1 uint8)
	BlitMask(x, y int32, mask []uint8)
}

// start marks pixel x of row y, in the buffer's pixels, as a run's first,
// if b marks them and it is in the buffer.
func (b *a8) start(x, y int32) {
	if b.starts != nil && x >= 0 && x < b.w {
		b.starts[y*b.stride+x] = 1
	}
}

// argb is a premultiplied RGBA buffer that blits paint the solid color c
// into, as Skia's legacy blitters paint a color into an N32 bitmap:
// SkARGB32_Blitter, or SkARGB32_Opaque_Blitter for an opaque color and
// SkARGB32_Black_Blitter for opaque black. Their blends differ only where
// two blits meet in a pixel, and in blitAntiH2.
type argb struct {
	px   []byte
	c    [4]uint32
	kind uint8
}

const (
	argbAny = iota
	argbOpaque
	argbBlack
)

// full paints pixel i whole.
func (p *argb) full(i int32) {
	d := p.px[4*i : 4*i+4 : 4*i+4]
	if p.kind != argbAny {
		d[0], d[1], d[2], d[3] = uint8(p.c[0]), uint8(p.c[1]), uint8(p.c[2]), uint8(p.c[3])
		return
	}
	if p.c[3] == 0 {
		return
	}
	inv := 256 - p.c[3]
	for k := range 4 {
		d[k] = uint8(p.c[k] + uint32(d[k])*inv>>8)
	}
}

// over paints pixel i covered a, as blitAntiH, blitV and blitMask do:
// the color scaled by a, over the pixel.
func (p *argb) over(i int32, a uint8) {
	d := p.px[4*i : 4*i+4 : 4*i+4]
	sa := p.c[3] * (uint32(a) + 1) >> 8
	inv := 256 - sa
	for k := range 4 {
		d[k] = uint8(p.c[k]*(uint32(a)+1)>>8 + uint32(d[k])*inv>>8)
	}
}

// two paints pixel i covered a, as blitAntiH2 does.
func (p *argb) two(i int32, a uint8) {
	d := p.px[4*i : 4*i+4 : 4*i+4]
	s := uint32(a) + 1
	switch p.kind {
	case argbBlack:
		p.over(i, a)
	case argbOpaque:
		s = uint32(a) + uint32(a)>>7
		for k := range 4 {
			d[k] = uint8((p.c[k]*s + uint32(d[k])*(256-s)) >> 8)
		}
	default:
		prod := 0xffff - p.c[3]*s
		ds := (prod + prod>>8) >> 8
		for k := range 4 {
			d[k] = uint8((p.c[k]*s + uint32(d[k])*ds) >> 8)
		}
	}
}

func div255(prod uint32) uint8 { return uint8((prod + 128) * 257 >> 16) }

func (b *a8) aa(i int32, a uint8) {
	if b.two != nil {
		b.two[i] = 0
	}
	d := uint32(b.buf[i])
	if b.lowp {
		b.buf[i] = uint8((d*(255-uint32(a)) + 255*uint32(a) + 255) >> 8)
		return
	}
	b.buf[i] = a + div255((255-uint32(a))*d)
}

func (b *a8) clipX(x, n int32) (int32, int32) {
	e := x + n
	if x < 0 {
		x = 0
	}
	if e > b.w {
		e = b.w
	}
	return x, e
}

func (b *a8) blitH(x, y, width int32) { b.row(x-b.ox, y-b.oy, width) }

func (b *a8) row(x, y, width int32) {
	if y < 0 || y >= b.h {
		return
	}
	x0, x1 := b.clipX(x, width)
	if b.sink != nil {
		if x0 < x1 {
			b.sink.BlitH(x0+b.ox, y+b.oy, x1-x0)
		}
		return
	}
	row := y * b.stride
	if x0 < x1 {
		b.start(x, y)
	}
	if b.argb != nil {
		for i := x0; i < x1; i++ {
			b.argb.full(row + i)
		}
		return
	}
	for i := x0; i < x1; i++ {
		b.buf[row+i] = 255
	}
}

func (b *a8) blitAntiH(x, y int32, alpha []uint8, runs []int16) {
	x, y = x-b.ox, y-b.oy
	if y < 0 || y >= b.h {
		return
	}
	row := y * b.stride
	i := 0
	for {
		n := int32(runs[i])
		if n <= 0 {
			return
		}
		if a := alpha[i]; a != 0 {
			x0, x1 := b.clipX(x, n)
			if x0 < x1 {
				b.start(x, y)
			}
			switch {
			case b.sink != nil:
				if x0 < x1 {
					b.sink.BlitAntiH(x0+b.ox, y+b.oy, x1-x0, a)
				}
			case b.argb != nil && a == 255:
				for j := x0; j < x1; j++ {
					b.argb.full(row + j)
				}
			case b.argb != nil:
				for j := x0; j < x1; j++ {
					b.argb.over(row+j, a)
				}
			case a == 255:
				for j := x0; j < x1; j++ {
					b.buf[row+j] = 255
				}
			default:
				for j := x0; j < x1; j++ {
					b.aa(row+j, a)
				}
			}
		}
		i += int(n)
		x += n
		if i >= len(runs) {
			return
		}
	}
}

func (b *a8) blitV(x, y, height int32, a uint8) {
	x, y = x-b.ox, y-b.oy
	if a == 0 || x < 0 || x >= b.w {
		return
	}
	y0, y1 := y, y+height
	if y0 < 0 {
		y0 = 0
	}
	if y1 > b.h {
		y1 = b.h
	}
	if b.sink != nil {
		if y0 < y1 {
			b.sink.BlitV(x+b.ox, y0+b.oy, y1-y0, a)
		}
		return
	}
	for ; y0 < y1; y0++ {
		b.start(x, y0)
		switch {
		case b.argb != nil && a == 255:
			b.argb.full(y0*b.stride + x)
		case b.argb != nil:
			b.argb.over(y0*b.stride+x, a)
		case a == 255:
			b.buf[y0*b.stride+x] = 255
		default:
			b.aa(y0*b.stride+x, a)
		}
	}
}

func (b *a8) blitRect(x, y, width, height int32) {
	x, y = x-b.ox, y-b.oy
	y0, y1 := y, y+height
	if y0 < 0 {
		y0 = 0
	}
	if y1 > b.h {
		y1 = b.h
	}
	if b.sink != nil {
		x0, x1 := b.clipX(x, width)
		if y0 < y1 && x0 < x1 {
			b.sink.BlitRect(x0+b.ox, y0+b.oy, x1-x0, y1-y0)
		}
		return
	}
	for ; y0 < y1; y0++ {
		b.row(x, y0, width)
	}
}

func (b *a8) blitAntiRect(x, y, width, height int32, la, ra uint8) {
	if la > 0 {
		b.blitV(x, y, height, la)
	}
	x++
	if width > 0 {
		b.blitRect(x, y, width, height)
		x += width
	}
	if ra > 0 {
		b.blitV(x, y, height, ra)
	}
}

func (b *a8) blitAntiH2(x, y int32, a0, a1 uint8) {
	x, y = x-b.ox, y-b.oy
	if y < 0 || y >= b.h {
		return
	}
	row := y * b.stride
	if b.wrapped {
		if a0 != 0 && x >= 0 && x < b.w {
			b.one(row+x, a0)
		}
		if a1 != 0 && x+1 >= 0 && x+1 < b.w {
			b.one(row+x+1, a1)
		}
		return
	}
	if b.sink != nil {
		b.sink.BlitAntiH2(x+b.ox, y+b.oy, a0, a1)
		return
	}
	if a0 != 0 {
		b.start(x, y)
	}
	if a1 != 0 {
		b.start(x+1, y)
	}
	if b.argb != nil {
		if x >= 0 && x < b.w {
			b.argb.two(row+x, a0)
		}
		if x+1 >= 0 && x+1 < b.w {
			b.argb.two(row+x+1, a1)
		}
		return
	}
	if a0 != 0 && x >= 0 && x < b.w {
		b.aa2(row+x, a0)
	}
	if a1 != 0 && x+1 >= 0 && x+1 < b.w {
		b.aa2(row+x+1, a1)
	}
}

// one blits pixel i covered a as blitAntiH does.
func (b *a8) one(i int32, a uint8) {
	if b.sink != nil {
		if a != 0 {
			b.sink.BlitAntiH(i%b.stride+b.ox, i/b.stride+b.oy, 1, a)
		}
		return
	}
	if b.starts != nil {
		b.starts[i] = 1
	}
	switch {
	case b.argb != nil && a == 255:
		b.argb.full(i)
	case b.argb != nil:
		b.argb.over(i, a)
	case a == 255:
		b.buf[i] = 255
		if b.two != nil {
			b.two[i] = 0
		}
	default:
		b.aa(i, a)
	}
}

func (b *a8) aa2(i int32, a uint8) {
	was := b.buf[i]
	b.aa(i, a)
	if b.two != nil && was == 0 {
		b.two[i] = 1
	}
}

// blitMask blends mask over clip (l, t, r, b); the mask's pixel (x, y) is
// at mask[off + (y-mt)*rb + (x-ml)].
func (b *a8) blitMask(mask []uint8, off int, ml, mt, rb int32, l, t, r, bot int32) {
	ml, mt, l, t, r, bot = ml-b.ox, mt-b.oy, l-b.ox, t-b.oy, r-b.ox, bot-b.oy
	first := l
	if l < 0 {
		l = 0
	}
	if t < 0 {
		t = 0
	}
	if r > b.w {
		r = b.w
	}
	if bot > b.h {
		bot = b.h
	}
	for y := t; y < bot; y++ {
		src := off + int((y-mt)*rb+(l-ml))
		if b.sink != nil {
			if l < r {
				b.sink.BlitMask(l+b.ox, y+b.oy, mask[src:src+int(r-l)])
			}
			continue
		}
		row := y * b.stride
		if l < r {
			b.start(first, y)
		}
		if b.argb != nil {
			for x := l; x < r; x++ {
				b.argb.over(row+x, mask[src])
				src++
			}
			continue
		}
		for x := l; x < r; x++ {
			m := uint32(mask[src])
			src++
			d := uint32(b.buf[row+x])
			b.buf[row+x] = div255((255-m)*d + m*255)
		}
	}
}

// alphaRuns matches SkAlphaRuns.
type alphaRuns struct {
	runs  []int16
	alpha []uint8
}

func catchOverflow(a int32) uint8 { return uint8(a - (a >> 8)) }

func (r *alphaRuns) reset(width int32) {
	r.runs[0] = int16(width)
	r.runs[width] = 0
	r.alpha[0] = 0
}

func (r *alphaRuns) empty() bool {
	return r.alpha[0] == 0 && r.runs[r.runs[0]] == 0
}

func runsBreak(runs []int16, alpha []uint8, x, count int32) {
	o := int32(0)
	nx := x
	for x > 0 {
		n := int32(runs[o])
		if n <= 0 {
			return
		}
		if x < n {
			alpha[o+x] = alpha[o]
			runs[o] = int16(x)
			runs[o+x] = int16(n - x)
			break
		}
		o += n
		x -= n
	}
	o = nx
	x = count
	for {
		n := int32(runs[o])
		if n <= 0 {
			return
		}
		if x < n {
			alpha[o+x] = alpha[o]
			runs[o] = int16(x)
			runs[o+x] = int16(n - x)
			break
		}
		x -= n
		if x <= 0 {
			break
		}
		o += n
	}
}

func runsBreakAt(runs []int16, alpha []uint8, x int32) {
	o := int32(0)
	for x > 0 {
		n := int32(runs[o])
		if n <= 0 {
			return
		}
		if x < n {
			alpha[o+x] = alpha[o]
			runs[o] = int16(x)
			runs[o+x] = int16(n - x)
			break
		}
		o += n
		x -= n
	}
}

func (r *alphaRuns) add(x int32, startAlpha uint8, middleCount int32, stopAlpha uint8, maxValue uint8, offsetX int32) int32 {
	o := offsetX
	last := o
	x -= offsetX
	if startAlpha != 0 {
		runsBreak(r.runs[o:], r.alpha[o:], x, 1)
		tmp := uint32(r.alpha[o+x]) + uint32(startAlpha)
		r.alpha[o+x] = uint8(tmp - (tmp >> 8))
		o += x + 1
		x = 0
	}
	if middleCount != 0 {
		runsBreak(r.runs[o:], r.alpha[o:], x, middleCount)
		o += x
		x = 0
		for {
			r.alpha[o] = catchOverflow(int32(r.alpha[o]) + int32(maxValue))
			n := int32(r.runs[o])
			if n <= 0 {
				break
			}
			o += n
			middleCount -= n
			if middleCount <= 0 {
				break
			}
		}
		last = o
	}
	if stopAlpha != 0 {
		runsBreak(r.runs[o:], r.alpha[o:], x, 1)
		o += x
		r.alpha[o] += stopAlpha
		last = o
	}
	return last
}
