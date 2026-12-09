package font

// Chrome hints CFF outlines with Skrifa's port of FreeType's PostScript
// hinter (psaux's cf2 hint maps), whatever the hinting target: it moves y
// coordinates onto the pixel grid by the glyph's horizontal stem hints and
// the font's blue zones, and only scales x.

const (
	cffMaxHints   = 96
	cffMaskSize   = cffMaxHints / 8
	cffMinCounter = fixed(0x8000)
	cffICFTop     = fixed(880 << 16)
	cffICFBottom  = fixed(-120 << 16)
)

type cffZone struct {
	isBottom                bool
	csBottom, csTop, csFlat fixed
	dsFlat                  fixed
}

// cffHintState matches Skrifa's HintState: a subfont's blue zones at a scale.
type cffHintState struct {
	scale, blueScale, blueShift, blueFuzz fixed
	languageGroup                         int32
	suppressOvershoot, emBox              bool
	boost                                 fixed
	zones                                 [12]cffZone
	nzones                                int
}

func (s *cffHintState) init(sf *cffSubfont, scale fixed) {
	*s = cffHintState{scale: scale, blueScale: sf.blueScale, blueShift: sf.blueShift, blueFuzz: sf.blueFuzz, languageGroup: sf.languageGroup}
	blues := sf.blues.v[:sf.blues.n]
	if s.languageGroup == 1 {
		switch len(blues) {
		case 2:
			if blues[0][0] < cffICFBottom && blues[0][1] < cffICFBottom && blues[1][0] > cffICFTop && blues[1][1] > cffICFTop {
				s.emBox = true
				return
			}
		case 0:
			s.emBox = true
			return
		}
	}
	var zones [12]cffZone
	var maxHeight fixed
	n := 0
	for _, b := range blues {
		h := b[1] - b[0]
		if h < 0 {
			continue
		}
		maxHeight = max(maxHeight, h)
		z := &zones[n]
		z.csBottom, z.csTop = b[0], b[1]
		if n == 0 {
			z.isBottom, z.csFlat = true, b[1]
		} else {
			z.csFlat = z.csBottom
		}
		n++
	}
	for _, b := range sf.otherBlues.v[:min(sf.otherBlues.n, 5)] {
		h := b[1] - b[0]
		if h < 0 {
			continue
		}
		maxHeight = max(maxHeight, h)
		zones[n] = cffZone{isBottom: true, csBottom: b[0], csTop: b[1], csFlat: b[1]}
		n++
	}
	unitsPerPixel := fxOne.div(s.scale)
	famBlues := sf.familyBlues.v[:sf.familyBlues.n]
	for i := range zones[:n] {
		z := &zones[i]
		flat := z.csFlat
		minDiff := fxMax
		if z.isBottom {
			for _, b := range sf.familyOtherBlues.v[:sf.familyOtherBlues.n] {
				diff := (flat - b[1]).abs()
				if diff < minDiff && diff < unitsPerPixel {
					z.csFlat, minDiff = b[1], diff
					if diff == 0 {
						break
					}
				}
			}
			if len(famBlues) > 0 {
				diff := (flat - famBlues[0][1]).abs()
				if diff < minDiff && diff < unitsPerPixel {
					z.csFlat = famBlues[0][1]
				}
			}
		} else if len(famBlues) > 1 {
			for _, b := range famBlues[1:] {
				diff := (flat - b[0]).abs()
				if diff < minDiff && diff < unitsPerPixel {
					z.csFlat, minDiff = b[0], diff
					if diff == 0 {
						break
					}
				}
			}
		}
	}
	if maxHeight > 0 && s.blueScale > fxOne.div(maxHeight) {
		s.blueScale = fxOne.div(maxHeight)
	}
	if s.scale < s.blueScale {
		s.suppressOvershoot = true
		s.boost = min(fxFloat(0.6)-fxFloat(0.6).mulDiv(s.scale, s.blueScale), 0x7fff)
	}
	for i := range zones[:n] {
		z := &zones[i]
		boost := s.boost
		if z.isBottom {
			boost = -boost
		}
		z.dsFlat = (z.csFlat.mul(s.scale) + boost).round()
	}
	s.zones, s.nzones = zones, n
}

func (s *cffHintState) capture(bottom, top *cffHint) bool {
	fuzz := s.blueFuzz
	captured := false
	var adj fixed
	for _, z := range s.zones[:s.nzones] {
		if z.isBottom && bottom.isBottom() && z.csBottom-fuzz <= bottom.cs && bottom.cs <= z.csTop+fuzz {
			switch {
			case s.suppressOvershoot:
				adj = z.dsFlat
			case z.csTop-bottom.cs >= s.blueShift:
				adj = min(bottom.ds.round(), z.dsFlat-fxOne)
			default:
				adj = bottom.ds.round()
			}
			adj -= bottom.ds
			captured = true
			break
		}
		if !z.isBottom && top.isTop() && z.csBottom-fuzz <= top.cs && top.cs <= z.csTop+fuzz {
			switch {
			case s.suppressOvershoot:
				adj = z.dsFlat
			case top.cs-z.csBottom >= s.blueShift:
				adj = max(top.ds.round(), z.dsFlat+fxOne)
			default:
				adj = top.ds.round()
			}
			adj -= top.ds
			captured = true
			break
		}
	}
	if captured {
		if bottom.flags != 0 {
			bottom.ds += adj
			bottom.flags |= hintLocked
		}
		if top.flags != 0 {
			top.ds += adj
			top.flags |= hintLocked
		}
	}
	return captured
}

type cffStemHint struct {
	used         bool
	min, max     fixed
	dsMin, dsMax fixed
}

const (
	hintGhostBottom = 1 << iota
	hintGhostTop
	hintPairBottom
	hintPairTop
	hintLocked
	hintSynthetic
)

type cffHint struct {
	flags, index uint8
	cs, ds       fixed
	scale        fixed
}

func (h *cffHint) isBottom() bool { return h.flags&(hintGhostBottom|hintPairBottom) != 0 }
func (h *cffHint) isTop() bool    { return h.flags&(hintGhostTop|hintPairTop) != 0 }
func (h *cffHint) isPair() bool   { return h.flags&(hintPairBottom|hintPairTop) != 0 }
func (h *cffHint) isLocked() bool { return h.flags&hintLocked != 0 }

func (h *cffHint) setup(stem *cffStemHint, index uint8, origin, scale fixed, bottom bool) {
	const ghostBottom, ghostTop = fixed(-21 << 16), fixed(-20 << 16)
	width := stem.max - stem.min
	switch {
	case width == ghostBottom:
		if bottom {
			h.cs, h.flags = stem.max, hintGhostBottom
		} else {
			h.flags = 0
		}
	case width == ghostTop:
		if !bottom {
			h.cs, h.flags = stem.min, hintGhostTop
		} else {
			h.flags = 0
		}
	case width < 0:
		if bottom {
			h.cs, h.flags = stem.max, hintPairBottom
		} else {
			h.cs, h.flags = stem.min, hintPairTop
		}
	default:
		if bottom {
			h.cs, h.flags = stem.min, hintPairBottom
		} else {
			h.cs, h.flags = stem.max, hintPairTop
		}
	}
	h.cs += origin
	h.scale, h.index = scale, index
	if h.flags != 0 && stem.used {
		if h.isTop() {
			h.ds = stem.dsMax
		} else {
			h.ds = stem.dsMin
		}
		h.flags |= hintLocked
	} else {
		h.ds = h.cs.mul(scale)
	}
}

type cffHintMap struct {
	edges [cffMaxHints]cffHint
	n     int
	valid bool
	scale fixed
}

func (m *cffHintMap) reset(scale fixed) { m.n, m.valid, m.scale = 0, false, scale }

func (m *cffHintMap) transform(c fixed) fixed {
	if m.n == 0 {
		return c.mul(m.scale)
	}
	i := 0
	for i < m.n-1 && c >= m.edges[i+1].cs {
		i++
	}
	for i > 0 && c < m.edges[i].cs {
		i--
	}
	if i == 0 && c < m.edges[0].cs {
		return (c - m.edges[0].cs).mul(m.scale) + m.edges[0].ds
	}
	e := &m.edges[i]
	return (c - e.cs).mul(e.scale) + e.ds
}

func half(v fixed) fixed { return v / 2 }

func (m *cffHintMap) insert(bottom, top *cffHint, initial *cffHintMap) {
	isPair := true
	first := *bottom
	switch {
	case bottom.flags == 0:
		isPair, first = false, *top
	case top.flags == 0:
		isPair = false
	}
	second := *top
	if isPair && top.cs < bottom.cs {
		return
	}
	count := 1
	if isPair {
		count = 2
	}
	if m.n+count > cffMaxHints {
		return
	}
	ix := 0
	for ix < m.n && m.edges[ix].cs < first.cs {
		ix++
	}
	if ix < m.n {
		cur := &m.edges[ix]
		if cur.cs == first.cs || isPair && cur.cs <= second.cs || cur.flags&hintPairTop != 0 {
			return
		}
	}
	if !first.isLocked() && initial != nil {
		if isPair {
			mid := initial.transform(first.cs + half(second.cs-first.cs))
			hw := half(second.cs - first.cs).mul(m.scale)
			first.ds, second.ds = mid-hw, mid+hw
		} else {
			first.ds = initial.transform(first.cs)
		}
	}
	if ix > 0 && first.ds < m.edges[ix-1].ds {
		return
	}
	if ix < m.n && (isPair && second.ds > m.edges[ix].ds || first.ds > m.edges[ix].ds) {
		return
	}
	if ix != m.n {
		copy(m.edges[ix+count:m.n+count], m.edges[ix:m.n])
	}
	m.edges[ix] = first
	if isPair {
		m.edges[ix+1] = second
	}
	m.n += count
}

func (m *cffHintMap) adjust() {
	var saved [cffMaxHints]struct {
		j   int
		adj fixed
	}
	ns := 0
	for i := 0; i < m.n; {
		e := m.edges[:m.n]
		pair := e[i].isPair() && i+1 < m.n
		j := i
		if pair {
			j = i + 1
		}
		if !e[i].isLocked() {
			fd, fu := e[i].ds.fract(), e[j].ds.fract()
			downDown, upDown := -fd, -fu
			var downUp, upUp fixed
			if fd != 0 {
				downUp = fxOne - fd
			}
			if fu != 0 {
				upUp = fxOne - fu
			}
			moveUp, moveDown := min(downUp, upUp), max(downDown, upDown)
			save := false
			var adj fixed
			roomBelow := i == 0 || e[i-1].ds <= e[i].ds+moveDown-cffMinCounter
			switch {
			case j >= m.n-1 || e[j+1].ds >= e[j].ds+moveUp+cffMinCounter:
				if roomBelow {
					if -moveDown < moveUp {
						adj = moveDown
					} else {
						adj = moveUp
					}
				} else {
					adj = moveUp
				}
			case roomBelow:
				adj = moveDown
				save = moveUp < -moveDown
			default:
				save = true
			}
			if save && j < m.n-1 && !e[j+1].isLocked() {
				saved[ns].j, saved[ns].adj = j, moveUp-adj
				ns++
			}
			e[i].ds += adj
			if pair {
				e[j].ds += adj
			}
		}
		if i > 0 && e[i].cs != e[i-1].cs {
			e[i-1].scale = (e[i].ds - e[i-1].ds).div(e[i].cs - e[i-1].cs)
		}
		if pair {
			if e[j].cs != e[j-1].cs {
				e[j-1].scale = (e[j].ds - e[j-1].ds).div(e[j].cs - e[j-1].cs)
			}
			i++
		}
		i++
	}
	for k := ns - 1; k >= 0; k-- {
		j, adj := saved[k].j, saved[k].adj
		if m.edges[j+1].ds >= m.edges[j].ds+adj+cffMinCounter {
			m.edges[j].ds += adj
			if m.edges[j].isPair() {
				m.edges[j-1].ds += adj
			}
		}
	}
}

type cffHintMask struct {
	m     [cffMaskSize]byte
	valid bool
}

var cffMaskAll = cffHintMask{m: [cffMaskSize]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, valid: true}

func newHintMask(b []byte) cffHintMask {
	if len(b) > cffMaskSize {
		return cffMaskAll
	}
	var m cffHintMask
	copy(m.m[:], b)
	m.valid = true
	return m
}

func (m *cffHintMask) get(i int) bool { return m.m[i>>3]&(0x80>>(i&7)) != 0 }
func (m *cffHintMask) clear(i int)    { m.m[i>>3] &^= 0x80 >> (i & 7) }

// build matches Skrifa's HintMap::build, which also records in stems where
// their edges went.
func (m *cffHintMap) build(st *cffHintState, mask cffHintMask, initial *cffHintMap, stems []cffStemHint, origin fixed, isInitial bool) {
	scale := st.scale
	if !isInitial && initial != nil && !initial.valid {
		initial.build(st, cffMaskAll, nil, stems, origin, true)
	}
	m.n, m.valid = 0, false
	if !mask.valid {
		mask = cffMaskAll
	}
	var none cffHint
	if st.emBox {
		bottom := cffHint{cs: cffICFBottom - 1, scale: scale, flags: hintGhostBottom | hintLocked | hintSynthetic}
		bottom.ds = bottom.cs.mul(scale).round() - cffMinCounter
		top := cffHint{cs: cffICFTop + 1, scale: scale, flags: hintGhostTop | hintLocked | hintSynthetic}
		top.ds = top.cs.mul(scale).round() + cffMinCounter
		m.insert(&bottom, &none, initial)
		m.insert(&none, &top, initial)
	}
	for i := range stems {
		if !mask.get(i) {
			continue
		}
		var bottom, top cffHint
		bottom.setup(&stems[i], uint8(i), origin, scale, true)
		top.setup(&stems[i], uint8(i), origin, scale, false)
		if bottom.isLocked() || top.isLocked() || st.capture(&bottom, &top) {
			if isInitial {
				m.insert(&bottom, &top, nil)
			} else {
				m.insert(&bottom, &top, initial)
			}
			mask.clear(i)
		}
	}
	if isInitial {
		if m.n == 0 || m.edges[0].cs > 0 || m.edges[m.n-1].cs < 0 {
			edge := cffHint{flags: hintGhostBottom | hintLocked | hintSynthetic, scale: scale}
			m.insert(&edge, &none, nil)
		}
	} else {
		for i := range stems {
			if !mask.get(i) {
				continue
			}
			var bottom, top cffHint
			bottom.setup(&stems[i], uint8(i), origin, scale, true)
			top.setup(&stems[i], uint8(i), origin, scale, false)
			m.insert(&bottom, &top, initial)
		}
	}
	m.adjust()
	if !isInitial {
		for k := range m.edges[:m.n] {
			e := &m.edges[k]
			if e.flags&hintSynthetic != 0 {
				continue
			}
			s := &stems[e.index]
			if e.isTop() {
				s.dsMax = e.ds
			} else {
				s.dsMin = e.ds
			}
			s.used = true
		}
	}
	m.valid = true
}

// cffHintSink matches Skrifa's HintingSink.
type cffHintSink struct {
	st       cffHintState
	stems    [cffMaxHints]cffStemHint
	nstems   int
	mask     cffHintMask
	initial  cffHintMap
	cur      cffHintMap
	tmp      cffHintMap
	start    [2]fixed
	hasStart bool
	pend     [4]fixed
	hasPend  bool
}

func (h *cffHintSink) reset(sf *cffSubfont, scale fixed) {
	h.st.init(sf, scale)
	h.nstems = 0
	h.mask = cffMaskAll
	h.initial.reset(scale)
	h.cur.reset(scale)
	h.hasStart, h.hasPend = false, false
}

func (h *cffHintSink) addStem(lo, hi fixed) {
	if h.nstems >= cffMaxHints || h.cur.valid {
		return
	}
	h.stems[h.nstems] = cffStemHint{min: lo, max: hi}
	h.nstems++
}

func (h *cffHintSink) hintMask(b []byte) {
	if m := newHintMask(b); m != h.mask {
		h.mask = m
		h.cur.valid = false
	}
}

func (h *cffHintSink) counterMask(b []byte) {
	h.tmp.reset(h.st.scale)
	h.tmp.build(&h.st, newHintMask(b), &h.initial, h.stems[:h.nstems], 0, false)
}

func (h *cffHintSink) clearHints() {
	h.nstems = 0
	h.cur.reset(h.st.scale)
	h.initial.reset(h.st.scale)
	h.mask = cffMaskAll
}

func cffTrunc(v fixed) fixed { return v &^ 0x3ff }

func (h *cffHintSink) hint(c fixed) fixed {
	if !h.cur.valid {
		h.cur.build(&h.st, h.mask, &h.initial, h.stems[:h.nstems], 0, false)
	}
	return cffTrunc(h.cur.transform(c))
}

func (h *cffHintSink) scaleX(c fixed) fixed { return cffTrunc(c.mul(h.st.scale)) }

func (h *cffHintSink) closeSubpath(d *cffDraw) {
	if h.hasStart {
		if h.hasPend && h.start != [2]fixed{h.pend[0], h.pend[1]} {
			d.innerLine(h.pend[2], h.pend[3])
		}
		d.nfClose()
	}
	h.hasStart, h.hasPend = false, false
}

func (h *cffHintSink) flushLine(d *cffDraw) {
	if h.hasPend {
		h.hasPend = false
		d.innerLine(h.pend[2], h.pend[3])
	}
}

func (h *cffHintSink) moveTo(d *cffDraw, x, y fixed) {
	h.closeSubpath(d)
	h.start, h.hasStart = [2]fixed{x, y}, true
	sx := h.scaleX(x)
	d.innerMove(sx, h.hint(y))
}

func (h *cffHintSink) lineTo(d *cffDraw, x, y fixed) {
	h.flushLine(d)
	sx := h.scaleX(x)
	h.pend, h.hasPend = [4]fixed{x, y, sx, h.hint(y)}, true
}

func (h *cffHintSink) curveTo(d *cffDraw, x1, y1, x2, y2, x, y fixed) {
	h.flushLine(d)
	sx1 := h.scaleX(x1)
	sy1 := h.hint(y1)
	sx2 := h.scaleX(x2)
	sy2 := h.hint(y2)
	sx := h.scaleX(x)
	sy := h.hint(y)
	d.innerCurve(sx1, sy1, sx2, sy2, sx, sy)
}
