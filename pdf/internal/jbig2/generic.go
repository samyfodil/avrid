package jbig2

import "github.com/samyfodil/avrid/pdf/internal/ccitt"

// generic holds a generic region decoding procedure's parameters (T.88
// §6.2.2, Table 2).
type generic struct {
	w, h     int
	template int
	tpgdon   bool
	at       [8]int // AT pixels' x, y
	skip     *bitmap
}

// SLTP's contexts (T.88 §6.2.5.7, Figures 8 to 11).
var tpContext = [4]int{0x9b25, 0x0795, 0x00e5, 0x0195}

func contextSize(template int) int {
	return [4]int{65536, 8192, 1024, 1024}[template]
}

func px(r []byte, x, w int) uint32 {
	if r == nil || x < 0 || x >= w {
		return 0
	}
	return uint32(r[x>>3]>>(7-x&7)) & 1
}

// decodeArith decodes a generic region with arithmetic coding (T.88
// §6.2.5). Its context's bits, from bit 0, are the row's pixels left of
// the current one, nearest first, the first AT pixel, the row above's
// pixels right to left, the second and third AT pixels (template 0), the
// row two above's right to left, and the fourth AT pixel: the order whose
// values T.88's SLTP contexts give. It returns the rows it finished: all
// but the one it was in if the data ended first (PDFium's IsComplete).
func (c *ctx) decodeArith(d *arith, g *generic, cxs []cx) (*bitmap, int, error) {
	b, err := c.newBitmap(g.w, g.h)
	if err != nil {
		return nil, 0, err
	}
	var curN, row1N, row1Ahead, row2N, row2Ahead int
	switch g.template {
	case 0:
		curN, row1N, row1Ahead, row2N, row2Ahead = 4, 5, 2, 3, 1
	case 1:
		curN, row1N, row1Ahead, row2N, row2Ahead = 3, 5, 2, 4, 2
	case 2:
		curN, row1N, row1Ahead, row2N, row2Ahead = 2, 4, 1, 3, 1
	default:
		curN, row1N, row1Ahead = 4, 5, 1
	}
	at1 := curN
	row1Sh := at1 + 1
	at2 := row1Sh + row1N
	row2Sh := at2
	if g.template == 0 {
		row2Sh += 2
	}
	at4 := row2Sh + row2N
	curMask := uint32(1)<<curN - 1
	row1Mask := uint32(1)<<row1N - 1
	row2Mask := uint32(1)<<row2N - 1
	w := g.w
	ltp := 0
	for y := range g.h {
		row := b.row(y)
		if g.tpgdon {
			if d.done {
				return b, y, nil
			}
			ltp ^= d.decode(&cxs[tpContext[g.template]])
			if ltp != 0 {
				if y > 0 {
					copy(row, b.row(y-1))
				}
				continue
			}
		}
		r1, r2 := b.row(y-1), b.row(y-2)
		ra := [4][]byte{b.row(y + g.at[1]), b.row(y + g.at[3]), b.row(y + g.at[5]), b.row(y + g.at[7])}
		var skip []byte
		if g.skip != nil {
			skip = g.skip.row(y)
		}
		var w1, w2, cur uint32
		for i := 0; i <= row1Ahead; i++ {
			w1 = w1<<1 | px(r1, i, w)
		}
		if row2N > 0 {
			for i := 0; i <= row2Ahead; i++ {
				w2 = w2<<1 | px(r2, i, w)
			}
		}
		if err := c.spend(w); err != nil {
			return nil, 0, err
		}
		for x := range w {
			v := 0
			if skip == nil || px(skip, x, g.skip.w) == 0 {
				ctx := cur | w1<<row1Sh | w2<<row2Sh
				ctx |= px(ra[0], x+g.at[0], w) << at1
				if g.template == 0 {
					ctx |= px(ra[1], x+g.at[2], w)<<at2 | px(ra[2], x+g.at[4], w)<<(at2+1) | px(ra[3], x+g.at[6], w)<<at4
				}
				if d.done {
					return b, y, nil
				}
				v = d.decode(&cxs[ctx])
				if v != 0 {
					row[x>>3] |= 0x80 >> (x & 7)
				}
			}
			cur = (cur<<1 | uint32(v)) & curMask
			w1 = (w1<<1 | px(r1, x+row1Ahead+1, w)) & row1Mask
			if row2N > 0 {
				w2 = (w2<<1 | px(r2, x+row2Ahead+1, w)) & row2Mask
			}
		}
	}
	return b, g.h, nil
}

// decodeMMR decodes a generic region coded with MMR (T.88 §6.2.6) from
// s's bit position, leaving s after its last row, as PDFium's
// StartDecodeMMR.
func (c *ctx) decodeMMR(s *stream, w, h int) (*bitmap, error) {
	b, err := c.newBitmap(w, h)
	if err != nil {
		return nil, err
	}
	end, err := ccitt.DecodeG4(b.data, b.stride, w, h, s.b, s.bitPos())
	if err != nil {
		return nil, errData
	}
	for i := range b.data {
		b.data[i] = ^b.data[i]
	}
	s.setBitPos(end)
	return b, nil
}

// refinement holds a generic refinement region decoding procedure's
// parameters (T.88 §6.3.2, Table 6).
type refinement struct {
	w, h     int
	template int
	ref      *bitmap
	dx, dy   int
	tpgron   bool
	at       [4]int
}

func refContextSize(template int) int {
	if template != 0 {
		return 1024
	}
	return 8192
}

// decodeRefine decodes a generic refinement region (T.88 §6.3.5), its
// context bits in the order of PDFium's CJBig2_GRRDProc, which T.88's
// TPGRON contexts (0x0010, 0x0008) fix. It fails if the data ends first.
func (c *ctx) decodeRefine(d *arith, g *refinement, cxs []cx) (*bitmap, error) {
	if !validSize(g.w, g.h) {
		return &bitmap{}, nil
	}
	b, err := c.newBitmap(g.w, g.h)
	if err != nil {
		return nil, err
	}
	ref, dx, dy := g.ref, g.dx, g.dy
	context := func(x, y int) int {
		rx, ry := x-dx, y-dy
		if g.template == 0 {
			return ref.get(rx+1, ry+1) | ref.get(rx, ry+1)<<1 | ref.get(rx-1, ry+1)<<2 |
				ref.get(rx+1, ry)<<3 | ref.get(rx, ry)<<4 | ref.get(rx-1, ry)<<5 |
				ref.get(rx+1, ry-1)<<6 | ref.get(rx, ry-1)<<7 |
				ref.get(rx+g.at[2], ry+g.at[3])<<8 |
				b.get(x-1, y)<<9 | b.get(x+1, y-1)<<10 | b.get(x, y-1)<<11 |
				b.get(x+g.at[0], y+g.at[1])<<12
		}
		return ref.get(rx+1, ry+1) | ref.get(rx, ry+1)<<1 |
			ref.get(rx+1, ry)<<2 | ref.get(rx, ry)<<3 | ref.get(rx-1, ry)<<4 |
			ref.get(rx, ry-1)<<5 |
			b.get(x-1, y)<<6 | b.get(x+1, y-1)<<7 | b.get(x, y-1)<<8 | b.get(x-1, y-1)<<9
	}
	tp := 0x0010
	if g.template != 0 {
		tp = 0x0008
	}
	ltp := 0
	for y := range g.h {
		if g.tpgron {
			if d.done {
				return nil, errData
			}
			ltp ^= d.decode(&cxs[tp])
		}
		if err := c.spend(g.w); err != nil {
			return nil, err
		}
		for x := range g.w {
			if ltp != 0 {
				// Typical prediction reads the reference without its
				// offsets, as PDFium's TypicalPrediction.
				v := ref.get(x, y)
				if typical(ref, x, y, v) {
					b.set(x, y, v)
					continue
				}
			}
			if d.done {
				return nil, errData
			}
			b.set(x, y, d.decode(&cxs[context(x, y)]))
		}
	}
	return b, nil
}

func typical(ref *bitmap, x, y, v int) bool {
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if ref.get(x+dx, y+dy) != v {
				return false
			}
		}
	}
	return true
}
