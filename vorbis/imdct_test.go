package vorbis

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"testing"
)

// txInput is the deterministic input testdata/tx.txt's hashes were made
// from, by calling this machine's libavutil av_tx (FFmpeg 6.1.1, AVX2 and
// FMA3) through ctypes: wide-ranged floats, half of them signed zeros,
// all +0, all -0, or a single one.
func txInput(n, pattern int, seed uint32) []float32 {
	x := seed
	out := make([]float32, n)
	for i := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		r := x
		var b uint32
		switch pattern {
		case 0:
			b = r&0x80000000 | (127+(r>>23&15)-8)<<23 | r&0x7fffff
		case 1:
			if r&1 != 0 {
				b = r & 0x80000000
			} else {
				b = r&0x80000000 | (127+(r>>23&15)-8)<<23 | r&0x7ffffe
			}
		case 2:
		case 3:
			b = 0x80000000
		default:
			if uint32(i) == seed%uint32(n) {
				b = 0x3f800000
			}
		}
		out[i] = math.Float32frombits(b)
	}
	return out
}

func hashFloats(f []float32) string {
	h := sha256.New()
	var b [4]byte
	for _, v := range f {
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
		h.Write(b[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestTransforms checks the inverse MDCT and its FFT bit for bit against
// FFmpeg's x86 AVX2/FMA3 codelets.
func TestTransforms(t *testing.T) {
	f, err := os.Open("testdata/tx.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	checked := 0
	for sc.Scan() {
		var kind, want string
		var n, pattern int
		var seed uint32
		if _, err := fmt.Sscan(sc.Text(), &kind, &n, &pattern, &seed, &want); err != nil {
			t.Fatal(err)
		}
		var got string
		switch kind {
		case "mdct":
			in := txInput(n, pattern, seed)
			out := make([]float32, n)
			newIMDCT(n).transform(out, in)
			got = hashFloats(out)
		case "fft":
			in := txInput(2*n, pattern, seed)
			at := make([]int32, n)
			splitRadixOrder(at, 0, n, 0, 1, n)
			d := make([]float32, 2*n)
			for k := range n {
				p := at[(n-k)%n]
				d[2*p], d[2*p+1] = in[2*k], in[2*k+1]
			}
			fft(d, n)
			got = hashFloats(d)
		}
		if got != want {
			t.Errorf("%s %d pattern %d seed %d: %s, want %s", kind, n, pattern, seed, got[:12], want[:12])
		}
		checked++
	}
	if checked != 240 {
		t.Fatalf("checked %d vectors, want 240", checked)
	}
}
