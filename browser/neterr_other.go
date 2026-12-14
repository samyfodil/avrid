//go:build !windows

package browser

import "syscall"

var errRefused, errReset error = syscall.ECONNREFUSED, syscall.ECONNRESET
