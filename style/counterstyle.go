package style

import (
	"strconv"
	"unicode/utf8"
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// ListCustom+i is the counter style in slot i of the page's table (see
// Ext.Counters): an @counter-style rule, or a predefined style that has no
// value of its own above.
const ListCustom ListStyle = 16

const maxCounterStyles = 256 - int(ListCustom)

// MarkerList is the placeholder byte that, followed by a ListStyle, stands
// in a ::marker's content for counter(list-item), the item's number,
// which layout knows.
const MarkerList = 0xff

type counterSys uint8

const (
	sysCyclic counterSys = iota + 1
	sysNumeric
	sysAlphabetic
	sysSymbolic
	sysAdditive
	sysFixed
)

type cstr struct {
	ref pagemem.Ref
	n   uint32
}

type csym struct {
	weight int32
	s      cstr
}

// counterRec is a compiled counter style, in page memory. ranges holds
// nrange inclusive [2]int32 bounds; none means the system's own range.
type counterRec struct {
	system   counterSys
	fallback ListStyle
	_        [2]byte
	first    int32
	nsym     uint32
	sym      pagemem.Ref
	prefix   cstr
	suffix   cstr
	negPre   cstr
	negSuf   cstr
	padSym   cstr
	pad      int32
	nrange   uint32
	ranges   pagemem.Ref
}

// counterName is a compiled style's name, in page memory.
type counterName struct {
	ref  pagemem.Ref
	n    uint32
	kind uint8
}

// Kinds of compiled styles: the author's, the predefined, and those a
// string or symbols() makes, named by a key of their symbols.
const (
	kindAuthor = iota
	kindUA
	kindAnonymous
)

// counterStyles compiles the counter styles a page names, on first use,
// into a table in page memory.
type counterStyles struct {
	mem        *pagemem.Memory
	arena      *pagemem.Arena
	ua, author *css.Sheet
	tab        pagemem.Ref // maxCounterStyles record refs
	names      pagemem.Vec[counterName]
}

func (cs *counterStyles) init(a, scratch *pagemem.Arena, ua, author *css.Sheet) {
	*cs = counterStyles{mem: a.Memory(), arena: a, ua: ua, author: author,
		tab: a.Alloc(uint32(maxCounterStyles)*4, 4), names: pagemem.NewVec[counterName](scratch, 0)}
}

// uaCounterStyles are the predefined counter styles, as Chrome defines
// them; those with a ListStyle value of their own are formatted by code,
// and named here for extends.
const uaCounterStyles = `
@counter-style decimal { system: numeric; symbols: '0' '1' '2' '3' '4' '5' '6' '7' '8' '9' }
@counter-style decimal-leading-zero { system: extends decimal; pad: 2 '0' }
@counter-style arabic-indic { system: numeric; symbols: '\660' '\661' '\662' '\663' '\664' '\665' '\666' '\667' '\668' '\669'; }
@counter-style bengali { system: numeric; symbols: '\9E6' '\9E7' '\9E8' '\9E9' '\9EA' '\9EB' '\9EC' '\9ED' '\9EE' '\9EF'; }
@counter-style cambodian { system: numeric; symbols: '\17E0' '\17E1' '\17E2' '\17E3' '\17E4' '\17E5' '\17E6' '\17E7' '\17E8' '\17E9'; }
@counter-style khmer { system: numeric; symbols: '\17E0' '\17E1' '\17E2' '\17E3' '\17E4' '\17E5' '\17E6' '\17E7' '\17E8' '\17E9'; }
@counter-style devanagari { system: numeric; symbols: '\966' '\967' '\968' '\969' '\96A' '\96B' '\96C' '\96D' '\96E' '\96F'; }
@counter-style gujarati { system: numeric; symbols: '\AE6' '\AE7' '\AE8' '\AE9' '\AEA' '\AEB' '\AEC' '\AED' '\AEE' '\AEF'; }
@counter-style gurmukhi { system: numeric; symbols: '\A66' '\A67' '\A68' '\A69' '\A6A' '\A6B' '\A6C' '\A6D' '\A6E' '\A6F'; }
@counter-style kannada { system: numeric; symbols: '\CE6' '\CE7' '\CE8' '\CE9' '\CEA' '\CEB' '\CEC' '\CED' '\CEE' '\CEF'; }
@counter-style lao { system: numeric; symbols: '\ED0' '\ED1' '\ED2' '\ED3' '\ED4' '\ED5' '\ED6' '\ED7' '\ED8' '\ED9'; }
@counter-style malayalam { system: numeric; symbols: '\D66' '\D67' '\D68' '\D69' '\D6A' '\D6B' '\D6C' '\D6D' '\D6E' '\D6F'; }
@counter-style mongolian { system: numeric; symbols: '\1810' '\1811' '\1812' '\1813' '\1814' '\1815' '\1816' '\1817' '\1818' '\1819'; }
@counter-style myanmar { system: numeric; symbols: '\1040' '\1041' '\1042' '\1043' '\1044' '\1045' '\1046' '\1047' '\1048' '\1049'; }
@counter-style oriya { system: numeric; symbols: '\B66' '\B67' '\B68' '\B69' '\B6A' '\B6B' '\B6C' '\B6D' '\B6E' '\B6F'; }
@counter-style persian { system: numeric; symbols: '\6F0' '\6F1' '\6F2' '\6F3' '\6F4' '\6F5' '\6F6' '\6F7' '\6F8' '\6F9'; }
@counter-style tamil { system: numeric; symbols: '\BE6' '\BE7' '\BE8' '\BE9' '\BEA' '\BEB' '\BEC' '\BED' '\BEE' '\BEF'; }
@counter-style telugu { system: numeric; symbols: '\C66' '\C67' '\C68' '\C69' '\C6A' '\C6B' '\C6C' '\C6D' '\C6E' '\C6F'; }
@counter-style thai { system: numeric; symbols: '\E50' '\E51' '\E52' '\E53' '\E54' '\E55' '\E56' '\E57' '\E58' '\E59'; }
@counter-style tibetan { system: numeric; symbols: '\F20' '\F21' '\F22' '\F23' '\F24' '\F25' '\F26' '\F27' '\F28' '\F29'; }
@counter-style cjk-decimal { system: numeric; range: 0 infinite; symbols: '\3007' '\4E00' '\4E8C' '\4E09' '\56DB' '\4E94' '\516D' '\4E03' '\516B' '\4E5D'; suffix: '\3001' }
@counter-style armenian { system: additive; range: 1 9999; additive-symbols: 9000 '\554', 8000 '\553', 7000 '\552', 6000 '\551', 5000 '\550', 4000 '\54F', 3000 '\54E', 2000 '\54D', 1000 '\54C', 900 '\54B', 800 '\54A', 700 '\549', 600 '\548', 500 '\547', 400 '\546', 300 '\545', 200 '\544', 100 '\543', 90 '\542', 80 '\541', 70 '\540', 60 '\53F', 50 '\53E', 40 '\53D', 30 '\53C', 20 '\53B', 10 '\53A', 9 '\539', 8 '\538', 7 '\537', 6 '\536', 5 '\535', 4 '\534', 3 '\533', 2 '\532', 1 '\531' }
@counter-style upper-armenian { system: additive; range: 1 9999; additive-symbols: 9000 '\554', 8000 '\553', 7000 '\552', 6000 '\551', 5000 '\550', 4000 '\54F', 3000 '\54E', 2000 '\54D', 1000 '\54C', 900 '\54B', 800 '\54A', 700 '\549', 600 '\548', 500 '\547', 400 '\546', 300 '\545', 200 '\544', 100 '\543', 90 '\542', 80 '\541', 70 '\540', 60 '\53F', 50 '\53E', 40 '\53D', 30 '\53C', 20 '\53B', 10 '\53A', 9 '\539', 8 '\538', 7 '\537', 6 '\536', 5 '\535', 4 '\534', 3 '\533', 2 '\532', 1 '\531' }
@counter-style lower-armenian { system: additive; range: 1 9999; additive-symbols: 9000 '\584', 8000 '\583', 7000 '\582', 6000 '\581', 5000 '\580', 4000 '\57F', 3000 '\57E', 2000 '\57D', 1000 '\57C', 900 '\57B', 800 '\57A', 700 '\579', 600 '\578', 500 '\577', 400 '\576', 300 '\575', 200 '\574', 100 '\573', 90 '\572', 80 '\571', 70 '\570', 60 '\56F', 50 '\56E', 40 '\56D', 30 '\56C', 20 '\56B', 10 '\56A', 9 '\569', 8 '\568', 7 '\567', 6 '\566', 5 '\565', 4 '\564', 3 '\563', 2 '\562', 1 '\561' }
@counter-style georgian { system: additive; range: 1 19999; additive-symbols: 10000 '\10F5', 9000 '\10F0', 8000 '\10EF', 7000 '\10F4', 6000 '\10EE', 5000 '\10ED', 4000 '\10EC', 3000 '\10EB', 2000 '\10EA', 1000 '\10E9', 900 '\10E8', 800 '\10E7', 700 '\10E6', 600 '\10E5', 500 '\10E4', 400 '\10F3', 300 '\10E2', 200 '\10E1', 100 '\10E0', 90 '\10DF', 80 '\10DE', 70 '\10DD', 60 '\10F2', 50 '\10DC', 40 '\10DB', 30 '\10DA', 20 '\10D9', 10 '\10D8', 9 '\10D7', 8 '\10F1', 7 '\10D6', 6 '\10D5', 5 '\10D4', 4 '\10D3', 3 '\10D2', 2 '\10D1', 1 '\10D0' }
@counter-style hebrew { system: additive; range: 1 10999; additive-symbols: 10000 '\5D9\5F3', 9000 '\5D8\5F3', 8000 '\5D7\5F3', 7000 '\5D6\5F3', 6000 '\5D5\5F3', 5000 '\5D4\5F3', 4000 '\5D3\5F3', 3000 '\5D2\5F3', 2000 '\5D1\5F3', 1000 '\5D0\5F3', 400 '\5EA', 300 '\5E9', 200 '\5E8', 100 '\5E7', 90 '\5E6', 80 '\5E4', 70 '\5E2', 60 '\5E1', 50 '\5E0', 40 '\5DE', 30 '\5DC', 20 '\5DB', 19 '\5D9\5D8', 18 '\5D9\5D7', 17 '\5D9\5D6', 16 '\5D8\5D6', 15 '\5D8\5D5', 10 '\5D9', 9 '\5D8', 8 '\5D7', 7 '\5D6', 6 '\5D5', 5 '\5D4', 4 '\5D3', 3 '\5D2', 2 '\5D1', 1 '\5D0' }
@counter-style lower-roman { system: additive; range: 1 3999; additive-symbols: 1000 m, 900 cm, 500 d, 400 cd, 100 c, 90 xc, 50 l, 40 xl, 10 x, 9 ix, 5 v, 4 iv, 1 i }
@counter-style upper-roman { system: additive; range: 1 3999; additive-symbols: 1000 M, 900 CM, 500 D, 400 CD, 100 C, 90 XC, 50 L, 40 XL, 10 X, 9 IX, 5 V, 4 IV, 1 I }
@counter-style lower-alpha { system: alphabetic; symbols: a b c d e f g h i j k l m n o p q r s t u v w x y z }
@counter-style lower-latin { system: alphabetic; symbols: a b c d e f g h i j k l m n o p q r s t u v w x y z }
@counter-style upper-alpha { system: alphabetic; symbols: A B C D E F G H I J K L M N O P Q R S T U V W X Y Z }
@counter-style upper-latin { system: alphabetic; symbols: A B C D E F G H I J K L M N O P Q R S T U V W X Y Z }
@counter-style lower-greek { system: alphabetic; symbols: '\3B1' '\3B2' '\3B3' '\3B4' '\3B5' '\3B6' '\3B7' '\3B8' '\3B9' '\3BA' '\3BB' '\3BC' '\3BD' '\3BE' '\3BF' '\3C0' '\3C1' '\3C3' '\3C4' '\3C5' '\3C6' '\3C7' '\3C8' '\3C9' }
@counter-style hiragana { system: alphabetic; symbols: '\3042' '\3044' '\3046' '\3048' '\304A' '\304B' '\304D' '\304F' '\3051' '\3053' '\3055' '\3057' '\3059' '\305B' '\305D' '\305F' '\3061' '\3064' '\3066' '\3068' '\306A' '\306B' '\306C' '\306D' '\306E' '\306F' '\3072' '\3075' '\3078' '\307B' '\307E' '\307F' '\3080' '\3081' '\3082' '\3084' '\3086' '\3088' '\3089' '\308A' '\308B' '\308C' '\308D' '\308F' '\3090' '\3091' '\3092' '\3093'; suffix: '\3001' }
@counter-style hiragana-iroha { system: alphabetic; symbols: '\3044' '\308D' '\306F' '\306B' '\307B' '\3078' '\3068' '\3061' '\308A' '\306C' '\308B' '\3092' '\308F' '\304B' '\3088' '\305F' '\308C' '\305D' '\3064' '\306D' '\306A' '\3089' '\3080' '\3046' '\3090' '\306E' '\304A' '\304F' '\3084' '\307E' '\3051' '\3075' '\3053' '\3048' '\3066' '\3042' '\3055' '\304D' '\3086' '\3081' '\307F' '\3057' '\3091' '\3072' '\3082' '\305B' '\3059'; suffix: '\3001' }
@counter-style katakana { system: alphabetic; symbols: '\30A2' '\30A4' '\30A6' '\30A8' '\30AA' '\30AB' '\30AD' '\30AF' '\30B1' '\30B3' '\30B5' '\30B7' '\30B9' '\30BB' '\30BD' '\30BF' '\30C1' '\30C4' '\30C6' '\30C8' '\30CA' '\30CB' '\30CC' '\30CD' '\30CE' '\30CF' '\30D2' '\30D5' '\30D8' '\30DB' '\30DE' '\30DF' '\30E0' '\30E1' '\30E2' '\30E4' '\30E6' '\30E8' '\30E9' '\30EA' '\30EB' '\30EC' '\30ED' '\30EF' '\30F0' '\30F1' '\30F2' '\30F3'; suffix: '\3001' }
@counter-style katakana-iroha { system: alphabetic; symbols: '\30A4' '\30ED' '\30CF' '\30CB' '\30DB' '\30D8' '\30C8' '\30C1' '\30EA' '\30CC' '\30EB' '\30F2' '\30EF' '\30AB' '\30E8' '\30BF' '\30EC' '\30BD' '\30C4' '\30CD' '\30CA' '\30E9' '\30E0' '\30A6' '\30F0' '\30CE' '\30AA' '\30AF' '\30E4' '\30DE' '\30B1' '\30D5' '\30B3' '\30A8' '\30C6' '\30A2' '\30B5' '\30AD' '\30E6' '\30E1' '\30DF' '\30B7' '\30F1' '\30D2' '\30E2' '\30BB' '\30B9'; suffix: '\3001' }
@counter-style cjk-earthly-branch { system: alphabetic; symbols: '\5B50' '\4E11' '\5BC5' '\536F' '\8FB0' '\5DF3' '\5348' '\672A' '\7533' '\9149' '\620C' '\4EA5'; suffix: '\3001' }
@counter-style cjk-heavenly-stem { system: alphabetic; symbols: '\7532' '\4E59' '\4E19' '\4E01' '\620A' '\5DF1' '\5E9A' '\8F9B' '\58EC' '\7678'; suffix: '\3001' }
@counter-style disc { system: cyclic; symbols: '\2022'; suffix: ' ' }
@counter-style circle { system: cyclic; symbols: '\25E6'; suffix: ' ' }
@counter-style square { system: cyclic; symbols: '\25AA'; suffix: ' ' }
@counter-style disclosure-open { system: cyclic; symbols: '\25BE'; suffix: ' ' }
@counter-style disclosure-closed { system: cyclic; symbols: '\25B8'; suffix: ' ' }
`

var listStyles = map[string]ListStyle{
	"none": ListNone, "disc": ListDisc, "circle": ListCircle, "square": ListSquare,
	"decimal": ListDecimal, "lower-alpha": ListLowerAlpha,
	"lower-latin": ListLowerAlpha, "upper-alpha": ListUpperAlpha, "upper-latin": ListUpperAlpha,
	"lower-roman": ListLowerRoman, "upper-roman": ListUpperRoman,
	"disclosure-closed": ListDisclosureClosed, "disclosure-open": ListDisclosureOpen,
}

// fixedStyle reports whether name is a style @counter-style can't
// redefine.
func fixedStyle(name []byte) bool {
	for _, w := range [...]string{"decimal", "disc", "square", "circle", "disclosure-open", "disclosure-closed"} {
		if equalFold(name, w) {
			return true
		}
	}
	return false
}

// named is the list style called name: the author's @counter-style of
// that name, a predefined style, or else decimal. A nil cs only checks.
func (cs *counterStyles) named(name []byte) ListStyle {
	if cs != nil && !fixedStyle(name) {
		if l, ok := cs.find(name, kindAuthor); ok {
			return l
		}
		if cs.author != nil {
			if d := cs.def(cs.author, name); d != nil {
				return cs.compile(cs.author, d, name, kindAuthor)
			}
		}
	}
	var lb [24]byte
	if len(name) <= len(lb) {
		if l, ok := listStyles[string(lowerBytes(lb[:], name))]; ok {
			return l
		}
	}
	if cs == nil {
		return ListDecimal
	}
	if l, ok := cs.find(name, kindUA); ok {
		return l
	}
	if d := cs.def(cs.ua, name); d != nil {
		return cs.compile(cs.ua, d, name, kindUA)
	}
	return ListDecimal
}

func (cs *counterStyles) find(name []byte, kind uint8) (ListStyle, bool) {
	for i := range cs.names.Len() {
		e := cs.names.At(i)
		if e.kind != kind {
			continue
		}
		got := cs.mem.Slice(e.ref, e.n)
		if kind == kindUA && equalFoldBytes(got, name) || kind != kindUA && string(got) == string(name) {
			return ListCustom + ListStyle(i), true
		}
	}
	return 0, false
}

// def is the last valid @counter-style rule of sheet sh named name (the
// UA's match it in any case).
func (cs *counterStyles) def(sh *css.Sheet, name []byte) *css.CounterStyle {
	for i := sh.Counters.Len() - 1; i >= 0; i-- {
		d := sh.Counters.At(i)
		t := sh.Tokens(d.Name)
		got := css.Text(sh.Mem, &t[0])
		if (sh == cs.ua && equalFoldBytes(got, name) || string(got) == string(name)) && cs.valid(sh, d) {
			return d
		}
	}
	return nil
}

// system reads a system descriptor: its system, fixed's first value, or
// for extends the name of the style extended.
func system(sh *css.Sheet, v css.Value) (sys counterSys, first int32, ext []byte, ok bool) {
	if v.N == 0 {
		return sysSymbolic, 0, nil, true
	}
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	w, ok := r.ident()
	if !ok {
		return 0, 0, nil, false
	}
	switch {
	case equalFold(w, "cyclic"):
		sys = sysCyclic
	case equalFold(w, "numeric"):
		sys = sysNumeric
	case equalFold(w, "alphabetic"):
		sys = sysAlphabetic
	case equalFold(w, "symbolic"):
		sys = sysSymbolic
	case equalFold(w, "additive"):
		sys = sysAdditive
	case equalFold(w, "fixed"):
		sys, first = sysFixed, 1
		if t := r.peek(); t != nil && t.Kind == css.Number && t.Flag&css.FlagInteger != 0 {
			first = clampInt(t.Num)
			r.i++
		}
	case equalFold(w, "extends"):
		if ext, ok = r.ident(); !ok || equalFold(ext, "none") {
			return 0, 0, nil, false
		}
	default:
		return 0, 0, nil, false
	}
	return sys, first, ext, r.done()
}

func clampInt(f float64) int32 { return int32(max(-1<<31, min(f, 1<<31-1))) }

// symbol reads a <symbol>: a string or an identifier. Images aren't drawn.
func symbol(r *reader) ([]byte, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.String && t.Kind != css.Ident {
		return nil, false
	}
	r.i++
	return r.text(t), true
}

// valid reports whether rule d's descriptors parse and suit its system.
func (cs *counterStyles) valid(sh *css.Sheet, d *css.CounterStyle) bool {
	sys, _, ext, ok := system(sh, d.System)
	if !ok {
		return false
	}
	nsym := 0
	if d.Symbols.N != 0 {
		r := reader{mem: sh.Mem, t: sh.Tokens(d.Symbols)}
		for !r.done() {
			if _, ok := symbol(&r); !ok {
				return false
			}
			nsym++
		}
	}
	nadd := 0
	if d.Additive.N != 0 {
		r := reader{mem: sh.Mem, t: sh.Tokens(d.Additive)}
		last := int32(-1)
		for {
			w, _, ok := additive(&r)
			if !ok || last >= 0 && w >= last {
				return false
			}
			last = w
			nadd++
			if r.done() {
				break
			}
			if !r.comma() {
				return false
			}
		}
	}
	switch {
	case ext != nil:
		if d.Symbols.N != 0 || d.Additive.N != 0 {
			return false
		}
	case sys == sysAdditive:
		if nadd == 0 {
			return false
		}
	case sys == sysAlphabetic || sys == sysNumeric:
		if nsym < 2 {
			return false
		}
	default:
		if nsym < 1 {
			return false
		}
	}
	if d.Negative.N != 0 {
		r := reader{mem: sh.Mem, t: sh.Tokens(d.Negative)}
		if _, ok := symbol(&r); !ok {
			return false
		}
		if !r.done() {
			if _, ok := symbol(&r); !ok || !r.done() {
				return false
			}
		}
	}
	for _, v := range [...]css.Value{d.Prefix, d.Suffix} {
		if v.N != 0 {
			r := reader{mem: sh.Mem, t: sh.Tokens(v)}
			if _, ok := symbol(&r); !ok || !r.done() {
				return false
			}
		}
	}
	if d.Pad.N != 0 {
		r := reader{mem: sh.Mem, t: sh.Tokens(d.Pad)}
		if _, _, ok := additive(&r); !ok || !r.done() {
			return false
		}
	}
	if d.Fallback.N != 0 {
		r := reader{mem: sh.Mem, t: sh.Tokens(d.Fallback)}
		if _, ok := r.ident(); !ok || !r.done() {
			return false
		}
	}
	if d.Range.N != 0 {
		var buf [0][2]int32
		if _, ok := ranges(sh, d.Range, buf[:]); !ok {
			return false
		}
	}
	return true
}

// additive reads <integer [0,∞]> && <symbol>.
func additive(r *reader) (int32, []byte, bool) {
	var w int32 = -1
	var s []byte
	got := false
	for range 2 {
		t := r.peek()
		if t == nil {
			break
		}
		if t.Kind == css.Number && w < 0 {
			if t.Flag&css.FlagInteger == 0 || t.Num < 0 {
				return 0, nil, false
			}
			w = clampInt(t.Num)
			r.i++
			continue
		}
		if got {
			break
		}
		var ok bool
		if s, ok = symbol(r); !ok {
			break
		}
		got = true
	}
	return w, s, w >= 0 && got
}

// ranges reads a range descriptor into out, as far as it holds, and
// returns the number of ranges; auto is none.
func ranges(sh *css.Sheet, v css.Value, out [][2]int32) (int, bool) {
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	if r.keyword("auto") {
		return 0, r.done()
	}
	n := 0
	for {
		var lim [2]int32
		for k := range 2 {
			t := r.peek()
			switch {
			case t == nil:
				return 0, false
			case t.Kind == css.Ident && equalFold(r.text(t), "infinite"):
				lim[k] = -1 << 31
				if k == 1 {
					lim[k] = 1<<31 - 1
				}
			case t.Kind == css.Number && t.Flag&css.FlagInteger != 0:
				lim[k] = clampInt(t.Num)
			default:
				return 0, false
			}
			r.i++
		}
		if lim[0] > lim[1] {
			return 0, false
		}
		if n < len(out) {
			out[n] = lim
		}
		n++
		if r.done() {
			return n, true
		}
		if !r.comma() {
			return 0, false
		}
	}
}

// compile adds the style rule d of sheet sh defines to the table.
func (cs *counterStyles) compile(sh *css.Sheet, d *css.CounterStyle, name []byte, kind uint8) ListStyle {
	i, ref := cs.slot(name, kind)
	if ref == 0 {
		return ListDecimal
	}

	// The chain of rules extends follows, to the one with the system. A
	// missing style is decimal, and the styles in a loop extend decimal.
	var chain [8]struct {
		sh *css.Sheet
		d  *css.CounterStyle
	}
	n := 0
	sys, first := counterSys(0), int32(0)
	decimal := cs.def(cs.ua, []byte("decimal"))
	for cur, csh := d, sh; ; {
		for k := range n {
			if chain[k].d == cur {
				n, cur, csh = k+1, decimal, cs.ua
				break
			}
		}
		if n == len(chain) {
			n, cur, csh = len(chain)-1, decimal, cs.ua
		}
		chain[n].sh, chain[n].d = csh, cur
		n++
		s, f, ext, _ := system(csh, cur.System)
		if ext == nil {
			sys, first = s, f
			break
		}
		next, nsh := cs.extended(ext)
		if next == nil {
			next, nsh = decimal, cs.ua
		}
		cur, csh = next, nsh
	}
	desc := func(get func(*css.CounterStyle) css.Value) (*css.Sheet, css.Value) {
		for k := range n {
			if v := get(chain[k].d); v.N != 0 {
				return chain[k].sh, v
			}
		}
		return nil, css.Value{}
	}
	str := func(b []byte) cstr { return cstr{ref: cs.arena.Bytes(b), n: uint32(len(b))} }
	rec := counterRec{system: sys, first: first, fallback: ListDecimal}
	rec.suffix = str([]byte(". "))
	rec.negPre = str([]byte("-"))
	base := chain[n-1]
	v := base.d.Symbols
	if sys == sysAdditive {
		v = base.d.Additive
	}
	r := reader{mem: base.sh.Mem, t: base.sh.Tokens(v)}
	for !r.done() {
		if sys == sysAdditive {
			additive(&r)
			r.comma()
		} else {
			symbol(&r)
		}
		rec.nsym++
	}
	rec.sym = cs.arena.Alloc(rec.nsym*uint32(unsafe.Sizeof(csym{})), 4)
	syms := unsafe.Slice((*csym)(cs.mem.Ptr(rec.sym)), rec.nsym)
	r.i = 0
	for i := range syms {
		if sys == sysAdditive {
			w, s, _ := additive(&r)
			r.comma()
			syms[i] = csym{weight: w, s: str(s)}
		} else {
			s, _ := symbol(&r)
			syms[i] = csym{s: str(s)}
		}
	}
	if dsh, v := desc(func(d *css.CounterStyle) css.Value { return d.Negative }); v.N != 0 {
		r := reader{mem: dsh.Mem, t: dsh.Tokens(v)}
		s, _ := symbol(&r)
		rec.negPre = str(s)
		if s, ok := symbol(&r); ok {
			rec.negSuf = str(s)
		}
	}
	if dsh, v := desc(func(d *css.CounterStyle) css.Value { return d.Prefix }); v.N != 0 {
		r := reader{mem: dsh.Mem, t: dsh.Tokens(v)}
		s, _ := symbol(&r)
		rec.prefix = str(s)
	}
	if dsh, v := desc(func(d *css.CounterStyle) css.Value { return d.Suffix }); v.N != 0 {
		r := reader{mem: dsh.Mem, t: dsh.Tokens(v)}
		s, _ := symbol(&r)
		rec.suffix = str(s)
	}
	if dsh, v := desc(func(d *css.CounterStyle) css.Value { return d.Pad }); v.N != 0 {
		r := reader{mem: dsh.Mem, t: dsh.Tokens(v)}
		w, s, _ := additive(&r)
		rec.pad, rec.padSym = w, str(s)
	}
	if dsh, v := desc(func(d *css.CounterStyle) css.Value { return d.Range }); v.N != 0 {
		var buf [16][2]int32
		k, _ := ranges(dsh, v, buf[:])
		k = min(k, len(buf))
		if k > 0 {
			rec.ranges = cs.arena.Alloc(uint32(k)*8, 4)
			copy(unsafe.Slice((*[2]int32)(cs.mem.Ptr(rec.ranges)), k), buf[:k])
			rec.nrange = uint32(k)
		}
	}
	*(*counterRec)(cs.mem.Ptr(ref)) = rec
	if dsh, v := desc(func(d *css.CounterStyle) css.Value { return d.Fallback }); v.N != 0 {
		r := reader{mem: dsh.Mem, t: dsh.Tokens(v)}
		w, _ := r.ident()
		fb := cs.named(w)
		(*counterRec)(cs.mem.Ptr(ref)).fallback = fb
	}
	return ListCustom + ListStyle(i)
}

// slot takes the next slot of the table for a style named name, and
// returns it and its record; 0 if the table is full.
func (cs *counterStyles) slot(name []byte, kind uint8) (int, pagemem.Ref) {
	i := cs.names.Len()
	if i >= maxCounterStyles {
		return i, 0
	}
	cs.names.Push(counterName{ref: cs.arena.Bytes(name), n: uint32(len(name)), kind: kind})
	ref := cs.arena.Alloc(uint32(unsafe.Sizeof(counterRec{})), 4)
	(*[maxCounterStyles]pagemem.Ref)(cs.mem.Ptr(cs.tab))[i] = ref
	return i, ref
}

// anonymous is the style of a list-style-type string, the one token of
// r: the string, without prefix or suffix. A nil cs only checks.
func (cs *counterStyles) anonymous(r reader) (ListStyle, bool) {
	t := r.peek()
	s := r.text(t)
	if cs == nil || cs.tab == 0 {
		return ListDecimal, true
	}
	var buf [counterLimit]byte
	s = appendCap(buf[:0], s)
	if l, ok := cs.find(s, kindAnonymous); ok {
		return l, true
	}
	i, ref := cs.slot(s, kindAnonymous)
	if ref == 0 {
		return ListDecimal, true
	}
	rec := counterRec{system: sysCyclic, fallback: ListDecimal, nsym: 1}
	rec.sym = cs.arena.Alloc(uint32(unsafe.Sizeof(csym{})), 4)
	*(*csym)(cs.mem.Ptr(rec.sym)) = csym{s: cstr{ref: cs.arena.Bytes(s), n: uint32(len(s))}}
	*(*counterRec)(cs.mem.Ptr(ref)) = rec
	return ListCustom + ListStyle(i), true
}

// extended is the rule a style extending name takes its system from.
func (cs *counterStyles) extended(name []byte) (*css.CounterStyle, *css.Sheet) {
	if cs.author != nil && !fixedStyle(name) {
		if d := cs.def(cs.author, name); d != nil {
			return d, cs.author
		}
	}
	if d := cs.def(cs.ua, name); d != nil {
		return d, cs.ua
	}
	return nil, nil
}

// counterLimit bounds the text of one counter.
const counterLimit = 120

func appendCap(b, s []byte) []byte {
	n := min(len(s), cap(b)-len(b))
	for n < len(s) && n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return append(b, s[:n]...)
}

func record(m *pagemem.Memory, tab pagemem.Ref, l ListStyle) *counterRec {
	if tab == 0 || l < ListCustom {
		return nil
	}
	r := (*[maxCounterStyles]pagemem.Ref)(m.Ptr(tab))[l-ListCustom]
	if r == 0 {
		return nil
	}
	return (*counterRec)(m.Ptr(r))
}

func (c *counterRec) str(m *pagemem.Memory, s cstr) []byte {
	if s.n == 0 {
		return nil
	}
	return m.Slice(s.ref, s.n)
}

func (c *counterRec) symAt(m *pagemem.Memory, i int) *csym {
	return (*csym)(m.Ptr(c.sym + pagemem.Ref(i)*pagemem.Ref(unsafe.Sizeof(csym{}))))
}

// CounterText appends counter value v in list style l, as counter()
// writes it, to b, within b's capacity. tab is the page's counter style
// table (Ext.Counters of the document's style).
func CounterText(m *pagemem.Memory, tab pagemem.Ref, l ListStyle, v int, b []byte) []byte {
	return counterText(m, tab, l, v, b, 0)
}

func counterText(m *pagemem.Memory, tab pagemem.Ref, l ListStyle, v int, b []byte, depth int) []byte {
	switch l {
	case ListNone:
		return b
	case ListDisc:
		return appendCap(b, []byte("•"))
	case ListCircle:
		return appendCap(b, []byte("◦"))
	case ListSquare:
		return appendCap(b, []byte("▪"))
	case ListDisclosureOpen:
		return appendCap(b, []byte("▾"))
	case ListDisclosureClosed:
		return appendCap(b, []byte("▸"))
	case ListLowerAlpha, ListUpperAlpha:
		if v >= 1 {
			a := byte('a')
			if l == ListUpperAlpha {
				a = 'A'
			}
			var tmp [16]byte
			i := len(tmp)
			for ; v > 0 && i > 0; v = (v - 1) / 26 {
				i--
				tmp[i] = a + byte((v-1)%26)
			}
			return appendCap(b, tmp[i:])
		}
	case ListLowerRoman, ListUpperRoman:
		if v >= 1 && v <= 3999 {
			var tmp [16]byte
			t := tmp[:0]
			for _, rn := range romans {
				for v >= rn.v {
					t = append(t, rn.s...)
					v -= rn.v
				}
			}
			if l == ListUpperRoman {
				for i := range t {
					t[i] -= 'a' - 'A'
				}
			}
			return appendCap(b, t)
		}
	}
	c := record(m, tab, l)
	if c == nil || depth > 8 {
		var tmp [12]byte
		return appendCap(b, strconv.AppendInt(tmp[:0], int64(v), 10))
	}
	if !c.inRange(m, v) {
		return counterText(m, tab, c.fallback, v, b, depth+1)
	}
	neg := v < 0 && c.system != sysCyclic && c.system != sysFixed
	av := v
	if neg {
		av = -v
	}
	var tmp [counterLimit]byte
	rep, ok := c.initial(m, av, tmp[:0])
	if !ok {
		return counterText(m, tab, c.fallback, v, b, depth+1)
	}
	n := utf8.RuneCount(rep)
	if neg {
		n += utf8.RuneCount(c.str(m, c.negPre)) + utf8.RuneCount(c.str(m, c.negSuf))
		b = appendCap(b, c.str(m, c.negPre))
	}
	for k := n; k < int(c.pad) && c.padSym.n > 0 && len(b) < cap(b); k++ {
		b = appendCap(b, c.str(m, c.padSym))
	}
	b = appendCap(b, rep)
	if neg {
		b = appendCap(b, c.str(m, c.negSuf))
	}
	return b
}

func (c *counterRec) inRange(m *pagemem.Memory, v int) bool {
	if c.nrange == 0 {
		switch c.system {
		case sysAlphabetic, sysSymbolic:
			return v >= 1
		case sysAdditive:
			return v >= 0
		}
		return true
	}
	rs := unsafe.Slice((*[2]int32)(m.Ptr(c.ranges)), c.nrange)
	for _, r := range rs {
		if v >= int(r[0]) && v <= int(r[1]) {
			return true
		}
	}
	return false
}

// initial is the representation of v by c's system alone, if it has one.
func (c *counterRec) initial(m *pagemem.Memory, v int, b []byte) ([]byte, bool) {
	n := int(c.nsym)
	sym := func(i int) []byte { return c.str(m, c.symAt(m, i).s) }
	switch c.system {
	case sysCyclic:
		i := (v - 1) % n
		if i < 0 {
			i += n
		}
		return appendCap(b, sym(i)), true
	case sysFixed:
		if v < int(c.first) || v-int(c.first) >= n {
			return b, false
		}
		return appendCap(b, sym(v-int(c.first))), true
	case sysSymbolic:
		if v < 1 {
			return b, false
		}
		s := sym((v - 1) % n)
		reps := (v-1)/n + 1
		if reps*max(len(s), 1) > counterLimit {
			return b, false
		}
		for range reps {
			b = appendCap(b, s)
		}
		return b, true
	case sysAlphabetic, sysNumeric:
		if c.system == sysAlphabetic && v < 1 {
			return b, false
		}
		var digits [64]int
		k := len(digits)
		if v == 0 {
			k--
			digits[k] = 0
		}
		for v > 0 && k > 0 {
			k--
			if c.system == sysAlphabetic {
				v--
			}
			digits[k] = v % n
			v /= n
		}
		for _, d := range digits[k:] {
			b = appendCap(b, sym(d))
		}
		return b, true
	case sysAdditive:
		if v == 0 {
			for i := range n {
				if s := c.symAt(m, i); s.weight == 0 {
					return appendCap(b, c.str(m, s.s)), true
				}
			}
			return b, false
		}
		for i := 0; i < n && v > 0; i++ {
			s := c.symAt(m, i)
			if s.weight == 0 {
				continue
			}
			reps := v / int(s.weight)
			if reps*max(int(s.s.n), 1) > counterLimit {
				return b, false
			}
			for range reps {
				b = appendCap(b, c.str(m, s.s))
			}
			v -= reps * int(s.weight)
		}
		return b, v == 0
	}
	return b, false
}

// MarkerText appends the marker of a list item numbered v in list style
// l to b: its prefix, the counter and its suffix.
func MarkerText(m *pagemem.Memory, tab pagemem.Ref, l ListStyle, v int, b []byte) []byte {
	c := record(m, tab, l)
	if c == nil {
		b = CounterText(m, tab, l, v, b)
		switch l {
		case ListNone:
		case ListDisc, ListCircle, ListSquare, ListDisclosureOpen, ListDisclosureClosed:
			b = appendCap(b, []byte(" "))
		default:
			b = appendCap(b, []byte(". "))
		}
		return b
	}
	b = appendCap(b, c.str(m, c.prefix))
	b = CounterText(m, tab, l, v, b)
	return appendCap(b, c.str(m, c.suffix))
}

var romans = [...]struct {
	v int
	s string
}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"},
	{10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}}
