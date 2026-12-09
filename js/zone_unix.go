//go:build unix

package js

import (
	"os"
	"strings"
)

// systemZone is the IANA name of the zone the system is set to, which
// /etc/localtime links to in a zoneinfo directory, or, failing that,
// /etc/timezone holds.
func systemZone() string {
	if t, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.LastIndex(t, "zoneinfo/"); i >= 0 {
			return t[i+len("zoneinfo/"):]
		}
	}
	b, err := os.ReadFile("/etc/timezone")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
