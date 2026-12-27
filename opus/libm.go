package opus

import (
	"math"
	"math/big"
)

// glibcExp is glibc 2.39's exp (sysdeps/ieee754/dbl-64/e_exp.c) as its
// x86-64 FMA build computes it, which Chrome's libopus calls through
// celt_exp2 on CPUs with FMA, for the arguments that matter once the
// result is rounded to float: |x| < 512. Beyond, the float is 0 or +Inf.
func glibcExp(x float64) float64 {
	const (
		invLn2N   = 0x1.71547652b82fep0 * 128
		negLn2hiN = -0x1.62e42fefa0000p-8
		negLn2loN = -0x1.cf79abc9e3b3ap-47
		shift     = 0x1.8p52
		c2        = 0x1.ffffffffffdbdp-2
		c3        = 0x1.555555555543cp-3
		c4        = 0x1.55555cf172b91p-5
		c5        = 0x1.1111167a4d017p-7
	)
	switch abs := math.Abs(x); {
	case abs != abs:
		return x
	case abs < 0x1p-54:
		return 1 + x
	case abs >= 512:
		if x < 0 {
			return 0
		}
		return math.Inf(1)
	}
	kd := math.FMA(invLn2N, x, shift)
	ki := math.Float64bits(kd)
	kd -= shift
	r := math.FMA(kd, negLn2loN, math.FMA(kd, negLn2hiN, x))
	idx := 2 * (ki % 128)
	top := ki << (52 - 7)
	tail := math.Float64frombits(expTab[idx])
	sbits := expTab[idx+1] + top
	r2 := r * r
	tmp := math.FMA(r2*r2, math.FMA(r, c5, c4), math.FMA(r2, math.FMA(r, c3, c2), tail+r))
	scale := math.Float64frombits(sbits)
	return math.FMA(scale, tmp, scale)
}

// expTab is __exp_data.tab of glibc's exp: for each k, 2^(k/128) as a
// double scale whose exponent bits lack k<<45, and the relative error of
// that scale.
var expTab = func() (t [256]uint64) {
	const prec = 256
	r := new(big.Float).SetPrec(prec).SetInt64(2)
	for range 7 {
		r.Sqrt(r)
	}
	s := new(big.Float).SetPrec(prec).SetInt64(1)
	d := new(big.Float).SetPrec(prec)
	for k := range 128 {
		scale, _ := s.Float64()
		d.SetFloat64(scale)
		d.Sub(s, d)
		d.Quo(d, new(big.Float).SetPrec(prec).SetFloat64(scale))
		tail, _ := d.Float64()
		t[2*k] = math.Float64bits(tail)
		t[2*k+1] = math.Float64bits(scale) - uint64(k)<<45
		s.Mul(s, r)
	}
	return t
}()

// glibcCos is cos for the arguments celt_cos_norm takes, [0, π/2]: Go's
// math.Cos algorithm with every operation rounded on its own, whatever
// the CPU, which gives the float glibc 2.39's cos rounds to at each of
// those arguments (TestCosNorm checks them all).
func glibcCos(x float64) float64 {
	const (
		pi4a = 7.85398125648498535156e-1
		pi4b = 3.77489470793079817668e-8
		pi4c = 2.69515142907905952645e-15
	)
	j := uint64(float64(x * (4 / math.Pi)))
	y := float64(j)
	if j&1 == 1 {
		j++
		y++
	}
	z := float64(float64(x-float64(y*pi4a))-float64(y*pi4b)) - float64(y*pi4c)
	zz := float64(z * z)
	if j == 2 {
		p := float64(float64(1.58962301576546568060e-10*zz) + -2.50507477628578072866e-8)
		p = float64(float64(p*zz) + 2.75573136213857245213e-6)
		p = float64(float64(p*zz) + -1.98412698295895385996e-4)
		p = float64(float64(p*zz) + 8.33333333332211858878e-3)
		p = float64(float64(p*zz) + -1.66666666666666307295e-1)
		return -(z + float64(float64(z*zz)*p))
	}
	p := float64(float64(-1.13585365213876817300e-11*zz) + 2.08757008419747316778e-9)
	p = float64(float64(p*zz) + -2.75573141792967388112e-7)
	p = float64(float64(p*zz) + 2.48015872888517045348e-5)
	p = float64(float64(p*zz) + -1.38888888888730564116e-3)
	p = float64(float64(p*zz) + 4.16666666666665929218e-2)
	return float64(1.0-float64(0.5*zz)) + float64(float64(zz*zz)*p)
}
