package kern

import (
	"bytes"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
	"unsafe"
)

func TestGradOffsets(t *testing.T) {
	var g Grad
	for _, c := range []struct {
		name     string
		got, off uintptr
	}{{"Ts", unsafe.Offsetof(g.Ts), 96}, {"F", unsafe.Offsetof(g.F), 352}, {"B", unsafe.Offsetof(g.B), 480},
		{"Wrap", unsafe.Offsetof(g.Wrap), 608}, {"Stage", unsafe.Offsetof(g.Stage), 612},
		{"N", unsafe.Offsetof(g.N), 616}, {"Unpremul", unsafe.Offsetof(g.Unpremul), 620},
		{"Space", unsafe.Offsetof(g.Space), 624}, {"Opaque", unsafe.Offsetof(g.Opaque), 628},
		{"Faded", unsafe.Offsetof(g.Faded), 632}, {"Alpha", unsafe.Offsetof(g.Alpha), 636}} {
		if c.got != c.off {
			t.Errorf("Grad.%s at %d, the assembly reads it at %d", c.name, c.got, c.off)
		}
	}
}

var gradSpecial = []float32{0, float32(math.Copysign(0, -1)), 1, 0.5, 1.0 / 255, float32(math.Inf(1)), float32(math.Inf(-1)),
	float32(math.NaN()), 1e30, -1e30, 254.5 / 255, 0.99999994, 1.0000001}

func gradFloat(r *rand.Rand, lo, hi float32) float32 {
	if r.IntN(16) == 0 {
		return gradSpecial[r.IntN(len(gradSpecial))]
	}
	return lo + r.Float32()*(hi-lo)
}

func randGrad(r *rand.Rand) *Grad {
	g := &Grad{Wrap: uint32(r.IntN(3)), Stage: uint32(r.IntN(3)), N: uint32(2 + r.IntN(7)), Unpremul: uint32(r.IntN(2)),
		Space: uint32(r.IntN(2)), Opaque: uint32(r.IntN(2)), Faded: uint32(r.IntN(2))}
	a := float32(r.IntN(256)) / 255
	for i := range g.Alpha {
		g.Alpha[i] = a
	}
	t0, k := gradFloat(r, -2, 2), gradFloat(r, -3, 3)
	steps := float32(g.N - 1)
	ts := make([]float32, g.N)
	for i := range ts {
		ts[i] = float32(i) / steps
		if r.IntN(2) == 0 {
			ts[i] = gradFloat(r, 0, 1)
		}
	}
	for i := range 8 {
		g.T0[i], g.K[i], g.Steps[i] = t0, k, steps
		for j := range 8 {
			g.Ts[j][i] = 0
			if j < len(ts) {
				g.Ts[j][i] = ts[j]
			}
		}
	}
	for c := range 4 {
		for j := range 8 {
			g.F[c][j], g.B[c][j] = gradFloat(r, -2, 2), gradFloat(r, -0.5, 1.5)
			if g.Space == GradOklab {
				// Oklab's curve reads a NaN's sign, which the order of
				// operations on two NaNs decides: stops are finite.
				g.F[c][j], g.B[c][j] = -2+4*r.Float32(), -0.5+2*r.Float32()
			}
		}
	}
	return g
}

func checkGradRow(t *testing.T, r *rand.Rand, n int) {
	g := randGrad(r)
	ts, ds := make([]float32, n), make([]float32, n)
	for i := range ts {
		ts[i] = gradFloat(r, -1, 2)
		ds[i] = float32(r.IntN(64))*(2.0/128) - 63.0/128
	}
	dst := make([]byte, 4*n)
	for i := range dst {
		dst[i] = byte(r.Uint32())
	}
	for _, over := range []bool{false, true} {
		got, want := bytes.Clone(dst), bytes.Clone(dst)
		GradientRow(got, ts, ds, g, over)
		gradRowRef(want, ts, ds, g, over)
		if i := firstDiff(got, want); i >= 0 {
			p := i / 4
			t.Fatalf("over %v pixel %d of %d: t %v d %v dst %v: got %v, want %v (grad %+v)", over, p, n, ts[p], ds[p], dst[4*p:4*p+4], got[4*p:4*p+4], want[4*p:4*p+4], *g)
		}
	}
	cov := make([]byte, n)
	for i := range cov {
		cov[i] = []byte{0, 255, byte(r.Uint32())}[r.IntN(3)]
	}
	got, want := bytes.Clone(dst), bytes.Clone(dst)
	GradientCoverRow(got, ts, ds, cov, g)
	gradRow(want, ts, ds, cov, g, true)
	if i := firstDiff(got, want); i >= 0 {
		p := i / 4
		t.Fatalf("covered %d, pixel %d of %d: t %v d %v dst %v: got %v, want %v (grad %+v)", cov[p], p, n, ts[p], ds[p], dst[4*p:4*p+4], got[4*p:4*p+4], want[4*p:4*p+4], *g)
	}
}

func firstDiff(a, b []byte) int {
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return -1
}

func TestGradientRow(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		checkGradRow(t, r, r.IntN(40))
	}
	checkGradRow(t, r, 2*chunk+13)
}

func FuzzGradientRow(f *testing.F) {
	f.Add(uint64(1), uint8(17))
	f.Fuzz(func(t *testing.T, seed uint64, n uint8) {
		checkGradRow(t, rand.New(rand.NewPCG(seed, 7)), int(n))
	})
}

func BenchmarkGradientRow(b *testing.B)    { benchGradRow(b, GradientRow) }
func BenchmarkGradientRowRef(b *testing.B) { benchGradRow(b, gradRowRef) }

func BenchmarkGradientCoverRow(b *testing.B) {
	benchGradRow(b, func(dst []byte, ts, ds []float32, g *Grad, _ bool) { GradientCoverRow(dst, ts, ds, benchCov, g) })
}

func BenchmarkGradientCoverRowRef(b *testing.B) {
	benchGradRow(b, func(dst []byte, ts, ds []float32, g *Grad, _ bool) { gradRow(dst, ts, ds, benchCov, g, true) })
}

// benchCov is the coverage of the edges of a shape's row: mostly full.
var benchCov = func() []byte {
	c := make([]byte, 1024)
	for i := range c {
		c[i] = 255
		if i%64 < 2 {
			c[i] = byte(i * 37)
		}
	}
	return c
}()

func benchGradRow(b *testing.B, row func([]byte, []float32, []float32, *Grad, bool)) {
	r := rand.New(rand.NewPCG(1, 2))
	g := randGrad(r)
	g.Wrap, g.Stage, g.N = GradClamp, StageEven, 4
	n := 1024
	ts, ds, dst := make([]float32, n), make([]float32, n), make([]byte, 4*n)
	for i := range ts {
		ts[i] = float32(i) / float32(n)
	}
	b.SetBytes(int64(4 * n))
	for b.Loop() {
		row(dst, ts, ds, g, true)
	}
}

func TestGradientTs(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 20000 {
		n := r.IntN(40)
		if r.IntN(100) == 0 {
			n = 2*chunk + 3
		}
		x := r.IntN(4000) - 1000
		a, b, vv := gradFloat(r, -0.05, 0.05), gradFloat(r, -2, 2), gradFloat(r, 0, 2)
		radial := r.IntN(2) == 0
		got, want := make([]float32, n), make([]float32, n)
		GradientTs(got, x, a, b, vv, radial)
		gradTsRef(want, x, a, b, vv, radial)
		for i := range got {
			if math.Float32bits(got[i]) != math.Float32bits(want[i]) && !(got[i] != got[i] && want[i] != want[i]) {
				t.Fatalf("x %d+%d a %v b %v vv %v radial %v: got %v, want %v", x, i, a, b, vv, radial, got[i], want[i])
			}
		}
	}
}

// A pixel wholly covered is drawn over as GradientRow draws it, one not
// covered is left as it is, and one partly covered as the reference has
// it.
func TestGradientCoverRow(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		g := randGrad(r)
		n := 1 + r.IntN(20)
		if r.IntN(50) == 0 {
			n = 2*chunk + 3
		}
		ts, ds := make([]float32, n), make([]float32, n)
		dst, cov := make([]byte, 4*n), make([]byte, n)
		for i := range ts {
			ts[i], ds[i] = gradFloat(r, -0.5, 1.5), gradFloat(r, -0.5, 0.5)
			cov[i] = []byte{0, 255, byte(r.IntN(256))}[r.IntN(3)]
		}
		for i := range dst {
			dst[i] = byte(r.IntN(256))
		}
		got, full, want := bytes.Clone(dst), bytes.Clone(dst), bytes.Clone(dst)
		gradRowRef(full, ts, ds, g, true)
		gradRow(want, ts, ds, cov, g, true)
		GradientCoverRow(got, ts, ds, cov, g)
		for i, c := range cov {
			w := want[4*i : 4*i+4]
			switch c {
			case 0:
				w = dst[4*i : 4*i+4]
			case 255:
				w = full[4*i : 4*i+4]
			}
			if !bytes.Equal(got[4*i:4*i+4], w) || !bytes.Equal(want[4*i:4*i+4], w) {
				t.Fatalf("pixel %d covered %d: %v, want %v (ref %v)", i, c, got[4*i:4*i+4], w, want[4*i:4*i+4])
			}
		}
	}
}

// polarFloat is a position or matrix entry for GradientPolarTs: often
// ordinary, sometimes zero of either sign, huge, tiny or not a number.
func polarFloat(r *rand.Rand) float32 {
	switch r.IntN(16) {
	case 0:
		return 0
	case 1:
		return float32(math.Copysign(0, -1))
	case 2:
		return float32(math.NaN())
	case 3:
		return float32(math.Inf(1 - 2*r.IntN(2)))
	case 4:
		return math.Float32frombits(r.Uint32())
	case 5:
		return float32(r.IntN(5) - 2)
	}
	return gradFloat(r, -2, 2)
}

func checkPolarTs(t *testing.T, r *rand.Rand, n int) {
	t.Helper()
	x := r.IntN(4000) - 2000
	a, b, c, d := polarFloat(r)*0.01, polarFloat(r), polarFloat(r)*0.01, polarFloat(r)
	if r.IntN(4) == 0 {
		a, c = 0, 0
	}
	conic := r.IntN(3) != 0
	bias, k := float32(0), float32(1)
	if r.IntN(2) == 0 {
		bias, k = polarFloat(r), polarFloat(r)
	}
	got, want := make([]float32, n), make([]float32, n)
	GradientPolarTs(got, x, a, b, c, d, conic, bias, k)
	gradPolarRef(want, x, a, b, c, d, conic, bias, k)
	for i := range got {
		// Which NaN a NaN input gives depends on the order of operands,
		// which Go's compiler chooses; a NaN position draws nothing.
		if math.Float32bits(got[i]) != math.Float32bits(want[i]) && !(got[i] != got[i] && want[i] != want[i]) {
			t.Fatalf("conic %v x %d a %v b %v c %v d %v bias %v k %v: ts[%d] = %v (%#x), want %v (%#x)",
				conic, x, a, b, c, d, bias, k, i, got[i], math.Float32bits(got[i]), want[i], math.Float32bits(want[i]))
		}
	}
}

func TestGradientPolarTs(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for range 20000 {
		n := r.IntN(40)
		if r.IntN(100) == 0 {
			n = 2*chunk + 3
		}
		checkPolarTs(t, r, n)
	}
}

func FuzzGradientPolarTs(f *testing.F) {
	f.Add(uint64(1), uint8(17))
	f.Fuzz(func(t *testing.T, seed uint64, n uint8) {
		checkPolarTs(t, rand.New(rand.NewPCG(seed, 11)), int(n))
	})
}

// TestSweepTurn checks the turns of the axes and diagonals, and the zeros
// of either sign Go's min and max order.
func TestSweepTurn(t *testing.T) {
	negZero := float32(math.Copysign(0, -1))
	for _, c := range []struct{ x, y, want float32 }{
		{1, 0, 0}, {0, 1, 0.25}, {-1, 0, 0.5}, {0, -1, 0.75},
		{0, 0, 0}, {negZero, 0, 0}, {negZero, 5, 0.25}, {5, negZero, 0},
		{float32(math.NaN()), 1, 0}, {float32(math.Inf(1)), float32(math.Inf(1)), 0},
	} {
		if got := SweepTurn(c.x, c.y); math.Abs(float64(got-c.want)) > 1e-4 {
			t.Errorf("SweepTurn(%v, %v) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
	if got := SweepTurn(1, 1); math.Abs(float64(got-0.125)) > 1e-4 {
		t.Errorf("SweepTurn(1, 1) = %v, want 0.125", got)
	}
}

func BenchmarkGradientPolarTs(b *testing.B) {
	ts := make([]float32, 1024)
	for b.Loop() {
		GradientPolarTs(ts, 0, 0.01, -3, 0.002, 1.5, true, 0.1, 0.8)
	}
}

func BenchmarkGradientPolarTsRef(b *testing.B) {
	ts := make([]float32, 1024)
	for b.Loop() {
		gradPolarRef(ts, 0, 0.01, -3, 0.002, 1.5, true, 0.1, 0.8)
	}
}

// exactFMA32 is a*b+c computed exactly and rounded once to float32.
func exactFMA32(a, b, c float32) float32 {
	if fa, fb, fc := float64(a), float64(b), float64(c); math.IsNaN(fa*fb+fc) || math.IsInf(fa, 0) || math.IsInf(fb, 0) || math.IsInf(fc, 0) {
		return float32(fa*fb + fc)
	}
	x := new(big.Float).SetPrec(0).SetFloat64(float64(a))
	x.SetPrec(2000).Mul(x, new(big.Float).SetFloat64(float64(b)))
	x.Add(x, new(big.Float).SetFloat64(float64(c)))
	f, _ := x.Float32()
	return f
}

func checkFMA32(t *testing.T, a, b, c float32) {
	t.Helper()
	got, want := FMA32(a, b, c), exactFMA32(a, b, c)
	if math.Float32bits(got) != math.Float32bits(want) && !(got != got && want != want) {
		t.Fatalf("FMA32(%v, %v, %v) = %v (%#x), want %v (%#x)", a, b, c, got, math.Float32bits(got), want, math.Float32bits(want))
	}
}

// fmaFloat is an operand for FMA32's tests: often near a midpoint of
// float32's when multiplied, sometimes tiny, huge or subnormal.
func fmaFloat(r *rand.Rand) float32 {
	switch r.IntN(8) {
	case 0:
		return math.Float32frombits(r.Uint32())
	case 1:
		return math.Float32frombits(r.Uint32() & 0x807fffff)
	case 2:
		return float32(r.IntN(2000)-1000) + 0.5
	case 3:
		return float32(r.NormFloat64() * 1e-18)
	}
	return float32(r.NormFloat64())
}

func TestFMA32(t *testing.T) {
	r := rand.New(rand.NewPCG(12, 13))
	// 718.5 * 1.000000119 is a midpoint of float32's; a tiny c decides it.
	checkFMA32(t, 718.5, math.Float32frombits(0x3f800001), 1e-30)
	checkFMA32(t, 718.5, math.Float32frombits(0x3f800001), -1e-30)
	checkFMA32(t, -718.5, -0.0029366016, 2.4286492e-18)
	// (2^23+1)(2^23-1)*2^-196 = 2^-150 - 2^-196, just under the tie
	// between subnormals 0x400001 and 0x400002, which rounding twice
	// settles to even, upward.
	a, b := float32(1<<23+1)*0x1p-98, float32(1<<23-1)*0x1p-98
	if c := math.Float32frombits(0x400001); float32(math.FMA(float64(a), float64(b), float64(c))) == c {
		t.Fatal("not a tie that rounding twice gets wrong")
	}
	checkFMA32(t, a, b, math.Float32frombits(0x400001))
	checkFMA32(t, float32(math.Inf(1)), 2, 1)
	checkFMA32(t, 3e38, 3e38, -1)
	for range 300000 {
		checkFMA32(t, fmaFloat(r), fmaFloat(r), fmaFloat(r))
	}
}

func FuzzFMA32(f *testing.F) {
	f.Add(uint32(0x44339000), uint32(0x3f800001), uint32(0x0da24260))
	f.Fuzz(func(t *testing.T, a, b, c uint32) {
		checkFMA32(t, math.Float32frombits(a), math.Float32frombits(b), math.Float32frombits(c))
	})
}
