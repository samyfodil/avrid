package pdf

import (
	"slices"
	"strings"
	"unicode/utf16"
)

// A cmap is a CMap (§9.7.5, Adobe Technical Note #5014): an encoding
// CMap's code space and codes to CIDs, or a ToUnicode CMap's codes to
// text.
type cmap struct {
	space    []codeRange
	cids     []cidRange
	uni      []uniRange
	text     []rune // the targets of uni's arrays and multi-character ranges
	vertical bool
	// identity is set for Identity-H and -V, whose two-byte codes are
	// CIDs; utf16 for the Uni…-UCS2 and -UTF16 CMaps, whose codes are
	// UTF-16 (PDFium's CPDF_CMap charset CIDSET_UNICODE).
	identity, utf16 bool
	uniHi, cidHi    []uint32 // see index
}

// A codeRange is the codes of n bytes from lo to hi, bytewise (§9.7.6.2).
type codeRange struct {
	lo, hi [4]byte
	n      int
}

type cidRange struct {
	lo, hi uint32
	n      int
	cid    uint32
}

// A uniRange maps codes lo to hi of n bytes: to dst plus the offset in
// the range, one rune, or to text[at:at+len] for each code in turn
// (array targets) or for the range (a multi-character target).
type uniRange struct {
	lo, hi  uint32
	n       int
	dst     rune
	at, len int32
	array   bool
}

const (
	maxCMapRanges = 1 << 16
	maxCMapDepth  = 4
)

// predefinedCMap is the predefined CMap named name, or nil: Identity-H
// and -V, and the Unicode-coded ones, whose CIDs avrid does not have.
func predefinedCMap(name string) *cmap {
	c := &cmap{vertical: strings.HasSuffix(name, "-V")}
	switch {
	case name == "Identity-H" || name == "Identity-V":
		c.identity = true
		c.space = []codeRange{{lo: [4]byte{0, 0}, hi: [4]byte{0xff, 0xff}, n: 2}}
	case strings.HasPrefix(name, "Uni") && (strings.Contains(name, "UCS2") || strings.Contains(name, "UTF16")):
		c.utf16 = true
		c.space = []codeRange{{lo: [4]byte{0, 0}, hi: [4]byte{0xff, 0xff}, n: 2}}
	default:
		return nil
	}
	return c
}

// loadCMap reads the CMap o names or is: a predefined name, or a stream.
func (d *Document) loadCMap(o Object, depth int) *cmap {
	switch v := d.resolve(o).(type) {
	case Name:
		return predefinedCMap(string(v))
	case *Stream:
		if depth > maxCMapDepth {
			return nil
		}
		b, err := d.decode(v)
		if err != nil {
			return nil
		}
		c := &cmap{}
		if wm, ok := num(d.resolve(v.Dict["WMode"])); ok && wm == 1 {
			c.vertical = true
		}
		if p := v.Dict["UseCMap"]; p != nil {
			c.use(d.loadCMap(p, depth+1))
		}
		c.parse(b, d, depth)
		return c
	}
	return nil
}

// use takes parent CMap p's mappings.
func (c *cmap) use(p *cmap) {
	if p == nil {
		return
	}
	c.space = append(c.space, p.space...)
	c.cids = append(c.cids, p.cids...)
	base := int32(len(c.text))
	c.text = append(c.text, p.text...)
	for _, u := range p.uni {
		if u.len > 0 {
			u.at += base
		}
		c.uni = append(c.uni, u)
	}
	c.identity = c.identity || p.identity
	c.utf16 = c.utf16 || p.utf16
	c.index()
}

// parse reads a CMap program's operators.
func (c *cmap) parse(b []byte, d *Document, depth int) {
	p := parser{lexer: lexer{b: b}}
	var args []Object
	section := ""
	for ops := 0; ops < 1<<20; ops++ {
		o, op, ok := p.object(0)
		if !ok {
			break
		}
		if op == nil {
			if section != "" || len(args) < 4 {
				args = append(args, o)
			} else {
				args = append(args[1:], o)
			}
			continue
		}
		switch s := string(op); s {
		case "begincodespacerange", "begincidrange", "begincidchar", "beginbfrange", "beginbfchar", "beginnotdefrange":
			section, args = s, args[:0]
			continue
		case "endcodespacerange":
			for i := 0; i+1 < len(args) && len(c.space) < maxCMapRanges; i += 2 {
				lo, _ := args[i].(String)
				hi, _ := args[i+1].(String)
				if len(lo) >= 1 && len(lo) <= 4 && len(hi) == len(lo) {
					var r codeRange
					copy(r.lo[:], lo)
					copy(r.hi[:], hi)
					r.n = len(lo)
					c.space = append(c.space, r)
				}
			}
		case "endcidrange", "endcidchar":
			step := 3
			if s == "endcidchar" {
				step = 2
			}
			for i := 0; i+step-1 < len(args) && len(c.cids) < maxCMapRanges; i += step {
				lo, _ := args[i].(String)
				hi := lo
				if step == 3 {
					hi, _ = args[i+1].(String)
				}
				cid, ok := num(args[i+step-1])
				if len(lo) < 1 || len(lo) > 4 || len(hi) != len(lo) || !ok || cid < 0 {
					continue
				}
				c.cids = append(c.cids, cidRange{lo: codeOf(lo), hi: codeOf(hi), n: len(lo), cid: uint32(cid)})
			}
		case "endbfrange", "endbfchar":
			step := 3
			if s == "endbfchar" {
				step = 2
			}
			for i := 0; i+step-1 < len(args) && len(c.uni) < maxCMapRanges; i += step {
				lo, _ := args[i].(String)
				hi := lo
				if step == 3 {
					hi, _ = args[i+1].(String)
				}
				if len(lo) < 1 || len(lo) > 4 || len(hi) != len(lo) {
					continue
				}
				u := uniRange{lo: codeOf(lo), hi: codeOf(hi), n: len(lo)}
				if u.hi < u.lo {
					continue
				}
				switch t := args[i+step-1].(type) {
				case String:
					rs := utf16Runes(t)
					// Only the last character steps through a range.
					if len(rs) == 1 {
						u.dst = rs[0]
					} else if len(rs) > 1 && len(c.text) < 1<<20 {
						u.at, u.len = int32(len(c.text)), int32(len(rs))
						c.text = append(c.text, rs...)
					}
				case Array:
					u.array = true
					u.at = int32(len(c.text))
					for k, x := range t {
						if uint32(k) > u.hi-u.lo || len(c.text) > 1<<20 {
							break
						}
						s, _ := d.resolve(x).(String)
						rs := utf16Runes(s)
						c.text = append(c.text, rune(len(rs)))
						c.text = append(c.text, rs...)
					}
					u.len = int32(len(c.text)) - u.at
				default:
					continue
				}
				c.uni = append(c.uni, u)
			}
		case "usecmap":
			if len(args) > 0 {
				if n, ok := args[len(args)-1].(Name); ok && depth < maxCMapDepth {
					c.use(predefinedCMap(string(n)))
				}
			}
		}
		section, args = "", args[:0]
	}
	c.index()
}

// index sorts the ranges by their first code and notes the highest last
// code up to each, so that a lookup walks back only through ranges that
// may hold the code.
func (c *cmap) index() {
	slices.SortStableFunc(c.uni, func(a, b uniRange) int { return int(int64(a.lo) - int64(b.lo)) })
	slices.SortStableFunc(c.cids, func(a, b cidRange) int { return int(int64(a.lo) - int64(b.lo)) })
	c.uniHi = prefixMax(c.uniHi[:0], len(c.uni), func(i int) uint32 { return c.uni[i].hi })
	c.cidHi = prefixMax(c.cidHi[:0], len(c.cids), func(i int) uint32 { return c.cids[i].hi })
}

func prefixMax(dst []uint32, n int, hi func(int) uint32) []uint32 {
	m := uint32(0)
	for i := range n {
		m = max(m, hi(i))
		dst = append(dst, m)
	}
	return dst
}

func codeOf(s String) uint32 {
	var v uint32
	for _, b := range s {
		v = v<<8 | uint32(b)
	}
	return v
}

// utf16Runes decodes a ToUnicode target, UTF-16BE.
func utf16Runes(s String) []rune {
	u := make([]uint16, 0, len(s)/2)
	for i := 0; i+1 < len(s); i += 2 {
		u = append(u, uint16(s[i])<<8|uint16(s[i+1]))
	}
	if len(s)%2 == 1 {
		u = append(u, uint16(s[len(s)-1]))
	}
	return utf16.Decode(u)
}

// next is the code s starts with and its length in bytes, as PDFium's
// CPDF_CMap::GetNextChar reads codes: the first code space range its
// first n bytes fall in, shortest first; else one byte, or as many as the
// shortest range whose first byte matches.
func (c *cmap) next(s []byte) (uint32, int) {
	if len(s) == 0 {
		return 0, 0
	}
	for n := 1; n <= 4 && n <= len(s); n++ {
		for _, r := range c.space {
			if r.n != n {
				continue
			}
			in := true
			for k := range n {
				if s[k] < r.lo[k] || s[k] > r.hi[k] {
					in = false
					break
				}
			}
			if in {
				return codeOf(String(s[:n])), n
			}
		}
	}
	n := 1
	for _, r := range c.space {
		if s[0] >= r.lo[0] && s[0] <= r.hi[0] && (n == 1 || r.n < n) {
			n = r.n
		}
	}
	n = min(n, len(s))
	return codeOf(String(s[:n])), n
}

// cid is the CID of code, n bytes long; 0 if the CMap has none.
func (c *cmap) cid(code uint32, n int) uint32 {
	i, _ := slices.BinarySearchFunc(c.cids, code+1, func(r cidRange, v uint32) int { return int(int64(r.lo) - int64(v)) })
	for i--; i >= 0 && c.cidHi[i] >= code; i-- {
		r := &c.cids[i]
		if r.n == n && code <= r.hi {
			return r.cid + code - r.lo
		}
	}
	if c.identity {
		return code
	}
	return 0
}

// unicode appends the text of code to dst; ok is false if the CMap maps
// it to none. Codes are matched by value, whatever their length, as
// PDFium's CPDF_ToUnicodeMap keys them.
func (c *cmap) unicode(dst []rune, code uint32) ([]rune, bool) {
	i, _ := slices.BinarySearchFunc(c.uni, code+1, func(u uniRange, v uint32) int { return int(int64(u.lo) - int64(v)) })
	for i--; i >= 0 && c.uniHi[i] >= code; i-- {
		u := &c.uni[i]
		if code > u.hi {
			continue
		}
		off := code - u.lo
		switch {
		case u.array:
			t := c.text[u.at : u.at+u.len]
			for k := uint32(0); len(t) > 0; k++ {
				l := int(t[0])
				if 1+l > len(t) {
					break
				}
				if k == off {
					return append(dst, t[1:1+l]...), true
				}
				t = t[1+l:]
			}
			return dst, false
		case u.len > 0:
			t := c.text[u.at : u.at+u.len]
			dst = append(dst, t[:len(t)-1]...)
			return append(dst, t[len(t)-1]+rune(off)), true
		default:
			return append(dst, u.dst+rune(off)), true
		}
	}
	return dst, false
}
