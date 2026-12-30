package imgdec

import (
	"encoding/binary"
	"errors"
	"slices"

	"github.com/samyfodil/avrid/kern"
)

// JPEG (ITU T.81, JFIF): baseline, extended and progressive Huffman DCT with
// 8-bit samples, restart markers, any integral sampling factors, grayscale,
// YCbCr, RGB, and Adobe CMYK and YCCK. Samples are reconstructed the way
// libjpeg does by default: the accurate integer IDCT (jidctint), fancy
// (triangle) upsampling for 2x chroma, and its fixed-point YCbCr to RGB.
// EXIF orientation is not applied. Truncated entropy data decodes as zeros,
// as in libjpeg.

var (
	errJPEG        = errors.New("imgdec: corrupt JPEG")
	errJPEGHuffman = errors.New("imgdec: bad JPEG Huffman code")
	errJPEGTable   = errors.New("imgdec: JPEG table missing")
	errJPEGNoFrame = errors.New("imgdec: JPEG has no image")
)

// natural maps zigzag order to natural order, padded so a corrupt run that
// steps past the end lands on 63 (as libjpeg does).
var natural = [64 + 16]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
	63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63,
}

const lookBits = kern.JPEGLookBits

// huffTable decodes codes of up to lookBits bits with one lookup (entry:
// length<<8 | symbol, 0 for longer codes) and longer ones canonically.
type huffTable struct {
	kern.JPEGTable
	ok bool
}

type jpegTabs struct {
	huff  [2][4]huffTable // DC, AC
	quant [4][64]uint16   // natural order
	qok   [4]bool
}

type jpegComp struct {
	id       byte
	h, v, tq int
	cw, ch   int // samples
	ss       int // DCT scaled size: the side of a block's samples
	sw, sh   int // samples at that size
	bw, bh   int // blocks covering the samples
	pw, ph   int // blocks in the MCU-padded plane
	plane    []byte
	coef     []int16 // progressive: every block; baseline: one MCU row
	pred     int32
	td, ta   int
	scanned  bool
}

type jpegDec struct {
	src          []byte
	d            dst
	t            *jpegTabs
	w, h, nc     int
	ow, oh       int // output size
	scale        int // the smallest DCT scaled size, 8 at full size
	comp         [4]jpegComp
	hmax, vmax   int
	mcusX, mcusY int
	frame        bool
	progressive  bool
	scans        int
	ri           int
	jfif, adobe  bool
	transform    byte
	br           bitReader
	eobrun       int
	// dry is set once a scan's data has run out: as libjpeg does, the rest
	// of the scan up to a restart marker is not decoded (baseline blocks
	// stay zero, progressive ones keep what earlier scans gave them).
	dry   bool
	probe *jpegProbe
}

// jpegProbe records, for tests, where a stream leaves what an encoder
// produces and decoders disagree.
type jpegProbe struct {
	maxCoef int32 // largest magnitude of a dequantized coefficient
	// invalid is set by an AC run past the block's end, in a baseline scan
	// an end-of-band run longer than one block, an end-of-band run past the
	// end of a scan, a code no table has, entropy-coded data that ends
	// early, or a component no scan codes.
	invalid  bool
	sampling [4][2]int
	bits     [4][64]int8 // successive approximation state, plus one
}

// progression marks the probe invalid for a progressive scan that does not
// follow the bits earlier scans left, as libjpeg's bogus progression check.
func (p *jpegProbe) progression(j *jpegDec, sc []*jpegComp, ss, se int, ah, al uint) {
	for i := range j.nc {
		c := &j.comp[i]
		if !slices.Contains(sc, c) {
			continue
		}
		bits := &p.bits[i]
		if ss > 0 && bits[0] == 0 {
			p.invalid = true
		}
		for k := ss; k <= se; k++ {
			if uint(max(bits[k]-1, 0)) != ah {
				p.invalid = true
			}
			bits[k] = int8(al) + 1
		}
	}
}

func decodeJPEG(src []byte, d dst) (Image, error) { return decodeJPEGProbe(src, d, nil, 8) }

func decodeJPEGProbe(src []byte, d dst, probe *jpegProbe, scale int) (Image, error) {
	j := jpegDec{src: src, d: d, probe: probe, scale: scale}
	j.t = scratchOf[jpegTabs](&j.d)
	pos := 2
	for {
		// Find the next marker, skipping fill bytes and anything else.
		for pos+1 < len(src) && (src[pos] != 0xff || src[pos+1] == 0xff || src[pos+1] == 0) {
			pos++
		}
		if pos+1 >= len(src) {
			break // no EOI: render what was decoded
		}
		m := src[pos+1]
		pos += 2
		if m == 0xd9 {
			break
		}
		if m >= 0xd0 && m <= 0xd7 || m == 0x01 {
			continue
		}
		if pos+2 > len(src) {
			break
		}
		n := int(binary.BigEndian.Uint16(src[pos:]))
		if n < 2 || pos+n > len(src) {
			return Image{}, errTruncated
		}
		seg := src[pos+2 : pos+n]
		pos += n
		var err error
		switch {
		case m == 0xc0 || m == 0xc1 || m == 0xc2:
			j.progressive = m == 0xc2
			err = j.sof(seg)
		case m >= 0xc3 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc:
			err = ErrUnsupported // lossless, arithmetic coding or hierarchical
		case m == 0xc4:
			err = j.dht(seg)
		case m == 0xdb:
			err = j.dqt(seg)
		case m == 0xdd:
			if len(seg) < 2 {
				err = errJPEG
			} else {
				j.ri = int(binary.BigEndian.Uint16(seg))
			}
		case m == 0xda:
			pos, err = j.scan(seg, pos)
		case m == 0xe0:
			if len(seg) >= 5 && string(seg[:5]) == "JFIF\x00" {
				j.jfif = true
			}
		case m == 0xee:
			if len(seg) >= 12 && string(seg[:5]) == "Adobe" {
				j.adobe, j.transform = true, seg[11]
			}
		}
		if err != nil {
			return Image{}, err
		}
	}
	if !j.frame || j.scans == 0 {
		return Image{}, errJPEGNoFrame
	}
	for i := range j.nc {
		c := &j.comp[i]
		if c.scanned {
			continue
		}
		// As in libjpeg, a component no scan codes is flat mid-gray.
		if !j.progressive {
			for k := range c.plane {
				c.plane[k] = 128
			}
		}
		if j.probe != nil {
			j.probe.invalid = true
		}
	}
	if j.progressive {
		for i := range j.nc {
			c := &j.comp[i]
			if !j.t.qok[c.tq] {
				return Image{}, errJPEGTable
			}
			stride := c.ss * c.pw
			for by := range c.ph {
				j.idct(c, c.plane[c.ss*by*stride:], stride, c.coef[by*c.pw*64:(by+1)*c.pw*64])
			}
		}
	}
	return j.output()
}

func (j *jpegDec) sof(b []byte) error {
	if j.frame {
		return errJPEG
	}
	if len(b) < 6 {
		return errJPEG
	}
	if b[0] != 8 {
		return ErrUnsupported
	}
	j.h, j.w, j.nc = int(binary.BigEndian.Uint16(b[1:])), int(binary.BigEndian.Uint16(b[3:])), int(b[5])
	if j.h == 0 {
		return ErrUnsupported // height defined by DNL
	}
	if j.nc != 1 && j.nc != 3 && j.nc != 4 || len(b) < 6+3*j.nc {
		return errJPEG
	}
	j.hmax, j.vmax = 1, 1
	mcu := [2]int{1, 1}
	for i := range j.nc {
		c := &j.comp[i]
		c.id, c.h, c.v, c.tq = b[6+3*i], int(b[7+3*i]>>4), int(b[7+3*i]&15), int(b[8+3*i])
		if c.h < 1 || c.h > 4 || c.v < 1 || c.v > 4 || c.tq > 3 {
			return errJPEG
		}
		for k := range i {
			if j.comp[k].id == c.id {
				return errJPEG
			}
		}
		mcu = [2]int{max(mcu[0], 8*c.h), max(mcu[1], 8*c.v)}
		if j.nc == 1 {
			c.h, c.v = 1, 1
		}
		j.hmax, j.vmax = max(j.hmax, c.h), max(j.vmax, c.v)
		if j.probe != nil {
			j.probe.sampling[i] = [2]int{c.h, c.v}
		}
	}
	if j.scale < 8 && (j.w%mcu[0] != 0 || j.h%mcu[1] != 0) {
		return ErrUnsupported
	}
	j.ow, j.oh = (j.w*j.scale+7)/8, (j.h*j.scale+7)/8
	if err := j.d.alloc(j.ow, j.oh); err != nil {
		return err
	}
	j.mcusX = (j.w + 8*j.hmax - 1) / (8 * j.hmax)
	j.mcusY = (j.h + 8*j.vmax - 1) / (8 * j.vmax)
	for i := range j.nc {
		c := &j.comp[i]
		// As libjpeg-turbo, a subsampled component scales up by its
		// IDCT rather than by upsampling where it can.
		c.ss = j.scale
		for c.ss < 8 && j.hmax*j.scale%(2*c.h*c.ss) == 0 && j.vmax*j.scale%(2*c.v*c.ss) == 0 {
			c.ss *= 2
		}
		if j.hmax%(c.h*c.ss/j.scale) != 0 || j.vmax%(c.v*c.ss/j.scale) != 0 {
			return ErrUnsupported
		}
		c.cw = (j.w*c.h + j.hmax - 1) / j.hmax
		c.ch = (j.h*c.v + j.vmax - 1) / j.vmax
		c.sw = (j.w*c.h*c.ss + 8*j.hmax - 1) / (8 * j.hmax)
		c.sh = (j.h*c.v*c.ss + 8*j.vmax - 1) / (8 * j.vmax)
		c.bw, c.bh = (c.cw+7)/8, (c.ch+7)/8
		c.pw, c.ph = j.mcusX*c.h, j.mcusY*c.v
		c.plane = j.d.bytes(c.ss*c.ss*c.pw*c.ph, 0)
		if j.progressive {
			c.coef = int16s(&j.d, 64*c.pw*c.ph)
		} else {
			c.coef = int16s(&j.d, 64*c.pw*c.v)
		}
	}
	j.frame = true
	return nil
}

func int16s(d *dst, n int) []int16 {
	b := d.bytes(2*n, 0)
	return unsafeInt16s(b)
}

func (j *jpegDec) dqt(b []byte) error {
	for len(b) > 0 {
		pq, tq := b[0]>>4, int(b[0]&15)
		if pq > 1 || tq > 3 {
			return errJPEG
		}
		n := 64 << pq
		if len(b) < 1+n {
			return errJPEG
		}
		q := &j.t.quant[tq]
		for k := range 64 {
			if pq == 0 {
				q[natural[k]] = uint16(b[1+k])
			} else {
				q[natural[k]] = binary.BigEndian.Uint16(b[1+2*k:])
			}
		}
		j.t.qok[tq] = true
		b = b[1+n:]
	}
	return nil
}

func (j *jpegDec) dht(b []byte) error {
	for len(b) > 0 {
		if len(b) < 17 {
			return errJPEG
		}
		tc, th := int(b[0]>>4), int(b[0]&15)
		if tc > 1 || th > 3 {
			return errJPEG
		}
		total := 0
		for _, c := range b[1:17] {
			total += int(c)
		}
		if total > 256 || len(b) < 17+total {
			return errJPEG
		}
		if err := buildJPEGHuffman(&j.t.huff[tc][th], b[1:17], b[17:17+total]); err != nil {
			return err
		}
		b = b[17+total:]
	}
	return nil
}

func buildJPEGHuffman(t *huffTable, counts, vals []byte) error {
	if !t.Build((*[16]uint8)(counts), vals) {
		return errJPEGHuffman
	}
	t.ok = true
	return nil
}

// bitReader reads entropy-coded data MSB first, unstuffing 0xFF00. At a
// marker or the end of the data it supplies zeros.
type bitReader struct {
	src    []byte
	pos    int
	bits   uint64 // next bits at the top
	nb     uint
	marker bool
	pad    uint // zero bits appended past the data
	bad    bool // a code matched no table entry
}

func (b *bitReader) fill() {
	for b.nb <= 56 {
		var c byte
		if !b.marker && b.pos < len(b.src) {
			c = b.src[b.pos]
			if c != 0xff {
				b.pos++
			} else if b.pos+1 < len(b.src) && b.src[b.pos+1] == 0 {
				b.pos += 2
			} else {
				b.marker, c = true, 0
				b.pad += 8
			}
		} else {
			b.marker = true
			b.pad += 8
		}
		b.bits |= uint64(c) << (56 - b.nb)
		b.nb += 8
	}
}

func (b *bitReader) take(n uint) int32 {
	if b.nb < n {
		b.fill()
	}
	v := int32(b.bits >> 32 >> (32 - n))
	b.bits <<= n
	b.nb -= n
	return v
}

// receive reads an s-bit magnitude category value (F.2.2.1 EXTEND).
func (b *bitReader) receive(s uint) int32 {
	if s == 0 {
		return 0
	}
	v := b.take(s)
	if v < 1<<(s-1) {
		v += -1<<s + 1
	}
	return v
}

func (b *bitReader) decode(t *huffTable) (uint8, error) {
	if b.nb < 32 {
		b.fill()
	}
	if e := t.Look[b.bits>>(64-lookBits)]; e != 0 {
		n := uint(e >> 8)
		b.bits <<= n
		b.nb -= n
		return uint8(e), nil
	}
	for l := lookBits + 1; l <= 16; l++ {
		code := int32(b.bits >> (64 - l))
		if code <= t.MaxCode[l] {
			b.bits <<= uint(l)
			b.nb -= uint(l)
			return t.Vals[uint8(code+t.Delta[l])], nil
		}
	}
	// As libjpeg: a code longer than 16 bits reads 17 and decodes as 0.
	b.bits <<= 17
	b.nb -= 17
	b.bad = true
	return 0, nil
}

// short reports whether bits past the end of the data have been read.
func (b *bitReader) short() bool { return b.pad > b.nb }

// nextMarker is the offset of the next marker at or after p that is not a
// restart marker, or len(src).
func nextMarker(src []byte, p int) int {
	for p+1 < len(src) {
		if src[p] == 0xff && src[p+1] != 0 && src[p+1] != 0xff && (src[p+1] < 0xd0 || src[p+1] > 0xd7) {
			return p
		}
		p++
	}
	return len(src)
}

// restart resynchronizes at a restart marker: buffered bits are dropped and
// the reader moves past the next marker if it is RSTn.
func (j *jpegDec) restart() {
	src, p := j.src, j.br.pos
	for p+1 < len(src) && !(src[p] == 0xff && src[p+1] != 0 && src[p+1] != 0xff) {
		p++
	}
	if p+1 < len(src) && src[p+1] >= 0xd0 && src[p+1] <= 0xd7 {
		p += 2
		j.dry = false
	}
	j.br = bitReader{src: src, pos: p}
	for i := range j.nc {
		j.comp[i].pred = 0
	}
	j.eobrun = 0
}

// scan decodes one scan whose header is b and whose entropy-coded data
// starts at pos, and returns the offset after it.
func (j *jpegDec) scan(b []byte, pos int) (int, error) {
	if !j.frame || len(b) < 1 {
		return 0, errJPEG
	}
	ns := int(b[0])
	if ns < 1 || ns > 4 || len(b) < 4+2*ns {
		return 0, errJPEG
	}
	var sc [4]*jpegComp
	for i := range ns {
		id, tt := b[1+2*i], b[2+2*i]
		for k := range j.nc {
			if j.comp[k].id == id {
				sc[i] = &j.comp[k]
			}
		}
		if sc[i] == nil {
			return 0, errJPEG
		}
		sc[i].td, sc[i].ta = int(tt>>4), int(tt&15)
		if sc[i].td > 3 || sc[i].ta > 3 {
			return 0, errJPEG
		}
	}
	ss, se, ah, al := int(b[1+2*ns]), int(b[2+2*ns]), uint(b[3+2*ns]>>4), uint(b[3+2*ns]&15)
	if j.progressive {
		if se > 63 || ss > se || ss == 0 && se != 0 || ss > 0 && ns != 1 || al > 13 || ah > 13 {
			return 0, errJPEG
		}
	} else {
		ss, se, ah, al = 0, 63, 0, 0
	}
	for i := range ns {
		c := sc[i]
		if ss == 0 && ah == 0 && !j.t.huff[0][c.td].ok || se > 0 && !j.t.huff[1][c.ta].ok {
			return 0, errJPEGTable
		}
		if !j.progressive && !j.t.qok[c.tq] {
			return 0, errJPEGTable
		}
		c.pred = 0
		c.scanned = true
	}
	j.scans++
	if j.progressive && j.probe != nil {
		j.probe.progression(j, sc[:ns], ss, se, ah, al)
	}
	j.br = bitReader{src: j.src, pos: pos}
	j.eobrun = 0
	j.dry = false

	block := func(c *jpegComp, bx, by int) error {
		var blk *[64]int16
		if j.progressive {
			blk = (*[64]int16)(c.coef[(by*c.pw+bx)*64:])
		} else {
			blk = (*[64]int16)(c.coef[((by%c.v)*c.pw+bx)*64:])
			clear(blk[:])
		}
		if j.dry {
			return nil
		}
		switch {
		case !j.progressive:
			return j.baseline(c, blk)
		case ss == 0 && ah == 0:
			return j.dcFirst(c, blk, al)
		case ss == 0:
			if j.br.take(1) != 0 {
				blk[0] |= 1 << al
			}
			return nil
		case ah == 0:
			return j.acFirst(c, blk, ss, se, al)
		default:
			return j.acRefine(c, blk, ss, se, al)
		}
	}

	mcu := 0
	if ns == 1 {
		c := sc[0]
		runs := j.progressive && (ss > 0 || ah == 0)
		for by := range c.bh {
			for bx := 0; bx < c.bw; {
				if j.ri > 0 && mcu > 0 && mcu%j.ri == 0 {
					j.restart()
				}
				if runs {
					n := c.bw - bx
					if j.ri > 0 {
						n = min(n, j.ri-mcu%j.ri)
					}
					k := j.run(c, by*c.pw+bx, n, ss, se, ah, al)
					bx, mcu = bx+k, mcu+k
					if k == n {
						continue
					}
				}
				mcu++
				if err := block(c, bx, by); err != nil {
					return 0, err
				}
				j.checkShort()
				bx++
			}
			if !j.progressive {
				stride := c.ss * c.pw
				j.idct(c, c.plane[c.ss*by*stride:], stride, c.coef[(by%c.v)*c.pw*64:((by%c.v)*c.pw+c.bw)*64])
			}
		}
	} else {
		for my := range j.mcusY {
			for mx := range j.mcusX {
				if j.ri > 0 && mcu > 0 && mcu%j.ri == 0 {
					j.restart()
				}
				mcu++
				for i := range ns {
					c := sc[i]
					for y := range c.v {
						for x := range c.h {
							if err := block(c, mx*c.h+x, my*c.v+y); err != nil {
								return 0, err
							}
						}
					}
				}
				j.checkShort()
			}
			if !j.progressive {
				for i := range ns {
					c := sc[i]
					stride := c.ss * c.pw
					for y := range c.v {
						by := my*c.v + y
						j.idct(c, c.plane[c.ss*by*stride:], stride, c.coef[y*c.pw*64:(y+1)*c.pw*64])
					}
				}
			}
		}
	}
	if j.eobrun > 0 && j.probe != nil {
		j.probe.invalid = true
	}
	return nextMarker(j.src, j.br.pos), nil
}

func (j *jpegDec) checkShort() {
	j.dry = j.dry || j.br.short()
	if j.probe != nil && (j.dry || j.br.bad) {
		j.probe.invalid = true
	}
}

func (j *jpegDec) baseline(c *jpegComp, blk *[64]int16) error {
	if br := &j.br; !br.marker {
		s := kern.JPEGBits{Bits: br.bits, NB: br.nb, Pos: br.pos}
		if kern.JPEGBlock(&s, br.src, &j.t.huff[0][c.td].JPEGTable, &j.t.huff[1][c.ta].JPEGTable, &c.pred, blk) {
			br.bits, br.nb, br.pos = s.Bits, s.NB, s.Pos
			return nil
		}
		clear(blk[:])
	}
	return j.baselineBits(c, blk)
}

// baselineBits is baseline with the bit reader, for what kern.JPEGBlock
// leaves to it: markers, the end of the data and bad codes.
func (j *jpegDec) baselineBits(c *jpegComp, blk *[64]int16) error {
	t := &j.t.huff[0][c.td]
	s, err := j.br.decode(t)
	if err != nil {
		return err
	}
	if s > 16 {
		return errJPEG
	}
	c.pred += j.br.receive(uint(s))
	blk[0] = int16(c.pred)
	t = &j.t.huff[1][c.ta]
	for k := 1; k < 64; k++ {
		rs, err := j.br.decode(t)
		if err != nil {
			return err
		}
		r, s := int(rs>>4), uint(rs&15)
		if s == 0 {
			if r != 15 {
				if r != 0 && j.probe != nil {
					j.probe.invalid = true
				}
				break
			}
			k += 15
			continue
		}
		k += r
		if k > 63 && j.probe != nil {
			j.probe.invalid = true
		}
		blk[natural[min(k, 79)]] = int16(j.br.receive(s))
	}
	return nil
}

// run decodes up to n blocks of a progressive scan of c alone, other than
// a DC refinement, from block b on with the kern kernels, and returns how
// many it decoded. Those leave the blocks they stop at to the bit reader.
func (j *jpegDec) run(c *jpegComp, b, n, ss, se int, ah, al uint) int {
	br := &j.br
	if j.dry || br.marker {
		return 0
	}
	s := kern.JPEGBits{Bits: br.bits, NB: br.nb, Pos: br.pos}
	coef := c.coef[64*b : 64*(b+n)]
	switch {
	case ss == 0:
		n = kern.JPEGDCFirst(&s, br.src, &j.t.huff[0][c.td].JPEGTable, &c.pred, al, coef)
	case ah == 0:
		n = kern.JPEGACFirst(&s, br.src, &j.t.huff[1][c.ta].JPEGTable, coef, ss, se, al, &j.eobrun)
	default:
		n = kern.JPEGACRefine(&s, br.src, &j.t.huff[1][c.ta].JPEGTable, coef, ss, se, al, &j.eobrun)
	}
	br.bits, br.nb, br.pos = s.Bits, s.NB, s.Pos
	return n
}

func (j *jpegDec) dcFirst(c *jpegComp, blk *[64]int16, al uint) error {
	if br := &j.br; !br.marker {
		s := kern.JPEGBits{Bits: br.bits, NB: br.nb, Pos: br.pos}
		if kern.JPEGDCFirst(&s, br.src, &j.t.huff[0][c.td].JPEGTable, &c.pred, al, blk[:]) == 1 {
			br.bits, br.nb, br.pos = s.Bits, s.NB, s.Pos
			return nil
		}
	}
	return j.dcFirstBits(c, blk, al)
}

// dcFirstBits is dcFirst with the bit reader.
func (j *jpegDec) dcFirstBits(c *jpegComp, blk *[64]int16, al uint) error {
	s, err := j.br.decode(&j.t.huff[0][c.td])
	if err != nil {
		return err
	}
	if s > 16 {
		return errJPEG
	}
	c.pred += j.br.receive(uint(s))
	blk[0] = int16(c.pred << al)
	return nil
}

func (j *jpegDec) acFirst(c *jpegComp, blk *[64]int16, ss, se int, al uint) error {
	if j.eobrun > 0 {
		j.eobrun--
		return nil
	}
	t := &j.t.huff[1][c.ta]
	for k := ss; k <= se; k++ {
		rs, err := j.br.decode(t)
		if err != nil {
			return err
		}
		r, s := int(rs>>4), uint(rs&15)
		if s == 0 {
			if r == 15 {
				k += 15
				continue
			}
			j.eobrun = 1<<r - 1
			if r > 0 {
				j.eobrun += int(j.br.take(uint(r)))
			}
			break
		}
		k += r
		if k > se && j.probe != nil {
			j.probe.invalid = true
		}
		blk[natural[min(k, 79)]] = int16(j.br.receive(s) << al)
	}
	return nil
}

func (j *jpegDec) acRefine(c *jpegComp, blk *[64]int16, ss, se int, al uint) error {
	p1, m1 := int16(1)<<al, int16(-1)<<al
	refine := func(z uint8) {
		if v := blk[z]; v != 0 && j.br.take(1) != 0 && v&p1 == 0 {
			if v >= 0 {
				blk[z] = v + p1
			} else {
				blk[z] = v + m1
			}
		}
	}
	k := ss
	if j.eobrun == 0 {
		t := &j.t.huff[1][c.ta]
		for ; k <= se; k++ {
			rs, err := j.br.decode(t)
			if err != nil {
				return err
			}
			r, s := int(rs>>4), int(rs&15)
			var v int16
			if s != 0 {
				v = m1
				if j.br.take(1) != 0 {
					v = p1
				}
			} else if r != 15 {
				j.eobrun = 1 << r
				if r > 0 {
					j.eobrun += int(j.br.take(uint(r)))
				}
				break
			}
			for k <= se {
				z := natural[k]
				if blk[z] != 0 {
					refine(z)
				} else {
					if r == 0 {
						break
					}
					r--
				}
				k++
			}
			if s != 0 && k <= se {
				blk[natural[k]] = v
			}
		}
	}
	if j.eobrun > 0 {
		for ; k <= se; k++ {
			refine(natural[k])
		}
		j.eobrun--
	}
	return nil
}

// compRow returns component c's samples for output row y, upsampled to the
// output's resolution, using buf if it must compute them. As in libjpeg,
// upsampling is fancy unless blocks are scaled to single samples.
func (j *jpegDec) compRow(c *jpegComp, buf []byte, y int) []byte {
	rh, rv := j.hmax/(c.h*c.ss/j.scale), j.vmax/(c.v*c.ss/j.scale)
	fancy := j.scale > 1
	stride := c.ss * c.pw
	row := func(r int) []byte {
		r = max(0, min(c.sh-1, r))
		return c.plane[r*stride : r*stride+c.sw]
	}
	if fancy && rv == 2 && (rh == 1 || rh == 2 && c.sw > 2) {
		near, far, bias := row(y/2), row(y/2-1), 1
		if y&1 != 0 {
			far, bias = row(y/2+1), 2
		}
		if rh == 1 {
			kern.UpsampleV2(buf[:c.sw], near, far, bias)
			return buf
		}
		kern.UpsampleH2V2(buf[:2*c.sw], near, far)
		return buf
	}
	src := row(y / rv)
	switch {
	case rh == 1:
		return src
	case fancy && rh == 2 && c.sw > 2:
		kern.UpsampleH2(buf[:2*c.sw], src)
		return buf
	}
	for i := range j.ow {
		buf[i] = src[i/rh]
	}
	return buf
}

func (j *jpegDec) output() (Image, error) {
	var bufs [4][]byte
	for i := range j.nc {
		bufs[i] = j.d.bytes(max(j.ow, 2*j.comp[i].sw), 0)
	}
	rgb := j.nc == 3 && !j.jfif && (j.adobe && j.transform == 0 || j.comp[0].id == 'R' && j.comp[1].id == 'G' && j.comp[2].id == 'B')
	ycck := j.nc == 4 && j.adobe && j.transform == 2
	var tmp []byte
	if ycck {
		tmp = j.d.bytes(4*j.ow, 0)
	}
	for y := range j.oh {
		var s [4][]byte
		for i := range j.nc {
			s[i] = j.compRow(&j.comp[i], bufs[i], y)[:j.ow]
		}
		out := j.d.row(y)
		switch {
		case j.nc == 1:
			for x, v := range s[0] {
				put(out[4*x:], gray(v))
			}
		case rgb:
			for x := range j.ow {
				put(out[4*x:], uint32(s[0][x])|uint32(s[1][x])<<8|uint32(s[2][x])<<16|0xff000000)
			}
		case j.nc == 3:
			kern.YCbCrToRGBA(out, s[0], s[1], s[2])
		case j.nc == 4 && j.d.cmyk:
			// libjpeg's CMYK output: YCCK made CMYK (ycck_cmyk_convert),
			// samples otherwise as stored.
			if ycck {
				kern.YCbCrToRGBA(tmp, s[0], s[1], s[2])
			}
			for x := range j.ow {
				o := out[4*x : 4*x+4 : 4*x+4]
				if ycck {
					o[0], o[1], o[2] = 255-tmp[4*x], 255-tmp[4*x+1], 255-tmp[4*x+2]
				} else {
					o[0], o[1], o[2] = s[0][x], s[1][x], s[2][x]
				}
				o[3] = s[3][x]
			}
		case ycck:
			kern.YCbCrToRGBA(tmp, s[0], s[1], s[2])
			for x := range j.ow {
				k := uint32(s[3][x])
				out[4*x] = byte(div255((255 - uint32(tmp[4*x])) * k))
				out[4*x+1] = byte(div255((255 - uint32(tmp[4*x+1])) * k))
				out[4*x+2] = byte(div255((255 - uint32(tmp[4*x+2])) * k))
				out[4*x+3] = 255
			}
		default:
			// Adobe CMYK is stored inverted: 255 is no ink.
			for x := range j.ow {
				k := uint32(s[3][x])
				out[4*x] = byte(div255(uint32(s[0][x]) * k))
				out[4*x+1] = byte(div255(uint32(s[1][x]) * k))
				out[4*x+2] = byte(div255(uint32(s[2][x]) * k))
				out[4*x+3] = 255
			}
		}
	}
	j.d.img.cmyk = j.nc == 4 && j.d.cmyk
	return j.d.finish()
}

// div255 is round(x/255) for x <= 65025.
func div255(x uint32) uint32 {
	x += 128
	return (x + x>>8) >> 8
}

func (j *jpegDec) idct(c *jpegComp, dst []byte, stride int, coef []int16) {
	q := &j.t.quant[c.tq]
	if j.probe != nil {
		for i, c := range coef {
			v := int32(c) * int32(q[i%64])
			j.probe.maxCoef = max(j.probe.maxCoef, v, -v)
		}
	}
	if c.ss == 8 {
		kern.IDCT(dst, stride, coef, q)
		return
	}
	for i := range len(coef) / 64 {
		idctReduced(dst[c.ss*i:], stride, (*[64]int16)(coef[64*i:]), q, c.ss)
	}
}

// The constants of libjpeg's reduced-size IDCTs (jidctred.c), scaled by
// 2^13.
const (
	fix0211 = 1730
	fix0509 = 4176
	fix0601 = 4926
	fix0720 = 5906
	fix0765 = 6270
	fix0850 = 6967
	fix0899 = 7373
	fix1061 = 8697
	fix1272 = 10426
	fix1451 = 11893
	fix1847 = 15137
	fix2172 = 17799
	fix2562 = 20995
	fix3624 = 29692
)

// idctReduced writes the s×s samples, s 4, 2 or 1, of a block's IDCT as
// libjpeg-turbo scales it (jpeg_idct_4x4, 2x2 and 1x1): dequantized
// products wrap to 16 bits and the column pass saturates to them, as its
// SIMD versions do, which agree with the C for valid input.
func idctReduced(dst []byte, stride int, blk *[64]int16, q *[64]uint16, s int) {
	const cb, p1 = 13, 2
	in := func(k int) int64 { return int64(int16(uint16(blk[k]) * q[k])) }
	descale := func(v int64, n uint) int64 { return (v + 1<<(n-1)) >> n }
	sample := func(v int64) byte { return byte(max(0, min(255, int64(sat16(v))+128))) }
	switch s {
	case 1:
		dst[0] = sample(descale(in(0), 3))
	case 2:
		var ws [16]int64
		for _, x := range [...]int{0, 1, 3, 5, 7} {
			t10 := in(x) << (cb + 2)
			t0 := -in(56+x)*fix0720 + in(40+x)*fix0850 - in(24+x)*fix1272 + in(8+x)*fix3624
			ws[x] = int64(sat16(descale(t10+t0, cb-p1+2)))
			ws[8+x] = int64(sat16(descale(t10-t0, cb-p1+2)))
		}
		for y := range 2 {
			w := ws[8*y:]
			t10 := w[0] << (cb + 2)
			t0 := -w[7]*fix0720 + w[5]*fix0850 - w[3]*fix1272 + w[1]*fix3624
			dst[y*stride] = sample(descale(t10+t0, cb+p1+3+2))
			dst[y*stride+1] = sample(descale(t10-t0, cb+p1+3+2))
		}
	case 4:
		var ws [32]int64
		for x := range 8 {
			if x == 4 {
				continue
			}
			t0 := in(x) << (cb + 1)
			t2 := in(16+x)*fix1847 - in(48+x)*fix0765
			t10, t12 := t0+t2, t0-t2
			z1, z2, z3, z4 := in(56+x), in(40+x), in(24+x), in(8+x)
			o0 := -z1*fix0211 + z2*fix1451 - z3*fix2172 + z4*fix1061
			o2 := -z1*fix0509 - z2*fix0601 + z3*fix0899 + z4*fix2562
			ws[x] = int64(sat16(descale(t10+o2, cb-p1+1)))
			ws[24+x] = int64(sat16(descale(t10-o2, cb-p1+1)))
			ws[8+x] = int64(sat16(descale(t12+o0, cb-p1+1)))
			ws[16+x] = int64(sat16(descale(t12-o0, cb-p1+1)))
		}
		for y := range 4 {
			w := ws[8*y:]
			t0 := w[0] << (cb + 1)
			t2 := w[2]*fix1847 - w[6]*fix0765
			t10, t12 := t0+t2, t0-t2
			o0 := -w[7]*fix0211 + w[5]*fix1451 - w[3]*fix2172 + w[1]*fix1061
			o2 := -w[7]*fix0509 - w[5]*fix0601 + w[3]*fix0899 + w[1]*fix2562
			d := dst[y*stride:]
			d[0] = sample(descale(t10+o2, cb+p1+3+1))
			d[3] = sample(descale(t10-o2, cb+p1+3+1))
			d[1] = sample(descale(t12+o0, cb+p1+3+1))
			d[2] = sample(descale(t12-o0, cb+p1+3+1))
		}
	}
}

func sat16(v int64) int16 { return int16(max(-32768, min(32767, v))) }
