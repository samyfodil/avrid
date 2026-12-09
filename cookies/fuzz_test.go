package cookies

import (
	"net/url"
	"testing"
	"time"
)

// FuzzSetLine checks any Set-Cookie line is kept or refused, and that the
// cookies kept then read back.
func FuzzSetLine(f *testing.F) {
	for _, s := range []string{
		"a=b", "a=b; Path=/p; Domain=.example.com; Secure; HttpOnly; SameSite=Lax",
		"__Host-a=b; Path=/; Secure", "__Secure-x=y; Secure; Partitioned",
		"a=b; Max-Age=-1", "a=b; Expires=Wed, 21 Oct 2015 07:28:00 GMT", "=b", "a", ";", "a=\x00b; ;;=; Domain=",
		"a=b; Expires=Sun, 06 Nov 94 08:49:37 GMT; Max-Age=99999999999999999999",
	} {
		f.Add(s, "https://www.example.com/p/q", false)
	}
	f.Fuzz(func(t *testing.T, line, at string, script bool) {
		u, err := url.Parse(at)
		if err != nil {
			return
		}
		j := New()
		a := Access{Context: ContextStrict, Partition: Partition{Top: Site(u)}, Script: script}
		j.SetLine(u, line, a, time.Unix(1700000000, 0))
		Line(j.Cookies(u, a))
	})
}
