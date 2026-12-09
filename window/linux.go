//go:build linux

package window

import "os"

// open opens the window on Wayland when the session is Wayland's alone, or
// AVRID_WINDOW is "wayland", else on X11, which a Wayland session's
// XWayland also gives where the compositor draws no window decorations.
func open(title string, width, height int) (backend, error) {
	choice := os.Getenv("AVRID_WINDOW")
	wayland := choice == "wayland" || choice == "" && os.Getenv("WAYLAND_DISPLAY") != "" && os.Getenv("DISPLAY") == ""
	if choice == "x11" || !wayland {
		return openX11(title, width, height)
	}
	w, err := openWaylandBackend(title, width, height)
	if err != nil && choice == "" && os.Getenv("DISPLAY") != "" {
		if x, xerr := openX11(title, width, height); xerr == nil {
			return x, nil
		}
	}
	return w, err
}
