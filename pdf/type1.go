package pdf

import (
	"bytes"
	"errors"
	"strconv"

	"github.com/samyfodil/avrid/font"
)

// A type1Font is an embedded Type 1 font program (FontFile, Adobe Type 1
// Font Format): its built-in encoding and its charstrings, decrypted.
// Its outlines are drawn unhinted, as PDFium has FreeType load them.
type type1Font struct {
	matrix  [6]float64
	enc     [256]string
	names   []string
	glyphs  map[string]uint16
	strings [][]byte
	subrs   [][]byte
	runes   map[rune]uint16 // see unicodeGlyph
}

const (
	maxType1Glyphs = 1 << 15
	maxType1Subrs  = 1 << 15
)

var errType1 = errors.New("pdf: malformed Type 1 font")

// parseType1 reads a Type 1 font program whose clear text is its first
// n1 bytes (Length1), 0 if unknown.
func parseType1(b []byte, n1 int) (*type1Font, error) {
	if len(b) > 6 && b[0] == 0x80 {
		b = unPFB(b)
	}
	at := bytes.Index(b, []byte("eexec"))
	if at < 0 {
		return nil, errType1
	}
	clear := b[:at]
	enc := at + 5
	if n1 > enc && n1 <= len(b) {
		enc = n1
	} else {
		for enc < len(b) && isSpace(b[enc]) {
			enc++
		}
	}
	t := &type1Font{matrix: [6]float64{0.001, 0, 0, 0.001, 0, 0}, glyphs: map[string]uint16{}}
	t.parseClear(clear)
	priv := decryptType1(b[enc:], 55665, 4)
	lenIV := 4
	if i := bytes.Index(priv, []byte("/lenIV")); i >= 0 {
		if v, ok := type1Int(priv, i+6); ok && v >= -1 && v <= 64 {
			lenIV = v
		}
	}
	p := 0
	if i := bytes.Index(priv, []byte("/Subrs")); i >= 0 {
		p = t.readSubrs(priv, i+6, lenIV)
	}
	i := bytes.Index(priv[p:], []byte("/CharStrings"))
	if i < 0 {
		if i = bytes.Index(priv, []byte("/CharStrings")); i < 0 {
			return nil, errType1
		}
		p = 0
	}
	t.readCharStrings(priv, p+i+12, lenIV)
	if len(t.strings) == 0 {
		return nil, errType1
	}
	return t, nil
}

// unPFB joins the ASCII and binary segments of a PFB file.
func unPFB(b []byte) []byte {
	var out []byte
	for len(b) >= 6 && b[0] == 0x80 && (b[1] == 1 || b[1] == 2) {
		n := int(uint32(b[2]) | uint32(b[3])<<8 | uint32(b[4])<<16 | uint32(b[5])<<24)
		if n < 0 || n > len(b)-6 {
			n = len(b) - 6
		}
		out = append(out, b[6:6+n]...)
		b = b[6+n:]
	}
	return out
}

// decryptType1 decrypts eexec or charstring data (Type 1 §7.2) with key
// r, dropping its first skip bytes; eexec data may be hexadecimal.
func decryptType1(b []byte, r uint16, skip int) []byte {
	hex := len(b) >= 4
	for _, c := range b[:min(len(b), 4)] {
		if !isHex(c) {
			hex = false
		}
	}
	if hex && r == 55665 {
		h := make([]byte, 0, len(b)/2)
		var v byte
		n := 0
		for _, c := range b {
			if !isHex(c) {
				if isSpace(c) {
					continue
				}
				break
			}
			x, _ := unhex(c)
			v = v<<4 | x
			if n++; n%2 == 0 {
				h = append(h, v)
			}
		}
		b = h
	}
	out := make([]byte, 0, max(len(b)-skip, 0))
	for i, c := range b {
		p := c ^ byte(r>>8)
		r = (uint16(c)+r)*52845 + 22719
		if i >= skip {
			out = append(out, p)
		}
	}
	return out
}

func isHex(c byte) bool {
	_, ok := unhex(c)
	return ok
}

// type1Token is the token at b[i:], skipping white space, and where it
// ends.
func type1Token(b []byte, i int) (string, int) {
	for i < len(b) && isSpace(b[i]) {
		i++
	}
	if i < len(b) && b[i] == '%' {
		for i < len(b) && b[i] != '\n' && b[i] != '\r' {
			i++
		}
		return type1Token(b, i)
	}
	j := i
	if j < len(b) && (b[j] == '[' || b[j] == ']' || b[j] == '{' || b[j] == '}') {
		return string(b[j : j+1]), j + 1
	}
	if j < len(b) && b[j] == '/' {
		j++
	}
	for j < len(b) && !isSpace(b[j]) && !bytes.ContainsRune([]byte("[]{}/%()<>"), rune(b[j])) {
		j++
	}
	return string(b[i:j]), j
}

func type1Int(b []byte, i int) (int, bool) {
	t, _ := type1Token(b, i)
	v, err := strconv.Atoi(t)
	return v, err == nil
}

// parseClear reads the font matrix and the built-in encoding.
func (t *type1Font) parseClear(b []byte) {
	if i := bytes.Index(b, []byte("/FontMatrix")); i >= 0 {
		p := i + 11
		tok, p := type1Token(b, p)
		if tok == "[" || tok == "{" {
			var m [6]float64
			k := 0
			for k < 6 {
				var s string
				s, p = type1Token(b, p)
				v, err := strconv.ParseFloat(s, 64)
				if err != nil {
					break
				}
				m[k] = v
				k++
			}
			if k == 6 && m[0]*m[3]-m[1]*m[2] != 0 {
				t.matrix = m
			}
		}
	}
	i := bytes.Index(b, []byte("/Encoding"))
	if i < 0 {
		return
	}
	tok, p := type1Token(b, i+9)
	if tok == "StandardEncoding" {
		t.enc = standardEncoding
		return
	}
	// "dup code /name put", until "readonly def" or "def".
	for range 1 << 12 {
		tok, p = type1Token(b, p)
		switch tok {
		case "def", "":
			return
		case "dup":
			var c, n, put string
			c, p = type1Token(b, p)
			n, p = type1Token(b, p)
			put, p = type1Token(b, p)
			code, err := strconv.Atoi(c)
			if err == nil && put == "put" && code >= 0 && code < 256 && len(n) > 1 && n[0] == '/' {
				t.enc[code] = n[1:]
			}
		}
	}
}

// readSubrs reads "N array dup i n RD <bytes> NP ..." from b[p:], and
// says where it stopped.
func (t *type1Font) readSubrs(b []byte, p, lenIV int) int {
	n, ok := type1Int(b, p)
	if !ok || n < 0 {
		return p
	}
	t.subrs = make([][]byte, min(n, maxType1Subrs))
	_, p = type1Token(b, p)
	if tok, q := type1Token(b, p); tok == "array" {
		p = q
	}
	for {
		tok, q := type1Token(b, p)
		if tok != "dup" {
			return p
		}
		var idx, size string
		idx, q = type1Token(b, q)
		size, q = type1Token(b, q)
		_, q = type1Token(b, q)
		i, err1 := strconv.Atoi(idx)
		l, err2 := strconv.Atoi(size)
		q++
		if err1 != nil || err2 != nil || l < 0 || q+l > len(b) {
			return p
		}
		if i >= 0 && i < len(t.subrs) {
			t.subrs[i] = charstring(b[q:q+l], lenIV)
		}
		p = q + l
		_, p = type1Token(b, p)
		if tok, q := type1Token(b, p); tok == "noaccess" || tok == "put" {
			p = q
		}
	}
}

// readCharStrings reads "N dict dup begin /name n RD <bytes> ND ... end".
func (t *type1Font) readCharStrings(b []byte, p, lenIV int) {
	for range 8 {
		tok, q := type1Token(b, p)
		p = q
		if tok == "begin" || tok == "" {
			break
		}
	}
	for len(t.strings) < maxType1Glyphs {
		name, q := type1Token(b, p)
		if len(name) < 2 || name[0] != '/' {
			return
		}
		size, q := type1Token(b, q)
		_, q = type1Token(b, q)
		l, err := strconv.Atoi(size)
		q++
		if err != nil || l < 0 || q+l > len(b) {
			return
		}
		n := name[1:]
		if _, dup := t.glyphs[n]; !dup {
			t.glyphs[n] = uint16(len(t.strings))
			t.names = append(t.names, n)
			t.strings = append(t.strings, charstring(b[q:q+l], lenIV))
		}
		p = q + l
		_, p = type1Token(b, p)
		if tok, q := type1Token(b, p); tok == "def" {
			p = q
		}
	}
}

// charstring decrypts charstring b; lenIV -1 means it is not encrypted.
func charstring(b []byte, lenIV int) []byte {
	if lenIV < 0 {
		return b
	}
	return decryptType1(b, 4330, lenIV)
}

// glyph is the glyph named name, or .notdef's.
func (t *type1Font) glyph(name string) (uint16, bool) {
	g, ok := t.glyphs[name]
	if !ok {
		return t.glyphs[".notdef"], false
	}
	return g, true
}

// type1Draw interprets Type 1 charstrings (Type 1 §6) into segments in
// thousandths of text space, hints ignored.
type type1Draw struct {
	t          *type1Font
	o          *font.Outliner
	stack      [24]float64
	n          int
	ps         [8]float64
	nps        int
	x, y       float64
	sx, sy     float64 // the contour's start
	open       bool
	flex       bool
	flexPts    [8][2]float64
	nflex      int
	fx, fy     float64 // where a flex starts
	ox, oy     float64 // the origin of the glyph being drawn (a seac's accent)
	sbx, width float64
	ops        int
}

// outline appends glyph g's outline to o.Segs, and gives its width.
func (t *type1Font) outline(g uint16, o *font.Outliner) float64 {
	if int(g) >= len(t.strings) {
		return 0
	}
	d := type1Draw{t: t, o: o}
	d.run(t.strings[g], 0, 0)
	d.closePath()
	return d.width
}

func (d *type1Draw) push(v float64) {
	if d.n < len(d.stack) {
		d.stack[d.n] = v
		d.n++
	}
}

func (d *type1Draw) pt(x, y float64) font.Point {
	m := &d.t.matrix
	return font.Point{X: float32((m[0]*x + m[2]*y + m[4]) * 1000), Y: float32((m[1]*x + m[3]*y + m[5]) * 1000)}
}

func (d *type1Draw) moveTo(x, y float64) {
	if d.flex {
		if d.nflex < len(d.flexPts) {
			d.flexPts[d.nflex] = [2]float64{x, y}
			d.nflex++
		}
		d.x, d.y = x, y
		return
	}
	d.closePath()
	d.x, d.y, d.sx, d.sy = x, y, x, y
}

func (d *type1Draw) lineTo(x, y float64) {
	d.open = true
	d.o.Segs.Push(font.Seg{P0: d.pt(d.x, d.y), P1: d.pt(x, y)})
	d.x, d.y = x, y
}

func (d *type1Draw) curveTo(x1, y1, x2, y2, x3, y3 float64) {
	d.open = true
	d.o.Segs.Push(font.Seg{Cubic: true, P0: d.pt(d.x, d.y), C: d.pt(x1, y1), C2: d.pt(x2, y2), P1: d.pt(x3, y3)})
	d.x, d.y = x3, y3
}

// closePath closes the contour; unlike PostScript's, it leaves the
// current point where it is, as FreeType's t1_decoder does.
func (d *type1Draw) closePath() {
	if d.open && (d.x != d.sx || d.y != d.sy) {
		x, y := d.x, d.y
		d.lineTo(d.sx, d.sy)
		d.x, d.y = x, y
	}
	d.open = false
}

// run interprets charstring cs at subroutine depth depth; it reports
// whether the glyph ended.
func (d *type1Draw) run(cs []byte, depth int, seac int) bool {
	if depth > 10 {
		return true
	}
	for i := 0; i < len(cs); {
		if d.ops++; d.ops > 1<<16 || d.o.Segs.Len() >= 1<<16 {
			return true
		}
		v := cs[i]
		i++
		switch {
		case v >= 32 && v <= 246:
			d.push(float64(int(v) - 139))
			continue
		case v >= 247 && v <= 250:
			if i >= len(cs) {
				return true
			}
			d.push(float64((int(v)-247)*256 + int(cs[i]) + 108))
			i++
			continue
		case v >= 251 && v <= 254:
			if i >= len(cs) {
				return true
			}
			d.push(float64(-(int(v)-251)*256 - int(cs[i]) - 108))
			i++
			continue
		case v == 255:
			if i+4 > len(cs) {
				return true
			}
			d.push(float64(int32(uint32(cs[i])<<24 | uint32(cs[i+1])<<16 | uint32(cs[i+2])<<8 | uint32(cs[i+3]))))
			i += 4
			continue
		}
		op := int(v)
		if v == 12 {
			if i >= len(cs) {
				return true
			}
			op = 32 + int(cs[i])
			i++
		}
		s := d.stack[:d.n]
		arg := func(k int) float64 {
			if k < len(s) {
				return s[k]
			}
			return 0
		}
		switch op {
		case 13: // hsbw
			d.sbx, d.width = arg(0), arg(1)
			d.x, d.y = d.ox+arg(0), d.oy
			d.sx, d.sy = d.x, d.y
		case 32 + 7: // sbw
			d.sbx, d.width = arg(0), arg(2)
			d.x, d.y = d.ox+arg(0), d.oy+arg(1)
			d.sx, d.sy = d.x, d.y
		case 21: // rmoveto
			d.moveTo(d.x+arg(0), d.y+arg(1))
		case 22: // hmoveto
			d.moveTo(d.x+arg(0), d.y)
		case 4: // vmoveto
			d.moveTo(d.x, d.y+arg(0))
		case 5: // rlineto
			d.lineTo(d.x+arg(0), d.y+arg(1))
		case 6: // hlineto
			d.lineTo(d.x+arg(0), d.y)
		case 7: // vlineto
			d.lineTo(d.x, d.y+arg(0))
		case 8: // rrcurveto
			x1, y1 := d.x+arg(0), d.y+arg(1)
			x2, y2 := x1+arg(2), y1+arg(3)
			d.curveTo(x1, y1, x2, y2, x2+arg(4), y2+arg(5))
		case 30: // vhcurveto
			x1, y1 := d.x, d.y+arg(0)
			x2, y2 := x1+arg(1), y1+arg(2)
			d.curveTo(x1, y1, x2, y2, x2+arg(3), y2)
		case 31: // hvcurveto
			x1, y1 := d.x+arg(0), d.y
			x2, y2 := x1+arg(1), y1+arg(2)
			d.curveTo(x1, y1, x2, y2, x2, y2+arg(3))
		case 9: // closepath
			d.closePath()
		case 10: // callsubr
			if d.n == 0 {
				return true
			}
			d.n--
			k := int(d.stack[d.n])
			if k >= 0 && k < len(d.t.subrs) {
				if d.run(d.t.subrs[k], depth+1, seac) {
					return true
				}
			}
			continue
		case 11: // return
			return false
		case 14: // endchar
			return true
		case 32 + 6: // seac
			if seac > 0 {
				return true
			}
			d.seac(arg(0), arg(1), arg(2), int(arg(3)), int(arg(4)), depth)
			return true
		case 32 + 12: // div
			if d.n >= 2 {
				a, b := d.stack[d.n-2], d.stack[d.n-1]
				d.n -= 2
				if b != 0 {
					d.push(a / b)
				} else {
					d.push(0)
				}
			}
			continue
		case 32 + 16: // callothersubr
			d.otherSubr()
			continue
		case 32 + 17: // pop
			if d.nps > 0 {
				d.nps--
				d.push(d.ps[d.nps])
			}
			continue
		case 32 + 33: // setcurrentpoint: after a flex, where it ended
			if !d.flex {
				d.x, d.y = d.ox+arg(0), d.oy+arg(1)
			}
		}
		d.n = 0
	}
	return false
}

// otherSubr runs the OtherSubrs a font's Subrs call (Type 1 §8): flex
// (0, 1, 2) drawn as its two curves, hint replacement (3) a no-op; the
// arguments of others come back to pop.
func (d *type1Draw) otherSubr() {
	if d.n < 2 {
		d.n = 0
		return
	}
	k, cnt := int(d.stack[d.n-1]), int(d.stack[d.n-2])
	d.n -= 2
	if cnt < 0 || cnt > d.n {
		d.n = 0
		return
	}
	args := d.stack[d.n-cnt : d.n]
	d.nps = 0
	switch k {
	case 1:
		d.flex, d.nflex = true, 0
		d.fx, d.fy = d.x, d.y
	case 2:
	case 0:
		if d.flex && d.nflex >= 7 {
			p := d.flexPts
			d.flex = false
			// p[0] is the reference point; p[1..6] the two curves'.
			d.x, d.y = d.fx, d.fy
			d.curveTo(p[1][0], p[1][1], p[2][0], p[2][1], p[3][0], p[3][1])
			d.curveTo(p[4][0], p[4][1], p[5][0], p[5][1], p[6][0], p[6][1])
		}
		d.flex = false
		d.ps[0], d.ps[1], d.nps = d.y-d.oy, d.x-d.ox, 2
	case 3:
		d.ps[0], d.nps = 3, 1
	default:
		for j := len(args) - 1; j >= 0 && d.nps < len(d.ps); j-- {
			d.ps[d.nps] = args[j]
			d.nps++
		}
	}
	d.n -= cnt
}

// seac draws standard-encoded base character bchar and accent achar over
// it, the accent's origin at (adx, ady) from the base's plus the
// composite's side bearing less the accent's (FreeType's
// t1operator_seac).
func (d *type1Draw) seac(asb, adx, ady float64, bchar, achar, depth int) {
	if bchar < 0 || bchar > 255 || achar < 0 || achar > 255 {
		return
	}
	b, okb := d.t.glyphs[standardEncoding[bchar]]
	a, oka := d.t.glyphs[standardEncoding[achar]]
	if !okb || !oka {
		return
	}
	sbx, w := d.sbx, d.width
	d.closePath()
	d.n = 0
	d.run(d.t.strings[b], depth+1, 1)
	d.closePath()
	d.n = 0
	d.ox, d.oy = adx+sbx-asb, ady
	d.run(d.t.strings[a], depth+1, 1)
	d.closePath()
	d.ox, d.oy = 0, 0
	d.sbx, d.width = sbx, w
}

// advance is glyph g's width from its hsbw or sbw, in thousandths of
// text space.
func (t *type1Font) advance(g uint16) float64 {
	if int(g) >= len(t.strings) {
		return 0
	}
	var st [4]float64
	n := 0
	cs := t.strings[g]
	for i := 0; i < len(cs) && n < len(st); {
		v := cs[i]
		i++
		switch {
		case v >= 32 && v <= 246:
			st[n] = float64(int(v) - 139)
		case v >= 247 && v <= 250 && i < len(cs):
			st[n] = float64((int(v)-247)*256 + int(cs[i]) + 108)
			i++
		case v >= 251 && v <= 254 && i < len(cs):
			st[n] = float64(-(int(v)-251)*256 - int(cs[i]) - 108)
			i++
		case v == 255 && i+4 <= len(cs):
			st[n] = float64(int32(uint32(cs[i])<<24 | uint32(cs[i+1])<<16 | uint32(cs[i+2])<<8 | uint32(cs[i+3])))
			i += 4
		case v == 13 && n >= 2:
			return st[1] * t.matrix[0] * 1000
		case v == 12 && i < len(cs) && cs[i] == 7 && n >= 3:
			return st[2] * t.matrix[0] * 1000
		default:
			return 0
		}
		n++
	}
	return 0
}

// unicodeGlyph is the glyph whose name stands for r, as FreeType's
// Unicode charmap of a Type 1 face finds it, or 0.
func (t *type1Font) unicodeGlyph(r rune) uint16 {
	if r == 0 {
		return 0
	}
	if t.runes == nil {
		t.runes = map[rune]uint16{}
		for g := len(t.names) - 1; g >= 0; g-- {
			if u := glyphRune(t.names[g]); u != 0 {
				t.runes[u] = uint16(g)
			}
		}
	}
	return t.runes[r]
}
