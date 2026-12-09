package js

import (
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestTimeZone checks that scripts see the system's time zone, which TZ
// names here, in their local time, Date's strings and Intl, as Chrome 143
// does under the same zone.
func TestTimeZone(t *testing.T) {
	for zone, want := range map[string]string{
		"America/Chicago":    "log: America/Chicago|360|300|Wed Dec 31 1969 18:00:00 GMT-0600 (Central Standard Time)|7/13/2017, 9:40:00 PM",
		"Australia/Adelaide": "log: Australia/Adelaide|-570|-570|Thu Jan 01 1970 09:30:00 GMT+0930 (Australian Central Standard Time)|7/14/2017, 12:10:00 PM",
		":UTC":               "log: UTC|0|0|Thu Jan 01 1970 00:00:00 GMT+0000 (Coordinated Universal Time)|7/14/2017, 2:40:00 AM",
	} {
		t.Setenv("TZ", zone)
		l := &logger{t: t}
		r, err := Open([]byte(`<script>console.log([Intl.DateTimeFormat().resolvedOptions().timeZone, new Date(0).getTimezoneOffset(),
			new Date(15e11).getTimezoneOffset(), new Date(0).toString(), new Date(15e11).toLocaleString('en-US')].join('|'))</script>`),
			page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/"}, l.opt())
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		if got := l.out[0]; got != want {
			t.Errorf("TZ=%s:\n%s\nwant\n%s", zone, got, want)
		}
	}
}
