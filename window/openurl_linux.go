//go:build linux

package window

import (
	"fmt"
	"os/exec"
)

// openURL has the desktop portal open u, which a sandbox lets through,
// or xdg-open where no portal answers. xdg-open may wait for the
// browser it starts to quit, so it is not waited for.
func openURL(u string) error {
	if portalOpenURI(u) == nil {
		return nil
	}
	p, err := exec.LookPath("xdg-open")
	if err != nil {
		return fmt.Errorf("window: open %q: no desktop portal answered and xdg-open is not installed", u)
	}
	cmd := exec.Command(p, u)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("window: open %q: %w", u, err)
	}
	go cmd.Wait()
	return nil
}

// portalOpenURI calls org.freedesktop.portal.OpenURI's OpenURI on the
// session bus.
func portalOpenURI(u string) error {
	c, err := dialSessionBus(func(*dbusMsg) {})
	if err != nil {
		return err
	}
	defer c.close()
	_, err = c.call("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop",
		"org.freedesktop.portal.OpenURI", "OpenURI", "ssa{sv}", "", u, []any(nil))
	return err
}
