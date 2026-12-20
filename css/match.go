package css

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/samyfodil/avrid/bidi"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Matcher matches compiled selectors against elements, right to left.
type Matcher struct {
	Doc *dom.Document
	Mem *pagemem.Memory // where the selectors' names live
	Sel []Sel
	// Positional is set when matching consulted the subject's position among
	// its siblings, its children, or its following siblings' subtrees:
	// results that a sibling with the same attributes can't reuse.
	Positional bool
	// Focus is the focused element (see Autofocus), or 0.
	Focus dom.Ref
	// HasAnchor, if set, is called with each element a :has() argument
	// list is matched from: sib if an argument starts with a sibling
	// combinator, deep if such an argument has another combinator.
	HasAnchor func(anchor dom.Ref, sib, deep bool)
	// State, if set, is called with each element whose hover or active
	// state matching read, and the pseudo-class, PseudoHover or
	// PseudoActive, that read it.
	State func(e dom.Ref, op uint8)
	// Tree is the shadow tree the rules being matched come from, 0 for
	// the document's; Shadow keeps them to it, as author rules are kept.
	Tree   uint32
	Shadow bool
	inHost bool // matching the argument of :host(), where the host has its features
	treeEl dom.Ref
	treeOf uint32 // the shadow tree of treeEl
	anchor dom.Ref
	scope  dom.Ref // the scoping root :scope matches, 0 for the root element
	depth  int
	// The last auto directionality computed, which an element's
	// descendants ask for again.
	autoDoc *dom.Document
	autoEl  dom.Ref
	autoRes int32
}

// IsPseudo reports whether n is a generated pseudo-element node.
func IsPseudo(d *dom.Document, n dom.Ref) bool {
	return d.Kind(n) == dom.KindElement && d.NS(n) == dom.NSNone
}

func (m *Matcher) element(n dom.Ref) bool {
	return n != 0 && m.Doc.Kind(n) == dom.KindElement && m.Doc.NS(n) != dom.NSNone
}

// parent is e's parent in the tree it belongs to: a host's child the flat
// tree moved into a slot keeps the host. The host of the tree being matched
// has no parent, so a selector cannot leave the tree.
func (m *Matcher) parent(e dom.Ref) dom.Ref {
	if m.Doc.Shadows() > 0 {
		if m.Shadow && m.Tree != 0 && e == m.Doc.Host(m.Tree) {
			return 0
		}
		if h, _, _, _, ok := m.Doc.Moved(e); ok {
			return h
		}
	}
	p := m.Doc.Parent(e)
	if m.element(p) {
		return p
	}
	return 0
}

func (m *Matcher) prev(e dom.Ref) dom.Ref {
	if m.Doc.Shadows() > 0 {
		if _, p, _, _, ok := m.Doc.Moved(e); ok {
			return p
		}
	}
	for e = m.Doc.Prev(e); e != 0; e = m.Doc.Prev(e) {
		if m.element(e) {
			return e
		}
	}
	return 0
}

func (m *Matcher) next(e dom.Ref) dom.Ref {
	if m.Doc.Shadows() > 0 {
		if _, _, n, _, ok := m.Doc.Moved(e); ok {
			return n
		}
	}
	for e = m.Doc.Next(e); e != 0; e = m.Doc.Next(e) {
		if m.element(e) {
			return e
		}
	}
	return 0
}

func (m *Matcher) name(s *Sel) []byte { return m.bytes(s.Name, s.NameLen) }
func (m *Matcher) val(s *Sel) []byte  { return m.bytes(s.Val, s.ValLen) }

func (m *Matcher) bytes(r pagemem.Ref, n uint32) []byte {
	if n == 0 {
		return nil
	}
	return m.Mem.Slice(r, n)
}

// Match reports whether the complex selector starting at i matches e.
func (m *Matcher) Match(i uint32, e dom.Ref) bool {
	m.depth = 0
	if m.Shadow && m.Doc.Shadows() > 0 && !m.inTree(i, e) {
		return false
	}
	return m.complex(i, e)
}

// tree is the shadow tree e belongs to.
func (m *Matcher) tree(e dom.Ref) uint32 {
	if e != m.treeEl {
		m.treeEl, m.treeOf = e, m.Doc.Tree(e)
	}
	return m.treeOf
}

// inTree reports whether the selector at i, from tree m.Tree, may match
// e: e is in that tree or is its host, or the selector reaches that tree
// through ::slotted() or ::part().
func (m *Matcher) inTree(i uint32, e dom.Ref) bool {
	if m.tree(e) == m.Tree || m.Tree != 0 && e == m.Doc.Host(m.Tree) {
		return true
	}
	for m.Sel[i].Kind != SelEnd && m.Sel[i].Kind != SelComb {
		i++
	}
	s := &m.Sel[i]
	return s.Kind == SelComb && (s.Op == Slotted || s.Op == Part)
}

// hostOnly reports whether the compound at i is one a featureless host may
// match: :host, :host-context() and logical pseudo-classes, :has() only
// beside :host; or the anchor of a :has() argument.
func (m *Matcher) hostOnly(i uint32) bool {
	host, has := false, false
	for ; m.Sel[i].Kind != SelEnd && m.Sel[i].Kind != SelComb; i++ {
		s := &m.Sel[i]
		if s.Kind == SelAnchor {
			return true
		}
		if s.Kind != SelPseudo {
			return false
		}
		switch s.Op {
		case PseudoHost, PseudoHostContext:
			host = true
		case PseudoHas:
			has = true
		case PseudoIs, PseudoWhere, PseudoNot:
		default:
			return false
		}
	}
	return host || !has
}

// featureless reports whether e is the host of the tree being matched,
// which only :host and :host-context() match outside :host()'s argument.
func (m *Matcher) featureless(e dom.Ref) bool {
	return m.Shadow && !m.inHost && m.Tree != 0 && m.Doc.Shadows() > 0 && e == m.Doc.Host(m.Tree)
}

func (m *Matcher) complex(i uint32, e dom.Ref) bool {
	j, ok := m.compound(i, e)
	if !ok {
		return false
	}
	s := &m.Sel[j]
	if s.Kind == SelEnd {
		return true
	}
	depth := m.depth
	r := false
	switch s.Op {
	case Child:
		m.depth = depth + 1
		p := m.parent(e)
		r = p != 0 && m.complex(j+1, p)
	case Descendant:
		m.depth = depth + 1
		for p := m.parent(e); p != 0 && !r; p = m.parent(p) {
			r = m.complex(j+1, p)
		}
	case NextSibling:
		if depth == 0 {
			m.Positional = true
		}
		p := m.prev(e)
		r = p != 0 && m.complex(j+1, p)
	case SubsequentSibling:
		if depth == 0 {
			m.Positional = true
		}
		for p := m.prev(e); p != 0 && !r; p = m.prev(p) {
			r = m.complex(j+1, p)
		}
	case Slotted:
		m.depth = depth + 1
		if _, _, _, slot, ok := m.Doc.Moved(e); ok && slot != 0 && m.tree(slot) == m.Tree {
			r = m.complex(j+1, slot)
		}
	case Part:
		m.depth = depth + 1
		if t := m.tree(e); t != 0 {
			if h := m.Doc.Host(t); m.tree(h) == m.Tree {
				r = m.complex(j+1, h)
			}
		}
	}
	m.depth = depth
	return r
}

// compound matches the compound at i and returns the index of the entry
// that ends it.
func (m *Matcher) compound(i uint32, e dom.Ref) (uint32, bool) {
	if m.featureless(e) && !m.hostOnly(i) {
		return i, false
	}
	for ; ; i++ {
		s := &m.Sel[i]
		switch s.Kind {
		case SelEnd, SelComb:
			return i, true
		}
		if !m.simple(s, e) {
			return i, false
		}
	}
}

func (m *Matcher) simple(s *Sel, e dom.Ref) bool {
	d := m.Doc
	switch s.Kind {
	case SelUniversal:
		return s.NS == 0 || inNS(d, e, s.NS)
	case SelType:
		if s.NS != 0 && !inNS(d, e, s.NS) {
			return false
		}
		if d.NS(e) == dom.NSHTML {
			if t := dom.Tag(s.Op); t != dom.TagUnknown {
				return d.Tag(e) == t
			}
			return equalFoldBytes(d.Name(e), m.name(s))
		}
		return string(d.Name(e)) == string(m.name(s))
	case SelID:
		v, ok := m.attr(e, "id")
		if !ok {
			return false
		}
		if d.Mode == dom.Quirks {
			return equalFoldBytes(v, m.name(s))
		}
		return string(v) == string(m.name(s))
	case SelClass:
		v, ok := m.attr(e, "class")
		return ok && hasWord(v, m.name(s), d.Mode == dom.Quirks)
	case SelAttr:
		return m.matchAttr(s, e)
	case SelPseudo:
		return m.pseudo(s, e)
	case SelAnchor:
		return e == m.anchor
	}
	return false
}

func (m *Matcher) attr(e dom.Ref, name string) ([]byte, bool) { return m.Doc.Attr(e, name) }

func hasWord(list, w []byte, fold bool) bool {
	for i := 0; i < len(list); {
		for i < len(list) && isWS(list[i]) {
			i++
		}
		j := i
		for j < len(list) && !isWS(list[j]) {
			j++
		}
		if j > i && (string(list[i:j]) == string(w) || fold && equalFoldBytes(list[i:j], w)) {
			return true
		}
		i = j
	}
	return false
}

func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func equalFoldBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if lowerByte(a[i]) != lowerByte(b[i]) {
			return false
		}
	}
	return true
}

// caseInsensitiveAttrs are the HTML attributes whose values selectors
// compare case-insensitively on HTML elements.
var caseInsensitiveAttrs = [...]string{"accept", "accept-charset", "align", "alink", "axis",
	"bgcolor", "charset", "checked", "clear", "codetype", "color", "compact", "declare", "defer",
	"dir", "direction", "disabled", "enctype", "face", "frame", "hreflang", "http-equiv", "lang",
	"language", "link", "media", "method", "multiple", "nohref", "noresize", "noshade", "nowrap",
	"readonly", "rel", "rev", "rules", "scope", "scrolling", "selected", "shape", "target", "text",
	"type", "valign", "valuetype", "vlink"}

func (m *Matcher) matchAttr(s *Sel, e dom.Ref) bool {
	d := m.Doc
	html := d.NS(e) == dom.NSHTML
	name := m.name(s)
	attrs := d.Attrs(e)
	for k := range attrs {
		a := &attrs[k]
		if a.NS != dom.NSNone && s.NS != nsAnyAttr {
			continue
		}
		an := d.AttrName(a)
		if html {
			if !equalFoldBytes(an, name) {
				continue
			}
		} else if string(an) != string(name) {
			continue
		}
		if s.Op == AttrExists {
			return true
		}
		fold := s.Flags&FlagCaseI != 0
		if !fold && s.Flags&FlagCaseS == 0 && html {
			for _, ci := range caseInsensitiveAttrs {
				if equalFold(an, ci) {
					fold = true
					break
				}
			}
		}
		if attrValue(s.Op, d.AttrValue(a), m.val(s), fold) {
			return true
		}
	}
	return false
}

func eq(a, b []byte, fold bool) bool {
	if fold {
		return equalFoldBytes(a, b)
	}
	return string(a) == string(b)
}

func attrValue(op uint8, v, want []byte, fold bool) bool {
	switch op {
	case AttrEquals:
		return eq(v, want, fold)
	case AttrIncludes:
		if len(want) == 0 {
			return false
		}
		for _, c := range want {
			if isWS(c) {
				return false
			}
		}
		return hasWord(v, want, fold)
	case AttrDash:
		return eq(v, want, fold) || len(v) > len(want) && v[len(want)] == '-' && eq(v[:len(want)], want, fold)
	case AttrPrefix:
		return len(want) > 0 && len(v) >= len(want) && eq(v[:len(want)], want, fold)
	case AttrSuffix:
		return len(want) > 0 && len(v) >= len(want) && eq(v[len(v)-len(want):], want, fold)
	case AttrSubstr:
		if len(want) == 0 {
			return false
		}
		for i := 0; i+len(want) <= len(v); i++ {
			if eq(v[i:i+len(want)], want, fold) {
				return true
			}
		}
	}
	return false
}

// MatchScoped reports whether the complex selector starting at i, of a
// rule in @scope sc, matches e through a scoping root that e is in scope
// of, and the nearest such root's distance up from e in generations.
func (m *Matcher) MatchScoped(scopes []Scope, sc, i uint32, e dom.Ref) (prox int, ok bool) {
	return m.scoped(scopes, sc, i, false, e)
}

// scoped matches the complex selector at i, or with list the selector list
// at header i, relative to the nearest root of scope sc that e is in.
func (m *Matcher) scoped(scopes []Scope, sc, i uint32, list bool, e dom.Ref) (int, bool) {
	saveAnchor, saveScope, saveDepth := m.anchor, m.scope, m.depth
	defer func() { m.anchor, m.scope, m.depth = saveAnchor, saveScope, saveDepth }()
	s := &scopes[sc]
	gen := 0
	for r := e; r != 0; r, gen = m.parent(r), gen+1 {
		if !m.scopeRoot(scopes, s, r) {
			continue
		}
		m.anchor, m.scope = r, r
		limited := false
		for x := e; s.End != 0 && x != r && !limited; x = m.parent(x) {
			m.depth = 0
			limited = m.list(s.End, x)
		}
		if limited {
			continue
		}
		m.depth = 0
		if list && m.list(i, e) || !list && m.complex(i, e) {
			return gen, true
		}
	}
	return 0, false
}

// scopeRoot reports whether r is a scoping root of scope s.
func (m *Matcher) scopeRoot(scopes []Scope, s *Scope, r dom.Ref) bool {
	d := m.Doc
	switch {
	case s.Start == 0 && s.Root != 0:
		return r == s.Root
	case s.Start == 0:
		return d.Parent(r) == d.Root
	case s.Parent == 0:
		m.anchor, m.scope, m.depth = 0, 0, 0
		return m.list(s.Start, r)
	}
	_, ok := m.scoped(scopes, s.Parent, s.Start, true, r)
	return ok
}

// list reports whether any selector of the list at header h matches e.
func (m *Matcher) list(h uint32, e dom.Ref) bool {
	n := m.Sel[h].NameLen
	depth := m.depth
	for k := uint32(1); k <= n; k++ {
		m.depth = depth
		if m.complex(m.Sel[h+k].Sub, e) {
			m.depth = depth
			return true
		}
	}
	m.depth = depth
	return false
}

func (m *Matcher) isHTML(e dom.Ref, t dom.Tag) bool { return m.Doc.IsHTML(e, t) }

func (m *Matcher) has(e dom.Ref, name string) bool {
	_, ok := m.Doc.Attr(e, name)
	return ok
}

func (m *Matcher) positional() {
	if m.depth == 0 {
		m.Positional = true
	}
}

func (m *Matcher) pseudo(s *Sel, e dom.Ref) bool {
	d := m.Doc
	switch s.Op {
	case PseudoHost, PseudoHostContext:
		if !m.featureless(e) {
			return false
		}
		if s.Sub == 0 {
			return true
		}
		m.inHost = true
		defer func() { m.inHost = false }()
		if s.Op == PseudoHost {
			return m.list(s.Sub, e)
		}
		for a := e; a != 0; a = d.Parent(a) {
			if m.element(a) && m.list(s.Sub, a) {
				return true
			}
		}
		return false
	case PseudoRoot:
		return d.Parent(e) == d.Root
	case PseudoScope:
		if m.scope != 0 {
			return e == m.scope
		}
		return d.Parent(e) == d.Root
	case PseudoEmpty:
		m.positional()
		for c := d.FirstChild(e); c != 0; c = d.Next(c) {
			switch d.Kind(c) {
			case dom.KindElement:
				if !IsPseudo(d, c) {
					return false
				}
			case dom.KindText:
				if len(d.Data(c)) > 0 {
					return false
				}
			}
		}
		return true
	case PseudoFirstChild:
		m.positional()
		return m.prev(e) == 0
	case PseudoLastChild:
		m.positional()
		return m.next(e) == 0
	case PseudoOnlyChild:
		m.positional()
		return m.prev(e) == 0 && m.next(e) == 0
	case PseudoFirstOfType, PseudoLastOfType, PseudoOnlyOfType:
		m.positional()
		first := s.Op != PseudoLastOfType
		last := s.Op != PseudoFirstOfType
		if first {
			for p := m.prev(e); p != 0; p = m.prev(p) {
				if m.sameType(p, e) {
					return false
				}
			}
		}
		if last {
			for p := m.next(e); p != 0; p = m.next(p) {
				if m.sameType(p, e) {
					return false
				}
			}
		}
		return true
	case PseudoNthChild, PseudoNthLastChild, PseudoNthOfType, PseudoNthLastOfType:
		m.positional()
		if s.Sub != 0 && !m.list(s.Sub, e) {
			return false
		}
		k := int64(1)
		step := m.prev
		if s.Op == PseudoNthLastChild || s.Op == PseudoNthLastOfType {
			step = m.next
		}
		for p := step(e); p != 0; p = step(p) {
			switch s.Op {
			case PseudoNthOfType, PseudoNthLastOfType:
				if m.sameType(p, e) {
					k++
				}
			default:
				if s.Sub == 0 || m.list(s.Sub, p) {
					k++
				}
			}
		}
		return nth(int64(s.A), int64(s.B), k)
	case PseudoLink, PseudoAnyLink:
		return (m.isHTML(e, dom.TagA) || m.isHTML(e, dom.TagArea) || m.isHTML(e, dom.TagLink)) && m.has(e, "href")
	case PseudoChecked:
		if m.isHTML(e, dom.TagInput) {
			t := m.inputType(e)
			return (t == "checkbox" || t == "radio") && m.Doc.Checked(e)
		}
		return m.isHTML(e, dom.TagOption) && m.Doc.Selected(e)
	case PseudoDisabled, PseudoEnabled:
		if !m.canDisable(e) {
			return false
		}
		return m.disabled(e) == (s.Op == PseudoDisabled)
	case PseudoRequired, PseudoOptional:
		if !m.isHTML(e, dom.TagInput) && !m.isHTML(e, dom.TagSelect) && !m.isHTML(e, dom.TagTextarea) {
			return false
		}
		return m.has(e, "required") == (s.Op == PseudoRequired)
	case PseudoReadWrite, PseudoReadOnly:
		return m.readWrite(e) == (s.Op == PseudoReadWrite)
	case PseudoPlaceholderShown:
		if !m.has(e, "placeholder") {
			return false
		}
		if m.isHTML(e, dom.TagInput) {
			return len(d.Value(e)) == 0 && textInput(m.inputType(e))
		}
		return m.isHTML(e, dom.TagTextarea) && len(d.Value(e)) == 0
	case PseudoDefault:
		switch {
		case m.isHTML(e, dom.TagInput):
			switch t := m.inputType(e); t {
			case "checkbox", "radio":
				return m.has(e, "checked")
			case "submit", "image":
				return m.defaultButton(e)
			}
		case m.isHTML(e, dom.TagButton):
			return m.defaultButton(e)
		case m.isHTML(e, dom.TagOption):
			return m.has(e, "selected")
		}
		return false
	case PseudoValid, PseudoInvalid:
		if d.FormAssociated(e) {
			// Its validity is its ElementInternals', not its attributes'.
			m.Positional = true
		}
		if s.Op == PseudoValid {
			return Valid(d, e)
		}
		return Invalid(d, e)
	case PseudoUserValid, PseudoUserInvalid:
		if !m.isHTML(e, dom.TagInput) && !m.isHTML(e, dom.TagSelect) && !m.isHTML(e, dom.TagTextarea) ||
			!d.UserInteracted(e) || !WillValidate(d, e) {
			return false
		}
		return (ValidityOf(d, e) == 0) == (s.Op == PseudoUserValid)
	case PseudoInRange:
		return InRange(d, e)
	case PseudoOutOfRange:
		return OutOfRange(d, e)
	case PseudoIndeterminate:
		if m.isHTML(e, dom.TagInput) {
			return m.inputType(e) == "checkbox" && d.Indeterminate(e)
		}
		return m.isHTML(e, dom.TagProgress) && !m.has(e, "value")
	case PseudoLang:
		return m.lang(s, e)
	case PseudoDir:
		return m.dir(e) == s.A
	case PseudoIs, PseudoWhere:
		return m.list(s.Sub, e)
	case PseudoNot:
		if m.featureless(e) {
			// Only an argument that may match the host can fail to.
			for k := uint32(1); k <= m.Sel[s.Sub].NameLen; k++ {
				if !m.hostOnly(m.Sel[s.Sub+k].Sub) {
					return false
				}
			}
		}
		return !m.list(s.Sub, e)
	case PseudoHas:
		return m.matchHas(s.Sub, e)
	case PseudoDefined:
		return !d.Undefined(e)
	case PseudoOpen:
		return (m.isHTML(e, dom.TagDetails) || m.isHTML(e, dom.TagDialog)) && m.has(e, "open")
	case PseudoModal, PseudoPopoverOpen, PseudoFullscreen:
		l, ok := d.Layer(e)
		return ok && (s.Op == PseudoModal && l.Modal || s.Op == PseudoPopoverOpen && l.Popover || s.Op == PseudoFullscreen && l.Fullscreen)
	case PseudoFullscreenAncestor:
		f := d.FullscreenElement()
		if f == e {
			l, _ := d.Layer(f)
			return l.Frame
		}
		for f != 0 {
			if f == e {
				return true
			}
			if h := d.ShadowHost(f); h != 0 {
				f = h
			} else {
				f = d.Parent(f)
			}
		}
		return false
	case PseudoState:
		// A sibling of the same attributes may have other states.
		m.Positional = true
		t := (*Token)(m.Mem.Ptr(s.Name))
		return d.HasCustomState(e, Text(m.Mem, t))
	case PseudoTarget:
		m.Positional = true
		return e == d.Target
	case PseudoHover, PseudoActive:
		if m.State != nil {
			m.State(e, s.Op)
		}
		f := d.Hover
		if s.Op == PseudoActive {
			f = d.Active
		}
		if f == 0 {
			return false
		}
		m.Positional = true
		for f != 0 {
			if f == e {
				return true
			}
			next := m.parent(f)
			if next == 0 && d.FrameOwner != nil {
				next = d.FrameOwner(d.Parent(f))
			}
			f = next
		}
		return false
	case PseudoFocus, PseudoFocusVisible, PseudoFocusWithin:
		if m.Focus == 0 || s.Op == PseudoFocusVisible && d.Focused && !d.FocusVisible {
			return false
		}
		m.Positional = true
		if s.Op == PseudoFocusVisible {
			return e == m.Focus
		}
		// A shadow host holding the focus in its shadow tree is focused
		// too, as Blink marks it; focus is within the elements of the flat
		// tree above.
		for f := m.Focus; f != 0; f = focusParent(d, f, s.Op == PseudoFocus) {
			if f == e {
				return true
			}
		}
	}
	return false
}

// focusParent is the element above f that focus on f focuses too, its
// host, or with all, within; 0 for none.
func focusParent(d *dom.Document, f dom.Ref, hosts bool) dom.Ref {
	if d.Shadows() == 0 {
		if hosts {
			return 0
		}
		return d.Parent(f)
	}
	if !hosts {
		if s := d.AssignedSlot(f); s != 0 {
			return s
		}
	}
	for {
		p := d.Parent(f)
		if p == 0 {
			return 0
		}
		if h := d.ShadowHost(p); h != 0 {
			return h
		}
		if hosts {
			f = p
			continue
		}
		return p
	}
}

func nth(a, b, k int64) bool {
	if a == 0 {
		return k == b
	}
	n := k - b
	return n%a == 0 && n/a >= 0
}

func (m *Matcher) sameType(a, b dom.Ref) bool {
	d := m.Doc
	if d.NS(a) != d.NS(b) || d.Tag(a) != d.Tag(b) {
		return false
	}
	return d.Tag(a) != dom.TagUnknown || string(d.Name(a)) == string(d.Name(b))
}

var inputTypes = [...]string{"text", "password", "checkbox", "radio", "submit", "reset", "button",
	"hidden", "number", "email", "search", "url", "tel", "image", "file", "color", "range", "date",
	"time", "datetime-local", "month", "week"}

func (m *Matcher) inputType(e dom.Ref) string {
	v, ok := m.attr(e, "type")
	if !ok {
		return "text"
	}
	for _, t := range inputTypes {
		if equalFold(v, t) {
			return t
		}
	}
	return "text"
}

func textInput(t string) bool {
	switch t {
	case "text", "password", "search", "url", "tel", "email", "number":
		return true
	}
	return false
}

func (m *Matcher) canDisable(e dom.Ref) bool {
	if m.Doc.NS(e) != dom.NSHTML {
		return false
	}
	switch m.Doc.Tag(e) {
	case dom.TagButton, dom.TagInput, dom.TagSelect, dom.TagTextarea, dom.TagOptgroup, dom.TagOption,
		dom.TagFieldset:
		return true
	}
	return m.Doc.FormAssociated(e)
}

// Disabled reports whether form control e matches :disabled.
func Disabled(d *dom.Document, e dom.Ref) bool {
	m := Matcher{Doc: d}
	return m.canDisable(e) && m.disabled(e)
}

func (m *Matcher) disabled(e dom.Ref) bool {
	d := m.Doc
	if m.has(e, "disabled") {
		return true
	}
	switch d.Tag(e) {
	case dom.TagOption:
		p := m.parent(e)
		return p != 0 && m.isHTML(p, dom.TagOptgroup) && m.has(p, "disabled")
	case dom.TagOptgroup:
		return false
	}
	// A disabled fieldset disables its controls, except inside its first
	// legend.
	child := e
	for p := m.parent(e); p != 0; child, p = p, m.parent(p) {
		if m.isHTML(p, dom.TagFieldset) && m.has(p, "disabled") {
			if m.isHTML(child, dom.TagLegend) && m.firstLegend(p) == child {
				continue
			}
			return true
		}
	}
	return false
}

func (m *Matcher) firstLegend(fieldset dom.Ref) dom.Ref {
	for c := m.Doc.FirstChild(fieldset); c != 0; c = m.Doc.Next(c) {
		if m.isHTML(c, dom.TagLegend) {
			return c
		}
	}
	return 0
}

func (m *Matcher) readWrite(e dom.Ref) bool {
	switch {
	case m.isHTML(e, dom.TagInput):
		switch m.inputType(e) {
		case "text", "password", "search", "url", "tel", "email", "number", "date", "time",
			"datetime-local", "month", "week":
			return !m.has(e, "readonly") && !m.disabled(e)
		}
		return false
	case m.isHTML(e, dom.TagTextarea):
		return !m.has(e, "readonly") && !m.disabled(e)
	}
	for p := e; p != 0; p = m.parent(p) {
		if v, ok := m.attr(p, "contenteditable"); ok {
			return len(v) == 0 || equalFold(v, "true") || equalFold(v, "plaintext-only")
		}
	}
	return false
}

// defaultButton reports whether e is the first submit button of its form.
func (m *Matcher) defaultButton(e dom.Ref) bool {
	if m.isHTML(e, dom.TagButton) {
		if v, ok := m.attr(e, "type"); ok && !equalFold(v, "submit") {
			return false
		}
	}
	form := e
	for form != 0 && !m.isHTML(form, dom.TagForm) {
		form = m.parent(form)
	}
	if form == 0 {
		return false
	}
	d := m.Doc
	for n := d.FirstChild(form); n != 0; n = nextInTree(d, n, form) {
		if n == e {
			return true
		}
		if m.isHTML(n, dom.TagButton) {
			if v, ok := m.attr(n, "type"); !ok || equalFold(v, "submit") {
				return false
			}
		}
		if m.isHTML(n, dom.TagInput) {
			if t := m.inputType(n); t == "submit" || t == "image" {
				return false
			}
		}
	}
	return false
}

// nextInTree is the node after n in tree order within root's subtree.
func nextInTree(d *dom.Document, n, root dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for ; n != 0 && n != root; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

// lang implements :lang() with implicit wildcard matching of language
// ranges against the element's language.
func (m *Matcher) lang(s *Sel, e dom.Ref) bool {
	var l []byte
	found := false
	for p := e; p != 0 && !found; p = m.parent(p) {
		attrs := m.Doc.Attrs(p)
		for k := range attrs {
			a := &attrs[k]
			n := m.Doc.AttrName(a)
			if a.NS == dom.NSXML && string(n) == "lang" || a.NS == dom.NSNone && equalFold(n, "lang") {
				l, found = m.Doc.AttrValue(a), true
				if a.NS == dom.NSXML {
					break
				}
			}
		}
	}
	toks := unsafe.Slice((*Token)(m.Mem.Ptr(s.Name)), s.NameLen)
	for k := range toks {
		t := &toks[k]
		if t.Kind != Ident && t.Kind != String {
			continue
		}
		if langMatch(l, Text(m.Mem, t)) {
			return true
		}
	}
	return false
}

func langMatch(tag, r []byte) bool {
	if len(r) == 0 {
		return len(tag) == 0
	}
	if len(tag) == 0 {
		return false
	}
	// Extended filtering (RFC 4647): the first subtags match (or the range
	// starts with *), then each later range subtag must follow in order.
	i := 0
	for i < len(tag) && tag[i] != '-' {
		i++
	}
	j := 0
	for j < len(r) && r[j] != '-' {
		j++
	}
	if !(j == 1 && r[0] == '*') && !equalFoldBytes(tag[:i], r[:j]) {
		return false
	}
	return subtagsMatch(tag[i:], r[j:])
}

// subtagsMatch matches "-a-b" range subtags against "-x-a-b" tag subtags,
// skipping tag subtags as extended filtering allows (but not singletons).
func subtagsMatch(tag, r []byte) bool {
	for len(r) > 0 {
		j := 1
		for j < len(r) && r[j] != '-' {
			j++
		}
		want := r[:j]
		for {
			if len(tag) == 0 {
				return false
			}
			k := 1
			for k < len(tag) && tag[k] != '-' {
				k++
			}
			if equalFoldBytes(tag[:k], want) {
				tag = tag[k:]
				break
			}
			if k == 2 {
				return false
			}
			tag = tag[k:]
		}
		r = r[j:]
	}
	return true
}

// dir is 0 for ltr and 1 for rtl: the directionality of the nearest
// element with a dir attribute, or of a <bdi> without one, an auto one
// from its text.
func (m *Matcher) dir(e dom.Ref) int32 {
	for p := e; p != 0; p = m.parent(p) {
		v, ok := m.attr(p, "dir")
		switch {
		case ok && equalFold(v, "rtl"):
			return 1
		case ok && equalFold(v, "ltr"):
			return 0
		case ok && equalFold(v, "auto"), m.isHTML(p, dom.TagBdi):
			if p == e {
				m.Positional = true
			}
			return m.autoDir(p)
		case m.isHTML(p, dom.TagInput) && m.Doc.TypeOf(p) == dom.InputTel:
			return 0
		}
	}
	return 0
}

// Directionality is element e's directionality, "ltr" or "rtl", which
// :dir() matches.
func Directionality(d *dom.Document, e dom.Ref) string {
	m := Matcher{Doc: d}
	if m.dir(e) == 1 {
		return "rtl"
	}
	return "ltr"
}

// autoDir is the auto directionality of element e: that of the first
// strong character of its value, if ValueDirected, else of its text,
// skipping the elements with a dir attribute of their own, <bdi>,
// <script>, <style> and <textarea>; ltr if there is none.
func (m *Matcher) autoDir(e dom.Ref) int32 {
	d := m.Doc
	if m.autoDoc == d && m.autoEl == e {
		return m.autoRes
	}
	if ValueDirected(d, e) {
		if s := strongText(d.Value(e)); s != 0 {
			return int32(s - 1)
		}
		return 0
	}
	res := int32(0)
	for n := d.FirstChild(e); n != 0; {
		switch d.Kind(n) {
		case dom.KindText:
			if s := strongText(d.Data(n)); s != 0 {
				res = int32(s - 1)
				n = 0
				continue
			}
		case dom.KindElement:
			if m.autoSkip(n) {
				n = nextAfter(d, n, e)
				continue
			}
		}
		n = nextInTree(d, n, e)
	}
	m.autoDoc, m.autoEl, m.autoRes = d, e, res
	return res
}

// ValueDirected reports whether e is an element whose auto directionality
// is its value's: a text area, or an input whose value is text or a
// button's label.
func ValueDirected(d *dom.Document, e dom.Ref) bool {
	if d.IsHTML(e, dom.TagTextarea) {
		return true
	}
	if !d.IsHTML(e, dom.TagInput) {
		return false
	}
	switch d.TypeOf(e) {
	case dom.InputText, dom.InputSearch, dom.InputTel, dom.InputURL, dom.InputEmail, dom.InputPassword,
		dom.InputSubmit, dom.InputReset, dom.InputButton, dom.InputHidden:
		return true
	}
	return false
}

func (m *Matcher) autoSkip(n dom.Ref) bool {
	d := m.Doc
	if IsPseudo(d, n) {
		return true
	}
	switch {
	case m.isHTML(n, dom.TagBdi), m.isHTML(n, dom.TagScript), m.isHTML(n, dom.TagStyle), m.isHTML(n, dom.TagTextarea):
		return true
	}
	v, ok := m.attr(n, "dir")
	return ok && (equalFold(v, "ltr") || equalFold(v, "rtl") || equalFold(v, "auto"))
}

// strongText is bidi.Strong of the first strong character of t, 0 if none.
func strongText(t []byte) int {
	for i := 0; i < len(t); {
		r, n := utf8.DecodeRune(t[i:])
		i += n
		if s := bidi.Strong(r); s != 0 {
			return s
		}
	}
	return 0
}

// nextAfter is the node after n's subtree in tree order within root's.
func nextAfter(d *dom.Document, n, root dom.Ref) dom.Ref {
	for ; n != 0 && n != root; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}

// matchHas tests a :has() argument list with e as the anchor.
func (m *Matcher) matchHas(h uint32, e dom.Ref) bool {
	d := m.Doc
	if m.depth == 0 {
		m.Positional = true
	}
	n := m.Sel[h].NameLen
	if m.HasAnchor != nil {
		sib, deep := false, false
		for k := uint32(1); k <= n; k++ {
			it := &m.Sel[h+k]
			if it.Op != NextSibling && it.Op != SubsequentSibling {
				continue
			}
			sib = true
			combs := 0
			for i := it.Sub; m.Sel[i].Kind != SelEnd; i++ {
				if m.Sel[i].Kind == SelComb {
					combs++
				}
			}
			deep = deep || combs > 1
		}
		m.HasAnchor(e, sib, deep)
	}
	saveAnchor, saveDepth := m.anchor, m.depth
	defer func() { m.anchor, m.depth = saveAnchor, saveDepth }()
	m.anchor = e
	for k := uint32(1); k <= n; k++ {
		it := &m.Sel[h+k]
		sibling := it.Op == NextSibling || it.Op == SubsequentSibling
		var from, root dom.Ref
		if sibling {
			from, root = m.next(e), d.Parent(e)
		} else {
			from, root = d.FirstChild(e), e
		}
		for c := from; c != 0; c = nextInTree(d, c, root) {
			if !m.element(c) {
				continue
			}
			m.depth = 1
			if m.complex(it.Sub, c) {
				return true
			}
		}
	}
	return false
}

// inNS reports whether element e is in the namespace of nsCode code.
func inNS(d *dom.Document, e dom.Ref, code uint8) bool {
	return code != nsUnknown && d.NS(e) == dom.Namespace(code-1)
}

// StateChanged calls f with each element whose :hover, or :active, state
// may change as the hovered, or pressed, element goes from was to now: on
// the path up from one of them, as the matcher climbs it, and not on the
// other's; or, in a document with shadow trees, whose rules stop a path
// at their host, on either.
func StateChanged(d *dom.Document, was, now dom.Ref, f func(dom.Ref)) {
	var wb, nb [32]dom.Ref
	a, b := statePath(d, was, wb[:0]), statePath(d, now, nb[:0])
	if d.Shadows() == 0 {
		for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
			a, b = a[:len(a)-1], b[:len(b)-1]
		}
	}
	for _, e := range a {
		f(e)
	}
	for _, e := range b {
		if !slices.Contains(a, e) {
			f(e)
		}
	}
}

// statePath appends e and the elements above it that hovering it hovers,
// as pseudo climbs them for :hover in the flat tree with no shadow tree's
// host stopping it, to path. The tree may be flat or not: the element at
// the top of a shadow tree is then the child of its shadow root.
func statePath(d *dom.Document, e dom.Ref, path []dom.Ref) []dom.Ref {
	m := Matcher{Doc: d}
	for e != 0 {
		path = append(path, e)
		next := m.parent(e)
		if p := d.Parent(e); next == 0 && p != 0 {
			if h := d.ShadowHost(p); h != 0 {
				next = h
			} else if d.FrameOwner != nil {
				next = d.FrameOwner(p)
			}
		}
		e = next
	}
	return path
}

// MatchedFocus is the element :focus matches in d: the focused one, but
// none while its window lacks the keyboard.
func MatchedFocus(d *dom.Document) dom.Ref {
	if d.Blurred {
		return 0
	}
	return Autofocus(d)
}

// Autofocus is the element Chrome focuses as the page loads: the first
// focusable one with an autofocus attribute, or 0; or, once the document's
// focus was set, its focused element.
func Autofocus(d *dom.Document) dom.Ref {
	if d.Focused {
		return d.Focus
	}
	return autofocused(d, func(n dom.Ref) bool { return focusable(d, n) })
}

// autofocused is the first element of d with an autofocus attribute, in
// tree order, that f takes, calling f with each until one is.
func autofocused(d *dom.Document, f func(dom.Ref) bool) dom.Ref {
	for n := d.FirstChild(d.Root); n != 0; {
		if d.IsElement(n) && d.NS(n) != dom.NSNone {
			if _, ok := d.Attr(n, "autofocus"); ok && f(n) {
				return n
			}
		}
		if f := d.FirstChild(n); f != 0 {
			n = f
			continue
		}
		for n != 0 && d.Next(n) == 0 {
			if n = d.Parent(n); n == d.Root {
				n = 0
			}
		}
		if n != 0 {
			n = d.Next(n)
		}
	}
	return 0
}

func focusable(d *dom.Document, n dom.Ref) bool {
	if d.NS(n) == dom.NSHTML {
		switch d.Tag(n) {
		case dom.TagInput:
			t, _ := d.Attr(n, "type")
			return !equalFold(t, "hidden") && !Disabled(d, n)
		case dom.TagSelect, dom.TagTextarea, dom.TagButton:
			return !Disabled(d, n)
		case dom.TagA, dom.TagArea:
			if _, ok := d.Attr(n, "href"); ok {
				return true
			}
		case dom.TagSummary:
			if SummaryDetails(d, n) != 0 {
				return true
			}
		}
		// Blink's HTMLElement::SupportsFocus: a disabled form control,
		// form-associated custom elements among them, takes no focus.
		if d.FormAssociated(n) && Disabled(d, n) {
			return false
		}
	}
	if _, ok := d.Attr(n, "tabindex"); ok {
		return true
	}
	v, ok := d.Attr(n, "contenteditable")
	return ok && editState(v) > 0 && !editableIn(d, n)
}

// editState is what contenteditable value v makes of an element's
// content: 1 editable, 0 not, -1 as its parent's.
func editState(v []byte) int {
	v = bytes.TrimSpace(v)
	switch {
	case len(v) == 0 || equalFold(v, "true") || equalFold(v, "plaintext-only"):
		return 1
	case equalFold(v, "false"):
		return 0
	}
	return -1
}

// editableIn reports whether the content of element n's parent is
// editable, by the contenteditable attribute of the nearest element
// around n that has one that decides it, or else by its document's design
// mode: n, editable itself, is then no editing host, and so not focusable
// for being editable, as Blink has it.
func editableIn(d *dom.Document, n dom.Ref) bool {
	for e := d.Parent(n); e != 0 && d.IsElement(e); e = d.Parent(e) {
		if v, ok := d.Attr(e, "contenteditable"); ok {
			if s := editState(v); s >= 0 {
				return s > 0
			}
		}
	}
	return d.Designing != nil && d.Designing(n)
}

// matcherAttrs are the attributes matching reads other than those
// attribute selectors name.
var matcherAttrs = map[string]bool{"autofocus": true, "checked": true, "class": true, "contenteditable": true, "dir": true,
	"disabled": true, "exportparts": true, "for": true, "form": true, "hidden": true, "href": true, "id": true, "is": true,
	"lang": true, "max": true, "maxlength": true, "min": true, "minlength": true, "multiple": true, "name": true, "open": true,
	"part": true, "pattern": true, "placeholder": true, "popover": true, "readonly": true, "required": true, "selected": true,
	"size": true, "slot": true, "step": true, "tabindex": true, "type": true, "value": true}

// ReadsAttr reports whether matching sh's selectors might read the
// attribute with lower-cased name: whether changing it might change
// what an element matches.
func (sh *Sheet) ReadsAttr(name string) bool {
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		return sh.ReadsAttr(name[i+1:]) || sh.readsAttr(name)
	}
	return sh.readsAttr(name)
}

func (sh *Sheet) readsAttr(name string) bool {
	return matcherAttrs[name] || sh.feats().reach(SelAttr, HashName([]byte(name))) != 0
}
