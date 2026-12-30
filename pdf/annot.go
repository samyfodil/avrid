package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/scan"
)

// maxAnnots bounds the annotations a page draws.
const maxAnnots = 1 << 12

// Annotation flags (§12.5.3).
const (
	flagInvisible = 1
	flagHidden    = 2
	flagNoView    = 32
)

// annotations draws page i's annotations over its content (§12.5.5), as
// Chrome's viewer has PDFium draw them: FPDF_RenderPageBitmap draws the
// normal appearances of all but form fields (CPDF_AnnotList, which skips
// the file's popups and makes markup ones that have none, see markup),
// then FPDF_FFLDraw the form fields', made for those that need it (see
// widget), each that can be filled in tinted after it.
func (r *renderer) annotations(i int) {
	d := r.d
	annots, _ := d.resolve(d.pages[i]["Annots"]).(Array)
	if len(annots) == 0 {
		return
	}
	gen := d.generated(i, r.fc)
	if gen.helv {
		r.fonts[helvRef] = d.loadFont(helvetica, r.fc)
	}
	_, form := d.resolve(d.catalog()["AcroForm"]).(Dict)
	for pass := range 2 {
		for k, o := range annots {
			if k >= maxAnnots || r.ops >= maxOps {
				break
			}
			a, ok := d.resolve(o).(Dict)
			if !ok {
				continue
			}
			sub, _ := d.resolve(a["Subtype"]).(Name)
			widget := sub == "Widget"
			if widget != (pass == 1) || sub == "Popup" {
				continue
			}
			flags, _ := num(d.resolve(a["F"]))
			hide := flagHidden | flagNoView
			if r.print {
				hide = flagHidden
			}
			if widget {
				hide |= flagInvisible
			}
			if int(flags)&hide != 0 || r.print && int(flags)&flagPrint == 0 {
				continue
			}
			var f *field
			if widget {
				if f = d.control(a); f == nil {
					continue
				}
			}
			var s *Stream
			var rc rect
			if g := gen.ap[k]; g != nil && !(widget && r.focused(a)) {
				s, rc, ok = g.s, g.rect, true
			} else {
				s = d.normalAppearance(a)
				rc, ok = d.rectOf(a["Rect"])
			}
			if s != nil && ok {
				r.appearance(s, rc)
			}
			if widget && form && f.shaded() && !r.print {
				if rc, ok := d.rectOf(a["Rect"]); ok {
					r.highlight(rc)
				}
			}
		}
	}
}

// normalAppearance is the stream annotation a shows (§12.5.5): its
// normal appearance, or the state of it its appearance state picks; with
// none, its value's, else Off, as PDFium's GetAnnotAP picks.
func (d *Document) normalAppearance(a Dict) *Stream {
	ap, _ := d.resolve(a["AP"]).(Dict)
	switch n := d.resolve(ap["N"]).(type) {
	case *Stream:
		return n
	case Dict:
		state, ok := d.resolve(a["AS"]).(Name)
		if !ok {
			state = "Off"
			v, _ := d.resolve(a["V"]).(Name)
			if v == "" {
				p, _ := d.resolve(a["Parent"]).(Dict)
				v, _ = d.resolve(p["V"]).(Name)
			}
			if _, ok := n[v]; ok && v != "" {
				state = v
			}
		}
		s, _ := d.resolve(n[state]).(*Stream)
		return s
	}
	return nil
}

// appearance draws form s with its box, through its matrix, fitted to
// rectangle rc (§12.5.5, Algorithm 8.1).
func (r *renderer) appearance(s *Stream, rc rect) {
	d := r.d
	bbox, ok := d.rectOf(s.Dict["BBox"])
	if !ok {
		return
	}
	fm := canvas.Identity
	if m := d.nums(s.Dict["Matrix"]); len(m) == 6 {
		fm = canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]}
	}
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, p := range [4][2]float64{{bbox.x0, bbox.y0}, {bbox.x1, bbox.y0}, {bbox.x0, bbox.y1}, {bbox.x1, bbox.y1}} {
		x, y := fm.Apply(p[0], p[1])
		lo[0], lo[1], hi[0], hi[1] = min(lo[0], x), min(lo[1], y), max(hi[0], x), max(hi[1], y)
	}
	if hi[0] <= lo[0] || hi[1] <= lo[1] {
		return
	}
	sx, sy := (rc.x1-rc.x0)/(hi[0]-lo[0]), (rc.y1-rc.y0)/(hi[1]-lo[1])
	r.resetGS()
	r.gs.ctm = canvas.Matrix{sx, 0, 0, sy, rc.x0 - lo[0]*sx, rc.y0 - lo[1]*sy}
	r.base = canvas.Identity
	r.path.Reset()
	r.form(s, nil)
}

// formHighlight is the color Chrome's viewer has PDFium tint form
// fields with (FPDF_SetFormFieldHighlightColor and -Alpha in
// pdf/pdfium/pdfium_engine.cc: 0xFFE4DD, as BGR, at 100 of 255).
var formHighlight = rgba(0xdd/255.0, 0xe4/255.0, 1, 100/255.0)

// highlight tints form field rectangle rc, as CPDFSDK_Widget::DrawShadow
// does over the field's appearance: its device box, truncated to whole
// pixels.
func (r *renderer) highlight(rc rect) {
	if r.focus == [4]float64{rc.x0, rc.y0, rc.x1, rc.y1} {
		return
	}
	x0, y0 := r.dev.Apply(rc.x0, rc.y0)
	x1, y1 := r.dev.Apply(rc.x1, rc.y1)
	x0, x1 = math.Trunc(min(x0, x1)), math.Trunc(max(x0, x1))
	y0, y1 = math.Trunc(min(y0, y1)), math.Trunc(max(y0, y1))
	var p canvas.Path
	p.Rect(x0, y0, x1-x0, y1-y0)
	r.c.SetTransform(1, 0, 0, 1, 0, 0)
	r.c.SetOp(canvas.OpSourceOver)
	r.c.SetFill(canvas.Paint{Color: formHighlight})
	r.c.FillPath(&p, scan.NonZero)
}

// A genAP is an appearance made for an annotation: a form to draw fitted
// to rect.
type genAP struct {
	s    *Stream
	rect rect
}

// pageAP is the appearances made for a page's annotations, by their
// index; helv is set when one of them uses the stand-in font.
type pageAP struct {
	ap   map[int]*genAP
	helv bool
	size int
}

// maxGenBytes bounds the content of the appearances a document keeps.
const maxGenBytes = 16 << 20

// generated is the appearances made for page i's annotations that need
// one, made once and kept.
func (d *Document) generated(i int, fc *font.Cache) *pageAP {
	if p, ok := d.genAP[i]; ok {
		return p
	}
	p := &pageAP{ap: map[int]*genAP{}}
	annots, _ := d.resolve(d.pages[i]["Annots"]).(Array)
	g := apGen{d: d, fc: fc, fonts: map[Ref]*pdfFont{}}
	for k, o := range annots {
		if k >= maxAnnots {
			break
		}
		a, ok := d.resolve(o).(Dict)
		if !ok {
			continue
		}
		var ap *genAP
		if sub, _ := d.resolve(a["Subtype"]).(Name); sub == "Widget" {
			ap = g.widget(a, o)
		} else {
			ap = g.markup(a, sub)
		}
		if ap != nil {
			p.ap[k] = ap
			p.size += len(ap.s.Raw)
		}
	}
	p.helv = g.helv
	if d.genAP == nil || d.genSize+p.size > maxGenBytes {
		d.genAP, d.genSize = map[int]*pageAP{}, 0
	}
	d.genAP[i] = p
	d.genSize += p.size
	return p
}

// focused reports whether widget a is the one the form filler is
// editing, which is drawn from the appearance it is given.
func (r *renderer) focused(a Dict) bool {
	rc, ok := r.d.rectOf(a["Rect"])
	return ok && r.focus == [4]float64{rc.x0, rc.y0, rc.x1, rc.y1}
}

// flagPrint is an annotation's Print flag (§12.5.3), which PDFium prints
// only those with.
const flagPrint = 4
