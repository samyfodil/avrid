package css

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Query is a selector list compiled to find elements with, as
// querySelector and matches take one. Its selectors live in the arena it
// was parsed into.
type Query struct {
	m     Matcher
	items []uint32
	// focus says the list holds a :focus, :focus-visible or :focus-within,
	// which need the focused element looked up, as it was for focusKey.
	focus    bool
	focusKey focusKey
}

type focusKey struct {
	doc              *dom.Document
	version          uint64
	focus            dom.Ref
	focused, blurred bool
}

// ParseQuery compiles selector list src into arena a. It fails, as the
// DOM throws a SyntaxError, if src is not a valid selector list.
func ParseQuery(a *pagemem.Arena, src []byte) (*Query, bool) {
	s := NewSheet(a, Media{}, Props{})
	ref := a.Bytes(src)
	toks := pagemem.NewVec[Token](a, len(src)/4+8)
	Tokenize(a, ref, uint32(len(src)), &toks)
	t := toks.Slice()
	from, to := 0, len(t)-1
	for from < to && t[from].Kind == Whitespace {
		from++
	}
	for to > from && t[to-1].Kind == Whitespace {
		to--
	}
	if from == to {
		return nil, false
	}
	c := sheetCtx{s: s, tokBase: toks.Ref()}
	if !c.selRules(selSrc{t: t, ends: blockEnds(a, t), base: toks.Ref(), from: from, to: to}) {
		return nil, false
	}
	q := &Query{}
	for _, r := range s.Rules.Slice() {
		if r.Pseudo == PseudoElementNone {
			q.items = append(q.items, r.Sel)
		}
	}
	q.m = Matcher{Mem: s.Mem, Sel: s.Sels.Slice()}
	for _, sel := range q.m.Sel {
		if sel.Kind == SelPseudo && (sel.Op == PseudoFocus || sel.Op == PseudoFocusVisible || sel.Op == PseudoFocusWithin) {
			q.focus = true
		}
	}
	return q, true
}

// Again readies q, parsed for an earlier query, to match afresh: what its
// matching remembered of the document may be out of date.
func (q *Query) Again() {
	q.m = Matcher{Mem: q.m.Mem, Sel: q.m.Sel}
	q.focusKey = focusKey{}
}

// Match reports whether element e of d matches the list. scope is the
// element :scope matches, 0 for the root element.
func (q *Query) Match(d *dom.Document, scope, e dom.Ref) bool {
	if d.Kind(e) != dom.KindElement || IsPseudo(d, e) {
		return false
	}
	q.m.Doc, q.m.scope = d, scope
	if k := (focusKey{d, d.Version(), d.Focus, d.Focused, d.Blurred}); q.focus && k != q.focusKey {
		q.m.Focus, q.focusKey = MatchedFocus(d), k
	}
	for _, i := range q.items {
		if q.m.Match(i, e) {
			return true
		}
	}
	return false
}

// Focusable reports whether element n can take focus.
func Focusable(d *dom.Document, n dom.Ref) bool { return focusable(d, n) }

// SummaryDetails is the details element summary n is the summary of: its
// parent's first summary child. It is 0 for another element.
func SummaryDetails(d *dom.Document, n dom.Ref) dom.Ref {
	if !d.IsHTML(n, dom.TagSummary) {
		return 0
	}
	parent := d.Parent(n)
	if parent == 0 || !d.IsHTML(parent, dom.TagDetails) {
		return 0
	}
	for c := d.FirstChild(parent); c != 0; c = d.Next(c) {
		if d.IsHTML(c, dom.TagSummary) {
			if c == n {
				return parent
			}
			return 0
		}
	}
	return 0
}
