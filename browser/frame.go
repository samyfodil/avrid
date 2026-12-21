package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// A Frame is a frame of a page: its own document or the window of an
// iframe in it, found anew each time it is used, as a locator finds its
// element. Page.MainFrame, Page.Frame, Page.FrameLocator and
// Locator.ContentFrame make one; what a Frame's locators find, and what
// its calls read and act on, is inside its document.
//
// A frame shown from a URL or from its iframe's srcdoc has a document and
// scripts of its own, as a frame of another origin is not the page's to
// script but is a program's to automate. One that shows about:blank, as
// an iframe without a src does, has a window of the page's; its document
// is laid out at the frame's size, measured, hit and acted in there.
type Frame struct {
	p *Page
	// steps find the frame's document: none for the page's own.
	steps []locStep
	err   error
}

// FrameOptions pick a frame by name, its iframe's name attribute or else
// its id, as Playwright names frames, and by URL; a frame must match
// each one given.
type FrameOptions struct {
	Name string
	URL  URLPattern
}

// Context is the context the page is in.
func (p *Page) Context() *Context { return p.c }

// MainFrame is the frame of the page's own document.
func (p *Page) MainFrame() *Frame { return &Frame{p: p} }

// Frame is the first of the page's frames, in tree order, nested ones
// after the frame they are in, that opt picks, as Playwright's page.frame
// picks the first.
func (p *Page) Frame(opt FrameOptions) *Frame { return p.MainFrame().Frame(opt) }

// FrameLocator is the frame of the iframe selector finds, which must be
// one.
func (p *Page) FrameLocator(selector string) *Frame { return p.Locator(selector).ContentFrame() }

// ContentFrame is the frame of the iframe l finds, which must be one.
func (l *Locator) ContentFrame() *Frame {
	return &Frame{p: l.p, steps: append(slices.Clip(l.steps), locStep{kind: stepFrame}), err: l.err}
}

func (f *Frame) locator() *Locator { return &Locator{p: f.p, steps: f.steps, err: f.err} }

func (f *Frame) with(s locStep) *Frame {
	return &Frame{p: f.p, steps: append(slices.Clip(f.steps), s), err: f.err}
}

// Frame is the first frame inside f, as Page.Frame picks it.
func (f *Frame) Frame(opt FrameOptions) *Frame {
	return f.with(locStep{kind: stepFrameMatch, sel: opt.Name, url: opt.URL})
}

// FrameLocator is the frame of the iframe selector finds in f.
func (f *Frame) FrameLocator(selector string) *Frame { return f.Locator(selector).ContentFrame() }

// Owner is the iframe whose frame f is. The main frame has none.
func (f *Frame) Owner() *Locator {
	l := f.locator().with(locStep{kind: stepOwner})
	if len(f.steps) == 0 && l.err == nil {
		l.err = errors.New("browser: the main frame is no iframe's")
	}
	return l
}

// String is how errors name the frame, as Playwright writes a frame
// locator.
func (f *Frame) String() string {
	if len(f.steps) == 0 {
		return "mainFrame()"
	}
	return describeSteps(f.steps)
}

// Locator and the GetBy calls are the page's, inside f's document.
func (f *Frame) Locator(selector string) *Locator { return f.locator().Locator(selector) }

func (f *Frame) GetByRole(role string, opt RoleOptions) *Locator {
	return f.locator().GetByRole(role, opt)
}
func (f *Frame) GetByText(m Match) *Locator        { return f.locator().GetByText(m) }
func (f *Frame) GetByLabel(m Match) *Locator       { return f.locator().GetByLabel(m) }
func (f *Frame) GetByPlaceholder(m Match) *Locator { return f.locator().GetByPlaceholder(m) }
func (f *Frame) GetByAltText(m Match) *Locator     { return f.locator().GetByAltText(m) }
func (f *Frame) GetByTitle(m Match) *Locator       { return f.locator().GetByTitle(m) }
func (f *Frame) GetByTestID(id string) *Locator    { return f.locator().GetByTestID(id) }

// target is f's document as a target, none for the main frame's.
func (f *Frame) target() target {
	if len(f.steps) == 0 && f.err == nil {
		return target{}
	}
	return target{loc: f.locator()}
}

// Goto sends frame f to URL u as Page.Goto sends a page, as the user's
// navigation, with no referrer; its element keeps its src. It returns
// the response its document came from, or none for a URL that differs
// from its document's only in a fragment it has. The main frame's Goto
// is the page's.
func (f *Frame) Goto(ctx context.Context, u string, opt GotoOptions) (*Response, error) {
	if len(f.steps) == 0 && f.err == nil {
		return f.p.Goto(ctx, u, opt)
	}
	return f.p.frameGoto(ctx, f.Owner().target(), u, opt)
}

// frameGoto is Frame.Goto for the frame of the iframe tg finds.
func (p *Page) frameGoto(ctx context.Context, tg target, u string, opt GotoOptions) (*Response, error) {
	if ch := p.c.child; ch != nil {
		return ch.frameGoto(ctx, p, tg, u, opt)
	}
	ctx, cancel := bounded(ctx, p.c.opt.NavigationTimeout)
	defer cancel()
	until, err := waitUntil(opt)
	if err != nil {
		return nil, err
	}
	var nav *js.FrameNav
	err = p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		try := func() (bool, error) {
			if nav == nil {
				n, w, err := p.find(t, tg)
				if err != nil || w != "" {
					return err != nil, err
				}
				if n.LocalName() != "iframe" || n.Namespace() != nsHTML {
					return true, fmt.Errorf("browser: %s is not an iframe", tg.loc)
				}
				rt, ok := scriptedBy(t.rt, n)
				if !ok {
					return true, ErrContextDestroyed
				}
				nav = rt.GotoFrame(n, u)
				t.act()
			}
			switch {
			case !nav.Done:
				return false, nil
			case errors.Is(nav.Err, js.ErrDownloaded):
				return true, ErrDownloadStarting
			case nav.Err != nil:
				return true, fmt.Errorf("browser: navigating to %s: %w", u, nav.Err)
			case nav.Runtime == nil:
				return true, nil
			}
			return reached(t, nav.Runtime, until) || nav.Gone(), nil
		}
		if d, err := try(); d {
			return nil, err
		}
		return try, nil
	})
	if err != nil || nav == nil || nav.Runtime == nil {
		return nil, err
	}
	return &Response{URL: nav.URL, Status: nav.Status, StatusText: nav.StatusText, Header: nav.Header}, nil
}

// Evaluate is the page's Evaluate in f's window.
func (f *Frame) Evaluate(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	return f.p.evaluate(ctx, src, arg, f.target(), false)
}

// docOf is the document node n is in, across the boundaries of shadow
// trees, or n if it is one.
func docOf(n page.Node) page.Node {
	for {
		up := n.Parent()
		if up.IsZero() {
			up = n.Host()
		}
		if up.IsZero() {
			return n
		}
		n = up
	}
}

// scriptedBy is the runtime that scripts the document node n is in: top,
// the page's, for its own, or that of one of its frames; false for a
// document none of them shows any more. It touches n only once it knows
// n's page is open, so it may be asked of a node found before.
func scriptedBy(top *js.Runtime, n page.Node) (*js.Runtime, bool) {
	rt, ok := top.Scripts(n.Page())
	if !ok {
		return nil, false
	}
	if doc := docOf(n); doc != rt.Page().Document() {
		if _, _, ok := rt.FrameElement(doc); !ok {
			return nil, false
		}
	}
	return rt, true
}

// frameHops are the iframes, outermost first, of the frames node n is
// in, from top's document; false for a document no frame shows.
func frameHops(top *js.Runtime, n page.Node) ([]page.Node, bool) {
	var els []page.Node
	for doc := docOf(n); doc != top.Page().Document(); doc = docOf(els[len(els)-1]) {
		el, _, ok := top.FrameElement(doc)
		if !ok {
			return nil, false
		}
		els = append(els, el)
	}
	slices.Reverse(els)
	return els, true
}

// frameName is the name of iframe el's frame: its name attribute, or
// else its id.
func frameName(el page.Node) string {
	if v, _ := el.Attr("name"); v != "" {
		return v
	}
	v, _ := el.Attr("id")
	return v
}

// blankFrame reports whether iframe el shows about:blank: it has no
// srcdoc, and its src is none, or an about: or javascript: URL.
func blankFrame(el page.Node) bool {
	if el.HasAttr("srcdoc") {
		return false
	}
	src, _ := el.Attr("src")
	src = strings.ToLower(strings.TrimSpace(src))
	return src == "" || strings.HasPrefix(src, "about:") || strings.HasPrefix(src, "javascript:")
}

// window is the window iframe el shows, made with make if it shows
// about:blank and has none yet.
func (f *finder) window(el page.Node, make bool) (js.Window, bool) {
	rt, ok := scriptedBy(f.top, el)
	if !ok {
		return js.Window{}, false
	}
	return rt.FrameWindow(el, make)
}

// frameMatch is the document of the first frame inside the document of
// scope, in tree order, nested ones after the frame they are in, that s
// picks, or false.
func (f *finder) frameMatch(scope page.Node, s locStep) (page.Node, bool) {
	var doc page.Node
	var visit func(scope page.Node) bool
	visit = func(scope page.Node) bool {
		for _, el := range iframes(scope) {
			w, ok := f.window(el, false)
			url := w.URL
			if !ok && blankFrame(el) {
				url = "about:blank"
			}
			if (s.sel == "" || frameName(el) == s.sel) && (url != "" && s.url.Match(url)) {
				if w, ok := f.window(el, true); ok {
					doc = w.Document
					return true
				}
			}
			if ok && visit(w.Document) {
				return true
			}
		}
		return false
	}
	return doc, visit(scope)
}

// topPoint is page point (x, y) of the document node n is in as a point
// of top's document, through the frames n is in.
func topPoint(top *js.Runtime, n page.Node, x, y float64) (float64, float64) {
	hops, _ := frameHops(top, n)
	in := n
	for i := len(hops) - 1; i >= 0; i-- {
		el := hops[i]
		ox, oy, _ := el.Page().FrameOrigin(el)
		sx, sy := in.DocumentScroll()
		x, y = ox+x-sx, oy+y-sy
		in = el
	}
	return x, y
}

// focusFrames gives the keys to the frames node n is in, outermost
// first, as pressing a button in them does.
func focusFrames(t *Tab, n page.Node) {
	hops, _ := frameHops(t.rt, n)
	for _, el := range hops {
		el.Page().FocusFrame(el)
	}
}

// scriptedOrTop is scriptedBy's runtime for n, found this step, or top.
func scriptedOrTop(top *js.Runtime, n page.Node) *js.Runtime {
	if rt, ok := scriptedBy(top, n); ok {
		return rt
	}
	return top
}

// docURL is the URL of document doc, found this step: t's own, or a
// frame's.
func docURL(t *Tab, doc page.Node) string {
	if doc == t.rt.Page().Document() {
		return t.shownURL()
	}
	el, parent, ok := t.rt.FrameElement(doc)
	if !ok {
		return ""
	}
	w, _ := parent.FrameWindow(el, false)
	return w.URL
}

// A FrameInfo is one of the page's frames, as Frames lists them: its
// name, its URL, about:blank for one that shows about:blank, about:srcdoc
// for one that shows its srcdoc, and empty while its document is on its
// way, the index of the frame it is in, -1 for the main frame, and the
// Frame that addresses it, as the nth iframe of that frame's document.
type FrameInfo struct {
	Name   string
	URL    string
	Parent int
	Frame  *Frame
	nth    int
}

// Frames lists the page's frames: its own first, then each frame of it,
// in tree order, followed by those in it, as Playwright lists them but
// in tree order rather than in the order they were made.
func (p *Page) Frames(ctx context.Context) ([]FrameInfo, error) {
	var fs []FrameInfo
	var err error
	if ch := p.c.child; ch != nil {
		var res *browserv1.FramesResponse
		res, err = act(ctx, ch, p, ch.client.Frames, &browserv1.FramesRequest{PageId: p.id})
		for _, f := range res.GetFrames() {
			fs = append(fs, FrameInfo{Name: f.Name, URL: f.Url, Parent: int(f.Parent), nth: int(f.Nth)})
		}
	} else {
		fs, err = p.frames(ctx)
	}
	for i := range fs {
		if fs[i].Parent < 0 || fs[i].Parent >= i {
			fs[i].Frame = p.MainFrame()
			continue
		}
		fs[i].Frame = fs[fs[i].Parent].Frame.Locator("iframe").Nth(fs[i].nth).ContentFrame()
	}
	return fs, err
}

func (p *Page) frames(ctx context.Context) ([]FrameInfo, error) {
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var fs []FrameInfo
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		fs = []FrameInfo{{URL: t.shownURL(), Parent: -1}}
		var visit func(doc page.Node, rt *js.Runtime, parent int)
		visit = func(doc page.Node, rt *js.Runtime, parent int) {
			for i, el := range iframes(doc) {
				w, ok := rt.FrameWindow(el, false)
				url := w.URL
				switch {
				case ok:
				case el.HasAttr("srcdoc"):
					url = "about:srcdoc"
				case blankFrame(el):
					url = "about:blank"
				}
				fs = append(fs, FrameInfo{Name: frameName(el), URL: url, Parent: parent, nth: i})
				if ok {
					visit(w.Document, w.Runtime, len(fs)-1)
				}
			}
		}
		visit(t.rt.Page().Document(), t.rt, 0)
		return nil, nil
	})
	return fs, err
}

// iframes are the iframes in scope, in tree order, in its open shadow
// trees too, as the selector iframe finds them.
func iframes(scope page.Node) []page.Node {
	var els []page.Node
	each(scope, func(n page.Node) walk {
		if n.LocalName() == "iframe" && n.Namespace() == nsHTML {
			els = append(els, n)
		}
		return walkOn
	})
	return els
}

// Text is the text of f's document, as Page.Text gives the page's.
func (f *Frame) Text(ctx context.Context) (string, error) { return f.p.text(ctx, f.target()) }

// Title is the title of f's document, as Playwright's frame.title reads
// document.title.
func (f *Frame) Title(ctx context.Context) (string, error) {
	return f.read(ctx, "document.title")
}

// URL is the URL of f's document.
func (f *Frame) URL(ctx context.Context) (string, error) {
	if len(f.steps) == 0 && f.err == nil {
		return f.p.URL(ctx)
	}
	return f.read(ctx, "document.URL")
}

func (f *Frame) read(ctx context.Context, expr string) (string, error) {
	v, err := f.Evaluate(ctx, expr, nil)
	if err != nil {
		return "", err
	}
	var s string
	return s, json.Unmarshal(v, &s)
}

// Name is f's name, its iframe's name attribute or else its id, empty
// for the main frame.
func (f *Frame) Name(ctx context.Context) (string, error) {
	if len(f.steps) == 0 && f.err == nil {
		return "", nil
	}
	o := f.Owner()
	if v, _, err := o.Attribute(ctx, "name"); err != nil || v != "" {
		return v, err
	}
	v, _, err := o.Attribute(ctx, "id")
	return v, err
}
