package cssom

import (
	"slices"
	"strings"
)

// fontLongs is font's longhands, and fontParsed the same in the order
// Chrome's parser sets them, with the values it gives those a font
// value leaves out.
var (
	fontLongs = []string{"font-style", "font-variant-ligatures", "font-variant-caps", "font-variant-numeric",
		"font-variant-east-asian", "font-variant-alternates", "font-variant-position", "font-variant-emoji",
		"font-weight", "font-stretch", "font-size", "line-height", "font-family", "font-optical-sizing",
		"font-size-adjust", "font-kerning", "font-feature-settings", "font-variation-settings", "font-language-override"}
	fontParsed = [][2]string{{"font-style", "normal"}, {"font-variant-caps", "normal"}, {"font-variant-ligatures", "normal"},
		{"font-variant-numeric", "normal"}, {"font-variant-east-asian", "normal"}, {"font-variant-alternates", "normal"},
		{"font-size-adjust", "none"}, {"font-language-override", "normal"}, {"font-kerning", "auto"},
		{"font-optical-sizing", "auto"}, {"font-feature-settings", "normal"}, {"font-variation-settings", "normal"},
		{"font-variant-position", "normal"}, {"font-variant-emoji", "normal"}, {"font-weight", "normal"},
		{"font-stretch", "normal"}, {"font-size", ""}, {"line-height", "normal"}, {"font-family", ""}}
	// fontReset is the longhands font only resets, with their initial
	// values, which it has to keep to be written.
	fontReset = [][2]string{{"font-variant-ligatures", "normal"}, {"font-variant-numeric", "normal"},
		{"font-variant-east-asian", "normal"}, {"font-kerning", "auto"}, {"font-optical-sizing", "auto"},
		{"font-variation-settings", "normal"}, {"font-feature-settings", "normal"}, {"font-variant-alternates", "normal"},
		{"font-variant-position", "normal"}, {"font-variant-emoji", "normal"}, {"font-size-adjust", "none"},
		{"font-language-override", "normal"}}
	stretches = [][2]string{{"50%", "ultra-condensed"}, {"62.5%", "extra-condensed"}, {"75%", "condensed"},
		{"87.5%", "semi-condensed"}, {"100%", "normal"}, {"112.5%", "semi-expanded"}, {"125%", "expanded"},
		{"150%", "extra-expanded"}, {"200%", "ultra-expanded"}}
)

// stretchKeyword is the keyword of font-stretch value v, if it has one.
func stretchKeyword(v string) (string, bool) {
	for _, s := range stretches {
		if eq(v, s[0]) || eq(v, s[1]) {
			return s[1], true
		}
	}
	return "", false
}

func font() *shorthand {
	return &shorthand{name: "font", longs: fontLongs,
		parse: func(ps []string, ok Valid) []Decl {
			var style, caps, weight, stretch string
			set, i := 0, 0
			for ; i < len(ps); i++ {
				p := ps[i]
				switch {
				case eq(p, "normal"):
				case style == "" && is(p, "italic", "oblique"):
					style = p
					if eq(p, "oblique") && i+1 < len(ps) && i+2 < len(ps) && ok("font-style", "oblique "+ps[i+1]) {
						style += " " + ps[i+1]
						i++
					}
				case caps == "" && eq(p, "small-caps"):
					caps = p
				case weight == "" && (is(p, "bold", "bolder", "lighter") || number(p)) && ok("font-weight", p):
					weight = p
				case stretch == "" && !strings.HasSuffix(p, "%"):
					if _, good := stretchKeyword(p); !good {
						goto size
					}
					stretch = p
				default:
					goto size
				}
				if set++; set > 4 {
					return nil
				}
			}
		size:
			if i >= len(ps) || !ok("font-size", ps[i]) {
				return nil
			}
			size, lh := ps[i], "normal"
			i++
			if i < len(ps) && ps[i] == "/" {
				if i+1 >= len(ps) || !ok("line-height", ps[i+1]) {
					return nil
				}
				lh = ps[i+1]
				i += 2
			}
			family := join(ps[i:])
			if family == "" || !ok("font-family", family) {
				return nil
			}
			given := map[string]string{"font-style": style, "font-variant-caps": caps, "font-weight": weight,
				"font-stretch": stretch, "font-size": size, "line-height": lh, "font-family": family}
			out := make([]Decl, len(fontParsed))
			for k, f := range fontParsed {
				v := given[f[0]]
				if v == "" {
					v = f[1]
				}
				out[k] = Decl{Name: f[0], Value: v}
			}
			return out
		},
		text: func(get func(string) string) string {
			for _, r := range fontReset {
				if !eq(get(r[0]), r[1]) {
					return ""
				}
			}
			if c := get("font-variant-caps"); !eq(c, "normal") && !eq(c, "small-caps") {
				return ""
			}
			stretch, good := stretchKeyword(get("font-stretch"))
			if !good {
				return ""
			}
			var out []string
			for _, v := range []string{get("font-style"), get("font-variant-caps"), get("font-weight"), stretch} {
				if !eq(v, "normal") {
					out = append(out, v)
				}
			}
			out = append(out, get("font-size"))
			if lh := get("line-height"); !eq(lh, "normal") {
				out = append(out, "/", lh)
			}
			return strings.Join(append(out, get("font-family")), " ")
		},
	}
}

// variantLongs are font-variant's longhands, in Chrome's order, and
// variantGroups the keywords of each, by group: a value takes one keyword
// of a group at most.
var (
	variantLongs = []string{"font-variant-ligatures", "font-variant-caps", "font-variant-alternates",
		"font-variant-numeric", "font-variant-east-asian", "font-variant-position", "font-variant-emoji"}
	variantGroups = [][][]string{
		{{"common-ligatures", "no-common-ligatures"}, {"discretionary-ligatures", "no-discretionary-ligatures"},
			{"historical-ligatures", "no-historical-ligatures"}, {"contextual", "no-contextual"}},
		{{"small-caps", "all-small-caps", "petite-caps", "all-petite-caps", "unicase", "titling-caps"}},
		{{"historical-forms"}},
		{{"lining-nums", "oldstyle-nums"}, {"proportional-nums", "tabular-nums"},
			{"diagonal-fractions", "stacked-fractions"}, {"ordinal"}, {"slashed-zero"}},
		{{"jis78", "jis83", "jis90", "jis04", "simplified", "traditional"}, {"full-width", "proportional-width"}, {"ruby"}},
		{{"sub", "super"}},
		{{"text", "emoji", "unicode"}},
	}
)

// variantKeywords writes parts ps of a value of font-variant longhand name
// as Chrome does: its keywords in lower case, and font-variant-east-asian's
// in their groups' order.
func variantKeywords(name string, ps []string) {
	for i, p := range ps {
		if ident(p) {
			ps[i] = strings.ToLower(p)
		}
	}
	if name != "font-variant-east-asian" {
		return
	}
	group := func(p string) int {
		for g, kws := range variantGroups[4] {
			if has(kws, p) {
				return g
			}
		}
		return len(variantGroups[4])
	}
	slices.SortStableFunc(ps, func(a, b string) int { return group(a) - group(b) })
}

// fontVariant is the font-variant shorthand. Its parser sets the
// longhands in another order than they serialize in, and east asian
// keywords are kept in their groups' order, the others as given.
func fontVariant() *shorthand {
	return &shorthand{name: "font-variant", longs: variantLongs,
		parse: func(ps []string, _ Valid) []Decl {
			vs := make([]string, len(variantLongs))
			switch {
			case len(ps) == 1 && eq(ps[0], "normal"):
			case len(ps) == 1 && eq(ps[0], "none"):
				vs[0] = "none"
			default:
				var words [7][]string
				var east [3]string
				used := map[[2]int]bool{}
			next:
				for _, p := range ps {
					for l, groups := range variantGroups {
						for g, kws := range groups {
							for _, k := range kws {
								if !eq(p, k) {
									continue
								}
								if used[[2]int{l, g}] {
									return nil
								}
								used[[2]int{l, g}] = true
								if l == 4 {
									east[g] = k
								} else {
									words[l] = append(words[l], k)
								}
								continue next
							}
						}
					}
					return nil
				}
				for _, k := range east {
					if k != "" {
						words[4] = append(words[4], k)
					}
				}
				for l := range vs {
					vs[l] = strings.Join(words[l], " ")
				}
			}
			for l := range vs {
				if vs[l] == "" {
					vs[l] = "normal"
				}
			}
			return decls([]string{variantLongs[0], variantLongs[3], variantLongs[4], variantLongs[1], variantLongs[2],
				variantLongs[5], variantLongs[6]}, vs[0], vs[3], vs[4], vs[1], vs[2], vs[5], vs[6])
		},
		text: func(get func(string) string) string {
			var out []string
			for _, l := range variantLongs {
				if v := get(l); !eq(v, "normal") {
					out = append(out, v)
				}
			}
			switch {
			case len(out) == 0:
				return "normal"
			case len(out) > 1 && eq(get(variantLongs[0]), "none"):
				return ""
			}
			return strings.Join(out, " ")
		},
	}
}

// layers is the values of each layer of a layered shorthand's longhands
// longs: the items of each one's list, padded with initial to the
// number of layers of the longest, the last but for those singles.
func layers(get func(string) string, longs []string, singles ...string) [][]string {
	n := 1
	lists := make([][]string, len(longs))
	for k, l := range longs {
		lists[k] = list(get(l))
		if !has(singles, l) {
			n = max(n, len(lists[k]))
		}
	}
	out := make([][]string, n)
	for i := range out {
		out[i] = make([]string, len(longs))
		for k, l := range longs {
			switch {
			case has(singles, l):
				if i == n-1 {
					out[i][k] = lists[k][0]
				}
			case i < len(lists[k]):
				out[i][k] = lists[k][i]
			}
		}
	}
	return out
}

var bgLongs = []string{"background-image", "background-position-x", "background-position-y", "background-size",
	"background-repeat", "background-attachment", "background-origin", "background-clip", "background-color"}

func background() *shorthand {
	return &shorthand{name: "background", longs: bgLongs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			ls := items(ps)
			vs := make([][]string, len(bgLongs))
			for li, layer := range ls {
				var v [9]string
				for i := 0; i < len(layer); {
					p := layer[i]
					if v[0] == "" && ok("background-image", p) {
						v[0], i = p, i+1
						continue
					}
					if v[1] == "" {
						if j := longest(layer, i, 4, func(s string) bool { return ok("background-position", s) }); j > i {
							x, y := position(layer[i:j])
							v[1], v[2], i = x, y, j
							if i < len(layer) && layer[i] == "/" {
								k := longest(layer, i+1, 2, func(s string) bool { return ok("background-size", s) })
								if k <= i+1 {
									return nil
								}
								v[3], i = join(layer[i+1:k]), k
							}
							continue
						}
					}
					if v[4] == "" {
						if j := longest(layer, i, 2, func(s string) bool { return ok("background-repeat", s) }); j > i {
							v[4], i = join(layer[i:j]), j
							continue
						}
					}
					switch {
					case v[5] == "" && is(p, "scroll", "fixed", "local"):
						v[5] = p
					case v[6] == "" && is(p, "border-box", "padding-box", "content-box"):
						v[6] = p
					case v[7] == "" && v[6] != "" && is(p, "border-box", "padding-box", "content-box", "text"):
						v[7] = p
					case v[8] == "" && li == len(ls)-1 && ok("background-color", p):
						v[8] = p
					default:
						return nil
					}
					i++
				}
				if len(layer) == 0 {
					return nil
				}
				if v[7] == "" {
					v[7] = v[6]
				}
				for k := range 8 {
					vs[k] = append(vs[k], orInitial(v[k]))
				}
				if li == len(ls)-1 {
					vs[8] = []string{orInitial(v[8])}
				}
			}
			out := make([]Decl, len(bgLongs))
			for k, l := range bgLongs {
				out[k] = Decl{Name: l, Value: strings.Join(vs[k], ", ")}
			}
			return out
		},
		text: func(get func(string) string) string {
			var out []string
			for _, v := range layers(get, bgLongs, "background-color") {
				var l []string
				def := func(v string, initials ...string) bool { return v == "" || initial(v) || is(v, initials...) }
				if !def(v[0], "none") {
					l = append(l, v[0])
				}
				pos := !(def(v[1], "0%") && def(v[2], "0%"))
				if pos {
					l = append(l, positionText(v[1], v[2]))
				}
				if !def(v[3], "auto") {
					if !pos {
						l = append(l, "0% 0%")
					}
					l = append(l, "/", v[3])
				}
				if !def(v[4], "repeat") {
					l = append(l, v[4])
				}
				if !def(v[5], "scroll") {
					l = append(l, v[5])
				}
				o, c := strings.ToLower(v[6]), strings.ToLower(v[7])
				if def(o) {
					o = "padding-box"
				}
				if def(c) {
					c = "border-box"
				}
				if o != "padding-box" || c != "border-box" {
					l = append(l, o)
					if c != o {
						l = append(l, c)
					}
				}
				if !def(v[8], "transparent") {
					l = append(l, v[8])
				}
				if len(l) == 0 {
					l = []string{"none"}
				}
				out = append(out, strings.Join(l, " "))
			}
			return strings.Join(out, ", ")
		},
	}
}

var maskLongs = []string{"mask-image", "-webkit-mask-position-x", "-webkit-mask-position-y", "mask-size", "mask-repeat",
	"mask-origin", "mask-clip", "mask-composite", "mask-mode"}

// maskInitial is the value the mask shorthand gives each of maskLongs it
// leaves out, as Chrome's does.
var maskInitial = []string{"none", "0%", "0%", "auto", "repeat", "border-box", "border-box", "add", "match-source"}

func mask() *shorthand {
	return &shorthand{name: "mask", longs: maskLongs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			vs := make([][]string, len(maskLongs))
			for _, layer := range items(ps) {
				if len(layer) == 0 {
					return nil
				}
				var v [9]string
				for i := 0; i < len(layer); {
					p := layer[i]
					if v[0] == "" && ok("mask-image", p) {
						v[0], i = p, i+1
						continue
					}
					if v[1] == "" {
						if j := longest(layer, i, 4, func(s string) bool { return ok("background-position", s) }); j > i {
							x, y := position(layer[i:j])
							v[1], v[2], i = x, y, j
							if i < len(layer) && layer[i] == "/" {
								k := longest(layer, i+1, 2, func(s string) bool { return ok("mask-size", s) })
								if k <= i+1 {
									return nil
								}
								v[3], i = join(layer[i+1:k]), k
							}
							continue
						}
					}
					if v[4] == "" {
						if j := longest(layer, i, 2, func(s string) bool { return ok("mask-repeat", s) }); j > i {
							v[4], i = join(layer[i:j]), j
							continue
						}
					}
					box := is(p, "border-box", "padding-box", "content-box", "fill-box", "stroke-box", "view-box")
					switch {
					case v[6] == "" && is(p, "no-clip"):
						v[6] = p
					case v[5] == "" && box:
						v[5] = p
					case v[6] == "" && box:
						v[6] = p
					case v[7] == "" && is(p, "add", "subtract", "intersect", "exclude"):
						v[7] = p
					case v[8] == "" && is(p, "alpha", "luminance", "match-source"):
						v[8] = p
					default:
						return nil
					}
					i++
				}
				if v[6] == "" {
					v[6] = v[5]
				}
				for k := range v {
					if v[k] == "" {
						v[k] = maskInitial[k]
					}
					vs[k] = append(vs[k], strings.ToLower(v[k]))
				}
				vs[0][len(vs[0])-1] = v[0]
			}
			out := make([]Decl, len(maskLongs))
			for k, l := range maskLongs {
				out[k] = Decl{Name: l, Value: strings.Join(vs[k], ", ")}
			}
			return out
		},
		text: func(get func(string) string) string {
			var out []string
			for _, v := range layers(get, maskLongs) {
				def := func(k int) bool { return v[k] == "" || initial(v[k]) || eq(v[k], maskInitial[k]) }
				var l []string
				if !def(0) {
					l = append(l, v[0])
				}
				pos := !def(1) || !def(2)
				if pos {
					l = append(l, positionText(v[1], v[2]))
				}
				if !def(3) {
					if !pos {
						l = append(l, "0% 0%")
					}
					l = append(l, "/", v[3])
				}
				if !def(4) {
					l = append(l, v[4])
				}
				o, c := v[5], v[6]
				if def(5) {
					o = "border-box"
				}
				if def(6) {
					c = "border-box"
				}
				switch {
				case eq(o, c):
					if !eq(o, "border-box") {
						l = append(l, o)
					}
				case eq(o, "border-box") && eq(c, "no-clip"):
					l = append(l, c)
				default:
					l = append(l, o, c)
				}
				if !def(7) {
					l = append(l, v[7])
				}
				if !def(8) {
					l = append(l, v[8])
				}
				if len(l) == 0 {
					l = []string{"none"}
				}
				out = append(out, strings.Join(l, " "))
			}
			return strings.Join(out, ", ")
		},
	}
}

// axisPercents is a list of background-position-x or -y values with
// their keywords as the percentages Chrome writes them as.
func axisPercents(v string) string {
	ps := split(v)
	for i, p := range ps {
		switch {
		case is(p, "left", "top"):
			ps[i] = "0%"
		case is(p, "center"):
			ps[i] = "50%"
		case is(p, "right", "bottom"):
			ps[i] = "100%"
		}
	}
	return join(ps)
}

// positions is the shorthand name of a list of positions, made of
// longhands x and y.
func positions(name, x, y string) *shorthand {
	return &shorthand{name: name, longs: []string{x, y}, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			var xs, ys []string
			for _, it := range items(ps) {
				a, b := position(it)
				if len(it) == 0 || b == "" {
					return nil
				}
				xs, ys = append(xs, a), append(ys, b)
			}
			return decls([]string{x, y}, strings.Join(xs, ", "), strings.Join(ys, ", "))
		},
		text: func(get func(string) string) string {
			xs, ys := list(get(x)), list(get(y))
			if len(xs) != len(ys) {
				return ""
			}
			out := make([]string, len(xs))
			for i := range xs {
				out[i] = positionText(xs[i], ys[i])
			}
			return strings.Join(out, ", ")
		},
	}
}

// longest is the end of the longest run of ps from i, at most n long and
// with no slash or comma, that f takes; i if none.
func longest(ps []string, i, n int, f func(string) bool) int {
	for j := min(len(ps), i+n); j > i; j-- {
		if has(ps[i:j], "/") || has(ps[i:j], ",") {
			continue
		}
		if f(join(ps[i:j])) {
			return j
		}
	}
	return i
}

// position is a <bg-position>'s horizontal and vertical parts.
func position(ps []string) (x, y string) {
	horiz := func(p string) bool { return is(p, "left", "right") }
	vert := func(p string) bool { return is(p, "top", "bottom") }
	switch len(ps) {
	case 1:
		switch p := ps[0]; {
		case vert(p):
			return "center", p
		case eq(p, "center"):
			return p, p
		}
		return ps[0], "center"
	case 2:
		if vert(ps[0]) || horiz(ps[1]) {
			return ps[1], ps[0]
		}
		return ps[0], ps[1]
	}
	var groups [][]string
	for _, p := range ps {
		if horiz(p) || vert(p) || eq(p, "center") || len(groups) == 0 {
			groups = append(groups, []string{p})
		} else {
			groups[len(groups)-1] = append(groups[len(groups)-1], p)
		}
	}
	if len(groups) != 2 {
		return join(ps), ""
	}
	a, b := join(groups[0]), join(groups[1])
	if vert(groups[0][0]) || horiz(groups[1][0]) {
		return b, a
	}
	return a, b
}

// positionText is the <bg-position> of horizontal and vertical parts x
// and y, an offset alone given the edge it is from where the other part
// has one.
func positionText(x, y string) string {
	if initial(x) {
		x = "0%"
	}
	if initial(y) {
		y = "0%"
	}
	xs, ys := len(split(x)) == 2, len(split(y)) == 2
	keyword := func(v string) bool { return is(v, "left", "right", "top", "bottom", "center") }
	if xs != ys {
		if !xs && !keyword(x) {
			x = "left " + x
		}
		if !ys && !keyword(y) {
			y = "top " + y
		}
	}
	return x + " " + y
}

var (
	transLongs  = []string{"transition-property", "transition-duration", "transition-timing-function", "transition-delay", "transition-behavior"}
	transParsed = []string{"transition-behavior", "transition-duration", "transition-timing-function", "transition-delay", "transition-property"}
)

// easing reports whether v is an <easing-function>.
func easing(v string, ok Valid) bool {
	return is(v, "ease", "linear", "ease-in", "ease-out", "ease-in-out", "step-start", "step-end") ||
		strings.Contains(v, "(") && ok("transition-timing-function", v)
}

func transition() *shorthand {
	return &shorthand{name: "transition", longs: transLongs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			ls := items(ps)
			vs := make(map[string][]string)
			for _, layer := range ls {
				var prop, dur, ease, delay, beh string
				for _, p := range layer {
					switch {
					case isTime(p) && dur == "":
						dur = p
					case isTime(p) && delay == "":
						delay = p
					case ease == "" && easing(p, ok):
						ease = p
					case beh == "" && is(p, "normal", "allow-discrete"):
						beh = p
					case prop == "" && ident(p) && !(eq(p, "none") && len(ls) > 1):
						prop = p
					default:
						return nil
					}
				}
				if len(layer) == 0 {
					return nil
				}
				for l, v := range map[string]string{"transition-property": prop, "transition-duration": dur,
					"transition-timing-function": ease, "transition-delay": delay, "transition-behavior": beh} {
					if v == "" {
						v = map[string]string{"transition-property": "all", "transition-duration": "0s",
							"transition-timing-function": "ease", "transition-delay": "0s", "transition-behavior": "normal"}[l]
					}
					vs[l] = append(vs[l], v)
				}
			}
			out := make([]Decl, len(transParsed))
			for k, l := range transParsed {
				out[k] = Decl{Name: l, Value: strings.Join(vs[l], ", ")}
			}
			return out
		},
		text: func(get func(string) string) string {
			var out []string
			for _, v := range layers(get, transLongs) {
				var l []string
				for k, x := range v {
					switch {
					case x == "" || initial(x):
					case k == 0 && eq(x, "all"), k == 1 && zeroTime(x), k == 2 && eq(x, "ease"), k == 3 && zeroTime(x), k == 4 && eq(x, "normal"):
					default:
						l = append(l, x)
					}
				}
				if len(l) == 0 {
					l = []string{"all"}
				}
				out = append(out, strings.Join(l, " "))
			}
			return strings.Join(out, ", ")
		},
	}
}

var animLongs = []string{"animation-duration", "animation-timing-function", "animation-delay", "animation-iteration-count",
	"animation-direction", "animation-fill-mode", "animation-play-state", "animation-name", "animation-timeline",
	"animation-range-start", "animation-range-end"}

var animInitial = []string{"auto", "ease", "0s", "1", "normal", "none", "running", "none", "auto", "normal", "normal"}

func animation() *shorthand {
	return &shorthand{name: "animation", longs: animLongs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			ls := items(ps)
			vs := make([][]string, len(animLongs))
			for _, layer := range ls {
				if len(layer) == 0 {
					return nil
				}
				var v [8]string
				for _, p := range layer {
					switch {
					case isTime(p) && v[0] == "":
						v[0] = p
					case v[1] == "" && easing(p, ok):
						v[1] = p
					case isTime(p) && v[2] == "":
						v[2] = p
					case v[3] == "" && (eq(p, "infinite") || number(p)):
						v[3] = p
					case v[4] == "" && is(p, "normal", "reverse", "alternate", "alternate-reverse"):
						v[4] = p
					case v[5] == "" && is(p, "none", "forwards", "backwards", "both"):
						v[5] = p
					case v[6] == "" && is(p, "running", "paused"):
						v[6] = p
					case v[7] == "" && (ident(p) || strings.HasPrefix(p, `"`)):
						v[7] = p
					default:
						return nil
					}
				}
				for k := range animLongs {
					x := animInitial[k]
					if k < len(v) && v[k] != "" {
						x = v[k]
					}
					vs[k] = append(vs[k], x)
				}
			}
			out := make([]Decl, len(animLongs))
			for k, l := range animLongs {
				out[k] = Decl{Name: l, Value: strings.Join(vs[k], ", ")}
			}
			return out
		},
		text: func(get func(string) string) string {
			var out []string
			for i, v := range layers(get, animLongs) {
				var l []string
				for k, x := range v {
					if k >= 8 {
						if x != "" && !initial(x) && (!eq(x, animInitial[k]) || i > 0) {
							return ""
						}
						continue
					}
					if x == "" {
						continue
					}
					if initial(x) {
						x = animInitial[k]
					}
					l = append(l, x)
				}
				out = append(out, strings.Join(l, " "))
			}
			return strings.Join(out, ", ")
		},
	}
}
