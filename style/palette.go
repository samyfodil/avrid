package style

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

// Font palettes: font-palette's computed value, kept as Blink's
// FontPalette keeps it, and the @font-palette-values rules it names,
// resolved for a web font's face as Blink resolves them
// (CSSFontSelector::GetFontData, PaletteInterpolation,
// FontCustomPlatformData::GetFontPlatformData).

// A palette node's kinds, as Blink's FontPalette::KeywordPaletteName.
const (
	paletteNormal = iota
	paletteLight
	paletteDark
	paletteCustom
	paletteMix
)

// The interpolation spaces palette-mix() is written with, as Blink
// writes them back.
var mixSpaceNames = [...]string{"srgb", "display-p3", "a98-rgb", "prophoto-rgb", "rec2020", "srgb-linear",
	"xyz-d65", "xyz-d50", "oklab", "lab", "oklch", "lch", "hsl", "hwb"}

// maxPaletteDepth is how deep palette-mix() nests.
const maxPaletteDepth = 8

// A computed font-palette is, at its Paint.Palette ref, a uint32 length
// then a node: its kind byte; for a custom palette a uint16 length and
// its dashed identifier; for palette-mix() its interpolation space, hue
// method and space name bytes, its two percentages as float32 (as
// given, for serializing), its mix amount and alpha multiplier as
// float64, and its two palettes. 0 is normal.

// fontPalette reads font-palette: normal, light, dark, a dashed
// identifier, or palette-mix().
func (a *applier) fontPalette(l *lengths, r *reader) bool {
	var buf [512]byte
	b, ok := l.paletteNode(r, buf[:0], 0)
	if !ok || !r.done() {
		return false
	}
	if b[0] == paletteNormal {
		if a.x.Paint.Palette != 0 {
			a.ext().Paint.Palette = 0
		}
		return true
	}
	if a.arena == nil {
		return true
	}
	size := 4 + uint32(len(b))
	ref := a.alloc(size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(len(b)))
	copy(m.Slice(ref+4, uint32(len(b))), b)
	if ref = a.kept(ref, size); a.x.Paint.Palette != ref {
		a.ext().Paint.Palette = ref
	}
	return true
}

// paletteNode appends to b the node of the palette next in r, as
// Blink's StyleBuilderConverter converts it: a palette-mix() whose
// percentages are both 0 is normal.
func (l *lengths) paletteNode(r *reader, b []byte, depth int) ([]byte, bool) {
	switch {
	case r.keyword("normal"):
		return append(b, paletteNormal), true
	case r.keyword("light"):
		return append(b, paletteLight), true
	case r.keyword("dark"):
		return append(b, paletteDark), true
	}
	t := r.peek()
	if t == nil {
		return b, false
	}
	if t.Kind == css.Ident {
		name := r.text(t)
		if len(name) < 2 || name[0] != '-' || name[1] != '-' || len(name) > 1<<15 {
			return b, false
		}
		r.i++
		b = append(b, paletteCustom)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
		return append(b, name...), true
	}
	name, args, ok := r.function()
	if !ok || !equalFold(name, "palette-mix") || depth >= maxPaletteDepth {
		return b, false
	}
	if !args.keyword("in") {
		return b, false
	}
	sp := args.peek()
	if sp == nil || sp.Kind != css.Ident {
		return b, false
	}
	spName := strings.ToLower(string(args.text(sp)))
	if spName == "xyz" {
		spName = "xyz-d65"
	}
	space, hue, ok := interpolationMethod(&args)
	if !ok {
		return b, false
	}
	var code uint8
	for i, n := range mixSpaceNames {
		if n == spName {
			code = uint8(i)
		}
	}
	head := len(b)
	b = append(b, paletteMix, space, hue, code)
	b = append(b, make([]byte, 24)...)
	var pcts [2]float64
	for k := range 2 {
		if !args.comma() {
			return b, false
		}
		pct, ok := mixPct(l, &args)
		if !ok {
			return b, false
		}
		if b, ok = l.paletteNode(&args, b, depth+1); !ok {
			return b, false
		}
		if pct < 0 {
			if pct, ok = mixPct(l, &args); !ok {
				return b, false
			}
		}
		pcts[k] = pct
	}
	if !args.done() || pcts[0] == 0 && pcts[1] == 0 {
		return b, false
	}
	p1, p2 := pcts[0], pcts[1]
	given1, given2 := p1 >= 0, p2 >= 0
	switch {
	case !given1 && !given2:
		p1, p2 = 50, 50
	case !given1:
		p1 = 100 - p2
	case !given2:
		p2 = 100 - p1
	}
	q1, q2 := p1/100, p2/100
	if q1 == 0 && q2 == 0 {
		return append(b[:head], paletteNormal), true
	}
	alphaMul, sum := 1.0, q1+q2
	q2 /= sum
	if sum <= 1 {
		alphaMul = sum
	}
	h := b[head+4:]
	binary.LittleEndian.PutUint32(h, math.Float32bits(float32(p1)))
	binary.LittleEndian.PutUint32(h[4:], math.Float32bits(float32(p2)))
	binary.LittleEndian.PutUint64(h[8:], math.Float64bits(q2))
	binary.LittleEndian.PutUint64(h[16:], math.Float64bits(alphaMul))
	return b, true
}

// palNode is a palette node read back, or resolved: for a custom
// palette, whether a rule matched it, and that rule's base palette and
// overrides.
type palNode struct {
	kind        uint8
	name        []byte
	matched     bool
	base        paletteBase
	ov          []paletteColor
	space, hue  uint8
	code        uint8
	p1, p2      float32
	t, alphaMul float64
	start, end  *palNode
}

// paletteBase is a base-palette descriptor's value: none, light, dark or
// an index.
type paletteBase struct {
	kind  uint8 // paletteNormal for none, paletteLight, paletteDark, or paletteCustom for index
	index int
}

// paletteColor is an override-colors entry: the palette entry, the
// color as Blink keeps it and its alpha, and its sRGB bytes, RGBA.
type paletteColor struct {
	index uint16
	src   srcColor
	alpha float32
	rgba  [4]uint8
}

// readNode reads the node at b, returning what follows it.
func readNode(b []byte) (*palNode, []byte, bool) {
	if len(b) == 0 {
		return nil, b, false
	}
	n := &palNode{kind: b[0]}
	b = b[1:]
	switch n.kind {
	case paletteNormal, paletteLight, paletteDark:
		return n, b, true
	case paletteCustom:
		if len(b) < 2 {
			return nil, b, false
		}
		k := int(binary.LittleEndian.Uint16(b))
		if len(b) < 2+k {
			return nil, b, false
		}
		n.name, b = b[2:2+k], b[2+k:]
		return n, b, true
	case paletteMix:
		if len(b) < 27 {
			return nil, b, false
		}
		n.space, n.hue, n.code = b[0], b[1], b[2]
		h := b[3:]
		n.p1 = math.Float32frombits(binary.LittleEndian.Uint32(h))
		n.p2 = math.Float32frombits(binary.LittleEndian.Uint32(h[4:]))
		n.t = math.Float64frombits(binary.LittleEndian.Uint64(h[8:]))
		n.alphaMul = math.Float64frombits(binary.LittleEndian.Uint64(h[16:]))
		var ok bool
		if n.start, b, ok = readNode(b[27:]); !ok {
			return nil, b, false
		}
		if n.end, b, ok = readNode(b); !ok {
			return nil, b, false
		}
		return n, b, true
	}
	return nil, b, false
}

// paletteAt is the computed font-palette at ref, nil for normal.
func paletteAt(m *pagemem.Memory, ref pagemem.Ref) *palNode {
	if ref == 0 {
		return nil
	}
	n, _, ok := readNode(m.Slice(ref+4, m.U32(ref)))
	if !ok {
		return nil
	}
	return n
}

// FontPaletteText is the computed font-palette at ref as
// getComputedStyle writes it.
func FontPaletteText(m *pagemem.Memory, ref pagemem.Ref) string {
	n := paletteAt(m, ref)
	if n == nil {
		return "normal"
	}
	return n.text()
}

func (n *palNode) text() string {
	switch n.kind {
	case paletteLight:
		return "light"
	case paletteDark:
		return "dark"
	case paletteCustom:
		return serializeIdent(n.name)
	case paletteMix:
	default:
		return "normal"
	}
	s, e := n.start.text(), n.end.text()
	if s == e {
		return s
	}
	var w strings.Builder
	w.WriteString("palette-mix(in ")
	w.WriteString(mixSpaceNames[min(int(n.code), len(mixSpaceNames)-1)])
	if n.space == SpaceLch || n.space == SpaceOklch || n.space == SpaceHSL || n.space == SpaceHWB {
		switch n.hue {
		case HueLonger:
			w.WriteString(" longer hue")
		case HueIncreasing:
			w.WriteString(" increasing hue")
		case HueDecreasing:
			w.WriteString(" decreasing hue")
		}
	}
	w.WriteString(", ")
	w.WriteString(s)
	switch {
	case n.p1 == 50 && n.p2 == 50:
		w.WriteString(", " + e)
	case n.p1+n.p2 == 100:
		w.WriteString(" " + num(float64(n.p1)) + "%, " + e)
	default:
		w.WriteString(" " + num(float64(n.p1)) + "%, " + e + " " + num(float64(n.p2)) + "%")
	}
	w.WriteByte(')')
	return w.String()
}

// serializeIdent is an identifier as CSS writes it back.
func serializeIdent(b []byte) string {
	var w strings.Builder
	for i, c := range b {
		switch {
		case c == 0:
			w.WriteString("\uFFFD")
		case c < 0x20 || c == 0x7f:
			w.WriteString("\\" + strconv.FormatInt(int64(c), 16) + " ")
		case c >= 0x80 || c == '-' || c == '_' || '0' <= c && c <= '9' && i >= 2 || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
			w.WriteByte(c)
		default:
			w.WriteByte('\\')
			w.WriteByte(c)
		}
	}
	return w.String()
}

// Palettes are a page's @font-palette-values rules, read for resolving
// font-palette for its web fonts' faces.
type Palettes struct {
	rules []paletteRule
	fams  [][]byte
}

// paletteRule is an @font-palette-values rule for one family: its name,
// the family, case folded, and its descriptors.
type paletteRule struct {
	name   []byte
	family []byte
	base   paletteBase
	ov     []paletteColor
}

// Read reads the @font-palette-values rules of sheet sh, for web font
// families fams. It reports whether there were any.
func (ps *Palettes) Read(sh *css.Sheet, fams []Family) bool {
	ps.rules = ps.rules[:0]
	ps.fams = ps.fams[:0]
	if sh == nil || sh.Palettes.Len() == 0 {
		return false
	}
	for _, f := range fams {
		ps.fams = append(ps.fams, f.Name)
	}
	for i := range sh.Palettes.Len() {
		pv := sh.Palettes.At(i)
		name := css.Text(sh.Mem, &sh.Tokens(pv.Name)[0])
		var families [][]byte
		var base paletteBase
		var ov []paletteColor
		for j := pv.From; j < pv.To; j++ {
			d := sh.PaletteDecls.At(int(j))
			switch d.Desc {
			case css.PaletteFamily:
				if f, ok := paletteFamilies(sh, d.V); ok {
					families = f
				}
			case css.PaletteBase:
				if b, ok := paletteBaseOf(sh, d.V); ok {
					base = b
				}
			case css.PaletteOverride:
				if o, ok := paletteOverrides(sh, d.V); ok {
					ov = o
				}
			}
		}
		for _, f := range families {
			ps.rules = append(ps.rules, paletteRule{name: bytes.Clone(name), family: f, base: base, ov: ov})
		}
	}
	return len(ps.rules) > 0
}

// paletteFamilies reads a font-family descriptor of family names, none
// generic, each case folded.
func paletteFamilies(sh *css.Sheet, v css.Value) ([][]byte, bool) {
	if v.N == 0 {
		return nil, false
	}
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	var out [][]byte
	for {
		t := r.peek()
		if t == nil {
			return nil, false
		}
		var name []byte
		switch t.Kind {
		case css.String:
			name = bytes.Clone(r.text(t))
			r.i++
		case css.Ident:
			words := 0
			for {
				t := r.peek()
				if t == nil || t.Kind != css.Ident {
					break
				}
				w := r.text(t)
				if words == 0 && genericFamily(w) {
					return nil, false
				}
				if words > 0 {
					name = append(name, ' ')
				}
				name = append(name, w...)
				words++
				r.i++
			}
			if words == 1 && wideKeyword(name) {
				return nil, false
			}
		default:
			return nil, false
		}
		out = append(out, bytes.ToLower(name))
		if r.done() {
			return out, true
		}
		if !r.comma() {
			return nil, false
		}
	}
}

// wideKeyword reports whether w is a CSS-wide keyword or default, which
// a family name of one identifier can't be.
func wideKeyword(w []byte) bool {
	for _, k := range [...]string{"initial", "inherit", "unset", "default", "revert", "revert-layer"} {
		if equalFold(w, k) {
			return true
		}
	}
	return false
}

// paletteBaseOf reads a base-palette descriptor: light, dark or an
// integer from 0.
func paletteBaseOf(sh *css.Sheet, v css.Value) (paletteBase, bool) {
	if v.N == 0 {
		return paletteBase{}, false
	}
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	switch {
	case r.keyword("light"):
		return paletteBase{kind: paletteLight}, r.done()
	case r.keyword("dark"):
		return paletteBase{kind: paletteDark}, r.done()
	}
	l := lengths{}
	i, ok := l.paletteInt(&r)
	if !ok || !r.done() {
		return paletteBase{}, false
	}
	return paletteBase{kind: paletteCustom, index: i}, true
}

// paletteInt reads an integer from 0, or a calc() of one.
func (l *lengths) paletteInt(r *reader) (int, bool) {
	if i, ok := r.integer(); ok {
		return i, i >= 0
	}
	t := r.peek()
	if t == nil || t.Kind != css.Function {
		return 0, false
	}
	v, ok := l.number(r)
	if !ok || v < 0 || v != math.Round(v) {
		return 0, false
	}
	return int(min(v, math.MaxInt32)), true
}

// paletteOverrides reads an override-colors descriptor: entries and
// absolute colors, comma separated.
func paletteOverrides(sh *css.Sheet, v css.Value) ([]paletteColor, bool) {
	if v.N == 0 {
		return nil, false
	}
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	var out []paletteColor
	for {
		l := lengths{}
		i, ok := l.paletteInt(&r)
		if !ok {
			return nil, false
		}
		l.exact = exactColor{}
		c, current, ok := l.color(&r)
		if !ok || current {
			return nil, false
		}
		pc := paletteColor{index: uint16(min(i, math.MaxUint16))}
		pc.src = srcColor{SpaceSRGB, vec3{float32(float64(c&0xff) / 255), float32(float64(c>>8&0xff) / 255), float32(float64(c>>16&0xff) / 255)}}
		pc.alpha = float32(float64(c>>24) / 255)
		switch ex := l.exact; {
		case ex.src.space != 0:
			pc.src, pc.alpha = ex.src, float32(ex.v[3]/255)
		case ex.set:
			pc.src.p, pc.alpha = vec3{float32(ex.v[0] / 255), float32(ex.v[1] / 255), float32(ex.v[2] / 255)}, float32(ex.v[3]/255)
		}
		pc.rgba = paletteEntry{pc.src, pc.alpha}.bytes()
		out = append(out, pc)
		if r.done() {
			return out, true
		}
		if !r.comma() {
			return nil, false
		}
	}
}

// rule is the last rule named name for family fam (an index in the
// families Read was given), nil if none.
func (ps *Palettes) rule(name []byte, fam int) *paletteRule {
	if fam < 0 || fam >= len(ps.fams) {
		return nil
	}
	f := ps.fams[fam]
	for i := len(ps.rules) - 1; i >= 0; i-- {
		r := &ps.rules[i]
		if bytes.Equal(r.name, name) && bytes.Equal(r.family, f) {
			return r
		}
	}
	return nil
}

// FontPalette is the palette the computed font-palette at ref paints the
// face f of web font family fam (an index in the families Read was
// given) in, as Blink resolves it into the SkFontArguments::Palette of
// the face's typeface: its base palette and its overrides, appended to
// ov. ok is false where the face keeps its own first palette.
func (ps *Palettes) FontPalette(m *pagemem.Memory, ref pagemem.Ref, fam int, f *font.Font, ov []font.PaletteOverride) (base int, out []font.PaletteOverride, ok bool) {
	n := paletteAt(m, ref)
	if n == nil || f == nil {
		return 0, ov, false
	}
	switch n.kind {
	case paletteNormal:
		return 0, ov, false
	case paletteLight, paletteDark:
		i, ok := f.ThemedPalette(n.kind == paletteDark)
		return i, ov, ok
	case paletteCustom:
		r := ps.rule(n.name, fam)
		if r == nil {
			return 0, ov, true
		}
		switch r.base.kind {
		case paletteLight, paletteDark:
			i, ok := f.ThemedPalette(r.base.kind == paletteDark)
			if !ok {
				return 0, ov, false
			}
			base = i
		case paletteCustom:
			base = int(uint16(r.base.index))
		}
		for _, c := range r.ov {
			ov = append(ov, font.PaletteOverride{Index: c.index, Color: c.rgba})
		}
		return base, ov, true
	}
	n = ps.resolve(n, fam)
	if n.kind != paletteMix {
		if n.kind == paletteCustom && !n.matched {
			return 0, ov, true
		}
		return ps.resolved(n, f, ov)
	}
	cols := ps.colors(n, f)
	for i, c := range cols {
		ov = append(ov, font.PaletteOverride{Index: uint16(i), Color: c.bytes()})
	}
	return 0, ov, true
}

// resolved is FontPalette of node n, resolved and not a mix.
func (ps *Palettes) resolved(n *palNode, f *font.Font, ov []font.PaletteOverride) (int, []font.PaletteOverride, bool) {
	switch n.kind {
	case paletteLight, paletteDark:
		i, ok := f.ThemedPalette(n.kind == paletteDark)
		return i, ov, ok
	case paletteCustom:
		base := 0
		switch n.base.kind {
		case paletteLight, paletteDark:
			i, ok := f.ThemedPalette(n.base.kind == paletteDark)
			if !ok {
				return 0, ov, false
			}
			base = i
		case paletteCustom:
			base = int(uint16(n.base.index))
		}
		for _, c := range n.ov {
			ov = append(ov, font.PaletteOverride{Index: c.index, Color: c.rgba})
		}
		return base, ov, true
	}
	return 0, ov, false
}

// resolve is ResolveInterpolableFontPalette: n with its custom palettes
// looked up for family fam (normal where none matches), and a mix of
// two equal palettes the one.
func (ps *Palettes) resolve(n *palNode, fam int) *palNode {
	switch n.kind {
	case paletteCustom:
		r := ps.rule(n.name, fam)
		if r == nil {
			return &palNode{kind: paletteNormal}
		}
		return &palNode{kind: paletteCustom, name: n.name, matched: true, base: r.base, ov: r.ov}
	case paletteMix:
		s, e := ps.resolve(n.start, fam), ps.resolve(n.end, fam)
		if s.equal(e) {
			return s
		}
		c := *n
		c.start, c.end = s, e
		return &c
	}
	return n
}

// equal is FontPalette's ==.
func (n *palNode) equal(o *palNode) bool {
	if (n.kind == paletteMix) != (o.kind == paletteMix) {
		return false
	}
	if n.kind == paletteMix {
		return n.start.equal(o.start) && n.end.equal(o.end) && n.p1 == o.p1 && n.p2 == o.p2 &&
			n.t == o.t && n.alphaMul == o.alphaMul && n.space == o.space && n.hue == o.hue
	}
	if n.kind != o.kind || !bytes.Equal(n.name, o.name) || n.matched != o.matched || n.base != o.base || len(n.ov) != len(o.ov) {
		return false
	}
	for i := range n.ov {
		a, b := n.ov[i], o.ov[i]
		if a.index != b.index || a.src != b.src || a.alpha != b.alpha {
			return false
		}
	}
	return true
}

// paletteEntry is a palette entry's color as Blink's Color keeps it.
type paletteEntry struct {
	src   srcColor
	alpha float32
}

// bytes is c as Color::toSkColor4f().toSkColor() makes it.
func (c paletteEntry) bytes() [4]uint8 {
	rgb := c.src.toSRGB()
	b := func(v float32) uint8 { return uint8(float32(max(0, min(v, 1))*255) + 0.5) }
	return [4]uint8{b(rgb[0]), b(rgb[1]), b(rgb[2]), b(c.alpha)}
}

// colors is ComputeInterpolableFontPalette: the colors of every entry of
// resolved palette n of face f.
func (ps *Palettes) colors(n *palNode, f *font.Font) []paletteEntry {
	if n.kind != paletteMix {
		idx := 0
		switch n.kind {
		case paletteLight, paletteDark:
			idx, _ = f.ThemedPalette(n.kind == paletteDark)
		case paletteCustom:
			switch n.base.kind {
			case paletteLight, paletteDark:
				idx, _ = f.ThemedPalette(n.base.kind == paletteDark)
			case paletteCustom:
				idx = int(uint16(n.base.index))
			}
		}
		cpal := f.PaletteColors(idx, nil)
		over := true
		if len(cpal) == 0 {
			cpal, over = f.PaletteColors(0, nil), false
		}
		out := make([]paletteEntry, len(cpal))
		for i, c := range cpal {
			out[i] = paletteEntry{srcColor{SpaceSRGB, vec3{float32(float64(c[0]) / 255), float32(float64(c[1]) / 255), float32(float64(c[2]) / 255)}}, float32(float64(c[3]) / 255)}
		}
		if over && n.kind == paletteCustom {
			for _, o := range n.ov {
				if int(o.index) < len(out) {
					out[o.index] = paletteEntry{o.src, o.alpha}
				}
			}
		}
		return out
	}
	s, e := ps.colors(n.start, f), ps.colors(n.end, f)
	out := s[:min(len(s), len(e))]
	for i := range out {
		_, a, src := mixColors(n.space, n.hue, s[i].src, s[i].alpha, e[i].src, e[i].alpha, float32(n.t), n.alphaMul)
		out[i] = paletteEntry{src, a}
	}
	return out
}
