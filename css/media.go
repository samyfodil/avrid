package css

import "github.com/samyfodil/avrid/pagemem"

// Media is what media queries are evaluated against: a screen of the
// viewport's size with a fine pointer that can hover, in light mode or,
// if Dark, in dark mode.
type Media struct {
	Width, Height float64
	// DeviceWidth and DeviceHeight are the screen's size, which the
	// device-* features query; 0 takes the viewport's.
	DeviceWidth, DeviceHeight float64
	Dark                      bool
	// container, if set, makes this the size of a query container of
	// that type (ContainerInlineSize or ContainerSize), queried by an
	// @container condition.
	container uint8
}

// Query container types.
const (
	ContainerInlineSize = 1
	ContainerSize       = 2
)

// MatchContainer evaluates container rule i's condition for a query
// container of type typ whose content box is w by h.
func (s *Sheet) MatchContainer(i uint32, typ uint8, w, h float64) bool {
	ct := s.Containers.At(int(i))
	t := s.Tokens(ct.Cond)
	p := parser{t: t, mem: s.Mem, end: len(t)}
	md := Media{Width: w, Height: h, container: typ}
	v, ok := md.condition(&p, true)
	return ok && v == mqTrue
}

// Three-valued logic for media conditions.
const (
	mqFalse = iota
	mqTrue
	mqUnknown
)

func mqNot(v int) int {
	if v == mqUnknown {
		return v
	}
	return 1 - v
}

// MatchMedia evaluates the media query list in tokens [from, to) of t. An
// empty list matches.
func (md *Media) MatchMedia(mem *pagemem.Memory, t []Token, from, to int) bool {
	p := parser{t: t, mem: mem, i: from, end: to}
	return md.matchMedia(&p)
}

// matchMedia evaluates the media query list p reads.
func (md *Media) matchMedia(p *parser) bool {
	p.skipWS()
	if p.peek() == EOF {
		return true
	}
	for {
		start := p.i
		for p.peek() != EOF && p.peek() != Comma {
			p.component()
		}
		q := p.sub(start, p.i)
		if md.query(&q) == mqTrue {
			return true
		}
		if p.peek() != Comma {
			return false
		}
		p.i++
	}
}

// MatchMediaText evaluates a media attribute's value: n bytes at src in a's
// memory, tokenized into scratch.
func (md *Media) MatchMediaText(a *pagemem.Arena, src pagemem.Ref, n uint32) bool {
	toks := pagemem.NewVec[Token](a, 16)
	Tokenize(a, src, n, &toks)
	p := parser{t: toks.Slice(), mem: a.Memory(), end: toks.Len() - 1, ends: blockEnds(a, toks.Slice())}
	return md.matchMedia(&p)
}

func (p *parser) ident(i int) []byte {
	if p.kind(i) != Ident {
		return nil
	}
	return Text(p.mem, &p.t[i])
}

func (md *Media) query(p *parser) int {
	p.skipWS()
	save := p.i
	if p.peek() == Ident {
		w := p.ident(p.i)
		negate := false
		switch {
		case equalFold(w, "not"):
			negate = true
			p.i++
			p.skipWS()
		case equalFold(w, "only"):
			p.i++
			p.skipWS()
		}
		if p.peek() == Ident {
			typ := p.ident(p.i)
			p.i++
			v := mqFalse
			switch {
			case equalFold(typ, "all"), equalFold(typ, "screen"):
				v = mqTrue
			case equalFold(typ, "not"), equalFold(typ, "and"), equalFold(typ, "or"),
				equalFold(typ, "only"), equalFold(typ, "layer"):
				return mqFalse
			}
			p.skipWS()
			if p.peek() != EOF {
				if !equalFold(p.ident(p.i), "and") {
					return mqFalse
				}
				p.i++
				p.skipWS()
				c, ok := md.condition(p, false)
				if !ok || p.peek() != EOF {
					return mqFalse
				}
				if v == mqTrue {
					v = c
				}
			}
			if v == mqUnknown {
				v = mqFalse
			}
			if negate {
				v = 1 - v
			}
			return v
		}
		p.i = save
	}
	v, ok := md.condition(p, true)
	if !ok || p.peek() != EOF {
		return mqFalse
	}
	if v == mqUnknown {
		return mqFalse
	}
	return v
}

// condition parses a media condition; withOr allows or-chains.
func (md *Media) condition(p *parser, withOr bool) (int, bool) {
	p.skipWS()
	if equalFold(p.ident(p.i), "not") {
		p.i++
		p.skipWS()
		v, ok := md.inParens(p)
		p.skipWS()
		return mqNot(v), ok
	}
	v, ok := md.inParens(p)
	if !ok {
		return 0, false
	}
	p.skipWS()
	op := []byte(nil)
	for p.peek() == Ident {
		w := p.ident(p.i)
		if op == nil {
			if !equalFold(w, "and") && !(withOr && equalFold(w, "or")) {
				return 0, false
			}
			op = w
		} else if !equalFoldBytes(w, op) {
			return 0, false
		}
		p.i++
		p.skipWS()
		r, ok := md.inParens(p)
		if !ok {
			return 0, false
		}
		if equalFold(op, "and") {
			v = and3(v, r)
		} else {
			v = or3(v, r)
		}
		p.skipWS()
	}
	return v, true
}

func and3(a, b int) int {
	if a == mqFalse || b == mqFalse {
		return mqFalse
	}
	if a == mqUnknown || b == mqUnknown {
		return mqUnknown
	}
	return mqTrue
}

func or3(a, b int) int {
	if a == mqTrue || b == mqTrue {
		return mqTrue
	}
	if a == mqUnknown || b == mqUnknown {
		return mqUnknown
	}
	return mqFalse
}

func (md *Media) inParens(p *parser) (int, bool) {
	switch p.peek() {
	case Function:
		p.component()
		return mqUnknown, true
	case LParen:
	default:
		return 0, false
	}
	from := p.i + 1
	p.component()
	to := p.i
	if p.kind(to-1) == RParen && to-1 >= from {
		to--
	}
	q := p.sub(from, to)
	q.skipWS()
	if k := q.peek(); k == LParen || k == Function || equalFold(q.ident(q.i), "not") {
		v, ok := md.condition(&q, true)
		if ok && q.peek() == EOF {
			return v, true
		}
		return mqUnknown, true
	}
	q.i = from
	if v, ok := md.feature(&q); ok {
		return v, true
	}
	return mqUnknown, true
}

// mval is a media feature value: a number (lengths in px), an identifier or
// a ratio.
type mval struct {
	num   float64
	ident []byte
	kind  uint8 // 0 none, 1 number, 2 length, 3 ident, 4 ratio, 5 resolution
}

func (md *Media) value(p *parser) (mval, bool) {
	p.skipWS()
	switch p.peek() {
	case Number:
		v := p.t[p.i].Num
		p.i++
		save := p.i
		p.skipWS()
		if p.peek() == Delim && p.t[p.i].Ref == '/' {
			p.i++
			p.skipWS()
			if p.peek() != Number {
				return mval{}, false
			}
			d := p.t[p.i].Num
			p.i++
			if d == 0 {
				return mval{num: 1e300, kind: 4}, true
			}
			return mval{num: v / d, kind: 4}, true
		}
		p.i = save
		return mval{num: v, kind: 1}, true
	case Dimension:
		t := &p.t[p.i]
		p.i++
		u := Text(p.mem, t)
		switch {
		case equalFold(u, "dppx"), equalFold(u, "x"):
			return mval{num: t.Num, kind: 5}, true
		case equalFold(u, "dpi"):
			return mval{num: t.Num / 96, kind: 5}, true
		case equalFold(u, "dpcm"):
			return mval{num: t.Num * 2.54 / 96, kind: 5}, true
		}
		if px, ok := md.length(t.Num, u); ok {
			return mval{num: px, kind: 2}, true
		}
		return mval{}, false
	case Ident:
		v := p.ident(p.i)
		p.i++
		return mval{ident: v, kind: 3}, true
	case Function:
		v, ok := md.math(p)
		if !ok {
			return mval{}, false
		}
		if v.length {
			return mval{num: v.n, kind: 2}, true
		}
		return mval{num: v.n, kind: 1}, true
	}
	return mval{}, false
}

// mathVal is a math function's value: a number, or a length in px.
type mathVal struct {
	n      float64
	length bool
}

// math evaluates the calc(), min(), max() or clamp() at p.i.
func (md *Media) math(p *parser) (mathVal, bool) {
	name := Text(p.mem, &p.t[p.i])
	from := p.i + 1
	p.component()
	end := p.i
	if p.t[end-1].Kind == RParen {
		end--
	}
	q := p.sub(from, end)
	var args [3]mathVal
	n := 0
	for {
		v, ok := md.sum(&q)
		if !ok || n == len(args) {
			return mathVal{}, false
		}
		if n > 0 && v.length != args[0].length {
			return mathVal{}, false
		}
		args[n] = v
		n++
		q.skipWS()
		if q.peek() == EOF {
			break
		}
		if q.peek() != Comma {
			return mathVal{}, false
		}
		q.i++
	}
	r := args[0]
	switch {
	case equalFold(name, "calc") && n == 1:
	case equalFold(name, "min"):
		for _, a := range args[1:n] {
			r.n = min(r.n, a.n)
		}
	case equalFold(name, "max"):
		for _, a := range args[1:n] {
			r.n = max(r.n, a.n)
		}
	case equalFold(name, "clamp") && n == 3:
		r.n = max(args[0].n, min(args[1].n, args[2].n))
	default:
		return mathVal{}, false
	}
	return r, true
}

// sum evaluates a calc sum: products joined by + and -.
func (md *Media) sum(p *parser) (mathVal, bool) {
	r, ok := md.product(p)
	for ok {
		p.skipWS()
		if p.peek() != Delim || p.t[p.i].Ref != '+' && p.t[p.i].Ref != '-' {
			break
		}
		neg := p.t[p.i].Ref == '-'
		p.i++
		var v mathVal
		if v, ok = md.product(p); !ok || v.length != r.length {
			return mathVal{}, false
		}
		if neg {
			v.n = -v.n
		}
		r.n += v.n
	}
	return r, ok
}

// product evaluates a calc product: values joined by * and /.
func (md *Media) product(p *parser) (mathVal, bool) {
	r, ok := md.calcValue(p)
	for ok {
		p.skipWS()
		if p.peek() != Delim || p.t[p.i].Ref != '*' && p.t[p.i].Ref != '/' {
			break
		}
		div := p.t[p.i].Ref == '/'
		p.i++
		var v mathVal
		if v, ok = md.calcValue(p); !ok {
			return mathVal{}, false
		}
		switch {
		case div && !v.length && v.n != 0:
			r.n /= v.n
		case !div && !(r.length && v.length):
			r.n *= v.n
			r.length = r.length || v.length
		default:
			return mathVal{}, false
		}
	}
	return r, ok
}

func (md *Media) calcValue(p *parser) (mathVal, bool) {
	p.skipWS()
	k := p.peek()
	if k == EOF {
		return mathVal{}, false
	}
	t := &p.t[p.i]
	switch k {
	case Number:
		p.i++
		return mathVal{n: t.Num}, true
	case Dimension:
		p.i++
		px, ok := md.length(t.Num, Text(p.mem, t))
		return mathVal{n: px, length: true}, ok
	case Function:
		return md.math(p)
	case LParen:
		from := p.i + 1
		p.component()
		end := p.i
		if p.t[end-1].Kind == RParen {
			end--
		}
		q := p.sub(from, end)
		v, ok := md.sum(&q)
		q.skipWS()
		return v, ok && q.peek() == EOF
	}
	return mathVal{}, false
}

func (md *Media) length(v float64, u []byte) (float64, bool) {
	switch {
	case equalFold(u, "px"):
		return v, true
	case equalFold(u, "em"), equalFold(u, "rem"):
		return v * 16, true
	case equalFold(u, "ex"), equalFold(u, "ch"):
		return v * 8, true
	case equalFold(u, "pt"):
		return v * 4 / 3, true
	case equalFold(u, "pc"):
		return v * 16, true
	case equalFold(u, "in"):
		return v * 96, true
	case equalFold(u, "cm"):
		return v * 96 / 2.54, true
	case equalFold(u, "mm"):
		return v * 96 / 25.4, true
	case equalFold(u, "q"):
		return v * 96 / 101.6, true
	case equalFold(u, "vw"):
		return v * md.Width / 100, true
	case equalFold(u, "vh"):
		return v * md.Height / 100, true
	case equalFold(u, "vmin"):
		return v * min(md.Width, md.Height) / 100, true
	case equalFold(u, "vmax"):
		return v * max(md.Width, md.Height) / 100, true
	}
	return 0, false
}

// Range comparison operators.
const (
	opEq = iota
	opLT
	opLE
	opGT
	opGE
)

func (p *parser) rangeOp() (int, bool) {
	p.skipWS()
	if p.peek() != Delim {
		return 0, false
	}
	c := p.t[p.i].Ref
	p.i++
	eq := p.peek() == Delim && p.t[p.i].Ref == '='
	switch c {
	case '=':
		return opEq, true
	case '<':
		if eq {
			p.i++
			return opLE, true
		}
		return opLT, true
	case '>':
		if eq {
			p.i++
			return opGE, true
		}
		return opGT, true
	}
	return 0, false
}

func flip(op int) int {
	switch op {
	case opLT:
		return opGT
	case opLE:
		return opGE
	case opGT:
		return opLT
	case opGE:
		return opLE
	}
	return op
}

func compare(a float64, op int, b float64) bool {
	switch op {
	case opLT:
		return a < b
	case opLE:
		return a <= b
	case opGT:
		return a > b
	case opGE:
		return a >= b
	}
	return a == b
}

func (md *Media) feature(p *parser) (int, bool) {
	p.skipWS()
	if p.peek() == Ident {
		name := p.ident(p.i)
		p.i++
		p.skipWS()
		switch p.peek() {
		case EOF:
			return md.boolean(name)
		case Colon:
			p.i++
			v, ok := md.value(p)
			p.skipWS()
			if !ok || p.peek() != EOF {
				return 0, false
			}
			prefix := opEq
			switch {
			case len(name) > 4 && equalFold(name[:4], "min-"):
				prefix, name = opGE, name[4:]
			case len(name) > 4 && equalFold(name[:4], "max-"):
				prefix, name = opLE, name[4:]
			case len(name) > 12 && equalFold(name[:12], "-webkit-min-"):
				prefix, name = opGE, append([]byte("-webkit-"), name[12:]...)
			case len(name) > 12 && equalFold(name[:12], "-webkit-max-"):
				prefix, name = opLE, append([]byte("-webkit-"), name[12:]...)
			}
			return md.compareFeature(name, prefix, v, prefix != opEq)
		}
		op, ok := p.rangeOp()
		if !ok {
			return 0, false
		}
		v, ok := md.value(p)
		p.skipWS()
		if !ok || p.peek() != EOF {
			return 0, false
		}
		return md.compareFeature(name, op, v, true)
	}
	// value op name [op value]
	v1, ok := md.value(p)
	if !ok {
		return 0, false
	}
	op1, ok := p.rangeOp()
	if !ok {
		return 0, false
	}
	p.skipWS()
	name := p.ident(p.i)
	if name == nil {
		return 0, false
	}
	p.i++
	r, ok := md.compareFeature(name, flip(op1), v1, true)
	if !ok {
		return 0, false
	}
	p.skipWS()
	if p.peek() == EOF {
		return r, true
	}
	op2, ok := p.rangeOp()
	if !ok || (op1 == opLT || op1 == opLE) != (op2 == opLT || op2 == opLE) || op1 == opEq || op2 == opEq {
		return 0, false
	}
	v2, ok := md.value(p)
	p.skipWS()
	if !ok || p.peek() != EOF {
		return 0, false
	}
	r2, ok := md.compareFeature(name, op2, v2, true)
	return and3(r, r2), ok
}

// discrete features and their values here.
var mediaKeywords = [...]struct{ name, value string }{
	{"orientation", ""}, {"prefers-color-scheme", "light"}, {"prefers-reduced-motion", "no-preference"},
	{"hover", "hover"}, {"any-hover", "hover"}, {"pointer", "fine"}, {"any-pointer", "fine"},
	{"scripting", "none"}, {"display-mode", "browser"}, {"prefers-contrast", "no-preference"},
	{"forced-colors", "none"}, {"update", "fast"}, {"color-gamut", "srgb"},
	{"dynamic-range", "standard"}, {"video-dynamic-range", "standard"},
	{"inverted-colors", "none"}, {"prefers-reduced-transparency", "no-preference"},
	{"prefers-reduced-data", "no-preference"}, {"overflow-block", "scroll"},
	{"overflow-inline", "scroll"},
}

func (md *Media) keyword(name []byte) (string, bool) {
	if md.container != 0 {
		if equalFold(name, "orientation") && md.container == ContainerSize {
			if md.Height >= md.Width {
				return "portrait", true
			}
			return "landscape", true
		}
		return "", false
	}
	for _, k := range mediaKeywords {
		if equalFold(name, k.name) {
			if k.name == "orientation" {
				if md.Height >= md.Width {
					return "portrait", true
				}
				return "landscape", true
			}
			if k.name == "prefers-color-scheme" && md.Dark {
				return "dark", true
			}
			return k.value, true
		}
	}
	return "", false
}

// numeric is a range feature's value and the kind of value it takes.
func (md *Media) numeric(name []byte) (float64, uint8, bool) {
	if md.container != 0 {
		block := md.container == ContainerSize
		switch {
		case equalFold(name, "width"), equalFold(name, "inline-size"):
			return md.Width, 2, true
		case (equalFold(name, "height") || equalFold(name, "block-size")) && block:
			return md.Height, 2, true
		case equalFold(name, "aspect-ratio") && block:
			return md.Width / md.Height, 4, true
		}
		return 0, 0, false
	}
	switch {
	case equalFold(name, "width"):
		return md.Width, 2, true
	case equalFold(name, "height"):
		return md.Height, 2, true
	case equalFold(name, "aspect-ratio"):
		return md.Width / max(md.Height, 1), 4, true
	case equalFold(name, "device-width"):
		w, _ := md.device()
		return w, 2, true
	case equalFold(name, "device-height"):
		_, h := md.device()
		return h, 2, true
	case equalFold(name, "device-aspect-ratio"):
		w, h := md.device()
		return w / max(h, 1), 4, true
	case equalFold(name, "color"):
		return 8, 1, true
	case equalFold(name, "color-index"), equalFold(name, "monochrome"), equalFold(name, "grid"):
		return 0, 1, true
	case equalFold(name, "resolution"):
		return 1, 5, true
	case equalFold(name, "-webkit-device-pixel-ratio"), equalFold(name, "-webkit-transform-3d"):
		return 1, 1, true
	}
	return 0, 0, false
}

// device is the screen's size.
func (md *Media) device() (w, h float64) {
	if md.DeviceWidth > 0 && md.DeviceHeight > 0 {
		return md.DeviceWidth, md.DeviceHeight
	}
	return md.Width, md.Height
}

func (md *Media) boolean(name []byte) (int, bool) {
	if v, ok := md.keyword(name); ok {
		if v == "none" || v == "no-preference" || v == "standard" && !equalFold(name, "update") {
			return mqFalse, true
		}
		return mqTrue, true
	}
	if v, _, ok := md.numeric(name); ok {
		if v != 0 {
			return mqTrue, true
		}
		return mqFalse, true
	}
	return 0, false
}

func (md *Media) compareFeature(name []byte, op int, v mval, isRange bool) (int, bool) {
	if kw, ok := md.keyword(name); ok {
		if isRange || v.kind != 3 {
			return 0, false
		}
		if equalFold(v.ident, kw) {
			return mqTrue, true
		}
		return mqFalse, true
	}
	have, kind, ok := md.numeric(name)
	if !ok {
		return 0, false
	}
	want := v.num
	switch {
	case kind == v.kind:
	case kind == 2 && v.kind == 1 && v.num == 0:
	case kind == 4 && v.kind == 1:
	default:
		return 0, false
	}
	// The feature is on the left: "width >= 600px".
	if compare(have, op, want) {
		return mqTrue, true
	}
	return mqFalse, true
}
