package layout

import (
	"encoding/binary"
	"unicode/utf8"

	"github.com/samyfodil/avrid/bidi"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// The paragraphs of an inline formatting context, which forced breaks end,
// have their embedding levels resolved by the Unicode Bidirectional
// Algorithm (UAX #9) before their lines are broken: inline boxes with
// unicode-bidi other than normal enter and leave embeddings, overrides and
// isolates as the formatting characters Blink brackets them with, and those
// characters in text do the same. Each line then applies rule L1 and is
// reordered (L2). Frags stay in logical order and only take visual x
// positions; words are split where the level changes, and words at an odd
// level are drawn with their characters reversed and mirrored.

type bidiType = bidi.Class

const (
	bL   = bidi.L
	bR   = bidi.R
	bAL  = bidi.AL
	bEN  = bidi.EN
	bES  = bidi.ES
	bET  = bidi.ET
	bAN  = bidi.AN
	bCS  = bidi.CS
	bNSM = bidi.NSM
	bBN  = bidi.BN
	bB   = bidi.B
	bS   = bidi.S
	bWS  = bidi.WS
	bON  = bidi.ON
	// bIso is not a Unicode type: it marks an isolate initiator or PDI,
	// which rules N1 and N2 treat as a neutral.
	bIso = bidi.ON + 1
)

func bidiClass(r rune) bidiType { return bidi.Lookup(r) }

// bidiUnit is a character of item f (of frag f on a line): a byte range of
// a word, or the whole of a space, tab, atomic or isolating inline box end.
// Explicit formatting characters and other BN characters are units of type
// BN that rule X9 leaves out of the resolution.
type bidiUnit struct {
	f         int32
	off, n    uint16
	typ, orig bidiType
	level     uint8
	x         uint8 // its explicit embedding level
	iso       uint8 // isoOpen or isoClose for an isolate's ends
	br        uint8 // a paired bracket: 2k-1 opening pair k, 2k closing it
	pair      int32 // the index of its matching bracket, -1 if none
	match     int32 // an isolate end's other end, from the paragraph start, -1 if none
}

const (
	isoOpen = 1 + iota
	isoClose
)

// maxBidiDepth is the deepest explicit embedding level.
const maxBidiDepth = 125

// bidiStatus is an entry of the directional status stack: an embedding
// level, the type an override gives its characters (bON if none), and
// whether an isolate started it.
type bidiStatus struct {
	level    uint8
	override bidiType
	isolate  bool
}

// bidiStack is the state of rules X1 to X8: the directional status stack,
// the overflow counters, and the isolate initiators waiting for a PDI.
type bidiStack struct {
	st                      [maxBidiDepth + 2]bidiStatus
	n                       int
	overIso, overEmb, valid int
	open                    [maxBidiDepth + 2]int32
	depth                   int
}

func (x *bidiStack) reset(para uint8) {
	x.st[0] = bidiStatus{level: para, override: bON}
	x.n, x.overIso, x.overEmb, x.valid, x.depth = 1, 0, 0, 0, 0
}

func (x *bidiStack) top() bidiStatus { return x.st[x.n-1] }

// push applies rules X2 to X5c: an embedding, override (ov L or R) or
// isolate of direction rtl.
func (x *bidiStack) push(rtl, isolate bool, ov bidiType) {
	lvl := (x.st[x.n-1].level + 2) &^ 1
	if rtl {
		lvl = (x.st[x.n-1].level + 1) | 1
	}
	if lvl <= maxBidiDepth && x.overIso == 0 && x.overEmb == 0 {
		if isolate {
			x.valid++
		}
		x.st[x.n] = bidiStatus{level: lvl, override: ov, isolate: isolate}
		x.n++
		return
	}
	if isolate {
		x.overIso++
	} else if x.overIso == 0 {
		x.overEmb++
	}
}

// pdf applies rule X7.
func (x *bidiStack) pdf() {
	switch {
	case x.overIso > 0:
	case x.overEmb > 0:
		x.overEmb--
	case !x.st[x.n-1].isolate && x.n >= 2:
		x.n--
	}
}

// pdi applies rule X6a's pops.
func (x *bidiStack) pdi() {
	switch {
	case x.overIso > 0:
		x.overIso--
	case x.valid > 0:
		x.overEmb = 0
		for !x.st[x.n-1].isolate {
			x.n--
		}
		x.n--
		x.valid--
	}
}

// rtlRune reports whether r is of a right-to-left type or an explicit
// formatting character: a paragraph without one in a left-to-right block
// needs no reordering.
func rtlRune(r rune) bool {
	switch t := bidiClass(r); t {
	case bR, bAL, bAN:
		return true
	}
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// needsBidi reports whether a line of container style cs holding frags
// may need reordering.
func (e *engine) needsBidi(frags []frag, cs *style.Style) bool {
	if cs.RTL() {
		return true
	}
	for i := range frags {
		switch frags[i].kind {
		case itemOpen, itemClose:
			if e.style(frags[i].style).RTL() {
				return true
			}
		case itemWord, itemSpace:
			// Text in a right to left inline box opened on a line before.
			if s := e.style(frags[i].style); s.RTL() || s.Align&style.AlignOverrideRTL != 0 {
				return true
			}
		}
		if frags[i].kind == itemWord && e.rtlText(e.bytes(frags[i].text, frags[i].n)) {
			return true
		}
	}
	return false
}

// rtlText reports whether t holds a right-to-left or formatting character.
func (e *engine) rtlText(t []byte) bool {
	if ascii(t) {
		return false
	}
	for j := 0; j < len(t); {
		if t[j] < 0xD6 {
			j++
			continue
		}
		r, n := utf8.DecodeRune(t[j:])
		if rtlRune(r) {
			return true
		}
		j += n
	}
	return false
}

// bidiParas resolves the embedding levels of the paragraphs of items
// [from, to), the inline content of container style cs, unless none can
// need reordering. It reports whether it did: then e.pfirst from pbase
// holds each item's first unit in e.punits and one entry more, and e.ppara
// from its length before each paragraph's level.
func (e *engine) bidiParas(cs *style.Style, from, to int) bool {
	need := cs.RTL() || cs.Bidi != style.BidiNormal
	for i := from; i < to && !need; i++ {
		it := e.items.At(i)
		switch it.kind {
		case itemOpen, itemClose:
			need = e.style(it.style).RTL()
		case itemWord, itemSpace:
			s := e.style(it.style)
			need = s.RTL() || s.Align&style.AlignOverrideRTL != 0 || it.kind == itemWord && e.rtlText(e.bytes(it.text, it.n))
		}
	}
	if !need {
		return false
	}
	if e.punits.Cap() == 0 {
		e.punits = pagemem.NewVec[bidiUnit](e.scratch, 256)
		e.pfirst = pagemem.NewVec[int32](e.scratch, 64)
		e.ppara = pagemem.NewVec[uint8](e.scratch, 8)
		e.bopen = pagemem.NewVec[int32](e.scratch, 16)
		e.bidx = pagemem.NewVec[int32](e.scratch, 64)
		e.bseq = pagemem.NewVec[bidiUnit](e.scratch, 64)
		e.bunits = pagemem.NewVec[bidiUnit](e.scratch, 64)
		e.border = pagemem.NewVec[int32](e.scratch, 64)
		e.vline = pagemem.NewVec[frag](e.scratch, 64)
	}
	var x bidiStack
	o0 := e.bopen.Len()
	pstart := e.punits.Len()
	para := e.paraLevel(cs, from, to, 0)
	e.ppara.Push(para)
	x.reset(para)
	if cs.Bidi == style.BidiOverride || cs.Bidi == style.BidiIsolateOverride {
		x.push(cs.RTL(), false, dirType(cs.RTL()))
	}
	add := func(item int, c bidiType, off, size int, br uint8) *bidiUnit {
		top := x.top()
		t := c
		if top.override != bON && c != bBN {
			t, br = top.override, 0
		}
		e.punits.Push(bidiUnit{f: int32(item), off: uint16(off), n: uint16(size), typ: t, orig: c, level: top.level, x: top.level, br: br, pair: -1, match: -1})
		return e.punits.Last()
	}
	initiator := func(item, off int, rtl bool) {
		u := add(item, bIso, off, 0, 0)
		u.iso = isoOpen
		if u.typ == bIso {
			u.typ = bON
		}
		if x.depth < len(x.open) {
			x.open[x.depth] = int32(e.punits.Len() - 1)
		}
		x.depth++
		x.push(rtl, true, bON)
	}
	pdi := func(item, off int) {
		x.pdi()
		u := add(item, bIso, off, 0, 0)
		u.iso = isoClose
		if u.typ == bIso {
			u.typ = bON
		}
		if x.depth > 0 {
			x.depth--
			if x.depth < len(x.open) {
				o := x.open[x.depth]
				u.match = o - int32(pstart)
				e.punits.At(int(o)).match = int32(e.punits.Len() - 1 - pstart)
			}
		}
	}
	// enter starts inline box item i as the formatting characters Blink
	// brackets its content with.
	enter := func(i int) {
		s := e.style(e.items.At(i).style)
		rtl := s.RTL()
		switch s.Bidi {
		case style.BidiEmbed:
			x.push(rtl, false, bON)
		case style.BidiOverride:
			x.push(rtl, false, dirType(rtl))
		case style.BidiIsolate:
			initiator(i, 0, rtl)
		case style.BidiPlaintext, style.BidiIsolateOverride:
			initiator(i, 0, e.firstStrong(i+1, 0, to, 0, true))
			if s.Bidi == style.BidiIsolateOverride {
				x.push(rtl, false, dirType(rtl))
			}
		}
	}
	for i := from; i < to; i++ {
		e.pfirst.Push(int32(e.punits.Len()))
		it := e.items.At(i)
		switch it.kind {
		case itemWord:
			t := e.bytes(it.text, it.n)
			for off := 0; off < len(t) && off < 1<<16-4; {
				r, size := utf8.DecodeRune(t[off:])
				switch r {
				case 0x202a, 0x202b, 0x202d, 0x202e:
					add(i, bBN, off, size, 0)
					ov := bidiType(bON)
					if r >= 0x202d {
						ov = dirType(r == 0x202e)
					}
					x.push(r == 0x202b || r == 0x202e, false, ov)
				case 0x202c:
					add(i, bBN, off, size, 0)
					x.pdf()
				case 0x2066, 0x2067:
					initiator(i, off, r == 0x2067)
				case 0x2068:
					initiator(i, off, e.firstStrong(i, off+size, to, 0, true))
				case 0x2069:
					pdi(i, off)
				default:
					add(i, bidiClass(r), off, size, bracket(r))
				}
				e.punits.Last().n = uint16(size)
				off += size
			}
		case itemSpace:
			add(i, bWS, 0, 0, 0)
		case itemTab:
			add(i, bS, 0, 0, 0)
		case itemAtomic, itemMarker:
			add(i, bON, 0, 0, 0)
		case itemOpen:
			if e.style(it.style).Bidi != style.BidiNormal {
				e.bopen.Push(int32(i))
				enter(i)
			}
		case itemClose:
			if s := e.style(it.style); s.Bidi != style.BidiNormal && e.bopen.Len() > o0 {
				e.bopen.Truncate(e.bopen.Len() - 1)
				if s.Bidi == style.BidiEmbed || s.Bidi == style.BidiOverride || s.Bidi == style.BidiIsolateOverride {
					x.pdf()
				}
				if isolating(s.Bidi) {
					pdi(i, 0)
				}
			}
		case itemBreak:
			// The paragraph ends; the inline boxes open across the break
			// are entered again after it.
			e.resolvePara(e.punits.Slice()[pstart:], para)
			pstart = e.punits.Len()
			depth := 0
			for k := o0; k < e.bopen.Len(); k++ {
				if isolating(e.style(e.items.At(int(*e.bopen.At(k))).style).Bidi) {
					depth++
				}
			}
			para = e.paraLevel(cs, i+1, to, depth)
			e.ppara.Push(para)
			x.reset(para)
			if cs.Bidi == style.BidiOverride || cs.Bidi == style.BidiIsolateOverride {
				x.push(cs.RTL(), false, dirType(cs.RTL()))
			}
			for k := o0; k < e.bopen.Len(); k++ {
				enter(int(*e.bopen.At(k)))
			}
		}
	}
	e.pfirst.Push(int32(e.punits.Len()))
	e.resolvePara(e.punits.Slice()[pstart:], para)
	e.bopen.Truncate(o0)
	return true
}

// paraLevel is the embedding level of the paragraph starting at item i of
// a block of style cs: its direction's, or with unicode-bidi: plaintext
// its first strong character's (rules P2 and P3), depth isolates deep.
func (e *engine) paraLevel(cs *style.Style, i, to, depth int) uint8 {
	rtl := cs.RTL()
	if cs.Bidi == style.BidiPlaintext {
		rtl = e.firstStrong(i, 0, to, depth, false)
	}
	if rtl {
		return 1
	}
	return 0
}

// firstStrong reports whether the first strong character from byte off of
// item i on, before the end of the paragraph and skipping isolates (and,
// if pdi, before the PDI that ends the isolate it is depth deep in), is
// right to left (rules P2 and P3).
func (e *engine) firstStrong(i, off, to, depth int, pdi bool) bool {
	close := func() bool {
		if depth == 0 {
			return pdi
		}
		depth--
		return false
	}
	for ; i < to; i, off = i+1, 0 {
		it := e.items.At(i)
		switch it.kind {
		case itemBreak:
			return false
		case itemOpen:
			if isolating(e.style(it.style).Bidi) {
				depth++
			}
		case itemClose:
			if isolating(e.style(it.style).Bidi) && close() {
				return false
			}
		case itemWord:
			t := e.bytes(it.text, it.n)
			for j := off; j < len(t); {
				r, size := utf8.DecodeRune(t[j:])
				j += size
				switch {
				case r >= 0x2066 && r <= 0x2068:
					depth++
				case r == 0x2069:
					if close() {
						return false
					}
				case depth == 0:
					switch bidiClass(r) {
					case bL:
						return false
					case bR, bAL:
						return true
					}
				}
			}
		}
	}
	return false
}

func isolating(b style.Bidi) bool {
	return b == style.BidiIsolate || b == style.BidiIsolateOverride || b == style.BidiPlaintext
}

func dirType(rtl bool) bidiType {
	if rtl {
		return bR
	}
	return bL
}

// resolvePara resolves the types and levels of paragraph u of level para
// by isolating run sequence (rules X9 and X10), leaving BN units out and
// giving them a neighbor's level.
func (e *engine) resolvePara(u []bidiUnit, para uint8) {
	e.bidx.Truncate(0)
	for k := range u {
		if u[k].orig != bBN {
			e.bidx.Push(int32(k))
		}
	}
	kept := e.bidx.Len()
	// pos maps a unit to its place among the kept ones.
	for range u {
		e.bidx.Push(-1)
	}
	all := e.bidx.Slice()
	keep, pos := all[:kept], all[kept:]
	for p, k := range keep {
		pos[k] = int32(p)
	}
	runEnd := func(p int) int {
		q := p
		for q < len(keep) && u[keep[q]].x == u[keep[p]].x {
			q++
		}
		return q
	}
	for start := 0; start < len(keep); {
		end := runEnd(start)
		if f := &u[keep[start]]; f.iso == isoClose && f.match >= 0 {
			start = end
			continue
		}
		e.bseq.Truncate(0)
		s, t := start, end
		firstP, lastP := s, t-1
		for {
			for p := s; p < t; p++ {
				e.bseq.Push(u[keep[p]])
			}
			lastP = t - 1
			lu := &u[keep[lastP]]
			if lu.iso != isoOpen || lu.match < 0 {
				break
			}
			s = int(pos[lu.match])
			t = runEnd(s)
		}
		lvl := u[keep[firstP]].x
		before, after := para, para
		if firstP > 0 {
			before = u[keep[firstP-1]].x
		}
		if lu := &u[keep[lastP]]; !(lu.iso == isoOpen) && lastP+1 < len(keep) {
			after = u[keep[lastP+1]].x
		}
		sos, eos := levelType(max(lvl, before)), levelType(max(lvl, after))
		seq := e.bseq.Slice()
		resolveTypes(seq, sos, eos, lvl)
		// Write back in the order the units were gathered.
		j := 0
		for s, t := start, end; ; {
			for p := s; p < t; p++ {
				k := keep[p]
				u[k].typ, u[k].level = seq[j].typ, seq[j].level
				j++
			}
			lu := &u[keep[t-1]]
			if lu.iso != isoOpen || lu.match < 0 {
				break
			}
			s = int(pos[lu.match])
			t = runEnd(s)
		}
		start = end
	}
	for k := range u {
		if u[k].orig != bBN {
			continue
		}
		u[k].level = para
		switch {
		case k > 0 && u[k-1].f == u[k].f:
			u[k].level = u[k-1].level
		case k+1 < len(u) && u[k+1].f == u[k].f:
			for j := k + 1; j < len(u) && u[j].f == u[k].f; j++ {
				if u[j].orig != bBN {
					u[k].level = u[j].level
					break
				}
			}
		case k > 0:
			u[k].level = u[k-1].level
		}
	}
}

// bidiLine reorders a line of container style cs in paragraph para of the
// liner's items: it sorts frags and copies them, words split where their
// level changes, above the end of e.vline with visual x positions, and
// returns them with the width of a right-to-left first line's indent,
// which goes after the content.
func (e *engine) bidiLine(l *liner, frags []frag, para uint8) (out []frag, trail float32) {
	// A space is stored after the chunk it precedes: put frags in x order.
	for i := 1; i < len(frags); i++ {
		for j := i; j > 0 && frags[j].x < frags[j-1].x; j-- {
			frags[j], frags[j-1] = frags[j-1], frags[j]
		}
	}
	e.lineUnits(l, frags)
	u := e.bunits.Slice()
	lineLevels(u, para)

	// The frags, words split by level, open and close frags and absolute
	// boxes taking their neighbors' levels.
	v0 := e.vline.Len()
	k := 0
	for i := range frags {
		f := frags[i]
		f.level = 0xff
		switch f.kind {
		case itemWord:
			t := e.bytes(f.text, f.n)
			start := k
			for k < len(u) && int(u[k].f) == i {
				j := k
				for j < len(u) && int(u[j].f) == i && u[j].level == u[k].level {
					j++
				}
				g := f
				g.level = u[k].level
				if rtl := g.level&1 != 0; rtl != rtlText(t) && k == start && (j == len(u) || int(u[j].f) != i) {
					g.w = e.measureDir(t, e.style(f.style), g.ctx, rtl)
				}
				if k != start || j < len(u) && int(u[j].f) == i {
					end := len(t)
					if j < len(u) && int(u[j].f) == i {
						end = int(u[j].off)
					}
					sub := t[u[k].off:end]
					g.text, g.n = f.text+pagemem.Ref(u[k].off), uint32(len(sub))
					if u[k].off != 0 {
						g.ctx &^= spaceBefore
					}
					if end != len(t) {
						g.ctx &^= spaceAfter
					}
					g.w = e.measureDir(sub, e.style(f.style), g.ctx, g.level&1 != 0)
				}
				e.vline.Push(g)
				k = j
			}
			if k == start {
				f.level = para
				e.vline.Push(f)
			}
			continue
		case itemSpace, itemTab, itemAtomic, itemMarker:
			if k < len(u) && int(u[k].f) == i {
				f.level = u[k].level
				k++
			}
		case itemOpen, itemClose:
			// An isolate's ends are reordered at their initiator's and
			// PDI's levels; other inline box ends take their neighbors'.
			if k < len(u) && int(u[k].f) == i {
				f.level = u[k].level
				k++
			}
		}
		e.vline.Push(f)
	}
	out = e.vline.Slice()[v0:]
	for i := range out {
		if out[i].level != 0xff || out[i].kind == itemOpen {
			continue
		}
		out[i].level = para
		for j := i - 1; j >= 0; j-- {
			if out[j].level != 0xff {
				out[i].level = out[j].level
				break
			}
		}
	}
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].level != 0xff {
			continue
		}
		out[i].level = para
		for j := i + 1; j < len(out); j++ {
			if out[j].level != 0xff && out[j].kind != itemOpen {
				out[i].level = out[j].level
				break
			}
		}
	}

	// L2: reverse each run at or above each level, from the highest down
	// to the lowest odd one.
	e.border.Truncate(0)
	hi, lowOdd := uint8(0), uint8(0xff)
	for i := range out {
		e.border.Push(int32(i))
		hi = max(hi, out[i].level)
		if out[i].level&1 != 0 {
			lowOdd = min(lowOdd, out[i].level)
		}
	}
	order := e.border.Slice()
	for lvl := hi; lvl >= lowOdd && lvl > 0; lvl-- {
		for i := 0; i < len(order); {
			if out[order[i]].level < lvl {
				i++
				continue
			}
			j := i
			for j < len(order) && out[order[j]].level >= lvl {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			i = j
		}
	}

	// An inline box's spacing is physical: its left side goes before its
	// leftmost frag on the line and its right side after its rightmost,
	// as Chrome places them. Inner boxes are placed first.
	for range out {
		e.border.Push(0)
	}
	inv := e.border.Slice()[len(out):]
	order = e.border.Slice()[:len(out)]
	for vi, i := range order {
		inv[i] = int32(vi)
	}
	move := func(f int, to int32) {
		from := inv[f]
		if from < to {
			copy(order[from:to], order[from+1:to+1])
		} else {
			copy(order[to+1:from+1], order[to:from])
		}
		order[to] = int32(f)
		for v := min(from, to); v <= max(from, to); v++ {
			inv[order[v]] = v
		}
	}
	extent := func(j, i int) (lo, hi int32) {
		lo, hi = int32(len(order)), -1
		for k := j + 1; k < i; k++ {
			lo, hi = min(lo, inv[k]), max(hi, inv[k])
		}
		return lo, hi
	}
	place := func(j, i int) {
		lo, hi := extent(j, i)
		if hi < 0 {
			return
		}
		left, right := j, i
		if k := max(j, i); k < len(out) && e.style(out[k].style).RTL() || k >= len(out) && e.style(out[j].style).RTL() {
			left, right = i, j
		}
		if left >= 0 && left < len(out) {
			if inv[left] > lo {
				move(left, lo)
			} else if inv[left] < lo-1 {
				move(left, lo-1)
			}
			lo, hi = extent(j, i)
		}
		if right >= 0 && right < len(out) {
			if inv[right] < hi {
				move(right, hi)
			} else if inv[right] > hi+1 {
				move(right, hi+1)
			}
		}
	}
	e.bunits.Truncate(0)
	for i := range out {
		switch out[i].kind {
		case itemOpen:
			e.bunits.Push(bidiUnit{f: int32(i)})
		case itemClose:
			if e.bunits.Len() == 0 {
				place(-1, i)
				continue
			}
			j := e.bunits.Last().f
			e.bunits.Truncate(e.bunits.Len() - 1)
			place(int(j), i)
		}
	}
	for e.bunits.Len() > 0 {
		place(int(e.bunits.Last().f), len(out))
		e.bunits.Truncate(e.bunits.Len() - 1)
	}

	x := frags[0].x
	if para == 1 {
		trail, x = x, 0
	}
	for vi, i := range order {
		out[i].x, out[i].vis = x, uint16(min(vi, 1<<16-1))
		x += out[i].w
	}
	return out, trail
}

// lineUnits pushes the paragraph units of the line frags of liner l onto
// e.bunits, with their frags' indices and offsets in their frags' text.
func (e *engine) lineUnits(l *liner, frags []frag) {
	e.bunits.Truncate(0)
	for i := range frags {
		f := &frags[i]
		switch f.kind {
		case itemWord, itemSpace, itemTab, itemAtomic, itemMarker, itemOpen, itemClose:
		default:
			continue
		}
		k := int(f.src) - l.from
		if k < 0 || k >= l.to-l.from {
			continue
		}
		u0, u1 := int(*e.pfirst.At(l.pbase + k)), int(*e.pfirst.At(l.pbase + k + 1))
		base := 0
		if it := e.items.At(int(f.src)); f.kind == itemWord && f.text >= it.text && f.text-it.text <= pagemem.Ref(it.n) {
			base = int(f.text - it.text)
		}
		for j := u0; j < u1; j++ {
			p := *e.punits.At(j)
			if f.kind == itemWord {
				if int(p.off) < base {
					continue
				}
				if int(p.off) >= base+int(f.n) {
					break
				}
				p.off -= uint16(base)
			}
			p.f = int32(i)
			e.bunits.Push(p)
		}
	}
}

// lineLevelsNonzero reports whether a line of frags in liner l has a unit
// at a level other than 0.
func (e *engine) lineLevelsNonzero(l *liner, frags []frag) bool {
	e.lineUnits(l, frags)
	for _, u := range e.bunits.Slice() {
		if u.level != 0 {
			return true
		}
	}
	return false
}

func levelType(l uint8) bidiType {
	if l&1 != 0 {
		return bR
	}
	return bL
}

// resolveTypes resolves the types (rules W1 to W7, N0 to N2) and levels
// (I1, I2) of the characters u of an isolating run sequence of level
// para, whose start and end have types sos and eos.
func resolveTypes(u []bidiUnit, sos, eos bidiType, para uint8) {
	n := len(u)
	prev := sos
	for i := range u {
		switch u[i].typ {
		case bNSM, bBN:
			u[i].typ = prev
		default:
			prev = u[i].typ
		}
	}
	last := sos
	for i := range u {
		switch u[i].typ {
		case bL, bR, bAL:
			last = u[i].typ
		case bEN:
			if last == bAL {
				u[i].typ = bAN
			}
		}
	}
	for i := range u {
		if u[i].typ == bAL {
			u[i].typ = bR
		}
	}
	for i := 1; i+1 < n; i++ {
		a, b := u[i-1].typ, u[i+1].typ
		switch {
		case u[i].typ == bES && a == bEN && b == bEN:
			u[i].typ = bEN
		case u[i].typ == bCS && a == b && (a == bEN || a == bAN):
			u[i].typ = a
		}
	}
	for i := 0; i < n; {
		if u[i].typ != bET {
			i++
			continue
		}
		j := i
		for j < n && u[j].typ == bET {
			j++
		}
		if i > 0 && u[i-1].typ == bEN || j < n && u[j].typ == bEN {
			for k := i; k < j; k++ {
				u[k].typ = bEN
			}
		}
		i = j
	}
	for i := range u {
		switch u[i].typ {
		case bES, bET, bCS:
			u[i].typ = bON
		}
	}
	pairBrackets(u, sos, para)
	last = sos
	for i := range u {
		switch u[i].typ {
		case bL, bR:
			last = u[i].typ
		case bEN:
			if last == bL {
				u[i].typ = bL
			}
		}
	}
	strong := func(t bidiType) bidiType {
		if t == bEN || t == bAN {
			return bR
		}
		return t
	}
	neutral := func(t bidiType) bool { return t == bB || t == bS || t == bWS || t == bON }
	embed := bL
	if para&1 != 0 {
		embed = bR
	}
	for i := 0; i < n; {
		if !neutral(u[i].typ) {
			i++
			continue
		}
		j := i
		for j < n && neutral(u[j].typ) {
			j++
		}
		b, a := sos, eos
		if i > 0 {
			b = strong(u[i-1].typ)
		}
		if j < n {
			a = strong(u[j].typ)
		}
		t := embed
		if b == a {
			t = b
		}
		for k := i; k < j; k++ {
			u[k].typ = t
		}
		i = j
	}
	for i := range u {
		lvl := para
		switch t := u[i].typ; {
		case para&1 == 0 && t == bR:
			lvl++
		case para&1 == 0 && (t == bAN || t == bEN):
			lvl += 2
		case para&1 != 0 && t != bR:
			lvl++
		}
		u[i].level = lvl
	}
}

// lineLevels applies rule L1 to line u of a paragraph of level para:
// segment separators, and whitespace and isolate ends before them or at
// the end of the line, go back to the paragraph level.
func lineLevels(u []bidiUnit, para uint8) {
	trailing := true
	for i := len(u) - 1; i >= 0; i-- {
		switch u[i].orig {
		case bS, bB:
			u[i].level, trailing = para, true
		case bWS, bBN, bIso:
			if trailing {
				u[i].level = para
			}
		default:
			trailing = false
		}
	}
}

// mirrored is t with its mirrored characters' mirrors, in scratch memory.
func (e *engine) mirrored(t []byte) []byte {
	if e.rtext.Cap() == 0 {
		e.rtext = pagemem.NewVec[byte](e.scratch, 64)
	}
	e.rtext.Truncate(0)
	var b [utf8.UTFMax]byte
	for i := 0; i < len(t); {
		r, n := utf8.DecodeRune(t[i:])
		if m := mirror(r); m != r && utf8.RuneLen(m) == n {
			for _, c := range b[:utf8.EncodeRune(b[:], m)] {
				e.rtext.Push(c)
			}
		} else {
			for _, c := range t[i : i+n] {
				e.rtext.Push(c)
			}
		}
		i += n
	}
	return e.rtext.Slice()
}

// mirror is the mirrored glyph of r (Unicode BidiMirroring, the common
// pairs), or r.
func mirror(r rune) rune {
	switch r {
	case '(':
		return ')'
	case ')':
		return '('
	case '[':
		return ']'
	case ']':
		return '['
	case '{':
		return '}'
	case '}':
		return '{'
	case '<':
		return '>'
	case '>':
		return '<'
	case '«':
		return '»'
	case '»':
		return '«'
	case '‹':
		return '›'
	case '›':
		return '‹'
	case '≤':
		return '≥'
	case '≥':
		return '≤'
	case 0x2329, 0x232A:
		return 0x2329 + 0x232A - r
	}
	if r >= 0x0F00 {
		for _, p := range bracketPairs {
			if r == p[0] {
				return p[1]
			} else if r == p[1] {
				return p[0]
			}
		}
	}
	return r
}

// visualBoxes splits the boxes on a reordered line, at x positions plus
// dx, into the visually contiguous runs of their frags. A box draws its
// left and right edges on the lines where it starts and ends as its
// direction has them (CSS 2.1 section 8.6), on its outermost pieces.
func (e *engine) visualBoxes(frags []frag, dx float32) {
	e.border.Truncate(0)
	for range frags {
		e.border.Push(0)
	}
	byVis := e.border.Slice()
	for i := range frags {
		byVis[min(int(frags[i].vis), len(frags)-1)] = int32(i)
	}
	n := e.boxes.Len()
	for bi := range n {
		b := *e.boxes.At(bi)
		i0, i1 := max(b.span.i0, 0), b.i1
		s := e.style(b.span.style)
		left, right := b.span.i0 >= 0, b.closed
		if s.RTL() {
			left, right = right, left
		}
		last := -1
		for v := 0; v < len(byVis); {
			if i := byVis[v]; i < i0 || i > i1 {
				v++
				continue
			}
			x0, x1 := frags[byVis[v]].x, float32(0)
			for ; v < len(byVis) && byVis[v] >= i0 && byVis[v] <= i1; v++ {
				x1 = frags[byVis[v]].x + frags[byVis[v]].w
			}
			p := b
			p.span.x, p.x1 = x0+dx, x1+dx
			p.span.open, p.closed = left && last < 0, false
			if p.span.open {
				p.span.x += s.Margin[style.Left]
			}
			if last < 0 {
				last = bi
			} else {
				last = e.boxes.Len()
				e.boxes.Push(p)
			}
			*e.boxes.At(last) = p
		}
		if last >= 0 && right {
			p := e.boxes.At(last)
			p.closed = true
			p.x1 -= s.Margin[style.Right]
		}
	}
}

// pairBrackets resolves paired brackets (rules BD16 and N0) in u.
func pairBrackets(u []bidiUnit, sos bidiType, para uint8) {
	var stack [63]int32
	n := 0
	for i := range u {
		b := u[i].br
		if b == 0 || u[i].typ != bON {
			continue
		}
		if b&1 != 0 {
			if n == len(stack) {
				break
			}
			stack[n] = int32(i)
			n++
			continue
		}
		for j := n - 1; j >= 0; j-- {
			if o := stack[j]; u[o].br == b-1 {
				u[o].pair, u[i].pair = int32(i), o
				n = j
				break
			}
		}
	}
	strong := func(t bidiType) bidiType {
		switch t {
		case bL:
			return bL
		case bR, bAL, bEN, bAN:
			return bR
		}
		return bON
	}
	embed := bL
	if para&1 != 0 {
		embed = bR
	}
	for o := range u {
		c := int(u[o].pair)
		if c <= o {
			continue
		}
		t := bidiType(bON)
		for k := o + 1; k < c; k++ {
			if st := strong(u[k].typ); st == embed {
				t = embed
				break
			} else if st != bON {
				t = st
			}
		}
		if t == bON {
			continue
		}
		if t != embed {
			before := sos
			for k := o - 1; k >= 0; k-- {
				if st := strong(u[k].typ); st != bON {
					before = st
					break
				}
			}
			if before != t {
				t = embed
			}
		}
		for _, k := range [2]int{o, c} {
			u[k].typ = t
			for k++; k < len(u) && u[k].orig == bNSM; k++ {
				u[k].typ = t
			}
		}
	}
}

// bracket is r's paired bracket code: 2k-1 for the opening bracket of
// pair k, 2k for its closing one, 0 for other runes.
func bracket(r rune) uint8 {
	switch r {
	case '(', ')':
		return uint8(r-'(') + 1
	case '[':
		return 3
	case ']':
		return 4
	case '{':
		return 5
	case '}':
		return 6
	case 0x2329, 0x3008:
		return 7
	case 0x232A, 0x3009:
		return 8
	}
	for i, p := range bracketPairs {
		if r == p[0] {
			return uint8(2*i + 9)
		} else if r == p[1] {
			return uint8(2*i + 10)
		}
	}
	return 0
}

var bracketPairs = [...][2]rune{
	{0x0F3A, 0x0F3B}, {0x0F3C, 0x0F3D}, {0x169B, 0x169C}, {0x2045, 0x2046}, {0x207D, 0x207E}, {0x208D, 0x208E},
	{0x2308, 0x2309}, {0x230A, 0x230B}, {0x2768, 0x2769}, {0x276A, 0x276B}, {0x276C, 0x276D}, {0x276E, 0x276F},
	{0x2770, 0x2771}, {0x2772, 0x2773}, {0x2774, 0x2775}, {0x27C5, 0x27C6}, {0x27E6, 0x27E7}, {0x27E8, 0x27E9},
	{0x27EA, 0x27EB}, {0x27EC, 0x27ED}, {0x27EE, 0x27EF}, {0x2983, 0x2984}, {0x2985, 0x2986}, {0x2987, 0x2988},
	{0x2989, 0x298A}, {0x298B, 0x298C}, {0x2E22, 0x2E23}, {0x2E24, 0x2E25}, {0x2E26, 0x2E27}, {0x2E28, 0x2E29},
	{0x300A, 0x300B}, {0x300C, 0x300D}, {0x300E, 0x300F}, {0x3010, 0x3011}, {0x3014, 0x3015}, {0x3016, 0x3017},
	{0x3018, 0x3019}, {0x301A, 0x301B}, {0xFE59, 0xFE5A}, {0xFE5B, 0xFE5C}, {0xFE5D, 0xFE5E}, {0xFF08, 0xFF09},
	{0xFF3B, 0xFF3D}, {0xFF5B, 0xFF5D}, {0xFF5F, 0xFF60}, {0xFF62, 0xFF63},
}

func ascii(t []byte) bool {
	for len(t) >= 8 {
		if binary.LittleEndian.Uint64(t)&0x8080808080808080 != 0 {
			return false
		}
		t = t[8:]
	}
	for _, c := range t {
		if c >= 0x80 {
			return false
		}
	}
	return true
}
