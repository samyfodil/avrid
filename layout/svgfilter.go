package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// SVGFilter is a FilterSVG's program: the filter region (x0, y0, x1, y1,
// in px from the border box's top left until ordering moves it to the
// layer's pixels) and the N FilterPrims that follow it. Origin is the
// origin of user space: from the border box's top left, which is it but
// for an element in an SVG, until ordering moves it to the layer.
type SVGFilter struct {
	Region [4]float32
	Origin [2]float32
	N      uint32
}

// FilterPrim is a filter primitive. In holds its inputs: InSource,
// InAlpha, InNone, or an earlier primitive's index. It works on linear
// RGB if Linear is set, and its result is cut to Sub, a rectangle like
// the filter region.
type FilterPrim struct {
	Kind   uint32
	In     [2]int32
	Linear uint32
	Sub    [4]float32
	// V is the primitive's numbers: a blur's standard deviations, an
	// offset, a color matrix (rows of four factors and an offset in
	// 0..1), arithmetic's k1..k4, a drop shadow's offset and standard
	// deviations, morphology's radii, a displacement's scale, an image's
	// rectangle (x and y from the subregion's top left, width, height),
	// or those the Turb, Conv and Light constants list.
	V [20]float32
	// Color is a flood's or drop shadow's straight color, opacity
	// included, or the lighting color.
	Color uint32
	// Mode is a composite operator, a blend mode, MorphDilate, Turb
	// flags, a convolution's edge mode and ConvAlpha, a displacement's
	// channels (x, then y two bits up; 0 red to 3 alpha) or a light
	// kind.
	Mode uint32
	// Ins is a merge's inputs: a uint32 count, then int32s. LUT is a
	// component transfer's 4×256 table, red, green, blue, alpha; a
	// convolution's kernel, float32s turned half a turn, in the order
	// the spec's sum reads them; or an image's Image record.
	Ins, LUT pagemem.Ref
}

// Filter primitive kinds; PrimCopy stands for those not drawn, passing
// their input on.
const (
	PrimCopy = iota
	PrimBlur
	PrimOffset
	PrimMatrix
	PrimFlood
	PrimComposite
	PrimMerge
	PrimBlend
	PrimTransfer
	PrimDropShadow
	PrimMorph
	PrimTurbulence
	PrimConvolve
	PrimDisplace
	PrimTile
	PrimDiffuse
	PrimSpecular
	PrimImage
)

// MorphDilate makes a morphology dilate; it erodes by default.
const MorphDilate = 1

// feTurbulence's numbers in V and its Mode flags. TurbScale is how many
// pixels a user unit spans.
const (
	TurbFX, TurbFY, TurbSeed, TurbOctaves, TurbScale = 0, 1, 2, 3, 4

	TurbFractal = 1
	TurbStitch  = 2
)

// feConvolveMatrix's numbers in V and its Mode: an edge mode, plus
// ConvAlpha unless preserveAlpha.
const (
	ConvW, ConvH, ConvDivisor, ConvBias, ConvTX, ConvTY = 0, 1, 2, 3, 4, 5

	EdgeDuplicate = 0
	EdgeWrap      = 1
	EdgeNone      = 2
	ConvAlpha     = 4
)

// The lighting primitives' numbers in V: a light at (LightX, LightY,
// LightZ) in user space, or a distant light's unit vector towards it;
// a spot light's target, exponent and cosine of its cone's half angle.
const (
	LightSurface, LightConst, LightExp                    = 0, 1, 2
	LightX, LightY, LightZ                                = 3, 4, 5
	LightAtX, LightAtY, LightAtZ, LightSpotExp, LightCone = 6, 7, 8, 9, 10
)

// Light kinds, in a lighting primitive's Mode.
const (
	LightDistant = iota
	LightPoint
	LightSpot
)

// FilterPrim inputs other than primitives.
const (
	InSource = -1 - iota // SourceGraphic
	InAlpha              // SourceAlpha
	InNone               // transparent black: inputs not drawn
)

// Composite operators.
const (
	OpOver = iota
	OpIn
	OpOut
	OpAtop
	OpXor
	OpArithmetic
	OpLighter
)

// Blend modes.
const (
	BlendNormal = iota
	BlendMultiply
	BlendScreen
	BlendDarken
	BlendLighten
	BlendDifference
	BlendExclusion
)

const maxPrims = 64

// filterVisual is where filters ops draw box, a rectangle from the border
// box's top left, to, as Skia's image filters map bounds forward: Chrome
// rasterizes a filtered layer from a pixel before it. It is empty if they
// draw nothing.
func filterVisual(m *pagemem.Memory, ops []style.FilterOp, box [4]float32) [4]float32 {
	for i := range ops {
		op := &ops[i]
		switch op.Kind {
		case style.FilterBlur:
			box = outsetRect(box, mul(3, op.A), mul(3, op.A))
		case style.FilterDropShadow:
			sh := outsetRect([4]float32{box[0] + op.X, box[1] + op.Y, box[2] + op.X, box[3] + op.Y}, mul(3, op.A), mul(3, op.A))
			box = unionRect(box, sh)
		case style.FilterSVG:
			box = svgVisual(m, pagemem.Ref(op.Color), box)
		}
	}
	return box
}

// svgVisual is filterVisual for SVG filter program ref: each primitive
// maps its inputs' bounds, and those that paint transparent pixels, or
// read past their input's edges, fill their subregion.
func svgVisual(m *pagemem.Memory, ref pagemem.Ref, box [4]float32) [4]float32 {
	f, prims := FilterPrims(m, ref)
	if len(prims) == 0 || len(prims) > maxPrims {
		return box
	}
	var res [maxPrims][4]float32
	empty := [4]float32{0, 0, 0, 0}
	in := func(i int32) [4]float32 {
		switch {
		case i == InSource || i == InAlpha:
			return box
		case i >= 0 && int(i) < len(prims):
			return res[i]
		}
		return empty
	}
	for i := range prims {
		p := &prims[i]
		a, b := in(p.In[0]), in(p.In[1])
		r, fills := a, false
		switch p.Kind {
		case PrimBlur:
			r = outsetRect(a, mul(3, p.V[0]), mul(3, p.V[1]))
		case PrimOffset:
			r = [4]float32{a[0] + p.V[0], a[1] + p.V[1], a[2] + p.V[0], a[3] + p.V[1]}
		case PrimDropShadow:
			sh := [4]float32{a[0] + p.V[0], a[1] + p.V[1], a[2] + p.V[0], a[3] + p.V[1]}
			r = unionRect(a, outsetRect(sh, mul(3, p.V[2]), mul(3, p.V[3])))
		case PrimMorph:
			if p.Mode == MorphDilate {
				r = outsetRect(a, p.V[0], p.V[1])
			}
		case PrimDisplace:
			s := abs32(p.V[0]) / 2
			r = outsetRect(a, s, s)
		case PrimMatrix:
			fills = p.V[19] > 0
		case PrimTransfer:
			fills = p.LUT != 0 && m.Slice(p.LUT, 4*256)[3*256] != 0
		case PrimComposite:
			r = unionRect(a, b)
			switch p.Mode {
			case OpIn:
				r = intersectRect(a, b)
			case OpAtop:
				r = b
			case OpArithmetic:
				k := p.V
				switch {
				case k[3] > 0:
					fills = true
				case k[1] > 0 && k[2] > 0:
				case k[1] > 0:
					r = a
				case k[2] > 0:
					r = b
				case k[0] > 0:
					r = intersectRect(a, b)
				default:
					r = empty
				}
			}
		case PrimBlend:
			r = unionRect(a, b)
		case PrimMerge:
			r = empty
			if p.Ins == 0 {
				break
			}
			n := m.U32(p.Ins)
			ins := unsafe.Slice((*int32)(m.Ptr(p.Ins+4)), n)
			for _, j := range ins {
				r = unionRect(r, in(j))
			}
		case PrimFlood, PrimTurbulence, PrimImage, PrimTile, PrimDiffuse, PrimSpecular, PrimConvolve:
			fills = true
		}
		sub := intersectRect(p.Sub, f.Region)
		if fills {
			r = sub
		} else {
			r = intersectRect(r, sub)
		}
		res[i] = r
	}
	return res[len(prims)-1]
}

// filterReach is how far left of and above an output pixel filters ops
// read the content they filter, as Skia maps a layer's bounds back to
// the content it needs; it is maxFilterReach where they read all of it.
func filterReach(m *pagemem.Memory, ops []style.FilterOp) [2]int32 {
	var l, t float32
	for i := len(ops) - 1; i >= 0; i-- {
		op := &ops[i]
		switch op.Kind {
		case style.FilterBlur:
			l, t = l+mul(3, op.A), t+mul(3, op.A)
		case style.FilterDropShadow:
			l, t = max(l, l+op.X+mul(3, op.A)), max(t, t+op.Y+mul(3, op.A))
		case style.FilterSVG:
			r := svgReach(m, pagemem.Ref(op.Color))
			l, t = l+r[0], t+r[1]
		}
	}
	c := func(v float32) int32 { return int32(math.Ceil(float64(min(max(v, 0), maxFilterReach)))) }
	return [2]int32{c(l), c(t)}
}

// svgReach is filterReach for SVG filter program ref: what its last
// primitive needs, carried back through every primitive to the content.
func svgReach(m *pagemem.Memory, ref pagemem.Ref) [2]float32 {
	_, prims := FilterPrims(m, ref)
	if len(prims) == 0 || len(prims) > maxPrims {
		return [2]float32{}
	}
	const all = maxFilterReach
	var need [maxPrims][2]float32
	var used [maxPrims]bool
	used[len(prims)-1] = true
	var src [2]float32
	reads := false
	for i := len(prims) - 1; i >= 0; i-- {
		if !used[i] {
			continue
		}
		p := &prims[i]
		var r, r1 [2]float32
		ins := 1
		switch p.Kind {
		case PrimFlood, PrimTurbulence, PrimImage:
			ins = 0
		case PrimBlur:
			r = [2]float32{3 * p.V[0], 3 * p.V[1]}
		case PrimOffset:
			r = [2]float32{p.V[0], p.V[1]}
		case PrimDropShadow:
			r = [2]float32{max(0, p.V[0]+mul(3, p.V[2])), max(0, p.V[1]+mul(3, p.V[3]))}
		case PrimMorph:
			r = [2]float32{p.V[0], p.V[1]}
		case PrimConvolve:
			r = [2]float32{p.V[ConvTX], p.V[ConvTY]}
			if p.Mode&^ConvAlpha == EdgeWrap {
				r = [2]float32{all, all}
			}
		case PrimDisplace:
			s := abs32(p.V[0]) / 2
			r, ins = [2]float32{s, s}, 2
		case PrimTile:
			r = [2]float32{all, all}
		case PrimDiffuse, PrimSpecular:
			r = [2]float32{1, 1}
		case PrimComposite, PrimBlend:
			ins = 2
		}
		if ins == 2 && p.Kind != PrimDisplace {
			r1 = r
		}
		visit := func(j int32, r [2]float32) {
			v := [2]float32{min(need[i][0]+r[0], all), min(need[i][1]+r[1], all)}
			switch {
			case j == InSource || j == InAlpha:
				reads = true
				src = [2]float32{max(src[0], v[0]), max(src[1], v[1])}
			case j >= 0 && int(j) < i:
				if !used[j] {
					need[j], used[j] = v, true
				} else {
					need[j] = [2]float32{max(need[j][0], v[0]), max(need[j][1], v[1])}
				}
			}
		}
		if p.Kind == PrimMerge {
			if p.Ins != 0 {
				n := m.U32(p.Ins)
				for _, j := range unsafe.Slice((*int32)(m.Ptr(p.Ins+4)), n) {
					visit(j, r)
				}
			}
			continue
		}
		if ins > 0 {
			visit(p.In[0], r)
		}
		if ins > 1 {
			visit(p.In[1], r1)
		}
	}
	if !reads {
		return [2]float32{}
	}
	return src
}

func outsetRect(r [4]float32, dx, dy float32) [4]float32 {
	if r[2] <= r[0] || r[3] <= r[1] {
		return r
	}
	// Rounded on their own, so that no caller's product is fused into
	// the sums.
	dx, dy = float32(dx), float32(dy)
	return [4]float32{r[0] - dx, r[1] - dy, r[2] + dx, r[3] + dy}
}

func unionRect(a, b [4]float32) [4]float32 {
	switch {
	case a[2] <= a[0] || a[3] <= a[1]:
		return b
	case b[2] <= b[0] || b[3] <= b[1]:
		return a
	}
	return [4]float32{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}

func intersectRect(a, b [4]float32) [4]float32 {
	r := [4]float32{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
	if r[2] <= r[0] || r[3] <= r[1] {
		return [4]float32{}
	}
	return r
}

// FilterPrims is program f's primitives, in m.
func FilterPrims(m *pagemem.Memory, ref pagemem.Ref) (*SVGFilter, []FilterPrim) {
	f := (*SVGFilter)(m.Ptr(ref))
	return f, unsafe.Slice((*FilterPrim)(m.Ptr(ref+pagemem.Ref(unsafe.Sizeof(SVGFilter{})))), f.N)
}

// filterList is the filter list at ref with each reference to an SVG
// filter compiled for a w×h border box; 0 if one names no filter element,
// which leaves the box unfiltered. As in Chrome, a filter that draws
// nothing, having no primitives or no region, is left out.
func (e *engine) filterList(ref pagemem.Ref, w, h float32) pagemem.Ref {
	return e.compileFilters(ref, w, h, false)
}

// backdropList is filterList for a backdrop filter, which, as in Chrome,
// leaves out references to no filter element and keeps the rest.
func (e *engine) backdropList(ref pagemem.Ref, w, h float32) pagemem.Ref {
	return e.compileFilters(ref, w, h, true)
}

func (e *engine) compileFilters(ref pagemem.Ref, w, h float32, backdrop bool) pagemem.Ref {
	ops := style.Filters(e.mem, ref)
	urls := false
	for i := range ops {
		urls = urls || ops[i].Kind == style.FilterURL
		if backdrop && grayingBackdrop(&ops[i]) {
			e.list.GrayText = true
		}
	}
	if !urls {
		return ref
	}
	size := uint32(unsafe.Sizeof(style.FilterOp{}))
	out := e.frame.Alloc(4+uint32(len(ops))*size, 4)
	list := unsafe.Slice((*style.FilterOp)(e.mem.Ptr(out+4)), len(ops))
	n := 0
	for _, op := range ops {
		if op.Kind == style.FilterURL {
			prog, ok := e.svgFilter(pagemem.Ref(op.Color), w, h)
			if !ok && !backdrop {
				// Chrome draws the box as if unfiltered, but still in a
				// layer of its own: an empty list.
				e.mem.SetU32(out, 0)
				return out
			}
			if prog == 0 {
				continue
			}
			op.Kind, op.Color = style.FilterSVG, uint32(prog)
		}
		list[n] = op
		n++
	}
	if n == 0 {
		return 0
	}
	e.mem.SetU32(out, uint32(n))
	return out
}

// idScope makes svgByID find the ids of the document being drawn: the
// SVG's being drawn, or the page's.
func (e *engine) idScope() {
	top := e.root
	if e.svgDrawing {
		top = e.svgScope
	}
	for p := e.doc.Parent(top); p != 0; p = e.doc.Parent(top) {
		top = p
	}
	if top != e.svgScope {
		e.svgScope, e.svgIDsMade = top, false
	}
}

// svgFilter compiles the filter element reference ref names for a w×h
// box; ok is false if it names none, and prog 0 if it draws nothing.
func (e *engine) svgFilter(ref pagemem.Ref, w, h float32) (prog pagemem.Ref, ok bool) {
	if ref == 0 || e.root == 0 {
		return 0, false
	}
	d := e.doc
	e.idScope()
	f := e.svgByID(style.Server(e.mem, ref))
	if f == 0 || d.NS(f) != dom.NSSVG || string(d.Name(f)) != "filter" {
		return 0, false
	}
	bbox := func(n dom.Ref, attr string) bool {
		v, _ := d.Attr(n, attr)
		return string(trimSpaces(v)) == "objectBoundingBox"
	}
	fbox := true
	if v, ok := d.Attr(f, "filterUnits"); ok {
		fbox = string(trimSpaces(v)) != "userSpaceOnUse"
	}
	pbox := bbox(f, "primitiveUnits")
	region := [4]float32{
		e.svgUnit(f, "x", w, fbox, -0.1*w), e.svgUnit(f, "y", h, fbox, -0.1*h),
		e.svgUnit(f, "width", w, fbox, 1.2*w), e.svgUnit(f, "height", h, fbox, 1.2*h)}
	o, bo := e.filterOrigin, e.filterBox
	if fbox {
		region[0], region[1] = region[0]+bo[0], region[1]+bo[1]
	} else {
		region[0], region[1] = region[0]+o[0], region[1]+o[1]
	}
	if region[2] <= 0 || region[3] <= 0 {
		return 0, true
	}
	region[2] += region[0]
	region[3] += region[1]

	n := 0
	for k := d.FirstChild(f); k != 0; k = d.Next(k) {
		if d.Kind(k) == dom.KindElement && d.NS(k) == dom.NSSVG && n < maxPrims {
			n++
		}
	}
	if n == 0 {
		return 0, true
	}
	head := uint32(unsafe.Sizeof(SVGFilter{}))
	prog = e.frame.Alloc(head+uint32(n)*uint32(unsafe.Sizeof(FilterPrim{})), 4)
	f0 := (*SVGFilter)(e.mem.Ptr(prog))
	f0.Region, f0.Origin, f0.N = region, o, uint32(n)
	_, prims := FilterPrims(e.mem, prog)
	var names [maxPrims][]byte
	input := func(k dom.Ref, attr string, i int) int32 {
		v, ok := d.Attr(k, attr)
		v = trimSpaces(v)
		switch {
		case !ok || len(v) == 0:
		case string(v) == "SourceGraphic":
			return InSource
		case string(v) == "SourceAlpha":
			return InAlpha
		case string(v) == "BackgroundImage" || string(v) == "BackgroundAlpha" ||
			string(v) == "FillPaint" || string(v) == "StrokePaint":
			return InNone
		default:
			for j := i - 1; j >= 0; j-- {
				if string(names[j]) == string(v) {
					return int32(j)
				}
			}
		}
		if i == 0 {
			return InSource
		}
		return int32(i - 1)
	}
	i := 0
	for k := d.FirstChild(f); k != 0 && i < n; k = d.Next(k) {
		if d.Kind(k) != dom.KindElement || d.NS(k) != dom.NSSVG {
			continue
		}
		p := &prims[i]
		p.In = [2]int32{input(k, "in", i), input(k, "in2", i)}
		if v, ok := d.Attr(k, "result"); ok {
			names[i] = trimSpaces(v)
		}
		ps := e.svgStyle(k).X(e.mem).Paint
		if ps.Flags&style.FilterSRGB == 0 {
			p.Linear = 1
		}
		p.Sub = region
		if v, ok := e.svgUnitOK(k, "x", w, pbox); ok {
			p.Sub[0] = v + o[0]
			if pbox {
				p.Sub[0] = v + bo[0]
			}
		}
		if v, ok := e.svgUnitOK(k, "y", h, pbox); ok {
			p.Sub[1] = v + o[1]
			if pbox {
				p.Sub[1] = v + bo[1]
			}
		}
		if v, ok := e.svgUnitOK(k, "width", w, pbox); ok {
			p.Sub[2] = p.Sub[0] + max(v, 0)
		}
		if v, ok := e.svgUnitOK(k, "height", h, pbox); ok {
			p.Sub[3] = p.Sub[1] + max(v, 0)
		}
		flood := func() uint32 {
			c := ps.FloodColor
			a := math.Round(float64(c>>24) * float64(ps.FloodOpacity))
			return c&0xffffff | uint32(a)<<24
		}
		pair := func(attr string, sx, sy float32) (float32, float32) {
			var v [2]float32
			switch e.svgNumbers(k, attr, v[:]) {
			case 1:
				v[1] = v[0]
			case 2:
			default:
				return 0, 0
			}
			if pbox {
				return mul(v[0], sx), mul(v[1], sy)
			}
			return v[0], v[1]
		}
		switch string(d.Name(k)) {
		case "feGaussianBlur":
			p.Kind = PrimBlur
			p.V[0], p.V[1] = pair("stdDeviation", w, h)
			if p.V[0] < 0 || p.V[1] < 0 {
				p.Kind = PrimCopy
			}
		case "feOffset":
			p.Kind = PrimOffset
			p.V[0], p.V[1] = e.svgPrimLen(k, "dx", w, pbox), e.svgPrimLen(k, "dy", h, pbox)
		case "feDropShadow":
			p.Kind, p.Color = PrimDropShadow, flood()
			p.V[0], p.V[1] = 2, 2
			if v, ok := d.Attr(k, "dx"); ok && len(trimSpaces(v)) > 0 {
				p.V[0] = e.svgPrimLen(k, "dx", w, pbox)
			}
			if v, ok := d.Attr(k, "dy"); ok && len(trimSpaces(v)) > 0 {
				p.V[1] = e.svgPrimLen(k, "dy", h, pbox)
			}
			p.V[2], p.V[3] = 2, 2
			if _, ok := d.Attr(k, "stdDeviation"); ok {
				p.V[2], p.V[3] = pair("stdDeviation", w, h)
			}
		case "feFlood":
			p.Kind, p.Color = PrimFlood, flood()
		case "feColorMatrix":
			p.Kind = PrimMatrix
			e.svgColorMatrix(k, &p.V)
		case "feComposite":
			p.Kind = PrimComposite
			v, _ := d.Attr(k, "operator")
			switch string(trimSpaces(v)) {
			case "in":
				p.Mode = OpIn
			case "out":
				p.Mode = OpOut
			case "atop":
				p.Mode = OpAtop
			case "xor":
				p.Mode = OpXor
			case "lighter":
				p.Mode = OpLighter
			case "arithmetic":
				p.Mode = OpArithmetic
				for j, a := range [4]string{"k1", "k2", "k3", "k4"} {
					var kv [1]float32
					if e.svgNumbers(k, a, kv[:]) == 1 {
						p.V[j] = kv[0]
					}
				}
			}
		case "feBlend":
			p.Kind = PrimBlend
			v, _ := d.Attr(k, "mode")
			switch string(trimSpaces(v)) {
			case "multiply":
				p.Mode = BlendMultiply
			case "screen":
				p.Mode = BlendScreen
			case "darken":
				p.Mode = BlendDarken
			case "lighten":
				p.Mode = BlendLighten
			case "difference":
				p.Mode = BlendDifference
			case "exclusion":
				p.Mode = BlendExclusion
			}
		case "feMerge":
			p.Kind = PrimMerge
			m := 0
			for c := d.FirstChild(k); c != 0; c = d.Next(c) {
				if d.Kind(c) == dom.KindElement && string(d.Name(c)) == "feMergeNode" {
					m++
				}
			}
			p.Ins = e.frame.Alloc(4+4*uint32(m), 4)
			e.mem.SetU32(p.Ins, uint32(m))
			ins := unsafe.Slice((*int32)(e.mem.Ptr(p.Ins+4)), m)
			j := 0
			for c := d.FirstChild(k); c != 0; c = d.Next(c) {
				if d.Kind(c) == dom.KindElement && string(d.Name(c)) == "feMergeNode" {
					ins[j] = input(c, "in", i)
					j++
				}
			}
		case "feComponentTransfer":
			p.Kind = PrimTransfer
			p.LUT = e.frame.Alloc(4*256, 4)
			e.svgTransfer(k, e.mem.Slice(p.LUT, 4*256))
		case "feMorphology":
			p.Kind = PrimMorph
			if v, _ := d.Attr(k, "operator"); string(trimSpaces(v)) == "dilate" {
				p.Mode = MorphDilate
			}
			// As in Chrome, a negative radius counts as 0, and a radius
			// of 0 leaves that direction as it is.
			p.V[0], p.V[1] = pair("radius", w, h)
			p.V[0], p.V[1] = max(p.V[0], 0), max(p.V[1], 0)
		case "feTurbulence":
			p.Kind = PrimTurbulence
			e.svgTurbulence(k, p)
		case "feConvolveMatrix":
			p.Kind = PrimConvolve
			e.svgConvolve(k, p)
		case "feDisplacementMap":
			p.Kind = PrimDisplace
			p.V[0] = e.svgPrimLen(k, "scale", w, pbox)
			p.Mode = svgChannel(d, k, "xChannelSelector") | svgChannel(d, k, "yChannelSelector")<<2
		case "feTile":
			p.Kind = PrimTile
		case "feDiffuseLighting", "feSpecularLighting":
			p.Kind, p.Color = PrimDiffuse, ps.LightingColor
			if string(d.Name(k)) == "feSpecularLighting" {
				p.Kind = PrimSpecular
			}
			e.svgLighting(k, p, w, h, pbox)
		case "feImage":
			e.svgImageFilter(k, p)
		default:
			p.Kind = PrimCopy
		}
		i++
	}
	return prog, true
}

// svgUnit is filter attribute attr of n: with bbox, a number or
// percentage of base; otherwise a length. def if missing or invalid.
func (e *engine) svgUnit(n dom.Ref, attr string, base float32, bbox bool, def float32) float32 {
	if v, ok := e.svgUnitOK(n, attr, base, bbox); ok {
		return v
	}
	return def
}

func (e *engine) svgUnitOK(n dom.Ref, attr string, base float32, bbox bool) (float32, bool) {
	if !bbox {
		return e.svgLenOK(n, attr, base)
	}
	v, ok := e.doc.Attr(n, attr)
	if !ok {
		return 0, false
	}
	v = trimSpaces(v)
	f, k, ok := style.Number(v)
	if !ok {
		return 0, false
	}
	switch string(v[k:]) {
	case "":
	case "%":
		f /= 100
	default:
		return 0, false
	}
	return mul(float32(max(min(f, 1e7), -1e7)), base), true
}

// svgPrimLen is primitive length attr of n, a fraction of base in
// objectBoundingBox units; 0 if missing.
func (e *engine) svgPrimLen(n dom.Ref, attr string, base float32, bbox bool) float32 {
	var v [1]float32
	if e.svgNumbers(n, attr, v[:]) != 1 {
		return 0
	}
	if bbox {
		return mul(v[0], base)
	}
	return v[0]
}

// svgNumbers reads the list of numbers attr of n into out, returning how
// many there are: len(out)+1 if more, -1 if invalid.
func (e *engine) svgNumbers(n dom.Ref, attr string, out []float32) int {
	v, ok := e.doc.Attr(n, attr)
	if !ok {
		return 0
	}
	c := 0
	for {
		for len(v) > 0 && (v[0] == ' ' || v[0] == ',' || v[0] == '\t' || v[0] == '\n' || v[0] == '\r') {
			v = v[1:]
		}
		if len(v) == 0 {
			return c
		}
		f, k, ok := style.Number(v)
		if !ok {
			return -1
		}
		if c == len(out) {
			return c + 1
		}
		out[c] = float32(max(min(f, 1e7), -1e7))
		c++
		v = v[k:]
	}
}

// svgColorMatrix sets m to feColorMatrix n's matrix.
func (e *engine) svgColorMatrix(n dom.Ref, m *[20]float32) {
	*m = [20]float32{0: 1, 6: 1, 12: 1, 18: 1}
	t, _ := e.doc.Attr(n, "type")
	var v [20]float32
	c := e.svgNumbers(n, "values", v[:])
	switch string(trimSpaces(t)) {
	case "saturate":
		s := float32(1)
		if c == 1 {
			s = v[0]
		}
		r := [9]float32{0.213 + mul(0.787, s), 0.715 - mul(0.715, s), 0.072 - mul(0.072, s),
			0.213 - mul(0.213, s), 0.715 + mul(0.285, s), 0.072 - mul(0.072, s),
			0.213 - mul(0.213, s), 0.715 - mul(0.715, s), 0.072 + mul(0.928, s)}
		for k := range 3 {
			copy(m[5*k:5*k+3], r[3*k:3*k+3])
		}
	case "hueRotate":
		a := float64(0)
		if c == 1 {
			a = float64(v[0])
		}
		s, co := math.Sincos(a * math.Pi / 180)
		cs := func(x, y, z float64) float32 { return float32(x + float64(co*y) + float64(s*z)) }
		r := [9]float32{cs(0.213, 0.787, -0.213), cs(0.715, -0.715, -0.715), cs(0.072, -0.072, 0.928),
			cs(0.213, -0.213, 0.143), cs(0.715, 0.285, 0.140), cs(0.072, -0.072, -0.283),
			cs(0.213, -0.213, -0.787), cs(0.715, -0.715, 0.715), cs(0.072, 0.928, 0.072)}
		for k := range 3 {
			copy(m[5*k:5*k+3], r[3*k:3*k+3])
		}
	case "luminanceToAlpha":
		*m = [20]float32{15: 0.2125, 16: 0.7154, 17: 0.0721}
	default:
		if c == 20 {
			*m = v
		}
	}
}

// svgTransfer fills lut, four tables of 256 bytes, from the feFunc
// children of feComponentTransfer n.
func (e *engine) svgTransfer(n dom.Ref, lut []byte) {
	for ch := range 4 {
		for i := range 256 {
			lut[256*ch+i] = byte(i)
		}
	}
	d := e.doc
	var tv [256]float32
	for k := d.FirstChild(n); k != 0; k = d.Next(k) {
		if d.Kind(k) != dom.KindElement {
			continue
		}
		ch := -1
		switch string(d.Name(k)) {
		case "feFuncR":
			ch = 0
		case "feFuncG":
			ch = 1
		case "feFuncB":
			ch = 2
		case "feFuncA":
			ch = 3
		}
		if ch < 0 {
			continue
		}
		t, _ := d.Attr(k, "type")
		num := func(attr string, def float32) float32 {
			var v [1]float32
			if e.svgNumbers(k, attr, v[:]) == 1 {
				return v[0]
			}
			return def
		}
		nt := e.svgNumbers(k, "tableValues", tv[:])
		slope, icpt := num("slope", 1), num("intercept", 0)
		amp, expo, off := num("amplitude", 1), num("exponent", 1), num("offset", 0)
		kind := string(trimSpaces(t))
		if (kind == "table" || kind == "discrete") && (nt <= 0 || nt > len(tv)) {
			continue
		}
		for i := range 256 {
			c := float32(i) / 255
			var r float32
			switch kind {
			case "table":
				if nt == 1 {
					r = tv[0]
					break
				}
				seg := float32(nt - 1)
				j := min(int(mul(c, seg)), nt-2)
				r = tv[j] + mul(mul(c, seg)-float32(j), tv[j+1]-tv[j])
			case "discrete":
				r = tv[min(int(mul(c, float32(nt))), nt-1)]
			case "linear":
				r = mul(slope, c) + icpt
			case "gamma":
				r = mul(amp, float32(math.Pow(float64(c), float64(expo)))) + off
			default:
				r = c
			}
			lut[256*ch+i] = byte(math.Round(float64(min(max(r, 0), 1)) * 255))
		}
	}
}

// svgNumber is number attr of n, def if missing or invalid.
func (e *engine) svgNumber(n dom.Ref, attr string, def float32) float32 {
	var v [1]float32
	if e.svgNumbers(n, attr, v[:]) == 1 {
		return v[0]
	}
	return def
}

// svgTurbulence sets up feTurbulence n. As in Chrome, its frequencies
// are not scaled by objectBoundingBox units.
func (e *engine) svgTurbulence(n dom.Ref, p *FilterPrim) {
	var f [2]float32
	switch e.svgNumbers(n, "baseFrequency", f[:]) {
	case 1:
		f[1] = f[0]
	case 2:
	default:
		f = [2]float32{}
	}
	if f[0] < 0 || f[1] < 0 {
		p.Kind, p.In[0] = PrimCopy, InNone
		return
	}
	p.V[TurbFX], p.V[TurbFY] = f[0], f[1]
	p.V[TurbSeed] = e.svgNumber(n, "seed", 0)
	p.V[TurbScale] = 1
	p.V[TurbOctaves] = float32(math.Trunc(float64(max(min(e.svgNumber(n, "numOctaves", 1), 32), 0))))
	d := e.doc
	if v, _ := d.Attr(n, "type"); string(trimSpaces(v)) == "fractalNoise" {
		p.Mode |= TurbFractal
	}
	if v, _ := d.Attr(n, "stitchTiles"); string(trimSpaces(v)) == "stitch" {
		p.Mode |= TurbStitch
	}
}

// maxKernel is the most numbers a convolution's kernel can have.
const maxKernel = 1024

// svgConvolve sets up feConvolveMatrix n. As in Chrome, an order,
// kernel or target that does not fit makes it transparent.
func (e *engine) svgConvolve(n dom.Ref, p *FilterPrim) {
	d := e.doc
	var o [2]float32
	switch e.svgNumbers(n, "order", o[:]) {
	case 0:
		o = [2]float32{3, 3}
	case 1:
		o[1] = o[0]
	case 2:
	default:
		o = [2]float32{}
	}
	if o[0] < 1 || o[1] < 1 || o[0] != float32(math.Trunc(float64(o[0]))) || o[1] != float32(math.Trunc(float64(o[1]))) ||
		mul(o[0], o[1]) > maxKernel {
		p.Kind, p.In[0] = PrimCopy, InNone
		return
	}
	ow, oh := int(o[0]), int(o[1])
	size := ow * oh
	p.LUT = e.frame.Alloc(4*uint32(size), 4)
	k := unsafe.Slice((*float32)(e.mem.Ptr(p.LUT)), size)
	ok := e.svgNumbers(n, "kernelMatrix", k) == size
	for i := range size / 2 {
		k[i], k[size-1-i] = k[size-1-i], k[i]
	}
	div := float32(0)
	for _, v := range k {
		div += v
	}
	if div == 0 {
		div = 1
	}
	if v, set := d.Attr(n, "divisor"); set && len(trimSpaces(v)) > 0 {
		div = e.svgNumber(n, "divisor", div)
	}
	tx := e.svgNumber(n, "targetX", float32(ow/2))
	ty := e.svgNumber(n, "targetY", float32(oh/2))
	if ok && div == 0 {
		// Chrome passes the input on for a divisor of 0.
		p.Kind = PrimCopy
		return
	}
	if !ok || tx < 0 || tx >= o[0] || ty < 0 || ty >= o[1] {
		p.Kind, p.In[0] = PrimCopy, InNone
		return
	}
	p.V[ConvW], p.V[ConvH], p.V[ConvDivisor] = o[0], o[1], div
	p.V[ConvBias] = e.svgNumber(n, "bias", 0)
	p.V[ConvTX], p.V[ConvTY] = float32(math.Trunc(float64(tx))), float32(math.Trunc(float64(ty)))
	switch v, _ := d.Attr(n, "edgeMode"); string(trimSpaces(v)) {
	case "wrap":
		p.Mode = EdgeWrap
	case "none":
		p.Mode = EdgeNone
	}
	if v, _ := d.Attr(n, "preserveAlpha"); string(trimSpaces(v)) != "true" {
		p.Mode |= ConvAlpha
	}
}

// svgChannel is the channel selector attr of n: 0 to 3 for R, G, B and
// A, the default.
func svgChannel(d *dom.Document, n dom.Ref, attr string) uint32 {
	v, _ := d.Attr(n, attr)
	switch string(trimSpaces(v)) {
	case "R":
		return 0
	case "G":
		return 1
	case "B":
		return 2
	}
	return 3
}

// svgLighting sets up lighting primitive n for a w×h box from its first
// light source; with none it is transparent.
func (e *engine) svgLighting(n dom.Ref, p *FilterPrim, w, h float32, pbox bool) {
	d := e.doc
	p.V[LightSurface] = e.svgNumber(n, "surfaceScale", 1)
	if p.Kind == PrimSpecular {
		p.V[LightConst] = e.svgNumber(n, "specularConstant", 1)
		p.V[LightExp] = min(max(e.svgNumber(n, "specularExponent", 1), 1), 128)
	} else {
		p.V[LightConst] = e.svgNumber(n, "diffuseConstant", 1)
	}
	// Positions in objectBoundingBox units are fractions of the box; z
	// is of its diagonal over √2.
	sz := float32(math.Sqrt(float64(mul(w, w)+mul(h, h)) / 2))
	point := func(l dom.Ref, ax, ay, az string, out []float32) {
		out[0], out[1], out[2] = e.svgNumber(l, ax, 0), e.svgNumber(l, ay, 0), e.svgNumber(l, az, 0)
		if pbox {
			// From the bounding box's top left to user space's origin.
			dx, dy := e.filterBox[0]-e.filterOrigin[0], e.filterBox[1]-e.filterOrigin[1]
			out[0], out[1], out[2] = mul(out[0], w)+dx, mul(out[1], h)+dy, mul(out[2], sz)
		}
	}
	for l := d.FirstChild(n); l != 0; l = d.Next(l) {
		if d.Kind(l) != dom.KindElement || d.NS(l) != dom.NSSVG {
			continue
		}
		switch string(d.Name(l)) {
		case "feDistantLight":
			p.Mode = LightDistant
			az := float64(e.svgNumber(l, "azimuth", 0)) * math.Pi / 180
			el := float64(e.svgNumber(l, "elevation", 0)) * math.Pi / 180
			sa, ca := math.Sincos(az)
			se, ce := math.Sincos(el)
			p.V[LightX], p.V[LightY], p.V[LightZ] = float32(ca*ce), float32(sa*ce), float32(se)
		case "fePointLight":
			p.Mode = LightPoint
			point(l, "x", "y", "z", p.V[LightX:])
		case "feSpotLight":
			p.Mode = LightSpot
			point(l, "x", "y", "z", p.V[LightX:])
			point(l, "pointsAtX", "pointsAtY", "pointsAtZ", p.V[LightAtX:])
			p.V[LightSpotExp] = min(max(e.svgNumber(l, "specularExponent", 1), 1), 128)
			// Without a cone, or with one of 0 or wider than 90°, Chrome
			// lights the half space the spot faces.
			cone := math.Abs(float64(e.svgNumber(l, "limitingConeAngle", 0)))
			if cone == 0 || cone > 90 {
				cone = 90
			}
			p.V[LightCone] = float32(math.Cos(cone * math.Pi / 180))
		default:
			continue
		}
		return
	}
	p.Kind, p.In[0] = PrimCopy, InNone
}

// svgImageFilter sets up feImage n, which draws the image it loaded into
// its subregion as preserveAspectRatio fits it. Images that did not load
// and references to elements are transparent.
func (e *engine) svgImageFilter(n dom.Ref, p *FilterPrim) {
	ref, img := e.loaded(n)
	if img == nil || img.W == 0 || img.H == 0 {
		p.Kind, p.In[0] = PrimCopy, InNone
		return
	}
	p.Kind, p.LUT = PrimImage, ref
	w, h := p.Sub[2]-p.Sub[0], p.Sub[3]-p.Sub[1]
	iw, ih := float32(img.W), float32(img.H)
	sx, sy := w/iw, h/ih
	ax, ay, slice := e.svgAspect(n)
	if ax >= 0 {
		s := min(sx, sy)
		if slice {
			s = max(sx, sy)
		}
		sx, sy = s, s
	}
	p.V[2], p.V[3] = mul(iw, sx), mul(ih, sy)
	if ax > 0 {
		p.V[0] = mul(w-p.V[2], float32(ax)) / 2
	}
	if ay > 0 {
		p.V[1] = mul(h-p.V[3], float32(ay)) / 2
	}
}

// scaleFilters is filter list ref with its lengths multiplied by s: a
// copy of the list, with its SVG filters, compiled for it alone, scaled
// in place.
func (e *engine) scaleFilters(ref pagemem.Ref, s float32) pagemem.Ref {
	ops := style.Filters(e.mem, ref)
	if len(ops) == 0 {
		return ref
	}
	size := uint32(unsafe.Sizeof(style.FilterOp{}))
	out := e.frame.Alloc(4+uint32(len(ops))*size, 4)
	e.mem.SetU32(out, uint32(len(ops)))
	list := unsafe.Slice((*style.FilterOp)(e.mem.Ptr(out+4)), len(ops))
	copy(list, ops)
	for i := range list {
		op := &list[i]
		switch op.Kind {
		case style.FilterBlur:
			op.A = mul(op.A, s)
		case style.FilterDropShadow:
			op.X, op.Y, op.A = mul(op.X, s), mul(op.Y, s), mul(op.A, s)
		case style.FilterSVG:
			scaleProgram(e.mem, pagemem.Ref(op.Color), s)
		}
	}
	return out
}

// scaleProgram multiplies the lengths of SVG filter program ref by s.
func scaleProgram(m *pagemem.Memory, ref pagemem.Ref, s float32) {
	f, prims := FilterPrims(m, ref)
	for i := range f.Region {
		f.Region[i] = mul(f.Region[i], s)
	}
	f.Origin = [2]float32{mul(f.Origin[0], s), mul(f.Origin[1], s)}
	scale := func(v []float32) {
		for i := range v {
			v[i] = mul(v[i], s)
		}
	}
	for i := range prims {
		p := &prims[i]
		scale(p.Sub[:])
		switch p.Kind {
		case PrimBlur, PrimOffset, PrimMorph:
			scale(p.V[:2])
		case PrimDropShadow, PrimImage:
			scale(p.V[:4])
		case PrimDisplace:
			scale(p.V[:1])
		case PrimTurbulence:
			p.V[TurbFX], p.V[TurbFY] = p.V[TurbFX]/s, p.V[TurbFY]/s
			p.V[TurbScale] = mul(p.V[TurbScale], s)
		case PrimDiffuse, PrimSpecular:
			p.V[LightSurface] = mul(p.V[LightSurface], s)
			if p.Mode != LightDistant {
				scale(p.V[LightX : LightZ+1])
				scale(p.V[LightAtX : LightAtZ+1])
			}
		}
	}
}

// grayingBackdrop reports whether Chrome draws a page's text grayscale for
// a backdrop filter with op in it.
func grayingBackdrop(op *style.FilterOp) bool {
	switch op.Kind {
	case style.FilterURL, style.FilterSVG, style.FilterHueRotate:
		return true
	case style.FilterInvert:
		return op.A > 0.5
	case style.FilterContrast, style.FilterSaturate:
		return op.A > 1
	}
	return false
}
