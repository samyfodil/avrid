package layout

import (
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Redraw draws inline SVG root n again, as its elements' styles are now,
// into the commands it was drawn as, from where it was laid out, after
// Restore; it reports false if that draws other commands, groups or runs
// or keeps other masks for retile, so that the page must be laid out
// again. Ordering then fills the masks it kept again where the SVG was
// placed.
func (f *Flow) Redraw(n dom.Ref) bool {
	ps := f.e.snapPens.Slice()
	at := those(f.svgAt, n, func(i int32) dom.Ref { return ps[i].svg.n })
	if len(at) != 1 || !ps[at[0]].clip {
		return false
	}
	p := ps[at[0]]
	d := &p.svg
	c0, c1 := int(p.c0), int(p.c1)
	was := slices.Clone(f.l.Cmds.Slice()[c0:c1])
	groups := slices.Clone(f.e.groups.Slice()[d.g0:d.g1])
	// A copy, so that what drawing grows does not outlive Restore. It
	// draws over the commands and groups it drew, at their indices.
	e := f.e
	l := f.l
	l.Cmds.Truncate(c0)
	e.groups.Truncate(int(d.g0))
	l.clip, l.key = d.clip, d.key
	l.runs = pagemem.NewVec[run](e.scratch, int(d.k1-d.k0)+1)
	l.runs.Push(d.run)
	l.clipCmd = pagemem.NewVec[uint32](e.scratch, 4)
	e.list, e.xformRec, e.xformN, e.xformP, e.xformS = &l, d.xf, d.xn, d.xp, nil
	if e.xformRec != 0 {
		e.xformS = e.styleOf(e.xformN)
	}
	r0 := e.svgRefills.Len()
	// Its runs of bands, apart from those kept, which share its memory.
	e.svgBandRuns = pagemem.NewVec[bandRun](e.scratch, 4)
	e.svgRoot = n
	e.svg(n, d.at[0], d.at[1], p.w, p.h, false)
	e.releaseRaster()
	if l.Cmds.Len() != c1 || e.groups.Len() != int(d.g1) || l.runs.Len() != int(d.k1-d.k0)+1 ||
		e.svgRefills.Len()-r0 != int(d.r1-d.r0) || !slices.Equal(e.groups.Slice()[d.g0:d.g1], groups) {
		return false
	}
	same := func(a, b bandRun) bool { return a.lo == b.lo && a.hi == b.hi && a.raw == b.raw }
	bands := f.e.bandRunsIn(uint32(c0), uint32(c1))
	if !slices.EqualFunc(e.svgBandRuns.Slice(), bands, same) {
		return false
	}
	// A run it began as it ended is the next box's, which may key it.
	kept := f.l.runs.Slice()[d.k0-1 : d.k1]
	for i, r := range l.runs.Slice() {
		if k := kept[i]; r.start != k.start || r.key != k.key && r.start != uint32(c1) {
			return false
		}
	}
	now := l.Cmds.Slice()[c0:c1]
	dx, dy := was[0].X-now[0].X, was[0].Y-now[0].Y
	for k := range now {
		a, o := &now[k], &was[k]
		a.X, a.Y = a.X+dx, a.Y+dy
		if a.Kind != o.Kind || a.Clip != o.Clip || a.Kind == cmdClip && *a != *o {
			return false
		}
	}
	copy(f.l.Cmds.Slice()[c0:c1], now)
	copy(bands, e.svgBandRuns.Slice())
	// Its records go where those it drew again were.
	for i := range bands {
		if bands[i].rec != 0 {
			bands[i].rec += int32(d.r0) - int32(r0)
		}
	}
	copy(f.e.svgRefills.Slice()[d.r0:d.r1], e.svgRefills.Slice()[r0:])
	return true
}

// DrawnBy reports whether element m, if found by id, was found only to
// draw inline SVG root n.
func (f *Flow) DrawnBy(m, n dom.Ref) bool {
	us := f.e.svgUses.Slice()
	for _, i := range those(f.useAt, m, func(i int32) dom.Ref { return us[i][0] }) {
		if us[i][1] != n {
			return false
		}
	}
	return true
}
