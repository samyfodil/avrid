package css

import "github.com/samyfodil/avrid/pagemem"

// supportsCondition evaluates an @supports condition. ok is false when it
// doesn't parse, which voids the rule.
func (c *sheetCtx) supportsCondition(p *parser) (v, ok bool) {
	p.skipWS()
	if equalFold(p.ident(p.i), "not") {
		p.i++
		p.skipWS()
		v, ok = c.supportsInParens(p)
		p.skipWS()
		return !v, ok
	}
	v, ok = c.supportsInParens(p)
	if !ok {
		return false, false
	}
	p.skipWS()
	var op []byte
	for p.peek() == Ident {
		w := p.ident(p.i)
		if op == nil {
			if !equalFold(w, "and") && !equalFold(w, "or") {
				return false, false
			}
			op = w
		} else if !equalFoldBytes(w, op) {
			return false, false
		}
		p.i++
		p.skipWS()
		r, ok := c.supportsInParens(p)
		if !ok {
			return false, false
		}
		if equalFold(op, "and") {
			v = v && r
		} else {
			v = v || r
		}
		p.skipWS()
	}
	return v, true
}

func (c *sheetCtx) supportsInParens(p *parser) (bool, bool) {
	switch p.peek() {
	case Function:
		name := Text(p.mem, &p.t[p.i])
		from := p.i + 1
		p.component()
		to := p.i
		if p.kind(to-1) == RParen && to-1 >= from {
			to--
		}
		if equalFold(name, "selector") {
			return c.supportsSelector(p, from, to), true
		}
		return false, true
	case LParen:
	default:
		return false, false
	}
	from := p.i + 1
	p.component()
	to := p.i
	if p.kind(to-1) == RParen && to-1 >= from {
		to--
	}
	q := p.sub(from, to)
	return c.supportsArg(&q), true
}

// supportsArg evaluates the inside of parentheses: a nested condition or a
// declaration. Anything else is false.
func (c *sheetCtx) supportsArg(q *parser) bool {
	from := q.i
	q.skipWS()
	if k := q.peek(); k == LParen || k == Function || equalFold(q.ident(q.i), "not") {
		if v, ok := c.supportsCondition(q); ok && q.peek() == EOF {
			return v
		}
		return false
	}
	q.i = from
	q.skipWS()
	return c.supportsDecl(q, true)
}

// supportsDecl evaluates a declaration that is all that is left of q,
// false if it is !important and important is not allowed.
func (c *sheetCtx) supportsDecl(q *parser, important bool) bool {
	d, ok := q.declaration(false)
	if !ok || q.peek() != EOF || d.Important && !important {
		return false
	}
	decl, ok := MakeDecl(c.s.Props, q.mem, q.t, c.tokBase, d)
	if !ok {
		return false
	}
	if decl.Prop == PropCustom || decl.Var != 0 {
		return true
	}
	return c.s.Props.Valid == nil || c.s.Props.Valid(decl.Prop, q.mem, q.t[d.From:d.To])
}

func (c *sheetCtx) supportsSelector(p *parser, from, to int) bool {
	s := c.s
	mark := s.Sels.Len()
	defer s.Sels.Truncate(mark)
	sp := &s.sp
	sp.parser = p.sub(from, to)
	sp.tokBase, sp.ns, sp.keep = c.tokBase, c.ns, c.keep()
	_, _, _, ok := sp.complexSel(false)
	sp.skipWS()
	return ok && sp.peek() == EOF
}

// Supports reports whether cond, the condition of an @supports rule,
// holds, or holds in parentheses, as CSS.supports(conditionText) answers.
func (s *Sheet) Supports(cond string) bool {
	return s.condHolds("", cond, "") || s.condHolds("(", cond, ")")
}

func (s *Sheet) condHolds(open, cond, close string) bool {
	s.init()
	outer := s.beginTemp()
	defer s.endTemp(outer)
	c, p := s.tempTokens(open, cond, close)
	v, ok := c.supportsCondition(&p)
	return ok && v && p.peek() == EOF
}

// SupportsDecl reports whether property prop, named as written, takes
// value, as CSS.supports(property, value) answers.
func (s *Sheet) SupportsDecl(prop, value string) bool {
	outer := s.beginTemp()
	defer s.endTemp(outer)
	c, p := s.tempTokens(prop, ":", value)
	return c.supportsDecl(&p, false)
}

// beginTemp starts memory for tokens parsed for a moment, freed by
// endTemp(outer).
func (s *Sheet) beginTemp() pagemem.Arena {
	outer := s.tmp
	s.tmp.Init(s.Mem)
	return outer
}

func (s *Sheet) endTemp(outer pagemem.Arena) {
	s.tmp.Reset()
	s.tmp = outer
}

// tempTokens is the context and parser of the tokens of a, b and c, one
// after the other, kept in the memory beginTemp started.
func (s *Sheet) tempTokens(a, b, c string) (sheetCtx, parser) {
	tmp := &s.tmp
	n := len(a) + len(b) + len(c)
	toks := pagemem.NewVec[Token](tmp, n/4+8)
	var src pagemem.Ref
	if n > 0 {
		src = tmp.AllocUninit(uint32(n), 1)
		dst := s.Mem.Slice(src, uint32(n))
		copy(dst[copy(dst[copy(dst, a):], b)+len(a):], c)
	}
	Tokenize(tmp, src, uint32(n), &toks)
	return sheetCtx{s: s, tokBase: toks.Ref(), tmp: tmp}, parser{t: toks.Slice(), mem: s.Mem, end: toks.Len() - 1, ends: blockEnds(tmp, toks.Slice())}
}
