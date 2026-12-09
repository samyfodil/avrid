package js

import "testing"

// TestWindowsZones checks that Windows time zones get the IANA names the
// system's ICU gives them, those Chrome on Windows sees.
func TestWindowsZones(t *testing.T) {
	for win, want := range map[string]string{"Central Standard Time": "America/Chicago", "W. Europe Standard Time": "Europe/Berlin",
		"Tokyo Standard Time": "Asia/Tokyo", "UTC": "Etc/UTC", "No Such Zone": ""} {
		if got := ianaZone(win); got != want {
			t.Errorf("%s: %q, want %q", win, got, want)
		}
	}
	t.Logf("system zone %q", systemZone())
}
