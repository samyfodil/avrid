package style

import (
	"math"
	"strconv"
)

// PathText is SVG path data v as Chrome prints a CSS path(): every
// segment absolute, with its command, and its numbers to six significant
// digits; not ok if v is not valid path data, which makes path() invalid.
func PathText(v []byte) (string, bool) {
	var out []byte
	if !pathData(v, &out) {
		return "", false
	}
	return string(out), true
}

// validPath reports whether v is valid path data.
func validPath(v []byte) bool { return pathData(v, nil) }

// pathData parses path data v, appending it absolute to *out unless out
// is nil, and reports whether it is valid: it starts with a move and has
// no error in it, not even at its end.
func pathData(v []byte, out *[]byte) bool {
	i := 0
	skip := func() {
		for i < len(v) && pathSpace(v[i]) {
			i++
		}
	}
	// sep skips the space and the one comma that may follow a number.
	sep := func() {
		skip()
		if i < len(v) && v[i] == ',' {
			i++
			skip()
		}
	}
	number := func() (float32, bool) {
		j := i
		if j < len(v) && (v[j] == '+' || v[j] == '-') {
			j++
		}
		d := j
		for j < len(v) && v[j] >= '0' && v[j] <= '9' {
			j++
		}
		digits := j > d
		if j < len(v) && v[j] == '.' {
			j++
			f := j
			for j < len(v) && v[j] >= '0' && v[j] <= '9' {
				j++
			}
			digits = digits || j > f
		}
		if !digits {
			return 0, false
		}
		if j < len(v) && (v[j] == 'e' || v[j] == 'E') {
			k := j + 1
			if k < len(v) && (v[k] == '+' || v[k] == '-') {
				k++
			}
			e := k
			for k < len(v) && v[k] >= '0' && v[k] <= '9' {
				k++
			}
			if k > e {
				j = k
			}
		}
		f, err := strconv.ParseFloat(string(v[i:j]), 32)
		if err != nil || math.IsInf(f, 0) {
			return 0, false
		}
		i = j
		sep()
		return float32(f), true
	}
	flag := func() (float32, bool) {
		if i >= len(v) || v[i] != '0' && v[i] != '1' {
			return 0, false
		}
		f := float32(v[i] - '0')
		i++
		sep()
		return f, true
	}
	var cur, start [2]float32
	var cmd byte
	skip()
	if i == len(v) {
		return false
	}
	for i < len(v) {
		c := v[i]
		switch c {
		case 'M', 'm', 'Z', 'z', 'L', 'l', 'H', 'h', 'V', 'v', 'C', 'c', 'S', 's', 'Q', 'q', 'T', 't', 'A', 'a':
			i++
			skip()
		default:
			// A number repeats the command before it, a move as a line.
			if cmd == 0 || cmd == 'Z' || cmd == 'z' || !(c >= '0' && c <= '9' || c == '.' || c == '-' || c == '+') {
				return false
			}
			c = cmd
			switch c {
			case 'M':
				c = 'L'
			case 'm':
				c = 'l'
			}
		}
		if cmd == 0 && c != 'M' && c != 'm' {
			return false
		}
		cmd = c
		rel := c >= 'a'
		up := c &^ 0x20
		var a [7]float32
		n := pathArgs(up)
		for k := range n {
			var ok bool
			if up == 'A' && (k == 3 || k == 4) {
				a[k], ok = flag()
			} else {
				a[k], ok = number()
			}
			if !ok {
				return false
			}
		}
		// Coordinates relative to the current point become absolute.
		switch up {
		case 'H':
			if rel {
				a[0] += cur[0]
			}
			cur[0] = a[0]
		case 'V':
			if rel {
				a[0] += cur[1]
			}
			cur[1] = a[0]
		case 'Z':
			cur = start
		case 'A':
			if rel {
				a[5], a[6] = a[5]+cur[0], a[6]+cur[1]
			}
			cur = [2]float32{a[5], a[6]}
		default:
			if rel {
				for k := 0; k < n; k += 2 {
					a[k], a[k+1] = a[k]+cur[0], a[k+1]+cur[1]
				}
			}
			cur = [2]float32{a[n-2], a[n-1]}
			if up == 'M' {
				start = cur
			}
		}
		if out != nil {
			if len(*out) > 0 {
				*out = append(*out, ' ')
			}
			*out = append(*out, up)
			for k := range n {
				*out = append(*out, ' ')
				*out = append(*out, pathNumber(a[k])...)
			}
		}
	}
	return true
}

// pathArgs is the number of arguments path command c takes.
func pathArgs(c byte) int {
	switch c {
	case 'M', 'L', 'T':
		return 2
	case 'H', 'V':
		return 1
	case 'C':
		return 6
	case 'S', 'Q':
		return 4
	case 'A':
		return 7
	}
	return 0
}

func pathSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// pathNumber is v as Blink's String::Number prints a float: six
// significant digits, without trailing zeros unless in exponent form.
func pathNumber(v float32) string {
	if v == 0 {
		return "0"
	}
	e := strconv.FormatFloat(float64(v), 'e', 5, 64)
	exp, _ := strconv.Atoi(e[len(e)-3:])
	if exp < -6 || exp >= 6 {
		m, x := e[:len(e)-4], e[len(e)-4:]
		sign, digits := x[1], x[2:]
		if digits[0] == '0' {
			digits = digits[1:]
		}
		return m + "e" + string(sign) + digits
	}
	s := strconv.FormatFloat(float64(v), 'f', max(5-exp, 0), 64)
	for len(s) > 1 && s[len(s)-1] == '0' && containsDot(s) {
		s = s[:len(s)-1]
	}
	if s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	return s
}

func containsDot(s string) bool {
	for i := range len(s) {
		if s[i] == '.' {
			return true
		}
	}
	return false
}
