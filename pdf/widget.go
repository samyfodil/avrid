package pdf

import (
	"math"
	"sort"
	"strconv"
)

// A field is a widget annotation as a form field control: its kind and
// flags, inherited from its field.
type field struct {
	a     Dict
	kind  FieldKind
	flags int
}

// control is widget a as the form field control PDFium makes of it when
// its page is shown (CPDF_InteractiveForm::FixPageFields): one with a
// field type of its own or its parent's and a name, else nil, which
// Chrome does not draw.
func (d *Document) control(a Dict) *field {
	if _, ok := d.resolve(a["FT"]).(Name); !ok {
		p, _ := d.resolve(a["Parent"]).(Dict)
		if _, ok := d.resolve(p["FT"]).(Name); !ok {
			return nil
		}
	}
	named := false
	for f, n := a, 0; f != nil && n < 32 && !named; n++ {
		t, _ := d.resolve(f["T"]).(String)
		named = len(textString(t)) > 0
		f, _ = d.resolve(f["Parent"]).(Dict)
	}
	if !named {
		return nil
	}
	ft, _ := d.fieldAttr(a, "FT").(Name)
	ff, _ := num(d.fieldAttr(a, "Ff"))
	f := &field{a: a, flags: int(int64(ff))}
	f.kind = fieldKind(ft, f.flags)
	return f
}

// shaded is whether Chrome's viewer tints the field (CFFL_Interactive
// FormFiller::OnDraw): one of a known kind that can be filled in.
func (f *field) shaded() bool {
	return f.kind != 0 && f.kind != FieldPushButton && f.kind != FieldSignature && f.flags&FieldReadOnly == 0
}

// A widgetStyle is what a field's appearance is made of: its box, turned
// as its MK R says, its colors and border, read as CPDFSDK_Widget and
// CPDF_FormControl read them.
type widgetStyle struct {
	window rect      // the box, turned, from 0, 0
	matrix []float64 // turns it onto the annotation
	rc     rect      // the annotation's rectangle
	bg, bc []float64 // MK BG and BC, nil for none
	width  float64   // border width, doubled for beveled and inset ones
	style  byte      // 'S', 'D', 'B', 'I' or 'U'
	da     da
}

func (d *Document) widgetStyle(a Dict) (widgetStyle, bool) {
	var s widgetStyle
	rc, ok := d.rectOf(a["Rect"])
	if !ok {
		return s, false
	}
	s.rc = rc
	mk, _ := d.resolve(a["MK"]).(Dict)
	w, h := rc.x1-rc.x0, rc.y1-rc.y0
	rot, _ := num(d.resolve(mk["R"]))
	switch int(math.Abs(float64(int(rot) % 360))) {
	case 90:
		s.window, s.matrix = rect{0, 0, h, w}, []float64{0, 1, -1, 0, w, 0}
	case 180:
		s.window, s.matrix = rect{0, 0, w, h}, []float64{-1, 0, 0, -1, w, h}
	case 270:
		s.window, s.matrix = rect{0, 0, h, w}, []float64{0, -1, 1, 0, 0, h}
	default:
		s.window, s.matrix = rect{0, 0, w, h}, []float64{1, 0, 0, 1, 0, 0}
	}
	s.bg, _ = d.colorOf(mk["BG"])
	s.bc, _ = d.colorOf(mk["BC"])
	// The border's width is a whole number (CPDFSDK_BAAnnot::
	// GetBorderWidth).
	s.width, s.style = 1, 'S'
	bs, _ := d.resolve(a["BS"]).(Dict)
	ba, _ := d.resolve(a["Border"]).(Array)
	if ba != nil {
		s.width = 0
		if len(ba) > 2 {
			v, _ := num(d.resolve(ba[2]))
			s.width = math.Trunc(v)
		}
	} else if bs != nil {
		s.width = math.Trunc(d.numOr(bs["W"], 1))
	}
	if st, ok := d.resolve(bs["S"]).(Name); bs != nil && (ok || bs["S"] == nil) {
		switch st {
		case "D", "B", "I", "U":
			s.style = st[0]
		}
	} else if len(ba) >= 4 {
		if dp, _ := d.resolve(ba[3]).(Array); len(dp) > 0 {
			s.style = 'D'
		}
	}
	if s.style == 'B' || s.style == 'I' {
		s.width *= 2
	}
	s.da = parseDA(d.widgetDA(a))
	return s, true
}

// widgetDA is a widget's default appearance string: its own, its
// field's, else the form's.
func (d *Document) widgetDA(a Dict) []byte {
	if s, ok := d.fieldAttr(a, "DA").(String); ok && len(s) > 0 {
		return s
	}
	form, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
	s, _ := d.resolve(form["DA"]).(String)
	return s
}

// client is the box inside the border.
func (s *widgetStyle) client() rect { return s.window.inset(s.width, s.width) }

// background writes the box filled with the background color.
func (s *widgetStyle) background(w *apWriter, r rect, c []float64) {
	if len(c) == 0 || len(c) == 2 {
		return
	}
	w.op("q")
	w.color(c, false)
	w.rect(r)
	w.op("f\nQ")
}

// shades is a border's left and top, and right and bottom colors
// (CPDFSDK_AppStream::GetBorderAppStream).
func (s *widgetStyle) shades() (lt, rb []float64) {
	switch s.style {
	case 'B':
		return []float64{1}, halfColor(s.bg)
	case 'I':
		return []float64{0.5}, []float64{0.75}
	}
	return nil, nil
}

// halfColor is c halved, a transparent one taken as white (CFX_Color's
// operator/).
func halfColor(c []float64) []float64 {
	if len(c) == 0 {
		return []float64{0.5, 0.5, 0.5}
	}
	out := make([]float64, len(c))
	for i, v := range c {
		out[i] = v / 2
	}
	return out
}

// writeBorder writes a box's border in color c, a beveled or inset one's
// left and top in lt and right and bottom in rb, a dashed one's dash
// (GetBorderAppStreamInternal, GenerateBorderAP).
func writeBorder(w *apWriter, r rect, width float64, c, lt, rb []float64, style byte, dash [3]float64) {
	if width <= 0 {
		return
	}
	hw := width / 2
	switch style {
	case 'S':
		if w.color(c, false) {
			w.rect(r)
			w.rect(r.inset(width, width))
			w.op("f*")
		}
	case 'D':
		if w.color(c, true) {
			w.num(width)
			w.raw("w [")
			w.b = appendNum(w.b, dash[0])
			w.b = append(w.b, ' ')
			w.b = appendNum(w.b, dash[1])
			w.raw("] ")
			w.num(dash[2])
			w.op("d")
			loop(w, r.inset(hw, hw))
			w.op("S")
		}
	case 'B', 'I':
		if w.color(lt, false) {
			bevel(w, r, hw, true)
		}
		if w.color(rb, false) {
			bevel(w, r, hw, false)
		}
		if w.color(c, false) {
			w.rect(r)
			w.rect(r.inset(hw, hw))
			w.op("f*")
		}
	case 'U':
		if w.color(c, true) {
			w.num(width)
			w.op("w")
			w.point(r.x0, r.y0+hw, "m")
			w.point(r.x1, r.y0+hw, "l")
			w.op("S")
		}
	}
}

// widgetDash is the dash of a field's dashed border.
var widgetDash = [3]float64{3, 3, 0}

// frame writes a field's background and border (GetBackgroundAppStream,
// GetBorderAppStream).
func (s *widgetStyle) frame(w *apWriter) {
	s.background(w, s.window, s.bg)
	if s.width > 0 {
		lt, rb := s.shades()
		w.op("q")
		writeBorder(w, s.window, s.width, s.bc, lt, rb, s.style, widgetDash)
		w.op("Q")
	}
}

// widget is the appearance PDFium's form filler makes for form field
// widget a when it has none or the form asks for them all
// (NeedAppearances); or, for a check box or radio button whose
// appearance state has no appearance, the gray outline CPDFSDK_Widget::
// DrawAppearance draws instead.
func (g *apGen) widget(a Dict, ref Object) *genAP {
	d := g.d
	f := d.control(a)
	if f == nil || f.kind == 0 || f.kind == FieldSignature {
		return nil
	}
	form, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
	need, _ := d.resolve(form["NeedAppearances"]).(bool)
	ap, hasAP := d.resolve(a["AP"]).(Dict)
	s, ok := d.widgetStyle(a)
	if !ok {
		return nil
	}
	if need || !hasAP {
		return g.appStream(a, ref, f, &s, ap)
	}
	if f.kind == FieldCheckBox || f.kind == FieldRadio {
		n, _ := d.resolve(ap["N"]).(Dict)
		state, _ := d.resolve(a["AS"]).(Name)
		if _, ok := d.resolve(n[state]).(*Stream); !ok {
			return g.grayOutline(s.rc)
		}
	}
	return nil
}

// appStream is field widget a's appearance in its current state, as
// CPDFSDK_AppStream makes it (CPDFSDK_Widget::ResetAppearance).
func (g *apGen) appStream(a Dict, ref Object, f *field, s *widgetStyle, ap Dict) *genAP {
	switch f.kind {
	case FieldText:
		return g.textField(a, f, s)
	case FieldCombo:
		return g.comboBox(a, f, s)
	case FieldList:
		return g.listBox(a, s)
	case FieldPushButton:
		return g.pushButton(a, s)
	}
	return g.checkBox(a, ref, f, s, ap)
}

// grayOutline is a one pixel gray outline of rc.
func (g *apGen) grayOutline(rc rect) *genAP {
	w := &apWriter{}
	w.op("0 w 0.6667 G")
	w.rect(rc)
	w.op("S")
	box := rc.inset(-1, -1)
	return g.stream(w, box, box, nil, Dict{})
}

// widgetAP is a field's made appearance: content w in its box, turned
// onto its rectangle, with its normal appearance's resources and the
// fonts its text uses (CPDFSDK_AppStream::Write).
func (g *apGen) widgetAP(w *apWriter, s *widgetStyle, a Dict, fonts []*vtFont, used []bool) *genAP {
	return g.stream(w, s.window, s.rc, s.matrix, g.d.fieldResources(a, fonts, used))
}

// fieldResources is the resources of a field's made appearance: its
// normal appearance's, with the first of fonts and those used added
// under their names (CPDFSDK_AppStream::Write, CPDF_BAFontMap::
// AddFontToAnnotDict).
func (d *Document) fieldResources(a Dict, fonts []*vtFont, used []bool) Dict {
	var res Dict
	if ap, _ := d.resolve(a["AP"]).(Dict); ap != nil {
		if n, _ := d.resolve(ap["N"]).(*Stream); n != nil {
			res = d.resolveDict(n.Dict["Resources"])
		}
	}
	have := d.resolveDict(res["Font"])
	var add Dict
	for k, f := range fonts {
		if k > 0 && (k >= len(used) || !used[k]) || have[f.name] != nil {
			continue
		}
		if add == nil {
			add = have.Clone()
		}
		add[f.name] = f.obj
	}
	if add == nil {
		if res == nil {
			return Dict{}
		}
		return res
	}
	res = res.Clone()
	res["Font"] = add
	return res
}

// fieldFonts is the fonts a field's text is drawn in (CPDF_BAFontMap):
// its default appearance's, from its normal appearance's resources or
// the form's, else Helvetica; then Helvetica, for what that one cannot
// show.
func (g *apGen) fieldFonts(a Dict, name Name) []*vtFont {
	d := g.d
	var obj Object
	if ap, _ := d.resolve(a["AP"]).(Dict); ap != nil {
		if n, _ := d.resolve(ap["N"]).(*Stream); n != nil {
			obj = d.resolveDict(d.resolveDict(n.Dict["Resources"])["Font"])[name]
		}
	}
	if obj == nil {
		form, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
		obj = d.resolveDict(d.resolveDict(form["DR"])["Font"])[name]
	}
	if obj != nil {
		if pf := g.font(obj); pf != nil && !pf.composite && pf.type3 == nil {
			if name == "Helvetica_00" {
				name = "F0"
			}
			return []*vtFont{g.vtFont(pf, name, obj), g.standIn("Helvetica_00")}
		}
	}
	return []*vtFont{g.standIn("Helvetica_00")}
}

// fieldText is a field's value as text (CPDF_FormField::GetValue).
func (d *Document) fieldText(a Dict, kind FieldKind) []rune {
	v := d.fieldAttr(a, "V")
	if v == nil && kind != FieldText {
		v = d.fieldAttr(a, "DV")
	}
	if arr, ok := v.(Array); ok && len(arr) > 0 {
		v = d.resolve(arr[0])
	}
	switch v := v.(type) {
	case String:
		return textString(v)
	case *Stream:
		b, _ := d.decode(v)
		return textString(b[:min(len(b), 4*maxVText)])
	}
	return nil
}

// alignment is a field's quadding: its own, its field's, else the
// form's.
func (d *Document) alignment(a Dict) int {
	q, ok := num(d.fieldAttr(a, "Q"))
	if !ok {
		form, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
		q, _ = num(d.resolve(form["Q"]))
	}
	if q < 0 || q > 2 {
		return 0
	}
	return int(q)
}

// editText writes laid out text t in its color, clipped to clip if it
// overflows (the /Tx marked content of SetAsTextField and SetAsComboBox).
func editText(w *apWriter, t *vtext, clip rect, color []float64) {
	n := len(w.b)
	w.op("/Tx BMC\nq")
	if t.overflows() {
		w.rect(clip)
		w.op("W\nn")
	}
	w.op("BT")
	textColor(w, color)
	m := len(w.b)
	t.write(w, 0, 0)
	if len(w.b) == m {
		w.b = w.b[:n]
		return
	}
	w.op("ET\nQ\nEMC")
}

// textColor sets a field's text color, black if it has none.
func textColor(w *apWriter, c []float64) {
	if !w.color(c, false) {
		w.color([]float64{0}, false)
	}
}

// textLayout is the layout of text field or combo box a's text in plate,
// as SetAsTextField and SetAsComboBox set their CPWL_EditImpl up: a text
// field's on one line centered down the box or wrapped from its top, in
// its quadding, a character a cell in a comb, at most MaxLen otherwise.
func (g *apGen) textLayout(a Dict, f *field, s *widgetStyle, plate rect, fonts []*vtFont) vtext {
	d := g.d
	t := vtext{plate: plate, fonts: fonts, size: s.da.size, valign: 1}
	if f.kind != FieldText {
		return t
	}
	t.align = d.alignment(a)
	if f.flags&FieldMultiline != 0 {
		t.multi, t.wrap, t.valign = true, true, 0
	}
	if f.flags&FieldPassword != 0 {
		t.pass = '*'
	}
	maxLen, _ := num(d.fieldAttr(a, "MaxLen"))
	if n := int(min(max(maxLen, 0), maxVText)); n > 0 {
		if f.flags&FieldComb != 0 {
			t.comb = n
		} else {
			t.limit = n
		}
	}
	return t
}

// combLines writes the lines between a comb field's n cells in plate, in
// its border's color, dashed for a dashed border (SetAsTextField).
func (s *widgetStyle) combLines(w *apWriter, plate rect, n int, dashed bool) {
	w.op("q")
	w.num(s.width)
	w.op("w")
	w.color(s.bc, true)
	if dashed {
		w.op("[3 3] 0 d")
	} else {
		w.op(" 2 J 0 j")
	}
	cw := (plate.x1 - plate.x0) / float64(n)
	for i := 1; i < n; i++ {
		x := plate.x0 + cw*float64(i)
		w.point(x, plate.y0, "m")
		w.point(x, plate.y1, "l")
		w.op("S")
	}
	w.op("Q")
}

// textField is a text field's appearance (CPDFSDK_AppStream::
// SetAsTextField): its value on one line centered down the box, or
// wrapped from the top, or a character in each comb cell with lines
// between them.
func (g *apGen) textField(a Dict, f *field, s *widgetStyle) *genAP {
	w := &apWriter{}
	s.frame(w)
	client := s.client()
	fonts := g.fieldFonts(a, s.da.font)
	t := g.textLayout(a, f, s, client, fonts)
	t.layout(g.d.fieldText(a, FieldText))
	if t.comb > 0 && (s.style == 'S' || s.style == 'D') && len(s.bc) > 0 && len(s.bc) != 2 {
		s.combLines(w, client, t.comb, s.style == 'D')
	}
	editText(w, &t, client, s.da.color)
	return g.widgetAP(w, s, a, fonts, t.usedFonts(nil))
}

// options is a choice field's options: export values and labels.
func (d *Document) options(a Dict) (values, labels [][]rune) {
	opt, _ := d.fieldAttr(a, "Opt").(Array)
	for _, o := range opt[:min(len(opt), maxAnnots)] {
		var v, l []rune
		switch o := d.resolve(o).(type) {
		case String:
			v = textString(o)
			l = v
		case Array:
			if len(o) > 0 {
				s, _ := d.resolve(o[0]).(String)
				v = textString(s)
				l = v
			}
			if len(o) > 1 {
				s, _ := d.resolve(o[1]).(String)
				l = textString(s)
			}
		}
		values, labels = append(values, v), append(labels, l)
	}
	return values, labels
}

// selected is the indices of a choice field's selected options, from
// its value, else its selected indices (CPDF_FormField::GetSelectedIndex):
// the nth value is the option the nth selected index names if that
// option has it, else the first that does; a number alone is an index.
// A number in an array is matched as empty text.
func (d *Document) selected(a Dict, values [][]rune) []int {
	var sel []int
	if ia, ok := d.fieldAttr(a, "I").(Array); ok {
		for _, x := range d.nums(ia[:min(len(ia), maxAnnots)]) {
			sel = append(sel, int(x))
		}
	}
	var out []int
	match := func(n int, o Object) {
		s, _ := d.resolve(o).(String)
		t := string(textString(s))
		if n < len(sel) && sel[n] >= 0 && sel[n] < len(values) && string(values[sel[n]]) == t {
			out = append(out, sel[n])
			return
		}
		for i, v := range values {
			if string(v) == t {
				out = append(out, i)
				return
			}
		}
	}
	v := d.fieldAttr(a, "V")
	if v == nil {
		v = d.fieldAttr(a, "I")
	}
	switch v := v.(type) {
	case Array:
		for n, o := range v[:min(len(v), maxAnnots)] {
			match(n, o)
		}
	case int64:
		out = append(out, int(v))
	case float64:
		out = append(out, int(v))
	default:
		match(0, v)
	}
	return out
}

// comboPlates are a combo box's edit box and its drop button's box, 13
// wide at the right of client (SetAsComboBox).
func comboPlates(client rect) (edit, button rect) {
	button = client
	button.x0 = button.x1 - 13
	button = button.norm()
	edit = client
	edit.x1 = button.x0
	return edit.norm(), button
}

// comboBox is a combo box's appearance (SetAsComboBox): its selected
// option's label, else its value, centered down the box, and its drop
// button.
func (g *apGen) comboBox(a Dict, f *field, s *widgetStyle) *genAP {
	d := g.d
	w := &apWriter{}
	s.frame(w)
	edit, button := comboPlates(s.client())
	fonts := g.fieldFonts(a, s.da.font)
	t := g.textLayout(a, f, s, edit, fonts)
	values, labels := d.options(a)
	text := d.fieldText(a, FieldCombo)
	if sel := d.selected(a, values); len(sel) > 0 && sel[0] >= 0 && sel[0] < len(labels) {
		text = labels[sel[0]]
	}
	t.layout(text)
	editText(w, &t, edit, s.da.color)
	dropButton(w, button)
	return g.widgetAP(w, s, a, fonts, t.usedFonts(nil))
}

// dropButton writes a combo box's drop button in box r: gray, beveled,
// a triangle down in it (GetDropButtonAppStream).
func dropButton(w *apWriter, r rect) {
	if r.x1-r.x0 <= 1e-4 || r.y1-r.y0 <= 1e-4 {
		return
	}
	w.op("q")
	w.color([]float64{220.0 / 255, 220.0 / 255, 220.0 / 255}, false)
	w.rect(r)
	w.op("f\nQ\nq\nq")
	writeBorder(w, r, 2, []float64{0}, []float64{1}, []float64{0.5}, 'B', widgetDash)
	w.op("Q\nQ")
	if r.x1-r.x0 > 6 && r.y1-r.y0 > 6 {
		cx, cy := (r.x0+r.x1)/2, (r.y0+r.y1)/2
		w.op("q\n 0 g")
		w.point(cx-3, cy+1.5, "m")
		w.point(cx+3, cy+1.5, "l")
		w.point(cx, cy-1.5, "l")
		w.point(cx-3, cy+1.5, "l")
		w.op("f\nQ")
	}
}

// listBox is a list box's appearance (SetAsListBox): its options from
// its top index down, a line each, the selected ones white on dark blue.
func (g *apGen) listBox(a Dict, s *widgetStyle) *genAP {
	d := g.d
	w := &apWriter{}
	s.frame(w)
	client := s.client()
	fonts := g.fieldFonts(a, s.da.font)
	size := s.da.size
	if size == 0 {
		size = 12
	}
	values, labels := d.options(a)
	sel := d.selected(a, values)
	top, _ := num(d.fieldAttr(a, "TI"))
	n := len(w.b)
	w.op("/Tx BMC\nq")
	w.rect(client)
	w.op("W\nn")
	m := len(w.b)
	var used []bool
	y := client.y1
	for i := max(int(top), 0); i < len(labels) && len(w.b) < maxAPBytes; i++ {
		t := vtext{plate: rect{client.x0, 0, client.x1, 0}, fonts: fonts, size: size}
		t.layout(labels[i])
		h := t.contentH
		chosen := false
		for _, j := range sel {
			chosen = chosen || j == i
		}
		if chosen {
			w.op("q")
			w.color([]float64{0, 51.0 / 255, 113.0 / 255}, false)
			w.rect(rect{client.x0, y - h, client.x1, y})
			w.op("f\nQ\nBT")
			w.color([]float64{1}, false)
		} else {
			w.op("BT")
			textColor(w, s.da.color)
		}
		t.write(w, 0, y)
		w.op("ET")
		used = t.usedFonts(used)
		y -= h
	}
	if len(w.b) == m {
		w.b = w.b[:n]
	} else {
		w.op("Q\nEMC")
	}
	return g.widgetAP(w, s, a, fonts, used)
}

// pushButton is a push button's appearance (SetAsPushButton): its
// caption centered in it. Its icon is not drawn.
func (g *apGen) pushButton(a Dict, s *widgetStyle) *genAP {
	d := g.d
	w := &apWriter{}
	s.frame(w)
	mk, _ := d.resolve(a["MK"]).(Dict)
	caption, _ := d.resolve(mk["CA"]).(String)
	size := s.da.size
	if !s.da.hasFont {
		size = 12
	}
	box := s.client()
	if fit, _ := d.resolve(mk["IF"]).(Dict); fit != nil {
		if fb, _ := d.resolve(fit["FB"]).(bool); fb {
			box = s.window
		}
	}
	fonts := g.fieldFonts(a, s.da.font)
	t := vtext{plate: box, fonts: fonts, size: size, align: 1, valign: 1}
	t.layout(textString(caption))
	n := len(w.b)
	w.op("q")
	w.rect(box)
	w.op("W n\nBT")
	textColor(w, s.da.color)
	m := len(w.b)
	t.write(w, 0, 0)
	if len(w.b) == m {
		w.b = w.b[:n]
	} else {
		w.op("ET\nQ")
	}
	return g.widgetAP(w, s, a, fonts, t.usedFonts(nil))
}

// onState is a check box's or radio button's on state: the first of its
// normal appearance's states but Off, its index among its field's
// widgets if the field has options, else Yes (CPDF_FormControl::
// GetCheckedAPState).
func (d *Document) onState(a Dict, ref Object, ap Dict) Name {
	var on Name
	if n, _ := d.resolve(ap["N"]).(Dict); n != nil {
		keys := make([]string, 0, len(n))
		for k := range n {
			if k != "Off" {
				keys = append(keys, string(k))
			}
		}
		sort.Strings(keys)
		if len(keys) > 0 {
			on = Name(keys[0])
		}
	}
	if _, ok := d.fieldAttr(a, "Opt").(Array); ok {
		i := 0
		if p, _ := d.resolve(a["Parent"]).(Dict); p != nil && a["T"] == nil {
			kids, _ := d.resolve(p["Kids"]).(Array)
			for j, k := range kids {
				if k == ref {
					i = j
				}
			}
		}
		on = Name(strconv.Itoa(i))
	}
	if on == "" {
		on = "Yes"
	}
	return on
}

// checkBox is a check box's or radio button's appearance in its current
// state (SetAsCheckBox, SetAsRadioButton): its box (or, for a round
// radio button, a circle) with, when on, its mark (MK CA's ZapfDingbats
// character: check, cross, star, circle, square or diamond) drawn as
// paths in its text color.
func (g *apGen) checkBox(a Dict, ref Object, f *field, s *widgetStyle, ap Dict) *genAP {
	d := g.d
	state, _ := d.resolve(a["AS"]).(Name)
	if state == "" {
		state = "Off"
	}
	on := d.onState(a, ref, ap)
	if state != on && state != "Off" {
		n, _ := d.resolve(ap["N"]).(Dict)
		if _, ok := d.resolve(n[state]).(*Stream); ok {
			return nil
		}
		return g.grayOutline(s.rc)
	}
	mk, _ := d.resolve(a["MK"]).(Dict)
	ca, _ := d.resolve(mk["CA"]).(String)
	mark := byte('4')
	if f.kind == FieldRadio {
		mark = 'l'
	}
	if len(ca) > 0 && (ca[0] == '4' || ca[0] == '8' || ca[0] == 'H' || ca[0] == 'l' || ca[0] == 'n' || ca[0] == 'u') {
		mark = ca[0]
	}
	w := &apWriter{}
	lt, rb := s.shades()
	if f.kind == FieldRadio && mark == 'l' {
		c := centerSquare(s.window).inset(1, 1)
		if s.style == 'B' {
			lt, rb = []float64{1}, minus(s.bg, 0.25)
		}
		if len(s.bg) > 0 && len(s.bg) != 2 {
			w.op("q")
			w.color(s.bg, false)
			circle(w, c)
			w.op("f\nQ")
		}
		circleBorder(w, c, s.width, s.bc, lt, rb, s.style)
	} else {
		s.frame(w)
	}
	if state == on {
		client := s.client()
		c := centerSquare(client)
		color := s.da.color
		switch mark {
		case 'l':
			if f.kind == FieldRadio {
				c = scaleRect(c, 0.5)
			} else {
				c = scaleRect(c, 2.0/3)
			}
		case 'n', 'u', 'H':
			c = scaleRect(c, 2.0/3)
		}
		w.op("q")
		switch mark {
		case '4':
			w.color(color, false)
			checkMark(w, c)
			w.op("f")
		case '8':
			w.color(color, true)
			w.point(c.x0, c.y1, "m")
			w.point(c.x1, c.y0, "l")
			w.point(c.x0, c.y0, "m")
			w.point(c.x1, c.y1, "l S")
		case 'l':
			w.color(color, false)
			circle(w, c)
			w.op("f")
		case 'n':
			w.color(color, false)
			w.point(c.x0, c.y1, "m")
			w.point(c.x1, c.y1, "l")
			w.point(c.x1, c.y0, "l")
			w.point(c.x0, c.y0, "l")
			w.point(c.x0, c.y1, "l f")
		case 'u':
			w.op("1 w")
			w.color(color, false)
			cx, cy := (c.x0+c.x1)/2, (c.y0+c.y1)/2
			w.point(c.x0, cy, "m")
			w.point(cx, c.y1, "l")
			w.point(c.x1, cy, "l")
			w.point(cx, c.y0, "l")
			w.point(c.x0, cy, "l f")
		case 'H':
			w.color(color, false)
			star(w, c)
			w.op("f")
		}
		w.op("Q")
	}
	return g.widgetAP(w, s, a, nil, nil)
}

// minus is c less v, a transparent one taken as white (CFX_Color's
// operator-).
func minus(c []float64, v float64) []float64 {
	if len(c) == 0 {
		c = []float64{1, 1, 1}
	}
	out := make([]float64, len(c))
	for i, x := range c {
		out[i] = max(x-v, 0)
	}
	return out
}

// centerSquare is the largest square centered in r.
func centerSquare(r rect) rect {
	h := min(r.x1-r.x0, r.y1-r.y0) / 2
	cx, cy := (r.x0+r.x1)/2, (r.y0+r.y1)/2
	return rect{cx - h, cy - h, cx + h, cy + h}
}

// scaleRect is r scaled by s about its center.
func scaleRect(r rect, s float64) rect {
	cx, cy := (r.x0+r.x1)/2, (r.y0+r.y1)/2
	hw, hh := (r.x1-r.x0)/2*s, (r.y1-r.y0)/2*s
	return rect{cx - hw, cy - hh, cx + hw, cy + hh}
}

// bezierArc is the distance of a quarter circle's control points from
// its ends, as a share of its radius (FXSYS_BEZIER).
const bezierArc = 0.5522847498308

// circle writes the ellipse in r, from its left, clockwise.
func circle(w *apWriter, r rect) {
	cx, cy := (r.x0+r.x1)/2, (r.y0+r.y1)/2
	rx, ry := (r.x1-r.x0)/2*bezierArc, (r.y1-r.y0)/2*bezierArc
	w.point(r.x0, cy, "m")
	w.num(r.x0, cy+ry, cx-rx, r.y1)
	w.point(cx, r.y1, "c")
	w.num(cx+rx, r.y1, r.x1, cy+ry)
	w.point(r.x1, cy, "c")
	w.num(r.x1, cy-ry, cx+rx, r.y0)
	w.point(cx, r.y0, "c")
	w.num(cx-rx, r.y0, r.x0, cy-ry)
	w.point(r.x0, cy, "c")
}

// halfCircle writes the upper half of the ellipse in r turned by angle
// about its center (GetAP_HalfCircle).
func halfCircle(w *apWriter, r rect, angle float64) {
	wd, ht := r.x1-r.x0, r.y1-r.y0
	c, s := math.Cos(angle), math.Sin(angle)
	w.num(c, s, -s, c, r.x0+wd/2, r.y0+ht/2)
	w.op("cm")
	rx, ry := wd/2, ht/2
	w.point(-rx, 0, "m")
	w.num(-rx, ry*bezierArc, -rx*bezierArc, ry)
	w.point(0, ry, "c")
	w.num(rx*bezierArc, ry, rx, ry*bezierArc)
	w.point(rx, 0, "c")
}

// circleBorder writes a round radio button's border
// (GetCircleBorderAppStream).
func circleBorder(w *apWriter, r rect, width float64, c, lt, rb []float64, style byte) {
	if width <= 0 {
		return
	}
	hw := width / 2
	w.op("q")
	stroke := func(lw float64, col []float64, path func()) {
		if len(col) == 0 || len(col) == 2 {
			return
		}
		w.op("q")
		w.num(lw)
		w.op("w")
		if style == 'D' && lw == width {
			w.op("[3 3] 0 d")
		}
		w.color(col, true)
		path()
		w.op("S\nQ")
	}
	switch style {
	case 'S', 'U', 'D':
		stroke(width, c, func() { circle(w, r.inset(hw, hw)) })
	case 'B', 'I':
		in := r.inset(hw*0.75, hw*0.75)
		stroke(hw, c, func() { circle(w, r) })
		stroke(hw, lt, func() { halfCircle(w, in, math.Pi/4) })
		stroke(hw, rb, func() { halfCircle(w, in, math.Pi*5/4) })
	}
	w.op("Q")
}

// checkTable is the check mark's outline, a closed run of eight cubic
// curves, as fractions of its box: each row a curve's start point and
// the two points its control points lean towards (GetAP_Check).
var checkTable = [8][3][2]float64{
	{{0.28, 0.52}, {0.27, 0.48}, {0.29, 0.40}},
	{{0.30, 0.33}, {0.31, 0.29}, {0.31, 0.28}},
	{{0.39, 0.28}, {0.49, 0.29}, {0.77, 0.67}},
	{{0.76, 0.68}, {0.78, 0.69}, {0.76, 0.75}},
	{{0.76, 0.75}, {0.73, 0.80}, {0.68, 0.75}},
	{{0.68, 0.74}, {0.68, 0.74}, {0.44, 0.47}},
	{{0.43, 0.47}, {0.40, 0.47}, {0.41, 0.58}},
	{{0.40, 0.60}, {0.28, 0.66}, {0.30, 0.56}},
}

// checkMark writes the check mark in r.
func checkMark(w *apWriter, r rect) {
	pt := func(p [2]float64) (float64, float64) {
		return p[0]*(r.x1-r.x0) + r.x0, p[1]*(r.y1-r.y0) + r.y0
	}
	x, y := pt(checkTable[0][0])
	w.point(x, y, "m")
	for i, row := range checkTable {
		x0, y0 := pt(row[0])
		x1, y1 := pt(row[1])
		x2, y2 := pt(row[2])
		nx, ny := pt(checkTable[(i+1)%len(checkTable)][0])
		w.num(x0+(x1-x0)*bezierArc, y0+(y1-y0)*bezierArc, nx+(x2-nx)*bezierArc, ny+(y2-ny)*bezierArc)
		w.point(nx, ny, "c")
	}
}

// star writes the five pointed star in r, a point up (GetAP_Star).
func star(w *apWriter, r rect) {
	radius := (r.y1 - r.y0) / (1 + math.Cos(math.Pi/5))
	cx, cy := (r.x0+r.x1)/2, (r.y0+r.y1)/2
	var px, py [5]float64
	angle := math.Pi / 10
	for i := range px {
		px[i], py[i] = cx+radius*math.Cos(angle), cy+radius*math.Sin(angle)
		angle += math.Pi * 2 / 5
	}
	w.point(px[0], py[0], "m")
	for _, i := range [...]int{2, 4, 1, 3, 0} {
		w.point(px[i], py[i], "l")
	}
}
