package page

import (
	"math"
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// fontFamily is font-family: Chrome's default family when none is set.
func (c *computed) fontFamily() string {
	if c.s.Family == 0 {
		return `"Times New Roman"`
	}
	return string(style.Text(c.n.p.mem, c.s.Family))
}

// images is a background-image or mask-image layer list.
func (c *computed) images(top pagemem.Ref) string {
	if top == 0 {
		return "none"
	}
	var b strings.Builder
	m := c.n.p.mem
	for ref := top; ref != 0; {
		img, stops := style.GetImage(m, ref)
		if b.Len() > 0 {
			b.WriteString(", ")
		}
		switch img.Kind {
		case 0:
			b.WriteString("none")
		case style.ImageURL:
			b.WriteString(`url("` + cssEscape(c.absURL(string(m.Slice(img.URL, img.URLLen)))) + `")`)
		case style.ImageLinear, style.ImageRadial, style.ImageConic:
			c.gradient(&b, img, stops)
		}
		ref = img.Next
	}
	return b.String()
}

// absURL is u resolved against the base URL of the element's document,
// or the one its style attribute was set with if that changed since (see
// Page.rebase). A fragment alone stays a reference within the document,
// as in Chrome.
func (c *computed) absURL(u string) string {
	base := c.n.p.heldURL(c.n.ref(), heldStyle, c.n.p.baseOf(c.n.ref()))
	if base.String() == "" || strings.HasPrefix(strings.TrimSpace(u), "#") {
		return u
	}
	r, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return u
	}
	return base.ResolveReference(r).String()
}

// cssEscape escapes s for a CSS string.
func cssEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\a `).Replace(s)
}

// gradient writes a gradient as Blink serializes its computed value:
// what the defaults would give left out.
func (c *computed) gradient(b *strings.Builder, img *style.Image, stops []style.Stop) {
	if img.Repeating != 0 {
		b.WriteString("repeating-")
	}
	var head []string
	if img.Kind == style.ImageLinear {
		b.WriteString("linear-gradient(")
		switch {
		case img.To != 0 && img.To != style.ToBottom:
			to := "to"
			for _, k := range [...]struct {
				bit  uint8
				name string
			}{{style.ToLeft, "left"}, {style.ToRight, "right"}, {style.ToTop, "top"}, {style.ToBottom, "bottom"}} {
				if img.To&k.bit != 0 {
					to += " " + k.name
				}
			}
			head = append(head, to)
		case img.To == 0 && img.Angle != 180:
			head = append(head, num(img.Angle)+"deg")
		}
	} else if img.Kind == style.ImageConic {
		b.WriteString("conic-gradient(")
		var from []string
		if img.Angle != 0 {
			from = append(from, "from "+num(img.Angle)+"deg")
		}
		if img.At != [2]float32{} || img.AtPct != [2]float32{50, 50} {
			from = append(from, "at "+c.lengthPct(img.At[0], img.AtPct[0], true)+" "+c.lengthPct(img.At[1], img.AtPct[1], true))
		}
		if len(from) > 0 {
			head = append(head, strings.Join(from, " "))
		}
	} else {
		b.WriteString("radial-gradient(")
		var shape []string
		if img.Ellipse == 0 && img.Extent != style.ExtentExplicit {
			shape = append(shape, "circle")
		}
		switch img.Extent {
		case style.ExtentFarthestSide:
			shape = append(shape, "farthest-side")
		case style.ExtentClosestCorner:
			shape = append(shape, "closest-corner")
		case style.ExtentClosestSide:
			shape = append(shape, "closest-side")
		case style.ExtentExplicit:
			for i := range 1 + int(img.Ellipse) {
				if img.Pct&(1<<i) != 0 {
					shape = append(shape, num(img.R[i])+"%")
				} else {
					shape = append(shape, c.px(img.R[i]))
				}
			}
		}
		if img.At != [2]float32{} || img.AtPct != [2]float32{50, 50} {
			shape = append(shape, "at "+c.lengthPct(img.At[0], img.AtPct[0], true)+" "+c.lengthPct(img.At[1], img.AtPct[1], true))
		}
		if len(shape) > 0 {
			head = append(head, strings.Join(shape, " "))
		}
	}
	if img.In != 0 && img.Space != style.SpaceSRGB {
		in := "in " + [...]string{"srgb", "srgb", "srgb-linear", "oklab", "oklch", "lab", "lch", "hsl", "hwb",
			"display-p3", "a98-rgb", "prophoto-rgb", "rec2020", "xyz-d50", "xyz-d65"}[img.Space]
		if img.Hue != style.HueShorter {
			in += " " + [...]string{"shorter", "longer", "increasing", "decreasing"}[img.Hue] + " hue"
		}
		head = append(head, in)
	}
	if len(head) > 0 {
		b.WriteString(strings.Join(head, " ") + ", ")
	}
	for i, st := range stops {
		if i > 0 {
			b.WriteString(", ")
		}
		// A hint is a position alone.
		sep := ""
		if st.Kind&style.StopHint == 0 {
			b.WriteString(c.color(st.Color))
			sep = " "
		}
		switch {
		case st.Kind == style.StopAuto:
		case img.Kind == style.ImageConic && st.Kind&style.StopPct != 0:
			b.WriteString(sep + num(st.Pct) + "%")
		case img.Kind == style.ImageConic:
			b.WriteString(sep + num(st.Pos) + "deg")
		default:
			b.WriteString(sep + c.lengthPct(st.Pos, st.Pct, st.Kind&style.StopPct != 0))
		}
	}
	b.WriteByte(')')
}

// lengthPct is px plus pct percent, as Blink prints a computed
// <length-percentage>: zero is a percentage if asPct.
func (c *computed) lengthPct(v, pct float32, asPct bool) string {
	switch {
	case pct == 0 && (v != 0 || !asPct):
		return c.px(v)
	case v == 0:
		return num(pct) + "%"
	case v < 0:
		return "calc(" + num(pct) + "% - " + c.px(-v) + ")"
	}
	return "calc(" + num(pct) + "% + " + c.px(v) + ")"
}

// tracks is grid-template-columns (a = 0) or -rows: a grid container's
// track sizes from layout, or the track list as set.
func (c *computed) tracks(a int) string {
	v, ok := c.laidTracks(a)
	if !ok {
		v = c.setTracks(a)
	}
	if len(v) == 0 {
		return "none"
	}
	return strings.Join(v, " ")
}

// laidTracks is the sizes of a grid container's tracks along axis a from
// layout, with the names of the lines between them, and whether it was
// laid out as one.
func (c *computed) laidTracks(a int) ([]string, bool) {
	p := c.n.p
	if !c.x.Grid || p.list == nil {
		return nil, false
	}
	gs := p.list.Grids.Slice()
	for i := len(gs) - 1; i >= 0; i-- {
		g := gs[i]
		if g.Node != c.n.ref() {
			continue
		}
		l := style.GridTracks(p.mem, c.x.GridTemplate[a])
		var v []string
		for t := range int(g.N[a]) + 1 {
			if g.N[a] == 0 {
				break
			}
			if l.RepN == 0 {
				v = lineNames(v, &l, t-int(g.Off[a]))
			}
			if t < int(g.N[a]) {
				v = append(v, c.px(float32(math.Round(float64(*p.list.GridTracks.At(int(g.At[a]) + t))*64)/64)))
			}
		}
		return v, true
	}
	return nil, false
}

// setTracks is the track list along axis a as set, a track size, the
// names of a line, or an auto repeat each, nil for none.
func (c *computed) setTracks(a int) []string {
	l := style.GridTracks(c.n.p.mem, c.x.GridTemplate[a])
	if l.Subgrid {
		return []string{"subgrid"}
	}
	if len(l.Tracks) == 0 {
		return nil
	}
	var v []string
	for i := 0; i < len(l.Tracks); i++ {
		if l.RepN == 0 {
			v = lineNames(v, &l, i)
		}
		if l.RepN > 0 && i == l.Rep {
			var in []string
			for _, t := range l.Tracks[i : i+l.RepN] {
				in = append(in, c.trackSize(t))
			}
			kind := "auto-fill"
			if l.Fit {
				kind = "auto-fit"
			}
			v = append(v, "repeat("+kind+", "+strings.Join(in, " ")+")")
			i += l.RepN - 1
			continue
		}
		v = append(v, c.trackSize(l.Tracks[i]))
	}
	if l.RepN == 0 {
		v = lineNames(v, &l, len(l.Tracks))
	}
	return v
}

// gridTemplate is the grid-template shorthand as Chrome gives it: the
// track lists as set, or as laid out where none is, and with areas each
// row's names before its size, which is left out if auto; empty where
// the rows don't match the areas, or repeat.
func (c *computed) gridTemplate() string {
	var lists [2][]string
	for a := range lists {
		if lists[a] = c.setTracks(a); len(lists[a]) == 0 {
			lists[a], _ = c.laidTracks(a)
		}
	}
	cols, rows := lists[0], lists[1]
	list := func(v []string) string {
		if len(v) == 0 {
			return "none"
		}
		return strings.Join(v, " ")
	}
	areas := style.GridAreasText(c.n.p.mem, c.x.GridAreas)
	switch {
	case len(areas) == 0 && len(rows) == 0 && len(cols) == 0:
		return "none"
	case len(areas) > 0 && len(rows) == 0:
		return ""
	case len(areas) == 0 || rows[0] == "subgrid":
		return list(rows) + " / " + list(cols)
	}
	for _, t := range append(rows[:len(rows):len(rows)], cols...) {
		if strings.HasPrefix(t, "repeat(") {
			return ""
		}
	}
	names := strings.Split(string(areas[1:len(areas)-1]), `" "`)
	var v []string
	row := 0
	for _, t := range rows {
		if strings.HasPrefix(t, "[") {
			v = append(v, t)
			continue
		}
		if row == len(names) {
			return ""
		}
		v = append(v, `"`+names[row]+`"`)
		row++
		if t != "auto" {
			v = append(v, t)
		}
	}
	if row != len(names) {
		return ""
	}
	if len(cols) == 0 {
		return strings.Join(v, " ")
	}
	return strings.Join(v, " ") + " / " + list(cols)
}

// lineNames appends to v the names of line i of track list l, in
// brackets, if it has any.
func lineNames(v []string, l *style.GridList, i int) []string {
	var names []string
	for _, nm := range l.Names {
		if int(nm.Line) == i {
			names = append(names, string(l.Name(nm)))
		}
	}
	if len(names) == 0 {
		return v
	}
	return append(v, "["+strings.Join(names, " ")+"]")
}

// autoTracks is grid-auto-columns or -rows.
func (c *computed) autoTracks(a int) string {
	l := style.GridTracks(c.n.p.mem, c.x.GridAuto[a])
	if len(l.Tracks) == 0 {
		return "auto"
	}
	v := make([]string, len(l.Tracks))
	for i, t := range l.Tracks {
		v[i] = c.trackSize(t)
	}
	return strings.Join(v, " ")
}

// trackSize is a track's sizing function as set.
func (c *computed) trackSize(t style.GridTrack) string {
	one := func(k style.TrackKind, px, pct float32) string {
		switch k {
		case style.TrackAuto:
			return "auto"
		case style.TrackMinContent:
			return "min-content"
		case style.TrackMaxContent:
			return "max-content"
		case style.TrackFr:
			return num(px) + "fr"
		case style.TrackFit:
			return "fit-content(" + c.lengthPct(px, pct, true) + ")"
		}
		return c.lengthPct(px, pct, false)
	}
	mx := one(t.MaxKind, t.MaxPx, t.MaxPct)
	switch {
	case t.MaxKind == style.TrackFit, t.MaxKind == style.TrackFr && t.MinKind == style.TrackAuto:
		return mx
	}
	mn := one(t.MinKind, t.MinPx, t.MinPct)
	if mn == mx {
		return mn
	}
	return "minmax(" + mn + ", " + mx + ")"
}
