package style

import (
	"math"

	"github.com/samyfodil/avrid/css"
)

// mathArgs reads a math function's comma-separated calculations into vs.
func (l *lengths) mathArgs(args *reader, depth int, vs []cval) (int, bool) {
	n := 0
	for {
		if n == len(vs) {
			return 0, false
		}
		v, ok := l.sum(args, depth+1)
		if !ok {
			return 0, false
		}
		vs[n] = v
		n++
		if args.done() {
			return n, true
		}
		if !args.comma() {
			return 0, false
		}
	}
}

// Rounding strategies of round(), and mod() and rem().
const (
	stepNearest = iota
	stepUp
	stepDown
	stepToZero
	stepMod
	stepRem
)

// moreMath evaluates round(), mod(), rem(), the trigonometric functions,
// pow(), sqrt(), hypot(), log() and exp(), of numbers, angles and lengths
// without percentages, as Blink folds them when it parses them, in
// double; of a relative color's channels, as it evaluates them when it
// uses the color, in float.
func (l *lengths) moreMath(name []byte, args *reader, depth int) (cval, bool) {
	var vs [8]cval
	step := -1
	switch {
	case equalFold(name, "round"):
		step = stepNearest
		if t := args.peek(); t != nil && t.Kind == css.Ident {
			for i, kw := range [...]string{"nearest", "up", "down", "to-zero"} {
				if args.keyword(kw) {
					step = i
					if !args.comma() {
						return cval{}, false
					}
					break
				}
			}
		}
	case equalFold(name, "mod"):
		step = stepMod
	case equalFold(name, "rem"):
		step = stepRem
	}
	n, ok := l.mathArgs(args, depth, vs[:])
	if !ok {
		return cval{}, false
	}
	// Lengths with percentages step, and make a vector, in layout.
	if v, ok := l.compileMore(name, step, vs[:n]); ok {
		return v, true
	}
	rel := false
	var x [8]float64
	for i, v := range vs[:n] {
		if x[i], ok = scalar(v); !ok {
			return cval{}, false
		}
		rel = rel || v.rel
	}
	// A late calculation's literals are floats, as are its other terms.
	if rel {
		for i := range x[:n] {
			x[i] = f32(x[i])
		}
	}
	round := func(v float64) float64 { return v }
	if rel {
		round = f32
	}
	out := func(typ uint8, v float64) (cval, bool) {
		if typ == typLength {
			return cval{px: v, typ: typLength, rel: rel}, true
		}
		return cval{num: v, typ: typ, rel: rel}, true
	}
	a := vs[0]
	same := func() bool {
		for _, v := range vs[1:n] {
			if v.typ != a.typ {
				return false
			}
		}
		return true
	}

	if step >= 0 {
		switch {
		case n == 1 && step <= stepToZero && a.typ == typNumber:
			x[1] = 1
		case n != 2 || !same():
			return cval{}, false
		}
		return out(a.typ, steppedValue(step, x[0], x[1], round))
	}
	switch {
	case equalFold(name, "sin"), equalFold(name, "cos"), equalFold(name, "tan"):
		if n != 1 || a.typ != typNumber && a.typ != typAngle {
			return cval{}, false
		}
		// Blink takes a late calculation's argument as degrees, even a
		// number.
		deg := x[0]
		if a.typ == typNumber && !rel {
			deg *= 180 / pi64
		}
		var v float64
		switch {
		case equalFold(name, "tan"):
			v = tanDegrees(deg, rel)
		case equalFold(name, "sin"):
			v, _ = SinCosDegrees(deg)
		default:
			_, v = SinCosDegrees(deg)
		}
		return out(typNumber, round(v))
	case equalFold(name, "asin"), equalFold(name, "acos"), equalFold(name, "atan"):
		if n != 1 || a.typ != typNumber {
			return cval{}, false
		}
		f := math.Atan
		switch {
		case equalFold(name, "asin"):
			f = math.Asin
		case equalFold(name, "acos"):
			f = math.Acos
		}
		return out(typAngle, radToDeg(round(f(x[0])), rel))
	case equalFold(name, "atan2"):
		if n != 2 || !same() {
			return cval{}, false
		}
		return out(typAngle, radToDeg(round(math.Atan2(x[0], x[1])), rel))
	case equalFold(name, "pow"):
		if n != 2 || a.typ != typNumber || vs[1].typ != typNumber {
			return cval{}, false
		}
		return out(typNumber, round(math.Pow(x[0], x[1])))
	case equalFold(name, "sqrt"), equalFold(name, "exp"):
		if n != 1 || a.typ != typNumber {
			return cval{}, false
		}
		if equalFold(name, "exp") {
			return out(typNumber, round(math.Exp(x[0])))
		}
		return out(typNumber, round(math.Sqrt(x[0])))
	case equalFold(name, "hypot"):
		if !same() {
			return cval{}, false
		}
		v := 0.0
		for _, xi := range x[:n] {
			v = round(math.Hypot(v, xi))
		}
		return out(a.typ, v)
	case equalFold(name, "log"):
		if n > 2 || !same() || a.typ != typNumber {
			return cval{}, false
		}
		if n == 1 {
			return out(typNumber, round(math.Log(x[0])))
		}
		return out(typNumber, round(round(math.Log2(x[0]))/round(math.Log2(x[1]))))
	}
	return cval{}, false
}

// compileMore is the program of a function of lengths, step's or hypot(),
// with a percentage in them, if l allows programs.
func (l *lengths) compileMore(name []byte, step int, vs []cval) (cval, bool) {
	pct := false
	for _, v := range vs {
		if v.typ != typLength {
			return cval{}, false
		}
		pct = pct || v.prog != nil || v.hasPct || v.pct != 0
	}
	switch {
	case !pct:
	case step >= 0 && len(vs) == 2:
		return l.compile(opStep|uint32(step)<<8, vs...)
	case equalFold(name, "hypot"):
		return l.compile(opHypot|uint32(len(vs))<<8, vs...)
	}
	return cval{}, false
}

// scalar is v's value in its canonical unit, if known without layout.
func scalar(v cval) (float64, bool) {
	switch {
	case v.prog != nil:
		return 0, false
	case v.typ == typLength:
		if v.hasPct || v.pct != 0 {
			return 0, false
		}
		return v.px, true
	}
	return v.num, true
}

// radToDeg is Blink's Rad2deg, in float if f32.
func radToDeg(r float64, f32 bool) float64 {
	if f32 {
		return float64(float32(r) * (float32(180) / float32(math.Pi)))
	}
	return r * (180 / pi64)
}

// tanDegrees is Blink's TanDegrees, in float if f32: exact at multiples
// of 45 degrees.
func tanDegrees(deg float64, f32 bool) float64 {
	if deg > -90000000 && deg < 90000000 {
		n45 := deg / 45
		if f32 {
			n45 = float64(float32(n45))
		}
		octant := int(n45)
		if float64(octant) == n45 {
			return [8]float64{0, 1, math.Inf(1), -1, 0, 1, math.Inf(-1), -1}[octant&7]
		}
	}
	if f32 {
		return math.Tan(float64(float32(deg) * (float32(math.Pi) / 180)))
	}
	return math.Tan(deg * (pi64 / 180))
}

// steppedValue is round() of a to a multiple of b by strategy op, or
// mod() or rem() of a by b, as Blink's EvaluateSteppedValueFunction
// works them out, its sums rounded by round.
func steppedValue(op int, a, b float64, round func(float64) float64) float64 {
	inf := math.IsInf
	if b == 0 || inf(a, 0) && inf(b, 0) {
		return math.NaN()
	}
	if op <= stepToZero && (math.Mod(a, b) == 0 || inf(a, 0) && !inf(b, 0)) {
		return a
	}
	if op >= stepMod && inf(a, 0) {
		return math.NaN()
	}

	// The multiples of b on either side of a.
	neg := a < 0
	x, y := math.Abs(a), math.Abs(b)
	c := -math.Mod(x, y)
	lower := round(x + c)
	if math.Abs(x) > math.Abs(c) {
		x, c = c, x
	}
	if math.Abs(x) > math.Abs(y) {
		x, y = y, x
	}
	if math.Abs(y) > math.Abs(c) {
		y, c = c, y
	}
	upper := round(round(x+y) + c)
	if neg {
		lower, upper = -upper, -lower
	}

	signZero := func(neg bool) float64 {
		if neg {
			return math.Copysign(0, -1)
		}
		return 0
	}
	switch op {
	case stepNearest:
		if !inf(a, 0) && inf(b, 0) {
			return signZero(math.Signbit(a))
		}
		if a < 0 {
			lower, upper = upper, lower
		}
		d, half := math.Abs(math.Mod(a, b)), math.Abs(b)/2
		if d < half || a < 0 && d == half {
			return lower
		}
		return upper
	case stepUp:
		if !inf(a, 0) && inf(b, 0) {
			switch {
			case a == 0:
				return a
			case math.Signbit(a):
				return signZero(true)
			}
			return math.Inf(1)
		}
		return upper
	case stepDown:
		if !inf(a, 0) && inf(b, 0) {
			switch {
			case a == 0:
				return a
			case math.Signbit(a):
				return math.Inf(-1)
			}
			return 0
		}
		return lower
	case stepToZero:
		if !inf(a, 0) && inf(b, 0) {
			return signZero(math.Signbit(a))
		}
		if math.Abs(upper) < math.Abs(lower) {
			return upper
		}
		return lower
	case stepMod:
		if inf(b, 0) && math.Signbit(a) != math.Signbit(b) {
			return math.NaN()
		}
		r := math.Mod(a, b)
		if math.Signbit(r) != math.Signbit(b) {
			if math.Abs(a) == math.Abs(b) {
				return -r
			}
			return round(r + b)
		}
		return r
	}
	return math.Mod(a, b)
}
