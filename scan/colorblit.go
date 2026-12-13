package scan

// ColorBlitter paints the blits FillBlit hands it with a premultiplied
// color into premultiplied RGBA pixels, as Skia's legacy blitters paint
// a solid color into an N32 bitmap (SkARGB32_Blitter and its opaque and
// black specializations).
type ColorBlitter struct {
	c      argb
	stride int32
}

// Reset aims b at px, whose rows are stride pixels apart, to paint c.
func (b *ColorBlitter) Reset(px []byte, stride int, c [4]uint8) {
	b.c = argb{px: px, c: [4]uint32{uint32(c[0]), uint32(c[1]), uint32(c[2]), uint32(c[3])}}
	switch {
	case c == [4]uint8{0, 0, 0, 255}:
		b.c.kind = argbBlack
	case c[3] == 255:
		b.c.kind = argbOpaque
	}
	b.stride = int32(stride)
}

func (b *ColorBlitter) BlitH(x, y, n int32) {
	i := y*b.stride + x
	for k := range n {
		b.c.full(i + k)
	}
}

func (b *ColorBlitter) BlitAntiH(x, y, n int32, a uint8) {
	if a == 0 {
		return
	}
	i := y*b.stride + x
	for k := range n {
		if a == 255 {
			b.c.full(i + k)
		} else {
			b.c.over(i+k, a)
		}
	}
}

func (b *ColorBlitter) BlitV(x, y, h int32, a uint8) {
	if a == 0 {
		return
	}
	for k := range h {
		i := (y+k)*b.stride + x
		if a == 255 {
			b.c.full(i)
		} else {
			b.c.over(i, a)
		}
	}
}

func (b *ColorBlitter) BlitRect(x, y, w, h int32) {
	for k := range h {
		b.BlitH(x, y+k, w)
	}
}

func (b *ColorBlitter) BlitAntiH2(x, y int32, a0, a1 uint8) {
	i := y*b.stride + x
	b.c.two(i, a0)
	b.c.two(i+1, a1)
}

func (b *ColorBlitter) BlitMask(x, y int32, mask []uint8) {
	i := y*b.stride + x
	for k, a := range mask {
		b.c.over(i+int32(k), a)
	}
}
