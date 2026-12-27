package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"unsafe"
)

// vp8Bytes fills b with random samples, in some calls only extreme ones.
func vp8Bytes(r *rand.Rand, b []byte) {
	extreme := r.IntN(3) == 0
	for i := range b {
		b[i] = byte(r.Uint32())
		if extreme {
			b[i] = []byte{0, 1, 254, 255}[r.IntN(4)]
		}
	}
}

// vp8Lengths is every length to 70 and some that cross vector blocks and
// chunks.
func vp8Lengths() []int {
	var n []int
	for i := range 71 {
		n = append(n, i)
	}
	return append(n, 255, 256, 1000, 1001, 2*chunk+3, 2*2*chunk+37)
}

func checkFancy(t *testing.T, r *rand.Rand, w int, front bool) {
	h := (w + 1) / 2
	near, far, got := guarded(t, h), guarded(t, h), guarded(t, w)
	if front {
		near, far, got = guardedFront(t, h), guardedFront(t, h), guardedFront(t, w)
	}
	vp8Bytes(r, near)
	vp8Bytes(r, far)
	want := make([]byte, w)
	FancyUpsample(got, near, far)
	fancyRef(want, near, far)
	if !bytes.Equal(got, want) {
		t.Fatalf("w %d near %v far %v\n got  %v\n want %v", w, near, far, got, want)
	}
}

func TestFancyUpsample(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, w := range vp8Lengths() {
		for i := range 4 {
			checkFancy(t, r, w, i&1 == 1)
		}
	}
}

func FuzzFancyUpsample(f *testing.F) {
	f.Add([]byte{0, 255, 17, 90, 128, 3, 250, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 255, 255, 0, 0, 200, 100})
	f.Fuzz(func(t *testing.T, data []byte) {
		w := len(data) / 2
		h := (w + 1) / 2
		near, far := data[:h], data[h:2*h]
		got, want := make([]byte, w), make([]byte, w)
		FancyUpsample(got, near, far)
		fancyRef(want, near, far)
		if !bytes.Equal(got, want) {
			t.Fatalf("near %v far %v\n got  %v\n want %v", near, far, got, want)
		}
	})
}

func BenchmarkFancyUpsample(b *testing.B) {
	near, far, out := make([]byte, 320), make([]byte, 320), make([]byte, 640)
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		FancyUpsample(out, near, far)
	}
}

func BenchmarkFancyUpsampleRef(b *testing.B) {
	near, far, out := make([]byte, 320), make([]byte, 320), make([]byte, 640)
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		fancyRef(out, near, far)
	}
}

func TestYUVToRGBA(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, n := range vp8Lengths() {
		for i := range 4 {
			g := guarded
			if i&1 == 1 {
				g = guardedFront
			}
			y, u, v, got := g(t, n), g(t, n), g(t, n), g(t, 4*n)
			vp8Bytes(r, y)
			vp8Bytes(r, u)
			vp8Bytes(r, v)
			want := make([]byte, 4*n)
			YUVToRGBA(got, y, u, v)
			yuvRef(want, y, u, v)
			if !bytes.Equal(got, want) {
				t.Fatalf("n %d\n got  %v\n want %v", n, got, want)
			}
		}
	}
}

// Every (y, u, v) converts as the reference does.
func TestYUVToRGBAAll(t *testing.T) {
	y, u, v := make([]byte, 256*256), make([]byte, 256*256), make([]byte, 256*256)
	got, want := make([]byte, 4*256*256), make([]byte, 4*256*256)
	for c := range 256 {
		for i := range y {
			y[i], u[i], v[i] = byte(c), byte(i), byte(i>>8)
		}
		YUVToRGBA(got, y, u, v)
		yuvRef(want, y, u, v)
		if !bytes.Equal(got, want) {
			t.Fatalf("y = %d differs", c)
		}
	}
}

func BenchmarkYUVToRGBA(b *testing.B) {
	y, u, v, out := make([]byte, 640), make([]byte, 640), make([]byte, 640), make([]byte, 4*640)
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		YUVToRGBA(out, y, u, v)
	}
}

func BenchmarkYUVToRGBARef(b *testing.B) {
	y, u, v, out := make([]byte, 640), make([]byte, 640), make([]byte, 640), make([]byte, 4*640)
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		yuvRef(out, y, u, v)
	}
}

// vp8Coeffs fills c with random coefficients: small, any int16, extreme or
// DC only.
func vp8Coeffs(r *rand.Rand, c *[16]int16) {
	mode := r.IntN(4)
	for i := range c {
		switch mode {
		case 0:
			c[i] = int16(r.IntN(257) - 128)
		case 1:
			c[i] = int16(r.Uint32())
		case 2:
			c[i] = []int16{-32768, -32767, -1, 0, 1, 32767}[r.IntN(6)]
		default:
			c[i] = 0
			if i == 0 {
				c[i] = int16(r.Uint32())
			}
		}
	}
}

// checkVP8IDCT runs VP8IDCT on random coefficients in cb and samples in
// dst, rows stride apart.
func checkVP8IDCT(t *testing.T, r *rand.Rand, dst, cb []byte, stride int) {
	c := (*[16]int16)(unsafe.Pointer(&cb[0]))
	vp8Coeffs(r, c)
	vp8Bytes(r, dst)
	want := bytes.Clone(dst)
	VP8IDCT(dst, stride, c)
	vp8idctRef(want, stride, c)
	if !bytes.Equal(dst, want) {
		t.Fatalf("stride %d c %v\n got  %v\n want %v", stride, *c, dst, want)
	}
}

func TestVP8IDCT(t *testing.T) {
	for _, on := range []bool{false, true} {
		withVP8IDCTAsm(on, func() {
			r := rand.New(rand.NewPCG(5, 6))
			for _, stride := range []int{4, 5, 32, 37} {
				for _, g := range []func(testing.TB, int) []byte{guarded, guardedFront} {
					dst, cb := g(t, 3*stride+4), g(t, 32)
					for range 2000 {
						checkVP8IDCT(t, r, dst, cb, stride)
					}
				}
			}
		})
	}
}

func FuzzVP8IDCT(f *testing.F) {
	f.Add([]byte("\x00\x80\xff\x7f\x01\x00\x10\x00 coefficients and samples \xff\x00\x80"))
	f.Fuzz(func(t *testing.T, data []byte) {
		var c [16]int16
		for i := range c {
			if 2*i+1 < len(data) {
				c[i] = int16(data[2*i]) | int16(data[2*i+1])<<8
			}
		}
		got := make([]byte, 3*8+4)
		for i := range got {
			got[i] = byte(i * 37)
			if 32+i < len(data) {
				got[i] = data[32+i]
			}
		}
		want := bytes.Clone(got)
		VP8IDCT(got, 8, &c)
		vp8idctRef(want, 8, &c)
		if !bytes.Equal(got, want) {
			t.Fatalf("c %v\n got  %v\n want %v", c, got, want)
		}
	})
}

func benchVP8IDCT(b *testing.B, ref bool) {
	r := rand.New(rand.NewPCG(9, 10))
	var c [16]int16
	for i := range c {
		c[i] = int16(r.IntN(257) - 128)
	}
	dst := make([]byte, 32*4)
	for b.Loop() {
		if ref {
			vp8idctRef(dst, 32, &c)
		} else {
			VP8IDCT(dst, 32, &c)
		}
	}
}

func BenchmarkVP8IDCT(b *testing.B)    { benchVP8IDCT(b, false) }
func BenchmarkVP8IDCTRef(b *testing.B) { benchVP8IDCT(b, true) }

// checkVP8AddResiduals runs VP8AddResiduals on random coefficients and
// samples, with random blocks taking the transform, the DC alone or nothing.
func checkVP8AddResiduals(t *testing.T, r *rand.Rand, dst []byte, stride, n int) {
	t.Helper()
	c := make([]int16, n*n)
	for k := 0; k < len(c); k += 16 {
		vp8Coeffs(r, (*[16]int16)(c[k:]))
	}
	ac, dc := r.Uint32(), r.Uint32()
	if r.IntN(4) == 0 {
		ac = 0
	}
	vp8Bytes(r, dst)
	want := bytes.Clone(dst)
	VP8AddResiduals(dst, stride, n, c, ac, dc)
	vp8residualsRef(want, stride, n, c, ac, dc)
	if !bytes.Equal(dst, want) {
		t.Fatalf("n %d stride %d ac %#x dc %#x c %v\n got  %v\n want %v", n, stride, ac, dc, c, dst, want)
	}
}

func TestVP8AddResiduals(t *testing.T) {
	for _, on := range []bool{false, true} {
		withVP8IDCTAsm(on, func() {
			r := rand.New(rand.NewPCG(11, 12))
			for _, n := range []int{4, 8, 16} {
				for _, stride := range []int{n, n + 1, 40} {
					for _, g := range []func(testing.TB, int) []byte{guarded, guardedFront} {
						dst := g(t, (n-1)*stride+n)
						for range 300 {
							checkVP8AddResiduals(t, r, dst, stride, n)
						}
					}
				}
			}
		})
	}
}

func TestVP8AddResidualsOutside(t *testing.T) {
	for _, c := range []struct{ n, stride, size, coeffs int }{
		{12, 16, 256, 256},
		{16, 15, 256, 256},
		{16, 16, 255, 256},
		{16, 16, 256, 255},
		{8, 300, 256, 64},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("VP8AddResiduals %+v: no panic", c)
				}
			}()
			VP8AddResiduals(make([]byte, c.size), c.stride, c.n, make([]int16, c.coeffs), 1, 1)
		}()
	}
}

func FuzzVP8AddResiduals(f *testing.F) {
	f.Add([]byte("\x00\x80\xff\x7f\x01\x00\x10\x00 coefficients \xff\x00\x80"), uint8(16), uint32(0x8421), uint32(0xffff))
	f.Fuzz(func(t *testing.T, data []byte, n uint8, ac, dc uint32) {
		size := []int{4, 8, 16}[n%3]
		c := make([]int16, size*size)
		for i := range c {
			if 2*i+1 < len(data) {
				c[i] = int16(data[2*i]) | int16(data[2*i+1])<<8
			}
		}
		stride := size + int(n/3%8)
		got := make([]byte, (size-1)*stride+size)
		for i := range got {
			got[i] = byte(i * 37)
		}
		want := bytes.Clone(got)
		VP8AddResiduals(got, stride, size, c, ac, dc)
		vp8residualsRef(want, stride, size, c, ac, dc)
		if !bytes.Equal(got, want) {
			t.Fatalf("n %d ac %#x dc %#x c %v\n got  %v\n want %v", size, ac, dc, c, got, want)
		}
	})
}

// benchVP8AddResiduals adds a macroblock's luma residuals: four blocks
// transformed, eight DC only.
func benchVP8AddResiduals(b *testing.B, f func(dst []byte, stride, n int, c []int16, ac, dc uint32)) {
	r := rand.New(rand.NewPCG(9, 10))
	c := make([]int16, 256)
	for i := range c {
		c[i] = int16(r.IntN(257) - 128)
	}
	dst := make([]byte, 32*16)
	for b.Loop() {
		f(dst, 32, 16, c, 0x8421, 0x0ff0)
	}
}

func BenchmarkVP8AddResiduals(b *testing.B)    { benchVP8AddResiduals(b, VP8AddResiduals) }
func BenchmarkVP8AddResidualsRef(b *testing.B) { benchVP8AddResiduals(b, vp8residualsRef) }

// checkVP8Predict runs VP8Predict on random samples in dst and top, tb,
// and random offsets in lb.
func checkVP8Predict(t *testing.T, r *rand.Rand, dst, tb, lb []byte, n, stride int) {
	top, left := (*[16]byte)(tb), (*[16]int16)(unsafe.Pointer(&lb[0]))
	vp8Bytes(r, dst)
	vp8Bytes(r, tb)
	mode := r.IntN(3)
	for j := range left {
		switch mode {
		case 0:
			left[j] = int16(r.IntN(511) - 255)
		case 1:
			left[j] = int16(r.Uint32())
		default:
			left[j] = []int16{-32768, -256, -255, 0, 255, 256, 32767}[r.IntN(7)]
		}
	}
	want := bytes.Clone(dst)
	VP8Predict(dst, stride, n, top, left)
	vp8predRef(want, stride, n, top, left)
	if !bytes.Equal(dst, want) {
		t.Fatalf("n %d stride %d top %v left %v\n got  %v\n want %v", n, stride, *top, *left, dst, want)
	}
}

func TestVP8Predict(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for _, n := range []int{4, 8, 16} {
		for _, stride := range []int{n, n + 3, 32} {
			for _, g := range []func(testing.TB, int) []byte{guarded, guardedFront} {
				dst, tb, lb := g(t, (n-1)*stride+n), g(t, 16), g(t, 32)
				for range 500 {
					checkVP8Predict(t, r, dst, tb, lb, n, stride)
				}
			}
		}
	}
}

func FuzzVP8Predict(f *testing.F) {
	f.Add([]byte("\x00\x80\xff\x7f\x01\x00\x10\x00 top, then left \xff\x00\x80\x00\x7f\xff\x00\x01"), uint8(2), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, size, pad uint8) {
		n := 4 << (size % 3)
		stride := n + int(pad%32)
		var top [16]byte
		var left [16]int16
		copy(top[:], data)
		for j := range left {
			if 16+2*j+1 < len(data) {
				left[j] = int16(data[16+2*j]) | int16(data[16+2*j+1])<<8
			}
		}
		got := make([]byte, (n-1)*stride+n)
		for i := range got {
			got[i] = byte(i * 37)
		}
		want := bytes.Clone(got)
		VP8Predict(got, stride, n, &top, &left)
		vp8predRef(want, stride, n, &top, &left)
		if !bytes.Equal(got, want) {
			t.Fatalf("n %d stride %d top %v left %v\n got  %v\n want %v", n, stride, top, left, got, want)
		}
	})
}

func benchVP8Predict(b *testing.B, ref bool) {
	var top [16]byte
	var left [16]int16
	for i := range top {
		top[i], left[i] = byte(16*i), int16(i-8)
	}
	dst := make([]byte, 32*16)
	for b.Loop() {
		if ref {
			vp8predRef(dst, 32, 16, &top, &left)
		} else {
			VP8Predict(dst, 32, 16, &top, &left)
		}
	}
}

func BenchmarkVP8Predict(b *testing.B)    { benchVP8Predict(b, false) }
func BenchmarkVP8PredictRef(b *testing.B) { benchVP8Predict(b, true) }
