package font

import "github.com/samyfodil/avrid/pagemem"

// The shaping buffer, HarfBuzz's: glyphs are read from info at idx and,
// while a substitution pass runs, written to out, which then replaces info.

// Unicode property flags of a glyph.
const (
	upIgnorable    = 1 << iota // default ignorable
	upHidden                   // ignorable that GSUB does not skip
	upContinuation             // continues the grapheme before
	upZWJ
	upZWNJ
)

type glyphInfo struct {
	cp      rune // the character, then the glyph
	mask    uint32
	cluster uint32
	gc      uint8 // general category
	ccc     uint8 // modified combining class of a mark
	uflags  uint8
	space   uint8  // space fallback type
	props   uint16 // glyph properties
	lig     uint8  // ligature id and component
	action  uint8  // Arabic joining action
	glyph   uint16 // the glyph normalization found
}

type glyphPos struct {
	xAdv, yAdv, xOff, yOff float32
	chain                  int16
	attach                 uint8
}

// Attachment types.
const (
	attachMark    = 1
	attachCursive = 2
)

// Ligature properties: an id for the glyphs of a ligature, and the
// component of it a mark attaches to, or the ligature's component count.
const ligIsBase = 0x10

func (g *glyphInfo) ligID() uint8 { return g.lig >> 5 }

func (g *glyphInfo) ligComp() uint8 {
	if g.lig&ligIsBase != 0 {
		return 0
	}
	return g.lig & 0x0f
}

func (g *glyphInfo) ligNumComps() uint8 {
	if g.props&gpLigature != 0 && g.lig&ligIsBase != 0 {
		return g.lig & 0x0f
	}
	return 1
}

func (g *glyphInfo) ligNumCompsInLigation() uint8 {
	if g.multiplied() && g.ligComp() != 0 {
		return 0
	}
	return g.ligNumComps()
}

func (g *glyphInfo) setLigForLigature(id, n uint8) { g.lig = id<<5 | ligIsBase | n&0x0f }
func (g *glyphInfo) setLigForMark(id, comp uint8)  { g.lig = id<<5 | comp&0x0f }

func (g *glyphInfo) isMark() bool        { return g.props&gpMark != 0 }
func (g *glyphInfo) isBase() bool        { return g.props&gpBase != 0 }
func (g *glyphInfo) isLigature() bool    { return g.props&gpLigature != 0 }
func (g *glyphInfo) multiplied() bool    { return g.props&gpMultiplied != 0 }
func (g *glyphInfo) substituted() bool   { return g.props&gpSubstituted != 0 }
func (g *glyphInfo) isUnicodeMark() bool { return isMarkCategory(g.gc) }

func (g *glyphInfo) ignorable() bool {
	return g.uflags&upIgnorable != 0 && !g.substituted()
}

// otBuffer is the glyphs being shaped.
type otBuffer struct {
	infoV, outV pagemem.Vec[glyphInfo]
	posV        pagemem.Vec[glyphPos]
	info, out   []glyphInfo
	pos         []glyphPos
	n           int // glyphs in info
	idx         int
	outLen      int
	haveOutput  bool
	ok          bool
	maxOps      int
	maxLen      int
	serial      uint8
	rtl         bool
	attached    bool // GPOS attached glyphs
}

func (b *otBuffer) cur() *glyphInfo { return &b.info[b.idx] }

// outInfo is where glyphs before idx are: out while a pass writes it.
func (b *otBuffer) outInfo() []glyphInfo {
	if b.haveOutput {
		return b.out
	}
	return b.info
}

func (b *otBuffer) prev() *glyphInfo {
	o := b.outInfo()
	if b.outLen == 0 {
		return &o[0]
	}
	return &o[b.outLen-1]
}

func (b *otBuffer) backtrackLen() int {
	if b.haveOutput {
		return b.outLen
	}
	return b.idx
}

func (b *otBuffer) lookaheadLen() int { return b.n - b.idx }

func (b *otBuffer) nextSerial() uint8 {
	b.serial++
	if b.serial == 0 {
		b.serial++
	}
	return b.serial
}

func (b *otBuffer) clearOutput() {
	b.haveOutput = true
	b.idx = 0
	b.outLen = 0
}

// ensureOut makes room for k more output glyphs.
func (b *otBuffer) ensureOut(k int) bool {
	if !b.ok {
		return false
	}
	need := b.outLen + k
	if need > b.maxLen {
		b.ok = false
		return false
	}
	if need > len(b.out) {
		b.outV.Resize(need + need/2 + 8)
		b.out = b.outV.Slice()
	}
	return true
}

func (b *otBuffer) nextGlyph() {
	if b.haveOutput {
		if !b.ensureOut(1) {
			b.idx++
			return
		}
		b.out[b.outLen] = b.info[b.idx]
		b.outLen++
	}
	b.idx++
}

func (b *otBuffer) nextGlyphs(k int) {
	if b.haveOutput {
		if !b.ensureOut(k) {
			b.idx += k
			return
		}
		copy(b.out[b.outLen:], b.info[b.idx:b.idx+k])
		b.outLen += k
	}
	b.idx += k
}

func (b *otBuffer) skipGlyph() { b.idx++ }

func (b *otBuffer) replaceGlyph(g rune) {
	if !b.ensureOut(1) {
		b.idx++
		return
	}
	b.out[b.outLen] = b.info[b.idx]
	b.out[b.outLen].cp = g
	b.outLen++
	b.idx++
}

// outputGlyph appends a copy of the current glyph as g to the output.
func (b *otBuffer) outputGlyph(g rune) *glyphInfo {
	if !b.ensureOut(1) || b.idx == b.n && b.outLen == 0 {
		return nil
	}
	if b.idx < b.n {
		b.out[b.outLen] = b.info[b.idx]
	} else {
		b.out[b.outLen] = b.out[b.outLen-1]
	}
	b.out[b.outLen].cp = g
	b.outLen++
	return &b.out[b.outLen-1]
}

// sync makes the output the buffer.
func (b *otBuffer) sync() {
	if b.ok {
		b.nextGlyphs(b.n - b.idx)
	}
	if b.ok {
		b.info, b.out = b.out, b.info
		b.infoV, b.outV = b.outV, b.infoV
		b.n = b.outLen
	}
	b.haveOutput = false
	b.outLen = 0
	b.idx = 0
}

// growInfo makes room for n glyphs in info.
func (b *otBuffer) growInfo(n int) bool {
	if n > b.maxLen {
		b.ok = false
		return false
	}
	if n > len(b.info) {
		b.infoV.Resize(n + n/2 + 8)
		b.info = b.infoV.Slice()
	}
	return true
}

func (b *otBuffer) shiftForward(k int) bool {
	if !b.growInfo(b.n + k) {
		return false
	}
	b.maxOps -= b.n - b.idx
	if b.maxOps < 0 {
		b.ok = false
		return false
	}
	copy(b.info[b.idx+k:], b.info[b.idx:b.n])
	b.n += k
	b.idx += k
	return true
}

// moveTo moves to output position i, copying glyphs to or back from the
// output.
func (b *otBuffer) moveTo(i int) bool {
	if !b.haveOutput {
		b.idx = i
		return true
	}
	if !b.ok {
		return false
	}
	if b.outLen < i {
		k := i - b.outLen
		if b.idx+k > b.n || !b.ensureOut(k) {
			b.ok = false
			return false
		}
		b.maxOps -= k
		if b.maxOps < 0 {
			b.ok = false
			return false
		}
		copy(b.out[b.outLen:], b.info[b.idx:b.idx+k])
		b.idx += k
		b.outLen += k
	} else if b.outLen > i {
		k := b.outLen - i
		if b.idx < k && !b.shiftForward(k-b.idx) {
			return false
		}
		b.maxOps -= k
		if b.maxOps < 0 {
			b.ok = false
			return false
		}
		b.idx -= k
		b.outLen -= k
		copy(b.info[b.idx:], b.out[b.outLen:b.outLen+k])
	}
	return true
}

func (b *otBuffer) mergeClusters(start, end int) {
	if end-start < 2 || !b.ok {
		return
	}
	info := b.info
	cluster := info[start].cluster
	for i := start + 1; i < end; i++ {
		cluster = min(cluster, info[i].cluster)
	}
	if cluster != info[end-1].cluster {
		for end < b.n && info[end-1].cluster == info[end].cluster {
			end++
		}
	}
	if cluster != info[start].cluster {
		for b.idx < start && info[start-1].cluster == info[start].cluster {
			start--
		}
	}
	j := b.outLen
	if b.idx == start && info[start].cluster != cluster {
		o := b.outInfo()
		for ; j > 0 && o[j-1].cluster == info[start].cluster; j-- {
			o[j-1].cluster = cluster
		}
	}
	b.maxOps -= end - start + b.outLen - j
	if b.maxOps < 0 {
		b.ok = false
	}
	for i := start; i < end; i++ {
		info[i].cluster = cluster
	}
}

func (b *otBuffer) mergeOutClusters(start, end int) {
	if end-start < 2 || !b.ok {
		return
	}
	o := b.out
	cluster := o[start].cluster
	for i := start + 1; i < end; i++ {
		cluster = min(cluster, o[i].cluster)
	}
	if cluster != o[start].cluster {
		for start > 0 && o[start-1].cluster == o[start].cluster {
			start--
		}
	}
	if cluster != o[end-1].cluster {
		for end < b.outLen && o[end-1].cluster == o[end].cluster {
			end++
		}
	}
	j := b.idx
	if end == b.outLen {
		for ; j < b.n && b.info[j].cluster == o[end-1].cluster; j++ {
			b.info[j].cluster = cluster
		}
	}
	b.maxOps -= end - start + j - b.idx
	if b.maxOps < 0 {
		b.ok = false
	}
	for i := start; i < end; i++ {
		o[i].cluster = cluster
	}
}

// deleteGlyph drops the current glyph, merging its cluster into a
// neighbour's.
func (b *otBuffer) deleteGlyph() {
	cluster := b.info[b.idx].cluster
	switch {
	case b.idx+1 < b.n && cluster == b.info[b.idx+1].cluster,
		b.outLen > 0 && cluster == b.out[b.outLen-1].cluster:
	case b.outLen > 0:
		if old := b.out[b.outLen-1].cluster; cluster < old && b.ok {
			i := b.outLen
			for ; i > 0 && b.out[i-1].cluster == old; i-- {
				b.out[i-1].cluster = cluster
			}
			b.maxOps -= b.outLen - i
			if b.maxOps < 0 {
				b.ok = false
			}
		}
	case b.idx+1 < b.n:
		b.mergeClusters(b.idx, b.idx+2)
	}
	b.skipGlyph()
}

// deleteIgnorables removes the default ignorables after positioning.
func (b *otBuffer) deleteIgnorables() {
	info, pos := b.info, b.pos
	j := 0
	for i := 0; i < b.n; i++ {
		if info[i].ignorable() {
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
			info[j], pos[j] = info[i], pos[i]
		}
		j++
	}
	b.n = j
}

func (b *otBuffer) reverseRange(start, end int) {
	for i, j := start, end-1; i < j; i, j = i+1, j-1 {
		b.info[i], b.info[j] = b.info[j], b.info[i]
		if len(b.pos) > j {
			b.pos[i], b.pos[j] = b.pos[j], b.pos[i]
		}
	}
}

// sortMarks stably sorts glyphs start to end by combining class.
func (b *otBuffer) sortMarks(start, end int) {
	info := b.info
	for i := start + 1; i < end; i++ {
		j := i
		for j > start && info[j-1].ccc > info[i].ccc {
			j--
		}
		if i == j {
			continue
		}
		b.mergeClusters(j, i+1)
		t := info[i]
		copy(info[j+1:i+1], info[j:i])
		info[j] = t
	}
}
