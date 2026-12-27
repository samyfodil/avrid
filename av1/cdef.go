package av1

import (
	"math/bits"

	"github.com/samyfodil/avrid/kern"
)

// cdefInput is the decoder state the CDEF process (7.15) reads besides the
// sample planes.
type cdefInput struct {
	params *Cdef

	// idx is cdef_idx of each 64x64 luma block, -1 when off: the block
	// holding the 4x4 block (r, c) is idx[(r>>4)*idxStride+c>>4].
	idx       []int8
	idxStride int

	// skips is Skips[r][c] of each 4x4 luma block at skips[r*miCols+c].
	skips []bool

	miRows, miCols int
	subX, subY     int
	bitDepth       int
	numPlanes      int
}

// cdefUnavailable marks a sample outside the frame in the block's
// neighbourhood, where cdef_get_at sets CdefAvailable to 0.
const cdefUnavailable = -1 << 30

// cdefFrame is the CDEF process (7.15). It reads the deblocked planes src
// (CurrFrame) and writes dst (CdefFrame), both covering the MI-aligned area
// of miCols*4 by miRows*4 luma samples (chroma (miCols*4)>>subX by
// (miRows*4)>>subY). dst must not alias src.
func cdefFrame[T pixel](dst [3][]T, dstStride [3]int, src [3][]T, srcStride [3]int, in *cdefInput) {
	lumaW, lumaH := in.miCols*4, in.miRows*4
	for p := range in.numPlanes {
		sx, sy := 0, 0
		if p > 0 {
			sx, sy = in.subX, in.subY
		}
		postCopy(dst[p], dstStride[p], src[p], srcStride[p], lumaW>>sx, lumaH>>sy)
	}
	c := in.params
	coeffShift := in.bitDepth - 8
	cw, ch := lumaW>>in.subX, lumaH>>in.subY
	bw, bh := 8>>in.subX, 8>>in.subY
	var tmp [144]int16
	for r := 0; r < in.miRows; r += 2 {
		sk0 := in.skips[r*in.miCols:]
		sk1 := in.skips[(r+1)*in.miCols:]
		idxRow := in.idx[(r>>4)*in.idxStride:]
		for col := 0; col < in.miCols; col += 2 {
			idx := int(idxRow[col>>4])
			if idx < 0 {
				continue
			}
			if sk0[col] && sk1[col] && sk0[col+1] && sk1[col+1] {
				continue
			}
			x0, y0 := col*4, r*4
			yDir, variance := cdefDirection(src[0], srcStride[0], x0, y0, in.bitDepth)

			priStr := c.YPri[idx] << coeffShift
			secStr := c.YSec[idx] << coeffShift
			dir := 0
			if priStr != 0 {
				dir = yDir
			}
			if variance == 0 {
				priStr = 0
			} else {
				varStr := 0
				if variance>>6 != 0 {
					varStr = min(bits.Len(uint(variance>>6))-1, 12)
				}
				priStr = (priStr*(4+varStr) + 8) >> 4
			}
			if priStr|secStr != 0 {
				cdefBlock(dst[0], dstStride[0], src[0], srcStride[0], x0, y0, 8, 8, lumaW, lumaH,
					priStr, secStr, c.Damping+coeffShift, dir, coeffShift, &tmp)
			}
			if in.numPlanes == 1 {
				continue
			}
			priStr = c.UVPri[idx] << coeffShift
			secStr = c.UVSec[idx] << coeffShift
			if priStr|secStr == 0 {
				continue
			}
			dir = 0
			if priStr != 0 {
				dir = int(cdefUvDir[in.subX][in.subY][yDir])
			}
			cx, cy := x0>>in.subX, y0>>in.subY
			for p := 1; p < 3; p++ {
				cdefBlock(dst[p], dstStride[p], src[p], srcStride[p], cx, cy, bw, bh, cw, ch,
					priStr, secStr, c.Damping+coeffShift-1, dir, coeffShift, &tmp)
			}
		}
	}
}

// cdefDirection is the CDEF direction process (7.15.2) for the 8x8 luma
// block at (x0, y0): the block's direction and variance.
func cdefDirection[T pixel](src []T, stride, x0, y0, bitDepth int) (yDir, variance int) {
	if bytePixels[T]() {
		return kern.AV1CdefDir(asBytes(src), y0*stride+x0, stride)
	}
	var cost [8]int
	var partial [8][15]int
	shift := bitDepth - 8
	for i := range 8 {
		row := src[(y0+i)*stride+x0:]
		for j := range 8 {
			x := int(row[j])>>shift - 128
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
	for i := range 8 {
		cost[2] += partial[2][i] * partial[2][i]
		cost[6] += partial[6][i] * partial[6][i]
	}
	cost[2] *= int(divTable[8])
	cost[6] *= int(divTable[8])
	for i := range 7 {
		d := int(divTable[i+1])
		cost[0] += (partial[0][i]*partial[0][i] + partial[0][14-i]*partial[0][14-i]) * d
		cost[4] += (partial[4][i]*partial[4][i] + partial[4][14-i]*partial[4][14-i]) * d
	}
	cost[0] += partial[0][7] * partial[0][7] * int(divTable[8])
	cost[4] += partial[4][7] * partial[4][7] * int(divTable[8])
	for i := 1; i < 8; i += 2 {
		for j := range 5 {
			cost[i] += partial[i][3+j] * partial[i][3+j]
		}
		cost[i] *= int(divTable[8])
		for j := range 3 {
			cost[i] += (partial[i][j]*partial[i][j] + partial[i][10-j]*partial[i][10-j]) * int(divTable[2*j+2])
		}
	}
	bestCost := 0
	for i := range 8 {
		if cost[i] > bestCost {
			bestCost = cost[i]
			yDir = i
		}
	}
	return yDir, (bestCost - cost[(yDir+4)&7]) >> 10
}

// cdefBlock filters a block as cdefFilter does, 8-bit samples through
// kern.AV1Cdef.
func cdefBlock[T pixel](dst []T, dstStride int, src []T, srcStride int, x0, y0, w, h, planeW, planeH, priStr, secStr, damping, dir, coeffShift int, tmp *[144]int16) {
	if !bytePixels[T]() {
		cdefFilter(dst, dstStride, src, srcStride, x0, y0, w, h, planeW, planeH, priStr, secStr, damping, dir, coeffShift)
		return
	}
	const bs = kern.AV1CdefStride
	if x0 >= 2 && y0 >= 2 && x0+w+2 <= planeW && y0+h+2 <= planeH {
		for i := range h + 4 {
			s := src[(y0+i-2)*srcStride+x0-2:][:w+4]
			row := tmp[i*bs:][:w+4]
			for j, v := range s {
				row[j] = int16(v)
			}
		}
	} else {
		for i := range h + 4 {
			y := y0 + i - 2
			row := tmp[i*bs:][:w+4]
			if y < 0 || y >= planeH {
				for j := range row {
					row[j] = kern.AV1CdefUnavailable
				}
				continue
			}
			s := src[y*srcStride:]
			for j := range row {
				if x := x0 + j - 2; x < 0 || x >= planeW {
					row[j] = kern.AV1CdefUnavailable
				} else {
					row[j] = int16(s[x])
				}
			}
		}
	}
	kern.AV1Cdef(asBytes(dst), y0*dstStride+x0, dstStride, tmp, w, h, priStr, secStr, damping, dir)
}

// cdefFilter is the CDEF filter process (7.15.3) for the w by h block at
// (x0, y0) of a plane whose MI-aligned area is planeW by planeH: samples
// outside it are unavailable, as is_inside_filter_region has it. Like
// dav1d's cdef_filter_block_c, it first gathers the block and a 2-sample
// border.
func cdefFilter[T pixel](dst []T, dstStride int, src []T, srcStride int, x0, y0, w, h, planeW, planeH, priStr, secStr, damping, dir, coeffShift int) {
	const bs = 12
	var buf [bs * bs]int32
	for i := range h + 4 {
		y := y0 + i - 2
		row := buf[i*bs : i*bs+w+4]
		if y < 0 || y >= planeH {
			for j := range row {
				row[j] = cdefUnavailable
			}
			continue
		}
		s := src[y*srcStride:]
		for j := range row {
			x := x0 + j - 2
			if x < 0 || x >= planeW {
				row[j] = cdefUnavailable
			} else {
				row[j] = int32(s[x])
			}
		}
	}

	priDamp, secDamp := 0, 0
	if priStr != 0 {
		priDamp = max(0, damping-(bits.Len(uint(priStr))-1))
	}
	if secStr != 0 {
		secDamp = max(0, damping-(bits.Len(uint(secStr))-1))
	}
	tap := (priStr >> coeffShift) & 1
	var priOff, sec0Off, sec1Off [2]int
	var priTap, secTap [2]int
	for k := range 2 {
		d := &cdefDirections[dir][k]
		priOff[k] = int(d[0])*bs + int(d[1])
		d = &cdefDirections[(dir-2)&7][k]
		sec0Off[k] = int(d[0])*bs + int(d[1])
		d = &cdefDirections[(dir+2)&7][k]
		sec1Off[k] = int(d[0])*bs + int(d[1])
		priTap[k] = int(cdefPriTaps[tap][k])
		secTap[k] = int(cdefSecTaps[tap][k])
	}

	for i := range h {
		out := dst[(y0+i)*dstStride+x0:]
		for j := range w {
			c := (i+2)*bs + j + 2
			x := int(buf[c])
			sum, mx, mn := 0, x, x
			for k := range 2 {
				for _, o := range [2]int{priOff[k], -priOff[k]} {
					p := int(buf[c+o])
					if p == cdefUnavailable {
						continue
					}
					sum += priTap[k] * cdefConstrain(p-x, priStr, priDamp)
					mx = max(mx, p)
					mn = min(mn, p)
				}
				for _, o := range [4]int{sec0Off[k], -sec0Off[k], sec1Off[k], -sec1Off[k]} {
					p := int(buf[c+o])
					if p == cdefUnavailable {
						continue
					}
					sum += secTap[k] * cdefConstrain(p-x, secStr, secDamp)
					mx = max(mx, p)
					mn = min(mn, p)
				}
			}
			neg := 0
			if sum < 0 {
				neg = 1
			}
			out[j] = T(min(max(x+(8+sum-neg)>>4, mn), mx))
		}
	}
}

// cdefConstrain is constrain of 7.15.3 with dampingAdj precomputed.
func cdefConstrain(diff, threshold, dampingAdj int) int {
	if threshold == 0 {
		return 0
	}
	ad := diff
	if ad < 0 {
		ad = -ad
	}
	v := min(ad, max(0, threshold-ad>>dampingAdj))
	if diff < 0 {
		return -v
	}
	return v
}

// postCopy copies a w by h area of samples.
func postCopy[T pixel](dst []T, dstStride int, src []T, srcStride int, w, h int) {
	for y := range h {
		copy(dst[y*dstStride:y*dstStride+w], src[y*srcStride:y*srcStride+w])
	}
}
