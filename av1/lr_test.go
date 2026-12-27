package av1

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// lrRef is a literal transcription of the loop restoration process (7.17).
type lrRef struct {
	upCurr, upCdef, lr [3][][]int

	frameHeight, upscaledWidth int
	subX, subY, bitDepth       int
	numPlanes                  int
	frameRestorationType       [3]int
	loopRestorationSize        [3]int
	units                      [3][]lrUnit // [unitRow*unitCols+unitCol]

	stripeStartY, stripeEndY, planeEndX, planeEndY int
	sgrSetSeen                                     [16]int
}

func refCountUnitsInFrame(unitSize, frameSize int) int {
	return max((frameSize+(unitSize>>1))/unitSize, 1)
}

func (s *lrRef) planeSub(plane int) (int, int) {
	if plane == 0 {
		return 0, 0
	}
	return s.subX, s.subY
}

func (s *lrRef) unitCols(plane int) int {
	subX, _ := s.planeSub(plane)
	return refCountUnitsInFrame(s.loopRestorationSize[plane], refRound2(s.upscaledWidth, subX))
}

func (s *lrRef) unitRows(plane int) int {
	_, subY := s.planeSub(plane)
	return refCountUnitsInFrame(s.loopRestorationSize[plane], refRound2(s.frameHeight, subY))
}

func (s *lrRef) run() {
	usesLr := false
	for plane := range s.numPlanes {
		s.lr[plane] = newRef(len(s.upCdef[plane][0]), len(s.upCdef[plane]))
		for y, row := range s.upCdef[plane] {
			copy(s.lr[plane][y], row)
		}
		if s.frameRestorationType[plane] != RestoreNone {
			usesLr = true
		}
	}
	if !usesLr {
		return
	}
	for y := 0; y < s.frameHeight; y += 4 {
		for x := 0; x < s.upscaledWidth; x += 4 {
			for plane := 0; plane < s.numPlanes; plane++ {
				if s.frameRestorationType[plane] != RestoreNone {
					row := y >> 2
					col := x >> 2
					s.block(plane, row, col)
				}
			}
		}
	}
}

func (s *lrRef) block(plane, row, col int) {
	lumaY := row * 4
	stripeNum := (lumaY + 8) / 64
	subX, subY := s.planeSub(plane)
	s.stripeStartY = (-8 + stripeNum*64) >> subY
	s.stripeEndY = s.stripeStartY + (64 >> subY) - 1
	unitSize := s.loopRestorationSize[plane]
	unitRows := refCountUnitsInFrame(unitSize, refRound2(s.frameHeight, subY))
	unitCols := refCountUnitsInFrame(unitSize, refRound2(s.upscaledWidth, subX))
	unitRow := min(unitRows-1, ((row*4+8)>>subY)/unitSize)
	unitCol := min(unitCols-1, ((col*4)>>subX)/unitSize)
	s.planeEndX = refRound2(s.upscaledWidth, subX) - 1
	s.planeEndY = refRound2(s.frameHeight, subY) - 1
	x := (col * 4) >> subX
	y := (row * 4) >> subY
	w := min(4>>subX, s.planeEndX-x+1)
	h := min(4>>subY, s.planeEndY-y+1)
	u := &s.units[plane][unitRow*unitCols+unitCol]
	switch u.typ {
	case RestoreWiener:
		s.wiener(plane, u, x, y, w, h)
	case RestoreSgrproj:
		s.selfGuided(plane, u, x, y, w, h)
	}
}

func (s *lrRef) selfGuided(plane int, u *lrUnit, x, y, w, h int) {
	set := u.sgrSet
	s.sgrSetSeen[set]++
	flt0 := s.boxFilter(plane, x, y, w, h, set, 0)
	flt1 := s.boxFilter(plane, x, y, w, h, set, 1)
	w0 := u.xqd[0]
	w1 := u.xqd[1]
	w2 := (1 << 7) - w0 - w1
	r0 := int(sgrParams[set][0])
	r1 := int(sgrParams[set][2])
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			uu := s.upCdef[plane][y+i][x+j] << 4
			v := w1 * uu
			if r0 != 0 {
				v += w0 * flt0[i][j]
			} else {
				v += w0 * uu
			}
			if r1 != 0 {
				v += w2 * flt1[i][j]
			} else {
				v += w2 * uu
			}
			sv := refRound2(v, 4+7)
			s.lr[plane][y+i][x+j] = refClip3(0, 1<<s.bitDepth-1, sv)
		}
	}
}

func (s *lrRef) boxFilter(plane, x, y, w, h, set, pass int) [][]int {
	r := int(sgrParams[set][pass*2+0])
	if r == 0 {
		return nil
	}
	eps := int(sgrParams[set][pass*2+1])
	A := newRef(w+2, h+2) // A[i+1][j+1]
	B := newRef(w+2, h+2)
	n := (2*r + 1) * (2*r + 1)
	n2e := n * n * eps
	sc := ((1 << 20) + n2e/2) / n2e
	for i := -1; i < h+1; i++ {
		for j := -1; j < w+1; j++ {
			a := 0
			b := 0
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					c := s.getSourceSample(plane, x+j+dx, y+i+dy)
					a += c * c
					b += c
				}
			}
			a = refRound2(a, 2*(s.bitDepth-8))
			d := refRound2(b, s.bitDepth-8)
			p := max(0, a*n-d*d)
			z := refRound2(p*sc, 20)
			var a2 int
			if z >= 255 {
				a2 = 256
			} else if z == 0 {
				a2 = 1
			} else {
				a2 = ((z << 8) + (z / 2)) / (z + 1)
			}
			oneOverN := ((1 << 12) + (n / 2)) / n
			b2 := ((1 << 8) - a2) * b * oneOverN
			A[i+1][j+1] = a2
			B[i+1][j+1] = refRound2(b2, 12)
		}
	}
	F := newRef(w, h)
	for i := 0; i < h; i++ {
		shift := 5
		if pass == 0 && (i&1) != 0 {
			shift = 4
		}
		for j := 0; j < w; j++ {
			a := 0
			b := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					var weight int
					if pass == 0 {
						if ((i + dy) & 1) != 0 {
							if dx == 0 {
								weight = 6
							} else {
								weight = 5
							}
						} else {
							weight = 0
						}
					} else {
						if dx == 0 || dy == 0 {
							weight = 4
						} else {
							weight = 3
						}
					}
					a += weight * A[i+dy+1][j+dx+1]
					b += weight * B[i+dy+1][j+dx+1]
				}
			}
			v := a*s.upCdef[plane][y+i][x+j] + b
			F[i][j] = refRound2(v, 8+shift-4)
		}
	}
	return F
}

func (s *lrRef) wiener(plane int, u *lrUnit, x, y, w, h int) {
	interRound0, interRound1 := 3, 11
	if s.bitDepth == 12 {
		interRound0 += 2
		interRound1 -= 2
	}
	vfilter := refWienerCoefficient(u.wiener[0])
	hfilter := refWienerCoefficient(u.wiener[1])
	offset := 1 << (s.bitDepth + 7 - interRound0 - 1)
	limit := (1 << (s.bitDepth + 1 + 7 - interRound0)) - 1
	intermediate := newRef(w, h+6)
	for r := 0; r < h+6; r++ {
		for c := 0; c < w; c++ {
			sum := 0
			for t := 0; t < 7; t++ {
				sum += hfilter[t] * s.getSourceSample(plane, x+c+t-3, y+r-3)
			}
			v := refRound2(sum, interRound0)
			intermediate[r][c] = refClip3(-offset, limit-offset, v)
		}
	}
	for r := 0; r < h; r++ {
		for c := 0; c < w; c++ {
			sum := 0
			for t := 0; t < 7; t++ {
				sum += vfilter[t] * intermediate[r+t][c]
			}
			v := refRound2(sum, interRound1)
			s.lr[plane][y+r][x+c] = refClip3(0, 1<<s.bitDepth-1, v)
		}
	}
}

func refWienerCoefficient(coeff [3]int) [7]int {
	var filter [7]int
	filter[3] = 128
	for i := 0; i < 3; i++ {
		c := coeff[i]
		filter[i] = c
		filter[6-i] = c
		filter[3] -= 2 * c
	}
	return filter
}

func (s *lrRef) getSourceSample(plane, x, y int) int {
	x = min(s.planeEndX, x)
	x = max(0, x)
	y = min(s.planeEndY, y)
	y = max(0, y)
	if y < s.stripeStartY {
		y = max(s.stripeStartY-2, y)
		return s.upCurr[plane][y][x]
	} else if y > s.stripeEndY {
		y = min(s.stripeEndY+2, y)
		return s.upCurr[plane][y][x]
	}
	return s.upCdef[plane][y][x]
}

var (
	sgrXqdMin = [2]int{-96, -32}
	sgrXqdMax = [2]int{31, 95}
)

// randomLrParams draws the frame restoration types, unit sizes and units
// of s as lr_params and read_lr_unit could produce them.
func randomLrParams(rng *rand.Rand, s *lrRef) {
	unitShift := rng.IntN(3)
	s.loopRestorationSize[0] = 256 >> (2 - unitShift)
	uvShift := 0
	if s.subX != 0 && s.subY != 0 {
		uvShift = rng.IntN(2)
	}
	s.loopRestorationSize[1] = s.loopRestorationSize[0] >> uvShift
	s.loopRestorationSize[2] = s.loopRestorationSize[1]
	for plane := range s.numPlanes {
		s.frameRestorationType[plane] = rng.IntN(4)
		s.units[plane] = make([]lrUnit, s.unitRows(plane)*s.unitCols(plane))
		for i := range s.units[plane] {
			u := &s.units[plane][i]
			switch s.frameRestorationType[plane] {
			case RestoreWiener:
				u.typ = []int{RestoreNone, RestoreWiener, RestoreWiener}[rng.IntN(3)]
			case RestoreSgrproj:
				u.typ = []int{RestoreNone, RestoreSgrproj, RestoreSgrproj}[rng.IntN(3)]
			case RestoreSwitchable:
				u.typ = rng.IntN(3)
			}
			for pass := range 2 {
				for j := range 3 {
					lo, hi := wienerTapsMin[j], wienerTapsMax[j]
					switch rng.IntN(4) {
					case 0:
						u.wiener[pass][j] = lo
					case 1:
						u.wiener[pass][j] = hi
					default:
						u.wiener[pass][j] = lo + rng.IntN(hi-lo+1)
					}
				}
				if plane > 0 {
					u.wiener[pass][0] = 0
				}
			}
			u.sgrSet = rng.IntN(16)
			for j := range 2 {
				u.xqd[j] = sgrXqdMin[j] + rng.IntN(sgrXqdMax[j]-sgrXqdMin[j]+1)
			}
			if sgrParams[u.sgrSet][0] == 0 {
				u.xqd[0] = 0
			}
			if sgrParams[u.sgrSet][2] == 0 {
				u.xqd[1] = refClip3(sgrXqdMin[1], sgrXqdMax[1], (1<<7)-u.xqd[0])
			}
		}
	}
}

// input describes s to lrFrame.
func (s *lrRef) input(in *lrInput) {
	in.params = &Restoration{Type: s.frameRestorationType, Size: s.loopRestorationSize}
	in.units = s.units
	in.upscaledWidth, in.frameHeight = s.upscaledWidth, s.frameHeight
	in.subX, in.subY = s.subX, s.subY
	in.bitDepth, in.numPlanes = s.bitDepth, s.numPlanes
}

func testLr[T pixel](t *testing.T, seed uint64, bd int) {
	rng := rand.New(rand.NewPCG(seed, uint64(bd)))
	pmax := 1<<bd - 1
	var s lrScratch
	var setSeen [16]int
	// Heights around the stripe boundaries at luma rows 56+64k.
	heights := []int{1, 2, 7, 8, 9, 55, 56, 57, 58, 59, 63, 64, 65, 119, 120, 121, 122, 123, 130, 183, 184, 185, 186, 200}
	for iter := range 150 {
		l := layouts[iter%len(layouts)]
		var r lrRef
		r.subX, r.subY, r.numPlanes, r.bitDepth = l.subX, l.subY, l.planes, bd
		r.upscaledWidth = 1 + rng.IntN(420)
		if iter%3 == 0 {
			r.upscaledWidth = []int{1, 2, 3, 31, 32, 33, 63, 64, 65, 95, 96, 97, 191, 192, 193, 383, 384, 385}[rng.IntN(18)]
		}
		r.frameHeight = heights[rng.IntN(len(heights))]
		if iter%4 == 0 {
			r.frameHeight = 1 + rng.IntN(260)
		}
		randomLrParams(rng, &r)
		var curr, cdef, out [3][]T
		var cs, ds, os [3]int
		for p := range l.planes {
			sx, sy := r.planeSub(p)
			w, h := refRound2(r.upscaledWidth, sx), refRound2(r.frameHeight, sy)
			r.upCurr[p] = newRef(w, h)
			fillPattern(rng, r.upCurr[p], pmax)
			r.upCdef[p] = newRef(w, h)
			diff := []int{0, 2, 16, pmax}[rng.IntN(4)]
			for y := range h {
				for x := range w {
					r.upCdef[p][y][x] = refClip3(0, pmax, r.upCurr[p][y][x]+rng.IntN(2*diff+1)-diff)
				}
			}
			cs[p] = w + rng.IntN(7)
			ds[p] = w + rng.IntN(7)
			os[p] = w + rng.IntN(7)
			curr[p] = toPix[T](rng, r.upCurr[p], cs[p], pmax)
			cdef[p] = toPix[T](rng, r.upCdef[p], ds[p], pmax)
			out[p] = make([]T, h*os[p])
		}
		r.run()
		for i, n := range r.sgrSetSeen {
			setSeen[i] += n
		}
		var in lrInput
		r.input(&in)
		lrFrame(out, os, cdef, ds, curr, cs, &in, &s)
		for p := range l.planes {
			what := fmt.Sprintf("iter %d %v %d-bit %dx%d type %d size %d plane %d", iter, l, bd, r.upscaledWidth, r.frameHeight, r.frameRestorationType[p], r.loopRestorationSize[p], p)
			if !comparePlane(t, what, out[p], os[p], r.lr[p]) {
				return
			}
		}
	}
	for i, n := range setSeen {
		if n == 0 {
			t.Errorf("SGR set %d never used", i)
		}
	}
}

func TestLr8(t *testing.T)  { testLr[uint8](t, 1, 8) }
func TestLr10(t *testing.T) { testLr[uint16](t, 2, 10) }
func TestLr12(t *testing.T) { testLr[uint16](t, 3, 12) }

// TestLrEverySet runs each SGR set and an extreme Wiener filter over every
// unit of a frame whose CDEF and pre-CDEF samples differ wildly, so any
// sample fetched from the wrong frame or row near a stripe edge shows.
func TestLrEverySet(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	var s lrScratch
	for _, bd := range []int{8, 10, 12} {
		pmax := 1<<bd - 1
		for set := range 17 {
			l := layouts[set%3]
			var r lrRef
			r.subX, r.subY, r.numPlanes, r.bitDepth = l.subX, l.subY, l.planes, bd
			r.upscaledWidth = 70 + rng.IntN(60)
			r.frameHeight = 57 + 64*rng.IntN(3) + rng.IntN(4)
			randomLrParams(rng, &r)
			for p := range l.planes {
				r.frameRestorationType[p] = RestoreSwitchable
				for i := range r.units[p] {
					u := &r.units[p][i]
					if set == 16 {
						u.typ = RestoreWiener
						u.wiener = [2][3]int{{-5, -23, -17}, {10, -23, 46}}
						if p > 0 {
							u.wiener[0][0], u.wiener[1][0] = 0, 0
						}
						continue
					}
					u.typ = RestoreSgrproj
					u.sgrSet = set
					if sgrParams[set][0] == 0 {
						u.xqd[0] = 0
					}
					if sgrParams[set][2] == 0 {
						u.xqd[1] = refClip3(sgrXqdMin[1], sgrXqdMax[1], (1<<7)-u.xqd[0])
					}
				}
			}
			var curr, cdef, out [3][]uint16
			var st [3]int
			for p := range l.planes {
				sx, sy := r.planeSub(p)
				w, h := refRound2(r.upscaledWidth, sx), refRound2(r.frameHeight, sy)
				r.upCurr[p] = newRef(w, h)
				r.upCdef[p] = newRef(w, h)
				fillPattern(rng, r.upCurr[p], pmax)
				fillPattern(rng, r.upCdef[p], pmax)
				st[p] = w
				curr[p] = toPix[uint16](rng, r.upCurr[p], w, pmax)
				cdef[p] = toPix[uint16](rng, r.upCdef[p], w, pmax)
				out[p] = make([]uint16, w*h)
			}
			r.run()
			var in lrInput
			r.input(&in)
			lrFrame(out, st, cdef, st, curr, st, &in, &s)
			for p := range l.planes {
				if !comparePlane(t, fmt.Sprintf("%d-bit set %d %v %dx%d plane %d", bd, set, l, r.upscaledWidth, r.frameHeight, p), out[p], st[p], r.lr[p]) {
					return
				}
			}
		}
	}
}

func TestLrUnitCount(t *testing.T) {
	for _, size := range []int{32, 64, 128, 256} {
		for n := 1; n < 2000; n++ {
			if got, want := lrUnitCount(size, n), refCountUnitsInFrame(size, n); got != want {
				t.Fatalf("lrUnitCount(%d, %d) = %d, want %d", size, n, got, want)
			}
		}
	}
}
