//go:build darwin || (linux && (amd64 || arm64))

package window

import "fmt"

// bindC runs f, which binds C functions with package cfunc, and returns as an
// error the panic a symbol missing from a library makes.
func bindC(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("window: %v", r)
		}
	}()
	f()
	return nil
}
