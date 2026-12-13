//go:build windows

package window

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func openURL(u string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(u)
	if err != nil {
		return fmt.Errorf("window: open %q: %w", u, err)
	}
	onDialogThread(func() { err = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL) })
	if err != nil {
		return fmt.Errorf("window: open %q: %w", u, err)
	}
	return nil
}
