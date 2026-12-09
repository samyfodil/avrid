package cookies

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Chrome's limits: a cookie's name and value together, an attribute's
// value, which is ignored past it, and how long a cookie may last.
const (
	maxNameValue = 4096
	maxAttribute = 1024
	maxLifetime  = 400 * 24 * time.Hour
)

// parsed is a cookie line as Chrome's ParsedCookie takes it apart: its
// name and value, and its attributes, the last of each name counting.
type parsed struct {
	name, value                               string
	path, domain, expires, maxAge, sameSite   string
	priority                                  string
	hasPath, hasDomain, hasExpires, hasMaxAge bool
	secure, httpOnly, partitioned             bool
}

// controlChar reports whether c is a control character, which no part
// of a cookie may hold.
func controlChar(c byte) bool { return c < 0x20 || c == 0x7f }

func validName(s string) bool {
	for i := range len(s) {
		if controlChar(s[i]) || s[i] == ';' || s[i] == '=' {
			return false
		}
	}
	return true
}

func validValue(s string) bool {
	for i := range len(s) {
		if controlChar(s[i]) || s[i] == ';' {
			return false
		}
	}
	return true
}

func space(c byte) bool { return c == ' ' || c == '\t' }

func trimSpace(s string) string {
	i, j := 0, len(s)
	for i < j && space(s[i]) {
		i++
	}
	for j > i && space(s[j-1]) {
		j--
	}
	return s[i:j]
}

// parse takes line apart as Chrome does, or reports it malformed: cut
// short by a line break or NUL, holding a control character, with no
// name and no value, or a name and value too long together.
func parse(line string) (*parsed, bool) {
	if strings.ContainsAny(line, "\r\n\x00") || line == "" {
		return nil, false
	}
	p := &parsed{}
	for n, i := 0, 0; i < len(line); n++ {
		// The name runs to '=' or ';', the value to ';'.
		j := i
		for j < len(line) && space(line[j]) {
			j++
		}
		if j == len(line) && n > 0 {
			break
		}
		k := j
		for k < len(line) && line[k] != '=' && line[k] != ';' {
			k++
		}
		var name, value string
		if k < len(line) && line[k] == '=' {
			name = trimSpace(line[j:k])
			k++
		} else if n == 0 {
			// A first pair with no '=' is a value with no name.
			k = j
		} else {
			name = trimSpace(line[j:k])
		}
		v := k
		for v < len(line) && line[v] != ';' {
			v++
		}
		value = trimSpace(line[k:v])
		i = v + 1
		if !validName(name) || !validValue(value) {
			return nil, false
		}
		if n == 0 {
			if name == "" && value == "" || len(name)+len(value) > maxNameValue {
				return nil, false
			}
			p.name, p.value = name, value
			continue
		}
		if len(value) > maxAttribute {
			continue
		}
		switch strings.ToLower(name) {
		case "path":
			p.path, p.hasPath = value, true
		case "domain":
			if value != "" {
				p.domain, p.hasDomain = value, true
			}
		case "expires":
			p.expires, p.hasExpires = value, true
		case "max-age":
			p.maxAge, p.hasMaxAge = value, true
		case "secure":
			p.secure = true
		case "httponly":
			p.httpOnly = true
		case "samesite":
			p.sameSite = value
		case "priority":
			p.priority = value
		case "partitioned":
			p.partitioned = true
		}
	}
	return p, true
}

func (p *parsed) site() SameSite {
	switch strings.ToLower(p.sameSite) {
	case "none":
		return SameSiteNone
	case "lax":
		return SameSiteLax
	case "strict":
		return SameSiteStrict
	}
	return SameSiteUnspecified
}

func (p *parsed) prio() Priority {
	switch strings.ToLower(p.priority) {
	case "low":
		return PriorityLow
	case "high":
		return PriorityHigh
	}
	return PriorityMedium
}

// past is the expiry of a cookie that has expired already: Max-Age of
// zero or less.
var past = time.Unix(0, 0).UTC()

// expiry is when the cookie p describes expires, made at now by a
// response sent at server, or zero for a session cookie: Max-Age first,
// then Expires, moved by the gap between server's clock and ours, as
// Chrome reads them.
func (p *parsed) expiry(now, server time.Time) time.Time {
	if p.hasMaxAge {
		n, ok := atoi64(p.maxAge)
		switch {
		case ok && n <= 0, !ok && n == math.MinInt64:
			return past
		case ok && n > int64(maxLifetime/time.Second), !ok && n == math.MaxInt64:
			return now.Add(maxLifetime + time.Second)
		case ok:
			return now.Add(time.Duration(n) * time.Second)
		}
	}
	if p.hasExpires && p.expires != "" {
		if t, ok := parseDate(p.expires); ok {
			if !server.IsZero() {
				t = t.Add(now.Sub(server))
			}
			return t
		}
	}
	return time.Time{}
}

// atoi64 reads s as Chrome's StringToInt64 does: a sign, '+' or '-', and
// digits, and nothing more. A number too large gives the largest one
// of its sign, not ok.
func atoi64(s string) (int64, bool) {
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	var n int64
	for i := range len(s) {
		c := s[i]
		if c < '0' || c > '9' {
			return n, false
		}
		d := int64(c - '0')
		if neg {
			if n < (math.MinInt64+d)/10 {
				return math.MinInt64, false
			}
			n = n*10 - d
		} else {
			if n > (math.MaxInt64-d)/10 {
				return math.MaxInt64, false
			}
			n = n*10 + d
		}
	}
	return n, true
}

// dateDelims split a cookie's Expires into the fields Chrome looks for.
const dateDelims = "\t !\"#$%&'()*+,-./;<=>?@[\\]^_`{|}~"

var months = [...]string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// parseDate reads an Expires attribute as Chrome does: a month by the
// first three letters of a word, a time as h:m:s, a day of the month of
// up to two digits and a year of up to five, two-digit years from 1970
// to 2069, in any order and among anything else.
func parseDate(s string) (time.Time, bool) {
	var day, month, year, hour, min, sec int
	var gotDay, gotMonth, gotTime, gotYear bool
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(dateDelims, r) }) {
		switch {
		case tok[0] < '0' || tok[0] > '9':
			if gotMonth || len(tok) < 3 {
				continue
			}
			for i, m := range months {
				if strings.EqualFold(tok[:3], m) {
					month, gotMonth = i+1, true
					break
				}
			}
		case strings.Contains(tok, ":"):
			if gotTime {
				continue
			}
			if h, mi, se, ok := clock(tok); ok {
				hour, min, sec, gotTime = h, mi, se, true
			}
		case !gotDay && len(tok) <= 2:
			day, gotDay = leadingInt(tok), true
		case !gotYear && len(tok) <= 5:
			year, gotYear = leadingInt(tok), true
		}
	}
	if !gotDay || !gotMonth || !gotTime || !gotYear {
		return time.Time{}, false
	}
	switch {
	case year >= 70 && year <= 99:
		year += 1900
	case year >= 0 && year <= 69:
		year += 2000
	}
	if day < 1 || day > 31 || hour > 23 || min > 59 || sec > 60 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, min, sec, 0, time.UTC)
	if t.Day() != day || int(t.Month()) != month || t.Second() != sec {
		return time.Time{}, false
	}
	return t, true
}

// clock reads h:m:s as sscanf's "%2u:%2u:%2u" does.
func clock(s string) (h, m, sec int, ok bool) {
	var f [3]int
	for i := range f {
		if i > 0 {
			if s == "" || s[0] != ':' {
				return 0, 0, 0, false
			}
			s = s[1:]
		}
		n := 0
		for n < 2 && n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n == 0 {
			return 0, 0, 0, false
		}
		f[i], _ = strconv.Atoi(s[:n])
		s = s[n:]
	}
	return f[0], f[1], f[2], true
}

// leadingInt is the number s starts with, as atoi reads it.
func leadingInt(s string) int {
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}
