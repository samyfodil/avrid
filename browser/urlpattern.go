package browser

import (
	"regexp"
	"strconv"
	"strings"
)

// A URLPattern matches URLs as Playwright matches the URL a call waits for
// or routes: Glob and URLRegexp make one. The zero URLPattern matches
// every URL.
type URLPattern struct {
	glob string
	re   *regexp.Regexp
}

// Glob is the pattern that matches a whole URL, its fragment too, as
// glob does: * matches any run of characters but /, ** any run at all,
// {a,b} either a or b, and \ makes the character after it plain; ? and
// [ are plain. In a glob that is an absolute URL the scheme and host are
// in lower case and the path at least /, as the URL parser writes them,
// so http://Example.com matches http://example.com/.
func Glob(glob string) URLPattern {
	return URLPattern{glob: glob, re: regexp.MustCompile("^" + globRegexp(normalizeGlob(glob)) + "$")}
}

// URLRegexp is the pattern that matches a URL re matches anywhere in it.
func URLRegexp(re *regexp.Regexp) URLPattern { return URLPattern{re: re} }

// Match reports whether u matches the pattern.
func (m URLPattern) Match(u string) bool { return m.re == nil || m.re.MatchString(u) }

func (m URLPattern) String() string {
	switch {
	case m.glob != "":
		return strconv.Quote(m.glob)
	case m.re != nil:
		return "/" + m.re.String() + "/"
	}
	return "any URL"
}

// globTokens splits glob into its parts: runs of * and \ escapes, braces
// and the commas between them, as one token each, and the text between.
func globTokens(glob string) (parts []string, token []bool) {
	depth := 0
	start := 0
	flush := func(i int) {
		if i > start {
			parts, token = append(parts, glob[start:i]), append(token, false)
		}
	}
	for i := 0; i < len(glob); {
		n := 0
		switch c := glob[i]; {
		case c == '\\' && i+1 < len(glob):
			n = 2
		case c == '*':
			for n = 1; i+n < len(glob) && glob[i+n] == '*'; n++ {
			}
		case c == '{':
			depth, n = depth+1, 1
		case c == '}' && depth > 0:
			depth, n = depth-1, 1
		case c == ',' && depth > 0:
			n = 1
		}
		if n == 0 {
			i++
			continue
		}
		flush(i)
		parts, token = append(parts, glob[i:i+n]), append(token, true)
		i += n
		start = i
	}
	flush(len(glob))
	return parts, token
}

// globRegexp is glob as a regular expression.
func globRegexp(glob string) string {
	parts, token := globTokens(glob)
	var b strings.Builder
	for i, p := range parts {
		switch {
		case !token[i]:
			b.WriteString(regexp.QuoteMeta(p))
		case p[0] == '\\':
			b.WriteString(regexp.QuoteMeta(p[1:]))
		case p == "*":
			b.WriteString("[^/]*")
		case p[0] == '*':
			b.WriteString(".*")
		case p == "{":
			b.WriteString("(?:")
		case p == "}":
			b.WriteString(")")
		case p == ",":
			b.WriteString("|")
		}
	}
	return b.String()
}

// normalizeGlob is glob with the scheme and host of an absolute URL in
// lower case and its path at least /, as Playwright has a glob match the
// URLs the URL parser writes.
func normalizeGlob(glob string) string {
	if strings.HasPrefix(glob, "*") {
		return glob
	}
	i := strings.Index(glob, "://")
	if i <= 0 || !urlScheme.MatchString(glob[:i]) {
		return glob
	}
	rest := glob[i+3:]
	j := strings.IndexAny(rest, "/?#")
	if j < 0 {
		j = len(rest)
	}
	if j == 0 {
		return glob
	}
	path := rest[j:]
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return strings.ToLower(glob[:i+3+j]) + path
}

var urlScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)

// wire is the pattern as a glob or a regular expression in Go's syntax,
// or neither for any URL.
func (m URLPattern) wire() (glob, re string) {
	if m.glob == "" && m.re != nil {
		return "", m.re.String()
	}
	return m.glob, ""
}

// patternFromWire is the URLPattern wire gave.
func patternFromWire(glob, re string) (URLPattern, error) {
	switch {
	case glob != "":
		return Glob(glob), nil
	case re != "":
		r, err := regexp.Compile(re)
		return URLPattern{re: r}, err
	}
	return URLPattern{}, nil
}
