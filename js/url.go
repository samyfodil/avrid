package js

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// webURL is a URL record of the URL Standard.
type webURL struct {
	scheme, user, pass string
	host               string
	hasHost            bool
	port               int
	path               []string
	opaque             bool
	query, frag        string
	hasQuery, hasFrag  bool
}

var specialPorts = map[string]int{"ftp": 21, "file": -1, "http": 80, "https": 443, "ws": 80, "wss": 443}

func special(s string) bool { _, ok := specialPorts[s]; return ok }

// The percent-encode sets.
func c0Control(c byte) bool { return c < 0x20 || c > 0x7e }
func fragmentSet(c byte) bool {
	return c0Control(c) || c == ' ' || c == '"' || c == '<' || c == '>' || c == '`'
}
func querySet(c byte) bool {
	return c0Control(c) || c == ' ' || c == '"' || c == '#' || c == '<' || c == '>'
}
func specialQuerySet(c byte) bool { return querySet(c) || c == '\'' }
func pathSet(c byte) bool {
	return querySet(c) || c == '?' || c == '^' || c == '`' || c == '{' || c == '}'
}
func userinfoSet(c byte) bool {
	return pathSet(c) || c == '/' || c == ':' || c == ';' || c == '=' || c == '@' || (c >= '[' && c <= ']') || c == '|'
}
func componentSet(c byte) bool {
	return userinfoSet(c) || (c >= '$' && c <= '&') || c == '+' || c == ','
}
func formSet(c byte) bool { return componentSet(c) || c == '!' || (c >= '\'' && c <= ')') || c == '~' }

const hexUpper = "0123456789ABCDEF"

// escape percent-encodes the bytes of s's UTF-8 in set.
func escape(b *strings.Builder, s string, set func(byte) bool) {
	for i := 0; i < len(s); i++ {
		if c := s[i]; set(c) {
			b.WriteByte('%')
			b.WriteByte(hexUpper[c>>4])
			b.WriteByte(hexUpper[c&15])
		} else {
			b.WriteByte(c)
		}
	}
}

func escaped(s string, set func(byte) bool) string {
	var b strings.Builder
	escape(&b, s, set)
	return b.String()
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// unescape is percent-decoding.
func unescape(s string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := unhex(s[i+1])
			lo, ok2 := unhex(s[i+2])
			if ok1 && ok2 {
				b = append(b, hi<<4|lo)
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

// clean is the input with invalid UTF-8 replaced, as a USVString is.
func clean(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "�")
}

func isAlpha(c rune) bool  { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c rune) bool  { return c >= '0' && c <= '9' }
func isHexDig(c rune) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func windowsLetter(s []rune, normalized bool) bool {
	return len(s) >= 2 && isAlpha(s[0]) && (s[1] == ':' || !normalized && s[1] == '|')
}

func startsWithWindowsLetter(s []rune) bool {
	if len(s) < 2 || !windowsLetter(s[:2], false) {
		return false
	}
	return len(s) == 2 || s[2] == '/' || s[2] == '\\' || s[2] == '?' || s[2] == '#'
}

func singleDot(s string) bool {
	return s == "." || strings.EqualFold(s, "%2e")
}

func doubleDot(s string) bool {
	switch strings.ToLower(s) {
	case "..", ".%2e", "%2e.", "%2e%2e":
		return true
	}
	return false
}

func (u *webURL) shorten() {
	if u.scheme == "file" && len(u.path) == 1 && windowsLetter([]rune(u.path[0]), true) {
		return
	}
	if len(u.path) > 0 {
		u.path = u.path[:len(u.path)-1]
	}
}

type urlState int

const (
	stNone urlState = iota
	stSchemeStart
	stScheme
	stNoScheme
	stSpecialRelativeOrAuthority
	stPathOrAuthority
	stRelative
	stRelativeSlash
	stSpecialAuthoritySlashes
	stSpecialAuthorityIgnoreSlashes
	stAuthority
	stHost
	stHostname
	stPort
	stFile
	stFileSlash
	stFileHost
	stPathStart
	stPath
	stOpaquePath
	stQuery
	stFragment
)

// parseURL is the basic URL parser: input against base, or, with a
// state override, into u.
func parseURL(input string, base *webURL, u *webURL, override urlState) (*webURL, bool) {
	input = clean(input)
	if u == nil {
		u = &webURL{port: -1}
		input = strings.TrimFunc(input, func(r rune) bool { return r <= 0x20 })
	}
	input = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, input)
	in := []rune(input)
	state := override
	if state == stNone {
		state = stSchemeStart
	}
	// buf is the spec's buffer; long holds the opaque path or fragment as
	// it grows, which a long data: URL makes too long to add to a rune at
	// a time.
	var buf, long strings.Builder
	atSign, insideBrackets, passwordToken := false, false, false
	const eof = rune(-1)
	for p := 0; p <= len(in); p++ {
		c := eof
		if p < len(in) {
			c = in[p]
		}
		rest := func(i int) []rune {
			if p+i <= len(in) {
				return in[p+i:]
			}
			return nil
		}
		switch state {
		case stSchemeStart:
			if isAlpha(c) {
				buf.WriteRune(c | 0x20)
				state = stScheme
			} else if override == stNone {
				state = stNoScheme
				p--
			} else {
				return u, false
			}
		case stScheme:
			if isAlpha(c) || isDigit(c) || c == '+' || c == '-' || c == '.' {
				if isAlpha(c) {
					c |= 0x20
				}
				buf.WriteRune(c)
			} else if c == ':' {
				s := buf.String()
				if override != stNone {
					if special(u.scheme) != special(s) {
						return u, true
					}
					if (u.user != "" || u.pass != "" || u.port >= 0) && s == "file" {
						return u, true
					}
					if u.scheme == "file" && u.hasHost && u.host == "" {
						return u, true
					}
				}
				u.scheme = s
				if override != stNone {
					if special(u.scheme) && u.port == specialPorts[u.scheme] {
						u.port = -1
					}
					return u, true
				}
				buf.Reset()
				switch {
				case u.scheme == "file":
					state = stFile
				case special(u.scheme) && base != nil && base.scheme == u.scheme:
					state = stSpecialRelativeOrAuthority
				case special(u.scheme):
					state = stSpecialAuthoritySlashes
				case len(rest(1)) > 0 && rest(1)[0] == '/':
					state = stPathOrAuthority
					p++
				default:
					u.path, u.opaque = []string{""}, true
					state = stOpaquePath
				}
			} else if override == stNone {
				buf.Reset()
				state = stNoScheme
				p = -1
			} else {
				return u, false
			}
		case stNoScheme:
			if base == nil || base.opaque && c != '#' {
				return nil, false
			}
			if base.opaque && c == '#' {
				u.scheme, u.path, u.opaque = base.scheme, append([]string(nil), base.path...), true
				u.query, u.hasQuery = base.query, base.hasQuery
				u.frag, u.hasFrag = "", true
				state = stFragment
			} else if base.scheme != "file" {
				state = stRelative
				p--
			} else {
				state = stFile
				p--
			}
		case stSpecialRelativeOrAuthority:
			if c == '/' && len(rest(1)) > 0 && rest(1)[0] == '/' {
				state = stSpecialAuthorityIgnoreSlashes
				p++
			} else {
				state = stRelative
				p--
			}
		case stPathOrAuthority:
			if c == '/' {
				state = stAuthority
			} else {
				state = stPath
				p--
			}
		case stRelative:
			u.scheme = base.scheme
			if c == '/' {
				state = stRelativeSlash
			} else if special(u.scheme) && c == '\\' {
				state = stRelativeSlash
			} else {
				u.user, u.pass, u.host, u.hasHost, u.port = base.user, base.pass, base.host, base.hasHost, base.port
				u.path = append([]string(nil), base.path...)
				u.query, u.hasQuery = base.query, base.hasQuery
				if c == '?' {
					u.query, u.hasQuery = "", true
					state = stQuery
				} else if c == '#' {
					u.frag, u.hasFrag = "", true
					state = stFragment
				} else if c != eof {
					u.query, u.hasQuery = "", false
					u.shorten()
					state = stPath
					p--
				}
			}
		case stRelativeSlash:
			if special(u.scheme) && (c == '/' || c == '\\') {
				state = stSpecialAuthorityIgnoreSlashes
			} else if c == '/' {
				state = stAuthority
			} else {
				u.user, u.pass, u.host, u.hasHost, u.port = base.user, base.pass, base.host, base.hasHost, base.port
				state = stPath
				p--
			}
		case stSpecialAuthoritySlashes:
			if c == '/' && len(rest(1)) > 0 && rest(1)[0] == '/' {
				state = stSpecialAuthorityIgnoreSlashes
				p++
			} else {
				state = stSpecialAuthorityIgnoreSlashes
				p--
			}
		case stSpecialAuthorityIgnoreSlashes:
			if c != '/' && c != '\\' {
				state = stAuthority
				p--
			}
		case stAuthority:
			if c == '@' {
				s := buf.String()
				if atSign {
					s = "%40" + s
				}
				atSign = true
				for _, r := range s {
					if r == ':' && !passwordToken {
						passwordToken = true
						continue
					}
					e := escaped(string(r), userinfoSet)
					if passwordToken {
						u.pass += e
					} else {
						u.user += e
					}
				}
				buf.Reset()
			} else if c == eof || c == '/' || c == '?' || c == '#' || special(u.scheme) && c == '\\' {
				if atSign && buf.Len() == 0 {
					return nil, false
				}
				p -= utf8.RuneCountInString(buf.String()) + 1
				buf.Reset()
				state = stHost
			} else {
				buf.WriteRune(c)
			}
		case stHost, stHostname:
			if override != stNone && u.scheme == "file" {
				p--
				state = stFileHost
			} else if c == ':' && !insideBrackets {
				if buf.Len() == 0 {
					return nil, false
				}
				if override == stHostname {
					return u, false
				}
				h, ok := parseHost(buf.String(), !special(u.scheme))
				if !ok {
					return nil, false
				}
				u.host, u.hasHost = h, true
				buf.Reset()
				state = stPort
			} else if c == eof || c == '/' || c == '?' || c == '#' || special(u.scheme) && c == '\\' {
				p--
				if special(u.scheme) && buf.Len() == 0 {
					return nil, false
				}
				if override != stNone && buf.Len() == 0 && (u.user != "" || u.pass != "" || u.port >= 0) {
					return u, false
				}
				h, ok := parseHost(buf.String(), !special(u.scheme))
				if !ok {
					return nil, false
				}
				u.host, u.hasHost = h, true
				buf.Reset()
				state = stPathStart
				if override != stNone {
					return u, true
				}
			} else {
				if c == '[' {
					insideBrackets = true
				}
				if c == ']' {
					insideBrackets = false
				}
				buf.WriteRune(c)
			}
		case stPort:
			if isDigit(c) {
				buf.WriteRune(c)
			} else if c == eof || c == '/' || c == '?' || c == '#' || special(u.scheme) && c == '\\' || override != stNone {
				if buf.Len() > 0 {
					n, err := strconv.Atoi(buf.String())
					if err != nil || n > 65535 {
						return nil, false
					}
					if n == specialPorts[u.scheme] && special(u.scheme) {
						u.port = -1
					} else {
						u.port = n
					}
					buf.Reset()
					if override != stNone {
						return u, true
					}
				}
				if override != stNone {
					return u, false
				}
				state = stPathStart
				p--
			} else {
				return nil, false
			}
		case stFile:
			u.scheme, u.host, u.hasHost = "file", "", true
			if c == '/' || c == '\\' {
				state = stFileSlash
			} else if base != nil && base.scheme == "file" {
				u.host, u.hasHost = base.host, base.hasHost
				u.path = append([]string(nil), base.path...)
				u.query, u.hasQuery = base.query, base.hasQuery
				if c == '?' {
					u.query, u.hasQuery = "", true
					state = stQuery
				} else if c == '#' {
					u.frag, u.hasFrag = "", true
					state = stFragment
				} else if c != eof {
					u.query, u.hasQuery = "", false
					if !startsWithWindowsLetter(in[p:]) {
						u.shorten()
					} else {
						u.path = nil
					}
					state = stPath
					p--
				}
			} else {
				state = stPath
				p--
			}
		case stFileSlash:
			if c == '/' || c == '\\' {
				state = stFileHost
			} else {
				if base != nil && base.scheme == "file" {
					u.host, u.hasHost = base.host, base.hasHost
					if !startsWithWindowsLetter(in[p:]) && len(base.path) > 0 && windowsLetter([]rune(base.path[0]), true) {
						u.path = append(u.path, base.path[0])
					}
				}
				state = stPath
				p--
			}
		case stFileHost:
			if c == eof || c == '/' || c == '\\' || c == '?' || c == '#' {
				p--
				s := buf.String()
				if override == stNone && windowsLetter([]rune(s), false) && len([]rune(s)) == 2 {
					state = stPath
				} else if s == "" {
					u.host, u.hasHost = "", true
					if override != stNone {
						return u, true
					}
					state = stPathStart
				} else {
					h, ok := parseHost(s, false)
					if !ok {
						return nil, false
					}
					if h == "localhost" {
						h = ""
					}
					u.host, u.hasHost = h, true
					if override != stNone {
						return u, true
					}
					buf.Reset()
					state = stPathStart
				}
			} else {
				buf.WriteRune(c)
			}
		case stPathStart:
			if special(u.scheme) {
				state = stPath
				if c != '/' && c != '\\' {
					p--
				}
			} else if override == stNone && c == '?' {
				u.query, u.hasQuery = "", true
				state = stQuery
			} else if override == stNone && c == '#' {
				u.frag, u.hasFrag = "", true
				state = stFragment
			} else if c != eof {
				state = stPath
				if c != '/' {
					p--
				}
			} else if override != stNone && !u.hasHost {
				u.path = append(u.path, "")
			}
		case stPath:
			slash := c == '/' || special(u.scheme) && c == '\\'
			if c == eof || slash || override == stNone && (c == '?' || c == '#') {
				s := buf.String()
				switch {
				case doubleDot(s):
					u.shorten()
					if !slash {
						u.path = append(u.path, "")
					}
				case singleDot(s) && !slash:
					u.path = append(u.path, "")
				case !singleDot(s):
					if u.scheme == "file" && len(u.path) == 0 && windowsLetter([]rune(s), false) && len([]rune(s)) == 2 {
						s = s[:1] + ":"
					}
					u.path = append(u.path, s)
				}
				buf.Reset()
				if c == '?' {
					u.query, u.hasQuery = "", true
					state = stQuery
				}
				if c == '#' {
					u.frag, u.hasFrag = "", true
					state = stFragment
				}
			} else {
				escape(&buf, string(c), pathSet)
			}
		case stOpaquePath:
			if c == '?' || c == '#' || c == eof {
				u.path[0] += long.String()
				long.Reset()
			}
			if c == '?' {
				u.query, u.hasQuery = "", true
				state = stQuery
			} else if c == '#' {
				u.frag, u.hasFrag = "", true
				state = stFragment
			} else if c != eof {
				escape(&long, string(c), c0Control)
			}
		case stQuery:
			if override == stNone && c == '#' || c == eof {
				set := querySet
				if special(u.scheme) {
					set = specialQuerySet
				}
				u.query += escaped(buf.String(), set)
				buf.Reset()
				if c == '#' {
					u.frag, u.hasFrag = "", true
					state = stFragment
				}
			} else if c != eof {
				buf.WriteRune(c)
			}
		case stFragment:
			if c != eof {
				escape(&long, string(c), fragmentSet)
			} else {
				u.frag += long.String()
			}
		}
	}
	return u, true
}

var lookup = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.CheckHyphens(false),
	idna.CheckJoiners(true), idna.StrictDomainName(false), idna.VerifyDNSLength(false), idna.BidiRule())

// parseHost is the host parser.
func parseHost(s string, opaque bool) (string, bool) {
	if strings.HasPrefix(s, "[") {
		if !strings.HasSuffix(s, "]") {
			return "", false
		}
		a, ok := parseIPv6(s[1 : len(s)-1])
		if !ok {
			return "", false
		}
		return "[" + ipv6String(a) + "]", true
	}
	if opaque {
		for _, c := range s {
			if strings.ContainsRune("\x00\t\n\r #/:<>?@[\\]^|", c) {
				return "", false
			}
		}
		return escaped(s, c0Control), true
	}
	d := unescape(s)
	if !utf8.ValidString(d) {
		d = strings.ToValidUTF8(d, "�")
	}
	ascii, err := lookup.ToASCII(d)
	if err != nil || ascii == "" {
		return "", false
	}
	ascii = strings.ToLower(ascii)
	for _, c := range ascii {
		if c < 0x20 || c == 0x7f || strings.ContainsRune(" #%/:<>?@[\\]^|", c) {
			return "", false
		}
	}
	if endsInNumber(ascii) {
		n, ok := parseIPv4(ascii)
		if !ok {
			return "", false
		}
		return strconv.Itoa(int(n>>24)) + "." + strconv.Itoa(int(n>>16&255)) + "." + strconv.Itoa(int(n>>8&255)) + "." + strconv.Itoa(int(n&255)), true
	}
	return ascii, true
}

func endsInNumber(s string) bool {
	parts := strings.Split(s, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last != "" && strings.Trim(last, "0123456789") == "" {
		return true
	}
	_, ok := ipv4Number(last)
	return ok
}

func ipv4Number(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	base := 10
	if len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X") {
		s, base = s[2:], 16
	} else if len(s) >= 2 && s[0] == '0' {
		s, base = s[1:], 8
	}
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(s, base, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return 1 << 40, true
		}
		return 0, false
	}
	return n, true
}

func parseIPv4(s string) (uint32, bool) {
	parts := strings.Split(s, ".")
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return 0, false
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, ok := ipv4Number(p)
		if !ok {
			return 0, false
		}
		nums[i] = n
	}
	for _, n := range nums[:len(nums)-1] {
		if n > 255 {
			return 0, false
		}
	}
	last := nums[len(nums)-1]
	if last >= 1<<(8*(5-len(nums))) {
		return 0, false
	}
	v := last
	for i, n := range nums[:len(nums)-1] {
		v += n << (8 * (3 - i))
	}
	return uint32(v), true
}

func parseIPv6(s string) ([8]uint16, bool) {
	var a [8]uint16
	in := []rune(s)
	piece, compress := 0, -1
	p := 0
	at := func(i int) rune {
		if i < len(in) {
			return in[i]
		}
		return -1
	}
	if at(p) == ':' {
		if at(p+1) != ':' {
			return a, false
		}
		p += 2
		piece++
		compress = piece
	}
	for at(p) != -1 {
		if piece == 8 {
			return a, false
		}
		if at(p) == ':' {
			if compress >= 0 {
				return a, false
			}
			p++
			piece++
			compress = piece
			continue
		}
		v, n := 0, 0
		for n < 4 && isHexDig(at(p)) {
			d, _ := unhex(byte(at(p)))
			v = v*16 + int(d)
			p++
			n++
		}
		if at(p) == '.' {
			if n == 0 {
				return a, false
			}
			p -= n
			if piece > 6 {
				return a, false
			}
			seen := 0
			for at(p) != -1 {
				ip := -1
				if seen > 0 {
					if at(p) == '.' && seen < 4 {
						p++
					} else {
						return a, false
					}
				}
				if !isDigit(at(p)) {
					return a, false
				}
				for isDigit(at(p)) {
					d := int(at(p) - '0')
					if ip == -1 {
						ip = d
					} else if ip == 0 {
						return a, false
					} else {
						ip = ip*10 + d
					}
					if ip > 255 {
						return a, false
					}
					p++
				}
				a[piece] = a[piece]*0x100 + uint16(ip)
				seen++
				if seen == 2 || seen == 4 {
					piece++
				}
			}
			if seen != 4 {
				return a, false
			}
			break
		} else if at(p) == ':' {
			p++
			if at(p) == -1 {
				return a, false
			}
		} else if at(p) != -1 {
			return a, false
		}
		a[piece] = uint16(v)
		piece++
	}
	if compress >= 0 {
		swaps := piece - compress
		piece = 7
		for piece != 0 && swaps > 0 {
			a[piece], a[compress+swaps-1] = a[compress+swaps-1], a[piece]
			piece--
			swaps--
		}
	} else if piece != 8 {
		return a, false
	}
	return a, true
}

func ipv6String(a [8]uint16) string {
	best, bestLen := -1, 1
	for i := 0; i < 8; {
		if a[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && a[j] == 0 {
			j++
		}
		if j-i > bestLen {
			best, bestLen = i, j-i
		}
		i = j
	}
	var b strings.Builder
	ignore0 := false
	for i := 0; i < 8; i++ {
		if ignore0 && a[i] == 0 {
			continue
		}
		ignore0 = false
		if i == best {
			if i == 0 {
				b.WriteString("::")
			} else {
				b.WriteString(":")
			}
			ignore0 = true
			continue
		}
		b.WriteString(strconv.FormatUint(uint64(a[i]), 16))
		if i != 7 {
			b.WriteByte(':')
		}
	}
	return b.String()
}

func (u *webURL) pathString() string {
	if u.opaque {
		return u.path[0]
	}
	var b strings.Builder
	for _, s := range u.path {
		b.WriteByte('/')
		b.WriteString(s)
	}
	return b.String()
}

func (u *webURL) hostPort() string {
	if !u.hasHost {
		return ""
	}
	if u.port >= 0 {
		return u.host + ":" + strconv.Itoa(u.port)
	}
	return u.host
}

func (u *webURL) String() string {
	var b strings.Builder
	b.WriteString(u.scheme)
	b.WriteByte(':')
	if u.hasHost {
		b.WriteString("//")
		if u.user != "" || u.pass != "" {
			b.WriteString(u.user)
			if u.pass != "" {
				b.WriteByte(':')
				b.WriteString(u.pass)
			}
			b.WriteByte('@')
		}
		b.WriteString(u.hostPort())
	} else if !u.opaque && len(u.path) > 1 && u.path[0] == "" {
		b.WriteString("/.")
	}
	b.WriteString(u.pathString())
	if u.hasQuery {
		b.WriteByte('?')
		b.WriteString(u.query)
	}
	if u.hasFrag {
		b.WriteByte('#')
		b.WriteString(u.frag)
	}
	return b.String()
}

func (u *webURL) origin() string {
	switch u.scheme {
	case "blob":
		if v, ok := parseURL(u.pathString(), nil, nil, stNone); ok && (v.scheme == "http" || v.scheme == "https") {
			return v.origin()
		}
		return "null"
	case "ftp", "http", "https", "ws", "wss":
		return u.scheme + "://" + u.hostPort()
	}
	return "null"
}

func withPrefix(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}

// parts are the URL's attributes in the order url.js keeps them.
func (u *webURL) parts() []string {
	port := ""
	if u.port >= 0 {
		port = strconv.Itoa(u.port)
	}
	q, f := "", ""
	if u.hasQuery {
		q = withPrefix("?", u.query)
	}
	if u.hasFrag {
		f = withPrefix("#", u.frag)
	}
	return []string{u.String(), u.origin(), u.scheme + ":", u.user, u.pass, u.hostPort(), u.host, port, u.pathString(), q, f}
}

// setURL is the setter of URL attribute name on u, the URL href is.
func setURL(href, name, v string) (string, bool) {
	u, ok := parseURL(href, nil, nil, stNone)
	if !ok {
		return href, false
	}
	switch name {
	case "href":
		w, ok := parseURL(v, nil, nil, stNone)
		if !ok {
			return href, false
		}
		return w.String(), true
	case "protocol":
		parseURL(v+":", nil, u, stSchemeStart)
	case "username", "password":
		if !u.hasHost || u.host == "" || u.scheme == "file" {
			return href, true
		}
		if name == "username" {
			u.user = escaped(clean(v), userinfoSet)
		} else {
			u.pass = escaped(clean(v), userinfoSet)
		}
	case "host", "hostname":
		if u.opaque {
			return href, true
		}
		st := stHost
		if name == "hostname" {
			st = stHostname
		}
		parseURL(v, nil, u, st)
	case "port":
		if !u.hasHost || u.host == "" || u.scheme == "file" {
			return href, true
		}
		if v == "" {
			u.port = -1
		} else {
			parseURL(v, nil, u, stPort)
		}
	case "pathname":
		if u.opaque {
			return href, true
		}
		u.path = nil
		parseURL(v, nil, u, stPathStart)
	case "search":
		if v == "" {
			u.query, u.hasQuery = "", false
			u.stripTrailingSpaces()
			break
		}
		v = strings.TrimPrefix(v, "?")
		u.query, u.hasQuery = "", true
		parseURL(v, nil, u, stQuery)
	case "hash":
		if v == "" {
			u.frag, u.hasFrag = "", false
			u.stripTrailingSpaces()
			break
		}
		v = strings.TrimPrefix(v, "#")
		u.frag, u.hasFrag = "", true
		parseURL(v, nil, u, stFragment)
	}
	return u.String(), true
}

func (u *webURL) stripTrailingSpaces() {
	if !u.opaque || u.hasFrag || u.hasQuery {
		return
	}
	u.path[0] = strings.TrimRight(u.path[0], " ")
}

// formDecode is application/x-www-form-urlencoded parsing.
func formDecode(s string) []string {
	var out []string
	for _, seq := range strings.Split(s, "&") {
		if seq == "" {
			continue
		}
		name, value, _ := strings.Cut(seq, "=")
		name = clean(unescape(strings.ReplaceAll(name, "+", " ")))
		value = clean(unescape(strings.ReplaceAll(value, "+", " ")))
		out = append(out, name, value)
	}
	return out
}

// formEncode is application/x-www-form-urlencoded serializing of pairs.
func formEncode(pairs []string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte('&')
		}
		for k, s := range pairs[i : i+2] {
			if k == 1 {
				b.WriteByte('=')
			}
			s = clean(s)
			for j := 0; j < len(s); j++ {
				switch c := s[j]; {
				case c == ' ':
					b.WriteByte('+')
				case formSet(c):
					b.WriteByte('%')
					b.WriteByte(hexUpper[c>>4])
					b.WriteByte(hexUpper[c&15])
				default:
					b.WriteByte(c)
				}
			}
		}
	}
	return b.String()
}

// CanonicalURL is s parsed as an absolute URL, serialized as the URL
// Standard has it, and whether s is one.
func CanonicalURL(s string) (string, bool) {
	u, ok := parseURL(s, nil, nil, stNone)
	if !ok {
		return "", false
	}
	return u.String(), true
}
