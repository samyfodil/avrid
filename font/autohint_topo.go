package font

import "math"

// Segment and edge flags, as skrifa's TopoFlags.
const (
	ahRound   = 1
	ahSerif   = 2
	ahDone    = 4
	ahNeutral = 8
)

const (
	ahMaxScore = 32000
	ahMinScore = -32000
)

// Indices are -1 where skrifa has None.
type ahSegment struct {
	flags              uint8
	dir                int8
	pos, delta         int16
	minCoord, maxCoord int16
	height             int16
	score, len         int32
	link, serif        int32
	first, last        uint16
	edge, edgeNext     int32
}

type ahEdge struct {
	fpos        int16
	opos, pos   int32
	flags       uint8
	dir         int8
	blue        ahScaledWidth
	hasBlue     bool
	link, serif int32
	scale       int32
	first, last uint16
}

type ahAxis struct {
	dim      int
	majorDir int8
	segments []ahSegment
	edges    []ahEdge
}

func (a *ahAxis) reset(dim, orientation int) {
	a.dim = dim
	switch {
	case dim == ahDimH && orientation == ahOrientCW:
		a.majorDir = ahDirDown
	case dim == ahDimV && orientation == ahOrientCW:
		a.majorDir = ahDirRight
	case dim == ahDimH:
		a.majorDir = ahDirUp
	default:
		a.majorDir = ahDirLeft
	}
	a.segments, a.edges = a.segments[:0], a.edges[:0]
}

func (a *ahAxis) insertEdge(e ahEdge, topToBottom bool) {
	a.edges = append(a.edges, e)
	edges := a.edges
	if len(edges) == 1 {
		return
	}
	ix := len(edges) - 1
	for ix > 0 {
		prev := edges[ix-1].fpos
		if topToBottom && prev > e.fpos || !topToBottom && prev < e.fpos {
			break
		}
		if prev == e.fpos && e.dir == a.majorDir {
			break
		}
		edges[ix] = edges[ix-1]
		ix--
	}
	edges[ix] = e
}

func (a *ahAxis) appendSegmentToEdge(si, ei int) {
	e := &a.edges[ei]
	first, last := e.first, e.last
	e.last = uint16(si)
	a.segments[si].edgeNext = int32(first)
	a.segments[last].edgeNext = int32(si)
}

func (a *ahAxis) computeSegments(o *ahOutline) bool {
	if a.dim == ahDimH {
		for i := range o.points {
			p := &o.points[i]
			p.u, p.v = p.fx, p.fy
		}
	} else {
		for i := range o.points {
			p := &o.points[i]
			p.u, p.v = p.fy, p.fx
		}
	}
	if !a.buildSegments(o) {
		return false
	}
	a.adjustSegmentHeights(o)
	return true
}

type ahSegState struct {
	minPos, maxPos         int32
	minCoord, maxCoord     int32
	minFlags, maxFlags     uint8
	minOnCoord, maxOnCoord int32
}

func (s *ahSegState) apply(seg *ahSegment, flatThreshold int32) {
	seg.pos = int16((s.minPos + s.maxPos) >> 1)
	seg.delta = int16((s.maxPos - s.minPos) >> 1)
	if (s.minFlags&ahOnCurve == 0 || s.maxFlags&ahOnCurve == 0) && s.maxOnCoord-s.minOnCoord < flatThreshold {
		seg.flags |= ahRound
	}
	seg.minCoord = int16(s.minCoord)
	seg.maxCoord = int16(s.maxCoord)
	seg.height = int16(s.maxCoord - s.minCoord)
}

func (a *ahAxis) buildSegments(o *ahOutline) bool {
	flatThreshold := o.upem / 14
	a.segments = a.segments[:0]
	major := ahNormalize(a.majorDir)
	segDir := major
	pts := o.points
	for _, c := range o.contours {
		single := c.first == c.last
		pi := int(c.first)
		last := c.prev(pi)
		state := ahSegState{ahMaxScore, ahMinScore, ahMaxScore, ahMinScore, 0, 0, ahMaxScore, ahMinScore}
		prevState := state
		prevSeg := -1
		segIx := 0
		if ahSameAxis(pts[pi].outDir, major) && ahSameAxis(pts[last].outDir, major) {
			last = pi
			for {
				pi = c.prev(pi)
				if !ahSameAxis(pts[pi].outDir, major) {
					pi = c.next(pi)
					break
				}
				if pi == last {
					break
				}
			}
		}
		last = pi
		onEdge, passed := false, false
		for {
			if onEdge {
				p := pts[pi]
				state.minPos = min(state.minPos, p.u)
				state.maxPos = max(state.maxPos, p.u)
				if p.v < state.minCoord {
					state.minCoord, state.minFlags = p.v, p.flags
				}
				if p.v > state.maxCoord {
					state.maxCoord, state.maxFlags = p.v, p.flags
				}
				if p.flags&ahOnCurve != 0 {
					state.minOnCoord = min(state.minOnCoord, p.v)
					state.maxOnCoord = max(state.maxOnCoord, p.v)
				}
				if p.outDir != segDir || pi == last {
					if prevSeg >= 0 && a.segments[segIx].first != a.segments[prevSeg].last {
						prevSeg = -1
					}
					if prevSeg >= 0 {
						ps := &a.segments[prevSeg]
						if pts[ps.last].inDir == p.inDir {
							state.minPos = min(prevState.minPos, state.minPos)
							state.maxPos = max(prevState.maxPos, state.maxPos)
							if prevState.minCoord < state.minCoord {
								state.minCoord, state.minFlags = prevState.minCoord, prevState.minFlags
							}
							if prevState.maxCoord > state.maxCoord {
								state.maxCoord, state.maxFlags = prevState.maxCoord, prevState.maxFlags
							}
							state.minOnCoord = min(prevState.minOnCoord, state.minOnCoord)
							state.maxOnCoord = max(prevState.maxOnCoord, state.maxOnCoord)
							ps.last = uint16(pi)
							state.apply(ps, flatThreshold)
						} else if ahAbsI(prevState.maxCoord-prevState.minCoord) > ahAbsI(state.maxCoord-state.minCoord) {
							prevState.minPos = min(prevState.minPos, state.minPos)
							prevState.maxPos = max(prevState.maxPos, state.maxPos)
							ps.last = uint16(pi)
							ps.pos = int16((prevState.minPos + prevState.maxPos) >> 1)
							ps.delta = int16((prevState.maxPos - prevState.minPos) >> 1)
						} else {
							state.minPos = min(state.minPos, prevState.minPos)
							state.maxPos = max(state.maxPos, prevState.maxPos)
							seg := a.segments[segIx]
							seg.last = uint16(pi)
							state.apply(&seg, flatThreshold)
							a.segments[prevSeg] = seg
							prevState = state
						}
						a.segments = a.segments[:len(a.segments)-1]
					} else {
						seg := &a.segments[segIx]
						seg.last = uint16(pi)
						state.apply(seg, flatThreshold)
						prevSeg = segIx
						prevState = state
					}
					onEdge = false
				}
			}
			if pi == last {
				if passed {
					break
				}
				passed = true
			}
			p := pts[pi]
			if !onEdge && (ahSameAxis(p.outDir, major) || single) {
				if len(a.segments) > 1000 {
					a.segments = a.segments[:0]
					return false
				}
				segIx = len(a.segments)
				segDir = p.outDir
				seg := ahSegment{dir: segDir, first: uint16(pi), last: uint16(pi), score: ahMaxScore, link: -1, serif: -1, edge: -1, edgeNext: -1}
				state.minPos, state.maxPos = p.u, p.u
				state.minCoord, state.maxCoord = p.v, p.v
				state.minFlags, state.maxFlags = p.flags, p.flags
				if p.flags&ahOnCurve == 0 {
					state.minOnCoord, state.maxOnCoord = ahMaxScore, ahMinScore
				} else {
					state.minOnCoord, state.maxOnCoord = p.v, p.v
				}
				onEdge = true
				if single {
					seg.pos = int16(state.minPos)
					if p.flags&ahOnCurve == 0 {
						seg.flags |= ahRound
					}
					seg.minCoord = int16(p.v)
					seg.maxCoord = int16(p.v)
					seg.height = 0
					onEdge = false
				}
				a.segments = append(a.segments, seg)
			}
			pi = c.next(pi)
		}
	}
	return true
}

func (a *ahAxis) adjustSegmentHeights(o *ahOutline) {
	pts := o.points
	for i := range a.segments {
		s := &a.segments[i]
		first, last := &pts[s.first], &pts[s.last]
		prev, next := &pts[first.prevIx], &pts[last.nextIx]
		adj := func(v1, v2 int32) { s.height = int16(int32(s.height) + (v1-v2)>>1) }
		if first.v < last.v {
			if prev.v < first.v {
				adj(first.v, prev.v)
			}
			if next.v > last.v {
				adj(next.v, last.v)
			}
		} else {
			if prev.v > first.v {
				adj(prev.v, first.v)
			}
			if next.v < last.v {
				adj(last.v, next.v)
			}
		}
	}
}

func (a *ahAxis) linkSegments(o *ahOutline, scale int32, group int, maxWidth int32) {
	if group == ahGroupDefault {
		a.linkSegmentsDefault(o, maxWidth)
	} else {
		a.linkSegmentsCjk(o, scale)
	}
}

func (a *ahAxis) linkSegmentsDefault(o *ahOutline, maxWidth int32) {
	lenThreshold := max(ahDerived(o.upem, 8), 1)
	lenScore := ahDerived(o.upem, 6000)
	const distScore = 3000
	segs := a.segments
	for i1 := range segs {
		if segs[i1].dir != a.majorDir {
			continue
		}
		pos1 := int32(segs[i1].pos)
		for i2 := range segs {
			s1, s2 := segs[i1], segs[i2]
			pos2 := int32(s2.pos)
			if !ahOpposite(s1.dir, s2.dir) || pos2 <= pos1 {
				continue
			}
			lo := int32(max(s1.minCoord, s2.minCoord))
			hi := int32(min(s1.maxCoord, s2.maxCoord))
			l := hi - lo
			if l < lenThreshold {
				continue
			}
			dist := pos2 - pos1
			var demerit int32
			if maxWidth != 0 {
				delta := (dist<<10)/maxWidth - 1<<10
				switch {
				case delta > 10000:
					demerit = ahMaxScore
				case delta > 0:
					demerit = delta * delta / distScore
				}
			} else {
				demerit = dist
			}
			score := demerit + lenScore/l
			if score < s1.score {
				segs[i1].score = score
				segs[i1].link = int32(i2)
			}
			if score < s2.score {
				segs[i2].score = score
				segs[i2].link = int32(i1)
			}
		}
	}
	for i1 := range segs {
		i2 := segs[i1].link
		if i2 < 0 {
			continue
		}
		l2 := segs[i2].link
		if l2 != int32(i1) {
			segs[i1].link = -1
			segs[i1].serif = l2
		}
	}
}

func (a *ahAxis) linkSegmentsCjk(o *ahOutline, scale int32) {
	lenThreshold := ahDerived(o.upem, 8)
	distThreshold := ahFixedDiv(64*3, scale)
	segs := a.segments
	for i1 := range segs {
		if segs[i1].dir != a.majorDir {
			continue
		}
		pos1 := int32(segs[i1].pos)
		for i2 := range segs {
			s1, s2 := segs[i1], segs[i2]
			if i1 == i2 || !ahOpposite(s1.dir, s2.dir) {
				continue
			}
			dist := int32(s2.pos) - pos1
			if dist < 0 {
				continue
			}
			lo := int32(max(s1.minCoord, s2.minCoord))
			hi := int32(min(s1.maxCoord, s2.maxCoord))
			l := hi - lo
			if l < lenThreshold {
				continue
			}
			check := func(s *ahSegment) bool {
				return dist*8 < s.score*9 && (dist*8 < s.score*7 || s.len < l)
			}
			if check(&s1) {
				segs[i1].score, segs[i1].len, segs[i1].link = dist, l, int32(i2)
			}
			if check(&s2) {
				segs[i2].score, segs[i2].len, segs[i2].link = dist, l, int32(i1)
			}
		}
	}
	for i1 := range segs {
		s1 := segs[i1]
		if s1.score >= distThreshold || s1.link < 0 {
			continue
		}
		l1i := int(s1.link)
		l1 := segs[l1i]
		if l1.link != int32(i1) || l1.pos <= s1.pos {
			continue
		}
		for i2 := range segs {
			s2 := segs[i2]
			if s2.pos > s1.pos || i1 == i2 || s2.link < 0 {
				continue
			}
			l2 := segs[s2.link]
			if l2.link != int32(i2) || l2.pos < l1.pos {
				continue
			}
			if s1.pos == s2.pos && l1.pos == l2.pos {
				continue
			}
			if s2.score <= s1.score || s1.score*4 <= s2.score {
				continue
			}
			if s1.len >= s2.len*3 {
				l2i := s2.link
				for k := range segs {
					switch segs[k].link {
					case int32(i2):
						segs[k].link = -1
						segs[k].serif = int32(l1i)
					case l2i:
						segs[k].link = -1
						segs[k].serif = int32(i1)
					}
				}
			} else {
				segs[i1].link = -1
				segs[l1i].link = -1
				break
			}
		}
	}
	for i1 := range segs {
		s1 := segs[i1]
		if s1.link < 0 {
			continue
		}
		s2 := segs[s1.link]
		if s2.link != int32(i1) {
			segs[i1].link = -1
			if s2.score < distThreshold || s1.score < s2.score*4 {
				segs[i1].serif = s2.link
			}
		}
	}
}

func (a *ahAxis) computeEdges(m *ahScaledAxis, topToBottom bool, yScale int32, group int) {
	a.edges = a.edges[:0]
	scale := m.scale
	if a.dim == ahDimH || group != ahGroupDefault {
		topToBottom = false
	}
	var segLenThreshold int32
	if a.dim == ahDimH {
		segLenThreshold = ahFixedDiv(64, yScale)
	}
	segWidthThreshold := ahFixedDiv(32, scale)
	initial := m.edgeDistThreshold
	const edgeDistMax = 64 / 4
	var edt int32
	if group == ahGroupDefault {
		edt = ahFixedDiv(min(ahFixedMul(initial, scale), edgeDistMax), scale)
	} else if t := ahFixedMul(initial, scale); t > edgeDistMax {
		edt = ahFixedDiv(edgeDistMax, scale)
	} else {
		edt = initial
	}
	for si := range a.segments {
		seg := &a.segments[si]
		if group == ahGroupDefault {
			if int32(seg.height) < segLenThreshold || int32(seg.delta) > segWidthThreshold || seg.dir == ahDirNone {
				continue
			}
			if seg.serif >= 0 && 2*int32(seg.height) < 3*segLenThreshold {
				continue
			}
		}
		bestDist := int32(math.MaxInt32)
		best := -1
		for ei := range a.edges {
			e := &a.edges[ei]
			dist := ahAbsI(int32(seg.pos) - int32(e.fpos))
			if dist < edt && e.dir == seg.dir && dist < bestDist {
				if group == ahGroupDefault {
					best = ei
					break
				}
				if seg.link >= 0 && int(seg.link) < len(a.segments) {
					link := a.segments[seg.link]
					first := int(e.first)
					s1 := &a.segments[first]
					var dist2 int32
					for {
						if s1.link >= 0 && int(s1.link) < len(a.segments) {
							dist2 = ahAbsI(int32(link.pos) - int32(a.segments[s1.link].pos))
							if dist2 >= edt {
								break
							}
						}
						if s1.edgeNext == int32(first) {
							break
						}
						if s1.edgeNext >= 0 && int(s1.edgeNext) < len(a.segments) {
							s1 = &a.segments[s1.edgeNext]
						} else {
							break
						}
					}
					if dist2 >= edt {
						continue
					}
				}
				bestDist = dist
				best = ei
			}
		}
		if best >= 0 {
			a.appendSegmentToEdge(si, best)
		} else {
			opos := ahFixedMul(int32(seg.pos), scale)
			a.insertEdge(ahEdge{fpos: seg.pos, opos: opos, pos: opos, dir: seg.dir, first: uint16(si), last: uint16(si), link: -1, serif: -1}, topToBottom)
			a.segments[si].edgeNext = int32(si)
		}
	}
	if group == ahGroupDefault {
		for si := range a.segments {
			seg := &a.segments[si]
			if seg.dir != ahDirNone {
				continue
			}
			for ei := range a.edges {
				if ahAbsI(int32(seg.pos)-int32(a.edges[ei].fpos)) < edt {
					a.appendSegmentToEdge(si, ei)
					break
				}
			}
		}
	}
	a.linkSegmentsToEdges()
	a.computeEdgeProperties()
}

func (a *ahAxis) linkSegmentsToEdges() {
	segs := a.segments
	for ei := range a.edges {
		e := &a.edges[ei]
		ix, last := int(e.first), int(e.last)
		for {
			s := &segs[ix]
			s.edge = int32(ei)
			if ix == last {
				break
			}
			if s.edgeNext >= 0 {
				ix = int(s.edgeNext)
			} else {
				ix = last
			}
		}
	}
}

func (a *ahAxis) computeEdgeProperties() {
	edges, segs := a.edges, a.segments
	for ei := range edges {
		roundness, straightness := 0, 0
		si, lastSi := int(edges[ei].first), int(edges[ei].last)
		for {
			e := edges[ei]
			s := &segs[si]
			nextSi := s.edgeNext
			if s.flags&ahRound != 0 {
				roundness++
			} else {
				straightness++
			}
			isSerif := false
			if s.serif >= 0 {
				se := segs[s.serif].edge
				isSerif = se >= 0 && se != int32(ei)
			}
			if isSerif || s.link >= 0 && segs[s.link].edge >= 0 {
				e2, s2 := e.link, s.link
				if isSerif {
					e2, s2 = e.serif, s.serif
				}
				switch {
				case e2 >= 0 && s2 >= 0:
					edgeDelta := ahAbsI(int32(e.fpos) - int32(edges[e2].fpos))
					segDelta := ahAbsI(int32(s.pos) - int32(segs[s2].pos))
					if segDelta < edgeDelta {
						e2 = segs[s2].edge
					}
				case s2 >= 0:
					e2 = segs[s2].edge
				}
				if isSerif {
					edges[ei].serif = e2
					if e2 >= 0 {
						edges[e2].flags |= ahSerif
					}
				} else {
					edges[ei].link = e2
				}
			}
			if si == lastSi {
				break
			}
			if nextSi >= 0 {
				si = int(nextSi)
			} else {
				si = lastSi
			}
		}
		e := &edges[ei]
		e.flags = 0
		if roundness > 0 && roundness >= straightness {
			e.flags |= ahRound
		}
		if e.serif >= 0 && e.link >= 0 {
			e.serif = -1
		}
	}
}

func (a *ahAxis) computeBlueEdges(scale *ahScale, ublues []ahUnscaledBlue, blues []ahScaledBlue, group int) {
	if a.dim != ahDimV && group == ahGroupDefault {
		return
	}
	axisScale := scale.yScale
	if a.dim == ahDimH {
		axisScale = scale.xScale
	}
	initial := min(ahFixedMul(scale.upem/40, axisScale), 64/2)
	n := min(len(ublues), len(blues))
	for ei := range a.edges {
		e := &a.edges[ei]
		var best ahScaledWidth
		haveBest, bestNeutral := false, false
		bestDist := initial
		for bi := range n {
			ub, b := &ublues[bi], &blues[bi]
			if !b.active {
				continue
			}
			isTop := b.zones&(ahBlueTop|ahBlueSubTop) != 0
			isNeutral := b.zones&ahBlueNeutral != 0
			isMajor := e.dir == a.majorDir
			if isTop == isMajor && !isNeutral {
				continue
			}
			refPos, match := ub.position, b.position
			if group != ahGroupDefault && ahAbsI(int32(e.fpos)-ub.position) > ahAbsI(int32(e.fpos)-ub.overshoot) {
				refPos, match = ub.overshoot, b.overshoot
			}
			dist := ahFixedMul(ahAbsI(int32(e.fpos)-refPos), axisScale)
			if dist < bestDist {
				bestDist, best, haveBest, bestNeutral = dist, match, true, isNeutral
			}
			if group == ahGroupDefault && e.flags&ahRound != 0 && dist != 0 && !isNeutral {
				under := int32(e.fpos) < ub.position
				if isTop != under {
					d := ahFixedMul(ahAbsI(int32(e.fpos)-ub.overshoot), axisScale)
					if d < bestDist {
						bestDist, best, haveBest, bestNeutral = d, b.overshoot, true, isNeutral
					}
				}
			}
		}
		if haveBest {
			e.blue, e.hasBlue = best, true
			if bestNeutral {
				e.flags |= ahNeutral
			}
		}
	}
}
