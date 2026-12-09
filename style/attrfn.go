package style

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// attrFunc appends to c.subst the value of attr() with arguments args, read
// from the element being styled (CSS Values 5 section 7.7): the attribute
// as a string, as a number with a unit, or parsed as the type() syntax.
// A missing attribute or one that doesn't parse takes the fallback after
// the first top-level comma; it reports false if there is none.
func (c *computer) attrFunc(mem *pagemem.Memory, args []css.Token, depth int) bool {
	c.attrRead = true
	comma := len(args)
	for k := 0; k < len(args); k++ {
		if args[k].Kind == css.Comma {
			comma = k
			break
		}
		switch args[k].Kind {
		case css.Function, css.LParen, css.LBracket, css.LBrace:
			k = matching(args, k)
		}
	}
	fallback := func() bool {
		return comma < len(args) && c.substitute(mem, args[comma+1:], depth+1)
	}
	r := reader{mem: mem, t: args[:comma]}
	r.skip()
	name, ok := r.ident()
	if !ok {
		return false
	}
	r.skip()
	at := c.findAttr(name)

	t := r.peek()
	switch {
	case t == nil, t.Kind == css.Ident && equalFold(r.text(t), "raw-string") && r.done1():
		if at == nil {
			if comma < len(args) {
				return fallback()
			}
			c.subst.Push(css.Token{Kind: css.String})
			return true
		}
		c.subst.Push(css.Token{Kind: css.String, Ref: at.Value, Len: at.ValueLen})
		return true
	case t.Kind == css.Function && equalFold(r.text(t), "type"):
		end := matching(r.t, r.i)
		syntax := r.t[r.i+1 : end]
		r.i = end + 1
		if !r.done() || !validSyntax(mem, syntax) {
			return false
		}
		if at == nil {
			return fallback()
		}
		v, mark := c.attrTokens(at)
		ok := c.matchSyntax(mem, syntax, v)
		if ok {
			c.subst.AppendSlice(v)
		}
		c.atoks.Truncate(mark)
		return ok || fallback()
	case t.Kind == css.Ident || t.Kind == css.Delim && t.Ref == '%':
		unit := *t
		r.i++
		if !r.done() {
			return false
		}
		isNumber := unit.Kind == css.Ident && equalFold(r.text(&unit), "number")
		if unit.Kind == css.Ident && !isNumber && !knownUnit(r.text(&unit)) {
			return false
		}
		if at == nil {
			return fallback()
		}
		v, mark := c.attrTokens(at)
		ok := len(v) == 1 && v[0].Kind == css.Number
		var num css.Token
		if ok {
			num = v[0]
		}
		c.atoks.Truncate(mark)
		if !ok {
			return fallback()
		}
		switch {
		case isNumber:
		case unit.Kind == css.Delim:
			num.Kind = css.Percentage
		default:
			num.Kind, num.Ref, num.Len = css.Dimension, unit.Ref, unit.Len
		}
		c.subst.Push(num)
		return true
	}
	return false
}

// done1 reports whether the token after the current one ends r.
func (r *reader) done1() bool {
	s := *r
	s.i++
	return s.done()
}

// findAttr finds the styled element's attribute name, ASCII-lowercased as
// HTML attribute names are.
func (c *computer) findAttr(name []byte) *dom.Attr {
	d := c.doc
	var lb [64]byte
	if len(name) > len(lb) || d.Kind(c.elem) != dom.KindElement {
		return nil
	}
	if d.NS(c.elem) == dom.NSHTML {
		name = lowerBytes(lb[:], name)
	}
	attrs := d.Attrs(c.elem)
	for i := range attrs {
		if attrs[i].NS == dom.NSNone && string(d.AttrName(&attrs[i])) == string(name) {
			return &attrs[i]
		}
	}
	return nil
}

// attrTokens tokenizes attribute at onto c.atoks and returns its tokens
// without the surrounding whitespace, and the length to truncate c.atoks
// back to when done with them.
func (c *computer) attrTokens(at *dom.Attr) ([]css.Token, int) {
	mark := c.atoks.Len()
	css.Tokenize(c.scratch, at.Value, at.ValueLen, &c.atoks)
	v := c.atoks.Slice()[mark : c.atoks.Len()-1]
	lo, hi := 0, len(v)
	for lo < hi && v[lo].Kind == css.Whitespace {
		lo++
	}
	for hi > lo && v[hi-1].Kind == css.Whitespace {
		hi--
	}
	if lo > 0 || hi < len(v) {
		k := copy(v, v[lo:hi])
		eof := c.atoks.Len() - 1
		*c.atoks.At(mark + k) = *c.atoks.At(eof)
		c.atoks.Truncate(mark + k + 1)
		v = c.atoks.Slice()[mark : mark+k]
	}
	return v, mark
}

func knownUnit(u []byte) bool {
	var l lengths
	if _, ok := l.unit(u); ok {
		return true
	}
	return dimensionType(u) != ""
}

// dimensionType is the type of a non-length unit: angle, time, frequency
// or resolution.
func dimensionType(u []byte) string {
	var b [8]byte
	if len(u) > len(b) {
		return ""
	}
	switch string(lowerBytes(b[:], u)) {
	case "deg", "grad", "rad", "turn":
		return "angle"
	case "s", "ms":
		return "time"
	case "hz", "khz":
		return "frequency"
	case "dpi", "dpcm", "dppx", "x":
		return "resolution"
	}
	return ""
}

// syntaxParts calls f with each alternative of a type() syntax: a data
// type name such as "length" (with typed set), a keyword, or "*".
func syntaxParts(mem *pagemem.Memory, syntax []css.Token, f func(name []byte, typed bool) bool) bool {
	i := 0
	ws := func() {
		for i < len(syntax) && syntax[i].Kind == css.Whitespace {
			i++
		}
	}
	for {
		ws()
		if i == len(syntax) {
			return false
		}
		t := &syntax[i]
		switch {
		case t.Kind == css.Delim && t.Ref == '*':
			i++
			ws()
			return i == len(syntax) && f([]byte("*"), false)
		case t.Kind == css.Delim && t.Ref == '<':
			if i+2 >= len(syntax) || syntax[i+1].Kind != css.Ident || syntax[i+2].Kind != css.Delim || syntax[i+2].Ref != '>' {
				return false
			}
			if !f(css.Text(mem, &syntax[i+1]), true) {
				return false
			}
			i += 3
		case t.Kind == css.Ident:
			if !f(css.Text(mem, t), false) {
				return false
			}
			i++
		default:
			return false
		}
		ws()
		if i == len(syntax) {
			return true
		}
		if syntax[i].Kind != css.Delim || syntax[i].Ref != '|' {
			return false
		}
		i++
	}
}

var syntaxTypes = []string{"length", "percentage", "length-percentage", "number", "integer", "color",
	"angle", "time", "frequency", "resolution", "custom-ident", "string"}

// validSyntax reports whether a type() syntax is one attrFunc supports.
func validSyntax(mem *pagemem.Memory, syntax []css.Token) bool {
	return syntaxParts(mem, syntax, func(name []byte, typed bool) bool {
		if !typed {
			return true
		}
		for _, s := range syntaxTypes {
			if string(name) == s {
				return true
			}
		}
		return false
	})
}

// matchSyntax reports whether tokens v parse as one of the alternatives of
// a type() syntax.
func (c *computer) matchSyntax(mem *pagemem.Memory, syntax, v []css.Token) bool {
	if len(v) == 0 {
		return false
	}
	matched := false
	syntaxParts(mem, syntax, func(name []byte, typed bool) bool {
		if !matched {
			matched = c.matchType(name, typed, v)
		}
		return true
	})
	return matched
}

func (c *computer) matchType(name []byte, typed bool, v []css.Token) bool {
	r := reader{mem: c.mem, t: v}
	one := len(v) == 1
	t := &v[0]
	if !typed {
		if string(name) == "*" {
			return true
		}
		return one && t.Kind == css.Ident && string(r.text(t)) == string(name)
	}
	var l lengths
	switch string(name) {
	case "length", "length-percentage":
		lp, ok := l.lengthPct(&r, false)
		return ok && r.done() && (string(name) == "length-percentage" || !lp.has)
	case "percentage":
		return one && t.Kind == css.Percentage
	case "number":
		return one && t.Kind == css.Number
	case "integer":
		return one && t.Kind == css.Number && t.Flag&css.FlagInteger != 0
	case "color":
		_, _, ok := l.color(&r)
		return ok && r.done()
	case "angle", "time", "frequency", "resolution":
		return one && t.Kind == css.Dimension && dimensionType(r.text(t)) == string(name)
	case "custom-ident":
		return one && t.Kind == css.Ident && globalKeyword(c.mem, v) == kwNone && !equalFold(r.text(t), "default")
	case "string":
		return one && t.Kind == css.String
	}
	return false
}
