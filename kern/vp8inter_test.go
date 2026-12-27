package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// vp8InterReach is the rows and columns before and after a block that
// VP8SixTap (six) or VP8Bilinear reads.
func vp8InterReach(six bool) (before, after int) {
	if six {
		return 2, 3
	}
	return 0, 1
}

// checkVP8Inter filters a block at so of src, rows ss apart, into a copy of
// dst through VP8SixTap or VP8Bilinear and checks it against the reference.
func checkVP8Inter(t *testing.T, six bool, dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int) {
	t.Helper()
	got, want := bytes.Clone(dst), bytes.Clone(dst)
	var tmp [VP8InterTmp]byte
	if six {
		VP8SixTap(got, ds, src, so, ss, fx, fy, w, h, &tmp)
		vp8SixTapRef(want, ds, src, so, ss, fx, fy, w, h, &tmp)
	} else {
		VP8Bilinear(got, ds, src, so, ss, fx, fy, w, h, &tmp)
		vp8BilinearRef(want, ds, src, so, ss, fx, fy, w, h, &tmp)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("six %v, %d×%d, offsets %d %d, stride %d, dst stride %d: differs from the reference\n got %v\nwant %v",
			six, w, h, fx, fy, ss, ds, got, want)
	}
}

// randVP8Inter checks a random block. With guard 1 the source ends where
// the filter's reach ends, next to an unreadable page, and so does the
// destination; with guard 2 the source starts where its reach starts.
func randVP8Inter(t *testing.T, r *rand.Rand, six bool, guard int) {
	t.Helper()
	shape := [][2]int{{16, 16}, {8, 8}, {8, 4}, {4, 4}}[r.IntN(4)]
	w, h := shape[0], shape[1]
	if r.IntN(4) == 0 {
		w, h = []int{4, 8, 16}[r.IntN(3)], 1+r.IntN(16)
	}
	before, after := vp8InterReach(six)
	ss := w + before + after + r.IntN(40)
	if r.IntN(8) == 0 {
		ss = 1 + r.IntN(w+before+after)
	}
	so := before*ss + before
	if guard == 0 {
		so += r.IntN(3) * r.IntN(ss)
	}
	size := so + (h-1+after)*ss + w + after
	if guard == 0 {
		size += r.IntN(3) * r.IntN(40)
	}
	ds := w + r.IntN(3)*r.IntN(20)
	dn := (h-1)*ds + w
	var src, dst []byte
	switch guard {
	case 1:
		src, dst = guarded(t, size), guarded(t, dn)
	case 2:
		src, dst = guardedFront(t, size), make([]byte, dn)
	default:
		src, dst = make([]byte, size), make([]byte, dn+r.IntN(20))
	}
	vp8Bytes(r, src)
	vp8Bytes(r, dst)
	checkVP8Inter(t, six, dst, ds, src, so, ss, r.IntN(8), r.IntN(8), w, h)
}

func TestVP8Inter(t *testing.T) {
	for _, on := range []bool{false, true} {
		withAVX2(on, func() {
			r := rand.New(rand.NewPCG(5, 6))
			for k := range 6000 {
				randVP8Inter(t, r, k&1 == 0, k%3)
			}
		})
	}
}

// TestVP8InterAll runs every offset pair and shape on extreme and smooth
// samples.
func TestVP8InterAll(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	const ss = 30
	src := make([]byte, 24*ss)
	for _, on := range []bool{false, true} {
		withAVX2(on, func() {
			for pass := range 3 {
				for i := range src {
					switch pass {
					case 0:
						src[i] = []byte{0, 255}[r.IntN(2)]
					case 1:
						src[i] = byte(i % ss * 8)
					default:
						src[i] = byte(r.Uint32())
					}
				}
				for _, s := range [][2]int{{16, 16}, {8, 8}, {8, 4}, {4, 4}} {
					dst := make([]byte, 16*s[0])
					for f := range 64 {
						checkVP8Inter(t, true, dst, s[0], src, 2*ss+2, ss, f&7, f>>3, s[0], s[1])
						checkVP8Inter(t, false, dst, s[0], src, 2*ss+2, ss, f&7, f>>3, s[0], s[1])
					}
				}
			}
		})
	}
}

func TestVP8InterOutside(t *testing.T) {
	src, dst := make([]byte, 30*30), make([]byte, 16*16)
	var tmp [VP8InterTmp]byte
	for _, c := range []struct {
		ds, so, ss, fx, w, h int
	}{
		{16, 1, 30, 1, 16, 16},
		{16, 2*30 + 2, 30, 1, 16, 17},
		{16, 2*30 + 2, 30, 1, 12, 16},
		{15, 2*30 + 2, 30, 1, 16, 16},
		{16, 2*30 + 2, 0, 1, 16, 16},
		{16, 2*30 + 2, 30, 8, 16, 16},
		{16, 2*30 + 2, 30, -1, 16, 16},
		{16, 12*30 + 2, 30, 1, 16, 16},
		{16, 2*30 + 2, 1 << 62, 1, 16, 16},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("VP8SixTap %+v: no panic", c)
				}
			}()
			VP8SixTap(dst, c.ds, src, c.so, c.ss, c.fx, 1, c.w, c.h, &tmp)
		}()
	}
}

func FuzzVP8Inter(f *testing.F) {
	f.Add([]byte("\x00\xff\x80\x7f\x01\xfe samples \x10\xf0"), uint8(0), uint8(0x2b), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, shape, frac, pad uint8) {
		six := shape&1 == 0
		w := []int{16, 8, 4, 16}[shape>>1&3]
		h := 1 + int(shape>>3&15)
		before, after := vp8InterReach(six)
		ss := w + before + after + int(pad%32)
		so := before*ss + before
		src := make([]byte, so+(h-1+after)*ss+w+after)
		for i := range src {
			if len(data) > 0 {
				src[i] = data[i%len(data)] + byte(i/len(data))
			}
		}
		withAVX2(true, func() {
			checkVP8Inter(t, six, make([]byte, 16*w), w, src, so, ss, int(frac&7), int(frac>>3&7), w, h)
		})
	})
}

// benchVP8Inter filters a macroblock's 16×16 luma and two 8×8 chroma
// blocks at offsets needing both passes.
func benchVP8Inter(b *testing.B, f func(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[VP8InterTmp]byte)) {
	r := rand.New(rand.NewPCG(1, 1))
	const ss = 64
	src := make([]byte, 24*ss)
	vp8Bytes(r, src)
	dst := make([]byte, 16*16)
	var tmp [VP8InterTmp]byte
	b.SetBytes(16*16 + 2*8*8)
	for b.Loop() {
		f(dst, 16, src, 2*ss+2, ss, 3, 6, 16, 16, &tmp)
		f(dst, 16, src, 2*ss+2, ss, 2, 5, 8, 8, &tmp)
		f(dst, 16, src, 2*ss+2, ss, 2, 5, 8, 8, &tmp)
	}
}

func BenchmarkVP8SixTap(b *testing.B)      { benchVP8Inter(b, VP8SixTap) }
func BenchmarkVP8SixTapRef(b *testing.B)   { benchVP8Inter(b, vp8SixTapRef) }
func BenchmarkVP8Bilinear(b *testing.B)    { benchVP8Inter(b, VP8Bilinear) }
func BenchmarkVP8BilinearRef(b *testing.B) { benchVP8Inter(b, vp8BilinearRef) }
