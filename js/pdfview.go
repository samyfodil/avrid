package js

import (
	"fmt"
	"math"
	"strconv"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pdf"
	wjs "github.com/samyfodil/warp/js"
)

// pdfHost gives the script of Chrome's PDF viewer (web/pdfviewer.js),
// in the viewer's own document only, the view of its PDF (page.PDFView):
// pdf(op, args...) runs op on it.
func (r *Runtime) pdfHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	set("pdfViewer", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.page.PDFView() != nil), nil })
	set("pdf", func(c wjs.FunctionCall) (wjs.Value, error) {
		v := r.page.PDFView()
		if v == nil {
			return wjs.Value{}, nil
		}
		if !r.pdfWake {
			r.pdfWake = true
			v.SetWake(r.opt.Wake)
		}
		num := func(i int) float64 {
			f, err := c.Argument(i).ToNumber()
			if err != nil {
				return math.NaN()
			}
			return f
		}
		canvas := func(i int) page.Node {
			id, err := c.Argument(i).ToNumber()
			if err != nil {
				return page.Node{}
			}
			return r.page.NodeOf(uint32(id))
		}
		state := func() (wjs.Value, error) {
			x, y := v.Position()
			sx, sy := v.Scrolls()
			return r.vm.ToValue([]any{v.Page(), v.Zoom(), v.Fit(), x, y, sx, sy, v.Paged(), v.Pending(), v.TwoUp()})
		}
		switch c.Argument(0).String() {
		case "info":
			thumbs := make([]any, v.Pages())
			for i := range thumbs {
				w, h := v.ThumbSize(i)
				thumbs[i] = []any{w, h}
			}
			// The viewer is embedded unless its PDF document is a tab's.
			embedded := r.parent != nil && r.parent.parent != nil
			return r.vm.ToValue([]any{v.Pages(), thumbs, v.Err() != nil, v.Title(), embedded, v.Locked()})
		case "state":
			return state()
		case "resize":
			v.Resize(int(num(1)), int(num(2)), num(3))
		case "paint":
			if cx := canvas(1).Canvas2D(); cx != nil {
				v.Paint(cx.Surface())
				r.page.CanvasChanged()
			}
		case "thumb":
			v.Thumb(int(num(2)), canvas(1))
		case "scroll":
			v.ScrollBy(num(1), num(2))
		case "scrollTo":
			v.ScrollTo(num(1), num(2))
		case "zoom":
			v.SetZoom(num(1), num(2), num(3))
		case "zoomStep":
			v.ZoomStep(int(num(1)))
		case "defaultZoom":
			v.DefaultZoom()
		case "fit":
			v.FitToggle()
		case "rotate":
			v.Rotate(int(num(1)))
		case "unlock":
			return r.val(v.Unlock(c.Argument(1).String())), nil
		case "twoUp":
			v.SetTwoUp(c.Argument(1).ToBoolean())
		case "annotations":
			v.SetAnnotations(c.Argument(1).ToBoolean())
		case "properties":
			rows := v.Properties(c.Argument(1).String())
			out := make([]any, len(rows))
			for k, row := range rows {
				out[k] = []any{row[0], row[1]}
			}
			return r.vm.ToValue(out)
		case "outline":
			var items func([]pdf.Bookmark) []any
			items = func(bs []pdf.Bookmark) []any {
				out := make([]any, len(bs))
				for k, b := range bs {
					out[k] = []any{b.Title, b.Page, b.X, b.Y, b.Zoom, items(b.Children)}
				}
				return out
			}
			return r.vm.ToValue(items(v.Outline()))
		case "bookmark":
			v.GoToBookmark(int(num(1)), num(2), num(3), num(4))
		case "goTo":
			v.GoTo(int(num(1)), math.NaN(), math.NaN())
		case "cursor":
			return r.val(v.Cursor(num(1), num(2))), nil
		case "link":
			// A link within the document is followed here; one to a URL
			// is given back for the viewer to navigate to.
			l, ok := v.LinkAt(num(1), num(2))
			if !ok {
				return r.val(false), nil
			}
			if l.URI != "" {
				return r.val(l.URI), nil
			}
			v.Follow(l)
			return r.val(true), nil
		case "navigate":
			r.pdfNavigate(c.Argument(1).String())
		case "select":
			v.Select(num(1), num(2), int(num(3)), c.Argument(4).ToBoolean())
		case "selectAll":
			v.SelectAll()
		case "unselect":
			v.ClearSelection()
		case "selected":
			return r.val(v.SelectedText()), nil
		case "find":
			i, n := v.Find(c.Argument(1).String(), int(num(2)))
			return r.vm.ToValue([]any{i, n})
		case "endFind":
			v.EndFind()
		case "formDown":
			return r.val(v.FormDown(num(1), num(2), int(num(3)), c.Argument(4).ToBoolean())), nil
		case "formDrag":
			return r.val(v.FormDrag(num(1), num(2))), nil
		case "formUp":
			v.FormUp()
		case "formKey":
			return r.val(v.FormKey(c.Argument(1).String(), c.Argument(2).ToBoolean(), c.Argument(3).ToBoolean())), nil
		case "formType":
			return r.val(v.FormType(c.Argument(1).String())), nil
		case "formBlur":
			v.FormBlur()
		case "formEnter":
			v.FormEnter(int(num(1)))
		case "formFocus":
			return r.val(v.FormFocus()), nil
		case "formSelected":
			t, ok := v.FormSelected(c.Argument(1).ToBoolean())
			return r.vm.ToValue([]any{t, ok})
		case "inkMode":
			v.InkMode(c.Argument(1).ToBoolean())
		case "inkBrush":
			var rgb [3]uint8
			hex := c.Argument(2).String()
			set := len(hex) == 7 && hex[0] == '#'
			for k := range rgb {
				if set {
					n, err := strconv.ParseUint(hex[1+2*k:3+2*k], 16, 8)
					set = err == nil
					rgb[k] = uint8(n)
				}
			}
			v.InkBrush(c.Argument(1).String(), rgb, num(3), set)
		case "inkState":
			tool, rgb, size := v.InkBrushState()
			return r.vm.ToValue([]any{v.Inking(), tool, fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]), size, v.CanUndo(), v.CanRedo()})
		case "inkDown":
			return r.val(v.InkDown(num(1), num(2))), nil
		case "inkMove":
			return r.val(v.InkMove(num(1), num(2))), nil
		case "inkUp":
			v.InkUp()
		case "inkUndo":
			return r.val(v.InkUndo()), nil
		case "inkRedo":
			return r.val(v.InkRedo()), nil
		case "hasEdits":
			return r.val(v.HasEdits()), nil
		case "saveEdited":
			b, err := v.SaveEdited()
			if err != nil {
				return wjs.Value{}, nil
			}
			return r.vm.NewArrayBuffer(b)
		case "print":
			if fn := r.opt.PrintPDF; fn != nil {
				if job := v.PrintJob(c.Argument(1).String()); job != nil {
					fn(job)
					break
				}
			}
			// Else the viewer prints the PDF document it is in.
			if p := r.parent; p != nil {
				p.print()
			} else {
				r.print()
			}
		}
		return state()
	})
}

// pdfNavigate follows a link of the viewer's PDF to u, in the PDF
// document's navigable, as the viewer's navigator does for a link
// followed in the current tab.
func (r *Runtime) pdfNavigate(u string) {
	p := r.parent
	if p == nil {
		return
	}
	for _, fd := range p.frames {
		if fd.rt == r {
			p.followFrom(fd.el, u, "")
			return
		}
	}
}
