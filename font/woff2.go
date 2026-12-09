package font

import (
	"errors"

	"github.com/samyfodil/avrid/brotli"
)

var errWOFF2 = errors.New("font: corrupt WOFF2 file")

var woff2Tags = [63]string{
	"cmap", "head", "hhea", "hmtx", "maxp", "name", "OS/2", "post",
	"cvt ", "fpgm", "glyf", "loca", "prep", "CFF ", "VORG", "EBDT",
	"EBLC", "gasp", "hdmx", "kern", "LTSH", "PCLT", "VDMX", "vhea",
	"vmtx", "BASE", "GDEF", "GPOS", "GSUB", "EBSC", "JSTF", "MATH",
	"CBDT", "CBLC", "COLR", "CPAL", "SVG ", "sbix", "acnt", "avar",
	"bdat", "bloc", "bsln", "cvar", "fdsc", "feat", "fmtx", "fvar",
	"gvar", "hsty", "just", "lcar", "mort", "morx", "opbd", "prop",
	"trak", "Zapf", "Silf", "Glat", "Gloc", "Feat", "Sill",
}

// webFont returns the unpacker of a WOFF or WOFF2 file b, or nil.
func webFont(b []byte) func([]byte) ([]byte, error) {
	if len(b) >= 4 {
		switch string(b[:4]) {
		case "wOFF":
			return unWOFF
		case "wOF2":
			return unWOFF2
		}
	}
	return nil
}

type woff2Table struct {
	tag         string
	orig        uint32
	transformed bool
	data        []byte
}

// unWOFF2 unpacks a WOFF 2.0 file into the TrueType or OpenType file it
// holds, undoing the glyf, loca and hmtx transforms. Collections are not
// supported.
func unWOFF2(b []byte) ([]byte, error) {
	tabs, err := woff2Tables(b)
	if err != nil {
		return nil, err
	}
	var glyf, loca, hmtx, head, hhea *woff2Table
	for i := range tabs {
		switch t := &tabs[i]; t.tag {
		case "glyf":
			glyf = t
		case "loca":
			loca = t
		case "hmtx":
			hmtx = t
		case "head":
			head = t
		case "hhea":
			hhea = t
		}
	}
	var xMins []int16
	if glyf != nil && glyf.transformed || loca != nil && loca.transformed {
		if glyf == nil || loca == nil || !glyf.transformed || !loca.transformed {
			return nil, errWOFF2
		}
		if glyf.data, loca.data, xMins, err = unGlyf(glyf.data, loca.orig); err != nil {
			return nil, err
		}
		// The loca rebuilt is always long.
		if head != nil && len(head.data) >= 54 {
			be.PutUint16(head.data[50:], 1)
		}
	}
	if hmtx != nil && hmtx.transformed {
		if xMins == nil || hhea == nil || len(hhea.data) < 36 {
			return nil, errWOFF2
		}
		if hmtx.data, err = unHmtx(hmtx.data, int(be.Uint16(hhea.data[34:])), xMins); err != nil {
			return nil, err
		}
	}
	n := len(tabs)
	size := 12 + 16*n
	for _, t := range tabs {
		size += (len(t.data) + 3) &^ 3
		if size > maxFile {
			return nil, errWOFF2
		}
	}
	out := make([]byte, size)
	copy(out, b[4:8])
	be.PutUint16(out[4:], uint16(n))
	pos := 12 + 16*n
	for i, t := range tabs {
		d := out[12+16*i:]
		copy(d, t.tag)
		be.PutUint32(d[8:], uint32(pos))
		be.PutUint32(d[12:], uint32(len(t.data)))
		copy(out[pos:], t.data)
		pos += (len(t.data) + 3) &^ 3
	}
	return out, nil
}

// woff2Tables reads a WOFF2 file's table directory and decompresses its
// tables, still transformed.
func woff2Tables(b []byte) ([]woff2Table, error) {
	if len(b) < 48 {
		return nil, errWOFF2
	}
	if string(b[4:8]) == "ttcf" {
		return nil, errors.New("font: WOFF2 font collections are not supported")
	}
	n := int(be.Uint16(b[12:]))
	if n == 0 {
		return nil, errWOFF2
	}
	tabs := make([]woff2Table, n)
	lens := make([]uint32, n)
	p, total := b[48:], 0
	for i := range tabs {
		if len(p) == 0 {
			return nil, errWOFF2
		}
		t, flags := &tabs[i], p[0]
		p = p[1:]
		if flags&63 == 63 {
			if len(p) < 4 {
				return nil, errWOFF2
			}
			t.tag, p = string(p[:4]), p[4:]
		} else {
			t.tag = woff2Tags[flags&63]
		}
		var ok bool
		if t.orig, p, ok = base128(p); !ok {
			return nil, errWOFF2
		}
		switch version := flags >> 6; t.tag {
		case "glyf", "loca":
			t.transformed = version == 0
			ok = version == 0 || version == 3
		case "hmtx":
			t.transformed = version == 1
			ok = version <= 1
		default:
			ok = version == 0
		}
		if !ok {
			return nil, errors.New("font: unknown WOFF2 table transform")
		}
		lens[i] = t.orig
		if t.transformed {
			if lens[i], p, ok = base128(p); !ok {
				return nil, errWOFF2
			}
			if t.tag == "loca" && lens[i] != 0 {
				return nil, errWOFF2
			}
		}
		if lens[i] > maxFile {
			return nil, errWOFF2
		}
		total += int(lens[i])
		if total > maxFile {
			return nil, errWOFF2
		}
	}
	csize := be.Uint32(b[20:])
	if uint64(csize) > uint64(len(p)) {
		return nil, errWOFF2
	}
	raw := make([]byte, total)
	if m, err := brotli.Decode(p[:csize], raw); err != nil {
		return nil, err
	} else if m != total {
		return nil, errWOFF2
	}
	for i := range tabs {
		tabs[i].data, raw = raw[:lens[i]], raw[lens[i]:]
	}
	return tabs, nil
}

// base128 reads a UIntBase128 from p.
func base128(p []byte) (uint32, []byte, bool) {
	var v uint32
	for i := range min(5, len(p)) {
		c := p[i]
		if i == 0 && c == 0x80 || v&0xfe000000 != 0 {
			return 0, p, false
		}
		v = v<<7 | uint32(c&0x7f)
		if c&0x80 == 0 {
			return v, p[i+1:], true
		}
	}
	return 0, p, false
}

// A stream is one of the transformed glyf table's substreams. Reading past
// its end sets bad and yields zeros.
type stream struct {
	b   []byte
	bad bool
}

func (s *stream) take(n int) []byte {
	if n > len(s.b) {
		s.bad = true
		s.b = nil
		return nil
	}
	v := s.b[:n]
	s.b = s.b[n:]
	return v
}

func (s *stream) u8() int {
	if v := s.take(1); v != nil {
		return int(v[0])
	}
	return 0
}

func (s *stream) u16() int {
	if v := s.take(2); v != nil {
		return int(be.Uint16(v))
	}
	return 0
}

// u255 reads a 255UInt16.
func (s *stream) u255() int {
	switch c := s.u8(); c {
	case 253:
		return s.u16()
	case 254:
		return 506 + s.u8()
	case 255:
		return 253 + s.u8()
	default:
		return c
	}
}

func withSign(flag byte, v int) int {
	if flag&1 != 0 {
		return v
	}
	return -v
}

// triplet decodes a point's coordinate deltas for flag f (on-curve bit
// cleared) from the glyph stream.
func triplet(f byte, s *stream) (dx, dy int) {
	switch {
	case f < 10:
		return 0, withSign(f, int(f&14)<<7+s.u8())
	case f < 20:
		return withSign(f, int((f-10)&14)<<7+s.u8()), 0
	case f < 84:
		b0, b1 := int(f-20), s.u8()
		return withSign(f, 1+b0&0x30+b1>>4), withSign(f>>1, 1+(b0&0x0c)<<2+b1&0x0f)
	case f < 120:
		b0 := int(f - 84)
		return withSign(f, 1+(b0/12)<<8+s.u8()), withSign(f>>1, 1+(b0%12>>2)<<8+s.u8())
	case f < 124:
		b := s.take(3)
		if b == nil {
			return 0, 0
		}
		return withSign(f, int(b[0])<<4+int(b[1]>>4)), withSign(f>>1, int(b[1]&15)<<8+int(b[2]))
	default:
		b := s.take(4)
		if b == nil {
			return 0, 0
		}
		return withSign(f, int(be.Uint16(b))), withSign(f>>1, int(be.Uint16(b[2:])))
	}
}

// unGlyf rebuilds the glyf table and a long loca table from a transformed
// glyf table; locaLen is the loca table's original length. It returns each
// glyph's xMin too.
func unGlyf(t []byte, locaLen uint32) (glyf, loca []byte, xMins []int16, err error) {
	if len(t) < 36 {
		return nil, nil, nil, errWOFF2
	}
	option, numGlyphs := be.Uint16(t[2:]), int(be.Uint16(t[4:]))
	if entry := 2 + 2*uint32(be.Uint16(t[6:])&1); locaLen != entry*uint32(numGlyphs+1) {
		return nil, nil, nil, errWOFF2
	}
	var s [7]stream
	off := 36
	for i := range s {
		n := be.Uint32(t[8+4*i:])
		if uint64(n) > uint64(len(t)-off) {
			return nil, nil, nil, errWOFF2
		}
		s[i].b = t[off : off+int(n)]
		off += int(n)
	}
	nContours, nPoints, flagS, glyphS, compS, bboxS, instrS := &s[0], &s[1], &s[2], &s[3], &s[4], &s[5], &s[6]
	var overlap []byte
	if option&1 != 0 {
		if overlap = t[off:]; len(overlap) < (numGlyphs+7)>>3 {
			return nil, nil, nil, errWOFF2
		}
	}
	bitmap := bboxS.take(4 * ((numGlyphs + 31) >> 5))
	if bboxS.bad || len(nContours.b) < 2*numGlyphs {
		return nil, nil, nil, errWOFF2
	}
	glyf = make([]byte, 0, len(t)+len(t)/2)
	loca = make([]byte, 4*(numGlyphs+1))
	xMins = make([]int16, numGlyphs)
	type point struct {
		dx, dy int
		on     bool
	}
	var pts []point
	for g := range numGlyphs {
		be.PutUint32(loca[4*g:], uint32(len(glyf)))
		nc := int16(nContours.u16())
		explicit := bitmap[g>>3]&(0x80>>(g&7)) != 0
		switch {
		case nc == 0:
			if explicit {
				return nil, nil, nil, errWOFF2
			}
			continue
		case nc < -1:
			return nil, nil, nil, errWOFF2
		case nc == -1:
			if !explicit {
				return nil, nil, nil, errWOFF2
			}
			box := bboxS.take(8)
			comp := compS.b
			instr := false
			for more := true; more && !compS.bad; {
				flags := compS.u16()
				size := 4
				if flags&1 != 0 {
					size = 6
				}
				switch {
				case flags&0x08 != 0:
					size += 2
				case flags&0x40 != 0:
					size += 4
				case flags&0x80 != 0:
					size += 8
				}
				compS.take(size)
				instr = instr || flags&0x100 != 0
				more = flags&0x20 != 0
			}
			if bboxS.bad || compS.bad {
				return nil, nil, nil, errWOFF2
			}
			glyf = be.AppendUint16(glyf, 0xffff)
			glyf = append(glyf, box...)
			glyf = append(glyf, comp[:len(comp)-len(compS.b)]...)
			if instr {
				n := glyphS.u255()
				glyf = be.AppendUint16(glyf, uint16(n))
				glyf = append(glyf, instrS.take(n)...)
			}
			xMins[g] = int16(be.Uint16(box))
		default:
			if int(nc) > len(nPoints.b) {
				return nil, nil, nil, errWOFF2
			}
			start := len(glyf)
			glyf = append(glyf, make([]byte, 10)...)
			total := 0
			for range nc {
				total += nPoints.u255()
				glyf = be.AppendUint16(glyf, uint16(total-1))
			}
			if total > 0xffff || total > len(flagS.b) {
				return nil, nil, nil, errWOFF2
			}
			pts = pts[:0]
			x, y := 0, 0
			minX, minY, maxX, maxY := 0, 0, 0, 0
			for i, f := range flagS.take(total) {
				dx, dy := triplet(f&0x7f, glyphS)
				x, y = x+dx, y+dy
				if i == 0 {
					minX, minY, maxX, maxY = x, y, x, y
				}
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
				pts = append(pts, point{dx, dy, f&0x80 == 0})
			}
			n := glyphS.u255()
			glyf = be.AppendUint16(glyf, uint16(n))
			glyf = append(glyf, instrS.take(n)...)
			var last byte
			lastAt, repeat := -1, 0
			for i, p := range pts {
				var f byte
				if p.on {
					f = 0x01
				}
				if i == 0 && overlap != nil && overlap[g>>3]&(0x80>>(g&7)) != 0 {
					f |= 0x40
				}
				f |= shortFlag(p.dx, 0x02, 0x10) | shortFlag(p.dy, 0x04, 0x20)
				switch {
				case lastAt >= 0 && f == last && repeat < 255:
					if repeat == 0 {
						glyf[lastAt] |= 0x08
						glyf = append(glyf, 0)
					}
					repeat++
					glyf[len(glyf)-1] = byte(repeat)
				default:
					glyf = append(glyf, f)
					last, lastAt, repeat = f, len(glyf)-1, 0
				}
			}
			for _, p := range pts {
				glyf = appendDelta(glyf, p.dx)
			}
			for _, p := range pts {
				glyf = appendDelta(glyf, p.dy)
			}
			h := glyf[start:]
			be.PutUint16(h, uint16(nc))
			if explicit {
				copy(h[2:10], bboxS.take(8))
			} else {
				be.PutUint16(h[2:], uint16(minX))
				be.PutUint16(h[4:], uint16(minY))
				be.PutUint16(h[6:], uint16(maxX))
				be.PutUint16(h[8:], uint16(maxY))
			}
			xMins[g] = int16(be.Uint16(h[2:]))
		}
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
		if nPoints.bad || flagS.bad || glyphS.bad || bboxS.bad || instrS.bad {
			return nil, nil, nil, errWOFF2
		}
		if len(glyf) > maxFile {
			return nil, nil, nil, errWOFF2
		}
	}
	be.PutUint32(loca[4*numGlyphs:], uint32(len(glyf)))
	return glyf, loca, xMins, nil
}

// shortFlag is a glyf point flag's x or y bits for delta d: same, or short
// with the sign in the same bit.
func shortFlag(d int, short, same byte) byte {
	switch {
	case d == 0:
		return same
	case d > 0 && d < 256:
		return short | same
	case d < 0 && d > -256:
		return short
	}
	return 0
}

func appendDelta(b []byte, d int) []byte {
	switch {
	case d == 0:
		return b
	case d > -256 && d < 256:
		return append(b, byte(max(d, -d)))
	}
	return be.AppendUint16(b, uint16(d))
}

// unHmtx rebuilds an hmtx table from its transformed form, taking left side
// bearings left out from the glyphs' xMin.
func unHmtx(t []byte, numHMetrics int, xMins []int16) ([]byte, error) {
	numGlyphs := len(xMins)
	if len(t) < 1 || t[0]&0xfc != 0 || t[0]&3 == 0 || numHMetrics < 1 || numHMetrics > numGlyphs {
		return nil, errWOFF2
	}
	flags := t[0]
	need := 1 + 2*numHMetrics
	if flags&1 == 0 {
		need += 2 * numHMetrics
	}
	if flags&2 == 0 {
		need += 2 * (numGlyphs - numHMetrics)
	}
	if len(t) < need {
		return nil, errWOFF2
	}
	adv, lsb := t[1:], t[1+2*numHMetrics:]
	out := make([]byte, 0, 4*numHMetrics+2*(numGlyphs-numHMetrics))
	for g := range numGlyphs {
		if g < numHMetrics {
			out = append(out, adv[2*g], adv[2*g+1])
		}
		if g < numHMetrics && flags&1 != 0 || g >= numHMetrics && flags&2 != 0 {
			out = be.AppendUint16(out, uint16(xMins[g]))
		} else {
			out, lsb = append(out, lsb[0], lsb[1]), lsb[2:]
		}
	}
	return out, nil
}
