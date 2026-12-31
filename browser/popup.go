package browser

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/samyfodil/avrid/js"
)

// A page's script may open a popup, as window.open, or a link or form
// whose target no window has, does: a new page of the context, which
// Page.OnPopup and Context.OnPage are told of. The popup and its opener
// post each other messages, and navigate and close each other, as
// js/popups.go has them.

// tabHost is what page p's tab's scripts ask of the context: popups open
// as its pages.
func (c *Context) tabHost(p *Page) js.TabHost {
	t := p.tab
	return js.TabHost{
		Open:     func(jt *js.Tab, l js.TabLoad) { c.openPopup(p, jt, l) },
		Navigate: func(l js.TabLoad) { t.call(func() { t.loadFrom(l) }) },
		Close:    p.shut,
	}
}

// openPopup opens a page whose scripts share jt, a popup a script of page
// opener opened, which goes where l says. The popup is told of once its
// first page is shown, as Playwright's popup event is.
func (c *Context) openPopup(opener *Page, jt *js.Tab, l js.TabLoad) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	p, err := c.newPage(jt)
	c.mu.Unlock()
	if err != nil {
		opener.failed(err)
		return
	}
	p.opener = opener
	if c.popped != nil {
		c.popped(opener, p)
	}
	tell := func() {
		opener.popups.tell(p)
		c.opened.tell(p)
	}
	if l.URL == "" {
		tell()
		return
	}
	t := p.tab
	t.call(func() {
		t.committed = tell
		t.loadFrom(l)
	})
}

// openWindow opens a page of the context at url, with no opener, as
// Chrome opens a tab for a service worker's clients.openWindow and for a
// click on a notification whose page is gone: told of, as a popup is,
// once it commits, when done is called with whether it opened.
func (c *Context) openWindow(url string, done func(bool)) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		done(false)
		return
	}
	p, err := c.newPage(nil)
	c.mu.Unlock()
	if err != nil {
		done(false)
		return
	}
	if c.popped != nil {
		c.popped(nil, p)
	}
	t := p.tab
	t.call(func() {
		t.committed = func() {
			if c.windowShown != nil {
				c.windowShown(p)
			}
			c.opened.tell(p)
			done(true)
		}
		t.loadFrom(js.TabLoad{URL: url})
	})
}

// loadFrom has the tab go where l, of a script of another tab, says.
func (b *Tab) loadFrom(l js.TabLoad) {
	to := navigation{url: l.URL, policy: l.Policy}
	if l.Type != "" {
		to.post = &posted{l.Type, l.Body}
	}
	b.visitFrom(to, l.Referrer)
}

// shut closes the page as its script asks, on any goroutine: its
// goroutine ends, and the page with it.
func (p *Page) shut() {
	p.selfShut.Store(true)
	p.tab.Stop()
}

// isOpen reports whether page p is one of the context's open pages.
func (c *Context) isOpen(p *Page) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pages[p]
}

// Pages are the context's open pages, in the order they opened.
func (c *Context) Pages() []*Page {
	c.mu.Lock()
	ps := make([]*Page, 0, len(c.pages))
	for p := range c.pages {
		ps = append(ps, p)
	}
	c.mu.Unlock()
	slices.SortFunc(ps, func(a, b *Page) int { return a.seq - b.seq })
	return ps
}

// OnPage has fn told of each page the context opens from now on, by
// NewPage or as a popup, on a goroutine of the context's pages, as
// Playwright's page event is. Nil stops it.
func (c *Context) OnPage(fn func(*Page)) error { return c.opened.set("page", fn) }

// ExpectPage runs do, if not nil, and is the first page the context
// opens from before it runs; bounded by ctx and the context's
// ActionTimeout.
func (c *Context) ExpectPage(ctx context.Context, do func() error) (*Page, error) {
	return awaitEvent(ctx, c.opt.ActionTimeout, &c.opened, nil, nil, do, "page")
}

// Opener is the page whose script opened this one, a popup, while it is
// open; nil for one no script opened. A popup opened with noopener, whose
// window has no opener, has one here, as Playwright's opener does.
func (p *Page) Opener() *Page {
	o := p.opener
	if o == nil || !p.c.isOpen(o) {
		return nil
	}
	return o
}

// OnPopup has fn told of each popup the page's scripts open, on a
// goroutine of the page's popups, once the popup shows its first page.
// Nil stops it.
func (p *Page) OnPopup(fn func(*Page)) error { return p.popups.set("popup", fn) }

// ExpectPopup runs do, if not nil, and is the first popup the page's
// scripts open from before it runs, as Playwright's waitForEvent of popup
// is; bounded by ctx and the context's ActionTimeout.
func (p *Page) ExpectPopup(ctx context.Context, do func() error) (*Page, error) {
	return awaitEvent(ctx, p.c.opt.ActionTimeout, &p.popups, p.dead, func() error { return p.err }, do, "popup")
}

// OnClose has fn told once the page closes, by Close, its context's, or
// as its script closes it. Nil stops it.
func (p *Page) OnClose(fn func(*Page)) error { return p.closes.set("close", fn) }

// IsClosed reports whether the page closed.
func (p *Page) IsClosed() bool {
	select {
	case <-p.dead:
		return !p.c.isOpen(p)
	default:
		return false
	}
}

// awaitEvent runs do, if not nil, and is the first event of w from before
// it runs, bounded by ctx and timeout; dead, if not nil, closes as what
// w is of dies of err.
func awaitEvent[E any](ctx context.Context, timeout time.Duration, w *watchers[E], dead <-chan struct{}, err func() error, do func() error, what string) (E, error) {
	var none E
	ctx, cancel := bounded(ctx, timeout)
	defer cancel()
	got := make(chan E, 1)
	stop, werr := w.waiter(func(e E) {
		select {
		case got <- e:
		default:
		}
	})
	defer stop()
	if werr != nil {
		return none, werr
	}
	if do != nil {
		if err := do(); err != nil {
			return none, err
		}
	}
	select {
	case e := <-got:
		return e, nil
	case <-dead:
		return none, err()
	case <-ctx.Done():
		return none, fmt.Errorf("browser: waiting for a %s: %w", what, ctx.Err())
	}
}
