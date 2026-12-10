package page

import (
	"math"
	"net/url"
	"slices"
	"strings"

	"github.com/samyfodil/avrid/dom"
)

// DataTransfer is what a drag carries, as a drag event's dataTransfer
// has it: data by format, the operations its source allows and the one
// its target picks, and what the event being dispatched may do with it.
type DataTransfer struct {
	types, values []string
	allowed       string
	effect        string
	// effectSet is set once the event being dispatched set the effect.
	effectSet bool
	mode      uint8
	// files are those dragged from outside the page, whose data is read
	// only once they are dropped.
	files []File
}

// Files are the files the drag carries, their data and names readable
// only by the drop, and the types of all of them.
func (d *DataTransfer) Files() (readable []File, types []string) {
	for _, f := range d.files {
		types = append(types, f.Type)
	}
	if d.mode == transferProtected {
		return nil, types
	}
	return d.files, types
}

// What a drag event may do with its DataTransfer: dragstart change it,
// drop read it, the rest only see its formats.
const (
	transferProtected = iota
	transferReadOnly
	transferReadWrite
)

// SetData sets the data of format, if the event may change it.
func (d *DataTransfer) SetData(format, value string) {
	if d.mode != transferReadWrite {
		return
	}
	if i := slices.Index(d.types, format); i >= 0 {
		d.values[i] = value
		return
	}
	d.types = append(d.types, format)
	d.values = append(d.values, value)
}

// Data is the data of format, if the event may read it.
func (d *DataTransfer) Data(format string) string {
	if d.mode == transferProtected {
		return ""
	}
	if i := slices.Index(d.types, format); i >= 0 {
		return d.values[i]
	}
	return ""
}

// ClearData drops the data of format, or all of it if format is "", if
// the event may change it.
func (d *DataTransfer) ClearData(format string) {
	if d.mode != transferReadWrite {
		return
	}
	if format == "" {
		d.types, d.values = nil, nil
		return
	}
	if i := slices.Index(d.types, format); i >= 0 {
		d.types = slices.Delete(d.types, i, i+1)
		d.values = slices.Delete(d.values, i, i+1)
	}
}

// Types are the formats the drag has data in, in the order they were set.
func (d *DataTransfer) Types() []string { return slices.Clone(d.types) }

// EffectAllowed is the operations the source allows, as effectAllowed
// names them.
func (d *DataTransfer) EffectAllowed() string { return d.allowed }

// SetEffectAllowed sets the operations the source allows, in dragstart.
func (d *DataTransfer) SetEffectAllowed(v string) {
	if d.mode == transferReadWrite && opsOf(v) != 0 || v == "none" && d.mode == transferReadWrite {
		d.allowed = v
	}
}

// DropEffect is the operation the target picks, as dropEffect names it.
func (d *DataTransfer) DropEffect() string { return d.effect }

// SetDropEffect sets the operation the target picks.
func (d *DataTransfer) SetDropEffect(v string) {
	switch v {
	case "none", "copy", "link", "move":
		d.effect, d.effectSet = v, true
	}
}

// Drag operations, as a mask of those allowed.
const (
	opCopy = 1 << iota
	opLink
	opMove
)

// opsOf is the operations effectAllowed v allows.
func opsOf(v string) int {
	switch v {
	case "copy":
		return opCopy
	case "link":
		return opLink
	case "move":
		return opMove
	case "copyLink":
		return opCopy | opLink
	case "copyMove":
		return opCopy | opMove
	case "linkMove":
		return opLink | opMove
	case "all", "uninitialized":
		return opCopy | opLink | opMove
	}
	return 0
}

// operation is the drag operation a target that canceled a drag event,
// if it did, picks, as Chrome falls back when it sets no dropEffect.
func (d *DataTransfer) operation(canceled bool) string {
	if !canceled {
		return "none"
	}
	ops := opsOf(d.allowed)
	if d.effectSet {
		if d.effect != "none" && ops&opsOf(d.effect) != 0 {
			return d.effect
		}
		return "none"
	}
	switch {
	case ops == opCopy|opLink|opMove:
		return "copy"
	case ops&opMove != 0:
		return "move"
	case ops&opCopy != 0:
		return "copy"
	case ops&opLink != 0:
		return "link"
	}
	return "none"
}

// dragging is a drag in progress: from src, over target, which picked op.
type dragging struct {
	src, target Node
	op          string
	// onlyOver is set when the target has just changed, for the next
	// update to fire only dragover, as Chrome does.
	onlyOver bool
	data     DataTransfer
	// x and y are where the mouse last moved it to.
	x, y float64
}

// dragThreshold is how far, px, the mouse moves pressed before what it
// pressed on is dragged, as in Chrome.
const dragThreshold = 4

// Drag is what the drag in progress carries, nil if there is none.
func (p *Page) Drag() *DataTransfer {
	if d := p.events.drag; d != nil {
		return &d.data
	}
	return nil
}

// draggable is what pressing on t would drag: the element in or out from
// t that is draggable, a link or image unless it says it is not.
func (p *Page) draggable(t Node) Node {
	for n := t; !n.IsZero(); n = n.Parent() {
		if n.Type() != ElementNode {
			continue
		}
		if v, ok := n.Attr("draggable"); ok {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "true":
				return n
			case "false":
				return Node{}
			}
		}
		if p.doc.IsHTML(n.ref(), dom.TagImg) || p.doc.IsHTML(n.ref(), dom.TagA) && n.HasAttr("href") {
			return n
		}
	}
	return Node{}
}

// dragMoved starts dragging what the main button pressed on once the
// mouse is far enough from where it was pressed: dragstart, and unless
// it is canceled, pointercancel and the drag's first update.
func (p *Page) dragMoved(x, y float64, m Mods) {
	ev := &p.events
	src := ev.dragFrom
	if src.IsZero() || ev.held&1 == 0 || math.Abs(x-ev.dragAt[0]) <= dragThreshold && math.Abs(y-ev.dragAt[1]) <= dragThreshold {
		return
	}
	ev.dragFrom = Node{}
	if !src.inPage() {
		return
	}
	d := &dragging{src: src, op: "none", data: DataTransfer{allowed: "uninitialized", effect: "none", mode: transferReadWrite}}
	if href := p.dragURL(src); href != "" {
		d.data.SetData("text/uri-list", href)
		d.data.SetData("text/plain", href)
		if p.doc.IsHTML(src.ref(), dom.TagA) {
			d.data.SetData("text/html", linkMarkup(src, href))
		}
	}
	for _, kv := range ev.dragData {
		d.data.SetData(kv[0], kv[1])
	}
	ev.dragData = nil
	ev.drag = d
	if !src.Dispatch(p.dragEvent("dragstart", ev.dragAt[0], ev.dragAt[1], 0, ev.held, m, Node{})) {
		ev.drag = nil
		return
	}
	d.data.mode = transferProtected
	t := p.pointerAt(p.ElementAt(x, y))
	ev.capture, ev.pending = Node{}, Node{}
	if !t.IsZero() {
		t.Dispatch(&Event{Type: "pointercancel", Bubbles: true, Trusted: true, Mods: m})
	}
	p.dragUpdate(x, y, m)
	p.dragUpdate(x, y, m)
}

// linkMarkup is the markup dragging link n carries, as Chrome makes it:
// the link with its address href.
func linkMarkup(n Node, href string) string {
	var b strings.Builder
	b.WriteString("<a")
	for _, a := range n.Attrs() {
		v := a.Value
		if a.Name == "href" {
			v = href
		}
		b.WriteString(" " + a.Name + `="`)
		escape(&b, []byte(v), true)
		b.WriteByte('"')
	}
	b.WriteString(">" + n.InnerHTML() + "</a>")
	return b.String()
}

// dragURL is the address dragging n carries, if it is a link or an
// image.
func (p *Page) dragURL(n Node) string {
	var attr string
	switch {
	case p.doc.IsHTML(n.ref(), dom.TagImg):
		attr = "src"
	case p.doc.IsHTML(n.ref(), dom.TagA):
		attr = "href"
	default:
		return ""
	}
	v, ok := n.Attr(attr)
	if !ok {
		return ""
	}
	base, err := url.Parse(p.BaseURL())
	if err != nil {
		return v
	}
	u, err := base.Parse(strings.TrimSpace(v))
	if err != nil {
		return v
	}
	return u.String()
}

// dragEvent is drag event typ at (x, y).
func (p *Page) dragEvent(typ string, x, y float64, button, buttons int, m Mods, related Node) *Event {
	cancelable := typ != "dragleave" && typ != "dragend"
	return &Event{Type: typ, Bubbles: true, Cancelable: cancelable, Trusted: true, X: x, Y: y,
		Button: button, Buttons: buttons, RelatedTarget: related, Mods: m}
}

// dragUpdate moves the drag to (x, y), as Chrome does: drag at its
// source, then, if what it is over changed, dragenter at that and
// dragleave at what it was over, else dragover, which picks the
// operation by being canceled.
func (p *Page) dragUpdate(x, y float64, m Mods) {
	d := p.events.drag
	d.x, d.y = x, y
	t := p.ElementAt(x, y)
	at := func(typ string, n, related Node) bool {
		d.data.effect, d.data.effectSet = "none", false
		return n.Dispatch(p.dragEvent(typ, x, y, 0, p.events.held, m, related))
	}
	if t != d.target {
		at("drag", d.src, Node{})
		canceled := false
		if !t.IsZero() {
			canceled = !at("dragenter", t, d.target)
		}
		if !d.target.IsZero() {
			at("dragleave", d.target, t)
		}
		d.target, d.onlyOver = t, !t.IsZero()
		d.op = d.data.operation(canceled && !t.IsZero())
		return
	}
	if t.IsZero() {
		return
	}
	if !d.onlyOver {
		at("drag", d.src, Node{})
	}
	d.onlyOver = false
	d.op = d.data.operation(!at("dragover", t, Node{}))
}

// DragFiles moves a drag of files from outside the page, as the system
// reports one over its window, to (x, y): it fires what dragging them
// there does, as it does a drag from the page, and none at a source.
// The files need no data until they are dropped.
func (p *Page) DragFiles(x, y float64, files []File, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	ev := &p.events
	if ev.drag != nil && !ev.drag.src.IsZero() {
		return
	}
	if ev.drag == nil {
		ev.drag = &dragging{op: "none", data: DataTransfer{types: []string{"Files"}, values: []string{""},
			allowed: "copy", effect: "none", mode: transferProtected}}
	}
	ev.drag.data.files = files
	p.dragUpdate(x, y, m)
}

// DropFiles drops files from outside the page at (x, y), as Chrome
// does: a last dragover there, and drop if that took them.
func (p *Page) DropFiles(x, y float64, files []File, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	p.DragFiles(x, y, files, m)
	ev := &p.events
	d := ev.drag
	if d == nil || !d.src.IsZero() {
		return
	}
	if t := d.target; !t.IsZero() && d.op != "none" {
		d.data.mode, d.data.effect, d.data.effectSet = transferReadOnly, "none", false
		t.Dispatch(p.dragEvent("drop", x, y, 0, ev.held, m, Node{}))
	}
	ev.drag = nil
}

// DragFilesLeave ends a drag of files from outside the page as it leaves
// the page's window: dragleave where it was.
func (p *Page) DragFilesLeave() {
	p.inputBegins()
	defer p.inputEnds()
	ev := &p.events
	d := ev.drag
	if d == nil || !d.src.IsZero() {
		return
	}
	if t := d.target; !t.IsZero() {
		t.Dispatch(p.dragEvent("dragleave", d.x, d.y, 0, ev.held, Mods{}, Node{}))
	}
	ev.drag = nil
}

// dragEnd ends the drag at (x, y) as the main button is released: drop
// where it is over if that took it, else dragleave there, then dragend
// at its source.
func (p *Page) dragEnd(x, y float64, m Mods, dropped bool) {
	ev := &p.events
	d := ev.drag
	op := "none"
	if t := d.target; !t.IsZero() {
		if dropped && d.op != "none" {
			op = d.op
			d.data.mode, d.data.effect, d.data.effectSet = transferReadOnly, "none", false
			t.Dispatch(p.dragEvent("drop", x, y, 0, ev.held|1, m, Node{}))
		} else {
			t.Dispatch(p.dragEvent("dragleave", x, y, 0, ev.held|1, m, Node{}))
		}
	}
	d.data.mode, d.data.effect = transferProtected, op
	d.src.Dispatch(p.dragEvent("dragend", x, y, 0, ev.held, m, Node{}))
	ev.drag = nil
}
