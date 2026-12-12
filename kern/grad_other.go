//go:build !amd64 && !arm64

package kern

import "unsafe"

const gradAsm = false

func gradRow8(dst *byte, ts, ds *float32, n int, gd *Grad, over bool) {
	gradRowRef(unsafe.Slice(dst, 4*n), unsafe.Slice(ts, n), unsafe.Slice(ds, n), gd, over)
}

func gradTs8(ts *float32, n int, x int32, a, b, vv float32, radial bool) {
	gradTsRef(unsafe.Slice(ts, n), int(x), a, b, vv, radial)
}

const gaussAsm = false

func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32) {
	panic("unreachable")
}

func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32) {
	coverMaskRef(unsafe.Slice(mask, n), unsafe.Slice(acc, n), unsafe.Slice(cov, n), k)
}
