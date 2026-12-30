package pdf

import (
	"math"

	"github.com/samyfodil/avrid/font"
)

// Filling in a form: the values fields are given and the appearances
// their widgets get for them, as CPDFSDK_AppStream makes them (see
// apGen.appStream); and what a field shows while it is being edited, as
// Chrome's form filler draws it (CPWL_Edit, CPWL_ListBox, CPWL_ComboBox).

// A FormFiller fills in a document's form.
type FormFiller struct {
	d    *Document
	Form *Form
	g    *apGen
}

// FormFiller is a filler of the document's form, nil if it has none.
// Fonts the file does not embed are measured in fc's faces.
func (d *Document) FormFiller(fc *font.Cache) *FormFiller {
	f := d.Form()
	if f == nil {
		return nil
	}
	return &FormFiller{d: d, Form: f, g: newAPGen(d, fc)}
}

// The color of the selection in a field being edited, as Chrome 143
// draws it.
var editSelection = []float64{153.0 / 255, 193.0 / 255, 218.0 / 255}

// FieldLayout is a text field's or combo box's text laid out in its
// widget: the size of its font, its ascent and descent at that size,
// its lines and each character's place, in the widget's appearance's
// space (its rectangle's lower left at 0, 0).
type FieldLayout struct {
	Size, Ascent, Descent float64
	Plate                 [4]float64
	Lines                 []FieldLine
	Chars                 []FieldChar
}

// A FieldLine is a line of a field's text: its characters, Start to End,
// left at X, and its baseline at Y.
type FieldLine struct {
	Start, End int
	X, Y       float64
}

// A FieldChar is a character's place: its left and width, and its line.
type FieldChar struct {
	X, W float64
	Line int
}

// Caret is where the caret goes at character index k: its x and its
// line.
func (l *FieldLayout) Caret(k int) (x float64, line int) {
	if len(l.Lines) == 0 {
		return l.Plate[0], 0
	}
	if k >= 0 && k < len(l.Chars) {
		return l.Chars[k].X, l.Chars[k].Line
	}
	ln := l.Lines[len(l.Lines)-1]
	if ln.End > ln.Start {
		c := l.Chars[ln.End-1]
		return c.X + c.W, len(l.Lines) - 1
	}
	return ln.X, len(l.Lines) - 1
}

// Hit is the character index the caret goes to for a point x, y in the
// widget's space.
func (l *FieldLayout) Hit(x, y float64) int {
	if len(l.Lines) == 0 {
		return 0
	}
	li := 0
	if len(l.Lines) > 1 {
		h := l.Ascent - l.Descent
		li = int(math.Floor((l.Lines[0].Y + l.Ascent - y) / h))
		li = max(0, min(li, len(l.Lines)-1))
	}
	ln := l.Lines[li]
	for k := ln.Start; k < ln.End; k++ {
		if c := l.Chars[k]; x < c.X+c.W/2 {
			return k
		}
	}
	return ln.End
}

// fieldLayout is the laid out text as a FieldLayout, a comb's on one
// line.
func (t *vtext) fieldLayout() *FieldLayout {
	l := &FieldLayout{Size: t.size, Plate: [4]float64{t.plate.x0, t.plate.y0, t.plate.x1, t.plate.y1}}
	l.Ascent, l.Descent = t.fonts[0].asc(t.size), t.fonts[0].desc(t.size)
	l.Chars = make([]FieldChar, t.count)
	if t.comb > 0 {
		y := t.plate.y0 + (t.plate.y1-t.plate.y0-(l.Ascent-l.Descent))/2 - l.Descent
		if len(t.lines) > 0 {
			y = t.lines[0].y
		}
		l.Lines = []FieldLine{{0, t.count, t.plate.x0, y}}
		x := t.plate.x0
		for k := range l.Chars {
			l.Chars[k].X = x
		}
		for _, ln := range t.lines {
			c := ln.chars[0]
			l.Chars[c.i] = FieldChar{X: ln.x, W: ln.width}
			for k := c.i + 1; k < t.count; k++ {
				l.Chars[k].X = ln.x + ln.width
			}
		}
		return l
	}
	for li, ln := range t.lines {
		l.Lines = append(l.Lines, FieldLine{ln.start, ln.end, ln.x, ln.y})
		end := t.count
		if li+1 < len(t.lines) {
			end = t.lines[li+1].start
		}
		cx, ci := ln.x, 0
		for k := ln.start; k < end && k < t.count; k++ {
			if ci < len(ln.chars) && ln.chars[ci].i == k {
				w := ln.chars[ci].w * t.size / 1000
				l.Chars[k] = FieldChar{X: cx, W: w, Line: li}
				cx += w
				ci++
			} else {
				l.Chars[k] = FieldChar{X: cx, Line: li}
			}
		}
	}
	return l
}

// An editor is a widget as the form filler edits it: its style, the box
// its text is laid out in, and its fonts. The box is inside the border
// CPWL draws, which has a width only when the widget has a border color
// (CFFL_FormField::GetCreateParam), less a combo box's drop button.
type editor struct {
	a     Dict
	f     field
	s     widgetStyle
	edge  rect // the box inside the border
	plate rect
	bw    float64
	fonts []*vtFont
}

func (ff *FormFiller) editor(f *Field, wi int) (*editor, bool) {
	if wi < 0 || wi >= len(ff.Form.Widgets) {
		return nil, false
	}
	a, _ := ff.d.resolve(ff.Form.Widgets[wi].Ref).(Dict)
	s, ok := ff.d.widgetStyle(a)
	if a == nil || !ok {
		return nil, false
	}
	e := &editor{a: a, f: field{a: a, kind: f.Kind, flags: f.Flags}, s: s}
	if c := s.bc; len(c) > 0 && len(c) != 2 {
		e.bw = s.width
	}
	e.edge = s.window.inset(e.bw, e.bw)
	e.plate = e.edge
	if f.Kind == FieldCombo {
		e.plate, _ = comboPlates(e.edge)
	}
	e.fonts = ff.g.fieldFonts(a, s.da.font)
	return e, true
}

// layout lays text out as the field shows it.
func (ff *FormFiller) layout(e *editor, text string) vtext {
	t := ff.g.textLayout(e.a, &e.f, &e.s, e.plate, e.fonts)
	t.layout([]rune(text))
	return t
}

// frame writes the background and border CPWL draws for the widget.
func (e *editor) frame(w *apWriter) {
	e.s.background(w, e.s.window, e.s.bg)
	if e.bw > 0 {
		lt, rb := e.s.shades()
		w.op("q")
		writeBorder(w, e.s.window, e.bw, e.s.bc, lt, rb, e.s.style, widgetDash)
		w.op("Q")
	}
}

// size is the widget's font size, 12 for an automatic one (a list's).
func (e *editor) size() float64 {
	if e.s.da.size == 0 {
		return 12
	}
	return e.s.da.size
}

// stream is a made appearance's stream for the filler: the stand-in font
// in its resources as a font dictionary of their own.
func (ff *FormFiller) stream(ap *genAP) *Stream {
	if ap == nil {
		return nil
	}
	res, _ := ap.s.Dict["Resources"].(Dict)
	fonts, _ := res["Font"].(Dict)
	for k, o := range fonts {
		if o == helvRef {
			fonts = fonts.Clone()
			fonts[k] = helvetica
			res = res.Clone()
			res["Font"] = fonts
			ap.s.Dict["Resources"] = res
			break
		}
	}
	return ap.s
}

// Layout is text laid out in widget w of field f, as it would show.
func (ff *FormFiller) Layout(f *Field, w int, text string) *FieldLayout {
	e, ok := ff.editor(f, w)
	if !ok {
		return &FieldLayout{}
	}
	t := ff.layout(e, text)
	return t.fieldLayout()
}

// FieldEdit is what a text field or combo box being edited shows: its
// text, the caret at a character index (-1 for none), the characters
// Sel0 to Sel1 selected, and its text moved left by Scroll points.
type FieldEdit struct {
	Text       string
	Caret      int
	Sel0, Sel1 int
	Scroll     float64
}

// EditAppearance is widget wi of text field or combo box f as it shows
// while being edited, e, as CPWL_Edit draws it: clipped to its box, the
// selection under the text, the caret over it.
func (ff *FormFiller) EditAppearance(f *Field, wi int, e FieldEdit) *Stream {
	ed, ok := ff.editor(f, wi)
	if !ok {
		return nil
	}
	t := ff.layout(ed, e.Text)
	l := t.fieldLayout()
	s, plate := &ed.s, ed.plate
	w := &apWriter{}
	ed.frame(w)
	if t.comb > 0 && ed.bw > 0 {
		s.combLines(w, plate, t.comb, false)
	}
	color := s.da.color
	// Chrome 143 draws the text of a field being edited with its red and
	// blue swapped.
	if len(color) == 3 {
		color = []float64{color[2], color[1], color[0]}
	}
	dx := -e.Scroll
	w.op("/Tx BMC\nq")
	w.rect(plate)
	w.op("W\nn")
	if e.Sel1 > e.Sel0 {
		w.op("q")
		w.color(editSelection, false)
		for _, ln := range l.Lines {
			a, b := max(e.Sel0, ln.Start), min(e.Sel1, ln.End)
			if b <= a {
				continue
			}
			x0, x1 := l.Chars[a].X, l.Chars[b-1].X+l.Chars[b-1].W
			w.rect(rect{x0 + dx, ln.Y + l.Descent, x1 + dx, ln.Y + l.Ascent})
		}
		w.op("f\nQ")
	}
	if t.count > 0 {
		w.op("BT")
		textColor(w, color)
		t.write(w, dx, 0)
		w.op("ET")
	}
	if e.Caret >= 0 {
		x, li := l.Caret(min(e.Caret, t.count))
		y := plate.y0 + (plate.y1-plate.y0-(l.Ascent-l.Descent))/2 - l.Descent
		if li < len(l.Lines) {
			y = l.Lines[li].Y
		}
		w.op("q\n0 G\n0 w")
		w.point(x+dx, y+l.Descent, "m")
		w.point(x+dx, y+l.Ascent, "l")
		w.op("S\nQ")
	}
	w.op("Q\nEMC")
	if f.Kind == FieldCombo {
		_, button := comboPlates(ed.edge)
		dropButton(w, button)
	}
	return ff.stream(ff.g.widgetAP(w, s, ed.a, ed.fonts, t.usedFonts(nil)))
}

// ListAppearance is list box widget wi with options sel selected and
// option top at its top, as CPWL_ListBox draws it focused: the selected
// ones on the edit selection's blue, with a scroll bar if they do not
// all fit.
func (ff *FormFiller) ListAppearance(f *Field, wi int, sel []int, top int) *Stream {
	e, ok := ff.editor(f, wi)
	if !ok {
		return nil
	}
	size := e.size()
	A, D := e.fonts[0].asc(size), e.fonts[0].desc(size)
	w := &apWriter{}
	e.frame(w)
	c := e.plate
	bar := float64(len(f.Options))*(A-D) > c.y1-c.y0+1e-4 && c.x1-c.x0 > 24
	if bar {
		c.x1 -= 12
	}
	w.op("/Tx BMC\nq")
	w.rect(c)
	w.op("W\nn")
	var used []bool
	y := c.y1
	for k := max(top, 0); k < len(f.Options) && len(w.b) < maxAPBytes; k++ {
		if y < c.y0-(A-D) {
			break
		}
		on := false
		for _, i := range sel {
			on = on || i == k
		}
		if on {
			w.op("q")
			w.color(editSelection, false)
			w.rect(rect{c.x0, y - (A - D), c.x1, y})
			w.op("f\nQ")
		}
		used = ff.row(w, e, rect{c.x0, 0, c.x1, 0}, y, f.Options[k].Label, used)
		y -= A - D
	}
	w.op("Q\nEMC")
	if bar {
		rows := (e.plate.y1 - e.plate.y0) / (A - D)
		scrollBar(w, c.x1, e.plate.y0, e.plate.y1, float64(top), rows, float64(len(f.Options)))
	}
	return ff.stream(ff.g.widgetAP(w, &e.s, e.a, e.fonts, used))
}

// row writes a list's row of text label, in plate moved down to y.
func (ff *FormFiller) row(w *apWriter, e *editor, plate rect, y float64, label string, used []bool) []bool {
	t := vtext{plate: plate, fonts: e.fonts, size: e.size()}
	t.layout([]rune(label))
	w.op("BT")
	textColor(w, e.s.da.color)
	t.write(w, 0, y)
	w.op("ET")
	return t.usedFonts(used)
}

// scrollBar writes a list's scroll bar, 12 wide from x between y0 and
// y1, as CPWL_ScrollBar draws it: a button at each end with its arrow,
// the track between, and the thumb over it for rows shown of n from top.
func scrollBar(w *apWriter, x, y0, y1, top, rows, n float64) {
	const bw = 12
	btn := func(by float64, up bool) {
		w.op("q\n0.866667 g")
		w.rect(rect{x, by, x + bw, by + bw})
		w.op("f\n0.6 G")
		w.rect(rect{x + 0.5, by + 0.5, x + bw - 0.5, by + bw - 0.5})
		w.op("S\n0.5 g")
		cx, cy, dy := x+bw/2, by+bw/2, 1.25
		if !up {
			dy = -dy
		}
		w.point(cx-2.5, cy-dy, "m")
		w.point(cx+2.5, cy-dy, "l")
		w.point(cx, cy+dy, "l")
		w.op("f\nQ")
	}
	w.op("q\n1 g")
	w.rect(rect{x, y0, x + bw, y1})
	w.op("f\n0.65 G")
	w.point(x+2.5, y0+bw, "m")
	w.point(x+2.5, y1-bw, "l")
	w.op("S\n0.7 G")
	w.point(x+bw-2.5, y0+bw, "m")
	w.point(x+bw-2.5, y1-bw, "l")
	w.op("S\nQ")
	btn(y1-bw, true)
	btn(y0, false)
	track := y1 - y0 - 2*bw
	if track > 4 && n > 0 {
		th := max(track*min(rows/n, 1), 6)
		ty := y1 - bw - (track-th)*min(top/max(n-rows, 1), 1) - th
		w.op("q\n0.85 g")
		w.rect(rect{x + 1, ty, x + bw - 1, ty + th})
		w.op("f\n0.6 G")
		w.rect(rect{x + 1.5, ty + 0.5, x + bw - 1.5, ty + th - 0.5})
		w.op("S\nQ")
	}
}

// ListRow is the height of a list box widget's rows, and its client box.
func (ff *FormFiller) ListRow(wi int) (float64, [4]float64) {
	if wi < 0 || wi >= len(ff.Form.Widgets) {
		return 0, [4]float64{}
	}
	e, ok := ff.editor(&ff.Form.Fields[ff.Form.Widgets[wi].Field], wi)
	if !ok {
		return 0, [4]float64{}
	}
	size := e.size()
	c := e.plate
	return e.fonts[0].asc(size) - e.fonts[0].desc(size), [4]float64{c.x0, c.y0, c.x1, c.y1}
}

// PopupAppearance is the list a combo box widget wi drops down, as
// CPWL_ComboBox shows it under the box: rows of its options in its font,
// white inside a black border, option cur on the selection's blue; at
// most rows of them. Its rectangle is in the page's default user space.
func (ff *FormFiller) PopupAppearance(f *Field, wi int, cur, top, rows int) (*Stream, [4]float64) {
	e, ok := ff.editor(f, wi)
	if !ok || len(f.Options) == 0 || rows <= 0 {
		return nil, [4]float64{}
	}
	size := e.size()
	A, D := e.fonts[0].asc(size), e.fonts[0].desc(size)
	rows = min(rows, len(f.Options))
	ww, hh := e.s.window.x1, float64(rows)*(A-D)+2
	w := &apWriter{}
	w.op("q\n1 g")
	w.rect(rect{0, 0, ww, hh})
	w.op("f\n0 g")
	w.rect(rect{0, 0, ww, hh})
	w.rect(rect{1, 1, ww - 1, hh - 1})
	w.op("f*")
	w.rect(rect{1, 1, ww - 1, hh - 1})
	w.op("W\nn")
	var used []bool
	y := hh - 1
	for k := max(top, 0); k < len(f.Options) && k < top+rows; k++ {
		if k == cur {
			w.op("q")
			w.color(editSelection, false)
			w.rect(rect{1, y - (A - D), ww - 1, y})
			w.op("f\nQ")
		}
		used = ff.row(w, e, rect{2, 0, ww, 0}, y, f.Options[k].Label, used)
		y -= A - D
	}
	w.op("Q")
	box := rect{0, 0, ww, hh}
	ap := ff.g.stream(w, box, box, []float64{1, 0, 0, 1, 0, 0}, ff.d.fieldResources(e.a, e.fonts, used))
	r := ff.Form.Widgets[wi].Rect
	return ff.stream(ap), [4]float64{r[0], r[1] - hh, r[0] + ww, r[1]}
}

// FocusRing is the dotted outline the form filler draws around focused
// widget wi, and its rectangle in the page's default user space.
func (ff *FormFiller) FocusRing(wi int) (*Stream, [4]float64) {
	r := ff.Form.Widgets[wi].Rect
	box := rect{0, 0, r[2] - r[0] + 4, r[3] - r[1] + 4}
	var w apWriter
	w.raw("q 0 G 1 w [1] 0 d .5 .5 ")
	w.num(box.x1-1, box.y1-1)
	w.raw("re S Q")
	return ff.g.stream(&w, box, box, nil, Dict{}).s, [4]float64{r[0] - 2, r[1] - 2, r[2] + 2, r[3] + 2}
}

// FieldChange is the objects a change to a form made: their numbers, and
// the pages whose appearance it changed.
type FieldChange struct {
	Objects []int
	Pages   []int
}

func (c *FieldChange) add(n, page int) {
	c.Objects = append(c.Objects, n)
	for _, p := range c.Pages {
		if p == page {
			return
		}
	}
	if page >= 0 {
		c.Pages = append(c.Pages, page)
	}
}

// setAP gives widget a the normal appearance s, as a new object, the one
// it had taken away (CPDFSDK_AppStream::Write).
func (ff *FormFiller) setAP(a Dict, s *Stream, ch *FieldChange) {
	d := ff.d
	ap, _ := d.resolve(a["AP"]).(Dict)
	if old, ok := ap["N"].(Ref); ok {
		if _, ok := d.resolve(old).(*Stream); ok {
			d.SetObject(old.Num, nil)
			ch.add(old.Num, -1)
		}
	}
	n := d.NewObject()
	d.SetObject(n, s)
	ch.add(n, -1)
	nap := Dict{}
	if ap != nil {
		nap = ap.Clone()
	}
	nap["N"] = Ref{Num: n}
	a["AP"] = nap
}

// fieldDict is field f's dictionary, a copy to change.
func (ff *FormFiller) fieldDict(f *Field) Dict {
	a, _ := ff.d.resolve(f.Ref).(Dict)
	if a == nil {
		return Dict{}
	}
	return a.Clone()
}

// SetText gives a text field or editable combo box the value text, and
// each of its widgets the appearance of it (CPDF_FormField::SetValue,
// then the widgets' ResetAppearance).
func (ff *FormFiller) SetText(f *Field, text string) FieldChange {
	if f.Kind == FieldText && f.MaxLen > 0 {
		if r := []rune(text); len(r) > f.MaxLen {
			text = string(r[:f.MaxLen])
		}
	}
	var ch FieldChange
	fd := ff.fieldDict(f)
	fd["V"] = EncodeText(text)
	if f.Kind == FieldCombo {
		delete(fd, "I")
		for k, o := range f.Options {
			if o.Label == text || o.Export == text {
				fd["I"] = Array{int64(k)}
				break
			}
		}
	}
	ff.commit(f, fd, &ch)
	return ch
}

// SetSelected selects a choice field's options sel, its value their
// export values (CPDF_FormField::SetItemSelection).
func (ff *FormFiller) SetSelected(f *Field, sel []int) FieldChange {
	var ch FieldChange
	fd := ff.fieldDict(f)
	var vals Array
	var idx Array
	for _, k := range sel {
		if k >= 0 && k < len(f.Options) {
			vals = append(vals, EncodeText(f.Options[k].Export))
			idx = append(idx, int64(k))
		}
	}
	switch len(vals) {
	case 0:
		delete(fd, "V")
		delete(fd, "I")
	case 1:
		fd["V"] = vals[0]
		fd["I"] = idx
	default:
		fd["V"] = vals
		fd["I"] = idx
	}
	ff.commit(f, fd, &ch)
	return ch
}

// commit puts field dictionary fd in place, and gives each of the
// field's widgets the appearance CPDFSDK_AppStream makes for its value.
func (ff *FormFiller) commit(f *Field, fd Dict, ch *FieldChange) {
	d := ff.d
	if !ff.isWidget(f) {
		d.SetObject(f.Ref.Num, fd)
		ch.add(f.Ref.Num, -1)
	}
	for _, wi := range f.Widgets {
		w := &ff.Form.Widgets[wi]
		a := fd
		if w.Ref != f.Ref {
			old, _ := d.resolve(w.Ref).(Dict)
			if old == nil {
				continue
			}
			a = old.Clone()
		}
		if s, ok := d.widgetStyle(a); ok {
			ap, _ := d.resolve(a["AP"]).(Dict)
			if st := ff.stream(ff.g.appStream(a, w.Ref, &field{a: a, kind: f.Kind, flags: f.Flags}, &s, ap)); st != nil {
				ff.setAP(a, st, ch)
			}
		}
		d.SetObject(w.Ref.Num, a)
		ch.add(w.Ref.Num, w.Page)
	}
}

func (ff *FormFiller) isWidget(f *Field) bool {
	for _, wi := range f.Widgets {
		if ff.Form.Widgets[wi].Ref == f.Ref {
			return true
		}
	}
	return false
}

// SetChecked turns check box or radio button widget wi on or off: the
// field's value its on state or Off, each widget's appearance state its
// own on state if that is the value, else Off (CPDF_FormField::
// CheckControl).
func (ff *FormFiller) SetChecked(f *Field, wi int, on bool) FieldChange {
	var ch FieldChange
	d := ff.d
	v := Name("Off")
	if on {
		v = ff.Form.Widgets[wi].On
	}
	fd := ff.fieldDict(f)
	fd["V"] = v
	for _, k := range f.Widgets {
		w := &ff.Form.Widgets[k]
		var a Dict
		if w.Ref == f.Ref {
			a = fd
		} else {
			old, _ := d.resolve(w.Ref).(Dict)
			if old == nil {
				continue
			}
			a = old.Clone()
		}
		state := Name("Off")
		if on && (k == wi || f.Flags&FieldRadiosInUnison != 0 || f.Kind == FieldCheckBox) && w.On == v {
			state = v
		}
		a["AS"] = state
		d.SetObject(w.Ref.Num, a)
		ch.add(w.Ref.Num, w.Page)
	}
	if !ff.isWidget(f) {
		d.SetObject(f.Ref.Num, fd)
		ch.add(f.Ref.Num, -1)
	}
	return ch
}
