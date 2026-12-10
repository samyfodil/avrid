package page

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// OnTask sets fn to be given the tasks the page queues, such as firing
// toggle events, for the embedder to run after the task running, in
// order with its own. Without it a task runs at once.
func (p *Page) OnTask(fn func(task func())) { p.onTask = fn }

func (p *Page) queueTask(task func()) {
	if p.onTask == nil {
		task()
		return
	}
	p.onTask(task)
}

// OnTimerTask sets fn to be given the tasks the page queues to run as a
// timer set to wait no time does, after the timers set before them, as
// Chrome runs selectionchange events. Without it they go as OnTask's do.
func (p *Page) OnTimerTask(fn func(task func())) { p.onTimerTask = fn }

func (p *Page) queueTimerTask(task func()) {
	if p.onTimerTask == nil {
		p.queueTask(task)
		return
	}
	p.onTimerTask(task)
}

// A toggleTask fires a toggle event at an element: one whose state it
// changed since, going from old.
type toggleTask struct{ old string }

// queueToggle queues a task to fire a toggle event at element r, which
// went from state old to now, shown or hidden by source if not zero, or,
// with one queued, queues it again after the others with its first old
// state, as HTML's toggle task trackers do.
func (p *Page) queueToggle(r dom.Ref, old, now string, source Node) {
	if t := p.toggles[r]; t != nil {
		old = t.old
	}
	t := &toggleTask{old: old}
	if p.toggles == nil {
		p.toggles = map[dom.Ref]*toggleTask{}
	}
	p.toggles[r] = t
	p.queueTask(func() {
		for r, o := range p.toggles {
			if o == t {
				delete(p.toggles, r)
				p.node(r).Dispatch(&Event{Type: "toggle", Trusted: true, OldState: old, NewState: now, RelatedTarget: source})
				return
			}
		}
	})
}

func openState(open bool) string {
	if open {
		return "open"
	}
	return "closed"
}

// detailsOpened runs as details element r has its open attribute added, or
// with open unset removed: it queues its toggle event and, opened, closes
// the other open details of its name.
func (p *Page) detailsOpened(r dom.Ref, open bool) {
	p.queueToggle(r, openState(!open), openState(open), Node{})
	if open {
		if o := p.openInGroup(r); o != 0 {
			p.node(o).RemoveAttr("open")
		}
	}
}

// openInGroup is the open details element other than r of the name of
// details r in its tree, 0 if none or if r has no name.
func (p *Page) openInGroup(r dom.Ref) dom.Ref {
	d := p.doc
	name, ok := d.Attr(r, "name")
	if !ok || len(name) == 0 {
		return 0
	}
	p.namedDetails = true
	root := r
	for up := d.Parent(root); up != 0; up = d.Parent(up) {
		root = up
	}
	for n := d.FirstChild(root); n != 0; n = next(d, n) {
		if n == r || !d.IsHTML(n, dom.TagDetails) {
			continue
		}
		if v, ok := d.Attr(n, "name"); ok && string(v) == string(name) {
			if _, open := d.Attr(n, "open"); open {
				return n
			}
		}
	}
	return 0
}

// detailsInserted closes the open details elements put in the tree with
// c whose name another open one in it has, as HTML's insertion steps for
// details do.
func (p *Page) detailsInserted(c dom.Ref) {
	if !p.namedDetails {
		return
	}
	d := p.doc
	for n := c; n != 0; n = nextWithin(d, n, c) {
		if !d.IsHTML(n, dom.TagDetails) {
			continue
		}
		if _, open := d.Attr(n, "open"); open && p.openInGroup(n) != 0 {
			p.node(n).RemoveAttr("open")
		}
	}
}

// nextWithin is the node after n in tree order within c, 0 after the last.
func nextWithin(d *dom.Document, n, c dom.Ref) dom.Ref {
	if f := d.FirstChild(n); f != 0 {
		return f
	}
	for n != c {
		if s := d.Next(n); s != 0 {
			return s
		}
		n = d.Parent(n)
	}
	return 0
}

// LoadedDetails queues the toggle events of the details elements the
// parser made open, as Chrome fires them.
func (p *Page) LoadedDetails() {
	d := p.doc
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if !d.IsHTML(n, dom.TagDetails) {
			continue
		}
		if _, ok := d.Attr(n, "name"); ok {
			p.namedDetails = true
		}
		if _, open := d.Attr(n, "open"); open {
			p.queueToggle(n, "closed", "open", Node{})
		}
	}
}

// toggleSummary opens or closes the details element of the summary a
// click at t activates, if it activates one: the nearest summary of its
// details around t with no link before it. It reports whether it did.
func (p *Page) toggleSummary(t Node) bool {
	d := p.doc
	for r := t.ref(); r != 0 && d.Kind(r) == dom.KindElement; r = d.Parent(r) {
		if d.IsHTML(r, dom.TagButton) || d.IsHTML(r, dom.TagInput) || d.IsHTML(r, dom.TagLabel) ||
			(d.IsHTML(r, dom.TagA) || d.IsHTML(r, dom.TagArea)) && css.Focusable(d, r) {
			return false
		}
		if det := css.SummaryDetails(d, r); det != 0 {
			p.node(det).ToggleAttr("open")
			return true
		}
	}
	return false
}
