// Package ccitt decodes ITU-T T.4 (Group 3, one- and two-dimensional) and
// T.6 (Group 4) fax data, as PDF's CCITTFaxDecode filter (ISO 32000-1
// §7.4.6) and JBIG2's MMR coding use it. It recovers from bad data as
// PDFium's FaxDecoder does, so that damaged images draw as Chrome draws
// them.
package ccitt

import (
	"errors"
	"math/bits"
)

// MaxColumns is the widest row decoded, PDFium's kFaxMaxImageDimension.
const MaxColumns = 65535

var errParams = errors.New("ccitt: bad parameters")

// Params are a CCITTFaxDecode filter's parameters (ISO 32000-1 Table 11).
type Params struct {
	// K < 0 is Group 4, K = 0 Group 3 one-dimensional, K > 0 Group 3
	// with a tag bit before each row saying how it is coded.
	K                int
	Columns          int
	EndOfLine        bool
	EncodedByteAlign bool
	BlackIs1         bool
}

// Decode decodes src into dst, rows of stride bytes that hold the first
// 8*stride pixels of each p.Columns-pixel row, MSB first, 0 for black
// unless p.BlackIs1. It decodes up to len(dst)/stride rows and returns how
// many the data held: once the data ends (after any EOL codes) PDFium's
// decoder gives no more rows, and the rest of dst is left as it was. A row
// whose codes go wrong ends there, the rest of it white.
func Decode(dst []byte, stride int, src []byte, p Params) (int, error) {
	if p.Columns <= 0 || p.Columns > MaxColumns || stride <= 0 || stride > (p.Columns+7)/8 {
		return 0, errParams
	}
	rowBytes := (p.Columns + 7) / 8
	lines := make([]byte, 2*rowBytes)
	cur, ref := lines[:rowBytes], lines[rowBytes:]
	fill(ref, 0xff)
	d := decoder{src: src, n: 8 * len(src), columns: p.Columns}
	align := p.EncodedByteAlign
	rows := len(dst) / stride
	for y := range rows {
		d.skipEOL()
		if d.pos >= d.n {
			return y, nil
		}
		fill(cur, 0xff)
		switch {
		case p.K < 0:
			d.row2D(cur, ref)
		case p.K == 0:
			d.row1D(cur)
		default:
			if d.bit() {
				d.row1D(cur)
			} else {
				d.row2D(cur, ref)
			}
		}
		if p.K != 0 {
			copy(ref, cur)
		}
		if p.EndOfLine {
			d.skipEOL()
		}
		// Rows are byte aligned only while the fill bits are zero, as
		// PDFium's FaxDecoder::GetNextLine reads EncodedByteAlign.
		if align && d.pos < d.n {
			end := (d.pos + 7) &^ 7
			for i := d.pos; i < end; i++ {
				if d.src[i>>3]&(0x80>>(i&7)) != 0 {
					align = false
					break
				}
			}
			if align {
				d.pos = end
			}
		}
		out := dst[y*stride : (y+1)*stride]
		if p.BlackIs1 {
			for i := range out {
				out[i] = ^cur[i]
			}
		} else {
			copy(out, cur)
		}
	}
	return rows, nil
}

// DecodeG4 decodes height rows of width pixels of T.6 data from bit pos of
// src into dst, rows of stride bytes, 1 for white, as JBIG2's MMR coding
// asks (T.88 §6.2.6). Rows past the data are white. It returns the bit
// position after the last row, as PDFium's FaxModule::FaxG4Decode.
func DecodeG4(dst []byte, stride, width, height int, src []byte, pos int) (int, error) {
	rowBytes := (width + 7) / 8
	if width <= 0 || width > MaxColumns || height < 0 || stride < rowBytes || len(dst) < stride*height || pos < 0 {
		return pos, errParams
	}
	ref := make([]byte, rowBytes)
	fill(ref, 0xff)
	d := decoder{src: src, n: 8 * len(src), pos: pos, columns: width}
	for y := range height {
		cur := dst[y*stride : y*stride+rowBytes]
		fill(cur, 0xff)
		d.row2D(cur, ref)
		copy(ref, cur)
	}
	return d.pos, nil
}

type decoder struct {
	src     []byte
	pos, n  int // bits
	columns int
}

// peek is the next k bits (k <= 24), zero past the end.
func (d *decoder) peek(k int) uint32 {
	i := d.pos >> 3
	var v uint32
	if i >= 0 && i+4 <= len(d.src) {
		v = uint32(d.src[i])<<24 | uint32(d.src[i+1])<<16 | uint32(d.src[i+2])<<8 | uint32(d.src[i+3])
	} else {
		for j := range 4 {
			v <<= 8
			if i+j < len(d.src) {
				v |= uint32(d.src[i+j])
			}
		}
	}
	return v << (d.pos & 7) >> (32 - k)
}

func (d *decoder) bit() bool {
	b := d.peek(1) != 0
	d.pos++
	return b
}

// skipEOL skips an EOL code (eleven or more zeros and a one) or, if the
// data ends in zeros, the rest of the data.
func (d *decoder) skipEOL() {
	start := d.pos
	for d.pos < d.n {
		if d.pos&7 == 0 && d.src[d.pos>>3] == 0 {
			d.pos += 8
			continue
		}
		if d.bit() {
			if d.pos-start <= 11 {
				d.pos = start
			}
			return
		}
	}
}

// run reads one run of the colour's code table: false for a bad code or
// the data's end, which take the table's longest code's bits or the rest
// of the data, as PDFium's FaxGetRun reads bit by bit.
func (d *decoder) run(white bool) (int, bool) {
	t, k := blackTable, blackBits
	if white {
		t, k = whiteTable, whiteBits
	}
	total := 0
	for {
		if d.pos >= d.n {
			return 0, false
		}
		e := t[d.peek(k)]
		if e.n == 0 || d.pos+int(e.n) > d.n {
			d.pos = min(d.pos+k, d.n)
			return 0, false
		}
		d.pos += int(e.n)
		total += int(e.run)
		if total > d.columns {
			return 0, false
		}
		if e.run < 64 {
			return total, true
		}
	}
}

// row1D decodes a one-dimensional row (T.4 §4.1).
func (d *decoder) row1D(cur []byte) {
	white := true
	x := 0
	for d.pos < d.n {
		r, ok := d.run(white)
		if !ok {
			// A bad code skips to the next one bit, as FaxGet1DLine does.
			for d.pos < d.n {
				if d.bit() {
					return
				}
			}
			return
		}
		if !white {
			fillBlack(cur, d.columns, x, x+r)
		}
		x += r
		if x >= d.columns {
			return
		}
		white = !white
	}
}

// row2D decodes a two-dimensional row against reference row ref (T.4
// §4.2, T.6 §2.2), ending it where FaxG4GetRow does: at the row's end,
// a bad or EOL code, a changing element that goes backwards, or the
// data's end.
func (d *decoder) row2D(cur, ref []byte) {
	a0, white := -1, true
	for d.pos < d.n {
		e := modeTable[d.peek(7)]
		if d.pos+int(e.n) > d.n {
			d.pos = d.n
			return
		}
		d.pos += int(e.n)
		switch m := int(e.run); m {
		case modeHoriz:
			r1, ok := d.run(white)
			if !ok {
				return
			}
			a1 := a0 + r1
			if a0 < 0 {
				a1++
			}
			if !white {
				fillBlack(cur, d.columns, a0, a1)
			}
			r2, ok := d.run(!white)
			if !ok {
				return
			}
			a2 := a1 + r2
			if white {
				fillBlack(cur, d.columns, a1, a2)
			}
			a0 = a2
			if a0 >= d.columns {
				return
			}
		case modePass:
			_, b2 := d.b1b2(ref, a0, white)
			if !white {
				fillBlack(cur, d.columns, a0, b2)
			}
			if b2 >= d.columns {
				return
			}
			a0 = b2
		case modeExt:
			// An extension (uncompressed mode) is skipped, its three bits.
			d.pos += 3
		case modeEOL:
			d.pos += 5
			return
		default:
			b1, _ := d.b1b2(ref, a0, white)
			a1 := b1 + m - modeV - 3
			if !white {
				fillBlack(cur, d.columns, a0, a1)
			}
			if a1 >= d.columns || a0 >= a1 {
				return
			}
			a0, white = a1, !white
		}
	}
}

// b1b2 finds b1, the reference row's first changing element right of a0
// whose colour is not a0's, and b2, the next after it.
func (d *decoder) b1b2(ref []byte, a0 int, white bool) (int, int) {
	c := a0 < 0 || ref[a0>>3]&(0x80>>(a0&7)) != 0
	b1 := findBit(ref, d.columns, a0+1, !c)
	if b1 >= d.columns {
		return d.columns, d.columns
	}
	if c != white {
		b1 = findBit(ref, d.columns, b1+1, c)
		c = !c
		if b1 >= d.columns {
			return d.columns, d.columns
		}
	}
	return b1, findBit(ref, d.columns, b1+1, c)
}

// findBit is the first position from start below end whose bit is set
// (white) or clear, or end.
func findBit(row []byte, end, start int, set bool) int {
	if start >= end {
		return end
	}
	var flip byte
	if !set {
		flip = 0xff
	}
	i := start >> 3
	if b := (row[i] ^ flip) & (0xff >> (start & 7)); b != 0 {
		return min(i*8+bits.LeadingZeros8(b), end)
	}
	last := (end + 7) >> 3
	for i++; i < last; i++ {
		if b := row[i] ^ flip; b != 0 {
			return min(i*8+bits.LeadingZeros8(b), end)
		}
	}
	return end
}

// fillBlack clears the bits from x0 to x1, clipped to the row.
func fillBlack(row []byte, columns, x0, x1 int) {
	x0 = max(x0, 0)
	x1 = min(x1, columns)
	if x0 >= x1 {
		return
	}
	i, j := x0>>3, (x1-1)>>3
	lo := byte(0xff) >> (x0 & 7)
	hi := byte(0xff) << (7 - ((x1 - 1) & 7))
	if i == j {
		row[i] &^= lo & hi
		return
	}
	row[i] &^= lo
	for k := i + 1; k < j; k++ {
		row[k] = 0
	}
	row[j] &^= hi
}

func fill(b []byte, v byte) {
	for i := range b {
		b[i] = v
	}
}
