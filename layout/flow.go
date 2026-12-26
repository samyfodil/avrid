package layout

import (
	"cmp"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Flow is what a layout kept of the boxes it placed, before it ordered
// their commands for paint: a page whose styles changed only in their
// transforms' parameters is drawn by moving the transformed boxes' layers
// and ordering again, as browsers composite such a change without laying
// the page out again.
type Flow struct {
	scratch, saved pagemem.Arena
	frame, work    pagemem.Saved
	e              engine
	l              List
	ok             bool
	// x and y are how far the viewport was scrolled for the layout.
	x, y float32
	// moveAt, placeAt and fadeAt are the indices of the layout's moves,
	// places and fades by node and by style record.
	moveAt, placeAt, fadeAt []int32
	// inkAt and inkNodeAt are the indices of its inks by style record
	// and by text node.
	inkAt, inkNodeAt []int32
	// cornerAt and shiftAt are those of its corners and shifts by node,
	// svgAt those of the inline SVGs it drew, by root, and useAt those of
	// the elements it found by id, by element.
	cornerAt, shiftAt, svgAt, useAt []int32
	// sizes are the boxes' sizes kept for the next layout.
	sizes sizes
}

// faded is the paint group of box n, which its opacity draws in a layer.
type faded struct {
	n dom.Ref
	g uint32
}

// moved is the layer of transformed box n, w×h, the matrix its
// transforms gave it, and whether moving it is only changing that matrix.
type moved struct {
	n    dom.Ref
	xf   pagemem.Ref
	w, h float32
	m    [6]float32
	ok   bool
}

// placed is the paint of text filled with the gradient of the
// background of the box of style record key, placed at org in
// positioning area area, in tiles of size tile.
type placed struct {
	key  uintptr
	mf   pagemem.Ref
	org  [2]int32
	area [4]int32
	tile [2]int32
}

func (r *Resources) flow() *Flow {
	if r == nil {
		return nil
	}
	return r.Flow
}

// begin starts a layout into frame that f keeps, and returns the
// layout's working memory.
func (f *Flow) begin(frame *pagemem.Arena) *pagemem.Arena {
	if f.scratch.Memory() == nil {
		f.scratch.Init(frame.Memory())
		f.saved.Init(frame.Memory())
	}
	f.scratch.Reset()
	f.ok = false
	return &f.scratch
}

// save keeps what e placed.
func (f *Flow) save(e *engine) {
	f.saved.Reset()
	f.frame, f.work = e.frame.Save(&f.saved), f.scratch.Save(&f.saved)
	f.e, f.l, f.ok = *e, *e.list, true
	f.x, f.y = e.pinX(), e.pinY()
	f.e.rs = nil
	ms, ps, fs := e.moves.Slice(), e.places.Slice(), e.fades.Slice()
	f.moveAt = sortedBy(f.moveAt, len(ms), func(i int32) dom.Ref { return ms[i].n })
	f.placeAt = sortedBy(f.placeAt, len(ps), func(i int32) uintptr { return ps[i].key })
	f.fadeAt = sortedBy(f.fadeAt, len(fs), func(i int32) dom.Ref { return fs[i].n })
	ks := e.inks.Slice()
	f.inkAt = sortedBy(f.inkAt, len(ks), func(i int32) uintptr { return ks[i].key })
	f.inkNodeAt = sortedBy(f.inkNodeAt, len(ks), func(i int32) dom.Ref { return ks[i].n })
	cs := e.corners.Slice()
	f.cornerAt = sortedBy(f.cornerAt, len(cs), func(i int32) dom.Ref { return cs[i].n })
	ss := e.shifts.Slice()
	f.shiftAt = sortedBy(f.shiftAt, len(ss), func(i int32) dom.Ref { return ss[i].n })
	sp := e.snapPens.Slice()
	f.svgAt = sortedBy(f.svgAt, len(sp), func(i int32) dom.Ref { return sp[i].svg.n })
	us := e.svgUses.Slice()
	f.useAt = sortedBy(f.useAt, len(us), func(i int32) dom.Ref { return us[i][0] })
}

// sortedBy is at holding 0 to n-1 sorted by key.
func sortedBy[K cmp.Ordered](at []int32, n int, key func(int32) K) []int32 {
	at = at[:0]
	for i := range int32(n) {
		at = append(at, i)
	}
	slices.SortStableFunc(at, func(a, b int32) int { return cmp.Compare(key(a), key(b)) })
	return at
}

// those are the indices in at, sorted by key, of the entries keyed k.
func those[K cmp.Ordered](at []int32, k K, key func(int32) K) []int32 {
	i, _ := slices.BinarySearchFunc(at, k, func(j int32, k K) int { return cmp.Compare(key(j), k) })
	j := i
	for j < len(at) && key(at[j]) == k {
		j++
	}
	return at[i:j]
}

// Kept reports whether f holds a layout's boxes. Laying out with f in
// Resources again or resetting the arena it laid out into drops them.
func (f *Flow) Kept() bool { return f.ok }

// Drop forgets the boxes f holds.
func (f *Flow) Drop() { f.ok = false }

// Forget forgets the boxes f holds and the sizes kept for the next layout,
// for style records that are no longer those it read.
func (f *Flow) Forget() {
	f.ok = false
	f.sizes.forget()
}

// Restore puts back the boxes f holds as they were placed, freeing what
// ordering them allocated since in the arena they were laid out into.
func (f *Flow) Restore() {
	f.e.frame.Restore(&f.frame)
	f.scratch.Restore(&f.work)
}

// Move gives the layer of transformed box n the matrix of its transforms
// now, ext, from that of ext0 when it was placed; it reports false if
// that changes more than the matrix, so that the page must be laid out
// again.
func (f *Flow) Move(n dom.Ref, ext0, ext *style.Ext) bool {
	ss := f.e.shifts.Slice()
	if at := those(f.shiftAt, n, func(i int32) dom.Ref { return ss[i].n }); len(at) > 0 {
		return f.shift(at, ext0, ext)
	}
	if ext.Transform != ext0.Transform || ext.Transform&style.TransformTurn != 0 || ext.Moves() != ext0.Moves() ||
		ext.Moves() && !mayMoveByFraction(f.e.mem, ext) {
		return false
	}
	found := false
	ms := f.e.moves.Slice()
	for _, i := range those(f.moveAt, n, func(i int32) dom.Ref { return ms[i].n }) {
		r := &ms[i]
		xf := (*Xform)(f.e.mem.Ptr(r.xf))
		if !r.ok || xf.M != r.m || wholeMove(f.e.mem, ext, r.w, r.h) {
			return false
		}
		xf.Parts, found = ext.AffineParts(f.e.mem, r.w, r.h), true
		xf.M = xf.Parts.M
	}
	return found
}

// shift moves the boxes of shifts at, which their transforms moved by
// whole pixels as ext0 has them, to where those of ext move them, if by
// whole pixels too.
func (f *Flow) shift(at []int32, ext0, ext *style.Ext) bool {
	if ext.Transform != ext0.Transform || ext.Transform&style.TransformTurn != 0 || mayMoveByFraction(f.e.mem, ext) != mayMoveByFraction(f.e.mem, ext0) {
		return false
	}
	ss := f.e.shifts.Slice()
	for _, i := range at {
		r := &ss[i]
		// Fresh, a fraction of a relative offset would land elsewhere.
		if !wholeMove(f.e.mem, ext, r.w, r.h) || r.rel[0] != float32(math.Floor(float64(r.rel[0]))) || r.rel[1] != float32(math.Floor(float64(r.rel[1]))) {
			return false
		}
		tx, ty := ext.Offset(f.e.mem, r.w, r.h)
		x, y := snap(reach(r.rel[0]+tx)), snap(reach(r.rel[1]+ty))
		f.l.translate(int(r.c0), int(r.c1), x-r.at[0], y-r.at[1])
		for k := range f.l.Moved.Len() {
			if m := f.l.Moved.At(k); m.N == r.n {
				m.DX, m.DY = tx, ty
			}
		}
	}
	f.e.list = &f.l
	f.e.rewrap()
	return true
}

// Fade gives the layers of box n the opacity o, from the one it was
// placed with; it reports false if that changes more than the layers'
// alpha, so that the page must be laid out again.
func (f *Flow) Fade(n dom.Ref, o float32) bool {
	a := opacityByte(o)
	if a == 0 || a == 255 {
		return false
	}
	found := false
	fs := f.e.fades.Slice()
	for _, i := range those(f.fadeAt, n, func(i int32) dom.Ref { return fs[i].n }) {
		g := f.e.groups.At(int(fs[i].g))
		if !g.comp && (g.alpha == 0 || g.alpha == 255) {
			return false
		}
		g.alpha, g.calpha, g.opacity, found = a, compositedAlpha(o), o, true
	}
	return found
}

// Place places again, at the background position of ext, the gradients
// that fill the text of the boxes of style record key; it reports false if
// it found none.
func (f *Flow) Place(key unsafe.Pointer, ext *style.Ext) bool {
	found := false
	ps := f.e.places.Slice()
	for _, i := range those(f.placeAt, uintptr(key), func(i int32) uintptr { return ps[i].key }) {
		r := &ps[i]
		l := ext.Bg(0)
		pos := l.Layer(f.e.mem, 0, 0)
		ow, oh := float32(r.area[2]-r.area[0]), float32(r.area[3]-r.area[1])
		tx := float32(r.area[0]) + pos.Pos[0] + mul(pos.Pct[0]/100, ow-float32(r.tile[0]))
		ty := float32(r.area[1]) + pos.Pos[1] + mul(pos.Pct[1]/100, oh-float32(r.tile[1]))
		mf := (*MaskFill)(f.e.mem.Ptr(r.mf))
		mf.Org[0] += snap(tx) - r.org[0]
		mf.Org[1] += snap(ty) - r.org[1]
		found = true
	}
	return found
}

// Scroll moves the content of the boxes f holds that scroll their
// overflow to where scrolls has them, as Resources.Scrolls does, and the
// boxes fixed or sticky in the viewport to where they are with it
// scrolled to (x, y), after Restore.
func (f *Flow) Scroll(x, y int, scrolls map[dom.Ref][2]int32) {
	e := f.e
	e.list = &f.l
	ks := f.l.Scrollers.Slice()
	for i := range ks {
		at := scrolls[ks[i].Node]
		f.l.rescroll(&ks[i], at[0], at[1])
	}
	if !e.layered {
		dx, dy := float32(x)-f.x, float32(y)-f.y
		for _, r := range e.pins.Slice() {
			f.l.translate(int(r[0]), int(r[1]), int32(dx), int32(dy))
		}
	}
	e.placeSticky(e.vw, e.vh, float32(x), float32(y))
}

// Order orders the boxes f holds for paint again, after Restore, Move and
// Place.
func (f *Flow) Order() *List {
	l := new(List)
	*l = f.l
	e := f.e
	e.list = l
	if e.res != nil && e.res.Rasters != nil {
		e.res.Rasters.begin()
	}
	e.finish()
	return l
}
