package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/scan"
)

// maxAnnots bounds the annotations a page draws.
const maxAnnots = 1 << 12

// annotations draws the normal appearances of page i's annotations over
// its content (§12.5.5), as PDFium's CPDF_AnnotList draws them for
// Chrome's viewer: hidden, no-view and popup annotations are skipped, and
// the appearance state picks among an appearance's states.
func (r *renderer) annotations(i int) {
	d := r.d
	annots, _ := d.resolve(d.pages[i]["Annots"]).(Array)
	_, form := d.resolve(d.catalog()["AcroForm"]).(Dict)
	for k, o := range annots {
		if k >= maxAnnots || r.ops >= maxOps {
			return
		}
		a, ok := d.resolve(o).(Dict)
		if !ok {
			continue
		}
		flags, _ := num(d.resolve(a["F"]))
		if int(flags)&(2|32) != 0 {
			continue
		}
		sub, _ := d.resolve(a["Subtype"]).(Name)
		if sub == "Popup" {
			continue
		}
		ap, _ := d.resolve(a["AP"]).(Dict)
		var s *Stream
		switch n := d.resolve(ap["N"]).(type) {
		case *Stream:
			s = n
		case Dict:
			state, _ := d.resolve(a["AS"]).(Name)
			s, _ = d.resolve(n[state]).(*Stream)
		}
		rc, ok := d.rectOf(a["Rect"])
		if s == nil || !ok {
			continue
		}
		bbox, ok := d.rectOf(s.Dict["BBox"])
		if !ok {
			continue
		}
		fm := canvas.Identity
		if m := d.nums(s.Dict["Matrix"]); len(m) == 6 {
			fm = canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]}
		}
		// The form's box, through its matrix, is fitted to the
		// annotation's rectangle (§12.5.5, Algorithm 8.1).
		lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
		for _, p := range [4][2]float64{{bbox.x0, bbox.y0}, {bbox.x1, bbox.y0}, {bbox.x0, bbox.y1}, {bbox.x1, bbox.y1}} {
			x, y := fm.Apply(p[0], p[1])
			lo[0], lo[1], hi[0], hi[1] = min(lo[0], x), min(lo[1], y), max(hi[0], x), max(hi[1], y)
		}
		if hi[0] <= lo[0] || hi[1] <= lo[1] {
			continue
		}
		sx, sy := (rc.x1-rc.x0)/(hi[0]-lo[0]), (rc.y1-rc.y0)/(hi[1]-lo[1])
		r.gs = defaultGState()
		r.gs.ctm = canvas.Matrix{sx, 0, 0, sy, rc.x0 - lo[0]*sx, rc.y0 - lo[1]*sy}
		r.base = canvas.Identity
		r.path.Reset()
		r.form(s, nil)
		if sub == "Widget" && form {
			r.highlight(rc)
		}
	}
}

// formHighlight is the color Chrome's viewer has PDFium tint form
// fields with (FPDF_SetFormFieldHighlightColor and -Alpha in
// pdf/pdfium/pdfium_engine.cc: 0xFFE4DD, as BGR, at 100 of 255).
var formHighlight = rgba(0xdd/255.0, 0xe4/255.0, 1, 100/255.0)

// highlight tints form field rectangle rc, as CPDFSDK_Widget::DrawShadow
// does over the field's appearance: its device box, truncated to whole
// pixels.
func (r *renderer) highlight(rc rect) {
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
