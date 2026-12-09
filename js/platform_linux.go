package js

import (
	"strings"

	"golang.org/x/sys/unix"
)

// PlatformVersion is the platform's version as Sec-CH-UA-Platform-Version
// gives it: on Linux, the kernel's major, minor and patch numbers. Script
// asks see none, as in Chrome.
func PlatformVersion() (header, script string) {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return "", ""
	}
	rel := unix.ByteSliceToString(u.Release[:])
	if i := strings.IndexFunc(rel, func(r rune) bool { return r != '.' && (r < '0' || r > '9') }); i >= 0 {
		rel = rel[:i]
	}
	return rel, ""
}
