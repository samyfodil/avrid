package layout

import (
	"cmp"
	"math"
	"slices"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// palette is the colors a checkbox, radio, range or progress bar is drawn
// in: the accent color they fill with, what goes on it (the check mark,
// the ring around a radio's dot), an unchecked box and its edge, and the
// track a bar fills.
type palette struct {
	accent, on, gap, box, edge       uint32
	fill, fillEdge, track, trackEdge uint32
	thumb, lighten, border           uint32
}

// palette is n's: its accent-color, with a dark check mark and track on a
// light one as Chrome draws them, or when n is disabled Chrome's
// translucent grays over a lighten layer.
func (e *engine) palette(n dom.Ref, s *style.Style) palette {
	return e.paletteIn(n, s, e.controlState(n))
}

// paletteIn is palette for control n in state st.
func (e *engine) paletteIn(n dom.Ref, s *style.Style, st ctlState) palette {
	if css.Disabled(e.doc, n) && s.Scheme == style.SchemeDark {
		return palette{accent: disabledDark, on: fieldDark, gap: fieldDark, box: fieldDark,
			edge: disabledEdgeDark, lighten: fieldDark, fill: disabledDark, fillEdge: disabledEdgeDark, track: trackDark,
			trackEdge: disabledEdgeDark, thumb: disabledDark, border: disabledEdgeDark}
	}
	if css.Disabled(e.doc, n) {
		return palette{accent: disabledGray, on: disabledWhite, gap: disabledWhite, box: disabledWhite,
			edge: disabledGray, lighten: lightenLayer, fill: 0xffcbcbcb, fillEdge: 0xffb1b1b1, track: 0xfffafafa,
			trackEdge: 0xffd2d2d2, thumb: 0xffcbcbcb, border: disabledBorder}
	}
	a := s.X(e.mem).Paint.AccentColor(s.Color)
	dark := s.Scheme == style.SchemeDark
	scheme := 0
	if dark {
		scheme = 1
	}
	auto := a == 0
	if auto {
		a = stateAccent[scheme][0]
	}
	// Chrome draws the marks and track of a control on an accent that
	// white shows poorly on in its dark colors, and then moves an
	// author's accent the dark scheme's way when hovered or pressed.
	light := lightColor(a)
	switch {
	case auto:
		a = stateAccent[scheme][st]
	case st == ctlHover:
		a = shiftLightness(a, -accentShift, dark || light)
	case st == ctlPress:
		a = shiftLightness(a, accentShift, dark || light)
	}
	edge := stateEdge[scheme][st]
	p := palette{accent: a, on: white, gap: white, box: white, edge: edge, fill: a, thumb: a}
	if dark {
		p.box = fieldDark
	}
	if light {
		const dark = 0xff3b3b3b
		rim := stateEdge[1][st]
		p.on, p.gap, p.track, p.trackEdge, p.fillEdge, p.border = dark, dark, dark, rim, rim, rim
	} else {
		// The track's edge is the light edge at half alpha.
		p.track, p.border = stateFill[st], edge&0xffffff|0x80<<24
		p.trackEdge, p.fillEdge = overHalf(edge, p.track), overHalf(edge, a)
	}
	return p
}

// ctlState is the state Chrome's theme paints a control in.
type ctlState uint8

const (
	ctlNormal ctlState = iota
	ctlHover
	ctlPress
)

// The colors Chrome's theme paints in each ctlState, in the light scheme
// and then the dark one: a control's edge, a button's face and edge, an
// accent color the author leaves to it, and the light track of a range or
// progress bar.
var (
	stateEdge   = [2][3]uint32{{edgeGray, 0xff4f4f4f, 0xff8d8d8d}, {edgeDark, 0xffacacac, 0xff6e6e6e}}
	buttonFace  = [2][3]uint32{{trackFill, 0xffe5e5e5, 0xfff5f5f5}, {buttonDark, 0xff7b7b7b, 0xff616161}}
	stateAccent = [2][3]uint32{{accentBlue, 0xffc85c00, 0xffff9337}, {accentDark, 0xffffe6d1, 0xffffa961}}
	stateFill   = [3]uint32{trackFill, 0xffe5e5e5, 0xfff5f5f5}
)

// accentShift is how far Chrome moves the HSL lightness of an author's
// accent color for a control hovered, darker, or pressed, lighter.
const accentShift = 0.11

// controlState is the state Chrome's theme paints control n in: pressed
// while the mouse presses it or something in it, else hovered while it is
// over one. Whether n is disabled, which comes first, is the caller's to
// know.
func (e *engine) controlState(n dom.Ref) ctlState {
	d := e.doc
	in := func(f dom.Ref) bool {
		for ; f != 0; f = d.Parent(f) {
			if f == n {
				return true
			}
		}
		return false
	}
	switch {
	case n == 0:
	case in(d.Active):
		return ctlPress
	case in(d.Hover):
		return ctlHover
	}
	return ctlNormal
}

// shiftLightness is opaque color c with its HSL lightness moved by by, or
// the other way with dark, as Chrome converts colors to HSL and back.
func shiftLightness(c uint32, by float64, dark bool) uint32 {
	if dark {
		by = -by
	}
	r, g, b := float32(c&0xff)/255, float32(c>>8&0xff)/255, float32(c>>16&0xff)/255
	lo, hi := min(r, g, b), max(r, g, b)
	delta := hi - lo
	l := (lo + hi) / 2
	var h, sat float32
	if c&0xff != c>>8&0xff || c&0xff != c>>16&0xff {
		dr := ((hi-r)/6 + delta/2) / delta
		dg := ((hi-g)/6 + delta/2) / delta
		db := ((hi-b)/6 + delta/2) / delta
		switch {
		case r >= g && r >= b:
			h = db - dg
		case g >= r && g >= b:
			h = float32(1.0/3) + dr - db
		default:
			h = float32(2.0/3) + dg - dr
		}
		if h < 0 {
			h++
		} else if h > 1 {
			h--
		}
		if l < 0.5 {
			sat = delta / (hi + lo)
		} else {
			sat = delta / (2 - hi - lo)
		}
	}
	l = float32(min(max(float64(l)+by, 0), 1))
	round := func(v float32) uint32 { return uint32(min(max(math.Round(float64(v)*255), 0), 255)) }
	if sat == 0 {
		v := round(l)
		return 0xff000000 | v<<16 | v<<8 | v
	}
	var t2 float32
	if l < 0.5 {
		t2 = float32(l * (1 + sat))
	} else {
		t2 = l + sat - float32(l*sat)
	}
	t1 := float32(2*l) - t2
	hue := func(h float32) uint32 {
		if h < 0 {
			h++
		} else if h > 1 {
			h--
		}
		v := t1
		switch {
		case float32(h*6) < 1:
			v = t1 + float32(float32((t2-t1)*h)*6)
		case float32(h*2) < 1:
			v = t2
		case float32(h*3) < 2:
			v = t1 + float32(float32((t2-t1)*(float32(2.0/3)-h))*6)
		}
		return uint32(min(max(math.Round(float64(float32(v*255))), 0), 255))
	}
	return 0xff000000 | hue(h-float32(1.0/3))<<16 | hue(h)<<8 | hue(h+float32(1.0/3))
}

// overHalf is opaque color src at alpha 0x80 over opaque color dst, as
// Skia blends 8-bit colors: src premultiplied, then dst's share added.
func overHalf(src, dst uint32) uint32 {
	c := uint32(0xff000000)
	for k := 0; k < 24; k += 8 {
		c |= (((src>>k&0xff)*128+127)/255 + ((dst>>k&0xff)*127+127)/255) << k
	}
	return c
}

// lightColor reports whether white text on c has a contrast ratio below
// 3, Chrome's cue to draw dark marks on an accent color.
func lightColor(c uint32) bool {
	lin := func(v uint32) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	l := float64(0.2126*lin(c&0xff)) + float64(0.7152*lin(c>>8&0xff)) + float64(0.0722*lin(c>>16&0xff))
	return l > 0.3
}

// numAttr is n's number attribute name, or def.
func (e *engine) numAttr(n dom.Ref, name string, def float64) float64 {
	if v, ok := e.doc.Attr(n, name); ok {
		if f, ok := parseFloat(v); ok {
			return f
		}
	}
	return def
}

// meterBar draws a meter's rounded bar, the middle half of its box: [x0,
// x1) by [top, bot), its edge bw wide and its corners as round as 20px at
// zoom z fit, filled up to fx, or right to left from fx on.
func (e *engine) meterBar(x0, x1, top, bot, bw, fx int32, z float32, rtl bool, p *palette) {
	h := bot - top
	if x1-x0 < 2 || h <= 2*bw {
		return
	}
	rad := min(20*z, float32(h)/2)
	fb := float32(bw)
	r := corners(min(rad, float32(x1-x0)/2), min(rad, float32(x1-x0)/2))
	e.shape(x0, top, x1, bot, &r, p.trackEdge, nil, 0)
	ri := corners(max(r[0][0]-fb, 0), max(r[0][0]-fb, 0))
	e.shape(x0+bw, top+bw, x1-bw, bot-bw, &ri, p.track, nil, 0)
	if rtl {
		fx = max(fx, x0)
		if x1-fx < 2 {
			return
		}
		right := min(rad, float32(x1-fx)/2)
		left := float32(0)
		if float32(fx) < float32(x0)+rad {
			left = min(right, rad-float32(fx-x0))
		}
		fr := corners(left, right)
		e.shape(fx, top, x1, bot, &fr, p.fillEdge, nil, 0)
		fi := corners(max(left-fb, 0), max(right-fb, 0))
		e.shape(min(fx+bw, x1-bw), top+bw, x1-bw, bot-bw, &fi, p.fill, nil, 0)
		if left == 0 {
			e.list.add(CmdRect, fx, top+bw, bw, h-2*bw, p.fill, 0)
		}
		return
	}
	fx = min(fx, x1)
	if fx-x0 < 2 {
		return
	}
	left := min(rad, float32(fx-x0)/2)
	right := float32(0)
	if float32(fx) > float32(x1)-rad {
		right = min(left, rad-float32(x1-fx))
	}
	fr := corners(left, right)
	e.shape(x0, top, fx, bot, &fr, p.fillEdge, nil, 0)
	fi := corners(max(left-fb, 0), max(right-fb, 0))
	e.shape(x0+bw, top+bw, max(fx-bw, x0+bw), bot-bw, &fi, p.fill, nil, 0)
	if right == 0 {
		e.list.add(CmdRect, fx-bw, top+bw, bw, h-2*bw, p.fill, 0)
	}
}

// zoomEdge is the width of a native or thin edge at zoom z: whole pixels,
// at least one.
func zoomEdge(z float32) int32 { return int32(max(math.Floor(float64(z)), 1)) }

// bar draws the track of a range input or a progress bar, x0, y0, x1, y1,
// as Chrome's native theme does: its rounded rectangle, and again in the
// accent from v0 to v1 for the value, then its edge stroked half a pixel
// in, all antialiased, their corners as round as Skia fits 40px in.
func (e *engine) bar(r [4]float32, v0, v1 float32, bw int32, p *palette) {
	w, h := r[2]-r[0], r[3]-r[1]
	if w <= 0 || h <= 0 {
		return
	}
	rr := fitRadius(40, w, h)
	track := func() { e.svgRoundRect(r[0], r[1], w, h, rr, rr) }
	e.controlPath(p.track, 0, 0, track)
	if v1 > v0 {
		// Through the value's rectangle, as Skia clips to it antialiased.
		if vm := e.controlMask(func() { e.svgRoundRect(v0, r[1], v1-v0, h, 0, 0) }); vm.ok && vm.ref != 0 {
			e.controlPathClip(p.fill, 0, 0, [4]float32{-1 << 20, -1 << 20, 1 << 20, 1 << 20}, vm, track)
		} else {
			e.controlPathIn(p.fill, 0, 0, [4]float32{v0, r[1] - 1, v1, r[3] + 1}, track)
		}
	}
	b := float32(bw)
	re := fitRadius(40, w-b, h-b)
	e.controlPath(p.border, b, 0, func() { e.svgRoundRect(r[0]+b/2, r[1]+b/2, w-b, h-b, re, re) })
}

// progressBar draws a progress bar's track, x0, y0, x1, y1, as Chrome's
// native theme does: as bar does, but with the value and the edge drawn
// through the track's rounded rectangle, antialiased, which Chrome clips
// to for the value and leaves clipped.
func (e *engine) progressBar(r [4]float32, v0, v1 float32, bw int32, p *palette) {
	w, h := r[2]-r[0], r[3]-r[1]
	if w <= 0 || h <= 0 {
		return
	}
	rr := fitRadius(40, w, h)
	m := e.controlMask(func() { e.svgRoundRect(r[0], r[1], w, h, rr, rr) })
	if !m.ok || m.ref == 0 {
		e.bar(r, v0, v1, bw, p)
		return
	}
	e.svgMaskColor(m, p.track)
	all := [4]float32{-1 << 20, -1 << 20, 1 << 20, 1 << 20}
	if v1 > v0 {
		e.controlPathClip(p.fill, 0, 0, all, m, func() { e.svgRoundRect(v0, r[1], v1-v0, h, 0, 0) })
	}
	b := float32(bw)
	re := fitRadius(40, w-b, h-b)
	e.controlPathClip(p.border, b, 0, all, m, func() { e.svgRoundRect(r[0]+b/2, r[1]+b/2, w-b, h-b, re, re) })
}

// fitRadius is radius r of the corners of a rounded rectangle w by h as
// Skia fits them, both scaled alike until they meet across the shorter
// side.
func fitRadius(r, w, h float32) float32 {
	if w < 2*r || h < 2*r {
		r *= min(w/(2*r), h/(2*r))
	}
	return r
}

// corners are radii left on the left corners and right on the right ones.
func corners(left, right float32) [4][2]float32 {
	return [4][2]float32{{left, left}, {right, right}, {right, right}, {left, left}}
}

// slider draws a range input's track across its border box b (x, y, w,
// h), filled up to its thumb, or from it on for a range right to left,
// and the thumb where the Slider of its content box (x, y, w, h) puts it,
// snapped to pixels: a disc inset half a pixel in its 16px box, or the
// author's parts.
func (e *engine) slider(n dom.Ref, s *style.Style, x, y, w, h float32, b [4]float32, none bool) {
	lo, hi := e.numAttr(n, "min", 0), e.numAttr(n, "max", 100)
	if hi < lo {
		hi = lo
	}
	v := lo + (hi-lo)/2
	if f, ok := parseFloat(e.doc.ScriptValue(n)); ok {
		v = f
	}
	step := e.numAttr(n, "step", 1)
	if sv, ok := e.doc.Attr(n, "step"); ok && equalFold(sv, "any") {
		step = 0
	} else if step <= 0 {
		step = 1
	}
	v = max(lo, min(hi, v))
	if step > 0 {
		v = lo + float64(math.Round((v-lo)/step)*step)
		if v > hi {
			v -= step
		}
		v = max(lo, v)
	}
	frac := float32(0)
	if hi > lo {
		frac = float32((v - lo) / (hi - lo))
	}
	p := e.palette(n, s)
	z := s.ZoomFactor()
	g := SliderIn(e.mem, s, [4]float32{x, y, w, h})
	hx := g.ThumbX(frac)
	if g.track != nil {
		e.decorate(g.track, e.background(n, g.track), g.Track[0], g.Track[1], g.Track[2], g.Track[3])
		if g.custom {
			e.decorate(g.thumb, e.background(n, g.thumb), hx, g.Top, g.Thumb[0], g.Thumb[1])
			return
		}
	} else if !none {
		// Chrome's track is 8px thick at the zoom, centered in the
		// input's snapped box and a pixel short of its ends; the value
		// runs from its start to half that past the thumb's rounded left.
		x0, y0, x1, y1 := float32(snap(b[0])), float32(snap(b[1])), float32(snap(b[0]+b[2])), float32(snap(b[1]+b[3]))
		cy, half := y0+(y1-y0)/2, 4*z
		v0, v1 := x0, x0+float32(math.Round(float64(hx-b[0])))+half
		if g.RTL {
			v0, v1 = v1, x1
		}
		e.bar([4]float32{x0 + 1, max(y0, cy-half), x1 - 1, min(y1, cy+half)}, v0, v1, zoomEdge(z), &p)
	}
	// The thumb is a disc in its snapped box, half a pixel in.
	tx0, ty0 := snap(hx), snap(g.Top)
	d := float32(snap(hx+g.Thumb[0]) - tx0)
	e.disc(float32(tx0)+d/2, float32(ty0)+d/2, d-1, e.paletteIn(n, s, e.partState(n)).thumb)
}

// PartState is the range input whose thumb, or file input whose button,
// the mouse is over or drags, Hover, and the one whose thumb or button it
// pressed, Press.
type PartState struct {
	Hover, Press dom.Ref
}

// partState is the state Chrome paints range input n's thumb or file
// input n's button in, its own element's: pressed if the press was on it,
// hovered with the mouse over it or dragging it, though a range's track
// looks hovered or pressed with the mouse anywhere over the input.
func (e *engine) partState(n dom.Ref) ctlState {
	switch {
	case e.res == nil:
		return e.controlState(n)
	case e.res.Part.Press == n:
		return ctlPress
	case e.res.Part.Hover == n:
		return ctlHover
	}
	return ctlNormal
}

// Slider is where the thumb of a range input travels, as Chrome lays out
// the input's shadow tree: with the input's native look, or without it
// but with no style of the author's for its parts, a 16px square thumb
// across the content box; else its track, as wide as the content box less
// the track's margins and centered in it, as tall as its style or else
// the thumb's margin box, and the thumb in the track's content, the size
// of its style unless it keeps its native look. The thumb moves along by
// the value's fraction of the room the track leaves it, from the left or,
// right to left, from the right.
type Slider struct {
	// Track is the track's border box, Content the left of its content
	// and Room the width of its content less the thumb's.
	Track         [4]float32
	Content, Room float32
	// Thumb is the thumb's width and height, Margin its left and right
	// margins and Top the top of its border box.
	Thumb, Margin [2]float32
	Top           float32
	RTL           bool

	track, thumb *style.Style // the parts' styles, if the author's
	custom       bool         // whether the thumb drops its native look
}

// SliderIn is the slider of a range input with style s and content box c.
func SliderIn(mem *pagemem.Memory, s *style.Style, c [4]float32) Slider {
	x, y, w, h := c[0], c[1], c[2], c[3]
	// LayoutThemeDefault::AdjustSliderThumbSize zooms the 16px thumb.
	t := 16 * s.ZoomFactor()
	g := Slider{Thumb: [2]float32{t, t}, RTL: s.RTL()}
	sx := s.X(mem)
	if !sx.NoAppearance || sx.Thumb == 0 {
		g.Track, g.Content, g.Room, g.Top = c, x, max(w-t, 0), y+h/2-t/2
		return g
	}
	track, thumb := style.Get(mem, sx.Track), style.Get(mem, sx.Thumb)
	g.track, g.thumb = track, thumb
	tm, hm := &track.Margin, &thumb.Margin
	tw := max(w-tm[style.Left]-tm[style.Right], 0)
	tcw := max(tw-hExtra(track), 0)
	g.custom = thumb.X(mem).NoAppearance
	hw, hh := t, t
	if g.custom {
		hw = specWidth(thumb, tcw)
		if hw == style.Auto {
			hw = max(tcw-hm[style.Left]-hm[style.Right]-hExtra(thumb), 0)
		}
		mn, mx := minMaxWidth(thumb, tcw)
		hw = clampTo(hw, mn, mx) + hExtra(thumb)
		hh = 0
		if thumb.Height != style.Auto {
			hh = max(style.Resolve(thumb.Height, thumb.Flags&style.PctHeight != 0, h)-vSizing(thumb), 0)
		}
		hh += vExtra(thumb)
	}
	tch := hh + hm[style.Top] + hm[style.Bottom]
	if track.Height != style.Auto && track.Flags&style.PctHeight == 0 {
		tch = max(track.Height-vSizing(track), 0)
	}
	th := max(tch, 0) + vExtra(track)
	tx := x + tm[style.Left]
	ty := y + tm[style.Top] + style.LU((h-th-tm[style.Top]-tm[style.Bottom])/2)
	g.Track = [4]float32{tx, ty, tw, th}
	g.Content, g.Room = tx+track.Border[style.Left]+track.Pad[style.Left], tcw-hw
	g.Thumb, g.Margin = [2]float32{hw, hh}, [2]float32{hm[style.Left], hm[style.Right]}
	g.Top = ty + track.Border[style.Top] + track.Pad[style.Top] + hm[style.Top]
	return g
}

// ThumbX is the left of the thumb's border box with the value at
// fraction frac of the range.
func (g *Slider) ThumbX(frac float32) float32 {
	off := style.LU(frac * g.Room)
	if g.RTL {
		return g.Content + g.Room - g.Margin[1] - off
	}
	return g.Content + g.Margin[0] + off
}

// RatioAt is how far along the room the track gives it, from the left, a
// press at x puts the thumb, as Blink has it: centered at x, from the
// left of the track's border box, not its content's. Right to left, the
// value's fraction of the range is 1 less it.
func (g *Slider) RatioAt(x float32) float64 {
	m := g.Margin[0]
	if g.RTL {
		m = g.Margin[1]
	}
	pos := max(min(style.LU(x)-g.Track[0]-g.Thumb[0]/2-m, g.Room), 0)
	if g.Room <= 0 {
		return 0
	}
	return float64(pos) / float64(g.Room)
}

func equalFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}

// dateEmpty is what a date or time input of type typ shows with no value.
func dateEmpty(typ string) string {
	switch typ {
	case "time":
		return "--:--\u202f--"
	case "datetime-local":
		return "mm/dd/yyyy, --:--\u202f--"
	case "month":
		return "--------- ----"
	case "week":
		return "Week --, ----"
	}
	return "mm/dd/yyyy"
}

// dateSize is the content size of date or time input n of type typ, as
// Chrome sizes it: each edit field as wide as the widest text it can
// show, with a pixel of padding at each side, and the separators between,
// together rounded up to a pixel, then the picker icon.
func (e *engine) dateSize(n dom.Ref, typ string, s *style.Style, lh float32) (w, h float32) {
	width := func(t string) float32 { return e.measure([]byte(t), s) }
	field := func(texts ...string) float32 {
		var m float32
		for _, t := range texts {
			m = max(m, width(t))
		}
		return m + 2
	}
	v := e.doc.ScriptValue(n)
	year := func() float32 {
		m := max(width("yyyy"), width("275760"))
		if mx, ok := e.doc.Attr(n, "max"); ok {
			if y, _, ok := digits(mx, 4, 9); ok && y > 0 {
				var buf [10]byte
				m = max(width("yyyy"), e.measure(appendInt(buf[:0], y, 4), s))
			}
		}
		if y, _, ok := digits(v, 4, 9); ok && y > 0 {
			var buf [10]byte
			m = max(m, e.measure(appendInt(buf[:0], y, 4), s))
		}
		return m + 2
	}
	date := func() float32 {
		return field("mm", "12") + width("/") + field("dd", "31") + width("/") + year()
	}
	clock := func(secs bool) float32 {
		t := field("--", "12") + width(":") + field("--", "59")
		if secs {
			t += width(":") + field("--", "59")
		}
		return t + width("\u202f") + field("--", "AM", "PM")
	}
	var sum float32
	switch typ {
	case "time":
		_, _, sec, _, ok := parseTime(v)
		sum = clock(ok && sec >= 0)
	case "datetime-local":
		secs := false
		if _, _, _, rest, ok := parseDate(v); ok && len(rest) > 0 {
			_, _, sec, _, ok := parseTime(rest[1:])
			secs = ok && sec >= 0
		}
		sum = date() + width(", ") + clock(secs)
	case "month":
		m := field(dateEmpty(typ)[:9])
		for _, name := range monthNames {
			m = max(m, field(name))
		}
		sum = m + width(" ") + year()
	case "week":
		sum = width("Week ") + field("--", "53") + width(", ") + year()
	default:
		sum = date()
	}
	icon := 4 + lu(s.Size)
	if typ == "time" {
		icon = 14 + lu(float32(1.05*float64(s.Size)))
	}
	w = float32(math.Ceil(float64(sum))) + icon
	// The picker indicator, 1em padded 2px or 1.05em padded 3px, may be
	// taller than the text.
	h = max(lh+2, 4+lu(s.Size))
	if typ == "time" {
		h = max(lh+2, 6+lu(float32(1.05*float64(s.Size))))
	}
	return w, h
}

// lu is v cut to 64ths of a pixel, as Chrome keeps lengths.
func lu(v float32) float32 { return float32(math.Floor(float64(v)*64) / 64) }

var monthNames = [12]string{"January", "February", "March", "April", "May", "June", "July",
	"August", "September", "October", "November", "December"}

// dateText is what a date or time input shows, in Chrome's en-US format:
// its value, or the empty fields' placeholders.
func (e *engine) dateText(n dom.Ref, typ string) []byte {
	v := e.doc.ScriptValue(n)
	var buf [32]byte
	out := buf[:0]
	ok := false
	switch typ {
	case "date":
		var y, m, d int
		if y, m, d, v, ok = parseDate(v); ok && len(v) == 0 {
			out = appendDate(out, y, m, d)
		}
	case "time":
		var h, m, sec int
		if h, m, sec, v, ok = parseTime(v); ok && len(v) == 0 {
			out = appendTime(out, h, m, sec)
		}
	case "datetime-local":
		var y, mo, d, h, m, sec int
		if y, mo, d, v, ok = parseDate(v); ok && len(v) > 0 && (v[0] == 'T' || v[0] == ' ') {
			if h, m, sec, v, ok = parseTime(v[1:]); ok && len(v) == 0 {
				out = appendTime(append(appendDate(out, y, mo, d), ", "...), h, m, sec)
			}
		}
	case "month":
		var y, m int
		if y, v, ok = digits(v, 4, 9); ok && len(v) > 0 && v[0] == '-' {
			if m, v, ok = digits(v[1:], 2, 2); ok && len(v) == 0 && m >= 1 && m <= 12 && y > 0 {
				out = appendInt(append(append(out, monthNames[m-1]...), ' '), y, 4)
			}
		}
	case "week":
		var y, wk int
		if y, v, ok = digits(v, 4, 9); ok && len(v) > 1 && v[0] == '-' && (v[1] == 'W' || v[1] == 'w') {
			if wk, v, ok = digits(v[2:], 2, 2); ok && len(v) == 0 && wk >= 1 && wk <= 53 && y > 0 {
				out = appendInt(append(appendInt(append(out, "Week "...), wk, 2), ", "...), y, 4)
			}
		}
	}
	if len(out) == 0 {
		out = append(out, dateEmpty(typ)...)
	}
	ref := e.scratch.Alloc(uint32(len(out)), 1)
	b := e.mem.Slice(ref, uint32(len(out)))
	copy(b, out)
	return b
}

// dateFields draws the text of a date or time input from x: Chrome draws
// each edit field, a run of letters, digits or dashes, as an inline box
// with a pixel of padding at each side, and the separators between as
// text. Each piece is an inline item, as wide as its text rounded up to a
// 64th of a pixel.
func (e *engine) dateFields(text []byte, typ string, s *style.Style, x, baseline float32) {
	lit := 0
	if typ == "week" && len(text) >= 5 && string(text[:5]) == "Week " {
		lit = 5
	}
	field := func(c byte) bool {
		return c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for i := 0; i < len(text); {
		j := i + 1
		isField := i >= lit && field(text[i])
		if i < lit {
			j = lit
		} else {
			for j < len(text) && field(text[j]) == isField {
				j++
			}
		}
		if isField {
			x++
		}
		e.text(text[i:j], s, x, baseline)
		x += float32(math.Ceil(float64(e.measure(text[i:j], s))*64) / 64)
		if isField {
			x++
		}
		i = j
	}
}

// digits parses between lo and hi decimal digits from the front of v.
func digits(v []byte, lo, hi int) (int, []byte, bool) {
	k, i := 0, 0
	for i < len(v) && i < hi && v[i] >= '0' && v[i] <= '9' {
		k = k*10 + int(v[i]-'0')
		i++
	}
	return k, v[i:], i >= lo
}

func parseDate(v []byte) (y, m, d int, rest []byte, ok bool) {
	if y, v, ok = digits(v, 4, 9); !ok || y == 0 || len(v) == 0 || v[0] != '-' {
		return 0, 0, 0, v, false
	}
	if m, v, ok = digits(v[1:], 2, 2); !ok || m < 1 || m > 12 || len(v) == 0 || v[0] != '-' {
		return 0, 0, 0, v, false
	}
	if d, v, ok = digits(v[1:], 2, 2); !ok || d < 1 || d > 31 {
		return 0, 0, 0, v, false
	}
	return y, m, d, v, true
}

// parseTime parses hh:mm, with optional seconds and fraction; sec is -1
// without seconds.
func parseTime(v []byte) (h, m, sec int, rest []byte, ok bool) {
	if h, v, ok = digits(v, 2, 2); !ok || h > 23 || len(v) == 0 || v[0] != ':' {
		return 0, 0, 0, v, false
	}
	if m, v, ok = digits(v[1:], 2, 2); !ok || m > 59 {
		return 0, 0, 0, v, false
	}
	sec = -1
	if len(v) > 0 && v[0] == ':' {
		if sec, v, ok = digits(v[1:], 2, 2); !ok || sec > 59 {
			return 0, 0, 0, v, false
		}
		if len(v) > 0 && v[0] == '.' {
			if _, v, ok = digits(v[1:], 1, 3); !ok {
				return 0, 0, 0, v, false
			}
		}
	}
	return h, m, sec, v, true
}

func appendInt(b []byte, k, width int) []byte {
	var d [10]byte
	i := len(d)
	for k > 0 || i > len(d)-width {
		i--
		d[i] = byte('0' + k%10)
		k /= 10
	}
	return append(b, d[i:]...)
}

func appendDate(b []byte, y, m, d int) []byte {
	return appendInt(append(appendInt(append(appendInt(b, m, 2), '/'), d, 2), '/'), y, 4)
}

func appendTime(b []byte, h, m, sec int) []byte {
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	b = appendInt(append(appendInt(b, h12, 2), ':'), m, 2)
	if sec >= 0 {
		b = appendInt(append(b, ':'), sec, 2)
	}
	if h < 12 {
		return append(b, "\u202fAM"...)
	}
	return append(b, "\u202fPM"...)
}

// pickerShown reports whether input n shows its picker indicator, which
// Chrome hides when n is disabled or read-only.
func (e *engine) pickerShown(n dom.Ref) bool {
	_, ro := e.doc.Attr(n, "readonly")
	return !ro && !css.Disabled(e.doc, n)
}

// The picker icons of date and time inputs, Chrome's calendar_icon.svg
// and time_icon.svg: paths in a 24 unit square.
var (
	calendarIcon = []byte("M20 3h-1V1h-2v2H7V1H5v2H4c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2zm0 18H4V8h16v13z")
	clockIcon    = []byte("M11.99 2C6.47 2 2 6.48 2 12s4.47 10 9.99 10C17.52 22 22 17.52 22 12S17.52 2 11.99 2zM12 20c-4.42 0-8-3.58-8-8s3.58-8 8-8 8 3.58 8 8-3.58 8-8 8zM12.5 7H11v6l5.25 3.15.75-1.23-4.5-2.67z")
)

// pickerIcon draws the calendar, or for a time input the clock, at the
// right end of a date or time input's content box, right its edge and mid
// its middle, as Chrome's html.css styles the picker indicator for font
// size em: a 1em box padded 2px holding the 16×15 calendar, contained at
// its top left, or a 1.05em box padded 3px holding the square clock, the
// box centered on the field. Its fill is WindowText, black.
func (e *engine) pickerIcon(clock, dark bool, em, right, mid float32) {
	ink := uint32(0xff000000)
	if dark {
		ink = white
	}
	size, pad := lu(em), float32(2)
	ih := lu(size * 15 / 16)
	if clock {
		size, pad = float32(math.Floor(float64(1.05*em)*64)/64), 3
		ih = size
	}
	x, y := right-pad-size, mid-size/2
	icon := iconCalendar
	if clock {
		icon = iconClock
	}
	e.icon(iconPen{x: x, y: y, tw: size, th: ih, icon: icon}, ink)
}

// icon draws icon p in color c.
func (e *engine) icon(p iconPen, c uint32) {
	m := e.iconMask(&p)
	if !m.ok || m.ref == 0 {
		return
	}
	p.cmd = uint32(e.list.add(CmdMask, m.x, m.y, m.w, m.h, c, m.ref))
	p.mx, p.my = m.x, m.y
	if e.iconPens.Cap() == 0 {
		e.iconPens = pagemem.NewVec[iconPen](e.scratch, 8)
	}
	e.iconPens.Push(p)
}

// The icons iconPen draws.
const (
	iconCalendar uint8 = iota
	iconClock
	iconPlay
	iconVolume
	iconMenu
)

// iconPen is a UA icon's mask command: its box at (x, y), which Chrome
// snaps to whole pixels as it does any background image's, the icon off
// right of that and scaled k, and its mask at (mx, my), in the coordinates
// it was laid out in. Placing its box at a fraction of a pixel draws it
// again there. An icon drawn as a background image of tw×th instead fits
// its 24 unit square in that tile, in layout units rounded to whole
// pixels, centered.
type iconPen struct {
	cmd    uint32
	x, y   float32
	off, k float32
	tw, th float32
	mx, my int32
	icon   uint8
}

// iconMask rasterizes icon p.
func (e *engine) iconMask(p *iconPen) svgMask {
	e.svgReady()
	clip, bounds := e.svgClip.ok, e.svgBounds
	e.svgClip.ok, e.svgBounds = false, [4]float32{-1 << 20, -1 << 20, 1 << 20, 1 << 20}
	e.svgPathStart(0.05)
	switch p.icon {
	case iconCalendar:
		e.svgPathData(calendarIcon)
	case iconClock:
		e.svgPathData(clockIcon)
	case iconPlay:
		e.svgPathData(playIcon)
	case iconVolume:
		e.svgPathData(volumeIcon)
	case iconMenu:
		for _, cy := range [...]float32{6, 12, 18} {
			e.svgEllipse(12, cy, 2, 2)
		}
	}
	x0, y0 := snap(p.x), snap(p.y)
	k, ox, oy := p.k, p.off, float32(0)
	if p.tw > 0 {
		dw, dh := float32(math.Round(float64(lu(p.tw)))), float32(math.Round(float64(lu(p.th))))
		k = min(dw, dh) / 24
		ox, oy = (dw-mul(24, k))/2, (dh-mul(24, k))/2
	}
	t := svgXform{a: k, d: k, e: float32(x0) + ox, f: float32(y0) + oy}
	m := e.svgRaster(t, e.svgPts.Slice(), e.svgSubs.Slice(), false)
	e.svgClip.ok, e.svgBounds = clip, bounds
	return m
}

// repenIcons moves the picker icons among commands [c0, c1) dx right and
// dy down, under a whole pixel each, drawing them again there.
func (e *engine) repenIcons(c0, c1 int, dx, dy float32) {
	ps := e.iconPens.Slice()
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p iconPen, c uint32) int { return cmp.Compare(p.cmd, c) })
	for ; i < len(ps) && ps[i].cmd < uint32(c1); i++ {
		p := &ps[i]
		p.x, p.y = p.x+dx, p.y+dy
		m := e.iconMask(p)
		if !m.ok || m.ref == 0 {
			continue
		}
		c := e.list.Cmds.At(int(p.cmd))
		c.X, c.Y = c.X+m.x-p.mx, c.Y+m.y-p.my
		c.W, c.H, c.Mask = m.w, m.h, m.ref
		p.mx, p.my = m.x, m.y
	}
}

// resizeGrip draws a textarea's resize handle, two diagonal strokes, in
// the bottom right corner of its border box [.., x1)×[.., y1). Blink
// strokes them in black, with a light line under each in white, at 60%
// opacity; over the dark field they are those colors as it shows them.
func (e *engine) resizeGrip(x1, y1 int32, dark bool) {
	c, light := uint32(0x99000000), uint32(0x99ffffff)
	if dark {
		c, light = 0xff171717, 0xffb0b0b0
	}
	for i := int32(0); i < 6; i++ {
		e.list.add(CmdRect, x1-3-i, y1-8+i, 1, 1, light, 0)
	}
	for i := int32(0); i < 2; i++ {
		e.list.add(CmdRect, x1-3-i, y1-4+i, 1, 1, light, 0)
	}
	for i := int32(0); i < 7; i++ {
		e.list.add(CmdRect, x1-3-i, y1-9+i, 1, 1, c, 0)
	}
	for i := int32(0); i < 3; i++ {
		e.list.add(CmdRect, x1-3-i, y1-5+i, 1, 1, c, 0)
	}
}
