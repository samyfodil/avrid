package page

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
)

// XPath is an XPath 1.0 expression, compiled as Chrome's document.evaluate
// compiles one, for EvaluateXPath to find what it selects.
type XPath struct {
	top xexpr
}

// XPathError is why an expression does not compile: it is not XPath, or,
// with Namespace, a prefix in it names no namespace. Its message is
// Chrome's.
type XPathError struct {
	Src       string
	Namespace bool
}

func (e *XPathError) Error() string {
	if e.Namespace {
		return "The string '" + e.Src + "' contains unresolvable namespaces."
	}
	return "The string '" + e.Src + "' is not a valid XPath expression."
}

// ErrXPathType is the error of an expression that takes a value that is
// not a node-set as one, in Chrome's words.
var ErrXPathType = errors.New("Type conversion failed while evaluating the expression.")

// CompileXPath compiles src, asking resolve, if not nil, for the namespace
// of each prefix in it, as Chrome asks a resolver: in the order its steps
// end, a step's predicates first.
func CompileXPath(src string, resolve func(prefix string) (uri string, ok bool)) (x *XPath, err error) {
	p := &xparser{toks: xlex(src), resolve: resolve}
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(xbad); !ok {
				panic(v)
			}
			x, err = nil, &XPathError{Src: src, Namespace: p.nsErr}
		}
	}()
	top := p.expr()
	p.want(xEnd)
	return &XPath{top: top}, nil
}

type xtok uint8

const (
	xEnd xtok = iota
	xBad
	xLParen
	xRParen
	xLBrack
	xRBrack
	xAt
	xComma
	xPipe
	xDot
	xDotDot
	xSlash
	xSlashSlash
	xPlus
	xMinus
	xEq
	xRel
	xMul
	xAnd
	xOr
	xLiteral
	xNumber
	xName
	xNodeType
	xPI
	xFunc
	xAxis
	xVar
)

// xtoken is a token: its text, for a literal, number, name, node type or
// function, and its operator, for =, !=, <, <=, >, >=, *, div and mod,
// written '=', '!', '<', 'l', '>', 'g', '*', '/', '%', or its axis.
type xtoken struct {
	t  xtok
	s  string
	op byte
}

type xaxis byte

const (
	axisChild xaxis = iota
	axisDescendant
	axisParent
	axisAncestor
	axisFollowingSibling
	axisPrecedingSibling
	axisFollowing
	axisPreceding
	axisAttribute
	axisNamespace
	axisSelf
	axisDescendantOrSelf
	axisAncestorOrSelf
)

var xaxes = map[string]xaxis{
	"ancestor": axisAncestor, "ancestor-or-self": axisAncestorOrSelf, "attribute": axisAttribute,
	"child": axisChild, "descendant": axisDescendant, "descendant-or-self": axisDescendantOrSelf,
	"following": axisFollowing, "following-sibling": axisFollowingSibling, "namespace": axisNamespace,
	"parent": axisParent, "preceding": axisPreceding, "preceding-sibling": axisPrecedingSibling, "self": axisSelf,
}

// xlex is the tokens of src up to its end or the first that is none, as
// Chrome's lexer reads them: whether * and the names of operators are
// operators depends on the token before.
func xlex(src string) []xtoken {
	l := &xlexer{rs: []rune(src)}
	var out []xtoken
	for {
		t := l.next()
		l.last = t.t
		out = append(out, t)
		if t.t == xEnd || t.t == xBad {
			return out
		}
	}
}

type xlexer struct {
	rs   []rune
	pos  int
	last xtok
}

// xspace reports whether r is XML white space.
func xspace(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }

const (
	nameStart = iota
	nameCont
	nameNot
)

// xnameCat is what r can be in a name: its start, after it, or neither.
// A character outside the BMP is neither, as its halves are to Chrome.
func xnameCat(r rune) int {
	switch {
	case r == '_':
		return nameStart
	case r == '.' || r == '-':
		return nameCont
	case r > 0xffff:
		return nameNot
	case unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lo, unicode.Lt, unicode.Nl):
		return nameStart
	case unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me, unicode.Lm, unicode.Nd):
		return nameCont
	}
	return nameNot
}

// at is the character at i, or 0 past the end or from U+00FF on.
func (l *xlexer) at(i int) rune {
	if i >= len(l.rs) || l.rs[i] >= 0xff {
		return 0
	}
	return l.rs[i]
}

func (l *xlexer) skip() {
	for l.pos < len(l.rs) && xspace(l.rs[l.pos]) {
		l.pos++
	}
}

// operand reports whether the token before ends an operand, after which
// * and the names and, or, div and mod are operators.
func (l *xlexer) operand() bool {
	switch l.last {
	case xEnd, xAt, xAxis, xLParen, xLBrack, xComma, xAnd, xOr, xMul, xSlash, xSlashSlash, xPipe, xPlus, xMinus, xEq, xRel:
		return false
	}
	return true
}

func (l *xlexer) ncName() (string, bool) {
	start := l.pos
	if l.pos >= len(l.rs) || xnameCat(l.rs[l.pos]) != nameStart {
		return "", false
	}
	for l.pos < len(l.rs) && xnameCat(l.rs[l.pos]) != nameNot {
		l.pos++
	}
	return string(l.rs[start:l.pos]), true
}

func (l *xlexer) tok(t xtok, n int) xtoken {
	l.pos += n
	return xtoken{t: t}
}

func (l *xlexer) op(t xtok, op byte, n int) xtoken {
	l.pos += n
	return xtoken{t: t, op: op}
}

func (l *xlexer) next() xtoken {
	l.skip()
	if l.pos >= len(l.rs) {
		return xtoken{t: xEnd}
	}
	c := l.at(l.pos)
	switch c {
	case '(':
		return l.tok(xLParen, 1)
	case ')':
		return l.tok(xRParen, 1)
	case '[':
		return l.tok(xLBrack, 1)
	case ']':
		return l.tok(xRBrack, 1)
	case '@':
		return l.tok(xAt, 1)
	case ',':
		return l.tok(xComma, 1)
	case '|':
		return l.tok(xPipe, 1)
	case '\'', '"':
		start := l.pos + 1
		for i := start; i < len(l.rs); i++ {
			if l.rs[i] == c {
				l.pos = i + 1
				return xtoken{t: xLiteral, s: string(l.rs[start:i])}
			}
		}
		return xtoken{t: xBad}
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return l.number()
	case '.':
		switch n := l.at(l.pos + 1); {
		case n == '.':
			return l.tok(xDotDot, 2)
		case n >= '0' && n <= '9':
			return l.number()
		}
		return l.tok(xDot, 1)
	case '/':
		if l.at(l.pos+1) == '/' {
			return l.tok(xSlashSlash, 2)
		}
		return l.tok(xSlash, 1)
	case '+':
		return l.tok(xPlus, 1)
	case '-':
		return l.tok(xMinus, 1)
	case '=':
		return l.op(xEq, '=', 1)
	case '!':
		if l.at(l.pos+1) == '=' {
			return l.op(xEq, '!', 2)
		}
		return xtoken{t: xBad}
	case '<':
		if l.at(l.pos+1) == '=' {
			return l.op(xRel, 'l', 2)
		}
		return l.op(xRel, '<', 1)
	case '>':
		if l.at(l.pos+1) == '=' {
			return l.op(xRel, 'g', 2)
		}
		return l.op(xRel, '>', 1)
	case '*':
		if l.operand() {
			return l.op(xMul, '*', 1)
		}
		l.pos++
		return xtoken{t: xName, s: "*"}
	case '$':
		l.pos++
		name, ok := l.ncName()
		if !ok {
			return xtoken{t: xBad}
		}
		// Chrome looks for the colon of a prefixed variable one place
		// further on than it is.
		l.skip()
		if l.at(l.pos+1) == ':' {
			n2, ok := l.ncName()
			if !ok {
				return xtoken{t: xBad}
			}
			name += ":" + n2
		}
		return xtoken{t: xVar, s: name}
	}
	name, ok := l.ncName()
	if !ok {
		return xtoken{t: xBad}
	}
	l.skip()
	if l.operand() {
		switch name {
		case "and":
			return xtoken{t: xAnd}
		case "or":
			return xtoken{t: xOr}
		case "mod":
			return xtoken{t: xMul, op: '%'}
		case "div":
			return xtoken{t: xMul, op: '/'}
		}
	}
	if l.at(l.pos) == ':' {
		l.pos++
		if l.at(l.pos) == ':' {
			l.pos++
			if a, ok := xaxes[name]; ok {
				return xtoken{t: xAxis, op: byte(a)}
			}
			return xtoken{t: xBad}
		}
		l.skip()
		if l.at(l.pos) == '*' {
			l.pos++
			return xtoken{t: xName, s: name + ":*"}
		}
		n2, ok := l.ncName()
		if !ok {
			return xtoken{t: xBad}
		}
		name += ":" + n2
	}
	l.skip()
	if l.at(l.pos) == '(' {
		switch name {
		case "processing-instruction":
			return xtoken{t: xPI, s: name}
		case "comment", "text", "node":
			return xtoken{t: xNodeType, s: name}
		}
		return xtoken{t: xFunc, s: name}
	}
	return xtoken{t: xName, s: name}
}

func (l *xlexer) number() xtoken {
	start, dot := l.pos, false
	for ; l.pos < len(l.rs); l.pos++ {
		c := l.rs[l.pos]
		if c >= 0xff {
			break
		}
		if c < '0' || c > '9' {
			if c != '.' || dot {
				break
			}
			dot = true
		}
	}
	return xtoken{t: xNumber, s: string(l.rs[start:l.pos])}
}

// xbad is the panic of a parse that fails, which CompileXPath recovers.
type xbad struct{}

type xparser struct {
	toks    []xtoken
	i       int
	depth   int
	resolve func(string) (string, bool)
	nsErr   bool
}

func (p *xparser) peek() xtok { return p.toks[p.i].t }

func (p *xparser) take() xtoken {
	t := p.toks[p.i]
	if t.t != xEnd && t.t != xBad {
		p.i++
	}
	return t
}

func (p *xparser) want(t xtok) {
	if p.take().t != t {
		panic(xbad{})
	}
}

// maxXPathDepth is how deep expressions may nest in parentheses,
// predicates and arguments: Chrome takes more, but past tens of thousands
// its evaluation runs out of stack.
const maxXPathDepth = 1 << 15

func (p *xparser) expr() xexpr {
	if p.depth++; p.depth > maxXPathDepth {
		panic(xbad{})
	}
	defer func() { p.depth-- }()
	x := p.and()
	if p.peek() != xOr {
		return x
	}
	l := &xlogical{or: true, xs: []xexpr{x}, f: x.info().flags()}
	for p.peek() == xOr {
		p.take()
		l.add(p.and())
	}
	return l
}

func (p *xparser) and() xexpr {
	x := p.equality()
	if p.peek() != xAnd {
		return x
	}
	l := &xlogical{xs: []xexpr{x}, f: x.info().flags()}
	for p.peek() == xAnd {
		p.take()
		l.add(p.equality())
	}
	return l
}

func (p *xparser) equality() xexpr       { return p.chain(xEq, p.relational, xcompareKind) }
func (p *xparser) relational() xexpr     { return p.chain(xRel, p.additive, xcompareKind) }
func (p *xparser) additive() xexpr       { return p.chain(xPlus, p.multiplicative, xarithKind) }
func (p *xparser) multiplicative() xexpr { return p.chain(xMul, p.unary, xarithKind) }

const (
	xcompareKind = iota
	xarithKind
)

// chain parses operands of next joined by operators t, and for additive
// ones by -, into one node that evaluates them left to right, as the
// left-associative tree Chrome makes of them.
func (p *xparser) chain(t xtok, next func() xexpr, kind int) xexpr {
	x := next()
	op := func() (byte, bool) {
		switch tk := p.peek(); {
		case tk == t && t == xPlus:
			return '+', true
		case tk == xMinus && t == xPlus:
			return '-', true
		case tk == t:
			return p.toks[p.i].op, true
		}
		return 0, false
	}
	if _, ok := op(); !ok {
		return x
	}
	c := &xchain{first: x, f: x.info().flags(), arith: kind == xarithKind}
	for {
		o, ok := op()
		if !ok {
			return c
		}
		p.take()
		y := next()
		c.ops, c.rest, c.f = append(c.ops, o), append(c.rest, y), c.f|y.info().flags()
	}
}

func (p *xparser) unary() xexpr {
	n := 0
	for p.peek() == xMinus {
		p.take()
		n++
	}
	x := p.union()
	if n == 0 {
		return x
	}
	return &xnegate{x: x, n: n, flags: x.info().flags()}
}

func (p *xparser) union() xexpr {
	x := p.path()
	if p.peek() != xPipe {
		return x
	}
	u := &xunion{xs: []xexpr{x}, f: x.info().flags()}
	for p.peek() == xPipe {
		p.take()
		y := p.path()
		u.xs, u.f = append(u.xs, y), u.f|y.info().flags()
	}
	return u
}

func (p *xparser) path() xexpr {
	switch p.peek() {
	case xVar, xLParen, xLiteral, xNumber, xFunc:
		f := p.filter()
		switch p.peek() {
		case xSlash:
			p.take()
			return &xpathExpr{filter: f, path: p.relative()}
		case xSlashSlash:
			p.take()
			rel := p.relative()
			rel.insertFirst(descendantOrSelf())
			return &xpathExpr{filter: f, path: rel}
		}
		return f
	}
	switch p.peek() {
	case xSlash:
		p.take()
		if startsStep(p.peek()) {
			rel := p.relative()
			rel.absolute = true
			return rel
		}
		return &xlocation{absolute: true}
	case xSlashSlash:
		p.take()
		rel := p.relative()
		rel.insertFirst(descendantOrSelf())
		rel.absolute = true
		return rel
	}
	return p.relative()
}

func startsStep(t xtok) bool {
	switch t {
	case xName, xNodeType, xPI, xAxis, xAt, xDot, xDotDot:
		return true
	}
	return false
}

func descendantOrSelf() *xstep { return &xstep{axis: axisDescendantOrSelf, test: xtest{kind: testAny}} }

func (p *xparser) relative() *xlocation {
	l := &xlocation{}
	l.append(p.step())
	for {
		switch p.peek() {
		case xSlash:
			p.take()
			l.append(p.step())
		case xSlashSlash:
			p.take()
			l.append(descendantOrSelf())
			l.append(p.step())
		default:
			return l
		}
	}
}

func (p *xparser) step() *xstep {
	axis := axisChild
	switch p.peek() {
	case xDot:
		p.take()
		return &xstep{axis: axisSelf, test: xtest{kind: testAny}}
	case xDotDot:
		p.take()
		return &xstep{axis: axisParent, test: xtest{kind: testAny}}
	case xAxis:
		axis = xaxis(p.take().op)
	case xAt:
		p.take()
		axis = axisAttribute
	}
	s := &xstep{axis: axis}
	var qname string
	switch t := p.take(); t.t {
	case xNodeType:
		p.want(xLParen)
		p.want(xRParen)
		s.test.kind = map[string]xtestKind{"node": testAny, "text": testText, "comment": testComment}[t.s]
	case xPI:
		p.want(xLParen)
		s.test.kind = testPI
		if p.peek() == xLiteral {
			s.test.name, s.test.target = p.take().s, true
		}
		p.want(xRParen)
	case xName:
		s.test.kind, qname = testName, t.s
	default:
		panic(xbad{})
	}
	s.preds = p.predicates()
	if s.test.kind == testName {
		s.test.name = qname
		if i := strings.IndexByte(qname, ':'); i >= 0 {
			uri, ok := "", false
			if p.resolve != nil {
				uri, ok = p.resolve(qname[:i])
			}
			if !ok {
				p.nsErr = true
				panic(xbad{})
			}
			s.test.name, s.test.ns, s.test.hasNS = qname[i+1:], uri, true
		}
	}
	return s
}

func (p *xparser) predicates() []xexpr {
	var preds []xexpr
	for p.peek() == xLBrack {
		p.take()
		preds = append(preds, p.expr())
		p.want(xRBrack)
	}
	return preds
}

func (p *xparser) filter() xexpr {
	x := p.primary()
	if p.peek() != xLBrack {
		return x
	}
	return &xfilter{x: x, preds: p.predicates(), flags: x.info().flags()}
}

func (p *xparser) primary() xexpr {
	switch t := p.take(); t.t {
	case xVar:
		return xvariable{}
	case xLParen:
		x := p.expr()
		p.want(xRParen)
		return x
	case xLiteral:
		return xstring(t.s)
	case xNumber:
		f, err := strconv.ParseFloat(t.s, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			f = 0
		}
		return xnumber(f)
	case xFunc:
		p.want(xLParen)
		var args []xexpr
		if p.peek() != xRParen {
			args = append(args, p.expr())
			for p.peek() == xComma {
				p.take()
				args = append(args, p.expr())
			}
		}
		p.want(xRParen)
		f, ok := xfuncs[t.s]
		if !ok || len(args) < f.min || f.max >= 0 && len(args) > f.max {
			panic(xbad{})
		}
		c := &xcall{fn: f, args: args, flags: f.flags}
		for _, a := range args {
			c.flags |= a.info().flags()
		}
		return c
	}
	panic(xbad{})
}
