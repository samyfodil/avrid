package font

import (
	"encoding/binary"
	"math"
	"sort"
)

// cs assembles a Type 2 charstring: ints and float64s are operands, ops
// are operators (100+b for escaped ones), []byte is copied as is.
type csOp int

func cs(items ...any) []byte {
	var b []byte
	for _, it := range items {
		switch v := it.(type) {
		case int:
			b = append(b, 28, byte(v>>8), byte(v))
		case float64:
			b = binary.BigEndian.AppendUint32(append(b, 255), uint32(int32(math.Round(v*65536))))
		case csOp:
			if v >= 100 {
				b = append(b, 12, byte(v-100))
			} else {
				b = append(b, byte(v))
			}
		case []byte:
			b = append(b, v...)
		}
	}
	return b
}

// dictInt is a 5-byte DICT integer, so that offsets keep their length.
func dictInt(v int) []byte { return binary.BigEndian.AppendUint32([]byte{29}, uint32(v)) }

func dictOp(op int) []byte {
	if op >= 256 {
		return []byte{12, byte(op - 256)}
	}
	return []byte{byte(op)}
}

// dictReal encodes a real DICT operand from its decimal string.
func dictReal(s string) []byte {
	var nib []byte
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
			nib = append(nib, byte(c-'0'))
		case c == '.':
			nib = append(nib, 0xa)
		case c == '-':
			nib = append(nib, 0xe)
		case c == 'E':
			nib = append(nib, 0xb)
		}
	}
	nib = append(nib, 0xf)
	if len(nib)%2 == 1 {
		nib = append(nib, 0xf)
	}
	b := []byte{30}
	for i := 0; i < len(nib); i += 2 {
		b = append(b, nib[i]<<4|nib[i+1])
	}
	return b
}

func cffIndexBytes(items [][]byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, uint16(len(items)))
	if len(items) == 0 {
		return b
	}
	b = append(b, 4)
	off := 1
	b = binary.BigEndian.AppendUint32(b, uint32(off))
	for _, it := range items {
		off += len(it)
		b = binary.BigEndian.AppendUint32(b, uint32(off))
	}
	for _, it := range items {
		b = append(b, it...)
	}
	return b
}

type testCFF struct {
	glyphs   [][]byte
	gsubrs   [][]byte
	privates [][]byte // a private dict without Subrs, for each subfont
	subrs    [][][]byte
	fdMatrix []string // a FontMatrix per subfont, or ""
	topExtra []byte
	cid      bool
	fdSelect []byte // format 3 ranges, for cid
	charset  []byte
}

// build lays out the CFF table, offsets in DICTs as 5-byte integers.
func (t *testCFF) build() []byte {
	nfd := len(t.privates)
	var top, out []byte
	for {
		head := []byte{1, 0, 4, 4}
		body := append(append(append(append([]byte{}, head...), cffIndexBytes([][]byte{[]byte("Test")})...),
			cffIndexBytes([][]byte{top})...), cffIndexBytes(nil)...)
		body = append(body, cffIndexBytes(t.gsubrs)...)
		charsetAt := len(body)
		body = append(body, t.charset...)
		fdSelectAt := len(body)
		body = append(body, t.fdSelect...)
		csAt := len(body)
		body = append(body, cffIndexBytes(t.glyphs)...)
		// Private dicts, each followed by its Subrs.
		privAt, privLen := make([]int, nfd), make([]int, nfd)
		for i, p := range t.privates {
			d := append([]byte{}, p...)
			if len(t.subrs[i]) > 0 {
				d = append(append(d, dictInt(len(p)+6)...), dictOp(dSubrs)...)
			}
			privAt[i], privLen[i] = len(body), len(d)
			body = append(body, d...)
			if len(t.subrs[i]) > 0 {
				body = append(body, cffIndexBytes(t.subrs[i])...)
			}
		}
		fdArrayAt := len(body)
		if t.cid {
			var fds [][]byte
			for i := range nfd {
				fd := append(append(dictInt(privLen[i]), dictInt(privAt[i])...), dictOp(dPrivate)...)
				if t.fdMatrix[i] != "" {
					fd = append(append(dictMatrix(t.fdMatrix[i]), dictOp(dFontMatrix)...), fd...)
				}
				fds = append(fds, fd)
			}
			body = append(body, cffIndexBytes(fds)...)
		}
		prev := top
		top = append([]byte{}, t.topExtra...)
		if t.cid {
			top = append(append(append(append(top, dictInt(1)...), dictInt(2)...), dictInt(0)...), dictOp(dROS)...)
			top = append(append(top, dictInt(fdArrayAt)...), dictOp(dFDArray)...)
			top = append(append(top, dictInt(fdSelectAt)...), dictOp(dFDSelect)...)
		} else {
			top = append(append(append(top, dictInt(privLen[0])...), dictInt(privAt[0])...), dictOp(dPrivate)...)
		}
		if len(t.charset) > 0 {
			top = append(append(top, dictInt(charsetAt)...), dictOp(dCharset)...)
		}
		top = append(append(top, dictInt(csAt)...), dictOp(dCharstrings)...)
		out = body
		if string(prev) == string(top) {
			return out
		}
	}
}

func dictMatrix(s string) []byte {
	var b []byte
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ' ' {
			b = append(b, dictReal(s[start:i])...)
			start = i + 1
		}
	}
	return b
}

// buildOTF wraps a CFF table in a minimal OpenType font with n glyphs,
// 'A' + i mapped to glyph i+1.
func buildOTF(cff []byte, n int, upem int) []byte {
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }
	head := make([]byte, 54)
	binary.BigEndian.PutUint16(head[18:], uint16(upem))
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[4:], 800)
	binary.BigEndian.PutUint16(hhea[6:], uint16(0x10000-200))
	binary.BigEndian.PutUint16(hhea[34:], uint16(n))
	maxp := u16(u32(nil, 0x5000), n)
	var hmtx []byte
	for range n {
		hmtx = u16(u16(hmtx, 600), 0)
	}
	last := 'A' + n - 2
	cmap := u32(u16(u16(u16(u16(nil, 0), 1), 3), 1), 12)
	for _, v := range []int{4, 32, 0, 4, 0, 0, 0, last, 0xffff, 0, 'A', 0xffff, 1 - 'A', 1, 0, 0} {
		cmap = u16(cmap, v)
	}
	tables := map[string][]byte{"head": head, "hhea": hhea, "maxp": maxp, "hmtx": hmtx, "cmap": cmap, "CFF ": cff}
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	b := u16(u16(u16(u16(u32(nil, 0x4f54544f), len(tags)), 0), 0), 0)
	off := 12 + 16*len(tags)
	for _, t := range tags {
		b = u32(u32(u32(append(b, t...), 0), off), len(tables[t]))
		off += (len(tables[t]) + 3) &^ 3
	}
	for _, t := range tags {
		b = append(b, tables[t]...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	return b
}

// testCFFGlyphs are charstrings exercising every Type 2 operator.
func testCFFGlyphs() [][]byte {
	const (
		hstem, vstem, vmoveto, rlineto, hlineto, vlineto, rrcurveto = csOp(1), csOp(3), csOp(4), csOp(5), csOp(6), csOp(7), csOp(8)
		callsubr, endchar, hstemhm, hintmask, cntrmask              = csOp(10), csOp(14), csOp(18), csOp(19), csOp(20)
		rmoveto, hmoveto, vstemhm, rcurveline, rlinecurve           = csOp(21), csOp(22), csOp(23), csOp(24), csOp(25)
		vvcurveto, hhcurveto, callgsubr, vhcurveto, hvcurveto       = csOp(26), csOp(27), csOp(29), csOp(30), csOp(31)
		div, hflex, flex, hflex1, flex1, dotsection                 = csOp(112), csOp(134), csOp(135), csOp(136), csOp(137), csOp(100)
	)
	return [][]byte{
		cs(500, 50, 0, rmoveto, 400, 0, 0, 700, -400, 0, rlineto, endchar),
		// stems, hint masks, every curve operator
		cs(520, 0, 20, 300, 25, 140, 30, hstemhm, 60, 40, 300, 45, vstemhm,
			hintmask, []byte{0xd0}, 60, 0, rmoveto, 200, 0, 50, 30, 30, 60, 0, 100, rcurveline,
			hintmask, []byte{0xb0}, 10, 120, -20, 30, -40, 10, -150, 0, -30, -10, rlinecurve,
			40, 20, 30, 50, 60, 10, 40, -30, hhcurveto, -30, -20, -40, 10, -50, vvcurveto,
			10, 30, 40, 20, 50, 60, 20, 20, 10, 30, 5, hvcurveto,
			-20, -10, -30, -40, 7, vhcurveto, -60, hlineto, -80, 30, -20, vlineto, endchar),
		// flexes and the hint replacement of a counter mask
		cs(30, 50, 600, 40, hstem, cntrmask, []byte{0xc0}, 100, 100, rmoveto,
			50, 20, 50, 20, 50, 0, 50, -20, 50, -20, 50, 0, 50, flex,
			40, 30, 40, 30, 30, 40, 30, hflex, 30, 20, 30, 10, 30, 30, 30, -10, 30, hflex1,
			-40, 30, -40, 30, -40, 20, -40, -20, -40, -30, -40, flex1,
			-100, 50, -100, 40, -100, 30, -100, 20, -100, 10, -100, flex1, endchar),
		// subroutines, fractions, ghost stems and div
		cs(0, -21, 700, -20, hstem, 300, 10.5, 7, div, rmoveto, -105, callsubr, -106, callgsubr,
			100.25, 0, 0, 100.75, rlineto, dotsection, -107, callsubr, endchar),
		// seac: A and acute
		cs(0, 120, 220, 65, 194, endchar),
		// a horizontal move with a width, then vmoveto
		cs(450, 100, hmoveto, 200, 300, -200, hlineto, 50, vmoveto, 100, 0, 0, 100, rlineto, endchar),
		cs(700, 0, 650, 50, vstem, 100, 0, rmoveto, 300, 0, 0, 650, -300, 0, rlineto, endchar),
	}
}

// testCFFFont is a small CFF font of testCFFGlyphs; cid makes it CID-keyed
// with two subfonts, the second scaled by a font matrix.
func testCFFFont(cid bool) []byte {
	priv := func(extra ...[]byte) []byte {
		var b []byte
		for _, v := range []int{-15, 15, 480, 15, 685, 15} {
			b = append(b, dictInt(v)...)
		}
		b = append(b, dictOp(dBlueValues)...)
		b = append(append(append(b, dictInt(-250)...), dictInt(20)...), dictOp(dOtherBlues)...)
		b = append(append(b, dictReal("0.0525")...), dictOp(dBlueScale)...)
		for _, e := range extra {
			b = append(b, e...)
		}
		return b
	}
	subrs := [][]byte{
		cs(50, 50, csOp(5), 0, -50, csOp(5), csOp(11)),
		cs(csOp(11)),
		cs(30, 10, 40, 20, 50, 0, csOp(8), csOp(11)),
	}
	t := &testCFF{
		glyphs: testCFFGlyphs(),
		gsubrs: [][]byte{cs(-60, 0, csOp(5), csOp(11)), cs(20, 20, csOp(5), csOp(11))},
		// gid 1 is A and gid 6 acute, the seac's components
		charset: []byte{0, 0, 34, 0, 35, 0, 36, 0, 37, 0, 38, 0, 125},
	}
	t.privates = [][]byte{priv(append(append(dictInt(-12), dictInt(12)...), dictOp(dFamilyBlues)...))}
	t.subrs = [][][]byte{subrs}
	t.fdMatrix = []string{""}
	if cid {
		t.cid = true
		t.charset = nil
		t.privates = append(t.privates, priv(append(dictInt(1), dictOp(dLanguageGrp)...)))
		t.subrs = append(t.subrs, subrs)
		t.fdMatrix = []string{"0.001 0 0 0.001 0 0", "0.0005 0 0.0002 0.0005 0 0"}
		t.fdSelect = []byte{3, 0, 2, 0, 0, 0, 0, 3, 1, 0, 7}
	}
	upem := 1000
	if cid {
		upem = 2000
	}
	return buildOTF(t.build(), len(t.glyphs), upem)
}
