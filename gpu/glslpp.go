package gpu

import (
	"fmt"
	"strconv"
	"strings"
)

// The GLSL ES 1.00 preprocessor. translate needs the declarations a
// shader makes once its conditionals are decided, as ANGLE has them, so
// it runs this before taking the shader apart, rather than leave the
// directives to naga, which would see declarations translate had already
// hoisted out of them.

// predefined are the macros a WebGL 1 shader starts with: the language's
// and those of the shader extensions getSupportedExtensions offers.
var predefined = map[string]string{
	"GL_ES": "1", "__VERSION__": "100", "__FILE__": "0", "GL_FRAGMENT_PRECISION_HIGH": "1",
	"GL_OES_standard_derivatives": "1",
}

type macro struct {
	fn     bool
	params []string
	body   string
}

// condGroup is an #if, #ifdef or #ifndef being read: whether its
// enclosing text is kept, whether one of its branches was taken, whether
// the text is kept now, and whether #else was seen.
type condGroup struct {
	outer, taken, on, sawElse bool
}

// maxExpansion bounds what macros may grow a shader to.
const maxExpansion = 4 << 20

type preprocessor struct {
	macros map[string]macro
	size   int
}

// preprocess runs the preprocessor over text, whose comments are gone: it
// drops the groups of conditionals not taken and the macro directives,
// and expands the macros, keeping the #version, #extension and #pragma
// lines and the line count.
func preprocess(text string) (string, error) { return preprocessVersion(text, 100) }

// preprocessVersion is preprocess for a shader of GLSL ES version, 100
// or 300.
func preprocessVersion(text string, version int) (string, error) {
	pp := &preprocessor{macros: map[string]macro{}}
	for k, v := range predefined {
		pp.macros[k] = macro{body: v}
	}
	if version == 300 {
		pp.macros["__VERSION__"] = macro{body: "300"}
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\\\n", "")
	lines := strings.Split(text, "\n")
	var out, pending strings.Builder
	pendingLine := 1
	flush := func() error {
		if pending.Len() == 0 {
			return nil
		}
		s, err := pp.expand(pending.String(), pendingLine, nil, 0)
		if err != nil {
			return err
		}
		out.WriteString(s)
		pending.Reset()
		return nil
	}
	var conds []condGroup
	on := func() bool { return len(conds) == 0 || conds[len(conds)-1].on }
	for n, line := range lines {
		lineNo := n + 1
		t := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(t, "#") {
			if on() {
				if pending.Len() == 0 {
					pendingLine = lineNo
				}
				pending.WriteString(line)
			}
			if !on() {
				out.WriteByte('\n')
			} else if n < len(lines)-1 {
				pending.WriteByte('\n')
			}
			continue
		}
		d := strings.TrimLeft(t[1:], " \t")
		i := 0
		for i < len(d) && isIdent(d[i]) {
			i++
		}
		name, rest := d[:i], strings.TrimSpace(d[i:])
		switch name {
		case "if", "ifdef", "ifndef":
			g := condGroup{outer: on()}
			if g.outer {
				var v bool
				switch name {
				case "if":
					x, err := pp.eval(rest, lineNo)
					if err != nil {
						return "", fmt.Errorf("%d: %w", lineNo, err)
					}
					v = x != 0
				default:
					id := firstIdent(rest)
					if id == "" {
						return "", fmt.Errorf("%d: #%s needs a macro name", lineNo, name)
					}
					_, def := pp.macros[id]
					v = def == (name == "ifdef")
				}
				g.on, g.taken = v, v
			}
			if err := flush(); err != nil {
				return "", err
			}
			conds = append(conds, g)
		case "elif", "else", "endif":
			if len(conds) == 0 {
				return "", fmt.Errorf("%d: #%s without #if", lineNo, name)
			}
			if err := flush(); err != nil {
				return "", err
			}
			g := &conds[len(conds)-1]
			switch name {
			case "elif":
				if g.sawElse {
					return "", fmt.Errorf("%d: #elif after #else", lineNo)
				}
				g.on = false
				if g.outer && !g.taken {
					x, err := pp.eval(rest, lineNo)
					if err != nil {
						return "", fmt.Errorf("%d: %w", lineNo, err)
					}
					g.on, g.taken = x != 0, x != 0
				}
			case "else":
				if g.sawElse {
					return "", fmt.Errorf("%d: #else after #else", lineNo)
				}
				g.sawElse, g.on = true, g.outer && !g.taken
				g.taken = true
			case "endif":
				conds = conds[:len(conds)-1]
			}
		default:
			if !on() {
				break
			}
			if err := flush(); err != nil {
				return "", err
			}
			switch name {
			case "define":
				if err := pp.define(rest); err != nil {
					return "", fmt.Errorf("%d: %w", lineNo, err)
				}
			case "undef":
				delete(pp.macros, firstIdent(rest))
			case "error":
				return "", fmt.Errorf("%d: #error %s", lineNo, rest)
			case "version", "extension", "pragma":
				out.WriteString("#" + name + " " + rest)
			case "line", "":
			default:
				return "", fmt.Errorf("%d: invalid directive #%s", lineNo, name)
			}
		}
		if n < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	if len(conds) > 0 {
		return "", fmt.Errorf("unterminated #if")
	}
	if err := flush(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func firstIdent(s string) string {
	i := 0
	for i < len(s) && isIdent(s[i]) {
		i++
	}
	if i == 0 || s[0] >= '0' && s[0] <= '9' {
		return ""
	}
	return s[:i]
}

func (pp *preprocessor) define(rest string) error {
	name := firstIdent(rest)
	if name == "" {
		return fmt.Errorf("#define needs a macro name")
	}
	rest = rest[len(name):]
	var m macro
	if strings.HasPrefix(rest, "(") {
		e := strings.IndexByte(rest, ')')
		if e < 0 {
			return fmt.Errorf("unterminated parameters of macro %s", name)
		}
		m.fn = true
		for p := range strings.SplitSeq(rest[1:e], ",") {
			if p = strings.TrimSpace(p); p != "" {
				m.params = append(m.params, p)
			}
		}
		rest = rest[e+1:]
	}
	m.body = strings.TrimSpace(rest)
	pp.macros[name] = m
	return nil
}

// expand replaces the macros of s, line the number of its first line,
// those of hide excepted.
func (pp *preprocessor) expand(s string, line int, hide map[string]bool, depth int) (string, error) {
	if depth > 64 {
		return "", fmt.Errorf("macros nest too deep")
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\n' {
			line++
		}
		if !isIdent(c) {
			b.WriteByte(c)
			i++
			continue
		}
		j := i
		for j < len(s) && (isIdent(s[j]) || c >= '0' && c <= '9' && s[j] == '.') {
			j++
		}
		w := s[i:j]
		m, ok := pp.macros[w]
		switch {
		case c >= '0' && c <= '9' || hide[w] || !ok && w != "__LINE__":
			b.WriteString(w)
			i = j
			continue
		case w == "__LINE__":
			b.WriteString(strconv.Itoa(line))
			i = j
			continue
		}
		body := m.body
		if m.fn {
			k := j
			for k < len(s) && (s[k] == ' ' || s[k] == '\t' || s[k] == '\n') {
				k++
			}
			if k >= len(s) || s[k] != '(' {
				b.WriteString(w)
				i = j
				continue
			}
			args, end, err := macroArgs(s, k)
			if err != nil {
				return "", fmt.Errorf("macro %s: %w", w, err)
			}
			if len(args) == 1 && strings.TrimSpace(args[0]) == "" && len(m.params) == 0 {
				args = nil
			}
			if len(args) != len(m.params) {
				return "", fmt.Errorf("macro %s takes %d arguments, not %d", w, len(m.params), len(args))
			}
			vals := map[string]string{}
			for n, a := range args {
				v, err := pp.expand(a, line, hide, depth+1)
				if err != nil {
					return "", err
				}
				vals[m.params[n]] = v
			}
			body = substitute(body, vals)
			line += strings.Count(s[j:end], "\n")
			j = end
		}
		inner := map[string]bool{w: true}
		for k := range hide {
			inner[k] = true
		}
		r, err := pp.expand(body, line, inner, depth+1)
		if err != nil {
			return "", err
		}
		if pp.size += len(r); pp.size > maxExpansion {
			return "", fmt.Errorf("macros expand too far")
		}
		b.WriteString(" " + r + " ")
		i = j
	}
	return b.String(), nil
}

// macroArgs splits the arguments of the call whose '(' is at s[open], and
// returns the index after its ')'.
func macroArgs(s string, open int) (args []string, end int, err error) {
	depth, start := 0, open+1
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return append(args, s[start:i]), i + 1, nil
			}
		case ',':
			if depth == 1 {
				args = append(args, s[start:i])
				start = i + 1
			}
		}
	}
	return nil, 0, fmt.Errorf("unterminated arguments")
}

// substitute puts vals in place of the parameters named in body.
func substitute(body string, vals map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(body); {
		if !isIdent(body[i]) {
			b.WriteByte(body[i])
			i++
			continue
		}
		j := i
		for j < len(body) && isIdent(body[j]) {
			j++
		}
		if v, ok := vals[body[i:j]]; ok && !(body[i] >= '0' && body[i] <= '9') {
			b.WriteString(" " + v + " ")
		} else {
			b.WriteString(body[i:j])
		}
		i = j
	}
	return b.String()
}

// eval works out the integer an #if or #elif expression comes to, an
// identifier that is no macro counting as 0.
func (pp *preprocessor) eval(expr string, line int) (int64, error) {
	var b strings.Builder
	for i := 0; i < len(expr); {
		if !isIdent(expr[i]) {
			b.WriteByte(expr[i])
			i++
			continue
		}
		j := i
		for j < len(expr) && isIdent(expr[j]) {
			j++
		}
		if expr[i:j] != "defined" {
			b.WriteString(expr[i:j])
			i = j
			continue
		}
		k := j
		for k < len(expr) && (expr[k] == ' ' || expr[k] == '\t') {
			k++
		}
		paren := k < len(expr) && expr[k] == '('
		if paren {
			k++
			for k < len(expr) && (expr[k] == ' ' || expr[k] == '\t') {
				k++
			}
		}
		id := firstIdent(expr[k:])
		if id == "" {
			return 0, fmt.Errorf("defined needs a macro name")
		}
		k += len(id)
		if paren {
			for k < len(expr) && (expr[k] == ' ' || expr[k] == '\t') {
				k++
			}
			if k >= len(expr) || expr[k] != ')' {
				return 0, fmt.Errorf("defined( needs its )")
			}
			k++
		}
		if _, ok := pp.macros[id]; ok {
			b.WriteString(" 1 ")
		} else {
			b.WriteString(" 0 ")
		}
		i = k
	}
	s, err := pp.expand(b.String(), line, nil, 0)
	if err != nil {
		return 0, err
	}
	toks, err := exprTokens(s)
	if err != nil {
		return 0, err
	}
	if len(toks) == 0 {
		return 0, fmt.Errorf("#if needs an expression")
	}
	e := &ppExpr{toks: toks}
	v, err := e.binary(0)
	if err != nil {
		return 0, err
	}
	if e.i < len(e.toks) {
		return 0, fmt.Errorf("unexpected %q in #if", e.toks[e.i])
	}
	return v, nil
}

func exprTokens(s string) ([]string, error) {
	var toks []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case isIdent(c):
			j := i
			for j < len(s) && isIdent(s[j]) {
				j++
			}
			toks = append(toks, s[i:j])
			i = j
		default:
			two := ""
			if i+1 < len(s) {
				two = s[i : i+2]
			}
			switch two {
			case "&&", "||", "==", "!=", "<=", ">=", "<<", ">>":
				toks = append(toks, two)
				i += 2
				continue
			}
			if !strings.ContainsRune("+-*/%<>&|^!~()", rune(c)) {
				return nil, fmt.Errorf("unexpected %q in #if", c)
			}
			toks = append(toks, string(c))
			i++
		}
	}
	return toks, nil
}

type ppExpr struct {
	toks []string
	i    int
}

var ppPrec = map[string]int{
	"||": 1, "&&": 2, "|": 3, "^": 4, "&": 5, "==": 6, "!=": 6,
	"<": 7, ">": 7, "<=": 7, ">=": 7, "<<": 8, ">>": 8, "+": 9, "-": 9, "*": 10, "/": 10, "%": 10,
}

func (e *ppExpr) binary(min int) (int64, error) {
	l, err := e.unary()
	if err != nil {
		return 0, err
	}
	for e.i < len(e.toks) {
		op := e.toks[e.i]
		p, ok := ppPrec[op]
		if !ok || p <= min {
			break
		}
		e.i++
		r, err := e.binary(p)
		if err != nil {
			return 0, err
		}
		b := func(v bool) int64 {
			if v {
				return 1
			}
			return 0
		}
		switch op {
		case "||":
			l = b(l != 0 || r != 0)
		case "&&":
			l = b(l != 0 && r != 0)
		case "|":
			l |= r
		case "^":
			l ^= r
		case "&":
			l &= r
		case "==":
			l = b(l == r)
		case "!=":
			l = b(l != r)
		case "<":
			l = b(l < r)
		case ">":
			l = b(l > r)
		case "<=":
			l = b(l <= r)
		case ">=":
			l = b(l >= r)
		case "<<":
			l <<= uint64(r) & 63
		case ">>":
			l >>= uint64(r) & 63
		case "+":
			l += r
		case "-":
			l -= r
		case "*":
			l *= r
		case "/", "%":
			if r == 0 {
				return 0, fmt.Errorf("division by zero in #if")
			}
			if op == "/" {
				l /= r
			} else {
				l %= r
			}
		}
	}
	return l, nil
}

func (e *ppExpr) unary() (int64, error) {
	if e.i >= len(e.toks) {
		return 0, fmt.Errorf("#if expression ends early")
	}
	t := e.toks[e.i]
	e.i++
	switch t {
	case "+", "-", "!", "~":
		v, err := e.unary()
		if err != nil {
			return 0, err
		}
		switch t {
		case "-":
			return -v, nil
		case "!":
			if v == 0 {
				return 1, nil
			}
			return 0, nil
		case "~":
			return ^v, nil
		}
		return v, nil
	case "(":
		v, err := e.binary(0)
		if err != nil {
			return 0, err
		}
		if e.i >= len(e.toks) || e.toks[e.i] != ")" {
			return 0, fmt.Errorf("#if needs a )")
		}
		e.i++
		return v, nil
	}
	if t[0] >= '0' && t[0] <= '9' {
		v, err := strconv.ParseInt(strings.TrimRight(t, "uU"), 0, 64)
		if err != nil {
			return 0, fmt.Errorf("bad number %q in #if", t)
		}
		return v, nil
	}
	if isIdent(t[0]) {
		return 0, nil
	}
	return 0, fmt.Errorf("unexpected %q in #if", t)
}
