package layout

import (
	"cmp"
	"math"
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Scroll bars are drawn as Chrome's Fluent ones, at the start of the
// scroll position: a track with an arrow button at each end and, if the
// content overflows, a rounded thumb as long as the visible part of the
// content is of all of it. The thumb or an arrow the mouse is over or
// presses is darker, and an arrow pressed smaller. A box whose used
// color scheme is dark has them in Fluent's dark colors, and one that
// sets scrollbar-color in its own (see BarColors).
const (
	barButton       = 18
	barThumb        = 9
	barMinThumb     = 17
	barArrow        = 9
	barArrowPressed = 7
)

// BarColors are the thumb and track colors scrollbar-color gives scroll
// bars, if Set. The arrow buttons are then the track's color, their
// arrows the thumb's, and a part the mouse is over or presses, unless
// it is an arrow that cannot scroll further, is set apart as Chrome
// sets it: blended towards white or near-black until it contrasts with
// itself, then with what is behind it.
type BarColors struct {
	Thumb, Track uint32
	Set          bool
}

// barColorsOf is the BarColors of a box of style s.
func (e *engine) barColorsOf(s *style.Style) BarColors {
	thumb, track, ok := s.X(e.mem).Paint.BarColors(s.Color)
	return BarColors{thumb, track, ok}
}

// barColors are a scroll bar's track, its thumb and arrows, and those
// hovered or pressed, in Fluent's light colors or with dark its dark ones.
func barColors(dark bool) (track, ink, inkHover uint32) {
	if dark {
		return 0xff2c2c2c, 0xff9f9f9f, 0xffd1d1d1
	}
	return 0xfffcfcfc, 0xff8b8b8b, 0xff636363
}

// scrollBars draws the scroll bars of a box of style s over the gutters
// at the edges of its padding box (px, py, pw, ph), whose content is
// extent tall, scrolled to left and top, their parts hovered and pressed
// looks (see BarLook), leaving the corner to its resizer if it has one,
// and returns the commands of their thumbs.
func (e *engine) scrollBars(s *style.Style, px, py, pw, ph, extent float32, k *Scroller, looks [2][2]BarPart, resizer bool) (thumbs [2][2]uint32) {
	gx, gy := s.Gutters()
	if gx == 0 && gy == 0 {
		return thumbs
	}
	key := e.list.key
	e.list.setKey(e.group*nPhases + phaseInline)
	// The gutters are in the padding.
	vx, hx := px+pw-gx, px
	if s.RTL() {
		vx, hx = px, px+gx
	}
	total := extent + s.Pad[style.Top] + s.Pad[style.Bottom] - gy
	totalW, rtl, up := e.scrollW(s, px, pw, s.RTL()), s.RTL(), false
	var left, top int32
	if k != nil {
		total, totalW, rtl, up, left, top = float32(k.ScrollH), float32(k.ScrollW), k.RevX, k.RevY, k.Left, k.Top
	}
	thumbs = e.drawBars(vx, hx, py, pw-gx, ph-gy, gx, gy, total, totalW, rtl, up, s.Scheme == style.SchemeDark, e.barColorsOf(s), left, top, looks, resizer)
	e.list.setKey(key)
	return thumbs
}

// viewportBars draws the viewport's scroll bars, gx and gy thick, over
// everything, for a viewport w by h showing content extent tall.
func (e *engine) viewportBars(w, h, gx, gy, extent float32) {
	if gx == 0 && gy == 0 || e.res != nil && e.res.Scrolled {
		return
	}
	g := e.newGroup(0, phaseOutline, math.MaxInt32, 255, true)
	key := e.list.key
	e.list.setKey(g*nPhases + phaseInline)
	e.drawBars(w-gx, 0, 0, w-gx, h-gy, gx, gy, extent, e.right, false, false, e.list.DarkBars, e.list.BarColors, 0, 0, [2][2]BarPart{}, false)
	e.list.setKey(key)
}

// drawBars draws a vertical bar gx wide at x vx and a horizontal one gy
// tall from x hx, around a scrollport at y py, w by h, whose content is
// total tall and totalW wide, scrolled to left and top from where it
// starts, which with rtl is the right and with up the bottom, with the
// parts of each hovered and pressed in looks, in dark colors with dark
// or in colors; it returns the commands of their thumbs. Where one bar
// meets the other, or with resizer the box's resizer, Blink paints the
// corner square there and the bar stops short of it.
func (e *engine) drawBars(vx, hx, py, w, h, gx, gy, total, totalW float32, rtl, up, dark bool, colors BarColors, left, top int32, looks [2][2]BarPart, resizer bool) (thumbs [2][2]uint32) {
	x0, y0, hx0 := snap(vx), snap(py), snap(hx)
	sw, sh := snap(hx+w)-hx0, snap(py+h)-y0
	tx, ty := int32(gx), int32(gy)
	vl, hl, bx := sh, sw, hx0
	var corner [4]int32
	switch {
	case tx > 0 && ty > 0:
		corner = [4]int32{x0, y0 + sh, tx, ty}
	case !resizer:
	case tx > 0:
		vl -= tx
		corner = [4]int32{x0, y0 + vl, tx, tx}
	case ty > 0:
		hl -= ty
		corner = [4]int32{hx0 + hl, y0 + sh, ty, ty}
		if rtl {
			corner[0], bx = hx0, hx0+ty
		}
	}
	if tx > 0 {
		pos := top
		if up {
			pos += max(snap(total)-sh, 0)
		}
		thumbs[0] = e.scrollBar(x0, y0, vl, tx, true, sh, snap(total), pos, looks[0][0], looks[0][1], dark, colors)
	}
	if ty > 0 {
		pos := left
		if rtl {
			pos += max(snap(totalW)-sw, 0)
		}
		thumbs[1] = e.scrollBar(bx, y0+sh, hl, ty, false, sw, snap(totalW), pos, looks[1][0], looks[1][1], dark, colors)
	}
	if corner[2] > 0 {
		x, y, w, h := float32(corner[0]), float32(corner[1]), float32(corner[2]), float32(corner[3])
		e.rect(x, y, w, h, colors.corner(dark))
		if resizer {
			// Blink frames the resizer in gray along its top and left.
			e.rect(x, y, w, 1, 0xffd9d9d9)
			e.rect(x, y, 1, h, 0xffd9d9d9)
		}
	}
	return thumbs
}

// scrollBar draws a scroll bar at (x, y), length long and thick across,
// vertical or horizontal, for a scrollport visible long showing content
// total long, scrolled pos, its part hover hovered and press pressed, in
// dark colors with dark or in colors, and returns the commands of its
// thumb, which cc draws from a bitmap of its own.
func (e *engine) scrollBar(x, y, length, thick int32, vert bool, visible, total, pos int32, hover, press BarPart, dark bool, colors BarColors) (thumb [2]uint32) {
	if length <= 0 {
		return thumb
	}
	box := func(a, b, la, lb int32) (int32, int32, int32, int32) {
		if vert {
			return x + b, y + a, lb, la
		}
		return x + a, y + b, la, lb
	}
	barTrack, barInk, barInkHover := barColors(dark)
	btn := barLength(barButton, thick)
	if length < 2*btn {
		btn = length / 2
	}
	bx, by, bw, bh := box(0, 0, length, thick)
	if colors.Set {
		bx, by, bw, bh = box(btn, 0, length-2*btn, thick)
		barTrack = colors.Track
	}
	e.rect(float32(bx), float32(by), float32(bw), float32(bh), barTrack)
	back, fwd := 2, 3
	if vert {
		back, fwd = 0, 1
	}
	hot := func(part BarPart) bool { return hover == part || press == part }
	ink := func(part BarPart) uint32 {
		if hot(part) {
			return barInkHover
		}
		return barInk
	}
	for i, part := range [2]BarPart{BarBack, BarForward} {
		dir, at, pressed, color := back, int32(0), press == part, ink(part)
		if i == 1 {
			dir, at = fwd, length-btn
		}
		bx, by, bw, bh = box(at, 0, btn, thick)
		if colors.Set {
			// An arrow that cannot scroll further is disabled.
			on := i == 0 && pos > 0 || i == 1 && pos < total-visible
			bg := contrasting(colors.Track, 0, false, on && hot(part))
			e.rect(float32(bx), float32(by), float32(bw), float32(bh), bg)
			pressed, color = on && pressed, contrasting(colors.Thumb, bg, true, on && hot(part))
		}
		e.barArrow(bx, by, bw, bh, dir, pressed, color)
	}
	track := length - 2*btn
	c0 := uint32(e.list.Cmds.Len())
	if track <= 0 || total <= visible {
		return [2]uint32{c0, c0}
	}
	at, n := thumbAt(track, visible, total, pos, thick)
	tt := barLength(barThumb, thick)
	tt -= (thick - tt) % 2
	bx, by, bw, bh = box(btn+at, (thick-tt)/2, n, tt)
	r := float32(min(tt, n)) / 2
	radii := [4][2]float32{{r, r}, {r, r}, {r, r}, {r, r}}
	color := ink(BarThumb)
	if colors.Set {
		color = contrasting(colors.Thumb, contrasting(colors.Track, 0, false, hot(BarThumb)), true, hot(BarThumb))
	}
	e.shapeOwn = true
	e.shape(bx, by, bx+bw, by+bh, &radii, color, nil, 0)
	e.shapeOwn = false
	return [2]uint32{c0, uint32(e.list.Cmds.Len())}
}

// thumbAt is where on a track track long the thumb of a scroll bar for a
// scrollport visible long, showing content total long scrolled pos, starts
// and how long it is, as cc places it: unlike Blink, it leaves a thumb
// scrolled less than a pixel's worth at the start.
func thumbAt(track, visible, total, pos, thick int32) (at, n int32) {
	n = int32(math.Round(float64(float32(visible) / float32(total) * float32(track))))
	n = min(max(n, barLength(barMinThumb, thick)), track)
	if room := total - visible; room > 0 {
		ratio := float32(min(max(pos, 0), room)) / float32(room)
		at = int32(ratio * float32(track-n))
	}
	return at, n
}

// barArrow draws the triangle of the scroll bar button (x, y, w, h),
// pointing up, down, left or right for dir 0 to 3, as Chrome draws it
// without the Segoe Fluent Icons font: unantialiased, in color, in a
// square of 9, or 7 if pressed, scaled with the button, moved a pixel
// towards its end.
func (e *engine) barArrow(x, y, w, h int32, dir int, pressed bool, color uint32) {
	lo, hi := min(w, h), max(w, h)
	scale := float32(hi) / barButton
	square := float32(barArrow)
	if pressed {
		square = barArrowPressed
	}
	side := int32(math.Ceil(float64(square * scale)))
	side += (lo - side) % 2
	aw, ah := float32(min(side, w)), float32(min(side, h))
	ax := float32(math.Floor(float64((float32(w) - aw) / 2)))
	ay := float32(math.Floor(float64((float32(h) - ah) / 2)))
	off := float32(math.Round(float64(scale)))
	switch dir {
	case 0:
		ay -= off
	case 1:
		ay += off
	case 2:
		ax -= off
	case 3:
		ax += off
	}
	var p [3][2]float32
	if dir < 2 {
		n := float32(int32(math.Round(float64(ah)))/2 + 1)
		base := ay + ah - float32(int32(n)/2) + 1
		p = [3][2]float32{{ax, base}, {ax + aw, base}, {ax + aw/2, base - n}}
		if dir == 1 {
			cy := ay + ah/2
			for i := range p {
				p[i][1] = 2*cy - p[i][1]
			}
		}
	} else {
		n := float32(int32(math.Round(float64(aw)))/2 + 1)
		left := ax + float32(int32(n)/2)
		p = [3][2]float32{{left, ay}, {left, ay + ah}, {left + n, ay + ah/2}}
		if dir == 2 {
			cx := ax + aw/2
			for i := range p {
				p[i][0] = 2*cx - p[i][0]
			}
		}
	}
	e.triangle(p, dir >= 2, x, y, color)
}

// triangle fills triangle p, at (x, y), without antialiasing: the pixels
// whose centers it holds, as rows, or as columns if cols.
func (e *engine) triangle(p [3][2]float32, cols bool, x, y int32, color uint32) {
	if cols {
		for i := range p {
			p[i][0], p[i][1] = p[i][1], p[i][0]
		}
		x, y = y, x
	}
	y0 := min(p[0][1], p[1][1], p[2][1])
	y1 := max(p[0][1], p[1][1], p[2][1])
	for r := int32(math.Floor(float64(y0))); float32(r) < y1; r++ {
		yc := float32(r) + 0.5
		lo, hi := float32(posInf), float32(negInf)
		for i := range p {
			a, b := p[i], p[(i+1)%3]
			if (a[1] <= yc) == (b[1] <= yc) {
				continue
			}
			t := (yc - a[1]) / (b[1] - a[1])
			cx := a[0] + float32(t*(b[0]-a[0]))
			lo, hi = min(lo, cx), max(hi, cx)
		}
		i0 := int32(math.Ceil(float64(lo - 0.5)))
		i1 := int32(math.Ceil(float64(hi - 0.5)))
		if i1 <= i0 {
			continue
		}
		row, col := float32(y+r), float32(x+i0)
		if cols {
			e.rect(row, col, 1, float32(i1-i0), color)
		} else {
			e.rect(col, row, float32(i1-i0), 1, color)
		}
	}
}

// Bar is a scroll bar Length long and Thick across from (X, Y), vertical
// or horizontal, for a scrollport Visible long showing content Total
// long, scrolled Pos.
type Bar struct {
	X, Y, Length, Thick int32
	Vertical            bool
	Visible, Total, Pos int32
	// Corner, for a horizontal bar, is how wide the corner past its end
	// that Bars fills, where it meets a vertical one.
	Corner int32
	// Hover and Press are its parts the mouse is over and presses.
	Hover, Press BarPart
	// Dark draws it in dark colors, for a box whose used color scheme is,
	// and Colors in those scrollbar-color gives.
	Dark   bool
	Colors BarColors
}

// BarLook is the look of the scroll bars of Box, which scrolls its
// overflow: the parts of its vertical or horizontal bar the mouse is
// over and presses.
type BarLook struct {
	Box          dom.Ref
	Vertical     bool
	Hover, Press BarPart
}

// BarPart is a part of a scroll bar.
type BarPart uint8

const (
	BarNone BarPart = iota
	// BarBack and BarForward are the arrow buttons at its start and end.
	BarBack
	BarForward
	// BarTrackBack and BarTrackForward are its track before and after
	// the thumb.
	BarTrackBack
	BarTrackForward
	BarThumb
)

// button is how long b's arrow buttons are.
func (b *Bar) button() int32 {
	btn := barLength(barButton, b.Thick)
	if b.Length < 2*btn {
		return b.Length / 2
	}
	return btn
}

// barLength is length n of a bar of the usual thickness for a bar thick
// across, as scrollbar-width: thin scales it.
func barLength(n, thick int32) int32 { return n * thick / style.ScrollbarWidth }

// Thumb is where along b its thumb starts, from b's start, and how long it
// is; 0, 0 if it has none.
func (b *Bar) Thumb() (at, n int32) {
	btn := b.button()
	track := b.Length - 2*btn
	if track <= 0 || b.Total <= b.Visible {
		return 0, 0
	}
	at, n = thumbAt(track, b.Visible, b.Total, b.Pos, b.Thick)
	return btn + at, n
}

// Part is the part of b at (x, y), BarNone if it is not over b.
func (b *Bar) Part(x, y int32) BarPart {
	along, across := x-b.X, y-b.Y
	if b.Vertical {
		along, across = across, along
	}
	if along < 0 || along >= b.Length || across < 0 || across >= b.Thick {
		return BarNone
	}
	btn := b.button()
	switch {
	case along < btn:
		return BarBack
	case along >= b.Length-btn:
		return BarForward
	}
	at, n := b.Thumb()
	switch {
	case n == 0:
		return BarTrackForward
	case along < at:
		return BarTrackBack
	case along >= at+n:
		return BarTrackForward
	}
	return BarThumb
}

// Dragged is the scroll position that puts b's thumb at along b, from
// its start, as dragging the thumb there does.
func (b *Bar) Dragged(at int32) int32 {
	_, n := b.Thumb()
	btn := b.button()
	room, travel := b.Total-b.Visible, b.Length-2*btn-n
	if n == 0 || room <= 0 || travel <= 0 {
		return 0
	}
	at = min(max(at-btn, 0), travel)
	return int32(math.Round(float64(at) * float64(room) / float64(travel)))
}

// Bars lists, in frame, the commands that draw bars over a canvas w
// pixels wide.
func Bars(mem *pagemem.Memory, frame, scratch *pagemem.Arena, w int, bars []Bar) *List {
	l := &List{Cmds: pagemem.NewVec[Cmd](frame, 32), runs: pagemem.NewVec[run](scratch, 4),
		clipCmd: pagemem.NewVec[uint32](scratch, 0), Containers: pagemem.NewVec[ContainerBox](frame, 0), Autos: pagemem.NewVec[AutoBox](frame, 0), Width: w}
	e := engine{mem: mem, list: l, frame: frame, scratch: scratch, groups: pagemem.NewVec[group](scratch, 1), port: -1}
	e.groups.Push(group{alpha: 255})
	e.own, l.key = phaseBlock, phaseInline
	l.runs.Push(run{key: l.key})
	for _, b := range bars {
		e.scrollBar(b.X, b.Y, b.Length, b.Thick, b.Vertical, b.Visible, b.Total, b.Pos, b.Hover, b.Press, b.Dark, b.Colors)
		if b.Corner > 0 && !b.Vertical {
			e.rect(float32(b.X+b.Length), float32(b.Y), float32(b.Corner), float32(b.Thick), b.Colors.corner(b.Dark))
		}
	}
	e.finish()
	return l
}

// Scroller is a box that scrolls its overflow: its scrollport, W×H, the
// content it scrolls, ScrollW×ScrollH, and where it is scrolled to, Left
// and Top as scrollLeft and scrollTop are, from the top left, or in
// right-to-left text the top right, Left then going negative. Gx and Gy
// are the thickness of its vertical and horizontal scroll bars.
type Scroller struct {
	Node                 dom.Ref
	W, H                 int32
	ScrollW, ScrollH     int32
	Left, Top            int32
	Gx, Gy               int32
	OverflowX, OverflowY uint8
	RTL                  bool
	// RevX and RevY say it scrolls from its right or its bottom edge: its
	// content overflows to the left of or above where it starts, and its
	// Left or Top count below 0 (see scrollsFrom).
	RevX, RevY bool
	// Dark is set where its used color scheme is dark, for its bars, and
	// Colors are those scrollbar-color gives them.
	Dark   bool
	Colors BarColors
	// OverX and OverY say its content overflows it, their sizes rounded
	// where it is not, as Blink decides on scroll bars.
	OverX, OverY bool
	// Rows, for a list box, are where its first row starts below its
	// scrollport's top as laid out, how tall each row is, and the room an
	// hr takes between rows.
	Rows [3]float32
	// resizer says it has a resizer, which takes the corner a single bar
	// leaves.
	resizer bool
	// mark is a mark at its scrollport's top left, [c0, c1) the commands
	// of its content, port the mark there of its scrollport for sticky
	// boxes, which does not move with it, and thumbs the commands of its
	// bars' thumbs.
	mark, c0, c1, port uint32
	thumbs             [2][2]uint32
}

// scrollContent lists box bs, which scrolls its overflow, of style s and
// padding box (px, py, pw, ph), in the list's Scrollers, its content moved
// to where Resources has it scrolled, and returns its index there. A box
// without a scroll port of its own, as bs.port is still e.port, has no
// sticky boxes to scroll.
func (e *engine) scrollContent(bs *boxState, s *style.Style, px, py, pw, ph float32) int {
	gx, gy := s.Gutters()
	hx := px
	if s.RTL() {
		hx = px + gx
	}
	x, y := snap(hx), snap(py)
	k := Scroller{Node: bs.node, W: snap(hx+pw-gx) - x, H: snap(py+ph-gy) - y, Gx: int32(gx), Gy: int32(gy),
		OverflowX: s.OverflowX(), OverflowY: s.OverflowY(), RTL: s.RTL(), Dark: s.Scheme == style.SchemeDark, Colors: e.barColorsOf(s),
		c0: uint32(max(bs.clipAt, bs.maskAt)) + 1, c1: uint32(e.list.Cmds.Len()), port: noMark}
	if e.port != bs.port {
		k.port = e.ports.At(int(e.port)).mark
	}
	k.RevX, k.RevY = e.scrollsFrom(bs.node, s)
	sh := bs.extent + s.Pad[style.Top] + s.Pad[style.Bottom] - gy
	if k.RevY {
		// It scrolls up from its scrollport's bottom, to the top of its
		// items with its padding after them, or of what overflows them.
		bottom := py + ph - gy
		sh = 0
		if e.top != posInf {
			sh = bottom - e.top
		}
		if bs.itemsTop != posInf {
			sh = max(sh, bottom-bs.itemsTop+s.Pad[style.Top])
		}
	}
	k.ScrollH = max(snap(sh), k.H)
	k.OverY = snap(sh) > snap(ph-gy)
	k.ScrollW = k.W
	if w := e.scrollW(s, px, pw, k.RevX); w > negInf {
		k.ScrollW = max(snap(w), k.W)
		k.OverX = snap(w) > snap(pw-gx)
	}
	if bs.localAt >= 0 {
		e.localBgLayers(bs, s, &k, x, y)
		k.c1 = uint32(e.list.Cmds.Len())
	}
	if e.res != nil {
		if at, ok := e.res.Scrolls[bs.node]; ok {
			e.list.rescroll(&k, at[0], at[1])
		}
	}
	k.mark = e.mark(float32(x), float32(y))
	e.list.Scrollers.Push(k)
	return e.list.Scrollers.Len() - 1
}

// scrollW is how wide what a box of style s and padding box from px, pw
// wide, scrolls is: from where its scrollport starts, at its left or, if
// it scrolls from its right (fromRight), at its right, to the far edge of
// the content laid out in it and the padding there; negInf if nothing is
// laid out in it.
func (e *engine) scrollW(s *style.Style, px, pw float32, fromRight bool) float32 {
	gx, _ := s.Gutters()
	if fromRight {
		if e.left == posInf {
			return negInf
		}
		return px + pw - e.left + s.Pad[style.Left] - gx
	}
	if e.right == negInf {
		return negInf
	}
	return e.right - px + s.Pad[style.Right] - gx
}

// Content is the commands of k's content, [lo, hi), which its Left and
// Top moved.
func (k *Scroller) Content() (lo, hi uint32) { return k.c0, k.c1 }

// Clamp is (left, top) kept within what k scrolls.
func (k *Scroller) Clamp(left, top int32) (int32, int32) {
	mx, my := max(k.ScrollW-k.W, 0), max(k.ScrollH-k.H, 0)
	if k.RevX {
		left = min(max(left, -mx), 0)
	} else {
		left = min(max(left, 0), mx)
	}
	if k.RevY {
		return left, min(max(top, -my), 0)
	}
	return left, min(max(top, 0), my)
}

// scrollsFrom reports whether box n of style s, which scrolls its
// overflow, scrolls from its right and from its bottom edge, as Chrome has
// it: from the right in right-to-left text, and in a flex container whose
// items or lines run the other way across, rows reversed or columns
// wrapped in reverse; from the bottom in one whose items run up, columns
// reversed, or whose lines do, rows wrapped in reverse.
func (e *engine) scrollsFrom(n dom.Ref, s *style.Style) (right, bottom bool) {
	right = s.RTL()
	if s.Flags&style.FlexBox == 0 || e.isGrid(n) {
		return right, false
	}
	dir, wrapRev := s.Flex&style.FlexDirection, s.Flex&style.FlexWrapReverse != 0
	if dir == style.FlexRow || dir == style.FlexRowReverse {
		return right != (dir == style.FlexRowReverse), wrapRev
	}
	return right != wrapRev, dir == style.FlexColumnReverse
}

// bar is k's vertical or horizontal scroll bar, at (0, 0).
func (k *Scroller) bar(vert bool) Bar {
	if vert {
		pos := k.Top
		if k.RevY {
			pos += max(k.ScrollH-k.H, 0)
		}
		n := k.H
		if k.resizer && k.Gy == 0 {
			n -= k.Gx
		}
		return Bar{Length: n, Thick: k.Gx, Vertical: true, Visible: k.H, Total: k.ScrollH, Pos: pos, Dark: k.Dark, Colors: k.Colors}
	}
	pos := k.Left
	if k.RevX {
		pos += max(k.ScrollW-k.W, 0)
	}
	n := k.W
	if k.resizer && k.Gx == 0 {
		n -= k.Gy
	}
	return Bar{Length: n, Thick: k.Gy, Visible: k.W, Total: k.ScrollW, Pos: pos, Dark: k.Dark, Colors: k.Colors}
}

// Port is the top left of scroller k's scrollport in l.
func (l *List) Port(k *Scroller) (x, y int32) {
	c := l.Cmds.At(int(k.mark))
	return c.X + int32(math.Float32frombits(c.Color)), c.Y + int32(math.Float32frombits(uint32(c.Mask)))
}

// Shift is how far from where l places it command i is on the page with
// the viewport scrolled to (x, y): that far in a box fixed in the
// viewport that l lists in Fixed, and in a box sticky in it that l lists
// in Stickies, as far as its origin is and it sticks.
func (l *List) Shift(i uint32, x, y int) (dx, dy int32) {
	if in(l.Fixed.Slice(), i) >= 0 {
		return int32(x), int32(y)
	}
	ks := l.Stickies.Slice()
	j, _ := slices.BinarySearchFunc(ks, i+1, func(k Sticky, v uint32) int { return cmp.Compare(k.Lo, v) })
	if j > 0 && i < ks[j-1].Hi {
		k := &ks[j-1]
		return k.At[0], k.At[1] + k.DY(float32(y))
	}
	return 0, 0
}

// ScrollerShift is the Shift of scroller k.
func (l *List) ScrollerShift(k *Scroller, x, y int) (dx, dy int32) { return l.Shift(k.mark, x, y) }

// ScrollBars are scroller k's vertical and horizontal scroll bars in l,
// one it has not 0 thick.
func (l *List) ScrollBars(k *Scroller) (v, h Bar) {
	x, y := l.Port(k)
	v, h = k.bar(true), k.bar(false)
	v.X, v.Y = x+k.W, y
	if k.RTL {
		v.X = x - k.Gx
	}
	h.X, h.Y = x, y+k.H
	if k.resizer && k.RTL && k.Gx == 0 {
		h.X += k.Gy
	}
	return v, h
}

// rescroll moves scroller k's content, and the thumbs of its bars, to
// where it is scrolled to (left, top), kept within its content.
func (l *List) rescroll(k *Scroller, left, top int32) {
	left, top = k.Clamp(left, top)
	dx, dy := k.Left-left, k.Top-top
	if dx == 0 && dy == 0 {
		return
	}
	v0, h0 := k.bar(true), k.bar(false)
	k.Left, k.Top = left, top
	l.translate(int(k.c0), int(k.c1), dx, dy)
	if k.port != noMark && k.port >= k.c0 && k.port < k.c1 {
		c := l.Cmds.At(int(k.port))
		c.X, c.Y = c.X-dx, c.Y-dy
	}
	a0, _ := v0.Thumb()
	v := k.bar(true)
	a1, _ := v.Thumb()
	l.translate(int(k.thumbs[0][0]), int(k.thumbs[0][1]), 0, a1-a0)
	a0, _ = h0.Thumb()
	h := k.bar(false)
	a1, _ = h.Thumb()
	l.translate(int(k.thumbs[1][0]), int(k.thumbs[1][1]), a1-a0, 0)
}

// corner is the color of the corner where two bars meet.
func (c BarColors) corner(dark bool) uint32 {
	if c.Set {
		return c.Track
	}
	track, _, _ := barColors(dark)
	return track
}

// contrasting is the color Chrome draws scroll bar color fg in, hot if
// the part is hovered or pressed, over bg if hasBg: unless transparent,
// fg blended until it contrasts 1.8:1 with fg itself made opaque, then
// 3:1 with bg made opaque.
func contrasting(fg, bg uint32, hasBg, hot bool) uint32 {
	if !hot || fg>>24 == 0 {
		return fg
	}
	c := blendForMinContrast(fg, fg|0xff000000, 1.8)
	if !hasBg {
		return c
	}
	return blendForMinContrast(c, bg|0xff000000, 3)
}

// blendForMinContrast is fg painted over opaque bg and blended towards
// white or, over a light bg, near-black, in the fewest steps of 255
// that give it ratio contrast with bg.
func blendForMinContrast(fg, bg uint32, ratio float32) uint32 {
	fg = alphaBlend(fg|0xff000000, bg, uint8(fg>>24))
	bgLum := luminance(bg)
	if contrastRatio(luminance(fg), bgLum) >= ratio {
		return fg
	}
	target := uint32(0xffffffff)
	if bgLum >= 0.211692036 {
		target = 0xff242120 // Google Grey 900
	}
	best := target
	for low, high := 0, 256; low < high; {
		alpha := low + (high-low)/2
		c := alphaBlend(target, fg, uint8(alpha))
		if contrastRatio(luminance(c), bgLum) >= ratio {
			best, high = c, alpha
		} else {
			low = alpha + 1
		}
	}
	return best
}

// alphaBlend is fg over bg at alpha a/255, in unpremultiplied colors.
func alphaBlend(fg, bg uint32, a uint8) uint32 {
	switch a {
	case 0:
		return bg
	case 255:
		return fg
	}
	alpha := float32(a) / 255
	fa, ba := float32(fg>>24), float32(bg>>24)
	norm := float32(fa*alpha) + float32(ba*(1-alpha))
	if norm == 0 {
		return 0
	}
	fw, bw := float32(fa*alpha)/norm, float32(ba*(1-alpha))/norm
	ch := func(sh uint) uint32 {
		return roundByte(float32(float32(fg>>sh&0xff)*fw)+float32(float32(bg>>sh&0xff)*bw)) << sh
	}
	return roundByte(norm)<<24 | ch(16) | ch(8) | ch(0)
}

func roundByte(v float32) uint32 { return uint32(min(max(math.Round(float64(v)), 0), 255)) }

// contrastRatio is the WCAG contrast ratio of luminances a and b.
func contrastRatio(a, b float32) float32 {
	a, b = a+0.05, b+0.05
	return max(a, b) / min(a, b)
}
