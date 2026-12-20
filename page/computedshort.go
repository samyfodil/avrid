package page

import (
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/style"
)

// shorthand is the computed value of shorthand prop, made of its
// longhands' as Chrome serializes it, "" where Chrome gives none, and
// whether prop is a shorthand it knows.
func (c *computed) shorthand(prop string) (string, bool) {
	switch prop {
	case "font":
		return c.font(), true
	case "border-top", "border-right", "border-bottom", "border-left",
		"border-block-start", "border-block-end", "border-inline-start", "border-inline-end":
		return c.joined(prop+"-width", prop+"-style", prop+"-color"), true
	case "border":
		v := c.value("border-top")
		for _, side := range sides[1:] {
			if c.value("border-"+side) != v {
				return "", true
			}
		}
		return v, true
	case "border-block", "border-inline":
		v := c.value(prop + "-start")
		if c.value(prop+"-end") != v {
			return "", true
		}
		return v, true
	case "border-radius":
		return c.radius(), true
	case "outline":
		return c.joined("outline-color", "outline-style", "outline-width"), true
	case "inset":
		var v [4]string
		for i, side := range sides {
			v[i] = c.value(side)
		}
		return fourSides(v), true
	case "inset-block", "inset-inline", "margin-block", "margin-inline", "padding-block", "padding-inline",
		"scroll-margin-block", "scroll-margin-inline", "scroll-padding-block", "scroll-padding-inline":
		return c.pair(c.value(prop+"-start"), c.value(prop+"-end")), true
	case "flex":
		return c.joined("flex-grow", "flex-shrink", "flex-basis"), true
	case "flex-flow":
		return c.joined("flex-direction", "flex-wrap"), true
	case "place-content":
		return c.pair(c.value("align-content"), c.value("justify-content")), true
	case "place-items":
		return c.pair(c.value("align-items"), c.value("justify-items")), true
	case "place-self":
		return c.pair(c.value("align-self"), c.value("justify-self")), true
	case "columns":
		return c.columns(), true
	case "grid-row", "grid-column":
		return c.gridLine(prop), true
	case "grid-area":
		return c.gridArea(), true
	case "text-emphasis":
		return c.joined("text-emphasis-style", "text-emphasis-color"), true
	case "text-wrap":
		return c.textWrap(), true
	case "container":
		v := c.value("container-name")
		if t := c.value("container-type"); t != "normal" {
			v += " / " + t
		}
		return v, true
	case "background":
		return c.background(), true
	case "text-decoration":
		var v []string
		for _, k := range [...]struct{ prop, skip string }{
			{"text-decoration-line", "none"}, {"text-decoration-thickness", "auto"}, {"text-decoration-style", "solid"},
		} {
			if p := c.value(k.prop); p != k.skip {
				v = append(v, p)
			}
		}
		if c.x.DecoColor != 0 {
			v = append(v, c.value("text-decoration-color"))
		}
		if len(v) == 0 {
			return "none", true
		}
		return strings.Join(v, " "), true
	case "list-style":
		return c.joined("list-style-position", "list-style-image", "list-style-type"), true
	case "column-rule":
		v := c.value("column-rule-width")
		if st := c.value("column-rule-style"); st != "none" {
			v += " " + st
		}
		return v + " " + c.value("column-rule-color"), true
	case "-webkit-text-stroke-color":
		return c.value("color"), true
	case "-webkit-text-stroke":
		return c.value("-webkit-text-stroke-width") + " " + c.value("color"), true
	case "font-variant":
		var v []string
		for _, p := range [...]string{"font-variant-ligatures", "font-variant-caps", "font-variant-alternates",
			"font-variant-numeric", "font-variant-east-asian", "font-variant-position", "font-variant-emoji"} {
			if w := c.value(p); w != "normal" {
				v = append(v, w)
			}
		}
		switch {
		case len(v) == 0:
			return "normal", true
		case len(v) > 1 && v[0] == "none":
			return "", true
		}
		return strings.Join(v, " "), true
	case "font-synthesis":
		var v []string
		for _, k := range [...]string{"weight", "style", "small-caps"} {
			if c.value("font-synthesis-"+k) == "auto" {
				v = append(v, k)
			}
		}
		if len(v) == 0 {
			return "none", true
		}
		return strings.Join(v, " "), true
	case "scroll-margin", "scroll-padding":
		var v [4]string
		for i, side := range sides {
			v[i] = c.value(prop + "-" + side)
		}
		return fourSides(v), true
	case "overscroll-behavior":
		return c.pair(c.value("overscroll-behavior-x"), c.value("overscroll-behavior-y")), true
	case "offset":
		return "none 0px auto 0deg", true
	case "border-image":
		if c.value("border-image-source") == "none" {
			return "none", true
		}
		return "", true
	case "mask":
		return c.mask(), true
	case "grid-template":
		return c.gridTemplate(), true
	case "grid":
		v := []string{c.value("grid-template-rows"), c.value("grid-template-columns"), c.value("grid-template-areas"),
			c.value("grid-auto-flow"), c.value("grid-auto-rows"), c.value("grid-auto-columns")}
		for len(v) > 1 && v[len(v)-1] == "none" {
			v = v[:len(v)-1]
		}
		return strings.Join(v, " / "), true
	}
	prop = strings.TrimPrefix(prop, "-webkit-")
	if k, ok := animParts[prop]; ok {
		return style.AnimText(c.n.p.mem, c.x, false, k), true
	}
	if k, ok := transParts[prop]; ok {
		return style.AnimText(c.n.p.mem, c.x, true, k), true
	}
	return "", false
}

var animParts = map[string]int{
	"animation": style.AnimShorthand, "animation-name": style.AnimName, "animation-duration": style.AnimDuration,
	"animation-timing-function": style.AnimEase, "animation-delay": style.AnimDelay,
	"animation-iteration-count": style.AnimIter, "animation-direction": style.AnimDirection,
	"animation-fill-mode": style.AnimFill, "animation-play-state": style.AnimPlay,
}

var transParts = map[string]int{
	"transition": style.TransShorthand, "transition-property": style.TransProperty, "transition-duration": style.TransDuration,
	"transition-timing-function": style.TransEase, "transition-delay": style.TransDelay, "transition-behavior": style.TransBehavior,
}

// joined is the computed values of longhands props, space-separated,
// "" if one has none.
func (c *computed) joined(props ...string) string {
	v := make([]string, len(props))
	for i, p := range props {
		if v[i] = c.value(p); v[i] == "" {
			return ""
		}
	}
	return strings.Join(v, " ")
}

// pair is a shorthand of two values, a and b, as Chrome serializes it:
// one where they are the same.
func (c *computed) pair(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	if a == b {
		return a
	}
	return a + " " + b
}

// font is the font shorthand, "" where the font has more than the
// shorthand sets, as Chrome gives it: the style, the caps, the weight and
// the stretch that are not normal, the size, its line height if not
// normal, and the families.
func (c *computed) font() string {
	for _, k := range [...]struct{ prop, initial string }{
		{"font-variant-ligatures", "normal"}, {"font-variant-numeric", "normal"}, {"font-variant-east-asian", "normal"},
		{"font-variant-alternates", "normal"}, {"font-variant-position", "normal"}, {"font-variant-emoji", "normal"},
		{"font-feature-settings", "normal"}, {"font-variation-settings", "normal"}, {"font-language-override", "normal"},
		{"font-kerning", "auto"}, {"font-optical-sizing", "auto"}, {"font-size-adjust", "none"},
	} {
		if v := c.value(k.prop); v != "" && v != k.initial {
			return ""
		}
	}
	stretch, ok := stretchKeywords[c.value("font-stretch")]
	if !ok {
		return ""
	}
	caps := c.value("font-variant-caps")
	if caps != "" && caps != "normal" && caps != "small-caps" {
		return ""
	}
	var v []string
	if st := c.value("font-style"); st != "normal" {
		v = append(v, st)
	}
	if caps == "small-caps" {
		v = append(v, caps)
	}
	if w := c.value("font-weight"); w != "400" {
		v = append(v, w)
	}
	if stretch != "normal" {
		v = append(v, stretch)
	}
	size := c.value("font-size")
	if lh := c.value("line-height"); lh != "normal" {
		size += " / " + lh
	}
	return strings.Join(append(v, size, c.value("font-family")), " ")
}

// stretchKeywords are the font-stretch keywords by the percentage each
// computes to.
var stretchKeywords = map[string]string{
	"50%": "ultra-condensed", "62.5%": "extra-condensed", "75%": "condensed", "87.5%": "semi-condensed",
	"100%": "normal", "112.5%": "semi-expanded", "125%": "expanded", "150%": "extra-expanded", "200%": "ultra-expanded",
}

// radius is the border-radius shorthand as Chrome gives it: the
// horizontal radii, then after a slash the vertical ones if they differ,
// each list as short as the corners it leaves out can be found from the
// ones it has.
func (c *computed) radius() string {
	var h, v [4]string
	for i, corner := range [...]string{"top-left", "top-right", "bottom-right", "bottom-left"} {
		r := c.value("border-" + corner + "-radius")
		if r == "" {
			return ""
		}
		x, y, ok := strings.Cut(r, " ")
		if !ok {
			y = x
		}
		h[i], v[i] = x, y
	}
	short := func(r [4]string) string {
		n := 1
		switch {
		case r[1] != r[3]:
			n = 4
		case r[2] != r[0]:
			n = 3
		case r[1] != r[0]:
			n = 2
		}
		return strings.Join(r[:n], " ")
	}
	hs, vs := short(h), short(v)
	if vs == hs {
		return hs
	}
	return hs + " / " + vs
}

// columns is the columns shorthand as Chrome gives it: the width and the
// count, each that is not auto, or auto.
func (c *computed) columns() string {
	w, n := c.value("column-width"), c.value("column-count")
	if w == "" || n == "" {
		return ""
	}
	switch {
	case w == "auto" && n == "auto":
		return "auto"
	case w == "auto":
		return n
	case n == "auto":
		return w
	}
	return w + " " + n
}

// gridArea is the grid-area shorthand as Chrome gives it: the four
// lines, those at the end left out while each is what it would be
// without them.
func (c *computed) gridArea() string {
	v := [4]string{c.value("grid-row-start"), c.value("grid-column-start"), c.value("grid-row-end"), c.value("grid-column-end")}
	for _, s := range v {
		if s == "" {
			return ""
		}
	}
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
}

// gridLine is shorthand grid-row or grid-column: its start, and its end
// where that is not what it would be without it.
func (c *computed) gridLine(prop string) string {
	start, end := c.value(prop+"-start"), c.value(prop+"-end")
	if start == "" || end == "" {
		return ""
	}
	if keepsEnd(start, end) {
		return start + " / " + end
	}
	return start
}

// keepsEnd reports whether a grid shorthand keeps line end after start:
// left out, end is start where that is a name, or else auto.
func keepsEnd(start, end string) bool {
	if lineName(start) {
		return end != start
	}
	return end != "auto"
}

// lineName reports whether grid line v is a name alone.
func lineName(v string) bool {
	if v == "auto" || strings.Contains(v, " ") {
		return false
	}
	_, err := strconv.Atoi(v)
	return err != nil
}

// textWrap is the text-wrap shorthand as Chrome gives it: the mode, or
// the style where the mode is wrap and it is not auto, or both.
func (c *computed) textWrap() string {
	mode, st := c.value("text-wrap-mode"), c.value("text-wrap-style")
	switch {
	case mode == "" || st == "":
		return ""
	case st == "auto":
		return mode
	case mode == "wrap":
		return st
	}
	return mode + " " + st
}

// background is the background shorthand as Chrome gives it: for each
// layer, the color on the last, the image, the repeat, the attachment,
// the position, and after a slash the size, the origin and the clip.
func (c *computed) background() string {
	lists := map[string][]string{}
	n := 0
	for _, p := range [...]string{"background-image", "background-repeat", "background-attachment", "background-position", "background-size", "background-origin", "background-clip"} {
		v := c.value(p)
		if v == "" {
			return ""
		}
		lists[p] = splitList(v)
		n = max(n, len(lists[p]))
	}
	at := func(p string, i int) string {
		l := lists[p]
		return l[i%len(l)]
	}
	layers := make([]string, n)
	for i := range n {
		v := ""
		if i == n-1 {
			v = c.value("background-color") + " "
		}
		layers[i] = v + at("background-image", i) + " " + at("background-repeat", i) + " " + at("background-attachment", i) + " " + at("background-position", i) +
			" / " + at("background-size", i) + " " + at("background-origin", i) + " " + at("background-clip", i)
	}
	return strings.Join(layers, ", ")
}

// mask is the mask shorthand as Chrome gives it: for each layer, the
// image, the position and size if not their initial values, the repeat
// if not repeat, the origin and clip that differ from border-box, the
// composite if not add and the mode if not match-source, or none.
func (c *computed) mask() string {
	props := [...]string{"mask-image", "mask-position", "mask-size", "mask-repeat", "mask-origin", "mask-clip", "mask-mode", "mask-composite"}
	var lists [len(props)][]string
	for k, p := range props {
		v := c.value(p)
		if v == "" {
			return ""
		}
		lists[k] = splitList(v)
	}
	n := len(lists[1])
	if len(lists[0]) != n {
		// none, for no image, has a layer.
		lists[0] = append(lists[0][:0:0], lists[0]...)
		for len(lists[0]) < n {
			lists[0] = append(lists[0], "none")
		}
	}
	layers := make([]string, n)
	for i := range n {
		img, pos, size, rep, origin, clip, mode, comp := lists[0][i], lists[1][i], lists[2][i], lists[3][i], lists[4][i], lists[5][i], lists[6][i], lists[7][i]
		var v []string
		if img != "none" {
			v = append(v, img)
		}
		if size != "auto" {
			v = append(v, pos+" / "+size)
		} else if pos != "0% 0%" {
			v = append(v, pos)
		}
		if rep != "repeat" {
			v = append(v, rep)
		}
		switch {
		case origin == clip && origin != "border-box":
			v = append(v, origin)
		case origin == "border-box" && clip == "no-clip":
			v = append(v, clip)
		case origin != clip:
			v = append(v, origin, clip)
		}
		if comp != "add" {
			v = append(v, comp)
		}
		if mode != "match-source" {
			v = append(v, mode)
		}
		if len(v) == 0 {
			v = append(v, "none")
		}
		layers[i] = strings.Join(v, " ")
	}
	return strings.Join(layers, ", ")
}

// splitList splits comma-separated list v at its top-level commas.
func splitList(v string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '(':
			depth++
		case ')':
			depth--
		case '"', '\'':
			if j := strings.IndexByte(v[i+1:], v[i]); j >= 0 {
				i += j + 1
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(v[from:i]))
				from = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(v[from:]))
}

// staticInset is inset side of an element that is not positioned: its
// computed value, a length or a percentage, or auto.
func (c *computed) staticInset(side int) string {
	s := c.s
	if s.Flags&(style.AutoTop<<side) != 0 {
		return "auto"
	}
	if s.Flags&style.Calc != 0 && c.x.CalcSet&(1<<(style.SlotInset+side)) != 0 {
		return ""
	}
	if s.Flags&(style.PctTop<<side) != 0 {
		return num(s.Inset[side]) + "%"
	}
	return c.px(unit(s.Inset[side]))
}
