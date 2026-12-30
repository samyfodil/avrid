package pdf

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/font"
)

// An apGen makes appearances: those of a page's annotations that have
// none, and those of form fields the form filler changes.
type apGen struct {
	d     *Document
	fc    *font.Cache
	fonts map[Ref]*pdfFont
	vt    map[vtKey]*vtFont
	helv  bool // the stand-in font is used
	helvF *pdfFont
}

type vtKey struct {
	ref  Ref
	name Name
}

func newAPGen(d *Document, fc *font.Cache) *apGen {
	return &apGen{d: d, fc: fc, fonts: map[Ref]*pdfFont{}, vt: map[vtKey]*vtFont{}}
}

// helvetica is the font PDFium falls back to for text it lays out
// (CFX_Font::kDefaultAnsiFontName, WinAnsi encoded), and helvRef the
// object its pages' renderers load it as.
var (
	helvetica = Dict{"Type": Name("Font"), "Subtype": Name("Type1"), "BaseFont": Name("Helvetica"), "Encoding": Name("WinAnsiEncoding")}
	helvRef   = Ref{Num: -1}
)

// maxAPBytes bounds the content of one appearance made.
const maxAPBytes = 1 << 18

// apWriter writes a content stream as PDFium writes those it makes:
// numbers as WriteFloat does, and colors and font sizes as a C++ stream
// does, to six significant digits (GetFillColorAppStream,
// GetFontSetString; a markup annotation's colors drawn as Chrome 143
// draws them show it writes those so too).
type apWriter struct{ b []byte }

func (w *apWriter) num(vs ...float64) {
	for _, v := range vs {
		w.b = appendNum(w.b, v)
		w.b = append(w.b, ' ')
	}
}

// streamNum writes v as a C++ stream does, unless that takes an exponent.
func (w *apWriter) streamNum(v float64) {
	n := len(w.b)
	w.b = strconv.AppendFloat(w.b, float64(float32(v)), 'g', 6, 64)
	if bytes.IndexByte(w.b[n:], 'e') >= 0 {
		w.b = appendNum(w.b[:n], v)
	}
	w.b = append(w.b, ' ')
}

func (w *apWriter) raw(s string) { w.b = append(w.b, s...) }

func (w *apWriter) op(s string) {
	w.b = append(w.b, s...)
	w.b = append(w.b, '\n')
}

func (w *apWriter) name(n Name) {
	w.b = append(w.b, '/')
	w.b = appendName(w.b, n)
	w.b = append(w.b, ' ')
}

// color sets color c, nil for none, to fill or stroke with, as
// GenerateColorAP and GetFillColorAppStream write it; it is whether it
// set one.
func (w *apWriter) color(c []float64, stroke bool) bool {
	ops := [5]string{1: "g", 3: "rg", 4: "k"}
	if len(c) >= len(ops) || ops[len(c)] == "" {
		return false
	}
	for _, v := range c {
		w.streamNum(v)
	}
	op := ops[len(c)]
	if stroke {
		op = strings.ToUpper(op)
	}
	w.op(op)
	return true
}

func (w *apWriter) rect(r rect) {
	w.num(r.x0, r.y0, r.x1-r.x0, r.y1-r.y0)
	w.op("re")
}

func (w *apWriter) point(x, y float64, op string) {
	w.num(x, y)
	w.op(op)
}

// colorOf is color array o's components (CFXColorFromArray), nil for
// transparent, and whether there is an array.
func (d *Document) colorOf(o Object) ([]float64, bool) {
	a, ok := d.resolve(o).(Array)
	if !ok {
		return nil, false
	}
	if n := len(a); n != 1 && n != 3 && n != 4 {
		return nil, true
	}
	return d.nums(a), true
}

// colorOr is the color of array o, else def.
func (d *Document) colorOr(o Object, def []float64) []float64 {
	if c, ok := d.colorOf(o); ok {
		return c
	}
	return def
}

var (
	black  = []float64{0, 0, 0}
	yellow = []float64{1, 1, 0}
)

// numOr is o as a number, else def.
func (d *Document) numOr(o Object, def float64) float64 {
	if v, ok := num(d.resolve(o)); ok {
		return v
	}
	return def
}

// rawRect is the rectangle of array o as written, not normalized
// (CPDF_Array::GetRect).
func (d *Document) rawRect(o Object) rect {
	a, _ := d.resolve(o).(Array)
	if len(a) != 4 {
		return rect{}
	}
	v := d.nums(a)
	return rect{v[0], v[1], v[2], v[3]}
}

func (r rect) norm() rect {
	return rect{min(r.x0, r.x1), min(r.y0, r.y1), max(r.x0, r.x1), max(r.y0, r.y1)}
}

func (r rect) inset(dx, dy float64) rect { return rect{r.x0 + dx, r.y0 + dy, r.x1 - dx, r.y1 - dy} }

// stream is the form of content w, of box bbox and resources res, to
// draw fitted to rc.
func (g *apGen) stream(w *apWriter, bbox, rc rect, m []float64, res Dict) *genAP {
	if len(w.b) > maxAPBytes {
		return nil
	}
	dict := Dict{"Type": Name("XObject"), "Subtype": Name("Form"), "FormType": int64(1),
		"BBox": Array{bbox.x0, bbox.y0, bbox.x1, bbox.y1}, "Resources": res}
	if m != nil {
		dict["Matrix"] = Array{m[0], m[1], m[2], m[3], m[4], m[5]}
	}
	return &genAP{s: &Stream{Dict: dict, Raw: w.b}, rect: rc}
}

// extGState is the resources of a made appearance: graphics state GS,
// the annotation's opacity in blend mode bm (GenerateExtGStateDict).
func (d *Document) extGState(a Dict, bm Name) Dict {
	ca := d.numOr(a["CA"], 1)
	return Dict{"ExtGState": Dict{"GS": Dict{"Type": Name("ExtGState"), "CA": ca, "ca": ca, "AIS": false, "BM": bm}}}
}

// borderWidth is an annotation's border width (§12.5.4), 1 if it gives
// none (GetBorderWidth).
func (d *Document) borderWidth(a Dict) float64 {
	bs, _ := d.resolve(a["BS"]).(Dict)
	if v, ok := num(d.resolve(bs["W"])); ok {
		return v
	}
	if b, _ := d.resolve(a["Border"]).(Array); len(b) > 2 {
		v, _ := num(d.resolve(b[2]))
		return v
	}
	return 1
}

// dash writes an annotation's dash pattern, at most ten long
// (GetDashPatternString).
func (d *Document) dash(w *apWriter, a Dict) {
	var da Array
	bs, _ := d.resolve(a["BS"]).(Dict)
	if s, _ := d.resolve(bs["S"]).(Name); s == "D" {
		da, _ = d.resolve(bs["D"]).(Array)
	} else if b, _ := d.resolve(a["Border"]).(Array); len(b) == 4 {
		da, _ = d.resolve(b[3]).(Array)
	}
	if len(da) == 0 {
		return
	}
	w.b = append(w.b, '[')
	w.num(d.nums(da[:min(len(da), 10)])...)
	w.b = append(w.b, "] 0 "...)
	w.op("d")
}

// quads is a text markup annotation's quadrilaterals, as the rectangles
// of their second and third points (CPDF_Annot::RectFromQuadPoints,
// normalized), and their bounds.
func (d *Document) quads(a Dict) ([]rect, rect, bool) {
	qp := d.nums(a["QuadPoints"])
	n := min(len(qp)/8, maxAnnots)
	if n == 0 {
		return nil, rect{}, false
	}
	rs := make([]rect, n)
	var all rect
	for i := range rs {
		q := qp[8*i:]
		rs[i] = rect{q[4], q[5], q[2], q[3]}.norm()
		if i == 0 {
			all = rs[i]
		} else {
			all = rect{min(all.x0, rs[i].x0), min(all.y0, rs[i].y0), max(all.x1, rs[i].x1), max(all.y1, rs[i].y1)}
		}
	}
	return rs, all, true
}

// markup is the appearance PDFium's CPDF_GenerateAP::GenerateAnnotAP
// makes for markup annotation a of subtype sub when it has no normal
// appearance, or nil. Popups get none, as PDFium makes its own closed.
func (g *apGen) markup(a Dict, sub Name) *genAP {
	d := g.d
	if ap, _ := d.resolve(a["AP"]).(Dict); ap != nil {
		switch d.resolve(ap["N"]).(type) {
		case Dict, *Stream:
			return nil
		}
	}
	w := &apWriter{}
	w.name("GS")
	w.op("gs")
	switch sub {
	case "Square", "Circle":
		return g.shape(w, a, sub == "Circle")
	case "Highlight", "Underline", "Squiggly", "StrikeOut":
		return g.textMarkup(w, a, sub)
	case "Ink":
		return g.ink(w, a)
	case "Text":
		return g.note(w, a)
	case "FreeText":
		return g.freeText(w, a)
	}
	return nil
}

// shape is a square or circle annotation's: its interior color filled,
// its border stroked inside its rectangle (GenerateSquareAP,
// GenerateCircleAP).
func (g *apGen) shape(w *apWriter, a Dict, circle bool) *genAP {
	d := g.d
	ic, hasIC := d.colorOf(a["IC"])
	w.color(ic, false)
	w.color(d.colorOr(a["C"], black), true)
	bw := d.borderWidth(a)
	stroke := bw > 0
	if stroke {
		w.num(bw)
		w.op("w")
		d.dash(w, a)
	}
	rc := d.rawRect(a["Rect"]).norm()
	box := rc
	if stroke {
		rc = rc.inset(bw/2, bw/2)
	}
	if circle {
		const k = 0.5523
		mx, my := (rc.x0+rc.x1)/2, (rc.y0+rc.y1)/2
		dx, dy := k*(rc.x1-rc.x0)/2, k*(rc.y1-rc.y0)/2
		w.point(mx, rc.y1, "m")
		w.num(mx+dx, rc.y1, rc.x1, my+dy)
		w.point(rc.x1, my, "c")
		w.num(rc.x1, my-dy, mx+dx, rc.y0)
		w.point(mx, rc.y0, "c")
		w.num(mx-dx, rc.y0, rc.x0, my-dy)
		w.point(rc.x0, my, "c")
		w.num(rc.x0, my+dy, mx-dx, rc.y1)
		w.point(mx, rc.y1, "c")
	} else {
		w.num(rc.x0, rc.y0, rc.x1-rc.x0, rc.y1-rc.y0)
		w.b = append(w.b, "re "...)
	}
	fill := hasIC && len(ic) > 0
	w.op([4]string{"n", "f", "s", "b"}[b2i(stroke)*2+b2i(fill)])
	return g.stream(w, box, box, nil, d.extGState(a, "Normal"))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// textMarkup is a highlight's quadrilaterals filled, multiplied, in its
// color, yellow if none (GenerateHighlightAP); an underline's,
// squiggly's or strike out's a line under, a zigzag along the bottom
// of, or a line through each, in its color, black if none.
func (g *apGen) textMarkup(w *apWriter, a Dict, sub Name) *genAP {
	d := g.d
	qs, box, ok := d.quads(a)
	bm := Name("Normal")
	if sub == "Highlight" {
		bm = "Multiply"
		w.color(d.colorOr(a["C"], yellow), false)
	} else {
		w.color(d.colorOr(a["C"], black), true)
	}
	if ok && sub != "StrikeOut" && sub != "Highlight" {
		w.num(1)
		w.op("w")
	}
	for _, q := range qs {
		switch sub {
		case "Highlight":
			w.point(q.x0, q.y1, "m")
			w.point(q.x1, q.y1, "l")
			w.point(q.x1, q.y0, "l")
			w.point(q.x0, q.y0, "l")
			w.op("h f")
		case "Underline":
			w.point(q.x0, q.y0+1, "m")
			w.point(q.x1, q.y0+1, "l S")
		case "StrikeOut":
			y := (q.y0 + q.y1) / 2
			w.num(1)
			w.op("w")
			w.point(q.x0, y, "m")
			w.point(q.x1, y, "l S")
		case "Squiggly":
			const delta = 2
			top, bottom := q.y0+delta, q.y0
			w.point(q.x0, top, "m")
			x, up := q.x0+delta, false
			for n := 0; x < q.x1 && n < 1<<14; n++ {
				y := bottom
				if up {
					y = top
				}
				w.point(x, y, "l")
				x += delta
				up = !up
			}
			rem := q.x1 - (x - delta)
			if up {
				w.point(q.x1, bottom+rem, "l")
			} else {
				w.point(q.x1, top-rem, "l")
			}
			w.op("S")
		}
		if len(w.b) > maxAPBytes {
			return nil
		}
	}
	if !ok {
		return nil
	}
	return g.stream(w, box, box, nil, d.extGState(a, bm))
}

// ink is an ink annotation's paths stroked, its rectangle grown by half
// the border width (GenerateInkAP).
func (g *apGen) ink(w *apWriter, a Dict) *genAP {
	d := g.d
	list, _ := d.resolve(a["InkList"]).(Array)
	bw := d.borderWidth(a)
	if len(list) == 0 || bw <= 0 {
		return nil
	}
	w.color(d.colorOr(a["C"], black), true)
	w.num(bw)
	w.op("w")
	d.dash(w, a)
	for _, o := range list {
		p := d.nums(o)
		if len(p) < 2 {
			continue
		}
		w.point(p[0], p[1], "m")
		for j := 0; j+1 < len(p); j += 2 {
			w.point(p[j], p[j+1], "l")
		}
		w.op("S")
		if len(w.b) > maxAPBytes {
			return nil
		}
	}
	box := d.rawRect(a["Rect"]).norm().inset(-bw/2, -bw/2)
	return g.stream(w, box, box, nil, d.extGState(a, "Normal"))
}

// note is a text annotation's note icon, 20 points square from its
// rectangle's first corner (GenerateTextAP, GenerateTextSymbolAP): a
// yellow speech balloon outlined in black, three lines in it.
func (g *apGen) note(w *apWriter, a Dict) *genAP {
	d := g.d
	r0 := d.rawRect(a["Rect"])
	box := rect{r0.x0, r0.y0, r0.x0 + 20, r0.y0 + 20}
	w.color(yellow, false)
	w.color(black, true)
	w.num(1)
	w.op("w")
	o := box.inset(0.5, 0.5)
	o.y0 += 4
	tl, tr, tip := o.x0+4, o.x0+8, o.y0-4
	w.point(o.x0, o.y0, "m")
	w.point(o.x0, o.y1, "l")
	w.point(o.x1, o.y1, "l")
	w.point(o.x1, o.y0, "l")
	w.point(tr, o.y0, "l")
	w.point((tl+tr)/2, tip, "l")
	w.point(tl, o.y0, "l")
	w.point(o.x0, o.y0, "l")
	dy := (o.y1 - o.y0) / 4
	y := o.y1
	for range 3 {
		y -= dy
		w.point(o.x0+2, y, "m")
		w.point(o.x1-2, y, "l")
	}
	w.op("B*")
	return g.stream(w, box, box.norm(), nil, d.extGState(a, "Normal"))
}

// font is font object o of a made appearance's resources, loaded once,
// measured as PDFium measures text it lays out: a font the file does not
// embed in its standard metrics' whole thousandths, which the built-in
// faces match to within one.
func (g *apGen) font(o Object) *pdfFont {
	ref, isRef := o.(Ref)
	if f, ok := g.fonts[ref]; ok && isRef {
		return f
	}
	fd, ok := g.d.resolve(o).(Dict)
	if !ok {
		return nil
	}
	f := g.loadFont(fd)
	if isRef {
		g.fonts[ref] = f
	}
	return f
}

func (g *apGen) loadFont(fd Dict) *pdfFont {
	f := g.d.loadFont(fd, g.fc)
	if !f.embedded {
		for c := range f.width {
			f.width[c] = math.Round(f.width[c])
		}
	}
	return f
}

// vtFont is font f, object obj, named name, to lay text out in, made
// once for an object.
func (g *apGen) vtFont(f *pdfFont, name Name, obj Object) *vtFont {
	ref, isRef := obj.(Ref)
	k := vtKey{ref, name}
	if v, ok := g.vt[k]; ok && isRef {
		return v
	}
	v := newVTFont(f, name, obj)
	if isRef {
		g.vt[k] = v
	}
	return v
}

// standIn is the Helvetica text falls back to, named name.
func (g *apGen) standIn(name Name) *vtFont {
	if g.helvF == nil {
		g.helvF = g.loadFont(helvetica)
	}
	g.helv = true
	return g.vtFont(g.helvF, name, helvRef)
}

// fieldAttr is attribute k of field dictionary f or the first of its
// ancestors that has it (§12.7.3.1, CPDF_FormField::GetFieldAttrForDict).
func (d *Document) fieldAttr(f Dict, k Name) Object {
	for range 32 {
		if f == nil {
			return nil
		}
		if v := d.resolve(f[k]); v != nil {
			return v
		}
		f, _ = d.resolve(f["Parent"]).(Dict)
	}
	return nil
}

// A border is an annotation's border style (§12.5.4), as PDFium's
// GetBorderStyleInfo reads it: beveled and inset ones twice as wide.
type border struct {
	width          float64
	style          byte // 'S', 'D', 'B', 'I' or 'U'
	dash, gap, pha float64
}

func (d *Document) borderStyle(bs Dict) border {
	b := border{width: 1, style: 'S', dash: 3}
	if bs == nil {
		return b
	}
	b.width = d.numOr(bs["W"], 1)
	if s, _ := d.resolve(bs["S"]).(Name); s != "" {
		switch s[0] {
		case 'S', 'D', 'U':
			b.style = s[0]
		case 'B', 'I':
			b.style = s[0]
			b.width *= 2
		}
	}
	if a, ok := d.resolve(bs["D"]).(Array); ok {
		v := d.nums(a)
		v = append(v, 0, 0, 0)
		b.dash, b.gap, b.pha = float64(int(v[0])), float64(int(v[1])), float64(int(v[2]))
	}
	return b
}

// loop writes rectangle r as a closed loop of lines from its bottom left
// corner up, clockwise.
func loop(w *apWriter, r rect) {
	w.point(r.x0, r.y0, "m")
	w.point(r.x0, r.y1, "l")
	w.point(r.x1, r.y1, "l")
	w.point(r.x1, r.y0, "l")
	w.point(r.x0, r.y0, "l")
}

// bevel fills the left and top (or the right and bottom) band of a
// beveled border hw wide inside rc.
func bevel(w *apWriter, rc rect, hw float64, leftTop bool) {
	if leftTop {
		w.point(rc.x0+hw, rc.y0+hw, "m")
		w.point(rc.x0+hw, rc.y1-hw, "l")
		w.point(rc.x1-hw, rc.y1-hw, "l")
		w.point(rc.x1-2*hw, rc.y1-2*hw, "l")
		w.point(rc.x0+2*hw, rc.y1-2*hw, "l")
		w.point(rc.x0+2*hw, rc.y0+2*hw, "l")
		w.op("f")
		return
	}
	w.point(rc.x1-hw, rc.y1-hw, "m")
	w.point(rc.x1-hw, rc.y0+hw, "l")
	w.point(rc.x0+hw, rc.y0+hw, "l")
	w.point(rc.x0+2*hw, rc.y0+2*hw, "l")
	w.point(rc.x1-2*hw, rc.y0+2*hw, "l")
	w.point(rc.x1-2*hw, rc.y1-2*hw, "l")
	w.op("f")
}

// freeText is a free text annotation's: its color filled inside its
// border, its border in the text color, and its contents on one line in
// its default appearance's font, centered down the box
// (GenerateFreeTextAP). A document with no form has PDFium make it one,
// its default appearance Helvetica 12 (InitAcroFormDict).
func (g *apGen) freeText(w *apWriter, a Dict) *genAP {
	d := g.d
	form, hasForm := d.resolve(d.catalog()["AcroForm"]).(Dict)
	var fonts Dict
	formDA := String("/Helv 12 Tf 0 g")
	if hasForm {
		dr, ok := d.resolve(form["DR"]).(Dict)
		if !ok {
			return nil
		}
		if fonts, ok = d.resolve(dr["Font"]).(Dict); !ok {
			return nil
		}
		formDA, _ = d.resolve(form["DA"]).(String)
	}
	daStr, _ := d.fieldAttr(a, "DA").(String)
	if len(daStr) == 0 {
		daStr = formDA
	}
	info := parseDA(daStr)
	if !info.hasFont {
		return nil
	}
	f := g.drFont(fonts, info.font)
	b := d.borderStyle(d.resolveDict(a["BS"]))
	rc := d.rawRect(a["Rect"]).norm()
	hw := b.width / 2
	bg := rc.inset(hw, hw)
	body := bg.inset(hw, hw)
	if c, ok := d.colorOf(a["C"]); ok {
		w.op("q")
		w.color(c, false)
		w.rect(bg)
		w.op("f\nQ")
	}
	if b.width > 0 {
		lt, rb := []float64{1}, []float64{0.5}
		if b.style == 'I' {
			lt, rb = []float64{0.5}, []float64{0.75}
		}
		n := len(w.b)
		w.op("q")
		m := len(w.b)
		writeBorder(w, rc, b.width, info.color, lt, rb, b.style, [3]float64{b.dash, b.gap, b.pha})
		if len(w.b) == m {
			w.b = w.b[:n]
		} else {
			w.op("Q")
		}
	}
	contents, _ := d.resolve(a["Contents"]).(String)
	q, _ := num(d.resolve(a["Q"]))
	t := vtext{plate: body, fonts: []*vtFont{f}, size: info.size, align: max(0, min(2, int(q))), valign: -1}
	if int(q) != t.align {
		t.align = 0
	}
	t.layout(textString(contents))
	var tw apWriter
	t.write(&tw, 0, (t.contentH-(body.y1-body.y0))/2)
	if len(tw.b) > 0 {
		w.op("/Tx BMC\nq")
		if t.overflows() {
			w.rect(body)
			w.op("W\nn")
		}
		w.op("BT")
		w.color(info.color, false)
		w.b = append(w.b, tw.b...)
		w.op("ET\nQ\nEMC")
	}
	res := d.extGState(a, "Normal")
	res["Font"] = Dict{f.name: f.obj}
	return g.stream(w, rc, rc, nil, res)
}

// drFont is the font named name of form resources fonts, else the
// stand-in.
func (g *apGen) drFont(fonts Dict, name Name) *vtFont {
	if o := fonts[name]; o != nil {
		if pf := g.font(o); pf != nil && !pf.composite && pf.type3 == nil {
			return g.vtFont(pf, name, o)
		}
	}
	return g.standIn(name)
}

// da is a default appearance string (§12.7.3.3) read as PDFium's
// CPDF_DefaultAppearance reads it: the operands of its first Tf and of
// its first g, else rg, else k.
type da struct {
	font    Name
	size    float64
	hasFont bool
	color   []float64
	hasCol  bool
}

func parseDA(s []byte) da {
	var out da
	if len(s) == 0 {
		return out
	}
	var toks []token
	l := lexer{b: s}
	for len(toks) < 1<<10 {
		t := l.next()
		if t.kind == 0 {
			break
		}
		toks = append(toks, t)
	}
	find := func(op string, n int) []token {
		for i, t := range toks {
			if t.kind == 'w' && string(t.text) == op && i >= n {
				return toks[i-n : i]
			}
		}
		return nil
	}
	out.hasFont = true
	if a := find("Tf", 2); a != nil {
		if a[0].kind == '/' {
			out.font = Name(a[0].text)
		}
		out.size, _ = strconv.ParseFloat(string(a[1].text), 64)
	}
	for _, op := range [...]struct {
		s string
		n int
	}{{"g", 1}, {"rg", 3}, {"k", 4}} {
		if a := find(op.s, op.n); a != nil {
			for _, t := range a {
				v, _ := strconv.ParseFloat(string(t.text), 64)
				out.color = append(out.color, v)
			}
			out.hasCol = true
			break
		}
	}
	return out
}
