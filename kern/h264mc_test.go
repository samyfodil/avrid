package kern

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
)

type mcKind int

const (
	mcLumaH mcKind = iota
	mcLumaV
	mcLumaHV
	mcAvg
	mcChroma
	mcWeight
	mcBiweight
)

var mcNames = [...]string{"LumaH", "LumaV", "LumaHV", "Avg", "ChromaMC", "Weight", "Biweight"}

func (k mcKind) String() string { return mcNames[k] }

// reach gives the samples k reads left and right of its block's rows, and
// the rows above and below it.
func (k mcKind) reach() (before, after, above, below int) {
	switch k {
	case mcLumaH:
		return 2, 3, 0, 0
	case mcLumaV:
		return 0, 0, 2, 3
	case mcLumaHV:
		return 2, 3, 2, 3
	case mcChroma:
		return 0, 1, 0, 1
	}
	return 0, 0, 0, 0
}

// randMCPlane fills p with samples as reference pictures hold them, and
// with runs of 0 and 255 that drive the filters to their extremes.
func randMCPlane(r *rand.Rand, p []byte) {
	switch r.IntN(8) {
	case 0:
		for i := range p {
			p[i] = byte(r.IntN(256))
		}
	case 1:
		k := r.IntN(4)
		for i := range p {
			p[i] = byte(-((i + k) >> (k & 1) & 1) & 255)
		}
	case 2:
		for i := range p {
			p[i] = byte(-r.IntN(2) & 255)
		}
	case 3:
		v := byte(r.IntN(256))
		for i := range p {
			p[i] = v
		}
	default:
		amp := []int{1, 3, 12, 60, 255}[r.IntN(5)]
		c, d := r.IntN(256), r.IntN(9)-4
		for i := range p {
			p[i] = byte(max(0, min(c+d*(i%37)/2+r.IntN(amp+1)-amp/2, 255)))
		}
	}
}

// mcBuf makes a buffer for a w×h block reaching before, after, above and
// below it, at a random stride. With guard 1 the buffer ends where the
// reach ends, with guard 2 it starts where it starts, next to unreadable
// pages. It gives the buffer, the block's offset and the stride.
func mcBuf(t testing.TB, r *rand.Rand, w, h, before, after, above, below, guard int) ([]byte, int, int) {
	s := w + before + after
	switch r.IntN(8) {
	case 0, 1, 2:
		s += r.IntN(64)
	case 3:
		s += 1000 + r.IntN(4000)
	case 4:
		s = r.IntN(s + 1)
	}
	o := above*s + before
	if guard != 2 {
		o += r.IntN(3) * r.IntN(s+8)
	}
	n := o + (h-1+below)*s + w + after
	if guard == 0 {
		n += r.IntN(3) * r.IntN(40)
	}
	var b []byte
	switch guard {
	case 1:
		b = guarded(t, n)
	case 2:
		b = guardedFront(t, n)
	default:
		b = make([]byte, n)
	}
	randMCPlane(r, b)
	return b, o, s
}

// mcCase is a call to one of the kernels, with dst in buf[0] and the
// blocks read in buf[1] and buf[2]; dst is one of those if alias is 1 or 2.
type mcCase struct {
	k                     mcKind
	w, h                  int
	buf                   [3][]byte
	off, stride           [3]int
	alias                 int
	fx, fy, denom, wt, w1 int
	o                     int
}

func randMCCase(t testing.TB, r *rand.Rand, k mcKind, guard int) *mcCase {
	c := &mcCase{k: k, w: mcSizes[r.IntN(4)], h: mcSizes[r.IntN(4)]}
	before, after, above, below := k.reach()
	c.buf[1], c.off[1], c.stride[1] = mcBuf(t, r, c.w, c.h, before, after, above, below, guard)
	if k == mcAvg || k == mcBiweight {
		c.buf[2], c.off[2], c.stride[2] = mcBuf(t, r, c.w, c.h, 0, 0, 0, 0, r.IntN(3))
	}
	c.buf[0], c.off[0], c.stride[0] = mcBuf(t, r, c.w, c.h, 0, 0, 0, 0, r.IntN(3))
	if (k == mcAvg || k == mcWeight || k == mcBiweight) && r.IntN(4) == 0 {
		c.alias = 1
		if c.buf[2] != nil && r.IntN(2) == 0 {
			c.alias = 2
		}
		c.buf[0], c.off[0], c.stride[0] = c.buf[c.alias], c.off[c.alias], c.stride[c.alias]
	}
	c.fx, c.fy = r.IntN(8), r.IntN(8)
	c.denom = r.IntN(8)
	weight := func() int {
		switch r.IntN(8) {
		case 0:
			return []int{-128, 128, 127, -127, 0, 1, -1}[r.IntN(7)]
		case 1:
			return r.IntN(1000) - 500
		}
		return r.IntN(257) - 128
	}
	c.wt, c.w1 = weight(), weight()
	switch r.IntN(8) {
	case 0:
		c.o = []int{-128, 127, 0}[r.IntN(3)]
	case 1:
		c.o = r.IntN(1000) - 500
	default:
		c.o = r.IntN(256) - 128
	}
	return c
}

func (c *mcCase) String() string {
	return fmt.Sprintf("%v %dx%d dst %d+%d·%d alias %d src %d+%d·%d, %d+%d·%d fx %d fy %d denom %d weights %d %d o %d",
		c.k, c.w, c.h, len(c.buf[0]), c.off[0], c.stride[0], c.alias, len(c.buf[1]), c.off[1], c.stride[1],
		len(c.buf[2]), c.off[2], c.stride[2], c.fx, c.fy, c.denom, c.wt, c.w1, c.o)
}

// call runs the exported kernel, or its reference, on buf.
func (c *mcCase) call(buf [3][]byte, ref bool) {
	d, do, ds := buf[0], c.off[0], c.stride[0]
	a, ao, as := buf[1], c.off[1], c.stride[1]
	b, bo, bs := buf[2], c.off[2], c.stride[2]
	w, h := c.w, c.h
	switch {
	case c.k == mcLumaH && ref:
		h264LumaHRef(d, do, ds, a, ao, as, w, h)
	case c.k == mcLumaH:
		H264LumaH(d, do, ds, a, ao, as, w, h)
	case c.k == mcLumaV && ref:
		h264LumaVRef(d, do, ds, a, ao, as, w, h)
	case c.k == mcLumaV:
		H264LumaV(d, do, ds, a, ao, as, w, h)
	case c.k == mcLumaHV && ref:
		h264LumaHVRef(d, do, ds, a, ao, as, w, h)
	case c.k == mcLumaHV:
		H264LumaHV(d, do, ds, a, ao, as, w, h)
	case c.k == mcAvg && ref:
		h264AvgRef(d, do, ds, a, ao, as, b, bo, bs, w, h)
	case c.k == mcAvg:
		H264Avg(d, do, ds, a, ao, as, b, bo, bs, w, h)
	case c.k == mcChroma && ref:
		h264ChromaMCRef(d, do, ds, a, ao, as, w, h, c.fx, c.fy)
	case c.k == mcChroma:
		H264ChromaMC(d, do, ds, a, ao, as, w, h, c.fx, c.fy)
	case c.k == mcWeight && ref:
		h264WeightRef(d, do, ds, a, ao, as, w, h, c.denom, int32(c.wt), int32(c.o))
	case c.k == mcWeight:
		H264Weight(d, do, ds, a, ao, as, w, h, c.denom, c.wt, c.o)
	case c.k == mcBiweight && ref:
		h264BiweightRef(d, do, ds, a, ao, as, b, bo, bs, w, h, c.denom, int32(c.wt), int32(c.w1), int32(c.o))
	case c.k == mcBiweight:
		H264Biweight(d, do, ds, a, ao, as, b, bo, bs, w, h, c.denom, c.wt, c.w1, c.o)
	}
}

// check runs c with and without AVX2 on its own buffers, guarded as made,
// and compares them with the reference's.
func (c *mcCase) check(t *testing.T) {
	t.Helper()
	var orig, want [3][]byte
	for i := 1; i < 3; i++ {
		orig[i] = bytes.Clone(c.buf[i])
		want[i] = bytes.Clone(c.buf[i])
	}
	orig[0] = bytes.Clone(c.buf[0])
	want[0] = bytes.Clone(c.buf[0])
	if c.alias != 0 {
		want[0] = want[c.alias]
	}
	c.call(want, true)
	for _, wide := range []bool{false, true} {
		for i := range c.buf {
			copy(c.buf[i], orig[i])
		}
		withAVX2(wide, func() { c.call(c.buf, false) })
		for i := range c.buf {
			if !bytes.Equal(c.buf[i], want[i]) {
				j := 0
				for c.buf[i][j] == want[i][j] {
					j++
				}
				t.Fatalf("AVX2 %v, %v: buffer %d byte %d is %d, want %d", wide, c, i, j, c.buf[i][j], want[i][j])
			}
		}
	}
}

var mcSizes = []int{2, 4, 8, 16}

func TestH264MC(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for k := range mcKind(len(mcNames)) {
		for n := range 3000 {
			randMCCase(t, r, k, n%3).check(t)
		}
	}
}

// TestH264Weights runs the weights at the ends of their ranges, where the
// sums reach the ends of 16 bits, on blocks holding every sample value.
func TestH264Weights(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	c := randMCCase(t, r, mcWeight, 0)
	c.w, c.h = 16, 16
	c.alias = 0
	c.buf[0], c.off[0], c.stride[0] = make([]byte, 256), 0, 16
	c.buf[1], c.off[1], c.stride[1] = make([]byte, 256), 0, 16
	c.buf[2], c.off[2], c.stride[2] = make([]byte, 256), 0, 16
	for i := range 256 {
		c.buf[1][i] = byte(i)
		c.buf[2][i] = byte(255 - i)
	}
	ws := []int{-128, -127, -64, -1, 0, 1, 63, 64, 127, 128}
	for _, denom := range []int{0, 1, 5, 6, 7} {
		for _, o := range []int{-128, -1, 0, 1, 127} {
			c.denom, c.o = denom, o
			for wt := -128; wt <= 128; wt++ {
				c.k, c.wt = mcWeight, wt
				c.check(t)
				for _, w1 := range ws {
					c.k, c.w1 = mcBiweight, w1
					c.check(t)
				}
			}
		}
	}
	copy(c.buf[2], c.buf[1])
	for _, wt := range ws {
		for _, w1 := range ws {
			c.k, c.wt, c.w1, c.denom, c.o = mcBiweight, wt, w1, 0, 127
			c.check(t)
			c.denom, c.o = 7, -128
			c.check(t)
		}
	}
}

func TestH264ChromaMCWeights(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for fx := range 8 {
		for fy := range 8 {
			for n := range 40 {
				c := randMCCase(t, r, mcChroma, n%3)
				c.fx, c.fy = fx, fy
				for i := range c.buf[1] {
					if n%4 == 0 {
						c.buf[1][i] = 255
					}
				}
				c.check(t)
			}
		}
	}
}

func fuzzH264MC(f *testing.F, k mcKind) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, uint64(k)))
		randMCCase(t, r, k, int(seed%3)).check(t)
	})
}

func FuzzH264LumaH(f *testing.F)    { fuzzH264MC(f, mcLumaH) }
func FuzzH264LumaV(f *testing.F)    { fuzzH264MC(f, mcLumaV) }
func FuzzH264LumaHV(f *testing.F)   { fuzzH264MC(f, mcLumaHV) }
func FuzzH264Avg(f *testing.F)      { fuzzH264MC(f, mcAvg) }
func FuzzH264ChromaMC(f *testing.F) { fuzzH264MC(f, mcChroma) }
func FuzzH264Weight(f *testing.F)   { fuzzH264MC(f, mcWeight) }
func FuzzH264Biweight(f *testing.F) { fuzzH264MC(f, mcBiweight) }

// BenchmarkH264MC runs each kernel and its reference on w×w blocks of a
// 64-sample-wide plane, into a 16-wide prediction buffer, as the decoder
// does.
func BenchmarkH264MC(b *testing.B) {
	r := rand.New(rand.NewPCG(11, 12))
	plane := make([]byte, 64*64)
	randMCPlane(r, plane)
	pred := make([]byte, 16*16)
	randMCPlane(r, pred)
	for k := range mcKind(len(mcNames)) {
		for _, w := range mcSizes {
			if w == 2 && k <= mcLumaHV {
				continue
			}
			c := &mcCase{k: k, w: w, h: w, fx: 3, fy: 5, denom: 5, wt: 37, w1: 27, o: -3}
			c.buf = [3][]byte{bytes.Clone(pred), plane, bytes.Clone(pred)}
			c.off = [3]int{0, 20*64 + 20, 0}
			c.stride = [3]int{16, 64, 16}
			for _, ref := range []bool{false, true} {
				name := fmt.Sprintf("%v/%dx%d/asm", k, w, w)
				if ref {
					name = name[:len(name)-3] + "ref"
				}
				b.Run(name, func(b *testing.B) {
					for b.Loop() {
						c.call(c.buf, ref)
					}
				})
			}
		}
	}
}
