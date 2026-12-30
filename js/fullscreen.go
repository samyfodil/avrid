package js

import (
	"strings"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// The Fullscreen API across a page's documents: an element a frame's
// document shows fullscreen has its frame element shown fullscreen in
// the document above, and so on up to the page's, whose showing one puts
// the browser's window in fullscreen (Options.Fullscreen).

func (r *Runtime) fullscreenHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	// fsEnabled() reports whether the permissions policy allows the
	// document fullscreen.
	set("fsEnabled", func(c wjs.FunctionCall) (wjs.Value, error) { return r.val(r.fullscreenEnabled()), nil })
	// fsElement() is the element the document shows fullscreen, or 0.
	set("fsElement", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := r.page.FullscreenElement()
		if n.IsZero() {
			return r.val(0), nil
		}
		return r.handleOf(n), nil
	})
	// fsRequest(el, prefixed, done) asks for element el to be shown
	// fullscreen: it is why el cannot be, after queueing its error event,
	// or "", done(why) called once it is shown or cannot be.
	set("fsRequest", func(c wjs.FunctionCall) (wjs.Value, error) {
		id, _ := c.Argument(0).ToNumber()
		n := r.receiver(uint32(id), true)
		prefixed := c.Argument(1).ToBoolean()
		done := c.Argument(2).Keep()
		return r.val(r.requestFullscreen(n, prefixed, func(why string) { r.call(done, r.val(why)) })), nil
	})
	// fsExit(done) exits fullscreen: it is false if the document shows no
	// element fullscreen, done() called once it is out of fullscreen.
	set("fsExit", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.page.FullscreenElement().IsZero() {
			return r.val(false), nil
		}
		done := c.Argument(0).Keep()
		r.exitFullscreen(func() { r.call(done) })
		return r.val(true), nil
	})
	r.page.OnFullscreenRemoved(r.fullscreenRemoved)
	r.page.OnLeaving(r.framesLeaving)
}

// requestFullscreen asks for element n to be shown fullscreen, as its
// requestFullscreen does: it is why n cannot be, as Chrome words it, or
// "", done called once n is shown, or why it then cannot be.
func (r *Runtime) requestFullscreen(n page.Node, prefixed bool, done func(why string)) string {
	why := n.FullscreenCheck(r.fullscreenEnabled())
	if why == "" && !r.page.ConsumeUserActivation() {
		why = "Permissions check failed"
	}
	if why != "" {
		n.QueueFullscreenError(prefixed)
		return why
	}
	top := r.topDoc()
	top.setWindowFullscreen(true)
	r.grant(func() {
		if why := n.FullscreenCheck(r.fullscreenEnabled()); why != "" {
			n.QueueFullscreenError(prefixed)
			top.syncWindowFullscreen()
			done(why)
			return
		}
		frame := false
		for d, el := r, n; d != nil; frame = true {
			el.EnterFullscreen(prefixed, frame)
			d, el = d.parentFrame()
		}
		done("")
	})
	return ""
}

// exitFullscreen takes the document's fullscreen element out of
// fullscreen, as exitFullscreen does, and with it the frame elements
// shown fullscreen for it above, or the whole page out of fullscreen if
// it is all the page shows, calling done once it is.
func (r *Runtime) exitFullscreen(done func()) {
	doc, resize := r.exitTarget()
	run := doc.queueTask
	if resize {
		doc.setWindowFullscreen(false)
		run = doc.grant
	}
	run(func() {
		doc.continueExit(resize)
		if done != nil {
			done()
		}
	})
}

// exitTarget is the document exiting fullscreen exits from, and whether
// that is the page's, which then leaves fullscreen whole.
func (r *Runtime) exitTarget() (*Runtime, bool) {
	docs := r.unfullscreenDocs()
	top := docs[len(docs)-1]
	if p, _ := top.parentFrame(); p == nil && top.page.Fullscreens() == 1 {
		return top, true
	}
	return r, false
}

// continueExit takes the document's fullscreen element, or with resize
// all its elements, out of fullscreen, with those of the documents
// unfullscreened with it and those of the documents of its frames.
func (r *Runtime) continueExit(resize bool) {
	if r.page.FullscreenElement().IsZero() {
		r.topDoc().syncWindowFullscreen()
		return
	}
	for _, d := range r.unfullscreenDocs() {
		d.page.ExitFullscreen(resize)
	}
	kids := r.frameDocs(nil)
	for i := len(kids) - 1; i >= 0; i-- {
		kids[i].page.ExitFullscreen(true)
	}
	r.topDoc().syncWindowFullscreen()
}

// fullscreenRemoved exits fullscreen as the document's fullscreen element
// leaves it.
func (r *Runtime) fullscreenRemoved() {
	doc, resize := r.exitTarget()
	r.page.ExitFullscreen(false)
	run := doc.queueTask
	if resize {
		doc.setWindowFullscreen(false)
		run = doc.grant
	}
	run(func() { doc.continueExit(resize) })
}

// ExitFullscreen takes the page out of fullscreen, as the user does with
// the Escape key or the window's controls: the window first, then its
// documents, all their elements, once it is out.
func (r *Runtime) ExitFullscreen() {
	if r.outside() {
		r.in(func() error {
			r.ExitFullscreen()
			return nil
		})
		return
	}
	defer r.guard()
	top := r.topDoc()
	if top.page.FullscreenElement().IsZero() {
		return
	}
	top.setWindowFullscreen(false)
	top.grant(func() {
		if top.page.FullscreenElement().IsZero() {
			return
		}
		top.page.ExitFullscreen(true)
		kids := top.frameDocs(nil)
		for i := len(kids) - 1; i >= 0; i-- {
			kids[i].page.ExitFullscreen(true)
		}
		top.syncWindowFullscreen()
	})
}

// grant runs fn as the browser's answer to a request to put its window
// in fullscreen or out of it, which comes ahead of the page's tasks
// waiting, as Chrome's does.
func (r *Runtime) grant(fn func()) {
	r.grants = append(r.grants, func() {
		defer r.guard()
		fn()
	})
}

// runGrants runs the browser's answers that came, then fires the events
// queued for the next frame in the page's documents, as Chrome renders a
// frame as its window goes in or out of fullscreen, ahead of the tasks
// waiting.
func (r *Runtime) runGrants() {
	for len(r.grants) > 0 {
		fn := r.grants[0]
		r.grants = r.grants[1:]
		fn()
	}
	r.topDoc().fireFrameEvents()
}

// fireFrameEvents runs the resize steps of the runtime's document and its
// frames' and fires the events they queued for the next frame.
func (r *Runtime) fireFrameEvents() {
	if r.outside() {
		r.in(func() error {
			r.fireFrameEvents()
			return nil
		})
		return
	}
	r.call(r.resized)
	r.page.FireFrameEvents()
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.fireFrameEvents()
		}
	}
}

// unfullscreenDocs is the document and the documents above it whose
// frame elements are shown fullscreen for the element it shows alone, as
// the Fullscreen API's collecting documents to unfullscreen has them.
func (r *Runtime) unfullscreenDocs() []*Runtime {
	docs := []*Runtime{r}
	for {
		last := docs[len(docs)-1]
		if last.page.Fullscreens() != 1 {
			return docs
		}
		p, el := last.parentFrame()
		if p == nil {
			return docs
		}
		if shown, frame := el.FullscreenState(); shown && !frame {
			return docs
		}
		docs = append(docs, p)
	}
}

// frameDocs appends to docs the documents of the runtime's frames and
// theirs, in tree order, that show an element fullscreen.
func (r *Runtime) frameDocs(docs []*Runtime) []*Runtime {
	for _, fd := range r.frames {
		if fd.rt == nil {
			continue
		}
		if !fd.rt.page.FullscreenElement().IsZero() {
			docs = append(docs, fd.rt)
		}
		docs = fd.rt.frameDocs(docs)
	}
	return docs
}

// parentFrame is the runtime of the document the runtime's frame is in
// and its frame element there, or nil for the page's.
func (r *Runtime) parentFrame() (*Runtime, page.Node) {
	if r.grp == nil {
		return nil, page.Node{}
	}
	p := r.grp.wins[r.grp.parents[r.win]]
	if p == nil || p == r {
		return nil, page.Node{}
	}
	for _, fd := range p.frames {
		if fd.win == r.win {
			return p, fd.el
		}
	}
	return nil, page.Node{}
}

// topDoc is the runtime of the page's document.
func (r *Runtime) topDoc() *Runtime {
	for {
		p, _ := r.parentFrame()
		if p == nil {
			return r
		}
		r = p
	}
}

// setWindowFullscreen puts the browser's window in fullscreen, or out of
// it, if it is not already.
func (r *Runtime) setWindowFullscreen(on bool) {
	if on == r.windowFullscreen {
		return
	}
	r.windowFullscreen = on
	if r.opt.Fullscreen != nil {
		r.opt.Fullscreen(on)
	}
}

// syncWindowFullscreen puts the browser's window in fullscreen while the
// page shows an element fullscreen, and out of it once it does not.
func (r *Runtime) syncWindowFullscreen() {
	r.setWindowFullscreen(!r.page.FullscreenElement().IsZero())
}

// frameFullscreenGone exits fullscreen in the document as the document of
// its frame fd, shown fullscreen for it, goes away.
func (r *Runtime) frameFullscreenGone(fd *frameDoc) {
	if r.page.FullscreenElement() != fd.el || !r.page.FullscreenForFrame() {
		return
	}
	r.exitFullscreen(nil)
}

// fullscreenEnabled reports whether the permissions policy allows the
// document fullscreen, as policyAllows has it, or allowfullscreen.
func (r *Runtime) fullscreenEnabled() bool { return r.policyAllows("fullscreen", "allowfullscreen") }

// policyAllows reports whether the permissions policy allows the document
// a feature whose default allowlist is 'self': the page's, and a frame's
// whose document above allows it and whose element allows it for its
// origin, as its allow attribute says, or its legacy attribute if any,
// or by default for a document of the origin of the one above.
func (r *Runtime) policyAllows(feature, legacy string) bool {
	p, el := r.parentFrame()
	if p == nil {
		return true
	}
	if !p.policyAllows(feature, legacy) {
		return false
	}
	// The PDF viewer has what its PDF document has, as Chrome's viewer,
	// of another origin, may present its document fullscreen.
	if p.page.PDFEmbed(el) {
		return true
	}
	self, own := p.origin(), r.origin()
	allow, _ := el.Attr("allow")
	if list, ok := allowlist(allow, feature); ok {
		src := "null"
		if u := p.frameURL(el); u != "" {
			src = urlOrigin(u)
		}
		for _, item := range list {
			switch strings.ToLower(item) {
			case "*":
				return true
			case "'self'":
				if own == self && own != "null" {
					return true
				}
			case "'src'":
				if own == src && own != "null" {
					return true
				}
			case "'none'":
			default:
				if o := urlOrigin(item); o != "null" && o == own {
					return true
				}
			}
		}
		return false
	}
	if legacy != "" && el.HasAttr(legacy) {
		return true
	}
	return own == self && own != "null"
}

// urlOrigin is the serialized origin of URL s, "null" for an opaque one.
func urlOrigin(s string) string {
	u, ok := parseURL(s, nil, nil, stNone)
	if !ok {
		return "null"
	}
	return u.origin()
}

// allowlist is the allowlist an iframe's allow attribute gives feature,
// its first directive for it, 'src' if it names none, and whether it has
// one.
func allowlist(allow, feature string) ([]string, bool) {
	for _, d := range strings.Split(allow, ";") {
		f := strings.Fields(d)
		if len(f) == 0 || f[0] != feature {
			continue
		}
		if len(f) == 1 {
			return []string{"'src'"}, true
		}
		return f[1:], true
	}
	return nil, false
}
