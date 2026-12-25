package cssom

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// canon is longhand name's value v as Chrome writes a declared value, in
// the parts this package knows: numbers and units, a length 0 with its
// unit, colors in rgb(), color and font-variant keywords in lower case.
func canon(name, v string, ok Valid) string {
	ps := split(v)
	if has(variantLongs, name) {
		variantKeywords(name, ps)
	}
	if name == "overflow-wrap" || name == "word-break" {
		return strings.ToLower(v)
	}
	lower := strings.HasSuffix(name, "color") || name == "background-blend-mode" || name == "mix-blend-mode"
	for i, p := range ps {
		switch {
		case p == "/" || p == ",":
		case p[0] == '#':
			if c, good := hexColor(p[1:]); good {
				ps[i] = c
			}
		case strings.HasSuffix(p, ")"):
			ps[i] = canonFunc(p)
		default:
			if n, good := canonNumber(p); good {
				ps[i] = n
				if n == "0" && !ok(name, "1") && ok(name, "0px") {
					ps[i] = "0px"
				}
			} else if lower && ident(p) {
				ps[i] = strings.ToLower(p)
			}
		}
	}
	switch name {
	case "opacity", "fill-opacity", "stroke-opacity", "stop-opacity", "flood-opacity":
		if len(ps) == 1 && strings.HasSuffix(ps[0], "%") {
			if f, err := strconv.ParseFloat(ps[0][:len(ps[0])-1], 64); err == nil {
				return formatNumber(f / 100)
			}
		}
	case "aspect-ratio":
		var out []string
		auto := false
		for i := 0; i < len(ps); i++ {
			switch {
			case eq(ps[i], "auto"):
				auto = true
			case i+2 < len(ps) && ps[i+1] == "/":
				out = append(out, ps[i], "/", ps[i+2])
				i += 2
			default:
				out = append(out, ps[i], "/", "1")
			}
		}
		if auto {
			out = append([]string{"auto"}, out...)
		}
		return join(out)
	case "display":
		if d, ok := display(ps); ok {
			return d
		}
	case "object-position":
		if len(ps) == 1 {
			x, y := position(ps)
			return x + " " + y
		}
	case "background-repeat", "mask-repeat":
		return repeats(ps)
	case "border-image-slice":
		fill := slices.IndexFunc(ps, func(p string) bool { return eq(p, "fill") })
		if fill < 0 {
			return join(fewestSides(ps))
		}
		return join(fewestSides(slices.Delete(ps, fill, fill+1))) + " fill"
	case "border-image-width", "border-image-outset":
		return join(fewestSides(ps))
	case "border-image-repeat":
		if len(ps) == 2 && eq(ps[0], ps[1]) {
			return ps[0]
		}
	case "will-change":
		for i, p := range ps {
			ps[i] = strings.ToLower(p)
		}
	case "contain":
		var out []string
		for _, k := range []string{"none", "strict", "content", "size", "inline-size", "layout", "style", "paint"} {
			if slices.ContainsFunc(ps, func(p string) bool { return eq(p, k) }) {
				out = append(out, k)
			}
		}
		if len(out) == len(ps) {
			return join(out)
		}
	}
	return join(ps)
}

// fewestSides is one to four side values written as few as say them, as
// Chrome writes them.
func fewestSides(ps []string) []string {
	var v [4]string
	switch len(ps) {
	case 2:
		v = [4]string{ps[0], ps[1], ps[0], ps[1]}
	case 3:
		v = [4]string{ps[0], ps[1], ps[2], ps[1]}
	case 4:
		v = [4]string(ps)
	default:
		return ps
	}
	switch {
	case v[1] != v[3]:
		return ps
	case v[0] != v[2]:
		return ps[:3]
	case v[0] != v[1]:
		return ps[:2]
	}
	return ps[:1]
}

// repeats is a list of repeat styles with each of two keywords written
// as one where one says it, as Chrome writes them.
func repeats(ps []string) string {
	var out []string
	for _, it := range items(ps) {
		if len(it) == 2 {
			switch {
			case eq(it[0], it[1]):
				it = it[:1]
			case eq(it[0], "repeat") && eq(it[1], "no-repeat"):
				it = []string{"repeat-x"}
			case eq(it[0], "no-repeat") && eq(it[1], "repeat"):
				it = []string{"repeat-y"}
			}
		}
		out = append(out, join(it))
	}
	return strings.Join(out, ", ")
}

// canonNumber is number or dimension p as Chrome writes it.
func canonNumber(p string) (string, bool) {
	end := 0
	for end < len(p) && (p[end] >= '0' && p[end] <= '9' || p[end] == '.' || p[end] == '+' || p[end] == '-' ||
		(p[end] == 'e' || p[end] == 'E') && end+1 < len(p) && (p[end+1] >= '0' && p[end+1] <= '9' || p[end+1] == '-' || p[end+1] == '+')) {
		end++
	}
	if end == 0 {
		return "", false
	}
	f, err := strconv.ParseFloat(p[:end], 64)
	if err != nil {
		return "", false
	}
	unit := p[end:]
	upper := false
	for i := 0; i < len(unit); i++ {
		c := unit[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '%') {
			return "", false
		}
		upper = upper || c >= 'A' && c <= 'Z'
	}
	var nb [32]byte
	n := appendNumber(nb[:0], f)
	if !upper && string(n) == p[:end] {
		return p, true
	}
	return string(append(n, strings.ToLower(unit)...)), true
}

// appendNumber appends f to b as formatNumber writes it.
func appendNumber(b []byte, f float64) []byte {
	if f == 0 {
		return append(b, '0')
	}
	return strconv.AppendFloat(b, f, 'g', 6, 64)
}

// formatNumber is f with at most six significant digits, in exponent
// form from 1e6 and below 1e-4, as Chrome writes numbers.
func formatNumber(f float64) string {
	if f == 0 {
		return "0"
	}
	return strconv.FormatFloat(f, 'g', 6, 64)
}

// camelFns are the functions Chrome writes in camel case.
var camelFns = func() map[string]string {
	m := map[string]string{}
	for _, n := range []string{"translateX", "translateY", "translateZ", "rotateX", "rotateY", "rotateZ", "scaleX", "scaleY", "scaleZ", "skewX", "skewY"} {
		m[strings.ToLower(n)] = n
	}
	return m
}()

// canonFunc is function p with its name in lower case and the numbers of
// its arguments as Chrome writes them; rgb() and rgba() are written as
// Chrome writes colors, and math functions as they are.
func canonFunc(p string) string {
	open := strings.IndexByte(p, '(')
	if open <= 0 {
		return p
	}
	raw := p[:open]
	var lb [24]byte
	var l []byte
	if len(raw) <= len(lb) {
		l = lb[:len(raw)]
		for i := range len(raw) {
			c := raw[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			l[i] = c
		}
	} else {
		l = []byte(strings.ToLower(raw))
	}
	if _, ok := mathFns[string(l)]; ok {
		return canonMath(p)
	}
	switch string(l) {
	case "url", "var", "env", "attr", "format", "local":
		return p
	}
	name := raw
	if n, ok := camelFns[string(l)]; ok {
		name = n
	} else if string(l) != raw {
		name = string(l)
	}
	inner := p[open+1 : len(p)-1]
	args := split(inner)
	if name == "rgb" || name == "rgba" {
		if c, good := rgbColor(args); good {
			return c
		}
	}
	for i, a := range args {
		switch {
		case strings.HasSuffix(a, ")"):
			args[i] = canonFunc(a)
		default:
			if n, good := canonNumber(a); good {
				args[i] = n
			}
		}
	}
	if in := join(args); name != raw || in != inner {
		return name + "(" + in + ")"
	}
	return p
}

// hexColor is the rgb() or rgba() of hex color digits h.
func hexColor(h string) (string, bool) {
	var c [4]int
	c[3] = 255
	digit := func(i int) (int, bool) {
		v, err := strconv.ParseUint(h[i:i+1], 16, 8)
		return int(v), err == nil
	}
	switch len(h) {
	case 3, 4:
		for i := range len(h) {
			d, good := digit(i)
			if !good {
				return "", false
			}
			c[i] = d * 17
		}
	case 6, 8:
		for i := 0; i < len(h); i += 2 {
			v, err := strconv.ParseUint(h[i:i+2], 16, 8)
			if err != nil {
				return "", false
			}
			c[i/2] = int(v)
		}
	default:
		return "", false
	}
	alpha := ""
	if c[3] != 255 {
		alpha = alphaText(c[3])
	}
	return colorText(c[0], c[1], c[2], alpha), true
}

// colorText is a color of channels r, g and b, 0 to 255, and alpha, ""
// for opaque, as Chrome writes it.
func colorText(r, g, b int, alpha string) string {
	rgb := strconv.Itoa(r) + ", " + strconv.Itoa(g) + ", " + strconv.Itoa(b)
	if alpha == "" {
		return "rgb(" + rgb + ")"
	}
	return "rgba(" + rgb + ", " + alpha + ")"
}

// alphaText is alpha a, 0 to 255, with two decimals if they give a back,
// or else three.
func alphaText(a int) string {
	f := float64(a) / 255
	two := math.Round(f*100) / 100
	if int(math.Round(two*255)) == a {
		return strconv.FormatFloat(two, 'f', -1, 64)
	}
	return strconv.FormatFloat(math.Round(f*1000)/1000, 'f', -1, 64)
}

// rgbColor is the color of rgb() or rgba() arguments args, if they are
// numbers or percentages.
func rgbColor(args []string) (string, bool) {
	var vs []string
	slash := false
	for _, a := range args {
		switch a {
		case ",":
		case "/":
			slash = true
		default:
			vs = append(vs, a)
		}
	}
	if len(vs) != 3 && len(vs) != 4 || slash && len(vs) != 4 {
		return "", false
	}
	var c [3]int
	alpha := ""
	for i, v := range vs {
		pct := strings.HasSuffix(v, "%")
		f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
		if err != nil {
			return "", false
		}
		if i == 3 {
			if pct {
				f /= 100
			}
			if f = math.Max(0, math.Min(1, f)); f < 1 {
				alpha = formatNumber(f)
			}
			continue
		}
		if pct {
			f = f / 100 * 255
		}
		c[i] = int(math.Round(math.Max(0, math.Min(255, f))))
	}
	return colorText(c[0], c[1], c[2], alpha), true
}

// display is the keywords ps of a display value as Chrome writes them:
// the one keyword that says the same where there is one.
func display(ps []string) (string, bool) {
	if len(ps) < 2 || len(ps) > 3 {
		return "", false
	}
	var outer, inner string
	item := false
	for _, p := range ps {
		p = strings.ToLower(p)
		switch {
		case p == "block" || p == "inline" || p == "run-in":
			if outer != "" {
				return "", false
			}
			outer = p
		case p == "flow" || p == "flow-root" || p == "table" || p == "flex" || p == "grid" || p == "ruby" || p == "math":
			if inner != "" {
				return "", false
			}
			inner = p
		case p == "list-item" && !item:
			item = true
		default:
			return "", false
		}
	}
	if outer == "" {
		outer = "block"
		if inner == "ruby" {
			outer = "inline"
		}
	}
	if inner == "" {
		inner = "flow"
	}
	if item {
		var out []string
		if outer != "block" {
			out = append(out, outer)
		}
		if inner != "flow" {
			out = append(out, inner)
		}
		return strings.Join(append(out, "list-item"), " "), true
	}
	short := map[string]string{
		"block flow": "block", "inline flow": "inline", "inline flow-root": "inline-block", "block flow-root": "flow-root",
		"block flex": "flex", "inline flex": "inline-flex", "block grid": "grid", "inline grid": "inline-grid",
		"block table": "table", "inline table": "inline-table", "inline ruby": "ruby", "run-in flow": "run-in", "inline math": "math",
	}
	if s, ok := short[outer+" "+inner]; ok {
		return s, true
	}
	return outer + " " + inner, true
}
