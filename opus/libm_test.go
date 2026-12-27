package opus

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"slices"
	"testing"
)

// TestExp hashes glibcExp's doubles over a grid of celt_exp2 arguments;
// the hash is that of glibc 2.39's exp on x86-64 with FMA.
func TestExp(t *testing.T) {
	h := fnv.New32a()
	var b [8]byte
	feed := func(x float64) {
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(glibcExp(0.6931471805599453094*x)))
		h.Write(b[:])
	}
	for k := -61440; k <= 16384; k++ {
		feed(float64(k) / 512)
	}
	for k := -1 << 20; k <= 1<<20; k++ {
		feed(float64(k) / 1048576)
	}
	if got := h.Sum32(); got != 0x355fa043 {
		t.Errorf("hash %#x, glibc's 0x355fa043", got)
	}
}

// TestCosNorm hashes cosNorm's floats over every argument exp_rotation
// gives it, sorted; the hash is that of glibc 2.39's cos.
func TestCosNorm(t *testing.T) {
	const halfPi = float32(.5) * float32(3.141592653)
	set := map[float32]bool{}
	for n := 2; n <= 352; n++ {
		for k := 1; 2*k < n; k++ {
			for _, f := range spreadFactor {
				gain := float32(n) / float32(n+f*k)
				theta := float32(.5 * float32(gain*gain))
				set[float32(halfPi*theta)] = true
				set[float32(halfPi*(1-theta))] = true
			}
		}
	}
	xs := make([]float32, 0, len(set))
	for x := range set {
		xs = append(xs, x)
	}
	slices.Sort(xs)
	h := fnv.New32a()
	var b [4]byte
	for _, x := range xs {
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32(glibcCos(float64(x)))))
		h.Write(b[:])
	}
	if got := h.Sum32(); got != 0xff1894d7 || len(xs) != 73824 {
		t.Errorf("hash %#x over %d, glibc's 0xff1894d7 over 73824", got, len(xs))
	}
}
