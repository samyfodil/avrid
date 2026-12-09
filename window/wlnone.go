//go:build linux && !amd64 && !arm64

package window

func openWaylandBackend(title string, width, height int) (backend, error) { return nil, ErrUnsupported }
