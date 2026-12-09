package font

import "math"

// fixed is a 16.16 fixed point number with read-fonts' Fixed arithmetic,
// which wraps on overflow.
type fixed int32

const (
	fxOne fixed = 1 << 16
	fxMax fixed = math.MaxInt32
)

func fxInt(i int32) fixed { return fixed(i << 16) }

// fxFloat is Fixed::from_f64.
func fxFloat(x float64) fixed {
	if x >= 0 {
		return fixed(int32(x*65536 + 0.5))
	}
	return fixed(int32(x*65536 - 0.5))
}

func (a fixed) mul(b fixed) fixed {
	ab := int64(a) * int64(b)
	if ab < 0 {
		ab--
	}
	return fixed(int32((ab + 0x8000) >> 16))
}

func (a fixed) div(b fixed) fixed {
	au, bu := uint64(abs32i(int32(a))), uint64(abs32i(int32(b)))
	q := uint32(0x7fffffff)
	if bu != 0 {
		q = uint32((au<<16 + bu>>1) / bu)
	}
	if (a < 0) != (b < 0) {
		return fixed(-int32(q))
	}
	return fixed(int32(q))
}

// mulDiv is a*b/c, rounded, computed in 64 bits.
func (a fixed) mulDiv(b, c fixed) fixed {
	neg := false
	su, au, bu := uint64(int64(a)), uint64(int64(b)), uint64(int64(c))
	if a < 0 {
		su, neg = -su, !neg
	}
	if b < 0 {
		au, neg = -au, !neg
	}
	if c < 0 {
		bu, neg = -bu, !neg
	}
	r := uint64(0x7fffffff)
	if bu > 0 {
		r = (su*au + bu>>1) / bu
	}
	if neg {
		return fixed(-int32(r))
	}
	return fixed(int32(r))
}

func (a fixed) round() fixed { return (a + 0x8000) &^ 0xffff }
func (a fixed) floor() fixed { return a &^ 0xffff }
func (a fixed) fract() fixed { return a - a.floor() }

func (a fixed) abs() fixed {
	if a < 0 {
		return -a
	}
	return a
}

// to26Dot6 is Fixed::to_f26dot6, rounding.
func (a fixed) to26Dot6() int32 { return (int32(a) + 0x200) >> 10 }

// toInt is Fixed::to_i32, rounding.
func (a fixed) toInt() int32 { return int32(a+0x8000) >> 16 }

func (a fixed) f32() float32 { return float32(int32(a)) * (1.0 / 65536) }

// abs32i is |v| as an unsigned number, so that MinInt32 has one.
func abs32i(v int32) uint32 {
	if v < 0 {
		return uint32(-int64(v))
	}
	return uint32(v)
}

// fxMatrix is a font matrix: xx, yx, xy, yy, dx, dy.
type fxMatrix [6]fixed

var fxIdentity = fxMatrix{fxOne, 0, 0, fxOne, 0, 0}

func (m *fxMatrix) apply(x, y fixed) (fixed, fixed) {
	return m[0].mul(x) + m[2].mul(y) + m[4], m[1].mul(x) + m[3].mul(y) + m[5]
}

// scaledMatrix matches read-fonts' ScaledFontMatrix: a matrix and the units per
// em it is relative to.
type scaledMatrix struct {
	m     fxMatrix
	scale int32
}

func (s scaledMatrix) normalize() scaledMatrix {
	m := s.m
	upem := s.scale
	factor := m[3].abs()
	if m[3] == 0 {
		factor = m[1].abs()
	}
	if factor != fxOne {
		upem = int32(fixed(upem).div(factor))
		for i := range m {
			m[i] = m[i].div(factor)
		}
	}
	m[4], m[5] = m[4]>>16, m[5]>>16
	return scaledMatrix{m, upem}
}

func combineScaled(a, b *fxMatrix, scale int32) fxMatrix {
	v := fxInt(scale)
	return fxMatrix{
		a[0].mulDiv(b[0], v) + a[2].mulDiv(b[1], v),
		a[1].mulDiv(b[0], v) + a[3].mulDiv(b[1], v),
		a[0].mulDiv(b[2], v) + a[2].mulDiv(b[3], v),
		a[1].mulDiv(b[2], v) + a[3].mulDiv(b[3], v),
		b[4].mulDiv(a[0], v) + b[5].mulDiv(a[2], v),
		b[4].mulDiv(a[1], v) + b[5].mulDiv(a[3], v),
	}
}

func degenerate(m *fxMatrix) bool {
	xx, yx, xy, yy := int64(m[0]), int64(m[1]), int64(m[2]), int64(m[3])
	a := func(v int64) int64 {
		if v < 0 {
			return -v
		}
		return v
	}
	val := a(xx) | a(yx) | a(xy) | a(yy)
	if val == 0 || val > 0x7fffffff {
		return true
	}
	msb := 31
	for msb > 0 && val>>msb == 0 {
		msb--
	}
	if shift := msb - 12; shift > 0 {
		xx >>= shift
		xy >>= shift
		yx >>= shift
		yy >>= shift
	}
	return 32*a(xx*yy-xy*yx) <= xx*xx+xy*xy+yx*yx+yy*yy
}

var powTens = [10]int32{1, 10, 100, 1000, 10000, 100000, 1000000, 10000000, 100000000, 1000000000}

const (
	bcdNumberLimit  = 0xccccccc
	bcdIntegerLimit = 0x7fff
)

// bcd is a real number of a DICT, kept in parts as read-fonts keeps it.
type bcd struct {
	err                            bool
	errV                           fixed
	number, sign, exponent, expAdd int32
	integerLen, fractionLen        int32
}

// parseBCD reads the nibbles of a real number after its 30 prefix.
func parseBCD(d []byte, p *int) (bcd, bool) {
	const (
		phInt = iota
		phFrac
		phExp
	)
	phase := phInt
	sign, expSign := int32(1), int32(1)
	var number, exponent, expAdd, intLen, fracLen int32
	for {
		if *p >= len(d) {
			return bcd{}, false
		}
		b := d[*p]
		*p++
		for _, nib := range [2]byte{b >> 4, b & 15} {
			switch phase {
			case phInt:
				switch {
				case nib <= 9:
					if number >= bcdNumberLimit {
						expAdd++
					} else if nib != 0 || number != 0 {
						number = number*10 + int32(nib)
						intLen++
					}
				case nib == 0xe:
					sign = -1
				case nib == 0xa:
					phase = phFrac
				case nib == 0xb:
					phase = phExp
				case nib == 0xc:
					phase, expSign = phExp, -1
				default:
					goto done
				}
			case phFrac:
				switch {
				case nib <= 9:
					if nib == 0 && number == 0 {
						expAdd--
					} else if number < bcdNumberLimit && fracLen < 9 {
						number = number*10 + int32(nib)
						fracLen++
					}
				case nib == 0xb:
					phase = phExp
				case nib == 0xc:
					phase, expSign = phExp, -1
				default:
					goto done
				}
			default:
				if nib > 9 {
					goto done
				}
				if exponent > 1000 {
					if expSign == -1 {
						return bcd{err: true}, true
					}
					return bcd{err: true, errV: fxMax}, true
				}
				exponent = exponent*10 + int32(nib)
			}
		}
	}
done:
	return bcd{number: number, sign: sign, exponent: exponent * expSign, expAdd: expAdd, integerLen: intLen, fractionLen: fracLen}, true
}

func (c *bcd) value(by1000 bool) fixed {
	if c.err {
		return c.errV
	}
	number := c.number
	if number == 0 {
		return 0
	}
	exponent, intLen, fracLen := c.exponent, c.integerLen, c.fractionLen
	if by1000 {
		exponent += 3 + c.expAdd
	} else {
		exponent += c.expAdd
	}
	intLen += exponent
	fracLen -= exponent
	if intLen > 5 {
		return fxMax
	}
	if intLen < -5 {
		return 0
	}
	if intLen < 0 {
		number /= powTens[-intLen]
		fracLen += intLen
	}
	if fracLen == 10 {
		number /= 10
		fracLen--
	}
	var r int32
	if fracLen > 0 {
		b := powTens[fracLen]
		if number/b <= bcdIntegerLimit {
			r = int32(fixed(number).div(fixed(b)))
		}
	} else {
		number *= powTens[-fracLen]
		if number > bcdIntegerLimit {
			return fxMax
		}
		r = number << 16
	}
	if by1000 {
		r = int32(fixed(r).div(fxInt(1000)))
	}
	return fixed(r * c.sign)
}

func (c *bcd) dynamic() (fixed, int32) {
	if c.err {
		return c.errV, 0
	}
	number := c.number
	if number == 0 {
		return 0, 0
	}
	exponent := c.exponent + c.expAdd
	fracLen := c.fractionLen + c.integerLen
	exponent += c.integerLen
	var r fixed
	var scaling int32
	switch {
	case fracLen <= 5:
		if number > bcdIntegerLimit {
			r = fixed(number).div(10)
			scaling = exponent - fracLen + 1
		} else {
			if exponent > 0 {
				nf := min(exponent, 5)
				if shift := nf - fracLen; shift > 0 {
					exponent -= nf
					number *= powTens[shift]
					if number > bcdIntegerLimit {
						number /= 10
						exponent++
					}
				} else {
					exponent -= fracLen
				}
			} else {
				exponent -= fracLen
			}
			r = fixed(number << 16)
			scaling = exponent
		}
	case number/powTens[fracLen-5] > bcdIntegerLimit:
		r = fixed(number).div(fixed(powTens[fracLen-4]))
		scaling = exponent - 4
	default:
		r = fixed(number).div(fixed(powTens[fracLen-5]))
		scaling = exponent - 5
	}
	return fixed(int32(r) * c.sign), scaling
}

// parseCFFInt reads an integer operand starting with byte b0.
func parseCFFInt(d []byte, p *int, b0 byte) (int32, bool) {
	switch {
	case b0 >= 32 && b0 <= 246:
		return int32(b0) - 139, true
	case b0 >= 247 && b0 <= 250:
		if *p >= len(d) {
			return 0, false
		}
		v := (int32(b0)-247)*256 + int32(d[*p]) + 108
		*p++
		return v, true
	case b0 >= 251 && b0 <= 254:
		if *p >= len(d) {
			return 0, false
		}
		v := -(int32(b0)-251)*256 - int32(d[*p]) - 108
		*p++
		return v, true
	case b0 == 28:
		if *p+2 > len(d) {
			return 0, false
		}
		v := int32(int16(be.Uint16(d[*p:])))
		*p += 2
		return v, true
	case b0 == 29:
		if *p+4 > len(d) {
			return 0, false
		}
		v := int32(be.Uint32(d[*p:]))
		*p += 4
		return v, true
	}
	return 0, false
}

// parseFixedDynamic matches read-fonts' parse_fixed_dynamic, for font matrices.
func parseFixedDynamic(d []byte, p *int) (fixed, int32, bool) {
	if *p >= len(d) {
		return 0, 0, false
	}
	b0 := d[*p]
	*p++
	switch {
	case b0 == 30:
		c, ok := parseBCD(d, p)
		if !ok {
			return 0, 0, false
		}
		v, s := c.dynamic()
		return v, s, true
	case b0 == 28 || b0 == 29 || b0 >= 32 && b0 <= 254:
		num, ok := parseCFFInt(d, p, b0)
		if !ok {
			return 0, 0, false
		}
		if num <= bcdIntegerLimit {
			return fixed(num << 16), 0, true
		}
		intLen := 10
		for i := 5; i < len(powTens); i++ {
			if num < powTens[i] {
				intLen = i
				break
			}
		}
		scaling := intLen - 5
		if num-powTens[intLen-5] > bcdIntegerLimit {
			scaling = intLen - 4
		}
		return fixed(num).div(fixed(powTens[scaling])), int32(scaling), true
	}
	return 0, 0, false
}

func parseScaledMatrix(d []byte, p int) (scaledMatrix, bool) {
	var vals fxMatrix
	var scal [6]int32
	maxS, minS := int32(math.MinInt32), int32(math.MaxInt32)
	for i := range vals {
		v, s, ok := parseFixedDynamic(d, &p)
		if !ok {
			return scaledMatrix{}, false
		}
		if v != 0 {
			maxS, minS = max(maxS, s), min(minS, s)
		}
		vals[i], scal[i] = v, s
	}
	if maxS < -9 || maxS > 0 || maxS-minS < 0 || maxS-minS > 9 {
		return scaledMatrix{}, false
	}
	for i, v := range vals {
		if v == 0 {
			continue
		}
		div := powTens[maxS-scal[i]]
		half := div >> 1
		switch {
		case v < 0 && math.MinInt32+half < int32(v):
			vals[i] = fixed((int32(v) - half) / div)
		case v < 0:
			vals[i] = fixed(math.MinInt32 / div)
		case math.MaxInt32-half > int32(v):
			vals[i] = fixed((int32(v) + half) / div)
		default:
			vals[i] = fixed(math.MaxInt32 / div)
		}
	}
	if degenerate(&vals) {
		return scaledMatrix{}, false
	}
	return scaledMatrix{vals, powTens[-maxS]}, true
}
