//go:build linux && !amd64 && !arm64

package host

func (w *x11Window) closeXlib() {}
