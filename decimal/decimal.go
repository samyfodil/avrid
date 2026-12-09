// Package decimal is decimal arithmetic as Blink's Decimal does it, in which
// HTML form controls step, clamp and write numbers: a sign, a coefficient
// of up to 18 digits and an exponent, kept as a number was written, so
// that 1e3 writes as 1e+3 and 1000 as 1000.
package decimal

import (
	"math"
	"math/bits"
	"strconv"
)

const (
	precision = 18
	maxCoef   = 999999999999999999
	expMax    = 1023
	expMin    = -1023
)

type class uint8

const (
	normal class = iota
	zero
	inf
	nan
)

// A Decimal is a number as Blink's Decimal keeps it.
type Decimal struct {
	coef  uint64
	exp   int16
	neg   bool
	class class
}

// NaN is the Decimal that is not a number.
var NaN = Decimal{class: nan}

func newDec(neg bool, exp int, coef uint64) Decimal {
	d := Decimal{neg: neg, class: normal}
	if coef == 0 {
		d.class = zero
	}
	if exp >= expMin && exp <= expMax {
		for coef > maxCoef {
			coef /= 10
			exp++
		}
	}
	if exp > expMax {
		return Decimal{neg: neg, class: inf}
	}
	if exp < expMin {
		return Decimal{neg: neg, class: zero}
	}
	d.coef, d.exp = coef, int16(exp)
	return d
}

// Int is i.
func Int(i int64) Decimal {
	if i < 0 {
		return newDec(true, 0, uint64(-i))
	}
	return newDec(false, 0, uint64(i))
}

// Float is f as Blink's FromDouble makes it, from its shortest
// ECMAScript string.
func Float(f float64) Decimal {
	switch {
	case math.IsNaN(f):
		return NaN
	case math.IsInf(f, 0):
		return Decimal{neg: f < 0, class: inf}
	}
	var buf [32]byte
	a := math.Abs(f)
	var s []byte
	if a == 0 || a >= 1e-7 && a < 1e21 {
		s = strconv.AppendFloat(buf[:0], f, 'f', -1, 64)
	} else {
		s = strconv.AppendFloat(buf[:0], f, 'e', -1, 64)
	}
	return Parse(s)
}

func countDigits(x uint64) int {
	n := 0
	for p := uint64(1); x >= p; p *= 10 {
		n++
		if p >= math.MaxUint64/10 {
			break
		}
	}
	return n
}

func scaleDown(x uint64, n int) uint64 {
	for ; n > 0 && x != 0; n-- {
		x /= 10
	}
	return x
}

func scaleUp(x uint64, n int) uint64 {
	for ; n > 0; n-- {
		x *= 10
	}
	return x
}

// Parse parses s as Blink's FromString does, NaN if it is no number.
func Parse(s []byte) Decimal {
	const (
		stDigit = iota
		stDot
		stDotDigit
		stE
		stEDigit
		stESign
		stSign
		stStart
		stZero
	)
	var (
		exp, digits, after, extra int
		expNeg, neg               bool
		acc                       uint64
		st                        = stStart
	)
	for _, ch := range s {
		isDigit := '0' <= ch && ch <= '9'
		switch st {
		case stDigit:
			switch {
			case isDigit:
				if digits < precision {
					digits++
					acc = acc*10 + uint64(ch-'0')
				} else {
					extra++
				}
			case ch == '.':
				st = stDot
			case ch == 'e' || ch == 'E':
				st = stE
			default:
				return NaN
			}
		case stDot, stDotDigit:
			switch {
			case isDigit:
				if digits < precision {
					digits++
					after++
					acc = acc*10 + uint64(ch-'0')
				}
				st = stDotDigit
			case ch == 'e' || ch == 'E':
				st = stE
			default:
				return NaN
			}
		case stE:
			switch {
			case ch == '+' || ch == '-':
				expNeg = ch == '-'
				st = stESign
			case isDigit:
				exp = int(ch - '0')
				st = stEDigit
			default:
				return NaN
			}
		case stEDigit:
			if !isDigit {
				return NaN
			}
			exp = exp*10 + int(ch-'0')
			if exp > expMax+precision {
				if acc != 0 {
					if expNeg {
						return Decimal{class: zero}
					}
					return Decimal{neg: neg, class: inf}
				}
				return Decimal{neg: neg, class: zero}
			}
		case stESign:
			if !isDigit {
				return NaN
			}
			exp = int(ch - '0')
			st = stEDigit
		case stSign, stStart:
			switch {
			case '1' <= ch && ch <= '9':
				acc, digits, st = uint64(ch-'0'), 1, stDigit
			case st == stStart && (ch == '-' || ch == '+'):
				neg, st = ch == '-', stSign
			case ch == '0':
				st = stZero
			case ch == '.':
				st = stDot
			default:
				return NaN
			}
		case stZero:
			switch {
			case ch == '0':
			case '1' <= ch && ch <= '9':
				acc, digits, st = uint64(ch-'0'), 1, stDigit
			case ch == '.':
				st = stDot
			case ch == 'e' || ch == 'E':
				st = stE
			default:
				return NaN
			}
		}
	}
	switch st {
	case stZero:
		return Decimal{neg: neg, class: zero}
	case stDigit, stEDigit, stDotDigit:
	default:
		return NaN
	}
	if expNeg {
		exp = -exp
	}
	e := exp - after + extra
	if e < expMin {
		return Decimal{class: zero}
	}
	if over := e - expMax + 1; over > 0 {
		if over+digits-after > precision {
			return Decimal{neg: neg, class: inf}
		}
		acc = scaleUp(acc, over)
		e -= over
	}
	return newDec(neg, e, acc)
}

// IsFinite reports whether d is a number, neither infinite nor NaN.
func (d Decimal) IsFinite() bool { return d.class == normal || d.class == zero }

// IsZero reports whether d is zero.
func (d Decimal) IsZero() bool { return d.class == zero }

// IsNaN reports whether d is NaN.
func (d Decimal) IsNaN() bool { return d.class == nan }

// Neg is -d.
func (d Decimal) Neg() Decimal {
	if d.class != nan {
		d.neg = !d.neg
	}
	return d
}

// Abs is |d|.
func (d Decimal) Abs() Decimal {
	d.neg = false
	return d
}

func align(a, b Decimal) (ac, bc uint64, exp int) {
	ae, be := int(a.exp), int(b.exp)
	exp = min(ae, be)
	ac, bc = a.coef, b.coef
	switch {
	case ae > be:
		if n := countDigits(ac); n != 0 {
			shift := ae - be
			if over := n + shift - precision; over <= 0 {
				ac = scaleUp(ac, shift)
			} else {
				ac = scaleUp(ac, shift-over)
				bc = scaleDown(bc, over)
				exp += over
			}
		}
	case ae < be:
		if n := countDigits(bc); n != 0 {
			shift := be - ae
			if over := n + shift - precision; over <= 0 {
				bc = scaleUp(bc, shift)
			} else {
				bc = scaleUp(bc, shift-over)
				ac = scaleDown(ac, over)
				exp += over
			}
		}
	}
	return ac, bc, exp
}

func special(a, b Decimal) (Decimal, bool) {
	if a.class == nan || b.class == nan {
		return NaN, true
	}
	if a.class == inf || b.class == inf {
		return NaN, true
	}
	return Decimal{}, false
}

// Add is a+b.
func (a Decimal) Add(b Decimal) Decimal {
	if r, ok := special(a, b); ok {
		return r
	}
	ac, bc, exp := align(a, b)
	var r uint64
	if a.neg == b.neg {
		r = ac + bc
	} else {
		r = ac - bc
	}
	if a.neg && !b.neg && r == 0 {
		return newDec(false, exp, 0)
	}
	if int64(r) >= 0 {
		return newDec(a.neg, exp, r)
	}
	return newDec(!a.neg, exp, uint64(-int64(r)))
}

// Sub is a-b.
func (a Decimal) Sub(b Decimal) Decimal {
	if r, ok := special(a, b); ok {
		return r
	}
	ac, bc, exp := align(a, b)
	var r uint64
	if a.neg == b.neg {
		r = ac - bc
	} else {
		r = ac + bc
	}
	if a.neg && b.neg && r == 0 {
		return newDec(false, exp, 0)
	}
	if int64(r) >= 0 {
		return newDec(a.neg, exp, r)
	}
	return newDec(!a.neg, exp, uint64(-int64(r)))
}

// Mul is a×b.
func (a Decimal) Mul(b Decimal) Decimal {
	if r, ok := special(a, b); ok {
		return r
	}
	exp := int(a.exp) + int(b.exp)
	hi, lo := bits.Mul64(a.coef, b.coef)
	for hi != 0 {
		hi, lo = div128by10(hi, lo)
		exp++
	}
	return newDec(a.neg != b.neg, exp, lo)
}

func div128by10(hi, lo uint64) (uint64, uint64) {
	qh := hi / 10
	ql, _ := bits.Div64(hi%10, lo, 10)
	return qh, ql
}

// Div is a/b, to 18 digits.
func (a Decimal) Div(b Decimal) Decimal {
	if r, ok := special(a, b); ok {
		return r
	}
	neg := a.neg != b.neg
	if b.class == zero {
		if a.class == zero {
			return NaN
		}
		return Decimal{neg: neg, class: inf}
	}
	exp := int(a.exp) - int(b.exp)
	if a.class == zero {
		return newDec(neg, exp, 0)
	}
	rem, div := a.coef, b.coef
	var r uint64
	for {
		for rem < div && r < maxCoef/10 {
			rem *= 10
			r *= 10
			exp--
		}
		if rem < div {
			break
		}
		q := rem / div
		if r > maxCoef-q {
			break
		}
		r += q
		rem %= div
		if rem == 0 {
			break
		}
	}
	if rem > div/2 {
		r++
	}
	return newDec(neg, exp, r)
}

// Round is d rounded to an integer, halves away from zero.
func (d Decimal) Round() Decimal {
	if !d.IsFinite() || d.exp >= 0 {
		return d
	}
	r := d.coef
	drop := -int(d.exp)
	if countDigits(r) < drop {
		return Decimal{class: zero}
	}
	r = scaleDown(r, drop-1)
	if r%10 >= 5 {
		r += 10
	}
	return newDec(d.neg, 0, r/10)
}

func multipleOfTen(c uint64, n int) bool { return c == 0 || c%scaleUp(1, n) == 0 }

// Floor is the greatest integer not above d.
func (d Decimal) Floor() Decimal {
	if !d.IsFinite() || d.exp >= 0 {
		return d
	}
	drop := -int(d.exp)
	if countDigits(d.coef) < drop {
		if d.neg {
			return Int(-1)
		}
		return Decimal{class: zero}
	}
	r := scaleDown(d.coef, drop)
	if d.neg && !multipleOfTen(d.coef, drop) {
		r++
	}
	return newDec(d.neg, 0, r)
}

// Ceil is the least integer not below d.
func (d Decimal) Ceil() Decimal {
	if !d.IsFinite() || d.exp >= 0 {
		return d
	}
	drop := -int(d.exp)
	if countDigits(d.coef) <= drop {
		if d.neg {
			return Decimal{class: zero}
		}
		return Int(1)
	}
	r := scaleDown(d.coef, drop)
	if !d.neg && !multipleOfTen(d.coef, drop) {
		r++
	}
	return newDec(d.neg, 0, r)
}

// Rem is a's remainder by b, as Blink's Remainder.
func (a Decimal) Rem(b Decimal) Decimal {
	q := a.Div(b)
	if !q.IsFinite() {
		return q
	}
	if q.neg {
		q = q.Ceil()
	} else {
		q = q.Floor()
	}
	return a.Sub(q.Mul(b))
}

// Cmp is -1, 0 or +1 as a is below, equal to or above b, and 2 if either
// is NaN.
func (a Decimal) Cmp(b Decimal) int {
	if a.class == nan || b.class == nan {
		return 2
	}
	if a.class == inf || b.class == inf {
		av, bv := a.infRank(), b.infRank()
		switch {
		case av < bv:
			return -1
		case av > bv:
			return 1
		}
		if a.class == inf {
			return 0
		}
	}
	r := a.Sub(b)
	switch {
	case r.class == inf:
		if r.neg {
			return -1
		}
		return 1
	case r.class == zero:
		return 0
	case r.neg:
		return -1
	}
	return 1
}

func (d Decimal) infRank() int {
	if d.class != inf {
		return 0
	}
	if d.neg {
		return -1
	}
	return 1
}

// Less, LessEq, Greater and Equal compare a and b, false if either is NaN.
func (a Decimal) Less(b Decimal) bool    { return a.Cmp(b) == -1 }
func (a Decimal) LessEq(b Decimal) bool  { c := a.Cmp(b); return c == -1 || c == 0 }
func (a Decimal) Greater(b Decimal) bool { return a.Cmp(b) == 1 }
func (a Decimal) Equal(b Decimal) bool   { return a.Cmp(b) == 0 }

// Max and Min are the greater and lesser of a and b.
func Max(a, b Decimal) Decimal {
	if a.Less(b) {
		return b
	}
	return a
}

func Min(a, b Decimal) Decimal {
	if b.Less(a) {
		return b
	}
	return a
}

// Float64 is d as a float64.
func (d Decimal) Float64() float64 {
	switch d.class {
	case nan:
		return math.NaN()
	case inf:
		if d.neg {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	var buf [40]byte
	f, _ := strconv.ParseFloat(string(d.Append(buf[:0])), 64)
	return f
}

// Int64 is d, an integer, as an int64.
func (d Decimal) Int64() int64 {
	if d.class != normal {
		return 0
	}
	c := int64(d.coef)
	for e := d.exp; e > 0; e-- {
		c *= 10
	}
	for e := d.exp; e < 0; e++ {
		c /= 10
	}
	if d.neg {
		return -c
	}
	return c
}

// String is d as Blink's ToString writes it.
func (d Decimal) String() string {
	var buf [40]byte
	return string(d.Append(buf[:0]))
}

// Append appends d as Blink's ToString writes it.
func (d Decimal) Append(b []byte) []byte {
	switch d.class {
	case inf:
		if d.neg {
			return append(b, "-Infinity"...)
		}
		return append(b, "Infinity"...)
	case nan:
		return append(b, "NaN"...)
	}
	if d.neg {
		b = append(b, '-')
	}
	exp := int(d.exp)
	c := d.coef
	if exp < 0 {
		const maxDigits = 15
		var last uint64
		for countDigits(c) > maxDigits {
			last = c % 10
			c /= 10
			exp++
		}
		if last >= 5 {
			c++
		}
		for exp < 0 && c != 0 && c%10 == 0 {
			c /= 10
			exp++
		}
	}
	var dbuf [24]byte
	digits := strconv.AppendUint(dbuf[:0], c, 10)
	n := len(digits)
	adj := exp + n - 1
	if exp <= 0 && adj >= -6 {
		if exp == 0 {
			return append(b, digits...)
		}
		if adj >= 0 {
			for i := range n {
				b = append(b, digits[i])
				if i == adj {
					b = append(b, '.')
				}
			}
			return b
		}
		b = append(b, '0', '.')
		for i := adj + 1; i < 0; i++ {
			b = append(b, '0')
		}
		return append(b, digits...)
	}
	b = append(b, digits[0])
	for n >= 2 && digits[n-1] == '0' {
		n--
	}
	if n >= 2 {
		b = append(b, '.')
		b = append(b, digits[1:n]...)
	}
	if adj != 0 {
		if adj < 0 {
			b = append(b, 'e')
		} else {
			b = append(b, 'e', '+')
		}
		b = strconv.AppendInt(b, int64(adj), 10)
	}
	return b
}

// Serialize is d as HTML writes the value of a number: "0" for zero, "-0"
// for negative zero, else as String.
func (d Decimal) Serialize(b []byte) []byte {
	if d.class == zero {
		if d.neg {
			return append(b, '-', '0')
		}
		return append(b, '0')
	}
	return d.Append(b)
}
