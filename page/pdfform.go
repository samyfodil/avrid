package page

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/samyfodil/avrid/pdf"
)

// Filling in a PDF's form in the viewer, as Chrome 143's plugin has
// PDFium's form filler do it (CPDFSDK_FormFillEnvironment, CFFL_*): a
// click or Tab focuses a field's widget, which loses its tint; a text
// field or combo box is edited in place, its caret and selection drawn
// as CPWL_Edit draws them, its value set as it loses the focus; check
// boxes and radio buttons change at once; list boxes and combo boxes
// pick with the mouse and the arrow keys. The view's document is changed
// as the form is (pdf.FormFiller), and the renderer's with it, the
// pages' tiles redrawn where they changed. What the focused field shows
// as it is edited, its focus ring and a combo box's list are objects
// only the renderer's document has.

// pdfLive numbers the objects only the renderer's document has, past
// any a file may have.
const pdfLive = 1 << 24

// pdfStop is focus on a page as a whole, Tab's stop before its widgets.
const pdfStop = -2

type pdfForm struct {
	ff *pdf.FormFiller
	// focus is the focused widget, -1 for none, or pdfStop with page the
	// page stopped at; last the widget focused last, which Tab resumes
	// after.
	focus, page, last int
	// The text of the focused text field or combo box, the caret and the
	// selection's other end in it, and how far it is scrolled.
	text          []rune
	caret, anchor int
	scroll        float64
	// changed is set when the focused field's value has changed since it
	// was focused; edits once the form has any.
	changed, edits bool
	// A choice field's selection, its list's top row, and a combo box's
	// list dropped down with its row under the keys.
	sel   []int
	top   int
	popup bool
	row   int
	// drag is set while the mouse selects in a text field.
	drag bool

	// live is what the renderer's document has that the view's does not,
	// rects the boxes in default user space of each page they show in;
	// changed the objects the view's has changed; gen counts the changes
	// sent, and pageGen is when each page last changed.
	live    map[int]pdf.Object
	rects   map[int][][4]float64
	edited  map[int]bool
	gen     uint64
	pageGen map[int]uint64
}

func (v *PDFView) formState() *pdfForm {
	f := v.liveState()
	if f == nil || f.ff == nil {
		return nil
	}
	return f
}

// liveState is the form's state, with what the renderer's document has
// that the view's does not, for the ink too in a file without a form.
func (v *PDFView) liveState() *pdfForm {
	f := &v.form
	if v.doc == nil {
		return nil
	}
	if f.live == nil {
		f.ff = v.doc.FormFiller(v.p.fc)
		f.focus, f.last = -1, -1
		f.live, f.rects, f.edited, f.pageGen = map[int]pdf.Object{}, map[int][][4]float64{}, map[int]bool{}, map[int]uint64{}
	}
	return f
}

// widget is the focused widget and its field.
func (f *pdfForm) widget() (*pdf.Widget, *pdf.Field) {
	if f == nil || f.focus < 0 {
		return nil, nil
	}
	w := &f.ff.Form.Widgets[f.focus]
	return w, &f.ff.Form.Fields[w.Field]
}

// FormFocus is what has the focus in the form, as the viewer's
// formFieldFocus has it: "text" for a text field or combo box, "non-text"
// for another widget, else "none".
func (v *PDFView) FormFocus() string {
	f := v.formState()
	_, fld := f.widget()
	if fld == nil {
		return "none"
	}
	if fld.Kind == pdf.FieldText || fld.Kind == pdf.FieldCombo {
		return "text"
	}
	return "non-text"
}

// HasEdits reports whether the form has been changed or the annotation
// mode entered, which has the viewer's download offer the file with the
// changes (viewer-download-controls' hasEdits and hasEnteredAnnotationMode).
func (v *PDFView) HasEdits() bool {
	f := v.formState()
	return f != nil && f.edits || v.ink.entered
}

// userToPage maps point x, y of page i's default user space to the page
// as the view has it, and pageToUser back.
func (v *PDFView) userToPage(i int, x, y float64) (float64, float64) {
	m := v.doc.PageMatrix(i)
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

func (v *PDFView) pageToUser(i int, x, y float64) (float64, float64) {
	m := v.doc.PageMatrix(i)
	det := m[0]*m[3] - m[1]*m[2]
	if det == 0 {
		return 0, 0
	}
	x, y = x-m[4], y-m[5]
	return (m[3]*x - m[2]*y) / det, (m[0]*y - m[1]*x) / det
}

// widgetAt is the widget at view point x, y, in device pixels, the last
// of the page's to be drawn there, and the point in its space.
func (v *PDFView) widgetAt(x, y float64) (int, float64, float64, bool) {
	f := v.formState()
	if f == nil || v.noAnnots {
		return -1, 0, 0, false
	}
	i, on := v.pageAt(x, y)
	if !on || i >= len(f.ff.Form.Order) {
		return -1, 0, 0, false
	}
	px, py, _ := v.toPage(i, x, y)
	ux, uy := v.pageToUser(i, px, py)
	order := f.ff.Form.Order[i]
	for k := len(order) - 1; k >= 0; k-- {
		w := &f.ff.Form.Widgets[order[k]]
		if w.Hidden || f.ff.Form.Fields[w.Field].Kind == pdf.FieldSignature {
			continue
		}
		if ux >= w.Rect[0] && ux < w.Rect[2] && uy >= w.Rect[1] && uy < w.Rect[3] {
			return order[k], ux - w.Rect[0], uy - w.Rect[1], true
		}
	}
	return -1, 0, 0, false
}

// FormDown takes a press of the mouse at view point x, y, clicks the
// count of it, reporting whether a widget took it: a widget focused, a
// check box toggled, a radio button set, the caret put in a text field,
// a list's option picked, a combo box's list dropped down or up. A press
// elsewhere takes the focus from the form.
func (v *PDFView) FormDown(x, y float64, clicks int, shift bool) bool {
	f := v.formState()
	if f == nil {
		return false
	}
	x, y = x*v.dpr, y*v.dpr
	if f.popup && v.popupDown(x, y) {
		return true
	}
	wi, wx, wy, ok := v.widgetAt(x, y)
	if !ok {
		v.FormBlur()
		return false
	}
	w := &f.ff.Form.Widgets[wi]
	fld := &f.ff.Form.Fields[w.Field]
	v.focusWidget(wi)
	ro := fld.Flags&pdf.FieldReadOnly != 0
	switch fld.Kind {
	case pdf.FieldCheckBox, pdf.FieldRadio:
		if !ro {
			on := v.doc.State(w) != w.On
			if !on && fld.Kind == pdf.FieldRadio && fld.Flags&pdf.FieldNoToggleToOff != 0 {
				break
			}
			v.formChanged(fld, f.ff.SetChecked(fld, wi, on))
		}
	case pdf.FieldText, pdf.FieldCombo:
		l := f.ff.Layout(fld, wi, string(f.text))
		if fld.Kind == pdf.FieldCombo && wx >= l.Plate[2] {
			if !ro {
				f.popup = !f.popup
				f.row = firstOr(f.sel, 0)
			}
			break
		}
		if fld.Kind == pdf.FieldCombo && fld.Flags&pdf.FieldEditable == 0 {
			f.caret, f.anchor = len(f.text), 0
			break
		}
		k := l.Hit(wx+f.scroll, wy)
		switch {
		case clicks == 2:
			f.anchor, f.caret = wordSpan(f.text, k)
		case clicks >= 3:
			f.anchor, f.caret = 0, len(f.text)
		case shift:
			f.caret = k
		default:
			f.caret, f.anchor = k, k
		}
		f.drag = true
	case pdf.FieldList:
		if ro {
			break
		}
		h, c := f.ff.ListRow(wi)
		if h <= 0 {
			break
		}
		rows := int((c[3] - c[1]) / h)
		if n := len(fld.Options); float64(n)*h > c[3]-c[1]+1e-4 && c[2]-c[0] > 24 && wx >= c[2]-12 {
			// The scroll bar: its buttons a row, its track a page.
			switch {
			case wy >= c[3]-12:
				f.top--
			case wy < c[1]+12:
				f.top++
			case wy > (c[1]+c[3])/2:
				f.top -= rows
			default:
				f.top += rows
			}
			f.top = max(0, min(f.top, n-rows))
			break
		}
		{
			if k := f.top + int(math.Floor((c[3]-wy)/h)); k >= 0 && k < len(fld.Options) {
				f.sel, f.row = []int{k}, k
				f.changed = true
			}
		}
	}
	v.formLive()
	return true
}

func firstOr(s []int, d int) int {
	if len(s) > 0 {
		return s[0]
	}
	return d
}

// wordSpan is the word, or the run of other characters, k is in.
func wordSpan(t []rune, k int) (int, int) {
	if len(t) == 0 {
		return 0, 0
	}
	k = min(k, len(t)-1)
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	in := word(t[k])
	a, b := k, k+1
	for a > 0 && word(t[a-1]) == in && t[a-1] != '\n' {
		a--
	}
	for b < len(t) && word(t[b]) == in && t[b] != '\n' {
		b++
	}
	return a, b
}

// FormDrag extends a text field's selection to view point x, y as the
// mouse moves pressed, reporting whether it did.
func (v *PDFView) FormDrag(x, y float64) bool {
	f := v.formState()
	w, fld := f.widget()
	if fld == nil || !f.drag {
		return false
	}
	x, y = x*v.dpr, y*v.dpr
	px, py, _ := v.toPage(w.Page, x, y)
	ux, uy := v.pageToUser(w.Page, px, py)
	l := f.ff.Layout(fld, f.focus, string(f.text))
	f.caret = l.Hit(ux-w.Rect[0]+f.scroll, uy-w.Rect[1])
	v.formLive()
	return true
}

// FormUp ends a drag.
func (v *PDFView) FormUp() {
	if f := v.formState(); f != nil {
		f.drag = false
	}
}

// focusWidget gives widget wi the focus, the one that had it losing it.
func (v *PDFView) focusWidget(wi int) {
	f := v.formState()
	if f.focus == wi {
		return
	}
	v.blur()
	f.focus, f.last = wi, wi
	w, fld := f.widget()
	f.changed, f.popup, f.drag, f.scroll, f.top = false, false, false, 0, 0
	f.text, f.sel = nil, nil
	switch fld.Kind {
	case pdf.FieldText:
		f.text = []rune(strings.ReplaceAll(v.doc.Value(fld), "\r\n", "\n"))
		f.text = []rune(strings.ReplaceAll(string(f.text), "\r", "\n"))
		f.caret, f.anchor = len(f.text), len(f.text)
	case pdf.FieldCombo, pdf.FieldList:
		f.sel = v.doc.Selected(fld)
		f.row = firstOr(f.sel, 0)
		if fld.Kind == pdf.FieldCombo {
			f.text = []rune(v.doc.Value(fld))
			if len(f.sel) > 0 {
				f.text = []rune(fld.Options[f.sel[0]].Label)
			}
			f.caret, f.anchor = len(f.text), len(f.text)
		} else {
			a, _ := v.doc.Object(w.Ref.Num).(pdf.Dict)
			if t, ok := a["TI"].(int64); ok && t > 0 {
				f.top = int(t)
			}
		}
	}
}

// blur takes the focus from the form, setting the focused field's value
// if it changed (CFFL_FormField::KillFocusForAnnot, SaveData).
func (v *PDFView) blur() {
	f := v.formState()
	_, fld := f.widget()
	if fld == nil {
		f.focus = -1
		return
	}
	if f.changed {
		switch fld.Kind {
		case pdf.FieldText:
			v.formChanged(fld, f.ff.SetText(fld, strings.ReplaceAll(string(f.text), "\n", "\r\n")))
		case pdf.FieldCombo:
			k := slices.IndexFunc(fld.Options, func(o pdf.Option) bool { return o.Label == string(f.text) })
			if k >= 0 && fld.Flags&pdf.FieldEditable == 0 {
				v.formChanged(fld, f.ff.SetSelected(fld, []int{k}))
			} else {
				v.formChanged(fld, f.ff.SetText(fld, string(f.text)))
			}
		case pdf.FieldList:
			v.formChanged(fld, f.ff.SetSelected(fld, f.sel))
		}
	}
	f.focus, f.changed, f.popup, f.drag = -1, false, false, false
}

// FormBlur takes the focus from the form, as the plugin losing it does.
func (v *PDFView) FormBlur() {
	f := v.formState()
	if f == nil || f.focus == -1 {
		return
	}
	v.blur()
	v.formLive()
}

// formChanged notes a change ch to field fld of the view's document: the
// objects to send the renderer and the widgets to redraw.
func (v *PDFView) formChanged(fld *pdf.Field, ch pdf.FieldChange) {
	f := v.formState()
	f.edits = true
	for _, n := range ch.Objects {
		f.edited[n] = true
	}
	var rects [][2]any
	for _, wi := range fld.Widgets {
		w := &f.ff.Form.Widgets[wi]
		rects = append(rects, [2]any{w.Page, w.Rect})
	}
	v.formSend(ch.Objects, rects)
}

func (v *PDFView) formLive() { v.sendLive(nil) }

// sendLive makes the objects only the renderer's document has for what
// the view shows now: the focused field as it is edited, its focus ring,
// a combo box's list, the strokes drawn; and sends them, with those it no
// longer has, having boxes extra, [page, box in default user space], drawn
// again too.
func (v *PDFView) sendLive(extra [][2]any) {
	f := v.liveState()
	if f == nil {
		return
	}
	old := f.live
	f.live = map[int]pdf.Object{}
	var rects [][2]any
	for p, rs := range f.rects {
		for _, r := range rs {
			rects = append(rects, [2]any{p, r})
		}
	}
	f.rects = map[int][][4]float64{}
	var w *pdf.Widget
	var fld *pdf.Field
	if f.ff != nil {
		w, fld = f.widget()
	}
	next := pdfLive
	add := func(o pdf.Object) int {
		next++
		f.live[next] = o
		return next
	}
	var overlays []pdf.Object
	if fld != nil {
		var ap *pdf.Stream
		switch fld.Kind {
		case pdf.FieldText, pdf.FieldCombo:
			v.scrollCaret()
			a, b := min(f.caret, f.anchor), max(f.caret, f.anchor)
			ap = f.ff.EditAppearance(fld, f.focus, pdf.FieldEdit{Text: string(f.text), Caret: f.caret, Sel0: a, Sel1: b, Scroll: f.scroll})
		case pdf.FieldList:
			ap = f.ff.ListAppearance(fld, f.focus, f.sel, f.top)
			fallthrough
		default:
			r := w.Rect
			var b bytes.Buffer
			b.WriteString("q 0 G 1 w [1] 0 d 0.5 0.5 ")
			b.WriteString(pdfNum(r[2]-r[0]+3) + " " + pdfNum(r[3]-r[1]+3) + " re S Q")
			overlays = append(overlays, pdfOverlay(&pdf.Stream{Dict: pdf.Dict{"Type": pdf.Name("XObject"), "Subtype": pdf.Name("Form"),
				"BBox": pdf.Array{0.0, 0.0, r[2] - r[0] + 4, r[3] - r[1] + 4}}, Raw: b.Bytes()}, [4]float64{r[0] - 2, r[1] - 2, r[2] + 2, r[3] + 2}, add))
		}
		if ap != nil {
			a, _ := v.doc.Object(w.Ref.Num).(pdf.Dict)
			if a != nil {
				a = a.Clone()
				aps := pdf.Dict{}
				switch o := a["AP"].(type) {
				case pdf.Dict:
					aps = o.Clone()
				case pdf.Ref:
					if d, ok := v.doc.Object(o.Num).(pdf.Dict); ok {
						aps = d.Clone()
					}
				}
				aps["N"] = pdf.Ref{Num: add(ap)}
				a["AP"] = aps
				delete(a, "AS")
				f.live[w.Ref.Num] = a
			}
		}
		if f.popup && fld.Kind == pdf.FieldCombo {
			rows := len(fld.Options)
			if s, r := f.ff.PopupAppearance(fld, f.focus, f.row, f.top, rows); s != nil {
				overlays = append(overlays, pdfOverlay(s, r, add))
			}
		}
		f.rects[w.Page] = append(f.rects[w.Page], [4]float64{w.Rect[0] - 3, w.Rect[1] - 3, w.Rect[2] + 3, w.Rect[3] + 3})
	}
	pages := map[int]pdf.Dict{}
	page := func(i int) pdf.Dict {
		if pg, ok := pages[i]; ok {
			return pg
		}
		pg, _ := v.doc.Object(v.doc.PageObject(i)).(pdf.Dict)
		pg = pg.Clone()
		pages[i] = pg
		return pg
	}
	if len(overlays) > 0 {
		if pg := page(w.Page); pg != nil {
			var annots pdf.Array
			switch a := pg["Annots"].(type) {
			case pdf.Array:
				annots = slices.Clone(a)
			case pdf.Ref:
				annots, _ = v.doc.Object(a.Num).(pdf.Array)
				annots = slices.Clone(annots)
			}
			for _, o := range overlays {
				annots = append(annots, o)
				if d, ok := f.live[o.(pdf.Ref).Num].(pdf.Dict); ok {
					if rc, ok := d["Rect"].(pdf.Array); ok && len(rc) == 4 {
						f.rects[w.Page] = append(f.rects[w.Page], [4]float64{rc[0].(float64) - 1, rc[1].(float64) - 1, rc[2].(float64) + 1, rc[3].(float64) + 1})
					}
				}
			}
			pg["Annots"] = annots
		}
	}
	for _, s := range v.ink.strokes {
		if !s.gone {
			page(s.page)
		}
	}
	for i, pg := range pages {
		if pg == nil {
			continue
		}
		if st := v.inkStrokes(i); len(st) > 0 {
			pg = v.doc.InkPage(i, pg, st, v.inkCTM(i), func(o pdf.Object) pdf.Ref { return pdf.Ref{Num: add(o)} },
				func(n int, o pdf.Object) { f.live[n] = o })
		}
		f.live[v.doc.PageObject(i)] = pg
	}
	rects = append(rects, extra...)
	for p, rs := range f.rects {
		for _, r := range rs {
			rects = append(rects, [2]any{p, r})
		}
	}
	nums := make([]int, 0, len(old)+len(f.live))
	for n := range old {
		nums = append(nums, n)
	}
	for n := range f.live {
		if _, ok := old[n]; !ok {
			nums = append(nums, n)
		}
	}
	v.formSend(nums, rects)
}

// pdfOverlay adds an annotation drawn from stream s in rectangle r, for
// the renderer's document only.
func pdfOverlay(s *pdf.Stream, r [4]float64, add func(pdf.Object) int) pdf.Object {
	ap := add(s)
	return pdf.Ref{Num: add(pdf.Dict{"Type": pdf.Name("Annot"), "Subtype": pdf.Name("Square"), "F": int64(4),
		"Rect": pdf.Array{r[0], r[1], r[2], r[3]}, "AP": pdf.Dict{"N": pdf.Ref{Num: ap}}})}
}

func pdfNum(f float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(f, 'f', 3, 64), "0"), ".")
}

// formSend sends the renderer objects nums as the view has them, and
// has the parts of pages in rects, [page, box in default user space],
// drawn again.
func (v *PDFView) formSend(nums []int, rects [][2]any) {
	f := v.liveState()
	f.gen++
	ps := make([]pdfPatch, 0, len(nums))
	for _, n := range nums {
		switch o, ok := f.live[n]; {
		case ok:
			ps = append(ps, pdfPatch{num: n, obj: o})
		case f.edited[n]:
			ps = append(ps, pdfPatch{num: n, obj: v.doc.Object(n)})
		case n > pdfLive:
			ps = append(ps, pdfPatch{num: n})
		default:
			ps = append(ps, pdfPatch{num: n, reset: true})
		}
	}
	if v.r != nil {
		v.r.patch(ps)
	}
	for _, pr := range rects {
		i, r := pr[0].(int), pr[1].([4]float64)
		f.pageGen[i] = f.gen
		v.dirty(i, r, f.gen)
	}
}

// focusRect is the focused widget's rectangle on page i, which is drawn
// untinted.
func (v *PDFView) focusRect(i int) [4]float64 {
	if v.form.ff == nil || v.form.focus < 0 {
		return [4]float64{}
	}
	w := &v.form.ff.Form.Widgets[v.form.focus]
	if w.Page != i {
		return [4]float64{}
	}
	return w.Rect
}

// dirty marks box r, in page i's default user space, to be drawn again
// in the page's tiles.
func (v *PDFView) dirty(i int, r [4]float64, gen uint64) {
	pg, _, _ := v.pageBox(i)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{r[0], r[1]}, {r[2], r[1]}, {r[0], r[3]}, {r[2], r[3]}} {
		px, py := v.userToPage(i, c[0], c[1])
		vx, vy := v.toView(i, px, py)
		x0, y0, x1, y1 = min(x0, vx), min(y0, vy), max(x1, vx), max(y1, vy)
	}
	d := [4]int{int(math.Floor(x0)) - pg.x - 1, int(math.Floor(y0)) - pg.y - 1, int(math.Ceil(x1)) - pg.x + 1, int(math.Ceil(y1)) - pg.y + 1}
	z := v.scale()
	for k := len(v.tiles) - 1; k >= 0; k-- {
		t := &v.tiles[k]
		if t.page != i {
			continue
		}
		if t.rot != v.rot || t.zoom != z {
			v.dropTile(k)
			continue
		}
		a := [4]int{max(d[0], t.x), max(d[1], t.y), min(d[2], t.x+t.w), min(d[3], t.y+t.h)}
		if a[2] <= a[0] || a[3] <= a[1] {
			continue
		}
		if t.dirty[2] > t.dirty[0] {
			a = [4]int{min(a[0], t.dirty[0]), min(a[1], t.dirty[1]), max(a[2], t.dirty[2]), max(a[3], t.dirty[3])}
		}
		t.dirty, t.dirtyGen = a, gen
	}
}

// scrollCaret scrolls a single-line field's text to show the caret, as
// CPWL_EditImpl::ScrollToCaret does.
func (v *PDFView) scrollCaret() {
	f := v.formState()
	_, fld := f.widget()
	if fld.Flags&pdf.FieldMultiline != 0 {
		return
	}
	l := f.ff.Layout(fld, f.focus, string(f.text))
	x, _ := l.Caret(f.caret)
	if x-f.scroll > l.Plate[2] {
		f.scroll = x - l.Plate[2]
	}
	if x-f.scroll < l.Plate[0] {
		f.scroll = max(0, x-l.Plate[0])
	}
}

// FormKey takes key, a KeyboardEvent's key, pressed with the focus in the
// form, reporting whether the form took it.
func (v *PDFView) FormKey(key string, shift, ctrl bool) bool {
	f := v.formState()
	if f == nil {
		return false
	}
	if key == "Tab" {
		return v.FormTab(map[bool]int{false: 1, true: -1}[shift])
	}
	w, fld := f.widget()
	if fld == nil {
		return false
	}
	ro := fld.Flags&pdf.FieldReadOnly != 0
	done := true
	switch fld.Kind {
	case pdf.FieldText:
		done = v.editKey(fld, key, shift, ctrl, ro)
	case pdf.FieldCombo:
		switch key {
		case "ArrowDown", "ArrowUp":
			if ro || len(fld.Options) == 0 {
				break
			}
			k := firstOr(f.sel, -1)
			if key == "ArrowDown" {
				k = min(k+1, len(fld.Options)-1)
			} else {
				k = max(k-1, 0)
			}
			f.sel, f.row = []int{k}, k
			f.text = []rune(fld.Options[k].Label)
			f.caret, f.anchor, f.changed = len(f.text), 0, true
		case "Enter":
			if f.popup {
				if f.row >= 0 && f.row < len(fld.Options) {
					v.pickRow(fld, f.row)
				}
				f.popup = false
			} else if !ro {
				f.popup, f.row = true, firstOr(f.sel, 0)
			}
		case "Escape":
			if !f.popup {
				return false
			}
			f.popup = false
		default:
			if fld.Flags&pdf.FieldEditable == 0 {
				return false
			}
			done = v.editKey(fld, key, shift, ctrl, ro)
		}
	case pdf.FieldList:
		switch key {
		case "ArrowDown", "ArrowUp", "Home", "End":
			if ro || len(fld.Options) == 0 {
				break
			}
			k := firstOr(f.sel, -1)
			switch key {
			case "ArrowDown":
				k = min(k+1, len(fld.Options)-1)
			case "ArrowUp":
				k = max(k-1, 0)
			case "Home":
				k = 0
			case "End":
				k = len(fld.Options) - 1
			}
			f.sel, f.row, f.changed = []int{k}, k, true
			if h, c := f.ff.ListRow(f.focus); h > 0 {
				rows := max(1, int((c[3]-c[1])/h))
				f.top = min(f.top, k)
				f.top = max(f.top, k-rows+1)
			}
		default:
			return false
		}
	case pdf.FieldCheckBox, pdf.FieldRadio:
		if key != " " {
			return false
		}
		if !ro {
			on := v.doc.State(w) != w.On
			if on || fld.Kind != pdf.FieldRadio || fld.Flags&pdf.FieldNoToggleToOff == 0 {
				v.formChanged(fld, f.ff.SetChecked(fld, f.focus, on))
			}
		}
	default:
		return false
	}
	if done {
		v.formLive()
	}
	return done
}

// pickRow sets a combo box to option k, as picking it in its list does.
func (v *PDFView) pickRow(fld *pdf.Field, k int) {
	f := v.formState()
	f.sel, f.row = []int{k}, k
	f.text = []rune(fld.Options[k].Label)
	f.caret, f.anchor, f.changed = len(f.text), 0, true
}

// popupDown takes a press at device point x, y while a combo box's list
// is down: a row picked and the list closed, a press elsewhere on the
// box handled as one, else the list closed.
func (v *PDFView) popupDown(x, y float64) bool {
	f := v.formState()
	w, fld := f.widget()
	if fld == nil {
		return false
	}
	_, r := f.ff.PopupAppearance(fld, f.focus, f.row, f.top, len(fld.Options))
	i, _ := v.pageAt(x, y)
	if i == w.Page {
		px, py, _ := v.toPage(i, x, y)
		ux, uy := v.pageToUser(i, px, py)
		if ux >= r[0] && ux < r[2] && uy >= r[1] && uy < r[3] {
			h, _ := f.ff.ListRow(f.focus)
			if k := f.top + int(math.Floor((r[3]-1-uy)/h)); h > 0 && k >= 0 && k < len(fld.Options) {
				v.pickRow(fld, k)
			}
			f.popup = false
			v.formLive()
			return true
		}
	}
	f.popup = false
	v.formLive()
	return false
}

// editKey takes a key in a text field or editable combo box, as
// CPWL_EditImpl does: the arrows, Home and End moving the caret, with
// Shift the selection too; Backspace and Delete; Enter a new line in a
// multiline field, else setting the value; Ctrl+A selecting all.
func (v *PDFView) editKey(fld *pdf.Field, key string, shift, ctrl, ro bool) bool {
	f := v.formState()
	n := len(f.text)
	move := func(k int) {
		f.caret = max(0, min(k, n))
		if !shift {
			f.anchor = f.caret
		}
	}
	a, b := min(f.caret, f.anchor), max(f.caret, f.anchor)
	switch key {
	case "ArrowLeft":
		if !shift && a != b {
			f.caret, f.anchor = a, a
			break
		}
		move(f.caret - 1)
	case "ArrowRight":
		if !shift && a != b {
			f.caret, f.anchor = b, b
			break
		}
		move(f.caret + 1)
	case "Home":
		if ctrl || fld.Flags&pdf.FieldMultiline == 0 {
			move(0)
		} else {
			k := f.caret
			for k > 0 && f.text[k-1] != '\n' {
				k--
			}
			move(k)
		}
	case "End":
		if ctrl || fld.Flags&pdf.FieldMultiline == 0 {
			move(n)
		} else {
			k := f.caret
			for k < n && f.text[k] != '\n' {
				k++
			}
			move(k)
		}
	case "ArrowUp", "ArrowDown":
		if fld.Flags&pdf.FieldMultiline == 0 {
			return true
		}
		l := f.ff.Layout(fld, f.focus, string(f.text))
		x, li := l.Caret(f.caret)
		if key == "ArrowUp" {
			li--
		} else {
			li++
		}
		if li < 0 || li >= len(l.Lines) {
			return true
		}
		move(l.Hit(x, l.Lines[li].Y))
	case "Backspace", "Delete":
		if ro {
			return true
		}
		if a == b {
			if key == "Backspace" && a > 0 {
				a--
			} else if key == "Delete" && b < n {
				b++
			}
		}
		v.replace(fld, a, b, nil)
	case "Enter":
		if fld.Flags&pdf.FieldMultiline != 0 && fld.Kind == pdf.FieldText {
			if !ro {
				v.replace(fld, a, b, []rune{'\n'})
			}
			return true
		}
		if f.changed && !ro {
			v.blurKeep()
		}
	case "a", "A":
		if !ctrl {
			return v.FormType(key)
		}
		f.anchor, f.caret = 0, n
	default:
		if ctrl || len([]rune(key)) != 1 {
			return false
		}
		return v.FormType(key)
	}
	return true
}

// blurKeep sets the focused field's value, keeping the focus, as Enter
// in a single-line field does.
func (v *PDFView) blurKeep() {
	f := v.formState()
	wi, text, caret, anchor, scroll := f.focus, f.text, f.caret, f.anchor, f.scroll
	v.blur()
	v.focusWidget(wi)
	f.text, f.caret, f.anchor, f.scroll = text, caret, anchor, scroll
}

// replace puts runes r in place of the focused field's characters a to
// b, as many of them as its MaxLen leaves room for.
func (v *PDFView) replace(fld *pdf.Field, a, b int, r []rune) {
	f := v.formState()
	if fld.Kind == pdf.FieldText && fld.MaxLen > 0 {
		room := fld.MaxLen - (len(f.text) - (b - a))
		r = r[:max(0, min(len(r), room))]
	}
	if a == b && len(r) == 0 {
		return
	}
	t := make([]rune, 0, len(f.text)-(b-a)+len(r))
	t = append(append(append(t, f.text[:a]...), r...), f.text[b:]...)
	f.text = t
	f.caret, f.anchor = a+len(r), a+len(r)
	f.changed = true
	if fld.Kind == pdf.FieldCombo {
		f.sel = nil
	}
}

// FormType types text into the focused text field or editable combo box,
// reporting whether it took it.
func (v *PDFView) FormType(text string) bool {
	f := v.formState()
	_, fld := f.widget()
	if fld == nil || !(fld.Kind == pdf.FieldText || fld.Kind == pdf.FieldCombo && fld.Flags&pdf.FieldEditable != 0) {
		return false
	}
	if fld.Flags&pdf.FieldReadOnly == 0 {
		r := []rune(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
		if fld.Flags&pdf.FieldMultiline == 0 || fld.Kind != pdf.FieldText {
			r = slices.DeleteFunc(r, func(c rune) bool { return c == '\n' })
		}
		v.replace(fld, min(f.caret, f.anchor), max(f.caret, f.anchor), r)
	}
	v.formLive()
	return true
}

// FormSelected is the text selected in the focused field, and whether a
// field that has text has the focus; cut takes it out.
func (v *PDFView) FormSelected(cut bool) (string, bool) {
	f := v.formState()
	_, fld := f.widget()
	if fld == nil || !(fld.Kind == pdf.FieldText || fld.Kind == pdf.FieldCombo) {
		return "", false
	}
	a, b := min(f.caret, f.anchor), max(f.caret, f.anchor)
	if fld.Flags&pdf.FieldPassword != 0 {
		return "", true
	}
	s := string(f.text[a:b])
	if cut && a < b && fld.Flags&pdf.FieldReadOnly == 0 {
		v.replace(fld, a, b, nil)
		v.formLive()
	}
	return strings.ReplaceAll(s, "\n", "\r\n"), true
}

// FormTab moves the focus to the next stop of the form, or the one
// before for dir -1, as Chrome's plugin has Tab go through it: each
// page's stop, then its widgets in its tab order; from none, the first
// page's stop, or the widget after the one focused last. It reports
// whether the focus stays in the form: past its last stop it leaves.
func (v *PDFView) FormTab(dir int) bool {
	f := v.formState()
	if f == nil {
		return false
	}
	var stops []int
	pages := make([]int, 0)
	for i, order := range f.ff.Form.Order {
		stops = append(stops, pdfStop)
		pages = append(pages, i)
		for _, w := range order {
			if !f.ff.Form.Widgets[w].Hidden {
				stops = append(stops, w)
				pages = append(pages, i)
			}
		}
	}
	cur := -1
	switch {
	case f.focus >= 0:
		cur = slices.Index(stops, f.focus)
	case f.focus == pdfStop:
		for k, s := range stops {
			if s == pdfStop && pages[k] == f.page {
				cur = k
			}
		}
	case f.last >= 0:
		cur = slices.Index(stops, f.last)
	}
	next := cur + dir
	if cur < 0 {
		next = 0
		if dir < 0 {
			next = len(stops) - 1
		}
	}
	if next < 0 || next >= len(stops) {
		v.FormBlur()
		return false
	}
	if stops[next] == pdfStop {
		v.blur()
		f.focus, f.page = pdfStop, pages[next]
		if v.Page() != f.page {
			v.GoTo(f.page, math.NaN(), math.NaN())
		}
	} else {
		v.focusWidget(stops[next])
		v.revealWidget(stops[next])
	}
	v.formLive()
	return true
}

// FormEnter is the plugin taking the focus from Tab, dir 1, or from
// Shift+Tab, -1: its first stop, or its last.
func (v *PDFView) FormEnter(dir int) {
	f := v.formState()
	if f == nil || f.focus != -1 {
		return
	}
	if dir < 0 {
		v.FormTab(-1)
		return
	}
	if f.last >= 0 {
		v.FormTab(1)
		return
	}
	f.focus, f.page = pdfStop, v.Page()
}

// revealWidget scrolls widget wi into view if it is not.
func (v *PDFView) revealWidget(wi int) {
	w := &v.form.ff.Form.Widgets[wi]
	px, py := v.userToPage(w.Page, w.Rect[0], w.Rect[3])
	vx, vy := v.toView(w.Page, px, py)
	if vy >= 0 && vy < float64(v.h)*v.dpr && vx >= 0 && vx < float64(v.w)*v.dpr {
		return
	}
	v.ScrollBy(0, (vy-float64(v.h)*v.dpr/2)/v.dpr)
}

// SaveEdited is the file with the form's changes, written whole as
// Chrome's viewer saves it "With your changes".
func (v *PDFView) SaveEdited() ([]byte, error) {
	if v.doc == nil {
		return nil, v.err
	}
	v.FormBlur()
	var b bytes.Buffer
	if v.hasInk() {
		err := v.saveInk(&b)
		return b.Bytes(), err
	}
	err := v.doc.Write(&b)
	return b.Bytes(), err
}

// FormFocused names what has the focus in the form: its field's name, a
// radio button's with its on state after a slash, "page N" for a page's
// stop, or "" for none.
func (v *PDFView) FormFocused() string {
	f := v.formState()
	if f == nil {
		return ""
	}
	if f.focus == pdfStop {
		return "page " + strconv.Itoa(f.page+1)
	}
	w, fld := f.widget()
	if fld == nil {
		return ""
	}
	if fld.Kind == pdf.FieldRadio {
		return fld.Name + "/" + string(w.On)
	}
	return fld.Name
}
