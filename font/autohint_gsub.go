package font

import "sort"

// The parts of GSUB skrifa's autohint shaper reads, with read-fonts'
// semantics: arrays that do not fit read as empty and unreadable
// subtables are skipped.

// ahArr returns n records of size bytes at d[off:], or nil.
func ahArr(d []byte, off, n, size int) []byte {
	if off < 0 || off+n*size > len(d) {
		return nil
	}
	return d[off : off+n*size]
}

// ahOff resolves the Offset16 at d[pos:] against d, nil when null or out of
// range.
func ahOff(d []byte, pos int) []byte {
	if pos+2 > len(d) {
		return nil
	}
	o := int(be.Uint16(d[pos:]))
	if o == 0 || o >= len(d) {
		return nil
	}
	return d[o:]
}

func ahCount(d []byte, pos int) int {
	if pos+2 > len(d) {
		return 0
	}
	return int(be.Uint16(d[pos:]))
}

type ahGsub struct {
	scripts, features, lookups []byte
	lookupCount                int
}

func newAhGsub(t []byte) *ahGsub {
	if len(t) < 10 {
		return nil
	}
	g := &ahGsub{scripts: ahOff(t, 4), features: ahOff(t, 6), lookups: ahOff(t, 8)}
	if g.lookups != nil && len(g.lookups) >= 2 {
		g.lookupCount = ahCount(g.lookups, 0)
	}
	return g
}

func (g *ahGsub) scriptRecords() []byte {
	if len(g.scripts) < 2 {
		return nil
	}
	return ahArr(g.scripts, 2, ahCount(g.scripts, 0), 6)
}

func ahTag(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// scriptIndex matches read-fonts' ScriptList::index_for_tag.
func (g *ahGsub) scriptIndex(tag uint32) int {
	recs := g.scriptRecords()
	n := len(recs) / 6
	i := sort.Search(n, func(i int) bool { return be.Uint32(recs[6*i:]) >= tag })
	if i < n && be.Uint32(recs[6*i:]) == tag {
		return i
	}
	return -1
}

func (g *ahGsub) script(i int) []byte {
	recs := g.scriptRecords()
	if i < 0 || 6*i+6 > len(recs) {
		return nil
	}
	o := int(be.Uint16(recs[6*i+4:]))
	if o == 0 || o+4 > len(g.scripts) {
		return nil
	}
	return g.scripts[o:]
}

// langSystems calls fn with each language system of script s, the
// non-default ones first.
func ahLangSystems(s []byte, fn func(ls []byte)) {
	recs := ahArr(s, 4, ahCount(s, 2), 6)
	for i := 0; i < len(recs)/6; i++ {
		o := int(be.Uint16(recs[6*i+4:]))
		if o != 0 && o+6 <= len(s) {
			fn(s[o:])
		}
	}
	if o := int(be.Uint16(s)); o != 0 && o+6 <= len(s) {
		fn(s[o:])
	}
}

func ahFeatureIndices(ls []byte) []byte { return ahArr(ls, 6, ahCount(ls, 4), 2) }

func (g *ahGsub) featureRecords() []byte {
	if len(g.features) < 2 {
		return nil
	}
	return ahArr(g.features, 2, ahCount(g.features, 0), 6)
}

// feature returns feature i's tag and table.
func (g *ahGsub) feature(i int) (uint32, []byte) {
	recs := g.featureRecords()
	if 6*i+6 > len(recs) {
		return 0, nil
	}
	tag := be.Uint32(recs[6*i:])
	o := int(be.Uint16(recs[6*i+4:]))
	if o == 0 || o+4 > len(g.features) {
		return tag, nil
	}
	return tag, g.features[o:]
}

func ahLookupIndices(feat []byte) []byte { return ahArr(feat, 4, ahCount(feat, 2), 2) }

// lookup returns lookup i's type, with extensions resolved, and its
// subtables; type 0 for an unreadable lookup or an empty extension.
func (g *ahGsub) lookup(i int, subs [][]byte) (int, [][]byte) {
	subs = subs[:0]
	if g.lookups == nil || i >= g.lookupCount {
		return 0, subs
	}
	offs := ahArr(g.lookups, 2, g.lookupCount, 2)
	if offs == nil {
		return 0, subs
	}
	o := int(be.Uint16(offs[2*i:]))
	if o == 0 || o+6 > len(g.lookups) {
		return 0, subs
	}
	l := g.lookups[o:]
	typ := int(be.Uint16(l))
	n := int(be.Uint16(l[4:]))
	so := ahArr(l, 6, n, 2)
	if typ < 1 || typ > 8 {
		return 0, subs
	}
	if typ != 7 {
		for k := 0; k < len(so)/2; k++ {
			if s := ahOff(l, 6+2*k); s != nil {
				subs = append(subs, s)
			}
		}
		return typ, subs
	}
	typ = 0
	for k := 0; k < len(so)/2; k++ {
		e := ahOff(l, 6+2*k)
		if len(e) >= 8 && be.Uint16(e) == 1 {
			typ = int(be.Uint16(e[2:]))
			break
		}
	}
	if typ == 0 {
		return 0, subs
	}
	if typ < 1 || typ > 8 || typ == 7 {
		return -1, subs
	}
	for k := 0; k < len(so)/2; k++ {
		e := ahOff(l, 6+2*k)
		if len(e) < 8 || be.Uint16(e) != 1 {
			continue
		}
		o := be.Uint32(e[4:])
		if o == 0 || uint64(o) >= uint64(len(e)) {
			continue
		}
		subs = append(subs, e[o:])
	}
	return typ, subs
}

// ahCoverage is a parsed coverage table.
type ahCoverage []byte

func ahCov(sub []byte, pos int) (ahCoverage, bool) {
	c := ahOff(sub, pos)
	if len(c) < 4 {
		return nil, false
	}
	f := be.Uint16(c)
	if f != 1 && f != 2 {
		return nil, false
	}
	return ahCoverage(c), true
}

func (c ahCoverage) each(fn func(g uint16)) {
	if be.Uint16(c) == 1 {
		a := ahArr(c, 4, int(be.Uint16(c[2:])), 2)
		for i := 0; i < len(a); i += 2 {
			fn(be.Uint16(a[i:]))
		}
		return
	}
	a := ahArr(c, 4, int(be.Uint16(c[2:])), 6)
	for i := 0; i < len(a); i += 6 {
		s, e := int(be.Uint16(a[i:])), int(be.Uint16(a[i+2:]))
		for g := s; g <= e; g++ {
			fn(uint16(g))
		}
	}
}

func (c ahCoverage) has(g uint32) bool {
	if g > 0xFFFF {
		return false
	}
	if be.Uint16(c) == 1 {
		a := ahArr(c, 4, int(be.Uint16(c[2:])), 2)
		n := len(a) / 2
		i := sort.Search(n, func(i int) bool { return uint32(be.Uint16(a[2*i:])) >= g })
		return i < n && uint32(be.Uint16(a[2*i:])) == g
	}
	a := ahArr(c, 4, int(be.Uint16(c[2:])), 6)
	n := len(a) / 6
	i := sort.Search(n, func(i int) bool { return uint32(be.Uint16(a[6*i+2:])) >= g })
	return i < n && uint32(be.Uint16(a[6*i:])) <= g
}

func (c ahCoverage) index(g uint32) (int, bool) {
	if g > 0xFFFF {
		return 0, false
	}
	if be.Uint16(c) == 1 {
		a := ahArr(c, 4, int(be.Uint16(c[2:])), 2)
		n := len(a) / 2
		i := sort.Search(n, func(i int) bool { return uint32(be.Uint16(a[2*i:])) >= g })
		return i, i < n && uint32(be.Uint16(a[2*i:])) == g
	}
	a := ahArr(c, 4, int(be.Uint16(c[2:])), 6)
	n := len(a) / 6
	i := sort.Search(n, func(i int) bool { return uint32(be.Uint16(a[6*i+2:])) >= g })
	if i < n && uint32(be.Uint16(a[6*i:])) <= g {
		k := int(be.Uint16(a[6*i+4:])) + int(g) - int(be.Uint16(a[6*i:]))
		return k, k <= 0xFFFF
	}
	return 0, false
}

// ahNewTags are the OpenType script tags of the scripts that have new
// (version 2) shaping.
var ahNewTags = map[string]string{
	"Beng": "bng2", "Deva": "dev2", "Gujr": "gjr2", "Guru": "gur2", "Knda": "knd2",
	"Mlym": "mlm2", "Mymr": "mym2", "Orya": "ory2", "Taml": "tml2", "Telu": "tel2",
}

// ahScriptTags matches read-fonts' ScriptTags::from_unicode.
func ahScriptTags(unicode string) (tags [3]uint32, n int) {
	if t, ok := ahNewTags[unicode]; ok {
		if t != "mym2" {
			tags[n] = ahTag(t[:3] + "3")
			n++
		}
		tags[n] = ahTag(t)
		n++
	}
	var old string
	switch unicode {
	case "Zmth":
		old = "math"
	case "Hira":
		old = "kana"
	case "Laoo":
		old = "lao "
	case "Yiii":
		old = "yi  "
	case "Nkoo":
		old = "nko "
	case "Vaii":
		old = "vai "
	default:
		b := []byte(unicode)
		if b[0] >= 'A' && b[0] <= 'Z' {
			b[0] += 'a' - 'A'
		}
		old = string(b)
	}
	tags[n] = ahTag(old)
	n++
	return tags, n
}

// ahShaper matches skrifa's autohint Shaper in best-effort mode.
type ahShaper struct {
	f     *Font
	cmap  *ahCharmap
	gsub  *ahGsub
	subs  [][]byte
	subs2 [][]byte
}

const ahMaxNesting = 64

type ahGsubHandler struct {
	s           *ahShaper
	style       *ahStyle
	styles      []uint16
	needBlue    bool
	minGid      int
	maxGid      int
	depth       int
	visited     []byte
	subsByDepth [][][]byte
}

// computeCoverage matches skrifa's Shaper::compute_coverage.
func (s *ahShaper) computeCoverage(si int, def bool, styles []uint16, visited []byte) bool {
	g := s.gsub
	if g == nil || g.scripts == nil || g.features == nil || g.lookups == nil {
		return false
	}
	style := &ahStyles[si]
	var tags [3]uint32
	var has [3]bool
	st, n := ahScriptTags(ahScripts[style.script].tag)
	for i := range n {
		tags[i], has[i] = st[i], true
	}
	dflt := ahTag("DFLT")
	if def {
		switch {
		case !has[0]:
			tags[0], has[0] = dflt, true
		case !has[1]:
			tags[1], has[1] = dflt, true
		case tags[1] != dflt:
			tags[2], has[2] = dflt, true
		}
	} else if t := tags[0]; t == ahTag("Khms") || t == ahTag("Latb") || t == ahTag("Latp") {
		return false
	}
	h := ahGsubHandler{s: s, style: style, styles: styles, needBlue: style.feature != "", minGid: len(styles), visited: visited}
	var feature uint32
	if style.feature != "" {
		feature = ahTag(style.feature)
	}
	for i := range tags {
		if !has[i] {
			continue
		}
		sc := g.script(g.scriptIndex(tags[i]))
		if sc == nil {
			continue
		}
		ahLangSystems(sc, func(ls []byte) {
			fi := ahFeatureIndices(ls)
			for k := 0; k < len(fi); k += 2 {
				tag, feat := g.feature(int(be.Uint16(fi[k:])))
				if feat == nil || style.feature != "" && tag != feature {
					continue
				}
				li := ahLookupIndices(feat)
				for j := 0; j < len(li); j += 2 {
					h.processLookup(int(be.Uint16(li[j:])))
				}
			}
		})
	}
	clear(visited)
	if h.minGid > h.maxGid {
		return false
	}
	lo, hi := h.minGid, h.maxGid+1
	if h.needBlue {
		for i := lo; i < hi; i++ {
			styles[i] &^= ahFromGsub
		}
		return false
	}
	assigned := false
	for i := lo; i < hi; i++ {
		if styles[i]&ahFromGsub != 0 && styles[i]&ahStyleMask == ahUnassigned {
			styles[i] = styles[i]&^ahFromGsub&^ahStyleMask | uint16(si)
			assigned = true
		}
	}
	return assigned
}

func (h *ahGsubHandler) capture(g uint32) {
	if int64(g) < int64(len(h.styles)) {
		h.styles[g] |= ahFromGsub
		h.minGid = min(h.minGid, int(g))
		h.maxGid = max(h.maxGid, int(g))
	}
}

// processLookup returns false once the nesting limit is hit, which stops
// the enclosing contextual lookups as skrifa's error does.
func (h *ahGsubHandler) processLookup(ix int) bool {
	if h.depth == ahMaxNesting {
		return false
	}
	b := ix / 8
	if b >= len(h.visited) || h.visited[b]&(1<<(ix%8)) != 0 {
		return true
	}
	h.visited[b] |= 1 << (ix % 8)
	h.depth++
	ok := h.processInner(ix)
	h.depth--
	return ok
}

func (h *ahGsubHandler) checkBlue(c ahCoverage, ok bool) {
	if !ok {
		return
	}
	for _, b := range ahScripts[h.style.script].blues {
		for _, r := range b.chars {
			if g, found := h.s.cmap.lookup(r); found && c.has(g) {
				h.needBlue = false
				return
			}
		}
	}
}

// ahRecords calls fn with each SequenceLookupRecord's lookup index in a
// rule whose records start at off.
func ahSeqLookups(rule []byte, off, n int, fn func(int) bool) bool {
	recs := ahArr(rule, off, n, 4)
	for i := 0; i < len(recs); i += 4 {
		if !fn(int(be.Uint16(recs[i+2:]))) {
			return false
		}
	}
	return true
}

// ahSubOffsets calls fn with each non-null table an Offset16 array at
// t[pos:] of n entries points to.
func ahSubOffsets(t []byte, pos, n int, fn func([]byte) bool) bool {
	if ahArr(t, pos, n, 2) == nil {
		return true
	}
	for i := range n {
		if s := ahOff(t, pos+2*i); s != nil {
			if !fn(s) {
				return false
			}
		}
	}
	return true
}

func (h *ahGsubHandler) processInner(ix int) bool {
	for len(h.subsByDepth) <= h.depth {
		h.subsByDepth = append(h.subsByDepth, nil)
	}
	typ, subs := h.s.gsub.lookup(ix, h.subsByDepth[h.depth])
	h.subsByDepth[h.depth] = subs
	for _, t := range subs {
		if len(t) < 2 {
			continue
		}
		format := be.Uint16(t)
		switch typ {
		case 1:
			switch format {
			case 1:
				if len(t) < 6 {
					continue
				}
				c, ok := ahCov(t, 2)
				if !ok {
					continue
				}
				delta := int32(int16(be.Uint16(t[4:])))
				c.each(func(g uint16) { h.capture(uint32(uint16(int32(g) + delta))) })
				if h.needBlue && h.depth == 1 {
					h.checkBlue(c, true)
				}
			case 2:
				if len(t) < 6 {
					continue
				}
				a := ahArr(t, 6, ahCount(t, 4), 2)
				for i := 0; i < len(a); i += 2 {
					h.capture(uint32(be.Uint16(a[i:])))
				}
				if h.needBlue && h.depth == 1 {
					h.checkBlue(ahCov(t, 2))
				}
			}
		case 2:
			if format != 1 || len(t) < 6 {
				continue
			}
			ahSubOffsets(t, 6, ahCount(t, 4), func(seq []byte) bool {
				a := ahArr(seq, 2, ahCount(seq, 0), 2)
				for i := 0; i < len(a); i += 2 {
					h.capture(uint32(be.Uint16(a[i:])))
				}
				return true
			})
			if h.needBlue && h.depth == 1 {
				h.checkBlue(ahCov(t, 2))
			}
		case 3:
			if format != 1 || len(t) < 6 {
				continue
			}
			ahSubOffsets(t, 6, ahCount(t, 4), func(set []byte) bool {
				a := ahArr(set, 2, ahCount(set, 0), 2)
				for i := 0; i < len(a); i += 2 {
					h.capture(uint32(be.Uint16(a[i:])))
				}
				return true
			})
		case 4:
			if format != 1 || len(t) < 6 {
				continue
			}
			ahSubOffsets(t, 6, ahCount(t, 4), func(set []byte) bool {
				return ahSubOffsets(set, 2, ahCount(set, 0), func(lig []byte) bool {
					if len(lig) >= 4 {
						h.capture(uint32(be.Uint16(lig)))
					}
					return true
				})
			})
		case 5:
			if !h.contextual(t, format) {
				return false
			}
		case 6:
			if !h.chainContextual(t, format) {
				return false
			}
		case 8:
			if format != 1 || len(t) < 6 {
				continue
			}
			nb := ahCount(t, 4)
			p := 6 + 2*nb
			nl := ahCount(t, p)
			p += 2 + 2*nl
			a := ahArr(t, p+2, ahCount(t, p), 2)
			for i := 0; i < len(a); i += 2 {
				h.capture(uint32(be.Uint16(a[i:])))
			}
		}
	}
	return true
}

func (h *ahGsubHandler) contextual(t []byte, format uint16) bool {
	switch format {
	case 1, 2:
		pos := 4
		if format == 2 {
			pos = 6
		}
		return ahSubOffsets(t, pos+2, ahCount(t, pos), func(set []byte) bool {
			return ahSubOffsets(set, 2, ahCount(set, 0), func(rule []byte) bool {
				if len(rule) < 4 {
					return true
				}
				gc, sc := int(be.Uint16(rule)), int(be.Uint16(rule[2:]))
				return ahSeqLookups(rule, 4+2*max(gc-1, 0), sc, h.processLookup)
			})
		})
	case 3:
		if len(t) < 6 {
			return true
		}
		gc, sc := int(be.Uint16(t[2:])), int(be.Uint16(t[4:]))
		return ahSeqLookups(t, 6+2*gc, sc, h.processLookup)
	}
	return true
}

func (h *ahGsubHandler) chainContextual(t []byte, format uint16) bool {
	switch format {
	case 1, 2:
		pos := 4
		if format == 2 {
			pos = 10
		}
		return ahSubOffsets(t, pos+2, ahCount(t, pos), func(set []byte) bool {
			return ahSubOffsets(set, 2, ahCount(set, 0), func(rule []byte) bool {
				p := 2 + 2*ahCount(rule, 0)
				p += 2 + 2*max(ahCount(rule, p)-1, 0)
				p += 2 + 2*ahCount(rule, p)
				if p+2 > len(rule) {
					return true
				}
				return ahSeqLookups(rule, p+2, ahCount(rule, p), h.processLookup)
			})
		})
	case 3:
		p := 4 + 2*ahCount(t, 2)
		p += 2 + 2*ahCount(t, p)
		p += 2 + 2*ahCount(t, p)
		if p+2 > len(t) {
			return true
		}
		return ahSeqLookups(t, p+2, ahCount(t, p), h.processLookup)
	}
	return true
}

// ahCluster is a shaped cluster's glyphs.
type ahCluster []uint32

// clusterFeature returns the lookup indices of style's feature when the
// cluster shaper would apply it, or ok false for nominal shaping.
func (s *ahShaper) clusterFeature(style *ahStyle) (feat []byte, ok bool) {
	g := s.gsub
	if style.feature == "" || g == nil || g.scripts == nil || g.features == nil || g.lookups == nil {
		return nil, false
	}
	tags, n := ahScriptTags(ahScripts[style.script].tag)
	idx := -1
	for _, t := range tags[:n] {
		if idx = g.scriptIndex(t); idx >= 0 {
			break
		}
	}
	if idx < 0 {
		for _, t := range []string{"DFLT", "dflt", "latn"} {
			if idx = g.scriptIndex(ahTag(t)); idx >= 0 {
				break
			}
		}
	}
	sc := g.script(idx)
	if sc == nil {
		return nil, false
	}
	o := int(be.Uint16(sc))
	if o == 0 || o+6 > len(sc) {
		return nil, false
	}
	fi := ahFeatureIndices(sc[o:])
	want := ahTag(style.feature)
	recs := g.featureRecords()
	for k := 0; k < len(fi); k += 2 {
		i := int(be.Uint16(fi[k:]))
		if 6*i+6 <= len(recs) && be.Uint32(recs[6*i:]) == want {
			_, f := g.feature(i)
			if f == nil {
				return nil, false
			}
			return ahLookupIndices(f), true
		}
	}
	return nil, false
}

// shape matches skrifa's ClusterShaper::shape.
func (s *ahShaper) shape(cluster string, feat []byte, useFeat bool, out ahCluster) ahCluster {
	out = out[:0]
	for _, r := range cluster {
		g, _ := s.cmap.lookup(r)
		out = append(out, g)
	}
	if !useFeat {
		return out
	}
	did := false
	for k := 0; k < len(feat); k += 2 {
		li := int(be.Uint16(feat[k:]))
		for i := range out {
			if s.applySingle(li, &out[i]) {
				did = true
			}
		}
	}
	if !did {
		out = out[:0]
	}
	return out
}

func (s *ahShaper) applySingle(li int, g *uint32) bool {
	typ, subs := s.gsub.lookup(li, s.subs2)
	s.subs2 = subs
	if typ != 1 {
		return false
	}
	for _, t := range subs {
		if len(t) < 6 {
			continue
		}
		switch be.Uint16(t) {
		case 1:
			c, ok := ahCov(t, 2)
			if !ok || !c.has(*g) {
				continue
			}
			*g = uint32(uint16(int32(*g) + int32(int16(be.Uint16(t[4:])))))
			return true
		case 2:
			c, ok := ahCov(t, 2)
			if !ok {
				continue
			}
			i, found := c.index(*g)
			if !found {
				continue
			}
			a := ahArr(t, 6, ahCount(t, 4), 2)
			if 2*i+2 > len(a) {
				continue
			}
			*g = uint32(be.Uint16(a[2*i:]))
			return true
		}
	}
	return false
}
