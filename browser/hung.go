package browser

import (
	"html"
	"image"
	"time"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// hungDelay is how long the input given a tab's page may wait for it
// before the tab asks whether to wait on, as Chrome's renderer hang
// watcher waits input::kHungRendererDelay for its input to be acked.
var hungDelay = 15 * time.Second

// The size of the Page Unresponsive dialog, px.
const hungW, hungH = 400, 156

const hungHTML = `<!doctype html><html><head><style>
html, body { margin: 0; height: 100%; overflow: hidden }
body {
	box-sizing: border-box; padding: 20px 24px 16px; background: #fff; border: 1px solid #c7c9cc;
	border-radius: 8px; font: 13px sans-serif; color: #3c4043;
}
h1 { margin: 0 0 12px; font: 500 15px sans-serif; color: #202124 }
p { margin: 0 0 8px }
.page { margin-bottom: 18px; color: #5f6368; white-space: nowrap; overflow: hidden; text-overflow: ellipsis }
.acts { display: flex; justify-content: flex-end; gap: 8px }
button {
	height: 32px; padding: 0 16px; border: 1px solid #dadce0; border-radius: 16px; background: #fff;
	color: #1a73e8; font: 500 13px sans-serif;
}
#wait { background: #1a73e8; border-color: #1a73e8; color: #fff }
</style></head><body>
<h1>Page Unresponsive</h1><p>You can wait for it to become responsive or exit the page.</p>
<p class=page>`

// hungPage is the dialog's document, for the page titled title.
func hungPage(title string) []byte {
	return []byte(hungHTML + html.EscapeString(title) +
		`</p><div class=acts><button id=exit>Exit page</button><button id=wait>Wait</button></div></body></html>`)
}

// A hungDialog is the Page Unresponsive dialog, a page of its own the tab
// draws over its page at at, from which answer is what was clicked.
type hungDialog struct {
	p       *page.Page
	at      image.Point
	pressed bool
	answer  string
	// under is the frame's pixels the dialog covers, on the CPU.
	under []byte
}

// askHung shows the Page Unresponsive dialog over the page whose input
// has waited hungDelay, at a safe point of the script that keeps its
// goroutine from it, as Chrome shows HungRendererDialogView: Wait asks
// again once the input has waited as long again, Exit page stops the
// script and shows a page saying so in its place (exited), and the page
// taking its input closes it.
func (b *Tab) askHung() {
	m := b.main
	if b.hung != nil || m == nil || b.chrome == nil || b.fullscreen || b.settling {
		return
	}
	p, err := page.Open(hungPage(b.title), page.Options{Width: hungW, Height: hungH, MinHeight: hungH, MaxHeight: hungH})
	if err != nil {
		b.logError(err)
		return
	}
	d := &hungDialog{p: p, at: image.Pt(max((b.w-hungW)/2, 0), b.barH()+8)}
	for _, id := range []string{"exit", "wait"} {
		p.ElementByID(id).AddEventListener("click", func(*page.Event) { d.answer = id }, page.ListenerOptions{})
	}
	b.hung = d
	b.presentHung(true)
}

// hungMouse hands the dialog mouse event e, if it is the dialog's: one
// over it, or the rest of a press that began there.
func (b *Tab) hungMouse(e window.Event) bool {
	d := b.hung
	if d == nil || !d.pressed && (b.pressed != nowhere || !image.Pt(int(e.X), int(e.Y)).In(image.Rectangle{Min: d.at, Max: d.at.Add(image.Pt(hungW, hungH))})) {
		return false
	}
	x, y, m := e.X-float64(d.at.X), e.Y-float64(d.at.Y), page.Mods(e.Mods)
	switch e.Kind {
	case window.MouseMove:
		d.p.MouseMove(x, y, m)
	case window.MouseDown:
		d.pressed = true
		d.p.MouseDown(x, y, e.Button, 1, m)
	case window.MouseUp:
		d.pressed = false
		d.p.MouseUp(x, y, e.Button, m)
	}
	return true
}

// answerHung does what the dialog's button clicked asks, or shows the
// dialog again if that changed it.
func (b *Tab) answerHung() {
	d := b.hung
	if d == nil {
		return
	}
	switch d.answer {
	case "wait":
		b.closeHung(true)
		m := b.main
		m.mu.Lock()
		if !m.queuedAt.IsZero() {
			m.queuedAt = mono.Now()
		}
		m.hungAsked = false
		m.mu.Unlock()
	case "exit":
		b.closeHung(true)
		b.exiting.Store(true)
		b.stopScripts()
	default:
		if d.p.Dirty() {
			b.presentHung(false)
		}
	}
}

// presentHung shows the dialog over the frame last shown, first saving
// what it covers if first.
func (b *Tab) presentHung(first bool) {
	d, m := b.hung, b.main
	m.show(func() {
		if d.p.Dirty() {
			d.p.Render()
		}
		img := d.p.Image()
		r := image.Rectangle{Min: d.at, Max: d.at.Add(img.Rect.Size())}
		if c := b.gpu; c != nil {
			if c.Draw(b.hungLayers()) == nil {
				c.Present()
			}
			return
		}
		f := b.frame
		if f == nil {
			return
		}
		r = r.Intersect(f.Rect)
		if first {
			d.under = d.under[:0]
			for y := r.Min.Y; y < r.Max.Y; y++ {
				d.under = append(d.under, f.Pix[f.PixOffset(r.Min.X, y):f.PixOffset(r.Max.X, y)]...)
			}
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			copy(f.Pix[f.PixOffset(r.Min.X, y):f.PixOffset(r.Max.X, y)], img.Pix[img.PixOffset(r.Min.X-d.at.X, y-d.at.Y):])
		}
		if err := b.win.Show(f, image.Point{}); err != nil {
			b.logError(err)
		}
	})
	if err := <-m.shown; err != nil {
		panic(err)
	}
}

// hungLayers are the layers of the frame last shown, with the dialog's
// over them if it shows.
func (b *Tab) hungLayers() []compose.Layer {
	d := b.hung
	if d == nil {
		return b.layers
	}
	img := d.p.Image()
	n := len(b.layers)
	return append(b.layers[:n:n], compose.Layer{Pix: img.Pix, Stride: img.Stride, W: img.Rect.Dx(), H: img.Rect.Dy(),
		Src: img.Rect, At: d.at})
}

// closeHung closes the dialog, showing the frame last shown without it if
// restore, as while the page is still busy.
func (b *Tab) closeHung(restore bool) {
	d, m := b.hung, b.main
	b.hung = nil
	b.shown = false
	defer d.p.Close()
	if !restore {
		return
	}
	m.show(func() {
		if c := b.gpu; c != nil {
			if c.Draw(b.layers) == nil {
				c.Present()
			}
			return
		}
		f := b.frame
		if f == nil || len(d.under) == 0 {
			return
		}
		r := image.Rectangle{Min: d.at, Max: d.at.Add(image.Pt(hungW, hungH))}.Intersect(f.Rect)
		w := 4 * r.Dx()
		for i, y := 0, r.Min.Y; y < r.Max.Y; i, y = i+1, y+1 {
			copy(f.Pix[f.PixOffset(r.Min.X, y):], d.under[i*w:(i+1)*w])
		}
		if err := b.win.Show(f, image.Point{}); err != nil {
			b.logError(err)
		}
	})
	if err := <-m.shown; err != nil {
		panic(err)
	}
}
