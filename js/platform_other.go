//go:build !linux && !darwin && !windows

package js

// PlatformVersion is the platform's version as Sec-CH-UA-Platform-Version
// gives it, and getHighEntropyValues: none known here.
func PlatformVersion() (header, script string) { return "", "" }
