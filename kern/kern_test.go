package kern

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"
)

func floats(data []byte) []float32 {
	f := make([]float32, len(data)/4)
	for i := range f {
		v := math.Float32frombits(binary.LittleEndian.Uint32(data[4*i:]))
		if v != v || math.IsInf(float64(v), 0) || math.Abs(float64(v)) > 1e6 {
			v = float32(int8(data[4*i])) / 64
		}
		f[i] = v
	}
	return f
}

func FuzzAccumulate(f *testing.F) {
	f.Add([]byte{0, 0, 128, 63, 0, 0, 0, 191, 0, 0, 0, 63, 0, 0, 128, 191, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		acc := floats(data)
		got, want := make([]byte, len(acc)), make([]byte, len(acc))
		Accumulate(acc, got)
		accumulateRef(acc, want)
		if !bytes.Equal(got, want) {
			t.Fatalf("acc %v\n got  %v\n want %v", acc, got, want)
		}
	})
}

func FuzzBlendMask(f *testing.F) {
	f.Add([]byte{0, 255, 128, 7, 9, 200}, uint32(0x80ff2010), []byte{1, 2, 3, 4})
	f.Fuzz(func(t *testing.T, mask []byte, color uint32, seed []byte) {
		dst := make([]byte, 4*len(mask))
		for i := range dst {
			if len(seed) > 0 {
				dst[i] = seed[i%len(seed)] + byte(i*37)
			}
		}
		want := bytes.Clone(dst)
		BlendMask(dst, mask, color)
		blendRef(want, mask, color|0xff000000, color>>24)
		if !bytes.Equal(dst, want) {
			t.Fatalf("mask %v color %#x\n got  %v\n want %v", mask, color, dst, want)
		}
	})
}

func FuzzFill(f *testing.F) {
	f.Add(uint32(0x11223344), 9)
	f.Fuzz(func(t *testing.T, color uint32, px int) {
		px = px & 0x3fff
		got, want := make([]byte, 4*px+64), make([]byte, 4*px+64)
		fillRef(want[:4*px], color)
		for _, wide := range []bool{false, true} {
			clear(got)
			withAVX2(wide, func() { Fill(got[:4*px], color) })
			if !bytes.Equal(got, want) {
				t.Fatalf("fill mismatch, wide vectors %v", wide)
			}
		}
	})
}

func FuzzComposite(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 128, 64, 32, 128, 255, 255, 255, 255, 9, 8, 7, 6, 1, 2, 3}, []byte{1, 2, 3, 4}, uint32(128))
	f.Fuzz(func(t *testing.T, src, seed []byte, alpha uint32) {
		src = src[:len(src)&^3]
		dst := make([]byte, len(src))
		for i := range dst {
			if len(seed) > 0 {
				dst[i] = seed[i%len(seed)] + byte(i*37)
			}
		}
		want := bytes.Clone(dst)
		compositeRef(want, src, alpha&0xff)
		for _, wide := range []bool{false, true} {
			got := bytes.Clone(dst)
			withAVX2(wide, func() { Composite(got, src, alpha) })
			if !bytes.Equal(got, want) {
				t.Fatalf("src %v alpha %d, wide vectors %v\n got  %v\n want %v", src, alpha, wide, got, want)
			}
		}
	})
}

func BenchmarkComposite(b *testing.B) {
	for _, wide := range []bool{false, true} {
		b.Run(map[bool]string{false: "sse", true: "wide"}[wide], func(b *testing.B) {
			r := rand.New(rand.NewPCG(1, 2))
			src, dst := make([]byte, 4*1024), make([]byte, 4*1024)
			for i := range src {
				src[i], dst[i] = byte(r.Uint32()), byte(r.Uint32())
			}
			b.SetBytes(int64(len(src)))
			withAVX2(wide, func() {
				for b.Loop() {
					Composite(dst, src, 200)
				}
			})
		})
	}
}

func TestCompositeEndpoints(t *testing.T) {
	dst := []byte{10, 20, 30, 255, 10, 20, 30, 255, 10, 20, 30, 255}
	Composite(dst, []byte{255, 0, 0, 255, 0, 0, 0, 0, 128, 0, 0, 128}, 255)
	if !bytes.Equal(dst, []byte{255, 0, 0, 255, 10, 20, 30, 255, 133, 10, 15, 255}) {
		t.Fatalf("got %v", dst)
	}
	long := make([]byte, 4*(2*chunk+5))
	src := bytes.Repeat([]byte{100, 50, 0, 200}, 2*chunk+5)
	want := bytes.Clone(long)
	Composite(long, src, 77)
	compositeRef(want, src, 77)
	if !bytes.Equal(long, want) {
		t.Fatal("long-row composite mismatch across chunks")
	}
}

func FuzzRestoreLayer(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 128, 64, 32, 128, 255, 255, 255, 255, 9, 8, 7, 6, 1, 2, 3, 0, 200, 9, 9, 3}, []byte{1, 2, 3, 4}, uint32(128))
	f.Add(bytes.Repeat([]byte{255, 255, 255, 1, 0, 0, 0, 255}, 9), []byte{255}, uint32(255))
	f.Add(append(bytes.Repeat([]byte{9, 9, 9, 0}, 8), bytes.Repeat([]byte{0, 0, 0, 0, 40, 30, 20, 90}, 4)...), []byte{77, 3}, uint32(200))
	f.Fuzz(func(t *testing.T, src, seed []byte, alpha uint32) {
		src = src[:len(src)&^3]
		dst := make([]byte, len(src))
		for i := range dst {
			if len(seed) > 0 {
				dst[i] = seed[i%len(seed)] + byte(i*37)
			}
		}
		want := bytes.Clone(dst)
		restoreRef(want, src, alpha&0xff)
		for _, wide := range []bool{false, true} {
			got := bytes.Clone(dst)
			withAVX2(wide, func() { RestoreLayer(got, src, alpha) })
			if !bytes.Equal(got, want) {
				t.Fatalf("src %v alpha %d, wide vectors %v\n got  %v\n want %v", src, alpha, wide, got, want)
			}
		}
	})
}

func FuzzIndexAny2(f *testing.F) {
	f.Add([]byte("hello world, this is <b>bold</b> &amp; more"), byte('<'), byte('&'))
	f.Fuzz(func(t *testing.T, b []byte, c1, c2 byte) {
		if got, want := IndexAny2(b, c1, c2), indexAny2Ref(b, c1, c2); got != want {
			t.Fatalf("IndexAny2 = %d, want %d", got, want)
		}
	})
}

func TestBlendEndpoints(t *testing.T) {
	dst := []byte{10, 20, 30, 255, 10, 20, 30, 255}
	BlendMask(dst, []byte{255, 0}, 0xff0000ff)
	if !bytes.Equal(dst, []byte{255, 0, 0, 255, 10, 20, 30, 255}) {
		t.Fatalf("got %v", dst)
	}
}

func TestLongRows(t *testing.T) {
	acc := make([]float32, 3*chunk+7)
	acc[0], acc[len(acc)-2] = 1, -1
	got, want := make([]byte, len(acc)), make([]byte, len(acc))
	Accumulate(acc, got)
	accumulateRef(acc, want)
	if !bytes.Equal(got, want) || got[chunk*2] != 255 || got[len(got)-1] != 0 {
		t.Fatal("long-row accumulate mismatch across chunks")
	}
	b := make([]byte, 3*scanChunk+5)
	b[2*scanChunk+3] = '&'
	if IndexAny2(b, '<', '&') != 2*scanChunk+3 {
		t.Fatal("scan across chunks")
	}
}

func BenchmarkBlendMask(b *testing.B) {
	dst, mask := make([]byte, 4*1024), make([]byte, 1024)
	for i := range mask {
		mask[i] = byte(i)
	}
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		BlendMask(dst, mask, 0xff336699)
	}
}

func BenchmarkBlendRef(b *testing.B) {
	dst, mask := make([]byte, 4*1024), make([]byte, 1024)
	for i := range mask {
		mask[i] = byte(i)
	}
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		blendRef(dst, mask, 0xff336699, 0xff)
	}
}

func FuzzScaleRow(f *testing.F) {
	f.Add([]byte{255, 0, 0, 255, 0, 0, 255, 255, 0, 128, 0, 128, 9, 9, 9, 9}, []byte{1, 2, 3, 200}, 0x8000, 0x6000, 40)
	f.Fuzz(func(t *testing.T, src, seed []byte, x, dx, fy int) {
		w := len(src)/8 - 1
		if w < 1 {
			return
		}
		row0, row1 := src[:4*(w+1)], src[4*(w+1):8*(w+1)]
		x, dx = x&0xfffff, dx&0x3ffff
		n := 1 + int(uint(len(seed))%40)
		if x>>16 >= w {
			x = 0
		}
		if dx > 0 {
			n = min(n, ((w-1)<<16-x)/dx+1)
		}
		dst := make([]byte, 4*n)
		for i := range dst {
			if len(seed) > 0 {
				dst[i] = seed[i%len(seed)] ^ byte(i*29)
			}
		}
		want := bytes.Clone(dst)
		ScaleRow(dst, row0, row1, x, dx, fy)
		scaleRef(want, row0, row1, x, dx, fy&127)
		if !bytes.Equal(dst, want) {
			t.Fatalf("x %#x dx %#x fy %d\n got  %v\n want %v", x, dx, fy, dst, want)
		}
	})
}

func TestScaleRowExact(t *testing.T) {
	row := []byte{10, 20, 30, 255, 50, 60, 70, 255, 50, 60, 70, 255}
	dst := make([]byte, 12)
	ScaleRow(dst, row, row, 0, 0x8000, 0)
	want := []byte{10, 20, 30, 255, 30, 40, 50, 255, 50, 60, 70, 255}
	if !bytes.Equal(dst, want) {
		t.Fatalf("got %v want %v", dst, want)
	}
}

func BenchmarkScaleRow(b *testing.B) {
	src := make([]byte, 4*1025)
	for i := range src {
		src[i] = byte(i)
	}
	dst := make([]byte, 4*1024)
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		ScaleRow(dst, src, src, 0, 1<<16-1, 64)
	}
}

// StreamRows matches its reference at every alignment of dst and of its
// rows, for runs of copied and filled rows of every length.
func TestStreamRows(t *testing.T) {
	for _, w := range []int{1, 3, 16, 17, 300, chunk + 5} {
		stride := 4 * w
		for _, n := range []int{0, 1, 2, 5, 64} {
			if n*stride > 1<<22 {
				continue
			}
			src := make([]byte, n*stride)
			for i := range src {
				src[i] = byte(i*7 + i>>8)
			}
			for _, rows := range []uint64{0, ^uint64(0), 1, 0b10, 0b10110, 0xf0f0f0f00ff0f00f, 1 << 63} {
				for _, off := range []int{0, 1, 4, 20, 60} {
					got, want := make([]byte, n*stride+128), make([]byte, n*stride+128)
					for i := range got {
						got[i], want[i] = 0xee, 0xee
					}
					streamRowsRef(want[off:off+n*stride], src, stride, rows, 0x11223344)
					for _, wide := range []bool{false, true} {
						withAVX2(wide, func() { StreamRows(got[off:off+n*stride], src, stride, rows, 0x11223344) })
						if !bytes.Equal(got, want) {
							t.Fatalf("%d px, %d rows %#x, offset %d, wide vectors %v: differs", w, n, rows, off, wide)
						}
					}
				}
			}
		}
	}
}

func FuzzStreamRows(f *testing.F) {
	f.Add(uint16(200), uint8(32), uint64(0x00ff00f0f), uint32(0x80402010), uint8(4), byte(9))
	f.Fuzz(func(t *testing.T, w uint16, n uint8, rows uint64, color uint32, off uint8, seed byte) {
		stride, h, o := 4*(int(w)%3000+1), int(n)%65, int(off)%64
		src := make([]byte, h*stride)
		for i := range src {
			src[i] = byte(i) ^ seed
		}
		got, want := make([]byte, h*stride+64), make([]byte, h*stride+64)
		streamRowsRef(want[o:o+h*stride], src, stride, rows, color)
		for _, wide := range []bool{false, true} {
			clear(got)
			withAVX2(wide, func() { StreamRows(got[o:o+h*stride], src, stride, rows, color) })
			if !bytes.Equal(got, want) {
				t.Fatalf("%d bytes a row, %d rows %#x, offset %d, wide vectors %v: differs", stride, h, rows, o, wide)
			}
		}
	})
}

// BlendRect matches BlendMask's reference row by row, leaves the pixels
// between rows alone, and handles every width's tail.
func TestBlendRect(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for iter := range 2000 {
		w, h := 1+rng.IntN(40), 1+rng.IntN(12)
		if iter%50 == 0 {
			w = chunk + rng.IntN(9) - 4
		}
		dstride := 4*w + 4*rng.IntN(5)
		mstride := w + rng.IntN(4)
		if iter%7 == 0 {
			mstride = 0
		}
		dst := make([]byte, (h-1)*dstride+4*w+rng.IntN(8))
		mask := make([]byte, max((h-1)*mstride+w, w))
		for i := range dst {
			dst[i] = byte(rng.Uint32())
		}
		for i := range mask {
			switch rng.IntN(3) {
			case 0:
				mask[i] = 0
			case 1:
				mask[i] = 255
			default:
				mask[i] = byte(rng.Uint32())
			}
		}
		color := rng.Uint32()
		if iter%2 == 0 {
			color |= 0xff000000
		}
		want := bytes.Clone(dst)
		for y := range h {
			blendRef(want[y*dstride:y*dstride+4*w], mask[y*mstride:y*mstride+w], color|0xff000000, color>>24)
		}
		BlendRect(dst, dstride, mask, mstride, w, h, color)
		if !bytes.Equal(dst, want) {
			t.Fatalf("w %d h %d strides %d/%d color %08x: differs from the reference", w, h, dstride, mstride, color)
		}
	}
}

func FuzzSampleAffine(f *testing.F) {
	f.Add(uint64(1), uint8(9), uint8(5), int32(70000), int32(-3000))
	f.Fuzz(func(t *testing.T, seed uint64, sw, sh uint8, du, dv int32) {
		w, h := int(sw)%40+2, int(sh)%40+2
		rng := rand.New(rand.NewPCG(seed, 3))
		stride := 4*w + 4*rng.IntN(3)
		src := make([]byte, (h-1)*stride+4*w)
		for i := range src {
			src[i] = byte(rng.Uint32())
		}
		// Start inside, and take as many pixels as stay inside.
		u, v := rng.IntN((w-1)<<16), rng.IntN((h-1)<<16)
		n := 0
		for x, y := u, v; n < 300 && x >= 0 && y >= 0 && x < (w-1)<<16 && y < (h-1)<<16; n++ {
			x += int(du)
			y += int(dv)
		}
		got, want := make([]byte, 4*n+8), make([]byte, 4*n+8)
		SampleAffine(got[:4*n], src, stride, u, v, int(du), int(dv))
		affineRef(want[:4*n], src, stride, u, v, int(du), int(dv))
		if !bytes.Equal(got, want) {
			t.Fatalf("w %d h %d n %d: differs from the reference", w, h, n)
		}
	})
}

func FuzzColorMatrix(f *testing.F) {
	f.Add(uint64(1), uint16(37))
	f.Fuzz(func(t *testing.T, seed uint64, px uint16) {
		checkColorMatrix(t, rand.New(rand.NewPCG(seed, 5)), int(px)%600)
	})
}

func TestColorMatrix(t *testing.T) {
	rng := rand.New(rand.NewPCG(14, 15))
	for range 2000 {
		checkColorMatrix(t, rng, rng.IntN(70))
	}
}

func checkColorMatrix(t *testing.T, rng *rand.Rand, n int) {
	t.Helper()
	src := make([]byte, 4*n)
	// Alphas each drawn, in runs, or one for all.
	runs, same := rng.IntN(3) == 1, rng.IntN(3) == 2
	var a byte
	for i := 0; i < len(src); i += 4 {
		if i == 0 || !same && (!runs || rng.IntN(16) == 0) {
			a = byte(rng.Uint32())
			switch rng.IntN(4) {
			case 0:
				a = 0
			case 1:
				a = 255
			}
		}
		src[i+3] = a
		for k := range 3 {
			src[i+k] = byte(rng.IntN(int(a) + 1))
			if rng.IntN(50) == 0 {
				src[i+k] = byte(rng.Uint32())
			}
		}
	}
	// Coefficients over the whole range, or (as most filters' are)
	// within 16 bits, up to its edges.
	small := rng.IntN(2) == 0
	var m [20]int32
	for i := range m {
		m[i] = int32(rng.IntN(2*MatrixMax*MatrixOne+1)) - MatrixMax*MatrixOne
		if rng.IntN(3) == 0 {
			m[i] = int32(rng.IntN(2*MatrixOne)) - MatrixOne/2
		}
		if small && i%5 != 4 {
			m[i] = int32(rng.IntN(1<<16)) - 1<<15
			if rng.IntN(8) == 0 {
				m[i] = [...]int32{-1 << 15, 1<<15 - 1, 1 << 15, -1<<15 - 1}[rng.IntN(4)]
			}
		}
		if rng.IntN(40) == 0 {
			m[i] = int32(rng.Uint32())
		}
	}
	got, want := bytes.Clone(src), bytes.Clone(src)
	ColorMatrix(got, &m)
	colorMatrixRef(want, &m)
	if i := firstDiff(got, want); i >= 0 {
		t.Fatalf("n %d: pixel %d %v = %v, want %v (m %v)", n, i/4, src[i&^3:i&^3+4], got[i&^3:i&^3+4], want[i&^3:i&^3+4], m)
	}
}

func BenchmarkColorMatrix(b *testing.B) {
	for _, opaque := range []bool{false, true} {
		b.Run(map[bool]string{false: "mixed", true: "opaque"}[opaque], func(b *testing.B) {
			rng := rand.New(rand.NewPCG(1, 2))
			px := make([]byte, 4*1024)
			for i := range px {
				px[i] = byte(rng.IntN(256))
				if opaque && i%4 == 3 {
					px[i] = 255
				}
			}
			m := [20]int32{0: 1100, 1: 2000, 2: 500, 6: 4096, 12: 4096, 18: 4096, 4: 30 * MatrixOne}
			b.SetBytes(1024)
			for b.Loop() {
				ColorMatrix(px, &m)
			}
		})
	}
}

// boxNaive is a box blur of one channel sequence, summed afresh at each
// position.
func boxNaive(get func(i int) byte, n, l, r int) []byte {
	k := boxScale(l + r + 1)
	out := make([]byte, n)
	for x := range n {
		var s uint32
		for i := max(x-l, 0); i <= min(x+r, n-1); i++ {
			s += uint32(get(i))
		}
		out[x] = byte((s*k + 1<<23) >> 24)
	}
	return out
}

func FuzzBoxRow(f *testing.F) {
	f.Add(uint64(1), uint16(37), uint16(5), uint16(4))
	f.Fuzz(func(t *testing.T, seed uint64, px, l, r uint16) {
		rng := rand.New(rand.NewPCG(seed, 6))
		n, lb, rb := int(px)%300, int(l)%700, int(r)%700
		src := make([]byte, 4*n)
		for i := range src {
			src[i] = byte(rng.Uint32())
		}
		dst := make([]byte, 4*n+4)
		pad := make([]byte, BoxPad(n, lb, rb))
		BoxRow(dst, src, pad, lb, rb)
		for c := range 4 {
			want := boxNaive(func(i int) byte { return src[4*i+c] }, n, lb, rb)
			for x := range n {
				if dst[4*x+c] != want[x] {
					t.Fatalf("n %d l %d r %d: pixel %d channel %d is %d, want %d", n, lb, rb, x, c, dst[4*x+c], want[x])
				}
			}
		}
		if dst[4*n] != 0 {
			t.Fatal("wrote past the row")
		}
	})
}

func FuzzBoxColumns(f *testing.F) {
	f.Add(uint64(1), uint8(9), uint8(7), uint16(3), uint16(2))
	f.Fuzz(func(t *testing.T, seed uint64, sw, sh uint8, l, r uint16) {
		rng := rand.New(rand.NewPCG(seed, 7))
		w, h, lb, rb := int(sw)%70+1, int(sh)%40+1, int(l)%60, int(r)%60
		src := make([]byte, 4*w*h)
		for i := range src {
			src[i] = byte(rng.Uint32())
		}
		dst := make([]byte, len(src))
		x0 := rng.IntN(4 * w)
		x1 := x0 + rng.IntN(4*w-x0+1)
		if seed%2 == 0 {
			x0, x1 = 0, 4*w
		}
		BoxColumns(dst, src, 4*w, x0, x1, h, lb, rb, make([]uint32, x1-x0))
		for x := x0; x < x1; x++ {
			want := boxNaive(func(i int) byte { return src[4*w*i+x] }, h, lb, rb)
			for y := range h {
				if dst[4*w*y+x] != want[y] {
					t.Fatalf("w %d h %d l %d r %d: byte %d of row %d is %d, want %d", w, h, lb, rb, x, y, dst[4*w*y+x], want[y])
				}
			}
		}
		for y := range h {
			for x := range 4 * w {
				if (x < x0 || x >= x1) && dst[4*w*y+x] != 0 {
					t.Fatalf("wrote byte %d of row %d, outside %d..%d", x, y, x0, x1)
				}
			}
		}
	})
}

// TestRestoreSurface checks pixels Chrome draws a surface of two layers
// onto white with: at opacity 0.5, alpha 127, black, and white text on
// blue at 0.5 inside it; at 0.7, alpha 178, blue at 0.5 in a surface at
// 0.3 inside it.
func TestRestoreSurface(t *testing.T) {
	for _, c := range []struct {
		src, want [4]byte
		alpha     uint32
	}{
		{[4]byte{0, 0, 0, 255}, [4]byte{128, 128, 128, 255}, 127},
		{[4]byte{27, 47, 128, 128}, [4]byte{204, 214, 255, 255}, 127},
		{[4]byte{0, 0, 0, 0}, [4]byte{255, 255, 255, 255}, 127},
		{[4]byte{0, 0, 38, 38}, [4]byte{229, 229, 255, 255}, 178},
	} {
		dst := []byte{255, 255, 255, 255}
		RestoreSurface(dst, c.src[:], c.alpha)
		if [4]byte(dst) != c.want {
			t.Errorf("%v at %d over white = %v, want %v", c.src, c.alpha, dst, c.want)
		}
	}
}

func TestGuardedFill(t *testing.T) {
	for n := range 67 {
		b := guarded(t, 4*n)
		Fill(b, 0x80402010)
		f := guardedFront(t, 4*n)
		Fill(f, 0x80402010)
	}
}
