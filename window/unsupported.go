//go:build !linux && !darwin && !windows

package window

func open(title string, width, height int) (backend, error) { return nil, ErrUnsupported }

// Dark reports whether the system is set to a dark appearance.
func Dark() bool { return false }

func pickFiles(f filter, multiple bool) ([]string, error) { return nil, ErrUnsupported }
