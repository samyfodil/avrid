package jbig2

// bitmap is a 1-bit image, rows of stride bytes, MSB first, 1 for black.
type bitmap struct {
	w, h, stride int
	data         []byte
}

// Combination operators (T.88 §7.4.3.1.1, Table 18 and §6.4.9).
const (
	opOr = iota
	opAnd
	opXor
	opXnor
	opReplace
)

// composeOp is a region's combination operator from its flags, as
// PDFium's GetComposeOp: 4 is REPLACE, other values their low two bits.
func composeOp(flags int) int {
	if flags&7 == 4 {
		return opReplace
	}
	return flags & 3
}

func (b *bitmap) get(x, y int) int {
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return 0
	}
	return int(b.data[y*b.stride+x>>3]>>(7-x&7)) & 1
}

func (b *bitmap) set(x, y, v int) {
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return
	}
	m := byte(0x80) >> (x & 7)
	if v != 0 {
		b.data[y*b.stride+x>>3] |= m
	} else {
		b.data[y*b.stride+x>>3] &^= m
	}
}

// row is row y, or nil outside the bitmap.
func (b *bitmap) row(y int) []byte {
	if y < 0 || y >= b.h {
		return nil
	}
	return b.data[y*b.stride : (y+1)*b.stride]
}

func (b *bitmap) fill(v int) {
	f := byte(0)
	if v != 0 {
		f = 0xff
	}
	for i := range b.data {
		b.data[i] = f
	}
}

// byteAt is the 8 pixels from x (which may be negative or past the
// edge, read as 0) of row r, MSB first.
func byteAt(r []byte, x int) byte {
	if r == nil {
		return 0
	}
	i, sh := x>>3, uint(x&7)
	var hi, lo byte
	if i >= 0 && i < len(r) {
		hi = r[i]
	}
	if sh == 0 {
		return hi
	}
	if i+1 >= 0 && i+1 < len(r) {
		lo = r[i+1]
	}
	return hi<<sh | lo>>(8-sh)
}

// compose combines src into b with its top left at x, y, clipped to b
// (T.88 §6.4.5 and §7.4 combination operators). It returns the pixels it
// touched.
func (b *bitmap) compose(src *bitmap, x, y, op int) int {
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+src.w, b.w), min(y+src.h, b.h)
	if x0 >= x1 || y0 >= y1 {
		return 0
	}
	for dy := y0; dy < y1; dy++ {
		sr := src.data[(dy-y)*src.stride : (dy-y+1)*src.stride]
		// Bits of src past its width are not read: mask the last byte.
		dr := b.data[dy*b.stride:]
		for dx := x0 &^ 7; dx < x1; dx += 8 {
			m := byte(0xff)
			if dx < x0 {
				m >>= uint(x0 - dx)
			}
			if dx+8 > x1 {
				m &= 0xff << uint(dx+8-x1)
			}
			s := byteAt(sr, dx-x)
			d := dr[dx>>3]
			var v byte
			switch op {
			case opOr:
				v = d | s
			case opAnd:
				v = d & s
			case opXor:
				v = d ^ s
			case opXnor:
				v = ^(d ^ s)
			default:
				v = s
			}
			dr[dx>>3] = d&^m | v&m
		}
	}
	return (x1 - x0) * (y1 - y0)
}
