package style

import (
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// Image kinds.
const (
	ImageURL = iota + 1
	ImageLinear
	ImageRadial
	ImageConic
)

// Radial gradient extents.
const (
	ExtentFarthestCorner = iota
	ExtentFarthestSide
	ExtentClosestCorner
	ExtentClosestSide
	ExtentExplicit
)

// Sides a linear gradient points to, for the corner forms of "to".
const (
	ToTop = 1 << iota
	ToRight
	ToBottom
	ToLeft
)

// Image is one background layer's image in style memory: a url(), a
// gradient with NStops Stop records following it, or, with no Kind, none
// in a list of layers that is not all none. Lengths are px; the bits
// of Pct mark R[0] and R[1] as percentages instead. The center is At px
// plus AtPct percent.
type Image struct {
	Kind      uint8
	Repeating uint8
	Ellipse   uint8 // a radial gradient is an ellipse, not a circle
	Extent    uint8
	Corner    uint8 // a linear gradient points to this corner; 0: along Angle
	NStops    uint8
	Pct       uint8
	Space     uint8 // the color space the stops are interpolated in
	Hue       uint8 // how hues are interpolated, in a polar Space
	// To is the sides a linear gradient's "to" names, 0 if it has an
	// angle instead, and In is 1 if its color interpolation method is
	// given, as getComputedStyle prints them.
	To, In    uint8
	_         uint8
	Angle     float32 // degrees clockwise from "to top"; a conic one's "from"
	R         [2]float32
	At, AtPct [2]float32
	URL       pagemem.Ref // ImageURL: the URL as written, in style memory
	URLLen    uint32
	Next      pagemem.Ref // the layer below, 0: none
}

// Stop kinds: StopAt, with StopPct when its position is written as a
// percentage, and with StopHint for a color hint, a position with no
// color between two stops where their colors mix half and half.
const (
	StopAuto = iota
	StopAt
	StopPct  = 2
	StopHint = 4
)

// Stop is a gradient color stop.
type Stop struct {
	Color    uint32
	Pos, Pct float32 // StopAt: px (a conic gradient's degrees) plus percent of the gradient line
	Kind     uint32
	// Exact is 1 when the gradient is interpolated in a space other than
	// sRGB or has a lab(), lch(), oklab() or oklch() color: RGB is then
	// the stop's color as Blink gives it to Skia, in sRGB, unclamped.
	Exact uint32
	RGB   [3]float32
	// src and alpha are the color as Blink keeps it, which the hints
	// beside the stop mix from.
	src   srcColor
	alpha float32
	// none has a bit for each parameter of the color that is none, in
	// space noneIn, alpha's 8.
	none, noneIn uint8
}

// ExactAlpha is the alpha Blink gives Skia with the stop's RGB: an rgb()
// color's, a hex or a named one's in 8 bits, any other's as it was given.
func (s *Stop) ExactAlpha() float32 { return s.alpha }

// Color spaces a gradient's stops are interpolated in. SpaceAuto is
// SpaceSRGB if all of them are legacy sRGB colors and SpaceOklab if not.
const (
	SpaceAuto = iota
	SpaceSRGB
	SpaceSRGBLinear
	SpaceOklab
	SpaceOklch
	SpaceLab
	SpaceLch
	SpaceHSL
	SpaceHWB
	// The spaces of color() but sRGB and sRGB-linear. A gradient is drawn
	// interpolated in sRGB-linear for XYZ (see PaintSpace).
	SpaceDisplayP3
	SpaceA98RGB
	SpaceProPhotoRGB
	SpaceRec2020
	SpaceXYZD50
	SpaceXYZD65
)

// Hue interpolation methods.
const (
	HueShorter = iota
	HueLonger
	HueIncreasing
	HueDecreasing
)

const maxStops = 64

// GetImage reads the Image at ref and its stops.
func GetImage(m *pagemem.Memory, ref pagemem.Ref) (*Image, []Stop) {
	img := (*Image)(m.Ptr(ref))
	stops := unsafe.Slice((*Stop)(m.Ptr(ref+uint32(unsafe.Sizeof(Image{})))), img.NStops)
	return img, stops
}

// imageLayers reads background-image's comma-separated layers, storing them
// as linked Image records if a.arena is set. 0 is none.
func (a *applier) imageLayers(r *reader) (pagemem.Ref, bool) {
	var refs [8]pagemem.Ref
	n := 0
	for {
		ref, ok := a.imageValue(r)
		if !ok {
			return 0, false
		}
		if n < len(refs) {
			refs[n] = ref
			n++
		}
		if r.done() {
			break
		}
		if !r.comma() {
			return 0, false
		}
	}
	return a.layers(refs[:n]), true
}

// layers links image layers refs, the top one first, into a list of
// records each above the next. A layer of none is a record of no Kind,
// which keeps the layers below it at their places in the lists of their
// positions, sizes and the rest, unless all are none: then there is no
// list.
func (a *applier) layers(refs []pagemem.Ref) pagemem.Ref {
	if a.arena == nil || !slices.ContainsFunc(refs, func(r pagemem.Ref) bool { return r != 0 }) {
		return 0
	}
	top := pagemem.Ref(0)
	for i := len(refs) - 1; i >= 0; i-- {
		if refs[i] == 0 {
			top = a.store(&Image{Next: top}, nil)
		} else {
			top = a.above(refs[i], top)
		}
	}
	return top
}

// imageValue reads none, a url() or a gradient. A layer that is none, or
// that can't be stored, is 0.
func (a *applier) imageValue(r *reader) (pagemem.Ref, bool) {
	t := r.peek()
	if t == nil {
		return 0, false
	}
	switch t.Kind {
	case css.Ident:
		if r.keyword("none") {
			return 0, true
		}
		return 0, false
	case css.URL:
		r.i++
		return a.urlImage(r.text(t)), true
	case css.Function:
		save := r.i
		name, args, _ := r.function()
		var img Image
		var stops [maxStops]Stop
		ok := false
		switch {
		case equalFold(name, "url"):
			s := args.peek()
			if s == nil || s.Kind != css.String {
				return 0, false
			}
			args.i++
			if !args.done() {
				return 0, false
			}
			return a.urlImage(args.text(s)), true
		case equalFold(name, "linear-gradient"), equalFold(name, "repeating-linear-gradient"):
			img.Kind = ImageLinear
			ok = a.linear(&args, &img)
		case equalFold(name, "radial-gradient"), equalFold(name, "repeating-radial-gradient"):
			img.Kind = ImageRadial
			ok = a.radial(&args, &img)
		case equalFold(name, "conic-gradient"), equalFold(name, "repeating-conic-gradient"):
			img.Kind = ImageConic
			ok = a.conic(&args, &img)
		default:
			r.i = save
			return 0, false
		}
		if len(name) > 9 && equalFold(name[:10], "repeating-") {
			img.Repeating = 1
		}
		n := 0
		var srcs [maxStops]srcColor
		if ok {
			n, ok = a.stops(&args, &stops, &srcs, img.Kind == ImageConic)
		}
		if !ok {
			return 0, false
		}
		resolveSpace(&img, stops[:n], srcs[:n])
		img.NStops = uint8(n)
		return a.store(&img, stops[:n]), true
	}
	return 0, false
}

func (a *applier) urlImage(u []byte) pagemem.Ref {
	if a.arena == nil || len(u) == 0 {
		return 0
	}
	img := Image{Kind: ImageURL, URLLen: uint32(len(u))}
	img.URL = a.alloc(uint32(len(u)))
	copy(a.arena.Memory().Slice(img.URL, uint32(len(u))), u)
	img.URL = a.kept(img.URL, uint32(len(u)))
	return a.store(&img, nil)
}

func (a *applier) store(img *Image, stops []Stop) pagemem.Ref {
	if a.arena == nil {
		return 0
	}
	size := uint32(unsafe.Sizeof(Image{})) + uint32(len(stops))*uint32(unsafe.Sizeof(Stop{}))
	ref := a.alloc(size)
	*(*Image)(a.arena.Memory().Ptr(ref)) = *img
	_, st := GetImage(a.arena.Memory(), ref)
	copy(st, stops)
	return a.kept(ref, size)
}

// above is image ref with next as the layer below it, a record of its own
// as records may be shared.
func (a *applier) above(ref, next pagemem.Ref) pagemem.Ref {
	img, stops := GetImage(a.arena.Memory(), ref)
	if img.Next == next {
		return ref
	}
	cp := *img
	cp.Next = next
	return a.store(&cp, stops)
}

// linear reads a linear gradient's direction, if any, and the comma after
// it.
func (a *applier) linear(r *reader, img *Image) bool {
	img.Angle = 180
	in, ok := a.interpolation(r, img)
	if !ok {
		return false
	}
	dir, ok := a.direction(r, img)
	if !ok {
		return false
	}
	if !in && dir {
		if in, ok = a.interpolation(r, img); !ok {
			return false
		}
	}
	if in || dir {
		return r.comma()
	}
	return true
}

// interpolation reads a color interpolation method, "in" a color space
// and, for a polar one, a hue interpolation method; it reports whether
// there was one.
func (a *applier) interpolation(r *reader, img *Image) (in, ok bool) {
	if !r.keyword("in") {
		return false, true
	}
	img.Space, img.Hue, ok = interpolationMethod(r)
	img.In = 1
	return true, ok
}

// PaintSpace is the space img's stops are interpolated in when drawn: its
// Space, but sRGB-linear for XYZ, as interpolation in any linear RGB space
// is the same.
func (img *Image) PaintSpace() uint8 {
	if img.Space == SpaceXYZD50 || img.Space == SpaceXYZD65 {
		return SpaceSRGBLinear
	}
	return img.Space
}

// interpolationMethod reads what follows "in" in a color interpolation
// method: a color space and, for a polar one, a hue interpolation method.
func interpolationMethod(r *reader) (space, hue uint8, ok bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Ident {
		return 0, 0, false
	}
	r.i++
	name := r.text(t)
	polar := false
	switch {
	case equalFold(name, "srgb"):
		space = SpaceSRGB
	case equalFold(name, "srgb-linear"):
		space = SpaceSRGBLinear
	case equalFold(name, "oklab"):
		space = SpaceOklab
	case equalFold(name, "lab"):
		space = SpaceLab
	case equalFold(name, "oklch"):
		space, polar = SpaceOklch, true
	case equalFold(name, "lch"):
		space, polar = SpaceLch, true
	case equalFold(name, "hsl"):
		space, polar = SpaceHSL, true
	case equalFold(name, "hwb"):
		space, polar = SpaceHWB, true
	default:
		if space = rgbSpaceNamed(name); space == 0 {
			return 0, 0, false
		}
	}
	if !polar {
		return space, HueShorter, true
	}
	switch {
	case r.keyword("shorter"):
		hue = HueShorter
	case r.keyword("longer"):
		hue = HueLonger
	case r.keyword("increasing"):
		hue = HueIncreasing
	case r.keyword("decreasing"):
		hue = HueDecreasing
	default:
		return space, HueShorter, true
	}
	return space, hue, r.keyword("hue")
}

// direction reads a linear gradient's angle or side or corner, if any,
// and reports whether there was one.
func (a *applier) direction(r *reader, img *Image) (got, ok bool) {
	if r.keyword("to") {
		var bits uint8
		for range 2 {
			switch {
			case r.keyword("top"):
				bits |= ToTop
			case r.keyword("right"):
				bits |= ToRight
			case r.keyword("bottom"):
				bits |= ToBottom
			case r.keyword("left"):
				bits |= ToLeft
			}
		}
		img.To = bits
		switch bits {
		case ToTop:
			img.Angle = 0
		case ToRight:
			img.Angle = 90
		case ToBottom:
			img.Angle = 180
		case ToLeft:
			img.Angle = 270
		case ToTop | ToRight, ToTop | ToLeft, ToBottom | ToRight, ToBottom | ToLeft:
			img.Corner = bits
		default:
			return true, false
		}
		return true, true
	}
	if deg, ok := a.angle(r); ok {
		img.Angle = float32(deg)
		return true, true
	}
	return false, true
}

// angle reads an angle in degrees; a unitless 0 counts.
func (a *applier) angle(r *reader) (float64, bool) {
	t := r.peek()
	if t == nil {
		return 0, false
	}
	switch t.Kind {
	case css.Number:
		if t.Num == 0 {
			r.i++
			return 0, true
		}
	case css.Dimension:
		if u, ok := angle(r.text(t)); ok {
			r.i++
			return t.Num * u, true
		}
	case css.Function:
		save := r.i
		l := a.lengths(a.emSize())
		if c, ok := l.math(r); ok && c.typ == typAngle {
			return c.num, true
		}
		r.i = save
	}
	return 0, false
}

// radial reads a radial gradient's shape, extent and center, if any, and
// the comma after them.
func (a *applier) radial(r *reader, img *Image) bool {
	img.Ellipse = 1
	img.AtPct = [2]float32{50, 50}
	l := a.lengths(a.emSize())
	in, ok := a.interpolation(r, img)
	if !ok {
		return false
	}
	got, shape := in, false
	nlen := 0
loop:
	for !r.done() {
		switch {
		case r.keyword("circle"):
			img.Ellipse, shape = 0, true
		case r.keyword("ellipse"):
			img.Ellipse, shape = 1, true
		case r.keyword("closest-side"):
			img.Extent = ExtentClosestSide
		case r.keyword("closest-corner"):
			img.Extent = ExtentClosestCorner
		case r.keyword("farthest-side"):
			img.Extent = ExtentFarthestSide
		case r.keyword("farthest-corner"):
			img.Extent = ExtentFarthestCorner
		default:
			if nlen == 2 {
				break loop
			}
			v, pct, ok := l.length(r)
			if !ok || v < 0 {
				break loop
			}
			img.R[nlen] = v
			if pct {
				img.Pct |= 1 << nlen
			}
			nlen++
			img.Extent = ExtentExplicit
		}
		got = true
	}
	switch {
	case nlen == 1 && (shape && img.Ellipse == 1 || img.Pct&1 != 0):
		return false
	case nlen == 1:
		img.Ellipse = 0
		img.R[1] = img.R[0]
	case nlen == 2 && !shape:
		img.Ellipse = 1
	}
	if r.keyword("at") {
		if !a.edgePosition(r, &img.At, &img.AtPct, false) {
			return false
		}
		got = true
	}
	if !in && got {
		if in, ok = a.interpolation(r, img); !ok {
			return false
		}
	}
	if !got && !in {
		return true
	}
	return r.comma()
}

// conic reads a conic gradient's start angle and center, if any, and the
// comma after them.
func (a *applier) conic(r *reader, img *Image) bool {
	img.AtPct = [2]float32{50, 50}
	in, ok := a.interpolation(r, img)
	if !ok {
		return false
	}
	got := false
	if r.keyword("from") {
		deg, ok := a.angle(r)
		if !ok {
			return false
		}
		img.Angle, got = float32(deg), true
	}
	if r.keyword("at") {
		if !a.edgePosition(r, &img.At, &img.AtPct, false) {
			return false
		}
		got = true
	}
	if !in && got {
		if in, ok = a.interpolation(r, img); !ok {
			return false
		}
	}
	if !got && !in {
		return true
	}
	return r.comma()
}

// position reads a one- or two-value position: px plus pct percent.
func (a *applier) position(r *reader, px, pct *[2]float32) bool {
	l := a.lengths(a.emSize())
	var v [2]lenPct
	var axis [2]int // 0: either, 1: horizontal keyword, 2: vertical keyword
	n := 0
	for n < 2 && !r.done() {
		if t := r.peek(); t.Kind == css.Comma {
			break
		}
		switch {
		case r.keyword("left"):
			v[n], axis[n] = lenPct{pct: 0}, 1
		case r.keyword("right"):
			v[n], axis[n] = lenPct{pct: 100}, 1
		case r.keyword("top"):
			v[n], axis[n] = lenPct{pct: 0}, 2
		case r.keyword("bottom"):
			v[n], axis[n] = lenPct{pct: 100}, 2
		case r.keyword("center"):
			v[n] = lenPct{pct: 50}
		default:
			x, ok := l.lengthPct(r, false)
			if !ok {
				if n == 0 {
					return false
				}
				break
			}
			v[n] = x
		}
		n++
	}
	if n == 0 {
		return false
	}
	if n == 1 {
		v[1] = lenPct{pct: 50}
		if axis[0] == 2 {
			v[0], v[1] = v[1], v[0]
		}
	} else {
		if axis[0] == 2 || axis[1] == 1 {
			v[0], v[1], axis[0], axis[1] = v[1], v[0], axis[1], axis[0]
		}
		if axis[0] == 2 || axis[1] == 1 {
			return false
		}
	}
	*px = [2]float32{v[0].px, v[1].px}
	*pct = [2]float32{v[0].pct, v[1].pct}
	return true
}

// resolveSpace settles the space img's stops are interpolated in, sRGB or
// Oklab if none was given, and for any but sRGB of legacy colors on the
// 8-bit grid, the color each stop of color srcs gives Skia.
func resolveSpace(img *Image, stops []Stop, srcs []srcColor) {
	modern, grid := false, true
	for i, s := range srcs {
		if stops[i].Kind&StopHint != 0 {
			continue
		}
		// A legacy color with a channel of none is not interpolated as one.
		modern = modern || s.space != SpaceSRGB || stops[i].none != 0
		c := stops[i].Color
		for k := range 3 {
			grid = grid && s.p[k] == float32(float64(c>>(8*k)&0xff)/255)
		}
	}
	if img.Space == SpaceAuto {
		img.Space = SpaceSRGB
		if modern {
			img.Space = SpaceOklab
		}
	}
	if img.Space == SpaceSRGB && !modern && grid {
		return
	}
	for i := range stops {
		if stops[i].Kind&StopHint == 0 {
			stops[i].Exact, stops[i].RGB = 1, stopSRGB(srcs[i], img.Space)
		}
	}
}

// stops reads a gradient's color stops, and into srcs their colors as
// Blink keeps them; hints between them are read and ignored.
func (a *applier) stops(r *reader, out *[maxStops]Stop, srcs *[maxStops]srcColor, conic bool) (int, bool) {
	l := a.lengths(a.emSize())
	ex := &l.exact
	// at reads a stop's position: a length-percentage, or an angle or a
	// percentage in a conic gradient.
	at := func() (v, pct float32, ok bool) {
		if !conic {
			lp, ok := l.lengthPct(r, false)
			return lp.px, lp.pct, ok
		}
		if t := r.peek(); t != nil && t.Kind == css.Percentage {
			r.i++
			return 0, float32(t.Num), true
		}
		deg, ok := a.angle(r)
		return float32(deg), 0, ok
	}
	n := 0
	for !r.done() {
		*ex = exactColor{}
		c, current, ok := l.color(r)
		if !ok {
			// A hint stands between two stops.
			pct := r.peek() != nil && r.peek().Kind == css.Percentage
			v, p, hint := at()
			if !hint || n == 0 || n == maxStops || out[n-1].Kind&StopHint != 0 || !r.comma() || r.done() {
				return 0, false
			}
			out[n] = Stop{Pos: v, Pct: p, Kind: StopAt | StopHint}
			if pct {
				out[n].Kind |= StopPct
			}
			n++
			continue
		}
		if current {
			c = a.currentColor()
		}
		src := srcColor{SpaceSRGB, vec3{float32(float64(c&0xff) / 255), float32(float64(c>>8&0xff) / 255), float32(float64(c>>16&0xff) / 255)}}
		switch {
		case current:
		case ex.src.space != 0:
			src = ex.src
		case ex.pol.space == SpaceHSL:
			src.p = blinkHSLToSRGB(ex.pol.p[0], ex.pol.p[1], ex.pol.p[2])
		case ex.pol.space == SpaceHWB:
			src.p = blinkHWBToSRGB(ex.pol.p[0], ex.pol.p[1], ex.pol.p[2])
		case ex.set:
			src.p = vec3{float32(ex.v[0] / 255), float32(ex.v[1] / 255), float32(ex.v[2] / 255)}
		}
		alpha := float32(c>>24) / 255
		if ex.set {
			alpha = float32(ex.v[3] / 255)
		}
		var none, noneIn uint8
		if !current {
			none, noneIn = ex.none, src.space
			switch {
			case ex.src.space != 0:
			case ex.pol.space != 0:
				noneIn = ex.pol.space
			}
		}
		for k := 0; k < 2; k++ {
			st := Stop{Color: c, src: src, alpha: alpha, none: none, noneIn: noneIn}
			pct := r.peek() != nil && r.peek().Kind == css.Percentage
			if v, p, ok := at(); ok {
				st.Pos, st.Pct, st.Kind = v, p, StopAt
				if pct {
					st.Kind |= StopPct
				}
			} else if k == 1 {
				break
			}
			if n == maxStops {
				return 0, false
			}
			out[n], srcs[n] = st, src
			n++
			if st.Kind == StopAuto {
				break
			}
		}
		if r.done() {
			break
		}
		if !r.comma() || r.done() {
			return 0, false
		}
	}
	return n, n >= 2
}

// bgLayer is one layer of the background longhands.
type bgLayer struct {
	image      pagemem.Ref
	pos, pct   [2]float32
	size       [2]float32
	sizePct    [2]float32
	flags      uint32
	color      uint32
	colorSet   bool
	exact      ExactColor
	exactOK    bool
	imageSet   bool
	posSet     bool
	sizeSet    bool
	repeatSet  bool
	originSet  bool
	clipSet    bool
	attachment bool
}

// bgList reads a comma-separated list of longhand p's values, up to
// len(ls) of them.
func (a *applier) bgList(p Prop, r *reader, ls *[8]bgLayer) (int, bool) {
	n := 0
	for {
		var scratch bgLayer
		dst := &scratch
		if n < len(ls) {
			dst = &ls[n]
		}
		var ok bool
		switch p {
		case pBackgroundPosition:
			ok = a.bgPosition(r, dst, true)
		case pBackgroundSize:
			ok = a.bgSize(r, dst)
		case pBackgroundRepeat:
			ok = readRepeat(r, dst)
		case pBackgroundAttachment:
			ok = readAttachment(r, dst)
		case pBackgroundOrigin:
			ok = bgBox(r, dst, false)
		case pBackgroundClip:
			ok = bgBox(r, dst, true)
		}
		if !ok {
			return 0, false
		}
		n = min(n+1, len(ls))
		if r.done() {
			return n, true
		}
		if !r.comma() {
			return 0, false
		}
	}
}

// bgItems stores the layers' items as a BgLists record, or returns 0 for
// one layer.
func (a *applier) bgItems(ls []bgLayer) pagemem.Ref {
	if len(ls) < 2 || a.arena == nil {
		return 0
	}
	size := uint32(unsafe.Sizeof(BgItem{}))
	ref := a.alloc(4 + uint32(len(ls))*size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(len(ls)))
	for i, l := range ls {
		*(*BgItem)(m.Ptr(ref + 4 + uint32(i)*size)) = BgItem{Pos: l.pos, Pct: l.pct, Size: l.size, SizePct: l.sizePct, Flags: l.flags}
	}
	return a.kept(ref, 4+uint32(len(ls))*size)
}

type posItem struct {
	kw      int     // 0: a length; else one of the posLeft... keywords
	px, pct float32 // the length: px plus pct percent
	length  bool    // the length has no percentage
}

const (
	posLeft = iota + 1
	posRight
	posTop
	posBottom
	posCenter
)

// bgPosition reads a background-position of one to four values, or with
// three false, a <position>, which cannot have three.
func (a *applier) bgPosition(r *reader, l *bgLayer, three bool) bool {
	lens := a.lengths(a.emSize())
	var it [4]posItem
	n := 0
	for n < 4 && !r.done() {
		t := r.peek()
		if t.Kind == css.Comma || t.Kind == css.Delim {
			break
		}
		switch {
		case r.keyword("left"):
			it[n].kw = posLeft
		case r.keyword("right"):
			it[n].kw = posRight
		case r.keyword("top"):
			it[n].kw = posTop
		case r.keyword("bottom"):
			it[n].kw = posBottom
		case r.keyword("center"):
			it[n].kw = posCenter
		default:
			v, ok := lens.lengthPct(r, false)
			if !ok {
				if n == 0 {
					return false
				}
				goto done
			}
			it[n].px, it[n].pct, it[n].length = v.px, v.pct, !v.has
		}
		n++
	}
done:
	if n == 0 {
		return false
	}
	var pos, pct [2]float32
	var onlyLen uint32
	kwPct := [...]float32{posLeft: 0, posRight: 100, posTop: 0, posBottom: 100, posCenter: 50}
	horizontal := func(k int) bool { return k == posLeft || k == posRight }
	vertical := func(k int) bool { return k == posTop || k == posBottom }
	set := func(axis int, x posItem) {
		if x.kw != 0 {
			pct[axis] = kwPct[x.kw]
		} else {
			pos[axis], pct[axis] = x.px, x.pct
			if x.length {
				onlyLen |= BgPosLenX << axis
			}
		}
	}
	switch {
	case n == 1:
		pct[1] = 50
		if vertical(it[0].kw) {
			pct[0] = 50
			set(1, it[0])
		} else {
			set(0, it[0])
		}
	case n == 2:
		x, y := it[0], it[1]
		if vertical(x.kw) || horizontal(y.kw) {
			x, y = y, x
		}
		if vertical(x.kw) || horizontal(y.kw) {
			return false
		}
		set(0, x)
		set(1, y)
	default:
		if n == 3 && !three {
			return false
		}
		var got [2]bool
		center := 0
		for i := 0; i < n; i++ {
			k := it[i].kw
			if k == 0 {
				return false
			}
			off := posItem{}
			if i+1 < n && it[i+1].kw == 0 {
				if k == posCenter {
					return false
				}
				off = it[i+1]
				i++
			}
			if k == posCenter {
				center++
				continue
			}
			axis := 0
			if vertical(k) {
				axis = 1
			}
			if got[axis] {
				return false
			}
			got[axis] = true
			sign := float32(1)
			pct[axis] = kwPct[k]
			if k == posRight || k == posBottom {
				sign = -1
			}
			pct[axis] += float32(sign * off.pct)
			pos[axis] = sign * off.px
			if sign > 0 && off.length {
				onlyLen |= BgPosLenX << axis
			}
		}
		for axis := range 2 {
			if !got[axis] {
				if center == 0 {
					return false
				}
				center--
				pct[axis] = 50
			}
		}
	}
	l.pos, l.pct, l.posSet = pos, pct, true
	l.flags = l.flags&^bgPos | onlyLen
	return true
}

// positionAxis reads a list of background-position-x values, or -y
// ones for axis 1, into the positions of l, each list cycling over the
// layers as it does alone.
func (a *applier) positionAxis(r *reader, axis int, l *Layers) bool {
	start, end := "left", "right"
	if axis == 1 {
		start, end = "top", "bottom"
	}
	var vs [8]posItem
	n := 0
	lens := a.lengths(a.emSize())
	for {
		var v posItem
		switch {
		case r.keyword(start):
		case r.keyword("center"):
			v.pct = 50
		case r.keyword(end):
			v.pct = 100
		default:
			lp, ok := lens.lengthPct(r, false)
			if !ok {
				return false
			}
			v.px, v.pct, v.length = lp.px, lp.pct, !lp.has
		}
		if n < len(vs) {
			vs[n] = v
			n++
		}
		if r.done() {
			break
		}
		if !r.comma() {
			return false
		}
	}
	if a.arena == nil {
		return true
	}
	m := a.arena.Memory()
	n0 := 1
	if l.Lists[0] != 0 {
		n0 = int(m.U32(l.Lists[0]))
	}
	ls := make([]bgLayer, n0*n/gcd(n0, n))
	bit := uint32(BgPosLenX) << axis
	for i := range ls {
		it, v := l.Layer(m, 0, i), vs[i%n]
		it.Pos[axis], it.Pct[axis] = v.px, v.pct
		it.Flags &^= bit
		if v.length {
			it.Flags |= bit
		}
		ls[i] = bgLayer{pos: it.Pos, pct: it.Pct, flags: it.Flags}
	}
	l.Pos, l.PosPct = ls[0].pos, ls[0].pct
	l.Flags = l.Flags&^bgPos | ls[0].flags&bgPos
	l.Lists[0] = a.bgItems(ls)
	return true
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// bgSize reads a background-size.
func (a *applier) bgSize(r *reader, l *bgLayer) bool {
	l.sizeSet = true
	l.flags &^= bgSize
	switch {
	case r.keyword("cover"):
		l.flags |= BgCover
		return true
	case r.keyword("contain"):
		l.flags |= BgContain
		return true
	}
	lens := a.lengths(a.emSize())
	n := 0
	for n < 2 && !r.done() {
		if t := r.peek(); t.Kind == css.Comma || t.Kind == css.Delim {
			break
		}
		if r.keyword("auto") {
			n++
			continue
		}
		v, ok := lens.lengthPct(r, false)
		if !ok || !v.has && v.px < 0 || v.pure() && v.pct < 0 {
			if n == 0 {
				return false
			}
			break
		}
		l.size[n], l.sizePct[n] = v.px, v.pct
		switch {
		case v.has && n == 0:
			l.flags |= BgSizePctX
		case v.has:
			l.flags |= BgSizePctY
		case n == 0:
			l.flags |= BgSizePxX
		default:
			l.flags |= BgSizePxY
		}
		n++
	}
	return n > 0
}

// readAttachment reads a background-attachment.
func readAttachment(r *reader, l *bgLayer) bool {
	var f uint32
	switch {
	case r.keyword("scroll"):
	case r.keyword("fixed"):
		f = BgFixed
	case r.keyword("local"):
		f = BgLocal
	default:
		return false
	}
	l.flags, l.attachment = l.flags&^bgAttach|f, true
	return true
}

// readRepeat reads a background-repeat.
func readRepeat(r *reader, l *bgLayer) bool {
	l.repeatSet = true
	l.flags &^= bgRepeat
	switch {
	case r.keyword("repeat-x"):
		l.flags |= BgNoRepeatY
		return true
	case r.keyword("repeat-y"):
		l.flags |= BgNoRepeatX
		return true
	}
	var f [2]uint32
	n := 0
	for ; n < 2; n++ {
		switch {
		case r.keyword("repeat"):
		case r.keyword("no-repeat"):
			f[n] = BgNoRepeatX
		case r.keyword("space"):
			f[n] = BgSpaceX
		case r.keyword("round"):
			f[n] = BgRoundX
		case n == 0:
			return false
		default:
			goto done
		}
	}
done:
	if n == 1 {
		f[1] = f[0]
	}
	// Each y flag is the bit after its x flag.
	l.flags |= f[0] | f[1]<<1
	return true
}

// bgBox reads a background-origin, or with clip a background-clip.
func bgBox(r *reader, l *bgLayer, clip bool) bool {
	var border, padding, content uint32 = BgOriginBorder, 0, BgOriginContent
	if clip {
		border, padding, content = 0, BgClipPadding, BgClipContent
	}
	var f uint32
	switch {
	case r.keyword("border-box"):
		f = border
	case r.keyword("padding-box"):
		f = padding
	case r.keyword("content-box"):
		f = content
	case clip && r.keyword("text"):
		f = BgClipText
	default:
		return false
	}
	if clip {
		l.flags = l.flags&^bgClip | f
		l.clipSet = true
	} else {
		l.flags = l.flags&^bgOrigin | f
		l.originSet = true
	}
	return true
}
