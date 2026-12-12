package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// lcdScales is a table like font.LCDScales makes: weights 0..32 rising
// with coverage, 0 at 0.
func lcdScales(r *rand.Rand) *[3][256]uint8 {
	var s [3][256]uint8
	for ch := range 3 {
		g := 0.5 + r.Float64()
		for i := 1; i < 256; i++ {
			v := float64(i) / 255
			for range 3 {
				v *= 1 + (g-1)*(1-v)/3
			}
			s[ch][i] = uint8(min(32, int(v*33)))
		}
	}
	return &s
}

// glyphMask is a w×h LCD mask, its rows stride apart, mostly empty at its
// edges and full in its strokes, as a glyph's is.
func glyphMask(r *rand.Rand, w, h, stride int) []byte {
	m := make([]byte, (h-1)*stride+3*w)
	for y := range h {
		for x := range 3 * w {
			switch r.IntN(5) {
			case 0, 1:
			case 2:
				m[y*stride+x] = 255
			default:
				m[y*stride+x] = byte(r.IntN(256))
			}
		}
	}
	return m
}

func benchLCD(b *testing.B, w, h int, f func([]byte, int, []byte, int, int, int, uint32, *[3][256]uint8)) {
	r := rand.New(rand.NewPCG(3, 4))
	ms := 3*w + 2
	m := glyphMask(r, w, h, ms)
	dst := make([]byte, 4*w*h)
	for i := range dst {
		dst[i] = byte(r.IntN(256))
	}
	s := lcdScales(r)
	b.SetBytes(int64(w * h))
	for b.Loop() {
		f(dst, 4*w, m, ms, w, h, 0xff204080, s)
	}
}

func checkBlendLCD(t *testing.T, r *rand.Rand) {
	t.Helper()
	w, h := 1+r.IntN(40), 1+r.IntN(6)
	if r.IntN(20) == 0 {
		w = 100 + r.IntN(300)
	}
	ms, ds := 3*w+r.IntN(3)*r.IntN(20), 4*w+4*r.IntN(3)*r.IntN(8)
	if r.IntN(2) == 0 {
		ms = 4*w - 2
	}
	m := glyphMask(r, w, h, ms)
	m = append(m, make([]byte, r.IntN(3)*r.IntN(30))...)
	dst := make([]byte, (h-1)*ds+4*w+r.IntN(3)*r.IntN(40))
	for i := range dst {
		dst[i] = byte(r.IntN(256))
	}
	s := lcdScales(r)
	if r.IntN(8) == 0 {
		for ch := range 3 {
			for i := range s[ch] {
				s[ch][i] = byte(r.IntN(33))
			}
		}
	}
	color := r.Uint32()
	got, want := bytes.Clone(dst), bytes.Clone(dst)
	BlendLCD(got, ds, m, ms, w, h, color, s)
	blendLCDRef(want, ds, m, ms, w, h, color, s)
	if i := firstDiff(got, want); i >= 0 {
		t.Fatalf("w %d h %d strides %d %d, len %d %d: byte %d (row %d px %d) = %d, want %d",
			w, h, ds, ms, len(dst), len(m), i, i/ds, i%ds/4, got[i], want[i])
	}
}

func TestBlendLCD(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 3000 {
		checkBlendLCD(t, r)
	}
}

func FuzzBlendLCD(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		checkBlendLCD(t, rand.New(rand.NewPCG(seed, 7)))
	})
}

func BenchmarkBlendLCDGlyph(b *testing.B)    { benchLCD(b, 10, 16, BlendLCD) }
func BenchmarkBlendLCDGlyphRef(b *testing.B) { benchLCD(b, 10, 16, blendLCDRef) }
func BenchmarkBlendLCDWide(b *testing.B)     { benchLCD(b, 200, 16, BlendLCD) }
func BenchmarkBlendLCDWideRef(b *testing.B)  { benchLCD(b, 200, 16, blendLCDRef) }
