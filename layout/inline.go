package layout

import (
	"cmp"
	"iter"
	"slices"
	"unsafe"

	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
)

type itemKind uint8

const (
	itemWord   itemKind = iota
	itemSpace           // a collapsible space, or n preserved ones
	itemBreak           // a forced line break
	itemWbr             // a break opportunity
	itemTab             // a preserved tab
	itemAtomic          // an inline-block or replaced element
	itemOpen            // the start of an inline box with spacing, borders or a background
	itemClose           // its end
	itemBlock           // a block-level box inside an inline
	itemFloat           // a float
	itemAbs             // an absolutely positioned box's static position
	itemMarker          // an inside disc, circle, square or disclosure marker, of list style n, or the list-style-image in text if n is markerImage
)

// markerImage is the n of an inside marker that is an image.
const markerImage = 1 << 8

// item is one piece of an inline run, in document order.
type item struct {
	kind  itemKind
	first bool // the first word or space of a text, which Chrome places apart
	style pagemem.Ref
	text  pagemem.Ref // word bytes; the element of an atomic, inline box or block
	n     uint32
}

// frag is an item placed on the current line, x relative to the line start.
type frag struct {
	kind   itemKind
	level  uint8  // its bidirectional embedding level, once reordered
	ctx    uint8  // the spaces a word is shaped with
	vb     uint8  // 1 + the vbox around it, on a line with any
	vis    uint16 // its visual index on a reordered line
	style  pagemem.Ref
	text   pagemem.Ref
	n      uint32 // byte count; an atomic's first display command
	c1     uint32 // an atomic's end command
	x, w   float32
	h, asc float32 // an atomic's margin box height and the part above its baseline
	g      uint32  // an atomic's paint group, 0 if none
	// made is what an atomic's layout added: its groups, deferrals and
	// pending absolute boxes.
	made  made
	in    overflow   // an atomic's edges, laid out at the origin
	src   int32      // the item it came from, for text and inline box ends
	over  [2]float32 // a ruby's start and end overhang
	ruby  [2]float32 // a ruby's annotations' height above its bases' line, and its bases' em descent
	notes rubyNotes
}

// rubyNotes are the display commands [c0, c1) of a ruby's annotations,
// its bases' em ascent and its annotations' em descent and ascent.
type rubyNotes struct {
	c0, c1               uint32
	baseAsc, desc, ascNt float32
}

// span is an inline box open at the start of a line.
type span struct {
	style pagemem.Ref
	n     dom.Ref
	owner dom.Ref // the nearest inline box around it or itself with a group of its own, in which it paints
	x     float32
	open  bool   // it started on this line (draw its left edge)
	i0    int32  // the index of its open frag on the line, -1 if it started before
	group uint32 // the paint group of its first fragment if it is positioned
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func (e *engine) bytes(r pagemem.Ref, n uint32) []byte {
	if n == 0 {
		return nil
	}
	return e.mem.Slice(r, n)
}

func (e *engine) push(it item) {
	if e.hits {
		e.textOf.Truncate(e.items.Len())
		e.textOf.Push(e.inText)
		e.collapsedOf.Truncate(e.items.Len())
		e.collapsedOf.Push(e.collapsedAt)
		e.collapsedAt = [2]uint32{}
	}
	e.items.Push(it)
	if it.kind != itemOpen && it.kind != itemClose {
		e.rubyAfter = 0
	}
	switch it.kind {
	case itemSpace, itemBreak, itemBlock:
		e.inSpace = true
	case itemOpen, itemClose, itemWbr, itemFloat, itemAbs:
	default:
		e.inSpace = false
	}
}

// spaced reports whether an inline box has margins, padding or borders,
// which make the lines it is on hold content (CSS 2.1 section 9.4.2).
func (e *engine) spaced(s *style.Style) bool {
	return s.Border != [4]float32{} || s.Pad != [4]float32{} || s.Margin[style.Left] != 0 || s.Margin[style.Right] != 0
}

// hasContent reports whether items [from, to) draw anything.
func (e *engine) hasContent(from, to int) bool {
	for i := from; i < to; i++ {
		it := e.items.At(i)
		switch it.kind {
		case itemSpace, itemWbr, itemFloat, itemAbs:
		case itemOpen, itemClose:
			// An empty inline box makes a line only with margins, padding
			// or borders, not with just a background.
			if e.spaced(e.style(it.style)) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// inlineBox reports whether an inline element needs open and close items:
// horizontal spacing, borders, a background, shadows, an outline, or a
// unicode-bidi that embeds, overrides or isolates its content.
func (e *engine) inlineBox(s *style.Style) bool {
	if s.Bidi != style.BidiNormal || s.Background>>24 != 0 || s.Border != [4]float32{} || s.Pad != [4]float32{} ||
		s.Margin[style.Left] != 0 || s.Margin[style.Right] != 0 {
		return true
	}
	x := s.X(e.mem)
	return x.Shadow != 0 || x.OutlineStyle != style.BorderNone && x.OutlineWidth > 0 || x.BgFlags&style.BgClipText != 0
}

// collect appends the inline items of n and its descendants.
func (e *engine) collect(n dom.Ref) {
	d := e.doc
	switch d.Kind(n) {
	case dom.KindText:
		data, length := d.DataRef(n)
		if t := e.style(e.aux(n)).TextTransform; t != style.TransformNone {
			prev := ' '
			if t == style.TransformCapitalize {
				prev = PrevChar(d, e.boxStyle, n)
			}
			data, length = e.transform(data, length, t, prev)
		}
		from := e.items.Len()
		if e.hits {
			e.inText = e.hitNode(n)
		}
		e.words(data, length, e.aux(n))
		e.inText = 0
		for i := from; i < e.items.Len(); i++ {
			if it := e.items.At(i); it.kind == itemWord || it.kind == itemSpace {
				it.first = true
				break
			}
		}
		return
	case dom.KindElement:
	default:
		return
	}
	sr := e.aux(n)
	s := e.style(sr)
	if e.outOfFlow(s) {
		if s.Float != style.FloatNone {
			e.push(item{kind: itemFloat, style: sr, text: n})
		} else {
			e.push(item{kind: itemAbs, style: sr, text: n})
		}
		return
	}
	switch s.Display {
	case style.DisplayNone, style.DisplayColumn, style.DisplayColumnGroup:
		return
	case style.DisplayInline:
	case style.DisplayInlineBlock, style.DisplayInlineTable:
		e.push(item{kind: itemAtomic, style: sr, text: n})
		return
	default:
		e.push(item{kind: itemBlock, style: sr, text: n})
		return
	}
	if e.isReplaced(n) {
		e.push(item{kind: itemAtomic, style: sr, text: n})
		return
	}
	if d.NS(n) == dom.NSHTML {
		switch d.Tag(n) {
		case dom.TagBr:
			// Blink's break, a control item, takes the metrics of the box
			// it is in, not its own; only its clear is its own.
			ps := e.aux(d.Parent(n))
			if ps == 0 {
				ps = sr
			}
			if e.hits {
				e.inText = n
			}
			e.push(item{kind: itemBreak, style: ps, n: uint32(s.Clear)})
			e.inText = 0
			return
		case dom.TagWbr:
			e.push(item{kind: itemWbr, style: sr})
			return
		case dom.TagRuby:
			first, last := e.rubyRunes(n)
			if r := e.lastRune(); r >= 0 && first >= 0 && e.parentWrapsText(n) && (wordBreak(r, first) || cjkBreak(r, first)) {
				e.push(item{kind: itemWbr, style: sr})
			}
			e.push(item{kind: itemAtomic, style: sr, text: n})
			e.rubyAfter = max(last, 0)
			return
		}
	}
	// Text on a central baseline is shaped within each inline box, so
	// each has its ends. An inline box with nothing in it keeps its place
	// on its line, as Blink's InlineItemsBuilder::ExitInline gives an
	// empty one a box fragment.
	box := e.inlineBox(s) || e.inlineGroup(s) || e.central || e.emptyInline(n)
	if box {
		e.push(item{kind: itemOpen, style: sr, text: n})
	}
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		e.collect(c)
	}
	if box {
		e.push(item{kind: itemClose, style: sr, text: n})
	}
}

// emptyInline reports whether inline box n holds nothing that takes room
// on a line: no text but white space that collapses, nothing atomic, out
// of flow or breaking, only inline boxes as empty without spacing.
func (e *engine) emptyInline(n dom.Ref) bool {
	d := e.doc
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		switch d.Kind(c) {
		case dom.KindText:
			data, length := d.DataRef(c)
			ws := e.style(e.aux(c)).WhiteSpace
			for _, b := range e.bytes(data, length) {
				if !isSpace(b) || !ws.Collapse() || ws.KeepNewlines() && (b == '\n' || b == '\r') {
					return false
				}
			}
		case dom.KindElement:
			s := e.style(e.aux(c))
			switch {
			case s.Display == style.DisplayNone:
			case s.Display != style.DisplayInline, e.outOfFlow(s), e.isReplaced(c), e.spaced(s),
				d.NS(c) == dom.NSHTML && (d.Tag(c) == dom.TagBr || d.Tag(c) == dom.TagWbr || d.Tag(c) == dom.TagRuby),
				!e.emptyInline(c):
				return false
			}
		}
	}
	return true
}

// parentWrapsText reports whether lines may wrap in n's parent.
func (e *engine) parentWrapsText(n dom.Ref) bool {
	p := e.doc.Parent(n)
	return p == 0 || !e.isElement(p) || e.styleOf(p).WhiteSpace.Wrap()
}

// lastRune is the last character of the last item if it is a word, else
// -1.
func (e *engine) lastRune() rune {
	for i := e.items.Len() - 1; i >= 0; i-- {
		switch it := e.items.At(i); it.kind {
		case itemOpen, itemClose:
			continue
		case itemWord:
			r, _ := utf8.DecodeLastRune(e.bytes(it.text, it.n))
			return r
		}
		return -1
	}
	return -1
}

// rubyRunes are the first and last characters of ruby n's bases, -1 if
// none.
func (e *engine) rubyRunes(n dom.Ref) (first, last rune) {
	first, last = -1, -1
	d := e.doc
	var walk func(c dom.Ref)
	walk = func(c dom.Ref) {
		for ; c != 0; c = d.Next(c) {
			switch {
			case d.IsHTML(c, dom.TagRt), d.IsHTML(c, dom.TagRp):
			case e.isElement(c):
				walk(d.FirstChild(c))
			case d.Kind(c) == dom.KindText:
				t := bytesTrim(d.Data(c))
				if len(t) == 0 {
					continue
				}
				if first < 0 {
					first, _ = utf8.DecodeRune(t)
				}
				last, _ = utf8.DecodeLastRune(t)
			}
		}
	}
	walk(d.FirstChild(n))
	return first, last
}

func bytesTrim(t []byte) []byte {
	for len(t) > 0 && isSpace(t[0]) {
		t = t[1:]
	}
	for len(t) > 0 && isSpace(t[len(t)-1]) {
		t = t[:len(t)-1]
	}
	return t
}

// insideMarker emits the inside marker of a list item, or the disclosure
// triangle of a summary, at the start of its first line.
func (e *engine) insideMarker(n dom.Ref) {
	if m := &e.marker; m.active && m.inside {
		m.active = false
		if m.image != 0 {
			e.push(item{kind: itemMarker, style: m.s, text: m.image, n: markerImage})
			return
		}
		if m.symbol {
			e.push(item{kind: itemMarker, style: m.s, n: uint32(m.list)})
			return
		}
		text := m.text[:m.n]
		ref := e.scratch.AllocUninit(uint32(len(text)), 1)
		copy(e.scratch.Memory().Slice(ref, uint32(len(text))), text)
		if m.styled {
			e.words(ref, uint32(len(text)), m.s)
			return
		}
		// The marker's word and its space, which stays, as in the
		// ::marker box Blink puts first on the item's first line.
		sp := len(text)
		if text[sp-1] == ' ' {
			sp--
		}
		if sp > 0 {
			e.push(item{kind: itemWord, style: m.s, text: ref, n: uint32(sp)})
		}
		if sp < len(text) {
			e.push(item{kind: itemSpace, style: m.s, text: ref + pagemem.Ref(sp), n: 1})
		}
		return
	}
	if !e.isElement(n) {
		return
	}
	s := e.styleOf(n)
	if s.Display != style.DisplayListItem {
		return
	}
	if (s.List == style.ListDisclosureClosed || s.List == style.ListDisclosureOpen) && s.Flags&style.ListInside != 0 {
		e.push(item{kind: itemMarker, style: e.aux(n), n: uint32(s.List)})
	}
}

// words splits the text at [ref, ref+n) into items according to white-space.
func (e *engine) words(ref pagemem.Ref, n uint32, sr pagemem.Ref) {
	t := e.bytes(ref, n)
	ws := e.style(sr).WhiteSpace
	at := func(i int) pagemem.Ref { return ref + pagemem.Ref(i) }
	if !ws.Collapse() {
		for i := 0; i < len(t); {
			switch c := t[i]; {
			case c == '\n':
				e.push(item{kind: itemBreak, style: sr, text: at(i)})
				i++
			case c == '\r':
				i++
			case c == '\t':
				e.push(item{kind: itemTab, style: sr, text: at(i)})
				i++
			case c == ' ' && ws == style.WSPreWrap:
				j := i
				for j < len(t) && t[j] == ' ' {
					j++
				}
				e.push(item{kind: itemSpace, style: sr, text: at(i), n: uint32(j - i)})
				i = j
			default:
				j := i
				for j < len(t) && t[j] != '\n' && t[j] != '\t' && t[j] != '\r' && !(t[j] == ' ' && ws == style.WSPreWrap) {
					j++
				}
				e.word(sr, at(i), uint32(j-i), ws)
				i = j
			}
		}
		return
	}
	for i := 0; i < len(t); {
		j := i + 1
		if isSpace(t[i]) {
			nl := t[i] == '\n'
			for j < len(t) && isSpace(t[j]) {
				nl = nl || t[j] == '\n'
				j++
			}
			if ws == style.WSPreLine && nl {
				for k := i; k < j; k++ {
					if t[k] == '\n' {
						e.push(item{kind: itemBreak, style: sr})
					}
				}
			} else if !e.inSpace {
				e.collapsedAt = [2]uint32{uint32(at(i)), uint32(j - i)}
				e.push(item{kind: itemSpace, style: sr})
			}
		} else {
			for j < len(t) && !isSpace(t[j]) {
				j++
			}
			e.word(sr, at(i), uint32(j-i), ws)
		}
		i = j
	}
}

// word pushes the word at [ref, ref+n), split around each Chinese, Japanese
// and Korean character, where justification may space it, and each emoji
// sequence, with a break opportunity where UAX #14 allows one, never
// inside a sequence.
func (e *engine) word(sr, ref pagemem.Ref, n uint32, ws style.WhiteSpace) {
	t := e.bytes(ref, n)
	if r, _ := utf8.DecodeRune(t); e.rubyAfter > 0 && ws.Wrap() && (wordBreak(e.rubyAfter, r) || cjkBreak(e.rubyAfter, r)) {
		e.push(item{kind: itemWbr, style: sr})
	}
	start := 0
	keep := e.style(sr).WordBreak == style.KeepAll
	if ws.Wrap() && breakable(t) {
		var prev rune = -1
		prevEmoji := false
		for i := 0; i < len(t); {
			r, sz := utf8.DecodeRune(t[i:])
			emoji := false
			if r >= 0xa9 || i+1 < len(t) && t[i+1] >= 0x80 {
				if n, ok, _ := font.EmojiSequence(t[i:]); ok {
					sz, emoji = n, r > '9'
				}
			}
			if prev >= 0 && continues(r) {
				if r == 0x200d {
					prev = r
				}
				i += sz
				continue
			}
			if prev >= 0 && prev != 0x200d {
				brk := wordBreak(prev, r)
				if brk || (prev >= 0x1100 || r >= 0x1100) && (cjk(prev) || cjk(r)) || emoji || prevEmoji {
					e.push(item{kind: itemWord, style: sr, text: ref + pagemem.Ref(start), n: uint32(i - start)})
					if brk || cjkBreak(prev, r) && !(keep && keepAll(prev, r)) || (emoji || prevEmoji) && !noStart(r) && !noEnd(prev) {
						e.push(item{kind: itemWbr, style: sr})
					}
					start = i
				}
			}
			prev, prevEmoji = r, emoji
			i += sz
		}
	}
	e.push(item{kind: itemWord, style: sr, text: ref + pagemem.Ref(start), n: uint32(len(t) - start)})
}

// continues reports whether r is part of the character before it to line
// breaking: a mark, joiner or variation selector (UAX #14's CM and ZWJ).
func continues(r rune) bool {
	return r >= 0x300 && (r == 0x200c || r == 0x200d || r >= 0xfe00 && r <= 0xfe0f || r >= 0xe0020 && r <= 0xe01ef ||
		unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc))
}

// breakable reports whether t has a character a line may break inside a
// word beside: one from U+00AD up, or ASCII punctuation wordBreak knows.
func breakable(t []byte) bool {
	for _, b := range t {
		if b >= 0xc2 || b == '-' || b == '?' || b == ')' || b == ']' || b == '}' {
			return true
		}
	}
	return false
}

// wordBreak reports whether a line may break between a and b inside a
// word, as Chrome's line breaker allows: after a hyphen, en dash or ?
// before a letter, around an em dash, between closing and opening
// brackets, and after a soft hyphen.
func wordBreak(a, b rune) bool {
	switch {
	case a == '-', a == 0x2010, a == 0x2013, a == softHyphen:
		return true
	case a == 0x2014 || b == 0x2014:
		return a != b
	case a == '?':
		return unicode.IsLetter(b) || unicode.IsDigit(b)
	case a == ')' || a == ']' || a == '}':
		return b == '(' || b == '[' || b == '{'
	}
	return false
}

// keepAll reports whether word-break: keep-all keeps a and b together:
// both letters or numbers, of no script UAX #14 breaks by dictionary
// (Blink's ShouldKeepAfterKeepAll).
func keepAll(a, b rune) bool {
	ln := func(r rune) bool { return unicode.In(r, unicode.L, unicode.N) && lbClass(r) != lbSA }
	return ln(a) && ln(b)
}

// UAX #14 line breaking classes word-break: break-all tells apart, the
// others lbXX.
const (
	lbXX = iota
	lbAL // AL, AI and HL
	lbNU
	lbSA
	lbBA
	lbHY
	lbSY
	lbCL
	lbCP
	lbEX
	lbIS
	lbPO
	lbPR
	lbOP
)

// breakAllAfter are, for each class a line may break after under
// word-break: break-all where UAX #14 would not, the classes it may break
// before, as Blink's kBreakAllLineBreakClassTable has them.
var breakAllAfter = [...]uint16{
	lbAL: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbOP | 1<<lbPR | 1<<lbSA,
	lbNU: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbOP | 1<<lbPR | 1<<lbSA,
	lbSA: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbOP | 1<<lbPR | 1<<lbSA,
	lbBA: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbOP | 1<<lbPR | 1<<lbSA,
	lbSY: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbOP | 1<<lbPR | 1<<lbSA,
	lbCL: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbPR,
	lbCP: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbPR | 1<<lbSA,
	lbEX: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbPO | 1<<lbPR,
	lbIS: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU,
	lbPO: 1<<lbAL | 1<<lbBA | 1<<lbHY | 1<<lbNU | 1<<lbPO | 1<<lbPR,
	lbHY: 1 << lbNU,
	lbPR: 1 << lbPO,
	lbOP: 0,
}

// breakAll reports whether word-break: break-all lets a line break
// between a and b, besides where UAX #14 does: Blink's
// ShouldBreakAfterBreakAll, which keeps a break before BA but for U+007C.
func breakAll(a, b rune) bool {
	cb := lbClass(b)
	return breakAllAfter[lbClass(a)]&(1<<cb) != 0 && (cb != lbBA || b == '|')
}

// lbClass is r's UAX #14 class among those break-all tells apart, with
// '+' an AL as Blink tailors it.
func lbClass(r rune) int {
	if r < 0x80 {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', strings.IndexRune("#&*<=>@^_`~+", r) >= 0:
			return lbAL
		case r >= '0' && r <= '9':
			return lbNU
		}
		if i := strings.IndexRune("|-/})]!?,.:;%$\\([{", r); i >= 0 {
			return [...]int{lbBA, lbHY, lbSY, lbCL, lbCP, lbCP, lbEX, lbEX, lbIS, lbIS, lbIS, lbIS, lbPO, lbPR, lbPR, lbOP, lbOP, lbOP}[i]
		}
		return lbXX
	}
	if i, ok := slices.BinarySearchFunc(lineBreaks[:], r, func(g wbRange, r rune) int {
		return cmp.Compare(max(g.lo, min(g.hi, r)), r)
	}); ok {
		return int(lineBreaks[i].class)
	}
	return lbXX
}

// cjk reports whether r is a Chinese, Japanese or Korean character or
// symbol.
func cjk(r rune) bool { return r >= 0x1100 && fallbackOf(r) == fallbackCJK }

// cjkBreak reports whether a line may break between a and b, one of them
// an ideograph, kana or Hangul, unless b may not start a line or a may not
// end one.
func cjkBreak(a, b rune) bool {
	if a < 0x1100 && b < 0x1100 {
		return false
	}
	return (breaksAround(a) || breaksAround(b)) && !noStart(b) && !noEnd(a)
}

// breaksAround reports whether r is of UAX #14's class ID, which allows a
// break on either side.
func breaksAround(r rune) bool {
	switch fallbackOf(r) {
	case fallbackCJK, fallbackEmoji:
		return !noStart(r) && !noEnd(r)
	}
	return false
}

// noStart reports whether r may not start a line: closing punctuation,
// small kana and the like (UAX #14 CL, CP, EX, IS, NS, CJ).
func noStart(r rune) bool {
	if r < 0x80 {
		return strings.IndexByte(")]}!,.:;?%", byte(r)) >= 0
	}
	return strings.ContainsRune("、。，．）」』】〕〉》〙〗〛｝］！？：；‐ー〜～ゝゞヽヾ々〻・ぁぃぅぇぉっゃゅょゎゕゖァィゥェォッャュョヮヵヶ゛゜ｰﾞﾟｧｨｩｪｫｬｭｮｯ｡｣､･％", r) ||
		r >= 0x31f0 && r <= 0x31ff
}

// noEnd reports whether r may not end a line: opening punctuation (UAX #14
// OP).
func noEnd(r rune) bool {
	if r < 0x80 {
		return strings.IndexByte("([{", byte(r)) >= 0
	}
	return strings.ContainsRune("（「『【〔〈《〘〖〚｛［｢＄￥", r)
}

// transform copies text into scratch memory with text-transform applied,
// prev the character before it as capitalize sees it.
func (e *engine) transform(ref pagemem.Ref, n uint32, t style.Transform, prev rune) (pagemem.Ref, uint32) {
	if t == style.TransformMathAuto {
		return e.mathAuto(ref, n)
	}
	// No full case mapping is longer than three times its character.
	out := e.scratch.AllocUninit(3*n, 1)
	dst := CaseText(e.scratch.Memory().Slice(out, 3*n)[:0], e.bytes(ref, n), t, prev)
	return out, uint32(len(dst))
}

// itemPrev is the character before item i as capitalize sees it: the last
// of the word item before it, or a space.
func (e *engine) itemPrev(i int) rune {
	if i > 0 {
		if it := e.items.At(i - 1); it.kind == itemWord && it.n > 0 {
			r, _ := utf8.DecodeLastRune(e.bytes(it.text, it.n))
			return r
		}
	}
	return ' '
}

// boxStyle is element n's computed style, nil if it has none.
func (e *engine) boxStyle(n dom.Ref) *style.Style {
	if e.doc.Aux(n) == 0 {
		return nil
	}
	return e.styleOf(n)
}

// altFont is a face text is drawn in, in the synthetic styles syn, its
// advances whole pixels if round: a web font's, the characters of ranges
// only (see WebFace), or a built-in one; or, if system, one fallback finds
// for characters the others lack, those of block only if it is set. Its
// face is -1 if it is unused.
type altFont struct {
	f *font.Font
	// fc, for a system fallback font, is the cache f comes from the
	// first time a character is looked for in it.
	fc     *font.Cache
	face   int
	syn    int
	round  bool
	block  uint8
	system bool
	ranges []rune
}

// altFont.block values: the characters a fallback font is found for.
const (
	blockAny = iota
	blockArabic
	blockLetterlike
	blockMath
)

// inBlock reports whether r is in the characters of block b.
func inBlock(r rune, b uint8) bool {
	switch b {
	case blockArabic:
		return arabic(r)
	case blockLetterlike:
		return r >= 0x2100 && r <= 0x214f
	case blockMath:
		return r >= 0x2100 && r <= 0x214f || r >= 0x2190 && r <= 0x23ff || r >= 0x27c0 && r <= 0x27ff ||
			r >= 0x2900 && r <= 0x2aff || r >= 0x1d400 && r <= 0x1d7ff
	}
	return true
}

// draws reports whether a draws rune r.
func (a *altFont) draws(r rune) bool {
	if !inBlock(r, a.block) || !covers(a.ranges, r) {
		return false
	}
	if a.f == nil && a.fc != nil {
		a.f = a.fc.Face(a.face)
	}
	return a.f != nil && a.f.Index(r) != 0
}

// altFaces are the built-in faces Chrome on Linux draws the characters
// other than CJK and emoji that a face lacks in, in turn. Bold or italic
// text first tries the family's own font in its regular style, which for
// monospace is fontconfig's, DejaVu Sans Mono (explicit Liberation Mono
// shares its style; Chrome would skip this step for it); then fallback
// finds Noto Sans Arabic for Arabic, Noto Sans for letterlike symbols,
// Noto Sans Math for mathematical symbols and alphanumerics, and DejaVu
// Sans for the rest. Their advances are the fonts' own, as Chrome's system
// fonts' are, not whole pixels as a web font's. All are regular faces
// drawn in the weight and slant asked for with synthetic styles. Chrome
// finds Arabic's font as a script's own and hints it, but DejaVu Sans as
// the system's last resort and draws its glyphs unhinted.
func altFaces(s *style.Style) [5]altFont {
	st := int(s.Face & (font.Bold | font.Italic))
	syn := 0
	if st&font.Bold != 0 {
		syn |= font.SynthBold
	}
	if st&font.Italic != 0 {
		syn |= font.SynthItalic
	}
	ar := altFont{face: font.FaceArabic, syn: syn, block: blockArabic, system: true}
	ll := altFont{face: font.FamilyNoto * 4, syn: syn, block: blockLetterlike, system: true}
	ma := altFont{face: font.FaceMath, syn: syn, block: blockMath, system: true}
	sans := altFont{face: font.FamilyDejaVu * 4, syn: syn | font.SynthUnhinted, system: true}
	if s.Gen == style.GenMono && st != 0 {
		return [5]altFont{{face: font.FamilyDejaVuMono * 4, syn: syn, system: true}, ar, ll, ma, sans}
	}
	return [5]altFont{ar, ll, ma, sans, {face: -1}}
}

// fontFor is the index of the font of fonts that draws rune r, or -1 if it
// is a fallback font's of fallbackOf or none's. The fonts of a style's
// family list come before the system's fallback, which skips spaces and
// controls, CJK and ignorables; emoji drawn as such are emojiAt's.
func fontFor(r rune, fonts *[maxFonts]altFont) int {
	for i := range fonts {
		a := &fonts[i]
		if a.system && (r <= ' ' || fallbackOf(r) == fallbackCJK || ignorable(r)) {
			return -1
		}
		if a.draws(r) {
			return i
		}
	}
	return -1
}

// ranged reports whether a web font face of style s draws some characters
// only, so that the text it lacks no glyphs for may be another font's.
func (e *engine) ranged(s *style.Style) bool {
	for _, w := range e.webFaces(s) {
		for _, f := range w {
			if f.Ranges != nil {
				return true
			}
		}
	}
	return false
}

// ignorable reports whether r is a default-ignorable code point, which, as
// HarfBuzz hides them, is neither drawn nor advanced over, even if the font
// has a glyph for it.
func ignorable(r rune) bool {
	switch {
	case r < 0xad:
		return false
	case r == 0xad, r == 0x34f, r == 0x61c, r >= 0x115f && r <= 0x1160, r >= 0x17b4 && r <= 0x17b5,
		r >= 0x180b && r <= 0x180f, r >= 0x200b && r <= 0x200f, r >= 0x202a && r <= 0x202e,
		r >= 0x2060 && r <= 0x206f, r == 0x3164, r >= 0xfe00 && r <= 0xfe0f, r == 0xfeff, r == 0xffa0,
		r >= 0xfff0 && r <= 0xfff8, r >= 0x1bca0 && r <= 0x1bca3, r >= 0x1d173 && r <= 0x1d17a,
		r >= 0xe0000 && r <= 0xe0fff:
		return true
	}
	return false
}

// textScale is what font units of f scale by to pixels of text in font
// size px: Chrome measures glyphs at its font size cut to 64ths of a
// pixel.
func textScale(px float32, f *font.Font) float32 {
	return float32(int32(float32(fontPx(px)*64))) / 64 / f.UnitsPerEm
}

// fontPx is the size Blink gives Skia for a font size: its effective size
// keeps whole hundredths of a pixel, cut down in float32.
func fontPx(size float32) float32 {
	return float32(int32(float32(size*100))) / 100
}

// spacing is what letter-spacing and word-spacing add after r.
func spacing(r rune, s *style.Style) float32 {
	if r == ' ' {
		return s.LetterSpacing + s.WordSpacing
	}
	return s.LetterSpacing
}

// spaceWidth is the advance of a space in s, shaped as text is: a web
// font's rounded to a whole pixel as Chrome hints it, and small where
// small caps are made up of all but lowercase letters.
func (e *engine) spaceWidth(s *style.Style) float32 {
	i := e.face(s)
	f := e.fc.Face(i)
	px := s.Size
	if s.Caps != 0 && planCaps(f, s.Caps, 0).synthetic(false) {
		px = smallCapsSize(px)
	}
	return f.GlyphAdvance(f.Index(' '), textScale(px, f), i >= builtinFaces) + s.LetterSpacing + s.WordSpacing
}

// openWidth and closeWidth are an inline box's spacing at its start and end.
func openWidth(s *style.Style) float32 {
	if s.RTL() {
		return sideWidth(s, style.Right)
	}
	return sideWidth(s, style.Left)
}

func closeWidth(s *style.Style) float32 {
	if s.RTL() {
		return sideWidth(s, style.Left)
	}
	return sideWidth(s, style.Right)
}

func sideWidth(s *style.Style, side int) float32 {
	return s.Margin[side] + s.Border[side] + s.Pad[side]
}

// liner breaks one inline run into lines. Frags [start, chunk) are on the
// current line; [chunk, len) are the pending unbreakable chunk, x relative
// to the chunk; space is the break-opportunity space between them.
type liner struct {
	e         *engine
	container dom.Ref
	next      dom.Ref // the block the lines are before in container, or zero at its end
	brk       int32   // 1 + the item of the forced break that ends the line, or 0
	x, w, y   float32 // the current line's left edge and width, beside floats
	cx, cw    float32 // the containing block
	lh        float32 // the line height floats are avoided over
	tall      float32 // the tallest atomic on the current line
	wrapped   bool    // the line being placed wraps, so text-align: justify spaces it
	hyphen    float32 // the width of the hyphen the chunk ends with if the line breaks after it
	credit    float32 // what ruby overhangs take off the line's committed width
	annot     float32 // the space the last line leaves under its text, which annotations above the next may take
	around    float32 // e.around when the layout began
	start     int
	chunk     int
	spanBase  int
	lateBase  int
	chunkLate int // floats at the end of e.late inside the pending chunk
	lineW     float32
	chunkW    float32
	space     frag
	hasSpace  bool
	narrowed  bool // floats narrow the current line
	// bidi is set when the run's paragraphs have resolved levels: the units
	// of items [from, to) start at e.pfirst entry pbase, and the current
	// paragraph's level is e.ppara entry para.
	bidi            bool
	from, to, pbase int
	para            int
	// fl is the ::first-line style while the first line is being filled,
	// else 0, of the element whose style is flOwner; the variants of
	// styles under it are in e.flMap from flBase.
	fl, flOwner pagemem.Ref
	flBase      int
	// commits counts the chunks committed. breaks, for text-wrap:
	// balance, are those that start lines; measure, when set, takes the
	// room each takes on one line that does not wrap.
	commits int32
	breaks  []int32
	measure *[]chunkRoom
	// last is set while the run's last line is placed.
	last bool
}

// chunkRoom is the room a chunk takes on a line that does not wrap: the
// line is at wide before it, it starts after a space sw wide and is w
// wide, and hyphen wider if the line breaks after it; keep is set if the
// line cannot break before it.
type chunkRoom struct {
	at, sw, w, hyphen float32
	keep              bool
}

// fit sets the current line's extent to the space floats leave at l.y.
func (l *liner) fit() { l.fitOver(l.lh) }

// fitOver fits the current line beside the floats over height h.
func (l *liner) fitOver(h float32) {
	if !l.e.hasFloats() {
		l.x, l.w, l.narrowed = l.cx, l.cw, false
		return
	}
	lo, hi, narrowed := l.e.space(l.y, h, l.cx, l.cx+l.cw)
	l.x, l.w, l.narrowed = lo, max(hi-lo, 0), narrowed
}

// chunkTall is the height of the tallest atomic in the pending chunk.
func (l *liner) chunkTall() float32 {
	t := float32(0)
	for _, f := range l.e.line.Slice()[l.chunk:] {
		t = max(t, f.h)
	}
	return t
}

// newLine places the floats that waited for the line just ended and fits
// the next one.
func (l *liner) newLine() {
	e := l.e
	end := e.late.Len() - l.chunkLate
	for i := l.lateBase; i < end; i++ {
		e.placeFloat(*e.late.At(i), l.cx, l.cw, l.y)
	}
	late := e.late.Slice()
	k := copy(late[l.lateBase:], late[end:])
	e.late.Truncate(l.lateBase + k)
	l.credit = 0
	l.fit()
}

// fitChunk moves an empty line down past floats until the pending chunk
// fits beside them.
func (l *liner) fitChunk(h float32) {
	if h > l.lh && l.lineEmpty() {
		l.fitOver(h)
	}
	for l.narrowed && l.lineEmpty() && l.lineW+l.chunkW > l.w+0.01 {
		ny := l.e.nextEdge(l.y, h)
		if ny <= l.y {
			return
		}
		l.y = ny
		l.fitOver(h)
	}
}

// float places float n on the current line if it fits there, else after
// the line. Inside a chunk of content, it waits for the line the chunk
// goes on.
func (l *liner) float(n dom.Ref) {
	e := l.e
	fb := e.layoutFloat(n, l.cw)
	if l.chunkW > 0 {
		fb.at = l.chunkW
		e.late.Push(fb)
		l.chunkLate++
		return
	}
	// An earlier float waiting for the line keeps this one below it.
	if e.late.Len() == l.lateBase && (l.lineEmpty() || l.lineW+fb.w <= l.w+0.01) {
		e.placeFloat(fb, l.cx, l.cw, l.y)
		l.fit()
		return
	}
	e.late.Push(fb)
}

func (l *liner) add(f frag) {
	f.x = l.chunkW
	l.e.line.Push(f)
	l.chunkW += f.w
}

func (l *liner) lineEmpty() bool { return l.chunk == l.start }

// commit moves the pending chunk onto the line, first breaking the line if
// it doesn't fit.
func (l *liner) commit() {
	e := l.e
	for l.breakInside() {
	}
	n := e.line.Len()
	if n == l.chunk {
		return
	}
	sw := float32(0)
	if l.hasSpace && !l.lineEmpty() {
		sw = l.space.w
	}
	ct := l.chunkTall()
	h := max(l.lh, l.tall, ct)
	// The ends of inline boxes after a space stay on its line, which the
	// space ends.
	keep := l.lineEmpty() || l.onlyEnds(n)
	c := float32(0)
	if !keep {
		c = l.chunkCredit(n, sw)
	}
	k := l.commits
	l.commits++
	if l.measure != nil {
		*l.measure = append(*l.measure, chunkRoom{at: l.lineW, sw: sw, w: l.chunkW, hyphen: l.hyphen, keep: keep})
	}
	wrap := !keep && slices.Contains(l.breaks, k)
	fl := float32(0)
	if !keep {
		fl = l.chunkFloatRoom(l.lineW + sw)
	}
	if !keep && !wrap && ct > max(l.lh, l.tall) && e.hasFloats() {
		x, w, narrowed := l.x, l.w, l.narrowed
		l.fitOver(h)
		if wrap = l.lineW+sw+l.chunkW-l.credit-c > l.w-fl+0.01; wrap {
			l.x, l.w, l.narrowed = x, w, narrowed
		}
	}
	if !keep && (wrap || l.lineW+sw+l.chunkW+l.hyphen-l.credit-c > l.w-fl+0.01) {
		l.flushCommitted()
		if l.chunkW+l.hyphen > l.w+0.01 && l.splitIn(l.chunk) >= 0 {
			l.commits = k
			if l.measure != nil {
				*l.measure = (*l.measure)[:len(*l.measure)-1]
			}
			l.commit()
			return
		}
		n = e.line.Len()
		sw, c = 0, 0
		h = max(l.lh, ct)
	}
	l.credit += c
	l.fitChunk(h)
	l.tall = max(l.tall, ct)
	if sw > 0 {
		l.space.x = l.lineW
		e.line.Push(l.space)
	}
	off := l.lineW + sw
	frags := e.line.Slice()
	if sw == 0 && l.chunk > l.start {
		// A word broken into chunks is shaped as one where it stays on
		// one line.
		if p, f := &frags[l.chunk-1], frags[l.chunk]; p.kind == itemWord && f.kind == itemWord && p.src == f.src && p.text+pagemem.Ref(p.n) == f.text {
			ctx := p.ctx&^spaceAfter | f.ctx&spaceAfter
			w := e.measureCtx(e.bytes(p.text, p.n+f.n), e.style(p.style), ctx)
			d := w - p.w - f.w
			p.n, p.w, p.ctx = p.n+f.n, w, ctx
			n = l.chunk + copy(frags[l.chunk:], frags[l.chunk+1:n])
			e.line.Truncate(n)
			for i := l.chunk; i < n; i++ {
				frags[i].x += d
			}
			l.chunkW += d
		}
	}
	for i := l.chunk; i < n; i++ {
		frags[i].x += off
	}
	l.lineW = off + l.chunkW
	l.chunk, l.chunkW, l.hasSpace = e.line.Len(), 0, false
	l.chunkFloats(off)
}

// splitIn is the first frag of the pending chunk from i whose text a
// line may break inside: under word-break: break-all, or break-word, or
// overflow-wrap; or -1.
func (l *liner) splitIn(i int) int {
	frags := l.e.line.Slice()
	for ; i < len(frags); i++ {
		if f := &frags[i]; f.kind == itemWord && f.n > 0 {
			if s := l.e.style(f.style); s.WordBreak == style.BreakAll && s.WhiteSpace.Wrap() || anywhere(s) {
				return i
			}
		}
	}
	return -1
}

func anywhere(s *style.Style) bool {
	return s.WhiteSpace.Wrap() && (s.OverflowWrap != 0 || s.WordBreak == style.BreakWord)
}

// afterNowrap is the last character of the text that does not wrap frag
// j of the pending chunk follows, with only the ends of inline boxes
// between, and whether there is such text; after it, the line breaks as
// the style of frag j lets it (Blink's HandleOpenTag and HandleCloseTag).
func (l *liner) afterNowrap(j int) (rune, bool) {
	for i := j - 1; i >= l.chunk; i-- {
		switch f := l.e.line.At(i); f.kind {
		case itemOpen, itemClose:
		case itemWord:
			if l.e.style(f.style).WhiteSpace.Wrap() {
				return 0, false
			}
			r, _ := utf8.DecodeLastRune(l.e.bytes(f.text, f.n))
			return r, true
		default:
			return 0, false
		}
	}
	return 0, false
}

func firstRune(t []byte) rune {
	r, _ := utf8.DecodeRune(t)
	return r
}

// breakAllAfter reports whether word-break: break-all lets a line break
// after word frag j of the pending chunk, before the text of the next,
// with only the ends of inline boxes between.
func (l *liner) breakAllAfter(j int) bool {
	e := l.e
	for i := j + 1; i < e.line.Len(); i++ {
		switch f := e.line.At(i); f.kind {
		case itemOpen, itemClose:
		case itemWord:
			a, _ := utf8.DecodeLastRune(e.bytes(e.line.At(j).text, e.line.At(j).n))
			return breakAll(a, firstRune(e.bytes(f.text, f.n)))
		default:
			return false
		}
	}
	return false
}

// insideBreaks are the offsets in t, but 0 and len(t), a line may break
// at: between grapheme clusters if any, and where word-break: break-all
// lets it if all.
func insideBreaks(t []byte, any, all bool) iter.Seq[int] {
	return func(yield func(int) bool) {
		str := unsafe.String(unsafe.SliceData(t), len(t))
		g := 0
		if any {
			g = font.GraphemeAfter(str, 0)
		}
		prev := rune(-1)
		for a := 0; a < len(t); {
			r, sz := utf8.DecodeRune(t[a:])
			ok := any && a == g
			if ok {
				g = font.GraphemeAfter(str, a)
			}
			if all && prev >= 0 && !continues(r) && breakAll(prev, r) {
				ok = true
			}
			if ok && !yield(a) {
				return
			}
			if prev < 0 || !continues(r) {
				prev = r
			}
			a += sz
		}
	}
}

// breakInside breaks the pending chunk, which overflows the line, inside
// its text: at the last break word-break: break-all allows that fits,
// and on an empty line where none fits, between grapheme clusters of text
// that overflow-wrap or word-break: break-word lets break anywhere, after
// the last that fits, else the first, as Blink's
// LineBreaker::HandleOverflow retries a line without a break opportunity
// that fits with LineBreakType::kBreakCharacter. The text before the break
// is shaped alone, as ShapingLineBreaker reshapes a line's end. It reports
// whether it broke the chunk, placing the line before the break; the rest
// is the pending chunk.
func (l *liner) breakInside() bool {
	e := l.e
	sw := float32(0)
	empty := l.lineEmpty()
	if l.hasSpace && !empty {
		sw = l.space.w
	}
	room := l.w - l.lineW - sw
	fits := func(w float32) bool { return w <= room+0.01 }
	if fits(l.chunkW + l.hyphen) {
		return false
	}
	at, k, hw := -1, 0, float32(0)
	n := e.line.Len()
	var cand []int
	for j := l.splitIn(l.chunk); j >= 0; j = l.splitIn(j + 1) {
		f := *e.line.At(j)
		s := e.style(f.style)
		any, all := empty && anywhere(s), s.WordBreak == style.BreakAll && s.WhiteSpace.Wrap()
		if !any && !all {
			continue
		}
		t := e.bytes(f.text, f.n)
		// The pens of as much of the text as the line may take, shaped
		// alone: a long word is not shaped again for each line.
		var pens []selPen
		for lim := 256; ; lim *= 4 {
			for lim < len(t) && !utf8.RuneStart(t[lim]) {
				lim++
			}
			lim = min(lim, len(t))
			pens = e.pensOf(t[:lim], s, 0, rtlText(t), f.ctx)
			if lim == len(t) || !fits(f.x+abs32(pens[len(pens)-1].x-pens[0].x)) {
				break
			}
		}
		// The breaks up to the first whose pen does not fit; then the
		// last of them whose text, shaped alone, fits.
		cand = cand[:0]
		if r, ok := l.afterNowrap(j); ok && (any || all && breakAll(r, firstRune(t))) {
			cand = append(cand, 0)
		}
		p, over := 0, false
		for a := range insideBreaks(t, any, all) {
			for p < len(pens)-1 && int(pens[p].off) < a {
				p++
			}
			cand = append(cand, a)
			if over = !fits(f.x + abs32(pens[p].x-pens[0].x)); over {
				break
			}
		}
		if (any || all && l.breakAllAfter(j)) && !over && j < n-1 {
			cand = append(cand, len(t))
		}
		found := false
		for c := len(cand) - 1; c >= 0 && !found; c-- {
			w := f.w
			if cand[c] == 0 {
				w = 0
			} else if cand[c] < len(t) {
				w = e.measureCtx(t[:cand[c]], s, f.ctx&^spaceAfter)
			}
			if found = fits(f.x + w); found || empty && at < 0 && c == 0 {
				at, k, hw = j, cand[c], w
			}
		}
		if !found && len(cand) > 0 {
			break
		}
	}
	if at < 0 {
		return false
	}
	frags := e.line.Slice()
	cut := at + 1
	var tail []frag
	if f := frags[at]; k == 0 {
		cut = at
	} else if k < int(f.n) {
		g := f
		g.text += pagemem.Ref(k)
		g.n -= uint32(k)
		g.ctx &^= spaceBefore
		if g.w -= hw; g.n < 1024 || g.w < 2*l.cw {
			g.w = e.measureCtx(e.bytes(g.text, g.n), e.style(g.style), g.ctx)
		}
		tail = append(tail, g)
		frags[at].n, frags[at].w = uint32(k), hw
		frags[at].ctx &^= spaceAfter
	} else {
		for cut < n && frags[cut].kind == itemClose {
			cut++
		}
	}
	tail = append(tail, frags[cut:n]...)
	e.line.Truncate(cut)
	l.chunkW = 0
	for _, f := range e.line.Slice()[l.chunk:] {
		l.chunkW = max(l.chunkW, f.x+f.w)
	}
	l.commit()
	for _, f := range tail {
		l.add(f)
	}
	l.flushCommitted()
	return true
}

// chunkFloatRoom is the room the floats of the pending chunk take on the
// current line if the chunk goes on it at off: those that fit beside the
// line up to them, each narrowing it, until one doesn't, as Chrome places
// them while it fills the line.
func (l *liner) chunkFloatRoom(off float32) float32 {
	e := l.e
	from := e.late.Len() - l.chunkLate
	if from != l.lateBase {
		return 0
	}
	room := float32(0)
	for _, fb := range e.late.Slice()[from:] {
		if off+fb.at+fb.w > l.w-room+0.01 {
			break
		}
		room += fb.w
	}
	return room
}

// chunkCredit is how much the overhangs of rubies in or before the
// pending chunk, up to n, after a space of width sw, take off the line, as
// overhang places them on it.
func (l *liner) chunkCredit(n int, sw float32) float32 {
	e := l.e
	frags := e.line.Slice()
	text := func(i int) bool { return frags[i].kind == itemWord || frags[i].kind == itemSpace }
	// content steps from i to the nearest frag that is not an inline box
	// end, within the line, or -1.
	content := func(i, step int) int {
		for ; i >= l.start && i < n; i += step {
			if k := frags[i].kind; k != itemOpen && k != itemClose && k != itemAbs {
				return i
			}
		}
		return -1
	}
	// run is the width of the text in the style of frag i from it in
	// direction step, the text Blink measures.
	run := func(i, step, end int) float32 {
		w := float32(0)
		for j := i; j >= l.start && j < end && text(j) && frags[j].style == frags[i].style; j += step {
			w += frags[j].w
		}
		return w
	}
	c := float32(0)
	first := content(l.chunk, 1)
	if first < 0 {
		return 0
	}
	// A ruby ending the committed line over the chunk's text.
	if p := content(l.chunk-1, -1); p >= 0 && frags[p].kind == itemAtomic && frags[p].over[1] > 0 && text(first) &&
		e.style(frags[first].style).Size <= e.style(frags[p].style).Size {
		c += min(frags[p].over[1], (sw+run(first, 1, n))/2)
	}
	for i := l.chunk; i < n; i++ {
		f := &frags[i]
		if f.kind != itemAtomic || f.over == [2]float32{} {
			continue
		}
		size := e.style(f.style).Size
		p := content(i-1, -1)
		switch {
		case p >= l.chunk && text(p):
			if e.style(frags[p].style).Size <= size {
				c += min(f.over[0], run(p, -1, n)/2)
			}
		case p < l.chunk && i == first && (sw > 0 || p >= 0 && text(p)):
			ps, w := l.space.style, sw
			if p >= 0 && text(p) && sw == 0 {
				ps, w = frags[p].style, run(p, -1, n)
			}
			if e.style(ps).Size <= size {
				c += min(f.over[0], w/2)
			}
		}
		if q := content(i+1, 1); q >= 0 && text(q) && e.style(frags[q].style).Size <= size {
			c += min(f.over[1], run(q, 1, n)/2)
		}
	}
	return c
}

// chunkFloats places the floats of the chunk just committed at off beside
// its line where they fit beside the line up to them, unless earlier floats
// wait for the line; from the first that doesn't, they wait for the line
// to end.
func (l *liner) chunkFloats(off float32) {
	e := l.e
	from := e.late.Len() - l.chunkLate
	k := from
	for i := from; i < e.late.Len(); i++ {
		fb := *e.late.At(i)
		if k == l.lateBase && off+fb.at+fb.w <= l.w+0.01 {
			e.placeFloat(fb, l.cx, l.cw, l.y)
			l.fit()
			continue
		}
		*e.late.At(k) = fb
		k++
	}
	e.late.Truncate(k)
	l.chunkLate = 0
}

// onlyEnds reports whether the pending chunk, up to n, holds only the ends
// of inline boxes and absolute boxes.
func (l *liner) onlyEnds(n int) bool {
	for _, f := range l.e.line.Slice()[l.chunk:n] {
		if f.kind != itemClose && f.kind != itemAbs {
			return false
		}
	}
	return true
}

// onlyStarts reports whether the pending chunk holds only the starts of
// inline boxes.
func (l *liner) onlyStarts() bool {
	for _, f := range l.e.line.Slice()[l.chunk:] {
		if f.kind != itemOpen {
			return false
		}
	}
	return true
}

// flushCommitted places the line without the pending chunk, which then
// starts the next line.
func (l *liner) flushCommitted() {
	e := l.e
	frags := e.line.Slice()
	// Inline boxes opening the chunk without spacing start on this line.
	end := l.chunk
	for end < len(frags) && frags[end].kind == itemOpen && frags[end].w == 0 {
		frags[end].x = l.lineW
		end++
	}
	l.wrapped = true
	l.y += e.placeLine(l, l.start, end, 0)
	l.wrapped = false
	frags = e.line.Slice()
	k := copy(frags[l.start:], frags[end:])
	e.line.Truncate(l.start + k)
	l.chunk, l.lineW, l.hasSpace, l.tall = l.start, 0, false, 0
	l.endFirstLine()
	l.newLine()
}

// endFirstLine gives the content measured for the first line but carried
// to the next its own styles back, remeasured.
func (l *liner) endFirstLine() {
	if l.fl == 0 {
		return
	}
	e := l.e
	l.fl = 0
	vs := e.flMap.Slice()[l.flBase:]
	for i := l.spanBase; i < e.spans.Len(); i++ {
		sp := e.spans.At(i)
		for _, p := range vs {
			if p[1] == sp.style {
				sp.style = p[0]
				break
			}
		}
	}
	frags := e.line.Slice()[l.start:]
	x := float32(0)
	for i := range frags {
		f := &frags[i]
		switch f.kind {
		case itemWord, itemSpace, itemOpen, itemClose:
			it := e.items.At(int(f.src))
			s := e.style(it.style)
			f.style = it.style
			switch f.kind {
			case itemWord:
				if f.n < it.n && f.n > 0 {
					// Part of a word broken inside; the rest of it on the
					// first line, if that transformed it, as many bytes
					// from the end of its text.
					if f.text < it.text || f.text+pagemem.Ref(f.n) > it.text+pagemem.Ref(it.n) {
						f.text = it.text + pagemem.Ref(it.n-f.n)
					}
					f.ctx = e.wordContext(int(f.src)) &^ spaceBefore
					f.w = e.measureCtx(e.bytes(f.text, f.n), s, f.ctx)
					break
				}
				f.text, f.n = it.text, it.n
				f.w, f.ctx = e.wordWidth(int(f.src), it), e.wordContext(int(f.src))
			case itemSpace:
				f.w = e.spaceItemWidth(int(f.src), it.n, s, nil)
			case itemOpen:
				f.w = openWidth(s)
			case itemClose:
				f.w = closeWidth(s)
			}
		}
		f.x = x
		x += f.w
	}
	l.chunkW = x
}

// firstLine is the variant of style ref on the first line: the
// ::first-line style's font, color, spacing, decorations and text
// transform replace those it takes from the container. A style whose
// value differs from the container's set its own and keeps it.
func (l *liner) firstLine(ref pagemem.Ref) pagemem.Ref {
	e := l.e
	// The first line's color is the box's or its own as the two compare.
	e.inkOther(e.style(ref))
	e.inkOther(e.style(l.flOwner))
	for _, p := range e.flMap.Slice()[l.flBase:] {
		if p[0] == ref {
			return p[1]
		}
	}
	cref := e.aux(l.container)
	s, bs, fs := e.style(ref), e.style(l.flOwner), e.style(l.fl)
	r := e.frame.Alloc(uint32(unsafe.Sizeof(style.Style{})), uint32(unsafe.Alignof(style.Style{})))
	v := e.style(r)
	*v = *s
	if s.Size == bs.Size {
		v.Size = fs.Size
	}
	if s.Face == bs.Face {
		v.Face = fs.Face
	}
	if s.Weight == bs.Weight {
		v.Weight = fs.Weight
	}
	if s.Color == bs.Color {
		v.Color = fs.Color
	}
	if s.LineHeight == bs.LineHeight && s.Flags&style.LineHeightPx == bs.Flags&style.LineHeightPx {
		v.LineHeight = fs.LineHeight
		v.Flags = v.Flags&^style.LineHeightPx | fs.Flags&style.LineHeightPx
	}
	if s.LetterSpacing == bs.LetterSpacing {
		v.LetterSpacing = fs.LetterSpacing
	}
	if s.WordSpacing == bs.WordSpacing {
		v.WordSpacing = fs.WordSpacing
	}
	if s.TextTransform == bs.TextTransform {
		v.TextTransform = fs.TextTransform
	}
	if s.TextShadow == bs.TextShadow {
		v.TextShadow = fs.TextShadow
	}
	v.Deco |= fs.Deco
	if fs.Decos != bs.Decos {
		v.Decos = e.firstLineDecos(v.Decos, bs.Decos, fs.Decos)
	}
	if ref == cref {
		v.Shift = 0
	}
	e.flMap.Push([2]pagemem.Ref{ref, r})
	return r
}

// softBreak is the width of the hyphen the pending chunk would show if the
// line broke after it, at the soft hyphen it ends with: zero unless the
// chunk after item i, up to item to, would not fit beside it.
func (l *liner) softBreak(i, to int) float32 {
	e := l.e
	n := e.line.Len()
	if n == l.chunk {
		return 0
	}
	last := e.line.At(n - 1)
	if last.kind != itemWord {
		return 0
	}
	if r, _ := utf8.DecodeLastRune(e.bytes(last.text, last.n)); r != softHyphen {
		return 0
	}
	sw := float32(0)
	if l.hasSpace && !l.lineEmpty() {
		sw = l.space.w
	}
	ls := e.style(last.style)
	hw := e.measure(hyphenText(e.fc.Face(e.face(ls))), ls)
	w := l.lineW + sw + l.chunkW
	if w+hw <= l.w+0.01 {
		return 0
	}
	// The chunk after: words and inline box ends up to the next break.
	next := float32(0)
	for j := i + 1; j < to; j++ {
		it := e.items.At(j)
		s := e.style(it.style)
		switch it.kind {
		case itemWord:
			next += e.wordWidth(j, it)
		case itemOpen:
			next += openWidth(s)
		case itemClose:
			next += closeWidth(s)
		default:
			j = to
		}
	}
	if next > 0 && w+next <= l.w+0.01 {
		return 0
	}
	return hw
}

// breakLine ends the line at forced break item brk-1, once the words
// before it are placed; an empty line takes the height of style record
// empty. The next line starts below the floats clear clears.
func (l *liner) breakLine(brk int32, empty pagemem.Ref, clear style.Clear) {
	l.commit()
	l.brk = brk
	l.y += l.e.placeLine(l, l.start, l.e.line.Len(), empty)
	l.brk = 0
	l.e.line.Truncate(l.start)
	l.chunk, l.lineW, l.hasSpace, l.tall = l.start, 0, false, 0
	l.fl = 0
	if clear != style.ClearNone {
		l.y = max(l.y, l.e.clearY(clear))
	}
	l.newLine()
}

// inline lays out items [from, to) as lines in [x, x+w) from y and returns
// the y below them. container is the block whose inline content they are.
func (e *engine) inline(container dom.Ref, x, w, y float32, from, to int, first bool) float32 {
	e.colPara++
	fills := e.fillBoxes.Len()
	_, _, lh := e.vmetrics(e.styleOf(container))
	l := liner{e: e, container: container, next: e.lineNext, x: x, w: w, y: y, cx: x, cw: w, lh: lh, start: e.line.Len(),
		spanBase: e.spans.Len(), lateBase: e.late.Len(), flBase: e.flMap.Len()}
	e.lineNext = 0
	l.chunk = l.start
	l.around, e.around = e.around, 0
	l.fit()
	if first {
		cs := e.styleOf(container)
		l.lineW = textIndent(cs, w)
	}
	l.fl, l.flOwner = e.fl, e.flOwner
	l.from, l.to, l.pbase, l.para = from, to, e.pfirst.Len(), e.ppara.Len()
	ubase, pp0 := e.punits.Len(), e.ppara.Len()
	l.bidi = e.bidiParas(e.styleOf(container), from, to)
	l.breaks = l.balance(from, to, w)
	caret := e.docCaret
	e.docCaret = docCaret{}
	l.fill(from, to, w)
	if !l.lineEmpty() {
		l.last = true
		l.y += e.placeLine(&l, l.start, e.line.Len(), 0)
	}
	e.drawDocCaret()
	e.docCaret = caret
	for i := l.lateBase; i < e.late.Len(); i++ {
		e.placeFloat(*e.late.At(i), l.cx, l.cw, l.y)
	}
	e.late.Truncate(l.lateBase)
	e.line.Truncate(l.start)
	e.spans.Truncate(l.spanBase)
	e.flMap.Truncate(l.flBase)
	if l.bidi {
		e.punits.Truncate(ubase)
		e.pfirst.Truncate(l.pbase)
		e.ppara.Truncate(pp0)
	}
	e.textFragments(fills)
	return l.y
}

// fill lays out items [from, to) on lines, in a containing block w wide
// that atomic inlines are laid out in.
func (l *liner) fill(from, to int, w float32) {
	e := l.e
	for i := from; i < to; i++ {
		it := *e.items.At(i)
		if l.fl != 0 {
			switch it.kind {
			case itemWord, itemSpace, itemTab, itemOpen, itemClose, itemBreak, itemMarker:
				v := l.firstLine(it.style)
				if t := e.style(v).TextTransform; it.kind == itemWord && t != e.style(it.style).TextTransform && t != style.TransformNone {
					it.text, it.n = e.transform(it.text, it.n, t, e.itemPrev(i))
				}
				it.style = v
			}
		}
		s := e.style(it.style)
		switch it.kind {
		case itemSpace:
			var fl *liner
			if l.fl != 0 {
				fl = l
			}
			sw := e.spaceItemWidth(i, it.n, s, fl)
			if !s.WhiteSpace.Wrap() {
				if !l.lineEmpty() || e.line.Len() > l.chunk {
					l.add(frag{kind: itemSpace, style: it.style, w: sw, src: int32(i)})
				}
				continue
			}
			l.commit()
			if l.fl == 0 && it.style != e.items.At(i).style {
				// The first line ended before it.
				it = *e.items.At(i)
				sw = e.spaceItemWidth(i, it.n, e.style(it.style), nil)
			}
			if !l.lineEmpty() || it.n > 0 {
				l.space, l.hasSpace = frag{kind: itemSpace, style: it.style, w: sw, src: int32(i)}, true
				if l.lineEmpty() {
					l.add(l.space)
					l.commit()
				}
			}
		case itemBreak:
			l.breakLine(int32(i)+1, it.style, style.Clear(it.n))
			l.para++
		case itemWbr:
			l.hyphen = l.softBreak(i, to)
			l.commit()
			l.hyphen = 0
		case itemTab:
			stop := 8 * e.spaceWidth(s)
			pos := l.lineW + l.chunkW
			if l.hasSpace {
				pos += l.space.w
			}
			tw := mul(float32(math.Floor(float64(pos/stop))+1), stop) - pos
			l.add(frag{kind: itemTab, style: it.style, w: tw, src: int32(i)})
		case itemMarker:
			f := frag{kind: itemMarker, style: it.style, text: it.text, n: it.n, w: e.markerWidth(s, &it), src: int32(i)}
			if it.n == markerImage {
				_, f.h, _ = e.listImageSize(it.text, s)
				f.asc = f.h
			}
			l.add(f)
		case itemWord:
			f := frag{kind: itemWord, style: it.style, text: it.text, n: it.n,
				w: e.wordWidth(i, &it), ctx: e.wordContext(i), src: int32(i)}
			if (l.measure != nil || l.breaks != nil) && s.WordBreak == style.BreakAll && s.WhiteSpace.Wrap() {
				// Balanced lines break where break-all lets them as
				// between chunks.
				t, a := e.bytes(it.text, it.n), 0
				for b := range insideBreaks(t, false, true) {
					g := f
					g.text, g.n = it.text+pagemem.Ref(a), uint32(b-a)
					g.ctx &^= spaceAfter
					if a > 0 {
						g.ctx &^= spaceBefore
					}
					g.w = e.measureCtx(t[a:b], s, g.ctx)
					l.add(g)
					l.commit()
					a = b
				}
				if a > 0 {
					f.text, f.n = it.text+pagemem.Ref(a), uint32(len(t)-a)
					f.ctx &^= spaceBefore
					f.w = e.measureCtx(t[a:], s, f.ctx)
				}
			}
			l.add(f)
		case itemOpen:
			l.add(frag{kind: itemOpen, style: it.style, text: it.text, w: openWidth(s), src: int32(i)})
		case itemClose:
			l.add(frag{kind: itemClose, style: it.style, text: it.text, w: closeWidth(s), src: int32(i)})
		case itemAtomic:
			wrap := e.parentWraps(it.text)
			// The starts of inline boxes stay with the atomic after them.
			if wrap && !l.onlyStarts() {
				l.commit()
			}
			c0, g0 := e.list.Cmds.Len(), e.groups.Len()
			d0, p0 := e.defers.Len(), e.pend.Len()
			e.rubyOver, e.rubyEm, e.rubyNotes = [2]float32{}, [2]float32{}, rubyNotes{}
			aw, ah, asc, in := e.atomic(it.text, w, kindAtomic)
			mk := made{uint32(g0), uint32(e.groups.Len()), uint32(d0), uint32(e.defers.Len()), uint32(p0), uint32(e.pend.Len())}
			g := uint32(0)
			if e.groups.Len() > g0 {
				g = uint32(g0)
			}
			l.add(frag{kind: itemAtomic, style: it.style, text: it.text, n: uint32(c0),
				c1: uint32(e.list.Cmds.Len()), w: aw, h: ah, asc: asc, g: g, made: mk, in: in, over: e.rubyOver, ruby: e.rubyEm, notes: e.rubyNotes, src: int32(i)})
			if wrap {
				l.commit()
			}
		case itemFloat:
			l.float(it.text)
		case itemAbs:
			l.add(frag{kind: itemAbs, style: it.style, text: it.text})
		}
	}
	l.commit()
}

// inFlowBefore reports whether frags hold line content: a block-level
// absolute box after it has its static position below the line.
func (e *engine) inFlowBefore(frags []frag) bool {
	for i := range frags {
		switch frags[i].kind {
		case itemAbs, itemSpace:
		case itemOpen, itemClose:
			side := style.Left
			if frags[i].kind == itemClose {
				side = style.Right
			}
			if s := e.style(frags[i].style); s.Margin[side] != 0 || s.Border[side] != 0 || s.Pad[side] != 0 {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// visualOrder sorts frags by x: a chunk's space is pushed after its frags.
func visualOrder(frags []frag) {
	for i := 1; i < len(frags); i++ {
		for j := i; j > 0 && frags[j].x < frags[j-1].x; j-- {
			frags[j], frags[j-1] = frags[j-1], frags[j]
		}
	}
}

// overhang moves each ruby annotation wider than its base over the text
// beside it, as Blink does with ruby-overhang: auto: by up to the overhang
// ruby recorded, and half the text's width, if the text is no larger.
func (e *engine) overhang(frags []frag) {
	any := false
	for i := range frags {
		any = any || frags[i].over != [2]float32{}
	}
	if !any {
		return
	}
	visualOrder(frags)
	text := func(i int) bool { return frags[i].kind == itemWord || frags[i].kind == itemSpace }
	content := func(i, step int) int {
		for i += step; i >= 0 && i < len(frags); i += step {
			if k := frags[i].kind; k != itemOpen && k != itemClose && k != itemAbs {
				return i
			}
		}
		return -1
	}
	// run is the width of the text frags in the same style as frag i
	// beside it in direction step, the text Blink measures.
	run := func(i, step int) float32 {
		w := float32(0)
		for j := i; j >= 0 && j < len(frags) && text(j) && frags[j].style == frags[i].style; j += step {
			w += frags[j].w
		}
		return w
	}
	shift := func(from int, dx float32) {
		for j := from; j < len(frags); j++ {
			frags[j].x -= dx
		}
	}
	for i := range frags {
		f := &frags[i]
		if f.kind != itemAtomic || f.over == [2]float32{} {
			continue
		}
		size := e.style(f.style).Size
		if p := content(i, -1); p >= 0 && text(p) && e.style(frags[p].style).Size <= size {
			shift(i, min(f.over[0], run(p, -1)/2))
		}
		if n := content(i, 1); n >= 0 && text(n) && e.style(frags[n].style).Size <= size {
			shift(i+1, min(f.over[1], run(n, 1)/2))
		}
	}
}

// expand spreads space over the line's expansion opportunities, as Blink
// does: after each space and between Chinese, Japanese and Korean
// characters. With around, as ruby-align: space-around, the line is inset
// by half an opportunity's share at each end, at most around, or centered if
// it has none; it returns that inset, or -1 if a justified line has none.
func (e *engine) expand(frags []frag, space, around float32) float32 {
	visualOrder(frags)
	last := -1
	for i := range frags {
		if k := frags[i].kind; k == itemWord || k == itemAtomic || k == itemTab || k == itemMarker {
			last = i
		}
	}
	count := 0
	prev := -1
	for i := 0; i <= last; i++ {
		count += e.opportunities(frags, prev, i)
		if k := frags[i].kind; k != itemOpen && k != itemClose && k != itemAbs {
			prev = i
		}
	}
	if count == 0 {
		if around == 0 {
			return -1
		}
		for i := range frags {
			frags[i].x += space / 2
		}
		return space / 2
	}
	per, acc := space/float32(count), float32(0)
	if around > 0 {
		inset := min(space/float32(count+1), around)
		per, acc = (space-inset)/float32(count), inset/2
	}
	half := acc
	prev = -1
	for i := range frags {
		f := &frags[i]
		k := 0
		if i <= last {
			k = e.opportunities(frags, prev, i)
		}
		if f.kind == itemSpace {
			f.x += acc
			f.w += mul(per, float32(k))
			acc += mul(per, float32(k))
		} else {
			acc += mul(per, float32(k))
			f.x += acc
		}
		if f.kind != itemOpen && f.kind != itemClose && f.kind != itemAbs {
			prev = i
		}
	}
	return half
}

// opportunities is the number of expansion opportunities frag i adds, prev
// being the content before it: its spaces, or one before it if it and prev
// are words meeting at a Chinese, Japanese or Korean character.
func (e *engine) opportunities(frags []frag, prev, i int) int {
	f := &frags[i]
	switch f.kind {
	case itemSpace:
		if f.w == 0 {
			return 0
		}
		return max(int(e.items.At(int(f.src)).n), 1)
	case itemWord:
		if prev < 0 || frags[prev].kind != itemWord {
			return 0
		}
		a, _ := utf8.DecodeLastRune(e.bytes(frags[prev].text, frags[prev].n))
		b, _ := utf8.DecodeRune(e.bytes(f.text, f.n))
		if cjk(a) || cjk(b) {
			return 1
		}
	}
	return 0
}

const softHyphen = 0xad

var hyphen, hyphenMinus = []byte("\u2010"), []byte("-")

// hyphenText is the hyphen Blink shows at a soft hyphen that ends a line:
// U+2010 if the font has it.
func hyphenText(f *font.Font) []byte {
	if f.Index(0x2010) != 0 {
		return hyphen
	}
	return hyphenMinus
}

// hyphenate widens a word ending the line at a soft hyphen by the hyphen
// it shows, returning its index, or -1.
func (e *engine) hyphenate(frags []frag) int {
	last := -1
	for i := range frags {
		if k := frags[i].kind; (k == itemWord || k == itemAtomic || k == itemTab || k == itemMarker) && (last < 0 || frags[i].x > frags[last].x) {
			last = i
		}
	}
	if last < 0 || frags[last].kind != itemWord {
		return -1
	}
	if r, _ := utf8.DecodeLastRune(e.bytes(frags[last].text, frags[last].n)); r != softHyphen {
		return -1
	}
	for i := range frags {
		if frags[i].kind == itemSpace && frags[i].x > frags[last].x {
			return -1 // the line broke at the space
		}
	}
	// In visual order, as justifying would sort them later.
	at := frags[last].x
	visualOrder(frags)
	for last = len(frags) - 1; last > 0; last-- {
		if frags[last].x == at && frags[last].kind == itemWord {
			break
		}
	}
	f := &frags[last]
	s := e.style(f.style)
	f.w += e.measure(hyphenText(e.fc.Face(e.face(s))), s)
	return last
}

var ellipsisChar, threeDots = []byte("\u2026"), []byte("...")

// ellipsisText is the ellipsis Blink ends a truncated line with: U+2026 if
// the font has it.
func ellipsisText(f *font.Font) []byte {
	if f.Index(0x2026) != 0 {
		return ellipsisChar
	}
	return threeDots
}

// clampMore reports whether content follows the line being placed in the
// box whose lines are clamped: more of its run, or after the run a text,
// replaced element or line break shown in the box.
func (e *engine) clampMore(l *liner) bool {
	switch {
	case l.wrapped:
		return true
	case l.brk > 0 && !l.last:
		if e.hasContent(int(l.brk), l.to) {
			return true
		}
	}
	if e.hasContent(l.to, e.items.Len()) {
		return true
	}
	d := e.doc
	for c := e.clamp.next; c != 0; c = d.Next(c) {
		if e.showsContent(l.container, c) {
			return true
		}
	}
	for a := l.container; a != e.clamp.root && a != 0; a = d.Parent(a) {
		for c := d.Next(a); c != 0; c = d.Next(c) {
			if e.showsContent(d.Parent(a), c) {
				return true
			}
		}
	}
	return false
}

// showsContent reports whether node n, a child of parent, shows text, a
// replaced element or a line break in flow.
func (e *engine) showsContent(parent, n dom.Ref) bool {
	d := e.doc
	if e.skipped(parent, n) {
		return false
	}
	switch d.Kind(n) {
	case dom.KindText:
		ws := e.styleOf(parent).WhiteSpace
		for _, c := range d.Data(n) {
			if !ws.Collapse() || c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
				return true
			}
		}
		return false
	case dom.KindElement:
		if e.outOfFlow(e.styleOf(n)) {
			return false
		}
		if e.isReplaced(n) || d.IsHTML(n, dom.TagBr) {
			return true
		}
		for c := d.FirstChild(n); c != 0; c = d.Next(c) {
			if e.showsContent(n, c) {
				return true
			}
		}
	}
	return false
}

// ellipsisBox reports whether a box with style s truncates its lines that
// overflow it: text-overflow is ellipsis and overflow clips them.
func (e *engine) ellipsisBox(s *style.Style) bool {
	return s.Ext != 0 && s.X(e.mem).Ellipsis && s.OverflowX() != style.OverflowVisible
}

// ellipsize hides the content of a line's frags outside [lo, hi], as
// Blink truncates a line for an ellipsis at its end, the right or, if rtl,
// the left: a word across the edge keeps the characters inside, a word,
// space or atomic inline wholly outside is hidden, and inline boxes keep
// their place. The content nearest the start keeps at least its first
// character. It returns the visible content's extent, and clears hy, the
// frag a hyphen ends, if that frag is cut.
func (e *engine) ellipsize(frags []frag, lo, hi float32, rtl bool, hy *int) (x0, x1 float32) {
	lead := -1
	for i := range frags {
		if f := &frags[i]; shownFrag(f.kind) && (lead < 0 || !rtl && f.x < frags[lead].x || rtl && f.x+f.w > frags[lead].x+frags[lead].w) {
			lead = i
		}
	}
	x0, x1 = posInf, negInf
	for i := range frags {
		f := &frags[i]
		if !shownFrag(f.kind) {
			continue
		}
		if f.x < lo-0.01 || f.x+f.w > hi+0.01 {
			if i == *hy {
				*hy = -1
			}
			switch {
			case f.kind == itemWord && (i == lead || f.x < hi && f.x+f.w > lo) && e.cutWord(f, lo, hi, rtl, i == lead):
			case i == lead && f.kind != itemSpace:
			default:
				e.hideFrag(f)
				continue
			}
		}
		x0, x1 = min(x0, f.x), max(x1, f.x+f.w)
	}
	return x0, x1
}

// hideFrag hides frag f, leaving it no width and drawing nothing, an
// atomic inline's commands moved far outside the clip.
func (e *engine) hideFrag(f *frag) {
	if f.kind == itemAtomic {
		e.list.translate(int(f.n), int(f.c1), farAway, 0)
	}
	f.kind, f.w, f.n = itemWbr, 0, 0
}

// shownFrag reports whether a frag of kind k is line content.
func shownFrag(k itemKind) bool {
	switch k {
	case itemWord, itemSpace, itemAtomic, itemTab, itemMarker:
		return true
	}
	return false
}

// cutWord keeps of word f the characters left of hi, or if rtl, right of
// lo, and reports whether it kept any; if one is set, it keeps at least
// the one on the start side. They are the start of the word when it reads
// in the line's direction, else its end.
func (e *engine) cutWord(f *frag, lo, hi float32, rtl, one bool) bool {
	t := e.bytes(f.text, f.n)
	wrtl := f.level&1 != 0
	pens := e.pensOf(t, e.style(f.style), f.x, wrtl, f.ctx)
	left, right := pens[0].x, pens[len(pens)-1].x
	if wrtl {
		left, right = right, left
	}
	fits := func(x float32) bool {
		if rtl {
			return x >= lo-0.01
		}
		return x <= hi+0.01
	}
	// The pens of the bytes kept, [0, k) for a start, [k, len(t)) for an
	// end, are kx at k.
	start := rtl == wrtl
	k, kx := -1, float32(0)
	if start {
		for _, p := range pens {
			if p.off > 0 && (fits(p.x) || one && k < 0) {
				k, kx = int(p.off), p.x
			}
		}
	} else {
		for i := len(pens) - 1; i >= 0; i-- {
			if p := pens[i]; int(p.off) < len(t) && (fits(p.x) || one && k < 0) {
				k, kx = int(p.off), p.x
			}
		}
	}
	if k < 0 || start && k == 0 || !start && k == len(t) {
		return false
	}
	if start {
		f.n = uint32(k)
		f.ctx &^= spaceAfter
	} else {
		f.text += pagemem.Ref(k)
		f.n -= uint32(k)
		f.ctx &^= spaceBefore
	}
	if start == wrtl {
		f.x, f.w = kx, right-kx
	} else {
		f.w = kx - left
	}
	return true
}

// trimTrailing removes a collapsible space ending the line before the ends
// of inline boxes. A space is stored after the chunk it precedes, so the
// frags are not in order.
func (e *engine) trimTrailing(frags []frag) {
	sp := -1
	for i := range frags {
		if frags[i].kind == itemSpace && (sp < 0 || frags[i].x > frags[sp].x) {
			sp = i
		}
	}
	if sp < 0 || !e.style(frags[sp].style).WhiteSpace.Collapse() {
		return
	}
	x, w := frags[sp].x, frags[sp].w
	after := false
	for i := range frags {
		f := &frags[i]
		if i == sp || f.x < x+w-0.01 {
			continue
		}
		switch {
		case f.kind == itemClose, f.kind == itemAbs, f.kind == itemOpen && f.w == 0:
			after = true
		default:
			return
		}
	}
	if !after {
		return
	}
	for i := range frags {
		if i != sp && frags[i].x >= x+w-0.01 {
			frags[i].x -= w
		}
	}
	frags[sp].w = 0
}

func onlyAbs(frags []frag) bool {
	for i := range frags {
		if frags[i].kind != itemAbs {
			return false
		}
	}
	return true
}

// parentWraps reports whether lines may break around atomic inline n.
func (e *engine) parentWraps(n dom.Ref) bool {
	if e.doc.IsHTML(n, dom.TagRuby) {
		// Ruby is laid out as text: it breaks where its text does, at the
		// break opportunities collect gives it.
		return false
	}
	p := e.doc.Parent(n)
	if p == 0 || !e.isElement(p) {
		return true
	}
	return e.styleOf(p).WhiteSpace.Wrap()
}

// vmetrics are a style's ascent and descent in px and its line height.
// Like Blink, ascent and descent are rounded to whole pixels, and line-height
// normal is their sum plus the font's line gap. A built-in face takes the
// metrics of the font Chrome on Linux would draw its family in, so that
// lines are as tall as Chrome's.
func (e *engine) vmetrics(s *style.Style) (asc, desc, lh float32) {
	fi := e.face(s)
	f := e.fc.Face(fi)
	a, d, gap, em := f.Ascent, -f.Descent, f.LineGap, f.UnitsPerEm
	scale := fontPx(s.Size) / em
	asc = float32(math.Round(float64(a * scale)))
	desc = float32(math.Round(float64(d * scale)))
	// Blink keeps the line height in 64ths of a pixel: a length rounded, a
	// multiple of the font size cut to 64ths cut down.
	switch {
	case s.Flags&style.LineHeightPx != 0:
		return asc, desc, float32(math.Round(float64(s.LineHeight)*64) / 64)
	case s.LineHeight == 0:
		return asc, desc, asc + desc + float32(math.Round(float64(gap*scale)))
	}
	return asc, desc, lu(float32(float64(lu(s.Size)) * float64(s.LineHeight)))
}

// builtinFaces is the number of built-in faces, which come first.
const builtinFaces = font.BuiltinFaces

// builtinFace is the built-in face of s's family and style.
func builtinFace(s *style.Style) int {
	return int(min(s.Gen, font.BuiltinFamilies-1))*4 + int(s.Face&(font.Bold|font.Italic))
}

// xHeight is the height of a lower-case x in style s, whole pixels.
func (e *engine) xHeight(s *style.Style) float32 {
	f := e.fc.Face(e.face(s))
	size := min(s.Size, maxGlyph)
	g := e.fc.Glyph(e.face(s), f.Index('x'), size, 0)
	if size < s.Size {
		return float32(math.Round(float64(-float32(g.Top) * s.Size / size)))
	}
	return float32(-g.Top)
}

// textIndent is the text-indent of a block styled s, w wide, in the 64ths
// of a pixel Blink keeps it in, cut toward zero.
func textIndent(s *style.Style, w float32) float32 {
	return float32(math.Trunc(float64(s.TextIndent+s.IndentPct*w/100)*64) / 64)
}

// placeLine places a line, in a multi-column container's flow shifted by
// what its column moves less the whole pixels its commands move, and
// records it as a piece there; a line that begins a column moves the flow
// from it down by that part of a pixel.
func (e *engine) placeLine(l *liner, from, to int, empty pagemem.Ref) float32 {
	l.y += e.colBreakShift()
	sx := e.colShift()
	l.x += sx
	h := e.placeLineAt(l, from, to, empty)
	if c := &e.clamp; c.line {
		c.line, c.done, c.bottom = false, true, l.y+h
	}
	l.x -= sx
	e.colLine(l, h)
	return h
}

// placeLine positions frags [from, to) as one line at l.y and draws it. A
// line with no frags (a bare <br>) takes the height of style record empty.
func (e *engine) placeLineAt(l *liner, from, to int, empty pagemem.Ref) float32 {
	if from == to && empty == 0 {
		return 0
	}
	frags := e.line.Slice()[from:to]
	e.trimTrailing(frags)
	cs := e.styleOf(l.container)
	if empty == 0 && onlyAbs(frags) {
		for i := range frags {
			x := l.x + frags[i].x
			if cs.RTL() {
				x = l.x + l.w - frags[i].x
			}
			e.staticPos(frags[i].text, x, l.y, cs.RTL())
		}
		return 0
	}
	e.fl = 0
	if e.hits {
		e.lines++
	}
	v0 := e.vline.Len()
	c0 := e.list.Cmds.Len()
	var trail float32
	// A unicode-bidi: plaintext paragraph aligns by its own direction.
	para := uint8(0)
	if l.bidi {
		para = *e.ppara.At(l.para)
	}
	if l.bidi && (para == 1) != cs.RTL() {
		pcs := *cs
		pcs.Align ^= style.AlignRTL
		cs = &pcs
	}
	aligned := !e.central && e.alignBoxes(l, frags, e.aux(l.container))
	if aligned {
		defer e.alignRestore()
	}
	reordered := l.bidi && len(frags) > 0 && (e.needsBidi(frags, cs) || e.lineLevelsNonzero(l, frags))
	if reordered {
		frags, trail = e.bidiLine(l, frags, para)
	}
	trail += e.snapTextRuns(frags)
	// The container's own shift places it on the line outside, not its
	// lines.
	cref := e.aux(l.container)
	// On a central baseline, the line's baseline is its container's
	// central one.
	var drop float32
	if e.central {
		drop = e.lift(cs)
	}
	shift := func(ref pagemem.Ref, s *style.Style) float32 {
		if ref == cref {
			return drop
		}
		return s.Shift
	}
	// The line box spans its inline boxes, which need not reach the baseline.
	above, below := float32(negInf), float32(negInf)
	measure := func(s *style.Style, sh float32) {
		asc, desc, lh := e.vmetrics(s)
		// As in Blink, the ascent takes the leading's half rounded down.
		half := float32(math.Floor(float64((lh - asc - desc) / 2)))
		above = max(above, float32(half+asc)-sh)
		below = max(below, float32(lh-half-asc)+sh)
	}
	if l.fl != 0 {
		measure(e.style(l.firstLine(cref)), drop)
	} else {
		measure(cs, drop)
	}
	if empty != 0 {
		es := e.style(empty)
		measure(es, shift(empty, es))
	}
	// As in Blink, the annotations over a line's rubies stand on one line,
	// above the tallest em box of their bases.
	noteLine, noteDesc := float32(negInf), float32(0)
	for i := range frags {
		if f := &frags[i]; f.kind == itemAtomic && f.notes.c1 > f.notes.c0 {
			if as := e.style(f.style); as.VAlign == style.VBaseline {
				noteLine, noteDesc = max(noteLine, f.notes.baseAsc-as.Shift), max(noteDesc, f.notes.desc)
			}
		}
	}
	noteLine += noteDesc
	lift := func(f *frag, as *style.Style) float32 {
		if f.notes.c1 <= f.notes.c0 || as.VAlign != style.VBaseline {
			return 0
		}
		return noteLine - (f.notes.baseAsc - as.Shift + f.notes.desc)
	}
	var topEdge, bottomEdge float32
	note := float32(negInf)
	// In a box placed once its content is measured, that content measures
	// from the box's baseline.
	var from0 float32
	var line [2]float32
	cur := uint8(0)
	for i := range frags {
		f := &frags[i]
		if aligned && f.vb != cur {
			from0 = e.alignSwitch(cur, f.vb, &above, &below, &line)
			cur = f.vb
		}
		if f.kind != itemAtomic {
			if f.kind != itemOpen && f.kind != itemClose && f.kind != itemAbs {
				fs := e.style(f.style)
				sh := shift(f.style, fs) - from0
				measure(fs, sh)
				if f.kind == itemMarker && f.n == markerImage {
					// The image stands on the baseline.
					above = max(above, f.asc-sh)
				}
				// With a normal line height, the fonts that draw glyphs
				// the face lacks take their own height.
				if f.kind == itemWord && fs.LineHeight == 0 && fs.Flags&style.LineHeightPx == 0 {
					if fa, fd, ok := e.fallbackMetrics(e.bytes(f.text, f.n), fs); ok {
						above, below = max(above, fa-sh), max(below, fd+sh)
					}
				}
			}
			continue
		}
		as := e.style(f.style)
		switch as.VAlign {
		case style.VTop:
			topEdge = max(topEdge, f.h)
			continue
		case style.VBottom:
			bottomEdge = max(bottomEdge, f.h)
			continue
		case style.VMiddle:
			if e.central {
				// Its baseline is the central one; its middle goes half
				// the x-height above it.
				a := f.asc - e.lift(as)
				f.asc = a - ((a-(f.h-a))/2 - e.halfX(cs)) + e.lift(as)
			} else {
				f.asc = (f.h + e.xHeight(cs)) / 2
			}
		case style.VTextTop:
			asc, _, _ := e.vmetrics(cs)
			f.asc = asc
			if e.central {
				f.asc += e.lift(as) - drop
			}
		}
		if as.VAlign == style.VBaseline && f.ruby[0] > 0 {
			note = max(note, f.asc-as.Shift, noteLine+f.notes.ascNt)
			above, below = max(above, f.asc-f.ruby[0]-as.Shift), max(below, f.h-f.asc+as.Shift)
			continue
		}
		above, below = max(above, f.asc-as.Shift+from0), max(below, f.h-f.asc+as.Shift-from0)
	}
	if aligned {
		e.alignSwitch(cur, 0, &above, &below, &line)
		th, bh := e.alignNested(&above, &below)
		topEdge, bottomEdge = max(topEdge, th), max(bottomEdge, bh)
	}
	// Annotations above the line may take the space the line before leaves
	// under its text; only the rest moves the line down.
	plain, borrow := above, float32(0)
	if note > above {
		borrow = min(note-above, l.annot)
		above = note
	}
	if topEdge > above+below {
		below = topEdge - above
	}
	if bottomEdge > above+below {
		above = bottomEdge - below
	}
	if m := &e.marker; m.active && !m.inside && len(frags) > 0 {
		// An outside marker standing higher than the line moves it down.
		ma, _ := e.markerMetrics()
		above = max(above, ma)
	}
	if aligned {
		e.alignToLine(above, below)
	}
	top := l.y - borrow
	// Glyphs are drawn from the exact baseline, each rounded to a row when
	// placed as Skia rounds it; the rest of the line uses it rounded.
	exact := top + above
	baseline := float32(math.Round(float64(exact)))
	if e.doc.Ruby {
		l.annot = e.annotationSpace(frags, cref, baseline, baseline-plain, baseline+below)
	}
	e.overhang(frags)
	hy := -1
	if l.wrapped {
		hy = e.hyphenate(frags)
	}
	lineW := float32(0)
	for i := range frags {
		lineW = max(lineW, frags[i].x+frags[i].w)
	}
	lineW += trail
	// The line a line clamp ends at, if more follow it, and one too long
	// for a box that clips it with text-overflow: ellipsis end in an
	// ellipsis in the box's style, which takes the room it needs from
	// their end.
	var ell []byte
	var ellX, ellW float32
	var es *style.Style
	clampLine := false
	if c := &e.clamp; c.left > 0 {
		c.left--
		c.line = c.left == 0
		clampLine = c.line && e.clampMore(l)
	}
	if !cs.Vertical() && (clampLine || lineW > l.w && e.ellipsisBox(cs)) {
		es = cs
		if l.fl != 0 {
			es = e.style(l.firstLine(cref))
		}
		ell = ellipsisText(e.fc.Face(e.face(es)))
		ellW = e.measure(ell, es)
		switch rtl := cs.RTL(); {
		case lineW+ellW <= l.w:
			// It follows the line, which aligns as if it were not there.
			ellX = lineW
			if rtl {
				ellX = -ellW
			}
		case rtl:
			x0, _ := e.ellipsize(frags, lineW-l.w+ellW, posInf, true, &hy)
			ellX = x0 - ellW
		default:
			_, ellX = e.ellipsize(frags, negInf, l.w-ellW, false, &hy)
		}
	}
	align := cs.Align & style.AlignText
	if !l.wrapped {
		align = lastAlign(cs)
	}
	align = alignOf(align, cs)
	switch {
	case l.around > 0:
		e.inset = 0
		if l.w > lineW {
			e.inset = e.expand(frags, l.w-lineW, l.around)
			lineW = l.w
		}
	case align == style.AlignJustify:
		// A line without room or opportunities is aligned to the start.
		if l.w > lineW && e.expand(frags, l.w-lineW, 0) >= 0 {
			lineW = l.w
		} else {
			align = alignOf(style.AlignStart, cs)
		}
	case lineW > l.w:
		// A line too long for its box is aligned to the start, overflowing
		// at the end.
		align = alignOf(style.AlignStart, cs)
	}
	dx := l.x
	switch align {
	case style.AlignCenter:
		// Chrome halves the space in its 64ths of a pixel.
		dx += float32(math.Trunc(float64(l.w-lineW)*32) / 64)
	case style.AlignRight:
		dx += l.w - lineW
	}
	if !e.dry {
		e.left, e.right, e.top, e.bottom = min(e.left, dx), max(e.right, dx+lineW), min(e.top, top), max(e.bottom, top+above+below)
		if ell != nil {
			e.left, e.right = min(e.left, dx+ellX), max(e.right, dx+ellX+ellW)
		}
	}
	if m := &e.marker; m.active && !m.inside && len(frags) > 0 {
		above, _ := e.markerMetrics()
		e.outsideMarker(baseline, e.floatIn(baseline-above))
	}
	var rel relStack
	var carried [len(rel.s)]span
	nc := min(e.spans.Len()-l.spanBase, len(carried))
	for i := range nc {
		carried[i] = *e.spans.At(l.spanBase + i)
	}
	if l.fl != 0 && len(frags) > 0 {
		if bg := e.style(l.fl).Background; bg != 0 {
			asc, desc, _ := e.vmetrics(e.style(l.firstLine(cref)))
			x0 := frags[0].x
			for i := range frags {
				x0 = min(x0, frags[i].x)
			}
			e.rect(dx+x0, baseline-asc, lineW-x0, asc+desc, bg)
		}
	}
	e.drawSpans(frags, l.spanBase, dx, baseline, exact, lineW, reordered)
	for _, sp := range carried[:nc] {
		if rel.open(e, sp.style, l.cw) {
			// Its fragments paint in its place in tree order.
			if sp.group != 0 {
				g, sg := e.groups.At(int(e.group)), e.groups.At(int(sp.group))
				g.seq, g.in = sg.seq, sg.in
			}
			rel.s[rel.n-1].box = e.ownedBoxes(sp.n, baseline, exact)
		}
		if positioned(e.style(sp.style)) {
			if c := e.findICB(sp.n); c != nil {
				c.l1 = e.mark(dx, top)
			}
		}
	}
	// In vertical text Chrome paints the line's content and each inline
	// box that paints from a whole pixel; roundTurned moves them there.
	var boxAt [len(rel.s)]roundRec
	nbox := 0
	turned := e.turn != 0 && !e.dry
	if turned {
		for _, sp := range carried[:nc] {
			boxAt[nbox] = roundRec{c0: uint32(c0), x: nan32}
			if e.paintsBox(e.style(sp.style)) {
				boxAt[nbox].x = dx
			}
			nbox++
		}
	}
	var links []fragLink
	decorated := false
	for i := range frags {
		decorated = decorated || e.style(frags[i].style).Decos != 0
	}
	inSel := e.selField(l.container) && e.doc.IsHTML(l.container, dom.TagTextarea)
	var run shadowRun
	docIn := e.docSel != nil && !e.dry && !e.doc.IsHTML(l.container, dom.TagTextarea) && !e.doc.IsHTML(l.container, dom.TagInput)
	if inSel {
		e.lineSel(l, frags, dx, exact, top, above+below, l.bidi && para == 1 || !l.bidi && cs.RTL())
	} else if docIn {
		e.docLineSel(l, frags, dx, exact, top, above+below)
	}
	// boxOf records the box of word or space j: its text fragment's, as
	// Chrome gives its client rects and hit tests it, its font's ascent
	// above the exact baseline and descent below.
	boxOf := func(j int) {
		f := &frags[j]
		s := e.style(f.style)
		m := *e.textOf.At(int(f.src))
		asc, desc, _ := e.vmetrics(s)
		y := exact + shift(f.style, s) - asc
		e.addBox(s, dx+f.x, y, f.w, asc+desc, m, m != 0 && e.doc.Kind(m) != dom.KindText)
		if m != 0 && e.doc.Kind(m) == dom.KindText {
			e.wordBox(f, m, top-y, top+above+below-y)
		}
	}
	boxed := -1
	for i := range frags {
		f := &frags[i]
		s := e.style(f.style)
		fx := dx + f.x
		if docIn {
			e.docRunAt(i)
		}
		if turned {
			switch f.kind {
			case itemOpen:
				if nbox < len(boxAt) {
					boxAt[nbox] = roundRec{c0: uint32(e.list.Cmds.Len()), x: nan32}
					if e.paintsBox(s) {
						boxAt[nbox].x = fx + s.Margin[style.Left]
					}
				}
				nbox++
			case itemClose:
				if nbox--; nbox >= 0 && nbox < len(boxAt) {
					if b := boxAt[nbox]; b.x == b.x {
						e.roundBox(b.c0, b.x, fx+f.w-s.Margin[style.Right])
					}
				}
				nbox = max(nbox, 0)
			}
		}
		if e.hits && (f.kind == itemWord || f.kind == itemSpace) && f.w > 0 && i != boxed {
			boxOf(i)
		}
		// Chrome paints a text fragment's underline and overline under its
		// text and its line-through over it, one fragment after the other.
		// A space is stored after the word that follows it: the word on its
		// left paints it, or the one on its right, first, if it is a
		// fragment of its own.
		decorate := func(lines uint8) {
			if !decorated {
				return
			}
			if links == nil {
				links = e.fragLinks(frags)
			}
			if f.kind != itemWord && f.kind != itemSpace {
				e.decorateFrag(frags, links, i, lines, dx, baseline, top+above, shift)
				return
			}
			ln := &links[i]
			byWord := func(j int32) bool { return j >= 0 && frags[j].kind == itemWord }
			if f.kind == itemSpace && (byWord(ln.left) || byWord(ln.after) && int(ln.after) < i) {
				return
			}
			if j := ln.before; f.kind == itemWord && j > int32(i) && frags[j].kind == itemSpace && !byWord(links[j].left) {
				if links[j].right == int32(i) {
					e.decorateFrag(frags, links, int(j), lines, dx, baseline, top+above, shift)
				} else if lines&style.DecoStrike == 0 {
					e.decorateFrag(frags, links, int(j), style.DecoUnderline|style.DecoStrike|style.DecoOverline, dx, baseline, top+above, shift)
				}
			}
			e.decorateFrag(frags, links, i, lines, dx, baseline, top+above, shift)
			if j := ln.right; f.kind == itemWord && j >= 0 && frags[j].kind == itemSpace {
				e.decorateFrag(frags, links, int(j), lines, dx, baseline, top+above, shift)
			}
		}
		switch f.kind {
		case itemOpen:
			if rel.open(e, f.style, l.cw) {
				for j := e.spans.Len() - 1; j >= l.spanBase; j-- {
					if sp := e.spans.At(j); sp.n == f.text {
						sp.group = e.group
						break
					}
				}
				rel.s[rel.n-1].box = e.ownedBoxes(f.text, baseline, exact)
			}
			if positioned(s) {
				asc, _, _ := e.vmetrics(s)
				m := e.mark(fx+s.Margin[style.Left]+s.Border[style.Left], baseline+s.Shift-asc-s.Pad[style.Top])
				e.icbs.Push(inlineCB{n: f.text, m0: m, m1: m, l1: m, r0: noMark})
			}
			continue
		case itemClose:
			if positioned(s) {
				e.endICB(f.text, s, fx+f.w-s.Margin[style.Right]-s.Border[style.Right], baseline)
			}
			rel.close(e, f.style)
			continue
		case itemMarker:
			if f.n == markerImage {
				// Its end margin is on the side its direction ends.
				ix := fx
				if s.RTL() {
					ix += listMarkerPad
				}
				e.listImage(f.text, ix, baseline-f.h, f.w-listMarkerPad, f.h)
				continue
			}
			e.symbolMarker(style.ListStyle(f.n), s, fx, baseline)
			continue
		case itemWbr:
			continue
		case itemAtomic:
			y := exact - f.asc + s.Shift
			switch s.VAlign {
			case style.VTop:
				y = top
			case style.VBottom:
				y = top + above + below - f.h
			}
			// The space before it is stored after it, and Chrome paints
			// its text first.
			if j := i + 1; e.hits && j < len(frags) && frags[j].kind == itemSpace && frags[j].w > 0 && (frags[j].x < f.x) == (f.level%2 == 0) {
				boxOf(j)
				boxed = j
			}
			if f.g != 0 {
				g := e.groups.At(int(f.g))
				g.seq = uint32(e.list.Cmds.Len())
				e.deferAfter(f.g, f.made)
				// The group may be a rounded clip's that the span's own is
				// in, shared with the atomic.
				if rel.n > 0 && !g.pos && !e.inGroup(e.group, f.g) {
					g.parent = e.group
				}
			}
			ox, oy := rel.offset()
			e.moveBy(int(f.n), int(f.c1), fx+ox, y+oy)
			e.addEdges(f.in, fx+ox, y+oy)
			if d := lift(f, s); d != 0 {
				e.shiftY(int(f.notes.c0), int(f.notes.c1), -d)
			}
			e.atomPlaced(f, top, above+below, float32(oy))
			continue
		case itemAbs:
			if s.Flags&style.InlineStatic != 0 {
				e.staticPos(f.text, fx, top, f.level&1 != 0)
			} else {
				sx, sy := l.cx, top
				if cs.RTL() {
					sx += l.cw
				}
				if e.inFlowBefore(frags[:i]) {
					sy += above + below
				}
				e.staticPos(f.text, sx, sy, cs.RTL())
			}
			continue
		case itemWord:
			decorate(style.DecoUnderline | style.DecoOverline)
			if s.Flags&style.Hidden == 0 {
				t := e.bytes(f.text, f.n)
				// Blink's text sits at its fragment's fractional baseline,
				// which paint rounds.
				if s.TextShadow != 0 && !run.has(e, frags, i) {
					run = e.wordShadows(frags, i, dx, exact+shift(f.style, s), inSel, docIn)
				}
				e.noShadow = run.has(e, frags, i)
				var end float32
				if a, b, ok := e.fragSel(f, inSel); ok {
					end = e.selGlyphs(t, s, fx, exact+shift(f.style, s), f.level&1 != 0, f.ctx, a, b, *e.selClips.At(i))
				} else if a, b, whole, clip, ok := e.fragDocSel(f, docIn); whole {
					end = e.selOnly(t, s, fx, exact+shift(f.style, s), f.level&1 != 0, f.ctx)
				} else if ok {
					end = e.selGlyphs(t, s, fx, exact+shift(f.style, s), f.level&1 != 0, f.ctx, a, b, clip)
				} else {
					if e.hits {
						e.inkNode = *e.textOf.At(int(f.src))
					}
					end = e.textDir(t, s, fx, exact+shift(f.style, s), f.level&1 != 0, f.ctx)
				}
				e.noShadow = false
				if i == hy {
					e.text(hyphenText(e.fc.Face(e.face(s))), s, end, exact+shift(f.style, s))
				}
				e.inkNode = 0
			}
		}
		if f.kind == itemWord {
			decorate(style.DecoStrike)
		} else {
			decorate(style.DecoUnderline | style.DecoStrike | style.DecoOverline)
		}
	}
	if ell != nil && es.Flags&style.Hidden == 0 {
		e.text(ell, es, dx+ellX, exact+drop)
	}
	if docIn {
		e.docBreakAt()
	}
	if e.hits && l.brk > 0 {
		e.breakBox(l, frags, dx, baseline, exact, top, above+below, shift)
	}
	for i := l.spanBase; i < e.spans.Len(); i++ {
		if sp := e.spans.At(i); positioned(e.style(sp.style)) {
			e.endICB(sp.n, e.style(sp.style), dx+lineW, baseline)
		}
	}
	if turned && len(frags) > 0 {
		for k := min(nbox, len(boxAt)) - 1; k >= 0; k-- {
			if b := boxAt[k]; b.x == b.x {
				e.roundBox(b.c0, b.x, dx+lineW)
			}
		}
		x0, x1 := frags[0].x, frags[0].x+frags[0].w
		for i := range frags {
			x0, x1 = min(x0, frags[i].x), max(x1, frags[i].x+frags[i].w)
		}
		e.roundBox(uint32(c0), dx+x0, dx+x1)
	}
	for rel.n > 0 {
		rel.close(e, rel.s[rel.n-1].style)
	}
	if reordered {
		e.vline.Truncate(v0)
	}
	// The box a line is in stands on its baseline unrounded, as Blink keeps
	// it in LayoutUnits.
	e.base, e.hasBase = exact, true
	if !e.hasFirst {
		e.firstBase, e.hasFirst = exact, true
	}
	return above + below - borrow
}

// annotationSpace is the space a line from over to under with baseline
// leaves under its content's em boxes, as Blink measures it: text reaches
// its fonts' em descent, a ruby its bases', and, as in Blink, any other
// atomic inline its height below the line's top. A line with less content
// than its font size keeps its half-leading.
func (e *engine) annotationSpace(frags []frag, cref pagemem.Ref, baseline, over, under float32) float32 {
	co, cu := baseline, baseline
	for i := range frags {
		f := &frags[i]
		s := e.style(f.style)
		switch f.kind {
		case itemWord:
			sh := float32(0)
			if f.style != cref {
				sh = float32(math.Round(float64(s.Shift)))
			}
			em := e.textEm(e.bytes(f.text, f.n), s)
			co, cu = min(co, baseline+sh-em.asc), max(cu, baseline+sh+em.desc)
		case itemAtomic:
			if f.ruby[0] > 0 || f.ruby[1] > 0 {
				cu = max(cu, baseline-s.Shift+f.ruby[1])
				continue
			}
			co, cu = min(co, baseline-f.asc+s.Shift), max(cu, over+f.h)
		}
	}
	if size := e.style(cref).Size; cu-co < size {
		return max((under-over-size)/2, 0)
	}
	return max(under-cu, 0)
}

func positioned(s *style.Style) bool {
	return s.Position == style.PosRelative || s.Position == style.PosSticky
}

// inlineGroup reports whether inline box s paints as a group of its own:
// positioned, or with opacity, a filter, a backdrop filter or a blend
// mode, which make it a stacking context.
func (e *engine) inlineGroup(s *style.Style) bool {
	return positioned(s) || s.Opacity < 1 || s.Ext != 0 && (s.X(e.mem).Filter != 0 || s.X(e.mem).Backdrop != 0 || s.X(e.mem).Blend != 0)
}

// endICB records x, at the right padding edge, as where the fragment of
// inline containing block n on the line with baseline ends so far.
func (e *engine) endICB(n dom.Ref, s *style.Style, x, baseline float32) {
	if c := e.findICB(n); c != nil {
		_, desc, _ := e.vmetrics(s)
		c.m1 = e.mark(x, baseline+s.Shift+desc+s.Pad[style.Bottom])
		if c.r0 == noMark {
			c.r0 = c.m1
		}
	}
}

// findICB is the recorded inline containing block of inline box n.
func (e *engine) findICB(n dom.Ref) *inlineCB {
	for i := e.icbs.Len() - 1; i >= 0; i-- {
		if c := e.icbs.At(i); c.n == n {
			return c
		}
	}
	return nil
}

// drawSpans paints the backgrounds and borders of the inline boxes on a line:
// those carried over from the previous line and those opened on this one.
// Boxes still open at the end are carried to the next. Spans below base
// belong to an enclosing inline context. They paint from the rounded
// baseline, and their boxes for the mouse stand on the exact one, as
// Chrome gives their client rects.
//
// In a reordered line a box spans its frags' visual extent, and which of
// its edges it draws depends on its direction (CSS 2.1 section 8.6).
func (e *engine) drawSpans(frags []frag, base int, dx, baseline, exact, lineW float32, reordered bool) {
	spans := e.spans.Slice()[base:]
	for i := range spans {
		spans[i].x, spans[i].open, spans[i].i0 = dx, false, -1
	}
	e.boxes.Truncate(0)
	for i := range frags {
		f := &frags[i]
		switch f.kind {
		case itemOpen:
			s := e.style(f.style)
			owner := dom.Ref(0)
			if e.inlineGroup(s) {
				owner = f.text
			} else if e.spans.Len() > base {
				owner = e.spans.Last().owner
			}
			e.spans.Push(span{style: f.style, n: f.text, owner: owner, x: dx + f.x + s.Margin[style.Left], open: true, i0: int32(i)})
		case itemClose:
			if e.spans.Len() == base {
				continue
			}
			sp := *e.spans.Last()
			e.spans.Truncate(e.spans.Len() - 1)
			s := e.style(f.style)
			e.boxes.Push(placedSpan{span: sp, x1: dx + f.x + f.w - s.Margin[style.Right], depth: uint32(e.spans.Len() - base), closed: true, i1: int32(i)})
		}
	}
	for i := base; i < e.spans.Len(); i++ {
		e.boxes.Push(placedSpan{span: *e.spans.At(i), x1: dx + lineW, depth: uint32(i - base), i1: int32(len(frags) - 1)})
	}
	if reordered {
		e.visualBoxes(frags, dx)
	}
	// Outer boxes paint first so nested backgrounds stay on top.
	bs := e.boxes.Slice()
	for i := 1; i < len(bs); i++ {
		for j := i; j > 0 && bs[j].depth < bs[j-1].depth; j-- {
			bs[j], bs[j-1] = bs[j-1], bs[j]
		}
	}
	for i := range bs {
		if bs[i].span.owner == 0 {
			e.spanBox(bs[i].span, bs[i].x1, baseline, exact, bs[i].closed)
		}
	}
}

// ownedBoxes paints the boxes on the line that paint in the group of
// relatively positioned inline box n, just opened.
func (e *engine) ownedBoxes(n dom.Ref, baseline, exact float32) (box [4]int32) {
	bs := e.boxes.Slice()
	for i := range bs {
		if bs[i].span.owner == n {
			e.spanBox(bs[i].span, bs[i].x1, baseline, exact, bs[i].closed)
		}
		if bs[i].span.n == n {
			x0, y0, x1, y1, _, _ := e.spanRect(e.style(bs[i].span.style), bs[i].span, bs[i].x1, exact)
			box = [4]int32{x0, y0, x1, y1}
		}
	}
	return box
}

// relStack is the relatively positioned inline boxes open while a line is
// drawn: each one's commands on the line form a positioned group and move
// by its offset when it closes, rounded to whole pixels, and their boxes
// for the mouse by the fraction left too.
type relStack struct {
	s [8]relSpan
	n int
}

type relSpan struct {
	style          pagemem.Ref
	c0             int
	dx, dy         float32
	group, sc, key uint32
	ox, oy         float32 // the offset of the enclosing boxes
	// xform and backdrop are 1 + the stream indices of its cmdXform and
	// cmdBackdrop, if it is filtered or has a backdrop filter.
	xform, backdrop int32
	box             [4]int32 // its border box on the line, before it moves
}

func (r *relStack) offset() (dx, dy float32) {
	if r.n == 0 {
		return 0, 0
	}
	t := &r.s[r.n-1]
	return t.ox + t.dx, t.oy + t.dy
}

// open opens the group of inline box sr if it is positioned, reporting
// whether it did.
func (r *relStack) open(e *engine, sr pagemem.Ref, cbw float32) bool {
	s := e.style(sr)
	if !e.inlineGroup(s) || r.n == len(r.s) {
		return false
	}
	var dx, dy float32
	if s.Position == style.PosRelative {
		dx, dy = RelOffset(s, s.RTL(), cbw, e.cbh)
	}
	ox, oy := r.offset()
	r.s[r.n] = relSpan{style: sr, c0: e.list.Cmds.Len(), dx: dx, dy: dy,
		group: e.group, sc: e.sc, key: e.list.key, ox: ox, oy: oy}
	r.n++
	z, phase := int32(0), uint8(phasePos)
	if s.Flags&style.ZAuto == 0 {
		z = s.ZIndex
		if z < 0 {
			phase = phaseNeg
		}
	}
	pos := positioned(s)
	if !pos {
		z, phase = 0, phasePos
	}
	alpha := opacityByte(s.Opacity)
	e.group = e.newGroup(e.roundClipped(e.sc, phase, z, pos), phase, z, alpha, pos)
	e.groups.At(int(e.group)).opacity = s.Opacity
	if s.Ext != 0 && s.X(e.mem).Blend != 0 {
		e.groups.At(int(e.group)).blend = s.X(e.mem).Blend
		e.groups.At(int(e.sc)).isolate = true
	}
	if pos && s.Flags&style.ZAuto == 0 || !pos || s.Opacity < 1 || s.Ext != 0 && s.X(e.mem).Blend != 0 {
		e.sc = e.group
	}
	t := &r.s[r.n-1]
	if s.Ext != 0 {
		x := s.X(e.mem)
		if len(style.Filters(e.mem, x.Backdrop)) > 0 {
			e.list.setKey(e.group*nPhases + phaseBg)
			t.backdrop = int32(e.list.add(cmdBackdrop, 0, 0, 0, 0, 0, 0) + 1)
			e.groups.At(int(e.group)).backdrop = uint32(t.backdrop)
		}
		e.list.setKey(e.group*nPhases + phaseInline)
		if len(style.Filters(e.mem, x.Filter)) > 0 {
			t.xform = int32(e.list.add(cmdXform, 0, 0, 0, 0, 0, 0) + 1)
			e.groups.At(int(e.group)).xform = uint32(t.xform)
		}
	}
	e.list.setKey(e.group*nPhases + phaseInline)
	return true
}

func (r *relStack) close(e *engine, sr pagemem.Ref) {
	if r.n == 0 || r.s[r.n-1].style != sr {
		return
	}
	r.n--
	t := r.s[r.n]
	e.moveBy(t.c0, e.list.Cmds.Len(), t.dx, t.dy)
	if t.xform != 0 || t.backdrop != 0 {
		e.inlineLayer(e.style(sr), &t)
	}
	e.group, e.sc = t.group, t.sc
	e.list.setKey(t.key)
}

// inlineLayer fills in the layer and backdrop records of an inline box's
// part on a line: the backdrop's box is its border box, the layer's that
// and what the part draws.
func (e *engine) inlineLayer(s *style.Style, t *relSpan) {
	b := t.box
	dx, dy := snap(t.dx), snap(t.dy)
	b = [4]int32{b[0] + dx, b[1] + dy, b[2] + dx, b[3] + dy}
	if t.backdrop != 0 && s.Flags&style.Hidden == 0 && b[2] > b[0] && b[3] > b[1] {
		c := e.list.Cmds.At(int(t.backdrop - 1))
		c.X, c.Y, c.W, c.H = b[0], b[1], b[2]-b[0], b[3]-b[1]
		c.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Backdrop{})), 4)
		*(*Backdrop)(e.mem.Ptr(c.Mask)) = Backdrop{Filter: e.backdropList(s.X(e.mem).Backdrop, float32(b[2]-b[0]), float32(b[3]-b[1]))}
	}
	x0, y0, x1, y1 := b[0], b[1], b[2], b[3]
	cmds := e.list.Cmds.Slice()[t.c0:]
	for i := range cmds {
		if c := &cmds[i]; c.Draws() {
			x0, y0, x1, y1 = min(x0, c.X), min(y0, c.Y), max(x1, c.X+c.W), max(y1, c.Y+c.H)
		}
	}
	if x1 <= x0 || y1 <= y0 {
		return
	}
	ex := s.X(e.mem)
	if t.xform != 0 {
		c := e.list.Cmds.At(int(t.xform - 1))
		c.X, c.Y, c.W, c.H = x0, y0, x1-x0, y1-y0
		c.Mask = e.frame.Alloc(uint32(unsafe.Sizeof(Xform{})), 4)
		xf := (*Xform)(e.mem.Ptr(c.Mask))
		xf.M, xf.Filter = [6]float32{1, 0, 0, 1, 0, 0}, e.filterList(ex.Filter, float32(x1-x0), float32(y1-y0))
	}
}

// placedSpan is an inline box's part on one line, waiting to be drawn.
type placedSpan struct {
	span   span
	x1     float32
	depth  uint32
	closed bool
	i1     int32 // the index of its last frag on the line
}

// spanRect is the border box of inline box s's part sp on a line, snapped,
// and its top and bottom.
func (e *engine) spanRect(s *style.Style, sp span, x1, baseline float32) (x0, y0, ex1, y1 int32, top, bot float32) {
	asc, desc, _ := e.vmetrics(s)
	b := baseline + s.Shift
	top = b - asc - s.Pad[style.Top] - s.Border[style.Top]
	bot = b + desc + s.Pad[style.Bottom] + s.Border[style.Bottom]
	return snap(sp.x), snap(top), snap(x1), snap(bot), top, bot
}

func (e *engine) spanBox(sp span, x1, baseline, exact float32, closed bool) {
	s := e.style(sp.style)
	x0, y0, ex1, y1, top, bot := e.spanRect(s, sp, x1, exact)
	if e.hits {
		h := e.hitNode(sp.n)
		e.addBox(s, sp.x, top, x1-sp.x, bot-top, h, h != sp.n)
	}
	if s.Flags&style.Hidden != 0 {
		return
	}
	defer e.boxPen(-1, e.list.Cmds.Len(), [4]float32{sp.x, top, x1, bot}, [4]int32{x0, y0, ex1, y1})
	r, round := radii(s.X(e.mem), ex1-x0, y1-y0)
	bw := borderWidths(s)
	// A box split across lines is cut at the split: no border or rounding
	// there.
	if !sp.open {
		bw[style.Left] = 0
		r[0], r[3] = [2]float32{}, [2]float32{}
	}
	if !closed {
		bw[style.Right] = 0
		r[1], r[2] = [2]float32{}, [2]float32{}
	}
	ex := s.X(e.mem)
	shadows := ex.Shadows(e.mem)
	if len(shadows) > 0 {
		e.shadows(shadows, false, -1, s.Background>>24 == 255, borderWidths(s), x0, y0, ex1, y1, &r)
	}
	switch {
	case ex.BgFlags&style.BgClipText != 0:
		e.textBox(s, [4]int32{x0, y0, ex1, y1}, &r, sp.n)
	case round:
		e.shape(x0, y0, ex1, y1, &r, s.Background, nil, 0)
	default:
		e.rect(sp.x, top, x1-sp.x, bot-top, s.Background)
	}
	if len(shadows) > 0 {
		e.shadows(shadows, true, -1, s.Background>>24 == 255, borderWidths(s), x0, y0, ex1, y1, &r)
	}
	if s.BorderStyle != style.BorderNone {
		e.placedBorders(&s.SideStyle, s.BorderRGBA(), x0, y0, ex1, y1, bw, &r)
	}
	if ex.OutlineStyle != style.BorderNone && ex.OutlineWidth > 0 {
		e.outline(s, ex, e.list.key/nPhases, x0, y0, ex1, y1, &r)
	}
}

// fragLink ties a line's words and spaces into Chrome's text fragments:
// those of one text, style and level side by side.
type fragLink struct {
	left, right   int32   // the frag beside it in its fragment, or -1
	before, after int32   // the word or space beside it, of any fragment, or -1
	x, w          float32 // its fragment's left end and width
}

// fragLinks is the fragLink of each of a line's frags.
func (e *engine) fragLinks(frags []frag) []fragLink {
	n := len(frags)
	size := uint32(unsafe.Sizeof(fragLink{}))
	ref := e.frame.Alloc(uint32(n)*(size+4), 4)
	links := unsafe.Slice((*fragLink)(e.mem.Ptr(ref)), n)
	order := unsafe.Slice((*int32)(e.mem.Ptr(ref+uint32(n)*size)), n)
	for i := range frags {
		links[i] = fragLink{-1, -1, -1, -1, frags[i].x, frags[i].w}
		order[i] = int32(i)
	}
	slices.SortStableFunc(order, func(a, b int32) int { return cmp.Compare(frags[a].x, frags[b].x) })
	prev := int32(-1)
	for _, i := range order {
		f := &frags[i]
		if f.kind != itemWord && f.kind != itemSpace || f.w <= 0 {
			continue
		}
		if p := &frags[max(prev, 0)]; prev >= 0 && math.Abs(float64(p.x+p.w-f.x)) < 1./256 {
			links[prev].after, links[i].before = i, prev
			// A text's first word or space starts a fragment, on the
			// left in left-to-right text.
			first := f
			if f.level&1 != 0 {
				first = p
			}
			if p.style == f.style && p.level == f.level && !e.items.At(int(first.src)).first {
				links[prev].right, links[i].left = i, prev
			}
		}
		prev = i
	}
	for i := range links {
		if links[i].left >= 0 || links[i].right < 0 {
			continue
		}
		w := frags[i].w
		for k := links[i].right; k >= 0; k = links[k].right {
			w += frags[k].w
		}
		links[i].w = w
		for k := links[i].right; k >= 0; k = links[k].right {
			links[k].x, links[k].w = links[i].x, w
		}
	}
	return links
}

// decorateFrag draws the lines of frags[i]'s decorations that are in
// lines, on the line whose baseline is baseline, rounded from exact, from
// which shift offsets a style's.
func (e *engine) decorateFrag(frags []frag, links []fragLink, i int, lines uint8, dx, baseline, exact float32, shift func(pagemem.Ref, *style.Style) float32) {
	f := &frags[i]
	s := e.style(f.style)
	if s.Decos == 0 || s.Flags&style.Hidden != 0 {
		return
	}
	if e.hits && (f.kind == itemWord || f.kind == itemSpace) {
		e.inkNode = *e.textOf.At(int(f.src))
		defer func() { e.inkNode = 0 }()
	}
	sh := float32(math.Round(float64(shift(f.style, s))))
	l := &links[i]
	// Ink is skipped over the whole fragment, so the glyphs of the words
	// beside a frag in its fragment can cut its line too.
	var ink [3]inkText
	n := 0
	for _, j := range [3]int32{l.left, int32(i), l.right} {
		if g := &frags[max(j, 0)]; j >= 0 && g.kind == itemWord {
			ink[n] = inkText{e.bytes(g.text, g.n), dx + g.x, g.ctx}
			n++
		}
	}
	// The whole fragment ends its last line, and a dotted or dashed one
	// is stroked along it.
	e.decoration(s, lines, dx+f.x, f.w, baseline+sh, exact+shift(f.style, s), ink[:n], f.level&1 != 0, l.left >= 0, l.right >= 0, dx+l.x, l.w)
}

// inkText is a word whose glyphs a decoration skips, drawn from x with
// the spaces ctx.
type inkText struct {
	text []byte
	x    float32
	ctx  uint8
}

// decoration draws the lines of the decorations of style s that are in
// lines, each in its decorating box's color, style and thickness, for a
// run from x of width w, of text in direction rtl on baseline, rounded
// from exact, as Blink's TextDecorationInfo places them and
// DecorationLinePainter paints them. As Chrome skips ink, underline and
// overline leave gaps where the glyphs of ink cross them. contL
// and contR say the run's line goes on past its left or right end, into a
// neighbor of the same text fragment; a dotted or dashed line is stroked
// once along that whole fragment, from fx fw wide.
func (e *engine) decoration(s *style.Style, lines uint8, x, w, baseline, exact float32, ink []inkText, rtl bool, contL, contR bool, fx, fw float32) {
	// Chrome draws a solid line for each text fragment as an antialiased
	// rectangle, which Skia fills with its ends in 256ths of a pixel. A
	// pixel two runs of a fragment share is the left one's.
	// Blink's text fragment is as wide as its text, ceiled to 64ths.
	l, r := fdot8(x), fdot8(x+w)
	if !contR {
		r = fdot8(fx + float32(math.Ceil(float64(fw)*64))/64)
	}
	x0, x1 := l>>8, (r+255)>>8
	if contL && l&0xff != 0 {
		x0++
	}
	// A line one pixel high is filled as one scanline, its ends' coverage
	// scaled by 255/256.
	cover := func(c, th int32) int32 {
		left, right := !contL && c == l>>8 && l&0xff != 0, !contR && c == r>>8
		a := int32(255)
		switch {
		case !contL && !contR && l>>8 == (r-1)>>8:
			if th == 1 {
				return 255 * (r - l) >> 8
			}
			return r - l - 1
		case left:
			a = 256 - l&0xff
		case right:
			a = r & 0xff
		default:
			return 255
		}
		if th == 1 {
			a = 255 * a >> 8
		}
		return a
	}
	snapY := func(y float32) int32 { return int32(math.Floor(float64(y + 0.5))) }
	asc, _, _ := e.vmetrics(s)
	// Blink's text painter rounds the text's top, from which it puts
	// line-through and overline.
	top := float32(math.Floor(float64(exact - asc + 0.5)))
	for k, d := range style.Decorations(e.mem, s.Decos) {
		if d.Lines&lines == 0 {
			continue
		}
		c0 := e.list.Cmds.Len()
		// The thickness and the underline come from the decorating box:
		// its font and its baseline.
		box := *s
		box.Size = d.Size
		t := e.decoThickness(&d, &box)
		th := int32(max(1, math.Floor(float64(t))))
		boxAsc, _, _ := e.vmetrics(&box)
		shift := d.Shift
		if e.central {
			shift += e.lift(&box)
		}
		fill := func(from, to, y int32) {
			for c := from; c < to; {
				if a := cover(c, th); a < 255 {
					if a > 0 {
						ref := e.frame.Alloc(uint32(th), 16)
						m := e.mem.Slice(ref, uint32(th))
						for i := range m {
							m[i] = byte(a)
						}
						e.list.add(CmdMask, c, y, 1, th, d.Color, ref)
					}
					c++
					continue
				}
				end := c + 1
				for end < to && cover(end, th) == 255 {
					end++
				}
				e.list.add(CmdRect, c, y, end-c, th, d.Color, 0)
				c = end
			}
		}
		line := func(y, double, wavy float32, skip bool) {
			var gaps [][2]int32
			if skip && len(ink) > 0 {
				// Glyphs are cut by the line's unsnapped bounds less half a
				// pixel above and below.
				top, bot := y, y+t
				switch d.Style {
				case style.DecoDouble:
					top, bot = min(top, y+double), max(bot, y+double+t)
				case style.DecoWavy:
					_, _, wt, wh := wave(t)
					top, bot = y+wavy+wt, y+wavy+wt+wh
				case style.DecoDotted, style.DecoDashed:
					r := float32(math.Round(float64(t)))
					mid := float32(math.Floor(float64(y + max(t/2, 0.5))))
					top, bot = mid-r/2, mid+r/2
				}
				e.inkGaps.Truncate(0)
				for _, k := range ink {
					gaps = e.inkGapsOf(k.text, s, k.x, baseline, rtl, k.ctx, top+0.5, bot-0.5, t)
				}
			}
			if d.Style == style.DecoDotted || d.Style == style.DecoDashed {
				e.decoStroke(d.Style, d.Color, t, y, fx, fw, x0, x1, gaps)
				return
			}
			if d.Style == style.DecoWavy {
				e.decoWave(d.Color, t, y+wavy, fx, fw, x0, x1, gaps)
				return
			}
			solid := func(y int32) {
				from := x0
				for _, g := range gaps {
					if g[0] > from {
						fill(from, min(g[0], x1), y)
					}
					from = max(from, g[1])
					if from >= x1 {
						return
					}
				}
				if from < x1 {
					fill(from, x1, y)
				}
			}
			solid(snapY(y))
			if d.Style == style.DecoDouble {
				solid(snapY(y + double))
			}
		}
		if d.Lines&lines&style.DecoUnderline != 0 {
			gap := max(1, float32(math.Ceil(float64(t/2))))
			if d.Underline != 0 {
				off := d.Offset
				if d.Underline == style.UnderlinePct {
					off *= d.Size / 100
				}
				gap = float32(math.Round(float64(off)))
			}
			line(exact+shift-s.Shift+gap, t+1, t+1, true)
		}
		if d.Lines&lines&style.DecoStrike != 0 {
			line(top+2*boxAsc/3-t/2, float32(math.Floor(float64(t+1))), 0, false)
		}
		if d.Lines&lines&style.DecoOverline != 0 {
			line(top-float32(math.Floor(float64(t))), -(t + 1), -(t + 1), true)
		}
		e.decoInked(s, k, d.Color, c0)
	}
}

// firstLineDecos is the decoration list of a box on the first line of a
// block whose list is decos, block the block's and line its ::first-line
// style's: the first line's, then those the box adds inside the block.
func (e *engine) firstLineDecos(decos, block, line pagemem.Ref) pagemem.Ref {
	if decos == block {
		return line
	}
	own, outer := style.Decorations(e.mem, decos), style.Decorations(e.mem, block)
	if len(outer) > len(own) {
		return decos
	}
	for i := range outer {
		if own[i] != outer[i] {
			return decos
		}
	}
	own = own[len(outer):]
	fl := style.Decorations(e.mem, line)
	n := uint32(len(fl) + len(own))
	size := 4 + n*uint32(unsafe.Sizeof(style.Decoration{}))
	ref := e.frame.Alloc(size, 4)
	e.mem.SetU32(ref, n)
	list := unsafe.Slice((*style.Decoration)(e.mem.Ptr(ref+4)), n)
	copy(list, fl)
	copy(list[len(fl):], own)
	return ref
}

// decoThickness is the thickness of decoration d, whose decorating box
// has style box, as Blink resolves it: auto is a tenth of the font size,
// from-font the font's own, a length is rounded; at least 1px.
func (e *engine) decoThickness(d *style.Decoration, box *style.Style) float32 {
	t := box.Size / 10
	switch {
	case d.Thickness == style.DecoFromFont:
		if f := e.fc.Face(e.face(box)); f.UnderlineThickness > 0 {
			t = f.UnderlineThickness * fontPx(box.Size) / f.UnitsPerEm
		}
	case d.Thickness >= 0:
		t = float32(math.Round(float64(d.Thickness)))
	}
	return max(1, t)
}

// decoStroke paints a dotted or dashed decoration line t thick at y along
// the fragment from fx fw wide as Blink's DrawLineAsStroke strokes it, in
// the columns [x0, x1) less the ink gaps.
func (e *engine) decoStroke(ds uint8, color uint32, t, y, fx, fw float32, x0, x1 int32, gaps [][2]int32) {
	if x1 <= x0 {
		return
	}
	midY := float32(math.Floor(float64(y + max(t/2, 0.5))))
	// Blink's text fragment is as wide as its text, ceiled to 64ths.
	fw = float32(math.Ceil(float64(fw)*64)) / 64
	sx, ex := float32(int32(fx)), float32(int32(fx+fw))
	it := float32(math.Round(float64(t)))
	if int32(it)%2 != 0 {
		midY += 0.5
	}
	bs := style.BorderDotted
	if ds == style.DecoDashed {
		bs = style.BorderDashed
	}
	intervals, ok := dashIntervals(bs, it, ex-sx, false)
	lc := scan.ButtCap
	if bs == style.BorderDotted && it > 3 {
		sx, ex = sx+it/2, ex-it/2
		lc = scan.RoundCap
	}
	if !ok {
		lc = scan.ButtCap
	}
	oy := int32(math.Floor(float64(midY-t/2))) - 1
	h := int32(math.Ceil(float64(midY+t/2))) + 1 - oy
	w := x1 - x0
	rs := e.rast()
	src := &rs.center
	src.Reset()
	src.MoveTo(sx, midY)
	src.LineTo(ex, midY)
	fill := false
	if ok {
		cull := scan.Rect{Left: float32(x0) - 1 - t, Top: float32(oy) - 1, Right: float32(x1) + 1 + t, Bottom: float32(oy+h) + 1}
		var did bool
		if did, fill = rs.dasher.Dash(&rs.dashed, src, intervals[:], 0, t, 4, lc, scan.MiterJoin, &cull, 1); did {
			src = &rs.dashed
		}
	}
	size := uint32(w * h)
	ref := e.frame.Alloc(size, 16)
	m := e.mem.Slice(ref, size)
	out := &rs.strokeOut
	out.Reset()
	// Skia draws equal whole dashes and gaps of a butt-capped line as
	// rectangles, all but a cut last one, which it fills as a path.
	on := intervals[0]
	rects := fill && on == intervals[1] && on == float32(int32(on))
	whole := func(p []scan.Point) bool { return max(p[0].X, p[2].X)-min(p[0].X, p[2].X) >= on }
	if fill {
		if rects {
			p := src.Points
			for k := 0; k+3 < len(p); k += 4 {
				if whole(p[k:]) {
					continue
				}
				out.MoveTo(p[k].X, p[k].Y)
				for _, q := range p[k+1 : k+4] {
					out.LineTo(q.X, q.Y)
				}
				out.Close()
			}
		} else {
			out.Verbs = append(out.Verbs, src.Verbs...)
			out.Weights = append(out.Weights, src.Weights...)
			out.Points = append(out.Points, src.Points...)
		}
	} else {
		rs.stroker.Stroke(out, src, t, 4, lc, scan.MiterJoin, 1)
	}
	if len(out.Points) > 0 {
		e.fillDevice(out, scan.NonZero, m, w, h, x0, oy)
	}
	for p := src.Points; rects && len(p) >= 4; p = p[4:] {
		if whole(p) {
			antiFillRect(m, w, x0, oy, min(p[0].X, p[2].X), min(p[0].Y, p[2].Y), max(p[0].X, p[2].X), max(p[0].Y, p[2].Y))
		}
	}
	for _, g := range gaps {
		for c := max(g[0], x0); c < min(g[1], x1); c++ {
			for r := range h {
				m[r*w+c-x0] = 0
			}
		}
	}
	e.list.add(CmdMask, x0, oy, w, h, color, ref)
}

// wave is Blink's wave for a wavy line t thick: its wavelength w, the
// distance c of its control points from its middle, and the top and
// height of its tile, the whole pixels its stroke covers about the line's
// y, from which the wave's middle is half a pixel down.
func wave(t float32) (w, c, top, h float32) {
	w = 1 + 2*float32(math.Round(float64(2*t+0.5)))
	c = 0.5 + float32(math.Round(float64(float32(3*t)+0.5)))
	// A cubic with control points c above and below its ends reaches
	// c/(2*sqrt(3)) from them.
	a := float64(c)/(2*math.Sqrt(3)) + float64(t)/2
	top = float32(math.Floor(0.5 - a))
	return w, c, top, float32(math.Ceil(0.5+a)) - top
}

// decoWave draws a wavy line t thick from y over columns x0 to x1 of a
// text fragment from fx, fw wide, but in its ink gaps. Chrome strokes
// three waves of the line into a tile a wavelength wide and fills the
// fragment's rectangle with it repeated across, blended as its raster
// pipeline blends.
func (e *engine) decoWave(color uint32, t, y, fx, fw float32, x0, x1 int32, gaps [][2]int32) {
	if x1 <= x0 {
		return
	}
	wl, c, wt, wh := wave(t)
	tw, th := int32(wl), int32(wh)
	rs := e.rast()
	src := &rs.center
	src.Reset()
	src.MoveTo(-wl, 0.5-wt)
	for k := range 3 {
		x := -wl + float32(float32(k)*wl)
		src.CubicTo(x+wl/2, 0.5-wt+c, x+wl/2, 0.5-wt-c, x+wl, 0.5-wt)
	}
	n := uint32(tw * th)
	tile := e.mem.Slice(e.frame.Alloc(n, 16), n)
	clear(tile)
	if hair, _ := Hairline(t, [4]float32{1, 0, 0, 1}); hair {
		// Skia draws a stroke a pixel wide as a hairline.
		over := e.mem.Slice(e.frame.Alloc(n, 16), n)
		clear(over)
		if rs.fill.Hair(src, scan.ButtCap, 255, tile, over, int(tw), int(th), int(tw), 0, 0, tw, th) {
			for i, b := range over {
				a := uint32(tile[i])
				tile[i] = byte(a + uint32(b) - (a*uint32(b)+127)/255)
			}
		}
	} else {
		out := &rs.strokeOut
		out.Reset()
		rs.stroker.Stroke(out, src, t, 4, scan.ButtCap, scan.MiterJoin, 1)
		e.fillDevice(out, scan.NonZero, tile, tw, th, 0, 0)
	}
	oy := y + wt
	fw = float32(math.Ceil(float64(fw)*64)) / 64
	y0 := int32(math.Floor(float64(oy)))
	h := int32(math.Ceil(float64(oy+wh))) - y0
	w := x1 - x0
	ref := e.frame.Alloc(uint32(w*h), 16)
	m := e.mem.Slice(ref, uint32(w*h))
	clear(m)
	// The tile is sampled at the nearest pixel, and the rectangle's edges
	// cover theirs in 256ths.
	edge := func(p, lo, hi int32) int32 { return max(0, min((p+1)<<8, hi)-max(p<<8, lo)) }
	l, r := fdot8(fx), fdot8(fx+fw)
	top, bot := fdot8(oy), fdot8(oy+wh)
	for row := range h {
		j := int32(math.Floor(float64(y0+row) + 0.5 - float64(oy)))
		if j < 0 || j >= th {
			continue
		}
		cy := edge(y0+row, top, bot)
		for col := x0; col < x1; col++ {
			i := int32(math.Floor(float64(col) + 0.5 - float64(fx)))
			c := min(255, edge(col, l, r)*cy>>8)
			m[row*w+col-x0] = byte((int32(tile[j*tw+(i%tw+tw)%tw])*c + 255) >> 8)
		}
	}
	for _, g := range gaps {
		for col := max(g[0], x0); col < min(g[1], x1); col++ {
			for row := range h {
				m[row*w+col-x0] = 0
			}
		}
	}
	e.list.add(CmdMaskPipe, x0, y0, w, h, color, ref)
}

// fdot8 is v in Skia's 24.8 fixed point, from 16.16 rounded, kept where
// 16.16 holds it.
func fdot8(v float32) int32 {
	return (int32(min(max(v, -30000), 30000)*65536) + 0x80) >> 8
}

// glyphYs is the lowest and highest point, control points too, of glyph
// g's outline in face, in font units.
type glyphYs struct {
	face   int32
	g      uint16
	set    bool
	lo, hi float32
}

// glyphHeight is the lowest and highest point of glyph g's outline in
// face fi, f, in font units: no curve of it leaves that band.
func (e *engine) glyphHeight(fi int32, f *font.Font, g uint16) (lo, hi float32) {
	c := &e.inkYs[(uint32(g)*31+uint32(fi))%uint32(len(e.inkYs))]
	if c.set && c.face == fi && c.g == g {
		return c.lo, c.hi
	}
	o := &e.inkOut
	o.Segs.Truncate(0)
	f.Outline(g, o)
	lo, hi = float32(math.Inf(1)), float32(math.Inf(-1))
	for _, sg := range o.Segs.Slice() {
		lo, hi = min(lo, sg.P0.Y, sg.P1.Y), max(hi, sg.P0.Y, sg.P1.Y)
		if sg.Quad || sg.Cubic {
			lo, hi = min(lo, sg.C.Y), max(hi, sg.C.Y)
		}
		if sg.Cubic {
			lo, hi = min(lo, sg.C2.Y), max(hi, sg.C2.Y)
		}
	}
	*c = glyphYs{fi, g, true, lo, hi}
	return lo, hi
}

// inkGapsOf adds to inkGaps where the glyphs of text, drawn from x on
// baseline, cross the band from top to bot, and is them all in whole
// pixels sorted from the left: Blink takes each glyph's outline within
// the band, widens it by the line's thickness t, at most 13, and clips it
// out of the line with an aliased clip, on the nearest pixel edges.
func (e *engine) inkGapsOf(text []byte, s *style.Style, x, baseline float32, rtl bool, ctx uint8, top, bot, t float32) [][2]int32 {
	if e.inkGaps.Cap() == 0 {
		e.inkGaps = pagemem.NewVec[[2]int32](e.scratch, 16)
		e.inkOut = font.NewOutliner(e.scratch)
	}
	dil := float64(min(t, 13))
	gs := e.shapeText(text, s, rtl, ctx)
	pen := x
	for k := range gs {
		gl := &gs[k]
		if rtl {
			gl = &gs[len(gs)-1-k]
		}
		ox, oy := pen+gl.x, baseline-gl.y
		pen += gl.adv
		f := e.fc.Face(int(gl.face))
		size, _ := gl.drawSize(s.Size)
		sc := size / f.UnitsPerEm
		if ylo, yhi := e.glyphHeight(gl.face, f, gl.g); oy-mul(yhi, sc) > bot+1 || oy-mul(ylo, sc) < top-1 {
			continue
		}
		o := &e.inkOut
		o.Segs.Truncate(0)
		f.Outline(gl.g, o)
		lo, hi := float32(math.Inf(1)), float32(math.Inf(-1))
		add := func(p font.Point) {
			lo, hi = min(lo, p.X), max(hi, p.X)
		}
		at := func(p font.Point) font.Point {
			return font.Point{X: ox + mul(p.X, sc), Y: oy - mul(p.Y, sc)}
		}
		for _, sg := range o.Segs.Slice() {
			p0, p1 := at(sg.P0), at(sg.P1)
			for _, p := range [2]font.Point{p0, p1} {
				if p.Y >= top && p.Y <= bot {
					add(p)
				}
			}
			if !sg.Quad {
				for _, yb := range [2]float32{top, bot} {
					if (p0.Y-yb)*(p1.Y-yb) < 0 {
						add(font.Point{X: p0.X + (p1.X-p0.X)*(yb-p0.Y)/(p1.Y-p0.Y)})
					}
				}
				continue
			}
			c := at(sg.C)
			for _, yb := range [2]float32{top, bot} {
				a, b, cc := float64(p0.Y-2*c.Y+p1.Y), float64(2*(c.Y-p0.Y)), float64(p0.Y-yb)
				var ts [2]float64
				n := 0
				if math.Abs(a) < 1e-9 {
					if b != 0 {
						ts[0], n = -cc/b, 1
					}
				} else if d := float64(b*b) - float64(4*a*cc); d >= 0 {
					r := math.Sqrt(d)
					ts[0], ts[1], n = (-b-r)/(2*a), (-b+r)/(2*a), 2
				}
				for _, t := range ts[:n] {
					if t >= 0 && t <= 1 {
						u := 1 - t
						add(font.Point{X: float32(mul64(u*u, float64(p0.X)) + mul64(2*u*t, float64(c.X)) + mul64(t*t, float64(p1.X)))})
					}
				}
			}
		}
		if lo <= hi {
			e.inkGaps.Push([2]int32{int32(math.Floor(float64(lo) - dil + 0.5)), int32(math.Floor(float64(hi) + dil + 0.5))})
		}
	}
	gaps := e.inkGaps.Slice()
	slices.SortFunc(gaps, func(a, b [2]int32) int { return cmp.Compare(a[0], b[0]) })
	return gaps
}

// text emits glyph commands for text with its pen starting at (x, baseline),
// over its shadows.
func (e *engine) text(text []byte, s *style.Style, x, baseline float32) float32 {
	return e.textDir(text, s, x, baseline, false, 0)
}

// textDir is text, right to left if rtl, shaped in context ctx.
func (e *engine) textDir(text []byte, s *style.Style, x, baseline float32, rtl bool, ctx uint8) float32 {
	if rtl {
		text = e.mirrored(text)
	}
	if s.TextShadow != 0 && !e.noShadow {
		sh := style.Shadows(e.mem, s.TextShadow)
		for i := len(sh) - 1; i >= 0; i-- {
			e.textShadow(text, s, x, baseline, rtl, ctx, &sh[i])
		}
	}
	e.textKeys(s)
	c0 := e.list.Cmds.Len()
	end := e.glyphRun(text, s, x, baseline, s.Color, 0, rtl, ctx)
	e.inked(s, c0)
	e.fillKeys = [4]uintptr{}
	return end
}

// textShadow draws shadow sh of text, already mirrored if rtl, its pen
// starting at (x, baseline).
func (e *engine) textShadow(text []byte, s *style.Style, x, baseline float32, rtl bool, ctx uint8, sh *style.Shadow) {
	if sh.Color>>24 == 0 {
		return
	}
	dx, dy := min(max(sh.X, -farAway), farAway), min(max(sh.Y, -farAway), farAway)
	e.inShadow = true
	e.glyphRun(text, s, x+dx, baseline+dy, sh.Color, int(min(sh.Blur, font.MaxBlur)*4+0.5), rtl, ctx)
	e.inShadow = false
}

// shadowRun is the fragments [from, to) of a line, those of them that are
// words and spaces of one text in one style and direction, which Chrome
// paints as one text fragment, its shadows before its text.
type shadowRun struct {
	from, to int
	style    pagemem.Ref
	level    uint8
	start    int32 // the text's first item
}

func (r *shadowRun) has(e *engine, frags []frag, i int) bool {
	f := &frags[i]
	return r.from <= i && i < r.to && f.style == r.style && f.level == r.level && e.textStart(f.src) == r.start
}

// textStart is the first item of the text that item src, a word or
// space, is of.
func (e *engine) textStart(src int32) int32 {
	for ; src > 0; src-- {
		if it := e.items.At(int(src)); it.first || it.kind != itemWord && it.kind != itemSpace {
			break
		}
	}
	return src
}

// wordShadows draws, under the text of the line's fragments placed from
// dx on baseline, the text shadows of the run of frags[i], but for its
// words that are selected, and returns the run.
func (e *engine) wordShadows(frags []frag, i int, dx, baseline float32, inSel, docIn bool) shadowRun {
	f := &frags[i]
	r := shadowRun{from: i, to: i + 1, style: f.style, level: f.level, start: e.textStart(f.src)}
	// A line places a space after the word that follows it, so a space
	// of another text does not end the run; a word does.
	for n := i + 1; n < len(frags) && (frags[n].kind == itemWord || frags[n].kind == itemSpace) && frags[n].level == r.level; n++ {
		if r.to = n + 1; !r.has(e, frags, n) {
			r.to = n
			if frags[n].kind == itemWord {
				break
			}
		}
	}
	s := e.style(f.style)
	sh := style.Shadows(e.mem, s.TextShadow)
	for k := len(sh) - 1; k >= 0; k-- {
		for m := r.from; m < r.to; m++ {
			// Chrome draws a right-to-left text's glyphs from the left too.
			n := m
			if r.level&1 != 0 {
				n = r.from + r.to - 1 - m
			}
			f := &frags[n]
			if f.kind != itemWord || !r.has(e, frags, n) {
				continue
			}
			if _, _, ok := e.fragSel(f, inSel); ok {
				continue
			}
			if _, _, whole, _, ok := e.fragDocSel(f, docIn); whole || ok {
				continue
			}
			t := e.bytes(f.text, f.n)
			rtl := f.level&1 != 0
			if rtl {
				t = e.mirrored(t)
			}
			e.textShadow(t, s, dx+f.x, baseline, rtl, f.ctx, &sh[k])
		}
	}
	return r
}

// face is the primary font cache face of text in style s, whose metrics
// it takes: as Blink's, the first face of the family list that draws a
// space, of those whose fonts are loaded. As Blink does, it loads the font
// of the first face that draws a space if none of its family is loaded,
// which it takes if that is done at once.
func (e *engine) face(s *style.Style) int {
	ws, load := e.webFaces(s), true
	for i := 0; i < len(ws); i++ {
		for _, f := range ws[i] {
			if !covers(f.Ranges, ' ') {
				continue
			}
			if !f.Pending {
				return int(f.Face)
			}
			if load {
				load = false
				e.res.Fonts.Load(f)
				ws = e.webFaces(s)
				i--
				break
			}
		}
	}
	return builtinFace(s)
}

// webFaces are the faces of the web font families of style s's family
// list, in order.
func (e *engine) webFaces(s *style.Style) (faces [3][]WebFace) {
	if e.res == nil {
		return faces
	}
	italic := s.Face&font.Italic != 0
	p := &s.X(e.mem).Paint
	vs := style.FontVariations(e.mem, p.Variations)
	for i, f := range [3]uint8{s.Face >> style.FamilyShift, s.MoreFaces[0], s.MoreFaces[1]} {
		if f != 0 && int(f) <= e.res.Fonts.Len() {
			faces[i] = e.res.Fonts.Faces(int(f)-1, s.Weight, italic, p.Stretch, vs, s.Size)
		}
	}
	return faces
}

// wordBox fills the Word of the box just added for word or space f of
// text node m, on a line reaching from top to bottom px below its top.
// breakBox gives the <br> that ends a line a box as Chrome gives it its
// client rect, empty, at the line's end, its font's ascent above the
// exact baseline and descent below, and a word for the caret, which
// stands on the rounded one.
func (e *engine) breakBox(l *liner, frags []frag, dx, baseline, exact, top, h float32, shift func(pagemem.Ref, *style.Style) float32) {
	n := *e.textOf.At(int(l.brk - 1))
	if n == 0 || !e.doc.IsHTML(n, dom.TagBr) {
		return
	}
	sr := e.items.At(int(l.brk - 1)).style
	s := e.style(sr)
	x := dx
	for i := range frags {
		if k := frags[i].kind; k != itemOpen && k != itemClose && k != itemAbs && k != itemFloat {
			x = max(x, dx+frags[i].x+frags[i].w)
		}
	}
	// Blink's text items end on LayoutUnits, their widths rounded up.
	x = float32(math.Ceil(float64(x)*64) / 64)
	asc, desc, _ := e.vmetrics(s)
	sh := shift(sr, s)
	y := exact + sh - asc
	e.addBox(s, x, y, 0, asc+desc, n, false)
	*e.list.Words.At(e.list.Words.Len() - 1) = Word{Style: sr, Line: e.lines, Top: top - y, Bottom: top + h - y, Kind: WordBreak}
	if d := e.docSel; d != nil && d.Caret == n {
		e.docCaret = docCaret{x: x + 0.5, y: baseline + sh - asc, h: asc + desc, style: sr, rank: 2}
	}
}

// atomPlaced gives the box of atomic inline f, laid out and moved dy px
// down from its place on its line, which reaches from top to h px below
// it, the Word of that line, and has the caret of the document's
// selection go before it or after it, as Blink draws it: as high as the
// line, its left edge at the box's, or its right edge at the box's; an
// empty editing root draws the caret in it itself.
func (e *engine) atomPlaced(f *frag, top, h, dy float32) {
	cmds := e.list.Cmds.Slice()
	for c := int(f.n); c < int(f.c1) && c < len(cmds); c++ {
		if cmds[c].Kind != CmdBox || cmds[c].Mask != f.text {
			continue
		}
		g := e.list.Box(&cmds[c])
		if e.hits {
			y := g[1] - dy
			*e.list.Words.At(int(cmds[c].Color >> 2)) = Word{N: 1, Style: f.style, Line: e.lines, Top: top - y, Bottom: top + h - y, Kind: WordAtom}
		}
		if d := e.docSel; d != nil && d.Caret == dom.Ref(f.text) && !e.editingRoot(d.Caret) {
			x := g[0]
			if d.CaretAt > 0 {
				x += g[2] - 1
			}
			e.docCaret = docCaret{x: x + 0.5, y: top, h: h, style: f.style, rank: 2}
		}
		return
	}
}

func (e *engine) wordBox(f *frag, m dom.Ref, top, bottom float32) {
	ref, n := f.text, f.n
	if f.kind == itemSpace {
		it := e.items.At(int(f.src))
		ref, n = it.text, it.n
		if src := *e.collapsedOf.At(int(f.src)); ref == 0 {
			ref, n = pagemem.Ref(src[0]), src[1]
		}
	}
	data, k := e.doc.DataRef(m)
	off := int32(-1)
	if ref != 0 && ref >= data && ref+pagemem.Ref(n) <= data+pagemem.Ref(k) {
		off = int32(ref - data)
	}
	kind := WordText
	if f.kind == itemSpace {
		kind = WordSpace
	}
	*e.list.Words.At(e.list.Words.Len() - 1) = Word{Off: off, N: n, Style: f.style, Line: e.lines, Top: top, Bottom: bottom,
		Ctx: f.ctx, Level: f.level, Kind: kind}
}
