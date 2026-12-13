package font

import (
	"math"

	"github.com/samyfodil/avrid/scan"
)

// Layered color glyphs: a base glyph that COLR version 0 draws as other
// glyphs of the font one over the other, each filled with a color of the
// first CPAL palette, as Skia's Fontations scaler paints them
// (SkTypeface_fontations.cpp's ColorPainter).

// colrLayers is glyph g's layer records in f's COLR table, four bytes
// each: a glyph and its palette index. It is nil if g has none.
func (f *Font) colrLayers(g uint16) []byte {
	t := f.colr
	if len(t) < 14 {
		return nil
	}
	nb, bo, lo, nl := u16(t, 2), u32(t, 4), u32(t, 8), u16(t, 12)
	if bo > len(t) || nb > (len(t)-bo)/6 || lo > len(t) || nl > (len(t)-lo)/4 {
		return nil
	}
	i, j := 0, nb
	for i < j {
		m := (i + j) / 2
		switch b := u16(t, bo+6*m); {
		case b < int(g):
			i = m + 1
		case b > int(g):
			j = m
		default:
			first, n := u16(t, bo+6*m+2), u16(t, bo+6*m+4)
			if n == 0 || first+n > nl {
				return nil
			}
			return t[lo+4*first : lo+4*(first+n)]
		}
	}
	return nil
}

// Layered reports whether f's color glyphs are COLR layers, which Skia
// draws at the whole pixel a glyph's subpixel position falls in, not
// offset within it as it draws other glyphs.
func (f *Font) Layered() bool { return f.colr != nil }

// paletteColor is entry i of f's first CPAL palette, unpremultiplied
// RGBA, or opaque black, the text color Skia would take, for 0xFFFF or
// an entry the palette lacks.
func (f *Font) paletteColor(i int) [4]uint8 {
	t := f.cpal
	if i == 0xffff || len(t) < 14 || u16(t, 4) == 0 || i >= u16(t, 2) {
		return [4]uint8{0, 0, 0, 255}
	}
	off := u32(t, 8) + 4*(u16(t, 12)+i)
	if off < 0 || off+4 > len(t) {
		return [4]uint8{0, 0, 0, 255}
	}
	return [4]uint8{t[off+2], t[off+1], t[off], t[off+3]}
}

// renderCOLR draws glyph g's layers at size px, its pen dx right of a
// whole pixel, into premultiplied RGBA: each layer's unhinted outline,
// scaled from font units as Skia's canvas maps it, filled antialiased
// with its color over the ones before. ok is false if g has no layers.
func (c *Cache) renderCOLR(f *Font, g uint16, px, dx float32) (Glyph, bool) {
	layers := f.colrLayers(g)
	if layers == nil {
		return Glyph{}, false
	}
	c.scratch.Reset()
	s := px / f.UnitsPerEm
	p := &c.path
	p.Reset()
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for i := 0; i < len(layers); i += 4 {
		c.layerPath(f, uint16(u16(layers, i)), s, dx, p)
		for _, q := range p.Points {
			minX, maxX = min(minX, q.X), max(maxX, q.X)
			minY, maxY = min(minY, q.Y), max(maxY, q.Y)
		}
	}
	if !(minX >= math.MinInt16 && minY >= math.MinInt16 && maxX <= math.MaxInt16 && maxY <= math.MaxInt16) {
		return Glyph{}, true
	}
	l, t := int(math.Floor(float64(minX))), int(math.Floor(float64(minY)))
	w, h := int(math.Ceil(float64(maxX)))-l, int(math.Ceil(float64(maxY)))-t
	if w <= 0 || h <= 0 || w > maxGlyphSide || h > maxGlyphSide || w*h > maxGlyphArea/4 {
		return Glyph{}, true
	}
	ref := c.arena.Alloc(uint32(4*w*h), 16)
	out := c.mem.Slice(ref, uint32(4*w*h))
	for i := 0; i < len(layers); i += 4 {
		c.layerPath(f, uint16(u16(layers, i)), s, dx, p)
		p.ScaleTranslate(1, 1, float32(-l), float32(-t))
		col := f.paletteColor(u16(layers, i+2))
		a := uint32(col[3])
		pm := [4]uint8{mulDiv255(col[0], a), mulDiv255(col[1], a), mulDiv255(col[2], a), col[3]}
		c.filler.FillColor(p, scan.NonZero, out, w, h, w, [4]int{0, 0, w, h}, pm)
	}
	return Glyph{Mask: ref, W: int16(w), H: int16(h), Left: int16(l), Top: int16(t), Color: true}, true
}

// layerPath puts glyph g's outline in p, in font units scaled by s, y
// down, moved dx right.
func (c *Cache) layerPath(f *Font, g uint16, s, dx float32, p *scan.Path) {
	p.Reset()
	o := NewOutliner(c.scratch)
	f.Outline(g, &o)
	segs := o.Segs.Slice()
	for i, sg := range segs {
		if i == 0 || segs[i-1].P1 != sg.P0 {
			if i > 0 {
				p.Close()
			}
			p.MoveTo(sg.P0.X, -sg.P0.Y)
		}
		switch {
		case sg.Quad:
			p.QuadTo(sg.C.X, -sg.C.Y, sg.P1.X, -sg.P1.Y)
		case sg.Cubic:
			p.CubicTo(sg.C.X, -sg.C.Y, sg.C2.X, -sg.C2.Y, sg.P1.X, -sg.P1.Y)
		default:
			p.LineTo(sg.P1.X, -sg.P1.Y)
		}
	}
	if len(segs) > 0 {
		p.Close()
	}
	p.ScaleTranslate(s, s, dx, 0)
}

// mulDiv255 is v times a over 255, rounded, as Skia premultiplies.
func mulDiv255(v uint8, a uint32) uint8 {
	prod := uint32(v)*a + 128
	return uint8((prod + prod>>8) >> 8)
}
