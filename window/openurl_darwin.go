//go:build darwin

package window

import "fmt"

func openURL(u string) error {
	if err := loadRuntime(); err != nil {
		return err
	}
	ok := false
	onThread(func() {
		nu := send(class("NSURL"), "URLWithString:", nsString(u))
		ok = nu != 0 && send(send(class("NSWorkspace"), "sharedWorkspace"), "openURL:", nu)&0xff != 0
	})
	if !ok {
		return fmt.Errorf("window: open %q: the system did not take it", u)
	}
	return nil
}
