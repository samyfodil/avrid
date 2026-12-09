package js

import (
	"strings"

	"golang.org/x/sys/unix"
)

// PlatformVersion is the platform's version as Sec-CH-UA-Platform-Version
// gives it, and getHighEntropyValues: on macOS, its version with three
// numbers.
func PlatformVersion() (header, script string) {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return "", ""
	}
	for strings.Count(v, ".") < 2 {
		v += ".0"
	}
	return v, v
}
