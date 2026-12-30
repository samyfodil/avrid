package pdf

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"io"
	"slices"
	"sync"
)

//go:generate go run ./internal/gencmap -o cmaps.bin

// cmapData is the predefined CJK CMaps PDFium has tables for and the
// CIDs to Unicode of their character collections, from Adobe's
// cmap-resources (see internal/gencmap), each decoded the first time a
// document asks for it and kept for the process.
//
//go:embed cmaps.bin
var cmapData []byte

// A charset is a character collection (PDFium's CIDSet).
type charset uint8

const (
	csUnknown charset = iota
	csGB1
	csCNS1
	csJapan1
	csKorea1
	csUCS
)

var orderings = [...]string{csGB1: "GB1", csCNS1: "CNS1", csJapan1: "Japan1", csKorea1: "Korea1", csUCS: "UCS"}

// charsetOf is the collection of ordering o, as PDFium's
// CPDF_CMapParser::CharsetFromOrdering names them.
func charsetOf(o string) charset {
	for i, s := range orderings {
		if i > 0 && s == o {
			return charset(i)
		}
	}
	return csUnknown
}

// A coding is how a CMap's codes are known (PDFium's CIDCoding): as
// CIDs, UTF-16, or a legacy encoding of the collection's.
type coding uint8

const (
	codingUnknown coding = iota
	codingCID
	codingUCS2
	codingUTF16
	codingLegacy
)

// A predefined is a predefined CMap PDFium knows, as its
// kPredefinedCMaps lists them: the collection, the coding, and the
// bytes that lead two-byte codes, none for codes all two bytes long.
type predefined struct {
	name    string
	cs      charset
	coding  coding
	leading [2][2]byte
}

var predefinedCMaps = [...]predefined{
	{"GB-EUC", csGB1, codingLegacy, [2][2]byte{{0xa1, 0xfe}}},
	{"GBpc-EUC", csGB1, codingLegacy, [2][2]byte{{0xa1, 0xfc}}},
	{"GBK-EUC", csGB1, codingLegacy, [2][2]byte{{0x81, 0xfe}}},
	{"GBKp-EUC", csGB1, codingLegacy, [2][2]byte{{0x81, 0xfe}}},
	{"GBK2K-EUC", csGB1, codingLegacy, [2][2]byte{{0x81, 0xfe}}},
	{"GBK2K", csGB1, codingLegacy, [2][2]byte{{0x81, 0xfe}}},
	{"UniGB-UCS2", csGB1, codingUCS2, [2][2]byte{}},
	{"UniGB-UTF16", csGB1, codingUTF16, [2][2]byte{}},
	{"B5pc", csCNS1, codingLegacy, [2][2]byte{{0xa1, 0xfc}}},
	{"HKscs-B5", csCNS1, codingLegacy, [2][2]byte{{0x88, 0xfe}}},
	{"ETen-B5", csCNS1, codingLegacy, [2][2]byte{{0xa1, 0xfe}}},
	{"ETenms-B5", csCNS1, codingLegacy, [2][2]byte{{0xa1, 0xfe}}},
	{"UniCNS-UCS2", csCNS1, codingUCS2, [2][2]byte{}},
	{"UniCNS-UTF16", csCNS1, codingUTF16, [2][2]byte{}},
	{"83pv-RKSJ", csJapan1, codingLegacy, [2][2]byte{{0x81, 0x9f}, {0xe0, 0xfc}}},
	{"90ms-RKSJ", csJapan1, codingLegacy, [2][2]byte{{0x81, 0x9f}, {0xe0, 0xfc}}},
	{"90msp-RKSJ", csJapan1, codingLegacy, [2][2]byte{{0x81, 0x9f}, {0xe0, 0xfc}}},
	{"90pv-RKSJ", csJapan1, codingLegacy, [2][2]byte{{0x81, 0x9f}, {0xe0, 0xfc}}},
	{"Add-RKSJ", csJapan1, codingLegacy, [2][2]byte{{0x81, 0x9f}, {0xe0, 0xfc}}},
	{"EUC", csJapan1, codingLegacy, [2][2]byte{{0x8e, 0x8e}, {0xa1, 0xfe}}},
	{"H", csJapan1, codingLegacy, [2][2]byte{}},
	{"V", csJapan1, codingLegacy, [2][2]byte{}},
	{"Ext-RKSJ", csJapan1, codingLegacy, [2][2]byte{{0x81, 0x9f}, {0xe0, 0xfc}}},
	{"UniJIS-UCS2", csJapan1, codingUCS2, [2][2]byte{}},
	{"UniJIS-UCS2-HW", csJapan1, codingUCS2, [2][2]byte{}},
	{"UniJIS-UTF16", csJapan1, codingUTF16, [2][2]byte{}},
	{"KSC-EUC", csKorea1, codingLegacy, [2][2]byte{{0xa1, 0xfe}}},
	{"KSCms-UHC", csKorea1, codingLegacy, [2][2]byte{{0x81, 0xfe}}},
	{"KSCms-UHC-HW", csKorea1, codingLegacy, [2][2]byte{{0x81, 0xfe}}},
	{"KSCpc-EUC", csKorea1, codingLegacy, [2][2]byte{{0xa1, 0xfd}}},
	{"UniKS-UCS2", csKorea1, codingUCS2, [2][2]byte{}},
	{"UniKS-UTF16", csKorea1, codingUTF16, [2][2]byte{}},
}

// lookupPredefined is the predefined CMap PDFium's GetPredefinedCMap
// finds for name: the name without its last two characters (-H, -V).
func lookupPredefined(name string) *predefined {
	if len(name) > 2 {
		name = name[:len(name)-2]
	}
	for i := range predefinedCMaps {
		if predefinedCMaps[i].name == name {
			return &predefinedCMaps[i]
		}
	}
	return nil
}

// A cidTable is a predefined CMap's codes to CIDs, and the CMap it uses.
type cidTable struct {
	ranges []tableRange
	use    *cidTable
}

type tableRange struct{ lo, hi, cid uint32 }

// cid is the CID of code, 0 if neither the table nor those it uses map
// it, as PDFium's fxcmap::CIDFromCharCode walks them.
func (t *cidTable) cid(code uint32) uint32 {
	for depth := 0; t != nil && depth < 4; depth++ {
		i, _ := slices.BinarySearchFunc(t.ranges, code, func(r tableRange, c uint32) int {
			if r.hi < c {
				return -1
			}
			if r.lo > c {
				return 1
			}
			return 0
		})
		if i < len(t.ranges) && t.ranges[i].lo <= code && code <= t.ranges[i].hi {
			return t.ranges[i].cid + code - t.ranges[i].lo
		}
		t = t.use
	}
	return 0
}

// A member is one of cmapData's, decoded once.
type member struct {
	name    string
	data    []byte
	once    sync.Once
	table   *cidTable
	unicode []rune // a collection's CIDs' characters
	pdfiumN int    // the CIDs of those PDFium has
}

var (
	membersOnce sync.Once
	members     []*member
)

// cmapMembers is cmapData's index.
func cmapMembers() []*member {
	membersOnce.Do(func() {
		b := cmapData
		n, k := binary.Uvarint(b)
		if k <= 0 {
			return
		}
		b = b[k:]
		type ref struct{ off, n uint64 }
		refs := make([]ref, 0, n)
		for range n {
			l, k := binary.Uvarint(b)
			if k <= 0 || uint64(len(b)-k) < l {
				return
			}
			name := string(b[k : k+int(l)])
			b = b[k+int(l):]
			off, k1 := binary.Uvarint(b)
			if k1 <= 0 {
				return
			}
			ln, k2 := binary.Uvarint(b[k1:])
			if k2 <= 0 {
				return
			}
			b = b[k1+k2:]
			members = append(members, &member{name: name})
			refs = append(refs, ref{off, ln})
		}
		for i, r := range refs {
			if r.off <= uint64(len(b)) && r.n <= uint64(len(b))-r.off {
				members[i].data = b[r.off : r.off+r.n]
			}
		}
	})
	return members
}

func findMember(name string) *member {
	for _, m := range cmapMembers() {
		if m.name == name {
			return m
		}
	}
	return nil
}

// varints reads a member's uvarints and zigzag varints, 0 past its end.
type varints struct {
	b   []byte
	bad bool
}

func (v *varints) u() uint64 {
	x, k := binary.Uvarint(v.b)
	if k <= 0 {
		v.bad, v.b = true, nil
		return 0
	}
	v.b = v.b[k:]
	return x
}

func (v *varints) s() int64 {
	x, k := binary.Varint(v.b)
	if k <= 0 {
		v.bad, v.b = true, nil
		return 0
	}
	v.b = v.b[k:]
	return x
}

func inflate(z []byte) []byte {
	b, err := io.ReadAll(flate.NewReader(bytes.NewReader(z)))
	if err != nil {
		return nil
	}
	return b
}

// collection is the CIDs to Unicode of collection cs, nil if avrid has
// none.
func collection(cs charset) *member {
	if cs == csUnknown || cs == csUCS {
		return nil
	}
	m := findMember(orderings[cs])
	if m == nil {
		return nil
	}
	m.once.Do(func() { m.unicode, m.pdfiumN = decodeCollection(m.data) })
	return m
}

// decodeCollection decodes a collection member: its CIDs' characters
// and the number of them PDFium has.
func decodeCollection(z []byte) ([]rune, int) {
	v := varints{b: inflate(z)}
	pn, n := v.u(), v.u()
	if n > 1<<16 || pn > n {
		return nil, 0
	}
	u := make([]rune, n)
	prev := int64(0)
	for c := range u {
		prev += v.s()
		u[c] = rune(prev)
	}
	if v.bad {
		return nil, 0
	}
	return u, int(pn)
}

// cidUnicode is the character of CID cid of collection cs, as PDFium's
// CPDF_CID2UnicodeMap has it: 0 for one its tables do not have.
func cidUnicode(cs charset, cid uint32) rune {
	m := collection(cs)
	if m == nil || int(cid) >= m.pdfiumN {
		return 0
	}
	return m.unicode[cid]
}

// predefinedTable is the codes to CIDs of predefined CMap name, nil if
// avrid has none.
func predefinedTable(name string) *cidTable {
	return loadTable(name, 0)
}

func loadTable(name string, depth int) *cidTable {
	m := findMember(name)
	if m == nil || depth > 4 {
		return nil
	}
	m.once.Do(func() {
		var unicode []rune
		if c := collection(csOfName(name)); c != nil {
			unicode = c.unicode
		}
		t, use := decodeTable(m.data, unicode)
		if t != nil && use > 0 && use <= len(members) {
			t.use = loadTable(members[use-1].name, depth+1)
		}
		m.table = t
	})
	return m.table
}

// decodeTable decodes a CMap member, whose collection's CIDs have the
// characters unicode: its table and the index plus one of the member it
// uses, or 0.
func decodeTable(z []byte, unicode []rune) (*cidTable, int) {
	v := varints{b: inflate(z)}
	use := v.u()
	singles := v.u() == 1
	n := v.u()
	if n > 1<<17 || use > 1<<16 {
		return nil, 0
	}
	t := &cidTable{ranges: make([]tableRange, 0, n)}
	if singles {
		// The first CID of each character, which a code's CID is coded
		// from.
		first := make([]uint16, 1<<16)
		for c := len(unicode) - 1; c >= 0; c-- {
			if u := unicode[c]; u > 0 && u < 1<<16 {
				first[u] = uint16(c)
			}
		}
		var next uint32
		for range n {
			code := next + uint32(v.u())
			if code >= 1<<16 {
				return nil, 0
			}
			cid := uint32(int64(first[code]) + v.s())
			if k := len(t.ranges) - 1; k >= 0 && t.ranges[k].hi+1 == code && t.ranges[k].cid+code-t.ranges[k].lo == cid {
				t.ranges[k].hi = code
			} else {
				t.ranges = append(t.ranges, tableRange{code, code, cid})
			}
			next = code + 1
		}
	} else {
		var end, next uint32
		for i := range n {
			lo := uint32(v.u())
			if i > 0 {
				lo += end + 1
			}
			hi := lo + uint32(v.u())
			cid := uint32(int64(next) + v.s())
			t.ranges = append(t.ranges, tableRange{lo, hi, cid})
			end, next = hi, cid+hi-lo+1
		}
	}
	if v.bad {
		return nil, 0
	}
	return t, int(use)
}

// csOfName is the collection of a predefined CMap's name.
func csOfName(name string) charset {
	if p := lookupPredefined(name); p != nil {
		return p.cs
	}
	return csUnknown
}
