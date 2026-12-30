package page

import (
	"math"
	"strings"
	"unicode"
	"unsafe"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/pdf"
)

// The pages of a PDF in its viewer, as Chrome 143's PDF plugin lays them
// out and draws them: each page at 96 pixels an inch times the zoom, in a
// column centered in the viewer, a shadow around each and a gap between
// them, on the viewer's dark background. The viewer's script
// (js/web/pdfviewer.js) gives it the size of the area it draws in, its
// input and its toolbar's commands; the state and the drawing are here.

// The insets around a page that its shadow is drawn in, and the gap
// between pages, in pixels at zoom 1, as PDFiumEngine's kPageShadow* and
// kBottomSeparator lay them out (Chrome's viewer's PAGE_SHADOW).
const (
	pdfInsetL, pdfInsetT, pdfInsetR, pdfInsetB = 5, 3, 5, 7
	pdfSeparator                               = 4
	pdfBackground                              = 40
)

// pdfZooms are the zoom levels zoom in and zoom out step through, the
// viewer's presetZoomFactors.
var pdfZooms = [...]float64{0.25, 1.0 / 3, 0.5, 2.0 / 3, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4, 5}

// Chrome's viewer's zoom limits.
const pdfMinZoom, pdfMaxZoom = 0.25, 5

// pdfTileBudget bounds the bytes of the page bitmaps the viewer keeps
// drawn, and pdfWholePage the bytes of one drawn whole: a larger page,
// zoomed in, is drawn only around what shows of it.
const (
	pdfTileBudget = 48 << 20
	pdfWholePage  = 16 << 20
	pdfTileMargin = 256
	pdfTexts      = 32
)

// Fitting modes: the zoom set by hand, or fitted to a page or to the
// document's width as the window changes.
const (
	pdfFitNone = iota
	pdfFitPage
	pdfFitWidth
)

// PDFView is the state of the viewer of a PDF.
type PDFView struct {
	p    *Page
	doc  *pdf.Document
	err  error
	pt   [][2]float64 // page sizes in points, as the file turns them
	rect []pdfRect    // pages' boxes at zoom 1, their insets included
	docW int
	docH int
	zoom float64
	rot  int
	fit  int
	// twoUp is whether the view shows pages side by side, two a row,
	// and noAnnots whether it leaves the annotations out.
	twoUp, noAnnots bool
	x, y            float64
	w, h            int
	// dpr is the device pixel ratio, which the view is drawn at: its
	// position and size are in CSS pixels, what it draws in device ones.
	dpr float64

	// r draws the pages; jobs are what the last paint asked it for, and
	// thumbs the thumbnails asked for, each into its canvas.
	r      *pdfRenderer
	jobs   []pdfJob
	thumbs map[int]Node

	tiles []pdfTile
	used  int
	clock uint64
	texts []pdfText

	// sel is the selection, from its anchor to its focus, character
	// indices of pages' text; on whether there is one.
	sel struct {
		on                   bool
		page0, i0, page1, i1 int
	}
	find struct {
		query string
		hits  []pdfHit
		cur   int
	}
	form pdfForm
	ink  pdfInk
}

// pdfRect is a box in the view; a page's box at zoom 1 also has its left
// and right insets, which the two-page view makes unequal.
type pdfRect struct{ x, y, w, h, il, ir int }

// pdfTile is a drawn part of a page: its box in the page's pixels at the
// zoom and rotation it was drawn at.
type pdfTile struct {
	page, rot  int
	zoom       float64
	x, y, w, h int
	s          *canvas.Surface
	used       uint64
	// dirty is the part of it, x0, y0, x1, y1, the form's changes up to
	// dirtyGen changed, to draw again.
	dirty    [4]int
	dirtyGen uint64
}

// pdfText is a page's text, its characters and runes in page memory, in
// an arena of its own given back as it goes.
type pdfText struct {
	page int
	t    *pdf.PageText
	a    *pagemem.Arena
	used uint64
}

// pdfHit is a match of a find: page's characters i0 to i1, inclusive.
type pdfHit struct{ page, i0, i1 int }

// PDFView is the viewer the page is, of its PDF, or nil if it is not
// one.
func (p *Page) PDFView() *PDFView {
	if p.opt.PDFView == nil {
		return nil
	}
	if p.pdfView == nil {
		v := &PDFView{p: p, dpr: 1}
		v.doc, v.err = openPDF(p.opt.PDFView, "")
		v.r = newPDFRenderer(p.opt.PDFView, "", p.fc)
		v.opened()
		p.pdfView = v
	}
	return p.pdfView
}

// opened lays the document out as it opened.
func (v *PDFView) opened() {
	v.pt = v.pt[:0]
	if v.err == nil {
		for i := range v.doc.NumPages() {
			w, h := v.doc.PageSize(i)
			v.pt = append(v.pt, [2]float64{w, h})
		}
	}
	v.layout()
}

// Locked reports whether the file needs a password to open, as Chrome's
// viewer asks for one (viewer-password-dialog).
func (v *PDFView) Locked() bool { return v.doc == nil && pdfLocked(v.err) }

// Unlock opens the file with password, its owner's or its user's,
// reporting whether it opened.
func (v *PDFView) Unlock(password string) bool {
	if !v.Locked() {
		return v.doc != nil
	}
	d, err := openPDF(v.p.opt.PDFView, password)
	if err != nil {
		return false
	}
	v.r.mu.Lock()
	wake := v.r.wake
	v.r.mu.Unlock()
	v.r.close()
	v.r = newPDFRenderer(v.p.opt.PDFView, password, v.p.fc)
	v.r.wake = wake
	v.doc, v.err = d, nil
	v.opened()
	if v.w > 0 {
		v.DefaultZoom()
	}
	return true
}

// Err is why the file could not be read, if it could not.
func (v *PDFView) Err() error { return v.err }

// Title is the title the document's information dictionary gives it,
// which Chrome's viewer shows in its toolbar and as its document's title
// in place of the file's name.
func (v *PDFView) Title() string {
	if v.doc == nil {
		return ""
	}
	return strings.TrimSpace(v.doc.Info()["Title"])
}

// Pages is how many pages the document has.
func (v *PDFView) Pages() int { return len(v.pt) }

// pageSize is page i's size in pixels at zoom 1, turned by the view's
// rotation: PDFium's, its points at 96 pixels an inch, truncated.
func (v *PDFView) pageSize(i int) (int, int) {
	w, h := int(v.pt[i][0]*96/72), int(v.pt[i][1]*96/72)
	if v.rot%2 == 1 {
		w, h = h, w
	}
	return w, h
}

// layout lays the pages out in a column at zoom 1, as PDFiumEngine's
// vertical layout does: each with its insets, centered in the widest's
// width, the gap between them.
func (v *PDFView) layout() {
	v.rect, v.docW, v.docH = v.rect[:0], 0, 0
	if v.twoUp {
		v.layoutTwoUp()
		return
	}
	for i := range v.pt {
		w, h := v.pageSize(i)
		v.docW = max(v.docW, w+pdfInsetL+pdfInsetR)
		if i > 0 {
			v.docH += pdfSeparator
		}
		v.rect = append(v.rect, pdfRect{0, v.docH, w + pdfInsetL + pdfInsetR, h + pdfInsetT + pdfInsetB, pdfInsetL, pdfInsetR})
		v.docH += h + pdfInsetT + pdfInsetB
	}
	for i := range v.rect {
		v.rect[i].x = (v.docW - v.rect[i].w) / 2
	}
}

// layoutTwoUp lays the pages out two a row, as PDFium's two-up layout
// does (DocumentLayout::ComputeTwoUpViewLayout): each column as wide as
// the widest page with its insets, a left page against the middle with a
// 1px inset there, a right page likewise, a lone last page in the left
// column with its usual insets, each row as tall as its taller page.
func (v *PDFView) layoutTwoUp() {
	half := 0
	for i := range v.pt {
		w, _ := v.pageSize(i)
		in := pdfInsetL + 1
		if i == len(v.pt)-1 && i%2 == 0 {
			in = pdfInsetL + pdfInsetR
		}
		half = max(half, w+in)
	}
	for i := 0; i < len(v.pt); i += 2 {
		w, h := v.pageSize(i)
		if i+1 == len(v.pt) {
			v.rect = append(v.rect, pdfRect{half - w - pdfInsetL - pdfInsetR, v.docH, w + pdfInsetL + pdfInsetR, h + pdfInsetT + pdfInsetB, pdfInsetL, pdfInsetR})
			v.docH += h + pdfInsetT + pdfInsetB
			break
		}
		w2, h2 := v.pageSize(i + 1)
		v.rect = append(v.rect, pdfRect{half - w - pdfInsetL - 1, v.docH, w + pdfInsetL + 1, h + pdfInsetT + pdfInsetB, pdfInsetL, 1},
			pdfRect{half, v.docH, w2 + 1 + pdfInsetR, h2 + pdfInsetT + pdfInsetB, 1, pdfInsetR})
		v.docH += max(h, h2) + pdfInsetT + pdfInsetB
	}
	v.docW = 2 * half
}

// SetTwoUp shows the pages two a row, or one, keeping the zoom and the
// page shown, scrolled to its box, as the viewer's two-page view does.
func (v *PDFView) SetTwoUp(on bool) {
	if on == v.twoUp {
		return
	}
	i := v.Page()
	v.twoUp = on
	v.layout()
	if v.fit != pdfFitNone {
		v.FitTo(v.fit)
	}
	if len(v.rect) > 0 {
		r := v.rect[i]
		v.ScrollTo(float64(r.x)*v.zoom, float64(r.y)*v.zoom)
	}
}

// SetAnnotations shows the annotations, or leaves them out, as the
// viewer's Annotations item does.
func (v *PDFView) SetAnnotations(on bool) {
	if on != v.noAnnots {
		return
	}
	v.noAnnots = !on
	v.dropTiles()
}

// TwoUp reports whether the view shows pages two a row.
func (v *PDFView) TwoUp() bool { return v.twoUp }

// Resize gives the view the size of the area it draws in. The first
// gives it its default zoom, Chrome's: the document's width fitted to
// the area's, but no larger than 100%; after, a view fitted to a page or
// the width is fitted again.
func (v *PDFView) Resize(w, h int, dpr float64) {
	first := v.zoom == 0
	v.w, v.h = max(w, 0), max(h, 0)
	if !(dpr > 0) || math.IsInf(dpr, 0) {
		dpr = 1
	}
	if dpr != v.dpr {
		v.dpr = dpr
		v.dropTiles()
	}
	switch {
	case first:
		v.zoom = 1
		if v.docW > 0 && v.w > 0 {
			v.zoom = math.Min(1, v.fitWidth())
		}
	case v.fit == pdfFitPage:
		v.zoom = v.fitPage(v.Page())
	case v.fit == pdfFitWidth:
		v.zoom = v.fitWidth()
	}
	v.clamp()
}

// fitWidth and fitPage are the zooms that fit the document's width and
// page i in the view, which may be below the least zoom the controls go
// to, as Chrome's viewport sets a fitting zoom without clamping it
// (viewport.ts's computeFittingZoom_; 23% for a wide two-page view).
func (v *PDFView) fitWidth() float64 {
	return fitZoom(float64(v.w) / float64(max(v.docW, 1)))
}

func (v *PDFView) fitPage(i int) float64 {
	z := v.fitWidth()
	if i < len(v.rect) {
		z = math.Min(z, float64(v.h)/float64(max(v.rect[i].h, 1)))
	}
	return fitZoom(z)
}

func fitZoom(z float64) float64 {
	if math.IsNaN(z) || z <= 0 {
		return pdfMinZoom
	}
	return math.Min(pdfMaxZoom, z)
}

func clampZoom(z float64) float64 {
	if math.IsNaN(z) || z <= 0 {
		return pdfMinZoom
	}
	return math.Max(pdfMinZoom, math.Min(pdfMaxZoom, z))
}

// Zoom is the view's zoom, 1 for 100%.
func (v *PDFView) Zoom() float64 { return v.zoom }

// Fit is the view's fitting: "page", "width" or "".
func (v *PDFView) Fit() string {
	return [...]string{"", "page", "width"}[v.fit]
}

// Position is where the view is scrolled to, in pixels.
func (v *PDFView) Position() (x, y float64) { return v.x, v.y }

// scale is the view's zoom in device pixels, the zoom times the device
// pixel ratio, as Chrome's plugin gives its engine zoom_ * device_scale_
// (PdfViewWebPlugin::RecalculateAreas).
func (v *PDFView) scale() float64 { return v.zoom * v.dpr }

// extent is the size of the document at the zoom, in pixels.
func (v *PDFView) extent() (float64, float64) {
	return math.Ceil(float64(v.docW) * v.zoom), math.Ceil(float64(v.docH) * v.zoom)
}

func (v *PDFView) clamp() {
	ew, eh := v.extent()
	v.x = math.Max(0, math.Min(v.x, ew-float64(v.w)))
	v.y = math.Max(0, math.Min(v.y, eh-float64(v.h)))
}

// ScrollTo scrolls the view to x, y, as far as the document goes.
func (v *PDFView) ScrollTo(x, y float64) {
	if !math.IsNaN(x) {
		v.x = x
	}
	if !math.IsNaN(y) {
		v.y = y
	}
	v.clamp()
}

// ScrollBy scrolls the view by dx, dy.
func (v *PDFView) ScrollBy(dx, dy float64) { v.ScrollTo(v.x+dx, v.y+dy) }

// Scrolls reports whether the document is wider and taller than the
// view, which then scrolls that way.
func (v *PDFView) Scrolls() (x, y bool) {
	ew, eh := v.extent()
	return ew > float64(v.w), eh > float64(v.h)
}

// SetZoom zooms the view to z, by hand, keeping the document's point at
// view point cx, cy where it is, or, for NaN, its point at the view's
// corner, as the viewer's setZoomInternal_ does.
func (v *PDFView) SetZoom(z, cx, cy float64) {
	z = clampZoom(z)
	if math.IsNaN(cx) {
		cx, cy = 0, 0
	}
	ox, _ := v.offset()
	ox /= v.dpr
	v.x = (v.x+cx-ox)/v.zoom*z - cx + ox
	v.y = (v.y+cy)/v.zoom*z - cy
	v.zoom, v.fit = z, pdfFitNone
	v.clamp()
}

// ZoomStep zooms in (dir 1) or out (-1) to the next of pdfZooms.
func (v *PDFView) ZoomStep(dir int) {
	next := pdfZooms[len(pdfZooms)-1]
	if dir < 0 {
		next = pdfZooms[0]
		for _, z := range pdfZooms {
			if z < v.zoom-1e-9 {
				next = z
			}
		}
	} else {
		for i := len(pdfZooms) - 1; i >= 0; i-- {
			if pdfZooms[i] > v.zoom+1e-9 {
				next = pdfZooms[i]
			}
		}
	}
	v.SetZoom(next, math.NaN(), 0)
}

// DefaultZoom zooms the view back to its default zoom.
func (v *PDFView) DefaultZoom() {
	v.SetZoom(math.Min(1, v.fitWidth()), math.NaN(), 0)
}

// FitToggle fits the view to the page shown, or, if it is fitted to it,
// to the width, as the toolbar's fit button does.
func (v *PDFView) FitToggle() {
	if v.fit == pdfFitPage {
		v.FitTo(pdfFitWidth)
	} else {
		v.FitTo(pdfFitPage)
	}
}

// FitTo fits the view to the page shown, scrolled to its top, or to the
// document's width, as the viewer's fitToPage and fitToWidth do.
func (v *PDFView) FitTo(fit int) {
	if len(v.rect) == 0 {
		return
	}
	if fit == pdfFitPage {
		i := v.Page()
		v.zoom = v.fitPage(i)
		v.x, v.y = 0, float64(v.rect[i].y)*v.zoom
	} else {
		x, y := v.x/v.zoom, v.y/v.zoom
		v.zoom = v.fitWidth()
		v.x, v.y = x*v.zoom, y*v.zoom
	}
	v.fit = fit
	v.clamp()
}

// Paged reports whether the view is fitted to a page, which page up and
// down then go a page at a time.
func (v *PDFView) Paged() bool { return v.fit == pdfFitPage }

// Rotate turns the view quarter turns clockwise, the page shown kept at
// the top.
func (v *PDFView) Rotate(quarters int) {
	i := v.Page()
	v.rot = ((v.rot+quarters)%4 + 4) % 4
	v.layout()
	v.dropTiles()
	if v.fit != pdfFitNone {
		v.FitTo(v.fit)
	}
	v.GoTo(i, math.NaN(), math.NaN())
}

// Page is the page that shows most, the viewer's getMostVisiblePage: the
// most of its own area in view.
func (v *PDFView) Page() int {
	if len(v.rect) == 0 || v.zoom == 0 {
		return 0
	}
	vx, vy, vw, vh := v.x/v.zoom, v.y/v.zoom, float64(v.w)/v.zoom, float64(v.h)/v.zoom
	best, most := 0, -1.0
	for i, r := range v.rect {
		if float64(r.y) > vy+vh {
			break
		}
		ix := math.Min(vx+vw, float64(r.x+r.w)) - math.Max(vx, float64(r.x))
		iy := math.Min(vy+vh, float64(r.y+r.h)) - math.Max(vy, float64(r.y))
		if ix <= 0 || iy <= 0 {
			continue
		}
		if a := ix * iy / float64(r.w*r.h); a > most {
			best, most = i, a
		}
	}
	return best
}

// GoTo scrolls to page i, its point x, y (pixels at zoom 1 from its
// corner) at the view's corner, the view's x kept for NaN, as the
// viewer's goToPageAndXy does.
func (v *PDFView) GoTo(i int, x, y float64) {
	if len(v.rect) == 0 {
		return
	}
	i = max(0, min(i, len(v.rect)-1))
	r := v.rect[i]
	if math.IsNaN(y) {
		y = 0
	}
	nx := math.NaN()
	if !math.IsNaN(x) {
		nx = float64(r.x+r.il) + x
		nx *= v.zoom
	}
	v.ScrollTo(nx, float64(r.y)*v.zoom+y*v.zoom)
}

// offset is the offset of the document in the view, in device pixels:
// centered across it where it is narrower, Chrome's plugin's, in whole
// pixels.
func (v *PDFView) offset() (float64, float64) {
	ew, _ := v.extent()
	if ew < float64(v.w) {
		return math.Floor((float64(v.w)*v.dpr - float64(v.docW)*v.scale()) / 2), 0
	}
	return 0, 0
}

// pageBox is page i's boxes in the view, in device pixels: the page's, which it
// is drawn into, the shadow's, and the part of the page that shows. As
// Chrome's plugin has them (PDFiumEngine::GetPDFiumRect, PaintPageShadow),
// the page's and the shadow's are the whole pixels their boxes at the
// zoom touch, and the shadow's taken in by its insets at the zoom,
// rounded up, is where the page shows.
func (v *PDFView) pageBox(i int) (page, shadow, show pdfRect) {
	r := v.rect[i]
	z := v.scale()
	ox, _ := v.offset()
	dx, dy := int(ox)-int(v.x*v.dpr), -int(v.y*v.dpr)
	w, h := v.pageSize(i)
	enclosing := func(x, y, w, h int) pdfRect {
		x0, y0 := int(math.Floor(float64(x)*z)), int(math.Floor(float64(y)*z))
		x1, y1 := int(math.Ceil(float64(x+w)*z)), int(math.Ceil(float64(y+h)*z))
		return pdfRect{x: x0 + dx, y: y0 + dy, w: x1 - x0, h: y1 - y0}
	}
	page = enclosing(r.x+r.il, r.y+pdfInsetT, w, h)
	shadow = enclosing(r.x, r.y, r.w, r.h)
	in := func(n int) int { return int(math.Ceil(float64(n) * z)) }
	show = shadow
	show.x, show.y = show.x+in(r.il), show.y+in(pdfInsetT)
	show.w -= in(r.il) + in(r.ir)
	show.h -= in(pdfInsetT) + in(pdfInsetB)
	x0, y0 := max(show.x, page.x), max(show.y, page.y)
	x1, y1 := min(show.x+show.w, page.x+page.w), min(show.y+show.h, page.y+page.h)
	show = pdfRect{x: x0, y: y0, w: max(0, x1-x0), h: max(0, y1-y0)}
	return page, shadow, show
}

// Paint draws the view onto s, sized to it in device pixels: the
// background, then each page in view with its shadow, the selection and
// the current find match over it. The parts of pages not drawn yet are
// asked of the renderer, which a paint waits for PDFRenderWait at most,
// and show white until they are drawn.
func (v *PDFView) Paint(s *canvas.Surface) {
	if v.w == 0 && v.h == 0 {
		v.Resize(s.W, s.H, 1)
	}
	v.clock++
	v.adopt()
	v.jobs = v.jobs[:0]
	v.eachPage(s.W, s.H, func(i int, page, _, show pdfRect) {
		x0, y0, x1, y1, ok := v.part(s.W, s.H, page, show)
		if !ok {
			return
		}
		t := v.findTile(i, x0, y0, x1, y1)
		if t == nil {
			v.jobs = append(v.jobs, v.job(i, page.w, page.h, x0, y0, x1, y1))
		} else if d := t.dirty; d[2] > d[0] && d[3] > d[1] {
			j := v.job(i, page.w, page.h, 0, 0, 0, 0)
			j.x, j.y, j.w, j.h, j.patch = d[0], d[1], d[2]-d[0], d[3]-d[1], true
			v.jobs = append(v.jobs, j)
		}
	})
	if len(v.jobs) > 0 {
		v.ask()
		v.r.wait(PDFRenderWait)
		v.adopt()
	}
	pix, stride := s.Pix(), s.Stride()
	for y := range s.H {
		row := pix[y*stride:][:4*s.W]
		for x := 0; x < len(row); x += 4 {
			row[x], row[x+1], row[x+2], row[x+3] = pdfBackground, pdfBackground, pdfBackground, 255
		}
	}
	v.eachPage(s.W, s.H, func(i int, page, shadow, show pdfRect) {
		v.shadow(pix, stride, s.W, s.H, show, shadow)
		v.drawPage(i, pix, stride, s.W, s.H, page, show)
		v.highlight(i, pix, stride, s.W, s.H, show)
	})
	s.Drew()
}

// shadow darkens the background in shadow box sh around page box pg, as
// Chrome's DrawPageShadow does: from the shadow box's edge in, the
// darker the farther in, over a depth half again its widest inset, its
// corners rounded (draw_utils' ShadowMatrix).
func (v *PDFView) shadow(pix []byte, stride, w, h int, pg, sh pdfRect) {
	inset := max(pg.x-sh.x, pg.y-sh.y, sh.x+sh.w-pg.x-pg.w, sh.y+sh.h-pg.y-pg.h)
	depth := float64(int(float64(inset)*1.5) + 1)
	for y := max(sh.y, 0); y < min(sh.y+sh.h, h); y++ {
		iy := float64(min(y-sh.y, sh.y+sh.h-1-y) + 1)
		inPage := y >= pg.y && y < pg.y+pg.h
		for x := max(sh.x, 0); x < min(sh.x+sh.w, w); x++ {
			if inPage && x >= pg.x && x < pg.x+pg.w {
				x = pg.x + pg.w - 1
				continue
			}
			ix := float64(min(x-sh.x, sh.x+sh.w-1-x) + 1)
			a, b := math.Max(depth-ix, 0), math.Max(depth-iy, 0)
			r := depth - math.Pow(a*a*a*a+b*b*b*b, 0.25)
			t := math.Max(0, math.Min(1, r/depth))
			dark := 20.2*t + 7.6*t*t
			c := byte(math.Max(0, math.Round(pdfBackground-dark)))
			o := y*stride + 4*x
			pix[o], pix[o+1], pix[o+2] = c, c, c
		}
	}
}

// eachPage calls fn with the boxes of each page that shows in a w×h view.
func (v *PDFView) eachPage(w, h int, fn func(i int, page, shadow, show pdfRect)) {
	for i := range v.rect {
		page, shadow, show := v.pageBox(i)
		if shadow.y >= h {
			break
		}
		if shadow.y+shadow.h <= 0 || shadow.x >= w || shadow.x+shadow.w <= 0 {
			continue
		}
		fn(i, page, shadow, show)
	}
}

// Pending reports whether pages or thumbnails are still being drawn,
// which the view shows once they are as it next paints.
func (v *PDFView) Pending() bool {
	if v.r != nil && v.r.busy() {
		return true
	}
	for k := range v.tiles {
		if t := &v.tiles[k]; t.used == v.clock && t.dirty[2] > t.dirty[0] {
			return true
		}
	}
	return false
}

// SetWake has the renderer call wake as it has drawn something.
func (v *PDFView) SetWake(wake func()) {
	if v.r != nil {
		v.r.mu.Lock()
		v.r.wake = wake
		v.r.mu.Unlock()
	}
}

// ask gives the renderer the parts of pages the view wants drawn, then
// the thumbnails.
func (v *PDFView) ask() {
	if v.r == nil || v.doc == nil {
		return
	}
	jobs := v.jobs
	for i, c := range v.thumbs {
		if !c.IsConnected() {
			delete(v.thumbs, i)
			continue
		}
		w, h := v.thumbPixels(i)
		pw, _ := v.pageSize(i)
		jobs = append(jobs, pdfJob{page: i, rot: v.rot, w: w, h: h, thumb: true, scale: float64(w) / float64(pw) * 96 / 72, noAnnots: v.noAnnots})
	}
	v.r.want(jobs)
	v.jobs = jobs[:len(v.jobs)]
}

// adopt takes what the renderer drew: the parts of pages at the view's
// zoom and rotation into tiles in page memory, the thumbnails into their
// canvases.
func (v *PDFView) adopt() {
	if v.r == nil {
		return
	}
	v.r.take(func(d pdfDone) {
		j := d.job
		if d.err != nil {
			// What was drawn of a page that failed stays, as PDFium's does.
			v.err = d.err
		}
		if d.pix == nil {
			return
		}
		if j.thumb {
			c, ok := v.thumbs[j.page]
			if !ok || j.rot != v.rot {
				return
			}
			delete(v.thumbs, j.page)
			cx := c.Canvas2D()
			if cx == nil {
				return
			}
			s := cx.Surface()
			s.Resize(j.w, j.h)
			if s.W == j.w && s.H == j.h {
				copyPix(s, d.pix, j.w, j.h)
				s.Drew()
				v.p.CanvasChanged()
			}
			return
		}
		if j.rot != v.rot || j.zoom != v.scale() || j.noAnnots != v.noAnnots {
			return
		}
		if j.patch {
			v.patchTile(j, d.pix)
			return
		}
		v.keep(j, d.pix)
	})
}

func copyPix(s *canvas.Surface, pix []byte, w, h int) {
	dst, stride := s.Pix(), s.Stride()
	for y := range h {
		copy(dst[y*stride:][:4*w], pix[4*w*y:][:4*w])
	}
}

// part is the part of a page in box pg that shows in a w×h view, in the
// page's pixels.
func (v *PDFView) part(w, h int, pg, show pdfRect) (x0, y0, x1, y1 int, ok bool) {
	x0, y0 = max(0, -pg.x, show.x-pg.x), max(0, -pg.y, show.y-pg.y)
	x1, y1 = min(pg.w, w-pg.x, show.x+show.w-pg.x), min(pg.h, h-pg.y, show.y+show.h-pg.y)
	return x0, y0, x1, y1, x1 > x0 && y1 > y0
}

// drawPage copies what is drawn of page i at the zoom into its box pg in
// the view, white where it is not drawn yet.
func (v *PDFView) drawPage(i int, pix []byte, stride, w, h int, pg, show pdfRect) {
	x0, y0, x1, y1, ok := v.part(w, h, pg, show)
	if !ok {
		return
	}
	t := v.findTile(i, x0, y0, x1, y1)
	if t == nil {
		for y := y0; y < y1; y++ {
			row := pix[(pg.y+y)*stride+4*(pg.x+x0):][:4*(x1-x0)]
			for k := range row {
				row[k] = 255
			}
		}
		return
	}
	src, ss := t.s.Pix(), t.s.Stride()
	for y := y0; y < y1; y++ {
		copy(pix[(pg.y+y)*stride+4*(pg.x+x0):][:4*(x1-x0)], src[(y-t.y)*ss+4*(x0-t.x):][:4*(x1-x0)])
	}
}

// findTile is a drawn part of page i that has its part x0, y0 to x1, y1
// at the view's zoom and rotation.
func (v *PDFView) findTile(i, x0, y0, x1, y1 int) *pdfTile {
	z := v.scale()
	for k := range v.tiles {
		t := &v.tiles[k]
		if t.page == i && t.rot == v.rot && t.zoom == z && t.x <= x0 && t.y <= y0 && t.x+t.w >= x1 && t.y+t.h >= y1 {
			t.used = v.clock
			return t
		}
	}
	return nil
}

// job is what to draw of page i, pw×ph at the zoom, to have its part x0,
// y0 to x1, y1: the whole page if it is small enough, else that part and
// a margin around it.
func (v *PDFView) job(i, pw, ph, x0, y0, x1, y1 int) pdfJob {
	j := pdfJob{page: i, rot: v.rot, zoom: v.scale(), w: pw, h: ph, pw: pw, ph: ph, noAnnots: v.noAnnots, gen: v.form.gen, focus: v.focusRect(i)}
	if 4*pw*ph > pdfWholePage {
		j.x, j.y = max(0, x0-pdfTileMargin), max(0, y0-pdfTileMargin)
		j.w, j.h = min(pw, x1+pdfTileMargin)-j.x, min(ph, y1+pdfTileMargin)-j.y
	}
	return j
}

// keep keeps the pixels of job j as a tile in page memory, the least
// recently used ones let go to keep within the budget.
func (v *PDFView) keep(j pdfJob, pix []byte) {
	size := 4 * j.w * j.h
	for v.used+size > pdfTileBudget && len(v.tiles) > 0 {
		old := 0
		for k := range v.tiles {
			if v.tiles[k].used < v.tiles[old].used {
				old = k
			}
		}
		v.dropTile(old)
	}
	s := canvas.NewSurface(v.p.mem, j.w, j.h)
	if s.W != j.w || s.H != j.h {
		s.Close()
		return
	}
	copyPix(s, pix, j.w, j.h)
	t := pdfTile{page: j.page, rot: j.rot, zoom: j.zoom, x: j.x, y: j.y, w: j.w, h: j.h, s: s, used: v.clock}
	if g := v.form.pageGen[j.page]; g > j.gen {
		// The form changed the page while it was drawn.
		t.dirty, t.dirtyGen = [4]int{t.x, t.y, t.x + t.w, t.y + t.h}, g
	}
	v.tiles = append(v.tiles, t)
	v.used += size
}

// patchTile copies the part of a tile job j drew again into it, which is
// drawn then if no change came after the job was asked.
func (v *PDFView) patchTile(j pdfJob, pix []byte) {
	for k := range v.tiles {
		t := &v.tiles[k]
		if t.page != j.page || t.rot != j.rot || t.zoom != j.zoom || j.x < t.x || j.y < t.y || j.x+j.w > t.x+t.w || j.y+j.h > t.y+t.h {
			continue
		}
		dst, ss := t.s.Pix(), t.s.Stride()
		for y := range j.h {
			copy(dst[(j.y-t.y+y)*ss+4*(j.x-t.x):][:4*j.w], pix[4*j.w*y:][:4*j.w])
		}
		if j.gen >= t.dirtyGen {
			t.dirty = [4]int{}
		}
	}
}

func (v *PDFView) dropTile(k int) {
	v.used -= 4 * v.tiles[k].w * v.tiles[k].h
	v.tiles[k].s.Close()
	v.tiles = append(v.tiles[:k], v.tiles[k+1:]...)
}

func (v *PDFView) dropTiles() {
	for len(v.tiles) > 0 {
		v.dropTile(len(v.tiles) - 1)
	}
}

// Close lets go of what the view keeps drawn, and stops its renderer.
func (v *PDFView) Close() {
	v.dropTiles()
	for _, t := range v.texts {
		t.a.Reset()
	}
	v.texts = nil
	if v.r != nil {
		v.r.close()
	}
}

// ThumbSize is the size of page i's thumbnail, the viewer's: 108 pixels
// wide if it is portrait, 140 if landscape, its height as the page's
// shape has it.
func (v *PDFView) ThumbSize(i int) (int, int) {
	if i < 0 || i >= len(v.pt) {
		return 0, 0
	}
	w, h := v.pageSize(i)
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if h >= w {
		return 108, int(math.Round(108 * float64(h) / float64(w)))
	}
	return 140, int(math.Round(140 * float64(h) / float64(w)))
}

// thumbPixels is the size of page i's thumbnail's canvas in device
// pixels, as the thumbnail bar's: its size at the device pixel ratio,
// truncated (viewer-thumbnail's paintImage).
func (v *PDFView) thumbPixels(i int) (int, int) {
	w, h := v.ThumbSize(i)
	return int(float64(w) * v.dpr), int(float64(h) * v.dpr)
}

// Thumb has page i's thumbnail drawn into canvas c, resized to it, as
// soon as the renderer has drawn it.
func (v *PDFView) Thumb(i int, c Node) {
	if w, _ := v.ThumbSize(i); w == 0 || v.doc == nil {
		return
	}
	if v.thumbs == nil {
		v.thumbs = map[int]Node{}
	}
	v.thumbs[i] = c
	v.ask()
}

// text is page i's text, read once and kept, a few pages' at a time.
func (v *PDFView) text(i int) *pdf.PageText {
	v.clock++
	for k := range v.texts {
		if v.texts[k].page == i {
			v.texts[k].used = v.clock
			return v.texts[k].t
		}
	}
	read, err := v.doc.Text(i, v.p.fc, v.p.mem)
	if err != nil || read == nil {
		read = &pdf.PageText{}
	}
	var a *pagemem.Arena
	if len(v.texts) >= pdfTexts {
		old := 0
		for k := range v.texts {
			if v.texts[k].used < v.texts[old].used {
				old = k
			}
		}
		a = v.texts[old].a
		a.Reset()
		v.texts = append(v.texts[:old], v.texts[old+1:]...)
	} else {
		a = pagemem.NewArena(v.p.mem)
	}
	t := &pdf.PageText{Chars: inPageMem(a, read.Chars), Runes: inPageMem(a, read.Runes)}
	v.texts = append(v.texts, pdfText{i, t, a, v.clock})
	return t
}

// inPageMem is a copy of s in page memory from a.
func inPageMem[T any](a *pagemem.Arena, s []T) []T {
	if len(s) == 0 {
		return nil
	}
	var z T
	size := uint64(len(s)) * uint64(unsafe.Sizeof(z))
	if size > math.MaxUint32 {
		return nil
	}
	r := a.AllocUninit(uint32(size), uint32(unsafe.Alignof(z)))
	out := unsafe.Slice((*T)(a.Memory().Ptr(r)), len(s))
	copy(out, s)
	return out
}

// toPage is view point x, y, in device pixels, in page i's space
// (points, y down, the page turned by its own rotation but not the
// view's), and toView the other way.
func (v *PDFView) toPage(i int, x, y float64) (float64, float64, bool) {
	pg, _, _ := v.pageBox(i)
	if pg.w == 0 || pg.h == 0 {
		return 0, 0, false
	}
	u, w := (x-float64(pg.x))/float64(pg.w), (y-float64(pg.y))/float64(pg.h)
	switch v.rot {
	case 1:
		u, w = w, 1-u
	case 2:
		u, w = 1-u, 1-w
	case 3:
		u, w = 1-w, u
	}
	return u * v.pt[i][0], w * v.pt[i][1], true
}

func (v *PDFView) toView(i int, x, y float64) (float64, float64) {
	pg, _, _ := v.pageBox(i)
	u, w := x/v.pt[i][0], y/v.pt[i][1]
	switch v.rot {
	case 1:
		u, w = 1-w, u
	case 2:
		u, w = 1-u, 1-w
	case 3:
		u, w = w, 1-u
	}
	return float64(pg.x) + u*float64(pg.w), float64(pg.y) + w*float64(pg.h)
}

// pageAt is the page whose box (its insets included) view point x, y is
// in, or the nearest above or below it, and whether it is on the page
// itself.
func (v *PDFView) pageAt(x, y float64) (int, bool) {
	best, dist := -1, math.Inf(1)
	for i := range v.rect {
		_, sh, pg := v.pageBox(i)
		if x >= float64(pg.x) && x < float64(pg.x+pg.w) && y >= float64(pg.y) && y < float64(pg.y+pg.h) {
			return i, true
		}
		d := math.Max(math.Max(float64(sh.y)-y, y-float64(sh.y+sh.h)), 0)
		if d < dist {
			best, dist = i, d
		}
		if float64(sh.y) > y {
			break
		}
	}
	return best, false
}

// charAt is the character of page i's text at page point px, py, or the
// nearest to it on the nearest line if near is set, as PDFium's
// CPDF_TextPage::GetIndexAtPos finds it; -1 for none.
func charAt(t *pdf.PageText, px, py float64, near bool) int {
	best, bd := -1, math.Inf(1)
	for k, c := range t.Chars {
		if c.End == c.Start {
			continue
		}
		dx := math.Max(math.Max(float64(c.X0)-px, px-float64(c.X1)), 0)
		dy := math.Max(math.Max(float64(c.Y0)-py, py-float64(c.Y1)), 0)
		if dx == 0 && dy == 0 {
			return k
		}
		if d := dy*1000 + dx; near && d < bd {
			best, bd = k, d
		}
	}
	return best
}

// Cursor is the cursor over view point x, y: a pointer over a link, a
// text cursor over text, else the default.
func (v *PDFView) Cursor(x, y float64) string {
	if v.doc == nil {
		return "default"
	}
	x, y = x*v.dpr, y*v.dpr
	if v.ink.on {
		// Chrome draws its own cursor for the brush (pdf_ink_cursor.cc).
		if _, on := v.pageAt(x, y); on {
			return "crosshair"
		}
		return "default"
	}
	if wi, _, _, ok := v.widgetAt(x, y); ok {
		// CFFL_FormField's cursors: an I-beam over a text field, a hand
		// over a button, else an arrow.
		switch v.form.ff.Form.Fields[v.form.ff.Form.Widgets[wi].Field].Kind {
		case pdf.FieldText:
			return "text"
		case pdf.FieldCheckBox, pdf.FieldRadio, pdf.FieldPushButton:
			return "pointer"
		}
		return "default"
	}
	if _, ok := v.linkAt(x, y); ok {
		return "pointer"
	}
	i, on := v.pageAt(x, y)
	if !on {
		return "default"
	}
	px, py, _ := v.toPage(i, x, y)
	if charAt(v.text(i), px, py, false) >= 0 {
		return "text"
	}
	return "default"
}

// LinkAt is the link at view point x, y.
func (v *PDFView) LinkAt(x, y float64) (pdf.Link, bool) {
	return v.linkAt(x*v.dpr, y*v.dpr)
}

func (v *PDFView) linkAt(x, y float64) (pdf.Link, bool) {
	i, on := v.pageAt(x, y)
	if !on || v.doc == nil {
		return pdf.Link{}, false
	}
	px, py, _ := v.toPage(i, x, y)
	for _, l := range v.doc.Links(i) {
		if px >= l.X0 && px <= l.X1 && py >= l.Y0 && py <= l.Y1 {
			return l, true
		}
	}
	return pdf.Link{}, false
}

// Follow scrolls to the page and point link l goes to, as the viewer's
// navigator does for a link within the document.
func (v *PDFView) Follow(l pdf.Link) {
	if l.Page < 0 || l.Page >= len(v.pt) {
		return
	}
	x, y := l.X, l.Y
	if !math.IsNaN(x) || !math.IsNaN(y) {
		// The destination's point, in the page's pixels at zoom 1 as the
		// view turns it.
		px, py := 0.0, 0.0
		if !math.IsNaN(x) {
			px = x
		}
		if !math.IsNaN(y) {
			py = y
		}
		zoom, dpr := v.zoom, v.dpr
		v.zoom, v.dpr = 1, 1
		ox, oy := v.toView(l.Page, px, py)
		pg, _, _ := v.pageBox(l.Page)
		v.zoom, v.dpr = zoom, dpr
		ox, oy = ox-float64(pg.x), oy-float64(pg.y)
		if math.IsNaN(x) {
			ox = math.NaN()
		}
		if math.IsNaN(y) {
			oy = math.NaN()
		}
		x, y = ox, oy
	}
	if !math.IsNaN(y) {
		y += pdfInsetT
	}
	v.GoTo(l.Page, x, y)
}

// Select starts (extend false) or extends the selection at view point x,
// y: by character for clicks 1, by word for 2, by line for 3.
func (v *PDFView) Select(x, y float64, clicks int, extend bool) {
	if v.doc == nil {
		return
	}
	x, y = x*v.dpr, y*v.dpr
	i, on := v.pageAt(x, y)
	if i < 0 {
		return
	}
	px, py, _ := v.toPage(i, x, y)
	t := v.text(i)
	k := charAt(t, px, py, extend || clicks > 1 || on)
	if !extend {
		v.find.cur = -1
		v.sel.on = false
		v.sel.page0, v.sel.i0, v.sel.page1, v.sel.i1 = i, k, i, k
		if clicks > 1 && k >= 0 {
			a, b := wordAt(t, k, clicks > 2)
			v.sel.i0, v.sel.i1, v.sel.on = a, b, true
		}
		return
	}
	if v.sel.i0 < 0 {
		if k < 0 {
			return
		}
		v.sel.page0, v.sel.i0 = i, k
	}
	if k < 0 {
		k = len(t.Chars) - 1
		if k < 0 {
			return
		}
	}
	v.sel.page1, v.sel.i1, v.sel.on = i, k, true
}

// wordAt is the span of characters of the word, or the line, character k
// is in.
func wordAt(t *pdf.PageText, k int, line bool) (int, int) {
	in := func(j int) bool {
		c := t.Chars[j]
		if c.End == c.Start {
			return false
		}
		r := t.Runes[c.Start]
		if line {
			return true
		}
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
	}
	// gap reports whether a generated character between j and j+1 ends
	// the span: a line break for a line, either for a word.
	gap := func(j int) bool {
		a, b := t.Chars[j], t.Chars[j+1]
		for _, r := range t.Runes[a.End:b.Start] {
			if r == '\n' || !line && r == ' ' {
				return true
			}
		}
		return false
	}
	if !in(k) {
		return k, k
	}
	a, b := k, k
	for a > 0 && in(a-1) && !gap(a-1) {
		a--
	}
	for b+1 < len(t.Chars) && in(b+1) && !gap(b) {
		b++
	}
	return a, b
}

// Outline is the document's outline, its bookmarks.
func (v *PDFView) Outline() []pdf.Bookmark {
	if v.doc == nil {
		return nil
	}
	return v.doc.Outline()
}

// GoToBookmark goes where a bookmark goes, as the viewer's
// document-outline navigation does (pdf_viewer.ts onNavigate_): to its
// zoom first if it has one, then to its point, or to its page's top.
func (v *PDFView) GoToBookmark(page int, x, y, zoom float64) {
	if page < 0 || page >= len(v.pt) {
		return
	}
	if zoom > 0 {
		v.SetZoom(zoom, math.NaN(), 0)
	}
	v.Follow(pdf.Link{Page: page, X: x, Y: y})
}

// SelectAll selects all the document's text.
func (v *PDFView) SelectAll() {
	if v.doc == nil || len(v.pt) == 0 {
		return
	}
	last := len(v.pt) - 1
	v.sel.page0, v.sel.i0 = 0, 0
	v.sel.page1, v.sel.i1 = last, len(v.text(last).Chars)-1
	v.sel.on = true
}

// ClearSelection selects nothing.
func (v *PDFView) ClearSelection() { v.sel.on = false }

// span is the selection in document order: its first page and character
// and its last.
func (v *PDFView) span() (p0, i0, p1, i1 int, ok bool) {
	s := v.sel
	if !s.on || s.i0 < 0 || s.i1 < 0 {
		return 0, 0, 0, 0, false
	}
	p0, i0, p1, i1 = s.page0, s.i0, s.page1, s.i1
	if p1 < p0 || p1 == p0 && i1 < i0 {
		p0, i0, p1, i1 = p1, i1, p0, i0
	}
	return p0, i0, p1, i1, true
}

// SelectedText is the selection's text, its pages' joined by line
// breaks, as Chrome's viewer copies it.
func (v *PDFView) SelectedText() string {
	p0, i0, p1, i1, ok := v.span()
	if !ok {
		return ""
	}
	var b strings.Builder
	for i := p0; i <= p1 && i < len(v.pt); i++ {
		t := v.text(i)
		a, z := 0, len(t.Chars)-1
		if i == p0 {
			a = i0
		}
		if i == p1 {
			z = i1
		}
		if z < a || a >= len(t.Chars) {
			continue
		}
		z = min(z, len(t.Chars)-1)
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(t.Runes[t.Chars[a].Start:t.Chars[z].End]))
	}
	return b.String()
}

// highlight darkens what is selected of page i, and the current match of
// a find, in the part show of it that shows, multiplying it by Chrome's
// PDF selection color.
func (v *PDFView) highlight(i int, pix []byte, stride, w, h int, show pdfRect) {
	spans := [2][2]int{{-1, -1}, {-1, -1}}
	if p0, i0, p1, i1, ok := v.span(); ok && i >= p0 && i <= p1 {
		a, z := 0, math.MaxInt
		if i == p0 {
			a = i0
		}
		if i == p1 {
			z = i1
		}
		spans[0] = [2]int{a, z}
	}
	if f := v.find; f.cur >= 0 && f.cur < len(f.hits) && f.hits[f.cur].page == i {
		spans[1] = [2]int{f.hits[f.cur].i0, f.hits[f.cur].i1}
	}
	if spans[0][0] < 0 && spans[1][0] < 0 {
		return
	}
	t := v.text(i)
	for _, s := range spans {
		if s[0] < 0 {
			continue
		}
		for _, r := range v.lineRects(i, t, s[0], min(s[1], len(t.Chars)-1)) {
			x0, y0 := max(r.x, show.x, 0), max(r.y, show.y, 0)
			x1, y1 := min(r.x+r.w, show.x+show.w, w), min(r.y+r.h, show.y+show.h, h)
			for y := y0; y < y1; y++ {
				row := pix[y*stride:]
				for x := x0; x < x1; x++ {
					o := 4 * x
					row[o] = byte(int(row[o]) * 153 / 255)
					row[o+1] = byte(int(row[o+1]) * 193 / 255)
					row[o+2] = byte(int(row[o+2]) * 218 / 255)
				}
			}
		}
	}
}

// lineRects is the boxes in the view of page i's characters a to z,
// those on a line joined into one, as PDFium's GetRectArray gives them.
func (v *PDFView) lineRects(i int, t *pdf.PageText, a, z int) []pdfRect {
	var out []pdfRect
	var cur [4]float64
	have := false
	flush := func() {
		if have {
			x0, y0 := v.toView(i, cur[0], cur[1])
			x1, y1 := v.toView(i, cur[2], cur[3])
			out = append(out, pdfRect{x: int(math.Floor(math.Min(x0, x1))), y: int(math.Floor(math.Min(y0, y1))),
				w: int(math.Ceil(math.Abs(x1-x0))) + 1, h: int(math.Ceil(math.Abs(y1-y0))) + 1})
		}
		have = false
	}
	for k := max(a, 0); k <= z && k < len(t.Chars); k++ {
		c := t.Chars[k]
		if c.End == c.Start {
			continue
		}
		b := [4]float64{float64(c.X0), float64(c.Y0), float64(c.X1), float64(c.Y1)}
		if have {
			overlap := math.Min(cur[3], b[3]) - math.Max(cur[1], b[1])
			if overlap < math.Min(cur[3]-cur[1], b[3]-b[1])/2 {
				flush()
			}
		}
		if !have {
			cur, have = b, true
			continue
		}
		cur = [4]float64{math.Min(cur[0], b[0]), math.Min(cur[1], b[1]), math.Max(cur[2], b[2]), math.Max(cur[3], b[3])}
	}
	flush()
	return out
}

// Find finds query in the document's text, case folded, as Chrome's
// viewer's find does, and moves to the next match after the current one
// (dir 1) or the one before (-1), 0 keeping it, scrolling it into view.
// It is the current match's index and the number of matches.
func (v *PDFView) Find(query string, dir int) (int, int) {
	if v.doc == nil {
		return -1, 0
	}
	if query != v.find.query {
		v.find.query, v.find.hits, v.find.cur = query, nil, -1
		if q := []rune(strings.ToLower(query)); len(q) > 0 {
			for i := range v.pt {
				v.find.hits = append(v.find.hits, findIn(v.text(i), i, q)...)
				if len(v.find.hits) >= 1<<16 {
					break
				}
			}
		}
		if dir == 0 {
			dir = 1
		}
	}
	n := len(v.find.hits)
	if n == 0 {
		return -1, 0
	}
	switch {
	case v.find.cur < 0:
		v.find.cur = 0
		if dir < 0 {
			v.find.cur = n - 1
		}
	case dir > 0:
		v.find.cur = (v.find.cur + 1) % n
	case dir < 0:
		v.find.cur = (v.find.cur + n - 1) % n
	}
	v.sel.on = false
	v.reveal(v.find.hits[v.find.cur])
	return v.find.cur, n
}

// EndFind ends a find: its match no longer shows.
func (v *PDFView) EndFind() { v.find.query, v.find.hits, v.find.cur = "", nil, -1 }

// findIn is the matches of q, lower-cased, in page i's text t, line
// breaks matched as spaces.
func findIn(t *pdf.PageText, i int, q []rune) []pdfHit {
	runes := make([]rune, len(t.Runes))
	for k, r := range t.Runes {
		if r == '\n' {
			r = ' '
		}
		runes[k] = unicode.ToLower(r)
	}
	// owner is the character each rune belongs to, -1 for one generated.
	owner := make([]int32, len(runes))
	for k := range owner {
		owner[k] = -1
	}
	for k, c := range t.Chars {
		for j := c.Start; j < c.End && int(j) < len(owner); j++ {
			owner[j] = int32(k)
		}
	}
	var out []pdfHit
	for s := 0; s+len(q) <= len(runes); s++ {
		match := true
		for j, r := range q {
			if runes[s+j] != r {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		a, z := -1, -1
		for j := s; j < s+len(q); j++ {
			if o := owner[j]; o >= 0 {
				if a < 0 {
					a = int(o)
				}
				z = int(o)
			}
		}
		if a >= 0 {
			out = append(out, pdfHit{i, a, z})
		}
		s += len(q) - 1
	}
	return out
}

// reveal scrolls match m into view if it is not, its line at the
// view's middle.
func (v *PDFView) reveal(m pdfHit) {
	t := v.text(m.page)
	rs := v.lineRects(m.page, t, m.i0, m.i1)
	if len(rs) == 0 {
		return
	}
	r := rs[0]
	w, h := int(float64(v.w)*v.dpr), int(float64(v.h)*v.dpr)
	if r.x >= 0 && r.y >= 0 && r.x+r.w <= w && r.y+r.h <= h {
		return
	}
	v.ScrollBy(0, float64(r.y+r.h/2-h/2)/v.dpr)
	if r.x < 0 || r.x+r.w > w {
		v.ScrollBy(float64(r.x+r.w/2-w/2)/v.dpr, 0)
	}
}
