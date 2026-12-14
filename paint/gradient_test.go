package paint

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// TestGradientKernel paints random gradients through kern.GradientRow
// and through layout's per-pixel stage, and checks they give the same
// pixels.
func TestGradientKernel(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for it := range 3000 {
		g := &layout.Gradient{Skia: layout.SkiaLinear, Stage: uint32(r.IntN(3)), N: uint32(2 + r.IntN(7)),
			Repeat: uint32(r.IntN(4) / 3), Unpremul: uint32(r.IntN(2)), Opaque: uint32(r.IntN(2))}
		if r.IntN(2) == 0 {
			g.Space = uint32(style.SpaceOklab)
		}
		g.P = [4]float32{r.Float32()*0.02 - 0.01, r.Float32()*0.02 - 0.01, r.Float32() - 0.5, 0}
		if r.IntN(3) == 0 {
			g.P[0] = 0
		}
		g.T0, g.K = r.Float32()*0.4-0.2, 0.5+r.Float32()*2
		for i := range g.N {
			g.Ts[i] = float32(i) / float32(g.N-1)
			for ch := range 4 {
				g.F[i][ch], g.B[i][ch] = r.Float32()*2-1, r.Float32()
			}
		}
		sh := &layout.Shape{Tile: [4]int32{0, 0, 1 << 20, 1 << 20}}
		if r.IntN(2) == 0 {
			sh.Repeated = 1
			sh.Tile = [4]int32{int32(r.IntN(9)), int32(r.IntN(9)), int32(1 + r.IntN(300)), int32(1 + r.IntN(300))}
		}
		c := &layout.Cmd{}
		fr := &frame{}
		n := 1 + r.IntN(600)
		x, y := r.IntN(900), r.IntN(900)
		row := make([]byte, 4*n)
		for i := range row {
			row[i] = byte(r.Uint32())
		}
		var gc gradCache
		kg := gc.get(1, g)
		if kg == nil {
			t.Fatal("gradient not taken by the kernel")
		}
		got, want := bytes.Clone(row), bytes.Clone(row)
		gradientSpan(g, kg, sh, c, got, make([]byte, 4*n), x, y, fr, nil)
		gradientSpan(g, nil, sh, c, want, make([]byte, 4*n), x, y, fr, nil)
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("gradient %d (%+v) pixel %d of %d at (%d, %d): got %v, want %v", it, *g, i/4, n, x, y, got[i&^3:i&^3+4], want[i&^3:i&^3+4])
			}
		}
	}
}

// TestSkiaRow checks a row of positions against Skia's at each pixel.
func TestSkiaRow(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 5000 {
		g := &layout.Gradient{Skia: uint32(1 + r.IntN(3))}
		if g.Skia == layout.SkiaLinear {
			g.P = [4]float32{r.Float32()*0.02 - 0.01, r.Float32()*0.02 - 0.01, r.Float32() - 0.5, 0}
			if r.IntN(4) == 0 {
				g.P[0] = 0
			}
		} else {
			g.P = [4]float32{r.Float32() * 500, r.Float32() * 500, 0.001 + r.Float32()*0.05, 0.2 + r.Float32()*3}
			if g.Skia == layout.SkiaConic {
				g.P[2], g.Sweep = r.Float32()*720-360, [2]float32{0, 1}
			}
		}
		g.Off = [2]float32{r.Float32(), r.Float32()}
		n, x, y, gx, gy := r.IntN(300), r.IntN(2000)-200, r.IntN(2000), r.IntN(800)-100, r.IntN(800)-100
		mx, my := -256*r.IntN(4), -256*r.IntN(4)
		ts := make([]float32, n)
		one := g.SkiaRow(ts, x, y, gx, gy, mx, my)
		if one != (g.Skia == layout.SkiaLinear && g.P[0] == 0) {
			t.Fatalf("%+v: one value %v", *g, one)
		}
		for i, v := range ts {
			if want := g.SkiaT(x+i, y, gx, gy, mx, my); math.Float32bits(v) != math.Float32bits(want) {
				t.Fatalf("%+v at (%d, %d): %v, want %v", *g, x+i, y, v, want)
			}
		}
	}
}
