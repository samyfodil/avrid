package host

// Handle is the window's handle for a GPU API to draw to it with, or
// ErrUnsupported where the window system gives none. Once a GPU draws to
// the window, Show must not be called.
func (w *Window) Handle() (Handle, error) {
	if h, ok := w.b.(interface{ handle() (Handle, error) }); ok {
		return h.handle()
	}
	return Handle{}, ErrUnsupported
}
