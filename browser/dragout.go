package browser

import (
	"context"
	"errors"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/window"
)

// A Dragger takes the drags the mouse takes out of a tab's page, as a
// window system takes one to other programs: StartDrag gets what the
// drag carries, as a target outside the page does, and the operations
// its source allows, as effectAllowed names them, and returns what the
// drop that ended it did with it, "copy", "move" or "link", or "none"
// where nothing took it. It runs on a goroutine of its own, the page
// going on meanwhile, its drag ending once it returns; ctx is done if
// the tab closes first. An error ends the drag as "none" does.
type Dragger interface {
	StartDrag(ctx context.Context, data window.DragData, allowed string) (effect string, err error)
}

// windowDragger is a window that takes drags out of it, as host.Window
// does, ending them with a DragEnd event.
type windowDragger interface {
	StartDrag(data window.DragData, allowed string) error
}

// errNoDrag is a drag out with nothing to take it.
var errNoDrag = errors.New("browser: nothing takes drags out of the page")

// dragOut hands the drag of the page's content the mouse is making to
// the tab's Dragger, or its window, as the mouse takes it out of the
// page.
func (b *Tab) dragOut(p *page.Page) {
	p.DragOut(func(items []page.DragItem, paths []string, allowed string) error {
		d := window.DragData{Files: paths}
		for _, it := range items {
			d.Items = append(d.Items, window.DragItem(it))
		}
		if dr := b.opt.Drag; dr != nil {
			ctx, cancel := context.WithCancel(context.Background())
			stop := b.stop
			go func() {
				select {
				case <-stop:
				case <-ctx.Done():
				}
				cancel()
			}()
			panics.Go(func() {
				defer cancel()
				effect, err := dr.StartDrag(ctx, d, allowed)
				if err != nil {
					effect = "none"
				}
				b.Do(func(p *page.Page) { p.DragOutEnd(effect) })
			}, b.logError)
			return nil
		}
		if w, ok := b.win.(windowDragger); ok {
			return w.StartDrag(d, allowed)
		}
		return errNoDrag
	})
}
