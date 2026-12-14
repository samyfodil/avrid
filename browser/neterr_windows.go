package browser

import "golang.org/x/sys/windows"

// errRefused and errReset are the errors of a refused and a reset
// connection: on Windows Winsock's, which syscall.ECONNREFUSED and
// syscall.ECONNRESET are not.
var errRefused, errReset error = windows.WSAECONNREFUSED, windows.WSAECONNRESET
