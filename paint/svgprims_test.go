package paint

import (
	"math/rand/v2"
	"testing"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

const benchSide = 512

// premulNoise is n premultiplied pixels of seeded noise.
func premulNoise(n int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, 1))
	b := make([]byte, 4*n)
	for i := 0; i < len(b); i += 4 {
		a := byte(rng.IntN(256))
		for c := range 3 {
			b[i+c] = byte(rng.IntN(int(a) + 1))
		}
		b[i+3] = a
	}
	return b
}

func benchRun(tb testing.TB, mem *pagemem.Memory, w, h int) *svgRun {
	f := &layout.SVGFilter{Region: [4]float32{0, 0, float32(w), float32(h)}}
	n := 4 * w * h
	return &svgRun{w: w, h: h, n: n, mem: mem, f: f, bufs: make([]byte, svgBuffers(1)*n), prims: make([]layout.FilterPrim, 1), linear: make([]bool, 1)}
}

func whole(w, h int) [4]float32 { return [4]float32{0, 0, float32(w), float32(h)} }

func BenchmarkSVGMorph(b *testing.B) {
	r := benchRun(b, nil, benchSide, benchSide)
	src := premulNoise(benchSide*benchSide, 1)
	out := make([]byte, len(src))
	p := &layout.FilterPrim{Sub: whole(benchSide, benchSide), V: [20]float32{3, 3}, Mode: layout.MorphDilate}
	b.SetBytes(int64(len(src)))
	for b.Loop() {
		r.morph(out, src, p)
	}
}

func BenchmarkSVGComposite(b *testing.B) {
	a, c := premulNoise(benchSide*benchSide, 1), premulNoise(benchSide*benchSide, 2)
	out := make([]byte, len(a))
	for _, m := range []struct {
		name string
		mode uint32
	}{{"atop", layout.OpAtop}, {"arithmetic", layout.OpArithmetic}} {
		p := &layout.FilterPrim{Mode: m.mode, V: [20]float32{0.5, 0.25, 0.75, 0.1}}
		b.Run(m.name, func(b *testing.B) {
			b.SetBytes(int64(len(a)))
			for b.Loop() {
				composite(out, a, c, p)
			}
		})
	}
}

func BenchmarkSVGBlend(b *testing.B) {
	a, c := premulNoise(benchSide*benchSide, 1), premulNoise(benchSide*benchSide, 2)
	out := make([]byte, len(a))
	b.SetBytes(int64(len(a)))
	for b.Loop() {
		kern.Blend(out, a, c, layout.BlendScreen)
	}
}

func BenchmarkSVGTransfer(b *testing.B) {
	src := premulNoise(benchSide*benchSide, 1)
	buf := make([]byte, len(src))
	lut := make([]byte, 4*256)
	for i := range lut {
		lut[i] = byte(255 - i%256)
	}
	b.SetBytes(int64(len(src)))
	for b.Loop() {
		copy(buf, src)
		kern.Transfer(buf, (*[1024]byte)(lut))
	}
}

func BenchmarkSVGOffset(b *testing.B) {
	r := benchRun(b, nil, benchSide, benchSide)
	buf := premulNoise(benchSide*benchSide, 1)
	b.SetBytes(int64(len(buf)))
	for b.Loop() {
		r.offset(buf, 7, -5)
	}
}

func BenchmarkSVGDisplace(b *testing.B) {
	r := benchRun(b, nil, benchSide, benchSide)
	src, m := premulNoise(benchSide*benchSide, 1), premulNoise(benchSide*benchSide, 2)
	out := make([]byte, len(src))
	p := &layout.FilterPrim{Sub: whole(benchSide, benchSide), V: [20]float32{20}, Mode: 0 | 1<<2}
	b.SetBytes(int64(len(src)))
	for b.Loop() {
		r.displace(out, src, m, p)
	}
}

func BenchmarkSVGConvolve(b *testing.B) {
	mem, err := pagemem.New(1 << 22)
	if err != nil {
		b.Fatal(err)
	}
	ar := pagemem.NewArena(mem)
	kv := []float32{1, 2, 1, 2, 4, 2, 1, 2, 1}
	ref := ar.Alloc(uint32(4*len(kv)), 4)
	copy(unsafe.Slice((*float32)(mem.Ptr(ref)), len(kv)), kv)
	r := benchRun(b, mem, benchSide, benchSide)
	src := premulNoise(benchSide*benchSide, 1)
	out := make([]byte, len(src))
	for _, m := range []struct {
		name string
		mode uint32
	}{{"alpha", layout.ConvAlpha}, {"straight", layout.EdgeDuplicate}} {
		p := &layout.FilterPrim{Sub: whole(benchSide, benchSide), Mode: m.mode, LUT: ref}
		p.V[layout.ConvW], p.V[layout.ConvH], p.V[layout.ConvDivisor] = 3, 3, 16
		p.V[layout.ConvTX], p.V[layout.ConvTY] = 1, 1
		b.Run(m.name, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			for b.Loop() {
				r.convolve(out, src, p, [4]int{0, 0, benchSide, benchSide})
			}
		})
	}
}

func BenchmarkSVGLight(b *testing.B) {
	r := benchRun(b, nil, benchSide, benchSide)
	src := premulNoise(benchSide*benchSide, 1)
	out := make([]byte, len(src))
	for _, m := range []struct {
		name string
		kind uint32
		mode uint32
	}{{"diffuse-distant", layout.PrimDiffuse, layout.LightDistant}, {"specular-point", layout.PrimSpecular, layout.LightPoint}} {
		p := &layout.FilterPrim{Kind: m.kind, Sub: whole(benchSide, benchSide), Mode: m.mode, Color: 0xffccbbaa}
		p.V[layout.LightSurface], p.V[layout.LightConst], p.V[layout.LightExp] = 3, 1, 20
		p.V[layout.LightX], p.V[layout.LightY], p.V[layout.LightZ] = 0.3, 0.4, 0.8
		if m.mode == layout.LightPoint {
			p.V[layout.LightX], p.V[layout.LightY], p.V[layout.LightZ] = 100, 150, 60
		}
		b.Run(m.name, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			for b.Loop() {
				r.light(out, src, p, false)
			}
		})
	}
}

func BenchmarkSVGTurbulence(b *testing.B) {
	r := benchRun(b, nil, benchSide, benchSide)
	out := make([]byte, 4*benchSide*benchSide)
	p := &layout.FilterPrim{Sub: whole(benchSide, benchSide), Mode: layout.TurbFractal}
	p.V[layout.TurbFX], p.V[layout.TurbFY], p.V[layout.TurbOctaves], p.V[layout.TurbSeed] = 0.05, 0.05, 3, 7
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		r.turbulence(out, p)
	}
}
