//go:build linux

package window

import (
	"os"
	"os/exec"
	"strings"
)

// Dark reports whether the desktop is set to a dark appearance, as Chrome
// reads it for prefers-color-scheme: GNOME's color-scheme, or if that
// prefers neither, a GTK theme named dark, read with gsettings. A desktop
// without gsettings is taken as light unless GTK_THEME is dark.
func Dark() bool {
	if out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "color-scheme").Output(); err == nil {
		switch s := string(out); {
		case strings.Contains(s, "prefer-dark"):
			return true
		case strings.Contains(s, "prefer-light"):
			return false
		}
	}
	if t := os.Getenv("GTK_THEME"); t != "" {
		return darkTheme(t)
	}
	out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "gtk-theme").Output()
	return err == nil && darkTheme(string(out))
}

func darkTheme(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "-dark") || strings.HasSuffix(strings.TrimSpace(name), ":dark")
}
