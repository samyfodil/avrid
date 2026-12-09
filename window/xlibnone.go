//go:build linux && !amd64 && !arm64

package window

func (w *x11Window) closeXlib() {}
