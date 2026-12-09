package imgdec

import (
	"encoding/binary"
	"errors"

	"github.com/samyfodil/avrid/inflate"
	"github.com/samyfodil/avrid/kern"
)

// PNG (W3C PNG Third Edition). Every color type and bit depth, PLTE and
// tRNS, Adam7 interlacing; gAMA, cHRM, sRGB and iCCP are ignored, as are
// APNG's animation chunks (the default image is the IDAT one). Chunk CRCs
// are checked with a slicing-by-8 table.

const pngSig = "\x89PNG\r\n\x1a\n"

var (
	errPNGChunk = errors.New("imgdec: bad PNG chunk")
	errPNGCRC   = errors.New("imgdec: PNG chunk CRC mismatch")
	errPNGIHDR  = errors.New("imgdec: bad PNG header")
	errPNGOrder = errors.New("imgdec: PNG chunks out of order")
	errPNGNoPal = errors.New("imgdec: PNG palette missing")
	errPNGTRNS  = errors.New("imgdec: bad PNG tRNS chunk")
	errPNGFilt  = errors.New("imgdec: bad PNG filter type")
	errPNGNoDat = errors.New("imgdec: PNG has no image data")
)

const (
	ctGray      = 0
	ctRGB       = 2
	ctPalette   = 3
	ctGrayAlpha = 4
	ctRGBA      = 6
)

type pngInfo struct {
	w, h          int
	depth, ct     int
	interlaced    bool
	npal          int
	pal           [256]uint32 // premultiplied RGBA, r in the low byte
	hasTRNS       bool
	trns          [6]byte
	idat0, idatN  int // first IDAT chunk's offset, number of IDAT chunks
	idatLen       int // total IDAT payload
	channels, bpp int // bpp: bytes per complete pixel for filtering, at least 1
	straight      bool
}

func decodePNG(src []byte, d *dst) (Image, error) {
	p := pngInfo{straight: d.straight}
	if err := p.parse(src); err != nil {
		return Image{}, err
	}
	if err := d.alloc(p.w, p.h); err != nil {
		return Image{}, err
	}

	// The zlib stream: a single IDAT's payload in place, or the run of IDATs
	// joined in scratch.
	var z []byte
	if p.idatN == 1 {
		n := int(binary.BigEndian.Uint32(src[p.idat0:]))
		z = src[p.idat0+8 : p.idat0+8+n]
	} else {
		z = d.bytes(p.idatLen, 0)[:0]
		for off, k := p.idat0, 0; k < p.idatN; k++ {
			n := int(binary.BigEndian.Uint32(src[off:]))
			z = append(z, src[off+8:off+8+n]...)
			off += 12 + n
		}
	}

	bits := p.depth * p.channels
	total := 0
	maxRow := 0
	for pass := range p.passes() {
		pw, ph := p.passSize(pass)
		if pw == 0 || ph == 0 {
			continue
		}
		rb := (pw*bits + 7) / 8
		total += ph * (1 + rb)
		maxRow = max(maxRow, rb)
	}
	raw := d.bytes(total, 8)
	if err := inflate.Zlib(z, raw, scratchOf[inflate.Tables](d)); err != nil {
		return Image{}, err
	}

	zero := d.bytes(maxRow, 0)
	off := 0
	stride := d.img.Stride()
	for pass := range p.passes() {
		pw, ph := p.passSize(pass)
		if pw == 0 || ph == 0 {
			continue
		}
		rb := (pw*bits + 7) / 8
		prev := zero[:rb]
		x0, y0, dx, dy := adam7(pass, p.interlaced)
		for r := range ph {
			ft := raw[off]
			row := raw[off+1 : off+1+rb]
			off += 1 + rb
			switch ft {
			case 0:
			case 1:
				kern.UnfilterSub(row, p.bpp)
			case 2:
				kern.UnfilterUp(row, prev)
			case 3:
				kern.UnfilterAverage(row, prev, p.bpp)
			case 4:
				kern.UnfilterPaeth(row, prev, p.bpp)
			default:
				return Image{}, errPNGFilt
			}
			prev = row
			y := y0 + r*dy
			o := y*stride + 4*x0
			p.convert(row, d.pix[o:y*stride+4*p.w], pw, 4*dx)
			if !p.interlaced && p.hasAlpha() && !p.straight {
				kern.Premultiply(d.pix[y*stride : y*stride+4*p.w])
			}
		}
	}
	if p.interlaced && p.hasAlpha() && !p.straight {
		for y := range p.h {
			kern.Premultiply(d.row(y))
		}
	}
	return d.finish()
}

func (p *pngInfo) hasAlpha() bool { return p.ct == ctGrayAlpha || p.ct == ctRGBA }

func (p *pngInfo) passes() int {
	if p.interlaced {
		return 7
	}
	return 1
}

func adam7(pass int, interlaced bool) (x0, y0, dx, dy int) {
	if !interlaced {
		return 0, 0, 1, 1
	}
	a := [7][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}[pass]
	return a[0], a[1], a[2], a[3]
}

func (p *pngInfo) passSize(pass int) (int, int) {
	x0, y0, dx, dy := adam7(pass, p.interlaced)
	return (p.w - x0 + dx - 1) / dx, (p.h - y0 + dy - 1) / dy
}

// parse walks the chunks, checking CRCs and order, and records the header,
// palette, transparency and where the image data is.
func (p *pngInfo) parse(src []byte) error {
	pos := 8
	seenIDAT, idatDone := false, false
	for {
		if pos+12 > len(src) {
			if idatDone || seenIDAT {
				break // missing IEND: the image data is complete
			}
			return errTruncated
		}
		n := int(binary.BigEndian.Uint32(src[pos:]))
		if n > 0x7fffffff || n > len(src)-pos-12 {
			if seenIDAT {
				break
			}
			return errTruncated
		}
		typ := string(src[pos+4 : pos+8])
		data := src[pos+8 : pos+8+n]
		if crc32(src[pos+4:pos+8+n]) != binary.BigEndian.Uint32(src[pos+8+n:]) {
			return errPNGCRC
		}
		if pos == 8 && typ != "IHDR" {
			return errPNGOrder
		}
		if seenIDAT && typ != "IDAT" {
			idatDone = true
		}
		switch typ {
		case "IHDR":
			if pos != 8 {
				return errPNGOrder
			}
			if err := p.header(data); err != nil {
				return err
			}
		case "PLTE":
			if seenIDAT || n%3 != 0 || n == 0 || n > 3*256 {
				return errPNGChunk
			}
			if p.ct == ctPalette || p.ct == ctRGB || p.ct == ctRGBA {
				p.npal = n / 3
				for i := range p.npal {
					p.pal[i] = uint32(data[3*i]) | uint32(data[3*i+1])<<8 | uint32(data[3*i+2])<<16 | 0xff000000
				}
			}
		case "tRNS":
			if seenIDAT {
				return errPNGOrder
			}
			if err := p.transparency(data); err != nil {
				return err
			}
		case "IDAT":
			if idatDone {
				break // a second run of IDATs is ignored
			}
			if !seenIDAT {
				if p.ct == ctPalette && p.npal == 0 {
					return errPNGNoPal
				}
				seenIDAT, p.idat0 = true, pos
			}
			p.idatN++
			p.idatLen += n
		case "IEND":
			if !seenIDAT {
				return errPNGNoDat
			}
			return p.premultiplyPalette()
		}
		pos += 12 + n
	}
	if !seenIDAT {
		return errPNGNoDat
	}
	return p.premultiplyPalette()
}

func (p *pngInfo) header(b []byte) error {
	if len(b) != 13 {
		return errPNGIHDR
	}
	w, h := binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:])
	if w == 0 || h == 0 || w > 1<<31-1 || h > 1<<31-1 {
		return errPNGIHDR
	}
	if w > MaxSide || h > MaxSide {
		return ErrTooLarge
	}
	p.w, p.h, p.depth, p.ct = int(w), int(h), int(b[8]), int(b[9])
	if b[10] != 0 || b[11] != 0 || b[12] > 1 {
		return errPNGIHDR
	}
	p.interlaced = b[12] == 1
	ok := false
	switch p.ct {
	case ctGray:
		ok, p.channels = p.depth == 1 || p.depth == 2 || p.depth == 4 || p.depth == 8 || p.depth == 16, 1
	case ctRGB:
		ok, p.channels = p.depth == 8 || p.depth == 16, 3
	case ctPalette:
		ok, p.channels = p.depth == 1 || p.depth == 2 || p.depth == 4 || p.depth == 8, 1
	case ctGrayAlpha:
		ok, p.channels = p.depth == 8 || p.depth == 16, 2
	case ctRGBA:
		ok, p.channels = p.depth == 8 || p.depth == 16, 4
	}
	if !ok {
		return errPNGIHDR
	}
	p.bpp = max(1, p.depth*p.channels/8)
	for i := range p.pal {
		p.pal[i] = 0xff000000
	}
	return nil
}

func (p *pngInfo) transparency(b []byte) error {
	switch p.ct {
	case ctGray:
		if len(b) != 2 {
			return errPNGTRNS
		}
	case ctRGB:
		if len(b) != 6 {
			return errPNGTRNS
		}
	case ctPalette:
		if len(b) > 256 {
			return errPNGTRNS
		}
		for i, a := range b {
			p.pal[i] = p.pal[i]&0xffffff | uint32(a)<<24
		}
		p.npal = max(p.npal, len(b))
		return nil
	default:
		return nil
	}
	p.hasTRNS = true
	copy(p.trns[:], b)
	return nil
}

func (p *pngInfo) premultiplyPalette() error {
	if p.ct != ctPalette || p.straight {
		return nil
	}
	var px [256 * 4]byte
	for i, c := range p.pal {
		binary.LittleEndian.PutUint32(px[4*i:], c)
	}
	kern.Premultiply(px[:])
	for i := range p.pal {
		p.pal[i] = binary.LittleEndian.Uint32(px[4*i:])
	}
	return nil
}

// convert writes n pixels of an unfiltered row to out as RGBA, step bytes
// apart. Colors with alpha are left straight (the caller premultiplies);
// palette entries are premultiplied already, and tRNS-transparent pixels are
// written as zero.
func (p *pngInfo) convert(row, out []byte, n, step int) {
	switch p.ct {
	case ctGray:
		switch p.depth {
		case 16:
			ty := uint16(p.trns[0])<<8 | uint16(p.trns[1])
			for i, j := 0, 0; i < n; i, j = i+1, j+step {
				v := row[2*i]
				if p.hasTRNS && uint16(v)<<8|uint16(row[2*i+1]) == ty {
					put(out[j:], 0)
				} else {
					put(out[j:], gray(v))
				}
			}
		case 8:
			ty := p.trns[1]
			for i, j := 0, 0; i < n; i, j = i+1, j+step {
				v := row[i]
				if p.hasTRNS && v == ty {
					put(out[j:], 0)
				} else {
					put(out[j:], gray(v))
				}
			}
		default:
			scale := [...]byte{1: 255, 2: 85, 4: 17}[p.depth]
			ty := p.trns[1] * scale
			ppb, mask := 8/p.depth, byte(1<<p.depth-1)
			for i, j := 0, 0; i < n; i, j = i+1, j+step {
				v := (row[i/ppb] >> (8 - p.depth*(i%ppb+1)) & mask) * scale
				if p.hasTRNS && v == ty {
					put(out[j:], 0)
				} else {
					put(out[j:], gray(v))
				}
			}
		}
	case ctRGB:
		if p.depth == 8 {
			tr, tg, tb := p.trns[1], p.trns[3], p.trns[5]
			for i, j := 0, 0; i < n; i, j = i+1, j+step {
				r, g, b := row[3*i], row[3*i+1], row[3*i+2]
				if p.hasTRNS && r == tr && g == tg && b == tb {
					put(out[j:], 0)
				} else {
					put(out[j:], uint32(r)|uint32(g)<<8|uint32(b)<<16|0xff000000)
				}
			}
			return
		}
		for i, j := 0, 0; i < n; i, j = i+1, j+step {
			s := row[6*i : 6*i+6]
			if p.hasTRNS && string(s) == string(p.trns[:]) {
				put(out[j:], 0)
			} else {
				put(out[j:], uint32(s[0])|uint32(s[2])<<8|uint32(s[4])<<16|0xff000000)
			}
		}
	case ctPalette:
		if p.depth == 8 {
			for i, j := 0, 0; i < n; i, j = i+1, j+step {
				put(out[j:], p.pal[row[i]])
			}
			return
		}
		ppb, mask := 8/p.depth, byte(1<<p.depth-1)
		for i, j := 0, 0; i < n; i, j = i+1, j+step {
			put(out[j:], p.pal[row[i/ppb]>>(8-p.depth*(i%ppb+1))&mask])
		}
	case ctGrayAlpha:
		k := p.depth / 8
		for i, j := 0, 0; i < n; i, j = i+1, j+step {
			v, a := row[2*k*i], row[2*k*i+k]
			put(out[j:], uint32(v)*0x10101|uint32(a)<<24)
		}
	case ctRGBA:
		if p.depth == 8 {
			if step == 4 {
				copy(out[:4*n], row[:4*n])
				return
			}
			for i, j := 0, 0; i < n; i, j = i+1, j+step {
				copy(out[j:j+4], row[4*i:4*i+4])
			}
			return
		}
		for i, j := 0, 0; i < n; i, j = i+1, j+step {
			s := row[8*i : 8*i+8]
			put(out[j:], uint32(s[0])|uint32(s[2])<<8|uint32(s[4])<<16|uint32(s[6])<<24)
		}
	}
}

func gray(v byte) uint32 { return uint32(v)*0x10101 | 0xff000000 }

func put(b []byte, c uint32) { binary.LittleEndian.PutUint32(b, c) }

// crcTable is CRC-32 (IEEE) for slicing by 8: crcTable[k][b] is the CRC of
// byte b followed by k zero bytes.
var crcTable [8][256]uint32

func init() {
	for i := range 256 {
		c := uint32(i)
		for range 8 {
			if c&1 != 0 {
				c = c>>1 ^ 0xedb88320
			} else {
				c >>= 1
			}
		}
		crcTable[0][i] = c
	}
	for i := range 256 {
		c := crcTable[0][i]
		for k := 1; k < 8; k++ {
			c = crcTable[0][c&0xff] ^ c>>8
			crcTable[k][i] = c
		}
	}
}

func crc32(b []byte) uint32 {
	c := ^uint32(0)
	for len(b) >= 8 {
		c ^= binary.LittleEndian.Uint32(b)
		hi := binary.LittleEndian.Uint32(b[4:])
		c = crcTable[7][c&0xff] ^ crcTable[6][c>>8&0xff] ^ crcTable[5][c>>16&0xff] ^ crcTable[4][c>>24] ^
			crcTable[3][hi&0xff] ^ crcTable[2][hi>>8&0xff] ^ crcTable[1][hi>>16&0xff] ^ crcTable[0][hi>>24]
		b = b[8:]
	}
	for _, x := range b {
		c = crcTable[0][byte(c)^x] ^ c>>8
	}
	return ^c
}
