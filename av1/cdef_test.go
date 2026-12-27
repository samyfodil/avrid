package av1

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// cdefRef is a literal transcription of the CDEF process (7.15).
type cdefRef struct {
	curr, cdef [3][][]int
	skips      [][]bool // Skips[MiRows][MiCols]
	cdefIdx    [][]int  // cdef_idx[MiRows][MiCols]

	miRows, miCols, subX, subY, bitDepth, numPlanes int

	cdefDamping                        int
	yPri, ySec, uvPri, uvSec           [8]int
	cdefBits                           int
	cdefAvailable                      bool
	dirSeen                            [8]int
	skipped, off, clipped, uvDirMapped int
}

func (s *cdefRef) run() {
	step4 := 2
	cdefSize4 := 16
	cdefMask4 := ^(cdefSize4 - 1)
	for r := 0; r < s.miRows; r += step4 {
		for c := 0; c < s.miCols; c += step4 {
			baseR := r & cdefMask4
			baseC := c & cdefMask4
			idx := s.cdefIdx[baseR][baseC]
			s.block(r, c, idx)
		}
	}
}

func (s *cdefRef) block(r, c, idx int) {
	startY := r * 4
	endY := startY + 4*2
	startX := c * 4
	endX := startX + 4*2
	for y := startY; y < endY; y++ {
		for x := startX; x < endX; x++ {
			s.cdef[0][y][x] = s.curr[0][y][x]
		}
	}
	if s.numPlanes > 1 {
		startY >>= s.subY
		endY >>= s.subY
		startX >>= s.subX
		endX >>= s.subX
		for y := startY; y < endY; y++ {
			for x := startX; x < endX; x++ {
				s.cdef[1][y][x] = s.curr[1][y][x]
				s.cdef[2][y][x] = s.curr[2][y][x]
			}
		}
	}
	if idx == -1 {
		s.off++
		return
	}
	coeffShift := s.bitDepth - 8
	skip := s.skips[r][c] && s.skips[r+1][c] && s.skips[r][c+1] && s.skips[r+1][c+1]
	if skip {
		s.skipped++
		return
	}
	yDir, variance := s.direction(r, c)
	s.dirSeen[yDir]++
	priStr := s.yPri[idx] << coeffShift
	secStr := s.ySec[idx] << coeffShift
	dir := yDir
	if priStr == 0 {
		dir = 0
	}
	varStr := 0
	if variance>>6 != 0 {
		varStr = min(refFloorLog2(variance>>6), 12)
	}
	if variance != 0 {
		priStr = (priStr*(4+varStr) + 8) >> 4
	} else {
		priStr = 0
	}
	damping := s.cdefDamping + coeffShift
	s.filter(0, r, c, priStr, secStr, damping, dir)
	if s.numPlanes == 1 {
		return
	}
	priStr = s.uvPri[idx] << coeffShift
	secStr = s.uvSec[idx] << coeffShift
	dir = refCdefUvDir[s.subX][s.subY][yDir]
	if dir != yDir {
		s.uvDirMapped++
	}
	if priStr == 0 {
		dir = 0
	}
	damping = s.cdefDamping + coeffShift - 1
	s.filter(1, r, c, priStr, secStr, damping, dir)
	s.filter(2, r, c, priStr, secStr, damping, dir)
}

func (s *cdefRef) direction(r, c int) (yDir, variance int) {
	var cost [8]int
	var partial [8][15]int
	bestCost := 0
	x0 := c << 2
	y0 := r << 2
	for i := 0; i < 8; i++ {
		for j := 0; j < 8; j++ {
			x := (s.curr[0][y0+i][x0+j] >> (s.bitDepth - 8)) - 128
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
	div := [9]int{0, 840, 420, 280, 210, 168, 140, 120, 105}
	for i := 0; i < 8; i++ {
		cost[2] += partial[2][i] * partial[2][i]
		cost[6] += partial[6][i] * partial[6][i]
	}
	cost[2] *= div[8]
	cost[6] *= div[8]
	for i := 0; i < 7; i++ {
		cost[0] += (partial[0][i]*partial[0][i] + partial[0][14-i]*partial[0][14-i]) * div[i+1]
		cost[4] += (partial[4][i]*partial[4][i] + partial[4][14-i]*partial[4][14-i]) * div[i+1]
	}
	cost[0] += partial[0][7] * partial[0][7] * div[8]
	cost[4] += partial[4][7] * partial[4][7] * div[8]
	for i := 1; i < 8; i += 2 {
		for j := 0; j < 4+1; j++ {
			cost[i] += partial[i][3+j] * partial[i][3+j]
		}
		cost[i] *= div[8]
		for j := 0; j < 4-1; j++ {
			cost[i] += (partial[i][j]*partial[i][j] + partial[i][10-j]*partial[i][10-j]) * div[2*j+2]
		}
	}
	for i := 0; i < 8; i++ {
		if cost[i] > bestCost {
			bestCost = cost[i]
			yDir = i
		}
	}
	variance = (bestCost - cost[(yDir+4)&7]) >> 10
	return yDir, variance
}

var refCdefUvDir = [2][2][8]int{
	{{0, 1, 2, 3, 4, 5, 6, 7}, {1, 2, 2, 2, 3, 4, 6, 0}},
	{{7, 0, 2, 4, 5, 6, 6, 6}, {0, 1, 2, 3, 4, 5, 6, 7}},
}

var refCdefPriTaps = [2][2]int{{4, 2}, {3, 3}}
var refCdefSecTaps = [2][2]int{{2, 1}, {2, 1}}
var refCdefDirections = [8][2][2]int{
	{{-1, 1}, {-2, 2}},
	{{0, 1}, {-1, 2}},
	{{0, 1}, {0, 2}},
	{{0, 1}, {1, 2}},
	{{1, 1}, {2, 2}},
	{{1, 0}, {2, 1}},
	{{1, 0}, {2, 0}},
	{{1, 0}, {2, -1}},
}

func (s *cdefRef) filter(plane, r, c, priStr, secStr, damping, dir int) {
	coeffShift := s.bitDepth - 8
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = s.subX, s.subY
	}
	x0 := (c * 4) >> subX
	y0 := (r * 4) >> subY
	w := 8 >> subX
	h := 8 >> subY
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			sum := 0
			x := s.curr[plane][y0+i][x0+j]
			mx := x
			mn := x
			for k := 0; k < 2; k++ {
				for sign := -1; sign <= 1; sign += 2 {
					p := s.getAt(plane, x0, y0, i, j, dir, k, sign, subX, subY)
					if s.cdefAvailable {
						sum += refCdefPriTaps[(priStr>>coeffShift)&1][k] * refConstrain(p-x, priStr, damping)
						mx = max(p, mx)
						mn = min(p, mn)
					}
					for dirOff := -2; dirOff <= 2; dirOff += 4 {
						s0 := s.getAt(plane, x0, y0, i, j, (dir+dirOff)&7, k, sign, subX, subY)
						if s.cdefAvailable {
							sum += refCdefSecTaps[(priStr>>coeffShift)&1][k] * refConstrain(s0-x, secStr, damping)
							mx = max(s0, mx)
							mn = min(s0, mn)
						}
					}
				}
			}
			lt := 0
			if sum < 0 {
				lt = 1
			}
			v := x + ((8 + sum - lt) >> 4)
			if v < mn || v > mx {
				s.clipped++
			}
			s.cdef[plane][y0+i][x0+j] = refClip3(mn, mx, v)
		}
	}
}

func refConstrain(diff, threshold, damping int) int {
	if threshold == 0 {
		return 0
	}
	dampingAdj := max(0, damping-refFloorLog2(threshold))
	sign := 1
	if diff < 0 {
		sign = -1
	}
	ad := diff * sign
	return sign * refClip3(0, ad, threshold-(ad>>dampingAdj))
}

func (s *cdefRef) getAt(plane, x0, y0, i, j, dir, k, sign, subX, subY int) int {
	y := y0 + i + sign*refCdefDirections[dir][k][0]
	x := x0 + j + sign*refCdefDirections[dir][k][1]
	candidateR := (y << subY) >> 2
	candidateC := (x << subX) >> 2
	if s.insideFilterRegion(candidateR, candidateC) {
		s.cdefAvailable = true
		return s.curr[plane][y][x]
	}
	s.cdefAvailable = false
	return 0
}

func (s *cdefRef) insideFilterRegion(candidateR, candidateC int) bool {
	colStart := 0
	colEnd := s.miCols
	rowStart := 0
	rowEnd := s.miRows
	return candidateC >= colStart && candidateC < colEnd && candidateR >= rowStart && candidateR < rowEnd
}

// randomCdefRef draws a frame of miRows by miCols 4x4 blocks with random
// samples, skips, cdef_idx and CDEF parameters.
func randomCdefRef(rng *rand.Rand, miRows, miCols int, l layout, bd int) *cdefRef {
	s := &cdefRef{miRows: miRows, miCols: miCols, subX: l.subX, subY: l.subY, bitDepth: bd, numPlanes: l.planes}
	pmax := 1<<bd - 1
	for p := range l.planes {
		sx, sy := 0, 0
		if p > 0 {
			sx, sy = l.subX, l.subY
		}
		s.curr[p] = newRef((miCols*4)>>sx, (miRows*4)>>sy)
		s.cdef[p] = newRef((miCols*4)>>sx, (miRows*4)>>sy)
		fillPattern(rng, s.curr[p], pmax)
	}
	skipRate := rng.IntN(4)
	s.skips = make([][]bool, miRows)
	for r := range s.skips {
		s.skips[r] = make([]bool, miCols)
		for c := range s.skips[r] {
			s.skips[r][c] = rng.IntN(4) < skipRate
		}
	}
	s.cdefDamping = 3 + rng.IntN(4)
	s.cdefBits = rng.IntN(4)
	secs := [4]int{0, 1, 2, 4}
	for i := range 1 << s.cdefBits {
		s.yPri[i] = rng.IntN(16)
		s.ySec[i] = secs[rng.IntN(4)]
		s.uvPri[i] = rng.IntN(16)
		s.uvSec[i] = secs[rng.IntN(4)]
	}
	s.cdefIdx = make([][]int, miRows)
	for r := range s.cdefIdx {
		s.cdefIdx[r] = make([]int, miCols)
	}
	for r := 0; r < miRows; r += 16 {
		for c := 0; c < miCols; c += 16 {
			v := rng.IntN(1<<s.cdefBits+1) - 1
			for y := r; y < min(r+16, miRows); y++ {
				for x := c; x < min(c+16, miCols); x++ {
					s.cdefIdx[y][x] = v
				}
			}
		}
	}
	return s
}

// input describes s to cdefFrame.
func (s *cdefRef) input(in *cdefInput) {
	in.params = &Cdef{Damping: s.cdefDamping, Bits: s.cdefBits, YPri: s.yPri, YSec: s.ySec, UVPri: s.uvPri, UVSec: s.uvSec}
	in.idxStride = (s.miCols+15)>>4 + 1
	in.idx = make([]int8, ((s.miRows+15)>>4)*in.idxStride)
	for r := 0; r < s.miRows; r += 16 {
		for c := 0; c < s.miCols; c += 16 {
			in.idx[(r>>4)*in.idxStride+c>>4] = int8(s.cdefIdx[r][c])
		}
	}
	in.skips = make([]bool, s.miRows*s.miCols)
	for r := range s.miRows {
		for c := range s.miCols {
			in.skips[r*s.miCols+c] = s.skips[r][c]
		}
	}
	in.miRows, in.miCols = s.miRows, s.miCols
	in.subX, in.subY = s.subX, s.subY
	in.bitDepth, in.numPlanes = s.bitDepth, s.numPlanes
}

func testCdef[T pixel](t *testing.T, seed uint64, bd int) {
	rng := rand.New(rand.NewPCG(seed, uint64(bd)))
	var dirSeen [8]int
	var skipped, off, clipped, uvMapped [4]int
	pmax := 1<<bd - 1
	for iter := range 120 {
		li := iter % len(layouts)
		l := layouts[li]
		miRows := 2 + 2*rng.IntN(24)
		miCols := 2 + 2*rng.IntN(24)
		s := randomCdefRef(rng, miRows, miCols, l, bd)
		s.run()
		for i, n := range s.dirSeen {
			dirSeen[i] += n
		}
		skipped[li] += s.skipped
		off[li] += s.off
		clipped[li] += s.clipped
		uvMapped[li] += s.uvDirMapped

		var in cdefInput
		s.input(&in)
		var src, dst [3][]T
		var ss, ds [3]int
		for p := range l.planes {
			w := len(s.curr[p][0])
			ss[p] = w + rng.IntN(9)
			ds[p] = w + rng.IntN(9)
			src[p] = toPix[T](rng, s.curr[p], ss[p], pmax)
			dst[p] = make([]T, len(s.curr[p])*ds[p])
		}
		cdefFrame(dst, ds, src, ss, &in)
		for p := range l.planes {
			if !comparePlane(t, fmt.Sprintf("iter %d %v %d-bit %dx%d mi plane %d", iter, l, bd, miCols, miRows, p), dst[p], ds[p], s.cdef[p]) {
				return
			}
		}
	}
	for i, n := range dirSeen {
		if n == 0 {
			t.Errorf("direction %d never occurred", i)
		}
	}
	for li, l := range layouts {
		if skipped[li] == 0 || off[li] == 0 || clipped[li] == 0 {
			t.Errorf("%v: %d skipped, %d off, %d clipped blocks: a path is not exercised", l, skipped[li], off[li], clipped[li])
		}
		if l.String() == "422" && uvMapped[li] == 0 {
			t.Errorf("4:2:2 chroma direction mapping never changed a direction")
		}
	}
}

func TestCdef8(t *testing.T)       { testCdef[uint8](t, 1, 8) }
func TestCdef10(t *testing.T)      { testCdef[uint16](t, 2, 10) }
func TestCdef12(t *testing.T)      { testCdef[uint16](t, 3, 12) }
func TestCdef8HighBd(t *testing.T) { testCdef[uint16](t, 4, 8) }

// TestCdefStrengths sweeps every primary and secondary strength and damping
// on a small frame so each 8x8 block touches a frame border.
func TestCdefStrengths(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 5))
	for _, bd := range []int{8, 10, 12} {
		pmax := 1<<bd - 1
		for pri := range 16 {
			for _, sec := range []int{0, 1, 2, 4} {
				for damping := 3; damping <= 6; damping++ {
					l := layouts[(pri+damping)%len(layouts)]
					s := randomCdefRef(rng, 4, 6, l, bd)
					s.cdefDamping = damping
					s.cdefBits = 0
					s.yPri[0], s.ySec[0] = pri, sec
					s.uvPri[0], s.uvSec[0] = 15-pri, sec
					for r := range s.cdefIdx {
						for c := range s.cdefIdx[r] {
							s.cdefIdx[r][c] = 0
						}
					}
					s.run()
					var in cdefInput
					s.input(&in)
					var src, dst [3][]uint16
					var st [3]int
					for p := range l.planes {
						st[p] = len(s.curr[p][0])
						src[p] = toPix[uint16](rng, s.curr[p], st[p], pmax)
						dst[p] = make([]uint16, len(src[p]))
					}
					cdefFrame(dst, st, src, st, &in)
					for p := range l.planes {
						if !comparePlane(t, fmt.Sprintf("%d-bit %v pri %d sec %d damping %d plane %d", bd, l, pri, sec, damping, p), dst[p], st[p], s.cdef[p]) {
							return
						}
					}
				}
			}
		}
	}
}
