package layout

import (
	"math/bits"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Grid containers follow CSS Grid Layout Level 1. Items are the flex item
// records (flexItem, collected and laid out as flex items are) with their
// grid areas alongside; tracks are records above those of the grids around
// them. Items are placed (section 8.5), the columns sized from the items'
// widths and then the rows from their heights at those widths (section 12),
// and each item is aligned in its area: by its first baseline with the
// others that start in its row, or its last with those that end there,
// if it asks, which is found before the rows are sized. A subgrid (CSS
// Grid 2) takes the tracks its area spans in its subgridded axes, less its
// margin, border and padding at the edges and half the difference of its
// gap at the others, and its items size those tracks of its parent's as
// the parent's own items do, with that margin, border and padding and gap
// difference added to their contributions. Baseline alignment in the row
// axis (to the start or end instead) and grid areas as containing blocks
// of absolutely positioned children are not supported; such a child takes
// the content box's corner as its static position.

type gridItem struct {
	span [2][2]int32 // tracks [start, end) in each axis, columns first
	// shim is how far below its area's top a baseline-aligned item is
	// put, to line its first baseline up with its row's others, or for
	// one aligned by its last baseline (last), above its area's bottom;
	// -1 if it is not baseline-aligned.
	shim float32
	last bool
	sub  uint8 // the axes, bit 1<<a, it is a subgrid in
}

// subgrid is what a subgrid takes from its parent in each axis it is a
// subgrid in (on): the parent's tracks it spans, n from t in e.gtracks,
// the parent's gap, its margin, border and padding at each edge, and the
// parent's line names, its first line being the parent's explicit line at.
type subgrid struct {
	node  dom.Ref
	on    [2]bool
	t, n  [2]int
	gap   [2]float32
	mbp   [2][2]float32
	lines [2]gridLines
}

// gridLines are a grid's line names in an axis: its track list's, its
// repetitions, and its template areas'.
type gridLines struct {
	list            style.GridList
	rep, repN, repK int32
	areas           pagemem.Ref
	at              int32
}

// subItem is an item of a subgrid (or of one in it) as its parent sizes
// its tracks: the tracks of the parent's it spans in an axis and its
// contributions there.
type subItem struct {
	span            [2]int32
	mn, mx, minimum float32
}

type gridTrack struct {
	base, limit float32
	pos         float32 // offset from the content box's edge
	minK, maxK  style.TrackKind
	collapsed   bool // an empty auto-fit track
	_           uint8
	minV, maxV  float32 // a length's px, the fr factor, or fit-content's limit
	// rem is the part of base the tracks of its set, of which it is the
	// last, did not share out equally: Blink lays the set out whole but
	// gives each of its tracks only its share.
	rem float32
}

// Sizing modes: laying out at the available size, or finding the
// container's min-content or max-content size.
const (
	gridLayoutMode = iota
	gridMinContent
	gridMaxContent
)

// gridBox is one grid container's layout state.
type gridBox struct {
	f      flexBox
	g0     int      // its items in e.gitems, parallel to e.fitems from f.b0
	t0     [2]int   // its column and row tracks in e.gtracks
	n      [2]int   // track counts
	off    [2]int32 // implicit tracks before the explicit grid
	expl   [2]int32 // explicit tracks
	rep    [2]int32 // auto-repeated tracks: the first, then how many, of the explicit ones
	repN   [2]int32 // tracks in one repetition
	repK   [2]int32 // repetitions
	fit    [2]bool  // auto-fit
	gap    [2]float32
	avail  [2]float32 // the content box's size, style.Auto if indefinite
	mode   int
	tracks [2]style.GridList
	sub    subgrid
	subs   [2]int // the subItems in e.gsubs sizing the axis being sized
}

func (e *engine) gridInit() {
	if e.gitems.Cap() == 0 {
		e.gitems = pagemem.NewVec[gridItem](e.scratch, 16)
		e.gtracks = pagemem.NewVec[gridTrack](e.scratch, 16)
		e.gcells = pagemem.NewVec[uint8](e.scratch, 64)
		e.gsubs = pagemem.NewVec[subItem](e.scratch, 16)
	}
}

// isGrid reports whether n is a grid container.
func (e *engine) isGrid(n dom.Ref) bool {
	s := e.styleOf(n)
	return s.Flags&style.FlexBox != 0 && s.Ext != 0 && s.X(e.mem).Grid
}

// gridLayout lays out the items of grid container n in its content box at
// x, width w, from y; e.cbh is its definite content height or style.Auto.
// It returns the bottom of the content box.
func (e *engine) gridLayout(n dom.Ref, x, w, y float32) float32 {
	ratioMain, hasRatioMain := e.ratioMain, e.hasRatioMain
	e.hasRatioMain = false
	e.gridInit()
	mark := e.binds.Len()
	for c := e.doc.FirstChild(n); c != 0; c = e.doc.Next(c) {
		e.bind(c, w, e.cbh)
	}
	defer e.unbind(mark)
	s := e.styleOf(n)
	g := gridBox{f: flexBox{n: n, s: s, x: s.X(e.mem), row: true, w: w, b0: e.fitems.Len(), l0: e.flines.Len()},
		g0: e.gitems.Len(), avail: [2]float32{w, e.cbh}}
	if e.sub.node == n {
		g.sub, e.sub = e.sub, subgrid{}
	}
	if g.avail[1] == style.Auto && hasRatioMain {
		g.avail[1] = ratioMain
	}
	defer e.gridFree(&g)
	e.gridSetup(&g)
	e.sizeAxis(&g, 0)
	// An item's percentages are of its grid area, now that its columns
	// are sized.
	for i := range e.fitems.Len() - g.f.b0 {
		e.bind(e.fitems.At(g.f.b0+i).node, e.areaSize(&g, 0, i), e.cbh)
	}
	e.itemWidths(&g)
	e.gridBaselines(&g)
	cbh := e.cbh
	e.cbh = style.Auto
	e.sizeAxis(&g, 1)
	e.cbh = cbh
	h := e.trackSum(&g, 1)
	if e.cbh == style.Auto {
		h = clampHeight(s, h)
		if hasRatioMain {
			h = max(h, ratioMain)
		}
		if used := e.trackSum(&g, 1); h > used+0.01 {
			g.avail[1] = h
			e.sizeAxis(&g, 1)
		}
	} else {
		h = e.cbh
	}
	e.alignTracks(&g, 0, w)
	e.alignTracks(&g, 1, h)
	if !e.dry && g.mode == gridLayoutMode {
		e.keepTracks(&g)
	}
	base, hasBase := e.gridPlaceItems(&g, x, y)
	if hasBase {
		e.base, e.hasBase = base, true
		if !e.hasFirst {
			e.firstBase, e.hasFirst = base, true
		}
	}
	// Its rows end its flow, which it scrolls with its padding after it.
	e.itemsTop, e.itemsEnd, e.itemsOf = y, y+e.trackSum(&g, 1), n
	return y + h
}

// keepTracks lists g's track sizes in the list's Grids.
func (e *engine) keepTracks(g *gridBox) {
	b := GridBox{Node: g.f.n}
	for a := range 2 {
		b.At[a], b.N[a], b.Off[a] = uint32(e.list.GridTracks.Len()), uint32(g.n[a]), uint32(g.off[a])
		for t := range g.n[a] {
			k := e.gtracks.At(g.t0[a] + t)
			e.list.GridTracks.Push(k.base - k.rem)
		}
	}
	e.list.Grids.Push(b)
}

func (e *engine) gridFree(g *gridBox) {
	e.fitems.Truncate(g.f.b0)
	e.gitems.Truncate(g.g0)
	e.gtracks.Truncate(g.t0[0])
}

// gridSetup collects and places the items and makes the tracks.
func (e *engine) gridSetup(g *gridBox) {
	x := g.f.x
	s := g.f.s
	g.gap[0] = style.Resolve(x.ColumnGap, s.Flex&style.FlexPctColumnGap != 0, max(g.avail[0], 0))
	g.gap[1] = x.RowGap
	if s.Flex&style.FlexPctRowGap != 0 {
		g.gap[1] = 0
		if g.avail[1] != style.Auto {
			g.gap[1] = x.RowGap * g.avail[1] / 100
		}
	}
	if g.avail[0] == style.Auto {
		g.gap[0] = x.ColumnGap
		if s.Flex&style.FlexPctColumnGap != 0 {
			g.gap[0] = 0
		}
	}
	// Blink keeps gaps in 64ths of a pixel, cut down.
	g.gap = [2]float32{lu(g.gap[0]), lu(g.gap[1])}
	rows, cols, _ := style.GridAreas(e.mem, x.GridAreas)
	areaN := [2]int{cols, rows}
	for a := range 2 {
		l := style.GridTracks(e.mem, x.GridTemplate[a])
		g.tracks[a] = l
		if g.sub.on[a] {
			if !x.GapSet[a] {
				g.gap[a] = g.sub.gap[a]
			}
			g.expl[a] = int32(g.sub.n[a])
			continue
		}
		if l.Subgrid {
			g.tracks[a] = style.GridList{}
			l = g.tracks[a]
		}
		k := 0
		if l.RepN > 0 {
			k = e.repetitions(g, a, &l)
		}
		g.rep[a], g.repN[a], g.repK[a], g.fit[a] = int32(l.Rep), int32(l.RepN), int32(k), l.Fit
		n := len(l.Tracks) - l.RepN + k*l.RepN
		g.expl[a] = int32(min(max(n, areaN[a]), style.MaxGridTracks))
	}
	e.flexCollect(&g.f)
	for i := g.f.b0; i < e.fitems.Len(); i++ {
		var sub uint8
		if it := e.fitems.At(i); it.kind != flexText && it.kind != flexReplaced && e.isGrid(it.node) {
			ix := e.styleOf(it.node).X(e.mem)
			for a := range 2 {
				if style.GridTracks(e.mem, ix.GridTemplate[a]).Subgrid {
					sub |= 1 << a
				}
			}
		}
		e.gitems.Push(gridItem{sub: sub})
	}
	e.gridPlace(g)
	for a := range 2 {
		if !g.sub.on[a] {
			continue
		}
		// A subgrid has no implicit tracks: its items' areas are clamped
		// to its explicit grid.
		n := int32(g.sub.n[a])
		for i := range e.fitems.Len() - g.f.b0 {
			sp := &e.gitems.At(g.g0 + i).span[a]
			sp[0], sp[1] = sp[0]-g.off[a], sp[1]-g.off[a]
			sp[1] = min(max(sp[1], 1), n)
			sp[0] = min(max(sp[0], 0), sp[1]-1)
		}
		g.off[a], g.n[a] = 0, int(n)
	}
	for a := range 2 {
		g.t0[a] = e.gtracks.Len()
		for t := range g.n[a] {
			if g.sub.on[a] {
				e.gtracks.Push(e.subTrack(g, a, t))
			} else {
				e.gtracks.Push(e.trackSize(g, a, t))
			}
		}
	}
	// auto-fit collapses the repeated tracks no item is in.
	for a := range 2 {
		if !g.fit[a] || g.repN[a] == 0 {
			continue
		}
		from := g.off[a] + g.rep[a]
		to := from + g.repN[a]*g.repK[a]
		for t := from; t < to; t++ {
			used := false
			for i := range e.fitems.Len() - g.f.b0 {
				sp := e.gitems.At(g.g0 + i).span[a]
				if sp[0] <= t && t < sp[1] {
					used = true
					break
				}
			}
			if !used {
				tr := e.gtracks.At(g.t0[a] + int(t))
				*tr = gridTrack{collapsed: true}
			}
		}
	}
}

// repetitions is how many times the auto-repeated tracks of list l repeat
// in axis a: as many as fit the available size (or the maximum), at least
// one.
func (e *engine) repetitions(g *gridBox, a int, l *style.GridList) int {
	avail := g.avail[a]
	s := g.f.s
	if avail == style.Auto {
		if a == 0 {
			if _, mx := minMaxWidth(s, 0); mx < posInf && s.Flags&style.PctMaxWidth == 0 {
				avail = mx
			}
		} else if _, mx := minMaxHeight(s); mx < posInf {
			avail = mx
		}
	}
	if avail == style.Auto {
		return 1
	}
	size := func(t style.GridTrack) float32 {
		switch {
		case t.MaxKind == style.TrackLength:
			return t.MaxPx + t.MaxPct*avail/100
		case t.MinKind == style.TrackLength:
			return t.MinPx + t.MinPct*avail/100
		}
		return 0
	}
	var fixed, rep float32
	for i, t := range l.Tracks {
		if i >= l.Rep && i < l.Rep+l.RepN {
			rep += size(t) + g.gap[a]
		} else {
			fixed += size(t) + g.gap[a]
		}
	}
	if rep <= 0 {
		return 1
	}
	k := int((avail + g.gap[a] - fixed) / rep)
	return min(max(k, 1), style.MaxGridTracks/max(l.RepN, 1))
}

// explicitTrack is track t (from 0) of axis a's explicit grid.
func (g *gridBox) explicitTrack(a int, t int32) (style.GridTrack, bool) {
	l := &g.tracks[a]
	if l.RepN > 0 {
		switch {
		case t < g.rep[a]:
		case t < g.rep[a]+g.repN[a]*g.repK[a]:
			t = g.rep[a] + (t-g.rep[a])%g.repN[a]
		default:
			t -= g.repN[a] * (g.repK[a] - 1)
		}
	}
	if int(t) < len(l.Tracks) {
		return l.Tracks[t], true
	}
	return style.GridTrack{}, false
}

// setStart reports whether track t of axis a, counted from the explicit
// grid's start, starts one of Blink's sets: one of grid-template's not
// after the first of a repeat(), or the first sized by grid-auto-* after
// them.
func (g *gridBox) setStart(a int, t int32) bool {
	templated := func(t int32) (style.GridTrack, bool) {
		if t < 0 || t >= g.expl[a] {
			return style.GridTrack{}, false
		}
		return g.explicitTrack(a, t)
	}
	tr, ok := templated(t)
	if !ok {
		_, prev := templated(t - 1)
		return prev
	}
	return !tr.Cont && !(g.repN[a] > 0 && t > g.rep[a] && t < g.rep[a]+g.repN[a]*g.repK[a])
}

// trackSize makes track t (of the implicit grid) of axis a.
func (e *engine) trackSize(g *gridBox, a, t int) gridTrack {
	et := int32(t) - g.off[a]
	tr, ok := style.GridTrack{}, false
	if et >= 0 && et < g.expl[a] {
		tr, ok = g.explicitTrack(a, et)
	}
	if !ok {
		auto := style.GridTracks(e.mem, g.f.x.GridAuto[a]).Tracks
		tr = style.GridTrack{MinKind: style.TrackAuto, MaxKind: style.TrackAuto}
		if len(auto) > 0 {
			// Implicit tracks after the explicit grid take the auto sizes
			// in order, those before it backwards from the last.
			i := int(et - g.expl[a])
			if et < 0 {
				i = len(auto) + int(et)%len(auto)
			}
			tr = auto[(i%len(auto)+len(auto))%len(auto)]
		}
	}
	avail := g.avail[a]
	out := gridTrack{minK: tr.MinKind, maxK: tr.MaxKind, minV: tr.MinPx, maxV: tr.MaxPx}
	if tr.MinKind == style.TrackLength && tr.MinPct != 0 {
		if avail == style.Auto {
			out.minK = style.TrackAuto
		} else {
			out.minV += tr.MinPct * avail / 100
		}
	}
	if (tr.MaxKind == style.TrackLength || tr.MaxKind == style.TrackFit) && tr.MaxPct != 0 {
		switch {
		case avail != style.Auto:
			out.maxV += tr.MaxPct * avail / 100
		case tr.MaxKind == style.TrackFit:
			out.maxK = style.TrackMaxContent
		default:
			out.maxK = style.TrackAuto
		}
	}
	// Blink sizes tracks in 64ths of a pixel, a length cut down to them.
	if out.minK == style.TrackLength {
		out.minV = lu(out.minV)
	}
	if out.maxK == style.TrackLength || out.maxK == style.TrackFit {
		out.maxV = lu(out.maxV)
	}
	return out
}

// subTrack makes track t of subgrid g's axis a: its parent's, less g's
// margin, border and padding at its edges and half the difference of the
// gaps at the others, of that fixed size. It may be negative, so the
// subgrid's lines stay on its parent's: an area across it is the smaller.
func (e *engine) subTrack(g *gridBox, a, t int) gridTrack {
	v := e.gtracks.At(g.sub.t[a] + t).base
	half := (g.gap[a] - g.sub.gap[a]) / 2
	if t == 0 {
		v -= g.sub.mbp[a][0]
	} else {
		v -= half
	}
	if t == g.sub.n[a]-1 {
		v -= g.sub.mbp[a][1]
	} else {
		v -= half
	}
	return gridTrack{minK: style.TrackLength, maxK: style.TrackLength, minV: v, maxV: v}
}

// subOf is what item i of g takes from g if it is a subgrid.
func (e *engine) subOf(g *gridBox, i int) subgrid {
	gi := e.gitems.At(g.g0 + i)
	if gi.sub == 0 {
		return subgrid{}
	}
	n := e.fitems.At(g.f.b0 + i).node
	s := e.styleOf(n)
	sg := subgrid{node: n}
	for a := range 2 {
		if gi.sub&(1<<a) == 0 {
			continue
		}
		sp := gi.span[a]
		s0, s1 := style.Left, style.Right
		if a == 1 {
			s0, s1 = style.Top, style.Bottom
		} else if g.f.s.RTL() {
			s0, s1 = s1, s0
		}
		sg.on[a] = true
		sg.t[a], sg.n[a] = g.t0[a]+int(sp[0]), int(sp[1]-sp[0])
		sg.gap[a] = g.gap[a]
		sg.mbp[a] = [2]float32{s.Margin[s0] + s.Border[s0] + s.Pad[s0], s.Margin[s1] + s.Border[s1] + s.Pad[s1]}
		sg.lines[a] = gridLines{list: g.tracks[a], rep: g.rep[a], repN: g.repN[a], repK: g.repK[a],
			areas: g.f.x.GridAreas, at: sp[0] - g.off[a]}
	}
	return sg
}

// collectSubs pushes onto e.gsubs the items of g's subgrids in axis a,
// and of the subgrids in those, as they size g's tracks.
func (e *engine) collectSubs(g *gridBox, a int) {
	nItems := e.fitems.Len() - g.f.b0
	for i := range nItems {
		gi := *e.gitems.At(g.g0 + i)
		if gi.sub&(1<<a) == 0 {
			continue
		}
		it := *e.fitems.At(g.f.b0 + i)
		r0 := e.gsubs.Len()
		sub := e.subOf(g, i)
		s := e.styleOf(it.node)
		w := float32(style.Auto)
		if a == 1 {
			w = it.main
		}
		mark := e.binds.Len()
		for c := e.doc.FirstChild(it.node); c != 0; c = e.doc.Next(c) {
			e.bind(c, max(w, 0), style.Auto)
		}
		gs := gridBox{f: flexBox{n: it.node, s: s, x: s.X(e.mem), row: true, w: max(w, 0), b0: e.fitems.Len(), l0: e.flines.Len()},
			g0: e.gitems.Len(), avail: [2]float32{w, style.Auto}, mode: g.mode, sub: sub}
		e.gridSetup(&gs)
		if a == 1 {
			e.sizeAxis(&gs, 0)
			e.itemWidths(&gs)
		}
		e.collectSubs(&gs, a)
		for j := range e.fitems.Len() - gs.f.b0 {
			if e.gitems.At(gs.g0+j).sub&(1<<a) != 0 {
				continue
			}
			mn, mx, minimum := e.contribution(&gs, a, j)
			e.gsubs.Push(subItem{span: e.gitems.At(gs.g0 + j).span[a], mn: mn, mx: mx, minimum: minimum})
		}
		e.gridFree(&gs)
		e.unbind(mark)
		half := (gs.gap[a] - sub.gap[a]) / 2
		last := int32(sub.n[a])
		for k := r0; k < e.gsubs.Len(); k++ {
			r := e.gsubs.At(k)
			var extra float32
			if r.span[0] == 0 {
				extra += sub.mbp[a][0]
			} else {
				extra += half
			}
			if r.span[1] == last {
				extra += sub.mbp[a][1]
			} else {
				extra += half
			}
			r.mn, r.mx, r.minimum = r.mn+extra, r.mx+extra, r.minimum+extra
			r.span[0] += gi.span[a][0]
			r.span[1] += gi.span[a][0]
		}
		// The margin, border and padding at each edge of a subgrid size
		// its edge tracks, as an item there would.
		sp, m := gi.span[a], sub.mbp[a]
		if last == 1 {
			e.gsubs.Push(subItem{span: sp, mn: m[0] + m[1], mx: m[0] + m[1], minimum: m[0] + m[1]})
		} else {
			e.gsubs.Push(subItem{span: [2]int32{sp[0], sp[0] + 1}, mn: m[0], mx: m[0], minimum: m[0]})
			e.gsubs.Push(subItem{span: [2]int32{sp[1] - 1, sp[1]}, mn: m[1], mx: m[1], minimum: m[1]})
		}
	}
}

// sizingSpan is the span in axis a of what sizes g's tracks there: item
// i, or past its items one of its subgrids' (see collectSubs); ok is
// false for a subgrid in a, whose items size them instead.
func (e *engine) sizingSpan(g *gridBox, a, i int) (sp [2]int32, ok bool) {
	if n := e.fitems.Len() - g.f.b0; i >= n {
		return e.gsubs.At(g.subs[0] + i - n).span, true
	}
	gi := e.gitems.At(g.g0 + i)
	return gi.span[a], gi.sub&(1<<a) == 0
}

// sizingContribution is the contributions of what sizingSpan's i is.
func (e *engine) sizingContribution(g *gridBox, a, i int) (mn, mx, minimum float32) {
	if n := e.fitems.Len() - g.f.b0; i >= n {
		r := e.gsubs.At(g.subs[0] + i - n)
		return r.mn, r.mx, r.minimum
	}
	return e.contribution(g, a, i)
}

// gridPlace resolves each item's area (CSS Grid 8.5) and the track counts.
func (e *engine) gridPlace(g *gridBox) {
	flow := g.f.x.GridFlow
	major, minor := 1, 0
	if flow&style.GridFlowColumn != 0 {
		major, minor = 0, 1
	}
	dense := flow&style.GridFlowDense != 0
	nItems := e.fitems.Len() - g.f.b0
	// Definite positions, in explicit-grid line indexes from 0.
	type place struct {
		span     [2][2]int32
		definite [2]bool
	}
	lo := [2]int32{}
	for i := range nItems {
		it := e.fitems.At(g.f.b0 + i)
		var p place
		for a := range 2 {
			var lines [2]style.GridLine
			if it.kind != flexText {
				x := e.styleOf(it.node).X(e.mem)
				lines = [2]style.GridLine{x.GridPlace[2*a], x.GridPlace[2*a+1]}
			}
			p.span[a], p.definite[a] = e.resolveLines(g, a, lines)
			if g.sub.on[a] {
				// A subgrid has no implicit tracks: lines past its
				// explicit grid are its last.
				n := int32(g.sub.n[a])
				sp := &p.span[a]
				if p.definite[a] {
					sp[1] = min(max(sp[1], 1), n)
					sp[0] = min(max(sp[0], 0), sp[1]-1)
				} else {
					sp[1] = min(sp[1], n)
				}
			}
			if p.definite[a] {
				lo[a] = min(lo[a], p.span[a][0])
			}
		}
		gi := e.gitems.At(g.g0 + i)
		gi.span = p.span
		if !p.definite[0] {
			gi.span[0][0] = -1 << 30
		}
		if !p.definite[1] {
			gi.span[1][0] = -1 << 30
		}
	}
	g.off = [2]int32{-lo[0], -lo[1]}
	// Shift the definite spans and find the minor axis's track count.
	nMinor := g.off[minor] + g.expl[minor]
	nMajor := g.off[major] + g.expl[major]
	for i := range nItems {
		gi := e.gitems.At(g.g0 + i)
		for a := range 2 {
			sp := &gi.span[a]
			if sp[0] != -1<<30 {
				sp[0] += g.off[a]
				sp[1] += g.off[a]
			}
		}
		nMinor = max(nMinor, gi.span[minor][1])
		if sp := gi.span[major]; sp[0] != -1<<30 {
			nMajor = max(nMajor, sp[1])
		}
	}
	nMinor = min(nMinor, style.MaxGridTracks)
	// The occupied cells, a row of nMinor per major track.
	e.gcells.Truncate(0)
	grow := func(to int32) {
		for int32(e.gcells.Len()) < to*nMinor {
			e.gcells.Push(0)
		}
	}
	free := func(sp [2][2]int32) bool {
		if sp[minor][1] > nMinor {
			return false
		}
		grow(sp[major][1])
		for m := sp[major][0]; m < sp[major][1]; m++ {
			for k := sp[minor][0]; k < sp[minor][1]; k++ {
				if *e.gcells.At(int(m*nMinor + k)) != 0 {
					return false
				}
			}
		}
		return true
	}
	occupy := func(sp [2][2]int32) {
		grow(sp[major][1])
		for m := sp[major][0]; m < sp[major][1]; m++ {
			for k := max(sp[minor][0], 0); k < min(sp[minor][1], nMinor); k++ {
				*e.gcells.At(int(m*nMinor + k)) = 1
			}
		}
		nMajor = max(nMajor, sp[major][1])
	}
	definite := func(gi *gridItem, a int) bool { return gi.span[a][0] != -1<<30 }
	// 1. Items with a definite position in both axes.
	for i := range nItems {
		gi := e.gitems.At(g.g0 + i)
		if definite(gi, 0) && definite(gi, 1) {
			occupy(gi.span)
		}
	}
	// 2. Items locked to a major track.
	var lastIn [style.MaxGridTracks]int32
	for i := range nItems {
		gi := e.gitems.At(g.g0 + i)
		if !definite(gi, major) || definite(gi, minor) {
			continue
		}
		n := gi.span[minor][1]
		sp := gi.span
		start := int32(0)
		if !dense && sp[major][0] < int32(len(lastIn)) {
			start = lastIn[sp[major][0]]
		}
		sp[minor] = [2]int32{start, start + n}
		for sp[minor][1] <= nMinor && !free(sp) {
			sp[minor][0]++
			sp[minor][1]++
		}
		if sp[minor][1] > nMinor {
			sp[minor] = [2]int32{0, n}
		}
		gi.span = sp
		occupy(sp)
		if sp[major][0] < int32(len(lastIn)) {
			lastIn[sp[major][0]] = sp[minor][1]
		}
	}
	// 3. The rest, from a cursor.
	cur := [2]int32{} // major, minor
	for i := range nItems {
		gi := e.gitems.At(g.g0 + i)
		if definite(gi, major) {
			continue
		}
		n := gi.span[major][1]
		sp := gi.span
		if dense {
			cur = [2]int32{}
		}
		if definite(gi, minor) {
			if sp[minor][0] < cur[1] && !dense {
				cur[0]++
			}
			for m := cur[0]; ; m++ {
				sp[major] = [2]int32{m, m + n}
				if free(sp) || m >= style.MaxGridTracks {
					break
				}
			}
		} else {
			w := sp[minor][1]
			for m := cur[0]; ; m++ {
				k0 := int32(0)
				if m == cur[0] {
					k0 = cur[1]
				}
				found := false
				for k := k0; k+w <= nMinor; k++ {
					sp[major] = [2]int32{m, m + n}
					sp[minor] = [2]int32{k, k + w}
					if free(sp) {
						found = true
						break
					}
				}
				if found || m >= style.MaxGridTracks {
					if !found {
						sp[major] = [2]int32{m, m + n}
						sp[minor] = [2]int32{0, w}
					}
					break
				}
			}
		}
		gi.span = sp
		occupy(sp)
		cur = [2]int32{sp[major][0], sp[minor][1]}
	}
	g.n[major] = int(min(nMajor, style.MaxGridTracks))
	g.n[minor] = int(nMinor)
	// Clamp areas past the track limit.
	for i := range nItems {
		gi := e.gitems.At(g.g0 + i)
		for a := range 2 {
			sp := &gi.span[a]
			sp[1] = min(max(sp[1], 1), int32(g.n[a]))
			sp[0] = min(max(sp[0], 0), sp[1]-1)
		}
	}
}

// resolveLines is the span an item's start and end lines give in axis a,
// in lines of the explicit grid from 0, and whether its position is
// definite; if not, the span is [0, n) for its size n.
func (e *engine) resolveLines(g *gridBox, a int, l [2]style.GridLine) ([2]int32, bool) {
	start, end := l[0], l[1]
	if start.Kind == style.GridSpan && end.Kind == style.GridSpan {
		end = style.GridLine{}
	}
	switch {
	case start.Kind != style.GridAt && end.Kind != style.GridAt:
		n := int32(1)
		if start.Kind == style.GridSpan && start.Name == 0 {
			n = start.N
		} else if end.Kind == style.GridSpan && end.Name == 0 {
			n = end.N
		}
		return [2]int32{0, n}, false
	case start.Kind == style.GridAt && end.Kind == style.GridAt:
		s, t := e.lineIndex(g, a, start, false), e.lineIndex(g, a, end, true)
		if s > t {
			s, t = t, s
		}
		if s == t {
			t = s + 1
		}
		return [2]int32{s, t}, true
	case start.Kind == style.GridAt:
		s := e.lineIndex(g, a, start, false)
		n := int32(1)
		if end.Kind == style.GridSpan {
			n = e.spanTo(g, a, end, s, 1)
		}
		return [2]int32{s, s + n}, true
	default:
		t := e.lineIndex(g, a, end, true)
		n := int32(1)
		if start.Kind == style.GridSpan {
			n = e.spanTo(g, a, start, t, -1)
		}
		return [2]int32{t - n, t}, true
	}
}

// spanTo is how many tracks span line l covers from line index from, in
// direction dir.
func (e *engine) spanTo(g *gridBox, a int, l style.GridLine, from int32, dir int32) int32 {
	if l.Name == 0 {
		return l.N
	}
	count := l.N
	for i := from + dir; i >= 0 && i <= g.expl[a]; i += dir {
		if e.lineNamed(g, a, i, l.Name) {
			count--
			if count == 0 {
				return (i - from) * dir
			}
		}
	}
	return 1
}

// lineIndex resolves line l of axis a to a line index of the explicit
// grid from 0 (negative before it); end says l is an end line.
func (e *engine) lineIndex(g *gridBox, a int, l style.GridLine, end bool) int32 {
	n := g.expl[a]
	if l.Name == 0 {
		if l.N > 0 {
			return l.N - 1
		}
		return n + 1 + l.N
	}
	if l.N == 1 {
		// A lone name is first a line named name-start or name-end.
		suffix := "-start"
		if end {
			suffix = "-end"
		}
		h := style.GridHashMore(l.Name, []byte(suffix))
		for i := int32(0); i <= n; i++ {
			if e.lineNamed(g, a, i, h) {
				return i
			}
		}
	}
	count := l.N
	if count > 0 {
		for i := int32(0); i <= n; i++ {
			if e.lineNamed(g, a, i, l.Name) {
				if count--; count == 0 {
					return i
				}
			}
		}
		return n + count
	}
	for i := n; i >= 0; i-- {
		if e.lineNamed(g, a, i, l.Name) {
			if count++; count == 0 {
				return i
			}
		}
	}
	return count
}

// lineNamed reports whether line i (from 0) of axis a's explicit grid has
// the name with hash h, from the track list or the template areas, or a
// subgrid's from its parent's.
func (e *engine) lineNamed(g *gridBox, a int, i int32, h uint32) bool {
	own := gridLines{list: g.tracks[a], rep: g.rep[a], repN: g.repN[a], repK: g.repK[a], areas: g.f.x.GridAreas}
	if g.sub.on[a] {
		own.areas = 0
	}
	if e.named(&own, a, i, h) {
		return true
	}
	return g.sub.on[a] && e.named(&g.sub.lines[a], a, g.sub.lines[a].at+i, h)
}

// named reports whether line i of axis a of lines l has the name with
// hash h.
func (e *engine) named(l *gridLines, a int, i int32, h uint32) bool {
	for _, nm := range l.list.Names {
		line := int32(nm.Line)
		if l.repN > 0 && line > l.rep {
			if line < l.rep+l.repN {
				// A name inside the repeat names that line in each repetition.
				for k := range l.repK {
					if line+k*l.repN == i && nm.Hash == h {
						return true
					}
				}
				continue
			}
			line += l.repN * (l.repK - 1)
		}
		if line == i && nm.Hash == h {
			return true
		}
	}
	_, _, areas := style.GridAreas(e.mem, l.areas)
	for _, ar := range areas {
		c0, c1 := ar.C0, ar.C1
		if a == 1 {
			c0, c1 = ar.R0, ar.R1
		}
		if c0-1 == i && style.GridHashMore(ar.Hash, []byte("-start")) == h ||
			c1-1 == i && style.GridHashMore(ar.Hash, []byte("-end")) == h {
			return true
		}
	}
	return false
}

// itemGap is the gap after track t of axis a, none after a collapsed one.
func (e *engine) itemGap(g *gridBox, a, t int) float32 {
	if e.gtracks.At(g.t0[a] + t).collapsed {
		return 0
	}
	for u := t + 1; u < g.n[a]; u++ {
		if !e.gtracks.At(g.t0[a] + u).collapsed {
			return g.gap[a]
		}
	}
	return 0
}

// trackSum is the size of all of axis a's tracks with their gaps.
func (e *engine) trackSum(g *gridBox, a int) float32 {
	var sum float32
	for t := range g.n[a] {
		sum += e.gtracks.At(g.t0[a]+t).base + e.itemGap(g, a, t)
	}
	return sum
}

// areaSize is the size of item i's area in axis a from the tracks' base
// sizes.
func (e *engine) areaSize(g *gridBox, a, i int) float32 {
	sp := e.gitems.At(g.g0 + i).span[a]
	var sum float32
	for t := sp[0]; t < sp[1]; t++ {
		sum += e.gtracks.At(g.t0[a] + int(t)).base
		if t+1 < sp[1] {
			sum += e.itemGap(g, a, int(t))
		}
	}
	return sum
}

// contribution is item i's min-content, max-content and minimum
// contributions in axis a, margin box.
func (e *engine) contribution(g *gridBox, a, i int) (mn, mx, minimum float32) {
	it := e.fitems.At(g.f.b0 + i)
	is := e.itemStyle(it)
	if a == 0 {
		if it.kind == flexText {
			mn, mx = e.itemSizes(&g.f, it, is)
		} else {
			mn, mx = e.boxSizes(it.node)
		}
		minimum = mn
		if it.kind != flexText && (is.Flags&style.AutoMinWidth == 0 || scrolls(is)) {
			lo, _ := minMaxWidth(is, 0)
			minimum = min(mn, lo+hExtra(is)+hMargins(is))
		}
		// A scroll container's ratio does not floor its min-content size.
		if r, _ := e.ratio(is); r > 0 && it.kind != flexText && scrolls(is) {
			mn = minimum
		}
		return mn, mx, minimum
	}
	it2 := *it
	e.sub = e.subOf(g, i)
	spec := e.gridItemHeight(it, is)
	bh, _, _, _ := e.measureItem(&g.f, g.f.b0+i, it2.main, spec)
	e.sub = subgrid{}
	m := it2.cm0 + it2.cm1
	h := bh + m + max(e.gitems.At(g.g0+i).shim, 0)
	minimum = h
	// An item of no height given is at least its min-height, which for a
	// scroll container is nothing when auto.
	if it.kind != flexText && spec == style.Auto && (is.Flags&style.AutoMinHeight == 0 || scrolls(is)) {
		lo, _ := minMaxHeight(is)
		minimum = min(h, lo+vExtra(is)+m)
	}
	return h, h, minimum
}

// scrolls reports whether a box of style s is a scroll container: its
// overflow neither visible nor clip in some axis.
func scrolls(s *style.Style) bool {
	ox, oy := s.OverflowX(), s.OverflowY()
	return ox != style.OverflowVisible && ox != style.OverflowClip || oy != style.OverflowVisible && oy != style.OverflowClip
}

// gridBaselines finds the shims of the items aligned by their baselines
// in the column axis. The items aligned by their first baselines that
// start in a row share one, the lowest of theirs from their margin
// boxes' tops; those aligned by their last that end in a row share the
// highest from their margin boxes' bottoms. An item without a baseline
// has one synthesized at its border box's bottom.
func (e *engine) gridBaselines(g *gridBox) {
	nItems := e.fitems.Len() - g.f.b0
	any := false
	for i := range nItems {
		gi := e.gitems.At(g.g0 + i)
		gi.shim, gi.last = -1, false
		it := e.fitems.At(g.f.b0 + i)
		if it.auto&(autoCross0|autoCross1) != 0 {
			continue
		}
		v := e.gridSelf(g, it, 1)
		if v != style.BoxBaseline && v != style.BoxLastBaseline {
			continue
		}
		is := e.itemStyle(it)
		e.sub = e.subOf(g, i)
		bh, _, asc, has := e.measureItem(&g.f, g.f.b0+i, it.main, e.gridItemHeight(it, is))
		e.sub = subgrid{}
		it = e.fitems.At(g.f.b0 + i)
		if !has {
			asc = bh
		}
		if v == style.BoxLastBaseline {
			gi.shim, gi.last = it.cm1+bh-e.itemLast, true
		} else {
			gi.shim = it.cm0 + asc
		}
		any = true
	}
	if !any {
		return
	}
	// The largest of each row's first-baseline group, then of its
	// last-baseline group.
	topV := pagemem.MakeVec[float32](e.scratch, 2*g.n[1])
	tops := topV.Slice()
	gis := e.gitems.Slice()[g.g0 : g.g0+nItems]
	key := func(gi *gridItem) int {
		if gi.last {
			return g.n[1] + int(gi.span[1][1]) - 1
		}
		return int(gi.span[1][0])
	}
	for i := range gis {
		if gis[i].shim >= 0 {
			k := key(&gis[i])
			tops[k] = max(tops[k], gis[i].shim)
		}
	}
	for i := range gis {
		if gis[i].shim >= 0 {
			gis[i].shim = tops[key(&gis[i])] - gis[i].shim
		}
	}
}

// gridItemHeight is the content height item it is given before its row
// is known: its height if definite, else from its content.
func (e *engine) gridItemHeight(it *flexItem, is *style.Style) float32 {
	if it.kind == flexText {
		return style.Auto
	}
	return e.specHeight(is)
}

// sizeAxis runs the track sizing algorithm (CSS Grid 12.3) on axis a.
func (e *engine) sizeAxis(g *gridBox, a int) {
	t0, n := g.t0[a], g.n[a]
	avail := g.avail[a]
	mode := g.mode
	tr := func(t int) *gridTrack { return e.gtracks.At(t0 + t) }
	for t := range n {
		k := tr(t)
		if k.collapsed {
			continue
		}
		k.base, k.limit, k.rem = 0, posInf, 0
		if k.minK == style.TrackLength {
			k.base = k.minV
		}
		if k.maxK == style.TrackLength {
			k.limit = k.maxV
		}
		k.limit = max(k.limit, k.base)
	}
	s0 := e.gsubs.Len()
	e.collectSubs(g, a)
	g.subs = [2]int{s0, e.gsubs.Len()}
	defer e.gsubs.Truncate(s0)
	nItems := e.fitems.Len() - g.f.b0 + g.subs[1] - g.subs[0]
	flexIn := func(sp [2]int32) bool {
		for t := sp[0]; t < sp[1]; t++ {
			if tr(int(t)).maxK == style.TrackFr {
				return true
			}
		}
		return false
	}
	// Items in one track size it; then spanning items, by span.
	maxSpan := int32(1)
	for i := range nItems {
		sp, ok := e.sizingSpan(g, a, i)
		if !ok {
			continue
		}
		maxSpan = max(maxSpan, sp[1]-sp[0])
		if sp[1]-sp[0] != 1 || flexIn(sp) {
			continue
		}
		mn, mx, minimum := e.sizingContribution(g, a, i)
		k := tr(int(sp[0]))
		if k.collapsed {
			continue
		}
		switch k.minK {
		case style.TrackMinContent:
			k.base = max(k.base, mn)
		case style.TrackMaxContent:
			k.base = max(k.base, mx)
		case style.TrackAuto:
			switch mode {
			case gridMinContent:
				k.base = max(k.base, mn)
			case gridMaxContent:
				k.base = max(k.base, mx)
			default:
				k.base = max(k.base, minimum)
			}
		}
		grow := func(v float32) {
			if k.limit == posInf || k.limit < v {
				if k.limit == posInf {
					k.limit = v
				} else {
					k.limit = max(k.limit, v)
				}
			}
		}
		switch k.maxK {
		case style.TrackMinContent:
			grow(mn)
		case style.TrackMaxContent, style.TrackAuto:
			grow(mx)
		case style.TrackFit:
			grow(min(mx, max(mn, k.maxV)))
		}
	}
	for t := range n {
		k := tr(t)
		if k.maxK != style.TrackLength && k.limit != posInf {
			k.limit = max(k.limit, k.base)
		}
	}
	for span := int32(2); span <= maxSpan; span++ {
		for i := range nItems {
			sp, ok := e.sizingSpan(g, a, i)
			if !ok || sp[1]-sp[0] != span || flexIn(sp) {
				continue
			}
			mn, mx, minimum := e.sizingContribution(g, a, i)
			want := minimum
			switch mode {
			case gridMinContent:
				want = mn
			case gridMaxContent:
				want = mx
			}
			e.gridDistribute(g, a, sp, want, false)
			e.gridDistribute(g, a, sp, mx, true)
		}
	}
	// Items in flexible tracks grow those by their flex factors.
	for i := range nItems {
		sp, ok := e.sizingSpan(g, a, i)
		if !ok || !flexIn(sp) {
			continue
		}
		_, mx, minimum := e.sizingContribution(g, a, i)
		want := minimum
		if mode == gridMaxContent {
			want = mx
		}
		var have, factors float32
		for t := sp[0]; t < sp[1]; t++ {
			k := tr(int(t))
			have += k.base
			if t+1 < sp[1] {
				have += e.itemGap(g, a, int(t))
			}
			if k.maxK == style.TrackFr {
				factors += k.maxV
			}
		}
		if extra := want - have; extra > 0 {
			for t := sp[0]; t < sp[1]; t++ {
				k := tr(int(t))
				if k.maxK != style.TrackFr || k.minK == style.TrackLength {
					continue
				}
				if factors > 0 {
					k.base += extra * k.maxV / factors
				} else {
					k.base += extra / float32(sp[1]-sp[0])
				}
			}
		}
	}
	for t := range n {
		k := tr(t)
		if k.limit == posInf {
			k.limit = k.base
		}
		k.limit = max(k.limit, k.base)
	}
	// Maximize: grow the tracks to their limits into the free space, all
	// of it when the space is indefinite, as Chrome takes it.
	switch {
	case avail == style.Auto && mode != gridMinContent:
		for t := range n {
			k := tr(t)
			k.base = k.limit
		}
	case avail != style.Auto:
		for range 8 {
			free := avail - e.trackSum(g, a)
			open := 0
			for t := range n {
				if k := tr(t); !k.collapsed && k.base < k.limit {
					open++
				}
			}
			if free <= 0.01 || open == 0 {
				break
			}
			share := free / float32(open)
			for t := range n {
				if k := tr(t); !k.collapsed && k.base < k.limit {
					k.base = min(k.base+share, k.limit)
				}
			}
		}
	}
	e.expandFlexible(g, a, avail, mode)
	// Stretch auto tracks into what is left.
	content := g.f.x.Justify
	if a == 1 {
		content = g.f.x.AlignContent
	}
	if avail != style.Auto && (content == style.BoxNormal || content == style.BoxStretch) {
		if free := avail - e.trackSum(g, a); free > 0.01 {
			grows := func(t int) bool { k := tr(t); return k.maxK == style.TrackAuto && !k.collapsed }
			autos := 0
			for t := range n {
				if grows(t) {
					autos++
				}
			}
			// Blink sizes runs of tracks as sets: one per track of the
			// template, its repeat() one, and one per run of the others,
			// split where an item starts or ends. Each set takes the
			// LayoutUnits left over the tracks left, truncated, and its
			// tracks equal shares of its size, truncated.
			startV := pagemem.MakeVec[bool](e.scratch, n+1)
			starts := startV.Slice()
			for i := range e.fitems.Len() - g.f.b0 {
				gi := e.gitems.At(g.g0 + i)
				sp := gi.span[a]
				from, to := min(max(sp[0], 0), int32(n)), min(max(sp[1], 0), int32(n))
				starts[from], starts[to] = true, true
				if gi.sub&(1<<a) != 0 {
					// A subgrid's items, at any of its lines, split them too.
					for t := from; t < to; t++ {
						starts[t] = true
					}
				}
			}
			for t := range n {
				if g.sub.on[a] || g.setStart(a, int32(t)-g.off[a]) {
					starts[t] = true
				}
			}
			left := int64(luTrunc(free))
			for t := 0; t < n; {
				if !grows(t) {
					t++
					continue
				}
				u := t + 1
				for u < n && !starts[u] && grows(u) {
					u++
				}
				k := int64(u - t)
				share := left * k / int64(autos)
				left, autos = left-share, autos-int(k)
				var sum float32
				for v := t; v < u; v++ {
					sum += tr(v).base
				}
				total := int64(luTrunc(sum)) + share
				each := float32(total/k) / 64
				for ; t < u; t++ {
					tr(t).base = each
				}
				last := tr(u - 1)
				last.rem = float32(total%k) / 64
				last.base += last.rem
			}
		}
	}
}

// gridDistribute grows the base sizes (or, with limits, the growth limits,
// an infinite one as its base size) of the intrinsically sized tracks span
// sp of axis a covers so they add up to want.
func (e *engine) gridDistribute(g *gridBox, a int, sp [2]int32, want float32, limits bool) {
	tr := func(t int32) *gridTrack { return e.gtracks.At(g.t0[a] + int(t)) }
	var have float32
	count := 0
	for t := sp[0]; t < sp[1]; t++ {
		k := tr(t)
		v := k.base
		if limits && k.limit != posInf {
			v = k.limit
		}
		have += v
		if t+1 < sp[1] {
			have += e.itemGap(g, a, int(t))
		}
		kind := k.minK
		if limits {
			kind = k.maxK
		}
		if kind != style.TrackLength && kind != style.TrackFr && !k.collapsed {
			count++
		}
	}
	extra := want - have
	if extra <= 0 || count == 0 {
		return
	}
	// Each track takes the LayoutUnits left over the tracks left,
	// truncated, as Blink shares them.
	left := luTrunc(extra)
	for t := sp[0]; t < sp[1]; t++ {
		k := tr(t)
		kind := k.minK
		if limits {
			kind = k.maxK
		}
		if kind == style.TrackLength || kind == style.TrackFr || k.collapsed {
			continue
		}
		share := left / int32(count)
		left, count = left-share, count-1
		if limits {
			// An infinite growth limit grows from the base size.
			if k.limit == posInf {
				k.limit = k.base
			}
			k.limit += float32(share) / 64
			if k.maxK == style.TrackFit {
				k.limit = min(k.limit, max(k.maxV, k.base))
			}
		} else {
			k.base += float32(share) / 64
			k.limit = max(k.limit, k.base)
		}
	}
}

// expandFlexible sizes axis a's flexible tracks (CSS Grid 12.7).
func (e *engine) expandFlexible(g *gridBox, a int, avail float32, mode int) {
	t0, n := g.t0[a], g.n[a]
	tr := func(t int) *gridTrack { return e.gtracks.At(t0 + t) }
	any := false
	for t := range n {
		if tr(t).maxK == style.TrackFr && !tr(t).collapsed {
			any = true
		}
	}
	if !any || mode == gridMinContent {
		return
	}
	var fr float32
	if avail != style.Auto {
		var gaps float32
		for t := range n {
			gaps += e.itemGap(g, a, t)
		}
		// Tracks whose base exceeds their share are treated as inflexible.
		var exclude [style.MaxGridTracks]bool
		for range n + 1 {
			left := avail - gaps
			var factors float32
			for t := range n {
				k := tr(t)
				if k.maxK == style.TrackFr && !exclude[t] && !k.collapsed {
					factors += k.maxV
				} else {
					left -= k.base
				}
			}
			fr = max(left, 0) / max(factors, 1)
			changed := false
			for t := range n {
				k := tr(t)
				if k.maxK == style.TrackFr && !exclude[t] && !k.collapsed && k.base > fr*k.maxV {
					exclude[t], changed = true, true
				}
			}
			if !changed {
				break
			}
		}
	} else {
		for t := range n {
			k := tr(t)
			if k.maxK != style.TrackFr || k.collapsed {
				continue
			}
			if k.maxV > 1 {
				fr = max(fr, k.base/k.maxV)
			} else {
				fr = max(fr, k.base)
			}
		}
		nItems := e.fitems.Len() - g.f.b0 + g.subs[1] - g.subs[0]
		for i := range nItems {
			sp, ok := e.sizingSpan(g, a, i)
			if !ok {
				continue
			}
			var factors, fixed float32
			for t := sp[0]; t < sp[1]; t++ {
				k := tr(int(t))
				if k.maxK == style.TrackFr {
					factors += k.maxV
				} else {
					fixed += k.base
				}
				if t+1 < sp[1] {
					fixed += e.itemGap(g, a, int(t))
				}
			}
			if factors == 0 {
				continue
			}
			_, mx, _ := e.sizingContribution(g, a, i)
			fr = max(fr, (mx-fixed)/max(factors, 1))
		}
	}
	// Blink sizes each in 64ths of a pixel, cut down, and carries what it
	// cut to the next, in single precision.
	var carry float32
	for t := range n {
		k := tr(t)
		if k.maxK == style.TrackFr && !k.collapsed {
			share := mul(fr*64, k.maxV) + carry
			if units := float32(int32(share + 0x1p-23)); units/64 >= k.base {
				k.base, carry = units/64, max(share-units, 0)
			}
			k.limit = max(k.limit, k.base)
		}
	}
}

// alignTracks places axis a's tracks in a content box size long by
// justify-content or align-content.
func (e *engine) alignTracks(g *gridBox, a int, size float32) {
	content := g.f.x.Justify
	if a == 1 {
		content = g.f.x.AlignContent
	} else if content == style.BoxRight && g.f.s.RTL() {
		// Columns are placed from the left and mirrored in right-to-left
		// text, where right is their start.
		content = style.BoxStart
	}
	n := g.n[a]
	free := size - e.trackSum(g, a)
	off, between := float32(0), float32(0)
	if free > 0 && n > 0 {
		switch content {
		case style.BoxCenter:
			off = free / 2
		case style.BoxEnd, style.BoxFlexEnd, style.BoxRight:
			off = free
		case style.BoxSpaceBetween:
			if n > 1 {
				between = free / float32(n-1)
			}
		case style.BoxSpaceAround:
			between = free / float32(n)
			off = between / 2
		case style.BoxSpaceEvenly:
			between = free / float32(n+1)
			off = between
		}
	} else if free < 0 && content == style.BoxCenter {
		off = free / 2
	}
	pos := off
	for t := range n {
		k := e.gtracks.At(g.t0[a] + t)
		k.pos = pos
		pos += k.base + e.itemGap(g, a, t)
		if !k.collapsed {
			pos += between
		}
	}
}

// gridSelf is item it's justify-self or align-self, falling back to the
// container's justify-items or align-items, which an anonymous item, of
// text, takes.
func (e *engine) gridSelf(g *gridBox, it *flexItem, a int) style.BoxAlign {
	v, items := style.BoxNormal, g.f.x.JustifyItems
	if a == 1 {
		items = g.f.x.AlignItems
	}
	if it.kind != flexText {
		x := e.styleOf(it.node).X(e.mem)
		v = x.JustifySelf
		if a == 1 {
			v = x.AlignSelf
		}
	}
	if v == style.BoxNormal {
		v = items
	}
	return v
}

// gridAlign is how item it aligns in axis a, with normal resolved.
func (e *engine) gridAlign(g *gridBox, it *flexItem, a int) style.BoxAlign {
	v := e.gridSelf(g, it, a)
	switch {
	case v == style.BoxLastBaseline && a == 0:
		v = style.BoxEnd
	case v == style.BoxBaseline && a == 0:
		v = style.BoxStart
	}
	// normal sizes a replaced item, or one with a preferred aspect ratio in
	// the block axis, as a block-level box: from its ratio, not stretched.
	if v == style.BoxNormal {
		v = style.BoxStretch
		if it.kind == flexReplaced {
			v = style.BoxStart
		} else if r, _ := e.ratio(e.itemStyle(it)); r > 0 && a == 1 {
			v = style.BoxStart
		}
	}
	return v
}

// gridRatioHeight is the definite content height item i, of preferred aspect
// ratio, has before the rows are sized: its height, or the fixed rows it
// stretches across; style.Auto if neither.
func (e *engine) gridRatioHeight(g *gridBox, i int, it *flexItem, is *style.Style) float32 {
	if h := e.specHeight(is); h != style.Auto {
		return clampHeight(is, h)
	}
	if e.gridAlign(g, it, 1) != style.BoxStretch || it.auto&(autoCross0|autoCross1) != 0 {
		return style.Auto
	}
	sp := e.gitems.At(g.g0 + i).span[1]
	var sum float32
	for t := sp[0]; t < sp[1]; t++ {
		k := e.gtracks.At(g.t0[1] + int(t))
		if k.minK != style.TrackLength || k.maxK != style.TrackLength || k.minV != k.maxV {
			return style.Auto
		}
		sum += k.minV
		if t+1 < sp[1] {
			sum += e.itemGap(g, 1, int(t))
		}
	}
	return clampHeight(is, max(sum-it.cm0-it.cm1-it.cpb, 0))
}

// itemWidths sets each item's margins and content width in its column
// area.
func (e *engine) itemWidths(g *gridBox) {
	nItems := e.fitems.Len() - g.f.b0
	for i := range nItems {
		it := e.fitems.At(g.f.b0 + i)
		is := e.itemStyle(it)
		m := is.Margin
		it.mm0, it.mm1, it.cm0, it.cm1 = m[style.Left], m[style.Right], m[style.Top], m[style.Bottom]
		it.mpb, it.cpb = hExtra(is), vExtra(is)
		var auto uint8
		if is.Flags&style.AutoLeft != 0 {
			auto |= autoMain0
		}
		if is.Flags&style.AutoRight != 0 {
			auto |= autoMain1
		}
		if is.Flags&style.AutoMarginTop != 0 {
			auto |= autoCross0
		}
		if is.Flags&style.AutoMarginBottom != 0 {
			auto |= autoCross1
		}
		it.auto = auto
		area := e.areaSize(g, 0, i)
		avail := max(area-it.mm0-it.mm1-it.mpb, 0)
		if e.gitems.At(g.g0+i).sub&1 != 0 {
			// A subgrid is stretched in its subgridded axes.
			it.auto &^= autoMain0 | autoMain1
			it.main = avail
			continue
		}
		cw := float32(style.Auto)
		if it.kind != flexText {
			cw = specWidth(is, area)
		}
		if cw == style.Auto && it.kind != flexText && it.kind != flexReplaced && e.gridSelf(g, it, 0) != style.BoxStretch {
			if r, _ := e.ratio(is); r > 0 {
				cw = e.ratioAutoWidth(it.node, is, e.gridRatioHeight(g, i, it, is))
			}
		}
		switch {
		case cw != style.Auto:
		case it.kind == flexReplaced:
			cw, _ = e.replacedSize(it.node, is, area)
			if e.gridAlign(g, it, 0) == style.BoxStretch && auto&(autoMain0|autoMain1) == 0 {
				cw = avail
			}
		case e.gridAlign(g, it, 0) == style.BoxStretch && auto&(autoMain0|autoMain1) == 0 && is.Flags&style.FitContent == 0:
			cw = avail
		default:
			mn, mx := e.itemSizes(&g.f, it, is)
			it = e.fitems.At(g.f.b0 + i)
			cw = e.fitWidth(is, mn, mx, avail)
		}
		if it.kind != flexText {
			mn, mx := minMaxWidth(is, area)
			cw = clampTo(cw, mn, mx)
		}
		it.main = cw
	}
}

// gridPlaceItems lays each item out in its area, the content box at (x,
// y), and gives absolutely positioned children their static positions. It
// returns the container's first baseline.
func (e *engine) gridPlaceItems(g *gridBox, x, y float32) (base float32, hasBase bool) {
	d := e.doc
	nItems := e.fitems.Len() - g.f.b0
	cbh := e.cbh
	defer func() { e.cbh = cbh }()
	baseRow, baseAligned := int32(1<<30), false
	c, idx := d.FirstChild(g.f.n), int32(0)
	for i := range nItems {
		it := *e.fitems.At(g.f.b0 + i)
		if !e.dry {
			for ; c != 0 && idx < it.idx; c, idx = d.Next(c), idx+1 {
				e.gridAbs(g, c, x, y)
			}
		}
		gi := *e.gitems.At(g.g0 + i)
		ax := e.gtracks.At(g.t0[0] + int(gi.span[0][0])).pos
		ay := e.gtracks.At(g.t0[1] + int(gi.span[1][0])).pos
		aw, ah := e.areaSize(g, 0, i), e.areaSize(g, 1, i)
		alignX := e.gridAlign(g, &it, 0)
		if g.f.s.RTL() {
			ax = g.f.w - ax - aw
			switch alignX {
			case style.BoxStart, style.BoxFlexStart:
				alignX = style.BoxEnd
			case style.BoxEnd, style.BoxFlexEnd:
				alignX = style.BoxStart
			}
		}
		is := e.itemStyle(&it)
		e.cbh = ah
		ch := float32(style.Auto)
		if it.kind != flexText {
			ch = e.specHeight(is)
		}
		alignY := e.gridAlign(g, &it, 1)
		if gi.sub&2 != 0 {
			alignY, it.auto = style.BoxStretch, it.auto&^(autoCross0|autoCross1)
			ch = max(ah-it.cm0-it.cm1-it.cpb, 0)
		} else if ch == style.Auto && alignY == style.BoxStretch && it.auto&(autoCross0|autoCross1) == 0 && !e.fitHeight(is) {
			ch = clampHeight(is, max(ah-it.cm0-it.cm1-it.cpb, 0))
		}
		sub := e.subOf(g, i)
		e.sub = sub
		bh, _, asc, has := e.measureItem(&g.f, g.f.b0+i, it.main, ch)
		e.sub = subgrid{}
		bw := it.main + it.mpb
		ix := ax + place(it.auto&autoMain0 != 0, it.auto&autoMain1 != 0, alignX, aw, bw, it.mm0, it.mm1)
		iy := ay + place(it.auto&autoCross0 != 0, it.auto&autoCross1 != 0, alignY, ah, bh, it.cm0, it.cm1)
		aligned := gi.shim >= 0 && !gi.last
		switch {
		case aligned:
			iy += gi.shim
		case gi.shim >= 0:
			iy = ay + place(false, false, style.BoxEnd, ah, bh, it.cm0, it.cm1) - gi.shim
		}
		if !e.dry {
			e.sub = sub
			if ch == style.Auto && e.heightOf(is) == style.Auto {
				e.layoutItem(&g.f, g.f.b0+i, x+ix, y+iy, it.main, style.Auto)
			} else {
				e.layoutItem(&g.f, g.f.b0+i, x+ix, y+iy, it.main, ch)
			}
			e.sub = subgrid{}
		}
		// The first row's baseline-aligned items give the container's
		// baseline, or else its first item.
		if gi.span[1][0] < baseRow || gi.span[1][0] == baseRow && aligned && !baseAligned {
			baseRow, baseAligned = gi.span[1][0], aligned
			base = y + iy + bh
			if has {
				base = y + iy + asc
			}
			hasBase = true
		}
	}
	if !e.dry {
		for ; c != 0; c = d.Next(c) {
			e.gridAbs(g, c, x, y)
		}
	}
	return base, hasBase
}

// place is the offset of a box size long, with margins m0 and m1 (auto if
// a0, a1), aligned by v in an area long. Blink halves the space left in
// LayoutUnits, cutting toward zero.
func place(a0, a1 bool, v style.BoxAlign, area, size, m0, m1 float32) float32 {
	free := area - size - m0 - m1
	half := func(f float32) float32 { return float32(luTrunc(f)/2) / 64 }
	switch {
	case a0 && a1:
		return m0 + half(max(free, 0))
	case a0:
		return m0 + max(free, 0)
	case a1:
		return m0
	}
	switch v {
	case style.BoxCenter:
		return m0 + half(free)
	case style.BoxEnd, style.BoxFlexEnd, style.BoxRight:
		return m0 + free
	}
	return m0
}

// gridAbs gives absolutely positioned child c of a grid container its
// static position, the content box's corner at (x, y).
func (e *engine) gridAbs(g *gridBox, c dom.Ref, x, y float32) {
	if !e.flexItemBox(&g.f, c) || !e.outOfFlow(e.styleOf(c)) {
		return
	}
	if g.f.s.RTL() {
		x += g.f.w
	}
	e.staticPos(c, x, y, e.parentRTL(c))
}

// gridSized caches a grid container's intrinsic widths, which do not
// depend on where it is.
type gridSized struct {
	node   dom.Ref
	mn, mx float32
}

// gridSizes is grid container n's min-content and max-content content
// width: its columns sized for each.
func (e *engine) gridSizes(n dom.Ref) (mn, mx float32) {
	e.gridInit()
	if e.gsizes.Len() == 0 {
		e.gsizes = pagemem.MakeVec[gridSized](e.scratch, 1<<bits.Len(uint(max(256, min(1<<14, e.doc.Nodes))-1)))
	}
	c := e.gsizes.At(int(uint64(n) * 0x9e3779b97f4a7c15 >> (65 - bits.Len(uint(e.gsizes.Len())))))
	if c.node == n {
		return c.mn, c.mx
	}
	defer func() { *c = gridSized{node: n, mn: mn, mx: mx} }()
	s := e.styleOf(n)
	cbh := e.cbh
	e.cbh = style.Auto
	defer func() { e.cbh = cbh }()
	for _, mode := range [2]int{gridMinContent, gridMaxContent} {
		g := gridBox{f: flexBox{n: n, s: s, x: s.X(e.mem), row: true, w: 0, b0: e.fitems.Len(), l0: e.flines.Len()},
			g0: e.gitems.Len(), avail: [2]float32{style.Auto, style.Auto}, mode: mode}
		e.gridSetup(&g)
		e.sizeAxis(&g, 0)
		w := e.trackSum(&g, 0)
		e.gridFree(&g)
		if mode == gridMinContent {
			mn = w
		} else {
			mx = w
		}
	}
	return mn, max(mx, mn)
}
