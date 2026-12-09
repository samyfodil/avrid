package style

// Number scans a number at the start of v: an optional sign, digits with
// an optional fraction, and an optional exponent. n is the bytes it took.
func Number(v []byte) (f float64, n int, ok bool) {
	i, neg := 0, false
	if i < len(v) && (v[i] == '-' || v[i] == '+') {
		neg = v[i] == '-'
		i++
	}
	digits := false
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		f = float64(f*10) + float64(v[i]-'0')
		i, digits = i+1, true
	}
	if i < len(v) && v[i] == '.' && i+1 < len(v) && v[i+1] >= '0' && v[i+1] <= '9' {
		i++
		for scale := 0.1; i < len(v) && v[i] >= '0' && v[i] <= '9'; scale /= 10 {
			f += float64(float64(v[i]-'0') * scale)
			i, digits = i+1, true
		}
	}
	if !digits {
		return 0, 0, false
	}
	if i < len(v) && (v[i] == 'e' || v[i] == 'E') {
		j, eneg, x := i+1, false, 0
		if j < len(v) && (v[j] == '-' || v[j] == '+') {
			eneg = v[j] == '-'
			j++
		}
		if j < len(v) && v[j] >= '0' && v[j] <= '9' {
			for j < len(v) && v[j] >= '0' && v[j] <= '9' {
				x = min(x*10+int(v[j]-'0'), 400)
				j++
			}
			for ; x > 0; x-- {
				if eneg {
					f /= 10
				} else {
					f *= 10
				}
			}
			i = j
		}
	}
	if neg {
		f = -f
	}
	return f, i, true
}

// svgLength parses a non-negative SVG length attribute: a number, in px or
// another absolute unit, or a percentage.
func svgLength(v []byte) (px float32, pct, ok bool) {
	v = trimSpace(v)
	f, n, ok := Number(v)
	if !ok || f < 0 {
		return 0, false, false
	}
	u := v[n:]
	scale := 1.0
	switch {
	case len(u) == 0, equalFold(u, "px"):
	case equalFold(u, "%"):
		pct = true
	case equalFold(u, "in"):
		scale = 96
	case equalFold(u, "cm"):
		scale = 96 / 2.54
	case equalFold(u, "mm"):
		scale = 96 / 25.4
	case equalFold(u, "pt"):
		scale = 4.0 / 3
	case equalFold(u, "pc"):
		scale = 16
	default:
		return 0, false, false
	}
	return float32(min(f*scale, 1e7)), pct, true
}

func trimSpace(v []byte) []byte {
	for len(v) > 0 && isSpaceByte(v[0]) {
		v = v[1:]
	}
	for len(v) > 0 && isSpaceByte(v[len(v)-1]) {
		v = v[:len(v)-1]
	}
	return v
}
