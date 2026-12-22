//go:build linux && (amd64 || arm64)

package window

func openWaylandBackend(opt Options) (backend, error) {
	w, err := openWayland(opt)
	if err != nil {
		return nil, err
	}
	wlOpened(w)
	return w, nil
}
