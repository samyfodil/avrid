package kern

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

func randBytes(r *rand.Rand, b []byte) {
	for i := range b {
		switch r.IntN(4) {
		case 0:
			b[i] = 0
		case 1:
			b[i] = 255
		default:
			b[i] = byte(r.IntN(256))
		}
	}
}

// guardEither is n bytes against an unreadable page at their end or, at
// random, their start.
func guardEither(t *testing.T, r *rand.Rand, n int) []byte {
	if r.IntN(2) == 0 {
		return guarded(t, n)
	}
	return guardedFront(t, n)
}

func checkMorph(t *testing.T, r *rand.Rand, n, step, rad int, dilate bool) {
	t.Helper()
	size := (n-1)*step + 4
	src := guardEither(t, r, size)
	randBytes(r, src)
	got, want := guardEither(t, r, size), make([]byte, size)
	randBytes(r, want)
	copy(got, want)
	gh, ghRef := guardEither(t, r, 8*n), make([]byte, 8*n)
	MorphLine(got, src, n, step, rad, dilate, gh)
	morphLineRef(want, src, n, step, rad, dilate, ghRef)
	if !bytes.Equal(got, want) {
		t.Fatalf("MorphLine n=%d step=%d r=%d dilate=%v differs", n, step, rad, dilate)
	}
}

func TestMorphLine(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := 1; n <= 70; n++ {
		for _, rad := range []int{1, 2, 3, 5, 17, n - 1, n, n + 3} {
			for _, step := range []int{4, 12} {
				checkMorph(t, r, n, step, rad, true)
				checkMorph(t, r, n, step, rad, false)
			}
		}
	}
	for _, n := range []int{chunk - 1, chunk, chunk + 1, 2*chunk + 37} {
		for _, rad := range []int{1, 4, 100, chunk + 5} {
			checkMorph(t, r, n, 4, rad, true)
			checkMorph(t, r, n, 8, rad, false)
		}
	}
}

func FuzzMorphLine(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, uint8(1), uint8(4), true)
	f.Fuzz(func(t *testing.T, src []byte, rad, step uint8, dilate bool) {
		st := 4 + int(step)%16
		n := 1 + max(len(src)-4, 0)/st
		if len(src) < 4 {
			return
		}
		src = src[:(n-1)*st+4]
		got, want := make([]byte, len(src)), make([]byte, len(src))
		MorphLine(got, src, n, st, int(rad), dilate, make([]byte, 8*n))
		morphLineRef(want, src, n, st, int(rad), dilate, make([]byte, 8*n))
		if !bytes.Equal(got, want) {
			t.Fatalf("MorphLine n=%d step=%d r=%d differs", n, st, rad)
		}
	})
}

func checkArithmetic(t *testing.T, r *rand.Rand, n int, k *[4]float64) {
	t.Helper()
	a, b := guardEither(t, r, 4*n), guardEither(t, r, 4*n)
	randBytes(r, a)
	randBytes(r, b)
	got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
	Arithmetic(got, a, b, k)
	arithmeticRef(want, a, b, k)
	if !bytes.Equal(got, want) {
		t.Fatalf("Arithmetic n=%d k=%v differs", n, *k)
	}
}

func randK(r *rand.Rand) *[4]float64 {
	var k [4]float64
	for i := range k {
		switch r.IntN(6) {
		case 0:
			k[i] = 0
		case 1:
			k[i] = float64(float32(r.NormFloat64() * 1e6))
		case 2:
			k[i] = float64(float32(r.IntN(9)-4) / 4)
		default:
			k[i] = float64(float32(r.NormFloat64()))
		}
	}
	return &k
}

func TestArithmetic(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for n := range 71 {
		checkArithmetic(t, r, n, randK(r))
	}
	for range 200 {
		checkArithmetic(t, r, 1+r.IntN(300), randK(r))
	}
	checkArithmetic(t, r, 2*chunk+13, randK(r))
	checkArithmetic(t, r, 64, &[4]float64{0, 0.5, 0.5, 0})
	checkArithmetic(t, r, 64, &[4]float64{math.NaN(), 1, 0, 0})
	checkArithmetic(t, r, 64, &[4]float64{0, math.Inf(1), 0, 0})
	checkArithmetic(t, r, 64, &[4]float64{math.MaxFloat32, -math.MaxFloat32, math.MaxFloat32, 0})
	// Every byte pair, for k that put sums on the halves.
	a, b := make([]byte, 4*256*64), make([]byte, 4*256*64)
	for i := range len(a) / 4 {
		a[4*i], a[4*i+1], a[4*i+2], a[4*i+3] = byte(i), byte(i>>8), byte(i>>3), 255
		b[4*i], b[4*i+1], b[4*i+2], b[4*i+3] = byte(i>>8), byte(i), byte(i*7), 255
	}
	for _, k := range []*[4]float64{{0, 0.5, 0.5, 0}, {1, 0, 0, 0}, {0, 1, 0, 0.5 / 255}, {0.25, 0.25, 0.25, 0.25}} {
		got, want := make([]byte, len(a)), make([]byte, len(a))
		Arithmetic(got, a, b, k)
		arithmeticRef(want, a, b, k)
		if !bytes.Equal(got, want) {
			t.Fatalf("Arithmetic k=%v differs on byte pairs", *k)
		}
	}
}

func FuzzArithmetic(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 200, 100, 50, 255}, 0.5, 0.25, 0.25, 0.0)
	f.Fuzz(func(t *testing.T, ab []byte, k1, k2, k3, k4 float64) {
		n := len(ab) / 8
		k := &[4]float64{k1, k2, k3, k4}
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		Arithmetic(got, ab[:4*n], ab[4*n:8*n], k)
		arithmeticRef(want, ab[:4*n], ab[4*n:8*n], k)
		if !bytes.Equal(got, want) {
			t.Fatalf("Arithmetic k=%v differs", *k)
		}
	})
}

func BenchmarkMorphLine(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	const n = 512
	for _, c := range []struct {
		name string
		step int
	}{{"row", 4}, {"column", 4 * n}} {
		src := make([]byte, (n-1)*c.step+4)
		randBytes(r, src)
		dst, gh := make([]byte, len(src)), make([]byte, 8*n)
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(4 * n)
			for b.Loop() {
				MorphLine(dst, src, n, c.step, 3, true, gh)
			}
		})
		b.Run(c.name+"-ref", func(b *testing.B) {
			b.SetBytes(4 * n)
			for b.Loop() {
				morphLineRef(dst, src, n, c.step, 3, true, gh)
			}
		})
	}
}

func BenchmarkArithmetic(b *testing.B) {
	r := rand.New(rand.NewPCG(7, 8))
	a, c, out := make([]byte, 4*chunk), make([]byte, 4*chunk), make([]byte, 4*chunk)
	randBytes(r, a)
	randBytes(r, c)
	k := &[4]float64{0.5, 0.25, 0.75, 0.1}
	b.Run("asm", func(b *testing.B) {
		b.SetBytes(int64(len(a)))
		for b.Loop() {
			Arithmetic(out, a, c, k)
		}
	})
	b.Run("ref", func(b *testing.B) {
		b.SetBytes(int64(len(a)))
		for b.Loop() {
			arithmeticRef(out, a, c, k)
		}
	})
}

func randKernel(r *rand.Rand, n int) []float32 {
	k := make([]float32, n)
	for i := range k {
		switch r.IntN(5) {
		case 0:
			k[i] = 0
		case 1:
			k[i] = float32(r.IntN(9) - 4)
		case 2:
			k[i] = float32(r.NormFloat64() * 1e30)
		default:
			k[i] = float32(r.NormFloat64())
		}
	}
	return k
}

func checkConvolve(t *testing.T, r *rand.Rand, n, ow, oh int, k []float32, div, bias float64, straight bool) {
	t.Helper()
	stride := 4*(n+ow) + 4*r.IntN(3)
	src := guardEither(t, r, (oh-1)*stride+4*(n-1+ow))
	randBytes(r, src)
	var pre []byte
	if straight {
		pre = guardEither(t, r, 4*n)
		randBytes(r, pre)
	}
	got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
	ConvolveRow(got, src, n, stride, ow, oh, k, div, bias, pre)
	convolveRowRef(want, src, n, stride, ow, oh, k, div, bias, pre)
	if !bytes.Equal(got, want) {
		t.Fatalf("ConvolveRow n=%d %dx%d div=%v bias=%v straight=%v differs", n, ow, oh, div, bias, straight)
	}
}

func TestConvolveRow(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	divs := []float64{1, 16, -3, 0.001, 1e-30, float64(float32(r.Float64()))}
	for n := 1; n <= 70; n++ {
		ow, oh := 1+r.IntN(5), 1+r.IntN(5)
		k := randKernel(r, ow*oh)
		div := divs[r.IntN(len(divs))]
		bias := float64(float32(r.NormFloat64())) * 255
		checkConvolve(t, r, n, ow, oh, k, div, bias, false)
		checkConvolve(t, r, n, ow, oh, k, div, bias, true)
	}
	for range 100 {
		ow, oh := 1+r.IntN(4), 1+r.IntN(4)
		k := make([]float32, ow*oh)
		for i := range k {
			k[i] = float32(r.IntN(5))
		}
		// Integer kernels and divisors put sums on the halves.
		div := float64(1 + r.IntN(8))
		checkConvolve(t, r, 1+r.IntN(40), ow, oh, k, div, float64(r.IntN(3))*127.5, r.IntN(2) == 0)
	}
	// Chunks of 16384/taps pixels.
	checkConvolve(t, r, 1500, 5, 5, randKernel(r, 25), 7, 0, false)
	checkConvolve(t, r, 3, 70, 70, randKernel(r, 4900), 1, 0, true)
	checkConvolve(t, r, 2, 129, 128, randKernel(r, 129*128), 1, 0, false)
	k := randKernel(r, 9)
	checkConvolve(t, r, 20, 3, 3, k, 0, 0, false)
	checkConvolve(t, r, 20, 3, 3, k, math.NaN(), 0, true)
	checkConvolve(t, r, 20, 3, 3, k, 1, math.Inf(-1), false)
	k[4] = float32(math.Inf(1))
	checkConvolve(t, r, 20, 3, 3, k, 1, 0, false)
}

func FuzzConvolveRow(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, uint8(2), uint8(1), float32(1), float32(0.5), float32(2), float32(0), true)
	f.Fuzz(func(t *testing.T, src []byte, w, h uint8, k0, k1, div, bias float32, straight bool) {
		ow, oh := 1+int(w)%3, 1+int(h)%3
		k := make([]float32, ow*oh)
		for i := range k {
			k[i] = k0 + float32(i)*k1
		}
		stride := 4 * (ow + 2)
		n := 3
		if len(src) < (oh-1)*stride+4*(n-1+ow) {
			return
		}
		var pre []byte
		if straight {
			pre = src[:4*n]
		}
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		ConvolveRow(got, src, n, stride, ow, oh, k, float64(div), float64(bias)*255, pre)
		convolveRowRef(want, src, n, stride, ow, oh, k, float64(div), float64(bias)*255, pre)
		if !bytes.Equal(got, want) {
			t.Fatalf("ConvolveRow %dx%d k=%v div=%v bias=%v differs", ow, oh, k, div, bias)
		}
	})
}

func BenchmarkConvolveRow(b *testing.B) {
	r := rand.New(rand.NewPCG(11, 12))
	const n = 512
	stride := 4 * (n + 2)
	src, out, pre := make([]byte, 3*stride), make([]byte, 4*n), make([]byte, 4*n)
	randBytes(r, src)
	randBytes(r, pre)
	k := []float32{1, 2, 1, 2, 4, 2, 1, 2, 1}
	for _, c := range []struct {
		name string
		pre  []byte
		f    func([]byte, []byte, int, int, int, int, []float32, float64, float64, []byte)
	}{{"asm", nil, ConvolveRow}, {"ref", nil, convolveRowRef}, {"straight-asm", pre, ConvolveRow}, {"straight-ref", pre, convolveRowRef}} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(4 * n)
			for b.Loop() {
				c.f(out, src, n, stride, 3, 3, k, 16, 0, c.pre)
			}
		})
	}
}

func randTurbulence(r *rand.Rand) *Turbulence {
	t := new(Turbulence)
	for i, v := range r.Perm(256) {
		t.Lattice[i] = int32(v)
	}
	for i := range 256 {
		for c := range 2 {
			for ch := range 4 {
				t.Grad[i][c][ch] = r.Float64()*2 - 1
			}
		}
	}
	for i := range 258 {
		t.Lattice[256+i] = t.Lattice[i]
		t.Grad[256+i] = t.Grad[i]
	}
	return t
}

func checkTurbulence(t *testing.T, r *rand.Rand, z *Turbulence, n, x0 int, ox, py, fx, fy float64, octaves int, fractal bool, st *[4]int) {
	t.Helper()
	got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
	TurbulenceRow(got, n, x0, ox, py, z, fx, fy, octaves, fractal, st)
	turbulenceRowRef(want, n, x0, ox, py, z, fx, fy, octaves, fractal, st)
	if !bytes.Equal(got, want) {
		t.Fatalf("TurbulenceRow n=%d x0=%d ox=%v py=%v f=%v,%v octaves=%d fractal=%v st=%v differs", n, x0, ox, py, fx, fy, octaves, fractal, st)
	}
}

func randStitch(r *rand.Rand) *[4]int {
	switch r.IntN(3) {
	case 0:
		return nil
	case 1:
		w, h := 1+r.IntN(40), 1+r.IntN(40)
		return &[4]int{w, h, 4096 + r.IntN(50) - 25 + w, 4096 + r.IntN(50) - 25 + h}
	}
	return &[4]int{r.IntN(1e9), r.IntN(1e9), r.IntN(2e9) - 1e9, r.IntN(2e9) - 1e9}
}

func TestTurbulenceRow(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	z := randTurbulence(r)
	coord := func() float64 {
		switch r.IntN(5) {
		case 0:
			return float64(r.IntN(2000) - 1000)
		case 1:
			return r.NormFloat64() * 1e18
		case 2:
			return -0.5 - float64(r.IntN(100))
		}
		return r.NormFloat64() * 500
	}
	freq := func() float64 {
		switch r.IntN(4) {
		case 0:
			return 0
		case 1:
			return float64(float32(r.Float64() * 4))
		}
		return float64(float32(r.Float64() * 0.1))
	}
	for n := range 71 {
		checkTurbulence(t, r, z, n, r.IntN(4000)-2000, coord(), coord(), freq(), freq(), r.IntN(6), r.IntN(2) == 0, randStitch(r))
	}
	for range 200 {
		checkTurbulence(t, r, z, 1+r.IntN(20), r.IntN(4000)-2000, coord(), coord(), freq(), freq(), r.IntN(33), r.IntN(2) == 0, randStitch(r))
	}
	checkTurbulence(t, r, z, 1000, 0, 3.5, 7.25, 0.05, 0.05, 32, true, nil)
	checkTurbulence(t, r, z, 300, -150, 0.5, 0.5, 0.02, 0.03, 4, false, &[4]int{10, 12, 4096 + 10, 4096 + 12})
	checkTurbulence(t, r, z, 10, 0, math.NaN(), 0, 0.05, 0.05, 2, true, nil)
	checkTurbulence(t, r, z, 10, 0, 0, 0, math.Inf(1), 0.05, 2, false, nil)
	checkTurbulence(t, r, z, 10, 0, 0, 0, 0.05, 0.05, -3, true, nil)
}

func FuzzTurbulenceRow(f *testing.F) {
	f.Add(int16(3), 0.5, 1.5, 0.05, 0.07, uint8(3), true, int32(0), int32(0))
	z := randTurbulence(rand.New(rand.NewPCG(15, 16)))
	f.Fuzz(func(t *testing.T, x0 int16, ox, py, fx, fy float64, octaves uint8, fractal bool, w, h int32) {
		var st *[4]int
		if w != 0 || h != 0 {
			st = &[4]int{int(w), int(h), 4096 + int(w), 4096 + int(h)}
		}
		got, want := make([]byte, 4*8), make([]byte, 4*8)
		TurbulenceRow(got, 8, int(x0), ox, py, z, fx, fy, int(octaves%40), fractal, st)
		turbulenceRowRef(want, 8, int(x0), ox, py, z, fx, fy, int(octaves%40), fractal, st)
		if !bytes.Equal(got, want) {
			t.Fatalf("TurbulenceRow differs")
		}
	})
}

func BenchmarkTurbulenceRow(b *testing.B) {
	z := randTurbulence(rand.New(rand.NewPCG(17, 18)))
	out := make([]byte, 4*512)
	for _, c := range []struct {
		name string
		f    func([]byte, int, int, float64, float64, *Turbulence, float64, float64, int, bool, *[4]int)
	}{{"asm", TurbulenceRow}, {"ref", turbulenceRowRef}} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(4 * 512)
			for b.Loop() {
				c.f(out, 512, 0, -0.5, 100.5, z, 0.05, 0.05, 3, true, nil)
			}
		})
	}
}

func TestPorterDuff(t *testing.T) {
	r := rand.New(rand.NewPCG(19, 20))
	check := func(n int, wa, wb Weight) {
		t.Helper()
		a, b := guardEither(t, r, 4*n), guardEither(t, r, 4*n)
		randBytes(r, a)
		randBytes(r, b)
		got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
		PorterDuff(got, a, b, wa, wb)
		porterDuffRef(want, a, b, wa, wb)
		if !bytes.Equal(got, want) {
			t.Fatalf("PorterDuff n=%d weights %d, %d differs", n, wa, wb)
		}
	}
	for wa := range Weight(4) {
		for wb := range Weight(4) {
			for n := range 71 {
				check(n, wa, wb)
			}
			check(2*chunk+7, wa, wb)
		}
	}
}

func FuzzPorterDuff(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 200, 100, 50, 255}, uint8(1), uint8(3))
	f.Fuzz(func(t *testing.T, ab []byte, wa, wb uint8) {
		n := len(ab) / 8
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		PorterDuff(got, ab[:4*n], ab[4*n:8*n], Weight(wa%5), Weight(wb%5))
		porterDuffRef(want, ab[:4*n], ab[4*n:8*n], Weight(wa%5), Weight(wb%5))
		if !bytes.Equal(got, want) {
			t.Fatalf("PorterDuff weights %d, %d differs", wa%5, wb%5)
		}
	})
}

func BenchmarkPorterDuff(b *testing.B) {
	r := rand.New(rand.NewPCG(21, 22))
	a, c, out := make([]byte, 4*chunk), make([]byte, 4*chunk), make([]byte, 4*chunk)
	randBytes(r, a)
	randBytes(r, c)
	for _, f := range []struct {
		name string
		f    func([]byte, []byte, []byte, Weight, Weight)
	}{{"asm", PorterDuff}, {"ref", porterDuffRef}} {
		b.Run(f.name, func(b *testing.B) {
			b.SetBytes(int64(len(a)))
			for b.Loop() {
				f.f(out, a, c, WeightAlpha, WeightInvAlpha)
			}
		})
	}
}

func TestTransfer(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 24))
	lut := new([1024]byte)
	check := func(src []byte) {
		t.Helper()
		got, want := guardEither(t, r, len(src)), make([]byte, len(src))
		copy(got, src)
		copy(want, src)
		Transfer(got, lut)
		transferRef(want, lut)
		if !bytes.Equal(got, want) {
			t.Fatalf("Transfer of %d bytes differs", len(src))
		}
	}
	for range 4 {
		randBytes(r, lut[:])
		for n := range 71 {
			src := make([]byte, 4*n)
			randBytes(r, src)
			check(src)
		}
		check(make([]byte, 4*(2*chunk+5)))
		// Every color with every alpha.
		all := make([]byte, 4*256*256)
		for i := range 256 * 256 {
			all[4*i], all[4*i+1], all[4*i+2], all[4*i+3] = byte(i), byte(i>>3), byte(255-i), byte(i>>8)
		}
		check(all)
	}
	for i := range lut {
		lut[i] = byte(i)
	}
	check(make([]byte, 4*300))
}

func FuzzTransfer(f *testing.F) {
	f.Add([]byte{10, 20, 30, 40}, []byte{1, 2, 3})
	f.Fuzz(func(t *testing.T, src, seed []byte) {
		lut := new([1024]byte)
		for i := range lut {
			if len(seed) > 0 {
				lut[i] = seed[i%len(seed)] + byte(i)
			}
		}
		src = src[:len(src)&^3]
		got, want := bytes.Clone(src), bytes.Clone(src)
		Transfer(got, lut)
		transferRef(want, lut)
		if !bytes.Equal(got, want) {
			t.Fatalf("Transfer differs")
		}
	})
}

func BenchmarkTransfer(b *testing.B) {
	r := rand.New(rand.NewPCG(25, 26))
	src, buf, lut := make([]byte, 4*chunk), make([]byte, 4*chunk), new([1024]byte)
	randBytes(r, src)
	randBytes(r, lut[:])
	for _, c := range []struct {
		name string
		f    func([]byte, *[1024]byte)
	}{{"asm", Transfer}, {"ref", transferRef}} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			for b.Loop() {
				copy(buf, src)
				c.f(buf, lut)
			}
		})
	}
}

func checkDisplace(t *testing.T, r *rand.Rand, n, x, y, w, h int, scale float32, xc, yc int) {
	t.Helper()
	m, src := guardEither(t, r, 4*n), guardEither(t, r, 4*w*h)
	randBytes(r, m)
	randBytes(r, src)
	got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
	randBytes(r, got)
	DisplaceRow(got, m, src, n, x, y, w, h, scale, xc, yc)
	displaceRowRef(want, m, src, n, x, y, w, h, scale, xc, yc)
	if !bytes.Equal(got, want) {
		t.Fatalf("DisplaceRow n=%d at %d,%d of %dx%d scale=%v channels %d,%d differs", n, x, y, w, h, scale, xc, yc)
	}
}

func TestDisplaceRow(t *testing.T) {
	r := rand.New(rand.NewPCG(27, 28))
	scales := []float32{0, 1, -1, 20, -37.5, 0.5, 300, 1e30, -1e30, float32(r.NormFloat64() * 50)}
	for n := range 71 {
		w, h := n+r.IntN(30), 1+r.IntN(40)
		x := r.IntN(w - n + 1)
		checkDisplace(t, r, n, x, r.IntN(h), w, h, scales[r.IntN(len(scales))], r.IntN(4), r.IntN(4))
	}
	for range 200 {
		w, h := 1+r.IntN(100), 1+r.IntN(100)
		n := r.IntN(w + 1)
		checkDisplace(t, r, n, r.IntN(w-n+1), r.IntN(h), w, h, float32(r.NormFloat64()*float64(w)), r.IntN(4), r.IntN(4))
	}
	checkDisplace(t, r, 2*chunk+9, 0, 3, 2*chunk+9, 5, 40, 0, 3)
	checkDisplace(t, r, 64, 0, 0, 64, 4, float32(math.NaN()), 1, 2)
	checkDisplace(t, r, 64, 0, 0, 64, 4, float32(math.Inf(-1)), 2, 1)
	checkDisplace(t, r, 8, 0, 0, 0, 0, 5, 0, 1)
}

func FuzzDisplaceRow(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, float32(10), uint8(0), uint8(1), uint8(3))
	f.Fuzz(func(t *testing.T, m []byte, scale float32, xc, yc, y uint8) {
		n := len(m) / 4
		w, h := n+3, 9
		src := make([]byte, 4*w*h)
		for i := range src {
			src[i] = byte(i * 7)
		}
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		DisplaceRow(got, m, src, n, 1, int(y)%h, w, h, scale, int(xc)%4, int(yc)%4)
		displaceRowRef(want, m, src, n, 1, int(y)%h, w, h, scale, int(xc)%4, int(yc)%4)
		if !bytes.Equal(got, want) {
			t.Fatalf("DisplaceRow differs")
		}
	})
}

func BenchmarkDisplaceRow(b *testing.B) {
	r := rand.New(rand.NewPCG(29, 30))
	const w, h = 512, 64
	m, src, out := make([]byte, 4*w), make([]byte, 4*w*h), make([]byte, 4*w)
	randBytes(r, m)
	randBytes(r, src)
	for _, c := range []struct {
		name string
		f    func([]byte, []byte, []byte, int, int, int, int, int, float32, int, int)
	}{{"asm", DisplaceRow}, {"ref", displaceRowRef}} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(4 * w)
			for b.Loop() {
				c.f(out, m, src, w, 0, 30, w, h, 20, 0, 1)
			}
		})
	}
}

func checkLight(t *testing.T, r *rand.Rand, n, stride, x, y int, ss, kc, ox, oy float64, l, lc *[3]float64, point bool, exp float64) {
	t.Helper()
	src := guardEither(t, r, 2*stride+4*(n+2))
	randBytes(r, src)
	if r.IntN(3) == 0 {
		for i := 3; i < len(src); i += 4 {
			src[i] = byte(r.IntN(2) * 255)
		}
	}
	got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
	randBytes(r, got)
	specular := exp != 0
	if specular {
		SpecularRow(got, src, n, stride, x, y, ss, kc, ox, oy, l, lc, point, exp)
	} else {
		DiffuseRow(got, src, n, stride, x, y, ss, kc, ox, oy, l, lc, point)
	}
	lightRowRef(want, src, n, stride, x, y, ss, kc, ox, oy, l, lc, point, specular, exp)
	if !bytes.Equal(got, want) {
		t.Fatalf("light row n=%d stride=%d at %d,%d ss=%v kc=%v o=%v,%v l=%v lc=%v point=%v exp=%v differs", n, stride, x, y, ss, kc, ox, oy, *l, *lc, point, exp)
	}
}

func randLight(r *rand.Rand) (ss, kc, ox, oy float64, l, lc [3]float64) {
	ss = float64(float32(r.Float64()*10)) / 255
	kc = float64(float32(r.Float64() * 3))
	ox, oy = float64(float32(r.NormFloat64()*40)), float64(float32(r.NormFloat64()*40))
	for i := range 3 {
		l[i] = float64(float32(r.NormFloat64() * 100))
		lc[i] = float64(r.IntN(256))
	}
	if r.IntN(2) == 0 {
		u := unit3(l[0], l[1], l[2])
		l = [3]float64{float64(float32(u[0])), float64(float32(u[1])), float64(float32(u[2]))}
	}
	return
}

// lightExps are specular exponents: 0 for diffuse, integers the kernels
// raise to, and others that run the reference.
var lightExps = []float64{0, 0, 1, 2, 3, 20, 64, 127, 128, 1.5, 129, 0.5, -2}

func TestLightRow(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 32))
	for n := range 71 {
		for _, point := range []bool{false, true} {
			ss, kc, ox, oy, l, lc := randLight(r)
			exp := lightExps[r.IntN(len(lightExps))]
			checkLight(t, r, n, 4*(n+2)+4*r.IntN(5), r.IntN(300), r.IntN(300), ss, kc, ox, oy, &l, &lc, point, exp)
		}
	}
	for range 600 {
		ss, kc, ox, oy, l, lc := randLight(r)
		n := r.IntN(200)
		exp := float64(r.IntN(129))
		checkLight(t, r, n, 4*(n+2), r.IntN(1<<20)-1<<19, r.IntN(1<<20)-1<<19, ss, kc, ox, oy, &l, &lc, r.IntN(2) == 0, exp)
	}
	ss, kc, ox, oy, l, lc := randLight(r)
	checkLight(t, r, 2*chunk+5, 4*(2*chunk+7), 1, 1, ss, kc, ox, oy, &l, &lc, true, 0)
	checkLight(t, r, 2*chunk+5, 4*(2*chunk+7), 1, 1, ss, kc, ox, oy, &l, &lc, false, 30)
	zero, down := [3]float64{}, [3]float64{0, 0, -1}
	for _, exp := range []float64{0, 1, 7} {
		checkLight(t, r, 30, 4*32, 3, 4, 0, 1, 3.5, 4.5, &zero, &lc, true, exp)
		checkLight(t, r, 30, 4*32, 3, 4, 0, 1, 3.5, 4.5, &down, &lc, false, exp)
		checkLight(t, r, 30, 4*32, 3, 4, 3e36, 1e30, 0, 0, &l, &lc, false, exp)
		checkLight(t, r, 30, 4*32, 3, 4, 3e36, 2, 0, 0, &l, &lc, true, exp)
		checkLight(t, r, 30, 4*32, 3, 4, 1e-3, 3e38, 0, 0, &l, &lc, true, exp)
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		bad := l
		bad[1] = v
		checkLight(t, r, 30, 4*32, 3, 4, ss, kc, ox, oy, &bad, &lc, true, 0)
		checkLight(t, r, 30, 4*32, 3, 4, v, kc, ox, oy, &l, &lc, false, 5)
		checkLight(t, r, 30, 4*32, 3, 4, ss, kc, ox, oy, &l, &lc, false, v)
	}
	// Normals past float64's range, and constants that would show a
	// power under 2⁻¹⁰²².
	huge := [3]float64{1e308, 1e308, 1e308}
	for _, exp := range []float64{0, 1, 3} {
		checkLight(t, r, 30, 4*32, 3, 4, 1e306, kc, ox, oy, &l, &lc, true, exp)
		checkLight(t, r, 30, 4*32, 3, 4, ss, 1e308, 0, 0, &l, &huge, false, exp)
		checkLight(t, r, 30, 4*32, 3, 4, ss, kc, 1e308, -1e308, &huge, &lc, true, exp)
	}
}

func FuzzLightRow(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24}, 0.03, 1.5, 10.0, -20.0, 5.0, true, uint8(20))
	f.Fuzz(func(t *testing.T, a []byte, ss, kc, lx, ly, lz float64, point bool, exp uint8) {
		n := len(a)/12 - 2
		if n <= 0 {
			return
		}
		stride := 4 * (n + 2)
		src := a[:3*stride]
		l, lc := [3]float64{lx, ly, lz}, [3]float64{255, 128, 3}
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		e := float64(exp % 130)
		if e == 0 {
			DiffuseRow(got, src, n, stride, 7, 9, ss, kc, 1.5, -2, &l, &lc, point)
		} else {
			SpecularRow(got, src, n, stride, 7, 9, ss, kc, 1.5, -2, &l, &lc, point, e)
		}
		lightRowRef(want, src, n, stride, 7, 9, ss, kc, 1.5, -2, &l, &lc, point, e != 0, e)
		if !bytes.Equal(got, want) {
			t.Fatalf("light row differs")
		}
	})
}

func BenchmarkLightRow(b *testing.B) {
	r := rand.New(rand.NewPCG(33, 34))
	const w = 512
	src, out := make([]byte, 3*4*(w+2)), make([]byte, 4*w)
	randBytes(r, src)
	ss, kc, ox, oy, l, lc := randLight(r)
	for _, impl := range []string{"asm", "ref"} {
		for _, exp := range []float64{0, 20} {
			for _, point := range []bool{false, true} {
				b.Run(fmt.Sprintf("%s/exp=%v/point=%v", impl, exp, point), func(b *testing.B) {
					b.SetBytes(4 * w)
					for b.Loop() {
						switch {
						case impl == "ref":
							lightRowRef(out, src, w, 4*(w+2), 1, 30, ss, kc, ox, oy, &l, &lc, point, exp != 0, exp)
						case exp == 0:
							DiffuseRow(out, src, w, 4*(w+2), 1, 30, ss, kc, ox, oy, &l, &lc, point)
						default:
							SpecularRow(out, src, w, 4*(w+2), 1, 30, ss, kc, ox, oy, &l, &lc, point, exp)
						}
					}
				})
			}
		}
	}
}

func TestBlend(t *testing.T) {
	r := rand.New(rand.NewPCG(35, 36))
	check := func(n int, mode uint32) {
		t.Helper()
		a, b := guardEither(t, r, 4*n), guardEither(t, r, 4*n)
		randBytes(r, a)
		randBytes(r, b)
		got, want := guardEither(t, r, 4*n), make([]byte, 4*n)
		Blend(got, a, b, mode)
		feBlendRef(want, a, b, mode)
		if !bytes.Equal(got, want) {
			t.Fatalf("Blend n=%d mode %d differs", n, mode)
		}
	}
	for mode := range uint32(9) {
		for n := range 71 {
			check(n, mode)
		}
		check(2*chunk+7, mode)
	}
	check(64, 1<<31)
	every := make([]byte, 4*256*256)
	for i := range 256 * 256 {
		every[4*i], every[4*i+1], every[4*i+2], every[4*i+3] = byte(i), byte(i>>8), 255-byte(i), byte(i>>8)
	}
	other := make([]byte, len(every))
	for i := range 256 * 256 {
		other[4*i], other[4*i+1], other[4*i+2], other[4*i+3] = byte(i>>8), byte(i), byte(i*7), byte(i)
	}
	got, want := make([]byte, len(every)), make([]byte, len(every))
	for mode := range uint32(7) {
		Blend(got, every, other, mode)
		feBlendRef(want, every, other, mode)
		if !bytes.Equal(got, want) {
			t.Fatalf("Blend over every byte pair, mode %d, differs", mode)
		}
	}
}

func FuzzBlend(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 200, 100, 50, 255, 9, 8, 7, 6, 5, 4, 3, 2}, []byte{255, 0, 128, 64, 1, 2, 3, 4, 250, 251, 252, 253, 0, 0, 0, 0}, uint32(2))
	f.Fuzz(func(t *testing.T, a, b []byte, mode uint32) {
		n := min(len(a), len(b)) &^ 3
		got, want := make([]byte, n), make([]byte, n)
		Blend(got, a, b, mode)
		feBlendRef(want, a[:n], b[:n], mode)
		if !bytes.Equal(got, want) {
			t.Fatalf("Blend mode %d differs", mode)
		}
	})
}

func BenchmarkBlend(b *testing.B) {
	r := rand.New(rand.NewPCG(37, 38))
	const n = 4096
	x, y, out := make([]byte, 4*n), make([]byte, 4*n), make([]byte, 4*n)
	randBytes(r, x)
	randBytes(r, y)
	for _, mode := range []uint32{0, 2, 5} {
		for _, c := range []struct {
			name string
			f    func([]byte, []byte, []byte, uint32)
		}{{"asm", Blend}, {"ref", feBlendRef}} {
			b.Run(fmt.Sprintf("%s/mode=%d", c.name, mode), func(b *testing.B) {
				b.SetBytes(4 * n)
				for b.Loop() {
					c.f(out, x, y, mode)
				}
			})
		}
	}
}
