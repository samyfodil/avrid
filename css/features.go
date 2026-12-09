package css

import (
	"bytes"

	"github.com/samyfodil/avrid/pagemem"
)

// Reach is the elements a change to one element may change what
// selectors match.
type Reach uint8

const (
	ReachSelf     Reach = 1 << iota // the element
	ReachSubtree                    // its descendants
	ReachSiblings                   // its siblings and their descendants
	ReachAll                        // any element
	// ReachHas: the elements whose matches read a :has() argument list
	// matched from its ancestors or, one that starts with a sibling
	// combinator, from their earlier siblings or its own.
	ReachHas
)

// features is where a sheet's selectors read what scripts change, as
// the Reach of a change to it: an element's classes, id and attributes,
// by the hash of their lower-cased names in names, the attributes
// pseudo-classes read, its place among its siblings, and its children
// and text.
type features struct {
	names                  pagemem.Vec[feature]
	state, structure, text Reach
	dir                    Reach // :dir(), which reads an auto element's text
	defined                Reach
	others                 Reach // :default, which reads other buttons' types
	of                     int   // the Sels counted, -1 before
}

// feature is the reach of a class, id or attribute name, by kind and
// hash, in an open-addressed table; kind 0 is an empty slot.
type feature struct {
	kind  SelKind
	reach Reach
	_     [2]byte
	hash  uint32
}

func (f *features) slot(kind SelKind, h uint32) *feature {
	fs := f.names.Slice()
	mask := uint32(len(fs) - 1)
	for i := (h ^ uint32(kind)*0x9e3779b9) & mask; ; i = (i + 1) & mask {
		if e := &fs[i]; e.kind == 0 || e.kind == kind && e.hash == h {
			return e
		}
	}
}

func (f *features) add(kind SelKind, h uint32, pos Reach) {
	e := f.slot(kind, h)
	e.kind, e.hash = kind, h
	e.reach |= pos
}

func (f *features) reach(kind SelKind, h uint32) Reach { return f.slot(kind, h).reach }

// feats is sh's features, found again once it has more selectors.
func (sh *Sheet) feats() *features {
	sels := sh.Sels.Slice()
	f := &sh.fs
	if f.of == len(sels) && f.names.Cap() > 0 {
		return f
	}
	n := 0
	for i := range sels {
		switch sels[i].Kind {
		case SelID, SelClass, SelAttr:
			n++
		}
	}
	size := 8
	for size < 2*n+1 {
		size *= 2
	}
	f.names.Free()
	*f = features{names: pagemem.MakeVecAlone[feature](sh.arena, size), of: len(sels)}
	for _, r := range sh.Rules.Slice() {
		f.complex(sels, r.Sel, ReachSelf)
	}
	if sh.Scopes.Len() > 1 {
		for _, sc := range sh.Scopes.Slice()[1:] {
			for _, h := range [2]uint32{sc.Start, sc.End} {
				if h != 0 {
					f.list(sels, h, ReachSelf|ReachSubtree)
				}
			}
		}
	}
	return f
}

func (f *features) list(sels []Sel, h uint32, pos Reach) {
	for k := uint32(1); k <= sels[h].NameLen; k++ {
		f.complex(sels, sels[h+k].Sub, pos)
	}
}

// complex adds the features of the complex selector at i, whose subject
// is at pos.
func (f *features) complex(sels []Sel, i uint32, pos Reach) {
	for ; ; i++ {
		s := &sels[i]
		switch s.Kind {
		case SelEnd:
			return
		case SelComb:
			switch {
			case pos == ReachHas:
				// Within a :has() argument every element is one the
				// anchor's subjects read.
			case s.Op == NextSibling || s.Op == SubsequentSibling:
				f.structure |= pos
				pos |= ReachSiblings
			default:
				pos |= ReachSubtree
			}
		case SelID, SelClass, SelAttr:
			f.add(s.Kind, s.Hash, pos)
		case SelPseudo:
			f.pseudo(sels, s, pos)
		}
	}
}

func (f *features) pseudo(sels []Sel, s *Sel, pos Reach) {
	switch s.Op {
	case PseudoEmpty:
		f.text |= pos
	case PseudoFirstChild, PseudoLastChild, PseudoOnlyChild, PseudoFirstOfType, PseudoLastOfType, PseudoOnlyOfType,
		PseudoNthChild, PseudoNthLastChild, PseudoNthOfType, PseudoNthLastOfType:
		f.structure |= pos
		if s.Sub != 0 {
			f.list(sels, s.Sub, pos|ReachSiblings)
		}
	case PseudoPlaceholderShown:
		f.text |= pos
		f.state |= pos
	case PseudoDir:
		f.state |= pos
		f.dir |= pos
	case PseudoIs, PseudoWhere, PseudoNot:
		f.list(sels, s.Sub, pos)
	case PseudoHas:
		f.structure |= ReachHas
		f.list(sels, s.Sub, ReachHas)
	case PseudoHost, PseudoHostContext:
		if s.Sub != 0 {
			f.list(sels, s.Sub, pos|ReachSubtree)
		}
	case PseudoDefined:
		f.defined |= pos
	case PseudoDefault:
		f.state |= pos
		f.others |= pos
	case PseudoValid, PseudoInvalid, PseudoUserValid, PseudoUserInvalid:
		f.state |= pos
		f.others |= pos
		f.text |= pos
	case PseudoRoot, PseudoScope, PseudoHover, PseudoActive, PseudoFocus, PseudoFocusVisible, PseudoFocusWithin:
		// What these read changes the tree's root, the scope or the
		// matched focus and pointer, which the caller watches.
	default:
		f.state |= pos
	}
}

// ClassReach is the reach of an element gaining or losing class name.
func (sh *Sheet) ClassReach(name []byte) Reach { return sh.feats().reach(SelClass, HashName(name)) }

// IDReach is the reach of an element gaining or losing id name.
func (sh *Sheet) IDReach(name []byte) Reach { return sh.feats().reach(SelID, HashName(name)) }

// AttrReach is the reach of a change to an element's attribute with
// lower-cased name, besides its classes and id, through the selectors
// naming it and the pseudo-classes reading it. The element matched as
// focused, which reads autofocus, tabindex and hidden, is the caller's
// to watch.
func (sh *Sheet) AttrReach(name []byte) Reach {
	f := sh.feats()
	r := f.reach(SelAttr, HashName(name))
	if i := bytes.LastIndexByte(name, ':'); i >= 0 {
		r |= f.reach(SelAttr, HashName(name[i+1:]))
	}
	switch string(name) {
	case "checked", "selected", "value", "href", "open", "required", "readonly", "placeholder":
		r |= f.state
	case "disabled", "lang", "contenteditable", "dir":
		// Fieldsets disable, and languages and editing pass to, their
		// descendants.
		if f.state != 0 {
			r |= f.state | ReachSubtree
		}
	case "class", "id", "hidden", "tabindex", "autofocus":
	case "type", "name", "form", "max", "min", "step", "multiple":
		// Read by the pseudo-classes of an element's own state but
		// :default, which reads other buttons' types.
		r |= f.state
		if f.others != 0 {
			r |= ReachAll
		}
	default:
		if matcherAttrs[string(name)] {
			r |= ReachAll
		}
	}
	return r
}

// ChildrenReach is the reach, onto its children and onto itself, of a
// change to an element's children.
func (sh *Sheet) ChildrenReach() (children, self Reach) {
	f := sh.feats()
	if f.others != 0 {
		// A button put before others in a form may become its default.
		return f.structure | ReachAll, f.text
	}
	return f.structure, f.text
}

// DefinedReach is the reach of a custom element becoming defined.
func (sh *Sheet) DefinedReach() Reach { return sh.feats().defined }

// TextReach is the reach of a change to the text in an element.
func (sh *Sheet) TextReach() Reach { return sh.feats().text }

// DirReach is the reach of a change to the auto directionality of an
// element: to its text, or a dir attribute or <bdi> inside it.
func (sh *Sheet) DirReach() Reach { return sh.feats().dir }
