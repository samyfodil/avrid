package layout

import (
	"bytes"
	"math/rand"
	"testing"
)

func resampleRef(dst, src []byte, sw, sh, w, h int32, w00, w10, w01, w11 uint32) {
	at := func(x, y int32) uint32 {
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

func checkResample(t testing.TB, src []byte, sw, sh int32, fx, fy float32) {
	w, h := sw, sh
	if fx != 0 {
		w++
	}
	if fy != 0 {
		h++
	}
	w00 := uint32(mul(fx, fy) * 256)
	w10 := uint32(mul(1-fx, fy) * 256)
	w01 := uint32(mul(fx, 1-fy) * 256)
	w11 := 256 - w00 - w10 - w01
	want := make([]byte, w*h)
	got := make([]byte, w*h)
	for i := range got {
		got[i] = 0xa5
	}
	resampleRef(want, src, sw, sh, w, h, w00, w10, w01, w11)
	resample(got, src, make([]byte, sw), sw, sh, w, h, w00, w10, w01, w11)
	if !bytes.Equal(got, want) {
		t.Fatalf("%dx%d fx %v fy %v: got %v, want %v", sw, sh, fx, fy, got, want)
	}
}

func TestResample(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	sizes := [][2]int32{{1, 1}, {1, 9}, {9, 1}, {2, 2}, {7, 5}, {33, 17}, {300, 40}}
	for _, sz := range sizes {
		sw, sh := sz[0], sz[1]
		n := int(sw * sh)
		dense, sparse, full, empty := make([]byte, n), make([]byte, n), make([]byte, n), make([]byte, n)
		for i := range n {
			dense[i] = byte(r.Intn(256))
			if r.Intn(8) == 0 {
				sparse[i] = byte(r.Intn(256))
			}
			full[i] = 255
		}
		for _, src := range [][]byte{dense, sparse, full, empty} {
			fs := []float32{0, 1.0 / 1024, 0.25, 0.5, r.Float32(), 0.999}
			for _, fx := range fs {
				for _, fy := range fs {
					checkResample(t, src, sw, sh, fx, fy)
				}
			}
		}
	}
}

func FuzzResample(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6}, uint8(3), float32(0.25), float32(0.5))
	f.Fuzz(func(t *testing.T, src []byte, sw8 uint8, fx, fy float32) {
		sw := int32(sw8)
		if sw == 0 || len(src) < int(sw) || !(fx >= 0 && fx < 1) || !(fy >= 0 && fy < 1) {
			t.Skip()
		}
		sh := int32(len(src)) / sw
		checkResample(t, src[:sw*sh], sw, sh, fx, fy)
	})
}

func BenchmarkResample(b *testing.B) {
	const sw, sh = 300, 120
	src := make([]byte, sw*sh)
	for i := range src {
		src[i] = byte(i * 7)
	}
	dst := make([]byte, (sw+1)*(sh+1))
	zero := make([]byte, sw)
	b.Run("ref", func(b *testing.B) {
		for b.Loop() {
			resampleRef(dst, src, sw, sh, sw+1, sh+1, 60, 70, 50, 76)
		}
	})
	b.Run("new", func(b *testing.B) {
		for b.Loop() {
			resample(dst, src, zero, sw, sh, sw+1, sh+1, 60, 70, 50, 76)
		}
	})
}
