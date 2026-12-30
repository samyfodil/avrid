package font

import "encoding/binary"

// CJKBold is the style of a bold CJK face (see SetCJK).
const CJKBold = 1

// SetCJK notes face, plus one (0 for none), as the embedder's font for
// Chinese, Japanese and Korean text, bold if style is CJKBold: what PDF
// fonts that do not embed their programs are drawn in, as Chrome's
// viewer draws them in the system's CJK fonts.
func (c *Cache) SetCJK(style, face int) {
	c.mu.Lock()
	c.cjk[style&1] = face
	c.mu.Unlock()
}

// CJK is the face, plus one, SetCJK noted for style, or 0.
func (c *Cache) CJK(style int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cjk[style&1]
}

// Faces is the number of faces in the file face k was read from: more
// than one for a collection.
func (c *Cache) Faces(k int) int {
	f := c.face(k)
	if f == nil || len(f.data) < 12 || string(f.data[:4]) != "ttcf" {
		return 1
	}
	return int(binary.BigEndian.Uint32(f.data[8:]))
}

// CollectionFace is face i of the collection face k was read from, added
// from the file the cache keeps the first time it is asked for: k itself
// if it is that face.
func (c *Cache) CollectionFace(k, i int) (int, error) {
	f := c.face(k)
	if f == nil || f.face == i {
		return k, nil
	}
	key := [2]int{k, i}
	c.mu.Lock()
	if s, ok := c.sibling[key]; ok {
		c.mu.Unlock()
		return int(s), nil
	}
	c.mu.Unlock()
	g, err := parseFace(f.data, i, len(f.data), false)
	if err != nil {
		return 0, err
	}
	g.hintNormal = f.hintNormal
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sibling[key]; ok {
		return int(s), nil
	}
	if c.n == MaxFaces {
		return 0, ErrFull
	}
	if c.sibling == nil {
		c.sibling = map[[2]int]uint8{}
	}
	s := uint8(c.n)
	c.faces[s] = g
	c.n++
	c.sibling[key] = s
	return int(s), nil
}

// VerticalGlyph is the glyph the GSUB table's vert or vrt2 features put
// in g's place in vertical text, or g, as PDFium's CFX_CTTGSUBTable finds
// it: the features the language systems of the scripts list, else all
// of them so tagged, in their order, and of their lookups the single
// substitutions (type 1) only.
func (f *Font) VerticalGlyph(g uint16) uint16 {
	l := &f.gsub
	n := l.featureCount()
	if n == 0 {
		return g
	}
	vertical := func(i int) bool {
		t := l.featureTag(i)
		return t == 'v'<<24|'e'<<16|'r'<<8|'t' || t == 'v'<<24|'r'<<16|'t'<<8|'2'
	}
	var listed [1 << 10]uint64
	some := false
	for s := range min(u16(l.scripts, 0), 64) {
		sc := l.script(s)
		for k := range min(u16(sc, 2), 64) {
			ls := langSys(sc, k)
			for j := range min(u16(ls, 4), 256) {
				if fi := u16(ls, 6+2*j); fi < n && vertical(fi) {
					listed[fi>>6] |= 1 << (fi & 63)
					some = true
				}
			}
		}
	}
	for i := range n {
		if !vertical(i) || some && listed[i>>6]&(1<<(i&63)) == 0 {
			continue
		}
		ls := l.featureLookups(i)
		for j := range min(u16(ls, 0), 64) {
			lk := l.lookup(u16(ls, 2+2*j))
			if u16(lk, 0) != 1 {
				continue
			}
			for s := range min(u16(lk, 4), 64) {
				st := sub(lk, u16(lk, 6+2*s))
				cov := coverage(sub(st, u16(st, 2)), int(g))
				if cov < 0 {
					continue
				}
				switch u16(st, 0) {
				case 1:
					return uint16(int(g) + int(int16(u16(st, 4))))
				case 2:
					if cov < u16(st, 4) {
						return uint16(u16(st, 6+2*cov))
					}
				}
			}
		}
	}
	return g
}
