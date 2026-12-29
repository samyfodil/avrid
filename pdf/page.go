package pdf

// maxPages bounds the pages of a file's page tree.
const maxPages = 1 << 16

// collectPages walks the page tree (§7.7.3), giving each page the
// attributes it inherits.
func (d *Document) collectPages() {
	d.pages, d.pageOf = nil, map[int]int{}
	root, _ := d.resolve(d.catalog()["Pages"]).(Dict)
	var walk func(n Dict, inherit Dict, depth, self int)
	walk = func(n Dict, inherit Dict, depth, self int) {
		if depth > 64 || len(d.pages) >= maxPages {
			return
		}
		inh := Dict{}
		for k, v := range inherit {
			inh[k] = v
		}
		for _, k := range []Name{"Resources", "MediaBox", "CropBox", "Rotate"} {
			if v, ok := n[k]; ok {
				inh[k] = v
			}
		}
		kids, isNode := d.resolve(n["Kids"]).(Array)
		if t, _ := n["Type"].(Name); t == "Page" || !isNode {
			p := Dict{}
			for k, v := range inh {
				p[k] = v
			}
			for k, v := range n {
				p[k] = v
			}
			if self >= 0 {
				d.pageOf[self] = len(d.pages)
			}
			d.pages = append(d.pages, p)
			return
		}
		for _, k := range kids {
			if r, ok := k.(Ref); ok && d.busy[-r.Num-1] {
				continue
			}
			if r, ok := k.(Ref); ok {
				d.busy[-r.Num-1] = true
				kid, _ := d.resolve(k).(Dict)
				if kid != nil {
					walk(kid, inh, depth+1, r.Num)
				}
				delete(d.busy, -r.Num-1)
				continue
			}
			if kid, ok := k.(Dict); ok {
				walk(kid, inh, depth+1, -1)
			}
		}
	}
	if root != nil {
		walk(root, nil, 0, -1)
	}
}

// NumPages is how many pages the document has.
func (d *Document) NumPages() int { return len(d.pages) }

// rect is a rectangle: its lower left and upper right corners.
type rect struct{ x0, y0, x1, y1 float64 }

func (d *Document) rectOf(o Object) (rect, bool) {
	a, ok := d.resolve(o).(Array)
	if !ok || len(a) < 4 {
		return rect{}, false
	}
	var v [4]float64
	for i := range v {
		f, ok := num(d.resolve(a[i]))
		if !ok {
			return rect{}, false
		}
		v[i] = f
	}
	r := rect{min(v[0], v[2]), min(v[1], v[3]), max(v[0], v[2]), max(v[1], v[3])}
	if r.x1-r.x0 < 1e-3 || r.y1-r.y0 < 1e-3 {
		return rect{}, false
	}
	return r, true
}

// box is page i's crop box, its media box clipped to its CropBox, the
// area shown (§14.11.2), US Letter if it has none.
func (d *Document) box(i int) rect {
	p := d.pages[i]
	m, ok := d.rectOf(p["MediaBox"])
	if !ok {
		m = rect{0, 0, 612, 792}
	}
	if c, ok := d.rectOf(p["CropBox"]); ok {
		c = rect{max(c.x0, m.x0), max(c.y0, m.y0), min(c.x1, m.x1), min(c.y1, m.y1)}
		if c.x1 > c.x0 && c.y1 > c.y0 {
			m = c
		}
	}
	return m
}

// rotation is page i's Rotate, in quarter turns clockwise.
func (d *Document) rotation(i int) int {
	r, _ := num(d.resolve(d.pages[i]["Rotate"]))
	q := int(r) / 90 % 4
	if q < 0 {
		q += 4
	}
	return q
}

// PageSize is the size of page i as shown, in points, its rotation
// applied.
func (d *Document) PageSize(i int) (w, h float64) {
	if i < 0 || i >= len(d.pages) {
		return 0, 0
	}
	b := d.box(i)
	w, h = b.x1-b.x0, b.y1-b.y0
	if d.rotation(i)%2 == 1 {
		w, h = h, w
	}
	return w, h
}
