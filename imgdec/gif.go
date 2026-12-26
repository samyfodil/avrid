package imgdec

import (
	"encoding/binary"
	"errors"
)

// GIF (87a and 89a): the first frame, LZW decoded, with its color table and
// the transparency of its graphic control extension, composited onto a
// transparent canvas of the logical screen size (grown to fit the frame if
// the frame lies outside it). Indexes past the color table are opaque black.

var (
	errGIF      = errors.New("imgdec: corrupt GIF")
	errGIFNoPal = errors.New("imgdec: GIF has no color table")
	errLZW      = errors.New("imgdec: corrupt LZW data")
)

type gifInfo struct {
	pal   [256]uint32
	trans int // transparent index, or -1
}

func decodeGIF(src []byte, d *dst) (Image, error) {
	if len(src) < 13 {
		return Image{}, errTruncated
	}
	sw, sh := int(binary.LittleEndian.Uint16(src[6:])), int(binary.LittleEndian.Uint16(src[8:]))
	flags := src[10]
	pos := 13
	var g gifInfo
	g.trans = -1
	var global [256]uint32
	nGlobal := 0
	if flags&0x80 != 0 {
		nGlobal = 2 << (flags & 7)
		if pos+3*nGlobal > len(src) {
			return Image{}, errTruncated
		}
		readPalette(&global, src[pos:], nGlobal)
		pos += 3 * nGlobal
	}
	for {
		if pos >= len(src) {
			return Image{}, errTruncated
		}
		switch src[pos] {
		case 0x21:
			if pos+2 > len(src) {
				return Image{}, errTruncated
			}
			label := src[pos+1]
			pos += 2
			if label == 0xf9 && pos+6 <= len(src) && src[pos] == 4 {
				g.trans = -1
				if src[pos+1]&1 != 0 {
					g.trans = int(src[pos+4])
				}
			}
			var err error
			if pos, err = skipBlocks(src, pos); err != nil {
				return Image{}, err
			}
		case 0x2c:
			if pos+10 > len(src) {
				return Image{}, errTruncated
			}
			b := src[pos+1:]
			fx, fy := int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
			fw, fh := int(binary.LittleEndian.Uint16(b[4:])), int(binary.LittleEndian.Uint16(b[6:]))
			ff := b[8]
			pos += 10
			if ff&0x80 != 0 {
				n := 2 << (ff & 7)
				if pos+3*n > len(src) {
					return Image{}, errTruncated
				}
				for i := range g.pal {
					g.pal[i] = 0xff000000
				}
				readPalette(&g.pal, src[pos:], n)
				pos += 3 * n
			} else if nGlobal > 0 {
				g.pal = global
			} else {
				return Image{}, errGIFNoPal
			}
			if g.trans >= 0 {
				g.pal[g.trans] = 0
			}
			if fw == 0 || fh == 0 {
				return Image{}, errGIF
			}
			if err := d.alloc(max(sw, fx+fw), max(sh, fy+fh)); err != nil {
				return Image{}, err
			}
			if pos >= len(src) {
				return Image{}, errTruncated
			}
			lit := int(src[pos])
			if lit < 2 || lit > 8 {
				return Image{}, errLZW
			}
			data, err := gatherBlocks(d, src, pos+1)
			if err != nil {
				return Image{}, err
			}
			idx := d.bytes(fw*fh, lzwSlack)
			if err := lzwDecode(d, data, lit, idx); err != nil {
				return Image{}, err
			}
			stride := d.img.Stride()
			for r := range fh {
				y := fy + interlacedRow(r, fh, ff&0x40 != 0)
				o := y*stride + 4*fx
				out := d.pix[o : o+4*fw]
				expandPalette(out, idx[r*fw:r*fw+fw], &g.pal)
			}
			return d.finish()
		case 0x3b:
			return Image{}, errGIF
		default:
			return Image{}, errGIF
		}
	}
}

func readPalette(p *[256]uint32, b []byte, n int) {
	for i := range n {
		p[i] = uint32(b[3*i]) | uint32(b[3*i+1])<<8 | uint32(b[3*i+2])<<16 | 0xff000000
	}
	for i := n; i < 256; i++ {
		p[i] = 0xff000000
	}
}

// interlacedRow maps the r-th stored row of an h-row frame to its row.
func interlacedRow(r, h int, interlaced bool) int {
	if !interlaced {
		return r
	}
	for _, p := range [4][2]int{{0, 8}, {4, 8}, {2, 4}, {1, 2}} {
		n := (h - p[0] + p[1] - 1) / p[1]
		if r < n {
			return p[0] + r*p[1]
		}
		r -= n
	}
	return 0
}

// skipBlocks skips data sub-blocks up to and including the terminator.
func skipBlocks(src []byte, pos int) (int, error) {
	for {
		if pos >= len(src) {
			return 0, errTruncated
		}
		n := int(src[pos])
		pos += 1 + n
		if n == 0 {
			return pos, nil
		}
	}
}

// gatherBlocks joins the data sub-blocks at pos in scratch. A missing
// terminator at the end of the file is tolerated.
func gatherBlocks(d *dst, src []byte, pos int) ([]byte, error) {
	total := 0
	for p := pos; p < len(src) && src[p] != 0; p += 1 + int(src[p]) {
		total += min(int(src[p]), len(src)-p-1)
	}
	out := d.bytes(total, 0)[:0]
	for p := pos; p < len(src) && src[p] != 0; p += 1 + int(src[p]) {
		out = append(out, src[p+1:min(p+1+int(src[p]), len(src))]...)
	}
	return out, nil
}

// lzwTable is the GIF LZW string table. A code's string is always already
// in the output, the string decoded before its definition plus the first
// byte after it, so each code past the literals keeps where that is and
// how long, and decoding it copies those bytes.
type lzwTable struct {
	off    [4096]uint32
	length [4096]uint16
}

// lzwSlack is the room past out lzwDecode needs: it copies strings 8
// bytes at a time.
const lzwSlack = 8

// lzwDecode fills out, with lzwSlack bytes of room past it, from GIF LZW
// data with lit-bit literals. Codes after out is full are ignored; running
// out of codes first is an error.
func lzwDecode(d *dst, data []byte, lit int, out []byte) error {
	if cap(out)-len(out) < lzwSlack {
		panic("imgdec: lzwDecode without its room")
	}
	t := scratchOf[lzwTable](d)
	clear, eoi := 1<<lit, 1<<lit+1
	width := uint(lit + 1)
	next := eoi + 1
	prev := -1
	// The string prev decoded to: out[ps : ps+pn].
	ps, pn := 0, 0
	var bits uint64
	var nb uint
	pos, op := 0, 0
	room := out[:cap(out)]
	for op < len(out) {
		if nb < width {
			if pos+8 <= len(data) {
				bits |= binary.LittleEndian.Uint64(data[pos:]) << (nb & 63)
				pos += int(63-nb) >> 3
				nb |= 56
			} else {
				for nb <= 56 && pos < len(data) {
					bits |= uint64(data[pos]) << nb
					pos++
					nb += 8
				}
				if nb < width {
					return errTooLittle
				}
			}
		}
		code := int(bits & (1<<width - 1))
		bits >>= width
		nb -= width
		if code < clear {
			if prev >= 0 && next < 4096 {
				t.off[next], t.length[next] = uint32(ps), uint16(pn+1)
				next++
				if next == 1<<width && width < 12 {
					width++
				}
			}
			out[op] = byte(code)
			ps, pn, prev = op, 1, code
			op++
			continue
		}
		switch {
		case code == clear:
			width, next, prev = uint(lit+1), eoi+1, -1
			continue
		case code == eoi:
			return errTooLittle
		case prev < 0 || code > next || code == next && next == 4096:
			return errLZW
		}
		// A code not in the table yet (code == next) is prev's string
		// plus its own first byte.
		kwk := code == next
		if next < 4096 {
			t.off[next], t.length[next] = uint32(ps), uint16(pn+1)
			next++
			if next == 1<<width && width < 12 {
				width++
			}
		}
		src, n := int(t.off[code]), int(t.length[code])
		if kwk {
			n = pn
		}
		if k := len(out) - op; n >= k {
			// Only the first k bytes fit: prev's string covers them when
			// the code is not in the table yet.
			copy(out[op:], out[src:src+k])
			return nil
		}
		binary.LittleEndian.PutUint64(room[op:], binary.LittleEndian.Uint64(room[src:]))
		for i := 8; i < n; i += 8 {
			binary.LittleEndian.PutUint64(room[op+i:], binary.LittleEndian.Uint64(room[src+i:]))
		}
		if kwk {
			out[op+n] = out[src]
			n++
		}
		ps, pn, prev = op, n, code
		op += n
	}
	return nil
}
