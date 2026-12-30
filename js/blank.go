package js

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// An iframe that shows about:blank, as one with no src does and one whose
// first document is on its way does until it comes, has a window of the
// page's origin, which the page's scripts reach directly: a realm
// of the page's VM, with the prelude and web.js run in it over the tables
// the page's realm shares, and a document of the page's arena that the
// page treats as connected. Its window is made when a script first reaches
// it, and closes when its iframe leaves the document; an iframe put in
// the document again gets a new one, as in Chrome. document.open empties
// its document for a parser that takes what document.write writes, whose
// scripts run in its realm, until document.close.

// blankWin is the window of iframe el, whose id in the group is win, in
// the window whose id is parent: its document and the event target that
// stands for its global object g on the page's side.
type blankWin struct {
	el, doc, target page.Node
	win, parent     int
	g               wjs.Value
	// frame is the frame whose first document is on its way, which shows
	// this, its initial about:blank document, until the document comes,
	// in a window of the frame's id; nil for an iframe with no URL.
	frame *frameDoc
	// host is the host object of its prelude; setCurrent, setReady,
	// bindInline, reportErr, automate, edit, shot, wrap, linked, imaged
	// and delayHook are its prelude's, relocate and renamed its web.js's.
	host, setCurrent, setReady, bindInline, reportErr, automate, edit, shot, wrap, linked, imaged, mediaed, delayHook, relocate, renamed, faceReset, faceRestore wjs.Value
	// visibility is its web.js's, unloaded set once it had its unload
	// events.
	visibility wjs.Value
	unloaded   bool
	// clockDate is its web.js's, which the clock tells the time it sets,
	// and lents its host functions.
	clockDate wjs.Value
	lents     []*lent
	// webHost is the host object of its web.js.
	webHost wjs.Value
	// held are what the engine keeps of the Go of its realm's objects,
	// which let go of it as the window is dropped.
	held lents
	// frameKeys are the properties its global has for its frames.
	frameKeys []string
	// stream is the parser document.open made, writes the writes of the
	// scripts of it running, innermost last, and closing set when one of
	// them closed the document. url is the document's URL once opened,
	// quirks its mode once its parser is done, and mute set once it was
	// opened while its iframe's load event was being dispatched, which
	// keeps the iframe from firing another. loading is set while its
	// parser is done but what it links to is on its way.
	stream                 *page.DocStream
	writes                 []func(string)
	closing, mute, loading bool
	url                    string
	quirks                 bool
}

// showsBlank reports whether iframe el, connected, shows about:blank.
func (r *Runtime) showsBlank(el page.Node) bool {
	return el.LocalName() == "iframe" && el.IsConnected() && r.frameURL(el) == "" && r.frameOf(el) == nil
}

// sameOrigin reports whether the document of iframe el is of the page's
// origin, as it is unless a sandbox attribute leaves out
// allow-same-origin.
func sameOrigin(el page.Node) bool {
	s, ok := el.Attr("sandbox")
	if !ok {
		return true
	}
	for _, t := range strings.Fields(strings.ToLower(s)) {
		if t == "allow-same-origin" {
			return true
		}
	}
	return false
}

// firstLoading is the frame of iframe el, of the page's origin, whose first
// document is on its way, nil for none: until it comes the frame shows
// the initial about:blank document, as the HTML Standard's creating a
// child navigable gives it.
func (r *Runtime) firstLoading(el page.Node) *frameDoc {
	if fd := r.frameOf(el); fd != nil && fd.rt == nil && el.IsConnected() && sameOrigin(el) {
		return fd
	}
	return nil
}

// initialOf is the initial about:blank window of frame fd, nil for none.
func (r *Runtime) initialOf(fd *frameDoc) *blankWin {
	for _, b := range r.blanks {
		if b.frame == fd {
			return b
		}
	}
	return nil
}

// blankFor is the window of iframe el if it shows about:blank, as one
// with no URL does and one whose first document is on its way does
// until it comes, made if make is set and it has none, else nil. It
// closes the window of an iframe that left its document.
func (r *Runtime) blankFor(el page.Node, make bool) *blankWin {
	var b *blankWin
	for _, w := range r.blanks {
		if w.el == el {
			b = w
			break
		}
	}
	if b != nil && !b.el.IsConnected() {
		r.closeBlank(b)
		b = nil
	}
	if b != nil || !make {
		return b
	}
	fd := r.firstLoading(el)
	if fd == nil && !r.showsBlank(el) {
		return nil
	}
	b, err := r.openBlank(el, fd)
	if err != nil {
		r.report(fmt.Errorf("js: about:blank frame: %w", err))
		return nil
	}
	return b
}

// wrapIn is the wrap of the realm whose host object is h, which makes
// the objects of nodes there; undefined for the page's own.
func (r *Runtime) wrapIn(h wjs.Value) wjs.Value {
	if b := r.blankOfHost(h); b != nil {
		return b.wrap
	}
	return wjs.Value{}
}

// blankOfHost is the about:blank window whose host object, its prelude's
// or its web.js's, is h, nil for none: a host function of the page that a
// window's script called through its host object, as each window's host
// object inherits the page's functions, finds the window so.
func (r *Runtime) blankOfHost(h wjs.Value) *blankWin {
	for _, b := range r.blanks {
		if b.host.StrictEquals(h) || b.webHost.StrictEquals(h) {
			return b
		}
	}
	return nil
}

// windowIn is the id of the window whose document holds node n.
func (r *Runtime) windowIn(n page.Node) int {
	if b := r.blankIn(n); b != nil {
		return b.win
	}
	return r.win
}

// blankIn is the about:blank window whose document holds node n, nil for
// none.
func (r *Runtime) blankIn(n page.Node) *blankWin {
	if len(r.blanks) == 0 {
		return nil
	}
	for up := n.Parent(); !up.IsZero(); up = up.Parent() {
		n = up
	}
	for _, b := range r.blanks {
		if b.doc == n {
			return b
		}
	}
	return nil
}

// viewOf is the event target of the window whose document holds node n,
// the view of a UI event at n.
func (r *Runtime) viewOf(n page.Node) page.Node {
	if len(r.blanks) > 0 {
		if id := r.windowIn(n); id != r.win {
			return r.grp.blanks[id].target
		}
	}
	return r.page.Window()
}

// openBlank makes the window of iframe el, which shows about:blank.
func (r *Runtime) openBlank(el page.Node, fd *frameDoc) (_ *blankWin, err error) {
	doc, target := r.page.NewFrameDocument(el)
	b := &blankWin{el: el, doc: doc, target: target, win: r.grp.id(), parent: r.windowIn(el), quirks: true, frame: fd}
	if fd != nil {
		b.win = fd.win
	}
	r.blanks = append(r.blanks, b)
	r.grp.blanks[b.win] = b
	r.grp.parents[b.win] = b.parent
	o := r.origin()
	if sandboxedFrame(el, "allow-same-origin") {
		o = "null"
	}
	r.grp.mu.Lock()
	r.grp.origins[b.win] = o
	r.grp.mu.Unlock()
	defer func() {
		if err == nil {
			err = recovered(recover())
		}
		if err != nil {
			r.closeBlank(b)
		}
	}()
	if b.g, err = r.vm.NewContext(nil); err != nil {
		return nil, err
	}
	b.g = b.g.Keep()
	fn, err := r.vm.RunScriptInContext(b.g, "avrid:prelude", prelude, wjs.Value{})
	if err != nil {
		return nil, err
	}
	b.host = r.blankHost(b).Keep()
	out, err := fn.Call(wjs.Value{}, b.host, b.g, r.shared)
	if err != nil {
		return nil, err
	}
	api, err := out.Get("api")
	if err != nil {
		return nil, err
	}
	for name, v := range map[string]*wjs.Value{"setCurrent": &b.setCurrent, "setReady": &b.setReady, "bindInline": &b.bindInline, "reportError": &b.reportErr, "automate": &b.automate, "edit": &b.edit, "shot": &b.shot, "wrap": &b.wrap, "linked": &b.linked, "imaged": &b.imaged, "mediaed": &b.mediaed, "loadDelayed": &b.delayHook, "faceReset": &b.faceReset, "faceRestore": &b.faceRestore} {
		if *v, err = out.Get(name); err != nil {
			return nil, err
		}
		*v = v.Keep()
	}
	web, err := r.vm.RunScriptInContext(b.g, "avrid:web", webJS, wjs.Value{})
	if err != nil {
		return nil, err
	}
	b.webHost = r.blankWebHost(b).Keep()
	wout, err := web.Call(wjs.Value{}, b.webHost, b.g, api)
	if err != nil {
		return nil, err
	}
	if b.relocate, err = wout.Get("relocate"); err != nil {
		return nil, err
	}
	b.relocate = b.relocate.Keep()
	if b.renamed, err = wout.Get("renamed"); err != nil {
		return nil, err
	}
	b.renamed = b.renamed.Keep()
	if b.visibility, err = wout.Get("visibility"); err != nil {
		return nil, err
	}
	b.visibility = b.visibility.Keep()
	clockDate, err := wout.Get("clockDate")
	if err != nil {
		return nil, err
	}
	b.clockDate = clockDate.Keep()
	r.clockDates = append(r.clockDates, b.clockDate)
	for _, src := range r.opt.InitScripts {
		r.taskBegins()
		if _, err := r.vm.RunScriptInContext(b.g, "", src, wjs.Value{}); err != nil {
			r.uncaught(b.reportErr, err)
		}
		r.taskEnds()
	}
	r.page.FillFrameDocument(doc)
	if _, err := b.setReady.Call(wjs.Value{}, r.val("complete")); err != nil {
		return nil, err
	}
	return b, nil
}

// closeBlank closes window b: its document is no longer connected, and
// its timers are canceled.
// unloadBlank fires pagehide, visibilitychange and unload in window b,
// then in the about:blank windows of its frames, as Runtime.Unload does.
func (r *Runtime) unloadBlank(b *blankWin) {
	if b.unloaded {
		return
	}
	b.unloaded = true
	b.target.Dispatch(&page.Event{Type: "pagehide", Bubbles: true, Cancelable: true, Trusted: true, TargetDocument: true})
	r.call(b.visibility, r.val(true))
	b.target.Dispatch(&page.Event{Type: "unload", Trusted: true, TargetDocument: true})
	for _, w := range slices.Clone(r.blanks) {
		if w.parent == b.win {
			r.unloadBlank(w)
		}
	}
}

func (r *Runtime) closeBlank(b *blankWin) {
	for i, w := range r.blanks {
		if w == b {
			r.blanks = append(r.blanks[:i], r.blanks[i+1:]...)
			break
		}
	}
	delete(r.grp.blanks, b.win)
	if b.frame == nil {
		delete(r.grp.parents, b.win)
	}
	r.grp.mu.Lock()
	delete(r.grp.origins, b.win)
	r.grp.mu.Unlock()
	r.storageWins = slices.DeleteFunc(r.storageWins, func(w storageWin) bool { return w.win == b.win })
	r.cookieWins = slices.DeleteFunc(r.cookieWins, func(w cookieWin) bool { return w.win == b.win })
	if b.stream != nil {
		b.stream.Abandon()
		b.stream = nil
	}
	r.page.CloseFrameDocument(b.doc)
	for _, w := range r.blanks {
		if w.parent == b.win {
			r.closeBlank(w)
		}
	}
	if !r.forget.IsUndefined() {
		r.call(r.forget, r.handleOf(b.target), r.handleOf(b.doc), r.val(b.win))
	}
	r.closedBlanks = append(r.closedBlanks, b)
}

// dropBlanks lets go, between tasks, of what the windows that closed
// keep of their realms, so that a realm no script reaches is collected:
// their host functions, which a script that kept a window may still call,
// keep only its nodes. A script of the window that closed it may run on
// until its task ends, as in Chrome.
func (r *Runtime) dropBlanks() {
	if len(r.closedBlanks) == 0 {
		return
	}
	// The objects of the nodes of their documents, which are no longer
	// the page's, are held only weakly, and the events at them or their
	// windows are done with. The others' objects, whose dispatch is over,
	// go too: one may hold a window that closed, as a message event its
	// source does.
	r.handles(r.sweep, nil)
	closed := map[page.Node]bool{}
	for _, b := range r.closedBlanks {
		closed[b.doc], closed[b.target] = true, true
	}
	for id, x := range r.events.byID {
		n := x.ev.Target
		for up := n; !up.IsZero(); up = up.Parent() {
			n = up
		}
		if !n.IsZero() && closed[n] {
			delete(r.events.byID, id)
			delete(r.events.byEv, x.ev)
			continue
		}
		x.release()
	}
	for _, b := range r.closedBlanks {
		b.held.drop()
		r.clockDates = slices.DeleteFunc(r.clockDates, func(v wjs.Value) bool { return v.StrictEquals(b.clockDate) })
		*b = blankWin{el: b.el, doc: b.doc, target: b.target, win: b.win, parent: b.parent, unloaded: b.unloaded, lents: b.lents}
	}
	r.closedBlanks = nil
}

// lend is r.lend for a host function of window b, which goes with b.
func (b *blankWin) lend(r *Runtime, name string, fn func(wjs.FunctionCall) (wjs.Value, error)) func(wjs.FunctionCall) (wjs.Value, error) {
	l := &lent{r: r, fn: fn}
	b.lents = append(b.lents, l)
	return l.body(name)
}

// scripted reports whether node n is of a document scripts run in, whose
// event handler attributes are handlers: the page's, an about:blank
// frame's, or none yet.
func (r *Runtime) scripted(n page.Node) bool {
	for up := n.Parent(); !up.IsZero(); up = up.Parent() {
		n = up
	}
	if n.Type() != page.DocumentNode || n == r.page.Document() {
		return true
	}
	for _, b := range r.blanks {
		if b.doc == n {
			return true
		}
	}
	return false
}

// removedFrames follows nodes leaving the document that may have held
// iframes: the windows of those that left close, and the window's frame
// properties follow.
func (r *Runtime) removedFrames() {
	if len(r.blanks) == 0 && len(r.frameKeys) == 0 {
		return
	}
	for i := len(r.blanks) - 1; i >= 0; i-- {
		if i < len(r.blanks) && !r.blanks[i].el.IsConnected() {
			r.closeBlank(r.blanks[i])
		}
	}
	r.framesDue = true
	r.renameFrames()
}

// frameDocOf is the document of window id's frames: its page's, or an
// about:blank window's.
func (r *Runtime) frameDocOf(id int) page.Node {
	if b := r.grp.blanks[id]; b != nil {
		return b.doc
	}
	if w := r.grp.wins[id]; w != nil {
		return w.page.Document()
	}
	return page.Node{}
}

// framesOf are the iframes of window id's document, in tree order, whose
// windows are its frames, and the embed of a PDF document, whose window
// is its viewer's.
func (r *Runtime) framesOf(id int) []page.Node {
	d := r.frameDocOf(id)
	if d.IsZero() {
		return nil
	}
	return frameElements(d)
}

// frameElements are the elements of document d that show documents in
// windows of their own, as r.frames has them: its iframes, its objects
// and embeds that show PDFs and, in a PDF document, its embed.
func frameElements(d page.Node) []page.Node {
	p := d.Page()
	if p == nil {
		return nil
	}
	els, _ := d.QuerySelectorAll("iframe, object, embed")
	return slices.DeleteFunc(els, func(n page.Node) bool {
		if n.LocalName() == "iframe" || p.PDFEmbed(n) {
			return false
		}
		_, _, ok := p.ObjectPDF(n)
		return !ok
	})
}

// frameWindowOf is the id of the window of iframe el, 0 if it has none
// to give: its document's, loaded, or its about:blank one.
func (r *Runtime) frameWindowOf(el page.Node) int {
	fd := r.frameOf(el)
	// A frame's window is there once its element is in the document, as
	// in Chrome, before layout would start loading its document.
	if u := r.frameURL(el); fd == nil && u != "" && r.opt.Fetch != nil && el.IsConnected() {
		fd = r.openFrame(el, u)
	}
	if fd != nil {
		r.blankFor(el, true)
		return fd.win
	}
	if b := r.blankFor(el, true); b != nil {
		return b.win
	}
	return 0
}

// framesIn follows iframes, n or in n, that a script puts in the
// document: the window's frame properties follow, and once scripts run
// each that shows about:blank gets a new window and a load event, as in
// Chrome.
func (r *Runtime) framesIn(n page.Node) {
	r.framesDue = true
	els := []page.Node{n}
	if n.LocalName() != "iframe" {
		els, _ = n.QuerySelectorAll("iframe")
	}
	byScript(els)
	r.renameFrames()
	if !r.started {
		return
	}
	for _, el := range els {
		for _, b := range r.blanks {
			if b.el == el {
				r.closeBlank(b)
				break
			}
		}
		r.loadBlank(el)
	}
}

// loadBlank fires the load event of iframe el if it shows about:blank.
func (r *Runtime) loadBlank(el page.Node) {
	if !r.showsBlank(el) {
		return
	}
	was := r.loadingFrame
	r.loadingFrame = el
	el.Dispatch(&page.Event{Type: "load", Trusted: true})
	r.loadingFrame = was
}

// blankHost is the host functions of the prelude in window b: the page's,
// but for those of its document and window.
func (r *Runtime) blankHost(b *blankWin) wjs.Value {
	h, err := r.vm.NewObjectWithPrototype(r.hostObj)
	if err != nil {
		panic(err)
	}
	put := func(name string, v any) {
		if err := h.Set(name, v); err != nil {
			panic(err)
		}
	}
	set := func(name string, fn func(c wjs.FunctionCall) (wjs.Value, error)) {
		f, err := r.vm.NewLentFunction(name, b.lend(r, name, fn))
		if err != nil {
			panic(err)
		}
		put(name, f)
	}
	handle := func(n page.Node) wjs.Value { return r.handleOf(n) }
	// num is argument i, a number the prelude passes, and node the node
	// whose handle it is.
	num := func(c wjs.FunctionCall, i int) float64 {
		f, err := c.Argument(i).ToNumber()
		if err != nil {
			panic(err)
		}
		return f
	}
	node := func(c wjs.FunctionCall, i int) page.Node { return r.page.NodeOf(uint32(num(c, i))) }
	point := func(c wjs.FunctionCall) (x, y float64, err error) {
		if x, err = c.Argument(0).ToNumber(); err == nil {
			y, err = c.Argument(1).ToNumber()
		}
		return
	}
	set("target", func(wjs.FunctionCall) (wjs.Value, error) { return wjs.Value{}, nil })
	put("window", r.give(b.target))
	put("document", r.give(b.doc))
	set("namedDocument", func(c wjs.FunctionCall) (wjs.Value, error) { return r.namedDocumentOf(b, c) })
	root := func() page.Node {
		for c := b.doc.FirstChild(); !c.IsZero(); c = c.NextSibling() {
			if c.Type() == page.ElementNode {
				return c
			}
		}
		return page.Node{}
	}
	child := func(names ...string) page.Node {
		for c := root().FirstChild(); !c.IsZero(); c = c.NextSibling() {
			for _, name := range names {
				if c.Type() == page.ElementNode && c.LocalName() == name {
					return c
				}
			}
		}
		return page.Node{}
	}
	set("documentElement", func(wjs.FunctionCall) (wjs.Value, error) { return handle(root()), nil })
	set("head", func(wjs.FunctionCall) (wjs.Value, error) { return handle(child("head")), nil })
	set("body", func(wjs.FunctionCall) (wjs.Value, error) { return handle(child("body", "frameset")), nil })
	set("active", func(wjs.FunctionCall) (wjs.Value, error) { return handle(r.page.ActiveIn(b.doc)), nil })
	set("focusWindow", func(wjs.FunctionCall) (wjs.Value, error) {
		r.page.FocusWindow(b.doc)
		return wjs.Value{}, nil
	})
	set("setDesignMode", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.SetDesignMode(b.doc, c.Argument(0).ToBoolean())
		return wjs.Value{}, nil
	})
	set("byId", func(c wjs.FunctionCall) (wjs.Value, error) {
		return handle(elementByID(b.doc, c.Argument(0).String())), nil
	})
	set("url", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(b.docURL()), nil })
	set("base", func(wjs.FunctionCall) (wjs.Value, error) {
		return r.val(r.page.BaseURLIn(b.doc, r.inheritedBase())), nil
	})
	set("quirks", func(wjs.FunctionCall) (wjs.Value, error) {
		if b.stream != nil {
			return r.val(b.stream.Quirks()), nil
		}
		return r.val(b.quirks), nil
	})
	set("referrer", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.page.URL()), nil })
	set("viewport", func(wjs.FunctionCall) (wjs.Value, error) {
		w, ht := r.frameViewport(b)
		return r.vm.NewArray(r.val(w), r.val(ht))
	})
	set("viewportSize", func(wjs.FunctionCall) (wjs.Value, error) {
		w, ht := r.frameViewport(b)
		sw, sh := w, ht
		if r.page.FrameDocumentShown(b.el) {
			iw, ih := b.doc.DocumentScrollSize()
			sw, sh = float64(iw), float64(ih)
		}
		return r.vm.NewArray(r.val(w), r.val(ht), r.val(sw), r.val(sh))
	})
	set("scroll", func(wjs.FunctionCall) (wjs.Value, error) {
		return r.vm.NewArray(r.val(0), r.val(r.page.FrameDocScroll(b.doc)))
	})
	set("scrollTo", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.Scrolling(behavior(c, 2), func() { r.page.ScrollFrameDocTo(b.doc, num(c, 1)) })
		return wjs.Value{}, nil
	})
	set("elementAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y, err := point(c)
		if err != nil {
			return wjs.Value{}, err
		}
		return handle(r.page.ElementAtIn(b.doc, x, y)), nil
	})
	set("caretAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y, err := point(c)
		if err != nil {
			return wjs.Value{}, err
		}
		n, off, ok := r.page.CaretAtIn(b.doc, x, y)
		if !ok {
			return wjs.Value{}, nil
		}
		return r.vm.NewArray(handle(n), r.val(off))
	})
	set("paintSelection", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.PaintSelectionIn(b.doc, node(c, 0), int(num(c, 1)), node(c, 2), int(num(c, 3)), node(c, 4), int(num(c, 5)), c.Argument(6).ToBoolean(), node(c, 7))
		return wjs.Value{}, nil
	})
	set("cssColor", func(c wjs.FunctionCall) (wjs.Value, error) {
		col, current, ok := r.page.CanvasColor(c.Argument(0).String())
		switch {
		case !ok:
			return r.val(-1), nil
		case current:
			col = 0xff000000
		}
		return r.val(float64(col)), nil
	})
	set("hasFocus", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.page.HasFocusIn(b.doc)), nil })
	set("open", func(wjs.FunctionCall) (wjs.Value, error) {
		if len(b.writes) == 0 {
			r.openDoc(b)
		}
		return wjs.Value{}, nil
	})
	set("write", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := c.Argument(0).String()
		if len(b.writes) > 0 {
			b.writes[len(b.writes)-1](s)
			return r.val("parsed"), nil
		}
		if b.stream == nil {
			r.openDoc(b)
		}
		if b.stream != nil {
			b.stream.Write(s)
			if b.closing {
				r.closeDoc(b)
			}
			// The frames it wrote are its window's at once.
			r.renameFrames()
		}
		return r.val("parsed"), nil
	})
	set("close", func(wjs.FunctionCall) (wjs.Value, error) {
		if len(b.writes) > 0 {
			b.closing = b.stream != nil
		} else if b.stream != nil {
			r.closeDoc(b)
		}
		return wjs.Value{}, nil
	})
	set("windowProperties", func(c wjs.FunctionCall) (wjs.Value, error) {
		w := windowNamed{r: r, proto: c.Argument(0).Keep(), resolve: c.Argument(1).Keep(), frame: b.doc}
		return r.vm.NewInterceptedObject(r.hold(b, w), nil, c.Argument(0))
	})
	return h
}

// blankWebHost is the host functions of web.js in window b: the page's,
// but for its window's URL, origin, size and place among the windows.
func (r *Runtime) blankWebHost(b *blankWin) wjs.Value {
	h, err := r.vm.NewObjectWithPrototype(r.webObj)
	if err != nil {
		panic(err)
	}
	set := func(name string, fn func(c wjs.FunctionCall) (wjs.Value, error)) {
		f, err := r.vm.NewLentFunction(name, b.lend(r, name, fn))
		if err == nil {
			err = h.Set(name, f)
		}
		if err != nil {
			panic(err)
		}
	}
	none := func(wjs.FunctionCall) (wjs.Value, error) { return wjs.Value{}, nil }
	set("url", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(b.docURL()), nil })
	set("base", func(wjs.FunctionCall) (wjs.Value, error) {
		return r.val(r.page.BaseURLIn(b.doc, r.inheritedBase())), nil
	})
	set("origin", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.origin()), nil })
	set("setURL", none)
	set("navigate", func(c wjs.FunctionCall) (wjs.Value, error) {
		// The frame loads the document as a task, after the script that
		// asked, which runs in the window its load closes.
		el, u, policy := b.el, c.Argument(0).String(), cmp.Or(r.navPolicy, r.page.ReferrerPolicy())
		r.queueTask(func() { r.navigateFrame(el, u, nil, policy) })
		return wjs.Value{}, nil
	})
	set("traverse", none)
	set("sessionLength", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.sessionLength()), nil })
	set("sessionGo", func(c wjs.FunctionCall) (wjs.Value, error) {
		d, _ := c.Argument(0).ToNumber()
		return r.val(r.sessionGo(int(d), nil)), nil
	})
	set("history", r.historyJSON)
	set("historyState", r.historyState)
	set("undelayed", none)
	set("viewport", func(wjs.FunctionCall) (wjs.Value, error) {
		w, ht := r.frameViewport(b)
		return r.val(fmt.Sprint(w, "x", ht)), nil
	})
	set("window", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(b.win), nil })
	set("adopting", none)
	set("initialWindow", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(b.frame != nil), nil })
	set("frameName", func(wjs.FunctionCall) (wjs.Value, error) {
		name, _ := b.el.Attr("name")
		return r.val(name), nil
	})
	set("frameElement", func(wjs.FunctionCall) (wjs.Value, error) { return r.handleOf(b.el), nil })
	return h
}

// frameViewport is the size of the viewport of b's document: its
// iframe's content box as last laid out, or its client size before.
func (r *Runtime) frameViewport(b *blankWin) (w, h float64) {
	if fw, fh, ok := r.page.FrameSize(b.el); ok {
		return float64(fw), float64(fh)
	}
	return b.el.Client()
}

// docURL is the URL of b's document: about:blank until it is opened.
func (b *blankWin) docURL() string {
	if b.url != "" {
		return b.url
	}
	return "about:blank"
}

// openDoc empties b's document for a new parser, as document.open does
// outside the scripts of the parser it has: the document and the window
// lose their listeners, the document takes the URL of the page whose
// script opened it, less its fragment as in Chrome, and is loading.
func (r *Runtime) openDoc(b *blankWin) {
	if b.stream != nil {
		b.stream.Abandon()
		b.stream = nil
	}
	r.call(r.erase, r.handleOf(b.doc))
	r.call(r.erase, r.handleOf(b.target))
	s, err := r.page.OpenDocument(b.doc, r.frameScript(b))
	if err != nil {
		r.report(err)
		return
	}
	u, _, _ := strings.Cut(r.page.URL(), "#")
	b.stream, b.url, b.closing = s, u, false
	r.call(b.relocate)
	if b.el == r.loadingFrame {
		b.mute = true
	}
	r.call(b.setReady, r.val("loading"))
}

// frameScript runs the scripts the parser of b's document closes, in b's
// realm, where write writes after them.
func (r *Runtime) frameScript(b *blankWin) func(s page.Node, write func(string)) {
	return func(s page.Node, write func(string)) {
		defer r.guard()
		r.bindDoc(b)
		if scriptType(s) == notScript || s.Flags()&flagRan != 0 {
			return
		}
		s.SetFlags(s.Flags() | flagRan)
		b.writes = append(b.writes, write)
		defer func() { b.writes = b.writes[:len(b.writes)-1] }()
		r.exec(s)
	}
}

// bindDoc compiles the on* attributes of the elements of b's document not
// yet bound, follows the loading of its link elements not yet followed,
// and loads the images in it.
func (r *Runtime) bindDoc(b *blankWin) {
	all, _ := b.doc.QuerySelectorAll(r.handlerSel)
	r.bindAll(all)
	links, _ := b.doc.QuerySelectorAll("link")
	r.link(links)
	r.imagesIn(b.doc)
}

// closeDoc ends the input of the parser of b's document, as
// document.close does, and when it is done finishes loading the
// document: it is interactive, then DOMContentLoaded fires at it, it is
// complete, load fires at the window and then at the iframe, unless that
// is muted.
func (r *Runtime) closeDoc(b *blankWin) {
	s := b.stream
	b.closing = false
	s.Close()
	b.quirks, b.stream = s.Quirks(), nil
	r.page.SetFrameDocumentQuirks(b.doc, b.quirks)
	r.bindDoc(b)
	r.readiness(b.setReady, b.doc, "interactive")
	b.doc.Dispatch(&page.Event{Type: "DOMContentLoaded", Bubbles: true, Trusted: true})
	r.readiness(b.setReady, b.doc, "complete")
	r.blankLoaded(b)
}

// blankLoaded fires load at b's window and then at its iframe, unless
// that is muted, once the style sheets and images of its document are
// no longer on their way, as Chrome does: at once if none is, or else in
// a task, looking again every loadPoll.
func (r *Runtime) blankLoaded(b *blankWin) {
	if r.grp.blanks[b.win] != b {
		b.loading = false
		return
	}
	if r.call(b.delayHook, r.val(true)).ToBoolean() {
		b.loading = true
		r.queueTaskIn(loadPoll, func() { r.blankLoaded(b) })
		return
	}
	b.loading = false
	b.target.Dispatch(&page.Event{Type: "load", Trusted: true})
	if !b.mute && r.grp.blanks[b.win] == b && b.el.IsConnected() {
		b.el.Dispatch(&page.Event{Type: "load", Trusted: true})
	}
}

// inheritedBase is the base URL a document of about:blank its page made
// falls back to: the page's.
func (r *Runtime) inheritedBase() string {
	if u := r.page.BaseURL(); u != "" {
		return u
	}
	return "about:blank"
}

// origin is the serialized origin of URL u, "null" for an opaque one.
func origin(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" || p.Scheme != "http" && p.Scheme != "https" && p.Scheme != "ws" && p.Scheme != "wss" {
		return "null"
	}
	return p.Scheme + "://" + p.Host
}

// elementByID is the first element under root, in tree order, whose id is
// id.
func elementByID(root page.Node, id string) page.Node {
	if id == "" {
		return page.Node{}
	}
	for n := root.FirstChild(); !n.IsZero(); {
		if n.Type() == page.ElementNode {
			if v, ok := n.Attr("id"); ok && v == id {
				return n
			}
		}
		if c := n.FirstChild(); !c.IsZero() {
			n = c
			continue
		}
		for n.NextSibling().IsZero() {
			if n = n.Parent(); n == root || n.IsZero() {
				return page.Node{}
			}
		}
		n = n.NextSibling()
	}
	return page.Node{}
}
