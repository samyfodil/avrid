package cssom

import "strings"

func init() {
	register(
		quad("margin", "margin-top", "margin-right", "margin-bottom", "margin-left"),
		quad("padding", "padding-top", "padding-right", "padding-bottom", "padding-left"),
		quad("inset", "top", "right", "bottom", "left"),
		quad("scroll-margin", "scroll-margin-top", "scroll-margin-right", "scroll-margin-bottom", "scroll-margin-left"),
		quad("scroll-padding", "scroll-padding-top", "scroll-padding-right", "scroll-padding-bottom", "scroll-padding-left"),
		quad("border-width", "border-top-width", "border-right-width", "border-bottom-width", "border-left-width"),
		quad("border-style", "border-top-style", "border-right-style", "border-bottom-style", "border-left-style"),
		quad("border-color", "border-top-color", "border-right-color", "border-bottom-color", "border-left-color"),
		pair("margin-block", "margin-block-start", "margin-block-end"),
		pair("margin-inline", "margin-inline-start", "margin-inline-end"),
		pair("padding-block", "padding-block-start", "padding-block-end"),
		pair("padding-inline", "padding-inline-start", "padding-inline-end"),
		pair("inset-block", "inset-block-start", "inset-block-end"),
		pair("inset-inline", "inset-inline-start", "inset-inline-end"),
		pair("scroll-margin-block", "scroll-margin-block-start", "scroll-margin-block-end"),
		pair("scroll-margin-inline", "scroll-margin-inline-start", "scroll-margin-inline-end"),
		pair("scroll-padding-block", "scroll-padding-block-start", "scroll-padding-block-end"),
		pair("scroll-padding-inline", "scroll-padding-inline-start", "scroll-padding-inline-end"),
		pair("border-block-width", "border-block-start-width", "border-block-end-width"),
		pair("border-block-style", "border-block-start-style", "border-block-end-style"),
		pair("border-block-color", "border-block-start-color", "border-block-end-color"),
		pair("border-inline-width", "border-inline-start-width", "border-inline-end-width"),
		pair("border-inline-style", "border-inline-start-style", "border-inline-end-style"),
		pair("border-inline-color", "border-inline-start-color", "border-inline-end-color"),
		pair("gap", "row-gap", "column-gap"),
		pair("overflow", "overflow-x", "overflow-y"),
		pair("overscroll-behavior", "overscroll-behavior-x", "overscroll-behavior-y"),
		pair("place-content", "align-content", "justify-content"),
		pair("place-items", "align-items", "justify-items"),
		pair("place-self", "align-self", "justify-self"),
		side("border-top", true), side("border-right", true), side("border-bottom", true), side("border-left", true),
		side("border-block-start", false), side("border-block-end", false),
		side("border-inline-start", false), side("border-inline-end", false),
		border(), borders("border-block"), borders("border-inline"), borderImage(),
		parts("outline", "outline-color", "outline-style", "outline-width"),
		parts("column-rule", "column-rule-width", "column-rule-style", "column-rule-color"),
		parts("-webkit-text-stroke", "-webkit-text-stroke-width", "-webkit-text-stroke-color"),
		parts("text-emphasis", "text-emphasis-style", "text-emphasis-color"),
		listStyle(), textDecoration(), whiteSpace(), textWrap(),
		radius(), flex(), flexFlow(), columns(), container(),
		gridLine("grid-row"), gridLine("grid-column"), gridArea(),
		font(), fontVariant(), background(), transition(), animation(), mask(),
		positions("background-position", "background-position-x", "background-position-y"),
		positions("mask-position", "-webkit-mask-position-x", "-webkit-mask-position-y"),
	)
}

// decls is the declarations giving longhands names values vs.
func decls(names []string, vs ...string) []Decl {
	out := make([]Decl, len(names))
	for i, n := range names {
		out[i] = Decl{Name: n, Value: vs[i]}
	}
	return out
}

// orInitial is v, or initial for a longhand left out.
func orInitial(v string) string {
	if v == "" {
		return "initial"
	}
	return v
}

func eq(a, b string) bool { return strings.EqualFold(a, b) }

// quad is a shorthand of the four sides' longhands, top, right, bottom
// and left, given one to four values.
func quad(name string, longs ...string) *shorthand {
	return &shorthand{name: name, longs: longs,
		parse: func(ps []string, ok Valid) []Decl {
			if len(ps) < 1 || len(ps) > 4 {
				return nil
			}
			for i, p := range ps {
				if !ok(longs[i], p) {
					return nil
				}
			}
			t := ps[0]
			r, b := t, t
			if len(ps) > 1 {
				r = ps[1]
			}
			if len(ps) > 2 {
				b = ps[2]
			}
			l := r
			if len(ps) > 3 {
				l = ps[3]
			}
			return decls(longs, t, r, b, l)
		},
		text: func(get func(string) string) string {
			return fourValues(get(longs[0]), get(longs[1]), get(longs[2]), get(longs[3]))
		},
	}
}

// fourValues is the sides' values t, r, b and l as written for all four:
// each only where the one it would default to differs.
func fourValues(t, r, b, l string) string {
	showL := !eq(r, l)
	showB := !eq(t, b) || showL
	showR := !eq(t, r) || showB
	out := t
	if showR {
		out += " " + r
	}
	if showB {
		out += " " + b
	}
	if showL {
		out += " " + l
	}
	return out
}

// pair is a shorthand of two longhands given one value for both or one
// for each.
func pair(name, a, b string) *shorthand {
	return &shorthand{name: name, longs: []string{a, b},
		parse: func(ps []string, ok Valid) []Decl {
			if all := join(ps); ok(a, all) && ok(b, all) {
				return decls([]string{a, b}, all, all)
			}
			for k := 1; k < len(ps); k++ {
				x, y := join(ps[:k]), join(ps[k:])
				if ok(a, x) && ok(b, y) {
					return decls([]string{a, b}, x, y)
				}
			}
			return nil
		},
		text: func(get func(string) string) string {
			x, y := get(a), get(b)
			if eq(x, y) {
				return x
			}
			return x + " " + y
		},
	}
}

// anyOrder gives each of components ps, in turn, to the first of longs
// not given a value yet that takes it, as long a run of them as it takes,
// and fails where none takes one.
func anyOrder(ps []string, longs []string, ok Valid) ([]string, bool) {
	vs := make([]string, len(longs))
	for i := 0; i < len(ps); {
		taken := false
		for k, l := range longs {
			if vs[k] != "" {
				continue
			}
			for j := len(ps); j > i; j-- {
				if has(ps[i:j], "/") || has(ps[i:j], ",") {
					continue
				}
				if v := join(ps[i:j]); ok(l, v) {
					vs[k], i, taken = v, j, true
					break
				}
			}
			if taken {
				break
			}
		}
		if !taken {
			return nil, false
		}
	}
	return vs, true
}

// parts is a shorthand of longhands given in any order, those left out
// initial, written in order but those initial.
func parts(name string, longs ...string) *shorthand {
	return &shorthand{name: name, longs: longs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			vs, good := anyOrder(ps, longs, ok)
			if !good {
				return nil
			}
			for i := range vs {
				vs[i] = orInitial(vs[i])
			}
			return decls(longs, vs...)
		},
		text: func(get func(string) string) string {
			var out []string
			for _, l := range longs {
				if v := get(l); !initial(v) {
					out = append(out, v)
				}
			}
			return strings.Join(out, " ")
		},
	}
}

// borderValues is a border's width, style and color as a shorthand
// writes them: but those initial.
func borderValues(w, s, c string) string {
	var out []string
	for i, v := range [3]string{w, s, c} {
		if initial(v) || eq(v, [3]string{"medium", "none", "currentcolor"}[i]) {
			continue
		}
		out = append(out, v)
	}
	return strings.Join(out, " ")
}

// side is shorthand name of a border side's width, style and color.
func side(name string, physical bool) *shorthand {
	longs := []string{name + "-width", name + "-style", name + "-color"}
	sh := parts(name, longs...)
	if physical {
		sh.text = func(get func(string) string) string {
			return borderValues(get(longs[0]), get(longs[1]), get(longs[2]))
		}
	}
	return sh
}

var borderImageInitial = map[string]string{
	"border-image-source": "none", "border-image-slice": "100%", "border-image-width": "1",
	"border-image-outset": "0", "border-image-repeat": "stretch",
}

var borderImageLongs = []string{"border-image-source", "border-image-slice", "border-image-width", "border-image-outset", "border-image-repeat"}

// sidesText is the border shorthand of the sides' width, style and color
// longhands ws, ss and cs: their values where all sides share them.
func sidesText(get func(string) string, ws, ss, cs []string) string {
	var v [3]string
	for k, group := range [3][]string{ws, ss, cs} {
		v[k] = get(group[0])
		for _, l := range group[1:] {
			if !eq(get(l), v[k]) {
				return ""
			}
		}
	}
	return borderValues(v[0], v[1], v[2])
}

func border() *shorthand {
	sides := []string{"top", "right", "bottom", "left"}
	var ws, ss, cs, longs []string
	for _, s := range sides {
		ws = append(ws, "border-"+s+"-width")
		ss = append(ss, "border-"+s+"-style")
		cs = append(cs, "border-"+s+"-color")
		longs = append(longs, "border-"+s+"-color", "border-"+s+"-style", "border-"+s+"-width")
	}
	longs = append(longs, borderImageLongs...)
	return &shorthand{name: "border", longs: longs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			vs, good := anyOrder(ps, []string{"border-top-width", "border-top-style", "border-top-color"}, ok)
			if !good {
				return nil
			}
			var out []Decl
			for k, group := range [3][]string{ws, ss, cs} {
				for _, l := range group {
					out = append(out, Decl{Name: l, Value: orInitial(vs[k])})
				}
			}
			for _, l := range borderImageLongs {
				out = append(out, Decl{Name: l, Value: "initial"})
			}
			return out
		},
		text: func(get func(string) string) string {
			for _, l := range borderImageLongs {
				if v := get(l); !initial(v) && !eq(v, borderImageInitial[l]) {
					return ""
				}
			}
			return sidesText(get, ws, ss, cs)
		},
	}
}

// borders is border-block or border-inline.
func borders(name string) *shorthand {
	s, e := name+"-start", name+"-end"
	ws := []string{s + "-width", e + "-width"}
	ss := []string{s + "-style", e + "-style"}
	cs := []string{s + "-color", e + "-color"}
	return &shorthand{name: name, initial: true,
		longs: []string{s + "-color", s + "-style", s + "-width", e + "-color", e + "-style", e + "-width"},
		parse: func(ps []string, ok Valid) []Decl {
			vs, good := anyOrder(ps, []string{ws[0], ss[0], cs[0]}, ok)
			if !good {
				return nil
			}
			w, st, c := orInitial(vs[0]), orInitial(vs[1]), orInitial(vs[2])
			return decls([]string{ws[0], ws[1], ss[0], ss[1], cs[0], cs[1]}, w, w, st, st, c, c)
		},
		text: func(get func(string) string) string { return sidesText(get, ws, ss, cs) },
	}
}

// borderImage is border-image: a source, a slice optionally followed by /
// and a width and / and an outset, and a repeat, in any order.
func borderImage() *shorthand {
	return &shorthand{name: "border-image", longs: borderImageLongs,
		parse: func(ps []string, ok Valid) []Decl {
			var v [5]string
			run := func(i, n int, name string) int {
				return longest(ps, i, n, func(s string) bool { return ok(name, s) })
			}
			for i := 0; i < len(ps); {
				if v[0] == "" && ok("border-image-source", ps[i]) {
					v[0], i = ps[i], i+1
					continue
				}
				j := i
				if v[1] == "" {
					j = run(i, 5, "border-image-slice")
				}
				if j > i {
					v[1], i = join(ps[i:j]), j
					if i < len(ps) && ps[i] == "/" {
						if k := run(i+1, 4, "border-image-width"); k > i+1 {
							v[2], i = join(ps[i+1:k]), k
						} else {
							i++
						}
						if i < len(ps) && ps[i] == "/" {
							k := run(i+1, 4, "border-image-outset")
							if k <= i+1 {
								return nil
							}
							v[3], i = join(ps[i+1:k]), k
						} else if v[2] == "" {
							return nil
						}
					}
					continue
				}
				if v[4] == "" {
					if j := run(i, 2, "border-image-repeat"); j > i {
						v[4], i = join(ps[i:j]), j
						continue
					}
				}
				return nil
			}
			if v == [5]string{} {
				return nil
			}
			for k, l := range borderImageLongs {
				if v[k] == "" {
					v[k] = borderImageInitial[l]
				}
			}
			return decls(borderImageLongs, v[:]...)
		},
		text: func(get func(string) string) string {
			return get("border-image-source") + " " + get("border-image-slice") + " / " + get("border-image-width") +
				" / " + get("border-image-outset") + " " + get("border-image-repeat")
		},
	}
}

func listStyle() *shorthand {
	longs := []string{"list-style-position", "list-style-image", "list-style-type"}
	sh := parts("list-style", longs...)
	sh.parse = func(ps []string, ok Valid) []Decl {
		var rest []string
		nones := 0
		for _, p := range ps {
			if eq(p, "none") {
				nones++
				continue
			}
			rest = append(rest, p)
		}
		vs, good := anyOrder(rest, longs, ok)
		if !good || nones > 2 {
			return nil
		}
		for ; nones > 0; nones-- {
			switch {
			case vs[2] == "":
				vs[2] = "none"
			case vs[1] == "":
				vs[1] = "none"
			default:
				return nil
			}
		}
		for i := range vs {
			vs[i] = orInitial(vs[i])
		}
		return decls(longs, vs...)
	}
	return sh
}

func textDecoration() *shorthand {
	longs := []string{"text-decoration-line", "text-decoration-thickness", "text-decoration-style", "text-decoration-color"}
	sh := parts("text-decoration", longs...)
	omit := [4]string{"none", "auto", "solid", "currentcolor"}
	sh.text = func(get func(string) string) string {
		var out []string
		for i, l := range longs {
			if v := get(l); !initial(v) && !eq(v, omit[i]) {
				out = append(out, v)
			}
		}
		if len(out) == 0 {
			return "none"
		}
		return strings.Join(out, " ")
	}
	return sh
}

// keywords is a Valid of properties that take one of given keywords.
func keywords(sets map[string][]string) Valid {
	return func(name, v string) bool { return is(v, sets[name]...) }
}

func whiteSpace() *shorthand {
	longs := []string{"white-space-collapse", "text-wrap-mode"}
	words := keywords(map[string][]string{
		"white-space-collapse": {"collapse", "preserve", "preserve-breaks", "break-spaces"},
		"text-wrap-mode":       {"wrap", "nowrap"},
	})
	named := [][3]string{
		{"normal", "collapse", "wrap"}, {"pre", "preserve", "nowrap"}, {"pre-wrap", "preserve", "wrap"},
		{"pre-line", "preserve-breaks", "wrap"}, {"nowrap", "collapse", "nowrap"}, {"break-spaces", "break-spaces", "wrap"},
	}
	return &shorthand{name: "white-space", longs: longs, initial: true,
		parse: func(ps []string, _ Valid) []Decl {
			if len(ps) == 1 {
				for _, n := range named {
					if eq(ps[0], n[0]) {
						return decls(longs, n[1], n[2])
					}
				}
			}
			vs, good := anyOrder(ps, longs, words)
			if !good {
				return nil
			}
			return decls(longs, orInitial(vs[0]), orInitial(vs[1]))
		},
		text: func(get func(string) string) string {
			c, w := strings.ToLower(get(longs[0])), strings.ToLower(get(longs[1]))
			if initial(c) {
				c = "collapse"
			}
			if initial(w) {
				w = "wrap"
			}
			for _, n := range named {
				if c == n[1] && w == n[2] {
					return n[0]
				}
			}
			var out []string
			if c != "collapse" {
				out = append(out, c)
			}
			if w != "wrap" {
				out = append(out, w)
			}
			return strings.Join(out, " ")
		},
	}
}

func textWrap() *shorthand {
	longs := []string{"text-wrap-mode", "text-wrap-style"}
	words := keywords(map[string][]string{
		"text-wrap-mode":  {"wrap", "nowrap"},
		"text-wrap-style": {"auto", "balance", "stable", "pretty"},
	})
	return &shorthand{name: "text-wrap", longs: longs, initial: true,
		parse: func(ps []string, _ Valid) []Decl {
			vs, good := anyOrder(ps, longs, words)
			if !good {
				return nil
			}
			return decls(longs, orInitial(vs[0]), orInitial(vs[1]))
		},
		text: func(get func(string) string) string {
			m, s := strings.ToLower(get(longs[0])), strings.ToLower(get(longs[1]))
			if initial(m) {
				m = "wrap"
			}
			if initial(s) {
				s = "auto"
			}
			switch {
			case s == "auto":
				return m
			case m == "wrap":
				return s
			}
			return m + " " + s
		},
	}
}

// corners is the four corners' values of one to four values, as
// border-radius gives them: top-left, top-right, bottom-right and
// bottom-left.
func corners(ps []string) [4]string {
	tl := ps[0]
	tr, br := tl, tl
	if len(ps) > 1 {
		tr = ps[1]
	}
	if len(ps) > 2 {
		br = ps[2]
	}
	bl := tr
	if len(ps) > 3 {
		bl = ps[3]
	}
	return [4]string{tl, tr, br, bl}
}

func radius() *shorthand {
	longs := []string{"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"}
	return &shorthand{name: "border-radius", longs: longs,
		parse: func(ps []string, ok Valid) []Decl {
			h, v := ps, ps
			for i, p := range ps {
				if p == "/" {
					h, v = ps[:i], ps[i+1:]
				}
			}
			for _, group := range [2][]string{h, v} {
				if len(group) < 1 || len(group) > 4 {
					return nil
				}
				for _, p := range group {
					if !ok(longs[0], p) {
						return nil
					}
				}
			}
			hc, vc := corners(h), corners(v)
			var vs [4]string
			for i := range vs {
				vs[i] = hc[i]
				if !eq(hc[i], vc[i]) {
					vs[i] += " " + vc[i]
				}
			}
			return decls(longs, vs[:]...)
		},
		text: func(get func(string) string) string {
			var h, v [4]string
			for i, l := range longs {
				ps := split(get(l))
				if len(ps) == 0 || len(ps) > 2 {
					return ""
				}
				h[i], v[i] = ps[0], ps[len(ps)-1]
			}
			text := func(c [4]string) string {
				showBL := !eq(c[1], c[3])
				showBR := !eq(c[0], c[2]) || showBL
				showTR := !eq(c[0], c[1]) || showBR
				out := c[0]
				if showTR {
					out += " " + c[1]
				}
				if showBR {
					out += " " + c[2]
				}
				if showBL {
					out += " " + c[3]
				}
				return out
			}
			out := text(h)
			if h != v {
				out += " / " + text(v)
			}
			return out
		},
	}
}

func flex() *shorthand {
	longs := []string{"flex-grow", "flex-shrink", "flex-basis"}
	return &shorthand{name: "flex", longs: longs,
		parse: func(ps []string, ok Valid) []Decl {
			if len(ps) == 1 {
				switch {
				case eq(ps[0], "none"):
					return decls(longs, "0", "0", "auto")
				case eq(ps[0], "auto"):
					return decls(longs, "1", "1", "auto")
				}
			}
			var grow, shrink, basis string
			for i := 0; i < len(ps); i++ {
				switch p := ps[i]; {
				case grow == "" && number(p):
					grow = p
					if i+1 < len(ps) && number(ps[i+1]) {
						shrink = ps[i+1]
						i++
					}
				case basis == "" && ok("flex-basis", p):
					basis = p
				default:
					return nil
				}
			}
			if grow == "" {
				grow = "1"
			}
			if shrink == "" {
				shrink = "1"
			}
			if basis == "" {
				basis = "0%"
			}
			return decls(longs, grow, shrink, basis)
		},
		text: func(get func(string) string) string {
			return get(longs[0]) + " " + get(longs[1]) + " " + get(longs[2])
		},
	}
}

func flexFlow() *shorthand {
	longs := []string{"flex-direction", "flex-wrap"}
	return &shorthand{name: "flex-flow", longs: longs,
		parse: func(ps []string, ok Valid) []Decl {
			vs, good := anyOrder(ps, longs, ok)
			if !good {
				return nil
			}
			if vs[0] == "" {
				vs[0] = "row"
			}
			if vs[1] == "" {
				vs[1] = "nowrap"
			}
			return decls(longs, vs...)
		},
		text: func(get func(string) string) string {
			var out []string
			for i, l := range longs {
				if v := get(l); !eq(v, [2]string{"row", "nowrap"}[i]) {
					out = append(out, v)
				}
			}
			if len(out) == 0 {
				return "row"
			}
			return strings.Join(out, " ")
		},
	}
}

func columns() *shorthand {
	longs := []string{"column-width", "column-count"}
	return &shorthand{name: "columns", longs: longs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			if len(ps) < 1 || len(ps) > 2 {
				return nil
			}
			var width, count string
			autos := 0
			for _, p := range ps {
				switch {
				case eq(p, "auto"):
					autos++
				case width == "" && ok("column-width", p):
					width = p
				case count == "" && ok("column-count", p):
					count = p
				default:
					return nil
				}
			}
			if width == "" {
				width = "auto"
			}
			if count == "" {
				count = "auto"
			}
			return decls(longs, width, count)
		},
		text: func(get func(string) string) string {
			w, c := get(longs[0]), get(longs[1])
			wAuto, cAuto := eq(w, "auto") || initial(w), eq(c, "auto") || initial(c)
			switch {
			case wAuto && cAuto:
				return "auto"
			case wAuto:
				return c
			case cAuto:
				return w
			}
			return w + " " + c
		},
	}
}

func container() *shorthand {
	longs := []string{"container-name", "container-type"}
	return &shorthand{name: "container", longs: longs,
		parse: func(ps []string, ok Valid) []Decl {
			names, typ := ps, "normal"
			for i, p := range ps {
				if p == "/" {
					names, typ = ps[:i], join(ps[i+1:])
					if !ok("container-type", typ) {
						return nil
					}
				}
			}
			if len(names) == 0 || !ok("container-name", join(names)) {
				return nil
			}
			return decls(longs, join(names), typ)
		},
		text: func(get func(string) string) string {
			if t := get(longs[1]); !eq(t, "normal") {
				return get(longs[0]) + " / " + t
			}
			return get(longs[0])
		},
	}
}

// slashed is ps split at its slashes.
func slashed(ps []string) [][]string {
	var out [][]string
	from := 0
	for i, p := range ps {
		if p == "/" {
			out = append(out, ps[from:i])
			from = i + 1
		}
	}
	return append(out, ps[from:])
}

// lineName reports whether grid line v is a name alone.
func lineName(v string) bool { return ident(v) && !is(v, "auto", "span") }

// keepsEnd reports whether a grid shorthand writes line end after start:
// left out, end would be start where that is a name, or else auto.
func keepsEnd(start, end string) bool {
	if lineName(start) {
		return !eq(end, start)
	}
	return !eq(end, "auto") && !initial(end)
}

// defaultEnd is the grid line a grid shorthand gives a line it leaves out
// whose start, or other line, is start.
func defaultEnd(start string) string {
	if lineName(start) {
		return start
	}
	return "auto"
}

func gridLine(name string) *shorthand {
	longs := []string{name + "-start", name + "-end"}
	return &shorthand{name: name, longs: longs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			g := slashed(ps)
			if len(g) > 2 || len(g[0]) == 0 {
				return nil
			}
			start := join(g[0])
			end := defaultEnd(start)
			if len(g) == 2 {
				end = join(g[1])
			}
			if !ok(longs[0], start) || !ok(longs[1], end) {
				return nil
			}
			return decls(longs, start, end)
		},
		text: func(get func(string) string) string {
			start, end := get(longs[0]), get(longs[1])
			if keepsEnd(start, end) {
				return start + " / " + end
			}
			return start
		},
	}
}

func gridArea() *shorthand {
	longs := []string{"grid-row-start", "grid-column-start", "grid-row-end", "grid-column-end"}
	return &shorthand{name: "grid-area", longs: longs, initial: true,
		parse: func(ps []string, ok Valid) []Decl {
			g := slashed(ps)
			if len(g) > 4 {
				return nil
			}
			var v [4]string
			for i, part := range g {
				if len(part) == 0 {
					return nil
				}
				v[i] = join(part)
			}
			if v[1] == "" {
				v[1] = defaultEnd(v[0])
			}
			if v[2] == "" {
				v[2] = defaultEnd(v[0])
			}
			if v[3] == "" {
				v[3] = defaultEnd(v[1])
			}
			for i, l := range longs {
				if !ok(l, v[i]) {
					return nil
				}
			}
			return decls(longs, v[:]...)
		},
		text: func(get func(string) string) string {
			v := [4]string{get(longs[0]), get(longs[1]), get(longs[2]), get(longs[3])}
			n := 1
			switch {
			case keepsEnd(v[1], v[3]):
				n = 4
			case keepsEnd(v[0], v[2]):
				n = 3
			case keepsEnd(v[0], v[1]):
				n = 2
			}
			return strings.Join(v[:n], " / ")
		},
	}
}
