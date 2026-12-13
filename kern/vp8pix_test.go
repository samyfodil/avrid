package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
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
