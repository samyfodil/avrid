package page

import (
	"net/url"
	"testing"
)

func resolveString(base, ref string) string {
	b := cleanURL(nil, []byte(base))
	r := cleanURL(make([]byte, 0, 3*len(ref)+1), []byte(ref))
	n := len(b) + len(r) + 4
	return string(resolveURL(make([]byte, 0, n), make([]byte, 0, n), b, r))
}

// The examples of RFC 3986 section 5.4, checked against net/url too.
func TestResolveURL(t *testing.T) {
	const base = "http://a/b/c/d;p?q"
	cases := []struct{ ref, want string }{
		{"g:h", "g:h"}, {"g", "http://a/b/c/g"}, {"./g", "http://a/b/c/g"}, {"g/", "http://a/b/c/g/"},
		{"/g", "http://a/g"}, {"//g", "http://g"}, {"?y", "http://a/b/c/d;p?y"}, {"g?y", "http://a/b/c/g?y"},
		{"#s", "http://a/b/c/d;p?q"}, {"g#s", "http://a/b/c/g"}, {"g?y#s", "http://a/b/c/g?y"},
		{";x", "http://a/b/c/;x"}, {"g;x", "http://a/b/c/g;x"}, {".", "http://a/b/c/"}, {"./", "http://a/b/c/"},
		{"..", "http://a/b/"}, {"../", "http://a/b/"}, {"../g", "http://a/b/g"}, {"../..", "http://a/"},
		{"../../", "http://a/"}, {"../../g", "http://a/g"}, {"../../../g", "http://a/g"},
		{"../../../../g", "http://a/g"}, {"/./g", "http://a/g"}, {"/../g", "http://a/g"}, {"g.", "http://a/b/c/g."},
		{".g", "http://a/b/c/.g"}, {"g..", "http://a/b/c/g.."}, {"..g", "http://a/b/c/..g"},
		{"./../g", "http://a/b/g"}, {"./g/.", "http://a/b/c/g/"}, {"g/./h", "http://a/b/c/g/h"},
		{"g/../h", "http://a/b/c/h"}, {"g;x=1/./y", "http://a/b/c/g;x=1/y"}, {"g;x=1/../y", "http://a/b/c/y"},
		{"g?y/./x", "http://a/b/c/g?y/./x"}, {"g?y/../x", "http://a/b/c/g?y/../x"}, {"http:g", "http:g"},
	}
	bu, _ := url.Parse(base)
	for _, c := range cases {
		if got := resolveString(base, c.ref); got != c.want {
			t.Errorf("%q: got %q, want %q", c.ref, got, c.want)
		}
		ru, _ := url.Parse(c.ref)
		std := bu.ResolveReference(ru)
		std.Fragment = ""
		if std.String() != c.want {
			t.Logf("net/url differs on %q: %q", c.ref, std.String())
		}
	}
	more := []struct{ base, ref, want string }{
		{"", "img/a.png", "img/a.png"}, {"img/", "alpha.png", "img/alpha.png"},
		{"file:///home/x/page.html", "pics/a b.png", "file:///home/x/pics/a%20b.png"},
		{"http://h", "x.png", "http://h/x.png"}, {"http://h/d/", " \t../é.gif\n ", "http://h/%C3%A9.gif"},
		{"http://h/d/p", "a\tb\nc", "http://h/d/abc"},
	}
	for _, c := range more {
		if got := resolveString(c.base, c.ref); got != c.want {
			t.Errorf("%q + %q: got %q, want %q", c.base, c.ref, got, c.want)
		}
	}
}
