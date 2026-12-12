package kern

import (
	"math"
	"math/rand/v2"
	"testing"
)

var coverModes = [3][4]float32{{255, -1, 0, 1}, {0, 1, 1, -1}, {0, 1, 0, 1}}

// coverMaskOld is the mask as the shadow painter wrote it, by mode.
func coverMaskOld(acc uint16, cov float32, mode int) byte {
	a := float32(min(acc, 255))
	var m float32
	switch mode {
	case 0:
		m = float32((255 - a) * cov)
	case 1:
		m = float32(a * (1 - cov))
	default:
		m = float32(a * cov)
	}
	return byte(min(m+0.5, 255))
}

func randCover(r *rand.Rand) float32 {
	switch r.IntN(12) {
	case 0:
		return float32(math.NaN())
	case 1:
		return float32(math.Inf(1 - 2*r.IntN(2)))
	case 2:
		return math.Float32frombits(r.Uint32())
	case 3:
		return r.Float32()*4 - 2
	case 4:
		return float32(r.IntN(3))
	}
	return r.Float32()
}

func checkCoverMask(t *testing.T, acc []uint16, cov []float32, mode int) {
	n := len(acc)
	got, want := make([]byte, n), make([]byte, n)
	lo, hi := CoverMask(got, acc, cov, &coverModes[mode])
	coverMaskRef(want, acc, cov, &coverModes[mode])
	wlo, whi := n, 0
	for i := range want {
		if old := coverMaskOld(acc[i], cov[i], mode); want[i] != old {
			t.Fatalf("mode %d acc %d cov %v: ref %d, old %d", mode, acc[i], cov[i], want[i], old)
		}
		if got[i] != want[i] {
			t.Fatalf("mode %d acc %d cov %v (%#x): got %d, want %d", mode, acc[i], cov[i], math.Float32bits(cov[i]), got[i], want[i])
		}
		if want[i] != 0 {
			wlo, whi = min(wlo, i), i+1
		}
	}
	if wlo >= whi {
		wlo, whi = lo, lo
	}
	if lo != wlo || hi != whi {
		t.Fatalf("bounds %d..%d, want %d..%d", lo, hi, wlo, whi)
	}
}

func TestCoverMask(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 20000 {
		n := r.IntN(40)
		if r.IntN(100) == 0 {
			n = 2*chunk + 5
		}
		acc, cov := make([]uint16, n), make([]float32, n)
		for i := range acc {
			acc[i] = uint16(r.IntN(300))
			if r.IntN(4) == 0 {
				acc[i] = 255 * uint16(r.IntN(2))
			}
			cov[i] = randCover(r)
		}
		checkCoverMask(t, acc, cov, r.IntN(3))
	}
}

func FuzzCoverMask(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, mode uint8) {
		n := len(b) / 6
		acc, cov := make([]uint16, n), make([]float32, n)
		for i := range n {
			acc[i] = uint16(b[6*i]) | uint16(b[6*i+1])<<8
			cov[i] = math.Float32frombits(uint32(b[6*i+2]) | uint32(b[6*i+3])<<8 | uint32(b[6*i+4])<<16 | uint32(b[6*i+5])<<24)
		}
		checkCoverMask(t, acc, cov, int(mode%3))
	})
}

func BenchmarkCoverMask(b *testing.B) {
	acc, cov, mask := make([]uint16, 1024), make([]float32, 1024), make([]byte, 1024)
	for i := range acc {
		acc[i], cov[i] = uint16(i%300), float32(i)/1024
	}
	for b.Loop() {
		CoverMask(mask, acc, cov, &coverModes[0])
	}
}

func checkFullRun(t *testing.T, cov []byte) {
	t.Helper()
	if got, want := FullRun(cov), fullRunRef(cov); got != want {
		t.Fatalf("%d bytes %v: %d, want %d", len(cov), cov, got, want)
	}
}

func TestFullRun(t *testing.T) {
	rng := rand.New(rand.NewPCG(31, 32))
	for range 20000 {
		cov := make([]byte, rng.IntN(100))
		run := rng.IntN(len(cov) + 1)
		for i := range cov {
			cov[i] = 255
			if i >= run && rng.IntN(3) == 0 {
				cov[i] = byte(rng.IntN(255))
			}
		}
		checkFullRun(t, cov)
	}
}

func FuzzFullRun(f *testing.F) {
	f.Add([]byte{255, 255, 3})
	f.Fuzz(func(t *testing.T, cov []byte) {
		checkFullRun(t, cov)
	})
}
