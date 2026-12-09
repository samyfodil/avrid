//go:build linux || darwin

package pagemem

import "golang.org/x/sys/unix"

// noReserve keeps the untouched reservation out of swap accounting.
const noReserve = unix.MAP_NORESERVE
