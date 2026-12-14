package layout

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Blink's LayoutUnit arithmetic, on 64ths of a pixel.

// luTrunc is v in raw LayoutUnits as LayoutUnit(float) makes it:
// truncated, and saturated.
func luTrunc(v float32) int32 {
	f := float64(v) * 64
	switch {
	case f != f:
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return int32(f)
}

// luRound is LayoutUnit v rounded to whole pixels, halves up.
func luRound(v int32) int32 { return (v + 32) >> 6 }

// luDiv is LayoutUnit a divided by LayoutUnit b.
func luDiv(a, b int32) int32 {
	return int32(min(max(int64(a)*64/int64(b), math.MinInt32), math.MaxInt32))
}

// luLength is a length of px pixels and pct percent of LayoutUnit of, as
// Blink's MinimumValueForLength resolves it.
func luLength(px, pct float32, of int32) int32 {
	k := float32(float32(of)/64) * pct
	switch {
	case pct == 0:
		return luTrunc(px)
	case px == 0:
		return luTrunc(k / 100)
	}
	return luTrunc(px + k/100)
}

// tilePhase is Blink's ComputeTilePhase: how much of the tile before
// position, of extent, shows.
func tilePhase(position, extent int32) int32 {
	if extent == 0 {
		return 0
	}
	return extent - position%extent
}

// bgTiling is where Blink's BackgroundImageGeometry puts the tiles of a
// background image, in LayoutUnits: each tile, the canvas point the tiles
// repeat from, and the space between them; dest, the snapped rect they
// paint (x0, y0, x1, y1 in pixels); whether one tile covers it, as
// OptimizeToSingleTileDraw finds; the size Blink scales the image to,
// dest's where it is within half a pixel of the tile's; and the axes
// along which it is not repeated.
type bgTiling struct {
	tile, at, space, ref [2]int32
	dest                 [4]int32
	one                  bool
	once                 [2]bool
}

// Repeat styles along an axis.
const (
	tileRepeat = iota
	tileNoRepeat
	tileSpace
	tileRound
)

// gradientTiling is the bgTiling of a background layer with no natural
// size, of size, position pos and repeat flags rep, positioned in origin
// and painted in dest, within clip.
func gradientTiling(size, pos style.BgItem, rep uint32, origin, clip, dest [4]int32) (bgTiling, bool) {
	var tile [2]int32
	for a := range 2 {
		area := (origin[a+2] - origin[a]) * 64
		tile[a] = area
		if !sizeAuto(size, a) {
			tile[a] = max(luLength(size.Size[a], size.SizePct[a], area), 0)
		}
	}
	return layTiles(tile, size, pos, rep, origin, clip, dest)
}

// sizeAuto reports whether background size it is auto along axis a.
func sizeAuto(it style.BgItem, a int) bool {
	f := it.Flags
	return f&((style.BgSizePxX|style.BgSizePctX)<<(2*a)) == 0 || f&(style.BgCover|style.BgContain) != 0
}

// layTiles is the bgTiling of a background layer of tiles of size tile
// before they are rounded, from size, position pos and repeat flags rep,
// positioned in origin and painted in dest, within clip.
func layTiles(tile [2]int32, size, pos style.BgItem, rep uint32, origin, clip, dest [4]int32) (t bgTiling, ok bool) {
	var area, off, avail, phase [2]int32
	var mode [2]int
	var auto [2]bool
	// The unsnapped and snapped destination: x, y, width, height.
	var ud, sd [4]int32
	t.tile = tile
	for a := range 2 {
		area[a] = (origin[a+2] - origin[a]) * 64
		off[a] = (origin[a] - dest[a]) * 64
		ud[a], ud[a+2] = dest[a]*64, (dest[a+2]-dest[a])*64
		auto[a] = sizeAuto(size, a)
		switch {
		case rep&(style.BgNoRepeatX<<a) != 0:
			mode[a] = tileNoRepeat
		case rep&(style.BgSpaceX<<a) != 0:
			mode[a] = tileSpace
		case rep&(style.BgRoundX<<a) != 0:
			mode[a] = tileRound
		}
	}
	if t.tile[0] <= 0 || t.tile[1] <= 0 {
		return t, false
	}
	sd = ud
	for a := range 2 {
		avail[a] = area[a] - t.tile[a]
	}
	position := func(a int) int32 { return luLength(pos.Pos[a], pos.Pct[a], avail[a]) }
	for a := range 2 {
		if mode[a] != tileRound || area[a] <= 0 {
			continue
		}
		n := max(1, luRound(luDiv(area[a], t.tile[a])))
		r := area[a] / n
		// An auto size the other way keeps the tile's ratio.
		if b := 1 - a; auto[b] && mode[b] != tileRound {
			v := int32(int64(r) * int64(t.tile[b]) / int64(t.tile[a]))
			if t.tile[b] >= 64 && v < 64 {
				v = 64
			}
			t.tile[b] = v
		}
		t.tile[a] = r
		phase[a] = tilePhase(position(a)+off[a], r)
	}
	for a := range 2 {
		switch mode[a] {
		case tileRepeat:
			phase[a] = tilePhase(off[a]+position(a), t.tile[a])
		case tileSpace:
			n := luDiv(area[a], t.tile[a]) / 64
			sp := int32(-1)
			if n > 1 {
				sp = (area[a] - n*t.tile[a]) / (n - 1)
			}
			if sp < 0 {
				mode[a] = tileNoRepeat
				break
			}
			t.space[a] = sp
			phase[a] = tilePhase(off[a], t.tile[a]+sp)
		}
		if t.once[a] = mode[a] == tileNoRepeat; !t.once[a] {
			continue
		}
		if o := off[a] + position(a); o > 0 {
			ud[a] += o
			sd[a] = luRound(ud[a]) * 64
			ud[a+2], sd[a+2] = t.tile[a], t.tile[a]
		} else {
			phase[a] = -o
			ud[a+2], sd[a+2] = t.tile[a]+o, t.tile[a]+o
		}
	}
	clipTo := func(r *[4]int32, a int) {
		x0, x1 := max(r[a], clip[a]*64), min(r[a]+r[a+2], clip[a+2]*64)
		r[a], r[a+2] = x0, max(x1-x0, 0)
	}
	for a := range 2 {
		clipTo(&ud, a)
		clipTo(&sd, a)
		x := luRound(sd[a])
		t.dest[a], t.dest[a+2] = x, luRound(sd[a]+sd[a+2])
		if t.dest[a+2] <= x {
			return t, false
		}
	}
	t.one = true
	for a := range 2 {
		step := t.tile[a] + t.space[a]
		t.at[a] = t.dest[a]*64 + -phase[a]%step
		d := t.dest[a+2] - t.dest[a]
		t.ref[a] = t.tile[a]
		if diff := t.tile[a] - d*64; diff >= -32 && diff <= 32 {
			t.ref[a] = d * 64
		}
		if t.at[a] > t.dest[a]*64 || t.dest[a]*64+ud[a+2] > t.at[a]+t.tile[a] {
			t.one = false
		}
	}
	return t, true
}

// lim is the part of clip the tiles are drawn in: along an axis they do
// not repeat along, only the snapped extent of the one tile.
func (t *bgTiling) lim(clip [4]int32) ([4]int32, bool) {
	lim := clip
	for a := range 2 {
		if t.once[a] {
			lim[a], lim[a+2] = max(lim[a], t.at[a]>>6), min(lim[a+2], luRound(t.at[a]+t.tile[a]))
		}
	}
	return lim, lim[2] > lim[0] && lim[3] > lim[1]
}

// floats is the point the tiles repeat from, and the space between them,
// in pixels.
func (t *bgTiling) floats() (at, space [2]float32) {
	for a := range 2 {
		at[a], space[a] = float32(t.at[a])/64, float32(t.space[a])/64
	}
	return at, space
}

// gradientLayer draws background layer ref, gradient img with stops, as
// Blink's BackgroundImageGeometry places an image with no natural size
// (see gradientTiling) and its GeneratedImage draws it: in one piece
// where one tile covers the destination, unless tiles; else repeated as
// a picture shader's tile, drawn straight where the tiles fall on whole
// pixels. It is drawn over the clip along the axes it repeats along,
// borders that hide it included.
func (e *engine) gradientLayer(ref pagemem.Ref, img *style.Image, stops []style.Stop, size, pos style.BgItem, rep uint32, origin, clip, dest [4]int32, cr *[4][2]float32, tiles bool) {
	t, ok := gradientTiling(size, pos, rep, origin, clip, dest)
	if !ok {
		return
	}
	lim, ok := t.lim(clip)
	if !ok {
		return
	}
	whole := true
	var scale [2]float32
	for a := range 2 {
		whole = whole && t.at[a]&63 == 0 && t.tile[a]&63 == 0 && t.space[a] == 0 && t.ref[a] == t.tile[a]
		scale[a] = float32(t.ref[a]) / 64 / (float32(t.tile[a]) / 64)
	}
	tw, th := float32(t.tile[0])/64, float32(t.tile[1])/64
	grad := e.gradient(ref, img, stops, tw, th)
	skia := (*Gradient)(e.mem.Ptr(grad)).Skia != 0
	one := t.one && !tiles
	if !whole && !one {
		at, space := t.floats()
		e.gradientTiles(grad, [4]float32{0, 0, tw, th}, paintArea{clip, lim, cr}, scale, at, space)
		return
	}
	sh := e.shapeClip(clip[0], clip[1], clip[2], clip[3], cr, 0xffffffff, nil, 0)
	if sh == nil {
		return
	}
	sh.Lim = [4]int32{lim[0] - clip[0], lim[1] - clip[1], lim[2] - clip[0], lim[3] - clip[1]}
	sh.Fill = grad
	if one {
		// Blink draws the tile's part over dest, antialiased.
		var end [2]int32
		for a := range 2 {
			end[a] = min(t.dest[a+2]*64, t.at[a]+t.tile[a])
		}
		if end[0]&63 != 0 || end[1]&63 != 0 {
			sh.AARect = [4]float32{float32(t.dest[0] - clip[0]), float32(t.dest[1] - clip[1]),
				float32(end[0])/64 - float32(clip[0]), float32(end[1])/64 - float32(clip[1])}
		}
	}
	if one && skia && (t.at[0]&63 != 0 || t.at[1]&63 != 0) {
		// GradientGeneratedImage::Draw maps the tile's part over dest
		// onto dest.
		g := e.frame.AllocUninit(uint32(unsafe.Sizeof(Gradient{})), 4)
		gr := (*Gradient)(e.mem.Ptr(g))
		*gr = *(*Gradient)(e.mem.Ptr(grad))
		for a := range 2 {
			d0, d1 := float32(t.dest[a]), float32(t.dest[a+2])
			s0 := float32(t.dest[a]*64-t.at[a]) / 64
			s1 := s0 + (d1 - d0)
			gr.Piece[a] = (d1 - d0) / (s1 - s0)
			gr.Piece[a+2] = d0 - float32(s0*gr.Piece[a])
		}
		sh.Fill = g
		sh.Tile = [4]int32{-clip[0], -clip[1], clip[2] - clip[0], clip[3] - clip[1]}
		return
	}
	// On whole pixels, or a gradient Skia does not draw, at the nearest.
	at := [2]int32{luRound(t.at[0]), luRound(t.at[1])}
	sh.Tile = [4]int32{at[0] - clip[0], at[1] - clip[1], max(luRound(t.tile[0]), 1), max(luRound(t.tile[1]), 1)}
	if !one {
		sh.Repeated = 1
	}
}

// imageSpaced draws bitmap layer pix of natural size nw×nh, its tile
// tw×th spaced or rounded, laid out as gradientTiling lays out a
// gradient's tiles: spaced tiles as Blink's CreatePatternShader draws
// them, the others as imageLayer draws an image's.
func (e *engine) imageSpaced(pix pagemem.Ref, contain bool, size, pos style.BgItem, rep uint32, tw, th, nw, nh float32, origin, clip, dest [4]int32, cr *[4][2]float32) {
	n := imageTile(contain, tw, th)
	t, ok := layTiles([2]int32{int32(n[0] * 64), int32(n[1] * 64)}, size, pos, rep, origin, clip, dest)
	if !ok {
		return
	}
	at, space := t.floats()
	nat := [2]float32{nw, nh}
	if t.space != [2]int32{} {
		lim, ok := t.lim(clip)
		if !ok {
			return
		}
		var scale [2]float32
		for a := range 2 {
			scale[a] = float32(t.ref[a]) / 64 / nat[a]
		}
		e.pictureTiles(pix, [4]float32{0, 0, nw, nh}, t.dest, paintArea{clip, lim, cr}, scale, at, space, true)
		return
	}
	var once uint32
	for a := range 2 {
		if t.once[a] {
			once |= style.BgNoRepeatX << a
		}
	}
	e.imageAt(pix, [2]float32{float32(t.tile[0]) / 64, float32(t.tile[1]) / 64}, at, nat, once, clip, dest, cr)
}
