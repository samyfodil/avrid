package browser

import (
	"errors"
	"image"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// A page's scripts run as long as they take, as in Chrome, where no timer
// ends a task (Options.ScriptTimeout sets one). A script that keeps the
// page's goroutine busy is stopped, from another goroutine, only for what
// the user or the program asks the tab: to end (the window closing, Stop),
// to go elsewhere (a navigation of the Page API, as the viewer's toolbar
// makes), or to exit the page from the Page Unresponsive dialog. Meanwhile
// the chrome takes the input queued for it at the script's safe points
// (serveChrome), as Chrome's toolbar answers while its page does not.

// haltGrace is how long the script running as the tab is asked to end
// has to end before it is stopped, as Chrome closes a tab whose page has
// not answered within RenderViewHostImpl::ClosePage's unload timeout.
const haltGrace = 500 * time.Millisecond

// halting reports whether the page's goroutine has been asked, haltGrace
// ago or more, for what a script it runs keeps it from: to end or to go
// elsewhere, or now to exit the page. It is safe to call from any
// goroutine.
func (b *Tab) halting() bool {
	return !b.ended.Load() && (b.stopDue.Load() || b.awayDue.Load() || b.exiting.Load())
}

// halt has the script the page's goroutine runs stopped once haltGrace
// has passed, if due then reports true, and those it runs after, while
// halting reports true.
func (b *Tab) halt(due func() bool) {
	time.AfterFunc(haltGrace, func() {
		if due() {
			b.stopScripts()
		}
	})
}

// stopScripts stops the script the page's goroutine runs, at its next
// safe point, and arms the next, while halting reports true.
func (b *Tab) stopScripts() {
	rt := b.live.Load()
	if rt == nil || !b.halting() {
		return
	}
	b.asked.Store(true)
	rt.RequestInterrupt(func(stop func()) {
		if b.halting() {
			stop()
			b.stopScripts()
		}
	})
}

// probe has the page's goroutine count a step at the next safe point of
// the script it runs, if it runs one: a page busy in a script is not hung.
// It is safe to call from any goroutine.
func (b *Tab) probe() {
	rt := b.live.Load()
	if rt == nil || !b.probing.CompareAndSwap(false, true) {
		return
	}
	b.asked.Store(true)
	rt.RequestInterrupt(func(func()) {
		b.probing.Store(false)
		b.steps.Add(1)
	})
}

// showing has what was asked of the scripts of the runtime the tab
// showed, whose waiting requests are dropped as it closes, asked of those
// of the one it shows now.
func (b *Tab) showing() {
	b.live.Store(b.rt)
	b.probing.Store(false)
	if m := b.main; m != nil {
		m.serving.Store(false)
	}
	b.stopScripts()
}

// settle runs, on the page's goroutine between tasks, what was asked of
// the scripts there that no script ran to take, once nothing it asked
// is still owed.
func (b *Tab) settle() {
	if b.halting() {
		return
	}
	if b.asked.Swap(false) {
		b.settling = true
		b.rt.RunInterrupts()
		b.settling = false
	}
	if b.hung != nil {
		b.closeHung(false)
	}
	if b.pageLeft && b.over != inPage {
		b.rt.Page().MouseMove(-1, -1, page.Mods{})
	}
	if b.focusLater {
		b.syncFocus()
	}
	b.pageLeft, b.focusLater = false, false
}

// serveAfter is how long the input queued for the page's goroutine waits
// before the chrome takes its share at the safe points of the script that
// keeps it busy.
const serveAfter = 50 * time.Millisecond

// serve has the chrome take its input at the next safe point of the
// script that keeps the page's goroutine from taking the events queued,
// if one does: the window's goroutine.
func (m *mainLoop) serve() {
	b := m.tab
	if b.chrome == nil || !m.serving.CompareAndSwap(false, true) {
		return
	}
	rt := b.live.Load()
	if rt == nil {
		m.serving.Store(false)
		return
	}
	b.asked.Store(true)
	rt.RequestInterrupt(func(func()) { b.serveChrome() })
}

// serveChrome hands the chrome the input queued for it, in order, up to
// the first the page must have first, a press or a key: the page's mouse
// moves before a move over the chrome are dropped, as Chrome coalesces
// those a busy page has yet to handle, and the browser's own keys are
// taken from anywhere. It then shows what that changed in the chrome.
// It runs on the page's goroutine, at a script's safe point, where no
// script may run: the page hears that the mouse left it or the keyboard
// went to the chrome once it is free (settle).
func (b *Tab) serveChrome() {
	m := b.main
	m.serving.Store(false)
	if b.fullscreen {
		return
	}
	m.mu.Lock()
	q := m.queue
	m.queue = nil
	m.mu.Unlock()
	b.inScript = true
	keep, moves, blocked := q[:0], -1, false
	for _, it := range q {
		e, took := it.e, false
		switch e.Kind {
		case window.KeyDown:
			if b.chrome.Shortcut(e) {
				b.chromeKeys()
				took = true
			} else if b.inBar && !blocked {
				b.chrome.Page().KeyDown(e.Key, e.Code, page.Mods(e.Mods))
				b.chromeKeys()
				took = true
			}
			blocked = blocked || !took
		case window.KeyUp:
			took = b.inBar && !blocked && b.handle(e)
		case window.MouseDown, window.MouseUp, window.MouseMove:
			if b.hungMouse(e) {
				took = true
				break
			}
			if e.Kind != window.MouseMove && (e.Button == 3 || e.Button == 4) && b.chrome.Shortcut(e) {
				took = true
				break
			}
			a := b.pressed
			if a == nowhere {
				a = b.areaAt(e.Y)
			}
			switch {
			case a == inToolbar && !blocked:
				if e.Kind == window.MouseMove && moves >= 0 {
					keep = keep[:moves]
				}
				took = b.handle(e)
			case e.Kind == window.MouseMove:
				if moves < 0 {
					moves = len(keep)
				}
			default:
				blocked = true
			}
		}
		if !took {
			if e.Kind != window.MouseMove {
				moves = -1
			}
			keep = append(keep, it)
		}
	}
	b.inScript = false
	m.mu.Lock()
	if len(keep) == 0 && len(m.queue) == 0 {
		// The page has no input waiting, which the dialog asks about.
		m.queuedAt = time.Time{}
	}
	m.queue = append(keep, m.queue...)
	m.mu.Unlock()
	b.answerHung()
	if b.chromeDirty() {
		b.presentChrome()
	}
}

// presentChrome shows the chrome drawn again over the frame last shown,
// while a script keeps the page from drawing another.
func (b *Tab) presentChrome() {
	m := b.main
	m.show(func() {
		bar := b.chromeImage()
		if c := b.gpu; c != nil {
			if len(b.layers) > 0 && b.layers[0].ID == layerToolbar && b.layers[0].W == bar.Rect.Dx() {
				b.layers[0].Pix, b.layers[0].Stride = bar.Pix, bar.Stride
				if c.Draw(b.hungLayers()) == nil {
					c.Present()
				}
			}
			return
		}
		f := b.frame
		if f == nil || f.Rect.Dx() != b.w {
			return
		}
		for y := range min(b.barH(), f.Rect.Dy(), bar.Rect.Dy()) {
			copy(f.Pix[y*f.Stride:y*f.Stride+4*b.w], bar.Pix[y*bar.Stride:y*bar.Stride+4*min(bar.Rect.Dx(), b.w)])
		}
		if err := b.win.Show(f, image.Point{}); err != nil {
			b.logError(err)
		}
	})
	if err := <-m.shown; err != nil {
		panic(err)
	}
}

// scriptError is Options.Error, which does not hear of the scripts stopped
// as the tab was asked to end, go elsewhere or exit the page: Chrome's
// console says nothing of them.
func (b *Tab) scriptError() func(error) {
	return func(err error) {
		switch {
		case errors.Is(err, js.ErrInterrupted) && b.halting():
		case b.opt.Error != nil:
			b.opt.Error(err)
		case b.opt.Console != nil:
			b.opt.Console("error", err.Error())
		}
	}
}

// exited shows, in place of the page the user exited from the Page
// Unresponsive dialog, a page saying so, as Chrome shows its sad tab for a
// renderer HungRendererDialogView::ForceCrashHungRenderer ended with
// RESULT_CODE_HUNG.
func (b *Tab) exited() {
	b.exiting.Store(false)
	b.crashed(errExited)
}

var errExited = errors.New("Error code: RESULT_CODE_HUNG")

// askHung has the tab show the Page Unresponsive dialog at the next safe
// point of the script that keeps the page's goroutine from its input: the
// window's goroutine.
func (m *mainLoop) askHung() {
	b := m.tab
	if rt := b.live.Load(); rt != nil && b.chrome != nil {
		b.asked.Store(true)
		rt.RequestInterrupt(func(func()) { b.askHung() })
	}
}
