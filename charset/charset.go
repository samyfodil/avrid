// Package charset decodes text in the encodings of the WHATWG Encoding
// Standard to UTF-8.
package charset

//go:generate go run ./internal/gencharset

import (
	_ "embed"
	"sort"
	"unicode/utf8"
)

// Encoding is one of the Encoding Standard's encodings.
type Encoding uint8

//go:embed index.bin
var indexData string

func (e Encoding) String() string { return names[e] }

// Lookup returns the encoding label names, ignoring ASCII case and
// surrounding ASCII whitespace.
func Lookup(label []byte) (Encoding, bool) {
	label = trimSpace(label)
	var buf [24]byte
	if len(label) > len(buf) {
		return 0, false
	}
	l := buf[:len(label)]
	for i, c := range label {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		l[i] = c
	}
	lo, hi := 0, len(labels)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if labels[m].label < string(l) {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(labels) && labels[lo].label == string(l) {
		return labels[lo].enc, true
	}
	return 0, false
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && isSpace(b[0]) {
		b = b[1:]
	}
	for len(b) > 0 && isSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}

func isSpace(c byte) bool { return c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' ' }

// BOM returns the encoding src's byte order mark names and the mark's
// length, 0 if src starts with none.
func BOM(src []byte) (Encoding, int) {
	switch {
	case len(src) >= 3 && src[0] == 0xef && src[1] == 0xbb && src[2] == 0xbf:
		return UTF8, 3
	case len(src) >= 2 && src[0] == 0xfe && src[1] == 0xff:
		return UTF16BE, 2
	case len(src) >= 2 && src[0] == 0xff && src[1] == 0xfe:
		return UTF16LE, 2
	}
	return 0, 0
}

// Unchanged reports whether decoding src from e leaves its bytes as they
// are: UTF-8, which is not checked, or ASCII in an encoding that keeps it.
func Unchanged(e Encoding, src []byte) bool {
	switch e {
	case UTF8:
		return true
	case UTF16BE, UTF16LE, Replacement:
		return false
	}
	for _, c := range src {
		if c >= 0x80 || e == ISO2022JP && (c == 0x0e || c == 0x0f || c == 0x1b) {
			return false
		}
	}
	return true
}

// DecodedLen is the length of src decoded from e.
func DecodedLen(e Encoding, src []byte) int {
	n, _ := decode(nil, e, src, true)
	return n
}

// Decode appends src, decoded from e, to dst: invalid input becomes
// U+FFFD. UTF-8 is copied as it is.
func Decode(dst []byte, e Encoding, src []byte) []byte {
	_, dst = decode(dst, e, src, false)
	return dst
}

func decode(dst []byte, e Encoding, src []byte, count bool) (int, []byte) {
	n := 0
	switch {
	case e == UTF8:
		if count {
			return len(src), dst
		}
		return 0, append(dst, src...)
	case e >= firstSingleByte && e <= lastSingleByte:
		tab := &singleByte[e-firstSingleByte]
		for _, c := range src {
			if c < 0x80 {
				n++
				if !count {
					dst = append(dst, c)
				}
				continue
			}
			r := rune(tab[c-0x80])
			n += utf8.RuneLen(r)
			if !count {
				dst = utf8.AppendRune(dst, r)
			}
		}
		return n, dst
	case e == XUserDefined:
		for _, c := range src {
			r := rune(c)
			if c >= 0x80 {
				r = 0xf780 + rune(c) - 0x80
			}
			n += utf8.RuneLen(r)
			if !count {
				dst = utf8.AppendRune(dst, r)
			}
		}
		return n, dst
	}
	d := decoder{enc: e}
	for i := 0; ; {
		c := -1
		if i < len(src) {
			c = int(src[i])
		}
		r, adv := d.handle(c)
		i += adv
		if r == finished {
			return n, dst
		}
		for ; r >= 0; r, d.extra = d.extra, -1 {
			n += utf8.RuneLen(r)
			if !count {
				dst = utf8.AppendRune(dst, r)
			}
		}
	}
}

// What a handler returns in place of a code point.
const (
	cont     = -1
	finished = -2
	errRune  = utf8.RuneError
)

// decoder is the state of a multi-byte decoder: the handler steps of the
// Encoding Standard, given each byte of the input then -1 at its end.
type decoder struct {
	enc   Encoding
	extra rune // a second code point to output, or -1
	// The bytes read of a sequence: gb18030 first, second and third,
	// Big5, EUC-JP, Shift_JIS, EUC-KR and ISO-2022-JP leading, and UTF-16
	// leading byte; 0 for none, or 0x100 + byte for UTF-16.
	lead, second, third int
	surrogate           int  // UTF-16 leading surrogate, 0 for none
	jis0212             bool // EUC-JP
	state, outState     uint8
	output              bool // ISO-2022-JP
}

// handle runs the handler for byte c, -1 at the end of input, and returns
// its result and how far to move in the input: 1 to consume c, less to
// restore bytes to the input.
func (d *decoder) handle(c int) (r rune, adv int) {
	d.extra = -1
	adv = 1
	if c < 0 {
		adv = 0
	}
	switch d.enc {
	case GBK, GB18030:
		return d.gb18030(c, adv)
	case Big5:
		return d.big5(c, adv)
	case EUCJP:
		return d.eucJP(c, adv)
	case ISO2022JP:
		return d.iso2022JP(c, adv)
	case ShiftJIS:
		return d.shiftJIS(c, adv)
	case EUCKR:
		return d.eucKR(c, adv)
	case UTF16BE, UTF16LE:
		return d.utf16(c, adv)
	case Replacement:
		if c < 0 || d.output {
			return finished, adv
		}
		d.output = true
		return errRune, adv
	}
	return finished, adv
}

func isASCII(c int) bool { return c >= 0 && c < 0x80 }

func in(c, lo, hi int) bool { return c >= lo && c <= hi }

// restore is adv when byte c is put back, if it is an ASCII byte.
func restore(c int) int {
	if isASCII(c) {
		return 0
	}
	return 1
}

func index(off, n, pointer int) rune {
	if pointer < 0 || pointer >= n {
		return 0
	}
	i := 2 * (off + pointer)
	return rune(indexData[i])<<8 | rune(indexData[i+1])
}

func (d *decoder) gb18030(c, adv int) (rune, int) {
	if c < 0 {
		if d.lead == 0 && d.second == 0 && d.third == 0 {
			return finished, adv
		}
		d.lead, d.second, d.third = 0, 0, 0
		return errRune, adv
	}
	if d.third != 0 {
		if !in(c, 0x30, 0x39) {
			d.lead, d.second, d.third = 0, 0, 0
			return errRune, -2
		}
		r := gb18030RangesCodePoint((((d.lead-0x81)*10+d.second-0x30)*126+d.third-0x81)*10 + c - 0x30)
		d.lead, d.second, d.third = 0, 0, 0
		if r < 0 {
			return errRune, adv
		}
		return r, adv
	}
	if d.second != 0 {
		if in(c, 0x81, 0xfe) {
			d.third = c
			return cont, adv
		}
		d.lead, d.second = 0, 0
		return errRune, -1
	}
	if d.lead != 0 {
		if in(c, 0x30, 0x39) {
			d.second = c
			return cont, adv
		}
		lead := d.lead
		d.lead = 0
		offset := 0x41
		if c < 0x7f {
			offset = 0x40
		}
		if in(c, 0x40, 0x7e) || in(c, 0x80, 0xfe) {
			if r := index(gb18030Off, gb18030Len, (lead-0x81)*190+c-offset); r != 0 {
				return r, adv
			}
		}
		return errRune, restore(c)
	}
	switch {
	case isASCII(c):
		return rune(c), adv
	case c == 0x80:
		return 0x20ac, adv
	case in(c, 0x81, 0xfe):
		d.lead = c
		return cont, adv
	}
	return errRune, adv
}

func gb18030RangesCodePoint(p int) rune {
	if p > 39419 && p < 189000 || p > 1237575 {
		return -1
	}
	if p == 7457 {
		return 0xe7c7
	}
	i := sort.Search(len(gb18030Ranges), func(i int) bool { return int(gb18030Ranges[i][0]) > p }) - 1
	return rune(int(gb18030Ranges[i][1]) + p - int(gb18030Ranges[i][0]))
}

func (d *decoder) big5(c, adv int) (rune, int) {
	if c < 0 {
		if d.lead == 0 {
			return finished, adv
		}
		d.lead = 0
		return errRune, adv
	}
	if d.lead != 0 {
		lead := d.lead
		d.lead = 0
		offset := 0x62
		if c < 0x7f {
			offset = 0x40
		}
		if in(c, 0x40, 0x7e) || in(c, 0xa1, 0xfe) {
			p := (lead-0x81)*157 + c - offset
			switch p {
			case 1133, 1135, 1164, 1166:
				r := rune(0xca)
				if p >= 1164 {
					r = 0xea
				}
				d.extra = 0x304
				if p == 1135 || p == 1166 {
					d.extra = 0x30c
				}
				return r, adv
			}
			if r := index(big5Off, big5Len, p); r != 0 {
				if indexData[big5PlaneOff+p/8]>>(p%8)&1 != 0 {
					r += 0x20000
				}
				return r, adv
			}
		}
		return errRune, restore(c)
	}
	switch {
	case isASCII(c):
		return rune(c), adv
	case in(c, 0x81, 0xfe):
		d.lead = c
		return cont, adv
	}
	return errRune, adv
}

func (d *decoder) eucJP(c, adv int) (rune, int) {
	if c < 0 {
		if d.lead == 0 {
			return finished, adv
		}
		d.lead = 0
		return errRune, adv
	}
	switch {
	case d.lead == 0x8e && in(c, 0xa1, 0xdf):
		d.lead = 0
		return rune(0xff61 - 0xa1 + c), adv
	case d.lead == 0x8f && in(c, 0xa1, 0xfe):
		d.jis0212 = true
		d.lead = c
		return cont, adv
	case d.lead != 0:
		lead := d.lead
		d.lead = 0
		var r rune
		if in(lead, 0xa1, 0xfe) && in(c, 0xa1, 0xfe) {
			p := (lead-0xa1)*94 + c - 0xa1
			if d.jis0212 {
				r = index(jis0212Off, jis0212Len, p)
			} else {
				r = index(jis0208Off, jis0208Len, p)
			}
		}
		d.jis0212 = false
		if r != 0 {
			return r, adv
		}
		return errRune, restore(c)
	case isASCII(c):
		return rune(c), adv
	case c == 0x8e || c == 0x8f || in(c, 0xa1, 0xfe):
		d.lead = c
		return cont, adv
	}
	return errRune, adv
}

// ISO-2022-JP decoder states.
const (
	jpASCII uint8 = iota
	jpRoman
	jpKatakana
	jpLead
	jpTrail
	jpEscapeStart
	jpEscape
)

func (d *decoder) iso2022JP(c, adv int) (rune, int) {
	switch d.state {
	case jpASCII, jpRoman, jpKatakana, jpLead:
		switch {
		case c == 0x1b:
			d.state = jpEscapeStart
			return cont, adv
		case c < 0:
			return finished, adv
		}
		r := rune(-1)
		switch d.state {
		case jpASCII:
			if c < 0x80 && c != 0x0e && c != 0x0f {
				r = rune(c)
			}
		case jpRoman:
			switch {
			case c == 0x5c:
				r = 0xa5
			case c == 0x7e:
				r = 0x203e
			case c < 0x80 && c != 0x0e && c != 0x0f:
				r = rune(c)
			}
		case jpKatakana:
			if in(c, 0x21, 0x5f) {
				r = rune(0xff61 - 0x21 + c)
			}
		case jpLead:
			if in(c, 0x21, 0x7e) {
				d.output = false
				d.lead = c
				d.state = jpTrail
				return cont, adv
			}
		}
		d.output = false
		if r < 0 {
			return errRune, adv
		}
		return r, adv
	case jpTrail:
		switch {
		case c == 0x1b:
			d.state = jpEscapeStart
			return errRune, adv
		case in(c, 0x21, 0x7e):
			d.state = jpLead
			if r := index(jis0208Off, jis0208Len, (d.lead-0x21)*94+c-0x21); r != 0 {
				return r, adv
			}
			return errRune, adv
		}
		d.state = jpLead
		return errRune, adv
	case jpEscapeStart:
		if c == 0x24 || c == 0x28 {
			d.lead = c
			d.state = jpEscape
			return cont, adv
		}
		d.output = false
		d.state = d.outState
		return errRune, 0
	}
	lead := d.lead
	d.lead = 0
	state := uint8(0xff)
	switch {
	case lead == 0x28 && c == 0x42:
		state = jpASCII
	case lead == 0x28 && c == 0x4a:
		state = jpRoman
	case lead == 0x28 && c == 0x49:
		state = jpKatakana
	case lead == 0x24 && (c == 0x40 || c == 0x42):
		state = jpLead
	}
	if state != 0xff {
		d.state, d.outState = state, state
		output := d.output
		d.output = true
		if output {
			return errRune, adv
		}
		return cont, adv
	}
	d.output = false
	d.state = d.outState
	return errRune, -1
}

func (d *decoder) shiftJIS(c, adv int) (rune, int) {
	if c < 0 {
		if d.lead == 0 {
			return finished, adv
		}
		d.lead = 0
		return errRune, adv
	}
	if d.lead != 0 {
		lead := d.lead
		d.lead = 0
		offset, leadOffset := 0x41, 0xc1
		if c < 0x7f {
			offset = 0x40
		}
		if lead < 0xa0 {
			leadOffset = 0x81
		}
		if in(c, 0x40, 0x7e) || in(c, 0x80, 0xfc) {
			p := (lead-leadOffset)*188 + c - offset
			if in(p, 8836, 10715) {
				return rune(0xe000 - 8836 + p), adv
			}
			if r := index(jis0208Off, jis0208Len, p); r != 0 {
				return r, adv
			}
		}
		return errRune, restore(c)
	}
	switch {
	case isASCII(c) || c == 0x80:
		return rune(c), adv
	case in(c, 0xa1, 0xdf):
		return rune(0xff61 - 0xa1 + c), adv
	case in(c, 0x81, 0x9f) || in(c, 0xe0, 0xfc):
		d.lead = c
		return cont, adv
	}
	return errRune, adv
}

func (d *decoder) eucKR(c, adv int) (rune, int) {
	if c < 0 {
		if d.lead == 0 {
			return finished, adv
		}
		d.lead = 0
		return errRune, adv
	}
	if d.lead != 0 {
		lead := d.lead
		d.lead = 0
		if in(c, 0x41, 0xfe) {
			if r := index(euckrOff, euckrLen, (lead-0x81)*190+c-0x41); r != 0 {
				return r, adv
			}
		}
		return errRune, restore(c)
	}
	switch {
	case isASCII(c):
		return rune(c), adv
	case in(c, 0x81, 0xfe):
		d.lead = c
		return cont, adv
	}
	return errRune, adv
}

func (d *decoder) utf16(c, adv int) (rune, int) {
	if c < 0 {
		if d.lead == 0 && d.surrogate == 0 {
			return finished, adv
		}
		d.lead, d.surrogate = 0, 0
		return errRune, adv
	}
	if d.lead == 0 {
		d.lead = 0x100 + c
		return cont, adv
	}
	u := (d.lead&0xff)<<8 | c
	if d.enc == UTF16LE {
		u = c<<8 | d.lead&0xff
	}
	d.lead = 0
	if s := d.surrogate; s != 0 {
		d.surrogate = 0
		if in(u, 0xdc00, 0xdfff) {
			return rune(0x10000 + (s-0xd800)<<10 + u - 0xdc00), adv
		}
		return errRune, -1
	}
	switch {
	case in(u, 0xd800, 0xdbff):
		d.surrogate = u
		return cont, adv
	case in(u, 0xdc00, 0xdfff):
		return errRune, adv
	}
	return rune(u), adv
}
