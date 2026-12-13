package font

import (
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/samyfodil/avrid/pagemem"
)

// Shaping text into positioned glyphs as HarfBuzz's OpenType shaper does
// (hb-ot-shape.cc): the default shaper, and the Arabic and Hebrew ones.

// Shaped is a shaped glyph: its index, the byte offset in the text of the
// first character of its cluster, its advance and its offset from the pen,
// y up.
type Shaped struct {
	ID      uint16
	Cluster int32
	Adv     float32
	X, Y    float32
}

// ShapeOptions say how to shape a run.
type ShapeOptions struct {
	Scale  float32 // output units per font unit
	Round  bool    // round glyph advances to whole output units, as hinting does
	RTL    bool
	NoLiga bool // without the liga and clig features
	NoKern bool // without the kern feature
	NoCalt bool // without the calt feature
	// Script is the script, as ScriptOf gives it, to shape text of none
	// in: the script of the run it sits in.
	Script uint8
	// Caps are the capitals features to turn on, CapsFeatures bits.
	Caps uint8
	// Features are more features to turn on or off after those, eight
	// bytes each: the tag, then the value, both big-endian. A later one of
	// a tag wins, and a value above 1 picks that alternate.
	Features string
	// IgnoreVS leaves emoji and text variation selectors to what the font
	// has of them: no sequence falls back for its presentation.
	IgnoreVS bool
	// Presentation is the presentation font-variant-emoji asks of emoji
	// with no variation selector, a Present value, as if they had one.
	Presentation uint8
}

// ShapeOptions.Presentation values: none, text (VS15), emoji (VS16), or
// each emoji's default.
const (
	PresentNone = iota
	PresentText
	PresentEmoji
	PresentUnicode
)

// CapsFeatures are the features font-variant-caps turns on, a bit of
// ShapeOptions.Caps each.
var CapsFeatures = [...]string{"smcp", "c2sc", "pcap", "c2pc", "unic", "titl"}

// HasFeature reports whether f's glyph substitutions have feature t for
// script, as ScriptOf gives it, in its default language system.
func (f *Font) HasFeature(script uint8, t string) bool {
	l := &f.gsub
	si := -1
	if script != 0 && int(script) <= len(scripts) && scripts[script-1].tag != 0 {
		si = findRecord(l.scripts, 6, scripts[script-1].tag)
	}
	for _, k := range [...]uint32{tagDFLT, tagDflt, tagLatn} {
		if si >= 0 {
			break
		}
		si = findRecord(l.scripts, 6, k)
	}
	if si < 0 {
		return false
	}
	ls := langSys(l.script(si), -1)
	n := min(u16(ls, 4), max(len(ls)-6, 0)/2)
	for k := range n {
		if fi := u16(ls, 6+2*k); fi < l.featureCount() && l.featureTag(fi) == tag(t) {
			return true
		}
	}
	return false
}

// Shaper shapes runs of text, reusing its buffers, which it keeps in an
// arena.
type Shaper struct {
	present  uint8 // ShapeOptions.Presentation, PresentNone with IgnoreVS
	b        otBuffer
	c        otApply
	glyphs   pagemem.Vec[Shaped]
	matchArr [maxContextLen]int
}

// NewShaper returns a Shaper keeping its buffers in a.
func NewShaper(a *pagemem.Arena) Shaper {
	return Shaper{b: otBuffer{infoV: pagemem.NewVec[glyphInfo](a, 64), outV: pagemem.NewVec[glyphInfo](a, 64),
		posV: pagemem.NewVec[glyphPos](a, 64)}, glyphs: pagemem.NewVec[Shaped](a, 64)}
}

const contextLen = 5

// Feature flags.
const (
	ffGlobal = 1 << iota
	ffHasFallback
	ffManualZWNJ
	ffManualZWJ
)

const globalMask = 1 << 31

type planLookup struct {
	index             int
	mask              uint32
	autoZWNJ, autoZWJ bool
	digest            digest
}

const (
	shaperDefault = iota
	shaperArabic
	shaperHebrew
)

type planKey struct {
	script         uint32
	rtl            bool
	noLiga, noKern bool
	noCalt         bool
	caps           uint8
	features       string
}

type shapePlan struct {
	key                        planKey
	lookups                    [2][]planLookup
	shaper                     int
	arabicMasks                [8]uint32
	kernMask, rtlmMask         uint32
	applyGPOS, applyKern       bool
	hasGPOSMark                bool
	fallbackMarks, adjustMarks bool
	fallbackClasses            bool
	scriptRTL                  bool
	// morx is set where the font's morx table substitutes, in place of
	// GSUB, which it lacks.
	morx bool
	// defaultMask is the mask each glyph starts with: the global bit, and
	// the values of global features set above 1.
	defaultMask uint32
	// ascii is how each printable ASCII character comes to be positioned
	// where none is substituted, or nil; asciiSlow has a bit for those
	// that may be, or have no glyph.
	ascii     *[asciiLen]glyphInfo
	asciiSlow [2]uint64
}

// asciiLen is how many printable ASCII characters there are, from space.
const asciiLen = 0x7f - ' '

// planCache holds a font's shaping plans.
type planCache struct {
	mu    sync.Mutex
	plans atomic.Pointer[[]*shapePlan]
}

func (f *Font) plan(k planKey) *shapePlan {
	if ps := f.planCache.plans.Load(); ps != nil {
		for _, p := range *ps {
			if p.key == k {
				return p
			}
		}
	}
	f.planCache.mu.Lock()
	defer f.planCache.mu.Unlock()
	var old []*shapePlan
	if ps := f.planCache.plans.Load(); ps != nil {
		old = *ps
		for _, p := range old {
			if p.key == k {
				return p
			}
		}
	}
	p := f.compilePlan(k)
	ps := append(append(make([]*shapePlan, 0, len(old)+1), old...), p)
	f.planCache.plans.Store(&ps)
	return p
}

type featureInfo struct {
	tag   uint32
	seq   int
	max   int
	def   int // the value of a global feature
	flags int
	stage [2]int
	index [2]int
	mask  uint32
}

// planBuilder collects the features a plan asks for.
type planBuilder struct {
	f        *Font
	tables   [2]*layoutTable
	scripts  [2][]byte
	langs    [2][]byte
	chosen   [2]uint32
	features []featureInfo
	stage    [2]int
}

func (pb *planBuilder) add(t string, flags, value int) { pb.addTag(tag(t), flags, value) }

func (pb *planBuilder) addTag(t uint32, flags, value int) {
	fe := featureInfo{tag: t, seq: len(pb.features), max: value, flags: flags, stage: pb.stage}
	if flags&ffGlobal != 0 {
		fe.def = value
	}
	pb.features = append(pb.features, fe)
}

func (pb *planBuilder) enable(t string, flags int) { pb.add(t, flags|ffGlobal, 1) }

func (pb *planBuilder) gsubPause() { pb.stage[0]++ }

// featureIndex is the index of the feature tagged t of the language
// system of table i, or -1; the first listed wins.
func (pb *planBuilder) featureIndex(i int, t uint32) int {
	ls := pb.langs[i]
	if ls == nil {
		return -1
	}
	l := pb.tables[i]
	n := min(u16(ls, 4), max(len(ls)-6, 0)/2)
	for k := range n {
		fi := u16(ls, 6+2*k)
		if fi < l.featureCount() && l.featureTag(fi) == t {
			return fi
		}
	}
	return -1
}

func (pb *planBuilder) hasFeature(t string) bool {
	return pb.featureIndex(0, tag(t)) >= 0 || pb.featureIndex(1, tag(t)) >= 0
}

var arabicFeatures = [7]string{"isol", "fina", "fin2", "fin3", "medi", "med2", "init"}

func (f *Font) compilePlan(k planKey) *shapePlan {
	pb := planBuilder{f: f, tables: [2]*layoutTable{&f.gsub, &f.gpos}}
	eng := tag("ENG ")
	for i, l := range pb.tables {
		si := -1
		if k.script != 0 {
			si = findRecord(l.scripts, 6, k.script)
			pb.chosen[i] = k.script
		}
		for _, t := range [...]uint32{tagDFLT, tagDflt, tagLatn} {
			if si >= 0 {
				break
			}
			si, pb.chosen[i] = findRecord(l.scripts, 6, t), t
		}
		if si < 0 {
			pb.chosen[i] = 0
			continue
		}
		s := l.script(si)
		li := findRecord(sub(s, 2), 6, eng)
		if li < 0 {
			li = findRecord(sub(s, 2), 6, tagDflt)
		}
		pb.scripts[i], pb.langs[i] = s, langSys(s, li)
	}
	p := &shapePlan{key: k, defaultMask: globalMask}
	switch k.script {
	case tagArab:
		p.shaper = shaperArabic
	case tagSyrc, tag("mong"), tag("nko "):
		if pb.chosen[0] != tagDFLT {
			p.shaper = shaperArabic
		}
	case tagHebr:
		p.shaper = shaperHebrew
	}
	switch k.script {
	case tagArab, tagHebr, tagSyrc, tag("thaa"), tag("nko "):
		p.scriptRTL = true
	}

	pb.enable("rvrn", 0)
	pb.gsubPause()
	if k.rtl {
		pb.enable("rtla", 0)
		pb.add("rtlm", 0, 1)
	} else {
		pb.enable("ltra", 0)
		pb.enable("ltrm", 0)
	}
	pb.add("frac", 0, 1)
	pb.add("numr", 0, 1)
	pb.add("dnom", 0, 1)
	if p.shaper == shaperArabic {
		pb.enable("stch", 0)
		pb.gsubPause()
		pb.enable("ccmp", ffManualZWJ)
		pb.enable("locl", ffManualZWJ)
		pb.gsubPause()
		for _, t := range arabicFeatures {
			flags := ffManualZWJ
			if k.script == tagArab && t[3] != '2' && t[3] != '3' {
				flags |= ffHasFallback
			}
			pb.add(t, flags, 1)
			pb.gsubPause()
		}
		pb.gsubPause()
		pb.enable("rlig", ffManualZWJ|ffHasFallback)
		if k.script == tagArab {
			pb.gsubPause()
		}
		pb.enable("calt", ffManualZWJ)
		if !pb.hasFeature("rclt") {
			pb.gsubPause()
		}
		pb.enable("liga", ffManualZWJ)
		pb.enable("clig", ffManualZWJ)
		pb.enable("mset", ffManualZWJ)
	}
	for _, t := range [...]string{"abvm", "blwm", "ccmp", "locl", "rlig"} {
		pb.enable(t, 0)
	}
	pb.enable("mark", ffManualZWNJ|ffManualZWJ)
	pb.enable("mkmk", ffManualZWNJ|ffManualZWJ)
	for _, t := range [...]string{"calt", "clig", "curs", "dist", "liga", "rclt"} {
		pb.enable(t, 0)
	}
	pb.enable("kern", ffHasFallback)
	if k.noLiga {
		pb.add("liga", ffGlobal, 0)
		pb.add("clig", ffGlobal, 0)
	}
	if k.noKern {
		pb.add("kern", ffGlobal, 0)
	}
	if k.noCalt {
		pb.add("calt", ffGlobal, 0)
	}
	for i, t := range CapsFeatures {
		if k.caps>>i&1 != 0 {
			pb.enable(t, 0)
		}
	}
	for f := k.features; len(f) >= 8; f = f[8:] {
		pb.addTag(tag(f), ffGlobal, int(uint32(f[4])<<24|uint32(f[5])<<16|uint32(f[6])<<8|uint32(f[7])))
	}
	pb.compile(p)

	gposKern := false
	for _, fe := range pb.features {
		switch fe.tag {
		case tag("kern"):
			p.kernMask = fe.mask
			gposKern = fe.index[1] >= 0
		case tag("rtlm"):
			p.rtlmMask = fe.mask & -fe.mask
		case tag("mark"):
			p.hasGPOSMark = fe.mask != 0
		}
		if p.shaper == shaperArabic {
			for i, t := range arabicFeatures {
				if fe.tag == tag(t) {
					p.arabicMasks[i] = fe.mask & -fe.mask
				}
			}
		}
	}
	disableGPOS := p.shaper == shaperHebrew && pb.chosen[1] != tagHebr
	p.fallbackClasses = f.gdef.classes == nil
	p.applyGPOS = !disableGPOS && f.gpos.present()
	p.applyKern = (!gposKern || !p.applyGPOS) && f.kern != nil
	p.hasGPOSMark = p.hasGPOSMark && p.applyGPOS
	p.adjustMarks = !p.applyGPOS
	p.fallbackMarks = p.adjustMarks
	if p.morx = f.morx != nil && !f.gsub.present(); p.morx {
		p.shaper = shaperDefault
		return p
	}
	p.ascii, p.asciiSlow = f.asciiStart(p)
	return p
}

// asciiStart is each printable ASCII character as Shape leaves it before
// positioning in left-to-right plan p, and a bit for each a lookup of p
// may substitute or that has no glyph; nil for another plan.
func (f *Font) asciiStart(p *shapePlan) (*[asciiLen]glyphInfo, [2]uint64) {
	var slow [2]uint64
	if p.shaper != shaperDefault || p.key.rtl {
		return nil, slow
	}
	var gls [asciiLen]uint16
	for i := range gls {
		gls[i] = f.Index(rune(' ' + i))
	}
	var a [asciiLen]glyphInfo
	for i, gl := range gls {
		g := glyphInfo{cp: rune(' ' + i), mask: p.defaultMask}
		g.setUnicodeProps()
		for _, l := range p.lookups[0] {
			if gl == 0 {
				break
			}
			// Each glyph of left-to-right text has only the default mask.
			if lk := f.gsub.lookup(l.index); lk != nil && l.mask&p.defaultMask != 0 && substitutes(lk, int(gl), &gls) {
				gl = 0
			}
		}
		if gl == 0 {
			slow[i/64] |= 1 << (i % 64)
			continue
		}
		g.glyph, g.cp = gl, rune(gl)
		g.props = f.gdef.props(int(gl))
		if p.fallbackClasses {
			g.props = gpBase
		}
		a[i] = g
	}
	return &a, slow
}

// substitutes reports whether GSUB lookup lk may apply at glyph g in text
// of only the glyphs in text: g is covered as the first glyph of one of
// its subtables, whose ligatures or chained context could be made of
// those glyphs, or that is of a kind this does not look into.
func substitutes(lk []byte, g int, text *[asciiLen]uint16) bool {
	in := func(g int) bool {
		for _, t := range text {
			if t != 0 && int(t) == g {
				return true
			}
		}
		return false
	}
	meets := func(cov []byte) bool {
		for _, t := range text {
			if t != 0 && coverage(cov, int(t)) >= 0 {
				return true
			}
		}
		return false
	}
	typ := u16(lk, 0)
	for k := range u16(lk, 4) {
		st := sub(lk, u16(lk, 6+2*k))
		t := typ
		if t == 7 {
			if u16(st, 0) != 1 {
				continue
			}
			t = u16(st, 2)
			st = sub(st, u32(st, 4))
			if t == 7 {
				continue
			}
		}
		if st == nil {
			continue
		}
		f := u16(st, 0)
		switch {
		case t == 4 && f == 1:
			ci := coverage(sub(st, u16(st, 2)), g)
			if ci < 0 || ci >= u16(st, 4) {
				continue
			}
			set := sub(st, u16(st, 6+2*ci))
			for j := range u16(set, 0) {
				lig := sub(set, u16(set, 2+2*j))
				made := true
				for c := 1; c < u16(lig, 2) && made; c++ {
					made = in(u16(lig, 2+2*c))
				}
				if made {
					return true
				}
			}
		case t == 6 && f == 3:
			nb := u16(st, 2)
			o := 4 + 2*nb
			ni := u16(st, o)
			if ni == 0 || coverage(sub(st, u16(st, o+2)), g) < 0 {
				continue
			}
			nl := u16(st, o+2+2*ni)
			made := true
			for c := range nb + ni + nl {
				var off int
				switch {
				case c < nb:
					off = 4 + 2*c
				case c == nb:
					continue
				case c < nb+ni:
					off = o + 2 + 2*(c-nb)
				default:
					off = o + 2 + 2*ni + 2 + 2*(c-nb-ni)
				}
				if made = meets(sub(st, u16(st, off))); !made {
					break
				}
			}
			if made {
				return true
			}
		case t >= 1 && t <= 4, t == 8, (t == 5 || t == 6) && (f == 1 || f == 2):
			if coverage(sub(st, u16(st, 2)), g) >= 0 {
				return true
			}
		case t == 5 && f == 3:
			if coverage(sub(st, u16(st, 6)), g) >= 0 {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// compile merges the features, gives them mask bits and gathers their
// lookups, stage by stage.
func (pb *planBuilder) compile(p *shapePlan) {
	fs := pb.features
	for i := 1; i < len(fs); i++ {
		for j := i; j > 0 && (fs[j].tag < fs[j-1].tag || fs[j].tag == fs[j-1].tag && fs[j].seq < fs[j-1].seq); j-- {
			fs[j], fs[j-1] = fs[j-1], fs[j]
		}
	}
	j := 0
	for i := 1; i < len(fs); i++ {
		if fs[i].tag != fs[j].tag {
			j++
			fs[j] = fs[i]
			continue
		}
		if fs[i].flags&ffGlobal != 0 {
			fs[j].flags |= ffGlobal
			fs[j].max, fs[j].def = fs[i].max, fs[i].def
		} else {
			fs[j].flags &^= ffGlobal
			fs[j].max = max(fs[j].max, fs[i].max)
		}
		fs[j].flags |= fs[i].flags & ffHasFallback
		fs[j].stage[0] = min(fs[j].stage[0], fs[i].stage[0])
		fs[j].stage[1] = min(fs[j].stage[1], fs[i].stage[1])
	}
	if len(fs) > 0 {
		fs = fs[:j+1]
	}
	var req [2]int
	var reqTag [2]uint32
	var reqStage [2]int
	for t := range 2 {
		req[t] = -1
		if ls := pb.langs[t]; ls != nil {
			if r := u16(ls, 2); r != 0xffff && r < pb.tables[t].featureCount() {
				req[t], reqTag[t] = r, pb.tables[t].featureTag(r)
			}
		}
	}
	next := 1
	kept := fs[:0]
	for _, fe := range fs {
		if fe.max == 0 {
			continue
		}
		global := fe.flags&ffGlobal != 0 && fe.max == 1
		n := min(bits.Len(uint(fe.max)), 8)
		if !global && next+n > 31 {
			continue
		}
		found := false
		for t := range 2 {
			if reqTag[t] == fe.tag {
				reqStage[t] = fe.stage[t]
			}
			fe.index[t] = pb.featureIndex(t, fe.tag)
			found = found || fe.index[t] >= 0
		}
		if !found && fe.flags&ffHasFallback == 0 {
			continue
		}
		if global {
			fe.mask = globalMask
		} else {
			fe.mask = (1<<n - 1) << next
			p.defaultMask |= uint32(fe.def) << next & fe.mask
			next += n
		}
		kept = append(kept, fe)
	}
	pb.features = kept
	for t := range 2 {
		l := pb.tables[t]
		var lookups []planLookup
		add := func(fi int, mask uint32, zwnj, zwj bool) {
			if fi < 0 {
				return
			}
			ls := l.featureLookups(fi)
			n := min(u16(ls, 0), max(len(ls)-2, 0)/2)
			for k := range n {
				if li := u16(ls, 2+2*k); li < l.nLookups {
					lookups = append(lookups, planLookup{index: li, mask: mask, autoZWNJ: zwnj, autoZWJ: zwj})
				}
			}
		}
		stages := pb.stage[t] + 1
		last := 0
		for stage := range stages {
			if req[t] >= 0 && reqStage[t] == stage {
				add(req[t], globalMask, true, true)
			}
			for _, fe := range kept {
				if fe.stage[t] == stage {
					add(fe.index[t], fe.mask, fe.flags&ffManualZWNJ == 0, fe.flags&ffManualZWJ == 0)
				}
			}
			s := lookups[last:]
			for i := 1; i < len(s); i++ {
				for j := i; j > 0 && s[j].index < s[j-1].index; j-- {
					s[j], s[j-1] = s[j-1], s[j]
				}
			}
			w := 0
			for i := range s {
				if w > 0 && s[i].index == s[w-1].index {
					s[w-1].mask |= s[i].mask
					s[w-1].autoZWNJ = s[w-1].autoZWNJ && s[i].autoZWNJ
					s[w-1].autoZWJ = s[w-1].autoZWJ && s[i].autoZWJ
					continue
				}
				s[w] = s[i]
				w++
			}
			lookups = lookups[:last+w]
			last = len(lookups)
		}
		for i := range lookups {
			lookups[i].digest = lookupDigest(l.lookup(lookups[i].index), t == 1)
		}
		p.lookups[t] = lookups
	}
}

// Shape shapes text[start:end], the text around it its context, in font f.
// The glyphs come in logical order: right to left, draw them from the
// last. They stay valid until the next call.
// asciiFast turns on Shape's path for printable ASCII; tests turn it off.
var asciiFast = true

func (s *Shaper) Shape(f *Font, text []byte, start, end int, o ShapeOptions) []Shaped {
	b := &s.b
	s.glyphs.Truncate(0)
	if start >= end {
		return nil
	}
	n := 0
	var script uint32
	scriptRTL := false
	ascii := !o.RTL
	var chars [2]uint64
	for i := start; i < end; {
		r, w := utf8.DecodeRune(text[i:end])
		if script == 0 {
			script, scriptRTL = scriptOf(r)
		}
		if ascii = ascii && r >= ' ' && r < 0x7f; ascii {
			chars[(r-' ')/64] |= 1 << ((r - ' ') % 64)
		}
		n++
		i += w
	}
	if script == 0 && o.Script != 0 && int(o.Script) <= len(scripts) {
		sc := &scripts[o.Script-1]
		script, scriptRTL = sc.tag, sc.rtl
	}
	b.n, b.idx, b.outLen, b.haveOutput, b.ok, b.serial, b.attached = 0, 0, 0, false, true, 0, false
	b.maxLen = max(n*64, 1024)
	b.maxOps = max(n*1024, 1<<16)
	b.info, b.out, b.pos = b.infoV.Slice(), b.outV.Slice(), nil
	if !b.growInfo(n) {
		return nil
	}
	p := f.plan(planKey{script: script, rtl: o.RTL, noLiga: o.NoLiga, noKern: o.NoKern, noCalt: o.NoCalt, caps: o.Caps, features: o.Features})
	// Printable ASCII no lookup substitutes comes to be positioned as its
	// characters' glyphs, each a cluster.
	ascii = ascii && p.ascii != nil && chars[0]&p.asciiSlow[0] == 0 && chars[1]&p.asciiSlow[1] == 0 && asciiFast && o.Presentation != PresentEmoji
	b.rtl = o.RTL
	if ascii {
		for i := start; i < end; i++ {
			b.info[b.n] = p.ascii[text[i]-' ']
			b.info[b.n].cluster = uint32(i)
			b.n++
		}
	} else {
		s.prepare(f, p, text, start, end, o, script, scriptRTL)
	}
	s.c = otApply{f: f, b: b, matchArr: &s.matchArr, scale: o.Scale, nesting: maxNesting, digestStale: true}
	s.c.t, s.c.gpos = &f.gsub, false
	if p.morx {
		s.applyMorx(f, p)
	}
	for i := range p.lookups[0] {
		if !b.ok || ascii {
			break
		}
		s.c.applyString(&p.lookups[0][i])
	}

	s.position(f, p, o)

	if b.rtl {
		b.reverseRange(0, b.n)
	}
	b.deleteIgnorables()
	if o.RTL {
		b.reverseRange(0, b.n)
	}
	for i := range b.n {
		g, ps := &b.info[i], &b.pos[i]
		s.glyphs.Push(Shaped{ID: uint16(g.cp), Cluster: int32(g.cluster), Adv: ps.xAdv, X: ps.xOff, Y: ps.yOff})
	}
	return s.glyphs.Slice()
}

// prepare fills the buffer with text from start to end and makes it ready
// for plan p's substitutions: its glyphs, clusters and properties.
func (s *Shaper) prepare(f *Font, p *shapePlan, text []byte, start, end int, o ShapeOptions, script uint32, scriptRTL bool) {
	b := &s.b
	for i := start; i < end; {
		r, w := utf8.DecodeRune(text[i:end])
		g := &b.info[b.n]
		*g = glyphInfo{cp: r, cluster: uint32(i), mask: p.defaultMask}
		g.setUnicodeProps()
		b.n++
		i += w
	}
	s.setContinuations()
	s.formClusters()

	if scriptRTL != o.RTL && script != 0 {
		native := scriptRTL
		if scriptRTL && !o.RTL {
			number, letter := false, false
			for i := range b.n {
				switch gc := b.info[i].gc; {
				case isLetterCategory(gc):
					letter = true
				case gc == gcNd:
					number = true
				}
			}
			if number && !letter {
				native = false
			}
		}
		if native != o.RTL {
			s.reverseGraphemes()
			b.rtl = native
		}
	}

	if b.rtl && p.rtlmMask != 0 {
		for i := range b.n {
			b.info[i].mask |= p.rtlmMask
		}
	}
	s.present = o.Presentation
	if o.IgnoreVS {
		s.present = PresentNone
	}
	s.normalize(f, p, o.IgnoreVS)
	if p.shaper == shaperArabic {
		s.arabicJoining(text, start, end, p)
	}
	if p.fallbackMarks {
		s.recategorizeMarks()
	}
	for i := range b.n {
		g := &b.info[i]
		g.cp = rune(g.glyph)
		g.props = f.gdef.props(int(g.cp))
		g.lig = 0
	}
	if p.fallbackClasses {
		for i := range b.n {
			g := &b.info[i]
			if g.gc == gcMn && g.uflags&upIgnorable == 0 {
				g.props = gpMark
			} else {
				g.props = gpBase
			}
		}
	}
}

func (g *glyphInfo) setUnicodeProps() {
	r := g.cp
	g.gc = category(r)
	g.uflags, g.ccc = 0, 0
	if r < 0x80 {
		return
	}
	if defaultIgnorable(r) {
		g.uflags |= upIgnorable
		switch {
		case r == 0x200c:
			g.uflags |= upZWNJ
		case r == 0x200d:
			g.uflags |= upZWJ
		case r >= 0x180b && r <= 0x180d, r == 0x180f, r >= 0xe0020 && r <= 0xe007f, r == 0x34f:
			g.uflags |= upHidden
		}
	}
	if isMarkCategory(g.gc) {
		g.uflags |= upContinuation
		g.ccc = modifiedClass(r)
	}
}

// setContinuations marks what continues the grapheme before it besides
// marks, as HarfBuzz's hb_set_unicode_props does: skin tone modifiers,
// the second regional indicator of a pair, a zero width joiner and the
// pictograph after it, and tags.
func (s *Shaper) setContinuations() {
	b := &s.b
	for i := 0; i < b.n; i++ {
		g := &b.info[i]
		switch r := g.cp; {
		case r < 0x80:
		case g.gc == gcSk && r >= 0x1f3fb && r <= 0x1f3ff, r >= 0xff9e && r <= 0xff9f, r >= 0xe0020 && r <= 0xe007f:
			g.uflags |= upContinuation
		case regionalIndicator(r):
			if i > 0 && regionalIndicator(b.info[i-1].cp) && b.info[i-1].uflags&upContinuation == 0 {
				g.uflags |= upContinuation
			}
		case g.uflags&upZWJ != 0:
			g.uflags |= upContinuation
			if i+1 < b.n && ExtPict(b.info[i+1].cp) {
				i++
				b.info[i].uflags |= upContinuation
			}
		}
	}
}

// graphemeEnd is the end of the grapheme starting at i.
func (s *Shaper) graphemeEnd(i int) int {
	b := &s.b
	for i++; i < b.n && b.info[i].uflags&upContinuation != 0; i++ {
	}
	return i
}

func (s *Shaper) formClusters() {
	b := &s.b
	for i := 0; i < b.n; {
		e := s.graphemeEnd(i)
		b.mergeClusters(i, e)
		i = e
	}
}

func (s *Shaper) reverseGraphemes() {
	b := &s.b
	for i := 0; i < b.n; {
		e := s.graphemeEnd(i)
		b.reverseRange(i, e)
		i = e
	}
	b.reverseRange(0, b.n)
}

// normalize decomposes, reorders and recomposes marks to what the font has
// glyphs for (hb-ot-shape-normalize.cc).
func (s *Shaper) normalize(f *Font, p *shapePlan, ignoreVS bool) {
	b := &s.b
	b.clearOutput()
	count := b.n
	allSimple := true
	hasCGJ := false
	for b.idx < count && b.ok {
		end := b.idx + 1
		for end < count && !b.info[end].isUnicodeMark() {
			end++
		}
		if end < count {
			end--
		}
		for b.idx < end && b.ok {
			g := b.cur()
			gl := f.Index(g.cp)
			if gl == 0 || s.present != PresentNone && IsEmoji(g.cp) {
				break
			}
			g.glyph = gl
			b.nextGlyph()
		}
		for b.idx < end && b.ok {
			s.decomposeCurrent(f, true)
		}
		if b.idx >= count || !b.ok {
			break
		}
		allSimple = false
		end = b.idx + 1
		for end < count && b.info[end].isUnicodeMark() {
			end++
		}
		vs := false
		for i := b.idx; i < end; i++ {
			vs = vs || variationSelector(b.info[i].cp)
		}
		if vs {
			s.variationCluster(f, end, ignoreVS)
		}
		for b.idx < end && b.ok {
			s.decomposeCurrent(f, false)
		}
	}
	if b.outLen != count {
		allSimple = false
	}
	b.sync()
	if allSimple {
		return
	}
	info := b.info
	for i := 0; i < b.n; i++ {
		if info[i].cp == 0x34f {
			hasCGJ = true
		}
		if info[i].ccc == 0 {
			continue
		}
		end := i + 1
		for end < b.n && info[end].ccc != 0 {
			end++
		}
		if end-i <= 32 {
			b.sortMarks(i, end)
			if p.shaper == shaperArabic {
				s.reorderMarksArabic(i, end)
			}
		}
		i = end
	}
	if hasCGJ {
		for i := 1; i+1 < b.n; i++ {
			if info[i].cp == 0x34f && (info[i+1].ccc == 0 || info[i-1].ccc <= info[i+1].ccc) {
				info[i].uflags &^= upHidden
			}
		}
	}
	b.clearOutput()
	count = b.n
	starter := 0
	b.nextGlyph()
	for b.idx < count && b.ok {
		cur := b.cur()
		if cur.isUnicodeMark() && (starter == b.outLen-1 || b.prev().ccc < cur.ccc) {
			if c, ok := s.compose(f, p, b.out[starter].cp, cur.cp); ok {
				if gl := f.Index(c); gl != 0 {
					b.nextGlyph()
					b.mergeOutClusters(starter, b.outLen)
					b.outLen--
					st := &b.out[starter]
					st.cp, st.glyph = c, gl
					st.setUnicodeProps()
					continue
				}
			}
		}
		b.nextGlyph()
		if b.prev().ccc == 0 {
			starter = b.outLen - 1
		}
	}
	b.sync()
}

// variationCluster gives the glyphs of the cluster up to end, with a
// variation selector in it, as HarfBuzz's
// handle_variation_selector_cluster does: a character and the selector
// after it take the glyph of their sequence, if the font has one, and
// the other characters their own.
func (s *Shaper) variationCluster(f *Font, end int, ignoreVS bool) {
	b := &s.b
	for b.idx < end-1 && b.ok {
		if !variationSelector(b.info[b.idx+1].cp) {
			b.cur().glyph = f.Index(b.cur().cp)
			b.nextGlyph()
			continue
		}
		if gl, ok := variationGlyph(f, b.cur().cp, b.info[b.idx+1].cp, ignoreVS); ok {
			b.mergeClusters(b.idx, b.idx+2)
			b.cur().glyph = gl
			b.nextGlyph()
			b.skipGlyph()
		} else {
			b.cur().glyph = f.Index(b.cur().cp)
			b.nextGlyph()
			b.cur().glyph = f.Index(b.cur().cp)
			b.nextGlyph()
		}
		for b.idx < end && b.ok && variationSelector(b.cur().cp) {
			b.cur().glyph = f.Index(b.cur().cp)
			b.nextGlyph()
		}
	}
	if b.idx < end && b.ok {
		b.cur().glyph = f.Index(b.cur().cp)
		b.nextGlyph()
	}
}

// variationGlyph is the glyph of r followed by variation selector vs as
// Blink gives it to HarfBuzz (HarfBuzzFace's GetGlyph): the font's glyph
// for the sequence; for an emoji or text variation sequence the font has
// none of, the glyph for r unless the font draws the other presentation
// (it has color glyphs and vs asks for text, or none and vs asks for
// emoji), then 0, so that the sequence falls back to another font. ok is
// false if neither is found. ignoreVS leaves the emoji and text
// variation sequences to the font's own, as Blink's second fallback pass
// does.
func variationGlyph(f *Font, r, vs rune, ignoreVS bool) (gl uint16, ok bool) {
	if ignoreVS || !emojiVariation(r, vs) {
		return f.Variation(r, vs)
	}
	if gl, ok := f.Variation(r, vs); ok {
		return gl, true
	}
	if gl = f.Index(r); gl == 0 {
		return 0, false
	}
	if f.HasColor() == (vs == 0xfe0e) {
		return 0, true
	}
	return gl, true
}

var dageshForms = [...]rune{
	0xfb30, 0xfb31, 0xfb32, 0xfb33, 0xfb34, 0xfb35, 0xfb36, 0, 0xfb38, 0xfb39, 0xfb3a, 0xfb3b, 0xfb3c, 0,
	0xfb3e, 0, 0xfb40, 0xfb41, 0, 0xfb43, 0xfb44, 0, 0xfb46, 0xfb47, 0xfb48, 0xfb49, 0xfb4a,
}

func (s *Shaper) compose(f *Font, p *shapePlan, a, b rune) (rune, bool) {
	c, ok := compose(a, b)
	if ok || p.shaper != shaperHebrew || p.hasGPOSMark {
		return c, ok
	}
	switch b {
	case 0x5b4:
		if a == 0x5d9 {
			return 0xfb1d, true
		}
	case 0x5b7:
		switch a {
		case 0x5f2:
			return 0xfb1f, true
		case 0x5d0:
			return 0xfb2e, true
		}
	case 0x5b8:
		if a == 0x5d0 {
			return 0xfb2f, true
		}
	case 0x5b9:
		if a == 0x5d5 {
			return 0xfb4b, true
		}
	case 0x5bc:
		switch {
		case a >= 0x5d0 && a <= 0x5ea:
			c := dageshForms[a-0x5d0]
			return c, c != 0
		case a == 0xfb2a:
			return 0xfb2c, true
		case a == 0xfb2b:
			return 0xfb2d, true
		}
	case 0x5bf:
		switch a {
		case 0x5d1:
			return 0xfb4c, true
		case 0x5db:
			return 0xfb4d, true
		case 0x5e4:
			return 0xfb4e, true
		}
	case 0x5c1:
		switch a {
		case 0x5e9:
			return 0xfb2a, true
		case 0xfb49:
			return 0xfb2c, true
		}
	case 0x5c2:
		switch a {
		case 0x5e9:
			return 0xfb2b, true
		case 0xfb49:
			return 0xfb2d, true
		}
	}
	return 0, false
}

func (s *Shaper) outputChar(f *Font, r rune, gl uint16) {
	b := &s.b
	b.cur().glyph = gl
	if g := b.outputGlyph(r); g != nil {
		g.setUnicodeProps()
	}
}

// decomposeTo outputs the decomposition of ab that the font has glyphs
// for, the shortest if shortest, and how many characters that is.
func (s *Shaper) decomposeTo(f *Font, shortest bool, ab rune, depth int) int {
	a, bb, ok := decompose(ab)
	if !ok || depth > 8 {
		return 0
	}
	var bg uint16
	if bb != 0 {
		if bg = f.Index(bb); bg == 0 {
			return 0
		}
	}
	ag := f.Index(a)
	if !shortest || ag == 0 {
		if n := s.decomposeTo(f, shortest, a, depth+1); n > 0 {
			if bb != 0 {
				s.outputChar(f, bb, bg)
				return n + 1
			}
			return n
		}
	}
	if ag != 0 {
		s.outputChar(f, a, ag)
		if bb != 0 {
			s.outputChar(f, bb, bg)
			return 2
		}
		return 1
	}
	return 0
}

func (s *Shaper) decomposeCurrent(f *Font, shortest bool) {
	b := &s.b
	cur := b.cur()
	u := cur.cp
	if s.present != PresentNone && IsEmoji(u) {
		vs := rune(0xfe0e)
		if s.present == PresentEmoji || s.present == PresentUnicode && EmojiPresentation(u) {
			vs = 0xfe0f
		}
		if gl, ok := variationGlyph(f, u, vs, false); ok {
			cur.glyph = gl
			b.nextGlyph()
			return
		}
	}
	gl := f.Index(u)
	if shortest && gl != 0 {
		cur.glyph = gl
		b.nextGlyph()
		return
	}
	if s.decomposeTo(f, shortest, u, 0) > 0 {
		b.skipGlyph()
		return
	}
	if gl != 0 {
		cur.glyph = gl
		b.nextGlyph()
		return
	}
	if cur.gc == gcZs {
		if t := spaceFallback(u); t != spaceNot {
			if sg := f.Index(' '); sg != 0 {
				cur.space = t
				cur.glyph = sg
				b.nextGlyph()
				return
			}
		}
	}
	if u == 0x2011 {
		if hg := f.Index(0x2010); hg != 0 {
			cur.glyph = hg
			b.nextGlyph()
			return
		}
	}
	cur.glyph = 0
	b.nextGlyph()
}

var modifierMarks = [...]rune{0x654, 0x655, 0x658, 0x6dc, 0x6e3, 0x6e7, 0x6e8, 0x8ca, 0x8cb, 0x8cd, 0x8ce, 0x8cf, 0x8d3, 0x8f3}

func isMCM(r rune) bool {
	for _, m := range modifierMarks {
		if r == m {
			return true
		}
	}
	return false
}

// reorderMarksArabic moves the modifier combining marks of classes 220
// and 230 to the start of a run of marks (Unicode TR #53).
func (s *Shaper) reorderMarksArabic(start, end int) {
	b := &s.b
	info := b.info
	i := start
	for cc := uint8(220); cc <= 230; cc += 10 {
		for i < end && info[i].ccc < cc {
			i++
		}
		if i == end {
			break
		}
		if info[i].ccc > cc {
			continue
		}
		j := i
		for j < end && info[j].ccc == cc && isMCM(info[j].cp) {
			j++
		}
		if i == j {
			continue
		}
		b.mergeClusters(start, j)
		var tmp [32]glyphInfo
		k := copy(tmp[:], info[i:j])
		copy(info[start+k:j], info[start:i])
		copy(info[start:], tmp[:k])
		newStart := start + j - i
		nc := uint8(22)
		if cc == 230 {
			nc = 26
		}
		for ; start < newStart; start++ {
			info[start].ccc = nc
		}
		i = j
	}
}

var arabicStates = [7][6][3]uint8{
	{{7, 7, 0}, {7, 0, 2}, {7, 0, 1}, {7, 0, 2}, {7, 0, 1}, {7, 0, 6}},
	{{7, 7, 0}, {7, 0, 2}, {7, 0, 1}, {7, 0, 2}, {7, 2, 5}, {7, 0, 6}},
	{{7, 7, 0}, {7, 0, 2}, {6, 1, 1}, {6, 1, 3}, {6, 1, 4}, {6, 1, 6}},
	{{7, 7, 0}, {7, 0, 2}, {4, 1, 1}, {4, 1, 3}, {4, 1, 4}, {4, 1, 6}},
	{{7, 7, 0}, {7, 0, 2}, {5, 0, 1}, {5, 0, 2}, {5, 2, 5}, {5, 0, 6}},
	{{7, 7, 0}, {7, 0, 2}, {0, 0, 1}, {0, 0, 2}, {0, 2, 5}, {0, 0, 6}},
	{{7, 7, 0}, {7, 0, 2}, {7, 0, 1}, {7, 0, 2}, {7, 3, 5}, {7, 0, 6}},
}

// arabicJoining picks each letter's joining form from its neighbours',
// those of the context too.
func (s *Shaper) arabicJoining(text []byte, start, end int, p *shapePlan) {
	b := &s.b
	prev, state := -1, uint8(0)
	for i, k := start, 0; i > 0 && k < contextLen; k++ {
		r, w := utf8.DecodeLastRune(text[:i])
		i -= w
		t := joiningType(r, category(r))
		if t == jtT {
			continue
		}
		state = arabicStates[state][t][2]
		break
	}
	for i := range b.n {
		g := &b.info[i]
		t := joiningType(g.cp, g.gc)
		if t == jtT {
			g.action = 7
			continue
		}
		e := arabicStates[state][t]
		if e[0] != 7 && prev >= 0 {
			b.info[prev].action = e[0]
		}
		g.action = e[1]
		prev, state = i, e[2]
	}
	for i, k := end, 0; i < len(text) && k < contextLen; k++ {
		r, w := utf8.DecodeRune(text[i:])
		i += w
		t := joiningType(r, category(r))
		if t == jtT {
			continue
		}
		if e := arabicStates[state][t]; e[0] != 7 && prev >= 0 {
			b.info[prev].action = e[0]
		}
		break
	}
	for i := range b.n {
		g := &b.info[i]
		g.mask |= p.arabicMasks[g.action&7]
	}
}

// advancer gives glyphs of a face their advances as the shaper does,
// scale output units per font unit, rounded to whole ones if round.
type advancer struct {
	f        *Font
	scale    float32
	round    bool
	hinted   int32
	autoPPEM float32
}

func newAdvancer(f *Font, scale float32, round bool) advancer {
	a := advancer{f: f, scale: scale, round: round}
	if !round || !f.hintNormal {
		return a
	}
	ppem := float32(math.Round(float64(mul(scale, f.UnitsPerEm))*64)) / 64
	// A face Chrome hints with its own instructions advances by its
	// advance scaled to 26.6 at the ppem its hinting uses, then rounded;
	// one it hints fully with the autohinter by the advance of its hinted
	// outline.
	if f.tt != nil && f.tt.interpret {
		a.hinted = f.tt.scale(ppem, int32(f.UnitsPerEm), true)
	} else {
		a.autoPPEM = ppem
	}
	return a
}

func (a *advancer) advance(g uint16) float32 {
	f := a.f
	if f.cbdt != nil {
		if v, ok := f.bitmapAdvance(g, mul(a.scale, f.UnitsPerEm)); ok {
			return v
		}
	}
	if a.hinted != 0 {
		return float32(ttRound(ahFixedMul(int32(f.Advance(g)), a.hinted)) / 64)
	}
	if a.autoPPEM != 0 {
		if v, ok := f.autohintAdvance(g, a.autoPPEM); ok {
			return v
		}
	}
	v := float32(f.Advance(g) * a.scale)
	if a.round {
		v = float32(math.Round(float64(v)))
	}
	return v
}

// GlyphAdvance is glyph g's advance as the shaper gives it before GPOS
// and kerning, scale output units per font unit, rounded to whole ones if
// round.
func (f *Font) GlyphAdvance(g uint16, scale float32, round bool) float32 {
	a := newAdvancer(f, scale, round)
	return a.advance(g)
}

// position gives the glyphs their advances and runs GPOS, or the kern
// table, over them.
func (s *Shaper) position(f *Font, p *shapePlan, o ShapeOptions) {
	b := &s.b
	if b.posV.Len() < b.n {
		b.posV.Resize(b.n + b.n/2 + 8)
	}
	b.pos = b.posV.Slice()[:b.n]
	clear(b.pos)
	av := newAdvancer(f, o.Scale, o.Round)
	adv := av.advance
	hasSpace := false
	for i := range b.n {
		b.pos[i].xAdv = adv(uint16(b.info[i].cp))
		hasSpace = hasSpace || b.info[i].space != 0
	}
	if hasSpace {
		s.fallbackSpaces(f, o, adv)
	}
	c := &s.c
	c.t, c.gpos = &f.gpos, true
	if p.applyGPOS {
		for i := range p.lookups[1] {
			l := &p.lookups[1][i]
			if !b.ok {
				break
			}
			c.applyString(l)
		}
	}
	if p.applyKern && p.kernMask != 0 {
		s.kernTable(f, p, o)
	}
	if o.Round {
		for i := range b.n {
			b.pos[i].xAdv = float32(math.Round(float64(b.pos[i].xAdv)))
		}
	}
	for i := range b.n {
		if b.info[i].isMark() {
			ps := &b.pos[i]
			if p.adjustMarks && !b.rtl {
				ps.xOff -= ps.xAdv
				ps.yOff -= ps.yAdv
			}
			ps.xAdv, ps.yAdv = 0, 0
		}
	}
	if p.fallbackMarks {
		s.fallbackMarks(f, o, adv, !b.rtl)
	}
	if b.attached {
		if !b.rtl {
			for i := 0; i < b.n && b.ok; i++ {
				if b.pos[i].chain != 0 {
					s.propagate(i, maxNesting)
				}
			}
		} else {
			for i := b.n - 1; i >= 0 && b.ok; i-- {
				if b.pos[i].chain != 0 {
					s.propagate(i, maxNesting)
				}
			}
		}
	}
}

// propagate adds to the offset of attached glyph i that of the glyph it
// attaches to, and for a mark the advances between them.
func (s *Shaper) propagate(i, depth int) {
	b := &s.b
	pos := b.pos
	chain, typ := int(pos[i].chain), pos[i].attach
	pos[i].chain = 0
	j := i + chain
	if j < 0 || j >= b.n || depth == 0 {
		return
	}
	if pos[j].chain != 0 {
		s.propagate(j, depth-1)
	}
	if typ&attachCursive != 0 {
		pos[i].yOff += pos[j].yOff
		return
	}
	pos[i].xOff += pos[j].xOff
	b.maxOps -= max(i-j, j-i)
	if b.maxOps < 0 {
		b.ok = false
		return
	}
	switch {
	case j < i && !b.rtl:
		for k := j; k < i; k++ {
			pos[i].xOff -= pos[k].xAdv
			pos[i].yOff -= pos[k].yAdv
		}
	case j < i:
		for k := j + 1; k < i+1; k++ {
			pos[i].xOff += pos[k].xAdv
			pos[i].yOff += pos[k].yAdv
		}
	case !b.rtl:
		for k := i; k < j; k++ {
			pos[i].xOff += pos[k].xAdv
			pos[i].yOff += pos[k].yAdv
		}
	default:
		for k := i + 1; k < j+1; k++ {
			pos[i].xOff -= pos[k].xAdv
			pos[i].yOff -= pos[k].yAdv
		}
	}
}

// kernTable applies the kern table's pairs, half to each glyph's side.
func (s *Shaper) kernTable(f *Font, p *shapePlan, o ShapeOptions) {
	b := &s.b
	c := &s.c
	c.lookupMask = p.kernMask
	c.lastBase, c.lastUntil = -1, 0
	c.setLookupProps(lfIgnoreMarks)
	info, pos := b.info, b.pos
	for idx := 0; idx < b.n; {
		if info[idx].mask&p.kernMask == 0 {
			idx++
			continue
		}
		i := idx
		c.in.idx = i
		if !c.in.next(0) {
			idx = i + 1
			continue
		}
		j := c.in.idx
		if k := int(f.kern[uint32(info[i].cp)<<16|uint32(info[j].cp)]); k != 0 {
			ks := float32(float32(k) * o.Scale)
			k1 := ks / 2
			pos[i].xAdv += k1
			k2 := ks - k1
			pos[j].xAdv += k2
			pos[j].xOff += k2
		}
		idx = j
	}
}

func (s *Shaper) fallbackSpaces(f *Font, o ShapeOptions, adv func(uint16) float32) {
	b := &s.b
	em := float32(f.UnitsPerEm * o.Scale)
	for i := range b.n {
		g := &b.info[i]
		if g.gc != gcZs || g.props&gpLigated != 0 {
			continue
		}
		ps := &b.pos[i]
		switch t := int(g.space); t {
		case spaceEm, spaceEm2, spaceEm3, spaceEm4, spaceEm5, spaceEm6, spaceEm16:
			ps.xAdv = em / float32(t)
		case space4Em18:
			ps.xAdv = em * 4 / 18
		case spaceFigure:
			for r := '0'; r <= '9'; r++ {
				if gl := f.Index(r); gl != 0 {
					ps.xAdv = adv(gl)
					break
				}
			}
		case spacePunct:
			gl := f.Index('.')
			if gl == 0 {
				gl = f.Index(',')
			}
			if gl != 0 {
				ps.xAdv = adv(gl)
			}
		case spaceNarrow:
			ps.xAdv /= 2
		}
	}
}
