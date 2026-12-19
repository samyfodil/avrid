package audio

import "math"

// hypot is glibc 2.39's hypot, as its x86-64 build without FMA has it.
func hypot(x, y float64) float64 {
	if math.IsInf(x, 0) || math.IsInf(y, 0) {
		return math.Inf(1)
	}
	if math.IsNaN(x) || math.IsNaN(y) {
		return x + y
	}
	x, y = math.Abs(x), math.Abs(y)
	ax, ay := max(x, y), min(x, y)
	const scale, large, tiny, eps = 0x1p-600, 0x1p+511, 0x1p-459, 0x1p-54
	if ax > large {
		if ay <= ax*eps {
			return ax + ay
		}
		return hypotKernel(ax*scale, ay*scale) / scale
	}
	if ay < tiny {
		if ax >= ay/eps {
			return ax + ay
		}
		return hypotKernel(ax/scale, ay/scale) * scale
	}
	if ay <= ax*eps {
		return ax + ay
	}
	return hypotKernel(ax, ay)
}

func hypotKernel(ax, ay float64) float64 {
	h := math.Sqrt(float64(ax*ax) + float64(ay*ay))
	var t1, t2 float64
	if h <= 2.0*ay {
		d := h - ay
		t1 = ax * (2.0*d - ax)
		t2 = float64((d - 2.0*(ax-ay)) * d)
	} else {
		d := h - ax
		t1 = float64(2.0*d) * (ax - 2.0*ay)
		t2 = float64((4.0*d-ay)*ay) + float64(d*d)
	}
	return h - (t1+t2)/(2.0*h)
}

// cmul is libc++'s complex<double> product, for finite operands.
func cmul(a, b complex128) complex128 {
	ar, ai, br, bi := real(a), imag(a), real(b), imag(b)
	return complex(float64(ar*br)-float64(ai*bi), float64(ar*bi)+float64(ai*br))
}

// cdiv is libc++'s complex<double> quotient, for finite operands.
func cdiv(z, w complex128) complex128 {
	a, b, c, d := real(z), imag(z), real(w), imag(w)
	ilogbw := 0
	logbw := math.Logb(max(math.Abs(c), math.Abs(d)))
	if !math.IsInf(logbw, 0) && !math.IsNaN(logbw) {
		ilogbw = int(logbw)
		c = math.Ldexp(c, -ilogbw)
		d = math.Ldexp(d, -ilogbw)
	}
	denom := float64(c*c) + float64(d*d)
	x := math.Ldexp((float64(a*c)+float64(b*d))/denom, -ilogbw)
	y := math.Ldexp((float64(b*c)-float64(a*d))/denom, -ilogbw)
	return complex(x, y)
}

// cabs is std::abs of a complex<double>: hypot.
func cabs(z complex128) float64 { return hypot(real(z), imag(z)) }
