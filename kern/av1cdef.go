package kern

import "math/bits"

// AV1CdefUnavailable marks a sample of AV1Cdef's tmp outside the frame, as
// dav1d's padding does (INT16_MIN): it neither adds to the filter nor
// bounds its result.
const AV1CdefUnavailable = -32768

// AV1CdefStride is the distance between the rows of AV1Cdef's tmp.
const AV1CdefStride = 12

// av1CdefOff is Cdef_Directions of the AV1 specification as offsets in a
// block AV1CdefStride wide.
var av1CdefOff = [8][2]int{
	{-1*AV1CdefStride + 1, -2*AV1CdefStride + 2},
	{1, -1*AV1CdefStride + 2},
	{1, 2},
	{1, 1*AV1CdefStride + 2},
	{1*AV1CdefStride + 1, 2*AV1CdefStride + 2},
	{1 * AV1CdefStride, 2*AV1CdefStride + 1},
	{1 * AV1CdefStride, 2 * AV1CdefStride},
	{1 * AV1CdefStride, 2*AV1CdefStride - 1},
}

// AV1Cdef is the CDEF filter process of the AV1 specification (7.15.3)
// for a w×h block of an 8-bit plane, w and h 4 or 8, as dav1d's
// cdef_filter_block_c computes it. tmp holds the block, its first sample
// at tmp[2*AV1CdefStride+2], and the two samples around it, as dav1d's
// padding gathers them, with AV1CdefUnavailable outside the frame. The
// filtered block goes to dst[do:], rows ds apart. priStr and secStr are
// the strengths, damping the plane's, dir the direction.
func AV1Cdef(dst []byte, do, ds int, tmp *[144]int16, w, h, priStr, secStr, damping, dir int) {
	if w != 4 && w != 8 || h != 4 && h != 8 || uint(dir) > 7 || uint(priStr) > 15 || uint(secStr) > 4 ||
		damping < 2 || damping > 6 || !av1Inside(len(dst), do, ds, w, h, 0, 0, 0, 0) {
		panic("kern: AV1Cdef arguments")
	}
	if av1Asm() {
		priShift, secShift := av1CdefShifts(priStr, secStr, damping)
		pri := uint64(priStr) | uint64(priShift)<<16 | 4<<32 | 2<<48
		if priStr&1 != 0 {
			pri = uint64(priStr) | uint64(priShift)<<16 | 3<<32 | 3<<48
		}
		sec := uint64(secStr) | uint64(secShift)<<16
		off := [6]int{
			2 * av1CdefOff[dir][0], 2 * av1CdefOff[dir][1],
			2 * av1CdefOff[(dir+6)&7][0], 2 * av1CdefOff[(dir+6)&7][1],
			2 * av1CdefOff[(dir+2)&7][0], 2 * av1CdefOff[(dir+2)&7][1],
		}
		av1Cdef8(&dst[do], ds, &tmp[2*AV1CdefStride+2], w, h, &off, pri, sec)
		return
	}
	av1CdefRef(dst, do, ds, tmp, w, h, priStr, secStr, damping, dir)
}

// av1CdefShifts gives the dampings of 7.15.3 adjusted for the strengths.
func av1CdefShifts(priStr, secStr, damping int) (priShift, secShift int) {
	if priStr != 0 {
		priShift = max(0, damping-(bits.Len(uint(priStr))-1))
	}
	if secStr != 0 {
		secShift = max(0, damping-(bits.Len(uint(secStr))-1))
	}
	return
}

func av1CdefRef(dst []byte, do, ds int, tmp *[144]int16, w, h, priStr, secStr, damping, dir int) {
	priShift, secShift := av1CdefShifts(priStr, secStr, damping)
	priTap0, priTap1 := 4, 2
	if priStr&1 != 0 {
		priTap0, priTap1 = 3, 3
	}
	p0, p1 := av1CdefOff[dir][0], av1CdefOff[dir][1]
	s00, s01 := av1CdefOff[(dir+6)&7][0], av1CdefOff[(dir+6)&7][1]
	s10, s11 := av1CdefOff[(dir+2)&7][0], av1CdefOff[(dir+2)&7][1]
	for i := range h {
		out := dst[do+i*ds:][:w]
		for j := range out {
			c := (i+2)*AV1CdefStride + j + 2
			x := int(tmp[c])
			sum, mx, mn := 0, x, x
			tap := func(o, str, shift, t int) {
				p := int(tmp[c+o])
				if p == AV1CdefUnavailable {
					return
				}
				sum += t * av1Constrain(p-x, str, shift)
				mx = max(mx, p)
				mn = min(mn, p)
			}
			tap(p0, priStr, priShift, priTap0)
			tap(-p0, priStr, priShift, priTap0)
			tap(p1, priStr, priShift, priTap1)
			tap(-p1, priStr, priShift, priTap1)
			tap(s00, secStr, secShift, 2)
			tap(-s00, secStr, secShift, 2)
			tap(s10, secStr, secShift, 2)
			tap(-s10, secStr, secShift, 2)
			tap(s01, secStr, secShift, 1)
			tap(-s01, secStr, secShift, 1)
			tap(s11, secStr, secShift, 1)
			tap(-s11, secStr, secShift, 1)
			neg := 0
			if sum < 0 {
				neg = 1
			}
			out[j] = byte(min(max(x+(8+sum-neg)>>4, mn), mx))
		}
	}
}

// av1Constrain is constrain of 7.15.3 with the damping adjusted.
func av1Constrain(diff, threshold, shift int) int {
	ad := diff
	if ad < 0 {
		ad = -ad
	}
	v := min(ad, max(0, threshold-ad>>shift))
	if diff < 0 {
		return -v
	}
	return v
}

// AV1CdefDir is the CDEF direction process of the AV1 specification
// (7.15.2) for the 8×8 block of an 8-bit plane at src[so:], rows ss
// apart, as dav1d's cdef_find_dir_c computes it: the direction whose
// lines best fit the block and how much better it fits than the
// direction across it.
func AV1CdefDir(src []byte, so, ss int) (dir, variance int) {
	if !av1Inside(len(src), so, ss, 8, 8, 0, 0, 0, 0) {
		panic("kern: AV1CdefDir arguments")
	}
	var cost [8]int32
	if av1Asm() {
		av1CdefCost(&src[so], ss, &cost)
	} else {
		av1CdefCostRef(src[so:], ss, &cost)
	}
	best := int32(0)
	for d, c := range cost {
		if c > best {
			best, dir = c, d
		}
	}
	return dir, int(best-cost[(dir+4)&7]) >> 10
}

// av1CdefDiv is Div_Table of the specification.
var av1CdefDiv = [9]int32{0, 840, 420, 280, 210, 168, 140, 120, 105}

// av1CdefCostRef gives the cost of each of the eight directions of
// 7.15.2 for the block at src, rows ss apart.
func av1CdefCostRef(src []byte, ss int, cost *[8]int32) {
	var partial [8][15]int32
	for i := range 8 {
		row := src[i*ss : i*ss+8]
		for j, v := range row {
			x := int32(v) - 128
			partial[0][i+j] += x
			partial[1][i+j/2] += x
			partial[2][i] += x
			partial[3][3+i-j/2] += x
			partial[4][7+i-j] += x
			partial[5][3-i/2+j] += x
			partial[6][j] += x
			partial[7][i/2+j] += x
		}
	}
	*cost = [8]int32{}
	for i := range 8 {
		cost[2] += partial[2][i] * partial[2][i]
		cost[6] += partial[6][i] * partial[6][i]
	}
	cost[2] *= av1CdefDiv[8]
	cost[6] *= av1CdefDiv[8]
	for i := range 7 {
		d := av1CdefDiv[i+1]
		cost[0] += (partial[0][i]*partial[0][i] + partial[0][14-i]*partial[0][14-i]) * d
		cost[4] += (partial[4][i]*partial[4][i] + partial[4][14-i]*partial[4][14-i]) * d
	}
	cost[0] += partial[0][7] * partial[0][7] * av1CdefDiv[8]
	cost[4] += partial[4][7] * partial[4][7] * av1CdefDiv[8]
	for i := 1; i < 8; i += 2 {
		for j := range 5 {
			cost[i] += partial[i][3+j] * partial[i][3+j]
		}
		cost[i] *= av1CdefDiv[8]
		for j := range 3 {
			cost[i] += (partial[i][j]*partial[i][j] + partial[i][10-j]*partial[i][10-j]) * av1CdefDiv[2*j+2]
		}
	}
}
