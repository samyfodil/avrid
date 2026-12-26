package layout

import (
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// ink is the glyphs [c0, c1) of the stream that text node n, if known,
// drew in color, that of style record key, or if deco is not 0 the lines
// of its decoration deco-1; other says that the record's colors drew more
// than Flow.Ink can recolor, so that only laying out again draws new ones.
type ink struct {
	n      dom.Ref
	key    uintptr
	c0, c1 int32
	color  uint32
	deco   int32
	other  bool
}

// inked records the glyphs text drew in the color of s from command c0
// on.
func (e *engine) inked(s *style.Style, c0 int) {
	if e.inks.Cap() == 0 || e.dry {
		return
	}
	c1 := e.list.Cmds.Len()
	if c0 == c1 {
		return
	}
	other := e.fillKeys[0] != 0
	for _, c := range e.list.Cmds.Slice()[c0:c1] {
		if c.Color != s.Color || c.Kind != CmdGlyph && c.Kind != CmdGlyphLCD && c.Kind != CmdGlyphGray {
			other = true
		}
	}
	key := uintptr(unsafe.Pointer(s))
	if n := e.inks.Len(); n > 0 && !other {
		if k := e.inks.At(n - 1); k.n == e.inkNode && k.key == key && k.deco == 0 && !k.other && k.c1 == int32(c0) {
			k.c1 = int32(c1)
			return
		}
	}
	e.inks.Push(ink{n: e.inkNode, key: key, c0: int32(c0), c1: int32(c1), color: s.Color, other: other})
}

// decoInked records the lines of decoration k of s, in color, drawn from
// command c0 on.
func (e *engine) decoInked(s *style.Style, k int, color uint32, c0 int) {
	if e.inks.Cap() == 0 || e.dry {
		return
	}
	c1 := e.list.Cmds.Len()
	if c0 == c1 {
		return
	}
	other := false
	for _, c := range e.list.Cmds.Slice()[c0:c1] {
		if c.Color != color || c.Kind != CmdRect && c.Kind != CmdMask && c.Kind != CmdMaskTwo && c.Kind != CmdShape {
			other = true
		}
	}
	key, deco := uintptr(unsafe.Pointer(s)), int32(k+1)
	if n := e.inks.Len(); n > 0 && !other {
		if l := e.inks.At(n - 1); l.n == e.inkNode && l.key == key && l.deco == deco && !l.other && l.c1 == int32(c0) {
			l.c1 = int32(c1)
			return
		}
	}
	e.inks.Push(ink{n: e.inkNode, key: key, c0: int32(c0), c1: int32(c1), color: color, deco: deco, other: other})
}

// inkOther records that the color of style record s draws what Flow.Ink
// does not draw again.
func (e *engine) inkOther(s *style.Style) {
	if e.inks.Cap() == 0 || e.dry {
		return
	}
	key := uintptr(unsafe.Pointer(s))
	if n := e.inks.Len(); n > 0 {
		if k := e.inks.At(n - 1); k.key == key && k.other {
			return
		}
	}
	e.inks.Push(ink{key: key, other: true})
}

// Inkable reports whether the color of style record key drew nothing but
// glyphs of text nodes known, which Ink recolors.
func (f *Flow) Inkable(key unsafe.Pointer) bool {
	ks := f.e.inks.Slice()
	for _, i := range those(f.inkAt, uintptr(key), func(i int32) uintptr { return ks[i].key }) {
		if k := &ks[i]; k.n == 0 || k.other {
			return false
		}
	}
	return true
}

// Ink gives the glyphs of text node n, drawn in the color of style record
// key, the color c, and the lines of its decorations those of decos, after
// Restore; it reports false if n drew in other styles' colors, so that
// the page must be laid out again.
func (f *Flow) Ink(n dom.Ref, key unsafe.Pointer, c uint32, decos []style.Decoration) bool {
	ks := f.e.inks.Slice()
	cmds := f.l.Cmds.Slice()
	for _, i := range those(f.inkNodeAt, n, func(i int32) dom.Ref { return ks[i].n }) {
		k := &ks[i]
		if k.other || k.key != uintptr(key) || int(k.deco) > len(decos) {
			return false
		}
		to := c
		if k.deco > 0 {
			to = decos[k.deco-1].Color
		}
		for j := k.c0; j < k.c1; j++ {
			cmds[j].Color = to
		}
	}
	return true
}

// Strays are the colors of the glyphs drawn in the colors of style records
// that known does not report, as a box's first line is drawn in a style
// made from its own; ok is false if such a record's color drew more than
// glyphs.
func (f *Flow) Strays(known func(key uintptr) bool) (colors []uint32, ok bool) {
	for _, k := range f.e.inks.Slice() {
		if known(k.key) {
			continue
		}
		if k.other {
			return nil, false
		}
		if len(colors) == 0 || colors[len(colors)-1] != k.color {
			colors = append(colors, k.color)
		}
	}
	return colors, true
}
