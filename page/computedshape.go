package page

import (
	"strings"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

var geomBoxes = [...]string{"border-box", "padding-box", "content-box", "margin-box", "fill-box", "stroke-box", "view-box"}

// clipPath is the computed clip-path of x, not none, as Blink's
// ComputedStyleUtils prints it: a url(), or a basic shape followed by its
// reference box unless that is border-box, or the box alone.
func (c *computed) clipPath(x *style.Ext) string {
	m := c.n.p.mem
	if x.Paint.ClipPath != 0 {
		return serverURL(m, x.Paint.ClipPath)
	}
	cs, vals, data := style.Shape(m, x.Paint.ClipShape)
	box := geomBoxes[cs.Box]
	if cs.Kind == style.ShapeBox {
		return box
	}
	lp := func(v [2]float32) string { return c.lengthPct(v[0], v[1], false) }
	radius := func(kw uint8, v [2]float32) string {
		switch kw {
		case style.RadiusClosest:
			return "closest-side"
		case style.RadiusFarthest:
			return "farthest-side"
		}
		return lp(v)
	}
	var args []string
	var fn string
	switch cs.Kind {
	case style.ShapeCircle:
		fn = "circle"
		if k := cs.Radii & 3; k != style.RadiusClosest {
			args = append(args, radius(k, vals[0]))
		}
		if cs.Radii&style.ShapeAt != 0 {
			args = append(args, "at "+c.shapeCenter(vals[1], vals[2]))
		}
	case style.ShapeEllipse:
		fn = "ellipse"
		if cs.Radii&15 != style.RadiusClosest|style.RadiusClosest<<2 {
			args = append(args, radius(cs.Radii&3, vals[0]), radius(cs.Radii>>2&3, vals[1]))
		}
		if cs.Radii&style.ShapeAt != 0 {
			args = append(args, "at "+c.shapeCenter(vals[2], vals[3]))
		}
	case style.ShapeInset:
		fn = "inset"
		var sides, h, v [4]string
		for i := range 4 {
			sides[i] = lp(vals[i])
			h[i], v[i] = lp(vals[4+2*i]), lp(vals[5+2*i])
		}
		args = append(args, shortSides(sides[:])...)
		zero := true
		for _, r := range vals[4:12] {
			zero = zero && r == [2]float32{}
		}
		if !zero {
			args = append(args, "round")
			args = append(args, shortSides(h[:])...)
			if h != v {
				args = append(args, "/")
				args = append(args, shortSides(v[:])...)
			}
		}
	case style.ShapePolygon:
		fn = "polygon"
		pts := make([]string, 0, len(vals)/2)
		for i := 0; i+1 < len(vals); i += 2 {
			pts = append(pts, lp(vals[i])+" "+lp(vals[i+1]))
		}
		p := strings.Join(pts, ", ")
		if cs.EvenOdd != 0 {
			p = "evenodd, " + p
		}
		args = append(args, p)
	case style.ShapePath:
		fn = "path"
		t, _ := style.PathText(data)
		p := `"` + t + `"`
		if cs.EvenOdd != 0 {
			p = "evenodd, " + p
		}
		args = append(args, p)
	}
	s := fn + "(" + strings.Join(args, " ") + ")"
	if cs.Box != style.GeomBorder {
		s += " " + box
	}
	return s
}

// shapeCenter is a basic shape's center x, y, each px then percent: as
// lengths or percentages, or, where one is offset from the right or
// bottom, as keywords with offsets, as Blink keeps it.
func (c *computed) shapeCenter(x, y [2]float32) string {
	far := func(v [2]float32) bool { return v[1] == 100 && v[0] < 0 }
	if !far(x) && !far(y) {
		return c.lengthPct(x[0], x[1], true) + " " + c.lengthPct(y[0], y[1], true)
	}
	side := func(v [2]float32, near, end string) string {
		if far(v) {
			return end + " " + c.px(-v[0])
		}
		return near + " " + c.lengthPct(v[0], v[1], true)
	}
	return side(x, "left", "right") + " " + side(y, "top", "bottom")
}

// shortSides is the four sides or corners v as their shorthand writes
// them, the ones its others repeat left out.
func shortSides(v []string) []string {
	if v[3] == v[1] {
		v = v[:3]
		if v[2] == v[0] {
			v = v[:2]
			if v[1] == v[0] {
				v = v[:1]
			}
		}
	}
	return v
}

// serverURL is the url() of the element a style's reference at ref names.
func serverURL(m *pagemem.Memory, ref pagemem.Ref) string {
	return `url("#` + string(style.Server(m, ref)) + `")`
}
