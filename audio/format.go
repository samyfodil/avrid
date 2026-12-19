package audio

import (
	"math"
	"strconv"
	"strings"
)

// NumberString is WTF's String::Number(x, precision), which Chrome's
// messages print numbers with: ECMAScript's toPrecision, then without
// trailing zeros unless there is an exponent.
func NumberString(x float64, precision int) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Infinity"
	case math.IsInf(x, -1):
		return "-Infinity"
	case x == 0:
		return "0"
	}
	sign := ""
	if x < 0 {
		sign, x = "-", -x
	}
	s := strconv.FormatFloat(x, 'e', precision-1, 64)
	mant, exps, _ := strings.Cut(s, "e")
	e, _ := strconv.Atoi(exps)
	digits := strings.Replace(mant, ".", "", 1)
	if e < -6 || e >= precision {
		out := digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		if e >= 0 {
			return sign + out + "e+" + strconv.Itoa(e)
		}
		return sign + out + "e-" + strconv.Itoa(-e)
	}
	var out string
	if e >= 0 {
		out = digits[:e+1]
		if len(digits) > e+1 {
			out += "." + digits[e+1:]
		}
	} else {
		out = "0." + strings.Repeat("0", -e-1) + digits
	}
	if strings.Contains(out, ".") {
		out = strings.TrimRight(out, "0")
		out = strings.TrimSuffix(out, ".")
	}
	return sign + out
}

func itoa(n int) string { return strconv.Itoa(n) }
