package kern

const gaussAsm = true

// gaussLines4 takes l lanes, a multiple of 4 up to 32; plen and qlen are
// the bytes of the first two rings and of the third.
//
//go:noescape
func gaussLines4(dst, src *byte, n, step, l, border int, ring *uint32, plen, qlen int, sc *gaussScratch, factor uint32)
