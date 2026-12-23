//go:build linux && !amd64 && !arm64

package host

func openWaylandBackend(Options) (backend, error) { return nil, ErrUnsupported }

func wlClipboard() (clipData, bool, error)       { return clipData{}, false, nil }
func wlSetClipboard(clip clipData) (bool, error) { return false, nil }
