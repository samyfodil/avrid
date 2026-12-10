package browser

import (
	"regexp"
	"testing"
)

// TestURLPattern checks globs and regular expressions against the URLs
// Playwright 1.58's waitForURL matches them with, or not.
func TestURLPattern(t *testing.T) {
	const b = "http://127.0.0.1:8080"
	for _, c := range []struct {
		url, glob string
		match     bool
	}{
		{b + "/a/next/page?q=1#h", "**/next/pag?", false},
		{b + "/a/next/page?q=1#h", "**/next/page?q=1*", true},
		{b + "/a/next/page?q=1#h", "**/next/page?q=1#h", true},
		{b + "/a/next/page?q=1#h", "**/NEXT/**", false},
		{b + "/a/next/page?q=1#h", "**/next/[p]age**", false},
		{b + "/a/next/page?q=1#h", "*/next/**", false},
		{b + "/a/next/page?q=1#h", "http://*/a/next/**", true},
		{b + "/a/next/page?q=1#h", "http://*/**", true},
		{b + "/a/next/page?q=1#h", "**/next/page?q=1#*", true},
		{b + "/a/next/page?q=1#h", "**/a/*/page*", true},
		{b + "/a/next/page?q=1#h", "**/a/**/page*", true},
		{b + "/a/next/page?q=1#h", "http://127.0.0.1:*/**", true},
		{b + "/a/next/page?q=1#h", "**/{next,other}/**", true},
		{b + "/a/next/page?q=1#h", "**/{nex,other}t/**", true},
		{b + "/a/next/page?q=1#h", "**", true},
		{b + "/a/next/page?q=1#h", "*", false},
		{b + "/a/next/page?q=1#h", b + "/a/next/page?q=1", false},
		{b + "/a/next/page?q=1#h", b + "/a/next/page?q=1#h", true},
		{b + "/a/next/page?q=1#h", `**/page\?q=1#h`, true},
		{b + "/a/next/page?q=1#h", `**/page\*q=1#h`, false},
		{b + "/a/next/page?q=1#h", "**/*.html", false},
		{b + "/a/next/page?q=1#h", "**/next/page?*", true},
		{b + "/", b, true},
		{b + "/", b + "/", true},
		{b + "/", "**/", true},
		{b + "/", "http://localhost:8080/", false},
		{b + "/x.png?v=2", "**/*.png", false},
		{b + "/x.png?v=2", "**/*.png*", true},
		{b + "/x.png?v=2", "**/*.{png,jpg}*", true},
		{b + "/x.png?v=2", "**/x.png?v=2", true},
		{b + "/x.png?v=2", "**/x.png?v=?", false},
		{b + "/a%20b/c", "**/a b/c", false},
		{b + "/a%20b/c", "**/a%20b/c", true},
		{b + "/a%20b/c", "**/a%20b/*", true},
		{b + "/a%20b/c", b + "/a b/c", false},
		{b + "/a%20b/c", "HTTP://127.0.0.1:8080/a%20b/c", true},
		{b + "/a%20b/c", b + "/a%20b/{c,d}", true},
		{b + "/a%20b/c", b + "/*/c", true},
		{b + "/a%20b/c", b + "/a b/*", false},
	} {
		if got := Glob(c.glob).Match(c.url); got != c.match {
			t.Errorf("%s matches %s: %v, want %v", c.glob, c.url, got, c.match)
		}
	}
	if !URLRegexp(regexp.MustCompile(`next/page`)).Match(b+"/a/next/page?q=1#h") || !(URLPattern{}).Match(b) {
		t.Error("a regular expression matches anywhere in a URL, the zero pattern any URL")
	}
}
