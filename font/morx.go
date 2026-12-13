package font

// Apple's extended glyph metamorphosis table, morx, which HarfBuzz applies
// in place of GSUB to a font that has it and no GSUB
// (hb-aat-layout-morx-table.hh): Apple Color Emoji forms its emoji
// sequences with it. Its noncontextual, contextual and ligature subtables
// are run; insertion and rearrangement ones are skipped.

// deletedGlyph is the glyph a ligature leaves in place of the components
// after its first, removed once the table has run.
const deletedGlyph = 0xffff

// State machine classes every table has.
const (
	classEndOfText  = 0
	classOutOfBound = 1
	classDeleted    = 2
)

// morx subtable coverage bits.
const (
	morxVertical      = 0x80000000
	morxBackwards     = 0x40000000
	morxAllDirections = 0x20000000
	morxLogical       = 0x10000000
)

// aatLookup is the value of glyph g in the AAT lookup table t, as
// HarfBuzz's Lookup::get_value finds it: formats 0, 2, 4, 6 and 8.
func aatLookup(t []byte, g, numGlyphs int) (uint16, bool) {
	if len(t) < 2 {
		return 0, false
	}
	switch be.Uint16(t) {
	case 0:
		if g >= numGlyphs || 2+2*g+2 > len(t) {
			return 0, false
		}
		return be.Uint16(t[2+2*g:]), true
	case 2:
		u := aatSearch(t, g, 2)
		if u == nil || len(u) < 6 {
			return 0, false
		}
		return be.Uint16(u[4:]), true
	case 4:
		u := aatSearch(t, g, 2)
		if u == nil || len(u) < 6 {
			return 0, false
		}
		v := int(be.Uint16(u[4:])) + 2*(g-int(be.Uint16(u[2:])))
		if v+2 > len(t) {
			return 0, false
		}
		return be.Uint16(t[v:]), true
	case 6:
		u := aatSearch(t, g, 1)
		if u == nil || len(u) < 4 {
			return 0, false
		}
		return be.Uint16(u[2:]), true
	case 8:
		if len(t) < 6 {
			return 0, false
		}
		first, n := int(be.Uint16(t[2:])), int(be.Uint16(t[4:]))
		if g < first || g >= first+n || 6+2*(g-first)+2 > len(t) {
			return 0, false
		}
		return be.Uint16(t[6+2*(g-first):]), true
	}
	return 0, false
}

// aatSearch is the unit of the binary search array after lookup t's format
// that holds glyph g: a segment of glyphs from its second word to its
// first if words is 2, else a single glyph, its first word.
// VarSizedBinSearchArrayOf leaves out a last unit of 0xFFFF words.
func aatSearch(t []byte, g, words int) []byte {
	if len(t) < 12 {
		return nil
	}
	size, n := int(be.Uint16(t[2:])), int(be.Uint16(t[4:]))
	units := t[12:]
	if size < 2*words || n > len(units)/max(size, 1) {
		return nil
	}
	if n > 0 {
		last := units[(n-1)*size:]
		term := true
		for w := range words {
			term = term && be.Uint16(last[2*w:]) == 0xffff
		}
		if term {
			n--
		}
	}
	lo, hi := 0, n
	for lo < hi {
		m := (lo + hi) / 2
		u := units[m*size : (m+1)*size]
		first, last := int(be.Uint16(u)), int(be.Uint16(u))
		if words == 2 {
			first = int(be.Uint16(u[2:]))
		}
		switch {
		case g < first:
			hi = m
		case g > last:
			lo = m + 1
		default:
			return u
		}
	}
	return nil
}

// stateTable is an extended state table: its classes, class lookup, state
// array and entries, each entry newState, flags and extra bytes.
type stateTable struct {
	nClasses          int
	classes           []byte
	states, entries   []byte
	entrySize, glyphs int
}

func newStateTable(t []byte, extra, glyphs int) (stateTable, bool) {
	if len(t) < 16 {
		return stateTable{}, false
	}
	n := int(be.Uint32(t))
	c, s, e := int(be.Uint32(t[4:])), int(be.Uint32(t[8:])), int(be.Uint32(t[12:]))
	if n < 4 || n > 0xffff || c < 0 || c >= len(t) || s < 0 || s >= len(t) || e < 0 || e >= len(t) {
		return stateTable{}, false
	}
	return stateTable{nClasses: n, classes: t[c:], states: t[s:], entries: t[e:], entrySize: 4 + extra, glyphs: glyphs}, true
}

func (st *stateTable) class(g rune) int {
	if g == deletedGlyph {
		return classDeleted
	}
	if v, ok := aatLookup(st.classes, int(g), st.glyphs); ok {
		return int(v)
	}
	return classOutOfBound
}

// entry is the entry for class k in state s: its new state, flags and
// extra data, or ok false past the table's end.
func (st *stateTable) entry(s, k int) (next int, flags uint16, data []byte, ok bool) {
	if k >= st.nClasses {
		k = classOutOfBound
	}
	i := 2 * (s*st.nClasses + k)
	if i < 0 || i+2 > len(st.states) {
		return 0, 0, nil, false
	}
	e := int(be.Uint16(st.states[i:])) * st.entrySize
	if e+st.entrySize > len(st.entries) {
		return 0, 0, nil, false
	}
	d := st.entries[e : e+st.entrySize]
	return int(be.Uint16(d)), be.Uint16(d[2:]), d[4:], true
}

const morxDontAdvance = 0x4000

// drive runs st over b from the start of text, as StateTableDriver::drive
// does, calling transition with each entry; out drives through the output
// buffer, which the ligature subtable moves about.
func (st *stateTable) drive(b *otBuffer, out bool, transition func(flags uint16, data []byte)) {
	if out {
		b.clearOutput()
	}
	state := 0
	for b.idx = 0; b.ok; {
		k := classEndOfText
		if b.idx < b.n {
			k = st.class(b.cur().cp)
		}
		next, flags, data, ok := st.entry(state, k)
		if !ok {
			break
		}
		transition(flags, data)
		state = next
		if b.idx >= b.n {
			break
		}
		if flags&morxDontAdvance == 0 {
			b.nextGlyph()
		} else if b.maxOps--; b.maxOps <= 0 {
			b.ok = false
		}
	}
	if out {
		b.sync()
	}
}

// replaceInPlace makes glyph i of b g.
func (s *Shaper) replaceInPlace(f *Font, i int, g uint16) {
	s.b.info[i].cp = rune(g)
	s.b.info[i].props = f.gdef.props(int(g))
}

// noncontextual substitutes each glyph its lookup t maps.
func (s *Shaper) noncontextual(f *Font, t []byte) {
	b := &s.b
	for i := range b.n {
		if g, ok := aatLookup(t, int(b.info[i].cp), f.numGlyphs); ok {
			s.replaceInPlace(f, i, g)
		}
	}
}

// contextual runs contextual subtable t: an entry substitutes the marked
// glyph, the current one, or both, through lookups of its list.
func (s *Shaper) contextual(f *Font, t []byte) {
	st, ok := newStateTable(t, 4, f.numGlyphs)
	if !ok || len(t) < 20 {
		return
	}
	so := int(be.Uint32(t[16:]))
	if so < 0 || so >= len(t) {
		return
	}
	subs := t[so:]
	lookup := func(i int, g rune) (uint16, bool) {
		if 4*i+4 > len(subs) {
			return 0, false
		}
		o := int(be.Uint32(subs[4*i:]))
		if o < 0 || o >= len(subs) {
			return 0, false
		}
		return aatLookup(subs[o:], int(g), f.numGlyphs)
	}
	b := &s.b
	markSet, mark := false, 0
	st.drive(b, false, func(flags uint16, data []byte) {
		if b.idx == b.n && !markSet {
			return
		}
		mi, ci := be.Uint16(data), be.Uint16(data[2:])
		if mi != 0xffff || ci != 0xffff {
			if flags&morxDontAdvance != 0 {
				if b.maxOps -= 64; b.maxOps <= 0 {
					b.ok = false
					return
				}
			}
			if mi != 0xffff && mark < b.n {
				if g, ok := lookup(int(mi), b.info[mark].cp); ok {
					s.replaceInPlace(f, mark, g)
				}
			}
			if i := min(b.idx, b.n-1); ci != 0xffff && i >= 0 {
				if g, ok := lookup(int(ci), b.info[i].cp); ok {
					s.replaceInPlace(f, i, g)
				}
			}
		}
		if flags&0x8000 != 0 {
			markSet, mark = true, b.idx
		}
	})
}

// maxLigComponents is how many component positions a ligature subtable
// keeps, HB_MAX_CONTEXT_LENGTH.
const maxLigComponents = 64

// ligature runs ligature subtable t: entries push glyphs as components,
// and actions pop them, summing component table values into a ligature
// table index, store the ligature in place of the first component popped
// and delete the rest.
func (s *Shaper) ligature(f *Font, t []byte) {
	st, ok := newStateTable(t, 2, f.numGlyphs)
	if !ok || len(t) < 28 {
		return
	}
	ao, co, lo := int(be.Uint32(t[16:])), int(be.Uint32(t[20:])), int(be.Uint32(t[24:]))
	if ao < 0 || ao >= len(t) || co < 0 || co >= len(t) || lo < 0 || lo >= len(t) {
		return
	}
	actions, components, ligatures := t[ao:], t[co:], t[lo:]
	b := &s.b
	var pos [maxLigComponents]int
	n := 0
	st.drive(b, true, func(flags uint16, data []byte) {
		if flags&0x8000 != 0 {
			if n > 0 && pos[(n-1)%maxLigComponents] == b.outLen {
				n--
			}
			pos[n%maxLigComponents] = b.outLen
			n++
		}
		if flags&0x2000 == 0 || n == 0 || b.idx >= b.n {
			return
		}
		if flags&morxDontAdvance != 0 {
			if b.maxOps -= 16; b.maxOps <= 0 {
				return
			}
		}
		end := b.outLen
		cursor := n
		a := 4 * int(be.Uint16(data))
		lig := 0
		for {
			if cursor == 0 {
				n = 0
				break
			}
			cursor--
			if !b.moveTo(pos[cursor%maxLigComponents]) || b.idx >= b.n {
				return
			}
			if a+4 > len(actions) {
				break
			}
			action := be.Uint32(actions[a:])
			off := action & 0x3fffffff
			if off&0x20000000 != 0 {
				off |= 0xc0000000
			}
			ci := 2 * int(uint32(b.cur().cp)+off)
			if ci < 0 || ci+2 > len(components) {
				break
			}
			lig += int(be.Uint16(components[ci:]))
			if action&0xc0000000 != 0 {
				li := 2 * lig
				if li < 0 || li+2 > len(ligatures) {
					break
				}
				g := be.Uint16(ligatures[li:])
				b.cur().props = f.gdef.props(int(g))
				b.replaceGlyph(rune(g))
				ligEnd := pos[(n-1)%maxLigComponents] + 1
				for n-1 > cursor {
					n--
					if !b.moveTo(pos[n%maxLigComponents]) || b.idx >= b.n {
						return
					}
					b.replaceGlyph(deletedGlyph)
				}
				if !b.moveTo(ligEnd) {
					return
				}
				b.mergeOutClusters(pos[cursor%maxLigComponents], b.outLen)
			}
			a += 4
			if action&0x80000000 != 0 {
				break
			}
		}
		b.moveTo(end)
	})
}

// AAT feature types and settings Chrome's shaping asks for, as HarfBuzz
// maps OpenType features to them: rlig, liga, clig and calt.
const (
	aatLigatures   = 1
	aatContextual  = 36
	aatRequiredOn  = 0
	aatCommonOn    = 2
	aatCommonOff   = 3
	aatContextOn   = 18
	aatContextOff  = 19
	aatAlternateOn = 0
	aatAlternateOf = 1
)

// morxFeatures is the (type, setting) pairs plan p asks the font for,
// those of a type its feat table names.
func (f *Font) morxFeatures(p *shapePlan) [][2]uint16 {
	liga, clig, calt := uint16(aatCommonOn), uint16(aatContextOn), uint16(aatAlternateOn)
	if p.key.noLiga {
		liga, clig = aatCommonOff, aatContextOff
	}
	if p.key.noCalt {
		calt = aatAlternateOf
	}
	var fs [][2]uint16
	for _, x := range [][2]uint16{{aatLigatures, aatRequiredOn}, {aatLigatures, liga}, {aatLigatures, clig}, {aatContextual, calt}} {
		if f.featNames(x[0]) {
			fs = append(fs, x)
		}
	}
	return fs
}

// featNames reports whether the font's feat table has feature type t.
func (f *Font) featNames(t uint16) bool {
	ft := f.feat
	if len(ft) < 12 {
		return false
	}
	n := int(be.Uint16(ft[4:]))
	for i := 0; i < n && 12+12*i+12 <= len(ft); i++ {
		if be.Uint16(ft[12+12*i:]) == t {
			return true
		}
	}
	return false
}

// applyMorx runs the font's morx chains over the buffer, as
// hb_aat_layout_substitute does, then removes the glyphs ligatures
// deleted.
func (s *Shaper) applyMorx(f *Font, p *shapePlan) {
	m := f.morx
	if len(m) < 8 || be.Uint16(m) < 2 {
		return
	}
	asked := f.morxFeatures(p)
	b := &s.b
	off := 8
	for range int(be.Uint32(m[4:])) {
		if off+16 > len(m) || !b.ok {
			break
		}
		ch := m[off:]
		length, nf, ns := int(be.Uint32(ch[4:])), int(be.Uint32(ch[8:])), int(be.Uint32(ch[12:]))
		if length < 16 || length > len(ch) || nf > (length-16)/12 {
			break
		}
		ch = ch[:length]
		flags := be.Uint32(ch)
		for i := range nf {
			fe := ch[16+12*i:]
			t, set := be.Uint16(fe), be.Uint16(fe[2:])
			for _, a := range asked {
				if a == [2]uint16{t, set} {
					flags = flags&be.Uint32(fe[8:]) | be.Uint32(fe[4:])
					break
				}
			}
		}
		q := 16 + 12*nf
		for range ns {
			if q+12 > len(ch) || !b.ok {
				break
			}
			sl := int(be.Uint32(ch[q:]))
			if sl < 12 || sl > len(ch)-q {
				break
			}
			sub := ch[q : q+sl]
			q += sl
			cov := be.Uint32(sub[4:])
			if be.Uint32(sub[8:])&flags == 0 || cov&morxAllDirections == 0 && cov&morxVertical != 0 {
				continue
			}
			reverse := cov&morxBackwards != 0
			if cov&morxLogical == 0 {
				reverse = reverse != b.rtl
			}
			if reverse {
				b.reverseRange(0, b.n)
			}
			switch body := sub[12:]; cov & 0xff {
			case 1:
				s.contextual(f, body)
			case 2:
				s.ligature(f, body)
			case 4:
				s.noncontextual(f, body)
			}
			if reverse {
				b.reverseRange(0, b.n)
			}
		}
		off += length
	}
	s.removeDeleted()
}

// removeDeleted removes the glyphs ligatures deleted, merging their
// clusters into a neighbour's, as hb_aat_layout_remove_deleted_glyphs.
func (s *Shaper) removeDeleted() {
	b := &s.b
	info := b.info
	j := 0
	for i := 0; i < b.n; i++ {
		if info[i].cp == deletedGlyph {
			cluster := info[i].cluster
			if i+1 < b.n && cluster == info[i+1].cluster {
				continue
			}
			if j > 0 {
				if old := info[j-1].cluster; cluster < old {
					for k := j; k > 0 && info[k-1].cluster == old; k-- {
						info[k-1].cluster = cluster
					}
				}
				continue
			}
			if i+1 < b.n {
				b.mergeClusters(i, i+2)
			}
			continue
		}
		if j != i {
			info[j] = info[i]
		}
		j++
	}
	b.n = j
}
