//go:build darwin

package window

// Dark reports whether macOS is set to its dark appearance.
func Dark() bool {
	if loadCocoa() != nil {
		return false
	}
	d := send(class("NSUserDefaults"), "standardUserDefaults")
	return goString(send(d, "stringForKey:", nsString("AppleInterfaceStyle"))) == "Dark"
}
