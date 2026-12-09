package font

import (
	"math"
	"slices"
	"strings"
)

const (
	ahDimH = 0
	ahDimV = 1
)

const ahMaxWidths = 16

type ahUnscaledBlue struct {
	position, overshoot, ascender, descender int32
	zones                                    uint16
}

type ahUnscaledAxis struct {
	widths            []int32
	edgeDistThreshold int32
	standardWidth     int32
	blues             []ahUnscaledBlue
}

type ahUnscaledMetrics struct {
	style           int
	digitsSameWidth bool
	axes            [2]ahUnscaledAxis
}

type ahScaledWidth struct{ scaled, fitted int32 }

type ahScaledBlue struct {
	position, overshoot ahScaledWidth
	zones               uint16
	active              bool
}

type ahScaledAxis struct {
	dim               int
	scale, delta      int32
	widths            []ahScaledWidth
	edgeDistThreshold int32
	standardWidth     int32
	extraLight        bool
	blues             []ahScaledBlue
}

// Scale flags, as skrifa's ScaleFlags.
const (
	ahHorizontalSnap = 1 << 0
	ahVerticalSnap   = 1 << 1
	ahStemAdjust     = 1 << 2
	ahMono           = 1 << 3
	ahNoHorizontal   = 1 << 4
	ahNoVertical     = 1 << 5
	ahNoAdvance      = 1 << 6
)

type ahScale struct {
	flags          uint32
	xScale, yScale int32
	xDelta, yDelta int32
	size           float32
	upem           int32
}

// ahFixedDiv matches font-types' Fixed division.
func ahFixedDiv(a, b int32) int32 {
	neg := (a < 0) != (b < 0)
	au, bu := uint64(ahUabs(a)), uint64(ahUabs(b))
	var q uint32
	if bu == 0 {
		q = 0x7FFFFFFF
	} else {
		q = uint32(((au << 16) + (bu >> 1)) / bu)
	}
	if neg {
		return -int32(q)
	}
	return int32(q)
}

func ahUabs(a int32) uint32 {
	if a < 0 {
		return uint32(-int64(a))
	}
	return uint32(a)
}

// ahFixedMulDiv matches font-types' Fixed::mul_div.
func ahFixedMulDiv(a, b, c int32) int32 {
	neg := false
	au, bu, cu := uint64(ahUabs(a)), uint64(ahUabs(b)), uint64(ahUabs(c))
	if a < 0 {
		neg = !neg
	}
	if b < 0 {
		neg = !neg
	}
	if c < 0 {
		neg = !neg
	}
	var r uint64
	if cu > 0 {
		r = (au*bu + cu>>1) / cu
	} else {
		r = 0x7FFFFFFF
	}
	if neg {
		return -int32(r)
	}
	return int32(r)
}

func ahPixRound(a int32) int32 { return (a + 32) &^ 63 }
func ahPixFloor(a int32) int32 { return a &^ 63 }

func ahDerived(upem, v int32) int32 { return v * upem / 2048 }

// ahFixedFromSize is (size * 64.0) as i32, which saturates in Rust.
func ahFixedFromSize(size float32) int32 {
	v := float32(size * 64)
	switch {
	case v != v:
		return 0
	case v >= math.MaxInt32:
		return math.MaxInt32
	case v <= math.MinInt32:
		return math.MinInt32
	}
	return int32(v)
}

// Smooth hinting targets: light, as Chrome hints installed fonts; normal,
// as it measures the glyphs of fonts it hints fully; and LCD, as it draws
// them.
const (
	ahLight = iota
	ahNormal
	ahLCD
)

// newAhScale matches skrifa's Scale::new for smooth hinting with target.
func newAhScale(size float32, upem int32, group, target int, italic bool) ahScale {
	scale := ahFixedDiv(ahFixedFromSize(size), upem)
	var flags uint32
	switch target {
	case ahNormal:
		flags |= ahStemAdjust
	case ahLCD:
		flags |= ahHorizontalSnap
	}
	if group == ahGroupDefault {
		if target != ahNormal || italic {
			flags |= ahNoHorizontal
		}
	} else {
		flags |= ahNoAdvance
	}
	return ahScale{flags: flags, xScale: scale, yScale: scale, size: size, upem: upem}
}

func ahSortQuantizeWidths(w []int32, threshold int32) []int32 {
	if len(w) <= 1 {
		return w
	}
	slices.Sort(w)
	cur := 0
	curVal := w[cur]
	last := len(w) - 1
	for ix := 1; ix < len(w); ix++ {
		if w[ix]-curVal > threshold || ix == last {
			var sum int32
			if w[ix]-curVal <= threshold && ix == last {
				ix++
			}
			for k := cur; k < ix; k++ {
				sum += w[k]
				w[k] = 0
			}
			w[cur] = sum / int32(ix)
			if ix < last {
				cur = ix + 1
				curVal = w[cur]
			}
		}
	}
	cur = 1
	for ix := 1; ix < len(w); ix++ {
		if w[ix] != 0 {
			w[cur] = w[ix]
			cur++
		}
	}
	return w[:cur]
}

// ahMetricsBuilder holds what computing a style's unscaled metrics needs.
type ahMetricsBuilder struct {
	f       *Font
	shaper  *ahShaper
	loader  ahGlyfLoader
	outline ahOutline
	axis    ahAxis
	cluster ahCluster
	points  []ahUnscaled
}

func (b *ahMetricsBuilder) compute(si int) *ahUnscaledMetrics {
	m := &ahUnscaledMetrics{style: si}
	if b.shaper.cmap.symbol {
		return m
	}
	b.computeWidths(si, m)
	sc := &ahScripts[ahStyles[si].script]
	switch sc.group {
	case ahGroupDefault:
		m.axes[ahDimV].blues = b.defaultBlues(si)
	case ahGroupCjk:
		m.axes[ahDimH].blues, m.axes[ahDimV].blues = b.cjkBlues(si)
	}
	m.digitsSameWidth = true
	var digit float32
	have := false
	for r := '0'; r <= '9'; r++ {
		g, ok := b.shaper.cmap.lookup(r)
		if !ok || g >= uint32(b.f.numGlyphs) {
			continue
		}
		adv := b.f.Advance(uint16(g))
		if have && digit != adv {
			m.digitsSameWidth = false
			break
		}
		digit, have = adv, true
	}
	return m
}

// glyph loads glyph g into b.outline, reporting whether it has points.
func (b *ahMetricsBuilder) fill(g uint32) bool {
	return b.outline.fill(b.f, g, &b.loader) == nil && len(b.outline.points) > 0
}

func (b *ahMetricsBuilder) computeWidths(si int, m *ahUnscaledMetrics) {
	upem := int32(b.f.UnitsPerEm)
	feat, useFeat := b.shaper.clusterFeature(&ahStyles[si])
	var glyph uint32
	found := false
	for cl := range strings.SplitSeq(ahScripts[ahStyles[si].script].stdChars, " ") {
		b.cluster = b.shaper.shape(cl, feat, useFeat, b.cluster)
		if len(b.cluster) == 1 && b.cluster[0] != 0 && b.f.ahOutlineOK(b.cluster[0], &b.loader) {
			glyph, found = b.cluster[0], true
			break
		}
	}
	if found && b.fill(glyph) {
		for dim := range 2 {
			b.axis.reset(dim, b.outline.orientation)
			b.axis.computeSegments(&b.outline)
			b.axis.linkSegments(&b.outline, 0, ahGroupDefault, 0)
			var widths []int32
			segs := b.axis.segments
			for i := range segs {
				l := segs[i].link
				if l < 0 {
					continue
				}
				if int(l) > i && segs[l].link == int32(i) {
					dist := int32(segs[i].pos) - int32(segs[l].pos)
					if dist < 0 {
						dist = -dist
					}
					if len(widths) < ahMaxWidths {
						widths = append(widths, dist)
					} else {
						break
					}
				}
			}
			if len(widths) == 0 {
				widths = append(widths, 0)
			}
			m.axes[dim].widths = ahSortQuantizeWidths(widths, upem/100)
		}
	}
	for dim := range 2 {
		a := &m.axes[dim]
		stdw := ahDerived(upem, 50)
		if len(a.widths) > 0 {
			stdw = a.widths[0]
		}
		a.edgeDistThreshold = stdw / 5
		a.standardWidth = stdw
	}
}

// ahOutlineOK reports whether skrifa's outline collection yields glyph g:
// its glyf record and component tree must read.
func (f *Font) ahOutlineOK(g uint32, l *ahGlyfLoader) bool {
	d, err := f.ahGlyph(g)
	if err != nil {
		return false
	}
	if d == nil {
		return true
	}
	l.f = f
	l.records = 0
	var n, c int
	return l.count(d, 0, &n, &c) == nil
}

func (b *ahMetricsBuilder) unscaledPoints(g uint32) bool {
	b.points = b.points[:0]
	_, err := b.loader.load(b.f, g, func(p ahUnscaled) error {
		b.points = append(b.points, p)
		return nil
	})
	return err == nil
}

// ahFindLastContour matches skrifa's UnscaledOutlineRef::find_last_contour.
func ahFindLastContour(pts []ahUnscaled, f func(p *ahUnscaled) bool) (int, int, int, bool) {
	if len(pts) == 0 {
		return 0, 0, 0, false
	}
	bestS, bestE, bestPoint := 0, 0, 0
	curS, curE := 0, 0
	foundCur := false
	for i := range pts {
		p := &pts[i]
		if p.contour {
			if foundCur {
				bestS, bestE = curS, curE
			}
			curS, curE = i, i
			foundCur = false
			if i+1 >= len(pts) || pts[i+1].contour {
				continue
			}
		}
		curE++
		if f(p) {
			bestPoint = i - curS
			foundCur = true
		}
	}
	if foundCur {
		bestS, bestE = curS, curE
	}
	if bestE > bestS {
		return bestS, bestE, bestPoint, true
	}
	return 0, 0, 0, false
}

func ahAbsI(a int32) int32 {
	if a < 0 {
		return -a
	}
	return a
}

func (b *ahMetricsBuilder) defaultBlues(si int) []ahUnscaledBlue {
	var blues []ahUnscaledBlue
	upem := int32(b.f.UnitsPerEm)
	flatThreshold := upem / 14
	feat, useFeat := b.shaper.clusterFeature(&ahStyles[si])
	var flats, rounds [51]int32
	for _, bs := range ahScripts[ahStyles[si].script].blues {
		zones := bs.zones
		isTop := zones&ahBlueTop != 0
		topLike := zones&(ahBlueTop|ahBlueSubTop) != 0
		ascender, descender := int32(math.MinInt32), int32(math.MaxInt32)
		nFlats, nRounds := 0, 0
		for cl := range strings.SplitSeq(bs.chars, " ") {
			bestExt := int32(math.MaxInt32)
			if isTop {
				bestExt = math.MinInt32
			}
			bestRound := false
			b.cluster = b.shaper.shape(cl, feat, useFeat, b.cluster)
			for _, g := range b.cluster {
				if g == 0 || !b.f.ahOutlineOK(g, &b.loader) {
					continue
				}
				if !b.unscaledPoints(g) || len(b.points) <= 2 {
					continue
				}
				var bestY int16
				haveBest := false
				var cs, ce, bp int
				var ok bool
				if topLike {
					cs, ce, bp, ok = ahFindLastContour(b.points, func(p *ahUnscaled) bool {
						if !haveBest || p.y > bestY {
							bestY, haveBest = p.y, true
							ascender = max(ascender, int32(p.y))
							return true
						}
						descender = min(descender, int32(p.y))
						return false
					})
				} else {
					cs, ce, bp, ok = ahFindLastContour(b.points, func(p *ahUnscaled) bool {
						if !haveBest || p.y < bestY {
							bestY, haveBest = p.y, true
							descender = min(descender, int32(p.y))
							return true
						}
						ascender = max(ascender, int32(p.y))
						return false
					})
				}
				if !ok {
					continue
				}
				c := b.points[cs:ce]
				n := len(c)
				by := int32(bestY)
				bx := int32(c[bp].x)
				onFirst, onLast := -1, -1
				if c[bp].on {
					onFirst, onLast = bp, bp
				}
				segFirst, segLast := bp, bp
				for k := n - 1; k >= 0; k-- {
					ix := (k + bp) % n
					prev := &c[ix]
					dist := ahAbsI(int32(prev.y) - by)
					if dist > 5 && ahAbsI(int32(prev.x)-bx) <= 20*dist {
						break
					}
					segFirst = ix
					if prev.on {
						onFirst = ix
						if onLast < 0 {
							onLast = ix
						}
					}
				}
				nextIx := 0
				for k := range n {
					ix := (k + bp + 1) % n
					next := &c[ix]
					nextIx = ix
					dist := ahAbsI(int32(next.y) - by)
					if dist > 5 && ahAbsI(int32(next.x)-bx) <= 20*dist {
						break
					}
					segLast = ix
					if next.on {
						onLast = ix
						if onFirst < 0 {
							onFirst = ix
						}
					}
				}
				if zones&ahBlueLong != 0 {
					lengthThreshold := upem / 25
					dist := ahAbsI(int32(c[segLast].x) - int32(c[segFirst].x))
					if dist < lengthThreshold && ahMinLongSegment(segFirst, segLast, n-1) {
						heightThreshold := upem / 4
						prevIx := bp
						for k := n - 1; k >= 0; k-- {
							ix := (k + bp) % n
							if int32(c[ix].x) != bx {
								prevIx = ix
								break
							}
						}
						if prevIx == bp {
							continue
						}
						isLtr := int32(c[prevIx].x) < bx
						first := segLast
						last := first
						pFirst, pLast := -1, -1
						hit := false
						for {
							if !hit {
								first = last
								if c[first].on {
									pFirst, pLast = first, first
								} else {
									pFirst, pLast = -1, -1
								}
								hit = true
							}
							if last < n-1 {
								last++
							} else {
								last = 0
							}
							if ahAbsI(by-int32(c[first].y)) > heightThreshold {
								hit = false
								continue
							}
							dist := ahAbsI(int32(c[last].y) - int32(c[first].y))
							if dist > 5 && ahAbsI(int32(c[last].x)-int32(c[first].x)) <= 20*dist {
								hit = false
								if last == segFirst {
									break
								}
								continue
							}
							if c[last].on {
								pLast = last
								if pFirst < 0 {
									pFirst = last
								}
							}
							firstX, lastX := int32(c[first].x), int32(c[last].x)
							isCurLtr := firstX < lastX
							dx := ahAbsI(lastX - firstX)
							if isCurLtr == isLtr && dx >= lengthThreshold {
								for {
									if last < n-1 {
										last++
									} else {
										last = 0
									}
									dy := ahAbsI(int32(c[last].y) - int32(c[first].y))
									if dy > 5 && ahAbsI(int32(c[nextIx].x)-int32(c[first].x)) <= 20*dist {
										if last > 0 {
											last--
										} else {
											last = n - 1
										}
										break
									}
									pLast = last
									if c[last].on {
										pLast = last
										if pFirst < 0 {
											pFirst = last
										}
									}
									if last == segFirst {
										break
									}
								}
								by = int32(c[first].y)
								segFirst, segLast = first, last
								onFirst, onLast = pFirst, pLast
								break
							}
							if last == segFirst {
								break
							}
						}
					}
				}
				var isRound bool
				if onFirst >= 0 && onLast >= 0 && ahAbsI(int32(c[onLast].x)-int32(c[onFirst].x)) > flatThreshold {
					isRound = false
				} else {
					isRound = !c[segFirst].on || !c[segLast].on
				}
				if isRound && zones&ahBlueNeutral != 0 {
					continue
				}
				if isTop {
					if by > bestExt {
						bestExt, bestRound = by, isRound
					}
				} else if by < bestExt {
					bestExt, bestRound = by, isRound
				}
			}
			if bestExt != math.MinInt32 && bestExt != math.MaxInt32 {
				if bestRound {
					rounds[nRounds] = bestExt
					nRounds++
				} else {
					flats[nFlats] = bestExt
					nFlats++
				}
			}
		}
		if nFlats == 0 && nRounds == 0 {
			continue
		}
		slices.Sort(rounds[:nRounds])
		slices.Sort(flats[:nFlats])
		var ref, shoot int32
		switch {
		case nFlats == 0:
			ref = rounds[nRounds/2]
			shoot = ref
		case nRounds == 0:
			ref = flats[nFlats/2]
			shoot = ref
		default:
			ref, shoot = flats[nFlats/2], rounds[nRounds/2]
		}
		if shoot != ref {
			over := shoot > ref
			if topLike != over {
				v := (shoot + ref) / 2
				ref, shoot = v, v
			}
		}
		blue := ahUnscaledBlue{ref, shoot, ascender, descender, zones & (ahBlueTop | ahBlueSubTop | ahBlueNeutral)}
		if zones&ahBlueXHeight != 0 {
			blue.zones |= ahBlueAdjustment
		}
		blues = append(blues, blue)
	}
	n := len(blues)
	if n == 0 {
		return blues
	}
	var sorted [8]int
	for i := range sorted {
		sorted[i] = i
	}
	if n > len(sorted) {
		return nil
	}
	topLikeB := func(b *ahUnscaledBlue) bool { return b.zones&(ahBlueTop|ahBlueSubTop) != 0 }
	for i := 1; i < n; i++ {
		for j := i; j >= 1; j-- {
			f, s := &blues[sorted[j-1]], &blues[sorted[j]]
			a := f.overshoot
			if topLikeB(f) {
				a = f.position
			}
			bv := s.overshoot
			if topLikeB(s) {
				bv = s.position
			}
			if bv >= a {
				break
			}
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	for i := 0; i < n-1; i++ {
		i1, i2 := sorted[i], sorted[i+1]
		f, s := &blues[i1], &blues[i2]
		a := f.position
		if topLikeB(f) {
			a = f.overshoot
		}
		bv := s.position
		if topLikeB(s) {
			bv = s.overshoot
		}
		if a > bv {
			if topLikeB(f) {
				f.overshoot = bv
			} else {
				f.position = bv
			}
		}
	}
	return blues
}

func ahMinLongSegment(first, last, contourLast int) bool {
	var diff int
	if first <= last {
		diff = last - first
	} else {
		diff = contourLast - first + 1 + last
	}
	return diff+2 <= contourLast
}

func (b *ahMetricsBuilder) cjkBlues(si int) (h, v []ahUnscaledBlue) {
	feat, useFeat := b.shaper.clusterFeature(&ahStyles[si])
	var flats, fills [51]int16
	for _, bs := range ahScripts[ahStyles[si].script].blues {
		zones := bs.zones
		if zones&ahBlueHorizontal != 0 {
			continue
		}
		isTop := zones&ahBlueTop != 0
		if len(v) >= 8 {
			continue
		}
		nFlats, nFills := 0, 0
		isFill := true
		for cl := range strings.SplitSeq(bs.chars, " ") {
			if cl == "|" {
				isFill = false
				continue
			}
			b.cluster = b.shaper.shape(cl, feat, useFeat, b.cluster)
			for _, g := range b.cluster {
				if g == 0 || !b.f.ahOutlineOK(g, &b.loader) {
					continue
				}
				if !b.unscaledPoints(g) || len(b.points) <= 2 {
					continue
				}
				best := b.points[0].y
				for _, p := range b.points[1:] {
					if isTop {
						best = max(best, p.y)
					} else {
						best = min(best, p.y)
					}
				}
				if isFill {
					fills[nFills] = best
					nFills++
				} else {
					flats[nFlats] = best
					nFlats++
				}
			}
		}
		if nFlats == 0 && nFills == 0 {
			continue
		}
		slices.Sort(fills[:nFills])
		slices.Sort(flats[:nFlats])
		var ref, shoot int32
		switch {
		case nFlats == 0:
			ref = int32(fills[nFills/2])
			shoot = ref
		case nFills == 0:
			ref = int32(flats[nFlats/2])
			shoot = ref
		default:
			ref, shoot = int32(fills[nFills/2]), int32(flats[nFlats/2])
		}
		if shoot != ref {
			under := shoot < ref
			if isTop != under {
				ref = (shoot + ref) / 2
				shoot = ref
			}
		}
		v = append(v, ahUnscaledBlue{position: ref, overshoot: shoot, zones: zones & ahBlueTop})
	}
	return h, v
}

// scaleMetrics matches skrifa's scale_style_metrics in its JIT mode, filling the
// hinter's reusable axes.
func (h *Hinter) scaleMetrics(m *ahUnscaledMetrics, scale *ahScale) {
	group := ahScripts[ahStyles[m.style].script].group
	for dim := range 2 {
		a := &h.axes[dim]
		u := &m.axes[dim]
		if group == ahGroupDefault {
			scaleDefaultAxis(a, dim, u, scale)
		} else {
			scaleCjkAxis(a, dim, u, scale)
		}
	}
}

func scaleDefaultAxis(a *ahScaledAxis, dim int, u *ahUnscaledAxis, scale *ahScale) {
	*a = ahScaledAxis{dim: dim, widths: a.widths[:0], blues: a.blues[:0]}
	if dim == ahDimH {
		a.scale, a.delta = scale.xScale, scale.xDelta
	} else {
		a.scale, a.delta = scale.yScale, scale.yDelta
	}
	for i := range u.blues {
		if u.blues[i].zones&ahBlueAdjustment == 0 {
			continue
		}
		ub := &u.blues[i]
		scaled := ahFixedMul(a.scale, ub.overshoot)
		fitted := (scaled + 40) &^ 63
		if scaled != fitted && dim == ahDimV {
			newScale := ahFixedMulDiv(a.scale, fitted, scaled)
			maxHeight := scale.upem
			for _, b := range u.blues {
				maxHeight = max(maxHeight, b.ascender, -b.descender)
			}
			dist := ahAbsI(ahFixedMul(maxHeight, newScale-a.scale))
			dist &^= 127
			if dist == 0 {
				a.scale = newScale
				scale.yScale = newScale
			}
		}
		break
	}
	a.edgeDistThreshold, a.standardWidth = u.edgeDistThreshold, u.standardWidth
	for _, w := range u.widths {
		s := ahFixedMul(a.scale, w)
		a.widths = append(a.widths, ahScaledWidth{s, s})
	}
	a.extraLight = ahFixedMul(a.standardWidth, a.scale) < 32+8
	if dim != ahDimV {
		return
	}
	for i := range u.blues {
		ub := &u.blues[i]
		pos := ahFixedMul(a.scale, ub.position) + a.delta
		over := ahFixedMul(a.scale, ub.overshoot) + a.delta
		b := ahScaledBlue{ahScaledWidth{pos, pos}, ahScaledWidth{over, over}, ub.zones, false}
		dist := ahFixedMul(ub.position-ub.overshoot, a.scale)
		if dist >= -48 && dist <= 48 {
			delta := ahAbsI(dist)
			switch {
			case delta < 32:
				delta = 0
			case delta < 48:
				delta = 32
			default:
				delta = 64
			}
			if dist < 0 {
				delta = -delta
			}
			b.position.fitted = ahPixRound(b.position.scaled)
			b.overshoot.fitted = b.position.fitted - delta
			b.active = true
		}
		a.blues = append(a.blues, b)
	}
	for i := range a.blues {
		b := a.blues[i]
		if b.zones&ahBlueSubTop == 0 || !b.active {
			continue
		}
		for _, b2 := range a.blues {
			if b2.zones&ahBlueSubTop != 0 || !b2.active {
				continue
			}
			if b2.position.fitted <= b.overshoot.fitted && b2.overshoot.fitted >= b.position.fitted {
				a.blues[i].active = false
				break
			}
		}
	}
}

func scaleCjkAxis(a *ahScaledAxis, dim int, u *ahUnscaledAxis, scale *ahScale) {
	*a = ahScaledAxis{dim: dim, widths: a.widths[:0], blues: a.blues[:0]}
	if dim == ahDimH {
		a.scale, a.delta = scale.xScale, scale.xDelta
	} else {
		a.scale, a.delta = scale.yScale, scale.yDelta
	}
	s := a.scale
	for i := range u.blues {
		ub := &u.blues[i]
		pos := ahFixedMul(ub.position, s) + a.delta
		over := ahFixedMul(ub.overshoot, s) + a.delta
		b := ahScaledBlue{ahScaledWidth{pos, pos}, ahScaledWidth{over, over}, ub.zones, false}
		dist := ahFixedMul(ub.position-ub.overshoot, s)
		if dist >= -48 && dist <= 48 {
			b.position.fitted = ahPixRound(b.position.scaled)
			delta1 := ahFixedDiv(b.position.fitted, s) - ub.overshoot
			delta2 := ahFixedMul(ahAbsI(delta1), s)
			if delta2 < 32 {
				delta2 = 0
			} else {
				delta2 = ahPixRound(delta2)
			}
			if delta1 < 0 {
				delta2 = -delta2
			}
			b.overshoot.fitted = b.position.fitted - delta2
			b.active = true
		}
		a.blues = append(a.blues, b)
	}
	for range u.widths {
		a.widths = append(a.widths, ahScaledWidth{})
	}
	a.edgeDistThreshold, a.standardWidth = u.edgeDistThreshold, u.standardWidth
}
