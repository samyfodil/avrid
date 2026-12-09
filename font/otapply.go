package font

// Applying GSUB and GPOS lookups to a buffer, as HarfBuzz does
// (hb-ot-layout-gsubgpos.hh and the GSUB and GPOS subtables).

const (
	maxNesting    = 64 // nested lookups
	maxContextLen = 64 // glyphs a rule matches
)

type matchKind uint8

const (
	matchNone matchKind = iota
	matchGlyph
	matchClass
	matchCoverage
)

const (
	skipNo = iota
	skipYes
	skipMaybe
)

const (
	iterMatch = iota
	iterNotMatch
	iterSkip
)

// skippy walks the buffer skipping the glyphs a lookup ignores.
type skippy struct {
	c                                   *otApply
	idx, end                            int
	props, mask                         uint32
	ignoreZWNJ, ignoreZWJ, ignoreHidden bool
	kind                                matchKind
	data                                []byte // class definition, or coverages' base
}

func (s *skippy) init(c *otApply, context bool) {
	s.c = c
	s.end = c.b.n
	s.props = c.lookupProps
	s.ignoreZWNJ = c.gpos || context && c.autoZWNJ
	s.ignoreZWJ = context || c.autoZWJ
	s.ignoreHidden = c.gpos
	s.mask = c.lookupMask
	if context {
		s.mask = ^uint32(0)
	}
	s.kind, s.data = matchNone, nil
}

func (s *skippy) setMatch(k matchKind, data []byte) { s.kind, s.data = k, data }

func (s *skippy) reset(i int) {
	s.idx = i
	s.end = s.c.b.n
}

func (s *skippy) maySkip(g *glyphInfo) int {
	if !s.c.checkProps(g, s.props) {
		return skipYes
	}
	if g.ignorable() && (s.ignoreZWNJ || g.uflags&upZWNJ == 0) && (s.ignoreZWJ || g.uflags&upZWJ == 0) &&
		(s.ignoreHidden || g.uflags&upHidden == 0) {
		return skipMaybe
	}
	return skipNo
}

func (s *skippy) match(g *glyphInfo, v int) int {
	skip := s.maySkip(g)
	if skip == skipYes {
		return iterSkip
	}
	m := skipMaybe // maybe
	if g.mask&s.mask == 0 {
		m = skipNo
	} else {
		switch s.kind {
		case matchGlyph:
			m = b2i(int(g.cp) == v)
		case matchClass:
			m = b2i(class(s.data, int(g.cp)) == v)
		case matchCoverage:
			m = b2i(coverage(sub(s.data, v), int(g.cp)) >= 0)
		}
	}
	if m == skipYes || m == skipMaybe && skip == skipNo {
		return iterMatch
	}
	if skip == skipNo {
		return iterNotMatch
	}
	return iterSkip
}

// b2i is 1 (yes) for true, 0 (no) for false.
func b2i(b bool) int {
	if b {
		return skipYes
	}
	return skipNo
}

func (s *skippy) next(v int) bool {
	info := s.c.b.info
	for s.idx+1 < s.end {
		s.idx++
		switch s.match(&info[s.idx], v) {
		case iterMatch:
			return true
		case iterNotMatch:
			return false
		}
	}
	return false
}

func (s *skippy) prev(v int) bool {
	o := s.c.b.outInfo()
	for s.idx > 0 {
		s.idx--
		switch s.match(&o[s.idx], v) {
		case iterMatch:
			return true
		case iterNotMatch:
			return false
		}
	}
	return false
}

// otApply is the state of applying one table's lookups.
type otApply struct {
	f                   *Font
	t                   *layoutTable
	b                   *otBuffer
	gpos                bool
	lookupMask          uint32
	lookupProps         uint32
	nesting             int
	autoZWNJ, autoZWJ   bool
	lastBase, lastUntil int
	matchPos            []int
	matchArr            *[maxContextLen]int
	digest              digest // of the glyphs in the buffer
	digestStale         bool
	in, ctx             skippy
	scale               float32
}

func (c *otApply) initIters() {
	c.in.init(c, false)
	c.ctx.init(c, true)
}

func (c *otApply) setLookupProps(p uint32) {
	if p&lfUseMarkFilteringSet != 0 && int(p>>16) >= c.f.gdef.markSetCount() {
		p &^= lfUseMarkFilteringSet
	}
	c.lookupProps = p
	c.initIters()
}

func (c *otApply) checkProps(g *glyphInfo, props uint32) bool {
	gp := uint32(g.props)
	if gp&props&lfIgnoreFlags != 0 {
		return false
	}
	if gp&gpMark != 0 {
		if props&lfUseMarkFilteringSet != 0 {
			return c.f.gdef.markSetCovers(int(props>>16), int(g.cp))
		}
		if props&lfMarkAttachmentType != 0 {
			return props&lfMarkAttachmentType == gp&lfMarkAttachmentType
		}
	}
	return true
}

// setGlyphClass updates the current glyph's properties for its
// substitution by g.
func (c *otApply) setGlyphClass(g rune, guess uint16, ligature, component bool) {
	cur := c.b.cur()
	props := cur.props | gpSubstituted
	if ligature {
		props = props&^gpMultiplied | gpLigated
	}
	if component {
		props |= gpMultiplied
	}
	switch {
	case c.f.gdef.classes != nil:
		props = props&gpPreserve | c.f.gdef.props(int(g))
	case guess != 0:
		props = props&gpPreserve | guess
	}
	cur.props = props
}

func (c *otApply) replaceGlyph(g rune) {
	c.setGlyphClass(g, 0, false, false)
	c.b.replaceGlyph(g)
}

// applyString applies lookup i to the whole buffer.
func (c *otApply) applyString(l *planLookup) {
	b := c.b
	lk := c.t.lookup(l.index)
	mask, d := l.mask, &l.digest
	if b.n == 0 || mask == 0 || lk == nil {
		return
	}
	if c.digestStale {
		c.digest = digest{}
		for i := range b.n {
			c.digest.add(int(b.info[i].cp))
		}
		c.digestStale = false
	}
	if !c.digest.intersects(d) {
		return
	}
	b.maxOps -= b.n / 16
	if b.maxOps < 0 {
		b.ok = false
		return
	}
	c.lookupMask, c.autoZWNJ, c.autoZWJ = mask, l.autoZWNJ, l.autoZWJ
	c.lastBase, c.lastUntil = -1, 0
	c.setLookupProps(lookupProps(lk))
	if !c.gpos && reverseLookup(lk) {
		for b.idx = b.n - 1; b.idx >= 0; b.idx-- {
			if cur := b.cur(); cur.mask&mask != 0 && d.may(int(cur.cp)) && c.checkProps(cur, c.lookupProps) && c.applySubtables(lk) {
				c.digestStale = true
			}
		}
		b.idx = 0
		return
	}
	if !c.gpos {
		b.clearOutput()
	}
	b.idx = 0
	for b.idx < b.n && b.ok {
		applied := false
		if cur := b.cur(); cur.mask&mask != 0 && d.may(int(cur.cp)) && c.checkProps(cur, c.lookupProps) {
			applied = c.applySubtables(lk)
		}
		if !applied {
			b.nextGlyph()
		} else if !c.gpos {
			c.digestStale = true
		}
	}
	if !c.gpos {
		b.sync()
	}
}

func reverseLookup(lk []byte) bool {
	switch u16(lk, 0) {
	case 8:
		return true
	case 7:
		st := sub(lk, u16(lk, 6))
		return u16(st, 0) == 1 && u16(st, 2) == 8
	}
	return false
}

// applySubtables applies the first of lookup lk's subtables that applies
// at the current glyph.
func (c *otApply) applySubtables(lk []byte) bool {
	typ := u16(lk, 0)
	n := u16(lk, 4)
	for k := range n {
		st := sub(lk, u16(lk, 6+2*k))
		t := typ
		if c.gpos && t == 9 || !c.gpos && t == 7 {
			if u16(st, 0) != 1 {
				continue
			}
			t = u16(st, 2)
			st = sub(st, u32(st, 4))
			if c.gpos && t == 9 || !c.gpos && t == 7 {
				continue
			}
		}
		if st == nil {
			continue
		}
		var ok bool
		if c.gpos {
			ok = c.applyGPOS(t, st)
		} else {
			ok = c.applyGSUB(t, st)
		}
		if ok {
			return true
		}
	}
	return false
}

// recurse applies lookup i at the current glyph, for a contextual rule.
func (c *otApply) recurse(i int) bool {
	b := c.b
	if c.nesting == 0 {
		b.ok = false
		return false
	}
	b.maxOps--
	if b.maxOps < 0 {
		b.ok = false
		return false
	}
	lk := c.t.lookup(i)
	if lk == nil {
		return false
	}
	saved := c.lookupProps
	c.nesting--
	c.setLookupProps(lookupProps(lk))
	ok := c.applySubtables(lk)
	c.setLookupProps(saved)
	c.nesting++
	return ok
}

func (c *otApply) applyGSUB(t int, st []byte) bool {
	b := c.b
	g := int(b.cur().cp)
	switch t {
	case 1:
		ci := coverage(sub(st, u16(st, 2)), g)
		if ci < 0 {
			return false
		}
		switch u16(st, 0) {
		case 1:
			c.replaceGlyph(rune((g + u16(st, 4)) & 0xffff))
			return true
		case 2:
			if ci >= u16(st, 4) {
				return false
			}
			c.replaceGlyph(rune(u16(st, 6+2*ci)))
			return true
		}
	case 2:
		ci := coverage(sub(st, u16(st, 2)), g)
		if u16(st, 0) != 1 || ci < 0 || ci >= u16(st, 4) {
			return false
		}
		seq := sub(st, u16(st, 6+2*ci))
		return c.multiple(seq, u16(seq, 0))
	case 3:
		ci := coverage(sub(st, u16(st, 2)), g)
		if u16(st, 0) != 1 || ci < 0 || ci >= u16(st, 4) {
			return false
		}
		set := sub(st, u16(st, 6+2*ci))
		n := u16(set, 0)
		if n == 0 || c.lookupMask == 0 {
			return false
		}
		shift := 0
		for c.lookupMask>>shift&1 == 0 {
			shift++
		}
		alt := int((c.lookupMask & b.cur().mask) >> shift)
		if alt > n || alt == 0 {
			return false
		}
		c.replaceGlyph(rune(u16(set, 2+2*(alt-1))))
		return true
	case 4:
		ci := coverage(sub(st, u16(st, 2)), g)
		if u16(st, 0) != 1 || ci < 0 || ci >= u16(st, 4) {
			return false
		}
		set := sub(st, u16(st, 6+2*ci))
		for j := range u16(set, 0) {
			if c.ligature(sub(set, u16(set, 2+2*j))) {
				return true
			}
		}
	case 5:
		return c.context(st)
	case 6:
		return c.chainContext(st)
	case 8:
		return c.reverseChain(st)
	}
	return false
}

func (c *otApply) multiple(seq []byte, n int) bool {
	b := c.b
	switch n {
	case 1:
		c.replaceGlyph(rune(u16(seq, 2)))
		return true
	case 0:
		b.deleteGlyph()
		return true
	}
	var guess uint16
	if b.cur().isLigature() {
		guess = gpBase
	}
	id := b.cur().ligID()
	for i := range n {
		if id == 0 {
			b.cur().setLigForMark(0, uint8(i))
		}
		g := rune(u16(seq, 2+2*i))
		c.setGlyphClass(g, guess, false, true)
		b.outputGlyph(g)
	}
	b.skipGlyph()
	return true
}

func (c *otApply) ligature(lig []byte) bool {
	b := c.b
	if !b.ok {
		return false
	}
	n := u16(lig, 2)
	switch {
	case n == 0:
		return false
	case n == 1:
		c.replaceGlyph(rune(u16(lig, 0)))
		return true
	case n > maxContextLen:
		return false
	}
	ok, end, total := c.matchInput(n, sub(lig, 4), matchGlyph, nil)
	if !ok {
		return false
	}
	c.ligateInput(n, end, rune(u16(lig, 0)), total)
	return true
}

// matchInput matches count glyphs from the current one, the ones after it
// against the values in input; their positions go to matchPos.
func (c *otApply) matchInput(count int, input []byte, k matchKind, data []byte) (bool, int, int) {
	b := c.b
	if count > maxContextLen || count < 1 {
		return false, 0, 0
	}
	c.matchPos = c.matchArr[:count]
	if count == 1 {
		c.matchPos[0] = b.idx
		return true, b.idx + 1, int(b.cur().ligNumComps())
	}
	if count > maxContextLen {
		return false, 0, 0
	}
	s := &c.in
	s.reset(b.idx)
	s.setMatch(k, data)
	total := 0
	firstID, firstComp := b.cur().ligID(), b.cur().ligComp()
	const (
		notChecked = iota
		mayNotSkip
		maySkip
	)
	ligbase := notChecked
	for i := 1; i < count; i++ {
		if !s.next(u16(input, 2*(i-1))) {
			return false, 0, 0
		}
		c.matchPos[i] = s.idx
		g := &b.info[s.idx]
		id, comp := g.ligID(), g.ligComp()
		if firstID != 0 && firstComp != 0 {
			if firstID != id || firstComp != comp {
				if ligbase == notChecked {
					found := false
					o := b.outInfo()
					j := b.outLen
					for j > 0 && o[j-1].ligID() == firstID {
						if o[j-1].ligComp() == 0 {
							j--
							found = true
							break
						}
						j--
					}
					b.maxOps -= b.outLen - j
					if b.maxOps < 0 {
						b.ok = false
					}
					if found && s.maySkip(&o[j]) == skipYes {
						ligbase = maySkip
					} else {
						ligbase = mayNotSkip
					}
				}
				if ligbase == mayNotSkip {
					return false, 0, 0
				}
			}
		} else if id != 0 && comp != 0 && id != firstID {
			return false, 0, 0
		}
		total += int(g.ligNumCompsInLigation())
	}
	total += int(b.cur().ligNumComps())
	c.matchPos[0] = b.idx
	return true, s.idx + 1, total
}

func (c *otApply) ligateInput(count, end int, lig rune, total int) {
	b := c.b
	b.mergeClusters(b.idx, end)
	isBase := b.info[c.matchPos[0]].isBase()
	isMark := b.info[c.matchPos[0]].isMark()
	for i := 1; i < count; i++ {
		if !b.info[c.matchPos[i]].isMark() {
			isBase, isMark = false, false
			break
		}
	}
	isLig := !isBase && !isMark
	var guess uint16
	var id uint8
	if isLig {
		guess = gpLigature
		id = b.nextSerial() & 7
		if id == 0 {
			id = b.nextSerial() & 7
		}
	}
	lastID := b.cur().ligID()
	lastN := int(b.cur().ligNumComps())
	sofar := lastN
	if isLig {
		b.cur().setLigForLigature(id, uint8(total))
		if b.cur().gc == gcMn {
			b.cur().gc = gcLo
		}
	}
	c.setGlyphClass(lig, guess, true, false)
	b.replaceGlyph(lig)
	for i := 1; i < count; i++ {
		for b.idx < c.matchPos[i] && b.ok {
			if isLig {
				comp := int(b.cur().ligComp())
				if comp == 0 {
					comp = lastN
				}
				b.cur().setLigForMark(id, uint8(sofar-lastN+min(comp, lastN)))
			}
			b.nextGlyph()
		}
		if b.idx >= b.n {
			break
		}
		lastID = b.cur().ligID()
		lastN = int(b.cur().ligNumCompsInLigation())
		sofar += lastN
		b.idx++
	}
	if !isMark && lastID != 0 {
		i := b.idx
		for ; i < b.n; i++ {
			if lastID != b.info[i].ligID() {
				break
			}
			comp := int(b.info[i].ligComp())
			if comp == 0 {
				break
			}
			b.info[i].setLigForMark(id, uint8(sofar-lastN+min(comp, lastN)))
		}
		b.maxOps -= i - b.idx
		if b.maxOps < 0 {
			b.ok = false
		}
	}
}

func (c *otApply) matchBacktrack(count int, arr []byte, k matchKind, data []byte) bool {
	if count == 0 {
		return true
	}
	s := &c.ctx
	s.idx = c.b.backtrackLen()
	s.setMatch(k, data)
	for i := range count {
		if !s.prev(u16(arr, 2*i)) {
			return false
		}
	}
	return true
}

func (c *otApply) matchLookahead(count int, arr []byte, k matchKind, data []byte, start int) bool {
	if count == 0 {
		return true
	}
	s := &c.ctx
	s.reset(start - 1)
	s.setMatch(k, data)
	for i := range count {
		if !s.next(u16(arr, 2*i)) {
			return false
		}
	}
	return true
}

// applyLookup applies a rule's lookup records to the count glyphs it
// matched, up to end.
func (c *otApply) applyLookup(count int, records []byte, nRecords, end int) {
	b := c.b
	bl := b.backtrackLen()
	e := bl + end - b.idx
	delta := bl - b.idx
	for j := range count {
		c.matchPos[j] += delta
	}
	for i := 0; i < nRecords && b.ok; i++ {
		idx := u16(records, 4*i)
		if idx >= count {
			b.maxOps--
			if b.maxOps < 0 {
				b.ok = false
			}
			continue
		}
		origLen := b.backtrackLen() + b.lookaheadLen()
		if c.matchPos[idx] >= origLen {
			b.maxOps--
			if b.maxOps < 0 {
				b.ok = false
			}
			continue
		}
		if !b.moveTo(c.matchPos[idx]) || b.maxOps <= 0 {
			break
		}
		if b.idx >= b.n {
			continue
		}
		if !c.recurse(u16(records, 4*i+2)) {
			continue
		}
		newLen := b.backtrackLen() + b.lookaheadLen()
		delta := newLen - origLen
		if delta == 0 {
			continue
		}
		e += delta
		if e < c.matchPos[idx] {
			delta += c.matchPos[idx] - e
			e = c.matchPos[idx]
		}
		next := idx + 1
		if delta > 0 {
			if delta+count > maxContextLen {
				break
			}
		} else {
			delta = max(delta, next-count)
			next -= delta
		}
		if count+delta > len(c.matchPos) {
			c.matchPos = c.matchArr[:count+delta]
		}
		copy(c.matchPos[next+delta:count+delta], c.matchPos[next:count])
		next += delta
		count += delta
		for j := idx + 1; j < next; j++ {
			c.matchPos[j] = c.matchPos[j-1] + 1
		}
		for ; next < count; next++ {
			c.matchPos[next] += delta
		}
	}
	b.moveTo(e)
}

func (c *otApply) contextApply(n int, input []byte, nRecords int, records []byte, k matchKind, data []byte) bool {
	if n > maxContextLen || !c.b.ok {
		return false
	}
	ok, end, _ := c.matchInput(n, input, k, data)
	if !ok {
		return false
	}
	c.applyLookup(n, records, nRecords, end)
	return true
}

func (c *otApply) context(st []byte) bool {
	g := int(c.b.cur().cp)
	switch u16(st, 0) {
	case 1, 2:
		ci := coverage(sub(st, u16(st, 2)), g)
		if ci < 0 {
			return false
		}
		k, data, set := matchGlyph, []byte(nil), []byte(nil)
		if u16(st, 0) == 1 {
			if ci < u16(st, 4) {
				set = sub(st, u16(st, 6+2*ci))
			}
		} else {
			k, data = matchClass, sub(st, u16(st, 4))
			if kl := class(data, g); kl < u16(st, 6) {
				set = sub(st, u16(st, 8+2*kl))
			}
		}
		for r := range u16(set, 0) {
			rule := sub(set, u16(set, 2+2*r))
			n, nr := u16(rule, 0), u16(rule, 2)
			if n == 0 {
				continue
			}
			if c.contextApply(n, sub(rule, 4), nr, sub(rule, 4+2*(n-1)), k, data) {
				return true
			}
		}
	case 3:
		n, nr := u16(st, 2), u16(st, 4)
		if n == 0 || coverage(sub(st, u16(st, 6)), g) < 0 {
			return false
		}
		return c.contextApply(n, sub(st, 8), nr, sub(st, 6+2*n), matchCoverage, st)
	}
	return false
}

func (c *otApply) chainApply(bt []byte, nb int, in []byte, ni int, la []byte, nl int, records []byte, nr int, k [3]matchKind, data [3][]byte) bool {
	b := c.b
	if ni > maxContextLen || !b.ok {
		return false
	}
	ok, end, _ := c.matchInput(ni, in, k[1], data[1])
	if !ok || !c.matchLookahead(nl, la, k[2], data[2], end) || !c.matchBacktrack(nb, bt, k[0], data[0]) {
		return false
	}
	c.applyLookup(ni, records, nr, end)
	return true
}

func (c *otApply) chainContext(st []byte) bool {
	g := int(c.b.cur().cp)
	switch u16(st, 0) {
	case 1, 2:
		ci := coverage(sub(st, u16(st, 2)), g)
		if ci < 0 {
			return false
		}
		var k [3]matchKind
		var data [3][]byte
		var set []byte
		if u16(st, 0) == 1 {
			k = [3]matchKind{matchGlyph, matchGlyph, matchGlyph}
			if ci < u16(st, 4) {
				set = sub(st, u16(st, 6+2*ci))
			}
		} else {
			k = [3]matchKind{matchClass, matchClass, matchClass}
			data = [3][]byte{sub(st, u16(st, 4)), sub(st, u16(st, 6)), sub(st, u16(st, 8))}
			if kl := class(data[1], g); kl < u16(st, 10) {
				set = sub(st, u16(st, 12+2*kl))
			}
		}
		for r := range u16(set, 0) {
			rule := sub(set, u16(set, 2+2*r))
			nb := u16(rule, 0)
			p := 2 + 2*nb
			ni := u16(rule, p)
			if ni == 0 {
				continue
			}
			in := sub(rule, p+2)
			p += 2 + 2*(ni-1)
			nl := u16(rule, p)
			la := sub(rule, p+2)
			p += 2 + 2*nl
			nr := u16(rule, p)
			if c.chainApply(sub(rule, 2), nb, in, ni, la, nl, sub(rule, p+2), nr, k, data) {
				return true
			}
		}
	case 3:
		nb := u16(st, 2)
		p := 4 + 2*nb
		ni := u16(st, p)
		if ni == 0 || coverage(sub(st, u16(st, p+2)), g) < 0 {
			return false
		}
		in := sub(st, p+4)
		p += 2 + 2*ni
		nl := u16(st, p)
		la := sub(st, p+2)
		p += 2 + 2*nl
		nr := u16(st, p)
		k := [3]matchKind{matchCoverage, matchCoverage, matchCoverage}
		return c.chainApply(sub(st, 4), nb, in, ni, la, nl, sub(st, p+2), nr, k, [3][]byte{st, st, st})
	}
	return false
}

func (c *otApply) reverseChain(st []byte) bool {
	b := c.b
	ci := coverage(sub(st, u16(st, 2)), int(b.cur().cp))
	if u16(st, 0) != 1 || ci < 0 || c.nesting != maxNesting {
		return false
	}
	nb := u16(st, 4)
	p := 6 + 2*nb
	nl := u16(st, p)
	la := sub(st, p+2)
	p += 2 + 2*nl
	if ci >= u16(st, p) {
		return false
	}
	if c.matchBacktrack(nb, sub(st, 6), matchCoverage, st) && c.matchLookahead(nl, la, matchCoverage, st, b.idx+1) {
		g := rune(u16(st, p+2+2*ci))
		c.setGlyphClass(g, 0, false, false)
		b.cur().cp = g
		return true
	}
	return false
}

func (c *otApply) applyGPOS(t int, st []byte) bool {
	b := c.b
	g := int(b.cur().cp)
	switch t {
	case 1:
		ci := coverage(sub(st, u16(st, 2)), g)
		if ci < 0 {
			return false
		}
		vf := u16(st, 4)
		switch u16(st, 0) {
		case 1:
			c.applyValue(vf, st, 6, &b.pos[b.idx])
		case 2:
			if ci >= u16(st, 6) {
				return false
			}
			c.applyValue(vf, st, 8+ci*valueLen(vf), &b.pos[b.idx])
		default:
			return false
		}
		b.idx++
		return true
	case 2:
		return c.pair(st, g)
	case 3:
		return c.cursive(st, g)
	case 4, 5:
		mi := coverage(sub(st, u16(st, 2)), g)
		if u16(st, 0) != 1 || mi < 0 {
			return false
		}
		base := c.findBase(sub(st, u16(st, 4)), t == 5)
		if base < 0 {
			return false
		}
		bi := coverage(sub(st, u16(st, 4)), int(b.info[base].cp))
		if bi < 0 {
			return false
		}
		matrix := sub(st, u16(st, 10))
		if t == 5 {
			la := matrix
			if bi >= u16(la, 0) {
				return false
			}
			matrix = sub(la, u16(la, 2+2*bi))
			comps := u16(matrix, 0)
			if comps == 0 {
				return false
			}
			id, markID, markComp := b.info[base].ligID(), b.cur().ligID(), int(b.cur().ligComp())
			if id != 0 && id == markID && markComp > 0 {
				bi = min(comps, markComp) - 1
			} else {
				bi = comps - 1
			}
		}
		return c.markApply(sub(st, u16(st, 8)), mi, bi, matrix, u16(st, 6), base)
	case 6:
		mi := coverage(sub(st, u16(st, 2)), g)
		if u16(st, 0) != 1 || mi < 0 {
			return false
		}
		s := &c.in
		s.idx = b.idx
		s.props = c.lookupProps &^ lfIgnoreFlags
		if !s.prev(0) {
			return false
		}
		j := s.idx
		if !b.info[j].isMark() {
			return false
		}
		id1, id2 := b.cur().ligID(), b.info[j].ligID()
		c1, c2 := b.cur().ligComp(), b.info[j].ligComp()
		good := id1 == id2 && (id1 == 0 || c1 == c2) || id1 != id2 && (id1 > 0 && c1 == 0 || id2 > 0 && c2 == 0)
		if !good {
			return false
		}
		m2 := coverage(sub(st, u16(st, 4)), int(b.info[j].cp))
		if m2 < 0 {
			return false
		}
		return c.markApply(sub(st, u16(st, 8)), mi, m2, sub(st, u16(st, 10)), u16(st, 6), j)
	case 7:
		return c.context(st)
	case 8:
		return c.chainContext(st)
	}
	return false
}

// findBase is the glyph before the current one that marks attach to,
// skipping marks, or -1; the cache spares rescanning while the current
// glyph moves on.
func (c *otApply) findBase(cov []byte, lig bool) int {
	b := c.b
	s := &c.in
	s.props = lfIgnoreMarks
	if c.lastUntil > b.idx {
		c.lastUntil, c.lastBase = 0, -1
	}
	j := b.idx
	for ; j > c.lastUntil; j-- {
		m := s.match(&b.info[j-1], 0)
		if m == iterMatch && !c.accept(j-1) && coverage(cov, int(b.info[j-1].cp)) < 0 {
			m = iterSkip
		}
		if m != iterSkip {
			c.lastBase = -1
			if m == iterMatch {
				c.lastBase = j - 1
			}
			break
		}
	}
	b.maxOps -= b.idx - j
	if b.maxOps < 0 {
		b.ok = false
		return -1
	}
	c.lastUntil = b.idx
	return c.lastBase
}

// accept reports whether marks may attach to glyph i: only the first of
// what a multiple substitution made.
func (c *otApply) accept(i int) bool {
	info := c.b.info
	g := &info[i]
	if !g.multiplied() || g.ligComp() == 0 || i == 0 {
		return true
	}
	p := &info[i-1]
	return p.isMark() || !p.multiplied() || g.ligID() != p.ligID() || g.ligComp() != p.ligComp()+1
}

func (c *otApply) markApply(marks []byte, mi, row int, matrix []byte, cols, glyph int) bool {
	b := c.b
	var markAnchor []byte
	class := 0
	if mi < u16(marks, 0) {
		class = u16(marks, 2+4*mi)
		markAnchor = sub(marks, u16(marks, 2+4*mi+2))
	}
	if row >= u16(matrix, 0) || class >= cols {
		return false
	}
	off := u16(matrix, 2+2*(row*cols+class))
	if off == 0 {
		return false
	}
	glyphAnchor := sub(matrix, off)
	mx, my := c.f.anchor(markAnchor)
	gx, gy := c.f.anchor(glyphAnchor)
	cross := c.crossOffset(glyph)
	p := &b.pos[b.idx]
	if chain := glyph - b.idx; chain >= -32768 && chain <= 32767 {
		p.chain = int16(chain)
		p.attach = attachMark
		p.xOff = c.scaled(gx - mx)
		p.yOff = c.scaled(gy-my) + cross
		b.attached = true
	}
	b.idx++
	return true
}

func (c *otApply) scaled(v float32) float32 { return float32(v * c.scale) }

// crossOffset is the y offset of glyph i and the cursive chain it hangs
// from.
func (c *otApply) crossOffset(i int) float32 {
	pos := c.b.pos
	off := pos[i].yOff
	for n := 1; n < c.b.n && pos[i].attach&attachCursive != 0; n++ {
		ch := int(pos[i].chain)
		if ch == 0 {
			break
		}
		p := i + ch
		if p < 0 || p >= c.b.n {
			break
		}
		i = p
		off += pos[i].yOff
	}
	return off
}

func valueLen(vf int) int {
	n := 0
	for v := vf & 0xffff; v != 0; v &= v - 1 {
		n += 2
	}
	return n
}

// applyValue adds the value record of format vf at off in b to p, and
// reports whether it is not zero. Its device tables, at offsets from b,
// add their variation deltas at the font's location, as HarfBuzz's do.
func (c *otApply) applyValue(vf int, b []byte, off int, p *glyphPos) bool {
	ret := false
	val := func() float32 {
		v := int16(u16(b, off))
		off += 2
		ret = ret || v != 0
		return c.scaled(float32(v))
	}
	if vf&1 != 0 {
		p.xOff += val()
	}
	if vf&2 != 0 {
		p.yOff += val()
	}
	if vf&4 != 0 {
		p.xAdv += val()
	}
	if vf&8 != 0 {
		off += 2
	}
	if vf&0xF0 == 0 || c.f.coords == nil {
		return ret
	}
	dev := func() float32 {
		o := u16(b, off)
		off += 2
		ret = ret || o != 0
		return c.scaled(c.f.deviceDelta(sub(b, o)))
	}
	if vf&0x10 != 0 {
		p.xOff += dev()
	}
	if vf&0x20 != 0 {
		p.yOff += dev()
	}
	if vf&0x40 != 0 {
		p.xAdv += dev()
	}
	return ret
}

func (c *otApply) pair(st []byte, g int) bool {
	b := c.b
	ci := coverage(sub(st, u16(st, 2)), g)
	if ci < 0 {
		return false
	}
	s := &c.in
	s.idx = b.idx
	if !s.next(0) {
		return false
	}
	second := s.idx
	g2 := int(b.info[second].cp)
	vf1, vf2 := u16(st, 4), u16(st, 6)
	len1, len2 := valueLen(vf1), valueLen(vf2)
	switch u16(st, 0) {
	case 1:
		if ci >= u16(st, 8) {
			return false
		}
		set := sub(st, u16(st, 10+2*ci))
		size := 2 + len1 + len2
		lo, hi := 0, u16(set, 0)
		for lo < hi {
			m := (lo + hi) / 2
			r := 2 + size*m
			switch v := u16(set, r); {
			case g2 < v:
				hi = m
			case g2 > v:
				lo = m + 1
			default:
				c.applyValue(vf1, set, r+2, &b.pos[b.idx])
				c.applyValue(vf2, set, r+2+len1, &b.pos[second])
				if len2 != 0 {
					second++
				}
				b.idx = second
				return true
			}
		}
		return false
	case 2:
		k1 := class(sub(st, u16(st, 8)), g)
		k2 := class(sub(st, u16(st, 10)), g2)
		n1, n2 := u16(st, 12), u16(st, 14)
		if k1 >= n1 || k2 >= n2 {
			return false
		}
		r := 16 + (k1*n2+k2)*(len1+len2)
		c.applyValue(vf1, st, r, &b.pos[b.idx])
		c.applyValue(vf2, st, r+len1, &b.pos[second])
		if len2 != 0 {
			second++
		}
		b.idx = second
		return true
	}
	return false
}

func (c *otApply) cursive(st []byte, g int) bool {
	b := c.b
	if u16(st, 0) != 1 {
		return false
	}
	record := func(gl int) (entry, exit []byte) {
		ci := coverage(sub(st, u16(st, 2)), gl)
		if ci < 0 || ci >= u16(st, 4) {
			return nil, nil
		}
		return sub(st, u16(st, 6+4*ci)), sub(st, u16(st, 8+4*ci))
	}
	entry, _ := record(g)
	if entry == nil {
		return false
	}
	s := &c.in
	s.idx = b.idx
	if !s.prev(0) {
		return false
	}
	i := s.idx
	_, exit := record(int(b.info[i].cp))
	if exit == nil {
		return false
	}
	j := b.idx
	pos := b.pos
	exitX, exitY := c.f.anchor(exit)
	entryX, entryY := c.f.anchor(entry)
	exitX, exitY, entryX, entryY = c.scaled(exitX), c.scaled(exitY), c.scaled(entryX), c.scaled(entryY)
	if b.rtl {
		d := exitX + pos[i].xOff
		pos[i].xAdv -= d
		pos[i].xOff -= d
		pos[j].xAdv = entryX + pos[j].xOff
	} else {
		pos[i].xAdv = exitX + pos[i].xOff
		d := entryX + pos[j].xOff
		pos[j].xAdv -= d
		pos[j].xOff -= d
	}
	child, parent := i, j
	yOff := entryY - exitY
	if c.lookupProps&lfRightToLeft == 0 {
		child, parent = parent, child
		yOff = -yOff
	}
	c.reverseCursive(child, parent, 0)
	if chain := parent - child; chain >= -32768 && chain <= 32767 {
		pos[child].chain = int16(chain)
		pos[child].attach = attachCursive
		b.attached = true
		pos[child].yOff = yOff
		if int(pos[parent].chain) == -chain {
			pos[parent].chain = 0
			pos[parent].yOff = 0
		}
	}
	b.idx++
	return true
}

func (c *otApply) reverseCursive(i, parent, depth int) {
	pos := c.b.pos
	if depth > maxNesting {
		return
	}
	ch, typ := int(pos[i].chain), pos[i].attach
	if ch == 0 || typ&attachCursive == 0 {
		return
	}
	pos[i].chain = 0
	j := i + ch
	if j < 0 || j >= c.b.n || j == parent {
		return
	}
	if -ch < -32768 || -ch > 32767 {
		return
	}
	c.reverseCursive(j, parent, depth+1)
	pos[j].yOff = -pos[i].yOff
	pos[j].chain = int16(-ch)
	pos[j].attach = typ
}
