package layout

import (
	"cmp"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Text is shaped as Chrome shapes it: by HarfBuzz in the style's face,
// then the characters the face has no glyphs for again in the fallback
// fonts, each run of them with the rest of the text as its context.

// shaped is a glyph of a shaped run: its face, glyph, synthetic styles,
// whether it is placed at whole pixels, its advance with spacing, its
// offset from the pen (y up) and its cluster's byte offset in the text.
type shaped struct {
	face    int32
	g       uint16
	syn     uint8
	round   bool
	adv     float32
	x, y    float32
	cluster int32
}

// maxFonts is how many fonts text is drawn in at most: the faces of its
// family list and the fallback fonts after them.
const maxFonts = 12

// maxWebFaces is how many faces of its web font families text is tried
// in at most, those whose fonts are not loaded yet counted.
const maxWebFaces = maxFonts - 6

// shapeFonts are the fonts text in style s is drawn in, in the order they
// are tried: the faces of its web font families, then the built-in face
// of its generic family, then the system's fallback. Of the faces whose
// fonts are not loaded yet, it loads those that draw a character of text,
// and the first, which text is shaped in before any other; the others
// draw none of it and are left out.
func (e *engine) shapeFonts(s *style.Style, text []byte) (fonts [maxFonts]altFont) {
	ws := e.webFaces(s)
	for e.loadFaces(&ws, text) {
		ws = e.webFaces(s)
	}
	n, k := 0, 0
	for _, w := range ws {
		for _, f := range w {
			if k < maxWebFaces {
				k++
				if !f.Pending {
					fonts[n] = altFont{face: int(f.Face), syn: int(f.Syn), round: true, ranges: f.Ranges}
					n++
				}
			}
		}
	}
	fonts[n] = altFont{face: builtinFace(s)}
	n++
	for _, a := range altFaces(s) {
		if a.face >= 0 {
			fonts[n] = a
			n++
		}
	}
	for i := range n {
		if fonts[i].system {
			fonts[i].fc = e.fc
		} else {
			fonts[i].f = e.fc.Face(fonts[i].face)
		}
	}
	return fonts
}

// loadFaces loads the fonts of the Pending faces of ws shapeFonts takes
// that text needs, reporting whether it loaded one.
func (e *engine) loadFaces(ws *[3][]WebFace, text []byte) bool {
	loaded, k := false, 0
	for _, w := range ws {
		for _, f := range w {
			if k == maxWebFaces {
				return loaded
			}
			if f.Pending && (k == 0 || drawsSome(f.Ranges, text)) {
				e.res.Fonts.Load(f)
				loaded = true
			}
			k++
		}
	}
	return loaded
}

// drawsSome reports whether a character of text is in ranges (see
// WebFace).
func drawsSome(ranges []rune, text []byte) bool {
	if ranges == nil {
		return len(text) > 0
	}
	lo := rune(utf8.MaxRune)
	for i := 0; i < len(ranges); i += 2 {
		lo = min(lo, ranges[i])
	}
	for i := 0; i < len(text); {
		r, n := rune(text[i]), 1
		if r >= utf8.RuneSelf {
			r, n = utf8.DecodeRune(text[i:])
		}
		i += n
		if r >= lo && covers(ranges, r) {
			return true
		}
	}
	return false
}

// Shaping context: Chrome shapes a word with the spaces around it, so
// kerning pairs with a space apply, and a word of no script in the script
// of the text around it, kept in the bits from ctxScript.
const (
	spaceBefore = 1 << iota
	spaceAfter
	ctxScript = 2
)

// shapeText shapes text in style s, right to left if rtl, into glyphs in
// logical order: right to left, they are drawn from the last. ctx adds a
// space before or after text, whose glyphs are left out; leadAdv is set to
// the advance of the one before.
func (e *engine) shapeText(text []byte, s *style.Style, rtl bool, ctx uint8) []shaped {
	return e.shapeSlot(text, s, rtl, ctx, e.widthSlot(text, s, rtl, ctx))
}

// maxStoredGlyphs bounds the glyphs the width cache keeps for a page.
const maxStoredGlyphs = 1 << 20

// shapeSlot is shapeText with sl, text's slot in the width cache: it takes
// the glyphs from it, or shapes text and keeps them there with its widths.
func (e *engine) shapeSlot(text []byte, s *style.Style, rtl bool, ctx uint8, sl *widthEntry) []shaped {
	if sl.key != 0 && sl.n != 0 {
		e.runGlyphs.Truncate(0)
		e.runGlyphs.AppendSlice(e.glyphStore.Slice()[sl.off : sl.off+sl.n])
		e.leadAdv = sl.lead
		return e.runGlyphs.Slice()
	}
	gs := e.shapeUncached(text, s, rtl, ctx)
	var w float32
	for _, g := range gs {
		w += g.adv
	}
	sl.w, sl.lead, sl.key, sl.n = w, e.leadAdv, sl.want, 0
	if n := len(gs); n > 0 && e.glyphStore.Len()+n <= maxStoredGlyphs {
		if e.glyphStore.Cap() == 0 {
			e.glyphStore = pagemem.NewVec[shaped](e.scratch, 1024)
		}
		sl.off, sl.n = uint32(e.glyphStore.Len()), uint32(n)
		e.glyphStore.AppendSlice(gs)
	}
	return gs
}

// shapeUncached is shapeText without the cache.
func (e *engine) shapeUncached(text []byte, s *style.Style, rtl bool, ctx uint8) []shaped {
	if e.runGlyphs.Cap() == 0 {
		e.runGlyphs = pagemem.NewVec[shaped](e.scratch, 64)
		e.shaper = font.NewShaper(e.scratch)
		for i := range e.shapeTmp {
			e.shapeTmp[i] = pagemem.NewVec[font.Shaped](e.scratch, 64)
		}
		e.ctxText = pagemem.NewVec[byte](e.scratch, 64)
	}
	e.runGlyphs.Truncate(0)
	e.leadAdv = 0
	if len(text) == 0 {
		return nil
	}
	n, off := len(text), 0
	if ctx != 0 || slices.Contains(text, '\t') {
		e.ctxText.Truncate(0)
		if ctx&spaceBefore != 0 {
			e.ctxText.Push(' ')
			off = 1
		}
		e.ctxText.AppendSlice(text)
		if ctx&spaceAfter != 0 {
			e.ctxText.Push(' ')
		}
		text = e.ctxText.Slice()
		for i, c := range text {
			if c == '\t' {
				text[i] = ' '
			}
		}
	}
	fonts := e.shapeFonts(s, text)
	o := font.ShapeOptions{
		RTL: rtl,
		// As in Blink, letter-spacing turns optional ligatures and contextual
		// alternates off.
		NoLiga:       s.FontBits&style.FontNoLiga != 0 || s.LetterSpacing != 0,
		NoKern:       s.FontBits&style.FontNoKern != 0,
		NoCalt:       s.LetterSpacing != 0,
		Script:       ctx >> ctxScript,
		Features:     e.fontFeatures(s),
		Presentation: e.emojiVariant(s),
	}
	e.shapeLevel(text, 0, len(text), 0, &fonts, o, s)
	gs := e.runGlyphs.Slice()
	if s.LetterSpacing != 0 || s.WordSpacing != 0 {
		for i := range gs {
			if i+1 == len(gs) || gs[i+1].cluster != gs[i].cluster {
				r, _ := utf8.DecodeRune(text[gs[i].cluster:])
				gs[i].adv += spacing(r, s)
			}
		}
	}
	if len(text) == n {
		return gs
	}
	// Hiding ignorables at the end merges their cluster into the space
	// after them when right to left.
	tail := n
	for ctx&spaceAfter != 0 && tail > 0 {
		r, size := utf8.DecodeLastRune(text[off : off+tail])
		if !ignorable(r) {
			break
		}
		tail -= size
	}
	w := 0
	for _, g := range gs {
		switch c := int(g.cluster) - off; {
		case c < 0:
			e.leadAdv += g.adv
		case c < tail:
			g.cluster = int32(c)
			gs[w] = g
			w++
		}
	}
	e.runGlyphs.Truncate(w)
	return gs[:w]
}

// shapeLevel shapes text[start:end] in font level of fonts, and what that
// has no glyphs for in the ones after it.
func (e *engine) shapeLevel(text []byte, start, end, level int, fonts *[maxFonts]altFont, o font.ShapeOptions, s *style.Style) {
	a := &fonts[level]
	o.Scale, o.Round = textScale(s.Size, a.f), a.round
	if s.Caps != 0 {
		e.shapeCaps(text, start, end, level, fonts, o, s)
		return
	}
	e.placeLevel(text, start, end, level, fonts, o, s, e.shaper.Shape(a.f, text, start, end, o), 0)
}

// placeLevel adds glyphs, text[start:end] shaped in font level of fonts
// with synthetic styles syn added, and what they lack shaped in the fonts
// after it.
func (e *engine) placeLevel(text []byte, start, end, level int, fonts *[maxFonts]altFont, o font.ShapeOptions, s *style.Style, glyphs []font.Shaped, syn uint8) {
	a := &fonts[level]
	tmp := &e.shapeTmp[level]
	tmp.Truncate(0)
	tmp.AppendSlice(glyphs)
	gs := tmp.Slice()
	for i := 0; i < len(gs); {
		j, missing := clusterEnd(gs, i, text, a.ranges)
		if !missing {
			for ; i < j; i++ {
				e.pushGlyph(a, &gs[i], syn)
			}
			continue
		}
		k := j
		for k < len(gs) {
			l, m := clusterEnd(gs, k, text, a.ranges)
			if !m {
				break
			}
			k = l
		}
		hs, last := end, start
		for _, g := range gs[i:k] {
			hs, last = min(hs, int(g.Cluster)), max(last, int(g.Cluster))
		}
		he := end
		for _, g := range gs[k:] {
			if c := int(g.Cluster); c > last && c < he {
				he = c
			}
		}
		if !e.segments(text, hs, he, level, fonts, o, s) {
			e.fillMissing(text, hs, he, level, fonts, o, s, gs[i:k], syn)
		}
		i = k
	}
}

// segments shapes text[start:end] again in font level a part at a time if
// Blink would segment it for fallback, its emoji classes (see emojiClass)
// differing, and reports whether it did.
func (e *engine) segments(text []byte, start, end, level int, fonts *[maxFonts]altFont, o font.ShapeOptions, s *style.Style) bool {
	next := func(i int) int {
		c := emojiClass(text[i:end], o.Presentation)
		for i < end {
			n, _, _ := font.EmojiSequence(text[i:end])
			if emojiClass(text[i:end], o.Presentation) != c {
				break
			}
			i += n
		}
		return i
	}
	if s.Caps != 0 || next(start) == end {
		return false
	}
	if !o.RTL {
		for i := start; i < end; {
			j := next(i)
			e.shapeLevel(text, i, j, level, fonts, o, s)
			i = j
		}
		return true
	}
	for j := end; j > start; {
		i := start
		for k := next(i); k < j; k = next(k) {
			i = k
		}
		e.shapeLevel(text, i, j, level, fonts, o, s)
		j = i
	}
	return true
}

// clusterEnd is the end of the cluster of glyph i of gs, and whether a
// glyph of it is missing or its first character, in text, outside ranges
// (see WebFace).
func clusterEnd(gs []font.Shaped, i int, text []byte, ranges []rune) (int, bool) {
	c := gs[i].Cluster
	missing := false
	if ranges != nil {
		r, _ := utf8.DecodeRune(text[c:])
		missing = !covers(ranges, r)
	}
	for ; i < len(gs) && gs[i].Cluster == c; i++ {
		missing = missing || gs[i].ID == 0
	}
	return i, missing
}

// fillMissing shapes text[start:end], which font level lacks glyphs for,
// in the first fallback font after it that has the first character, as
// Blink falls back: the family's fonts, then for emoji the emoji font,
// for CJK the CJK font, then the system's fonts, for other characters
// emoji usually are the emoji font, and last the first font, missing
// glyphs and all.
func (e *engine) fillMissing(text []byte, start, end, level int, fonts *[maxFonts]altFont, o font.ShapeOptions, s *style.Style, glyphs []font.Shaped, syn uint8) {
	r, _ := utf8.DecodeRune(text[start:end])
	class := emojiClass(text[start:end], o.Presentation)
	next := level + 1
	if !ignorable(r) && r >= ' ' {
		for ; next < maxFonts && !fonts[next].system; next++ {
			if fonts[next].draws(r) {
				e.shapeLevel(text, start, end, next, fonts, o, s)
				return
			}
		}
	}
	fb := fallbackOf(r)
	if class == classEmoji {
		// Blink ignores variation selectors in the system's fonts.
		o.IgnoreVS = true
		if !fonts[level].system && e.emojiText(text, start, end, next, fonts, o, s) {
			return
		}
	}
	if fb == fallbackCJK {
		if !e.cjkText(text, start, end, o, s) {
			e.fallbackBoxes(text, start, end, fonts, s)
		}
		return
	}
	if ignorable(r) {
		return
	}
	if r > ' ' {
		for ; next < maxFonts; next++ {
			if fonts[next].draws(r) {
				e.shapeLevel(text, start, end, next, fonts, o, s)
				return
			}
		}
	}
	if class == classTextVS && !o.IgnoreVS {
		// Blink shapes a sequence no font has as asked for again,
		// ignoring its selector.
		o.IgnoreVS = true
		e.shapeLevel(text, start, end, 0, fonts, o, s)
		return
	}
	if fb == fallbackEmoji && class != classEmoji {
		o.IgnoreVS = true
		if !e.emojiText(text, start, end, maxFonts, fonts, o, s) {
			e.fallbackBoxes(text, start, end, fonts, s)
		}
		return
	}
	if level > 0 && s.Caps == 0 {
		level, syn = 0, 0
		o.Scale, o.Round = textScale(s.Size, fonts[0].f), fonts[0].round
		glyphs = e.shaper.Shape(fonts[0].f, text, start, end, o)
	}
	for i := range glyphs {
		e.pushGlyph(&fonts[level], &glyphs[i], syn)
	}
}

// cjkText shapes text[start:end] in the CJK fallback font, regular or
// bold, the other styles synthetic; it reports false if there is none.
// Characters it lacks keep their space blank.
func (e *engine) cjkText(text []byte, start, end int, o font.ShapeOptions, s *style.Style) bool {
	if e.res == nil {
		return false
	}
	face, syn := e.res.CJK[0], 0
	if s.Face&font.Bold != 0 {
		if e.res.CJK[1] != 0 {
			face = e.res.CJK[1]
		} else {
			syn |= font.SynthBold
		}
	}
	if face == 0 {
		return false
	}
	if s.Face&font.Italic != 0 {
		syn |= font.SynthItalic
	}
	a := altFont{face: face - 1, f: e.fc.Face(face - 1), syn: syn, round: true}
	o.Scale, o.Round = textScale(s.Size, a.f), true
	for _, g := range e.shaper.Shape(a.f, text, start, end, o) {
		if g.ID == 0 {
			r, _ := utf8.DecodeRune(text[g.Cluster:])
			e.runGlyphs.Push(shaped{face: int32(a.face), adv: fallbackAdvance(r, fallbackCJK, s.Size), cluster: g.Cluster})
			continue
		}
		e.pushGlyph(&a, &g, 0)
	}
	return true
}

// fallbackBoxes adds the space a fallback font would take for each
// character of text[start:end], with no glyph.
func (e *engine) fallbackBoxes(text []byte, start, end int, fonts *[maxFonts]altFont, s *style.Style) {
	for i := start; i < end; {
		r, n := utf8.DecodeRune(text[i:end])
		e.runGlyphs.Push(shaped{face: int32(fonts[0].face), adv: fallbackAdvance(r, fallbackOf(r), s.Size), cluster: int32(i)})
		i += n
	}
}

// emojiText shapes text[start:end] in the emoji font, the page's or the
// system's, as Blink falls back to it for emoji; it reports false if there
// is none. What it lacks goes on to the fonts from level rest (see
// fillMissing).
func (e *engine) emojiText(text []byte, start, end, rest int, fonts *[maxFonts]altFont, o font.ShapeOptions, s *style.Style) bool {
	face := e.fc.Emoji()
	if e.res != nil && e.res.Emoji != 0 {
		face = e.res.Emoji - 1
	}
	if face < 0 {
		return false
	}
	a := altFont{face: face, f: e.fc.Face(face)}
	o.Scale, o.Round = textScale(s.Size, a.f), false
	tmp := &e.shapeTmp[maxFonts]
	if e.inEmoji {
		v := pagemem.NewVec[font.Shaped](e.scratch, end-start)
		tmp = &v
	} else {
		e.inEmoji = true
		defer func() { e.inEmoji = false }()
	}
	tmp.Truncate(0)
	tmp.AppendSlice(e.shaper.Shape(a.f, text, start, end, o))
	gs := tmp.Slice()
	for i := 0; i < len(gs); {
		j, missing := clusterEnd(gs, i, text, nil)
		if !missing {
			for ; i < j; i++ {
				e.pushGlyph(&a, &gs[i], 0)
			}
			continue
		}
		c, ce := int(gs[i].Cluster), end
		for _, g := range gs {
			if k := int(g.Cluster); k > c && k < ce {
				ce = k
			}
		}
		r, _ := utf8.DecodeRune(text[c:ce])
		k := rest
		for k < maxFonts && !fonts[k].draws(r) {
			k++
		}
		if k < maxFonts {
			e.shapeLevel(text, c, ce, k, fonts, o, s)
		} else {
			o.Scale, o.Round = textScale(s.Size, fonts[0].f), fonts[0].round
			for _, g := range e.shaper.Shape(fonts[0].f, text, c, ce, o) {
				e.pushGlyph(&fonts[0], &g, 0)
			}
		}
		i = j
	}
	return true
}

func (e *engine) pushGlyph(a *altFont, g *font.Shaped, syn uint8) {
	e.runGlyphs.Push(shaped{face: int32(a.face), g: g.ID, syn: uint8(a.syn) | syn, round: a.round,
		adv: g.Adv, x: g.X, y: g.Y, cluster: g.Cluster})
}

// measure is the advance width of text, the same shaping text uses to
// draw.
func (e *engine) measure(text []byte, s *style.Style) float32 {
	return e.measureCtx(text, s, 0)
}

// measureCtx is measure with the spaces of ctx around text.
func (e *engine) measureCtx(text []byte, s *style.Style, ctx uint8) float32 {
	return e.measureDir(text, s, ctx, rtlText(text))
}

// measureDir is measureCtx shaped right to left if rtl.
func (e *engine) measureDir(text []byte, s *style.Style, ctx uint8, rtl bool) float32 {
	sl := e.widthSlot(text, s, rtl, ctx)
	if sl.key == 0 {
		e.shapeSlot(text, s, rtl, ctx, sl)
	}
	return sl.w
}

// widthSlot is the slot of the page's width cache for text shaped in
// style s with context ctx: key set if it holds its widths, else want is
// the key to set once they are in.
func (e *engine) widthSlot(text []byte, s *style.Style, rtl bool, ctx uint8) *widthEntry {
	if e.widths.Cap() == 0 {
		e.widths = pagemem.MakeVec[widthEntry](e.scratch, 1<<widthBits)
	}
	h := uint64(14695981039346656037)
	for _, c := range text {
		h = (h ^ uint64(c)) * 1099511628211
	}
	for _, v := range [...]uint64{uint64(e.face(s)), uint64(s.Face)<<8 | uint64(s.Gen)<<16 | uint64(s.FontBits)<<24 | uint64(ctx)<<32 | uint64(s.MoreFaces[0])<<40 | uint64(s.MoreFaces[1])<<48 | uint64(s.Caps)<<56,
		uint64(s.Weight),
		uint64(math.Float32bits(s.Size)), uint64(math.Float32bits(s.LetterSpacing))<<32 | uint64(math.Float32bits(s.WordSpacing)), uint64(len(text))} {
		h = (h ^ v) * 1099511628211
	}
	for _, c := range []byte(e.fontFeatures(s)) {
		h = (h ^ uint64(c)) * 1099511628211
	}
	h = (h ^ uint64(e.emojiVariant(s))) * 1099511628211
	if rtl {
		h = ^h
	}
	h |= 1
	sl := e.widths.At(int(h * 0x9e3779b97f4a7c15 >> (64 - widthBits)))
	if sl.key != h {
		sl.key, sl.want = 0, h
	}
	return sl
}

// widthEntry is a cached width of text shaped, and of the space before it,
// and, if n is not 0, its glyphs, e.glyphStore[off:off+n].
type widthEntry struct {
	key, want uint64
	w, lead   float32
	off, n    uint32
}

const widthBits = 12

// wordWidth is the width of word item i, it or the variant of it on the
// first line, shaped with the space after it.
func (e *engine) wordWidth(i int, it *item) float32 {
	return e.measureCtx(e.bytes(it.text, it.n), e.style(it.style), e.wordContext(i))
}

// wordContext is the context word item i is shaped in: with the space
// items around it in the same style.
func (e *engine) wordContext(i int) uint8 {
	st := e.items.At(i).style
	var ctx uint8
	if j := e.shapingNeighbor(i, -1); j >= 0 {
		if pv := e.items.At(j); pv.kind == itemSpace && e.sameFont(pv.style, st) {
			ctx |= spaceBefore
		}
	}
	if j := e.shapingNeighbor(i, 1); j >= 0 {
		if nx := e.items.At(j); nx.kind == itemSpace && e.sameFont(nx.style, st) && !e.trailingSpace(j) {
			ctx |= spaceAfter
		}
	}
	return ctx | e.runScript(i)<<ctxScript
}

// trailingSpace reports whether space item j ends its paragraph: it
// collapses, and only ends of inline boxes come after it before the end
// of the block or a forced line break. Blink takes such a space out of
// the text it shapes.
func (e *engine) trailingSpace(j int) bool {
	if !e.style(e.items.At(j).style).WhiteSpace.Collapse() {
		return false
	}
	for k := j + 1; k < e.items.Len(); k++ {
		switch e.items.At(k).kind {
		case itemOpen, itemClose:
		case itemBreak:
			return true
		default:
			return false
		}
	}
	return true
}

// shapingNeighbor is the item before item i, or after it if dir is 1,
// past the ends of inline boxes that Chrome shapes across: those with no
// margin, border or padding on that side, on the alphabetic baseline. It is -1 at the start or end of the run.
func (e *engine) shapingNeighbor(i, dir int) int {
	for j := i + dir; j >= 0 && j < e.items.Len(); j += dir {
		it := e.items.At(j)
		if it.kind != itemOpen && it.kind != itemClose {
			return j
		}
		if e.central {
			// Text set on the central baseline is shaped within each
			// inline box.
			return -1
		}
		s := e.style(it.style)
		side := style.Left
		if (it.kind == itemClose) != s.RTL() {
			side = style.Right
		}
		if s.Margin[side] != 0 || s.Pad[side] != 0 || s.Border[side] != 0 || s.VAlign != style.VBaseline {
			return -1
		}
	}
	return -1
}

// runScript is the script word item i is shaped in if it has none of its
// own: as Chrome's script runs give it, that of the words before it, else
// of those after, looking a few words each way.
func (e *engine) runScript(i int) uint8 {
	it := e.items.At(i)
	if font.ScriptOf(e.bytes(it.text, it.n)) != 0 {
		return 0
	}
	const reach = 16
	for j := i - 1; j >= max(0, i-reach); j-- {
		if p := e.items.At(j); p.kind == itemWord {
			if sc := font.ScriptOf(e.bytes(p.text, p.n)); sc != 0 {
				return sc
			}
		}
	}
	for j := i + 1; j < min(e.items.Len(), i+reach); j++ {
		if p := e.items.At(j); p.kind == itemWord {
			if sc := font.ScriptOf(e.bytes(p.text, p.n)); sc != 0 {
				return sc
			}
		}
	}
	return 0
}

// sameFont reports whether styles a and b shape text alike: Chrome shapes
// the text of neighbouring elements in one run while their fonts match.
func (e *engine) sameFont(a, b pagemem.Ref) bool {
	if a == b {
		return true
	}
	sa, sb := e.style(a), e.style(b)
	if sa.Ext != sb.Ext {
		pa, pb := &sa.X(e.mem).Paint, &sb.X(e.mem).Paint
		if pa.Stretch != pb.Stretch || pa.Variations != pb.Variations || pa.Palette != pb.Palette || sa.FontFeat && sb.FontFeat && e.fontFeatures(sa) != e.fontFeatures(sb) {
			return false
		}
	}
	return e.face(sa) == e.face(sb) && sa.Size == sb.Size && sa.Face == sb.Face && sa.Gen == sb.Gen && sa.MoreFaces == sb.MoreFaces &&
		sa.Weight == sb.Weight && sa.FontBits == sb.FontBits && sa.Caps == sb.Caps && sa.FontFeat == sb.FontFeat &&
		sa.LetterSpacing == sb.LetterSpacing && sa.WordSpacing == sb.WordSpacing
}

// spaceItemWidth is the width of space item i of n spaces in style s: its
// spaces, with the kerning of the last with the word item after it in its
// style, on the first line laid out by fl as its ::first-line has it.
func (e *engine) spaceItemWidth(i int, n uint32, s *style.Style, fl *liner) float32 {
	it := e.items.At(i)
	sw := mul(e.spaceWidth(s), float32(max(n, 1)))
	if j := e.shapingNeighbor(i, 1); j >= 0 {
		if nx := e.items.At(j); nx.kind == itemWord && e.sameFont(nx.style, it.style) {
			text := e.bytes(nx.text, nx.n)
			if fl != nil {
				// On the first line the word is shaped as ::first-line
				// transforms it.
				if t := e.style(fl.firstLine(nx.style)).TextTransform; t != e.style(nx.style).TextTransform && t != style.TransformNone {
					text = e.bytes(e.transform(nx.text, nx.n, t, e.itemPrev(j)))
				}
			}
			ctx := e.wordContext(j)
			e.measureCtx(text, s, ctx)
			sw += e.widthSlot(text, s, rtlText(text), ctx).lead - e.spaceWidth(s)
		}
	}
	return sw
}

// rtlText reports whether text starts, before any letter of a left to
// right script, with one of a right to left one: the direction its bidi
// run has.
func rtlText(text []byte) bool {
	for i := 0; i < len(text); {
		if text[i] < 0x80 {
			if c := text[i] | 0x20; c >= 'a' && c <= 'z' {
				return false
			}
			i++
			continue
		}
		r, n := utf8.DecodeRune(text[i:])
		i += n
		switch bidiClass(r) {
		case bR, bAL:
			return true
		case bL:
			return false
		}
	}
	return false
}

// glyphRun emits glyph commands in color for text with its pen starting at
// (x, baseline), blurred by radius blur. Right to left, text is shaped in
// its logical order, then drawn from its end.
func (e *engine) glyphRun(text []byte, s *style.Style, x, baseline float32, color uint32, blur int, rtl bool, ctx uint8) float32 {
	gs := e.shapeText(text, s, rtl, ctx)
	pen := x
	draw := func(gl *shaped) {
		e.drawGlyph(gl, s, pen, baseline, color, blur)
		pen += gl.adv
	}
	if !rtl {
		for i := range gs {
			draw(&gs[i])
		}
		return pen
	}
	for i := len(gs) - 1; i >= 0; i-- {
		draw(&gs[i])
	}
	return pen
}

// drawGlyph draws glyph gl of style s with its pen at x on baseline.
func (e *engine) drawGlyph(gl *shaped, s *style.Style, x, baseline float32, color uint32, blur int) {
	ox := x + gl.x
	ix, sub := glyphAt(ox, gl.round)
	size, syn := gl.drawSize(s.Size)
	m := e.glyph(int(gl.face), gl.g, size, sub, blur, syn)
	whole := false
	if m.Color && e.fc.Face(int(gl.face)).Layered() {
		ix, sub, whole = wholePixel(ox), 0, true
		k := e.glyphKeyOf(int(gl.face), gl.g, size, sub, blur, syn)
		if e.inShadow {
			m = e.glyphKey(k)
		} else {
			m = e.glyphColor(k, color, e.fontPalette(s, gl.face))
		}
	}
	if m.Color && e.inShadow {
		m = e.glyphKey(font.Silhouette(e.glyphKeyOf(int(gl.face), gl.g, size, sub, blur, syn)))
	}
	if m.W <= 0 {
		return
	}
	kind := CmdGlyph
	switch {
	case m.Color:
		kind = CmdGlyphColor
	case m.LCD:
		kind = CmdGlyphLCD
	}
	iy := baseRow(baseline) + int32(math.Floor(float64(-gl.y)+0.5))
	if e.fillKeys[0] != 0 && blur == 0 {
		e.fillGlyph(ix+int32(m.Left), iy+int32(m.Top), m)
	}
	c := e.list.add(kind, ix+int32(m.Left), iy+int32(m.Top),
		int32(m.W), int32(m.H), color, m.Mask)
	if e.pens.Cap() == 0 {
		e.pens = pagemem.NewVec[glyphPen](e.scratch, 64)
	}
	e.pens.Push(glyphPen{cmd: uint32(c), x: ox, y: baseline, gy: gl.y, face: gl.face, g: gl.g, size: size,
		blur: uint8(blur), syn: uint8(syn), round: gl.round, whole: whole})
}

// wholePixel is the whole pixel a layered color glyph at x is drawn at,
// as Skia places one whatever its subpixel position.
func wholePixel(x float32) int32 { return int32(math.Floor(float64(x) + 0.5/font.SubpixelSteps)) }

// snapTextRuns moves the fragments of a line as Chrome places inline
// items, in 64ths of a pixel: a run of a text's words and spaces, each
// text its own, is as wide as its glyphs rounded up to a 64th, and what
// follows starts there.
// It returns how much that widens the line past its last fragment.
func (e *engine) snapTextRuns(frags []frag) float32 {
	if e.fragOrder.Cap() == 0 {
		e.fragOrder = pagemem.NewVec[int32](e.scratch, 64)
	}
	e.fragOrder.Truncate(0)
	for i := range frags {
		e.fragOrder.Push(int32(i))
	}
	order := e.fragOrder.Slice()
	// An inline box's end with no width goes before the text at its x,
	// which a reordered line may have put after it.
	edge := func(f *frag) bool { return (f.kind == itemOpen || f.kind == itemClose) && f.w == 0 }
	slices.SortStableFunc(order, func(a, b int32) int {
		fa, fb := &frags[a], &frags[b]
		if c := cmp.Compare(fa.x, fb.x); c != 0 {
			return c
		}
		switch {
		case edge(fa) && fb.w > 0:
			return -1
		case edge(fb) && fa.w > 0:
			return 1
		}
		return cmp.Compare(fa.vis, fb.vis)
	})
	var shift float32
	run, last := -1, -1
	end := func() {
		if run >= 0 {
			w := frags[last].x + frags[last].w - frags[run].x
			shift += ceil64(w) - w
			run = -1
		}
	}
	// A text's first frag starts a new item: at an odd level the frags
	// before it are to its right.
	starts := func(f *frag) bool { return e.items.At(int(f.src)).first }
	for _, k := range order {
		f := &frags[k]
		text := f.kind == itemWord || f.kind == itemSpace
		if run >= 0 && (!text || f.style != frags[run].style || f.level != frags[run].level ||
			f.level&1 == 0 && starts(f) || f.level&1 != 0 && starts(&frags[last])) {
			end()
		}
		f.x += shift
		if text {
			if run < 0 {
				run = int(k)
			}
			last = int(k)
		}
	}
	if run < 0 {
		return 0
	}
	before := shift
	end()
	return shift - before
}

// glyphAt is the whole pixel and subpixel step a glyph with its origin at
// x is drawn at: Skia rounds the position to the nearest step, and Chrome
// places a fallback font's glyphs at whole pixels.
func glyphAt(x float32, round bool) (ix int32, sub int) {
	if round {
		return int32(math.Floor(float64(x) + 0.5)), 0
	}
	p := x + 0.5/font.SubpixelSteps
	f := math.Floor(float64(p))
	return int32(f), int((p - float32(f)) * font.SubpixelSteps)
}

// glyphPen is a glyph command drawn with its origin at x on baseline y,
// raised gy, in the coordinates it was laid out in. lowered is set once
// it is drawn under its box's transform.
type glyphPen struct {
	cmd     uint32
	x, y    float32 // the origin and baseline
	gy      float32
	lowered bool
	face    int32
	size    float32
	g       uint16
	blur    uint8
	syn     uint8
	round   bool
	whole   bool // a layered color glyph, drawn at a whole pixel
}

// baseRow is the pixel row a glyph's baseline at y is drawn on: Skia
// rounds a horizontal run's vertical position.
func baseRow(y float32) int32 { return int32(math.Floor(float64(y) + 0.5)) }

// repen moves the glyphs among commands [c0, c1) dx right and dy down,
// under a whole pixel each: Chrome paints a box's content at its
// fractional position, its glyphs on their own subpixel steps and rows.
func (e *engine) repen(c0, c1 int, dx, dy float32) { e.repenFrom(c0, c1, dx, dy, c0, false) }

// moveBy moves commands [c0, c1) dx right and dy down: by whole pixels,
// then their glyphs and the boxes recorded for the mouse by the fraction
// of one left, so that a box layout places keeps its fractional position,
// as getBoundingClientRect finds it in Chrome.
func (e *engine) moveBy(c0, c1 int, dx, dy float32) {
	ix, iy := snap(dx), snap(dy)
	e.list.translate(c0, c1, ix, iy)
	e.repenFrom(c0, c1, dx-float32(ix), dy-float32(iy), c0, true)
}

// repenFrom is repen, the turned boxes in it, from command from on,
// moving their content as they turn it, and if hits, the boxes recorded
// for the mouse with it.
func (e *engine) repenFrom(c0, c1 int, dx, dy float32, from int, hits bool) {
	if dx == 0 && dy == 0 {
		return
	}
	if t, ok := e.turnIn(from, c1); ok {
		e.repenFrom(c0, int(t.c0), dx, dy, c0, hits)
		tx, ty := unturn(t.turn, dx, dy)
		e.repenFrom(int(t.c0), int(t.c1), tx, ty, int(t.c0)+1, hits)
		e.repenFrom(int(t.c1), c1, dx, dy, int(t.c1), hits)
		return
	}
	if hits {
		e.repenHits(c0, c1, dx, dy)
	}
	e.moveRounds(c0, c1, dx)
	e.repenIcons(c0, c1, dx, dy)
	e.repenSnaps(c0, c1, dx, dy)
	if e.bars.Len() > 0 {
		e.repenBars(c0, c1, dx, dy)
	}
	e.repenBoxes(c0, c1, dx, dy)
	if e.imagePens.Len() > 0 {
		e.repenImages(c0, c1, dx, dy)
	}
	e.repenPersp(c0, c1, dx, dy)
	e.repenMarks(c0, c1, dx, dy)
	if e.pens.Len() == 0 {
		return
	}
	ps := e.pens.Slice()
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p glyphPen, c uint32) int { return cmp.Compare(p.cmd, c) })
	// The composited boxes that begin in the move, by where they begin,
	// and the end of the furthest reaching of those begun before a glyph.
	flats := e.flats.Slice()
	f, _ := slices.BinarySearchFunc(flats, uint32(c0), func(r [2]uint32, c uint32) int { return cmp.Compare(r[0], c) })
	var flat uint32
	for ; i < len(ps) && ps[i].cmd < uint32(c1); i++ {
		p := &ps[i]
		for ; f < len(flats) && flats[f][0] <= p.cmd; f++ {
			flat = max(flat, flats[f][1])
		}
		if p.cmd < flat {
			continue
		}
		ix0, sub0 := glyphAt(p.x, p.round)
		ix1, sub1 := glyphAt(p.x+dx, p.round)
		if p.whole {
			ix0, sub0 = wholePixel(p.x), 0
			ix1, sub1 = wholePixel(p.x+dx), 0
		}
		iy0, iy1 := baseRow(p.y), baseRow(p.y+dy)
		p.x, p.y = p.x+dx, p.y+dy
		c := e.list.Cmds.At(int(p.cmd))
		c.Y += iy1 - iy0
		if ix0 == ix1 && sub0 == sub1 {
			continue
		}
		if p.whole {
			c.X += ix1 - ix0
			continue
		}
		m0 := e.glyph(int(p.face), p.g, p.size, sub0, int(p.blur), int(p.syn))
		m := e.glyph(int(p.face), p.g, p.size, sub1, int(p.blur), int(p.syn))
		c.X += ix1 + int32(m.Left) - ix0 - int32(m0.Left)
		c.W, c.H, c.Mask = int32(m.W), int32(m.H), m.Mask
		c.Y += int32(m.Top) - int32(m0.Top)
	}
}
