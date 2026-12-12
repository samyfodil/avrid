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

// coverMask8 takes n pixels, a multiple of 8.
//
//go:noescape
func coverMask8(mask *byte, acc *uint16, cov *float32, n int, k *[4]float32)

// gaussLines4 takes l lanes, a multiple of 4 up to 32; plen and qlen are
// the bytes of the first two rings and of the third.
//
//go:noescape
func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32)
