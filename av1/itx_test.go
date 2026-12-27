package av1

import (
	"math"
	"math/rand/v2"
	"testing"
)

// specRecon is a literal transcription of spec 7.12.3 and 7.13 in int64
// arithmetic, kept slow and close to the text as the reference.
type specRecon struct {
	T        [64]int64
	Dequant  [64][64]int64
	Residual [64][64]int64
	BitDepth int
	Lossless bool
}

func sRound2(x int64, n int) int64 {
	if n == 0 {
		return x
	}
	return (x + (1 << (n - 1))) >> n
}

func sClip3(lo, hi, x int64) int64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func sBrev(numBits, x int) int {
	t := 0
	for i := 0; i < numBits; i++ {
		bit := (x >> i) & 1
		t += bit << (numBits - 1 - i)
	}
	return t
}

func sCos128(angle int) int64 {
	angle2 := angle & 255
	switch {
	case angle2 >= 0 && angle2 <= 64:
		return int64(cos128Lookup[angle2])
	case angle2 > 64 && angle2 <= 128:
		return int64(cos128Lookup[128-angle2]) * -1
	case angle2 > 128 && angle2 <= 192:
		return int64(cos128Lookup[angle2-128]) * -1
	default:
		return int64(cos128Lookup[256-angle2])
	}
}

func sSin128(angle int) int64 { return sCos128(angle - 64) }

func (s *specRecon) B(a, b, angle, flip, r int) {
	x := s.T[a]*sCos128(angle) - s.T[b]*sSin128(angle)
	y := s.T[a]*sSin128(angle) + s.T[b]*sCos128(angle)
	s.T[a] = sRound2(x, 12)
	s.T[b] = sRound2(y, 12)
	if flip == 1 {
		s.T[a], s.T[b] = s.T[b], s.T[a]
	}
}

func (s *specRecon) H(a, b, flip, r int) {
	if flip == 1 {
		a, b = b, a
	}
	x, y := s.T[a], s.T[b]
	lo, hi := -(int64(1) << (r - 1)), (int64(1)<<(r-1))-1
	s.T[a] = sClip3(lo, hi, x+y)
	s.T[b] = sClip3(lo, hi, x-y)
}

func (s *specRecon) dctPerm(n int) {
	copyT := s.T
	for i := 0; i < 1<<n; i++ {
		s.T[i] = copyT[sBrev(n, i)]
	}
}

func (s *specRecon) dct(n, r int) {
	s.dctPerm(n)
	if n == 6 {
		for i := 0; i <= 15; i++ {
			s.B(32+i, 63-i, 63-4*sBrev(4, i), 0, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 7; i++ {
			s.B(16+i, 31-i, 6+(sBrev(3, 7-i)<<3), 0, r)
		}
	}
	if n == 6 {
		for i := 0; i <= 15; i++ {
			s.H(32+i*2, 33+i*2, i&1, r)
		}
	}
	if n >= 4 {
		for i := 0; i <= 3; i++ {
			s.B(8+i, 15-i, 12+(sBrev(2, 3-i)<<4), 0, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 7; i++ {
			s.H(16+2*i, 17+2*i, i&1, r)
		}
	}
	if n == 6 {
		for i := 0; i <= 3; i++ {
			for j := 0; j <= 1; j++ {
				s.B(62-i*4-j, 33+i*4+j, 60-16*sBrev(2, i)+64*j, 1, r)
			}
		}
	}
	if n >= 3 {
		for i := 0; i <= 1; i++ {
			s.B(4+i, 7-i, 56-32*i, 0, r)
		}
	}
	if n >= 4 {
		for i := 0; i <= 3; i++ {
			s.H(8+2*i, 9+2*i, i&1, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 1; i++ {
			for j := 0; j <= 1; j++ {
				s.B(30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), 1, r)
			}
		}
	}
	if n == 6 {
		for i := 0; i <= 7; i++ {
			for j := 0; j <= 1; j++ {
				s.H(32+i*4+j, 35+i*4-j, i&1, r)
			}
		}
	}
	for i := 0; i <= 1; i++ {
		s.B(2*i, 2*i+1, 32+16*i, 1-i, r)
	}
	if n >= 3 {
		for i := 0; i <= 1; i++ {
			s.H(4+2*i, 5+2*i, i, r)
		}
	}
	if n >= 4 {
		for i := 0; i <= 1; i++ {
			s.B(14-i, 9+i, 48+64*i, 1, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 3; i++ {
			for j := 0; j <= 1; j++ {
				s.H(16+4*i+j, 19+4*i-j, i&1, r)
			}
		}
	}
	if n == 6 {
		for i := 0; i <= 1; i++ {
			for j := 0; j <= 3; j++ {
				s.B(61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, 1, r)
			}
		}
	}
	for i := 0; i <= 1; i++ {
		s.H(i, 3-i, 0, r)
	}
	if n >= 3 {
		s.B(6, 5, 32, 1, r)
	}
	if n >= 4 {
		for i := 0; i <= 1; i++ {
			for j := 0; j <= 1; j++ {
				s.H(8+4*i+j, 11+4*i-j, i, r)
			}
		}
	}
	if n >= 5 {
		for i := 0; i <= 3; i++ {
			s.B(29-i, 18+i, 48+(i>>1)*64, 1, r)
		}
	}
	if n == 6 {
		for i := 0; i <= 3; i++ {
			for j := 0; j <= 3; j++ {
				s.H(32+8*i+j, 39+8*i-j, i&1, r)
			}
		}
	}
	if n >= 3 {
		for i := 0; i <= 3; i++ {
			s.H(i, 7-i, 0, r)
		}
	}
	if n >= 4 {
		for i := 0; i <= 1; i++ {
			s.B(13-i, 10+i, 32, 1, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 1; i++ {
			for j := 0; j <= 3; j++ {
				s.H(16+i*8+j, 23+i*8-j, i, r)
			}
		}
	}
	if n == 6 {
		for i := 0; i <= 7; i++ {
			a := 112
			if i < 4 {
				a = 48
			}
			s.B(59-i, 36+i, a, 1, r)
		}
	}
	if n >= 4 {
		for i := 0; i <= 7; i++ {
			s.H(i, 15-i, 0, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 3; i++ {
			s.B(27-i, 20+i, 32, 1, r)
		}
	}
	if n == 6 {
		for i := 0; i <= 7; i++ {
			s.H(32+i, 47-i, 0, r)
			s.H(48+i, 63-i, 1, r)
		}
	}
	if n >= 5 {
		for i := 0; i <= 15; i++ {
			s.H(i, 31-i, 0, r)
		}
	}
	if n == 6 {
		for i := 0; i <= 7; i++ {
			s.B(55-i, 40+i, 32, 1, r)
		}
	}
	if n == 6 {
		for i := 0; i <= 31; i++ {
			s.H(i, 63-i, 0, r)
		}
	}
}

func (s *specRecon) adstInPerm(n int) {
	n0 := 1 << n
	copyT := s.T
	for i := 0; i <= n0-1; i++ {
		idx := n0 - i - 1
		if i&1 != 0 {
			idx = i - 1
		}
		s.T[i] = copyT[idx]
	}
}

func (s *specRecon) adstOutPerm(n int) {
	n0 := 1 << n
	copyT := s.T
	for i := 0; i <= n0-1; i++ {
		a := (i >> 3) & 1
		b := ((i >> 2) & 1) ^ ((i >> 3) & 1)
		c := ((i >> 1) & 1) ^ ((i >> 2) & 1)
		d := (i & 1) ^ ((i >> 1) & 1)
		idx := ((d << 3) | (c << 2) | (b << 1) | a) >> (4 - n)
		if i&1 != 0 {
			s.T[i] = -copyT[idx]
		} else {
			s.T[i] = copyT[idx]
		}
	}
}

func (s *specRecon) adst4(r int) {
	const SINPI_1_9, SINPI_2_9, SINPI_3_9, SINPI_4_9 = 1321, 2482, 3344, 3803
	T := &s.T
	var sa [7]int64
	var x [4]int64
	sa[0] = SINPI_1_9 * T[0]
	sa[1] = SINPI_2_9 * T[0]
	sa[2] = SINPI_3_9 * T[1]
	sa[3] = SINPI_4_9 * T[2]
	sa[4] = SINPI_1_9 * T[2]
	sa[5] = SINPI_2_9 * T[3]
	sa[6] = SINPI_4_9 * T[3]
	a7 := T[0] - T[2]
	b7 := a7 + T[3]

	sa[0] = sa[0] + sa[3]
	sa[1] = sa[1] - sa[4]
	sa[3] = sa[2]
	sa[2] = SINPI_3_9 * b7

	sa[0] = sa[0] + sa[5]
	sa[1] = sa[1] - sa[6]

	x[0] = sa[0] + sa[3]
	x[1] = sa[1] + sa[3]
	x[2] = sa[2]
	x[3] = sa[0] + sa[1]

	x[3] = x[3] - sa[3]

	T[0] = sRound2(x[0], 12)
	T[1] = sRound2(x[1], 12)
	T[2] = sRound2(x[2], 12)
	T[3] = sRound2(x[3], 12)
}

func (s *specRecon) adst8(r int) {
	s.adstInPerm(3)
	for i := 0; i <= 3; i++ {
		s.B(2*i, 2*i+1, 60-16*i, 1, r)
	}
	for i := 0; i <= 3; i++ {
		s.H(i, 4+i, 0, r)
	}
	for i := 0; i <= 1; i++ {
		s.B(4+3*i, 5+i, 48-32*i, 1, r)
	}
	for i := 0; i <= 1; i++ {
		for j := 0; j <= 1; j++ {
			s.H(4*j+i, 2+4*j+i, 0, r)
		}
	}
	for i := 0; i <= 1; i++ {
		s.B(2+4*i, 3+4*i, 32, 1, r)
	}
	s.adstOutPerm(3)
}

func (s *specRecon) adst16(r int) {
	s.adstInPerm(4)
	for i := 0; i <= 7; i++ {
		s.B(2*i, 2*i+1, 62-8*i, 1, r)
	}
	for i := 0; i <= 7; i++ {
		s.H(i, 8+i, 0, r)
	}
	for i := 0; i <= 1; i++ {
		s.B(8+2*i, 9+2*i, 56-32*i, 1, r)
		s.B(13+2*i, 12+2*i, 8+32*i, 1, r)
	}
	for i := 0; i <= 3; i++ {
		for j := 0; j <= 1; j++ {
			s.H(8*j+i, 4+8*j+i, 0, r)
		}
	}
	for i := 0; i <= 1; i++ {
		for j := 0; j <= 1; j++ {
			s.B(4+8*j+3*i, 5+8*j+i, 48-32*i, 1, r)
		}
	}
	for i := 0; i <= 1; i++ {
		for j := 0; j <= 3; j++ {
			s.H(4*j+i, 2+4*j+i, 0, r)
		}
	}
	for i := 0; i <= 3; i++ {
		s.B(2+4*i, 3+4*i, 32, 1, r)
	}
	s.adstOutPerm(4)
}

func (s *specRecon) adst(n, r int) {
	switch n {
	case 2:
		s.adst4(r)
	case 3:
		s.adst8(r)
	default:
		s.adst16(r)
	}
}

func (s *specRecon) wht(shift int) {
	T := &s.T
	a := T[0] >> shift
	c := T[1] >> shift
	d := T[2] >> shift
	b := T[3] >> shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	T[0] = a
	T[1] = b
	T[2] = c
	T[3] = d
}

func (s *specRecon) identity(n int) {
	switch n {
	case 2:
		for i := 0; i <= 3; i++ {
			s.T[i] = sRound2(s.T[i]*5793, 12)
		}
	case 3:
		for i := 0; i <= 7; i++ {
			s.T[i] = s.T[i] * 2
		}
	case 4:
		for i := 0; i <= 15; i++ {
			s.T[i] = sRound2(s.T[i]*11586, 12)
		}
	default:
		for i := 0; i <= 31; i++ {
			s.T[i] = s.T[i] * 4
		}
	}
}

func sIn(t int, set ...int) bool {
	for _, v := range set {
		if t == v {
			return true
		}
	}
	return false
}

func (s *specRecon) inverse2D(txSz, PlaneTxType int) {
	log2W := int(txWidthLog2[txSz])
	log2H := int(txHeightLog2[txSz])
	w := 1 << log2W
	h := 1 << log2H
	rowShift := int(transformRowShift[txSz])
	colShift := 4
	if s.Lossless {
		rowShift, colShift = 0, 0
	}
	rowClampRange := s.BitDepth + 8
	colClampRange := max(s.BitDepth+6, 16)
	for i := 0; i <= h-1; i++ {
		for j := 0; j <= w-1; j++ {
			if i < 32 && j < 32 {
				s.T[j] = s.Dequant[i][j]
			} else {
				s.T[j] = 0
			}
		}
		if log2W-log2H == 1 || log2H-log2W == 1 {
			for j := 0; j <= w-1; j++ {
				s.T[j] = sRound2(s.T[j]*2896, 12)
			}
		}
		switch {
		case s.Lossless:
			s.wht(2)
		case sIn(PlaneTxType, dctDct, adstDct, flipadstDct, hDct):
			s.dct(log2W, rowClampRange)
		case sIn(PlaneTxType, dctAdst, adstAdst, dctFlipadst, flipadstFlipadst, adstFlipadst, flipadstAdst, hAdst, hFlipadst):
			s.adst(log2W, rowClampRange)
		default:
			s.identity(log2W)
		}
		for j := 0; j <= w-1; j++ {
			s.Residual[i][j] = sRound2(s.T[j], rowShift)
		}
	}
	for i := 0; i <= h-1; i++ {
		for j := 0; j <= w-1; j++ {
			s.Residual[i][j] = sClip3(-(1 << (colClampRange - 1)), (1<<(colClampRange-1))-1, s.Residual[i][j])
		}
	}
	for j := 0; j <= w-1; j++ {
		for i := 0; i <= h-1; i++ {
			s.T[i] = s.Residual[i][j]
		}
		switch {
		case s.Lossless:
			s.wht(0)
		case sIn(PlaneTxType, dctDct, dctAdst, dctFlipadst, vDct):
			s.dct(log2H, colClampRange)
		case sIn(PlaneTxType, adstDct, adstAdst, flipadstDct, flipadstFlipadst, adstFlipadst, flipadstAdst, vAdst, vFlipadst):
			s.adst(log2H, colClampRange)
		default:
			s.identity(log2H)
		}
		for i := 0; i <= h-1; i++ {
			s.Residual[i][j] = sRound2(s.T[i], colShift)
		}
	}
}

// reconstruct is 7.12.3 on CurrFrame given as a 2D array indexed [y][x].
func (s *specRecon) reconstruct(cur [][]int64, Quant []int32, txSz, PlaneTxType int, p *txParams) {
	dqDenom := int64(1)
	if sIn(txSz, tx32x32, tx16x32, tx32x16, tx16x64, tx64x16) {
		dqDenom = 2
	} else if sIn(txSz, tx64x64, tx32x64, tx64x32) {
		dqDenom = 4
	}
	log2W := int(txWidthLog2[txSz])
	log2H := int(txHeightLog2[txSz])
	w := 1 << log2W
	h := 1 << log2H
	tw := min(32, w)
	th := min(32, h)
	flipUD := sIn(PlaneTxType, flipadstDct, flipadstAdst, vFlipadst, flipadstFlipadst)
	flipLR := sIn(PlaneTxType, dctFlipadst, adstFlipadst, hFlipadst, flipadstFlipadst)
	plane1 := 0
	if p.chroma {
		plane1 = 1
	}
	s.Dequant = [64][64]int64{}
	for i := 0; i <= th-1; i++ {
		for j := 0; j <= tw-1; j++ {
			var q int64
			if i == 0 && j == 0 {
				q = int64(p.dcQ)
			} else {
				q = int64(p.acQ)
			}
			var q2 int64
			if p.usingQmatrix && PlaneTxType < idtx && p.qmLevel < 15 {
				q2 = sRound2(q*int64(quantizerMatrix[p.qmLevel][plane1][int(qmOffset[txSz])+i*tw+j]), 5)
			} else {
				q2 = q
			}
			dq := int64(Quant[i*tw+j]) * q2
			sign := int64(1)
			if dq < 0 {
				sign = -1
			}
			absDq := dq
			if absDq < 0 {
				absDq = -absDq
			}
			dq2 := sign * (absDq & 0xFFFFFF) / dqDenom
			s.Dequant[i][j] = sClip3(-(1 << (7 + s.BitDepth)), (1<<(7+s.BitDepth))-1, dq2)
		}
	}
	s.inverse2D(txSz, PlaneTxType)
	for i := 0; i <= h-1; i++ {
		for j := 0; j <= w-1; j++ {
			xx, yy := j, i
			if flipLR {
				xx = w - j - 1
			}
			if flipUD {
				yy = h - i - 1
			}
			cur[yy][xx] = sClip3(0, (1<<s.BitDepth)-1, cur[yy][xx]+s.Residual[i][j])
		}
	}
}

// itxTypeValid reports whether both 1D transforms of txType exist for txSz.
func itxTypeValid(txSz, txType int) bool {
	ok := func(kind uint8, n uint8) bool {
		switch kind {
		case itxAdst:
			return n <= 4
		case itxIdentity:
			return n <= 5
		}
		return true
	}
	return ok(itxRowKind[txType], txWidthLog2[txSz]) && ok(itxColKind[txType], txHeightLog2[txSz])
}

type itxDist int

const (
	itxDistSmall itxDist = iota
	itxDistLarge
	itxDistDC
	itxDistCorner
)

// itxFillCoefs fills Quant for txSz and returns an eob consistent with it.
func itxFillCoefs(rng *rand.Rand, q []int32, txSz int, dist itxDist) int {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	tw, th := min(32, w), min(32, h)
	clear(q)
	switch dist {
	case itxDistDC:
		q[0] = rng.Int32N(2*0xFFFFF+1) - 0xFFFFF
		if rng.IntN(4) == 0 {
			q[0] = rng.Int32N(41) - 20
		}
		if q[0] == 0 {
			q[0] = 1
		}
		return 1
	case itxDistCorner:
		n := 1 + rng.IntN(4)
		for i := 0; i < min(th, n); i++ {
			for j := 0; j < min(tw, n); j++ {
				q[i*tw+j] = rng.Int32N(201) - 100
			}
		}
	case itxDistSmall:
		density := rng.Float64()
		for i := 0; i < th; i++ {
			for j := 0; j < tw; j++ {
				if rng.Float64() < density/float64(1+i+j) {
					q[i*tw+j] = rng.Int32N(81) - 40
				}
			}
		}
	case itxDistLarge:
		for k := range q[:tw*th] {
			if rng.IntN(3) == 0 {
				q[k] = rng.Int32N(2*0xFFFFF+1) - 0xFFFFF
			}
		}
	}
	return 2 + rng.IntN(tw*th)
}

func itxRandParams(rng *rand.Rand, bd int) txParams {
	qi := rng.IntN(256)
	p := txParams{
		dcQ:      dcQ(qi, rng.IntN(129)-64, bd),
		acQ:      acQ(qi, rng.IntN(129)-64, bd),
		chroma:   rng.IntN(2) == 0,
		bitDepth: bd,
	}
	if rng.IntN(2) == 0 {
		p.usingQmatrix = true
		p.qmLevel = rng.IntN(16)
	}
	return p
}

func itxCheckRecon[T pixel](t *testing.T, rng *rand.Rand, s *itx, ref *specRecon, txSz, txType int, p *txParams, dist itxDist) {
	t.Helper()
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	const pad = 3
	stride := w + 2*pad
	buf := make([]T, (h+2*pad)*stride)
	maxPix := 1<<p.bitDepth - 1
	for k := range buf {
		buf[k] = T(rng.IntN(maxPix + 1))
	}
	cur := make([][]int64, h)
	for y := range cur {
		cur[y] = make([]int64, w)
		for x := range cur[y] {
			cur[y][x] = int64(buf[(y+pad)*stride+x+pad])
		}
	}
	orig := append([]T(nil), buf...)

	var q [1024]int32
	eob := itxFillCoefs(rng, q[:], txSz, dist)
	quant := q
	ref.BitDepth, ref.Lossless = p.bitDepth, p.lossless
	ref.reconstruct(cur, quant[:], txSz, txType, p)

	reconstruct(s, buf[pad*stride+pad:], stride, q[:], eob, txSz, txType, p)
	for k, v := range q {
		if v != 0 {
			t.Fatalf("tx %d type %d: coef[%d] = %d not cleared", txSz, txType, k, v)
		}
	}
	for y := 0; y < h+2*pad; y++ {
		for x := 0; x < stride; x++ {
			got := int64(buf[y*stride+x])
			want := int64(orig[y*stride+x])
			if y >= pad && y < h+pad && x >= pad && x < w+pad {
				want = cur[y-pad][x-pad]
			}
			if got != want {
				t.Fatalf("bd %d tx %d type %d lossless %v dist %d eob %d: sample (%d,%d) = %d, spec %d",
					p.bitDepth, txSz, txType, p.lossless, dist, eob, x-pad, y-pad, got, want)
			}
		}
	}
}

func TestReconstructMatchesSpec(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	s := new(itx)
	ref := new(specRecon)
	trials := 6
	if testing.Short() {
		trials = 2
	}
	for _, bd := range []int{8, 10, 12} {
		for txSz := 0; txSz < txSizesAll; txSz++ {
			for txType := 0; txType < txTypes; txType++ {
				if !itxTypeValid(txSz, txType) {
					continue
				}
				for dist := itxDistSmall; dist <= itxDistCorner; dist++ {
					for range trials {
						p := itxRandParams(rng, bd)
						if bd == 8 {
							itxCheckRecon[uint8](t, rng, s, ref, txSz, txType, &p, dist)
						} else {
							itxCheckRecon[uint16](t, rng, s, ref, txSz, txType, &p, dist)
						}
					}
				}
			}
		}
		for dist := itxDistSmall; dist <= itxDistCorner; dist++ {
			for range 50 {
				p := txParams{dcQ: dcQ(0, 0, bd), acQ: acQ(0, 0, bd), bitDepth: bd, lossless: true}
				if bd == 8 {
					itxCheckRecon[uint8](t, rng, s, ref, tx4x4, dctDct, &p, dist)
				} else {
					itxCheckRecon[uint16](t, rng, s, ref, tx4x4, dctDct, &p, dist)
				}
			}
		}
	}
}

// TestDCOnly checks DCT_DCT blocks with one coefficient against the closed
// form: every sample gets the same residual.
func TestDCOnly(t *testing.T) {
	s := new(itx)
	for txSz := 0; txSz < txSizesAll; txSz++ {
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		for _, dc := range []int32{1, -1, 7, -13, 100, -250} {
			p := txParams{dcQ: 4, acQ: 4, bitDepth: 8}
			dst := make([]uint8, w*h)
			for k := range dst {
				dst[k] = 128
			}
			var q [1024]int32
			q[0] = dc
			reconstruct(s, dst, w, q[:], 1, txSz, dctDct, &p)
			d := int64(dc) * 4
			switch txSz {
			case tx32x32, tx16x32, tx32x16, tx16x64, tx64x16:
				d /= 2
			case tx64x64, tx32x64, tx64x32:
				d /= 4
			}
			lw, lh := txWidthLog2[txSz], txHeightLog2[txSz]
			if lw-lh == 1 || lh-lw == 1 {
				d = sRound2(d*2896, 12)
			}
			d = sRound2(sRound2(d*2896, 12), int(transformRowShift[txSz]))
			d = sRound2(sRound2(d*2896, 12), 4)
			for k, v := range dst {
				if int64(v) != 128+d {
					t.Fatalf("tx %d dc %d: sample %d = %d, want %d", txSz, dc, k, v, 128+d)
				}
			}
		}
	}
}

// itxFwht4x4 is the forward Walsh-Hadamard transform of libaom's av1_fwht4x4_c,
// which lossless encoders apply before quantizing by 4.
func itxFwht4x4(in [16]int64) (out [16]int64) {
	var tmp [16]int64
	for i := 0; i < 4; i++ {
		a, b, c, d := in[0*4+i], in[1*4+i], in[2*4+i], in[3*4+i]
		a += b
		d -= c
		e := (a - d) >> 1
		b = e - b
		c = e - c
		a -= c
		d += b
		tmp[0+i], tmp[4+i], tmp[8+i], tmp[12+i] = a, c, d, b
	}
	for i := 0; i < 4; i++ {
		a, b, c, d := tmp[i*4], tmp[i*4+1], tmp[i*4+2], tmp[i*4+3]
		a += b
		d -= c
		e := (a - d) >> 1
		b = e - b
		c = e - c
		a -= c
		d += b
		out[i*4], out[i*4+1], out[i*4+2], out[i*4+3] = a*4, c*4, d*4, b*4
	}
	return
}

func TestLosslessRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	s := new(itx)
	for _, bd := range []int{8, 10, 12} {
		maxPix := 1<<bd - 1
		p := txParams{dcQ: dcQ(0, 0, bd), acQ: acQ(0, 0, bd), bitDepth: bd, lossless: true}
		for range 2000 {
			var pred, src [16]uint16
			var res [16]int64
			for k := range pred {
				pred[k] = uint16(rng.IntN(maxPix + 1))
				src[k] = uint16(rng.IntN(maxPix + 1))
				if rng.IntN(2) == 0 {
					src[k] = uint16(min(max(int(pred[k])+rng.IntN(9)-4, 0), maxPix))
				}
				res[k] = int64(src[k]) - int64(pred[k])
			}
			c := itxFwht4x4(res)
			var q [16]int32
			for k, v := range c {
				if v%4 != 0 {
					t.Fatalf("coefficient %d not a multiple of 4", v)
				}
				q[k] = int32(v / 4)
			}
			dst := pred
			reconstruct(s, dst[:], 4, q[:], 16, tx4x4, dctDct, &p)
			if dst != src {
				t.Fatalf("bd %d: lossless round trip gave %v, want %v (pred %v)", bd, dst, src, pred)
			}
		}
	}
}

// TestTransforms1D compares the integer 1D transforms with the real-valued
// transforms they approximate, which catches a wrong angle or index that a
// transcription of the same text would share.
func TestTransforms1D(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	const lo, hi = -(1 << 19), 1<<19 - 1
	for n := 2; n <= 6; n++ {
		n0 := 1 << n
		for kind := itxDct; kind <= itxIdentity; kind++ {
			if kind == itxAdst && n > 4 || kind == itxIdentity && n > 5 {
				continue
			}
			for range 200 {
				var in, out [64]int32
				for k := range in[:n0] {
					in[k] = rng.Int32N(4001) - 2000
				}
				out = in
				switch kind {
				case itxDct:
					itxDCT(out[:], n, lo, hi)
				case itxAdst:
					itxADST(out[:], n, lo, hi)
				default:
					itxIdent(out[:], n)
				}
				for i := 0; i < n0; i++ {
					var want float64
					for k := 0; k < n0; k++ {
						x := float64(in[k])
						switch kind {
						case itxDct:
							c := math.Cos(math.Pi * float64((2*i+1)*k) / float64(2*n0))
							if k == 0 {
								c = math.Sqrt2 / 2
							}
							want += x * c
						case itxAdst:
							if n == 2 {
								want += x * 2 * math.Sqrt2 / 3 * math.Sin(math.Pi*float64((i+1)*(2*k+1))/9)
							} else {
								want += x * math.Sin(math.Pi*float64((2*i+1)*(2*k+1))/float64(4*n0))
							}
						default:
							if k == i {
								want = x * math.Pow(2, float64(n-1)/2)
							}
						}
					}
					if d := math.Abs(float64(out[i]) - want); d > float64(2*(n+2)) {
						t.Fatalf("n %d kind %d: out[%d] = %d, real transform %.2f", n, kind, i, out[i], want)
					}
				}
			}
		}
	}
}

// TestFlips checks that the FLIPADST types mirror the ADST ones.
func TestFlips(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	s := new(itx)
	pairs := [][2]int{
		{adstDct, flipadstDct}, {dctAdst, dctFlipadst}, {adstAdst, flipadstFlipadst},
		{adstAdst, adstFlipadst}, {adstAdst, flipadstAdst}, {vAdst, vFlipadst}, {hAdst, hFlipadst},
	}
	for txSz := 0; txSz < txSizesAll; txSz++ {
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		for _, pr := range pairs {
			if !itxTypeValid(txSz, pr[0]) {
				continue
			}
			p := txParams{dcQ: 40, acQ: 40, bitDepth: 10}
			var q [1024]int32
			itxFillCoefs(rng, q[:], txSz, itxDistSmall)
			q2 := q
			a := make([]uint16, w*h)
			b := make([]uint16, w*h)
			for k := range a {
				a[k], b[k] = 512, 512
			}
			reconstruct(s, a, w, q[:], 1024, txSz, pr[0], &p)
			reconstruct(s, b, w, q2[:], 1024, txSz, pr[1], &p)
			ud, lr := itxFlipUD[pr[1]] != itxFlipUD[pr[0]], itxFlipLR[pr[1]] != itxFlipLR[pr[0]]
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					yy, xx := y, x
					if ud {
						yy = h - 1 - y
					}
					if lr {
						xx = w - 1 - x
					}
					if a[y*w+x] != b[yy*w+xx] {
						t.Fatalf("tx %d types %v: (%d,%d) %d vs mirrored %d", txSz, pr, x, y, a[y*w+x], b[yy*w+xx])
					}
				}
			}
		}
	}
}

// TestIdentity checks IDTX on single coefficients: the residual lands on the
// same position, scaled by the identity gains and shifts.
func TestIdentity(t *testing.T) {
	s := new(itx)
	for txSz := 0; txSz < txSizesAll; txSz++ {
		if !itxTypeValid(txSz, idtx) {
			continue
		}
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		lw, lh := int(txWidthLog2[txSz]), int(txHeightLog2[txSz])
		gain := func(n int, v int64) int64 {
			switch n {
			case 2:
				return sRound2(v*5793, 12)
			case 3:
				return v * 2
			case 4:
				return sRound2(v*11586, 12)
			}
			return v * 4
		}
		tw := min(32, w)
		for _, pos := range [][2]int{{0, 0}, {h - 1, w - 1}, {h / 2, 1}} {
			p := txParams{dcQ: 64, acQ: 64, bitDepth: 8}
			var q [1024]int32
			q[pos[0]*tw+pos[1]] = 3
			dst := make([]uint8, w*h)
			for k := range dst {
				dst[k] = 100
			}
			reconstruct(s, dst, w, q[:], 1024, txSz, idtx, &p)
			d := int64(3 * 64)
			if txSz == tx32x32 || txSz == tx16x32 || txSz == tx32x16 {
				d /= 2
			}
			if lw-lh == 1 || lh-lw == 1 {
				d = sRound2(d*2896, 12)
			}
			d = sRound2(gain(lw, d), int(transformRowShift[txSz]))
			d = sRound2(gain(lh, d), 4)
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					want := int64(100)
					if y == pos[0] && x == pos[1] {
						want += d
					}
					if int64(dst[y*w+x]) != want {
						t.Fatalf("tx %d pos %v: (%d,%d) = %d, want %d", txSz, pos, x, y, dst[y*w+x], want)
					}
				}
			}
		}
	}
}

func TestQuantizers(t *testing.T) {
	for _, c := range []struct {
		qindex, delta, bd int
		dc, ac            int32
	}{
		{0, 0, 8, 4, 4},
		{255, 0, 8, 1336, 1828},
		{255, 0, 10, 5347, 7312},
		{255, 0, 12, 21387, 29247},
		{0, -10, 8, 4, 4},
		{250, 20, 12, 21387, 29247},
		{0, 0, 10, 4, 4},
		{0, 0, 12, 4, 4},
	} {
		if got := dcQ(c.qindex, c.delta, c.bd); got != c.dc {
			t.Errorf("dcQ(%d, %d, %d) = %d, want %d", c.qindex, c.delta, c.bd, got, c.dc)
		}
		if got := acQ(c.qindex, c.delta, c.bd); got != c.ac {
			t.Errorf("acQ(%d, %d, %d) = %d, want %d", c.qindex, c.delta, c.bd, got, c.ac)
		}
	}
}

func TestReconstructNoAlloc(t *testing.T) {
	s := new(itx)
	dst := make([]uint16, 64*64)
	var q [1024]int32
	p := txParams{dcQ: 100, acQ: 120, bitDepth: 10, usingQmatrix: true, qmLevel: 5}
	allocs := testing.AllocsPerRun(20, func() {
		for k := range q {
			q[k] = int32(k%7) - 3
		}
		reconstruct(s, dst, 64, q[:], 1024, tx64x64, dctDct, &p)
		q[0], q[1] = 5, 3
		reconstruct(s, dst, 64, q[:], 2, tx16x16, adstFlipadst, &p)
	})
	if allocs != 0 {
		t.Fatalf("reconstruct allocates %v times per run", allocs)
	}
}

// TestItxUnrolled holds the unrolled transforms to the specification's
// processes on random inputs, some large enough that the clamps bite.
func TestItxUnrolled(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	for iter := range 200000 {
		r := 16 + iter%3*2
		lo, hi := int32(-1)<<(r-1), int32(1)<<(r-1)-1
		amp := int32(1) << (rng.IntN(r))
		var in, got, want [64]int32
		for i := range in {
			in[i] = rng.Int32N(2*amp) - amp
		}
		n := 2 + iter%5
		got, want = in, in
		itxDCT(got[:], n, lo, hi)
		itxDCTSpec(want[:], n, lo, hi)
		if got != want {
			t.Fatalf("DCT%d of %v: %v, want %v", 1<<n, in[:1<<n], got[:1<<n], want[:1<<n])
		}
		if n == 3 || n == 4 {
			got, want = in, in
			itxADST(got[:], n, lo, hi)
			if n == 3 {
				itxADST8(want[:], lo, hi)
			} else {
				itxADST16(want[:], lo, hi)
			}
			if got != want {
				t.Fatalf("ADST%d of %v: %v, want %v", 1<<n, in[:1<<n], got[:1<<n], want[:1<<n])
			}
		}
	}
}
