package style

import (
	"iter"
	"unicode"
	"unicode/utf8"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// FontUnits is a face's ex, ch, cap and ic units, as fractions of an em
// (ic 0 without an ideograph), its ascent, descent and line gap in em
// units of Em, and, if it has a MATH table, its scales down for scripts and
// their scripts.
type FontUnits struct {
	Ex, Ch, Cap, Ic              float32
	Asc, Desc, Gap, Em           float32
	Math                         bool
	ScriptDown, ScriptScriptDown float32
}

// Family is a web font family: its name, lower case, and the units of its
// regular face.
type Family struct {
	Name []byte
	FontUnits
	// StoodIn is set once a length is resolved in the units of the
	// generic family standing in for the family's, its font not loaded.
	StoodIn bool
}

// FontFace is an @font-face rule's descriptors. Ranges are the first and
// last of each range of characters it draws, nil for all.
type FontFace struct {
	Family             []byte
	WeightLo, WeightHi uint16
	// WeightAuto is set where the weight descriptor is auto, its initial
	// value: the weights are those the font has, else normal.
	WeightAuto bool
	Italic     bool
	// StretchLo and StretchHi are the widths of the stretch descriptor,
	// percent. StretchAuto is set where it is auto, its initial value: the
	// face is matched as normal width and drawn at any width its font has.
	StretchLo, StretchHi float32
	StretchAuto          bool
	Ranges               []rune
}

// ReadFontFace reads rule f of sheet sh, or reports that its family or
// another descriptor is invalid.
func ReadFontFace(sh *css.Sheet, f *css.FontFace) (FontFace, bool) {
	ff := FontFace{WeightLo: 400, WeightHi: 400, WeightAuto: true, StretchLo: 100, StretchHi: 100, StretchAuto: true}
	r := reader{mem: sh.Mem, t: sh.Tokens(f.Family)}
	t := r.peek()
	switch {
	case t == nil:
		return ff, false
	case t.Kind == css.String:
		ff.Family = r.text(t)
		r.i++
	case t.Kind == css.Ident:
		for {
			t := r.peek()
			if t == nil || t.Kind != css.Ident {
				break
			}
			if ff.Family != nil {
				ff.Family = append(ff.Family, ' ')
			}
			ff.Family = append(ff.Family, r.text(t)...)
			r.i++
		}
	}
	if len(ff.Family) == 0 || !r.done() {
		return ff, false
	}
	if r = (reader{mem: sh.Mem, t: sh.Tokens(f.Weight)}); f.Weight.N != 0 && r.keyword("auto") {
		if !r.done() {
			return ff, false
		}
	} else if f.Weight.N != 0 {
		ff.WeightAuto = false
		lo, ok := faceWeight(&r)
		if !ok {
			return ff, false
		}
		hi := lo
		if !r.done() {
			if hi, ok = faceWeight(&r); !ok || !r.done() {
				return ff, false
			}
		}
		ff.WeightLo, ff.WeightHi = min(lo, hi), max(lo, hi)
	}
	if f.Style.N != 0 {
		r = reader{mem: sh.Mem, t: sh.Tokens(f.Style)}
		switch {
		case r.keyword("normal"):
		case r.keyword("italic"), r.keyword("oblique"):
			ff.Italic = true
			for !r.done() {
				r.i++
			}
		}
		if !r.done() {
			return ff, false
		}
	}
	if lo, hi, ok := faceStretch(sh, f.Stretch); ok {
		ff.StretchLo, ff.StretchHi, ff.StretchAuto = lo, hi, false
	}
	if f.UnicodeRange.N != 0 {
		if rs, ok := UnicodeRanges(sh.Mem, sh.Tokens(f.UnicodeRange)); ok {
			ff.Ranges = rs
		}
	}
	return ff, true
}

// faceStretch reads a font-stretch descriptor's widths, which it leaves
// out, as invalid declarations are, where it is auto or invalid.
func faceStretch(sh *css.Sheet, v css.Value) (lo, hi float32, ok bool) {
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	if v.N == 0 || r.keyword("auto") {
		return 0, 0, false
	}
	var l lengths
	if lo, ok = fontStretch(&l, &r); !ok {
		return 0, 0, false
	}
	hi = lo
	if !r.done() {
		if hi, ok = fontStretch(&l, &r); !ok || !r.done() {
			return 0, 0, false
		}
	}
	return min(lo, hi), max(lo, hi), true
}

// InRanges reports whether r is in ranges, the first and last character
// of each range of a unicode-range, as UnicodeRanges reads them; nil is
// all.
func InRanges(ranges []rune, r rune) bool {
	if ranges == nil {
		return true
	}
	for i := 0; i+1 < len(ranges); i += 2 {
		if ranges[i] <= r && r <= ranges[i+1] {
			return true
		}
	}
	return false
}

// UnicodeRanges reads a unicode-range value: <urange>s, each the text of
// the tokens it is written in, which CSS splits as numbers, dimensions and
// identifiers. It returns the first and last character of each, or false
// if toks are not one.
func UnicodeRanges(mem *pagemem.Memory, toks []css.Token) ([]rune, bool) {
	var rs []rune
	var buf [32]byte
	i := 0
	for {
		for i < len(toks) && toks[i].Kind == css.Whitespace {
			i++
		}
		if i == len(toks) || toks[i].Kind == css.EOF {
			return rs, rs != nil
		}
		t := &toks[i]
		if t.Kind != css.Ident || !equalFold(css.Text(mem, t), "u") {
			return nil, false
		}
		text := buf[:0]
		for i++; i < len(toks); i++ {
			t := &toks[i]
			switch t.Kind {
			case css.Delim:
				text = utf8.AppendRune(text, rune(t.Ref))
				continue
			case css.Ident, css.Number:
				text = append(text, css.Text(mem, t)...)
				continue
			case css.Dimension:
				if t.NumLen != 0 && t.Ref >= pagemem.Ref(t.NumLen) {
					text = append(text, mem.Slice(t.Ref-pagemem.Ref(t.NumLen), uint32(t.NumLen))...)
					text = append(text, css.Text(mem, t)...)
					continue
				}
				return nil, false
			}
			break
		}
		lo, hi, ok := urange(text)
		if !ok {
			return nil, false
		}
		rs = append(rs, lo, hi)
		for i < len(toks) && toks[i].Kind == css.Whitespace {
			i++
		}
		if i < len(toks) && toks[i].Kind == css.Comma {
			i++
		} else if i < len(toks) && toks[i].Kind != css.EOF {
			return nil, false
		}
	}
}

// urange reads the text of a <urange> after its u: +, up to six hex
// digits, the last of them maybe ?, which stand for any digit, or else -
// and up to six more for the end.
func urange(b []byte) (lo, hi rune, ok bool) {
	if len(b) < 2 || b[0] != '+' {
		return 0, 0, false
	}
	b = b[1:]
	n := 0
	for ; n < len(b) && n < 7; n++ {
		d, ok := hexVal(b[n])
		if !ok {
			break
		}
		lo = lo<<4 | rune(d)
	}
	wild := 0
	for n+wild < len(b) && b[n+wild] == '?' {
		wild++
	}
	if n+wild == 0 || n+wild > 6 {
		return 0, 0, false
	}
	b = b[n+wild:]
	hi = lo
	for range wild {
		lo, hi = lo<<4, hi<<4|0xf
	}
	if len(b) > 0 {
		if wild != 0 || b[0] != '-' || len(b) < 2 || len(b) > 7 {
			return 0, 0, false
		}
		hi = 0
		for _, c := range b[1:] {
			d, ok := hexVal(c)
			if !ok {
				return 0, 0, false
			}
			hi = hi<<4 | rune(d)
		}
	}
	if lo > unicode.MaxRune || hi < lo {
		return 0, 0, false
	}
	return lo, min(hi, unicode.MaxRune), true
}

func faceWeight(r *reader) (uint16, bool) {
	switch {
	case r.keyword("normal"):
		return 400, true
	case r.keyword("bold"):
		return 700, true
	}
	l := lengths{em: 16, rem: 16}
	n, ok := l.number(r)
	if !ok || n < 1 || n > 1000 {
		return 0, false
	}
	return uint16(n + 0.5), true
}

// FontSources is the URLs in f's src, in order, of the fonts in a format
// avrid reads: TrueType or CFF outlines, bare or in WOFF or WOFF2, unless
// format() says otherwise.
func FontSources(sh *css.Sheet, f *css.FontFace) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		r := reader{mem: sh.Mem, t: sh.Tokens(f.Src)}
		for !r.done() {
			var url []byte
			if t := r.peek(); t.Kind == css.URL {
				url = r.text(t)
				r.i++
			} else if name, args, ok := r.function(); ok && equalFold(name, "url") {
				if s := args.peek(); s != nil && s.Kind == css.String {
					url = args.text(s)
				}
			}
			usable := url != nil
			for {
				t := r.peek()
				if t == nil || t.Kind == css.Comma {
					break
				}
				name, args, ok := r.function()
				if !ok {
					r.i++
					continue
				}
				if equalFold(name, "format") {
					usable = usable && readableFormat(&args)
				} else if !equalFold(name, "tech") {
					usable = false
				}
			}
			if usable && !yield(url) {
				return
			}
			r.comma()
		}
	}
}

func readableFormat(r *reader) bool {
	t := r.peek()
	if t == nil || t.Kind != css.String && t.Kind != css.Ident {
		return false
	}
	f := r.text(t)
	return equalFold(f, "truetype") || equalFold(f, "opentype") || equalFold(f, "woff") || equalFold(f, "woff2")
}

// FontSrcValid reports whether f's src parses as CSS Fonts' src
// descriptor does: a list of url()s, each with a format() and tech()s
// after it, or of local()s.
func FontSrcValid(sh *css.Sheet, f *css.FontFace) bool {
	r := reader{mem: sh.Mem, t: sh.Tokens(f.Src)}
	if r.done() {
		return false
	}
	for {
		if t := r.peek(); t != nil && t.Kind == css.URL {
			r.i++
		} else if name, args, ok := r.function(); ok && (equalFold(name, "url") || equalFold(name, "local")) {
			s := args.peek()
			if s == nil || s.Kind != css.String && !equalFold(name, "local") {
				return false
			}
			if equalFold(name, "local") {
				for args.peek() != nil {
					if t := args.peek(); t.Kind != css.String && t.Kind != css.Ident {
						return false
					}
					args.i++
				}
				if r.done() {
					return true
				}
				if !r.comma() {
					return false
				}
				continue
			}
		} else {
			return false
		}
		for {
			t := r.peek()
			if t == nil || t.Kind == css.Comma {
				break
			}
			name, _, ok := r.function()
			if !ok || !equalFold(name, "format") && !equalFold(name, "tech") {
				return false
			}
		}
		if r.done() {
			return true
		}
		if !r.comma() {
			return false
		}
	}
}

// FaceDescriptorValid reports whether v parses as descriptor i of a
// FontFace: font-style, font-weight, font-stretch, unicode-range, then
// those css.FontFaceMore names.
func FaceDescriptorValid(sh *css.Sheet, i int, v css.Value) bool {
	r := reader{mem: sh.Mem, t: sh.Tokens(v)}
	if r.done() {
		return false
	}
	percent := func(normal bool) bool {
		if normal && r.keyword("normal") {
			return r.done()
		}
		t := r.peek()
		if t == nil || t.Kind != css.Percentage || t.Num < 0 {
			return false
		}
		r.i++
		return r.done()
	}
	switch i {
	case 0:
		switch {
		case r.keyword("normal"), r.keyword("italic"):
			return r.done()
		case r.keyword("oblique"):
			for range 2 {
				t := r.peek()
				if t == nil {
					return true
				}
				if t.Kind != css.Dimension {
					return false
				}
				if k, ok := angle(r.text(t)); !ok || t.Num*k < -90 || t.Num*k > 90 {
					return false
				}
				r.i++
			}
			return r.done()
		}
		return false
	case 1:
		if r.keyword("auto") {
			return r.done()
		}
		if _, ok := faceWeight(&r); !ok {
			return false
		}
		if !r.done() {
			if _, ok := faceWeight(&r); !ok {
				return false
			}
		}
		return r.done()
	case 2:
		if r.keyword("auto") {
			return r.done()
		}
		_, _, ok := faceStretch(sh, v)
		return ok
	case 3:
		_, ok := UnicodeRanges(sh.Mem, sh.Tokens(v))
		return ok
	case 4:
		for !r.done() {
			if t := r.peek(); t.Kind != css.Ident && t.Kind != css.Function {
				return false
			}
			r.i++
		}
		return true
	case 5, 6:
		if r.keyword("normal") {
			return r.done()
		}
		for {
			t := r.peek()
			if t == nil || t.Kind != css.String || len(r.text(t)) != 4 {
				return false
			}
			r.i++
			if t := r.peek(); t != nil && t.Kind != css.Comma {
				switch {
				case i == 6 && t.Kind == css.Number:
				case i == 5 && t.Kind == css.Number && t.Flag&css.FlagInteger != 0 && t.Num >= 0:
				case i == 5 && t.Kind == css.Ident && (equalFold(r.text(t), "on") || equalFold(r.text(t), "off")):
				default:
					return false
				}
				r.i++
			} else if i == 6 {
				return false
			}
			if r.done() {
				return true
			}
			if !r.comma() {
				return false
			}
		}
	case 7:
		for _, k := range [...]string{"auto", "block", "swap", "fallback", "optional"} {
			if r.keyword(k) {
				return r.done()
			}
		}
		return false
	case 8, 9, 10:
		return percent(true)
	case 11:
		return percent(false)
	}
	return false
}
