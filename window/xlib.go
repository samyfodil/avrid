//go:build linux && (amd64 || arm64)

package window

import (
	"errors"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

var xlib struct {
	loaded      bool
	err         error
	openDisplay func(name *byte) unsafe.Pointer
	closeDsp    func(unsafe.Pointer) int32
}

func loadXlib() error {
	if xlib.loaded {
		return xlib.err
	}
	xlib.loaded = true
	lib, err := cfunc.Open("libX11.so.6")
	if err != nil {
		xlib.err = errors.New("window: no libX11 for a GPU to draw with: " + err.Error())
		return xlib.err
	}
	xlib.err = bindC(func() {
		xlib.openDisplay = cfunc.Fn1[unsafe.Pointer, *byte](lib, "XOpenDisplay")
		xlib.closeDsp = cfunc.Fn1[int32, unsafe.Pointer](lib, "XCloseDisplay")
	})
	return xlib.err
}

// handle is the window on an Xlib connection of its own to the server,
// which names windows as this connection does.
func (w *x11Window) handle() (Handle, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return Handle{}, errors.New("window: closed")
	}
	if w.xlib == nil {
		if err := loadXlib(); err != nil {
			return Handle{}, err
		}
		w.xlib = xlib.openDisplay(nil)
		if w.xlib == nil {
			return Handle{}, errors.New("window: XOpenDisplay failed")
		}
	}
	return Handle{Kind: Xlib, Display: uintptr(w.xlib), Window: uintptr(w.win)}, nil
}

func (w *x11Window) closeXlib() {
	if w.xlib != nil {
		xlib.closeDsp(w.xlib)
		w.xlib = nil
	}
}
