//go:build !amd64 && !arm64

package kern

import "unsafe"

const (
	gradAsm    = false
	fullRunAsm = false
)

func gradRow8(dst *byte, ts, ds *float32, cov *byte, n int, gd *Grad, over bool) {
	var c []byte
	if cov != nil {
		c = unsafe.Slice(cov, n)
	}
	gradRow(unsafe.Slice(dst, 4*n), unsafe.Slice(ts, n), unsafe.Slice(ds, n), c, gd, over)
}

func gradPolar8(ts *float32, n int, x int32, a, b, c, d, kb, k float32, mode uint32) {
	panic("unreachable")
}

func gradTs8(ts *float32, n int, x int32, a, b, vv float32, radial bool) {
	gradTsRef(unsafe.Slice(ts, n), int(x), a, b, vv, radial)
}

const (
	gaussAsm      = false
	gaussBlockAsm = false
)

func gaussBlock16(dst, src *byte, step, gstride, n, border int, ring *uint32, plen, qlen int, half, factor uint32) {
	panic("unreachable")
}

func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32) {
	panic("unreachable")
}

func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32) {
	coverMaskRef(unsafe.Slice(mask, n), unsafe.Slice(acc, n), unsafe.Slice(cov, n), k)
}

func fullRun16(cov *byte, n int) int { panic("unreachable") }
