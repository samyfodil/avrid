package cssom

import (
	"strconv"
	"strings"
)

// split is value v's components: the runs of text between white space
// outside brackets, functions and strings, with "/" and "," components of
// their own. Comments are dropped, strings double-quoted and url()s
// quoted, as Chrome writes them.
func split(v string) []string {
	n := 1
	for i := 0; i < len(v); i++ {
		if c := v[i]; isSpace(c) || c == '/' || c == ',' {
			n++
		}
	}
	out := make([]string, 0, n)
	// A component is v[from:i] while it is v's text as it is; one that
	// had to be written another way is b's.
	var b strings.Builder
	from, built := -1, false
	add := func(c byte, i int) {
		if !built {
			if from < 0 {
				from = i
			}
			return
		}
		b.WriteByte(c)
	}
	rewrite := func(i int) {
		if !built {
			b.Reset()
			if from >= 0 {
				b.WriteString(v[from:i])
			}
			built = true
		}
	}
	flush := func(i int) {
		switch {
		case built:
			if b.Len() > 0 {
				out = append(out, quoteURL(b.String()))
			}
		case from >= 0:
			out = append(out, quoteURL(v[from:i]))
		}
		from, built = -1, false
	}
	depth := 0
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '/' && i+1 < len(v) && v[i+1] == '*':
			if depth == 0 {
				flush(i)
			} else {
				rewrite(i)
			}
			end := strings.Index(v[i+2:], "*/")
			if end < 0 {
				i = len(v)
			} else {
				i += end + 3
			}
			continue
		case c == '"' || c == '\'':
			rewrite(i)
			j := i + 1
			var s strings.Builder
			for ; j < len(v) && v[j] != c; j++ {
				if v[j] == '\\' && j+1 < len(v) {
					j++
				}
				s.WriteByte(v[j])
			}
			b.WriteString(quote(s.String()))
			i = j
			continue
		case c == '\\':
			add(c, i)
			if i+1 < len(v) {
				i++
				add(v[i], i)
			}
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case (c == ')' || c == ']' || c == '}') && depth > 0:
			depth--
		case depth == 0 && isSpace(c):
			flush(i)
			continue
		case depth == 0 && (c == '/' || c == ','):
			flush(i)
			out = append(out, v[i:i+1])
			continue
		}
		add(c, i)
	}
	flush(len(v))
	return out
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// quote is s as a CSS string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			b.WriteString(`\` + strconv.FormatInt(int64(c), 16) + " ")
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// quoteURL is component p with an unquoted url() quoted.
func quoteURL(p string) string {
	if len(p) < 5 || !strings.EqualFold(p[:4], "url(") || p[len(p)-1] != ')' {
		return p
	}
	in := strings.TrimSpace(p[4 : len(p)-1])
	if in != "" && (in[0] == '"' || in[0] == '\'') {
		return p
	}
	return "url(" + quote(in) + ")"
}

// join is components ps written as a value: separated by spaces, a comma
// right after the component before it.
func join(ps []string) string {
	if len(ps) == 1 {
		return ps[0]
	}
	var b strings.Builder
	n := 0
	for _, p := range ps {
		n += len(p) + 1
	}
	b.Grow(n)
	for _, p := range ps {
		if b.Len() > 0 && p != "," {
			b.WriteByte(' ')
		}
		b.WriteString(p)
	}
	return b.String()
}

// items is ps split at its commas.
func items(ps []string) [][]string {
	var out [][]string
	from := 0
	for i, p := range ps {
		if p == "," {
			out = append(out, ps[from:i])
			from = i + 1
		}
	}
	return append(out, ps[from:])
}

// list is the items of comma-separated value v.
func list(v string) []string {
	var out []string
	for _, it := range items(split(v)) {
		out = append(out, join(it))
	}
	return out
}

// has reports whether ps has component p.
func has(ps []string, p string) bool {
	for _, q := range ps {
		if q == p {
			return true
		}
	}
	return false
}

func is(v string, words ...string) bool {
	for _, w := range words {
		if strings.EqualFold(v, w) {
			return true
		}
	}
	return false
}

// number reports whether v is a number with no unit, at least 0.
func number(v string) bool {
	f, err := strconv.ParseFloat(v, 64)
	return err == nil && f >= 0
}

// isTime reports whether v is a <time>.
func isTime(v string) bool {
	l := strings.ToLower(v)
	switch {
	case strings.HasSuffix(l, "ms"):
		l = l[:len(l)-2]
	case strings.HasSuffix(l, "s"):
		l = l[:len(l)-1]
	default:
		return strings.HasPrefix(l, "calc(")
	}
	_, err := strconv.ParseFloat(l, 64)
	return err == nil
}

// zeroTime reports whether time v is 0.
func zeroTime(v string) bool {
	l := strings.TrimRight(strings.ToLower(v), "ms")
	f, err := strconv.ParseFloat(l, 64)
	return err == nil && f == 0
}

// ident reports whether v is a custom identifier: one name that is no
// CSS-wide keyword.
func ident(v string) bool {
	if v == "" || wide(v) || is(v, "default") {
		return false
	}
	c := v[0]
	if c == '-' && len(v) > 1 {
		c = v[1]
	}
	if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '-' || c >= 0x80 || c == '\\') {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c >= 0x80 || c == '\\') {
			return false
		}
	}
	return true
}
