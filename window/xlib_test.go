//go:build linux && (amd64 || arm64)

package window

import (
	"os"
	"testing"
)

// TestXlibHandle opens the Xlib connection a GPU draws through and closes
// it with the window. It runs with AVRID_X11_TEST set.
func TestXlibHandle(t *testing.T) {
	if os.Getenv("AVRID_X11_TEST") == "" {
		t.Skip("set AVRID_X11_TEST to open a window")
	}
	w, err := openX11(Options{Title: "avrid xlib test", Width: 64, Height: 48})
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	h, err := w.handle()
	if err != nil {
		t.Fatal(err)
	}
	if h.Kind != Xlib || h.Display == 0 || h.Window != uintptr(w.win) {
		t.Fatalf("handle %+v, window %d", h, w.win)
	}
	if again, err := w.handle(); err != nil || again != h {
		t.Errorf("second handle %+v, %v; want %+v", again, err, h)
	}
	w.closeXlib()
	if w.xlib != nil {
		t.Error("the Xlib connection is still open")
	}
}
