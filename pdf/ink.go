package pdf

import (
	"bytes"
	"math"
	"strconv"
)

// InkStroke is a stroke drawn in Chrome's annotation mode, its points in
// the page's default user space: a pen's drawn with a round tip Size
// wide, a highlighter's with a square one at 40% opacity.
type InkStroke struct {
	Highlighter bool
	Color       [3]uint8
	Size        float64
	Points      [][2]float64
}

// inkTip is the stroke's tip, a convex polygon about the origin listed
// counterclockwise.
func (s *InkStroke) inkTip() [][2]float64 {
	h := s.Size / 2
	if s.Highlighter {
		return [][2]float64{{-h, -h}, {h, -h}, {h, h}, {-h, h}}
	}
	n := max(8, min(64, int(math.Ceil(2*math.Pi*h/0.5))))
	t := make([][2]float64, n)
	for k := range t {
		a := 2 * math.Pi * float64(k) / float64(n)
		t[k] = [2]float64{h * math.Cos(a), h * math.Sin(a)}
	}
	return t
}

// Outline is the outline of the area the stroke's tip sweeps, the
// polygon Chrome fills for it (ink's stroke mesh written by PDFium's
// CPDF_PageContentGenerator): the tip's left side going along the points
// and back along the right, turning about the tip at the ends and at
// outer corners and through the point at inner ones, so that the
// nonzero rule fills it whole.
func (s *InkStroke) Outline() [][2]float64 {
	tip := s.inkTip()
	var p [][2]float64
	for _, q := range s.Points {
		if len(p) == 0 || math.Hypot(q[0]-p[len(p)-1][0], q[1]-p[len(p)-1][1]) > 1e-3 {
			p = append(p, q)
		}
	}
	if len(p) == 0 {
		return nil
	}
	if len(p) == 1 {
		out := make([][2]float64, len(tip))
		for k, t := range tip {
			out[k] = [2]float64{p[0][0] + t[0], p[0][1] + t[1]}
		}
		return out
	}
	loop := make([][2]float64, 0, 2*len(p)-2)
	loop = append(loop, p...)
	for k := len(p) - 2; k > 0; k-- {
		loop = append(loop, p[k])
	}
	n := len(loop)
	support := func(d [2]float64) int {
		nx, ny := -d[1], d[0]
		best, at := math.Inf(-1), 0
		for k, t := range tip {
			v := t[0]*nx + t[1]*ny + 1e-9*(t[0]*d[0]+t[1]*d[1])
			if v > best {
				best, at = v, k
			}
		}
		return at
	}
	dir := func(k int) [2]float64 {
		a, b := loop[k], loop[(k+1)%n]
		return [2]float64{b[0] - a[0], b[1] - a[1]}
	}
	add := func(out [][2]float64, q [2]float64, k int) [][2]float64 {
		return append(out, [2]float64{q[0] + tip[k][0], q[1] + tip[k][1]})
	}
	var out [][2]float64
	for k := range n {
		d0, d1 := dir((k+n-1)%n), dir(k)
		s0, s1 := support(d0), support(d1)
		q := loop[k]
		if d0[0]*d1[1]-d0[1]*d1[0] > 1e-9*math.Hypot(d0[0], d0[1])*math.Hypot(d1[0], d1[1]) {
			out = add(out, q, s0)
			out = append(out, q)
			out = add(out, q, s1)
			continue
		}
		for j := s0; ; j = (j + len(tip) - 1) % len(tip) {
			out = add(out, q, j)
			if j == s1 {
				break
			}
		}
	}
	return out
}

// Box is the box the stroke covers.
func (s *InkStroke) Box() [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range s.Points {
		b = [4]float64{min(b[0], p[0]), min(b[1], p[1]), max(b[2], p[0]), max(b[3], p[1])}
	}
	h := s.Size/2 + 1
	return [4]float64{b[0] - h, b[1] - h, b[2] + h, b[3] + h}
}

// Near reports whether point x, y is within r of the stroke's area.
func (s *InkStroke) Near(x, y, r float64) bool {
	r += s.Size / 2
	for k := range s.Points {
		a := s.Points[k]
		b := a
		if k+1 < len(s.Points) {
			b = s.Points[k+1]
		}
		dx, dy := b[0]-a[0], b[1]-a[1]
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = max(0, min(1, ((x-a[0])*dx+(y-a[1])*dy)/l))
		}
		if math.Hypot(a[0]+t*dx-x, a[1]+t*dy-y) <= r {
			return true
		}
		if k+1 == len(s.Points) {
			break
		}
	}
	return false
}

// InkContent is the content stream Chrome's viewer appends to a page for
// its strokes (PDFium's CPDF_PageContentGenerator::GenerateContent for
// the paths pdf_ink_module adds): the default graphics state, then each
// stroke's outline filled, marked as ink with /GOOG:INKIsInker; pen and
// highlighter names the ExtGStates for each. ctm undoes the transform
// the page's own content leaves in place.
func InkContent(strokes []InkStroke, ctm [6]float64, pen, highlighter Name) []byte {
	var b bytes.Buffer
	b.WriteString("q\n")
	if ctm != [6]float64{1, 0, 0, 1, 0, 0} {
		for _, v := range ctm {
			b.WriteString(inkNum(v) + " ")
		}
		b.WriteString("cm\n")
	}
	b.WriteString("0 0 0 RG 0 0 0 rg 1 w 0 J 0 j\n/" + string(pen.encode()) + " gs ")
	for i := range strokes {
		s := &strokes[i]
		o := s.Outline()
		if len(o) == 0 {
			continue
		}
		b.WriteString("/GOOG:INKIsInker BMC\nq ")
		for _, c := range s.Color {
			b.WriteString(inkNum(float64(c)/255) + " ")
		}
		b.WriteString("rg 0 0 0 RG ")
		if s.Highlighter {
			b.WriteString("/" + string(highlighter.encode()) + " gs ")
		}
		for k, p := range o {
			b.WriteString(inkNum(p[0]) + " " + inkNum(p[1]))
			if k == 0 {
				b.WriteString(" m ")
			} else {
				b.WriteString(" l ")
			}
		}
		b.WriteString("h f Q\nEMC\n")
	}
	b.WriteString("Q\n")
	return b.Bytes()
}

// inkNum writes v as PDFium's WriteFloat does, as a float without a
// leading zero.
func inkNum(v float64) string { return objectFloat(v) }

// InkCTM is the transform page i's content leaves in place at its end,
// inverted: what content appended to it must start with to draw in the
// page's default user space (CPDF_PageObjectHolder's CTM at the end of
// its stream).
func (d *Document) InkCTM(i int) [6]float64 {
	id := [6]float64{1, 0, 0, 1, 0, 0}
	n := d.PageObject(i)
	pg, _ := d.Object(n).(Dict)
	if pg == nil {
		return id
	}
	src := d.contents(pg["Contents"])
	p := parser{lexer: lexer{b: src}}
	ctm := id
	var stack [][6]float64
	var args []Object
	for ops := 0; ops < maxOps; {
		o, op, ok := p.object(0)
		if !ok {
			break
		}
		if op == nil {
			if len(args) < 8 {
				args = append(args, o)
			}
			continue
		}
		ops++
		switch string(op) {
		case "q":
			stack = append(stack, ctm)
		case "Q":
			if k := len(stack); k > 0 {
				ctm, stack = stack[k-1], stack[:k-1]
			}
		case "cm":
			if len(args) == 6 {
				var m [6]float64
				for k := range m {
					m[k], _ = num(args[k])
				}
				ctm = [6]float64{
					m[0]*ctm[0] + m[1]*ctm[2], m[0]*ctm[1] + m[1]*ctm[3],
					m[2]*ctm[0] + m[3]*ctm[2], m[2]*ctm[1] + m[3]*ctm[3],
					m[4]*ctm[0] + m[5]*ctm[2] + ctm[4], m[4]*ctm[1] + m[5]*ctm[3] + ctm[5],
				}
			}
		case "ID":
			if k := bytes.Index(p.b[p.pos:], []byte("EI")); k >= 0 {
				p.pos += k + 2
			}
		}
		args = args[:0]
	}
	det := ctm[0]*ctm[3] - ctm[1]*ctm[2]
	if det == 0 || ctm == id {
		return id
	}
	a, b, c, dd, e, f := ctm[3]/det, -ctm[1]/det, -ctm[2]/det, ctm[0]/det, 0.0, 0.0
	e, f = -(ctm[4]*a + ctm[5]*c), -(ctm[4]*b + ctm[5]*dd)
	return [6]float64{a, b, c, dd, e, f}
}

// AddInk appends strokes to page i as Chrome's viewer saves them: a new
// content stream after the page's, in a new Contents array, and the
// ExtGStates it names added to the page's resources. It returns the
// objects it changed and those it made, which ResetObject undoes.
func (d *Document) AddInk(i int, strokes []InkStroke) (changed []int, made []int) {
	n := d.PageObject(i)
	pg, _ := d.Object(n).(Dict)
	if pg == nil || len(strokes) == 0 {
		return nil, nil
	}
	pg = d.InkPage(i, pg, strokes, d.InkCTM(i), func(o Object) Ref {
		k := d.NewObject()
		d.SetObject(k, o)
		made = append(made, k)
		return Ref{Num: k}
	}, func(k int, o Object) {
		d.SetObject(k, o)
		changed = append(changed, k)
	})
	d.SetObject(n, pg)
	return append(changed, n), made
}

// InkPage is page dictionary pg of page i with strokes added, its
// content's transform undone by ctm, making objects with add and changing
// the page's indirect resources with set.
func (d *Document) InkPage(i int, pg Dict, strokes []InkStroke, ctm [6]float64, add func(Object) Ref, set func(int, Object)) Dict {
	pg = pg.Clone()
	var res Dict
	resRef, indirect := pg["Resources"].(Ref)
	if indirect {
		res, _ = d.Object(resRef.Num).(Dict)
	} else {
		res, _ = d.resolve(pg["Resources"]).(Dict)
	}
	res = res.Clone()
	if res == nil {
		res = Dict{}
	}
	gsRef, gsIndirect := res["ExtGState"].(Ref)
	gs, _ := d.resolve(res["ExtGState"]).(Dict)
	gs = gs.Clone()
	if gs == nil {
		gs = Dict{}
	}
	name := func() Name {
		for k := 1; ; k++ {
			nm := Name("FXE" + strconv.Itoa(k))
			if _, ok := gs[nm]; !ok {
				return nm
			}
		}
	}
	pen := name()
	gs[pen] = add(Dict{"BM": Name("Normal"), "CA": 1.0, "ca": 1.0})
	hl := Name("")
	for _, s := range strokes {
		if s.Highlighter {
			hl = name()
			gs[hl] = add(Dict{"ca": 0.4})
			break
		}
	}
	if gsIndirect {
		set(gsRef.Num, gs)
	} else {
		res["ExtGState"] = gs
	}
	if indirect {
		set(resRef.Num, res)
	} else {
		pg["Resources"] = res
	}
	content := add(&Stream{Dict: Dict{}, Raw: InkContent(strokes, ctm, pen, hl)})
	var parts Array
	switch c := d.resolve(pg["Contents"]).(type) {
	case *Stream:
		parts = Array{pg["Contents"]}
	case Array:
		parts = append(parts, c...)
	}
	pg["Contents"] = add(append(parts, content))
	return pg
}
