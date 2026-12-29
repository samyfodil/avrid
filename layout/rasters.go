package layout

import (
	"encoding/binary"
	"hash/maphash"
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// Rasters keeps the coverage masks a live page's layouts fill, so that a
// layout filling a path as one before it did copies the mask rather than
// filling the path again. The masks a layout uses are kept for the next;
// those the next does not use go with the one after. A mask is kept
// packed, its long runs of zeros as their lengths, so that one of a thin
// line across a large box takes about what the line covers.
type Rasters struct {
	gens [2]rasterGen
	cur  int
	buf  []byte
}

type rasterGen struct {
	arena pagemem.Arena
	table pagemem.Vec[rasterEntry] // open addressed, a power of two long
	n     int
	bytes int
}

type rasterEntry struct {
	k    rasterKey
	mask pagemem.Ref // packed, n bytes
	n    uint32
}

// rasterKey identifies a fill by two hashes of all it depends on, and
// its size.
type rasterKey struct {
	h    [2]uint64
	size uint32
}

// maxRasterBytes bounds the masks a generation keeps.
const maxRasterBytes = 64 << 20

var rasterSeeds = [2]maphash.Seed{maphash.MakeSeed(), maphash.MakeSeed()}

// Init has r keep its masks in m, from its first layout.
func (r *Rasters) Init(m *pagemem.Memory) {
	for i := range r.gens {
		r.gens[i].arena.Init(m)
	}
}

// Reset forgets the masks r keeps and gives back all their memory, the
// tables' too, until a layout uses r again.
func (r *Rasters) Reset() {
	for i := range r.gens {
		g := &r.gens[i]
		g.arena.Reset()
		g.table, g.n, g.bytes = pagemem.Vec[rasterEntry]{}, 0, 0
	}
}

// begin starts a layout's generation, dropping the masks the one before
// the last used and not the last.
func (r *Rasters) begin() {
	last := r.gens[r.cur].n
	r.cur ^= 1
	r.gens[r.cur].reset(last)
}

func (g *rasterGen) reset(expect int) {
	g.arena.Reset()
	n := 64
	for n < 2*expect {
		n *= 2
	}
	g.table = pagemem.NewVec[rasterEntry](&g.arena, n)
	g.table.Resize(n)
	clear(g.table.Slice())
	g.n, g.bytes = 0, 0
}

// grow doubles g's table.
func (g *rasterGen) grow() {
	old := g.table.Slice()
	g.table = pagemem.NewVec[rasterEntry](&g.arena, 2*len(old))
	g.table.Resize(2 * len(old))
	clear(g.table.Slice())
	for _, e := range old {
		if e.mask != 0 {
			*g.find(e.k) = e
		}
	}
}

func (g *rasterGen) find(k rasterKey) *rasterEntry {
	t := g.table.Slice()
	if len(t) == 0 {
		return nil
	}
	for i := int(k.h[0]) & (len(t) - 1); ; i = (i + 1) & (len(t) - 1) {
		switch e := &t[i]; {
		case e.mask == 0:
			return e
		case e.k == k:
			return e
		}
	}
}

// get copies the mask of k into dst and, if it is a fill's that marked,
// the marks into marks, reporting whether r has it.
func (r *Rasters) get(k rasterKey, dst, marks []byte) bool {
	g := &r.gens[r.cur]
	e := g.find(k)
	if e == nil || e.mask == 0 {
		o := &r.gens[r.cur^1]
		if e = o.find(k); e == nil || e.mask == 0 {
			return false
		}
		got := o.arena.Memory().Slice(e.mask, e.n)
		r.keep(k, got)
		unpackMask(got, dst, marks)
		return true
	}
	unpackMask(g.arena.Memory().Slice(e.mask, e.n), dst, marks)
	return true
}

// put keeps mask, and the marks of the fill that made it if any, as
// those of k, while the generation has room for them.
func (r *Rasters) put(k rasterKey, mask, marks []byte) {
	b := append(r.buf[:0], 0, 0, 0, 0)
	b = packZeros(b, mask)
	binary.LittleEndian.PutUint32(b, uint32(len(b)-4))
	r.buf = packZeros(b, marks)
	r.keep(k, r.buf)
}

// keep keeps packed mask b as that of k in the current generation.
func (r *Rasters) keep(k rasterKey, b []byte) {
	g := &r.gens[r.cur]
	if g.bytes+len(b) > maxRasterBytes {
		return
	}
	if 2*(g.n+1) > g.table.Len() {
		g.grow()
	}
	e := g.find(k)
	if e.mask != 0 {
		return
	}
	ref := g.arena.AllocUninit(uint32(len(b)), 8)
	copy(g.arena.Memory().Slice(ref, uint32(len(b))), b)
	*e = rasterEntry{k, ref, uint32(len(b))}
	g.n++
	g.bytes += len(b)
}

// minZeros is the shortest run of zeros a packed mask gives as its
// length.
const minZeros = 16

// packZeros appends src to b in parts, each the number of zeros before
// it and the number of its bytes, as two little-endian words, then the
// bytes, which hold no run of minZeros zeros.
func packZeros(b, src []byte) []byte {
	for i := 0; i < len(src); {
		z := i
		for z+8 <= len(src) && binary.LittleEndian.Uint64(src[z:]) == 0 {
			z += 8
		}
		for z < len(src) && src[z] == 0 {
			z++
		}
		j := z
		for j < len(src) {
			if src[j] != 0 {
				j++
				continue
			}
			k := j
			for k < len(src) && src[k] == 0 && k-j < minZeros {
				k++
			}
			if k-j == minZeros || k == len(src) {
				break
			}
			j = k
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(z-i))
		b = binary.LittleEndian.AppendUint32(b, uint32(j-z))
		b = append(b, src[z:j]...)
		i = j
	}
	return b
}

// unpackZeros writes the bytes packZeros packed into b to dst.
func unpackZeros(dst, b []byte) {
	i := 0
	for len(b) >= 8 {
		z, n := int(binary.LittleEndian.Uint32(b)), int(binary.LittleEndian.Uint32(b[4:]))
		clear(dst[i : i+z])
		i += z
		copy(dst[i:i+n], b[8:8+n])
		i += n
		b = b[8+n:]
	}
	clear(dst[i:])
}

// unpackMask writes a packed mask to dst and its marks to marks.
func unpackMask(b, dst, marks []byte) {
	n := binary.LittleEndian.Uint32(b)
	unpackZeros(dst, b[4:4+n])
	unpackZeros(marks, b[4+n:])
}

// key is the rasterKey of filling p with rule into a w×h mask at (x0,
// y0) clipped to clip, the way mode tells.
func (r *Rasters) key(p *scan.Path, rule scan.FillRule, w, h, x0, y0 int32, clip [4]int32, mode uint8, g *scan.Grid) rasterKey {
	head := [14]int32{w, h, x0, y0, clip[0], clip[1], clip[2], clip[3], int32(g.X), int32(g.Y), int32(g.W), int32(g.H), int32(g.TW), int32(g.TH)}
	tail := [3]int32{int32(rule), int32(mode), int32(len(p.Verbs))}
	var k rasterKey
	for i, seed := range rasterSeeds {
		var mh maphash.Hash
		mh.SetSeed(seed)
		mh.Write(bytesOf(head[:]))
		mh.Write(bytesOf(tail[:]))
		mh.Write(bytesOf(p.Verbs))
		mh.Write(bytesOf(p.Points))
		mh.Write(bytesOf(p.Weights))
		k.h[i] = mh.Sum64()
	}
	k.size = uint32(w) * uint32(h)
	return k
}

// blurKey is the rasterKey of blurring the w×h mask src by sigma into
// size bytes.
func (r *Rasters) blurKey(src []byte, w, h int32, sigma float64, size uint32) rasterKey {
	head := [3]int64{-1, int64(w)<<32 | int64(uint32(h)), int64(math.Float64bits(sigma))}
	var k rasterKey
	for i, seed := range rasterSeeds {
		var mh maphash.Hash
		mh.SetSeed(seed)
		mh.Write(bytesOf(head[:]))
		mh.Write(src)
		k.h[i] = mh.Sum64()
	}
	k.size = size
	return k
}

// shadowKey is the rasterKey of the w×h mask at (x0, y0) of box shadow
// bs drawn at (ox, oy) under m, blurred by sigma, its box filled through
// filler f, its pixels cut whole or by the tiles as whole says.
func (r *Rasters) shadowKey(bs *BoxShadow, ox, oy float32, m *[6]float32, sigma float64, x0, y0, w, h int32, whole bool, f *scan.Filler) rasterKey {
	in := struct {
		tag                    int32
		box                    [4]float32
		r                      [4][2]float32
		clip                   [4]float32
		cr                     [4][2]float32
		ox, oy                 float32
		m                      [6]float32
		sigma                  float64
		x0, y0, w, h           int32
		gx, gy, gw, gh, tw, th int32
		whole, rle             bool
	}{-2, bs.Box, bs.R, bs.Clip, bs.CR, ox, oy, *m, sigma, x0, y0, w, h,
		int32(f.Grid.X), int32(f.Grid.Y), int32(f.Grid.W), int32(f.Grid.H), int32(f.Grid.TW), int32(f.Grid.TH), whole, f.RLE}
	var k rasterKey
	for i, seed := range rasterSeeds {
		var mh maphash.Hash
		mh.SetSeed(seed)
		mh.Write(unsafe.Slice((*byte)(unsafe.Pointer(&in)), unsafe.Sizeof(in)))
		k.h[i] = mh.Sum64()
	}
	k.size = uint32(w) * uint32(h)
	return k
}

func bytesOf[T any](s []T) []byte {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*int(unsafe.Sizeof(s[0])))
}
