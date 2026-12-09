package window

// Handle names a window to a GPU API, which draws to it itself.
type Handle struct {
	Kind HandleKind
	// Display is the Xlib Display* for Xlib, the HINSTANCE for Win32.
	Display uintptr
	// Window is the window's XID for Xlib, its HWND for Win32, its
	// CAMetalLayer* for Metal.
	Window uintptr
}

// HandleKind is the kind of window system a Handle is of.
type HandleKind uint8

const (
	NoHandle HandleKind = iota
	Xlib
	Win32
	Metal
)

// Handle is the window's handle for a GPU API to draw to it with, or
// ErrUnsupported where the window system gives none. Once a GPU draws to
// the window, Show must not be called.
func (w *Window) Handle() (Handle, error) {
	if h, ok := w.b.(interface{ handle() (Handle, error) }); ok {
		return h.handle()
	}
	return Handle{}, ErrUnsupported
}
