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
	// predef is set for a predefined CMap, whose codes are read as
	// PDFium's CPDF_CMap reads them, two bytes long or, if leading is
	// set, two bytes long for the bytes it marks and one for others; its
	// CIDs are table's, the codes themselves for Identity-H and -V and
	// for names PDFium has no table for.
	predef       bool
	leading      *[256]bool
	table        *cidTable
	coding       coding
	cs           charset  // the collection its CIDs are of, if known
	uniHi, cidHi []uint32 // see index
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

const maxCMapRanges = 1 << 16

// predefinedCMap is the predefined CMap named name, as PDFium's
// CPDF_CMap reads one: Identity-H and -V, whose codes are CIDs, the CJK
// ones whose tables avrid has (cmaps.bin), and, for other names, one
// whose two-byte codes are taken as CIDs.
func predefinedCMap(name string) *cmap {
	c := &cmap{predef: true, vertical: strings.HasSuffix(name, "V")}
	if name == "Identity-H" || name == "Identity-V" {
		c.coding = codingCID
		return c
	}
	p := lookupPredefined(name)
	if p == nil {
		return c
	}
	c.cs, c.coding = p.cs, p.coding
	if p.leading[0][0] != 0 {
		c.leading = new([256]bool)
		for _, r := range p.leading {
			for b := int(r[0]); r[0] != 0 && b <= int(r[1]); b++ {
				c.leading[b] = true
			}
		}
	}
	c.table = predefinedTable(name)
	return c
}

// unicodeCoded reports whether c's codes are UTF-16 (PDFium's
// CIDCoding::kUCS2 and kUTF16).
func (c *cmap) unicodeCoded() bool { return c.coding == codingUCS2 || c.coding == codingUTF16 }

// loadCMap reads the CMap o names or is: a predefined name, or a stream.
// As PDFium's CPDF_CMap does, a stream's usecmap and UseCMap are not
// followed.
func (d *Document) loadCMap(o Object) *cmap {
	switch v := d.resolve(o).(type) {
	case Name:
		return predefinedCMap(string(v))
	case *Stream:
		b, err := d.decode(v)
		if err != nil {
			return nil
		}
		c := &cmap{}
		if wm, ok := num(d.resolve(v.Dict["WMode"])); ok && wm == 1 {
			c.vertical = true
		}
		c.parse(b, d)
		return c
	}
	return nil
}

// parse reads a CMap program's operators.
func (c *cmap) parse(b []byte, d *Document) {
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
		default:
			c.info(args)
		}
		section, args = "", args[:0]
	}
	c.index()
}

// info reads what PDFium's CPDF_CMapParser takes from a CMap's
// definitions: the collection its CIDSystemInfo's Ordering names, and
// its WMode.
func (c *cmap) info(args []Object) {
	for i, a := range args {
		switch v := a.(type) {
		case Dict:
			if o, ok := v["Ordering"].(String); ok {
				c.cs = charsetOf(string(o))
			}
		case Name:
			if o, ok := args[min(i+1, len(args)-1)].(String); ok && v == "Ordering" {
				c.cs = charsetOf(string(o))
			}
			if v == "WMode" && i+1 < len(args) {
				if wm, ok := num(args[i+1]); ok {
					c.vertical = wm != 0
				}
			}
		}
	}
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
// shortest range whose first byte matches. A predefined CMap's are
// read by its coding scheme, a lone last byte of a two-byte code as its
// high byte.
func (c *cmap) next(s []byte) (uint32, int) {
	if len(s) == 0 {
		return 0, 0
	}
	if c.predef {
		if c.leading != nil && !c.leading[s[0]] || len(s) == 1 {
			if c.leading == nil {
				return uint32(s[0]) << 8, 1
			}
			return uint32(s[0]), 1
		}
		return uint32(s[0])<<8 | uint32(s[1]), 2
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
	if c.predef {
		if c.table != nil && c.coding != codingCID {
			return c.table.cid(code)
		}
		return code & 0xffff
	}
	i, _ := slices.BinarySearchFunc(c.cids, code+1, func(r cidRange, v uint32) int { return int(int64(r.lo) - int64(v)) })
	for i--; i >= 0 && c.cidHi[i] >= code; i-- {
		r := &c.cids[i]
		if r.n == n && code <= r.hi {
			return r.cid + code - r.lo
		}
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
