package js

import (
	"context"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// PrepareShot readies the window whose document is doc for a screenshot
// as Playwright readies each frame: style, a style sheet, put last in the
// document and in each of its open shadow roots, and with stop, CSS
// animations and transitions that end finished and the others canceled,
// as are those that start until RestoreShot.
func (r *Runtime) PrepareShot(doc page.Node, style string, stop bool) error {
	if r.outside() {
		return r.in(func() error { return r.PrepareShot(doc, style, stop) })
	}
	return r.shotOp(doc, 0, nil, style, stop)
}

// MaskShot lays Playwright's mask over els, in the window whose document
// is doc: a glass pane over the page that holds a box of color at the
// bounding client rect of each.
func (r *Runtime) MaskShot(doc page.Node, els []page.Node, color string) error {
	if r.outside() {
		return r.in(func() error { return r.MaskShot(doc, els, color) })
	}
	return r.shotOp(doc, 1, els, color, false)
}

// RestoreShot takes MaskShot's mask away from the window whose document
// is doc and undoes PrepareShot there.
func (r *Runtime) RestoreShot(doc page.Node) error {
	if r.outside() {
		return r.in(func() error { return r.RestoreShot(doc) })
	}
	return r.shotOp(doc, 2, nil, "", false)
}

func (r *Runtime) shotOp(doc page.Node, op int, els []page.Node, style string, stop bool) error {
	fn := r.shot
	if b := r.blankIn(doc); b != nil {
		fn = b.shot
	}
	r.taskBegins()
	defer r.taskEnds()
	return r.vm.RunContext(context.Background(), func() error {
		vs := make([]wjs.Value, len(els))
		for i, n := range els {
			var err error
			if vs[i], err = r.Value(n); err != nil {
				return err
			}
		}
		arr, err := r.vm.NewArray(vs...)
		if err != nil {
			return err
		}
		_, err = fn.Call(wjs.Value{}, r.val(op), arr, r.val(style), r.val(stop))
		return err
	})
}
