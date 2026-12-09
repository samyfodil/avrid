package font

// Edge grid fitting and its application to the outline, as skrifa's
// autohint hint module does it.

func (a *ahAxis) hintEdges(m *ahScaledAxis, group int, scale *ahScale, topToBottom bool) {
	if a.dim != ahDimV {
		topToBottom = false
	}
	anchor := a.alignEdgesToBlues(m, group, scale)
	serifCount, anchor := a.alignStemEdges(m, group, scale, topToBottom, anchor)
	if a.dim == ahDimH && (len(a.edges) == 6 || len(a.edges) == 12) {
		ahHintLowercaseM(a.edges, group)
	}
	if serifCount > 0 || anchor < 0 {
		a.alignRemainingEdges(group, topToBottom, serifCount, anchor)
	}
}

func (a *ahAxis) alignEdgesToBlues(m *ahScaledAxis, group int, scale *ahScale) int {
	anchor := -1
	if group == ahGroupDefault && a.dim != ahDimV {
		return anchor
	}
	for ei := range a.edges {
		edges := a.edges
		e := &edges[ei]
		if e.flags&ahDone != 0 {
			continue
		}
		e2i := int(e.link)
		if e.hasBlue && e2i >= 0 && edges[e2i].hasBlue {
			skip := -1
			if edges[e2i].flags&ahNeutral != 0 {
				skip = e2i
			} else if e.flags&ahNeutral != 0 {
				skip = ei
			}
			if skip >= 0 {
				edges[skip].hasBlue = false
				edges[skip].blue = ahScaledWidth{}
				edges[skip].flags &^= ahNeutral
			}
		}
		var blue ahScaledWidth
		e1, e2 := -1, -1
		switch {
		case edges[ei].hasBlue:
			blue, e1, e2 = edges[ei].blue, ei, e2i
		case e2i >= 0 && edges[e2i].hasBlue:
			blue, e1, e2 = edges[e2i].blue, e2i, ei
		default:
			continue
		}
		if edges[e1].flags&ahDone != 0 {
			continue
		}
		edges[e1].pos = blue.fitted
		edges[e1].flags |= ahDone
		if e2 >= 0 && !edges[e2].hasBlue {
			edges[e2].flags |= ahDone
			a.alignLinkedEdge(m, group, scale, e1, e2)
		}
		if anchor < 0 {
			anchor = ei
		}
	}
	return anchor
}

func (a *ahAxis) alignStemEdges(m *ahScaledAxis, group int, scale *ahScale, topToBottom bool, anchor int) (int, int) {
	serifCount := 0
	lastStem := int32(0)
	haveLastStem := false
	var delta int32
	for ei := range a.edges {
		edges := a.edges
		e := edges[ei]
		if e.flags&ahDone != 0 {
			continue
		}
		if e.link < 0 {
			serifCount++
			continue
		}
		e2i := int(e.link)
		e2pos, e2blue := edges[e2i].pos, edges[e2i].hasBlue
		if group != ahGroupDefault && haveLastStem {
			if e.pos < lastStem+64 || e2pos < lastStem+64 {
				serifCount++
				continue
			}
		}
		if e2blue {
			a.alignLinkedEdge(m, group, scale, e2i, ei)
			edges[ei].flags |= ahDone
			continue
		}
		if group == ahGroupDefault {
			if anchor >= 0 {
				an := edges[anchor]
				e2 := edges[e2i]
				origPos := an.pos + (e.opos - an.opos)
				origLen := e2.opos - e.opos
				origCenter := origPos + origLen>>1
				curLen := ahStemWidth(m, group, scale, origLen, 0, e.flags, e2.flags)
				switch {
				case e2.flags&ahDone != 0:
					edges[ei].pos = e2.pos - curLen
				case curLen < 96:
					p1 := ahPixRound(origCenter)
					uOff, dOff := int32(38), int32(26)
					if curLen <= 64 {
						uOff, dOff = 32, 32
					}
					d1 := ahAbsI(origCenter - (p1 - uOff))
					d2 := ahAbsI(origCenter - (p1 + dOff))
					if d1 < d2 {
						p1 -= uOff
					} else {
						p1 += dOff
					}
					edges[ei].pos = p1 - curLen/2
					edges[e2i].pos = p1 + curLen/2
				default:
					p1 := ahPixRound(origPos)
					d1 := ahAbsI(p1 + curLen>>1 - origCenter)
					p2 := ahPixRound(origPos+origLen) - curLen
					d2 := ahAbsI(p2 + curLen>>1 - origCenter)
					np := p2
					if d1 < d2 {
						np = p1
					}
					edges[ei].pos = np
					edges[e2i].pos = np + curLen
				}
				edges[ei].flags |= ahDone
				edges[e2i].flags |= ahDone
				if ei > 0 {
					ahAdjustLink(edges, ei, false, topToBottom)
				}
			} else {
				e2 := edges[e2i]
				origLen := e2.opos - e.opos
				curLen := ahStemWidth(m, group, scale, origLen, 0, e.flags, e2.flags)
				uOff, dOff := int32(38), int32(26)
				if curLen <= 64 {
					uOff, dOff = 32, 32
				}
				if curLen < 96 {
					center := e.opos + origLen>>1
					p1 := ahPixRound(center)
					if ahAbsI(center-(p1-uOff)) < ahAbsI(center-(p1+dOff)) {
						p1 -= uOff
					} else {
						p1 += dOff
					}
					pos := p1 - curLen/2
					edges[ei].pos = pos
					edges[e2i].pos = pos + curLen
				} else {
					edges[ei].pos = ahPixRound(e.opos)
				}
				edges[ei].flags |= ahDone
				a.alignLinkedEdge(m, group, scale, ei, e2i)
				anchor = ei
			}
			continue
		}
		if e2i < ei {
			lastStem, haveLastStem = e.pos, true
			edges[ei].flags |= ahDone
			a.alignLinkedEdge(m, group, scale, e2i, ei)
			continue
		}
		if a.dim != ahDimV && anchor < 0 {
			delta = a.hintNormalStemCjk(m, group, scale, ei, e2i, delta)
		} else {
			a.hintNormalStemCjk(m, group, scale, ei, e2i, delta)
		}
		anchor = ei
		edges[ei].flags |= ahDone
		edges[e2i].flags |= ahDone
		lastStem, haveLastStem = edges[e2i].pos, true
	}
	return serifCount, anchor
}

func ahHintLowercaseM(edges []ahEdge, group int) {
	e1, e2, e3 := 1, 5, 9
	if len(edges) == 6 {
		e1, e2, e3 = 0, 2, 4
	}
	dist1 := edges[e2].opos - edges[e1].opos
	dist2 := edges[e3].opos - edges[e2].opos
	span := ahAbsI(dist1 - dist2)
	if group != ahGroupDefault {
		for _, i := range [3]int{e1, e2, e3} {
			if edges[i].link != int32(i+1) {
				return
			}
		}
	}
	if span < 8 {
		delta := edges[e3].pos - (2*edges[e2].pos - edges[e1].pos)
		link := edges[e3].link
		edges[e3].pos -= delta
		edges[e3].flags |= ahDone
		if link >= 0 {
			edges[link].pos -= delta
			edges[link].flags |= ahDone
		}
		if len(edges) == 12 {
			edges[8].pos -= delta
			edges[11].pos -= delta
		}
	}
}

func (a *ahAxis) alignRemainingEdges(group int, topToBottom bool, serifCount, anchor int) {
	edges := a.edges
	if group == ahGroupDefault {
		for ei := range edges {
			e := edges[ei]
			if e.flags&ahDone != 0 {
				continue
			}
			delta := int32(1000)
			if e.serif >= 0 && int(e.serif) < len(edges) {
				delta = ahAbsI(edges[e.serif].opos - e.opos)
			}
			switch {
			case delta < 64+16:
				ahAlignSerifEdge(edges, int(e.serif), ei)
			case anchor >= 0:
				before, after := ahBoundingDone(edges, ei)
				if before >= 0 && after >= 0 {
					b, af := edges[before], edges[after]
					if af.opos == b.opos {
						edges[ei].pos = b.pos
					} else {
						edges[ei].pos = b.pos + ahFixedMulDiv(e.opos-b.opos, af.pos-b.pos, af.opos-b.opos)
					}
				} else {
					an := edges[anchor]
					edges[ei].pos = an.pos + (e.opos-an.opos+16)&^31
				}
			default:
				anchor = ei
				edges[ei].pos = ahPixRound(e.opos)
			}
			edges[ei].flags |= ahDone
			ahAdjustLink(edges, ei, false, topToBottom)
			ahAdjustLink(edges, ei, true, topToBottom)
		}
		return
	}
	for ei := range edges {
		e := &edges[ei]
		if e.flags&ahDone != 0 {
			continue
		}
		if e.serif >= 0 {
			e.flags |= ahDone
			ahAlignSerifEdge(edges, int(e.serif), ei)
			if serifCount > 0 {
				serifCount--
			}
		}
	}
	if serifCount == 0 {
		return
	}
	for ei := range edges {
		e := edges[ei]
		if e.flags&ahDone != 0 {
			continue
		}
		before, after := ahBoundingDone(edges, ei)
		switch {
		case before >= 0 && after < 0:
			ahAlignSerifEdge(edges, before, ei)
		case before < 0 && after >= 0:
			ahAlignSerifEdge(edges, after, ei)
		case before >= 0 && after >= 0:
			b, af := edges[before], edges[after]
			if af.fpos == b.fpos {
				edges[ei].pos = b.pos
			} else {
				edges[ei].pos = b.pos + ahFixedMulDiv(int32(e.fpos)-int32(b.fpos), af.pos-b.pos, int32(af.fpos)-int32(b.fpos))
			}
		}
	}
}

// ahAdjustLink matches skrifa's adjust_link; next selects the following edge
// rather than the preceding one.
func ahAdjustLink(edges []ahEdge, ei int, next, topToBottom bool) {
	e := edges[ei]
	var e2, prev ahEdge
	if next {
		if ei+1 >= len(edges) || edges[ei+1].flags&ahDone == 0 || ei == 0 {
			return
		}
		e2, prev = edges[ei+1], edges[ei-1]
	} else {
		if ei == 0 {
			return
		}
		e2 = edges[ei-1]
		prev = e2
	}
	var ok bool
	if !next == topToBottom {
		ok = e.pos > e2.pos
	} else {
		ok = e.pos < e2.pos
	}
	if !ok || e.link < 0 || int(e.link) >= len(edges) {
		return
	}
	if ahAbsI(edges[e.link].pos-prev.pos) > 16 {
		edges[ei].pos = e2.pos
	}
}

func ahBoundingDone(edges []ahEdge, ix int) (int, int) {
	before, after := -1, -1
	for i := min(ix, len(edges)) - 1; i >= 0; i-- {
		if edges[i].flags&ahDone != 0 {
			before = i
			break
		}
	}
	for i := ix + 1; i < len(edges); i++ {
		if edges[i].flags&ahDone != 0 {
			after = i
			break
		}
	}
	return before, after
}

func ahSnapWidth(widths []ahScaledWidth, width int32) int32 {
	bestDist := int32(64 + 32 + 2)
	ref := width
	for _, c := range widths {
		if d := ahAbsI(width - c.scaled); d < bestDist {
			bestDist, ref = d, c.scaled
		}
	}
	scaled := ahPixRound(ref)
	if width >= ref {
		if width < scaled+48 {
			return ref
		}
		return width
	}
	if width > scaled-48 {
		return ref
	}
	return width
}

// ahFloatToInt32 is Rust's saturating f32 to i32 cast.
func ahFloatToInt32(v float32) int32 {
	switch {
	case v != v:
		return 0
	case v >= 2147483647:
		return 2147483647
	case v <= -2147483648:
		return -2147483648
	}
	return int32(v)
}

func ahStemWidth(m *ahScaledAxis, group int, scale *ahScale, width, baseDelta int32, baseFlags, stemFlags uint8) int32 {
	if scale.flags&ahStemAdjust == 0 || group == ahGroupDefault && m.extraLight {
		return width
	}
	vertical := m.dim == ahDimV
	sign := int32(1)
	if width < 0 {
		sign = -1
	}
	dist := ahAbsI(width)
	if vertical && scale.flags&ahVerticalSnap == 0 || !vertical && scale.flags&ahHorizontalSnap == 0 {
		if group == ahGroupDefault {
			switch {
			case stemFlags&ahSerif != 0 && vertical && dist < 3*64:
				return dist * sign
			case baseFlags&ahRound != 0:
				if dist < 80 {
					dist = 64
				}
			case dist < 56:
				dist = 56
			}
		}
		if len(m.widths) > 0 {
			minW := m.widths[0].scaled
			if ahAbsI(dist-minW) < 40 {
				return max(minW, 48) * sign
			}
			if group == ahGroupDefault {
				if dist < 3*64 {
					d := dist & 63
					dist &= -64
					switch {
					case d < 10:
						dist += d
					case d < 32:
						dist += 10
					case d < 54:
						dist += 54
					default:
						dist += d
					}
				} else {
					var nb int32
					if width > 0 && baseDelta > 0 || width < 0 && baseDelta < 0 {
						if scale.size < 10 {
							nb = baseDelta
						} else if scale.size < 30 {
							nb = baseDelta * ahFloatToInt32(30-scale.size) / 20
						}
					}
					dist = (dist - ahAbsI(nb) + 32) &^ 63
				}
			}
		}
		if group != ahGroupDefault {
			if dist < 54 {
				dist += (54 - dist) / 2
			} else if dist < 3*64 {
				d := dist & 63
				dist &= -64
				switch {
				case d < 10:
					dist += d
				case d < 22:
					dist += 10
				case d < 42:
					dist += d
				case d < 54:
					dist += 54
				default:
					dist += d
				}
			}
		}
		return dist * sign
	}
	orig := dist
	dist = ahSnapWidth(m.widths, dist)
	switch {
	case vertical:
		if dist >= 64 {
			dist = (dist + 16) &^ 63
		} else {
			dist = 64
		}
	case scale.flags&ahMono != 0:
		if dist < 64 {
			dist = 64
		} else {
			dist = (dist + 32) &^ 63
		}
	case dist < 48:
		dist = (dist + 64) >> 1
	case dist < 128:
		dist = (dist + 22) &^ 63
		if group == ahGroupDefault && ahAbsI(dist-orig) >= 16 {
			dist = orig
			if dist < 48 {
				dist = (dist + 64) >> 1
			}
		}
	default:
		dist = (dist + 32) &^ 63
	}
	return dist * sign
}

func (a *ahAxis) alignLinkedEdge(m *ahScaledAxis, group int, scale *ahScale, base, stem int) {
	b, s := a.edges[base], a.edges[stem]
	w := ahStemWidth(m, group, scale, s.opos-b.opos, b.pos-b.opos, b.flags, s.flags)
	a.edges[stem].pos = b.pos + w
}

func ahAlignSerifEdge(edges []ahEdge, base, serif int) {
	edges[serif].pos = edges[base].pos + (edges[serif].opos - edges[base].opos)
}

func (a *ahAxis) hintNormalStemCjk(m *ahScaledAxis, group int, scale *ahScale, ei, e2i int, anchor int32) int32 {
	const (
		maxHGap     = 9
		maxVGap     = 15
		maxDeltaAbs = 14
	)
	e, e2 := a.edges[ei], a.edges[e2i]
	stemAdjust := scale.flags&ahStemAdjust != 0
	var thresholdDelta int32
	if !stemAdjust {
		d := int32(maxVGap)
		if a.dim == ahDimV {
			d = maxHGap
		}
		if e.flags&ahRound != 0 && e2.flags&ahRound != 0 {
			thresholdDelta = d
		} else {
			thresholdDelta = d / 3
		}
	}
	threshold := 64 - thresholdDelta
	origLen := e2.opos - e.opos
	curLen := ahStemWidth(m, group, scale, origLen, 0, e.flags, e2.flags)
	center := (e.opos+e2.opos)/2 + anchor
	p1 := center - curLen/2
	p2 := p1 + curLen
	finish := func(delta int32) int32 {
		if !stemAdjust {
			delta = max(-maxDeltaAbs, min(delta, maxDeltaAbs))
		}
		adj := p1 + delta
		if e.opos < e2.opos {
			a.edges[ei].pos = adj
			a.edges[e2i].pos = adj + curLen
		} else {
			a.edges[e2i].pos = adj
			a.edges[ei].pos = adj + curLen
		}
		return delta
	}
	d1 := p1 - ahPixFloor(p1)
	d2 := p2 - ahPixFloor(p2)
	var delta int32
	if d1 == 0 || d2 == 0 {
		return finish(delta)
	}
	u1 := 64 - d1
	u2 := 64 - d2
	if curLen <= threshold {
		if d2 < curLen {
			if u1 <= d2 {
				delta = u1
			} else {
				delta = -d2
			}
		}
		return finish(delta)
	}
	if threshold < 64 && (d1 >= threshold || u1 >= threshold || d2 >= threshold || u2 >= threshold) {
		return finish(delta)
	}
	offset := curLen & 63
	if offset < 32 {
		if u1 <= offset || d2 <= offset {
			return finish(delta)
		}
	} else {
		offset = 64 - threshold
	}
	d1 = threshold - u1
	u1 -= offset
	u2 = threshold - d2
	d2 -= offset
	if d1 <= u1 {
		u1 = -d1
	}
	if d2 <= u2 {
		u2 = -d2
	}
	if ahAbsI(u1) <= ahAbsI(u2) {
		delta = u1
	} else {
		delta = u2
	}
	return finish(delta)
}

func (o *ahOutline) alignEdgePoints(a *ahAxis, group int, scale *ahScale) {
	snap := group == ahGroupDefault ||
		a.dim == ahDimH && scale.flags&ahHorizontalSnap != 0 ||
		a.dim == ahDimV && scale.flags&ahVerticalSnap != 0
	pts := o.points
	for si := range a.segments {
		s := &a.segments[si]
		if s.edge < 0 || int(s.edge) >= len(a.edges) {
			continue
		}
		e := &a.edges[s.edge]
		delta := e.pos - e.opos
		pi, last := int(s.first), int(s.last)
		for {
			if pi >= len(pts) {
				return
			}
			p := &pts[pi]
			if a.dim == ahDimH {
				if snap {
					p.x = e.pos
				} else {
					p.x += delta
				}
				p.flags |= ahTouchedX
			} else {
				if snap {
					p.y = e.pos
				} else {
					p.y += delta
				}
				p.flags |= ahTouchedY
			}
			if pi == last {
				break
			}
			pi = int(p.nextIx)
		}
	}
}

func ahStorePoint(p *ahOutlinePoint, dim int, u int32) {
	if dim == ahDimH {
		p.x = u
		p.flags |= ahTouchedX
	} else {
		p.y = u
		p.flags |= ahTouchedY
	}
}

func (o *ahOutline) alignStrongPoints(a *ahAxis) {
	if len(a.edges) == 0 {
		return
	}
	dim := a.dim
	touch := uint8(ahTouchedX)
	if dim == ahDimV {
		touch = ahTouchedY
	}
	edges := a.edges
points:
	for pi := range o.points {
		p := &o.points[pi]
		if p.flags&(touch|ahWeak) != 0 {
			continue
		}
		u, ou := p.fx, p.ox
		if dim == ahDimV {
			u, ou = p.fy, p.oy
		}
		first := &edges[0]
		if int32(first.fpos)-u >= 0 {
			ahStorePoint(p, dim, first.pos-(first.opos-ou))
			continue
		}
		last := &edges[len(edges)-1]
		if u-int32(last.fpos) >= 0 {
			ahStorePoint(p, dim, last.pos+(ou-last.opos))
			continue
		}
		minIx := 0
		if len(edges) <= 8 {
			for i := range edges {
				if int32(edges[i].fpos) >= u {
					if int32(edges[i].fpos) == u {
						ahStorePoint(p, dim, edges[i].pos)
						continue points
					}
					minIx = i
					break
				}
			}
		} else {
			lo, hi := 0, len(edges)
			for lo < hi {
				mid := (lo + hi) >> 1
				fpos := int32(edges[mid].fpos)
				switch {
				case u < fpos:
					hi = mid
				case u > fpos:
					lo = mid + 1
				default:
					ahStorePoint(p, dim, edges[mid].pos)
					continue points
				}
			}
			minIx = lo
		}
		if minIx >= 1 {
			before := &edges[minIx-1]
			s := before.scale
			if s == 0 {
				if minIx >= len(edges) {
					return
				}
				after := &edges[minIx]
				s = ahFixedDiv(after.pos-before.pos, int32(after.fpos)-int32(before.fpos))
				before.scale = s
			}
			ahStorePoint(p, dim, before.pos+ahFixedMul(u-int32(before.fpos), s))
		}
	}
}

func (o *ahOutline) alignWeakPoints(dim int) {
	touch := uint8(ahTouchedX)
	if dim == ahDimH {
		for i := range o.points {
			p := &o.points[i]
			p.u, p.v = p.x, p.ox
		}
	} else {
		touch = ahTouchedY
		for i := range o.points {
			p := &o.points[i]
			p.u, p.v = p.y, p.oy
		}
	}
	for _, c := range o.contours {
		if int(c.last) >= len(o.points) {
			return
		}
		pts := o.points[c.first : int(c.last)+1]
		firstTouched := -1
		for i := range pts {
			if pts[i].flags&touch != 0 {
				firstTouched = i
				break
			}
		}
		if firstTouched < 0 {
			continue
		}
		last := len(pts) - 1
		pi := firstTouched
		var lastTouched int
	outer:
		for {
			for pi < last && pts[pi+1].flags&touch != 0 {
				pi++
			}
			lastTouched = pi
			pi++
			for {
				if pi > last {
					break outer
				}
				if pts[pi].flags&touch != 0 {
					break
				}
				pi++
			}
			ahIupInterpolate(pts, lastTouched+1, pi-1, lastTouched, pi)
		}
		if lastTouched == firstTouched {
			ahIupShift(pts, 0, last, firstTouched)
		} else {
			if lastTouched < last {
				ahIupInterpolate(pts, lastTouched+1, last, lastTouched, firstTouched)
			}
			if firstTouched > 0 {
				ahIupInterpolate(pts, 0, firstTouched-1, lastTouched, firstTouched)
			}
		}
	}
	if dim == ahDimH {
		for i := range o.points {
			o.points[i].x = o.points[i].u
		}
	} else {
		for i := range o.points {
			o.points[i].y = o.points[i].u
		}
	}
}

func ahIupShift(pts []ahOutlinePoint, p1, p2, ref int) {
	delta := pts[ref].u - pts[ref].v
	if delta == 0 {
		return
	}
	for i := p1; i < ref; i++ {
		pts[i].u = pts[i].v + delta
	}
	for i := ref + 1; i <= p2; i++ {
		pts[i].u = pts[i].v + delta
	}
}

func ahIupInterpolate(pts []ahOutlinePoint, p1, p2, ref1, ref2 int) {
	if p1 > p2 {
		return
	}
	r1, r2 := &pts[ref1], &pts[ref2]
	if r1.v > r2.v {
		r1, r2 = r2, r1
	}
	u1, v1, u2, v2 := r1.u, r1.v, r2.u, r2.v
	d1, d2 := u1-v1, u2-v2
	if u1 == u2 || v1 == v2 {
		for i := p1; i <= p2; i++ {
			p := &pts[i]
			switch {
			case p.v <= v1:
				p.u = p.v + d1
			case p.v >= v2:
				p.u = p.v + d2
			default:
				p.u = u1
			}
		}
		return
	}
	s := ahFixedDiv(u2-u1, v2-v1)
	for i := p1; i <= p2; i++ {
		p := &pts[i]
		switch {
		case p.v <= v1:
			p.u = p.v + d1
		case p.v >= v2:
			p.u = p.v + d2
		default:
			p.u = u1 + ahFixedMul(p.v-v1, s)
		}
	}
}
