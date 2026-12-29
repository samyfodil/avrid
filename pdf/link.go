package pdf

import (
	"math"

	"github.com/samyfodil/avrid/canvas"
)

// A Link is a link annotation of a page (§12.5.6.5): its rectangle, in
// the page's space at scale 1 (points, y down, the page turned by its
// rotation), and where it goes, to URI, or to page Page (-1 for none) at
// X, Y in that page's space, NaN where the destination leaves either as
// it is.
type Link struct {
	X0, Y0, X1, Y1 float64
	URI            string
	Page           int
	X, Y           float64
}

// maxLinks bounds the links a page gives.
const maxLinks = 1 << 12

// Links is page i's links, as PDFium's CPDF_LinkList finds them for
// Chrome's viewer: link annotations with a URI action, or a GoTo action
// or destination, named or explicit, to a page of the document.
func (d *Document) Links(i int) (out []Link) {
	if i < 0 || i >= len(d.pages) {
		return nil
	}
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	m := d.pageMatrix(i, 1, 1, 0)
	annots, _ := d.resolve(d.pages[i]["Annots"]).(Array)
	for k, o := range annots {
		if k >= maxLinks {
			break
		}
		a, ok := d.resolve(o).(Dict)
		if !ok {
			continue
		}
		if sub, _ := d.resolve(a["Subtype"]).(Name); sub != "Link" {
			continue
		}
		rc, ok := d.rectOf(a["Rect"])
		if !ok {
			continue
		}
		l := Link{Page: -1, X: math.NaN(), Y: math.NaN()}
		dest := a["Dest"]
		if act, ok := d.resolve(a["A"]).(Dict); ok {
			switch s, _ := d.resolve(act["S"]).(Name); s {
			case "URI":
				u, _ := d.resolve(act["URI"]).(String)
				l.URI = string(u)
			case "GoTo":
				dest = act["D"]
			}
		}
		if l.URI == "" {
			l.Page, l.X, l.Y = d.destination(dest, 0)
			if l.Page < 0 {
				continue
			}
		}
		x0, y0 := m.Apply(rc.x0, rc.y0)
		x1, y1 := m.Apply(rc.x1, rc.y1)
		l.X0, l.Y0, l.X1, l.Y1 = min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1)
		out = append(out, l)
	}
	return out
}

// destination is the page and point destination o goes to: an explicit
// destination, an array of the page and how to show it (§12.3.2.2), or
// one named in the catalog's Dests or in its Dests name tree.
func (d *Document) destination(o Object, depth int) (page int, x, y float64) {
	x, y = math.NaN(), math.NaN()
	if depth > 8 {
		return -1, x, y
	}
	switch v := d.resolve(o).(type) {
	case Name:
		if dests, ok := d.resolve(d.catalog()["Dests"]).(Dict); ok {
			if t, ok := dests[v]; ok {
				return d.destination(t, depth+1)
			}
		}
		return d.destination(d.named(string(v)), depth+1)
	case String:
		return d.destination(d.named(string(v)), depth+1)
	case Dict:
		return d.destination(v["D"], depth+1)
	case Array:
		if len(v) == 0 {
			return -1, x, y
		}
		page = -1
		switch p := v[0].(type) {
		case Ref:
			if n, ok := d.pageOf[p.Num]; ok {
				page = n
			}
		default:
			// Some files give a page's index in place of its object.
			if n, ok := num(p); ok && n >= 0 && int(n) < len(d.pages) {
				page = int(n)
			}
		}
		if page < 0 {
			return -1, x, y
		}
		arg := func(k int) float64 {
			if k < len(v) {
				if f, ok := num(d.resolve(v[k])); ok {
					return f
				}
			}
			return math.NaN()
		}
		ux, uy := math.NaN(), math.NaN()
		kind, _ := d.resolve(v[min(1, len(v)-1)]).(Name)
		switch kind {
		case "XYZ":
			ux, uy = arg(2), arg(3)
		case "FitH", "FitBH":
			uy = arg(2)
		case "FitV", "FitBV":
			ux = arg(2)
		case "FitR":
			ux, uy = arg(2), arg(5)
		}
		m := d.pageMatrix(page, 1, 1, 0)
		bx, by := ux, uy
		b := d.box(page)
		if math.IsNaN(bx) {
			bx = b.x0
		}
		if math.IsNaN(by) {
			by = b.y1
		}
		px, py := m.Apply(bx, by)
		// A coordinate the destination leaves stays NaN, after the
		// rotation moves it to the other axis.
		if d.rotation(page)%2 == 1 {
			ux, uy = uy, ux
		}
		if !math.IsNaN(ux) {
			x = px
		}
		if !math.IsNaN(uy) {
			y = py
		}
		return page, x, y
	}
	return -1, x, y
}

// named is the destination of name in the catalog's Dests name tree
// (§7.9.6).
func (d *Document) named(name string) Object {
	names, _ := d.resolve(d.catalog()["Names"]).(Dict)
	node, _ := d.resolve(names["Dests"]).(Dict)
	for depth := 0; node != nil && depth < 32; depth++ {
		if ns, ok := d.resolve(node["Names"]).(Array); ok {
			for k := 0; k+1 < len(ns); k += 2 {
				if s, _ := d.resolve(ns[k]).(String); string(s) == name {
					return ns[k+1]
				}
			}
			return nil
		}
		kids, _ := d.resolve(node["Kids"]).(Array)
		var next Dict
		for _, kid := range kids {
			kd, _ := d.resolve(kid).(Dict)
			lim, _ := d.resolve(kd["Limits"]).(Array)
			if len(lim) == 2 {
				lo, _ := d.resolve(lim[0]).(String)
				hi, _ := d.resolve(lim[1]).(String)
				if name < string(lo) || name > string(hi) {
					continue
				}
			}
			next = kd
			break
		}
		node = next
	}
	return nil
}

// pageMatrix is the transform from page i's user space (y up, from its
// crop box's corner) to its device space (y down), sx and sy device
// pixels a point across and down, turned by its rotation and rot more
// quarter turns clockwise.
func (d *Document) pageMatrix(i int, sx, sy float64, rot int) canvas.Matrix {
	b := d.box(i)
	switch (d.rotation(i) + rot) % 4 {
	case 1:
		return canvas.Matrix{0, sy, sx, 0, -b.y0 * sx, -b.x0 * sy}
	case 2:
		return canvas.Matrix{-sx, 0, 0, sy, b.x1 * sx, -b.y0 * sy}
	case 3:
		return canvas.Matrix{0, -sy, -sx, 0, b.y1 * sx, b.x1 * sy}
	}
	return canvas.Matrix{sx, 0, 0, -sy, -b.x0 * sx, b.y1 * sy}
}
