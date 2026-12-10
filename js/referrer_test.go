package js

import (
	"net/url"
	"testing"
)

func TestReferrer(t *testing.T) {
	for _, c := range []struct{ from, to, policy, want string }{
		{"https://a.test/p?q#f", "https://a.test/x", "", "https://a.test/p?q"},
		{"https://u:p@a.test/p", "https://a.test/x", "", "https://a.test/p"},
		{"https://a.test/p?q", "https://b.test/x", "", "https://a.test/"},
		{"https://a.test/p", "http://a.test/x", "", ""},
		{"https://localhost/p", "http://localhost/x", "", "https://localhost/"},
		{"http://a.test/p", "https://b.test/x", "", "http://a.test/"},
		{"http://a.test/p?q", "about:srcdoc", "", "http://a.test/"},
		{"file:///tmp/a.html", "https://b.test/x", "", ""},
		{"", "https://b.test/x", "", ""},
		{"https://a.test/p", "https://a.test/x", "no-referrer", ""},
		{"https://a.test/p", "https://a.test/x", "origin", "https://a.test/"},
		{"https://a.test/p", "http://b.test/x", "unsafe-url", "https://a.test/p"},
		{"https://a.test/p", "https://a.test/x", "same-origin", "https://a.test/p"},
		{"https://a.test/p", "https://b.test/x", "same-origin", ""},
		{"https://a.test/p", "https://b.test/x", "origin-when-cross-origin", "https://a.test/"},
		{"https://a.test/p", "http://a.test/x", "origin-when-cross-origin", "https://a.test/"},
		{"https://a.test/p", "https://b.test/x", "strict-origin", "https://a.test/"},
		{"https://a.test/p", "http://b.test/x", "strict-origin", ""},
		{"https://a.test/p", "https://b.test/x", "no-referrer-when-downgrade", "https://a.test/p"},
		{"https://a.test/p", "http://b.test/x", "no-referrer-when-downgrade", ""},
		{"https://a.test/p", "https://a.test/x", "Origin", "https://a.test/"},
		{"https://a.test/p", "https://b.test/x", "bogus", "https://a.test/"},
	} {
		to, err := url.Parse(c.to)
		if err != nil {
			t.Fatal(err)
		}
		if got := Referrer(c.from, to, c.policy); got != c.want {
			t.Errorf("Referrer(%q, %q, %q) = %q, want %q", c.from, c.to, c.policy, got, c.want)
		}
	}
}
