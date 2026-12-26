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

func checkBlendGlyph(t *testing.T, r *rand.Rand) {
	t.Helper()
	w, h := 1+r.IntN(40), 1+r.IntN(6)
	if r.IntN(20) == 0 {
		w = 100 + r.IntN(300)
	}
	ms, ds := w+r.IntN(3)*r.IntN(20), 4*w+4*r.IntN(3)*r.IntN(8)
	m := make([]byte, (h-1)*ms+w+r.IntN(3)*r.IntN(30))
	for i := range m {
		switch r.IntN(4) {
		case 0:
		case 1:
			m[i] = 255
		default:
			m[i] = byte(r.IntN(256))
		}
	}
	dst := make([]byte, (h-1)*ds+4*w+r.IntN(3)*r.IntN(40))
	for i := range dst {
		dst[i] = byte(r.IntN(256))
	}
	var g [256]uint8
	for i := 1; i < 256; i++ {
		g[i] = byte(r.IntN(256))
	}
	if r.IntN(8) == 0 {
		g[0] = byte(r.IntN(3))
	}
	color := r.Uint32()
	switch r.IntN(3) {
	case 0:
		color |= 0xff000000
	case 1:
		color &= 0xffffff
	}
	got, want := bytes.Clone(dst), bytes.Clone(dst)
	BlendGlyph(got, ds, m, ms, w, h, color, &g)
	a := color >> 24
	s := [4]uint32{mulDiv255Round(color&0xff, a), mulDiv255Round(color>>8&0xff, a), mulDiv255Round(color>>16&0xff, a), a}
	blendGlyphRef(want, ds, m, ms, w, h, &s, &g)
	if i := firstDiff(got, want); i >= 0 {
		t.Fatalf("w %d h %d strides %d %d, len %d %d, color %#x: byte %d (row %d px %d) = %d, want %d",
			w, h, ds, ms, len(dst), len(m), color, i, i/ds, i%ds/4, got[i], want[i])
	}
}

func TestBlendGlyph(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 9))
	for range 3000 {
		checkBlendGlyph(t, r)
	}
}

func FuzzBlendGlyph(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		checkBlendGlyph(t, rand.New(rand.NewPCG(seed, 10)))
	})
}

func benchGlyph(b *testing.B, w, h int, ref bool) {
	r := rand.New(rand.NewPCG(3, 4))
	m := glyphMask(r, w, h, w)[:w*h]
	dst := make([]byte, 4*w*h)
	for i := range dst {
		dst[i] = byte(r.IntN(256))
	}
	var g [256]uint8
	for i := range g {
		g[i] = byte(i)
	}
	s := [4]uint32{0x20, 0x40, 0x80, 0xff}
	b.SetBytes(int64(w * h))
	for b.Loop() {
		if ref {
			blendGlyphRef(dst, 4*w, m, w, w, h, &s, &g)
		} else {
			BlendGlyph(dst, 4*w, m, w, w, h, 0xff804020, &g)
		}
	}
}

func BenchmarkBlendGlyph(b *testing.B)        { benchGlyph(b, 10, 16, false) }
func BenchmarkBlendGlyphRef(b *testing.B)     { benchGlyph(b, 10, 16, true) }
func BenchmarkBlendGlyphWide(b *testing.B)    { benchGlyph(b, 200, 16, false) }
func BenchmarkBlendGlyphWideRef(b *testing.B) { benchGlyph(b, 200, 16, true) }

func checkRestores(t *testing.T, r *rand.Rand) {
	t.Helper()
	n := r.IntN(80)
	if r.IntN(30) == 0 {
		n = chunk*4 + r.IntN(4*40)
	}
	src, dst := make([]byte, n+r.IntN(5)), make([]byte, n)
	for i := range src {
		src[i] = byte(r.IntN(256))
		if i&3 == 3 {
			switch r.IntN(4) {
			case 0:
				src[i] = 0
			case 1:
				src[i] = 255
			}
		}
	}
	if r.IntN(4) == 0 {
		clear(src[:min(len(src), 16*r.IntN(4))])
	}
	for i := range dst {
		dst[i] = byte(r.IntN(256))
	}
	alpha := uint32(r.IntN(256))
	switch r.IntN(6) {
	case 0:
		alpha = 0
	case 1:
		alpha = 255
	case 2:
		alpha = r.Uint32() >> r.IntN(32)
	}
	for _, c := range []struct {
		name string
		f    func(dst, src []byte, alpha uint32)
		ref  func(dst, src []byte, scale uint32)
		sc   uint32
	}{
		{"RestoreLayer", RestoreLayer, restoreRef, alpha & 0xff},
		{"RestoreSaved", RestoreSaved, restoreSavedRef, alpha&0xff + 1},
		{"RestoreSurface", RestoreSurface, restoreSurfaceRef, alpha + 1},
		{"RestoreScaled", RestoreScaled, restoreScaledRef, alpha&0xff + 1},
	} {
		want := bytes.Clone(dst)
		c.ref(want[:n&^3], src[:n&^3], c.sc)
		for _, wide := range []bool{false, true} {
			got := bytes.Clone(dst)
			withAVX2(wide, func() { c.f(got, src, alpha) })
			if i := firstDiff(got, want); i >= 0 {
				t.Fatalf("%s(len %d, alpha %d, wide vectors %v): byte %d = %d, want %d (src %v dst %v)",
					c.name, n, alpha, wide, i, got[i], want[i], src[i&^3:i&^3+4], dst[i&^3:i&^3+4])
			}
		}
	}
}

func TestRestores(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for range 5000 {
		checkRestores(t, r)
	}
}

func FuzzRestores(f *testing.F) {
	f.Add(uint64(1))
	f.Fuzz(func(t *testing.T, seed uint64) {
		checkRestores(t, rand.New(rand.NewPCG(seed, 13)))
	})
}

func benchRestore(b *testing.B, f func(dst, src []byte, alpha uint32)) {
	r := rand.New(rand.NewPCG(1, 2))
	src, dst := make([]byte, 4*1024), make([]byte, 4*1024)
	for i := range src {
		src[i] = byte(r.IntN(256))
		dst[i] = byte(r.IntN(256))
	}
	b.SetBytes(1024)
	for _, wide := range []bool{false, true} {
		b.Run(map[bool]string{false: "sse", true: "wide"}[wide], func(b *testing.B) {
			withAVX2(wide, func() {
				for b.Loop() {
					f(dst, src, 200)
				}
			})
		})
	}
}

func refOf(ref func(dst, src []byte, scale uint32)) func(dst, src []byte, alpha uint32) {
	return func(dst, src []byte, alpha uint32) { ref(dst, src, alpha+1) }
}

func BenchmarkRestoreLayer(b *testing.B)      { benchRestore(b, RestoreLayer) }
func BenchmarkRestoreSaved(b *testing.B)      { benchRestore(b, RestoreSaved) }
func BenchmarkRestoreSavedRef(b *testing.B)   { benchRestore(b, refOf(restoreSavedRef)) }
func BenchmarkRestoreSurface(b *testing.B)    { benchRestore(b, RestoreSurface) }
func BenchmarkRestoreSurfaceRef(b *testing.B) { benchRestore(b, refOf(restoreSurfaceRef)) }
func BenchmarkRestoreScaled(b *testing.B)     { benchRestore(b, RestoreScaled) }
func BenchmarkRestoreScaledRef(b *testing.B)  { benchRestore(b, refOf(restoreScaledRef)) }

func TestLCDScale(t *testing.T) {
	var tab [256]uint8
	for i := range tab {
		tab[i] = uint8(i)
	}
	rng := rand.New(rand.NewPCG(21, 22))
	for a := uint32(0); a <= 256; a++ {
		if a%7 == 3 {
			for i := range tab {
				tab[i] = uint8(rng.Uint32())
			}
		}
		var got, want [256]uint8
		LCDScale(&got, &tab, a)
		lcdScaleRef(&want, &tab, a)
		if got != want {
			i := firstDiff(got[:], want[:])
			t.Fatalf("a %d: s[%d] = %d for %d, want %d", a, i, got[i], tab[i], want[i])
		}
	}
}

func BenchmarkLCDScale(b *testing.B) {
	var s, tab [256]uint8
	for i := range tab {
		tab[i] = uint8(i * 3)
	}
	for b.Loop() {
		LCDScale(&s, &tab, 200)
	}
}
