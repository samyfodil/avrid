//go:build darwin

package host

// Dark reports whether macOS is set to its dark appearance. It may be
// called from any goroutine.
func Dark() bool {
	if loadRuntime() != nil {
		return false
	}
	dark := false
	onThread(func() {
		d := send(class("NSUserDefaults"), "standardUserDefaults")
		dark = goString(send(d, "stringForKey:", nsString("AppleInterfaceStyle"))) == "Dark"
	})
	return dark
}
