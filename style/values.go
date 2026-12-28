package style

import (
	"math"
	"slices"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// reader steps through a declaration's value tokens.
type reader struct {
	mem *pagemem.Memory
	t   []css.Token
	i   int
}

func (r *reader) skip() {
	for r.i < len(r.t) && r.t[r.i].Kind == css.Whitespace {
		r.i++
	}
}

func (r *reader) end() bool { return r.i >= len(r.t) || r.t[r.i].Kind == css.EOF }

// done reports whether only whitespace is left.
func (r *reader) done() bool {
	r.skip()
	return r.end()
}

func (r *reader) peek() *css.Token {
	r.skip()
	if r.end() {
		return nil
	}
	return &r.t[r.i]
}

func (r *reader) text(t *css.Token) []byte { return css.Text(r.mem, t) }

// ident consumes an identifier.
func (r *reader) ident() ([]byte, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Ident {
		return nil, false
	}
	r.i++
	return r.text(t), true
}

// keyword consumes the identifier kw (lower case) if it is next.
func (r *reader) keyword(kw string) bool {
	t := r.peek()
	if t == nil || t.Kind != css.Ident || !equalFold(r.text(t), kw) {
		return false
	}
	r.i++
	return true
}

func (r *reader) delim(c rune) bool {
	t := r.peek()
	if t == nil || t.Kind != css.Delim || rune(t.Ref) != c {
		return false
	}
	r.i++
	return true
}

func (r *reader) comma() bool {
	t := r.peek()
	if t == nil || t.Kind != css.Comma {
		return false
	}
	r.i++
	return true
}

// integer reads an integer.
func (r *reader) integer() (int, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Number || t.Flag&css.FlagInteger == 0 {
		return 0, false
	}
	r.i++
	return int(max(min(t.Num, 1<<31-1), -1<<31)), true
}

// function returns a reader over the arguments of the function token at the
// current position, and moves past its closing parenthesis.
func (r *reader) function() (name []byte, args reader, ok bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Function {
		return nil, reader{}, false
	}
	name = r.text(t)
	from := r.i + 1
	to := matching(r.t, r.i)
	r.i = min(to+1, len(r.t))
	return name, reader{mem: r.mem, t: r.t[from:to]}, true
}

// matching finds the token closing the block or function opened at i, or
// the end.
func matching(t []css.Token, i int) int {
	depth := 0
	for ; i < len(t); i++ {
		switch t[i].Kind {
		case css.Function, css.LParen, css.LBracket, css.LBrace:
			depth++
		case css.RParen, css.RBracket, css.RBrace:
			depth--
			if depth == 0 {
				return i
			}
		case css.EOF:
			return i
		}
	}
	return len(t)
}

// lengths resolves lengths for one element.
type lengths struct {
	// exact gets the last color function's channels unrounded, 0 to 255,
	// as Blink keeps them.
	exact exactColor
	// sink, if not nil, gets exact as a color is read.
	sink            *exactColor
	em, rem, vw, vh float32
	// zoom is the effective zoom absolute and viewport lengths are
	// multiplied by, 0 for 1; em, rem and the other font-relative units
	// are zoomed already.
	zoom        float32
	vertical    bool // vi and vb are the viewport's height and width
	cqw, cqh    float32
	cqUsed      *bool   // set when a container unit is read
	ex, ch, cap float32 // the font's, in ems; 0 for half an em
	ic          float32 // the font's, in ems; 0 for an em
	lh          float32 // the line height, px
	lhUsed      *bool   // set when lh is read
	root        rootUnits
	// stood and rootStood are set when the font-relative units of the
	// element's font or the root's are read, those of a generic family
	// standing in for its web font's.
	stood, rootStood *bool
	// prog lets min(), max() and clamp() of percentages and lengths, which
	// can't be resolved without layout, compile to a Calc program.
	prog bool
	// size is what the size keyword stands for, if sizeOK, inside the
	// calculation of a calc-size(), where percentages are invalid.
	size   cval
	sizeOK bool
	noPct  bool
	// scheme is the element's Style.Scheme, which system colors and
	// light-dark() follow, and page the root element's.
	scheme, page uint8
	// current is the color currentColor stands for inside color-mix(),
	// if hasCurrent.
	current    uint32
	hasCurrent bool
	// chans are the channels of a relative color's origin, which its
	// channels may name.
	chans *relChans
}

func (l *lengths) part(f float32) float64 {
	if f == 0 {
		f = 0.5
	}
	return float64(l.em * f)
}

// mark sets *b, if b is set.
func mark(b *bool) {
	if b != nil {
		*b = true
	}
}

func (l *lengths) icPx() float64 {
	if l.ic == 0 {
		return float64(l.em)
	}
	return float64(l.em * l.ic)
}

func (l *lengths) unit(u []byte) (float64, bool) {
	f, ok := l.unitRaw(u)
	if ok && l.zoom != 0 && l.zoom != 1 && !zoomedUnit(u) {
		f *= float64(l.zoom)
	}
	return f, ok
}

// zoomedUnit reports whether unit u is font-relative, its px zoomed with
// the font already.
func zoomedUnit(u []byte) bool {
	var b [8]byte
	if len(u) > len(b) {
		return false
	}
	switch string(lowerBytes(b[:], u)) {
	case "em", "rem", "ex", "ch", "cap", "ic", "rex", "rch", "rcap", "ric", "lh", "rlh":
		return true
	}
	return false
}

func (l *lengths) unitRaw(u []byte) (float64, bool) {
	var b [8]byte
	if len(u) > len(b) {
		return 0, false
	}
	switch string(lowerBytes(b[:], u)) {
	case "px":
		return 1, true
	case "em":
		return float64(l.em), true
	case "rem":
		return float64(l.rem), true
	case "ex":
		mark(l.stood)
		return l.part(l.ex), true
	case "ch":
		mark(l.stood)
		return l.part(l.ch), true
	case "cap":
		mark(l.stood)
		return l.part(l.cap), true
	case "ic":
		mark(l.stood)
		return l.icPx(), true
	case "rex":
		mark(l.rootStood)
		return float64(l.root.ex), true
	case "rch":
		mark(l.rootStood)
		return float64(l.root.ch), true
	case "rcap":
		mark(l.rootStood)
		return float64(l.root.cap), true
	case "ric":
		mark(l.rootStood)
		return float64(l.root.ic), true
	case "lh":
		mark(l.lhUsed)
		return float64(l.lh), true
	case "rlh":
		mark(l.rootStood)
		return float64(l.root.lh), true
	case "pt":
		return 4.0 / 3, true
	case "pc":
		return 16, true
	case "in":
		return 96, true
	case "cm":
		return 96 / 2.54, true
	case "mm":
		return 96 / 25.4, true
	case "q":
		return 96 / 101.6, true
	case "vi", "svi", "lvi", "dvi":
		if l.vertical {
			return float64(l.vh) / 100, true
		}
		return float64(l.vw) / 100, true
	case "vb", "svb", "lvb", "dvb":
		if l.vertical {
			return float64(l.vw) / 100, true
		}
		return float64(l.vh) / 100, true
	case "vw", "svw", "lvw", "dvw":
		return float64(l.vw) / 100, true
	case "vh", "svh", "lvh", "dvh":
		return float64(l.vh) / 100, true
	case "vmin", "svmin", "lvmin", "dvmin":
		return float64(min(l.vw, l.vh)) / 100, true
	case "vmax", "svmax", "lvmax", "dvmax":
		return float64(max(l.vw, l.vh)) / 100, true
	case "cqw", "cqi", "cqh", "cqb", "cqmin", "cqmax":
		if l.cqUsed != nil {
			*l.cqUsed = true
		}
	}
	switch string(lowerBytes(b[:], u)) {
	case "cqw", "cqi":
		return float64(l.cqw) / 100, true
	case "cqh", "cqb":
		return float64(l.cqh) / 100, true
	case "cqmin":
		return float64(min(l.cqw, l.cqh)) / 100, true
	case "cqmax":
		return float64(max(l.cqw, l.cqh)) / 100, true
	}
	return 0, false
}

func lowerBytes(buf, b []byte) []byte {
	n := copy(buf, b)
	for i := range buf[:n] {
		if c := buf[i]; c >= 'A' && c <= 'Z' {
			buf[i] = c + 'a' - 'A'
		}
	}
	return buf[:n]
}

// lenPct is a length, a percentage or a math function of both.
type lenPct struct {
	px, pct float32 // px plus pct percent
	has     bool    // a percentage went into it
	// prog is the Calc program a value that isn't linear in the percentage
	// base compiles to, if any; px is then its value for a zero base.
	prog []uint32
	// math is whether a math function gave it, which a property clamps
	// to its range instead of dropping it when it falls outside.
	math bool
}

// pure is whether v is a plain percentage.
func (v lenPct) pure() bool { return v.has && v.px == 0 && v.prog == nil }

// nonNegative is v for a property that takes no negative length or
// percentage: clamped to zero if a math function gave it, otherwise not
// ok if negative.
func (v lenPct) nonNegative() (lenPct, bool) {
	neg := !v.has && v.px < 0 || v.pure() && v.pct < 0
	if !neg {
		return v, true
	}
	if !v.math {
		return v, false
	}
	v.px, v.pct = max(v.px, 0), max(v.pct, 0)
	return v, true
}

// lengthPct reads a length, a percentage or a math function of both,
// compiled to a program if prog allows and it needs one.
func (l *lengths) lengthPct(r *reader, prog bool) (lenPct, bool) {
	if t := r.peek(); t != nil && t.Kind == css.Function {
		save := r.i
		l.prog = prog
		c, ok := l.math(r)
		l.prog = false
		if ok && c.typ == typLength {
			if v, ok := lenPctOf(c); ok {
				v.math = true
				return v, true
			}
		}
		r.i = save
		return lenPct{}, false
	}
	v, isPct, ok := l.length(r)
	if isPct {
		return lenPct{pct: v, has: true}, ok
	}
	return lenPct{px: v}, ok
}

// lenPctOf is length c as a lenPct, ok unless its program is too long.
func lenPctOf(c cval) (lenPct, bool) {
	switch {
	case c.prog == nil:
		return lenPct{px: clampF(c.px), pct: clampF(c.pct), has: c.hasPct}, true
	case len(c.prog) <= maxProg && progDepth(c.prog) <= maxStack:
		return lenPct{px: RunCalc(c.prog, 0), has: true, prog: c.prog}, true
	}
	return lenPct{}, false
}

// calcSize reads the arguments of a calc-size(). With a size keyword for
// basis, kw is that token and v the size the calculation gives, 100%
// standing for the basis's size; otherwise kw is nil and v the
// length-percentage it comes to.
func (l *lengths) calcSize(args *reader, depth int) (kw []css.Token, v cval, ok bool) {
	t := args.peek()
	if t == nil || depth > 4 {
		return nil, cval{}, false
	}
	sizeOK := true
	switch {
	case t.Kind == css.Ident && equalFold(args.text(t), "any"):
		args.i++
		sizeOK = false
	case t.Kind == css.Ident:
		kw = args.t[args.i : args.i+1]
		args.i++
		v = cval{pct: 100, typ: typLength, hasPct: true}
	case t.Kind == css.Function && equalFold(args.text(t), "calc-size"):
		_, inner, _ := args.function()
		if kw, v, ok = l.calcSize(&inner, depth+1); !ok || !inner.done() {
			return nil, cval{}, false
		}
	default:
		if v, ok = l.sum(args, 0); !ok || v.typ != typLength {
			return nil, cval{}, false
		}
	}
	if !args.comma() {
		return nil, cval{}, false
	}
	size, was, noPct := l.size, l.sizeOK, l.noPct
	l.size, l.sizeOK, l.noPct = v, sizeOK, true
	v, ok = l.sum(args, 0)
	l.size, l.sizeOK, l.noPct = size, was, noPct
	if !ok || v.typ != typLength || !args.done() {
		return nil, cval{}, false
	}
	return kw, v, true
}

// length reads a length or percentage: px, or the percentage's number with
// pct set. A unitless zero is a length.
func (l *lengths) length(r *reader) (v float32, pct, ok bool) {
	t := r.peek()
	if t == nil {
		return 0, false, false
	}
	switch t.Kind {
	case css.Number:
		if t.Num != 0 {
			return 0, false, false
		}
		r.i++
		return 0, false, true
	case css.Percentage:
		r.i++
		return float32(t.Num), true, true
	case css.Dimension:
		scale, ok := l.unit(r.text(t))
		if !ok {
			return 0, false, false
		}
		r.i++
		if scale == 1 {
			return float32(t.Num), false, true
		}
		return float32(t.Num) * float32(scale), false, true
	case css.Function:
		c, ok := l.math(r)
		if !ok || c.typ != typLength {
			return 0, false, false
		}
		switch {
		case c.pct == 0:
			return clampF(c.px), false, true
		case c.px == 0:
			return clampF(c.pct), true, true
		}
	}
	return 0, false, false
}

func clampF(f float64) float32 {
	return float32(max(-1e7, min(1e7, f)))
}

// integer reads an integer, or a math function resolving to a number,
// which Blink rounds to the nearest integer, halves up; calc reports the
// latter, which a property clamps to its range where it would drop an
// integer out of it.
func (l *lengths) integer(r *reader) (v float64, calc, ok bool) {
	t := r.peek()
	switch {
	case t == nil:
	case t.Kind == css.Number && t.Flag&css.FlagInteger != 0:
		r.i++
		return t.Num, false, true
	case t.Kind == css.Function:
		save := r.i
		if c, ok := l.math(r); ok && c.typ == typNumber {
			return math.Floor(c.num + 0.5), true, true
		}
		r.i = save
	}
	return 0, false, false
}

// number reads a number (or a math function resolving to one).
func (l *lengths) number(r *reader) (float64, bool) {
	t := r.peek()
	if t == nil {
		return 0, false
	}
	switch t.Kind {
	case css.Number:
		r.i++
		return t.Num, true
	case css.Function:
		c, ok := l.math(r)
		if ok && c.typ == typNumber {
			return c.num, true
		}
	}
	return 0, false
}

// numberPct reads a number or a percentage, as a fraction, or a math
// function resolving to either, as Blink's ConsumeNumberOrPercent does.
func (l *lengths) numberPct(r *reader) (float64, bool) {
	t := r.peek()
	switch {
	case t == nil:
	case t.Kind == css.Percentage:
		r.i++
		return t.Num / 100, true
	case t.Kind == css.Function:
		save := r.i
		c, ok := l.math(r)
		switch {
		case ok && c.typ == typNumber:
			return c.num, true
		case ok && c.typ == typLength && c.px == 0 && c.hasPct && c.prog == nil:
			return c.pct / 100, true
		}
		r.i = save
	default:
		return l.number(r)
	}
	return 0, false
}

// Math function value types.
const (
	typNumber = iota + 1
	typLength // px + pct%
	typAngle  // in degrees
)

type cval struct {
	num, px, pct float64
	typ          uint8
	hasPct       bool // a percentage went into it, even if pct came to 0
	// prog, if set, is the value as a Calc program instead of px + pct%.
	prog []uint32
	// rel is set if the value takes a relative color's channels, which
	// Blink evaluates in float when it uses the color; a sum or product
	// of them keeps in terms its terms as Blink simplifies them, for an
	// enclosing one to take in.
	rel   bool
	chain byte // '+' or '*', for terms of a sum or a product
	terms []relTerm
}

// math evaluates calc(), min(), max(), clamp() and the other math functions
// at the reader.
func (l *lengths) math(r *reader) (cval, bool) {
	save := r.i
	name, args, ok := r.function()
	if !ok {
		return cval{}, false
	}
	v, ok := l.mathFunc(name, &args, 0)
	if !ok {
		r.i = save
	}
	// A calculation that comes to NaN is 0, but for one Blink evaluates
	// late; one that comes to an infinity is as infinity stands for, but
	// in a relative color's channels, which take them to the largest
	// float.
	if !v.rel {
		v.num, v.px, v.pct = finite(v.num, l.chans == nil), finite(v.px, l.chans == nil), finite(v.pct, l.chans == nil)
	}
	return v, ok
}

func finite(v float64, inf bool) float64 {
	switch {
	case v != v:
		return 0
	case inf && math.IsInf(v, 0):
		return math.Copysign(1e30, v)
	}
	return v
}

const maxMathDepth = 32

func (l *lengths) mathFunc(name []byte, args *reader, depth int) (cval, bool) {
	if depth > maxMathDepth {
		return cval{}, false
	}
	var vs [8]cval
	list := func() (int, bool) { return l.mathArgs(args, depth, vs[:]) }
	switch {
	case equalFold(name, "calc"), equalFold(name, "-webkit-calc"):
		v, ok := l.sum(args, depth+1)
		return v, ok && args.done()
	case equalFold(name, "min"), equalFold(name, "max"):
		op := uint32(opMax)
		if equalFold(name, "min") {
			op = opMin
		}
		// The arguments fold as they come; those that can't be compared
		// without layout are kept for a program.
		var out cval
		var kept []cval
		rel := false
		for n := 0; ; n++ {
			v, ok := l.sum(args, depth+1)
			if !ok {
				return cval{}, false
			}
			rel = rel || v.rel
			switch {
			case kept != nil:
				kept = append(kept, v)
			case n == 0:
				out = v
			default:
				if c, ok := combine(out, v, op == opMin); ok {
					out = c
				} else if l.prog {
					kept = append(kept, out, v)
				} else {
					return cval{}, false
				}
			}
			if args.done() {
				break
			}
			if !args.comma() {
				return cval{}, false
			}
		}
		if kept != nil {
			return l.compile(op|uint32(len(kept))<<8, kept...)
		}
		return relResult(out, rel), true
	case equalFold(name, "clamp"):
		n, ok := list()
		if !ok || n != 3 {
			return cval{}, false
		}
		hi, ok1 := combine(vs[1], vs[2], true)
		out, ok2 := combine(vs[0], hi, false)
		if !ok1 || !ok2 {
			return l.compile(opClamp, vs[:3]...)
		}
		return relResult(out, vs[0].rel || vs[1].rel || vs[2].rel), true
	case equalFold(name, "abs"), equalFold(name, "sign"):
		n, ok := list()
		if !ok || n != 1 {
			return cval{}, false
		}
		v := vs[0]
		if v.prog != nil || v.typ == typLength && v.pct != 0 && v.px != 0 {
			return cval{}, false
		}
		x := v.num + v.px + v.pct
		if equalFold(name, "sign") {
			s := 0.0
			if x > 0 {
				s = 1
			} else if x < 0 {
				s = -1
			}
			return cval{num: s, typ: typNumber, rel: v.rel}, true
		}
		if x < 0 {
			v.num, v.px, v.pct = -v.num, -v.px, -v.pct
		}
		return relResult(v, v.rel), true
	}
	return l.moreMath(name, args, depth)
}

// combine picks the min (or max) of two values of the same type. Mixed
// percentages and lengths can't be compared without layout.
func combine(a, b cval, isMin bool) (cval, bool) {
	if a.typ != b.typ || a.prog != nil || b.prog != nil {
		return cval{}, false
	}
	key := func(v cval) (float64, bool) {
		switch {
		case v.typ != typLength:
			return v.num, true
		case v.pct == 0:
			return v.px, true
		case v.px == 0:
			return v.pct, true
		}
		return 0, false
	}
	ka, ok1 := key(a)
	kb, ok2 := key(b)
	if !ok1 || !ok2 || a.typ == typLength && (a.pct != 0) != (b.pct != 0) && (ka != 0 && kb != 0) {
		return cval{}, false
	}
	if (ka < kb) == isMin {
		return a, true
	}
	return b, true
}

func (l *lengths) sum(r *reader, depth int) (cval, bool) {
	v, ok := l.product(r, depth)
	if !ok {
		return v, false
	}
	var rel []relItem
	for {
		save := r.i
		ws := r.i < len(r.t) && r.t[r.i].Kind == css.Whitespace
		t := r.peek()
		if t == nil || t.Kind != css.Delim || t.Ref != '+' && t.Ref != '-' || !ws {
			r.i = save
			if rel != nil {
				return relChain('+', rel, v.typ)
			}
			return v, true
		}
		sub := t.Ref == '-'
		r.i++
		if r.i >= len(r.t) || r.t[r.i].Kind != css.Whitespace {
			return v, false
		}
		w, ok := l.product(r, depth)
		if !ok || w.typ != v.typ {
			return v, false
		}
		if rel != nil || v.rel || w.rel {
			if rel == nil {
				rel = []relItem{{'+', v}}
			}
			op := byte('+')
			if sub {
				op = '-'
			}
			rel = append(rel, relItem{op, w})
			continue
		}
		if v.prog != nil || w.prog != nil {
			op := uint32(opAdd)
			if sub {
				op = opSub
			}
			if v, ok = l.compile(op, v, w); !ok {
				return v, false
			}
			continue
		}
		if sub {
			v.num, v.px, v.pct = v.num-w.num, v.px-w.px, v.pct-w.pct
		} else {
			v.num, v.px, v.pct = v.num+w.num, v.px+w.px, v.pct+w.pct
		}
		v.hasPct = v.hasPct || w.hasPct
	}
}

func (l *lengths) product(r *reader, depth int) (cval, bool) {
	v, ok := l.term(r, depth)
	if !ok {
		return v, false
	}
	var rel []relItem
	for {
		save := r.i
		t := r.peek()
		if t == nil || t.Kind != css.Delim || t.Ref != '*' && t.Ref != '/' {
			r.i = save
			if rel != nil {
				return relChain('*', rel, v.typ)
			}
			return v, true
		}
		div := t.Ref == '/'
		r.i++
		w, ok := l.term(r, depth)
		if !ok {
			return v, false
		}
		if rel != nil || v.rel || w.rel {
			if div && w.typ != typNumber && w.typ != v.typ || !div && v.typ != typNumber && w.typ != typNumber {
				return v, false
			}
			if rel == nil {
				rel = []relItem{{'*', v}}
			}
			op := byte('*')
			if div {
				op = '/'
			}
			rel = append(rel, relItem{op, w})
			switch {
			case div && w.typ != typNumber:
				v.typ = typNumber
			case v.typ == typNumber:
				v.typ = w.typ
			}
			continue
		}
		if div && w.typ != typNumber {
			// A ratio of two values of a type is a number.
			q, ok := ratio(v, w)
			if !ok {
				return v, false
			}
			v = cval{num: q, typ: typNumber}
			continue
		}
		if v.typ == typNumber && w.prog != nil {
			v, w = w, v
		}
		if v.prog != nil {
			if w.typ != typNumber {
				return v, false
			}
			k := w.num
			if div {
				k = 1 / k
			}
			v.prog = append(slices.Clip(v.prog), opScale, math.Float32bits(clampF(k)))
			continue
		}
		switch {
		case div:
			v.num, v.px, v.pct = v.num/w.num, v.px/w.num, v.pct/w.num
		case w.typ == typNumber:
			v.num, v.px, v.pct = v.num*w.num, v.px*w.num, v.pct*w.num
		case v.typ == typNumber:
			w.num, w.px, w.pct = w.num*v.num, w.px*v.num, w.pct*v.num
			v = w
		default:
			return v, false
		}
	}
}

func (l *lengths) term(r *reader, depth int) (cval, bool) {
	t := r.peek()
	if t == nil {
		return cval{}, false
	}
	switch t.Kind {
	case css.Number:
		r.i++
		return cval{num: t.Num, typ: typNumber}, true
	case css.Percentage:
		if l.noPct {
			return cval{}, false
		}
		r.i++
		return cval{pct: t.Num, typ: typLength, hasPct: true}, true
	case css.Dimension:
		u := r.text(t)
		if a, ok := angle(u); ok {
			r.i++
			return cval{num: t.Num * a, typ: typAngle}, true
		}
		scale, ok := l.unit(u)
		if !ok {
			return cval{}, false
		}
		r.i++
		return cval{px: t.Num * scale, typ: typLength}, true
	case css.LParen:
		end := matching(r.t, r.i)
		inner := reader{mem: r.mem, t: r.t[r.i+1 : end]}
		r.i = min(end+1, len(r.t))
		v, ok := l.sum(&inner, depth+1)
		return v, ok && inner.done()
	case css.Function:
		name, args, _ := r.function()
		return l.mathFunc(name, &args, depth+1)
	case css.Ident:
		name := r.text(t)
		r.i++
		if v, ok := l.chans.named(name); ok {
			return cval{num: float64(v), typ: typNumber, rel: true}, true
		}
		switch {
		case equalFold(name, "pi"):
			return cval{num: math.Pi, typ: typNumber}, true
		case equalFold(name, "e"):
			return cval{num: math.E, typ: typNumber}, true
		case equalFold(name, "infinity"):
			if l.chans != nil {
				return cval{num: math.Inf(1), typ: typNumber}, true
			}
			return cval{num: 1e30, typ: typNumber}, true
		case equalFold(name, "-infinity"):
			if l.chans != nil {
				return cval{num: math.Inf(-1), typ: typNumber}, true
			}
			return cval{num: -1e30, typ: typNumber}, true
		case l.chans != nil && equalFold(name, "nan"):
			return cval{num: math.NaN(), typ: typNumber}, true
		case l.sizeOK && equalFold(name, "size"):
			return l.size, true
		}
	}
	return cval{}, false
}

// angle is the number of degrees in one unit u.
func angle(u []byte) (float64, bool) {
	switch {
	case equalFold(u, "deg"):
		return 1, true
	case equalFold(u, "rad"):
		return 180 / math.Pi, true
	case equalFold(u, "grad"):
		return 0.9, true
	case equalFold(u, "turn"):
		return 360, true
	}
	return 0, false
}

func rgba(r, g, b uint32, a float64) uint32 {
	return b<<16 | g<<8 | r | uint32(float64(a*255)+0.5)<<24
}

// toByte rounds f on its own before adding a half, so that no fused
// multiply-add with a caller's product changes the byte between platforms.
func toByte(f float64) uint32 { return uint32(max(0, min(255, float64(f)+0.5))) }

type exactColor struct {
	v   [4]float64
	set bool
	// src, for a lab(), lch(), oklab(), oklch(), color() or color-mix()
	// color, is its space and parameters as Blink keeps them; its space
	// is 0 for others. none has a bit for each parameter that is none,
	// alpha's 8.
	src  srcColor
	none uint8
	// pol, for an hsl() or hwb() color, is its space and parameters as
	// Blink keeps them: its hue, then the others 0 to 1.
	pol srcColor
}

// keep records the channels r, g and b, 0 to 255, and alpha a, 0 to 1, of
// a color function, if asked to.
func (l *lengths) keep(r, g, b, a float64) {
	l.exact.v = [4]float64{max(0, min(255, r)), max(0, min(255, g)), max(0, min(255, b)), a * 255}
	l.exact.set = true
}

// color reads a color. current is set for currentColor.
func (l *lengths) color(r *reader) (c uint32, current, ok bool) {
	l.exact = exactColor{}
	c, current, ok = l.readColor(r)
	if l.sink != nil {
		*l.sink = l.exact
		if !ok || current {
			*l.sink = exactColor{}
		}
	}
	return c, current, ok
}

func (l *lengths) readColor(r *reader) (c uint32, current, ok bool) {
	t := r.peek()
	if t == nil {
		return 0, false, false
	}
	switch t.Kind {
	case css.Ident:
		name := r.text(t)
		var lb [32]byte
		if len(name) > len(lb) {
			return 0, false, false
		}
		k := string(lowerBytes(lb[:], name))
		r.i++
		switch k {
		case "transparent":
			return 0, false, true
		case "currentcolor":
			return 0, true, true
		}
		if c, ok := namedColors[k]; ok {
			return rgb(c>>16, c>>8&0xff, c&0xff), false, true
		}
		if c, ok := l.systemColor(k); ok {
			return rgb(c>>16, c>>8&0xff, c&0xff), false, true
		}
		r.i--
		return 0, false, false
	case css.Hash:
		h := r.text(t)
		var n uint64
		for _, ch := range h {
			v, ok := hexVal(ch)
			if !ok {
				return 0, false, false
			}
			n = n<<4 | uint64(v)
		}
		r.i++
		switch len(h) {
		case 3:
			return rgb(uint32(n>>8&0xf)*17, uint32(n>>4&0xf)*17, uint32(n&0xf)*17), false, true
		case 4:
			return rgb(uint32(n>>12&0xf)*17, uint32(n>>8&0xf)*17, uint32(n>>4&0xf)*17)&0xffffff | uint32(n&0xf)*17<<24, false, true
		case 6:
			return rgb(uint32(n>>16), uint32(n>>8&0xff), uint32(n&0xff)), false, true
		case 8:
			return rgb(uint32(n>>24), uint32(n>>16&0xff), uint32(n>>8&0xff))&0xffffff | uint32(n&0xff)<<24, false, true
		}
		r.i--
		return 0, false, false
	case css.Function:
		save := r.i
		name, args, _ := r.function()
		c, current, ok := l.colorFunc(name, &args)
		if !ok {
			r.i = save
		}
		return c, current, ok
	}
	return 0, false, false
}

// Color function argument kinds.
const (
	argNumber = iota + 1
	argPercent
	argAngle
	argNone
)

type colorArg struct {
	v    float64
	kind uint8
}

// colorArgs reads three channels and an optional alpha, in the legacy comma
// syntax or the modern space and slash syntax.
func (l *lengths) colorArgs(r *reader) (ch [4]colorArg, legacy, ok bool) {
	ch[3] = colorArg{v: 1, kind: argNumber}
	one := func() (colorArg, bool) {
		t := r.peek()
		if t == nil {
			return colorArg{}, false
		}
		switch t.Kind {
		case css.Number:
			r.i++
			return colorArg{v: t.Num, kind: argNumber}, true
		case css.Percentage:
			r.i++
			return colorArg{v: t.Num, kind: argPercent}, true
		case css.Dimension:
			if a, ok := angle(r.text(t)); ok {
				r.i++
				return colorArg{v: t.Num * a, kind: argAngle}, true
			}
		case css.Ident:
			if equalFold(r.text(t), "none") {
				r.i++
				return colorArg{kind: argNone}, true
			}
		case css.Function:
			c, ok := l.math(r)
			if !ok {
				return colorArg{}, false
			}
			switch {
			case c.typ == typNumber:
				return colorArg{v: c.num, kind: argNumber}, true
			case c.typ == typAngle:
				return colorArg{v: c.num, kind: argAngle}, true
			case c.typ == typLength && c.px == 0:
				return colorArg{v: c.pct, kind: argPercent}, true
			}
		}
		return colorArg{}, false
	}
	var a colorArg
	if a, ok = one(); !ok {
		return ch, false, false
	}
	ch[0] = a
	legacy = r.comma()
	for i := 1; i < 3; i++ {
		if i == 2 && legacy && !r.comma() {
			return ch, false, false
		}
		if ch[i], ok = one(); !ok {
			return ch, false, false
		}
	}
	if legacy {
		if r.comma() {
			if ch[3], ok = one(); !ok {
				return ch, false, false
			}
		}
	} else if r.delim('/') {
		if ch[3], ok = one(); !ok {
			return ch, false, false
		}
	}
	if !r.done() {
		return ch, false, false
	}
	if legacy {
		for _, c := range ch {
			if c.kind == argNone {
				return ch, false, false
			}
		}
	}
	return ch, legacy, true
}

// noneBits has a bit for each of channels ch that is none, alpha's 8.
func noneBits(ch [4]colorArg) uint8 {
	var none uint8
	for i, c := range ch {
		if c.kind == argNone {
			none |= 1 << i
		}
	}
	return none
}

func alpha(a colorArg) float64 {
	v := a.v
	if a.kind == argPercent {
		v /= 100
	}
	if a.kind == argNone {
		v = 0
	}
	return max(0, min(1, v))
}

func (l *lengths) colorFunc(name []byte, r *reader) (uint32, bool, bool) {
	if sp, fn := relSpace(name); fn && r.keyword("from") {
		return l.relativeColor(sp, r)
	}
	switch {
	case equalFold(name, "rgb"), equalFold(name, "rgba"):
		ch, legacy, ok := l.colorArgs(r)
		if !ok {
			return 0, false, false
		}
		var v [3]uint32
		var f [3]float64
		pct := ch[0].kind == argPercent
		for i := range 3 {
			c := ch[i]
			if c.kind == argAngle || legacy && (c.kind == argPercent) != pct {
				return 0, false, false
			}
			switch c.kind {
			case argPercent:
				f[i] = c.v * 255 / 100
			case argNumber:
				f[i] = c.v
			}
			v[i] = toByte(f[i])
		}
		// Blink keeps the channels as given, and the alpha in 8 bits.
		a := alpha(ch[3])
		l.keep(f[0], f[1], f[2], math.Round(a*255)/255)
		l.exact.none = noneBits(ch)
		return rgba(v[0], v[1], v[2], a), false, true
	case equalFold(name, "hsl"), equalFold(name, "hsla"), equalFold(name, "hwb"):
		ch, legacy, ok := l.colorArgs(r)
		isHWB := equalFold(name, "hwb")
		if !ok || legacy && isHWB || ch[0].kind == argPercent {
			return 0, false, false
		}
		if legacy && (ch[1].kind != argPercent || ch[2].kind != argPercent) {
			return 0, false, false
		}
		h := ch[0].v
		s, li := ch[1].v/100, ch[2].v/100
		var rr, gg, bb float64
		if isHWB {
			rr, gg, bb = hwbToRGB(h, s, li)
		} else {
			rr, gg, bb = hslToRGB(h, max(0, s), li)
		}
		l.keep(rr*255, gg*255, bb*255, alpha(ch[3]))
		l.exact.pol = polarColor(isHWB, legacy, h, s, li)
		l.exact.none = noneBits(ch)
		return rgba(toByte(float64(rr*255)), toByte(float64(gg*255)), toByte(float64(bb*255)), alpha(ch[3])), false, true
	case equalFold(name, "lab"), equalFold(name, "lch"), equalFold(name, "oklab"), equalFold(name, "oklch"):
		ch, legacy, ok := l.colorArgs(r)
		if !ok || legacy {
			return 0, false, false
		}
		isOK := equalFold(name, "oklab") || equalFold(name, "oklch")
		polar := equalFold(name, "lch") || equalFold(name, "oklch")
		pctScale := [3]float64{100, 125, 125}
		switch {
		case isOK && polar:
			pctScale = [3]float64{1, 0.4, 0}
		case isOK:
			pctScale = [3]float64{1, 0.4, 0.4}
		case polar:
			pctScale = [3]float64{100, 150, 0}
		}
		var v [3]float64
		var none uint8
		for i := range 3 {
			switch ch[i].kind {
			case argPercent:
				v[i] = ch[i].v / 100 * pctScale[i]
			case argNumber, argAngle:
				v[i] = ch[i].v
			case argNone:
				none |= 1 << i
			}
		}
		if ch[3].kind == argNone {
			none |= 8
		}
		// As Blink parses them: lightness from 0 to 100, or 1 in Oklab,
		// chroma not below 0 and the hue in [0, 360).
		v[0] = max(0, min(v[0], pctScale[0]))
		if polar {
			v[1] = max(v[1], 0)
			v[2] = float64(unitDegrees(float32(v[2])))
		}
		sp := uint8(SpaceLab)
		switch {
		case isOK && polar:
			sp = SpaceOklch
		case isOK:
			sp = SpaceOklab
		case polar:
			sp = SpaceLch
		}
		l.exact.src, l.exact.none = srcColor{sp, vec3{float32(v[0]), float32(v[1]), float32(v[2])}}, none
		L, a, b := v[0], v[1], v[2]
		if polar {
			hr := v[2] * math.Pi / 180
			a, b = v[1]*math.Cos(hr), v[1]*math.Sin(hr)
		}
		var rr, gg, bb float64
		if isOK {
			rr, gg, bb = oklabToSRGB(L, a, b)
		} else {
			rr, gg, bb = labToSRGB(L, a, b)
		}
		l.keep(rr*255, gg*255, bb*255, alpha(ch[3]))
		return rgba(toByte(float64(rr*255)), toByte(float64(gg*255)), toByte(float64(bb*255)), alpha(ch[3])), false, true
	case equalFold(name, "color"):
		return l.colorSpaceFunc(r)
	case equalFold(name, "color-mix"):
		c, ok := l.colorMix(r)
		return c, false, ok
	case equalFold(name, "light-dark"):
		c, current, ok := l.color(r)
		ex := l.exact
		if !ok || !r.comma() {
			return 0, false, false
		}
		d, dcurrent, ok := l.color(r)
		if !ok || !r.done() {
			return 0, false, false
		}
		if l.scheme == SchemeDark {
			return d, dcurrent, true
		}
		l.exact = ex
		return c, current, true
	}
	return 0, false, false
}

// colorSpaceFunc reads the arguments of color(): a predefined color space
// and its three parameters, numbers or percentages of 1, unclamped, as
// Blink keeps them.
func (l *lengths) colorSpaceFunc(r *reader) (uint32, bool, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Ident {
		return 0, false, false
	}
	sp := uint8(spaceModernSRGB)
	if name := r.text(t); !equalFold(name, "srgb") {
		if sp = rgbSpaceNamed(name); sp == 0 {
			return 0, false, false
		}
	}
	r.i++
	ch, legacy, ok := l.colorArgs(r)
	if !ok || legacy {
		return 0, false, false
	}
	var p vec3
	var none uint8
	for i := range 3 {
		switch ch[i].kind {
		case argPercent:
			p[i] = float32(ch[i].v / 100)
		case argNumber:
			p[i] = float32(ch[i].v)
		case argNone:
			none |= 1 << i
		default:
			return 0, false, false
		}
	}
	if ch[3].kind == argNone {
		none |= 8
	}
	src := srcColor{sp, p}
	l.exact.src, l.exact.none = src, none
	c := src.toSRGB()
	a := alpha(ch[3])
	l.keep(float64(c[0])*255, float64(c[1])*255, float64(c[2])*255, a)
	return rgba(toByte(float64(c[0])*255), toByte(float64(c[1])*255), toByte(float64(c[2])*255), a), false, true
}

func hslToRGB(h, s, l float64) (float64, float64, float64) {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	f := func(n float64) float64 {
		k := math.Mod(n+h/30, 12)
		a := s * min(l, 1-l)
		return l - float64(a*max(-1, min(k-3, 9-k, 1)))
	}
	return f(0), f(8), f(4)
}

func hwbToRGB(h, w, b float64) (float64, float64, float64) {
	if w+b >= 1 {
		g := w / (w + b)
		return g, g, g
	}
	r, g, bl := hslToRGB(h, 1, 0.5)
	k := 1 - w - b
	return float64(r*k) + w, float64(g*k) + w, float64(bl*k) + w
}

func gammaEncode(c float64) float64 {
	if math.Abs(c) > 0.0031308 {
		s := 1.0
		if c < 0 {
			s, c = -1, -c
		}
		return s * (float64(1.055*math.Pow(c, 1/2.4)) - 0.055)
	}
	return 12.92 * c
}

// linearToSRGB encodes linear r, g and b in sRGB, unclamped.
func linearToSRGB(r, g, b float64) (float64, float64, float64) {
	return gammaEncode(r), gammaEncode(g), gammaEncode(b)
}

func oklabToSRGB(L, a, b float64) (float64, float64, float64) {
	l := L + float64(0.3963377774*a) + float64(0.2158037573*b)
	m := L - float64(0.1055613458*a) - float64(0.0638541728*b)
	s := L - float64(0.0894841775*a) - float64(1.2914855480*b)
	l, m, s = l*l*l, m*m*m, s*s*s
	return linearToSRGB(
		float64(4.0767416621*l)-float64(3.3077115913*m)+float64(0.2309699292*s),
		float64(-1.2684380046*l)+float64(2.6097574011*m)-float64(0.3413193965*s),
		float64(-0.0041960863*l)-float64(0.7034186147*m)+float64(1.7076147010*s))
}

func labToSRGB(L, a, b float64) (float64, float64, float64) {
	const kappa, eps = 24389.0 / 27, 216.0 / 24389
	fy := (L + 16) / 116
	fx, fz := fy+a/500, fy-b/200
	inv := func(f float64) float64 {
		if f3 := f * f * f; f3 > eps {
			return f3
		}
		return (float64(116*f) - 16) / kappa
	}
	x, y, z := inv(fx)*0.3457/0.3585, 0.0, inv(fz)*(1-0.3457-0.3585)/0.3585
	if L > kappa*eps {
		y = fy * fy * fy
	} else {
		y = L / kappa
	}
	// D50 to D65 (Bradford), then XYZ to linear sRGB.
	x, y, z = float64(0.9554734527042182*x)-float64(0.023098536874261423*y)+float64(0.0632593086610217*z),
		float64(-0.028369706963208136*x)+float64(1.0099954580106629*y)+float64(0.021041398966943008*z),
		float64(0.012314001688319899*x)-float64(0.020507696433477912*y)+float64(1.3303659366080753*z)
	return linearToSRGB(
		float64(3.2409699419045226*x)-float64(1.537383177570094*y)-float64(0.4986107602930034*z),
		float64(-0.9692436362808796*x)+float64(1.8759675015077202*y)+float64(0.04155505740717559*z),
		float64(0.05563007969699366*x)-float64(0.20397695888897652*y)+float64(1.0569715142428786*z))
}

// systemColors are the system colors, light and dark, as Chrome 145
// resolves them. The deprecated ones are aliases (see systemAliases).
var systemColors = map[string][2]uint32{
	"canvas": {0xffffff, 0x121212}, "canvastext": {0x000000, 0xffffff},
	"linktext": {0x0000ee, 0x9e9eff}, "visitedtext": {0x551a8b, 0xd0adf0},
	"activetext": {0xff0000, 0xff0000}, "buttonface": {0xefefef, 0x6b6b6b},
	"buttontext": {0x000000, 0xffffff}, "buttonborder": {0x000000, 0xffffff},
	"field": {0xffffff, 0x3b3b3b}, "fieldtext": {0x000000, 0xffffff},
	"highlight": {0x3367d1, 0x0337a1}, "highlighttext": {0xffffff, 0xffffff},
	"selecteditem": {0x1967d2, 0x99c8ff}, "selecteditemtext": {0xffffff, 0x3b3b3b},
	"mark": {0xffff00, 0xffff00}, "marktext": {0x000000, 0x000000},
	"graytext": {0x808080, 0x808080}, "-webkit-focus-ring-color": {0x101010, 0x101010},
}

// canvasText is CanvasText, light and dark, the root element's initial
// color.
var canvasText = [2]uint32{0xff000000, 0xffffffff}

// systemAliases maps the deprecated system colors to the ones Chrome
// draws them as.
var systemAliases = map[string]string{
	"activeborder": "buttonborder", "activecaption": "canvastext", "appworkspace": "canvas",
	"background": "canvas", "buttonhighlight": "buttonface", "buttonshadow": "buttonface",
	"captiontext": "canvastext", "inactiveborder": "buttonborder", "inactivecaption": "canvas",
	"inactivecaptiontext": "graytext", "infobackground": "canvas", "infotext": "canvastext",
	"menu": "canvas", "menutext": "canvastext", "scrollbar": "canvas",
	"threeddarkshadow": "buttonborder", "threedface": "buttonface", "threedhighlight": "buttonborder",
	"threedlightshadow": "buttonborder", "threedshadow": "buttonborder", "window": "canvas",
	"windowframe": "buttonborder", "windowtext": "canvastext",
}

// systemColor is system color k (lower case) in l's color scheme; the
// highlight colors take the page's.
func (l *lengths) systemColor(k string) (uint32, bool) {
	if a, ok := systemAliases[k]; ok {
		k = a
	}
	c, ok := systemColors[k]
	if !ok {
		return 0, false
	}
	sc := l.scheme
	if k == "highlight" || k == "highlighttext" {
		sc = l.page
	}
	return c[min(sc, 1)], true
}

// colorScheme reads color-scheme, normal or the schemes an element
// supports, of which Chrome takes light when it is one, else dark. It
// appends to b the keywords as Chrome serializes them, nothing for
// normal: light and dark in lower case, other names as written, only
// last.
func colorScheme(r *reader, b []byte) (uint8, []byte, bool) {
	light, dark, only, n := false, false, false, 0
	for ; !r.done(); r.i++ {
		t := r.peek()
		if t.Kind != css.Ident {
			return 0, nil, false
		}
		w := r.text(t)
		switch {
		case equalFold(w, "normal"):
			r.i++
			return SchemeLight, b, n == 0 && !only && r.done()
		case equalFold(w, "only"):
			if only || n > 0 && !r.done1() {
				return 0, nil, false
			}
			only = true
			continue
		case equalFold(w, "default"), equalFold(w, "inherit"), equalFold(w, "initial"), equalFold(w, "unset"),
			equalFold(w, "revert"), equalFold(w, "revert-layer"):
			return 0, nil, false
		}
		if n > 0 {
			b = append(b, ' ')
		}
		switch {
		case equalFold(w, "light"):
			light = true
			b = append(b, "light"...)
		case equalFold(w, "dark"):
			dark = true
			b = append(b, "dark"...)
		default:
			b = append(b, w...)
		}
		n++
	}
	if n == 0 {
		return 0, nil, false
	}
	if only {
		b = append(b, " only"...)
	}
	if dark && !light {
		return SchemeDark, b, true
	}
	return SchemeLight, b, true
}

// polarColor is an hsl() color, or an hwb() one if hwb, as Blink keeps it:
// its hue wrapped, its other parameters 0 to 1, clamped to that if legacy
// and otherwise kept from going under 0.
func polarColor(hwb, legacy bool, h, a, b float64) srcColor {
	if math.IsInf(h, 0) || math.IsNaN(h) {
		h = 0
	}
	h = math.Mod(math.Mod(h, 360)+360, 360)
	if legacy {
		a, b = min(max(a, 0), 1), min(max(b, 0), 1)
	} else {
		a, b = max(a, 0), max(b, 0)
	}
	sp := uint8(SpaceHSL)
	if hwb {
		sp = SpaceHWB
	}
	return srcColor{sp, vec3{float32(h), float32(a), float32(b)}}
}

// ratio is v / w, of a type other than a number, if known without layout.
func ratio(v, w cval) (float64, bool) {
	switch {
	case v.typ != w.typ || v.prog != nil || w.prog != nil:
		return 0, false
	case v.typ == typAngle:
		return v.num / w.num, true
	case v.pct == 0 && !v.hasPct && w.pct == 0 && !w.hasPct:
		return v.px / w.px, true
	case v.px == 0 && w.px == 0:
		return v.pct / w.pct, true
	}
	return 0, false
}
