package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// resampleNaive is Resample one tap at a time.
func resampleNaive(dst, src []byte, sw, sh, w, h int, w00, w10, w01, w11 uint32) {
	at := func(x, y int) uint32 {
		if x < 0 || y < 0 || x >= sw || y >= sh {
			return 0
		}
		return uint32(src[y*sw+x])
	}
	for y := range h {
		for x := range w {
			v := at(x-1, y-1)*w00 + at(x, y-1)*w10 + at(x-1, y)*w01 + at(x, y)*w11
			dst[y*w+x] = uint8((v + 128) >> 8)
		}
	}
}

// resampleOld is Resample as layout had it, in Go.
func resampleOld(dst, src, zero []byte, sw, sh, w, h int, w00, w10, w01, w11 uint32) {
	row := func(y int) []byte {
		if y < 0 || y >= sh {
			return zero
		}
		return src[y*sw:][:sw]
	}
	n := sw
	for y := range h {
		a, b := row(y - 1)[:n], row(y)[:n]
		d := dst[y*w:][:w]
		d[0] = uint8((uint32(a[0])*w10 + uint32(b[0])*w11 + 128) >> 8)
		dm := d[1:n]
		a0, a1 := a[:n-1], a[1:n]
		b0, b1 := b[:n-1], b[1:n]
		for x := range dm {
			v := uint32(a0[x])*w00 + uint32(a1[x])*w10 + uint32(b0[x])*w01 + uint32(b1[x])*w11
			dm[x] = uint8((v + 128) >> 8)
		}
		if w > sw {
			d[n] = uint8((uint32(a[n-1])*w00 + uint32(b[n-1])*w01 + 128) >> 8)
		}
	}
}

// resampleWeights are the taps' weights for a move by fx and fy, as
// layout takes them.
func resampleWeights(fx, fy float32) (w00, w10, w01, w11 uint32) {
	w00 = uint32(float32(fx*fy) * 256)
	w10 = uint32(float32((1-fx)*fy) * 256)
	w01 = uint32(float32(fx*(1-fy)) * 256)
	return w00, w10, w01, 256 - w00 - w10 - w01
}

func randWeights(r *rand.Rand) (w00, w10, w01, w11 uint32) {
	switch r.IntN(6) {
	case 0:
		return resampleWeights(0, 0)
	case 1:
		return resampleWeights(0.999, 0.999)
	case 2:
		return r.Uint32N(300), r.Uint32N(300), r.Uint32N(300), r.Uint32N(300)
	case 3:
		w := [4]uint32{}
		w[r.IntN(4)] = 256
		return w[0], w[1], w[2], w[3]
	}
	return resampleWeights(r.Float32(), r.Float32())
}

func randMask(r *rand.Rand, m []byte) {
	kind := r.IntN(4)
	for i := range m {
		switch kind {
		case 0:
			m[i] = byte(r.IntN(256))
		case 1:
			m[i] = 255
		case 2:
			m[i] = 0
			if r.IntN(8) == 0 {
				m[i] = byte(r.IntN(256))
			}
		default:
			m[i] = []byte{0, 1, 127, 128, 254, 255}[r.IntN(6)]
		}
	}
}

func checkResample(t *testing.T, r *rand.Rand, sw, sh int, front bool) {
	w, h := sw+r.IntN(2), sh+r.IntN(2)
	w00, w10, w01, w11 := randWeights(r)
	buf := guarded
	if front {
		buf = guardedFront
	}
	src, got := buf(t, sw*sh), buf(t, w*h)
	randMask(r, src)
	for i := range got {
		got[i] = 0xa5
	}
	want := make([]byte, w*h)
	resampleNaive(want, src, sw, sh, w, h, w00, w10, w01, w11)
	for _, wide := range []bool{false, true} {
		withAVX2(wide, func() { Resample(got, src, sw, sh, w, h, w00, w10, w01, w11) })
		if !bytes.Equal(got, want) {
			t.Fatalf("avx2 %v, %dx%d to %dx%d, weights %d %d %d %d: got %v, want %v", wide, sw, sh, w, h, w00, w10, w01, w11, got, want)
		}
		clear(got)
	}
}

func TestResample(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for sw := 1; sw <= 70; sw++ {
		for _, sh := range []int{1, 2, 3, 7} {
			for k := range 4 {
				checkResample(t, r, sw, sh, k&1 != 0)
			}
		}
	}
	for _, sz := range [][2]int{{300, 40}, {4097, 2}, {4098, 3}, {4113, 2}, {8200, 2}} {
		checkResample(t, r, sz[0], sz[1], false)
		checkResample(t, r, sz[0], sz[1], true)
	}
}

func TestResampleRow(t *testing.T) {
	if !resampleAsm {
		t.Skip("no kernel")
	}
	r := rand.New(rand.NewPCG(5, 6))
	for n := resampleBlock; n <= 300; n++ {
		for k := range 2 {
			buf := guarded
			if k == 1 {
				buf = guardedFront
			}
			a, b, got := buf(t, n+1), buf(t, n+1), buf(t, n)
			randMask(r, a)
			randMask(r, b)
			w00, w10, w01, w11 := randWeights(r)
			if w00+w10+w01+w11 > 256 {
				w00, w10, w01, w11 = resampleWeights(r.Float32(), r.Float32())
			}
			want := make([]byte, n)
			resampleRowRef(want, a, b, w00, w10, w01, w11)
			for _, wide := range []bool{false, true} {
				withAVX2(wide, func() { resampleRow(&got[0], &a[0], &b[0], n, w00|w10<<16, w01|w11<<16) })
				if !bytes.Equal(got, want) {
					t.Fatalf("avx2 %v, n %d, weights %d %d %d %d: got %v, want %v", wide, n, w00, w10, w01, w11, got, want)
				}
				clear(got)
			}
		}
	}
}

// partialWeights splits 256, or less, over the four taps.
func partialWeights(r *rand.Rand) (w [4]uint32) {
	left := 256
	if r.IntN(2) == 0 {
		left = r.IntN(257)
	}
	for k := range 3 {
		w[k] = uint32(r.IntN(left + 1))
		left -= int(w[k])
	}
	w[3] = uint32(left)
	r.Shuffle(4, func(i, j int) { w[i], w[j] = w[j], w[i] })
	return w
}

func TestResamplePartialWeights(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	sizes := []int{1, 2, 15, 16, 17, 18, 31, 32, 33, 4096, 4097, 4098, 4112, 4113, 4114, 8193, 8209}
	for _, sw := range sizes {
		for _, sh := range []int{1, 2, 5} {
			for k := range 4 {
				w, h := sw+k&1, sh+k>>1
				buf := guarded
				if r.IntN(2) == 0 {
					buf = guardedFront
				}
				src, got := buf(t, sw*sh), buf(t, w*h)
				randMask(r, src)
				wt := partialWeights(r)
				want := make([]byte, w*h)
				resampleNaive(want, src, sw, sh, w, h, wt[0], wt[1], wt[2], wt[3])
				for _, wide := range []bool{false, true} {
					for i := range got {
						got[i] = 0xa5
					}
					withAVX2(wide, func() { Resample(got, src, sw, sh, w, h, wt[0], wt[1], wt[2], wt[3]) })
					if !bytes.Equal(got, want) {
						t.Fatalf("avx2 %v, %dx%d to %dx%d, weights %v", wide, sw, sh, w, h, wt)
					}
				}
			}
		}
	}
}

func TestResampleRowUnaligned(t *testing.T) {
	if !resampleAsm {
		t.Skip("no kernel")
	}
	r := rand.New(rand.NewPCG(23, 24))
	for n := resampleBlock; n <= 200; n++ {
		for _, buf := range []func(testing.TB, int) []byte{guarded, guardedFront} {
			off := r.IntN(9)
			a, b := buf(t, n+1+off)[off:], buf(t, n+1+off)[off:]
			randMask(r, a)
			randMask(r, b)
			w := partialWeights(r)
			d := buf(t, n+2*off+2)
			for i := range d {
				d[i] = 0x5a
			}
			want := bytes.Clone(d)
			resampleRowRef(want[off+1:off+1+n], a, b, w[0], w[1], w[2], w[3])
			for _, wide := range []bool{false, true} {
				withAVX2(wide, func() { resampleRow(&d[off+1], &a[0], &b[0], n, w[0]|w[1]<<16, w[2]|w[3]<<16) })
				if !bytes.Equal(d, want) {
					t.Fatalf("avx2 %v, n %d at %d, weights %v: got %v, want %v", wide, n, off, w, d, want)
				}
				for i := range d {
					d[i] = 0x5a
				}
			}
		}
	}
}

func FuzzResample(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6}, uint8(3), uint16(60), uint16(70), uint16(50), true, true)
	f.Fuzz(func(t *testing.T, src []byte, sw8 uint8, w00, w10, w01 uint16, wide, tall bool) {
		sw := int(sw8)
		if sw == 0 || len(src) < sw {
			t.Skip()
		}
		sh := len(src) / sw
		w, h := sw, sh
		if wide {
			w++
		}
		if tall {
			h++
		}
		w11 := uint32(256 - int(w00%257) - int(w10%257) - int(w01%257))
		want, got := make([]byte, w*h), make([]byte, w*h)
		resampleNaive(want, src, sw, sh, w, h, uint32(w00%257), uint32(w10%257), uint32(w01%257), w11)
		Resample(got, src, sw, sh, w, h, uint32(w00%257), uint32(w10%257), uint32(w01%257), w11)
		if !bytes.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

// pathName names the kernels withAVX2(wide) runs.
func pathName(wide bool) string {
	if wide {
		return "avx2"
	}
	return "base"
}

func BenchmarkResample(b *testing.B) {
	const sw, sh = 300, 120
	src := make([]byte, sw*sh)
	for i := range src {
		src[i] = byte(i * 7)
	}
	dst := make([]byte, (sw+1)*(sh+1))
	zero := make([]byte, sw)
	b.Run("go", func(b *testing.B) {
		for b.Loop() {
			resampleOld(dst, src, zero, sw, sh, sw+1, sh+1, 60, 70, 50, 76)
		}
	})
	for _, wide := range []bool{false, true} {
		b.Run(pathName(wide), func(b *testing.B) {
			withAVX2(wide, func() {
				for b.Loop() {
					Resample(dst, src, sw, sh, sw+1, sh+1, 60, 70, 50, 76)
				}
			})
		})
	}
}

func TestEvenAlpha(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	check := func(px []byte) {
		wa, wok := uint32(0), false
		if len(px) >= 4 {
			wa, wok = evenAlphaRef(px)
		}
		if a, ok := EvenAlpha(px); a != wa || ok != wok {
			t.Fatalf("%d bytes, %v: got %d %v, want %d %v", len(px), px, a, ok, wa, wok)
		}
	}
	for n := 0; n <= 70; n++ {
		for k := range 2 {
			px := guarded(t, 4*n)
			if k == 1 {
				px = guardedFront(t, 4*n)
			}
			a := byte(r.IntN(256))
			for i := range px {
				px[i] = byte(r.IntN(256))
				if i%4 == 3 {
					px[i] = a
				}
			}
			check(px)
			for i := 3; i < len(px); i += 4 {
				px[i] ^= byte(1 + r.IntN(255))
				check(px)
				px[i] = a
			}
		}
	}
	for range 5000 {
		n := 1 + r.IntN(1200)
		if r.IntN(4) == 0 {
			n = 16*chunk/4 + r.IntN(40)
		}
		px := make([]byte, 4*n)
		a := byte(r.IntN(256))
		for i := range px {
			px[i] = byte(r.IntN(256))
			if i%4 == 3 {
				px[i] = a
			}
		}
		if r.IntN(2) == 0 {
			px[4*r.IntN(n)+3] ^= byte(1 + r.IntN(255))
		}
		check(px)
	}
}

func TestEvenAlphaPositions(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 26))
	var ns []int
	for n := 1; n <= 100; n++ {
		ns = append(ns, n)
	}
	for _, c := range []int{16 * chunk / 4, 2 * 16 * chunk / 4} {
		for d := -20; d <= 20; d++ {
			ns = append(ns, c+d)
		}
	}
	for _, n := range ns {
		for _, buf := range []func(testing.TB, int) []byte{guarded, guardedFront} {
			px := buf(t, 4*n)
			for i := range px {
				px[i] = byte(r.IntN(256))
			}
			a := px[3]
			for i := 3; i < len(px); i += 4 {
				px[i] = a
			}
			check := func() {
				wa, wok := evenAlphaRef(px)
				if ga, gok := EvenAlpha(px); ga != wa || gok != wok {
					t.Fatalf("%d pixels: got %d %v, want %d %v", n, ga, gok, wa, wok)
				}
			}
			check()
			for _, p := range []int{0, 3, 4, 15, 16, 17, n / 2, n - 17, n - 16, n - 5, n - 4, n - 2, n - 1, 16*chunk/4 - 1, 16 * chunk / 4} {
				if p < 0 || p >= n {
					continue
				}
				for _, f := range []byte{1, 0x80, 0xff} {
					px[4*p+3] ^= f
					check()
					px[4*p+3] ^= f
				}
				px[4*p+2] ^= 0xff
				check()
				px[4*p+2] ^= 0xff
			}
		}
	}
}

func BenchmarkEvenAlpha(b *testing.B) {
	px := make([]byte, 4*1200)
	for i := 3; i < len(px); i += 4 {
		px[i] = 200
	}
	b.Run("go", func(b *testing.B) {
		for b.Loop() {
			evenAlphaRef(px)
		}
	})
	b.Run("asm", func(b *testing.B) {
		for b.Loop() {
			EvenAlpha(px)
		}
	})
}

// blendMaskLowpOld is BlendMaskLowp as it was, one pixel at a time.
func blendMaskLowpOld(dst, mask []byte, color uint32) {
	a := float32(color>>24) * (1.0 / 255)
	var s [4]uint32
	for k := range 3 {
		s[k] = uint32(float32(float32(float32(color>>(8*k)&0xff)*(1.0/255))*a*255) + 0.5)
	}
	s[3] = uint32(float32(a*255) + 0.5)
	blendMaskLowpRef(dst[:4*len(mask)], mask, &s)
}

func randLowpColor(r *rand.Rand) uint32 {
	c := r.Uint32()
	switch r.IntN(5) {
	case 0:
		c |= 0xff000000
	case 1:
		c &= 0x00ffffff
	case 2:
		c = c&0x00ffffff | uint32(1+r.IntN(254))<<24
	case 3:
		c |= 0x00ffffff
	}
	return c
}

func TestBlendMaskLowp(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	check := func(n int, front bool) {
		buf := guarded
		if front {
			buf = guardedFront
		}
		dst, mask := buf(t, 4*n), buf(t, n)
		randMask(r, mask)
		for i := range dst {
			dst[i] = byte(r.IntN(256))
		}
		if r.IntN(2) == 0 {
			for i := 3; i < len(dst); i += 4 {
				dst[i] = 255
			}
		}
		old := bytes.Clone(dst)
		want := bytes.Clone(dst)
		color := randLowpColor(r)
		blendMaskLowpOld(want, mask, color)
		for _, wide := range []bool{false, true} {
			copy(dst, old)
			withAVX2(wide, func() { BlendMaskLowp(dst, mask, color) })
			if !bytes.Equal(dst, want) {
				t.Fatalf("avx2 %v, color %#x, mask %v: got %v, want %v", wide, color, mask, dst, want)
			}
		}
	}
	for n := 0; n <= 70; n++ {
		for k := range 8 {
			check(n, k&1 != 0)
		}
	}
	for _, n := range []int{300, chunk - 1, chunk, chunk + 17, 3*chunk + 5} {
		check(n, false)
		check(n, true)
	}
}

func TestBlendMaskLowpColors(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	mask := make([]byte, 64)
	for i := range mask {
		mask[i] = byte(4 * i)
	}
	mask[63] = 255
	dst, want, old := make([]byte, 4*64), make([]byte, 4*64), make([]byte, 4*64)
	for a := range 256 {
		for c := range 256 {
			color := uint32(a)<<24 | uint32(c)*0x010101
			if c%3 == 1 {
				color = uint32(a)<<24 | uint32(c) | uint32(r.IntN(256))<<8 | uint32(r.IntN(256))<<16
			}
			for i := range dst {
				dst[i] = byte(r.IntN(256))
			}
			copy(want, dst)
			copy(old, dst)
			blendMaskLowpOld(want, mask, color)
			for _, wide := range []bool{false, true} {
				copy(dst, old)
				withAVX2(wide, func() { BlendMaskLowp(dst, mask, color) })
				if !bytes.Equal(dst, want) {
					t.Fatalf("avx2 %v, color %#x: got %v, want %v", wide, color, dst, want)
				}
			}
		}
	}
}

func BenchmarkBlendMaskLowp(b *testing.B) {
	const n = 1200
	dst := make([]byte, 4*n)
	full, aa := make([]byte, n), make([]byte, n)
	for i := range full {
		full[i] = 255
		aa[i] = byte(i * 37)
		if i%5 == 0 {
			aa[i] = 0
		}
	}
	for _, c := range []struct {
		name  string
		mask  []byte
		color uint32
	}{
		{"full/opaque", full, 0xff336699},
		{"full/over", full, 0x80336699},
		{"aa/opaque", aa, 0xff336699},
		{"aa/over", aa, 0x80336699},
	} {
		b.Run(c.name+"/go", func(b *testing.B) {
			for b.Loop() {
				blendMaskLowpOld(dst, c.mask, c.color)
			}
		})
		for _, wide := range []bool{false, true} {
			b.Run(c.name+"/"+pathName(wide), func(b *testing.B) {
				withAVX2(wide, func() {
					for b.Loop() {
						BlendMaskLowp(dst, c.mask, c.color)
					}
				})
			})
		}
	}
}
