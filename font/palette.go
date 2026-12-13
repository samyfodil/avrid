package font

import "encoding/binary"

// CPAL palettes, and the palettes a Cache resolves for color glyphs as
// Skia resolves an SkFontArguments::Palette (the fontations bridge's
// resolve_palette).

// PaletteOverride replaces palette entry Index with Color,
// unpremultiplied sRGB RGBA, as an @font-palette-values rule's
// override-colors does.
type PaletteOverride struct {
	Index uint16
	Color [4]uint8
}

// Palettes is how many palettes f's CPAL table has.
func (f *Font) Palettes() int {
	if len(f.cpal) < 12 {
		return 0
	}
	return u16(f.cpal, 4)
}

// PaletteColors appends to dst palette i's colors, unpremultiplied RGBA,
// as HarfBuzz reads them: none if f has no palette i.
func (f *Font) PaletteColors(i int, dst [][4]uint8) [][4]uint8 {
	t := f.cpal
	if len(t) < 12 || i < 0 || i >= u16(t, 4) || 12+2*i+2 > len(t) {
		return dst
	}
	n, recs := u16(t, 2), u32(t, 8)
	start := recs + 4*u16(t, 12+2*i)
	for k := range n {
		o := start + 4*k
		if o < 0 || o+4 > len(t) {
			break
		}
		dst = append(dst, [4]uint8{t[o+2], t[o+1], t[o], t[o+3]})
	}
	return dst
}

// paletteFlags is the light and dark background flags CPAL version 1
// gives palette i, 0 where it gives none.
func (f *Font) paletteFlags(i int) uint32 {
	t := f.cpal
	if len(t) < 12 || u16(t, 0) < 1 {
		return 0
	}
	np := u16(t, 4)
	h := 12 + 2*np
	if h+4 > len(t) {
		return 0
	}
	o := u32(t, h)
	if o == 0 || o+4*(i+1) > len(t) {
		return 0
	}
	return binary.BigEndian.Uint32(t[o+4*i:])
}

// ThemedPalette is the first palette f marks usable with a dark
// background, or a light one, and nothing else, as Blink's
// OpenTypeCpalLookup::FirstThemedPalette finds it.
func (f *Font) ThemedPalette(dark bool) (int, bool) {
	want := uint32(1)
	if dark {
		want = 2
	}
	for i := range f.Palettes() {
		if f.paletteFlags(i) == want {
			return i, true
		}
	}
	return 0, false
}

// cpalPalette appends to dst palette i's colors as the bridge's
// cpal_to_vector reads them: false if f has no palette i or its records
// end short of it.
func (f *Font) cpalPalette(i int, dst [][4]uint8) ([][4]uint8, bool) {
	t := f.cpal
	if len(t) < 12 || i >= u16(t, 4) || 12+2*i+2 > len(t) {
		return dst, false
	}
	n, recs, nrec := u16(t, 2), u32(t, 8), u16(t, 6)
	start := u16(t, 12+2*i)
	if recs > len(t) || start+n > nrec || recs+4*(start+n) > len(t) {
		return dst, false
	}
	for k := range n {
		o := recs + 4*(start+k)
		dst = append(dst, [4]uint8{t[o+2], t[o+1], t[o], t[o+3]})
	}
	return dst, true
}

// resolvePalette appends to dst palette base of f, or its first if it
// has no palette base, with overrides in range applied: the colors Skia
// paints f's color glyphs in. It appends none if f has no palette.
func (f *Font) resolvePalette(base uint16, ov []PaletteOverride, dst [][4]uint8) [][4]uint8 {
	n := len(dst)
	dst, ok := f.cpalPalette(int(base), dst)
	if !ok {
		if dst, ok = f.cpalPalette(0, dst[:n]); !ok {
			return dst[:n]
		}
	}
	p := dst[n:]
	for _, o := range ov {
		if int(o.Index) < len(p) {
			p[o.Index] = o.Color
		}
	}
	return dst
}

// Palette is the handle of the palette base of face, overridden by ov,
// that its color glyphs are painted in: 0 for its first palette as it
// is.
func (c *Cache) Palette(face int, base int, ov []PaletteOverride) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if face < 0 || face >= c.n {
		return 0
	}
	f := c.faces[face]
	c.palBuf = f.resolvePalette(uint16(base), ov, c.palBuf[:0])
	def := f.resolvePalette(0, nil, c.palBuf)[len(c.palBuf):]
	if len(def) == len(c.palBuf) {
		same := true
		for i := range def {
			same = same && def[i] == c.palBuf[i]
		}
		if same {
			return 0
		}
	}
	key := make([]byte, 0, 1+4*len(c.palBuf))
	key = append(key, uint8(face))
	for _, p := range c.palBuf {
		key = append(key, p[:]...)
	}
	if id, ok := c.palIDs[string(key)]; ok {
		return id
	}
	if c.palIDs == nil {
		c.palIDs = map[string]uint32{}
	}
	c.pals = append(c.pals, append([][4]uint8(nil), c.palBuf...))
	id := uint32(len(c.pals))
	c.palIDs[string(key)] = id
	return id
}

// palette is the colors of palette handle id of face f.
func (c *Cache) palette(f *Font, id uint32) [][4]uint8 {
	if id != 0 && int(id) <= len(c.pals) {
		return c.pals[id-1]
	}
	c.palBuf = f.resolvePalette(0, nil, c.palBuf[:0])
	return c.palBuf
}
