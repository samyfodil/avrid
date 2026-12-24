package js

import (
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestSecureOrigins checks a document of one of Options.SecureOrigins is
// a secure context on http, as Chrome's
// --unsafely-treat-insecure-origin-as-secure makes it, with what only a
// secure context has, and one of another origin is not.
func TestSecureOrigins(t *testing.T) {
	for _, c := range []struct{ url, want string }{
		{"http://x.test/", "true object"},
		{"http://x.test:8080/", "false undefined"},
		{"http://y.test/", "false undefined"},
	} {
		opt := Options{Error: func(err error) { t.Error(err) }, SecureOrigins: []string{"http://x.test"}}
		r, err := Open([]byte(`<!doctype html>`), page.Options{Width: 100, Height: 100, BaseURL: c.url}, opt)
		if err != nil {
			t.Fatal(err)
		}
		v, err := r.Run("s", "isSecureContext + ' ' + typeof navigator.clipboard")
		got := v.String()
		r.Close()
		if err != nil || got != c.want {
			t.Errorf("%s: %s (%v), want %s", c.url, got, err, c.want)
		}
	}
}
