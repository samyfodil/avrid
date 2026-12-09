package css

import "github.com/samyfodil/avrid/pagemem"

// parser walks a token slice by index. Positions at or past end read as EOF,
// so a block's contents parse like a whole stream.
type parser struct {
	t   []Token
	mem *pagemem.Memory
	i   int
	end int
}

func (p *parser) kind(i int) Kind {
	if i >= p.end {
		return EOF
	}
	return p.t[i].Kind
}

func (p *parser) peek() Kind { return p.kind(p.i) }

func (p *parser) skipWS() {
	for p.peek() == Whitespace {
		p.i++
	}
}

func closer(k Kind) Kind {
	switch k {
	case LBrace:
		return RBrace
	case LBracket:
		return RBracket
	case LParen, Function:
		return RParen
	}
	return EOF
}

// component consumes one component value: a token, or a whole block or
// function up to its matching close (or EOF).
func (p *parser) component() {
	k := p.peek()
	p.i++
	if c := closer(k); c != EOF {
		p.skipTo(c)
	}
}

// skipTo consumes component values up to and including the close token c.
func (p *parser) skipTo(c Kind) {
	for {
		switch k := p.peek(); k {
		case EOF:
			return
		case c:
			p.i++
			return
		default:
			p.component()
		}
	}
}

// block consumes a {}-block at i and returns its contents [from, to).
func (p *parser) block() (from, to int) {
	p.i++
	from = p.i
	p.skipTo(RBrace)
	to = p.i
	if p.kind(to-1) == RBrace && to-1 >= from {
		to--
	}
	return from, to
}

// atRule is an at-rule: its name token, prelude and block (BlockFrom < 0 if
// it ended with a semicolon or EOF).
type atRule struct {
	Name                   int
	PreludeFrom, PreludeTo int
	BlockFrom, BlockTo     int
}

func (p *parser) atRule(nested bool) atRule {
	r := atRule{Name: p.i, BlockFrom: -1}
	p.i++
	r.PreludeFrom = p.i
	for {
		switch p.peek() {
		case Semicolon:
			r.PreludeTo = p.i
			p.i++
			return r
		case EOF:
			r.PreludeTo = p.i
			return r
		case RBrace:
			if nested {
				r.PreludeTo = p.i
				return r
			}
			p.i++
		case LBrace:
			r.PreludeTo = p.i
			r.BlockFrom, r.BlockTo = p.block()
			return r
		default:
			p.component()
		}
	}
}

// qualifiedRule consumes a qualified rule. ok is false when it was dropped
// as a parse error.
func (p *parser) qualifiedRule(nested, semicolonStops bool) (preludeFrom, preludeTo, blockFrom, blockTo int, ok bool) {
	preludeFrom = p.i
	for {
		switch p.peek() {
		case EOF:
			return
		case Semicolon:
			if semicolonStops {
				return
			}
			p.component()
		case RBrace:
			if nested {
				return
			}
			p.i++
		case LBrace:
			preludeTo = p.i
			if p.customPrelude(preludeFrom, preludeTo) {
				if nested {
					p.badDecl(true)
				} else {
					p.block()
				}
				return
			}
			blockFrom, blockTo = p.block()
			return preludeFrom, preludeTo, blockFrom, blockTo, true
		default:
			p.component()
		}
	}
}

// customPrelude reports whether a prelude starts like a custom property
// declaration (--name:), which is never a rule.
func (p *parser) customPrelude(from, to int) bool {
	i := from
	for i < to && p.t[i].Kind == Whitespace {
		i++
	}
	if i >= to || p.t[i].Kind != Ident || !isCustomName(Text(p.mem, &p.t[i])) {
		return false
	}
	i++
	for i < to && p.t[i].Kind == Whitespace {
		i++
	}
	return i < to && p.t[i].Kind == Colon
}

func isCustomName(b []byte) bool { return len(b) > 2 && b[0] == '-' && b[1] == '-' }

// badDecl consumes the remnants of a bad declaration.
func (p *parser) badDecl(nested bool) {
	for {
		switch p.peek() {
		case EOF:
			return
		case Semicolon:
			p.i++
			return
		case RBrace:
			if nested {
				return
			}
			p.i++
		default:
			p.component()
		}
	}
}

// declaration is a parsed declaration: its name token and value
// [From, To), whitespace trimmed and !important removed.
type declaration struct {
	Name      int
	From, To  int
	Important bool
}

// declaration consumes a declaration, or reports !ok after consuming its
// remnants.
func (p *parser) declaration(nested bool) (d declaration, ok bool) {
	if p.peek() != Ident {
		p.badDecl(nested)
		return d, false
	}
	d.Name = p.i
	p.i++
	p.skipWS()
	if p.peek() != Colon {
		p.badDecl(nested)
		return d, false
	}
	p.i++
	p.skipWS()
	d.From = p.i
	for {
		k := p.peek()
		if k == EOF || k == Semicolon || k == RBrace && nested {
			break
		}
		if k == RBrace {
			p.i++
			continue
		}
		p.component()
	}
	d.To = p.i
	last := p.lastNonWS(d.From, d.To)
	if last >= 0 && p.t[last].Kind == Ident && equalFold(Text(p.mem, &p.t[last]), "important") {
		if bang := p.lastNonWS(d.From, last); bang >= 0 && p.t[bang].Kind == Delim && p.t[bang].Ref == '!' {
			d.Important = true
			d.To = bang
		}
	}
	for d.To > d.From && p.t[d.To-1].Kind == Whitespace {
		d.To--
	}
	if !isCustomName(Text(p.mem, &p.t[d.Name])) && p.mixedBlock(d.From, d.To) {
		return d, false
	}
	return d, true
}

func (p *parser) lastNonWS(from, to int) int {
	for i := to - 1; i >= from; i-- {
		if p.t[i].Kind != Whitespace {
			return i
		}
	}
	return -1
}

// mixedBlock reports whether [from, to) has a top-level {}-block alongside
// other non-whitespace values.
func (p *parser) mixedBlock(from, to int) bool {
	block, other := false, false
	q := parser{t: p.t, mem: p.mem, i: from, end: to}
	for q.i < to {
		switch q.peek() {
		case Whitespace:
		case LBrace:
			block = true
		default:
			other = true
		}
		q.component()
	}
	return block && other
}

// blockContents consumes a block's contents to the end of p: declarations,
// and nested rules, which are skipped.
func (p *parser) blockContents(c *declSink) {
	for {
		switch p.peek() {
		case EOF:
			return
		case Whitespace, Semicolon:
			p.i++
		case AtKeyword:
			p.atRule(true)
		case RBrace:
			p.i++ // only at the top of a style attribute
		default:
			mark := p.i
			if d, ok := p.declaration(true); ok && c.decl(p, d) {
				continue
			}
			p.i = mark
			p.qualifiedRule(true, true) // nested rules aren't supported
		}
	}
}
