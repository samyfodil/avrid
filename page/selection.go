package page

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// fieldSel is the selection of a text field, which it keeps while it is
// not focused: [start, end) in bytes of its value, the caret at start if
// back. scroll is how far an input's line is scrolled, which the next
// render changes to show the caret if reveal, set when the user moved
// it; goal is the x a caret moving up and down keeps to, or NaN. was
// and wasBack are the selection as selectionchange last had it.
type fieldSel struct {
	n          dom.Ref
	start, end int
	back       bool
	reveal     bool
	// typed is set while the caret's reveal waits on the layout only
	// for text typed at it, which reveals it once as well as each time.
	typed   bool
	scroll  float32
	goal    float64
	was     [2]int
	wasBack bool
	// away is set while the document's selection is not the field's,
	// once it was.
	away bool
}

// IsTextField reports whether n is a text area or a text input.
func (n Node) IsTextField() bool {
	if !n.node() {
		return false
	}
	d := n.p.doc
	return d.IsHTML(n.ref(), dom.TagTextarea) || d.IsHTML(n.ref(), dom.TagInput) && textField(n)
}

// Value is text field n's value, as the DOM keeps it apart from its
// value attribute or text; "" for any other node.
func (n Node) Value() string {
	if !n.IsTextField() {
		return ""
	}
	return string(n.p.doc.Value(n.ref()))
}

// ControlValue is the value of input or text area n as scripts read it:
// an input's value in value mode, a text area's with its newlines
// normalized; its value attribute for an input of another mode.
func (n Node) ControlValue() string {
	if !n.node() {
		return ""
	}
	return string(n.p.doc.ScriptValue(n.ref()))
}

// SetValue sets the value of input or text area n, as setting value in
// the DOM does: sanitized, dirty, and, if it changed in a text field,
// with the caret after it.
func (n Node) SetValue(v string) {
	if !n.node() || !n.setValue(v) || !n.IsTextField() {
		return
	}
	v = n.Value()
	s := n.p.selOf(n)
	s.start, s.end, s.back = len(v), len(v), false
	n.p.selMoved(s)
}

func (n Node) setValue(v string) bool {
	if !n.p.doc.SetValue(n.ref(), []byte(v)) {
		return false
	}
	n.p.attrChanged(n.ref(), "value")
	return true
}

// selOf is the selection of text field n.
func (p *Page) selOf(n Node) *fieldSel {
	for i := range p.sels {
		if p.sels[i].n == n.ref() {
			return &p.sels[i]
		}
	}
	p.sels = append(p.sels, fieldSel{n: n.ref(), goal: math.NaN()})
	return &p.sels[len(p.sels)-1]
}

// clamped is n's selection kept inside value v, at character boundaries.
func (s *fieldSel) clamped(v string) (start, end int) {
	at := func(i int) int {
		i = min(max(i, 0), len(v))
		for i > 0 && i < len(v) && !utf8.RuneStart(v[i]) {
			i--
		}
		return i
	}
	start, end = at(s.start), at(s.end)
	s.start, s.end = start, max(start, end)
	return s.start, s.end
}

// Selection is the selection of text field n, in bytes of its value:
// [start, end), with the caret at start if backward, or none at its
// start while it has focus and the document's selection is elsewhere,
// as Chrome's reads.
func (n Node) Selection() (start, end int, backward bool) {
	if !n.IsTextField() {
		return 0, 0, false
	}
	s := n.p.selOf(n)
	if n.selectionAway() {
		return 0, 0, false
	}
	start, end = s.clamped(n.Value())
	return start, end, s.back
}

// SetSelection selects bytes [start, end) of text field n's value, kept
// inside it at character boundaries, start moved to end if after it,
// with the caret at start if backward, reporting whether that changed
// it.
func (n Node) SetSelection(start, end int, backward bool) bool {
	if !n.IsTextField() {
		return false
	}
	s := n.p.selOf(n)
	v := n.Value()
	a, b := s.clamped(v)
	was := [3]int{a, b, boolInt(s.back && a != b)}
	s.start, s.end, s.back, s.goal = min(start, end), end, backward, math.NaN()
	a, b = s.clamped(v)
	n.p.changed()
	n.p.selMoved(s)
	return was != [3]int{a, b, boolInt(s.back && a != b)}
}

// SetRangeText sets text field n's value to v, as its setRangeText does,
// its selection where it was in the text until it selects bytes
// [start, end) of v, and reports whether that changed it.
func (n Node) SetRangeText(v string, start, end int) bool {
	if !n.IsTextField() {
		return false
	}
	s := n.p.selOf(n)
	a, b := s.clamped(n.Value())
	back := s.back && a != b
	n.setValue(v)
	s.start, s.end, s.back, s.goal = min(start, end), end, false, math.NaN()
	c, d := s.clamped(n.Value())
	n.p.changed()
	n.p.selMoved(s)
	return a != c || b != d || back
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SelectionAway notes that the document's selection, which the page's
// scripts keep, left text field n, or with away false that it is n's.
func (n Node) SelectionAway(away bool) {
	if !n.IsTextField() {
		return
	}
	if s := n.p.selOf(n); s.away != away {
		s.away = away
		n.p.changed()
	}
}

// selectionAway reports whether text field n has focus and the
// document's selection is elsewhere, which nothing typed goes in.
func (n Node) selectionAway() bool {
	return n.p.Focused() == n && n.p.selOf(n).away
}

// selMoved notes that text field selection s was set but by an edit,
// which ends the typing going on, as Chrome's selection does when it is
// set, even where it was.
func (p *Page) selMoved(s *fieldSel) {
	p.closeTyping()
	p.selNoted(s)
}

// selNoted queues selectionchange at the text field of selection s if s
// changed since the last one queued there.
func (p *Page) selNoted(s *fieldSel) {
	back := s.back && s.start != s.end
	if s.was == [2]int{s.start, s.end} && s.wasBack == back {
		return
	}
	s.was, s.wasBack = [2]int{s.start, s.end}, back
	p.selectionChanged(s.n)
}

// SelectionChanged queues a task to fire selectionchange at n, a document
// whose selection changed or a text field whose did, unless one is
// queued there, as Chrome has one fire for all the changes until it does:
// at a field, it bubbles.
func (n Node) SelectionChanged() {
	if n.node() {
		n.p.selectionChanged(n.ref())
	}
}

type selChange struct{ field bool }

func (p *Page) selectionChanged(r dom.Ref) {
	if _, ok := p.selChanges[r]; ok {
		return
	}
	t := &selChange{field: p.node(r).IsTextField()}
	if p.selChanges == nil {
		p.selChanges = map[dom.Ref]*selChange{}
	}
	p.selChanges[r] = t
	p.queueTimerTask(func() {
		for r, o := range p.selChanges {
			if o == t {
				delete(p.selChanges, r)
				p.node(r).Dispatch(&Event{Type: "selectionchange", Bubbles: t.field, Trusted: true})
				return
			}
		}
	})
}

// ScriptSelected fires select at text field n, whose selection a script
// changed, as Chrome does with the next frame.
func (n Node) ScriptSelected() {
	if n.IsTextField() {
		ls := &n.p.toplayer
		ls.frameEvents = append(ls.frameEvents, frameEvent{r: n.ref(), e: &Event{Type: "select", Bubbles: true, Trusted: true}})
	}
}

// selection is the layout's Selection of the focused text field, if
// one is.
func (p *Page) selection() layout.Selection {
	f := p.Focused()
	if f.IsZero() || !f.IsTextField() {
		return layout.Selection{}
	}
	s := p.selOf(f)
	a, b := s.clamped(f.Value())
	c := int32(b)
	if s.back {
		c = int32(a)
	}
	if f.selectionAway() {
		return layout.Selection{On: true, Start: c, End: c, Caret: c, Scroll: s.scroll, Away: true}
	}
	return layout.Selection{On: true, Start: int32(a), End: int32(b), Caret: c, Scroll: s.scroll, Reveal: s.reveal}
}

// caretEnds are the anchor and caret of selection s.
func (s *fieldSel) caretEnds() (anchor, caret int) {
	if s.back {
		return s.end, s.start
	}
	return s.start, s.end
}

// setEnds selects from anchor to caret.
func (s *fieldSel) setEnds(anchor, caret int) {
	s.start, s.end, s.back = min(anchor, caret), max(anchor, caret), caret < anchor
}

// stops are the caret stops of focused text field t, laid out, in px
// from its border box, moved with its content where it scrolls it.
func (p *Page) stops(t Node) []layout.Stop {
	if p.Focused() != t || !p.layoutNow() {
		return nil
	}
	stops := p.list.Stops.Slice()
	if k := p.scrollerOf(t.ref()); k != nil && (k.Left != 0 || k.Top != 0) {
		moved := make([]layout.Stop, len(stops))
		for i, s := range stops {
			s.X, s.Y = s.X-float32(k.Left), s.Y-float32(k.Top)
			moved[i] = s
		}
		return moved
	}
	return stops
}

// stopOf is the stop the caret is at before byte off: the last there.
func stopOf(stops []layout.Stop, off int) (layout.Stop, bool) {
	var best layout.Stop
	found := false
	for _, s := range stops {
		if int(s.Off) <= off && (!found || s.Off >= best.Off) {
			best, found = s, true
		}
	}
	return best, found
}

// nearest is the offset of the stop nearest (x, y): on the line y is on,
// or else the nearest line, the one nearest x.
func nearest(stops []layout.Stop, x, y float64) (int, bool) {
	if len(stops) == 0 {
		return 0, false
	}
	dy := func(s *layout.Stop) float64 {
		switch {
		case y < float64(s.Y):
			return float64(s.Y) - y
		case y >= float64(s.Y+s.H):
			return y - float64(s.Y+s.H) + 1e-3
		}
		return 0
	}
	best := &stops[0]
	for i := range stops {
		s := &stops[i]
		ds, db := dy(s), dy(best)
		if ds < db || ds == db && math.Abs(float64(s.X)-x) < math.Abs(float64(best.X)-x) {
			best = s
		}
	}
	return int(best.Off), true
}

// pastLines is the first of stops' offsets if y is above their lines,
// the last if below them, or else o.
func pastLines(stops []layout.Stop, y float64, o int) int {
	top, bottom := float32(math.Inf(1)), float32(math.Inf(-1))
	first, last := int32(math.MaxInt32), int32(-1)
	for _, s := range stops {
		top, bottom = min(top, s.Y), max(bottom, s.Y+s.H)
		first, last = min(first, s.Off), max(last, s.Off)
	}
	switch {
	case y < float64(top):
		return int(first)
	case y >= float64(bottom):
		return int(last)
	}
	return o
}

// lineStops is the offset at the start or end of the line of the caret
// stop before off, or up or down a line (dir -1 or 1) the offset nearest
// x there; ok is false if there is no such line.
func lineStop(stops []layout.Stop, off int, dir int, x float64, end bool) (int, bool) {
	at, ok := stopOf(stops, off)
	if !ok {
		return 0, false
	}
	y := at.Y
	if dir != 0 {
		found := false
		for _, s := range stops {
			if dir < 0 && s.Y < at.Y && (!found || s.Y > y) || dir > 0 && s.Y > at.Y && (!found || s.Y < y) {
				y, found = s.Y, true
			}
		}
		if !found {
			return 0, false
		}
	}
	best := -1
	for i, s := range stops {
		if s.Y != y {
			continue
		}
		b := best < 0
		if !b {
			o := stops[best]
			switch {
			case dir != 0:
				b = math.Abs(float64(s.X)-x) < math.Abs(float64(o.X)-x)
			case end:
				b = s.X > o.X || s.X == o.X && s.Off > o.Off
			default:
				b = s.X < o.X || s.X == o.X && s.Off < o.Off
			}
		}
		if b {
			best = i
		}
	}
	return int(stops[best].Off), true
}

// selectionRTL reports whether selection [a, b) of text field t runs
// right to left: its text does if at both ends it does, or else the
// field does (rtl).
func (p *Page) selectionRTL(t Node, a, b int, rtl bool) bool {
	stops := p.stops(t)
	sa, ok := stopOf(stops, a)
	sb, okb := stopOf(stops, b)
	if ok && okb && sa.RTL == sb.RTL {
		return sa.RTL
	}
	return rtl
}

// moveCaret moves the caret of text field t for key, a key that moves
// it, as Chrome does: with Shift it extends the selection, without it a
// selection collapses; with Ctrl it moves by words.
func (p *Page) moveCaret(t Node, key string, m Mods) {
	v := t.Value()
	s := p.selOf(t)
	if s.reveal {
		p.layoutNow()
	}
	a, b := s.clamped(v)
	anchor, caret := s.caretEnds()
	vertical := key == "ArrowUp" || key == "ArrowDown"
	if !vertical {
		s.goal = math.NaN()
	}
	area := p.doc.IsHTML(t.ref(), dom.TagTextarea)
	switch key {
	case "ArrowLeft", "ArrowRight":
		// Blink's SelectionModifier moves the caret a character or word
		// on in the field's direction, ArrowLeft forward right to left;
		// a selection collapses to the end that is on the key's side in
		// the direction of its text (DirectionOfSelection).
		left := key == "ArrowLeft"
		rtl := false
		if st := p.styleOf(t.ref()); st != 0 {
			rtl = style.Get(p.mem, st).RTL()
		}
		forward := left == rtl
		switch {
		case a != b && !m.Shift:
			caret = a
			if left == p.selectionRTL(t, a, b, rtl) {
				caret = b
			}
		case m.Ctrl && forward:
			caret = wordAfter(v, caret)
		case m.Ctrl:
			caret = wordBefore(v, caret)
		case forward:
			caret = font.GraphemeAfter(v, caret)
		default:
			caret = font.GraphemeBefore(v, caret)
		}
	case "Home", "End":
		end := key == "End"
		switch {
		case m.Ctrl || !area:
			caret = 0
			if end {
				caret = len(v)
			}
		default:
			if o, ok := lineStop(p.stops(t), caret, 0, 0, end); ok {
				caret = o
			}
		}
	case "ArrowUp", "ArrowDown":
		if !area {
			return
		}
		dir := 1
		if key == "ArrowUp" {
			dir = -1
		}
		stops := p.stops(t)
		if math.IsNaN(s.goal) {
			if at, ok := stopOf(stops, caret); ok {
				s.goal = float64(at.X)
			}
		}
		o, ok := lineStop(stops, caret, dir, s.goal, false)
		switch {
		case ok:
			caret = o
		case dir < 0:
			caret = 0
		default:
			caret = len(v)
		}
	}
	if !m.Shift {
		anchor = caret
	}
	s.setEnds(anchor, caret)
	s.reveal, s.typed = true, false
	p.changed()
	p.selMoved(s)
}

func before(v string, i int) int {
	if i <= 0 {
		return 0
	}
	_, k := utf8.DecodeLastRuneInString(v[:i])
	return i - k
}

func after(v string, i int) int {
	if i >= len(v) {
		return len(v)
	}
	_, k := utf8.DecodeRuneInString(v[i:])
	return i + k
}

func wordRune(v string, i int) bool {
	r, _ := utf8.DecodeRuneInString(v[i:])
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// wordBefore is the start of the word before i, past the spaces before
// it.
func wordBefore(v string, i int) int {
	for i > 0 && !wordRune(v, before(v, i)) {
		i = before(v, i)
	}
	for i > 0 && wordRune(v, before(v, i)) {
		i = before(v, i)
	}
	return i
}

// wordAfter is the end of the word after i, past the spaces before it.
func wordAfter(v string, i int) int {
	for i < len(v) && !wordRune(v, i) {
		i = after(v, i)
	}
	for i < len(v) && wordRune(v, i) {
		i = after(v, i)
	}
	return i
}

// selectAround selects, around the caret just placed in text field f, the
// word, run of spaces or mark there for the second click of a press in a
// row, and its line with the line break after it for a third or more, as
// Chrome selects by word and by paragraph.
func (p *Page) selectAround(f Node, clicks int) {
	s := p.selOf(f)
	v := f.Value()
	s.clamped(v)
	_, o := s.caretEnds()
	a, b := o, o
	if clicks >= 3 {
		for a > 0 && v[a-1] != '\n' {
			a--
		}
		for b < len(v) && v[b] != '\n' {
			b++
		}
		if b < len(v) {
			b++
		}
	} else {
		a, b = wordAround(v, o)
	}
	s.setEnds(a, b)
	s.goal, s.reveal, s.typed = math.NaN(), true, false
	p.changed()
	p.selMoved(s)
}

// wordAround is the word, run of spaces, or other character that starts
// at or takes in i of v, or at the end of v or of a line, the one before:
// a word is letters, digits and underscores, with an apostrophe or full
// stop between two of them, as in "it's" and "3.14", and a comma between
// two digits, as Blink picks the word after a boundary.
func wordAround(v string, i int) (start, end int) {
	if v == "" {
		return 0, 0
	}
	if i > 0 && (i >= len(v) || v[i] == '\n') {
		i = before(v, i)
	}
	r, _ := utf8.DecodeRuneInString(v[i:])
	in := func(j int) bool {
		q, _ := utf8.DecodeRuneInString(v[j:])
		if unicode.IsSpace(r) {
			return unicode.IsSpace(q)
		}
		if wordRune(v, j) {
			return true
		}
		if j == 0 || after(v, j) >= len(v) || !wordRune(v, before(v, j)) || !wordRune(v, after(v, j)) {
			return false
		}
		switch q {
		case '\'', '.', '’':
			return true
		case ',':
			pr, _ := utf8.DecodeLastRuneInString(v[:j])
			nx, _ := utf8.DecodeRuneInString(v[after(v, j):])
			return unicode.IsDigit(pr) && unicode.IsDigit(nx)
		}
		return false
	}
	start, end = i, after(v, i)
	if !unicode.IsSpace(r) && !wordRune(v, i) {
		return start, end
	}
	for start > 0 && in(before(v, start)) {
		start = before(v, start)
	}
	for end < len(v) && in(end) {
		end = after(v, end)
	}
	return start, end
}

// mouseSelected notes whether the mouse made the selection of text field
// f a range, to fire select at it as the button is released.
func (p *Page) mouseSelected(f Node) {
	p.events.selected = Node{}
	if s, e, _ := f.Selection(); s != e {
		p.events.selected = f
	}
}

// fireSelect fires select at the text field whose selection the mouse
// made a range, as Chrome does once the button's release and click are
// handled.
func (p *Page) fireSelect() {
	f := p.events.selected
	p.events.selected = Node{}
	if f.IsZero() || !f.IsConnected() {
		return
	}
	if s, e, _ := f.Selection(); s != e {
		f.Dispatch(&Event{Type: "select", Bubbles: true, Trusted: true})
	}
}

// keySelected fires select at text field t if a key changed its
// selection from [start, end) into a range.
func (p *Page) keySelected(t Node, start, end int) {
	if s, e, _ := t.Selection(); s != e && (s != start || e != end) {
		t.Dispatch(&Event{Type: "select", Bubbles: true, Trusted: true})
	}
}

// local is (x, y) of the viewport in px from the corner of n's border
// box, through the transforms n is drawn in.
func (p *Page) local(n Node, x, y float64) (lx, ly float64, ok bool) {
	if !p.layoutNow() {
		return 0, 0, false
	}
	cmds := p.list.Cmds.Slice()
	for _, i := range p.boxesOf(n.ref()) {
		c := &cmds[i]
		h := p.hitter(float32(x), float32(y))
		q, ok := h.square(h.in(uint32(i)))
		p.hitSpaces = h.spaces
		if !ok {
			return 0, 0, false
		}
		g := p.list.Box(c)
		return q[0][0] - float64(g[0]), q[0][1] - float64(g[1]), true
	}
	return 0, 0, false
}

// placeCaret puts the caret of focused text field t at the stop nearest
// (x, y) of the viewport, or with extend, moves the selection's caret
// end there, to the start of t's text above its lines and the end below
// them, as Chrome's drag does.
func (p *Page) placeCaret(t Node, x, y float64, extend bool) {
	lx, ly, ok := p.local(t, x, y)
	if !ok {
		return
	}
	stops := p.stops(t)
	o, ok := nearest(stops, lx, ly)
	if !ok {
		return
	}
	if extend {
		o = pastLines(stops, ly, o)
	}
	s := p.selOf(t)
	s.clamped(t.Value())
	anchor, _ := s.caretEnds()
	if !extend {
		anchor = o
	}
	s.setEnds(anchor, o)
	// Chrome scrolls to the caret as a drag moves it, not where a click
	// puts it on a line partly out of view.
	s.goal, s.reveal, s.typed = math.NaN(), extend, false
	p.changed()
	p.selMoved(s)
}

// fieldOffsetAt is the byte offset of focused text field t's value at
// the caret stop nearest the point (x, y), px of the viewport.
func (p *Page) fieldOffsetAt(t Node, x, y float64) (int, bool) {
	lx, ly, ok := p.local(t, x, y)
	if !ok {
		return 0, false
	}
	return nearest(p.stops(t), lx, ly)
}

// inFieldSelection reports whether the point (x, y) is over text that
// focused text field t has selected.
func (p *Page) inFieldSelection(t Node, x, y float64) bool {
	a, b, _ := t.Selection()
	lx, ly, ok := p.local(t, x, y)
	if a == b || !ok {
		return false
	}
	stops := p.stops(t)
	for _, s := range stops {
		if int(s.Off) < a || int(s.Off) >= b || ly < float64(s.Y) || ly >= float64(s.Y+s.H) {
			continue
		}
		next := float32(math.Inf(1))
		for _, n := range stops {
			if n.Y == s.Y && n.Off > s.Off && int(n.Off) <= b && n.X > s.X {
				next = min(next, n.X)
			}
		}
		if lx >= float64(s.X) && lx < float64(next) && !math.IsInf(float64(next), 1) {
			return true
		}
	}
	return false
}

// selectField selects bytes [anchor, caret) of text field t's value as
// the user does.
func (p *Page) selectField(t Node, anchor, caret int) {
	s := p.selOf(t)
	s.setEnds(anchor, caret)
	s.goal, s.reveal, s.typed = math.NaN(), true, false
	p.changed()
	p.selMoved(s)
}

// editable reports whether the user can change text field t's value.
func (t Node) editable() bool {
	if _, ro := t.Attr("readonly"); ro {
		return false
	}
	return !css.Disabled(t.p.doc, t.ref())
}

// edit replaces the selection of text field t with text, or with text
// empty, deletes it, or if it is the caret alone, the character before
// it (del < 0) or after it (del > 0); it reports whether the value
// changed. There is no undo.
func (p *Page) edit(t Node, text string, del int) bool {
	_, ok := p.replace(t, text, del, false)
	return ok
}

// replace is edit, giving what of text went in, as much as t's maxlength
// lets in, which with step is a step of its own in the history.
func (p *Page) replace(t Node, text string, del int, step bool) (string, bool) {
	if !t.IsTextField() || !t.editable() {
		return "", false
	}
	v := t.Value()
	s := p.selOf(t)
	a, b := s.clamped(v)
	if max, ok := t.maxLength(); ok && text != "" {
		text = cutUTF16(text, max-(utf16Len(v)-utf16Len(v[a:b])))
		if text == "" {
			return "", false
		}
	}
	if text == "" && a == b {
		switch {
		case del < 0 && a > 0:
			a = font.BackspaceBefore(v, a)
		case del > 0 && b < len(v):
			b = font.GraphemeAfter(v, b)
		default:
			return "", false
		}
	}
	// Chrome brings the caret into view after each edit: one waiting
	// from a move of the caret is done before this one.
	if s.reveal && !s.typed {
		p.layoutNow()
	}
	before := fieldState{v, s.start, s.end, s.back}
	p.noteEdit(t)
	if t.p.doc.EditValue(t.ref(), []byte(v[:a]+text+v[b:])) {
		t.p.attrChanged(t.ref(), "value")
	}
	s.start, s.end, s.back, s.goal, s.reveal, s.typed = a+len(text), a+len(text), false, math.NaN(), true, true
	p.selNoted(s)
	if step {
		p.pushUndo(undoStep{n: t, before: before, after: p.fieldState(t)})
		return text, true
	}
	kind := "insert"
	if text == "" {
		kind = typingKind(del)
	}
	p.typed(t, before, kind)
	return text, true
}

// maxLength is text field t's maxlength attribute, if it has one that
// holds a number not below 0.
func (t Node) maxLength() (int, bool) {
	v, ok := t.Attr("maxlength")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return n, err == nil && n >= 0
}

// cutUTF16 is as much of s from its start as fits in n UTF-16 code units,
// none of its characters cut.
func cutUTF16(s string, n int) string {
	for i, r := range s {
		if n -= utf16.RuneLen(r); n < 0 {
			return s[:i]
		}
	}
	return s
}

// editStart is a text control and its value before the user's first edit
// since it last fired change.
type editStart struct {
	n dom.Ref
	v string
}

// noteEdit notes the value of text control t before the user edits it,
// unless it was edited since it last fired change.
func (p *Page) noteEdit(t Node) {
	if p.unchanged.n != t.ref() {
		p.unchanged = editStart{t.ref(), string(p.doc.ScriptValue(t.ref()))}
	}
}

// commitEdit fires change at text control t if the user edited it since
// it last fired change and its value is not what it was before, as Chrome
// does when it loses focus or Enter is pressed in it.
func (p *Page) commitEdit(t Node) {
	if t.IsZero() || p.unchanged.n != t.ref() {
		return
	}
	was := p.unchanged.v
	p.unchanged = editStart{}
	if string(p.doc.ScriptValue(t.ref())) != was {
		t.fireChange()
	}
}

// fireChange fires change at form control n for what the user did to it,
// after which, if the user changed it, it matches :user-valid or
// :user-invalid.
func (n Node) fireChange() {
	n.p.userBlurred(n)
	n.Dispatch(&Event{Type: "change", Bubbles: true, Trusted: true})
}

// userBlurred notes that form control n lost focus or fired change.
func (p *Page) userBlurred(n Node) {
	if p.doc.UserBlurred(n.ref()) {
		p.attrChanged(n.ref(), "value")
	}
}
