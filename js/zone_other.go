//go:build !unix && !windows

package js

func systemZone() string { return "" }
