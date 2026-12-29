package page

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Open parses and renders src as Load does, and keeps the document live:
// it can be read and changed through Document, take input events, and be
// rendered again with Render.
func Open(src []byte, opt Options) (*Page, error) { return open(src, opt, true) }

var errNotLive = errors.New("page: not opened with Open")

// Render renders the document again if it changed since it was last
// rendered. The image Image returned before is then no longer valid.
// Running out of page memory fails the page: every later Render returns
// the error.
func (p *Page) Render() error { return p.renderAgain(true) }

// renderAgain is Render, which collects first if collect and it is due.
func (p *Page) renderAgain(collect bool) (err error) {
	if !p.live {
		return errNotLive
	}
	if p.failed != nil {
		return p.failed
	}
	p.CanvasChanged()
	if !p.between {
		p.forced = false
	}
	if (p.redraw || p.viewsDue) && !p.between {
		p.dirty = true
	}
	if !p.dirty && !p.pinScroll {
		if p.repaint {
			p.repaintCanvases()
		}
		return nil
	}
	defer p.failOutOfMemory(&err)
	if !p.dirty {
		return p.rescroll()
	}
	if collect && p.collectDue() {
		p.Collect()
	}
	p.dirty = false
	return p.render()
}

// failOutOfMemory fails the page, with *err, if it panics having run out
// of page memory.
func (p *Page) failOutOfMemory(err *error) {
	if r := recover(); r != nil {
		e, ok := r.(error)
		if !ok || !errors.Is(e, pagemem.ErrOutOfMemory) {
			panic(r)
		}
		p.failed, *err = e, e
	}
}

// Dirty reports whether the document changed since a frame last rendered
// it.
func (p *Page) Dirty() bool {
	p.CanvasChanged()
	return p.dirty || p.redraw || p.repaint || p.vbar.redraw || p.forced
}

// SetViewport sets the viewport's width and height, in px, for the next
// render. A canvas height floor that was the viewport's height becomes
// the new one.
func (p *Page) SetViewport(width, height int) {
	if width > 0 && height > 0 && (width != p.opt.Width || height != p.opt.Height) {
		if p.opt.MinHeight == p.opt.Height {
			// The canvas stays at least as tall as the viewport, as
			// Chrome's view paints its background over all of it
			// (ViewPainter::PaintBoxDecorationBackground), grown or shrunk.
			p.opt.MinHeight = height
		}
		p.opt.Width, p.opt.Height = width, height
		p.dirty, p.touchedAll = true, true
	}
}

// changed marks the document changed, for the next Render.
func (p *Page) changed() {
	p.dirty, p.relayout, p.touchedAll = true, true, true
	p.syncBase(false)
}

// mutated notes a change to the document's tree, which it lists for
// mayMove to look through.
func (p *Page) mutated() {
	p.dirty, p.touchedAll = true, true
	p.syncBase(false)
}

// attrChanged is changed for setting or removing attribute name of
// element n, which only restyles the document if restyles says so.
func (p *Page) attrChanged(n dom.Ref, name string) {
	p.syncBase(false)
	if strings.EqualFold(name, "content") || strings.EqualFold(name, "name") {
		p.referrerMeta(n)
	}
	if name == "style" {
		p.styleChanged(n)
	} else {
		p.dirty, p.touchedAll = true, true
	}
}

// styleChanged notes a change to the declarations that apply to element
// n alone, as its style attribute's or its scripts' animations' are.
func (p *Page) styleChanged(n dom.Ref) {
	p.dirty = true
	if len(p.touched) < maxTouched {
		p.touched = append(p.touched, n)
	} else {
		p.touchedAll = true
	}
}

// restyles reports whether attribute name changes how the page looks only
// through the styles selectors give, not as HTML or SVG reads it: style
// and class, and those for scripts and assistive technology, which
// browsers draw nothing from.
func restyles(name string) bool {
	switch name {
	case "style", "class", "role", "tabindex":
		return true
	}
	return strings.HasPrefix(name, "data-") || strings.HasPrefix(name, "aria-")
}

// layoutNow renders a changed document, as a browser lays it out before it
// answers where its boxes are.
func (p *Page) layoutNow() bool {
	if (p.dirty || p.pinScroll) && p.live {
		p.between = true
		err := p.renderAgain(false)
		p.between = false
		if err != nil {
			return false
		}
		p.forced = true
	}
	return p.list != nil && p.failed == nil
}

// maxTouched is the most elements whose style attributes changed that
// styledFor looks through.
const maxTouched = 64

// styledFor reports whether element n's style is as the document was last
// styled with, the changes since having set only the style attributes of
// elements other than n and its ancestors, which no selector reads, at a
// time that changes none of their animations, as Blink styles only the
// elements whose style changed before it answers a style.
func (p *Page) styledFor(n dom.Ref) bool {
	d := p.doc
	if !p.retainStyles() || !p.rendered || p.touchedAll || p.pinScroll || p.failed != nil || p.list == nil || d.Shadows() > 0 || p.readsStyleAttr() {
		return false
	}
	moved := p.now != p.styledAt
	for a := n; a != 0 && a != d.Root; a = d.Parent(a) {
		if slices.Contains(p.touched, a) || moved && p.styler.Animated(a) {
			return false
		}
	}
	return true
}

// readsStyleAttr reports whether a selector reads style attributes.
func (p *Page) readsStyleAttr() bool {
	ua, err := style.UA()
	return err != nil || ua.ReadsAttr("style") || p.sheet.ReadsAttr("style")
}

// styleNow styles a changed document, as a browser does before it answers
// a style that does not depend on layout: without laying it out if the
// layout kept may be moved to it, which its next render still does.
func (p *Page) styleNow() bool {
	if !p.live || !p.dirty || p.pinScroll || p.failed != nil {
		return p.layoutNow()
	}
	p.CanvasChanged()
	var err error
	ok := func() bool {
		defer p.failOutOfMemory(&err)
		p.between = true
		defer func() { p.between = false }()
		return p.restyle(true) != nil
	}()
	if err != nil {
		return false
	}
	if !ok {
		return p.layoutNow()
	}
	return p.list != nil
}

// SetTime sets the document timeline's time, from which CSS animations
// run, for the next render; renders are at 0 until it is set.
func (p *Page) SetTime(t time.Duration) {
	if t != p.now {
		p.now = t
		if p.animating {
			p.dirty = true
		}
		p.barHeld()
		p.spinHeld()
		if !p.dirty {
			p.animateImages()
		}
		p.reclaim()
	}
}

// reclaimInterval is how often a live page returns the memory of the pages
// its arenas gave back, as PartitionAlloc's MemoryReclaimer purges every 4 s.
const reclaimInterval = 4 * time.Second

func (p *Page) reclaim() {
	if d := p.now - p.reclaimed; d >= 0 && d < reclaimInterval {
		return
	}
	p.reclaimed = p.now
	// A page the system did not drop stays as it was and is tried again.
	p.mem.Trim()
}

// Animating reports whether the last render styled a CSS animation that
// rendering again at a later time would show changed, an animated image
// has frames left to show, a scroll bar arrow or track is held, which
// scrolls again later, or the wheel animates a scroll.
func (p *Page) Animating() bool {
	return p.animating || len(p.wheelAnims) > 0 || len(p.endsNext) > 0 || len(p.scrollEnds) > 0 || p.vbar.held() || !p.events.spinning.IsZero() || p.styler.HasEvents() || p.cache.animating()
}

// FireAnimationEvents fires the events of the transitions the renders
// since the last call started, ended and canceled, as Chrome does as a
// frame begins.
func (p *Page) FireAnimationEvents() {
	if !p.styler.HasEvents() {
		return
	}
	for _, e := range slices.Clone(p.styler.Events()) {
		p.node(e.Node).Dispatch(&Event{Type: e.Type, Bubbles: true, Cancelable: true, Trusted: true, Name: e.Name, Elapsed: e.Elapsed})
	}
}

// Refresh renders the page again on the next Render, as when a resource
// Options.Resources answered ErrPending for arrives: it lays the page out
// again, and reads again the style sheets and web fonts a load of which
// was pending, as Blink adds a sheet or a font as it arrives rather than
// reading the others again.
func (p *Page) Refresh() {
	waiting := ^uint16(0)
	if c := p.opt.cache; c != nil {
		waiting, c.waiting = c.waiting, 0
	}
	if waiting&(1<<KindStyle) != 0 {
		p.sheetsArrived = true
	}
	if waiting&(1<<KindFont) != 0 {
		p.fontsKey = 0
	}
	p.dirty, p.relayout, p.touchedAll = true, true, true
	for _, c := range p.liveFrames {
		if c != nil {
			c.Refresh()
		}
	}
}

// SetVisible limits the pixels of a live page's Image painted to rows y0
// up to y1, the part of the page on screen; the other rows may hold
// anything. Rows painted for the same render are not painted again.
func (p *Page) SetVisible(y0, y1 int) { p.visible = [2]int{y0, y1} }

// Viewport is the viewport's width and height, in px.
func (p *Page) Viewport() (width, height int) { return p.opt.Width, p.opt.Height }

// Fetch loads the resource at ref, resolved against the document's base
// URL, through Options.Resources as kind, or decodes a data: URL, noting
// how it was fetched, by by, for TakeTimed.
func (p *Page) Fetch(ref string, kind Kind, by Initiator) ([]byte, error) {
	return p.FetchFrom(ref, kind, by, "")
}

// FetchFrom is Fetch for a request whose referrer is the URL referrer
// rather than the document, if not empty, as a module's import has the
// module's URL.
func (p *Page) FetchFrom(ref string, kind Kind, by Initiator, referrer string) ([]byte, error) {
	p.ungenerate()
	u := strings.TrimSpace(ref)
	if base := documentBase(p.doc, &p.opt); base != nil {
		if v, err := base.Parse(u); err == nil {
			u = v.String()
		}
	}
	if p.opt.Resources == nil && !strings.HasPrefix(strings.ToLower(u), "data:") {
		return nil, errNoResources
	}
	defer p.scratch.Reset()
	b, err := fetchURL(&p.opt, &p.scratch, u, kind, referrer)
	if !errors.Is(err, ErrPending) && p.live {
		p.cache.time(&p.opt, u, kind, by)
	}
	return bytes.Clone(b), err
}

var errNoResources = errors.New("page: no Options.Resources to fetch with")

// Quirks reports whether the document is in quirks mode.
func (p *Page) Quirks() bool { return p.doc.Mode == dom.Quirks }

// SetQuirks puts the document in quirks mode if quirks, else in no-quirks
// mode, as a parser document.open made finds its doctype.
func (p *Page) SetQuirks(quirks bool) {
	m := dom.NoQuirks
	if quirks {
		m = dom.Quirks
	}
	if p.doc.Mode != m {
		p.doc.Mode = m
		p.changed()
	}
}

// URL is the document's URL, Options.BaseURL.
func (p *Page) URL() string { return p.opt.BaseURL }

// DocumentURL is the document's URL as its scripts see it: URL, but for
// a document whose Options.DocumentURL sets another.
func (p *Page) DocumentURL() string {
	if p.opt.DocumentURL != "" {
		return p.opt.DocumentURL
	}
	return p.opt.BaseURL
}

// SetURL sets the document's URL, as history.pushState does: relative
// references resolve against it from then on, while what the document
// loaded before stays as it was (see rebase).
func (p *Page) SetURL(u string) {
	old := p.BaseURL()
	p.opt.hrefFrom, p.opt.hrefAt = p.opt.baseFrom(p.doc), p.doc.BaseVersion()
	p.opt.BaseURL, p.opt.DocumentURL = u, ""
	p.rebase(old, false)
}

// MatchMedia reports whether media query list q matches the page, as
// window.matchMedia answers: in its viewport, with a fine pointer that
// can hover, in light mode or, as Options.Dark says, dark.
func (p *Page) MatchMedia(q string) bool {
	if strings.TrimSpace(q) == "" {
		return true
	}
	a := &p.scratch
	m := a.Mark()
	defer a.Release(m)
	md := p.opt.media()
	return md.MatchMediaText(a, a.Bytes([]byte(q)), uint32(len(q)))
}

// BaseURL is the URL the document's relative references resolve against:
// its first base element's, or URL.
func (p *Page) BaseURL() string {
	if base := documentBase(p.doc, &p.opt); base != nil {
		return base.String()
	}
	return p.opt.BaseURL
}

// BaseURLIn is the base URL of document doc, a frame's of the page's, its
// first base element's resolved against fallback, or fallback. One
// NewFrameDocument made falls back instead to the page's base URL when it
// was made.
func (p *Page) BaseURLIn(doc Node, fallback string) string {
	if doc.p != p || p.doc.Kind(doc.ref()) != dom.KindDocument {
		return fallback
	}
	if fd, ok := p.frameDocs[doc.ref()]; ok && fd.base != "" {
		fallback = fd.base
	}
	return baseIn(p.doc, doc.ref(), fallback).String()
}

// Content is a template element's contents fragment.
func (n Node) Content() Node {
	if n.Type() != ElementNode || !n.p.doc.IsHTML(n.ref(), dom.TagTemplate) {
		return Node{}
	}
	return n.p.node(n.p.doc.TemplateContents(n.ref()))
}

// Precedes reports whether n comes before o in tree order, in one tree.
func (n Node) Precedes(o Node) bool {
	if !n.node() || !o.node() || n.p != o.p || n == o {
		return false
	}
	d := n.p.doc
	depth := func(r dom.Ref) int {
		k := 0
		for ; r != 0; r = d.Parent(r) {
			k++
		}
		return k
	}
	a, b := n.ref(), o.ref()
	da, db := depth(a), depth(b)
	for ; da > db; da-- {
		a = d.Parent(a)
	}
	for ; db > da; db-- {
		b = d.Parent(b)
	}
	if a == b {
		return n.ref() == a
	}
	for d.Parent(a) != d.Parent(b) {
		a, b = d.Parent(a), d.Parent(b)
	}
	if d.Parent(a) == 0 {
		return false
	}
	for k := d.Next(a); k != 0; k = d.Next(k) {
		if k == b {
			return true
		}
	}
	return false
}
