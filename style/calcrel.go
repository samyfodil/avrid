package style

// A calculation that takes a relative color's channels is one Blink can't
// fold when it parses it. It keeps it as a tree, simplifying each sum and
// product: nested ones flattened into it, a sum's subtracted nested terms
// negated, and its numeric literals of each type combined, in double, in
// place of the first of them, a product's factor of exactly 1 dropped. It
// evaluates the tree in float when it uses the color, its literals made
// floats, left to right, a divisor made a factor of its inverse.

type relItem struct {
	op byte // '+', '-', '*' or '/'
	v  cval
}

// relTerm is a term of a simplified sum or product.
type relTerm struct {
	op  byte    // '+', '-' or '*'
	lit uint8   // the type of a numeric literal, 0 for other terms
	v   float64 // a literal's value, or another term's, a float
	// inv, for a term that inverts another, is that one's value.
	inv    float64
	hasInv bool
}

func f32(v float64) float64 { return float64(float32(v)) }

// relValue is c's value: a number's or angle's, a length's in px, or a
// percentage's, in percent; false for a length and percentage together
// and for programs.
func relValue(c cval) (float64, bool) {
	switch {
	case c.prog != nil:
		return 0, false
	case c.typ != typLength:
		return c.num, true
	case c.pct == 0 && !c.hasPct:
		return c.px, true
	case c.px == 0:
		return c.pct, true
	}
	return 0, false
}

// relResult is v, the result of a function, made one that takes a
// relative color's channels if rel: a float, of no terms.
func relResult(v cval, rel bool) cval {
	if !rel {
		return v
	}
	v.num, v.pct = f32(v.num), f32(v.pct)
	v.rel, v.chain, v.terms = true, 0, nil
	return v
}

// relChain is the sum (kind '+') or product ('*') of items, of type typ,
// some of which take a relative color's channels, as Blink simplifies and
// evaluates it.
func relChain(kind byte, items []relItem, typ uint8) (cval, bool) {
	var terms []relTerm
	hasPct := false
	for _, it := range items {
		x, ok := relValue(it.v)
		if !ok {
			return cval{}, false
		}
		hasPct = hasPct || it.v.hasPct
		switch {
		case it.v.rel && it.v.chain == kind:
			for _, t := range it.v.terms {
				if it.op == '-' {
					t.op ^= '+' ^ '-'
				}
				terms = append(terms, t)
			}
		case it.op == '/':
			switch {
			case !it.v.rel && it.v.typ == typNumber && x != 0:
				terms = append(terms, relTerm{op: '*', lit: typNumber, v: 1 / x})
			case it.v.chain == '*' && len(it.v.terms) == 1 && it.v.terms[0].hasInv:
				terms = append(terms, relTerm{op: '*', v: it.v.terms[0].inv})
			default:
				terms = append(terms, relTerm{op: '*', v: f32(1 / f32(x)), inv: x, hasInv: true})
			}
		case !it.v.rel:
			terms = append(terms, relTerm{op: it.op, lit: it.v.typ, v: x})
		default:
			terms = append(terms, relTerm{op: it.op, v: x})
		}
	}

	var out []relTerm
	for i, t := range terms {
		if t.lit == 0 {
			out = append(out, t)
			continue
		}
		seen := false
		for _, u := range terms[:i] {
			seen = seen || u.lit == t.lit
		}
		if seen {
			continue
		}
		acc := 0.0
		if kind == '*' {
			acc = 1
		}
		for _, u := range terms[i:] {
			switch {
			case u.lit != t.lit:
			case kind == '*':
				acc *= u.v
			case u.op == '-':
				acc -= u.v
			default:
				acc += u.v
			}
		}
		switch {
		case kind == '*' && acc == 1 && t.lit == typNumber:
		case kind == '*':
			out = append(out, relTerm{op: '*', lit: t.lit, v: acc})
		case len(out) == 0:
			out = append(out, relTerm{op: '+', lit: t.lit, v: acc})
		case acc < 0:
			out = append(out, relTerm{op: '-', lit: t.lit, v: -acc})
		default:
			out = append(out, relTerm{op: '+', lit: t.lit, v: acc})
		}
	}
	if len(out) == 0 {
		out = append(out, relTerm{op: kind, lit: typNumber, v: 1})
	}

	value := func(t relTerm) float64 {
		if t.lit != 0 {
			return f32(t.v)
		}
		return t.v
	}
	acc := value(out[0])
	if out[0].op == '-' {
		acc = -acc
	}
	for _, t := range out[1:] {
		x := value(t)
		switch t.op {
		case '+':
			acc = f32(acc + x)
		case '-':
			acc = f32(acc - x)
		default:
			acc = f32(acc * x)
		}
	}
	c := cval{num: acc, typ: typ, rel: true, chain: kind, terms: out}
	switch {
	case typ != typLength:
	case hasPct:
		c.num, c.pct, c.hasPct = 0, acc, true
	default:
		c.num, c.px = 0, acc
	}
	return c, true
}
