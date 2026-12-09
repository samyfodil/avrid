//go:build linux && (amd64 || arm64)

package window

import (
	"errors"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
)

var xlib struct {
	loaded                bool
	err                   error
	openDisplay, closeDsp *cfunc
}

func loadXlib() error {
	if xlib.loaded {
		return xlib.err
	}
	xlib.loaded = true
	lib, err := ffi.LoadLibrary("libX11.so.6")
	if err != nil {
		xlib.err = errors.New("window: no libX11 for a GPU to draw with: " + err.Error())
		return xlib.err
	}
	open, err := ffi.GetSymbol(lib, "XOpenDisplay")
	if err != nil {
		xlib.err = err
		return err
	}
	cls, err := ffi.GetSymbol(lib, "XCloseDisplay")
	if err != nil {
		xlib.err = err
		return err
	}
	xlib.openDisplay = newCfunc(open, ptrT, ptrT)
	xlib.closeDsp = newCfunc(cls, i32T, ptrT)
	return nil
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
		var name unsafe.Pointer
		xlib.openDisplay.call(unsafe.Pointer(&w.xlib), unsafe.Pointer(&name))
		if w.xlib == nil {
			return Handle{}, errors.New("window: XOpenDisplay failed")
		}
	}
	return Handle{Kind: Xlib, Display: uintptr(w.xlib), Window: uintptr(w.win)}, nil
}

func (w *x11Window) closeXlib() {
	if w.xlib != nil {
		xlib.closeDsp.call(nil, unsafe.Pointer(&w.xlib))
		w.xlib = nil
	}
}
