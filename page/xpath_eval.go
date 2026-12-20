package page

import (
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/samyfodil/avrid/dom"
)

// XPathNode is a node an expression is evaluated at or finds: Node, or,
// with Attr, the attribute of element Node stored under that name. An
// attribute of no element has a zero Node and its value in Value.
type XPathNode struct {
	Node  Node
	Attr  string
	Value string
}

// XPathKind is the kind of value an expression comes to.
type XPathKind uint8

const (
	XPathNodes XPathKind = iota
	XPathNumber
	XPathString
	XPathBool
)

// XPathResult is what an expression comes to: nodes, a number, a string
// or a boolean, as Kind says.
type XPathResult struct {
	Kind   XPathKind
	Nodes  []XPathNode
	Number float64
	String string
	Bool   bool
}

// XPathAs is what EvaluateXPath makes of the value an expression comes
// to: the value as it is, its nodes in the order Chrome's unordered
// results have them, or it as a number, string or boolean, or its nodes
// in document order.
type XPathAs uint8

const (
	XPathAsIs XPathAs = iota
	XPathAsNumber
	XPathAsString
	XPathAsBool
	XPathAsOrdered
)

// EvaluateXPath evaluates x at node at of p, in an HTML document if html,
// where a name test takes an HTML element's name in any case, and makes
// of its value what as says. An expression that takes a value that is not
// a node-set as one fails with ErrXPathType.
func (p *Page) EvaluateXPath(x *XPath, at XPathNode, html bool, as XPathAs) (XPathResult, error) {
	p.ungenerate()
	e := &xev{d: p.doc, html: html}
	var n xn
	switch {
	case at.Attr == "":
		if !at.Node.node() {
			return XPathResult{}, ErrXPathType
		}
		n = xn{r: at.Node.ref()}
	case at.Node.IsZero():
		n, e.orphan = xn{a: 1}, [2]string{at.Attr, at.Value}
	default:
		i := -1
		if at.Node.Type() == ElementNode {
			attrs := p.doc.Attrs(at.Node.ref())
			for j := range attrs {
				if string(p.doc.AttrName(&attrs[j])) == at.Attr {
					i = j
					break
				}
			}
		}
		if i < 0 {
			n, e.orphan = xn{a: 1}, [2]string{at.Attr, at.Value}
		} else {
			n = xn{r: at.Node.ref(), a: int32(i + 1)}
		}
	}
	v := x.top.eval(e, xctx{n: n, pos: 1, size: 1})
	if e.typeErr {
		return XPathResult{}, ErrXPathType
	}
	switch as {
	case XPathAsNumber:
		v = xval{k: kNum, num: e.num(v)}
	case XPathAsString:
		v = xval{k: kStr, str: e.str(v)}
	case XPathAsBool:
		v = xval{k: kBool, b: e.bool(v)}
	case XPathAsOrdered:
		if v.k == kNodes {
			e.sort(v.set)
		}
	}
	switch v.k {
	case kNum:
		return XPathResult{Kind: XPathNumber, Number: v.num}, nil
	case kStr:
		return XPathResult{Kind: XPathString, String: v.str}, nil
	case kBool:
		return XPathResult{Kind: XPathBool, Bool: v.b}, nil
	}
	out := XPathResult{Kind: XPathNodes, Nodes: make([]XPathNode, len(v.set.ns))}
	for i, m := range v.set.ns {
		switch {
		case m.a == 0:
			out.Nodes[i] = XPathNode{Node: p.node(m.r)}
		case m.r == 0:
			out.Nodes[i] = at
		default:
			out.Nodes[i] = XPathNode{Node: p.node(m.r), Attr: string(p.doc.AttrName(&p.doc.Attrs(m.r)[m.a-1]))}
		}
	}
	return out, nil
}

type xkind uint8

const (
	kNodes xkind = iota
	kNum
	kStr
	kBool
)

// xflags are what in its context an expression's value depends on, which
// decides how Chrome evaluates the steps it is a predicate of.
type xflags uint8

const (
	flagPos xflags = 1 << iota
	flagSize
)

type xinfo struct {
	f    xflags
	kind xkind
}

func (i xinfo) flags() xflags { return i.f }

type xexpr interface {
	eval(e *xev, c xctx) xval
	info() xinfo
}

// xn is a node: r, or its attribute a-1. The attribute of no element the
// context can be is a 1 with r 0.
type xn struct {
	r dom.Ref
	a int32
}

type xev struct {
	d       *dom.Document
	html    bool
	typeErr bool
	// orphan is the name and value of the attribute of no element the
	// context is.
	orphan [2]string
}

type xctx struct {
	n         xn
	pos, size int
}

// xset is a node-set, which Chrome keeps in the order its evaluation
// finds the nodes, noting whether that is document order, and whether
// none of the subtrees of its nodes holds another.
type xset struct {
	ns       []xn
	unsorted bool
	disjoint bool
}

func (s *xset) sorted() bool { return !s.unsorted || len(s.ns) < 2 }
func (s *xset) apart() bool  { return s.disjoint || len(s.ns) < 2 }

type xval struct {
	k   xkind
	set *xset
	num float64
	str string
	b   bool
}

type xnumber float64

func (x xnumber) eval(*xev, xctx) xval { return xval{k: kNum, num: float64(x)} }
func (xnumber) info() xinfo            { return xinfo{kind: kNum} }

type xstring string

func (x xstring) eval(*xev, xctx) xval { return xval{k: kStr, str: string(x)} }
func (xstring) info() xinfo            { return xinfo{kind: kStr} }

// xvariable is a variable, which Chrome has no values for: it is "".
type xvariable struct{}

func (xvariable) eval(*xev, xctx) xval { return xval{k: kStr} }
func (xvariable) info() xinfo          { return xinfo{kind: kStr} }

// xnegate is an operand negated n times.
type xnegate struct {
	x     xexpr
	n     int
	flags xflags
}

func (x *xnegate) info() xinfo { return xinfo{f: x.flags, kind: kNum} }

func (x *xnegate) eval(e *xev, c xctx) xval {
	v := e.num(x.x.eval(e, c))
	for range x.n {
		v = -v
	}
	return xval{k: kNum, num: v}
}

// xchain is operands joined by arithmetic operators, or by comparisons,
// evaluated left to right, each operator taking the value so far and the
// next operand.
type xchain struct {
	first xexpr
	ops   []byte
	rest  []xexpr
	arith bool
	f     xflags
}

func (x *xchain) info() xinfo {
	if x.arith {
		return xinfo{f: x.f, kind: kNum}
	}
	return xinfo{f: x.f, kind: kBool}
}

func (x *xchain) eval(e *xev, c xctx) xval {
	v := x.first.eval(e, c)
	for i, op := range x.ops {
		r := x.rest[i].eval(e, c)
		if !x.arith {
			v = xval{k: kBool, b: e.compare(op, v, r)}
			continue
		}
		l, rn := e.num(v), e.num(r)
		var n float64
		switch op {
		case '+':
			n = l + rn
		case '-':
			n = l - rn
		case '*':
			n = l * rn
		case '/':
			n = l / rn
		case '%':
			n = math.Mod(l, rn)
		}
		v = xval{k: kNum, num: n}
	}
	return v
}

func (e *xev) compare(op byte, l, r xval) bool {
	if l.k == kNodes {
		switch r.k {
		case kNodes:
			rs := make([]string, len(r.set.ns))
			for i, n := range r.set.ns {
				rs[i] = e.strValue(n)
			}
			for _, n := range l.set.ns {
				ls := xval{k: kStr, str: e.strValue(n)}
				for _, s := range rs {
					if e.compare(op, ls, xval{k: kStr, str: s}) {
						return true
					}
				}
			}
			return false
		case kBool:
			return e.compare(op, xval{k: kBool, b: e.bool(l)}, r)
		}
		for _, n := range l.set.ns {
			v := xval{k: kStr, str: e.strValue(n)}
			if r.k == kNum {
				v = xval{k: kNum, num: xstrNum(v.str)}
			}
			if e.compare(op, v, r) {
				return true
			}
		}
		return false
	}
	if r.k == kNodes {
		if l.k == kBool {
			return e.compare(op, l, xval{k: kBool, b: e.bool(r)})
		}
		for _, n := range r.set.ns {
			v := xval{k: kStr, str: e.strValue(n)}
			if l.k == kNum {
				v = xval{k: kNum, num: xstrNum(v.str)}
			}
			if e.compare(op, l, v) {
				return true
			}
		}
		return false
	}
	switch op {
	case '=', '!':
		var eq bool
		switch {
		case l.k == kBool || r.k == kBool:
			eq = e.bool(l) == e.bool(r)
		case l.k == kNum || r.k == kNum:
			eq = e.num(l) == e.num(r)
		default:
			eq = e.str(l) == e.str(r)
		}
		return eq == (op == '=')
	case '>':
		return e.num(l) > e.num(r)
	case 'g':
		return e.num(l) >= e.num(r)
	case '<':
		return e.num(l) < e.num(r)
	}
	return e.num(l) <= e.num(r)
}

// xlogical is operands joined by or, or by and, evaluated left to right
// until one decides it.
type xlogical struct {
	or bool
	xs []xexpr
	f  xflags
}

func (x *xlogical) add(y xexpr) { x.xs, x.f = append(x.xs, y), x.f|y.info().flags() }

func (x *xlogical) info() xinfo { return xinfo{f: x.f, kind: kBool} }

func (x *xlogical) eval(e *xev, c xctx) xval {
	for _, y := range x.xs {
		if e.bool(y.eval(e, c)) == x.or {
			return xval{k: kBool, b: x.or}
		}
	}
	return xval{k: kBool, b: !x.or}
}

// xunion is node-sets joined by |, their nodes in the order found, each
// once.
type xunion struct {
	xs []xexpr
	f  xflags
}

func (x *xunion) info() xinfo { return xinfo{f: x.f, kind: kNodes} }

func (x *xunion) eval(e *xev, c xctx) xval {
	v := x.xs[0].eval(e, c)
	s := e.modifiable(&v)
	seen := make(map[xn]bool, len(s.ns))
	for _, n := range s.ns {
		seen[n] = true
	}
	for _, y := range x.xs[1:] {
		for _, n := range e.toSet(y.eval(e, c)).ns {
			if !seen[n] {
				seen[n] = true
				s.ns = append(s.ns, n)
			}
		}
		s.unsorted = true
	}
	return v
}

// modifiable is the node-set v is, made an empty one if it is not one,
// which fails the evaluation.
func (e *xev) modifiable(v *xval) *xset {
	if v.k != kNodes {
		e.typeErr = true
		*v = xval{k: kNodes, set: &xset{}}
	}
	return v.set
}

// toSet is the node-set v is, or an empty one, failing the evaluation.
func (e *xev) toSet(v xval) *xset {
	if v.k != kNodes {
		e.typeErr = true
		return &xset{}
	}
	return v.set
}

// pred reports whether predicate p keeps the node of c: a number is the
// position it keeps.
func (e *xev) pred(p xexpr, c xctx) bool {
	v := p.eval(e, c)
	if v.k == kNum {
		return float64(c.pos) == v.num
	}
	return e.bool(v)
}

func (e *xev) filter(s *xset, preds []xexpr) *xset {
	for _, p := range preds {
		out := &xset{unsorted: !s.sorted()}
		for i, n := range s.ns {
			if e.pred(p, xctx{n: n, pos: i + 1, size: len(s.ns)}) {
				out.ns = append(out.ns, n)
			}
		}
		s = out
	}
	return s
}

type xfilter struct {
	x     xexpr
	preds []xexpr
	flags xflags
}

func (x *xfilter) info() xinfo { return xinfo{f: x.flags, kind: kNodes} }

func (x *xfilter) eval(e *xev, c xctx) xval {
	v := x.x.eval(e, c)
	s := e.modifiable(&v)
	e.sort(s)
	for _, p := range x.preds {
		out := &xset{}
		for i, n := range s.ns {
			if e.pred(p, xctx{n: n, pos: i + 1, size: len(s.ns)}) {
				out.ns = append(out.ns, n)
			}
		}
		*s = *out
	}
	return v
}

type xpathExpr struct {
	filter xexpr
	path   *xlocation
}

func (x *xpathExpr) info() xinfo { return xinfo{f: x.filter.info().flags(), kind: kNodes} }

func (x *xpathExpr) eval(e *xev, c xctx) xval {
	v := x.filter.eval(e, c)
	x.path.run(e, e.modifiable(&v))
	return v
}

type xtestKind uint8

const (
	testAny xtestKind = iota
	testText
	testComment
	testPI
	testName
)

// xtest is a step's node test: a name test's local name, or *, and its
// namespace, if it has a prefix.
type xtest struct {
	kind  xtestKind
	name  string
	ns    string
	hasNS bool
	// target is whether a processing-instruction() test has the target
	// name.
	target bool
}

type xstep struct {
	axis  xaxis
	test  xtest
	preds []xexpr
}

type xlocation struct {
	absolute bool
	steps    []*xstep
}

func (*xlocation) info() xinfo { return xinfo{kind: kNodes} }

// listFree reports whether no predicate of s depends on the position or
// size of the context.
func (s *xstep) listFree() bool {
	for _, p := range s.preds {
		if i := p.info(); i.f != 0 || i.kind == kNum {
			return false
		}
	}
	return true
}

// join makes step a, a //, and step b after it one descendant step, as
// Chrome does when b's predicates do not count positions, which changes
// the order of an unordered result.
func join(a, b *xstep) bool {
	if a.axis != axisDescendantOrSelf || a.test.kind != testAny || len(a.preds) > 0 || b.axis != axisChild || !b.listFree() {
		return false
	}
	a.axis, a.test, a.preds = axisDescendant, b.test, b.preds
	return true
}

func (l *xlocation) append(s *xstep) {
	if n := len(l.steps); n > 0 && join(l.steps[n-1], s) {
		return
	}
	l.steps = append(l.steps, s)
}

func (l *xlocation) insertFirst(s *xstep) {
	if len(l.steps) > 0 && join(s, l.steps[0]) {
		l.steps[0] = s
		return
	}
	l.steps = slices.Insert(l.steps, 0, s)
}

func (l *xlocation) eval(e *xev, c xctx) xval {
	n := c.n
	if l.absolute && (n.a != 0 || e.d.Kind(n.r) != dom.KindDocument) {
		n = e.top(n)
	}
	s := &xset{ns: []xn{n}}
	l.run(e, s)
	return xval{k: kNodes, set: s}
}

// run takes s through the steps of l, as Chrome does: the nodes of each
// step in the order of its context nodes, those found twice once.
func (l *xlocation) run(e *xev, s *xset) {
	sorted := s.sorted()
	for _, st := range l.steps {
		a := st.axis
		check := !s.apart() || a != axisChild && a != axisSelf && a != axisDescendant && a != axisDescendantOrSelf && a != axisAttribute
		if check {
			sorted = false
		}
		out := &xset{disjoint: s.apart() && (a == axisChild || a == axisSelf)}
		var seen map[xn]bool
		if check {
			seen = map[xn]bool{}
		}
		for _, from := range s.ns {
			m := &xset{}
			e.axis(st, from, m)
			m = e.filter(m, st.preds)
			if !m.sorted() {
				sorted = false
			}
			for _, n := range m.ns {
				if check {
					if seen[n] {
						continue
					}
					seen[n] = true
				}
				out.ns = append(out.ns, n)
			}
		}
		*s = *out
	}
	s.unsorted = !sorted
}

// top is the root of the tree n is in: an attribute is its own.
func (e *xev) top(n xn) xn {
	if n.a != 0 {
		return n
	}
	r := n.r
	for p := e.d.Parent(r); p != 0; p = e.d.Parent(p) {
		r = p
	}
	return xn{r: r}
}

// axis puts in s the nodes of st's axis from n that its node test takes,
// in the axis's order, noting a reverse axis's is not document order.
func (e *xev) axis(st *xstep, n xn, s *xset) {
	d, a, t := e.d, st.axis, &st.test
	add := func(m xn) {
		if e.matches(m, a, t) {
			s.ns = append(s.ns, m)
		}
	}
	attr := n.a != 0
	switch a {
	case axisChild:
		if !attr {
			for c := d.FirstChild(n.r); c != 0; c = d.Next(c) {
				add(xn{r: c})
			}
		}
	case axisDescendant:
		if !attr {
			e.descendants(n.r, add)
		}
	case axisParent:
		switch {
		case attr && n.r != 0:
			add(xn{r: n.r})
		case !attr:
			if p := d.Parent(n.r); p != 0 {
				add(xn{r: p})
			}
		}
	case axisAncestor, axisAncestorOrSelf:
		s.unsorted = true
		if a == axisAncestorOrSelf {
			add(n)
		}
		if attr {
			if n.r == 0 {
				return
			}
			add(xn{r: n.r})
		}
		for p := d.Parent(n.r); p != 0; p = d.Parent(p) {
			add(xn{r: p})
		}
	case axisFollowingSibling:
		if !attr {
			for c := d.Next(n.r); c != 0; c = d.Next(c) {
				add(xn{r: c})
			}
		}
	case axisPrecedingSibling:
		s.unsorted = true
		if !attr {
			for c := d.Prev(n.r); c != 0; c = d.Prev(c) {
				add(xn{r: c})
			}
		}
	case axisFollowing:
		if attr {
			if n.r != 0 {
				for c := next(d, n.r); c != 0; c = next(d, c) {
					add(xn{r: c})
				}
			}
			return
		}
		for p := n.r; d.Parent(p) != 0; p = d.Parent(p) {
			for c := d.Next(p); c != 0; c = d.Next(c) {
				add(xn{r: c})
				e.descendants(c, add)
			}
		}
	case axisPreceding:
		s.unsorted = true
		if attr && n.r == 0 {
			return
		}
		r := n.r
		for p := d.Parent(r); p != 0; p = d.Parent(r) {
			for c := xprev(d, r); c != p; c = xprev(d, c) {
				add(xn{r: c})
			}
			r = p
		}
	case axisAttribute:
		if attr || d.Kind(n.r) != dom.KindElement {
			return
		}
		as := d.Attrs(n.r)
		if t.kind == testName && t.name != "*" {
			if i := e.findAttr(n.r, t); i >= 0 && as[i].NS != dom.NSXMLNS {
				add(xn{r: n.r, a: int32(i + 1)})
			}
			return
		}
		for i := range as {
			add(xn{r: n.r, a: int32(i + 1)})
		}
	case axisSelf:
		add(n)
	case axisDescendantOrSelf:
		add(n)
		if !attr {
			e.descendants(n.r, add)
		}
	}
}

// descendants calls fn with each node under r, in tree order.
func (e *xev) descendants(r dom.Ref, fn func(xn)) {
	d := e.d
	for c := d.FirstChild(r); c != 0; c = xnextIn(d, c, r) {
		fn(xn{r: c})
	}
}

// xnextIn is the node after c in tree order inside root, or 0.
func xnextIn(d *dom.Document, c, root dom.Ref) dom.Ref {
	if f := d.FirstChild(c); f != 0 {
		return f
	}
	for ; c != root && c != 0; c = d.Parent(c) {
		if s := d.Next(c); s != 0 {
			return s
		}
	}
	return 0
}

// xprev is the node before c in tree order.
func xprev(d *dom.Document, c dom.Ref) dom.Ref {
	if p := d.Prev(c); p != 0 {
		for l := d.LastChild(p); l != 0; l = d.LastChild(p) {
			p = l
		}
		return p
	}
	return d.Parent(c)
}

var nsURIs = [...]string{
	dom.NSHTML:   "http://www.w3.org/1999/xhtml",
	dom.NSSVG:    "http://www.w3.org/2000/svg",
	dom.NSMathML: "http://www.w3.org/1998/Math/MathML",
	dom.NSXLink:  "http://www.w3.org/1999/xlink",
	dom.NSXML:    "http://www.w3.org/XML/1998/namespace",
	dom.NSXMLNS:  "http://www.w3.org/2000/xmlns/",
}

// nsMatch reports whether namespace ns, none if NSNone, is t's, none if
// it has no prefix.
func nsMatch(ns dom.Namespace, t *xtest) bool {
	if ns == dom.NSNone {
		return !t.hasNS
	}
	return t.hasNS && nsURIs[ns] == t.ns
}

// anyNS reports whether a * test takes a node of namespace ns: one with
// no prefix, or one whose prefix names no namespace, takes any.
func anyNS(ns dom.Namespace, t *xtest) bool {
	return !t.hasNS || t.ns == "" || ns != dom.NSNone && nsURIs[ns] == t.ns
}

// attrPrefix is the prefix of an attribute of namespace ns stored as
// local, as the HTML parser leaves foreign attributes.
func attrPrefix(ns dom.Namespace, local string) string {
	switch ns {
	case dom.NSXLink:
		return "xlink"
	case dom.NSXML:
		return "xml"
	case dom.NSXMLNS:
		if local != "xmlns" {
			return "xmlns"
		}
	}
	return ""
}

// attr is the namespace and local name of attribute n, and its element.
func (e *xev) attr(n xn) (dom.Namespace, string, dom.Ref) {
	if n.r == 0 {
		return dom.NSNone, e.orphan[0], 0
	}
	a := &e.d.Attrs(n.r)[n.a-1]
	return a.NS, string(e.d.AttrName(a)), n.r
}

// findAttr is the index of the attribute of element r that t names, as
// getAttributeNode finds one by its qualified name, or with a prefix
// getAttributeNodeNS by namespace and local name, or -1.
func (e *xev) findAttr(r dom.Ref, t *xtest) int {
	d := e.d
	as := d.Attrs(r)
	name := t.name
	if !t.hasNS && e.html && d.NS(r) == dom.NSHTML {
		name = asciiLower(name)
	}
	for i := range as {
		a := &as[i]
		local := string(d.AttrName(a))
		if t.hasNS {
			if a.NS != dom.NSNone && nsURIs[a.NS] == t.ns && local == t.name {
				return i
			}
			continue
		}
		if p := attrPrefix(a.NS, local); p != "" {
			local = p + ":" + local
		}
		if local == name {
			return i
		}
	}
	return -1
}

// matches reports whether node n, on axis a, passes node test t.
func (e *xev) matches(n xn, a xaxis, t *xtest) bool {
	d := e.d
	switch t.kind {
	case testAny:
		return true
	case testText:
		return n.a == 0 && d.Kind(n.r) == dom.KindText
	case testComment:
		return n.a == 0 && d.Kind(n.r) == dom.KindComment
	case testPI:
		return n.a == 0 && d.Kind(n.r) == dom.KindPI && (!t.target || string(d.PITarget(n.r)) == t.name)
	}
	if a == axisAttribute {
		ns, local, owner := e.attr(n)
		switch {
		case ns == dom.NSXMLNS:
			return false
		case t.name == "*":
			return anyNS(ns, t)
		case e.html && owner != 0 && d.NS(owner) == dom.NSHTML && !t.hasNS && ns == dom.NSNone:
			return asciiFold(local, t.name)
		}
		return local == t.name && nsMatch(ns, t)
	}
	if n.a != 0 || d.Kind(n.r) != dom.KindElement {
		return false
	}
	ns := d.NS(n.r)
	if t.name == "*" {
		return anyNS(ns, t)
	}
	local := string(d.Name(n.r))
	if e.html {
		if ns == dom.NSHTML {
			return asciiFold(local, t.name) && (!t.hasNS || t.ns == nsURIs[dom.NSHTML])
		}
		return local == t.name && t.hasNS && ns != dom.NSNone && nsURIs[ns] == t.ns
	}
	return local == t.name && nsMatch(ns, t)
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// asciiFold reports whether a and b are equal but for the case of ASCII
// letters.
func asciiFold(a, b string) bool { return len(a) == len(b) && asciiLower(a) == asciiLower(b) }

// strValue is the string-value of n: an attribute's value, a text's or
// comment's data, the text under an element or a tree's root.
func (e *xev) strValue(n xn) string {
	d := e.d
	if n.a != 0 {
		if n.r == 0 {
			return e.orphan[1]
		}
		return string(d.AttrValue(&d.Attrs(n.r)[n.a-1]))
	}
	switch d.Kind(n.r) {
	case dom.KindText, dom.KindComment, dom.KindPI:
		return string(d.Data(n.r))
	case dom.KindElement:
	default:
		if d.Parent(n.r) != 0 {
			return ""
		}
	}
	var b strings.Builder
	e.descendants(n.r, func(c xn) {
		if d.Kind(c.r) == dom.KindText {
			b.Write(d.Data(c.r))
		}
	})
	return b.String()
}

func (e *xev) bool(v xval) bool {
	switch v.k {
	case kNodes:
		return len(v.set.ns) > 0
	case kBool:
		return v.b
	case kNum:
		return v.num != 0 && !math.IsNaN(v.num)
	}
	return v.str != ""
}

func (e *xev) num(v xval) float64 {
	switch v.k {
	case kNodes:
		return xstrNum(e.str(v))
	case kNum:
		return v.num
	case kStr:
		return xstrNum(v.str)
	}
	if v.b {
		return 1
	}
	return 0
}

func (e *xev) str(v xval) string {
	switch v.k {
	case kNodes:
		if len(v.set.ns) == 0 {
			return ""
		}
		return e.strValue(e.first(v.set))
	case kStr:
		return v.str
	case kNum:
		return xnumString(v.num)
	}
	if v.b {
		return "true"
	}
	return "false"
}

// first is the first node of s in document order.
func (e *xev) first(s *xset) xn {
	e.sort(s)
	return s.ns[0]
}

// sort puts s in document order as Chrome sorts a node-set, which leaves
// the attributes of an element after it in the order its sort leaves
// them. It notes no order, as Chrome's does not.
func (e *xev) sort(s *xset) {
	if s.sorted() {
		return
	}
	if len(s.ns) > 10000 {
		e.walkSort(s)
		return
	}
	s.ns = e.sortList(s.ns)
}

func (e *xev) sortList(ns []xn) []xn {
	if len(ns) < 2 {
		return ns
	}
	d := e.d
	chains := make([][]xn, len(ns))
	attrs := false
	for i, n := range ns {
		c := []xn{n}
		r := n.r
		if n.a != 0 && r != 0 {
			c = append(c, xn{r: r})
			attrs = true
		}
		if r != 0 {
			for p := d.Parent(r); p != 0; p = d.Parent(p) {
				c = append(c, xn{r: p})
			}
		}
		chains[i] = c
	}
	root := func(c []xn) xn { return c[len(c)-1] }
	same := true
	for _, c := range chains[1:] {
		if root(c) != root(chains[0]) {
			same = false
			break
		}
	}
	if same {
		e.sortBlock(chains, 0, len(chains), attrs)
	} else {
		slices.SortStableFunc(chains, func(a, b []xn) int { return e.compareRoots(root(a), root(b)) })
		start := 0
		for i := 1; i <= len(chains); i++ {
			if i == len(chains) || root(chains[i]) != root(chains[start]) {
				if i-start > 1 {
					e.sortBlock(chains, start, i, attrs)
				}
				start = i
			}
		}
	}
	out := make([]xn, len(chains))
	for i, c := range chains {
		out[i] = c[0]
	}
	return out
}

// sortBlock sorts the nodes of ch[from:to], each with its ancestors to
// its root, by their deepest common ancestor's children, the ancestor
// first and its attributes after it, in place, as Chrome's sort does.
func (e *xev) sortBlock(ch [][]xn, from, to int, attrs bool) {
	at := func(depth int, c []xn) xn { return c[len(c)-1-depth] }
	minDepth := len(ch[from]) - 1
	for i := from + 1; i < to; i++ {
		minDepth = min(minDepth, len(ch[i])-1)
	}
	depth := minDepth
	var anc xn
	for {
		anc = at(depth, ch[from])
		if depth == 0 {
			break
		}
		all := true
		for i := from + 1; i < to; i++ {
			if at(depth, ch[i]) != anc {
				all = false
				break
			}
		}
		if all {
			break
		}
		depth--
	}
	if depth == minDepth {
		for i := from; i < to; i++ {
			if ch[i][0] == anc {
				ch[i], ch[from] = ch[from], ch[i]
				if from+2 < to {
					e.sortBlock(ch, from+1, to, attrs)
				}
				return
			}
		}
	}
	if anc.a != 0 {
		return
	}
	if attrs && e.d.Kind(anc.r) == dom.KindElement {
		end := from
		for i := end; i < to; i++ {
			if n := ch[i][0]; n.a != 0 && n.r == anc.r {
				ch[i], ch[end] = ch[end], ch[i]
				end++
			}
		}
		if end != from {
			if to-end > 1 {
				e.sortBlock(ch, end, to, attrs)
			}
			return
		}
	}
	under := map[xn]bool{}
	for i := from; i < to; i++ {
		under[at(depth+1, ch[i])] = true
	}
	start, end := from, from
	for c := e.d.FirstChild(anc.r); c != 0; c = e.d.Next(c) {
		k := xn{r: c}
		if !under[k] {
			continue
		}
		for i := end; i < to; i++ {
			if at(depth+1, ch[i]) == k {
				ch[i], ch[end] = ch[end], ch[i]
				end++
			}
		}
		if end-start > 1 {
			e.sortBlock(ch, start, end, attrs)
		}
		start = end
	}
}

// connected reports whether root r is a document's, or that of a shadow
// tree in one.
func (e *xev) connected(r xn) bool {
	if r.a != 0 {
		return false
	}
	if e.d.Kind(r.r) == dom.KindDocument {
		return true
	}
	if h := e.d.ShadowHost(r.r); h != 0 {
		return e.connected(e.top(xn{r: h}))
	}
	return false
}

// nodeType is n's DOM nodeType.
func (e *xev) nodeType(n xn) int {
	if n.a != 0 {
		return 2
	}
	switch e.d.Kind(n.r) {
	case dom.KindElement:
		return 1
	case dom.KindText:
		return 3
	case dom.KindPI:
		return 7
	case dom.KindComment:
		return 8
	case dom.KindDocument:
		return 9
	case dom.KindDoctype:
		return 10
	}
	return 11
}

// compareRoots orders the roots of trees as Chrome sorts nodes in more
// than one: connected first, then by node type, then as they were made.
func (e *xev) compareRoots(a, b xn) int {
	if ca, cb := e.connected(a), e.connected(b); ca != cb {
		if ca {
			return -1
		}
		return 1
	}
	if ta, tb := e.nodeType(a), e.nodeType(b); ta != tb {
		return ta - tb
	}
	switch {
	case a.r < b.r:
		return -1
	case a.r > b.r:
		return 1
	}
	return 0
}

// walkSort sorts a large node-set as Chrome does, by walking the tree of
// the first connected node, or of the first node, the rest after.
func (e *xev) walkSort(s *xset) {
	d := e.d
	left := make(map[xn]bool, len(s.ns))
	attrs := false
	for _, n := range s.ns {
		left[n] = true
		if n.a != 0 {
			attrs = true
		}
	}
	var root xn
	found := false
	for _, n := range s.ns {
		if t := e.top(n); n.a == 0 && e.connected(t) {
			root, found = e.docOf(t), true
			break
		}
	}
	if !found {
		n := s.ns[0]
		if n.a != 0 && n.r != 0 {
			n = xn{r: n.r}
		}
		root = e.top(n)
		if e.connected(root) {
			root = e.docOf(root)
		}
	}
	out := make([]xn, 0, len(s.ns))
	visit := func(r dom.Ref) {
		if k := (xn{r: r}); left[k] {
			out = append(out, k)
			delete(left, k)
		}
		if attrs && d.Kind(r) == dom.KindElement {
			for i := range d.Attrs(r) {
				if k := (xn{r: r, a: int32(i + 1)}); left[k] {
					out = append(out, k)
					delete(left, k)
				}
			}
		}
	}
	if root.a == 0 {
		visit(root.r)
		e.descendants(root.r, func(c xn) { visit(c.r) })
	}
	var rest []xn
	for _, n := range s.ns {
		if left[n] {
			rest = append(rest, n)
		}
	}
	s.ns = append(out, e.sortList(rest)...)
}

// docOf is the document of connected root r: r, or that of the tree its
// shadow tree's host is in.
func (e *xev) docOf(r xn) xn {
	for e.d.Kind(r.r) != dom.KindDocument {
		r = e.top(xn{r: e.d.ShadowHost(r.r)})
	}
	return r
}

// scope is the document or shadow root the ids of id() are looked up in:
// the root of n's tree if it is one, else the page's document.
func (e *xev) scope(n xn) dom.Ref {
	d := e.d
	if n.a != 0 {
		if n.r == 0 {
			return d.Root
		}
		if t := e.top(xn{r: n.r}); d.Kind(t.r) == dom.KindDocument {
			return t.r
		}
		return d.Root
	}
	t := e.top(n)
	if d.Kind(t.r) == dom.KindDocument || d.ShadowHost(t.r) != 0 {
		return t.r
	}
	return d.Root
}

// byID is the first element under scope with id, or 0.
func (e *xev) byID(scope dom.Ref, id string) dom.Ref {
	d := e.d
	for c := d.FirstChild(scope); c != 0; c = xnextIn(d, c, scope) {
		if d.Kind(c) == dom.KindElement {
			if v, ok := d.Attr(c, "id"); ok && string(v) == id {
				return c
			}
		}
	}
	return 0
}

type xfunc struct {
	min, max int
	flags    xflags
	kind     xkind
	run      func(e *xev, c xctx, args []xexpr) xval
}

type xcall struct {
	fn    *xfunc
	args  []xexpr
	flags xflags
}

func (x *xcall) info() xinfo              { return xinfo{f: x.flags, kind: x.fn.kind} }
func (x *xcall) eval(e *xev, c xctx) xval { return x.fn.run(e, c, x.args) }

func strFn(min, max int, fn func(e *xev, c xctx, args []xexpr) string) *xfunc {
	return &xfunc{min: min, max: max, kind: kStr, run: func(e *xev, c xctx, args []xexpr) xval {
		return xval{k: kStr, str: fn(e, c, args)}
	}}
}

func numFn(min, max int, fn func(e *xev, c xctx, args []xexpr) float64) *xfunc {
	return &xfunc{min: min, max: max, kind: kNum, run: func(e *xev, c xctx, args []xexpr) xval {
		return xval{k: kNum, num: fn(e, c, args)}
	}}
}

func boolFn(min, max int, fn func(e *xev, c xctx, args []xexpr) bool) *xfunc {
	return &xfunc{min: min, max: max, kind: kBool, run: func(e *xev, c xctx, args []xexpr) xval {
		return xval{k: kBool, b: fn(e, c, args)}
	}}
}

// strArgs is the string values of args.
func strArgs(e *xev, c xctx, args []xexpr) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = e.str(a.eval(e, c))
	}
	return out
}

// nameFn is local-name, namespace-uri or name, by which, of the first
// node of its argument in document order, or of the context node.
func nameFn(which int) *xfunc {
	return strFn(0, 1, func(e *xev, c xctx, args []xexpr) string {
		n := c.n
		if len(args) > 0 {
			v := args[0].eval(e, c)
			if v.k != kNodes || len(v.set.ns) == 0 {
				return ""
			}
			n = e.first(v.set)
		}
		var prefix, local, ns string
		if n.a != 0 {
			s, l, _ := e.attr(n)
			prefix, local, ns = attrPrefix(s, l), l, nsURIs[s]
		} else if e.d.Kind(n.r) == dom.KindElement {
			local, ns = string(e.d.Name(n.r)), nsURIs[e.d.NS(n.r)]
		}
		switch which {
		case 0:
			return local
		case 1:
			return ns
		}
		if prefix != "" {
			return prefix + ":" + local
		}
		return local
	})
}

// ctxStr is the string value of the argument, or of the context node.
func ctxStr(e *xev, c xctx, args []xexpr) string {
	if len(args) == 0 {
		return e.strValue(c.n)
	}
	return e.str(args[0].eval(e, c))
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

var xfuncs = map[string]*xfunc{
	"last":     {max: 0, flags: flagSize, kind: kNum, run: func(e *xev, c xctx, _ []xexpr) xval { return xval{k: kNum, num: float64(c.size)} }},
	"position": {max: 0, flags: flagPos, kind: kNum, run: func(e *xev, c xctx, _ []xexpr) xval { return xval{k: kNum, num: float64(c.pos)} }},
	"count": numFn(1, 1, func(e *xev, c xctx, args []xexpr) float64 {
		return float64(len(e.toSet(args[0].eval(e, c)).ns))
	}),
	"id": {min: 1, max: 1, kind: kNodes, run: func(e *xev, c xctx, args []xexpr) xval {
		v := args[0].eval(e, c)
		var list strings.Builder
		if v.k == kNodes {
			for _, n := range v.set.ns {
				list.WriteString(e.strValue(n))
				list.WriteByte(' ')
			}
		} else {
			list.WriteString(e.str(v))
		}
		scope := e.scope(c.n)
		out := &xset{unsorted: true}
		seen := map[dom.Ref]bool{}
		for _, id := range strings.FieldsFunc(list.String(), xspace) {
			if r := e.byID(scope, id); r != 0 && !seen[r] {
				seen[r] = true
				out.ns = append(out.ns, xn{r: r})
			}
		}
		return xval{k: kNodes, set: out}
	}},
	"local-name":    nameFn(0),
	"namespace-uri": nameFn(1),
	"name":          nameFn(2),
	"string":        strFn(0, 1, ctxStr),
	"concat": strFn(2, -1, func(e *xev, c xctx, args []xexpr) string {
		return strings.Join(strArgs(e, c, args), "")
	}),
	"starts-with": boolFn(2, 2, func(e *xev, c xctx, args []xexpr) bool {
		s := strArgs(e, c, args)
		return strings.HasPrefix(s[0], s[1])
	}),
	"contains": boolFn(2, 2, func(e *xev, c xctx, args []xexpr) bool {
		s := strArgs(e, c, args)
		return strings.Contains(s[0], s[1])
	}),
	"substring-before": strFn(2, 2, func(e *xev, c xctx, args []xexpr) string {
		s := strArgs(e, c, args)
		if s[1] == "" {
			return ""
		}
		if i := strings.Index(s[0], s[1]); i >= 0 {
			return s[0][:i]
		}
		return ""
	}),
	"substring-after": strFn(2, 2, func(e *xev, c xctx, args []xexpr) string {
		s := strArgs(e, c, args)
		if i := strings.Index(s[0], s[1]); i >= 0 {
			return s[0][i+len(s[1]):]
		}
		return ""
	}),
	"substring": strFn(2, 3, func(e *xev, c xctx, args []xexpr) string {
		u := utf16.Encode([]rune(e.str(args[0].eval(e, c))))
		start := xround(e.num(args[1].eval(e, c)))
		n := math.Inf(1)
		if len(args) == 3 {
			n = xround(e.num(args[2].eval(e, c)))
		}
		end := start + n
		if math.IsNaN(start) || math.IsNaN(end) {
			return ""
		}
		limit := float64(len(u) + 1)
		from := min(max(start, 1), limit)
		to := min(max(end, from), limit)
		if to <= from {
			return ""
		}
		return string(utf16.Decode(u[int(from)-1 : int(to)-1]))
	}),
	"string-length": numFn(0, 1, func(e *xev, c xctx, args []xexpr) float64 {
		return float64(utf16Len(ctxStr(e, c, args)))
	}),
	"normalize-space": strFn(0, 1, func(e *xev, c xctx, args []xexpr) string {
		return xsimplify(ctxStr(e, c, args), xspace)
	}),
	"translate": strFn(3, 3, func(e *xev, c xctx, args []xexpr) string {
		s := strArgs(e, c, args)
		from, to := utf16.Encode([]rune(s[1])), utf16.Encode([]rune(s[2]))
		var out []uint16
		for _, ch := range utf16.Encode([]rune(s[0])) {
			switch i := slices.Index(from, ch); {
			case i < 0:
				out = append(out, ch)
			case i < len(to):
				out = append(out, to[i])
			}
		}
		return string(utf16.Decode(out))
	}),
	"boolean": boolFn(1, 1, func(e *xev, c xctx, args []xexpr) bool { return e.bool(args[0].eval(e, c)) }),
	"not":     boolFn(1, 1, func(e *xev, c xctx, args []xexpr) bool { return !e.bool(args[0].eval(e, c)) }),
	"true":    boolFn(0, 0, func(*xev, xctx, []xexpr) bool { return true }),
	"false":   boolFn(0, 0, func(*xev, xctx, []xexpr) bool { return false }),
	"lang": boolFn(1, 1, func(e *xev, c xctx, args []xexpr) bool {
		lang := e.str(args[0].eval(e, c))
		if c.n.a != 0 {
			return false
		}
		d := e.d
		for r := c.n.r; r != 0; r = d.Parent(r) {
			if d.Kind(r) != dom.KindElement {
				continue
			}
			as := d.Attrs(r)
			for i := range as {
				if as[i].NS == dom.NSXML && string(d.AttrName(&as[i])) == "lang" {
					v := string(d.AttrValue(&as[i]))
					return len(v) >= len(lang) && asciiFold(v[:len(lang)], lang) && (len(v) == len(lang) || v[len(lang)] == '-')
				}
			}
		}
		return false
	}),
	"number": numFn(0, 1, func(e *xev, c xctx, args []xexpr) float64 {
		if len(args) == 0 {
			return xstrNum(e.strValue(c.n))
		}
		return e.num(args[0].eval(e, c))
	}),
	"sum": numFn(1, 1, func(e *xev, c xctx, args []xexpr) float64 {
		v := args[0].eval(e, c)
		if v.k != kNodes {
			return 0
		}
		sum := 0.0
		for _, n := range v.set.ns {
			sum += xstrNum(e.strValue(n))
		}
		return sum
	}),
	"floor":   numFn(1, 1, func(e *xev, c xctx, args []xexpr) float64 { return math.Floor(e.num(args[0].eval(e, c))) }),
	"ceiling": numFn(1, 1, func(e *xev, c xctx, args []xexpr) float64 { return math.Ceil(e.num(args[0].eval(e, c))) }),
	"round":   numFn(1, 1, func(e *xev, c xctx, args []xexpr) float64 { return xround(e.num(args[0].eval(e, c))) }),
}

// xround rounds v half up, keeping a negative zero.
func xround(v float64) float64 {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return v
	}
	if math.Signbit(v) && v >= -0.5 {
		return math.Copysign(0, -1)
	}
	return math.Floor(v + 0.5)
}

// xsimplify is s without the white space at its ends, each run of it
// within one space.
func xsimplify(s string, space func(rune) bool) string {
	var b strings.Builder
	gap := false
	for _, r := range s {
		if space(r) {
			gap = b.Len() > 0
			continue
		}
		if gap {
			b.WriteByte(' ')
			gap = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// spaceOrNewline reports whether Chrome takes r for white space where it
// tidies a string into a number: ASCII's, and the other characters of
// the Unicode bidirectional class WS.
func spaceOrNewline(r rune) bool {
	if r <= 0x7f {
		return r == ' ' || r >= '\t' && r <= '\r'
	}
	return r == 0x1680 || r >= 0x2000 && r <= 0x200a || r == 0x2028 || r == 0x205f || r == 0x3000
}

// xstrNum is s as a number as XPath reads one: digits, a point and a
// minus sign between white space, else NaN.
func xstrNum(s string) float64 {
	s = xsimplify(s, spaceOrNewline)
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' && r != '-' {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
			return math.NaN()
		}
	}
	return f
}

// xnumString is f as Chrome writes an XPath number: rounded to six
// significant digits, half up, in exponent form below 1e-6 and from 1e6
// with all six, else without the zeros at the end of its fraction.
func xnumString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case f == 0:
		return "0"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	digits, point := xdigits(math.Abs(f))
	var s string
	if 1-point > 6 || point > 6 {
		exp, sign := point-1, "+"
		if exp < 0 {
			exp, sign = -exp, "-"
		}
		s = digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(exp)
	} else {
		switch {
		case point <= 0:
			s = "0." + strings.Repeat("0", -point) + digits
		case point >= len(digits):
			s = digits
		default:
			s = digits[:point] + "." + digits[point:]
		}
		if strings.Contains(s, ".") {
			s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
		}
	}
	if f < 0 {
		s = "-" + s
	}
	return s
}

// xdigits is v, finite and above 0, rounded half up to six significant
// digits, and where its point is: v is about 0.digits × 10^point.
func xdigits(v float64) (string, int) {
	r := new(big.Rat).SetFloat64(v)
	lo, hi := big.NewInt(100000), big.NewInt(1000000)
	e10 := int(math.Floor(math.Log10(v)))
	for {
		s := new(big.Rat).Set(r)
		if k := 5 - e10; k >= 0 {
			s.Mul(s, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(k)), nil)))
		} else {
			s.Quo(s, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(-k)), nil)))
		}
		q, m := new(big.Int).QuoRem(s.Num(), s.Denom(), new(big.Int))
		switch {
		case q.Cmp(lo) < 0:
			e10--
			continue
		case q.Cmp(hi) >= 0:
			e10++
			continue
		}
		if m.Lsh(m, 1).Cmp(s.Denom()) >= 0 {
			q.Add(q, big.NewInt(1))
		}
		if q.Cmp(hi) == 0 {
			q.Set(lo)
			e10++
		}
		return q.String(), e10 + 1
	}
}
