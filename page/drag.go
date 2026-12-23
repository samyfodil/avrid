package page

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/imgdec"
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
	// atTarget is set while an event at the drag's target is dispatched,
	// which sees the data as Chrome passes it to a target.
	atTarget bool
	// files are those dragged from outside the page, whose data is read
	// only once they are dropped, or the file of an image dragged in the
	// page, which its dragstart reads but for sealed, an image the page
	// may not read, and which, inPage, reaches no target, as none does
	// in Chrome driven by Playwright, whose drags carry no file data.
	files  []File
	sealed bool
	inPage bool
}

// Files are the files the drag carries, their data and names readable
// only by the drop, and the types of all of them.
func (d *DataTransfer) Files() (readable []File, types []string) {
	if d.atTarget && d.inPage {
		return nil, nil
	}
	for _, f := range d.files {
		types = append(types, f.Type)
	}
	if d.mode == transferProtected || d.sealed {
		return nil, types
	}
	return d.files, types
}

// addFile adds file f, of an image the page may read unless sealed.
func (d *DataTransfer) addFile(f File, sealed bool) {
	if !slices.Contains(d.types, "Files") {
		d.types = append(d.types, "Files")
		d.values = append(d.values, "")
	}
	d.files, d.sealed = append(d.files, f), sealed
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
// the event may change it; files stay.
func (d *DataTransfer) ClearData(format string) {
	if d.mode != transferReadWrite || format == "Files" {
		return
	}
	if format == "" {
		i := slices.Index(d.types, "Files")
		d.types, d.values = nil, nil
		if i >= 0 {
			d.types, d.values = []string{"Files"}, []string{""}
		}
		return
	}
	if i := slices.Index(d.types, format); i >= 0 {
		d.types = slices.Delete(d.types, i, i+1)
		d.values = slices.Delete(d.values, i, i+1)
	}
}

// Types are the formats the drag has data in: at its source in the order
// they were set, at its target as Chrome passes them there, text, then
// a URL, then markup, then the rest; then Files if it carries files.
func (d *DataTransfer) Types() []string {
	ts := d.Items()
	if i := slices.Index(ts, "Files"); i >= 0 {
		ts = append(slices.Delete(ts, i, i+1), "Files")
	}
	return ts
}

// Items are the formats of the drag's items in their order, its files
// where they were added as Files.
func (d *DataTransfer) Items() []string {
	ts := slices.Clone(d.types)
	if d.atTarget && d.inPage {
		ts = slices.DeleteFunc(ts, func(t string) bool { return t == "Files" })
	}
	if d.atTarget {
		rank := func(t string) int {
			if i := slices.Index([]string{"text/plain", "text/uri-list", "text/html"}, t); i >= 0 {
				return i
			}
			return 3
		}
		slices.SortStableFunc(ts, func(a, b string) int { return rank(a) - rank(b) })
	}
	return ts
}

// EffectAllowed is the operations the source allows, as effectAllowed
// names them, at the target as the mask of them Chrome passes there
// names them.
func (d *DataTransfer) EffectAllowed() string {
	if !d.atTarget {
		return d.allowed
	}
	switch ops := opsOf(d.allowed); ops {
	case opCopy | opLink | opMove:
		return "all"
	case 0:
		return "none"
	default:
		for _, v := range []string{"copy", "link", "move", "copyLink", "copyMove", "linkMove"} {
			if opsOf(v) == ops {
				return v
			}
		}
	}
	return "none"
}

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
// fromSel is set for a drag of the selection, the document's or a text
// field's, and host is the editing host the document's is in, if it is.
// edit is set when the target's editable content takes the drag where
// its events let it.
type dragging struct {
	src, target Node
	op          string
	fromSel     bool
	host        Node
	edit        bool
	// fileInput is the file input that takes the files dragged in from
	// outside where they are, and refused is set where a file input does
	// not take them all.
	fileInput Node
	refused   bool
	// onlyOver is set when the target has just changed, for the next
	// update to fire only dragover, as Chrome does.
	onlyOver bool
	data     DataTransfer
	// x and y are where the mouse last moved it to.
	x, y float64
	// out is set once DragOut handed the drag to the window system.
	out bool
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
	ev.dragFrom, ev.inFieldSel = Node{}, false
	if !src.inPage() {
		return
	}
	d := &dragging{src: src, op: "none", data: DataTransfer{allowed: "uninitialized", effect: "none", mode: transferReadWrite}}
	switch href := p.dragURL(src); {
	case href != "" && p.doc.IsHTML(src.ref(), dom.TagImg):
		p.dragImage(&d.data, src, href)
	case href != "":
		d.data.SetData("text/uri-list", href)
		d.data.SetData("text/plain", href)
		if p.doc.IsHTML(src.ref(), dom.TagA) {
			d.data.SetData("text/html", linkMarkup(src, href))
		}
	}
	d.data.inPage = true
	for _, kv := range ev.dragData {
		d.data.SetData(kv[0], kv[1])
	}
	d.fromSel, d.host = ev.dragData != nil, ev.dragHost
	ev.dragData, ev.dragHost = nil, Node{}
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

// dragImage puts what dragging image n, from src, carries in d, as
// Chrome does: the address of the link it is in, else src, the image's
// file once it has loaded, and its markup.
func (p *Page) dragImage(d *DataTransfer, n Node, src string) {
	u := src
	for a := n.Parent(); !a.IsZero(); a = a.Parent() {
		if p.doc.IsHTML(a.ref(), dom.TagA) && a.HasAttr("href") {
			if h := p.dragURL(a); h != "" {
				u = h
			}
			break
		}
	}
	d.SetData("text/uri-list", u)
	if f, ok := p.imageFile(n, src); ok {
		d.addFile(f, !strings.HasPrefix(src, "data:") && !strings.HasPrefix(src, "blob:") &&
			!sameOrigin([]byte(src), []byte(p.URL())) && !n.HasAttr("crossorigin"))
	}
	var b strings.Builder
	b.WriteString("<img")
	for _, a := range n.Attrs() {
		v := a.Value
		if a.Name == "src" {
			v = src
		}
		b.WriteString(" " + a.Name + `="`)
		escape(&b, []byte(v), true)
		b.WriteByte('"')
	}
	b.WriteByte('>')
	d.SetData("text/html", b.String())
}

// imageFile is the file of image n, from src, if it has loaded and is
// of a format it decodes, as Chrome puts it in a drag: named by the last
// segment of src's path, unescaped.
func (p *Page) imageFile(n Node, src string) (File, bool) {
	if p.opt.Resources == nil {
		return File{}, false
	}
	defer p.scratch.Reset()
	md := p.opt.media()
	at, _, found := imageSource(p.doc, n.ref(), &md, &p.scratch)
	base := p.baseOf(n.ref())
	if !found || base == nil {
		return File{}, false
	}
	b, err := load(&p.opt, &p.scratch, string(resolve(&p.scratch, []byte(base.String()), at)), KindImage, byElement(p.doc, n.ref(), false))
	if err != nil || len(b) == 0 {
		return File{}, false
	}
	typ := imgdec.Type(b)
	if typ == "" && isSVG(b) {
		typ = "image/svg+xml"
	}
	if typ == "" {
		return File{}, false
	}
	return File{Name: fileName(src), Type: typ, Data: bytes.Clone(b), Modified: time.Now()}, true
}

// fileName is the name Chrome gives a file from address u: the last
// segment of its path, to a ';', with its escapes decoded as UTF-8, or
// byte for byte if they are not UTF-8.
func fileName(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	if i := strings.Index(u, "://"); i >= 0 {
		j := strings.IndexByte(u[i+3:], '/')
		if j < 0 {
			return ""
		}
		u = u[i+3+j:]
	} else if i := strings.IndexByte(u, ':'); i >= 0 {
		u = u[i+1:]
	}
	u = strings.TrimSuffix(u, "/")
	u = u[strings.LastIndexByte(u, '/')+1:]
	if i := strings.IndexByte(u, ';'); i >= 0 {
		u = u[:i]
	}
	var b []byte
	for i := 0; i < len(u); i++ {
		if u[i] == '%' && i+2 < len(u) && isHex(u[i+1]) && isHex(u[i+2]) {
			b = append(b, unhex(u[i+1])<<4|unhex(u[i+2]))
			i += 2
			continue
		}
		b = append(b, u[i])
	}
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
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
	u, err := p.baseOf(n.ref()).Parse(strings.TrimSpace(v))
	if err != nil {
		return v
	}
	return u.String()
}

// dragEvent is drag event typ at (x, y).
func (p *Page) dragEvent(typ string, x, y float64, button, buttons int, m Mods, related Node) *Event {
	cancelable := typ != "dragleave" && typ != "dragend"
	if d := p.events.drag; d != nil {
		d.data.atTarget = typ != "dragstart" && typ != "drag" && typ != "dragend"
	}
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
		p.editDrag(d, t, x, y, canceled, m)
		return
	}
	if t.IsZero() {
		return
	}
	if !d.onlyOver {
		at("drag", d.src, Node{})
	}
	d.onlyOver = false
	canceled := !at("dragover", t, Node{})
	d.op = d.data.operation(canceled)
	p.editDrag(d, t, x, y, canceled, m)
}

// editDrag has editable content at (x, y) on t take drag d where its
// events left it to Chrome, unless they were canceled: a text field
// that can be edited, but not where its own selection being dragged is,
// or content the page's scripts say takes it there, if d carries text,
// a URL or markup. It moves the selection being dragged, if that is
// editable and focused and Control is not held, else copies, if the
// source allows that.
func (p *Page) editDrag(d *dragging, t Node, x, y float64, canceled bool, m Mods) {
	d.edit, d.fileInput, d.refused = false, Node{}, false
	if canceled || t.IsZero() {
		return
	}
	if d.src.IsZero() && t.IsFileInput() && slices.Contains(d.data.types, "Files") {
		if t.Disabled() || !t.HasAttr("multiple") && len(d.data.files) > 1 {
			d.refused = true
		} else {
			d.op, d.fileInput = "copy", t
		}
		return
	}
	carries := false
	for _, f := range []string{"text/plain", "text/uri-list", "text/html"} {
		carries = carries || slices.Contains(d.data.types, f)
	}
	if !carries {
		return
	}
	if t.IsTextField() {
		if !t.editable() {
			return
		}
		if d.fromSel && d.src == t {
			if o, ok := p.fieldOffsetAt(t, x, y); ok {
				if a, b, _ := t.Selection(); o > a && o < b {
					return
				}
			}
		}
	} else if p.onEdit == nil || !p.onEdit(t, "dropAt", editPoint(t, x, y)+" "+strconv.Itoa(boolInt(d.fromSel))) {
		return
	}
	op := "copy"
	if f := p.Focused(); d.fromSel && !m.Ctrl && !f.IsZero() && (d.src.IsTextField() && f == d.src && d.src.editable() || !d.host.IsZero() && f == d.host) {
		op = "move"
	}
	if opsOf(d.data.allowed)&opsOf(op) == 0 {
		op = "none"
	}
	d.op, d.edit = op, op != "none"
}

// A DragItem is data of a type a drag from outside the page carries,
// as its dataTransfer has it: text/plain, text/uri-list or text/html.
type DragItem struct {
	Type, Data string
}

// DragIn moves a drag from outside the page, as the system reports one
// over its window, to (x, y): it fires what dragging its data there
// does, as it does a drag from the page, and none at a source. Its files
// need no data until they are dropped.
func (p *Page) DragIn(x, y float64, items []DragItem, files []File, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	ev := &p.events
	if d := ev.drag; d != nil && !d.src.IsZero() {
		if d.out {
			p.dragUpdate(x, y, m)
		}
		return
	}
	if ev.drag == nil {
		var types, values []string
		for _, it := range items {
			types, values = append(types, it.Type), append(values, it.Data)
		}
		if len(files) > 0 || len(items) == 0 {
			types, values = append(types, "Files"), append(values, "")
		}
		ev.drag = &dragging{op: "none", data: DataTransfer{types: types, values: values,
			allowed: "copy", effect: "none", mode: transferProtected}}
	}
	ev.drag.data.files = files
	p.dragUpdate(x, y, m)
}

// DropIn drops a drag from outside the page at (x, y), as Chrome does:
// a last dragover there, and drop if that took it. A file input there
// that is not disabled takes its files unless drop is canceled, as
// files picked for it, if it takes more than one or there is one; one
// that does not take them gets dragleave in place of drop. A text field
// or content the page edits takes its text as a drag in the page puts it
// there.
func (p *Page) DropIn(x, y float64, items []DragItem, files []File, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	p.DragIn(x, y, items, files, m)
	ev := &p.events
	d := ev.drag
	if d != nil && d.out {
		if t := d.target; !t.IsZero() {
			if d.op != "none" {
				p.dropAt(d, t, x, y, ev.held, m)
			} else {
				t.Dispatch(p.dragEvent("dragleave", x, y, 0, ev.held, m, Node{}))
			}
		}
		d.target, d.op, d.edit = Node{}, "none", false
		return
	}
	if d == nil || !d.src.IsZero() {
		return
	}
	if t := d.target; !t.IsZero() && d.op != "none" {
		d.data.mode, d.data.effect, d.data.effectSet = transferReadOnly, "none", false
		if t.Dispatch(p.dragEvent("drop", x, y, 0, ev.held, m, Node{})) {
			switch {
			case !d.fileInput.IsZero():
				d.fileInput.SetFilesFromPaths(files)
			case d.edit:
				d.data.atTarget = true
				p.dropEdit(d, t, x, y, false)
			}
		}
	} else if !t.IsZero() && d.refused {
		t.Dispatch(p.dragEvent("dragleave", x, y, 0, ev.held, m, Node{}))
	}
	ev.drag = nil
}

// DragInLeave ends a drag from outside the page as it leaves the page's
// window: dragleave where it was.
func (p *Page) DragInLeave() {
	p.inputBegins()
	defer p.inputEnds()
	ev := &p.events
	d := ev.drag
	if d == nil || !d.src.IsZero() && !d.out {
		return
	}
	if t := d.target; !t.IsZero() {
		t.Dispatch(p.dragEvent("dragleave", d.x, d.y, 0, ev.held, Mods{}, Node{}))
	}
	if d.out {
		d.target, d.op, d.edit = Node{}, "none", false
		return
	}
	ev.drag = nil
}

// DragOut hands the drag of the page's content the mouse is making to
// the window system, as it leaves the window for other programs': start
// gets what it carries, as a target outside the page does, its text,
// URL and markup in that order and the paths of its files that have
// them, and the operations its source allows, as effectAllowed names
// them. If start takes it, without an error, the drag fires dragleave
// where it was over and takes no more mouse input: drags over the
// window, DragIn and DropIn, move it as they come back from the window
// system, until DragOutEnd ends it. It reports whether start took it;
// with no drag of the page's own, or one already out, it is not called.
func (p *Page) DragOut(start func(items []DragItem, paths []string, allowed string) error) bool {
	p.inputBegins()
	defer p.inputEnds()
	d := p.events.drag
	if d == nil || d.src.IsZero() || d.out {
		return false
	}
	var items []DragItem
	for _, t := range []string{"text/plain", "text/uri-list", "text/html"} {
		if i := slices.Index(d.data.types, t); i >= 0 {
			items = append(items, DragItem{Type: t, Data: d.data.values[i]})
		}
	}
	var paths []string
	for _, f := range d.data.files {
		if f.Path != "" {
			paths = append(paths, f.Path)
		}
	}
	if start(items, paths, d.data.allowed) != nil {
		return false
	}
	if t := d.target; !t.IsZero() {
		t.Dispatch(p.dragEvent("dragleave", d.x, d.y, 0, p.events.held, Mods{}, Node{}))
	}
	d.target, d.op, d.edit, d.out = Node{}, "none", false, true
	return true
}

// DragOutEnd ends the drag DragOut handed out, the drop that ended it
// having done effect with it, "copy", "move", "link" or "none": dragend
// at its source, its dropEffect effect.
func (p *Page) DragOutEnd(effect string) {
	p.inputBegins()
	defer p.inputEnds()
	ev := &p.events
	d := ev.drag
	if d == nil || !d.out {
		return
	}
	if opsOf(effect) == 0 || effect == "uninitialized" || effect == "all" {
		effect = "none"
	}
	d.data.mode, d.data.effect = transferProtected, effect
	d.src.Dispatch(p.dragEvent("dragend", d.x, d.y, 0, ev.held, Mods{}, Node{}))
	ev.drag = nil
}

// DragFiles, DropFiles and DragFilesLeave are DragIn, DropIn and
// DragInLeave of a drag of files alone.
func (p *Page) DragFiles(x, y float64, files []File, m Mods) { p.DragIn(x, y, nil, files, m) }
func (p *Page) DropFiles(x, y float64, files []File, m Mods) { p.DropIn(x, y, nil, files, m) }
func (p *Page) DragFilesLeave()                              { p.DragInLeave() }

// dropAt drops drag d on its target t at (x, y): drop, then, if that was
// not canceled, its editable content takes it.
func (p *Page) dropAt(d *dragging, t Node, x, y float64, held int, m Mods) {
	op := d.op
	d.data.mode, d.data.effect, d.data.effectSet = transferReadOnly, "none", false
	if t.Dispatch(p.dragEvent("drop", x, y, 0, held, m, Node{})) && d.edit {
		d.data.atTarget = true
		p.dropEdit(d, t, x, y, op == "move")
	}
	if !d.src.IsConnected() && !d.host.IsZero() {
		d.src = d.host
	}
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
			p.dropAt(d, t, x, y, ev.held|1, m)
		} else {
			t.Dispatch(p.dragEvent("dragleave", x, y, 0, ev.held|1, m, Node{}))
		}
	}
	d.data.mode, d.data.effect = transferProtected, op
	d.src.Dispatch(p.dragEvent("dragend", x, y, 0, ev.held, m, Node{}))
	ev.drag = nil
}
