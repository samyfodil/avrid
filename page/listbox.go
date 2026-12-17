package page

import (
	"math"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// listBox is what a select shown as a list box keeps of the user's
// selection, as Blink's ListBoxSelectType does: the options the active
// selection runs from and to, whether it selects or deselects, the
// selection when it was anchored, and the selection when change last
// fired; and what the user typed ahead, when, and the letter typed over
// and over.
type listBox struct {
	anchor, end, ring Node
	state             bool
	nonContig         bool
	cached            []bool
	last              []bool
	typed             []rune
	typedAt           float64
	repeating         rune
}

// listOf is the state of list box s, nil if s is not one, made with the
// first selected option as both ends of its active selection, where
// Blink's DidSelectOption puts them as the parser selects it.
func (p *Page) listOf(s dom.Ref) *listBox {
	d := p.doc
	if s == 0 || !d.IsHTML(s, dom.TagSelect) || !style.ListBox(d, s) {
		return nil
	}
	if b, ok := p.lists[s]; ok {
		return b
	}
	if p.lists == nil {
		p.lists = map[dom.Ref]*listBox{}
	}
	b := &listBox{}
	if i := d.SelectedIndex(s); i >= 0 {
		o := p.node(p.options(p.node(s), false)[i])
		b.anchor, b.end = o, o
	}
	p.lists[s] = b
	return b
}

// showOption has list box s scrolled at the next layout to show option o,
// as Blink's ScrollToOption does.
func (p *Page) showOption(s dom.Ref, o Node) {
	if o.IsZero() {
		return
	}
	if p.showOpts == nil {
		p.showOpts = map[dom.Ref]dom.Ref{}
	}
	p.showOpts[s] = o.ref()
	p.dirty, p.relayout = true, true
}

// activeEnd is the option list box s's selection ends at, or its last
// selected, as Blink's ActiveSelectionEnd.
func (p *Page) activeEnd(s dom.Ref, b *listBox) Node {
	if !b.end.IsZero() && p.doc.OwnerSelect(b.end.ref()) == s {
		return b.end
	}
	opts := p.options(p.node(s), false)
	for i := len(opts) - 1; i >= 0; i-- {
		if p.doc.Selected(opts[i]) {
			return p.node(opts[i])
		}
	}
	return Node{}
}

// didSelect follows a script's change to option o's selectedness, to v,
// in list box s, as Blink's ListBoxSelectType::DidSelectOption: one that
// selects it alone, as one in a select not multiple does, or the first,
// becomes the active selection's ends, and the list box scrolls to show
// where that ends.
func (p *Page) didSelect(s dom.Ref, b *listBox, o Node, v, alone bool) {
	if v {
		if b.anchor.IsZero() || alone {
			b.anchor = o
			b.cached = p.selectedStates(s)
		}
		if b.end.IsZero() || alone {
			b.end = o
		}
	}
	p.showOption(s, p.activeEnd(s, b))
}

// selectedStates are whether each option of select s is selected.
func (p *Page) selectedStates(s dom.Ref) []bool {
	opts := p.options(p.node(s), false)
	st := make([]bool, len(opts))
	for i, o := range opts {
		st[i] = p.doc.Selected(o)
	}
	return st
}

// listKey does what key, with modifiers m, does at list box t, as
// Blink's ListBoxSelectType::DefaultEventHandler: the arrows, Page Up and
// Page Down, Home and End move the end of its active selection, which
// selects the options from its anchor there, with Shift keeping the
// anchor and in a select multiple with Control moving alone, and Control
// with Space there toggles that option. It scrolls the list box to show
// where the selection ends and fires input and change if that changed
// which options are selected, and reports whether it took the key.
func (p *Page) listKey(t Node, key string, m Mods) bool {
	s := t.ref()
	b := p.listOf(s)
	if b == nil {
		return false
	}
	d := p.doc
	opts := slices.Clone(p.options(t, false))
	items := p.listItems(s)
	_, multiple := d.Attr(s, "multiple")
	index := func(o Node) int {
		if o.IsZero() {
			return -1
		}
		return slices.Index(items, o.ref())
	}
	// valid is Blink's NextValidOption: the last option that can be
	// selected within skip steps of i going dir, or the last before.
	valid := func(i, dir, skip int) int {
		good := -1
		for i += dir; i >= 0 && i < len(items); i += dir {
			skip--
			if !d.IsHTML(items[i], dom.TagOption) || d.OptionDisabled(items[i]) {
				continue
			}
			good = i
			if skip <= 0 {
				break
			}
		}
		return good
	}
	// pageAway is Blink's NextSelectableOptionPageAway, a list box's size
	// less one away.
	pageAway := func(i, dir int) int {
		page := p.listSize(s) - 1
		if dir > 0 {
			return valid(0, 1, page+i)
		}
		return valid(len(items)-1, -1, page+len(items)-1-i)
	}
	selected := func(last bool) int {
		at := -1
		for i, o := range items {
			if d.IsHTML(o, dom.TagOption) && d.Selected(o) {
				at = i
				if !last {
					break
				}
			}
		}
		return at
	}
	end, handled := -1, false
	if e := index(b.end); e < 0 || d.OwnerSelect(b.end.ref()) != s {
		switch key {
		case "ArrowDown":
			end, handled = valid(selected(true), 1, 1), true
		case "PageDown":
			end, handled = pageAway(selected(true), 1), true
		case "ArrowUp":
			start := selected(false)
			if start < 0 {
				start = len(items)
			}
			end, handled = valid(start, -1, 1), true
		case "PageUp":
			end, handled = pageAway(selected(false), -1), true
		}
	} else {
		switch key {
		case "ArrowDown":
			end, handled = valid(e, 1, 1), true
		case "ArrowUp":
			end, handled = valid(e, -1, 1), true
		case "PageDown":
			end, handled = pageAway(e, 1), true
		case "PageUp":
			end, handled = pageAway(e, -1), true
		}
	}
	switch key {
	case "Home":
		end, handled = valid(-1, 1, 1), true
	case "End":
		end, handled = valid(len(items), -1, 1), true
	}
	ctrl := m.Ctrl
	if runtime.GOOS == "darwin" {
		ctrl = m.Meta
	}
	if multiple && key == " " && (ctrl || b.nonContig) && !b.end.IsZero() {
		// Blink's ToggleSelection: the option alone, the others kept.
		b.last = p.selectedStates(s)
		b.state = !d.Selected(b.end.ref())
		b.anchor, b.cached = b.end, b.last
		p.selectRange(s, b, opts, b.anchor, false)
		p.listChanged(t, b)
		return true
	}
	if end < 0 || !handled {
		return false
	}
	b.last = p.selectedStates(s)
	b.end = p.node(items[end])
	b.nonContig = multiple && ctrl
	selectNew := !multiple || m.Shift || !b.nonContig
	if selectNew {
		b.state = true
	}
	deselect := !multiple || !m.Shift && selectNew
	if b.anchor.IsZero() || slices.Index(opts, b.anchor.ref()) < 0 || deselect {
		if deselect {
			for _, o := range opts {
				p.setSelected(o, false)
			}
		}
		b.anchor, b.cached = b.end, p.selectedStates(s)
	}
	p.showOption(s, b.end)
	if selectNew {
		p.selectRange(s, b, opts, b.anchor, deselect)
		p.listChanged(t, b)
	}
	p.ringEnd(s, b)
	return true
}

// ringEnd has b's end show the focus ring in select multiple s while its
// selection is not contiguous, as Blink's UpdateMultiSelectFocus.
func (p *Page) ringEnd(s dom.Ref, b *listBox) {
	r := Node{}
	if _, multiple := p.doc.Attr(s, "multiple"); !multiple {
		return
	} else if b.nonContig && !p.doc.OptionDisabled(b.end.ref()) {
		r = b.end
	}
	if r != b.ring {
		b.ring, p.dirty = r, true
	}
}

// selectRange sets the options from b's anchor, or from one option, to
// its end selected or not as b's state has it, and the others as they
// were when it was anchored, or with deselect not selected, as Blink's
// UpdateListBoxSelection.
func (p *Page) selectRange(s dom.Ref, b *listBox, opts []dom.Ref, from Node, deselect bool) {
	i, j := slices.Index(opts, from.ref()), slices.Index(opts, b.end.ref())
	lo, hi := min(i, j), max(i, j)
	for k, o := range opts {
		switch {
		case p.doc.OptionDisabled(o):
		case k >= lo && k <= hi:
			p.setSelected(o, b.state)
		case deselect || k >= len(b.cached):
			p.setSelected(o, false)
		default:
			p.setSelected(o, b.cached[k])
		}
	}
	p.ringEnd(s, b)
	p.showOption(s, p.activeEnd(s, b))
}

// setSelected sets option o's selectedness to v, as the user's choice
// does.
func (p *Page) setSelected(o dom.Ref, v bool) {
	if p.doc.Selected(o) != v {
		p.doc.SetSelected(o, v)
		p.attrChanged(o, "selected")
	}
}

// listChanged fires input and change at list box t if the options
// selected are not those b last fired them for, as Blink's
// ListBoxOnChange.
func (p *Page) listChanged(t Node, b *listBox) {
	now := p.selectedStates(t.ref())
	if slices.Equal(now, b.last) {
		return
	}
	b.last = now
	t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true})
	t.fireChange()
}

// listSize is the number of rows list box s shows, as Blink's
// ListBoxSize.
func (p *Page) listSize(s dom.Ref) int {
	v, _ := p.doc.Attr(s, "size")
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			break
		}
		n = min(10*n+int(c-'0'), 1<<20)
	}
	if n >= 1 {
		return n
	}
	return 4
}

// keepListScrolls keeps where the layout scrolled list boxes to show an
// option.
func (p *Page) keepListScrolls() {
	clear(p.showOpts)
	for s := range p.lists {
		if !p.connectedAnywhere(s) {
			delete(p.lists, s)
		}
	}
	for _, k := range p.list.Scrollers.Slice() {
		if !p.doc.IsHTML(k.Node, dom.TagSelect) || [2]int32{k.Left, k.Top} == p.scrolls[k.Node] {
			continue
		}
		if p.scrolls == nil {
			p.scrolls = map[dom.Ref][2]int32{}
		}
		p.scrolls[k.Node] = [2]int32{k.Left, k.Top}
		p.boxMoved(k.Node)
	}
}

// listPress focuses list box t, or the one option t is in, and selects, for a press of the main button with modifiers m at
// page point (x, y) on list box t or an option in it, the option there,
// as Blink's ListBoxSelectType::UpdateSelectedState: alone, or with
// Control in a select multiple toggled, the others kept, or with Shift
// the options from the anchor to it.
func (p *Page) listPress(t Node, x, y float64, m Mods) {
	d := p.doc
	s := t.ref()
	if d.IsHTML(s, dom.TagOption) {
		s = d.OwnerSelect(s)
	}
	b := p.listOf(s)
	if b == nil || css.Disabled(d, s) {
		return
	}
	// Its handler focuses it with no focus type, which shows the focus
	// ring as a focus from the mouse does not.
	p.setFocus(p.node(s), true)
	o, opts := p.optionAt(s, x, y)
	if o.IsZero() || d.OptionDisabled(o.ref()) {
		return
	}
	p.listHeld = p.node(s)
	_, multiple := d.Attr(s, "multiple")
	ctrl := m.Ctrl
	if runtime.GOOS == "darwin" {
		ctrl = m.Meta
	}
	toggle, rng := multiple && ctrl && !m.Shift, multiple && m.Shift
	b.last = p.selectedStates(s)
	b.state = !(toggle && d.Selected(o.ref()))
	if !toggle && !rng {
		for _, r := range opts {
			if r != o.ref() {
				p.setSelected(r, false)
			}
		}
	}
	if b.anchor.IsZero() || slices.Index(opts, b.anchor.ref()) < 0 || !rng {
		b.anchor, b.cached = o, p.selectedStates(s)
	}
	b.end = o
	p.selectRange(s, b, opts, b.anchor, !toggle)
}

// optionAt is the option of list box s whose row is at page point (x, y)
// in its scrollport, if any, and its options.
func (p *Page) optionAt(s dom.Ref, x, y float64) (Node, []dom.Ref) {
	k := p.scrollerOf(s)
	if k == nil || k.Rows[1] <= 0 {
		return Node{}, nil
	}
	px, py := p.port(k)
	x, y = x-float64(px), y-float64(py)
	row := math.Floor(float64((float32(y) + float32(k.Top) - k.Rows[0]) / k.Rows[1]))
	opts := slices.Clone(p.options(p.node(s), false))
	items := p.listItems(s)
	if x < 0 || x >= float64(k.W) || y < 0 || y >= float64(k.H) || row < 0 || row >= float64(len(items)) ||
		!p.doc.IsHTML(items[int(row)], dom.TagOption) {
		return Node{}, opts
	}
	return p.node(items[int(row)]), opts
}

// listItems are the rows of list box s, as Blink's GetListItems: its
// options, each optgroup one is in before its first.
func (p *Page) listItems(s dom.Ref) []dom.Ref {
	d := p.doc
	var items []dom.Ref
	var group dom.Ref
	for _, o := range p.options(p.node(s), false) {
		g := d.Parent(o)
		if !d.IsHTML(g, dom.TagOptgroup) {
			g = 0
		}
		if g != 0 && g != group {
			items = append(items, g)
		}
		group = g
		items = append(items, o)
	}
	return items
}

// listDrag selects, as the mouse held from a press on an option of list
// box t moves to (x, y), as Blink's ListBoxSelectType does: in a select
// multiple the options from the anchor to the one there, keeping the
// others as they were, or else that option alone.
func (p *Page) listDrag(t Node, x, y float64) {
	s := t.ref()
	b := p.listOf(s)
	o, opts := p.optionAt(s, x, y)
	if b == nil || o.IsZero() || css.Disabled(p.doc, s) {
		return
	}
	if _, multiple := p.doc.Attr(s, "multiple"); multiple {
		if !b.anchor.IsZero() && slices.Index(opts, b.anchor.ref()) >= 0 {
			b.end = o
			p.selectRange(s, b, opts, b.anchor, false)
		}
		return
	}
	b.anchor, b.end, b.cached = o, o, p.selectedStates(s)
	p.selectRange(s, b, opts, b.anchor, true)
}

// listType selects the option of list box t whose label starts with what
// the user typed, text last, as Blink's HTMLSelectElement::TypeAheadFind
// and TypeAhead::HandleEvent do: the letters typed within a second of each
// other, or the next option starting with a letter typed over and over.
// It reports whether t took the key.
func (p *Page) listType(t Node, text string) bool {
	s := t.ref()
	b := p.listOf(s)
	if b == nil || css.Disabled(p.doc, s) {
		return false
	}
	now := p.shiftClock()
	if p.events.clock == nil {
		now = float64(time.Now().UnixNano()) / 1e6
	}
	if now < b.typedAt {
		return true
	}
	if now-b.typedAt > 1000 {
		b.typed = b.typed[:0]
	}
	b.typedAt = now
	c, _ := utf8.DecodeRuneInString(text)
	b.typed = append(b.typed, c)
	items := p.listItems(s)
	if len(items) == 0 {
		return true
	}
	prefix, from := b.typed, 1
	if c == b.repeating {
		prefix = []rune{c}
	} else if len(b.typed) > 1 {
		b.repeating, from = 0, 0
	} else {
		b.repeating = c
	}
	for i, o := range items {
		if p.doc.IsHTML(o, dom.TagOption) && p.doc.Selected(o) {
			from += i
			break
		}
	}
	for k := range items {
		o := p.node(items[(from+k)%len(items)])
		if !p.doc.IsHTML(o.ref(), dom.TagOption) || p.doc.OptionDisabled(o.ref()) {
			continue
		}
		label, _ := o.Attr("label")
		if label == "" {
			label = o.Text()
		}
		if !foldPrefix(strings.TrimLeftFunc(label, unicode.IsSpace), prefix) {
			continue
		}
		for _, r := range p.options(t, false) {
			p.setSelected(r, r == o.ref())
		}
		p.didSelect(s, b, o, true, true)
		// Blink's ListBoxOnChange fires change alone while it has no
		// selection saved.
		if len(b.last) == 0 {
			t.fireChange()
		} else {
			p.listChanged(t, b)
		}
		return true
	}
	return true
}

// foldPrefix reports whether s starts with prefix, ignoring case.
func foldPrefix(s string, prefix []rune) bool {
	for _, r := range prefix {
		c, n := utf8.DecodeRuneInString(s)
		if n == 0 || c != r && !strings.EqualFold(string(c), string(r)) {
			return false
		}
		s = s[n:]
	}
	return true
}
