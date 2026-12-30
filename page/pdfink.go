package page

import (
	"bytes"
	"math"

	"github.com/samyfodil/avrid/pdf"
)

// pdfInk is the annotation (Draw) mode of Chrome 143's viewer with ink2:
// strokes drawn on the pages with a pen or a highlighter, rubbed out with
// the eraser, undone and redone, and saved into the file as page content
// (pdf_ink_module.cc and its brushes, ink_annotation_brush_mixin.ts).
type pdfInk struct {
	// on is the mode; entered is set once it has been on, which has the
	// download offer the file with changes.
	on, entered bool
	tool        string
	color       map[string][3]uint8
	size        map[string]float64
	strokes     []*pdfStroke
	undo, redo  []pdfInkAction
	// cur is the stroke being drawn, erased what the eraser being
	// dragged has rubbed out.
	cur     *pdfStroke
	erased  *pdfInkAction
	eraseAt [2]float64
	ctm     map[int][6]float64
}

type pdfStroke struct {
	page int
	pdf.InkStroke
	gone bool
}

// pdfInkAction is a stroke drawn or strokes erased, as undo takes them
// back.
type pdfInkAction struct {
	add     bool
	strokes []*pdfStroke
}

// The brushes' sizes in CSS pixels, drawn that many points by 0.75
// (pdf_ink_brush.cc; Chrome's saved strokes are 2.25 points wide for the
// pen's 3 and 6 for the highlighter's 8); and how far the eraser reaches,
// in CSS pixels, which is not measured.
const (
	pdfInkScale  = 0.75
	pdfEraserCSS = 3
)

func (v *PDFView) inkState() *pdfInk {
	k := &v.ink
	if k.tool == "" {
		k.tool = "pen"
		k.color = map[string][3]uint8{"pen": {0, 0, 0}, "highlighter": {0xf2, 0x8b, 0x82}}
		k.size = map[string]float64{"pen": 3, "highlighter": 8}
		k.ctm = map[int][6]float64{}
	}
	return k
}

// InkMode turns the annotation mode on or off, as the toolbar's Draw
// button does; the form loses the focus.
func (v *PDFView) InkMode(on bool) {
	k := v.inkState()
	if on && v.doc != nil {
		v.FormBlur()
		v.ClearSelection()
		k.entered = true
	}
	k.on = on && v.doc != nil
	k.cur, k.erased = nil, nil
}

// Inking reports whether the annotation mode is on.
func (v *PDFView) Inking() bool { return v.ink.on }

// InkBrush sets the brush, as the bottom toolbar or side panel picks it:
// tool "pen", "highlighter" or "eraser", and for the pen and the
// highlighter its color and size when given.
func (v *PDFView) InkBrush(tool string, color [3]uint8, size float64, set bool) {
	k := v.inkState()
	switch tool {
	case "pen", "highlighter", "eraser":
		k.tool = tool
	default:
		return
	}
	if set && tool != "eraser" {
		k.color[tool] = color
		if size > 0 {
			k.size[tool] = size
		}
	}
}

// InkBrushState is the brush's tool, color and size.
func (v *PDFView) InkBrushState() (string, [3]uint8, float64) {
	k := v.inkState()
	return k.tool, k.color[k.tool], k.size[k.tool]
}

// CanUndo and CanRedo report whether there is a stroke drawn or erased
// to undo or redo, which enables the toolbar's buttons.
func (v *PDFView) CanUndo() bool { return len(v.ink.undo) > 0 }
func (v *PDFView) CanRedo() bool { return len(v.ink.redo) > 0 }

// inkPoint is view point x, y in CSS pixels on page i, in its default
// user space.
func (v *PDFView) inkPoint(i int, x, y float64) [2]float64 {
	px, py, _ := v.toPage(i, x*v.dpr, y*v.dpr)
	ux, uy := v.pageToUser(i, px, py)
	return [2]float64{ux, uy}
}

// InkDown starts a stroke or the eraser at view point x, y in CSS
// pixels, reporting whether it is on a page.
func (v *PDFView) InkDown(x, y float64) bool {
	k := v.inkState()
	if !k.on || v.doc == nil {
		return false
	}
	i, on := v.pageAt(x*v.dpr, y*v.dpr)
	if !on {
		return false
	}
	p := v.inkPoint(i, x, y)
	if k.tool == "eraser" {
		k.erased = &pdfInkAction{}
		k.eraseAt = p
		v.inkErase(i, p)
		return true
	}
	c := k.color[k.tool]
	k.cur = &pdfStroke{page: i, InkStroke: pdf.InkStroke{Highlighter: k.tool == "highlighter", Color: c,
		Size: k.size[k.tool] * pdfInkScale, Points: [][2]float64{p}}}
	k.strokes = append(k.strokes, k.cur)
	v.inkSend(i, k.cur.Box())
	return true
}

// InkMove extends the stroke, or moves the eraser, to view point x, y.
func (v *PDFView) InkMove(x, y float64) bool {
	k := v.inkState()
	switch {
	case k.cur != nil:
		s := k.cur
		p := v.inkPoint(s.page, x, y)
		q := s.Points[len(s.Points)-1]
		if math.Hypot(p[0]-q[0], p[1]-q[1])*v.zoom < 0.5 {
			return false
		}
		s.Points = append(s.Points, p)
		h := s.Size/2 + 1
		v.inkSend(s.page, [4]float64{min(p[0], q[0]) - h, min(p[1], q[1]) - h, max(p[0], q[0]) + h, max(p[1], q[1]) + h})
		return true
	case k.erased != nil:
		i, on := v.pageAt(x*v.dpr, y*v.dpr)
		if !on {
			return false
		}
		p, q := v.inkPoint(i, x, y), k.eraseAt
		k.eraseAt = p
		r := pdfEraserCSS / v.zoom
		n := max(1, int(math.Ceil(math.Hypot(p[0]-q[0], p[1]-q[1])/r)))
		hit := false
		for s := 1; s <= n; s++ {
			t := float64(s) / float64(n)
			hit = v.inkErase(i, [2]float64{q[0] + t*(p[0]-q[0]), q[1] + t*(p[1]-q[1])}) || hit
		}
		return hit
	}
	return false
}

// InkUp ends the stroke or the eraser's drag, which undo can take back.
func (v *PDFView) InkUp() {
	k := v.inkState()
	if k.cur != nil {
		k.undo = append(k.undo, pdfInkAction{add: true, strokes: []*pdfStroke{k.cur}})
		k.redo = nil
	}
	if k.erased != nil && len(k.erased.strokes) > 0 {
		k.undo = append(k.undo, *k.erased)
		k.redo = nil
	}
	k.cur, k.erased = nil, nil
}

// inkErase rubs out the strokes on page i the eraser at p touches, whole
// as Chrome's eraser does.
func (v *PDFView) inkErase(i int, p [2]float64) bool {
	k := v.inkState()
	r := pdfEraserCSS / v.zoom
	var box [4]float64
	hit := false
	for _, s := range k.strokes {
		if s.page != i || s.gone || !s.Near(p[0], p[1], r) {
			continue
		}
		s.gone = true
		k.erased.strokes = append(k.erased.strokes, s)
		box = pdfUnion(box, s.Box(), hit)
		hit = true
	}
	if hit {
		v.inkSend(i, box)
	}
	return hit
}

func pdfUnion(a, b [4]float64, have bool) [4]float64 {
	if !have {
		return b
	}
	return [4]float64{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}

// InkUndo takes back the last stroke drawn or erased, InkRedo does it
// again.
func (v *PDFView) InkUndo() bool { return v.inkStep(&v.ink.undo, &v.ink.redo, false) }
func (v *PDFView) InkRedo() bool { return v.inkStep(&v.ink.redo, &v.ink.undo, true) }

func (v *PDFView) inkStep(from, to *[]pdfInkAction, again bool) bool {
	n := len(*from)
	if n == 0 || v.ink.cur != nil {
		return false
	}
	a := (*from)[n-1]
	*from = (*from)[:n-1]
	*to = append(*to, a)
	boxes := map[int][4]float64{}
	for _, s := range a.strokes {
		s.gone = a.add != again
		b, ok := boxes[s.page]
		boxes[s.page] = pdfUnion(b, s.Box(), ok)
	}
	for i, b := range boxes {
		v.inkSend(i, b)
	}
	return true
}

// inkStrokes are page i's strokes shown.
func (v *PDFView) inkStrokes(i int) []pdf.InkStroke {
	var out []pdf.InkStroke
	for _, s := range v.ink.strokes {
		if s.page == i && !s.gone {
			out = append(out, s.InkStroke)
		}
	}
	return out
}

// inkCTM is page i's InkCTM, kept.
func (v *PDFView) inkCTM(i int) [6]float64 {
	k := v.inkState()
	m, ok := k.ctm[i]
	if !ok {
		m = v.doc.InkCTM(i)
		k.ctm[i] = m
	}
	return m
}

// inkSend has the renderer draw box r of page i again with the strokes
// as they are.
func (v *PDFView) inkSend(i int, r [4]float64) {
	v.sendLive([][2]any{{i, r}})
}

// hasInk reports whether there are strokes to save.
func (v *PDFView) hasInk() bool {
	for _, s := range v.ink.strokes {
		if !s.gone {
			return true
		}
	}
	return false
}

// saveInk writes the document with its strokes added to their pages as
// Chrome saves them, leaving the view's document as it was.
func (v *PDFView) saveInk(b *bytes.Buffer) error {
	pages := map[int]bool{}
	for _, s := range v.ink.strokes {
		if !s.gone {
			pages[s.page] = true
		}
	}
	prior := map[int]pdf.Object{}
	var made []int
	for i := range v.doc.NumPages() {
		n := v.doc.PageObject(i)
		pg, _ := v.doc.Object(n).(pdf.Dict)
		if !pages[i] || pg == nil {
			continue
		}
		set := func(n int, o pdf.Object) {
			if _, ok := prior[n]; !ok {
				prior[n] = v.doc.Object(n)
			}
			v.doc.SetObject(n, o)
		}
		set(n, v.doc.InkPage(i, pg, v.inkStrokes(i), v.inkCTM(i), func(o pdf.Object) pdf.Ref {
			k := v.doc.NewObject()
			v.doc.SetObject(k, o)
			made = append(made, k)
			return pdf.Ref{Num: k}
		}, set))
	}
	err := v.doc.Write(b)
	for n, o := range prior {
		if v.form.edited[n] {
			v.doc.SetObject(n, o)
		} else {
			v.doc.ResetObject(n)
		}
	}
	for _, n := range made {
		v.doc.ResetObject(n)
	}
	return err
}
