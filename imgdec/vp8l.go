package imgdec

import "math/bits"

// vp8lBits reads VP8L's bit stream, least significant bit first, with
// zeros past the end of the data counted in pad.
type vp8lBits struct {
	buf []byte
	pos int
	val uint64
	n   uint
	pad uint
}

func (b *vp8lBits) fill() {
	for b.n <= 56 {
		if b.pos < len(b.buf) {
			b.val |= uint64(b.buf[b.pos]) << b.n
			b.pos++
		} else {
			b.pad += 8
		}
		b.n += 8
	}
}

func (b *vp8lBits) read(n uint) uint32 {
	if b.n < n {
		b.fill()
	}
	v := uint32(b.val & (1<<n - 1))
	b.val >>= n
	b.n -= n
	return v
}

// overrun reports whether more bits were read than the data holds.
func (b *vp8lBits) overrun() bool { return b.n < b.pad }

// A Huffman table entry is sym<<8 | length, or, for a code longer than
// the root, offset<<8 | 0x80 | width: a link to a subtable of 1<<width
// entries indexed by the bits after the root, whose entries hold the rest
// of the code's length.
type vp8lTree struct {
	tab  []uint32
	root uint
}

func (t *vp8lTree) next(b *vp8lBits) uint32 {
	if b.n < 15 {
		b.fill()
	}
	e := t.tab[b.val&(1<<t.root-1)]
	if e&0x80 != 0 {
		b.val >>= t.root
		b.n -= t.root
		e = t.tab[e>>8+uint32(b.val&(1<<(e&15)-1))]
	}
	n := uint(e & 15)
	b.val >>= n
	b.n -= n
	return e >> 8
}

// vp8lRoot is the most bits a table indexes before linking to subtables.
const vp8lRoot = 8

// build makes t's table, in scratch, for the code lengths in lens. As
// libwebp does, a code of one symbol takes no bits whatever its length,
// and an incomplete code is an error.
func (t *vp8lTree) build(d *dst, lens []uint8) error {
	var count [16]int
	maxLen, nsym, last := 0, 0, 0
	for s, l := range lens {
		if l != 0 {
			count[l]++
			nsym++
			last = s
			maxLen = max(maxLen, int(l))
		}
	}
	if nsym == 0 {
		return errFormat
	}
	if nsym == 1 {
		t.root = 0
		t.tab = scratchSlice[uint32](d, 1)
		t.tab[0] = uint32(last) << 8
		return nil
	}
	left := 1
	for l := 1; l <= 15; l++ {
		left = left<<1 - count[l]
		if left < 0 {
			return errFormat
		}
	}
	if left != 0 {
		return errFormat
	}
	var next [16]uint32
	code := uint32(0)
	for l := 1; l <= 15; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	count[0] = 0
	root := uint(min(maxLen, vp8lRoot))
	// The width of the subtable under each root prefix is the longest
	// code that starts with it.
	var width [1 << vp8lRoot]uint8
	size := 1 << root
	if uint(maxLen) > root {
		c := next
		for _, l := range lens {
			if uint(l) <= root {
				continue
			}
			p := rev(c[l], uint(l)) & (1<<root - 1)
			c[l]++
			width[p] = max(width[p], l-uint8(root))
		}
		for _, w := range width {
			if w > 0 {
				size += 1 << w
			}
		}
	}
	tab := scratchSlice[uint32](d, size)
	used := uint32(1 << root)
	for p, w := range width {
		if w > 0 {
			tab[p] = used<<8 | 0x80 | uint32(w)
			used += 1 << w
		}
	}
	for s, l := range lens {
		if l == 0 {
			continue
		}
		r := rev(next[l], uint(l))
		next[l]++
		if uint(l) <= root {
			for i := r; i < 1<<root; i += 1 << l {
				tab[i] = uint32(s)<<8 | uint32(l)
			}
			continue
		}
		link := tab[r&(1<<root-1)]
		sub, w := link>>8, link&15
		sl := uint(l) - root
		for i := r >> root; i < 1<<w; i += 1 << sl {
			tab[sub+i] = uint32(s)<<8 | uint32(sl)
		}
	}
	t.tab, t.root = tab, root
	return nil
}

func rev(code uint32, n uint) uint32 { return bits.Reverse32(code) >> (32 - n) }

type vp8lGroup [5]vp8lTree

var (
	vp8lCodeOrder = [19]uint8{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	vp8lPlane     = [120]uint8{
		0x18, 0x07, 0x17, 0x19, 0x28, 0x06, 0x27, 0x29, 0x16, 0x1a,
		0x26, 0x2a, 0x38, 0x05, 0x37, 0x39, 0x15, 0x1b, 0x36, 0x3a,
		0x25, 0x2b, 0x48, 0x04, 0x47, 0x49, 0x14, 0x1c, 0x35, 0x3b,
		0x46, 0x4a, 0x24, 0x2c, 0x58, 0x45, 0x4b, 0x34, 0x3c, 0x03,
		0x57, 0x59, 0x13, 0x1d, 0x56, 0x5a, 0x23, 0x2d, 0x44, 0x4c,
		0x55, 0x5b, 0x33, 0x3d, 0x68, 0x02, 0x67, 0x69, 0x12, 0x1e,
		0x66, 0x6a, 0x22, 0x2e, 0x54, 0x5c, 0x43, 0x4d, 0x65, 0x6b,
		0x32, 0x3e, 0x78, 0x01, 0x77, 0x79, 0x53, 0x5d, 0x11, 0x1f,
		0x64, 0x6c, 0x42, 0x4e, 0x76, 0x7a, 0x21, 0x2f, 0x75, 0x7b,
		0x31, 0x3f, 0x63, 0x6d, 0x52, 0x5e, 0x00, 0x74, 0x7c, 0x41,
		0x4f, 0x10, 0x20, 0x62, 0x6e, 0x30, 0x73, 0x7d, 0x51, 0x5f,
		0x40, 0x72, 0x7e, 0x61, 0x6f, 0x50, 0x71, 0x7f, 0x60, 0x70,
	}
)

const (
	vp8lMaxAlphabet = 256 + 24 + 1<<11
	vp8lPredictor   = 0
	vp8lCrossColor  = 1
	vp8lSubGreen    = 2
	vp8lIndexing    = 3
)

type vp8lTransform struct {
	kind, bits int
	w          int // the width of the image the transform outputs
	data       []uint32
}

// vp8lDec decodes a VP8L image stream (the WebP lossless format) into
// ARGB words in scratch.
type vp8lDec struct {
	d    *dst
	b    vp8lBits
	lens []uint8
}

func subSize(n, bits int) int { return (n + 1<<bits - 1) >> bits }

// decode reads a w×h image with its transforms, as the main image and
// the lossless alpha plane are coded.
func (v *vp8lDec) decode(w, h int) ([]uint32, error) {
	v.lens = v.d.bytes(vp8lMaxAlphabet+256, 0)
	var ts [4]vp8lTransform
	nt, seen, cw := 0, 0, w
	for v.b.read(1) == 1 {
		t := vp8lTransform{kind: int(v.b.read(2)), w: cw}
		if seen&(1<<t.kind) != 0 {
			return nil, errFormat
		}
		seen |= 1 << t.kind
		switch t.kind {
		case vp8lPredictor, vp8lCrossColor:
			t.bits = int(v.b.read(3)) + 2
			data, err := v.image(subSize(cw, t.bits), subSize(h, t.bits), false)
			if err != nil {
				return nil, err
			}
			t.data = data
		case vp8lIndexing:
			n := int(v.b.read(8)) + 1
			switch {
			case n > 16:
				t.bits = 0
			case n > 4:
				t.bits = 1
			case n > 2:
				t.bits = 2
			default:
				t.bits = 3
			}
			pal, err := v.image(n, 1, false)
			if err != nil {
				return nil, err
			}
			t.data = scratchSlice[uint32](v.d, 256)
			t.data[0] = pal[0]
			for i := 1; i < n; i++ {
				t.data[i] = addPixels(pal[i], t.data[i-1])
			}
			cw = subSize(cw, t.bits)
		}
		ts[nt] = t
		nt++
	}
	pix, err := v.image(cw, h, true)
	if err != nil {
		return nil, err
	}
	for i := nt - 1; i >= 0; i-- {
		t := &ts[i]
		switch t.kind {
		case vp8lPredictor:
			unpredict(pix, t, h)
		case vp8lCrossColor:
			uncross(pix, t, h)
		case vp8lSubGreen:
			for j, p := range pix {
				g := p >> 8 & 0xff
				pix[j] = p&0xff00ff00 | (p+g<<16)&0xff0000 | (p+g)&0xff
			}
		case vp8lIndexing:
			pix = v.unindex(pix, t, h)
		}
	}
	return pix, nil
}

// addPixels adds a and b channel by channel, modulo 256.
func addPixels(a, b uint32) uint32 {
	return ((a&0xff00ff00)+(b&0xff00ff00))&0xff00ff00 | ((a&0x00ff00ff)+(b&0x00ff00ff))&0x00ff00ff
}

// image reads an entropy-coded image: the main one (top), whose groups of
// Huffman codes may vary by tile, or a transform's or meta code's.
func (v *vp8lDec) image(w, h int, top bool) ([]uint32, error) {
	d, b := v.d, &v.b
	ccBits := 0
	if b.read(1) == 1 {
		ccBits = int(b.read(4))
		if ccBits < 1 || ccBits > 11 {
			return nil, errFormat
		}
	}
	hBits, tilesPerRow := 0, 0
	var meta []uint32
	ngroups := 1
	if top && b.read(1) == 1 {
		hBits = int(b.read(3)) + 2
		tilesPerRow = subSize(w, hBits)
		m, err := v.image(tilesPerRow, subSize(h, hBits), false)
		if err != nil {
			return nil, err
		}
		for i, g := range m {
			g = g >> 8 & 0xffff
			m[i] = g
			ngroups = max(ngroups, int(g)+1)
		}
		meta = m
	}
	// As libwebp does, keep only the groups the tiles use when there are
	// many: the rest are read and checked, then dropped.
	var mapping []int32
	nkeep := ngroups
	if meta != nil && (ngroups > 1000 || ngroups > len(meta)) {
		mapping = scratchSlice[int32](d, ngroups)
		for i := range mapping {
			mapping[i] = -1
		}
		nkeep = 0
		for i, g := range meta {
			if mapping[g] < 0 {
				mapping[g] = int32(nkeep)
				nkeep++
			}
			meta[i] = uint32(mapping[g])
		}
	}
	groups := scratchSlice[vp8lGroup](d, nkeep)
	sizes := [5]int{256 + 24 + 1<<ccBits, 256, 256, 256, 40}
	if ccBits == 0 {
		sizes[0] = 256 + 24
	}
	for i := range ngroups {
		keep := i
		if mapping != nil {
			keep = int(mapping[i])
		}
		mark := d.scratch.Mark()
		for j, n := range sizes {
			var t vp8lTree
			if err := v.tree(&t, n); err != nil {
				return nil, err
			}
			if keep >= 0 {
				groups[keep][j] = t
			}
		}
		if keep < 0 {
			d.scratch.Release(mark)
		}
	}

	pix := scratchSlice[uint32](d, w*h)
	var cache []uint32
	if ccBits > 0 {
		cache = scratchSlice[uint32](d, 1<<ccBits)
	}
	ccShift := uint(32 - ccBits)
	mask := -1
	if hBits > 0 {
		mask = 1<<hBits - 1
	}
	g := &groups[0]
	x, y, p, cached := 0, 0, 0, 0
	for p < len(pix) {
		if x&mask == 0 && meta != nil {
			g = &groups[meta[(y>>hBits)*tilesPerRow+x>>hBits]]
		}
		s := g[0].next(b)
		switch {
		case s < 256:
			r := g[1].next(b)
			bl := g[2].next(b)
			a := g[3].next(b)
			pix[p] = a<<24 | r<<16 | s<<8 | bl
			p++
			if x++; x == w {
				x, y = 0, y+1
			}
		case s < 256+24:
			n := int(v.lz77(s - 256))
			ds := g[4].next(b)
			dist := v.lz77(ds)
			var dd int
			if dist > 120 {
				dd = int(dist) - 120
			} else {
				c := int(vp8lPlane[dist-1])
				dd = max(1, (c>>4)*w+8-c&15)
			}
			if p < dd || len(pix)-p < n {
				return nil, errFormat
			}
			for i := range n {
				pix[p+i] = pix[p+i-dd]
			}
			p += n
			x += n
			for x >= w {
				x -= w
				y++
			}
			if p < len(pix) && x&mask != 0 && meta != nil {
				g = &groups[meta[(y>>hBits)*tilesPerRow+x>>hBits]]
			}
		default:
			k := int(s) - 256 - 24
			if k >= len(cache) {
				return nil, errFormat
			}
			for ; cached < p; cached++ {
				cache[pix[cached]*0x1e35a7bd>>ccShift] = pix[cached]
			}
			pix[p] = cache[k]
			p++
			if x++; x == w {
				x, y = 0, y+1
			}
		}
		if b.overrun() {
			return nil, errTruncated
		}
	}
	return pix, nil
}

func (v *vp8lDec) lz77(s uint32) uint32 {
	if s < 4 {
		return s + 1
	}
	extra := (s - 2) >> 1
	return (2+s&1)<<extra + v.b.read(uint(extra)) + 1
}

// tree reads a Huffman code over an alphabet of n symbols.
func (v *vp8lDec) tree(t *vp8lTree, n int) error {
	b := &v.b
	lens := v.lens[:max(n, 256)]
	clear(lens)
	if b.read(1) == 1 {
		two := b.read(1) == 1
		s := b.read(1 + 7*uint(b.read(1)))
		lens[s] = 1
		if two {
			lens[b.read(8)] = 1
		}
	} else {
		var cl [19]uint8
		nc := int(b.read(4)) + 4
		for i := range nc {
			cl[vp8lCodeOrder[i]] = uint8(b.read(3))
		}
		var ct vp8lTree
		mark := v.d.scratch.Mark()
		if err := ct.build(v.d, cl[:]); err != nil {
			return err
		}
		maxSym := n
		if b.read(1) == 1 {
			maxSym = 2 + int(b.read(2+2*uint(b.read(3))))
			if maxSym > n {
				return errFormat
			}
		}
		prev := uint8(8)
		for s := 0; s < n; {
			if maxSym == 0 {
				break
			}
			maxSym--
			c := ct.next(b)
			if c < 16 {
				lens[s] = uint8(c)
				s++
				if c != 0 {
					prev = uint8(c)
				}
				continue
			}
			var rep int
			var l uint8
			switch c {
			case 16:
				rep, l = 3+int(b.read(2)), prev
			case 17:
				rep = 3 + int(b.read(3))
			default:
				rep = 11 + int(b.read(7))
			}
			if s+rep > n {
				return errFormat
			}
			for range rep {
				lens[s] = l
				s++
			}
		}
		v.d.scratch.Release(mark)
	}
	if b.overrun() {
		return errTruncated
	}
	return t.build(v.d, lens[:n])
}

func avgPx(a, b uint32) uint32 { return ((a^b)&0xfefefefe)>>1 + a&b }

func clampAddFull(a, b, c uint32) uint32 {
	var o uint32
	for s := 0; s < 32; s += 8 {
		x := int(a>>s&0xff) + int(b>>s&0xff) - int(c>>s&0xff)
		o |= uint32(clamp255(x)) << s
	}
	return o
}

func clampAddHalf(a, b uint32) uint32 {
	var o uint32
	for s := 0; s < 32; s += 8 {
		x, y := int(a>>s&0xff), int(b>>s&0xff)
		o |= uint32(clamp255(x+(x-y)/2)) << s
	}
	return o
}

func selectPx(t, l, tl uint32) uint32 {
	s := 0
	for sh := 0; sh < 32; sh += 8 {
		c := int(tl >> sh & 0xff)
		s += iabs(int(l>>sh&0xff)-c) - iabs(int(t>>sh&0xff)-c)
	}
	if s <= 0 {
		return t
	}
	return l
}

// unpredict inverts the predictor transform in place.
func unpredict(pix []uint32, t *vp8lTransform, h int) {
	w := t.w
	pix[0] = addPixels(pix[0], 0xff000000)
	for x := 1; x < w; x++ {
		pix[x] = addPixels(pix[x], pix[x-1])
	}
	tiles := subSize(w, t.bits)
	for y := 1; y < h; y++ {
		row := y * w
		modes := t.data[(y>>t.bits)*tiles:]
		pix[row] = addPixels(pix[row], pix[row-w])
		for x := 1; x < w; x++ {
			i := row + x
			L, T, TL, TR := pix[i-1], pix[i-w], pix[i-w-1], pix[i-w+1]
			var p uint32
			switch modes[x>>t.bits] >> 8 & 15 {
			case 1:
				p = L
			case 2:
				p = T
			case 3:
				p = TR
			case 4:
				p = TL
			case 5:
				p = avgPx(avgPx(L, TR), T)
			case 6:
				p = avgPx(L, TL)
			case 7:
				p = avgPx(L, T)
			case 8:
				p = avgPx(TL, T)
			case 9:
				p = avgPx(T, TR)
			case 10:
				p = avgPx(avgPx(L, TL), avgPx(T, TR))
			case 11:
				p = selectPx(T, L, TL)
			case 12:
				p = clampAddFull(L, T, TL)
			case 13:
				p = clampAddHalf(avgPx(L, T), TL)
			default: // 0, and 14 and 15 as libwebp treats them
				p = 0xff000000
			}
			pix[i] = addPixels(pix[i], p)
		}
	}
}

// uncross inverts the color transform in place.
func uncross(pix []uint32, t *vp8lTransform, h int) {
	w := t.w
	tiles := subSize(w, t.bits)
	delta := func(m, c uint32) uint32 { return uint32(int32(int8(m)) * int32(int8(c)) >> 5) }
	for y := range h {
		codes := t.data[(y>>t.bits)*tiles:]
		row := pix[y*w : y*w+w]
		for x, p := range row {
			c := codes[x>>t.bits]
			g := p >> 8
			r := (p>>16 + delta(c, g)) & 0xff
			bl := (p + delta(c>>8, g) + delta(c>>16, r)) & 0xff
			row[x] = p&0xff00ff00 | r<<16 | bl
		}
	}
}

// unindex maps palette indexes, packed several to a pixel's green when
// the palette is small, to colors.
func (v *vp8lDec) unindex(pix []uint32, t *vp8lTransform, h int) []uint32 {
	w := t.w
	if t.bits == 0 {
		for i, p := range pix {
			pix[i] = t.data[p>>8&0xff]
		}
		return pix
	}
	out := scratchSlice[uint32](v.d, w*h)
	bpp := uint(8 >> t.bits)
	pw := subSize(w, t.bits)
	cmask := 1<<t.bits - 1
	for y := range h {
		src := pix[y*pw : y*pw+pw]
		dst := out[y*w : y*w+w]
		var packed uint32
		for x := range dst {
			if x&cmask == 0 {
				packed = src[x>>t.bits] >> 8 & 0xff
			}
			dst[x] = t.data[packed&(1<<bpp-1)]
			packed >>= bpp
		}
	}
	return out
}
