package cssom

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// A math function as Chrome keeps a declared one: parsed, simplified (its
// literals of a unit combined, absolute units made canonical ones, sums
// and products flattened, a product of numbers and a sum distributed,
// functions of literals resolved), and written with each sum's and
// product's terms sorted (numbers, percentages, dimensions by unit, then
// the rest). Chrome's css_math_expression_node.cc is the oracle.

type mathKind uint8

const (
	mathLit mathKind = iota
	mathSum
	mathProduct
	mathFn
)

// mathNode is a node of a math expression: a literal of a unit ("" for a
// number), a sum or product of its terms, or a function of its args.
type mathNode struct {
	kind  mathKind
	value float64
	unit  string
	terms []mathTerm
	name  string
	args  []*mathNode
	key   string // a function's leading keyword argument, as round(up, …)
}

// mathTerm is a term of a sum (op '+' or '-') or a factor of a product
// ('*' or '/').
type mathTerm struct {
	op byte
	n  *mathNode
}

// MathText is math function p as Chrome writes it declared, or p if it
// holds something this does not model.
func MathText(p string) string { return canonMath(p) }

func canonMath(p string) string {
	ts, ok := mathTokens(p)
	if !ok {
		return p
	}
	ps := mathParser{ts: ts}
	n, ok := ps.function()
	if !ok || ps.i != len(ts) {
		return p
	}
	n = simplify(n)
	if n == nil {
		return p
	}
	switch n.kind {
	case mathLit:
		return "calc(" + n.text() + ")"
	case mathFn:
		return n.text()
	}
	return "calc(" + strings.TrimSuffix(strings.TrimPrefix(n.text(), "("), ")") + ")"
}

type mathTok struct {
	t     byte // 'n' number, 'i' ident, 'f' function, or the delimiter itself
	value float64
	unit  string
	name  string
}

func mathTokens(s string) ([]mathTok, bool) {
	var out []mathTok
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case isSpace(c):
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			out = append(out, mathTok{t: ' '})
		case c == '(' || c == ')' || c == ',' || c == '*' || c == '/':
			out = append(out, mathTok{t: c})
			i++
		case c >= '0' && c <= '9' || c == '.' || (c == '+' || c == '-') && i+1 < len(s) && (s[i+1] >= '0' && s[i+1] <= '9' || s[i+1] == '.'):
			j := i + 1
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.' ||
				(s[j] == 'e' || s[j] == 'E') && j+1 < len(s) && (s[j+1] >= '0' && s[j+1] <= '9' || (s[j+1] == '+' || s[j+1] == '-') && j+2 < len(s) && s[j+2] >= '0' && s[j+2] <= '9')) {
				if s[j] == 'e' || s[j] == 'E' {
					j++
				}
				j++
			}
			f, err := strconv.ParseFloat(s[i:j], 64)
			if err != nil {
				return nil, false
			}
			k := j
			for k < len(s) && (s[k] >= 'a' && s[k] <= 'z' || s[k] >= 'A' && s[k] <= 'Z' || s[k] == '%') {
				k++
			}
			out = append(out, mathTok{t: 'n', value: f, unit: strings.ToLower(s[j:k])})
			i = k
		case c == '+' || c == '-':
			if c == '-' && i+1 < len(s) && (s[i+1] >= 'a' && s[i+1] <= 'z' || s[i+1] >= 'A' && s[i+1] <= 'Z' || s[i+1] == '-') {
				j := i + 1
				for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] == '-' || s[j] >= '0' && s[j] <= '9') {
					j++
				}
				name := strings.ToLower(s[i:j])
				if j < len(s) && s[j] == '(' {
					out = append(out, mathTok{t: 'f', name: name})
					j++
				} else {
					out = append(out, mathTok{t: 'i', name: name})
				}
				i = j
				continue
			}
			out = append(out, mathTok{t: c})
			i++
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] == '-' || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			name := strings.ToLower(s[i:j])
			if j < len(s) && s[j] == '(' {
				out = append(out, mathTok{t: 'f', name: name})
				j++
			} else {
				out = append(out, mathTok{t: 'i', name: name})
			}
			i = j
		default:
			return nil, false
		}
	}
	return out, true
}

type mathParser struct {
	ts []mathTok
	i  int
}

func (p *mathParser) ws() {
	for p.i < len(p.ts) && p.ts[p.i].t == ' ' {
		p.i++
	}
}

func (p *mathParser) peek() byte {
	if p.i < len(p.ts) {
		return p.ts[p.i].t
	}
	return 0
}

// mathFns are the functions this models, with how many arguments each
// takes at least and at most.
var mathFns = map[string][2]int{
	"calc": {1, 1}, "-webkit-calc": {1, 1}, "min": {1, 1 << 10}, "max": {1, 1 << 10}, "clamp": {3, 3},
	"abs": {1, 1}, "sign": {1, 1}, "round": {1, 2}, "mod": {2, 2}, "rem": {2, 2},
	"sin": {1, 1}, "cos": {1, 1}, "tan": {1, 1}, "asin": {1, 1}, "acos": {1, 1}, "atan": {1, 1}, "atan2": {2, 2},
	"pow": {2, 2}, "sqrt": {1, 1}, "hypot": {1, 1 << 10}, "log": {1, 2}, "exp": {1, 1},
}

// function reads a math function whose name token is next.
func (p *mathParser) function() (*mathNode, bool) {
	if p.peek() != 'f' {
		return nil, false
	}
	name := p.ts[p.i].name
	n, ok := mathFns[name]
	if !ok {
		return nil, false
	}
	p.i++
	f := &mathNode{kind: mathFn, name: name}
	if name == "round" {
		p.ws()
		if p.peek() == 'i' {
			switch k := p.ts[p.i].name; k {
			case "nearest", "up", "down", "to-zero":
				f.key = k
				p.i++
				p.ws()
				if p.peek() != ',' {
					return nil, false
				}
				p.i++
			}
		}
	}
	for {
		a, ok := p.sum()
		if !ok {
			return nil, false
		}
		f.args = append(f.args, a)
		p.ws()
		if p.peek() == ',' {
			p.i++
			continue
		}
		if p.peek() != ')' {
			return nil, false
		}
		p.i++
		break
	}
	if len(f.args) < n[0] || len(f.args) > n[1] {
		return nil, false
	}
	if name == "calc" || name == "-webkit-calc" {
		return f.args[0], true
	}
	return f, true
}

func (p *mathParser) sum() (*mathNode, bool) {
	p.ws()
	first, ok := p.product()
	if !ok {
		return nil, false
	}
	s := &mathNode{kind: mathSum, terms: []mathTerm{{'+', first}}}
	for {
		save := p.i
		if p.peek() != ' ' {
			break
		}
		p.ws()
		op := p.peek()
		if op != '+' && op != '-' {
			p.i = save
			break
		}
		p.i++
		if p.peek() != ' ' {
			return nil, false
		}
		p.ws()
		n, ok := p.product()
		if !ok {
			return nil, false
		}
		s.terms = append(s.terms, mathTerm{op, n})
	}
	if len(s.terms) == 1 {
		return first, true
	}
	return s, true
}

func (p *mathParser) product() (*mathNode, bool) {
	first, ok := p.value()
	if !ok {
		return nil, false
	}
	s := &mathNode{kind: mathProduct, terms: []mathTerm{{'*', first}}}
	for {
		save := p.i
		p.ws()
		op := p.peek()
		if op != '*' && op != '/' {
			p.i = save
			break
		}
		p.i++
		p.ws()
		n, ok := p.value()
		if !ok {
			return nil, false
		}
		s.terms = append(s.terms, mathTerm{op, n})
	}
	if len(s.terms) == 1 {
		return first, true
	}
	return s, true
}

func (p *mathParser) value() (*mathNode, bool) {
	p.ws()
	if p.i >= len(p.ts) {
		return nil, false
	}
	t := p.ts[p.i]
	switch t.t {
	case 'n':
		p.i++
		u, ok := mathUnits[t.unit]
		if !ok {
			return nil, false
		}
		return &mathNode{kind: mathLit, value: t.value * u.scale, unit: u.canon, name: t.unit}, true
	case 'i':
		p.i++
		v, ok := map[string]float64{"e": math.E, "pi": math.Pi, "infinity": math.Inf(1), "-infinity": math.Inf(-1), "nan": math.NaN()}[t.name]
		return &mathNode{kind: mathLit, value: v}, ok
	case '(':
		p.i++
		n, ok := p.sum()
		p.ws()
		if !ok || p.peek() != ')' {
			return nil, false
		}
		p.i++
		return n, true
	case 'f':
		return p.function()
	}
	return nil, false
}

// mathUnit is a unit as Chrome simplifies it: canon the unit its values
// are kept in, scale what one of it is in that unit; sorted for a unit
// whose terms combine and sort (HasDoubleValue).
type mathUnit struct {
	canon  string
	scale  float64
	sorted bool
}

var mathUnits = func() map[string]mathUnit {
	m := map[string]mathUnit{
		"": {"", 1, true}, "%": {"%", 1, true},
		"px": {"px", 1, true}, "cm": {"px", 96 / 2.54, true}, "mm": {"px", 96 / 25.4, true}, "q": {"px", 96 / 101.6, true},
		"in": {"px", 96, true}, "pt": {"px", 96.0 / 72, true}, "pc": {"px", 16, true},
		"deg": {"deg", 1, true}, "rad": {"deg", 180 / math.Pi, true}, "grad": {"deg", 0.9, true}, "turn": {"deg", 360, true},
		"s": {"s", 1, true}, "ms": {"s", 0.001, true}, "hz": {"hz", 1, true}, "khz": {"hz", 1000, true},
		"dppx": {"dppx", 1, true}, "x": {"dppx", 1, true}, "dpi": {"dppx", 1.0 / 96, true}, "dpcm": {"dppx", 2.54 / 96, true},
	}
	for _, u := range strings.Fields("em ex ch ic lh cap rcap rlh rem rex rch ric vw vh vmin vmax cqw cqh cqi cqb cqmin cqmax fr") {
		m[u] = mathUnit{u, 1, true}
	}
	for _, u := range strings.Fields("vi vb svw svh svi svb svmin svmax lvw lvh lvi lvb lvmin lvmax dvw dvh dvi dvb dvmin dvmax") {
		m[u] = mathUnit{u, 1, false}
	}
	return m
}()

// combines reports whether n is a literal whose like terms Chrome
// combines.
func (n *mathNode) combines() bool { return n.kind == mathLit && mathUnits[n.unit].sorted }

func lit(v float64, unit string) *mathNode { return &mathNode{kind: mathLit, value: v, unit: unit} }

// simplify is n simplified, nil if it holds what this does not model.
func simplify(n *mathNode) *mathNode {
	switch n.kind {
	case mathLit:
		return n
	case mathSum:
		return simplifySum(n)
	case mathProduct:
		return simplifyProduct(n)
	}
	return simplifyFn(n)
}

func simplifySum(n *mathNode) *mathNode {
	var terms []mathTerm
	var add func(op byte, c *mathNode)
	add = func(op byte, c *mathNode) {
		if c.kind == mathSum {
			for _, t := range c.terms {
				o := t.op
				if op == '-' {
					o ^= '+' ^ '-'
				}
				add(o, t.n)
			}
			return
		}
		if c.combines() {
			v := c.value
			if op == '-' {
				v = -v
			}
			for i, t := range terms {
				if t.n.combines() && t.n.unit == c.unit {
					terms[i].n = lit(t.n.value+v, c.unit)
					return
				}
			}
			terms = append(terms, mathTerm{'+', lit(v, c.unit)})
			return
		}
		terms = append(terms, mathTerm{op, c})
	}
	for _, t := range n.terms {
		c := simplify(t.n)
		if c == nil {
			return nil
		}
		add(t.op, c)
	}
	if len(terms) == 1 && terms[0].op == '+' {
		return terms[0].n
	}
	return &mathNode{kind: mathSum, terms: terms}
}

func simplifyProduct(n *mathNode) *mathNode {
	num := 1.0
	var rest []mathTerm
	for _, t := range n.terms {
		c := simplify(t.n)
		if c == nil {
			return nil
		}
		switch {
		case c.kind == mathLit && c.unit == "":
			if t.op == '/' {
				num /= c.value
			} else {
				num *= c.value
			}
		case t.op == '/':
			return nil
		case c.kind == mathProduct:
			for _, f := range c.terms {
				if f.n.kind == mathLit && f.n.unit == "" {
					num *= f.n.value
				} else {
					rest = append(rest, f)
				}
			}
		default:
			rest = append(rest, mathTerm{'*', c})
		}
	}
	switch {
	case len(rest) == 0:
		return lit(num, "")
	case len(rest) > 1:
		if rest[0].n.kind == mathLit && rest[1].n.kind == mathLit {
			return nil
		}
		lits := 0
		for _, f := range rest {
			if f.n.kind == mathLit {
				lits++
			}
		}
		if lits > 1 {
			return nil
		}
		for i, f := range rest {
			if f.n.kind == mathLit {
				rest[i].n = lit(f.n.value*num, f.n.unit)
				num = 1
			}
		}
		if num != 1 {
			rest = append([]mathTerm{{'*', lit(num, "")}}, rest...)
		}
		return &mathNode{kind: mathProduct, terms: rest}
	}
	c := rest[0].n
	switch c.kind {
	case mathLit:
		return lit(c.value*num, c.unit)
	case mathSum:
		if num == 1 {
			return c
		}
		s := &mathNode{kind: mathSum}
		for _, t := range c.terms {
			f := simplifyProduct(&mathNode{kind: mathProduct, terms: []mathTerm{{'*', lit(num, "")}, {'*', t.n}}})
			if f == nil {
				return nil
			}
			s.terms = append(s.terms, mathTerm{t.op, f})
		}
		return simplifySum(s)
	}
	if num == 1 {
		return c
	}
	return &mathNode{kind: mathProduct, terms: []mathTerm{{'*', lit(num, "")}, {'*', c}}}
}

func simplifyFn(n *mathNode) *mathNode {
	args := make([]*mathNode, len(n.args))
	same := true
	for i, a := range n.args {
		if args[i] = simplify(a); args[i] == nil {
			return nil
		}
		same = same && args[i].kind == mathLit && args[i].unit == args[0].unit && absolute(args[i].unit)
	}
	f := &mathNode{kind: mathFn, name: n.name, key: n.key, args: args}
	if !same {
		return f
	}
	v := make([]float64, len(args))
	for i, a := range args {
		v[i] = a.value
	}
	u := args[0].unit
	rad := func(x float64) float64 {
		if u == "deg" {
			return x * math.Pi / 180
		}
		return x
	}
	angle := func(r float64) *mathNode { return lit(r*180/math.Pi, "deg") }
	switch n.name {
	case "min":
		return lit(slices.Min(v), u)
	case "max":
		return lit(slices.Max(v), u)
	case "clamp":
		return lit(math.Max(v[0], math.Min(v[1], v[2])), u)
	case "abs":
		return lit(math.Abs(v[0]), u)
	case "sign":
		s := 0.0
		if v[0] > 0 {
			s = 1
		} else if v[0] < 0 {
			s = -1
		}
		return lit(s, "")
	case "round":
		step := 1.0
		if len(v) == 2 {
			step = v[1]
		} else if u != "" {
			return f
		}
		q := v[0] / step
		switch n.key {
		case "up":
			q = math.Ceil(q)
		case "down":
			q = math.Floor(q)
		case "to-zero":
			q = math.Trunc(q)
		default:
			q = math.Floor(q + 0.5)
		}
		return lit(q*step, u)
	case "mod":
		r := math.Mod(v[0], v[1])
		if r != 0 && (r < 0) != (v[1] < 0) {
			r += v[1]
		}
		return lit(r, u)
	case "rem":
		return lit(math.Mod(v[0], v[1]), u)
	case "sin":
		return lit(math.Sin(rad(v[0])), "")
	case "cos":
		return lit(math.Cos(rad(v[0])), "")
	case "tan":
		return lit(math.Tan(rad(v[0])), "")
	case "asin":
		return angle(math.Asin(v[0]))
	case "acos":
		return angle(math.Acos(v[0]))
	case "atan":
		return angle(math.Atan(v[0]))
	case "atan2":
		return angle(math.Atan2(v[0], v[1]))
	case "pow":
		return lit(math.Pow(v[0], v[1]), "")
	case "sqrt":
		return lit(math.Sqrt(v[0]), "")
	case "hypot":
		h := 0.0
		for _, x := range v {
			h = math.Hypot(h, x)
		}
		return lit(h, u)
	case "log":
		if len(v) == 2 {
			return lit(math.Log(v[0])/math.Log(v[1]), "")
		}
		return lit(math.Log(v[0]), "")
	case "exp":
		return lit(math.Exp(v[0]), "")
	}
	return f
}

// absolute reports whether Chrome resolves functions of literals in unit
// when it parses them (CanEagerlySimplify): numbers and the canonical
// units, not percentages or relative lengths.
func absolute(unit string) bool {
	switch unit {
	case "", "px", "deg", "s", "hz", "dppx":
		return true
	}
	return false
}

// rank orders a sum's or product's terms as Chrome writes them: numbers,
// percentages, dimensions by unit, then the rest as they came.
func (n *mathNode) rank() (int, string) {
	switch {
	case !n.combines():
		return 3, ""
	case n.unit == "":
		return 0, ""
	case n.unit == "%":
		return 1, ""
	}
	return 2, n.unit
}

func (n *mathNode) text() string {
	switch n.kind {
	case mathLit:
		return litText(n.value, n.unit)
	case mathFn:
		var b strings.Builder
		b.WriteString(n.name + "(")
		if n.key != "" {
			b.WriteString(n.key + ", ")
		}
		for i, a := range n.args {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strings.TrimSuffix(strings.TrimPrefix(a.text(), "("), ")"))
		}
		b.WriteByte(')')
		return b.String()
	}
	terms := slices.Clone(n.terms)
	slices.SortStableFunc(terms, func(a, b mathTerm) int {
		ra, ua := a.n.rank()
		rb, ub := b.n.rank()
		if ra != rb {
			return ra - rb
		}
		return strings.Compare(ua, ub)
	})
	var b strings.Builder
	b.WriteByte('(')
	for i, t := range terms {
		op, c := t.op, t.n
		if n.kind == mathSum && c.kind == mathLit && c.value < 0 {
			op, c = op^'+'^'-', lit(-c.value, c.unit)
		}
		switch {
		case i == 0 && op == '-' && c.kind == mathLit:
			b.WriteString(litText(-c.value, c.unit))
			continue
		case i > 0:
			b.WriteString(" " + string(op) + " ")
		}
		b.WriteString(c.text())
	}
	b.WriteByte(')')
	return b.String()
}

// litText is a literal of v in unit as Chrome writes it, infinite and NaN
// ones as products.
func litText(v float64, unit string) string {
	var s string
	switch {
	case math.IsNaN(v):
		s = "NaN"
	case math.IsInf(v, 1):
		s = "infinity"
	case math.IsInf(v, -1):
		s = "-infinity"
	default:
		return formatNumber(v) + unit
	}
	if unit == "" {
		return s
	}
	return s + " * 1" + unit
}
