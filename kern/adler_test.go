package kern

import (
	"hash/adler32"
	"math/rand/v2"
	"testing"
)

func checkAdler32(t *testing.T, start uint32, b []byte) {
	t.Helper()
	if got, want := Adler32(start, b), adler32Ref(start, b); got != want {
		t.Fatalf("%d bytes from %#x: %#x, want %#x", len(b), start, got, want)
	}
}

func TestAdler32(t *testing.T) {
	rng := rand.New(rand.NewPCG(41, 42))
	b := make([]byte, 3*adlerMax+100)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	ff := make([]byte, len(b))
	for i := range ff {
		ff[i] = 255
	}
	for _, n := range []int{0, 1, 31, 32, 33, 64, 1000, adlerMax - 1, adlerMax, adlerMax + 1, 5552, 5553, 2 * adlerMax, len(b)} {
		checkAdler32(t, 1, b[:n])
		checkAdler32(t, 1, ff[:n])
		checkAdler32(t, 0xfff0fff0, ff[:n])
		if got := Adler32(1, b[:n]); got != adler32.Checksum(b[:n]) {
			t.Fatalf("%d bytes: %#x, hash/adler32 %#x", n, got, adler32.Checksum(b[:n]))
		}
	}
	for range 2000 {
		n := rng.IntN(len(b))
		checkAdler32(t, rng.Uint32N(adlerMod)<<16|rng.Uint32N(adlerMod), b[rng.IntN(len(b)-n+1):][:n])
	}
}

func FuzzAdler32(f *testing.F) {
	f.Add(uint32(1), []byte("Wikipedia"))
	f.Fuzz(func(t *testing.T, start uint32, b []byte) {
		checkAdler32(t, start%adlerMod|(start>>16%adlerMod)<<16, b)
	})
}

func BenchmarkAdler32(b *testing.B) {
	p := make([]byte, 64<<10)
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		Adler32(1, p)
	}
}

func BenchmarkAdler32Ref(b *testing.B) {
	p := make([]byte, 64<<10)
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		adler32Ref(1, p)
	}
}
