//go:build linux && (amd64 || arm64)

package window

func openWaylandBackend(title string, width, height int) (backend, error) {
	w, err := openWayland(title, width, height)
	if err != nil {
		return nil, err
	}
	wlOpened(w)
	return w, nil
}
