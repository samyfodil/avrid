//go:build amd64 || arm64

package kern

// gradRow8 takes n pixels, a multiple of 8; cov, if not nil, is their
// coverage, as GradientCoverRow takes it, with over set.
//
//go:noescape
func gradRow8(dst *byte, ts, ds *float32, cov *byte, n int, gd *Grad, over bool)

// gradTs8 takes n positions, a multiple of 8.
//
//go:noescape
func gradTs8(ts *float32, n int, x int32, a, b, vv float32, radial bool)

// gradPolar8 takes n positions, a multiple of 8; mode bit 0 is conic,
// bit 1 that kb and k apply, kb being k*bias.
//
//go:noescape
func gradPolar8(ts *float32, n int, x int32, a, b, c, d, kb, k float32, mode uint32)

// coverMask8 takes n pixels, a multiple of 8.
//
//go:noescape
func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32)

// fullRun16 takes n of at least 16.
//
//go:noescape
func fullRun16(cov *byte, n int) int

// gaussLines4 takes l lanes, a multiple of 4 up to 32; plen and qlen are
// the bytes of the first two rings and of the third.
//
//go:noescape
func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32)

// gaussBlock16 blurs 16 lanes in 4 groups of 4 adjacent ones, gstride
// apart; ring is cleared, and plen and qlen are the bytes of the first
// two rings and of the third, 64 a slot.
//
//go:noescape
func gaussBlock16(dst, src *byte, step, gstride, n, border int, ring *uint32, plen, qlen int, half, factor uint32)
