package dom

// An option's selectedness and dirtiness, which HTML keeps apart from its
// selected attribute, are bits of its kind byte, which stay with it
// through Compact and cost the Go heap nothing. An option follows its
// selected attribute until its selectedness is set otherwise: by a script
// (which makes it dirty, and then it no longer follows the attribute), or
// by its select settling on one option, as Blink keeps them.
const (
	kindMask    = 0x07
	optExplicit = 0x20 // the selectedness is optSelected, not the selected attribute's presence
	optSelected = 0x40
	optDirty    = 0x80
)

// Selected reports option o's selectedness.
func (d *Document) Selected(o Ref) bool {
	if b := d.u8(o + offKind); b&optExplicit != 0 {
		return b&optSelected != 0
	}
	_, ok := d.Attr(o, "selected")
	return ok
}

// Dirty reports whether option o's selectedness was set by a script.
func (d *Document) Dirty(o Ref) bool { return d.u8(o+offKind)&optDirty != 0 }

var selectedAttr = []byte("selected")

// setSelectedness sets option o's selectedness, recording a change of it
// as one of its selected attribute, which is what styles read it through.
func (d *Document) setSelectedness(o Ref, v bool) {
	was := d.Selected(o)
	p := (*uint8)(d.ptr(o + offKind))
	*p = *p&^optSelected | optExplicit
	if v {
		*p |= optSelected
	}
	if was != v {
		d.record(Change{Kind: ChangeAttr, Node: o, name: d.arena.Bytes(selectedAttr), nameLen: uint32(len(selectedAttr))})
	}
}

// SetSelectedness sets option o's selectedness, telling its select if it
// changed, as Blink's SetSelected does.
func (d *Document) SetSelectedness(o Ref, v bool) {
	if d.Selected(o) != v {
		d.setSelectedness(o, v)
		d.selectednessChanged(o, v)
	}
}

// SetSelected sets option o's selectedness, as a script setting its
// selected does, and makes it dirty unless o is a select's and its
// selectedness stays, as Blink has it.
func (d *Document) SetSelected(o Ref, v bool) {
	was := d.Selected(o)
	d.setSelectedness(o, v)
	if was != v {
		d.selectednessChanged(o, v)
	}
	if was != v || d.OwnerSelect(o) == 0 {
		*(*uint8)(d.ptr(o + offKind)) |= optDirty
	}
}

// selectednessChanged updates option o's select once o's selectedness
// became v, as Blink's OptionSelectionStateChanged: the other options of a
// select not multiple lose theirs, and one of one line left with none
// gets its default.
func (d *Document) selectednessChanged(o Ref, v bool) {
	sel := d.OwnerSelect(o)
	switch {
	case sel == 0:
	case v:
		if !d.multiple(sel) {
			d.deselectOthers(sel, o)
		}
	case d.SingleSelect(sel):
		d.reset(sel, false)
	}
}

// SetSelectedIndex selects option i of select sel alone, making it dirty,
// and none if there is no option i, as setting selectedIndex does.
func (d *Document) SetSelectedIndex(sel Ref, i int) {
	it := optionIter{sel: sel}
	for k, o := 0, it.next(d); o != 0; k, o = k+1, it.next(d) {
		d.setSelectedness(o, k == i)
		if k == i {
			*(*uint8)(d.ptr(o + offKind)) |= optDirty
		}
	}
}

// SelectedOption is select sel's first selected option, 0 if none is.
func (d *Document) SelectedOption(sel Ref) Ref {
	it := optionIter{sel: sel}
	for o := it.next(d); o != 0; o = it.next(d) {
		if d.Selected(o) {
			return o
		}
	}
	return 0
}

// SelectedIndex is the index of select sel's first selected option, -1 if
// none is.
func (d *Document) SelectedIndex(sel Ref) int {
	it := optionIter{sel: sel}
	for k, o := 0, it.next(d); o != 0; k, o = k+1, it.next(d) {
		if d.Selected(o) {
			return k
		}
	}
	return -1
}

// OptionIndex is option o's index among its select's options, 0 if it has
// no select.
func (d *Document) OptionIndex(o Ref) int {
	sel := d.OwnerSelect(o)
	if sel == 0 {
		return 0
	}
	it := optionIter{sel: sel}
	for k, c := 0, it.next(d); c != 0; k, c = k+1, it.next(d) {
		if c == o {
			return k
		}
	}
	return 0
}

// EachListItem calls f with each of select sel's list items in tree
// order, as Blink's HTMLSelectElement::RecalcListItems lists them: its
// options, as EachOption finds them, its hr elements and the optgroups
// not in an optgroup, which a list box shows in rows.
func (d *Document) EachListItem(sel Ref, f func(item Ref)) {
	var group Ref
	for n := d.FirstChild(sel); n != 0; {
		descend := true
		if d.Kind(n) == KindElement && d.NS(n) == NSHTML {
			switch d.Tag(n) {
			case TagSelect:
				descend = false
			case TagOption, TagHr:
				descend = false
				f(n)
			case TagOptgroup:
				if group != 0 {
					descend = false
				} else {
					group = n
					f(n)
				}
			}
		}
		if c := d.FirstChild(n); descend && c != 0 {
			n = c
			continue
		}
		for n != sel && d.Next(n) == 0 {
			if n == group {
				group = 0
			}
			n = d.Parent(n)
		}
		if n == sel {
			return
		}
		if n == group {
			group = 0
		}
		n = d.Next(n)
	}
}

// EachOption calls f with each of select sel's options in tree order: the
// option elements in it but those in a select, hr or option in it, or in
// an optgroup in an optgroup, as Chrome lists them.
func (d *Document) EachOption(sel Ref, f func(o Ref)) {
	it := optionIter{sel: sel}
	for o := it.next(d); o != 0; o = it.next(d) {
		f(o)
	}
}

// optionIter walks a select's options.
type optionIter struct {
	sel, n Ref
	group  Ref // the optgroup n is in
}

func (it *optionIter) next(d *Document) Ref {
	n, descend := it.n, false
	if n == 0 {
		n, descend = it.sel, true
	}
	for {
		if c := d.FirstChild(n); descend && c != 0 {
			n = c
		} else {
			for n != it.sel && d.Next(n) == 0 {
				if n == it.group {
					it.group = 0
				}
				n = d.Parent(n)
			}
			if n == it.sel {
				it.n = n
				return 0
			}
			if n == it.group {
				it.group = 0
			}
			n = d.Next(n)
		}
		descend = true
		if d.Kind(n) != KindElement || d.NS(n) != NSHTML {
			continue
		}
		switch d.Tag(n) {
		case TagOption:
			it.n = n
			return n
		case TagSelect, TagHr:
			descend = false
		case TagOptgroup:
			if it.group != 0 {
				descend = false
			} else {
				it.group = n
			}
		}
	}
}

// OwnerSelect is the select element among whose options option o is, 0 if
// none.
func (d *Document) OwnerSelect(o Ref) Ref {
	group := false
	for a := d.Parent(o); a != 0; a = d.Parent(a) {
		if d.Kind(a) != KindElement || d.NS(a) != NSHTML {
			continue
		}
		switch d.Tag(a) {
		case TagSelect:
			return a
		case TagOption, TagHr:
			return 0
		case TagOptgroup:
			if group {
				return 0
			}
			group = true
		}
	}
	return 0
}

// selectAround is the nearest select element node n is in, 0 if none.
func (d *Document) selectAround(n Ref) Ref {
	for a := d.Parent(n); a != 0; a = d.Parent(a) {
		if d.IsHTML(a, TagSelect) {
			return a
		}
	}
	return 0
}

func (d *Document) multiple(sel Ref) bool {
	_, ok := d.Attr(sel, "multiple")
	return ok
}

// selectSize is select sel's size attribute as Blink parses it, a
// non-negative integer, 0 if it is none.
func (d *Document) selectSize(sel Ref) uint32 {
	v, _ := d.Attr(sel, "size")
	for len(v) > 0 && (v[0] == ' ' || v[0] == '\t' || v[0] == '\n' || v[0] == '\f' || v[0] == '\r') {
		v = v[1:]
	}
	if len(v) > 0 && v[0] == '+' {
		v = v[1:]
	}
	var n uint32
	for _, c := range v {
		if c < '0' || c > '9' {
			break
		}
		if n = n*10 + uint32(c-'0'); n > 1<<20 {
			return 1 << 20
		}
	}
	return n
}

// SingleSelect reports whether select sel shows one option at a time, of
// which one is selected: it is not multiple and its size is 1 at most.
func (d *Document) SingleSelect(sel Ref) bool { return !d.multiple(sel) && d.selectSize(sel) <= 1 }

// OptionDisabled reports whether option o is disabled: by its disabled
// attribute, or its optgroup parent's.
func (d *Document) OptionDisabled(o Ref) bool {
	if _, ok := d.Attr(o, "disabled"); ok {
		return true
	}
	p := d.Parent(o)
	if p != 0 && d.IsHTML(p, TagOptgroup) {
		_, ok := d.Attr(p, "disabled")
		return ok
	}
	return false
}

// reset is HTML's selectedness setting algorithm for select sel, as
// Blink's ResetToDefaultSelection runs it: of a select not multiple, only
// the last selected option stays selected, and if none is and it shows one
// line, its first option not disabled is. removed says sel's selected
// option just left it, so that none is.
func (d *Document) reset(sel Ref, removed bool) {
	if d.multiple(sel) {
		return
	}
	var first, last Ref
	it := optionIter{sel: sel}
	for o := it.next(d); o != 0; o = it.next(d) {
		if d.Selected(o) {
			if last != 0 {
				d.setSelectedness(last, false)
			}
			last = o
		}
		if first == 0 && !d.OptionDisabled(o) {
			if first = o; removed {
				break
			}
		}
	}
	if last == 0 && first != 0 && d.selectSize(sel) <= 1 {
		d.setSelectedness(first, true)
	}
}

// selectDefault gives select sel of one line its default option if none
// of its options is selected.
func (d *Document) selectDefault(sel Ref) {
	if !d.SingleSelect(sel) {
		return
	}
	var first Ref
	it := optionIter{sel: sel}
	for o := it.next(d); o != 0; o = it.next(d) {
		if d.Selected(o) {
			return
		}
		if first == 0 && !d.OptionDisabled(o) {
			first = o
		}
	}
	if first != 0 {
		d.setSelectedness(first, true)
	}
}

// deselectOthers takes the selectedness of select sel's options but o.
func (d *Document) deselectOthers(sel, o Ref) {
	it := optionIter{sel: sel}
	for c := it.next(d); c != 0; c = it.next(d) {
		if c != o && d.Selected(c) {
			d.setSelectedness(c, false)
		}
	}
}

// mayHoldOptions reports whether siblings first to last may be or hold
// option elements.
func (d *Document) mayHoldOptions(first, last Ref) bool {
	for n := first; n != 0; n = d.Next(n) {
		if d.Kind(n) == KindElement && (d.IsHTML(n, TagOption) || d.hasOptions && d.FirstChild(n) != 0) {
			return true
		}
		if n == last {
			break
		}
	}
	return false
}

// optionsIn reports whether siblings first to last are or hold options of
// select sel, and the last selected one.
func (d *Document) optionsIn(sel, first, last Ref) (win Ref, any bool) {
	for n := first; n != 0; n = d.Next(n) {
		for o := n; o != 0; o = nextIn(d, o, n) {
			if d.IsHTML(o, TagOption) && d.OwnerSelect(o) == sel {
				any = true
				if d.Selected(o) {
					win = o
				}
			}
		}
		if n == last {
			break
		}
	}
	return win, any
}

// optionsEntering updates the select siblings first to last entered once
// they are in it, as Blink's OptionInserted: the last selected option they
// bring is selected alone, and if they bring none and it has none
// selected, it gets its default.
func (d *Document) optionsEntering(first, last Ref) {
	if d.held != 0 || !d.mayHoldOptions(first, last) {
		return
	}
	sel := d.selectAround(first)
	if sel == 0 {
		return
	}
	switch win, any := d.optionsIn(sel, first, last); {
	case win != 0:
		if !d.multiple(sel) {
			d.deselectOthers(sel, win)
		}
	case any:
		d.selectDefault(sel)
	}
}

// optionsLeaving is the select siblings first to last are about to take a
// selected option out of, for optionsLeft to reset once they have, as
// Blink's OptionRemoved, 0 if none.
func (d *Document) optionsLeaving(first, last Ref) Ref {
	if d.held != 0 || first == 0 || !d.mayHoldOptions(first, last) {
		return 0
	}
	sel := d.selectAround(first)
	if sel == 0 {
		return 0
	}
	if win, _ := d.optionsIn(sel, first, last); win != 0 {
		return sel
	}
	return 0
}

// optionsLeft resets select sel, if any, once the options optionsLeaving
// found have left it; removed says they only left it, so that none of its
// options is selected.
func (d *Document) optionsLeft(sel Ref, removed bool) {
	if sel != 0 {
		d.reset(sel, removed)
	}
}

// selectChanging is what of element n a change of its attributes may
// change its select's selectedness by, for selectChanged to compare: an
// option's selected attribute and selectedness, a select's multiple and
// size attributes.
func (d *Document) selectChanging(n Ref) uint32 {
	if d.held != 0 || d.Kind(n) != KindElement || d.NS(n) != NSHTML {
		return 0
	}
	var s uint32
	switch d.Tag(n) {
	case TagOption:
		if _, ok := d.Attr(n, "selected"); ok {
			s |= 1
		}
		if d.Selected(n) {
			s |= 2
		}
	case TagSelect:
		if d.multiple(n) {
			s |= 1
		}
		s |= d.selectSize(n) << 1
	}
	return s
}

// selectChanged updates the selectedness element n's change of
// attributes changes, as Blink's attribute changes do: an option not dirty
// follows its selected attribute, and a select that changes multiple keeps
// its first selected option alone, or one that changes size or has none
// resets.
func (d *Document) selectChanged(n Ref, was uint32) {
	if d.held != 0 || d.Kind(n) != KindElement || d.NS(n) != NSHTML {
		return
	}
	now := d.selectChanging(n)
	switch d.Tag(n) {
	case TagOption:
		if now&1 == was&1 || d.Dirty(n) {
			return
		}
		v := now&1 != 0
		d.setSelectedness(n, v)
		if was&2 != 0 != v {
			d.selectednessChanged(n, v)
		}
	case TagSelect:
		switch {
		case now&1 != was&1:
			if o := d.SelectedOption(n); o != 0 {
				d.deselectOthers(n, o)
			} else {
				d.reset(n, false)
			}
		case now != was:
			d.reset(n, false)
		}
	}
}

// nextIn is the node after n in tree order within root, 0 past it.
func nextIn(d *Document, n, root Ref) Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for n != root && d.Next(n) == 0 {
		n = d.Parent(n)
	}
	if n == root {
		return 0
	}
	return d.Next(n)
}
