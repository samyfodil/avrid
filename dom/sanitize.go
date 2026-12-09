package dom

import (
	"bytes"
	"math"
	"strconv"
	"unsafe"
)

// sanitize is HTML's value sanitization algorithm of input type t for
// value v of input n, as Chrome runs it. It returns v itself when it
// keeps it, else bytes valid until its next call.
func (d *Document) sanitize(n Ref, t InputType, v []byte) []byte {
	switch t {
	case InputText, InputSearch, InputTel, InputPassword:
		return stripNewlines(v)
	case InputURL:
		return trimSpace(stripNewlines(v))
	case InputEmail:
		v = stripNewlines(v)
		if _, ok := d.Attr(n, "multiple"); !ok {
			return trimSpace(v)
		}
		parts := bytes.Split(v, []byte{','})
		for i := range parts {
			parts[i] = trimSpace(parts[i])
		}
		if j := bytes.Join(parts, []byte{','}); !bytes.Equal(j, v) {
			return j
		}
		return v
	case InputNumber:
		if _, ok := parseFloat(v); ok {
			return v
		}
		return nil
	case InputRange:
		return d.sanitizeRange(n, v)
	case InputColor:
		if len(v) == 7 && v[0] == '#' && isHex(v[1:]) {
			if l := bytes.ToLower(v); !bytes.Equal(l, v) {
				return l
			}
			return v
		}
		return append(d.san[:0], "#000000"...)
	case InputDate:
		if _, _, _, rest, ok := parseDate(v); ok && len(rest) == 0 {
			return v
		}
		return nil
	case InputMonth:
		if _, _, rest, ok := parseMonth(v); ok && len(rest) == 0 {
			return v
		}
		return nil
	case InputWeek:
		if validWeek(v) {
			return v
		}
		return nil
	case InputTime:
		if _, _, _, _, rest, ok := parseTime(v); ok && len(rest) == 0 {
			return v
		}
		return nil
	case InputDatetimeLocal:
		return d.normalizeDatetime(v)
	}
	return v
}

func stripNewlines(v []byte) []byte {
	if bytes.IndexAny(v, "\r\n") < 0 {
		return v
	}
	out := make([]byte, 0, len(v))
	for _, c := range v {
		if c != '\r' && c != '\n' {
			out = append(out, c)
		}
	}
	return out
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func trimSpace(v []byte) []byte {
	for len(v) > 0 && isSpace(v[0]) {
		v = v[1:]
	}
	for len(v) > 0 && isSpace(v[len(v)-1]) {
		v = v[:len(v)-1]
	}
	return v
}

func isHex(v []byte) bool {
	for _, c := range v {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

func digits(v []byte) int {
	k := 0
	for k < len(v) && '0' <= v[k] && v[k] <= '9' {
		k++
	}
	return k
}

// parseFloat parses v if it is a valid floating-point number, as HTML
// has them, of a finite value.
func parseFloat(v []byte) (float64, bool) {
	s := v
	if len(s) > 0 && s[0] == '-' {
		s = s[1:]
	}
	k := digits(s)
	s = s[k:]
	if len(s) > 0 && s[0] == '.' {
		f := digits(s[1:])
		if f == 0 {
			return 0, false
		}
		k += f
		s = s[1+f:]
	}
	if k == 0 {
		return 0, false
	}
	if len(s) > 0 && (s[0] == 'e' || s[0] == 'E') {
		s = s[1:]
		if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
			s = s[1:]
		}
		e := digits(s)
		if e == 0 {
			return 0, false
		}
		s = s[e:]
	}
	if len(s) != 0 {
		return 0, false
	}
	f, err := strconv.ParseFloat(unsafe.String(unsafe.SliceData(v), len(v)), 64)
	if err != nil || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// sanitizeRange is a range input's value as Blink's RangeInputType
// sanitizes it: a number, the middle of its range if v is none, clamped by
// its step range.
func (d *Document) sanitizeRange(n Ref, v []byte) []byte {
	r, _ := d.StepRangeOf(n, true)
	x := parseNumber(v)
	if !x.IsFinite() {
		x = r.Default()
	}
	s := r.Clamp(x).Serialize(d.san[:0])
	if bytes.Equal(s, v) {
		return v
	}
	return s
}

func atoi(v []byte) int {
	n := 0
	for _, c := range v {
		n = n*10 + int(c-'0')
		if n > 1<<40 {
			return 1 << 40
		}
	}
	return n
}

// parseMonth parses a valid month string at the start of v: four or more
// digits of a year above 0, a hyphen, two of a month.
func parseMonth(v []byte) (y, m int, rest []byte, ok bool) {
	k := digits(v)
	if k < 4 || len(v) < k+3 || v[k] != '-' || digits(v[k+1:]) < 2 {
		return 0, 0, nil, false
	}
	y, m = atoi(v[:k]), atoi(v[k+1:k+3])
	if y == 0 || m < 1 || m > 12 {
		return 0, 0, nil, false
	}
	return y, m, v[k+3:], true
}

func leap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func monthDays(y, m int) int {
	switch m {
	case 2:
		if leap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// parseDate parses a valid date string at the start of v.
func parseDate(v []byte) (y, m, day int, rest []byte, ok bool) {
	y, m, rest, ok = parseMonth(v)
	if !ok || len(rest) < 3 || rest[0] != '-' || digits(rest[1:]) < 2 {
		return 0, 0, 0, nil, false
	}
	day = atoi(rest[1:3])
	if day < 1 || day > monthDays(y, m) {
		return 0, 0, 0, nil, false
	}
	return y, m, day, rest[3:], true
}

// validWeek reports whether v is a valid week string: a year, "-W" and
// two digits of a week the year has.
func validWeek(v []byte) bool {
	k := digits(v)
	if k < 4 || len(v) != k+4 || v[k] != '-' || v[k+1] != 'W' || digits(v[k+2:]) != 2 {
		return false
	}
	y, w := atoi(v[:k]), atoi(v[k+2:])
	if y == 0 || w < 1 {
		return false
	}
	weeks := 52
	if jan1 := weekday(y, 1, 1); jan1 == 4 || jan1 == 3 && leap(y) {
		weeks = 53
	}
	return w <= weeks
}

// weekday is the day of the week of the date, 0 for Sunday.
func weekday(y, m, d int) int {
	if m < 3 {
		m += 12
		y--
	}
	return (d + 13*(m+1)/5 + y + y/4 - y/100 + y/400 + 6) % 7
}

// parseTime parses a valid time string at the start of v: hours and
// minutes, and seconds with up to three digits of a fraction.
func parseTime(v []byte) (h, m, s, ms int, rest []byte, ok bool) {
	if len(v) < 5 || digits(v) != 2 || v[2] != ':' || digits(v[3:]) != 2 {
		return 0, 0, 0, 0, nil, false
	}
	h, m, rest = atoi(v[:2]), atoi(v[3:5]), v[5:]
	if h > 23 || m > 59 {
		return 0, 0, 0, 0, nil, false
	}
	if len(rest) > 0 && rest[0] == ':' {
		if digits(rest[1:]) != 2 {
			return 0, 0, 0, 0, nil, false
		}
		if s = atoi(rest[1:3]); s > 59 {
			return 0, 0, 0, 0, nil, false
		}
		rest = rest[3:]
		if len(rest) > 0 && rest[0] == '.' {
			f := digits(rest[1:])
			if f < 1 || f > 3 {
				return 0, 0, 0, 0, nil, false
			}
			ms = atoi(rest[1 : 1+f])
			for range 3 - f {
				ms *= 10
			}
			rest = rest[1+f:]
		}
	}
	return h, m, s, ms, rest, true
}

// normalizeDatetime is v as a valid normalized local date and time
// string if it is a valid local date and time string, else nil.
func (d *Document) normalizeDatetime(v []byte) []byte {
	_, _, _, rest, ok := parseDate(v)
	if !ok || len(rest) < 1 || rest[0] != 'T' && rest[0] != ' ' {
		return nil
	}
	date := v[:len(v)-len(rest)]
	h, m, s, ms, end, ok := parseTime(rest[1:])
	if !ok || len(end) != 0 {
		return nil
	}
	out := append(d.san[:0], date...)
	out = append(out, 'T', byte('0'+h/10), byte('0'+h%10), ':', byte('0'+m/10), byte('0'+m%10))
	if s != 0 || ms != 0 {
		out = append(out, ':', byte('0'+s/10), byte('0'+s%10))
		if ms != 0 {
			out = append(out, '.', byte('0'+ms/100), byte('0'+ms/10%10), byte('0'+ms%10))
			out = bytes.TrimRight(out, "0")
		}
	}
	if bytes.Equal(out, v) {
		return v
	}
	return out
}
