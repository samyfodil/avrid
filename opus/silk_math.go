package opus

import (
	"math"
	"math/bits"
)

// The fixed-point macros of libopus's silk/macros.h, silk/SigProc_FIX.h
// and silk/Inlines.h. Go's int32 arithmetic wraps as the C does in
// practice, and the products the C takes in 64 bits are taken in 64 bits.

// smulwb is silk_SMULWB: (a * int16(b)) >> 16.
func smulwb(a, b int32) int32 { return int32(int64(a) * int64(int16(b)) >> 16) }

// smlawb is silk_SMLAWB: a + (b * int16(c)) >> 16.
func smlawb(a, b, c int32) int32 { return a + int32(int64(b)*int64(int16(c))>>16) }

// smulww is silk_SMULWW: (a * b) >> 16.
func smulww(a, b int32) int32 { return int32(int64(a) * int64(b) >> 16) }

// smlaww is silk_SMLAWW: a + (b * c) >> 16.
func smlaww(a, b, c int32) int32 { return a + int32(int64(b)*int64(c)>>16) }

// smulbb is silk_SMULBB: int16(a) * int16(b).
func smulbb(a, b int32) int32 { return int32(int16(a)) * int32(int16(b)) }

// smlabb is silk_SMLABB, and silk_SMLABB_ovflw.
func smlabb(a, b, c int32) int32 { return a + int32(int16(b))*int32(int16(c)) }

// smultt is silk_SMULTT.
func smultt(a, b int32) int32 { return (a >> 16) * (b >> 16) }

// smmul is silk_SMMUL: the top word of a * b.
func smmul(a, b int32) int32 { return int32(int64(a) * int64(b) >> 32) }

// rshiftRound is silk_RSHIFT_ROUND.
func rshiftRound(a int32, shift uint) int32 {
	if shift == 1 {
		return a>>1 + a&1
	}
	return (a>>(shift-1) + 1) >> 1
}

// rshiftRound64 is silk_RSHIFT_ROUND64.
func rshiftRound64(a int64, shift uint) int64 {
	if shift == 1 {
		return a>>1 + a&1
	}
	return (a>>(shift-1) + 1) >> 1
}

// sat16 is silk_SAT16.
func sat16(a int32) int32 {
	if a > math.MaxInt16 {
		return math.MaxInt16
	}
	if a < math.MinInt16 {
		return math.MinInt16
	}
	return a
}

// limit32 is silk_LIMIT.
func limit32(a, l1, l2 int32) int32 {
	if l1 > l2 {
		if a > l1 {
			return l1
		}
		if a < l2 {
			return l2
		}
		return a
	}
	if a > l2 {
		return l2
	}
	if a < l1 {
		return l1
	}
	return a
}

// limitInt is silk_LIMIT_int.
func limitInt(a, l1, l2 int) int {
	if l1 > l2 {
		if a > l1 {
			return l1
		}
		if a < l2 {
			return l2
		}
		return a
	}
	if a > l2 {
		return l2
	}
	if a < l1 {
		return l1
	}
	return a
}

// addSat32 is silk_ADD_SAT32.
func addSat32(a, b int32) int32 {
	s := a + b
	if uint32(s)&0x80000000 == 0 {
		if a&b < 0 {
			return math.MinInt32
		}
		return s
	}
	if a|b >= 0 {
		return math.MaxInt32
	}
	return s
}

// subSat32 is silk_SUB_SAT32.
func subSat32(a, b int32) int32 {
	s := a - b
	if uint32(s)&0x80000000 == 0 {
		if a&^b < 0 {
			return math.MinInt32
		}
		return s
	}
	if ^a&b < 0 {
		return math.MaxInt32
	}
	return s
}

// lshiftSat32 is silk_LSHIFT_SAT32.
func lshiftSat32(a int32, shift uint) int32 {
	return limit32(a, math.MinInt32>>shift, math.MaxInt32>>shift) << shift
}

// clz32 is silk_CLZ32.
func clz32(x int32) int32 { return int32(bits.LeadingZeros32(uint32(x))) }

// abs32 is silk_abs.
func abs32(a int32) int32 {
	if a > 0 {
		return a
	}
	return -a
}

// ror32 is silk_ROR32.
func ror32(a int32, rot int32) int32 {
	x := uint32(a)
	switch {
	case rot == 0:
		return a
	case rot < 0:
		m := uint32(-rot)
		return int32(x<<m | x>>(32-m))
	}
	r := uint32(rot)
	return int32(x<<(32-r) | x>>r)
}

// silkRand is silk_RAND.
func silkRand(seed int32) int32 { return int32(907633515 + uint32(seed)*196314165) }

// clzFrac is silk_CLZ_FRAC.
func clzFrac(in int32) (lz, fracQ7 int32) {
	lz = clz32(in)
	return lz, ror32(in, 24-lz) & 0x7f
}

// sqrtApprox is silk_SQRT_APPROX.
func sqrtApprox(x int32) int32 {
	if x <= 0 {
		return 0
	}
	lz, fracQ7 := clzFrac(x)
	y := int32(46214)
	if lz&1 != 0 {
		y = 32768
	}
	y >>= uint(lz >> 1)
	return smlawb(y, y, smulbb(213, fracQ7))
}

// div32VarQ is silk_DIV32_varQ: about (a << q) / b. b must not be 0.
func div32VarQ(a, b int32, q int) int32 {
	aHead := clz32(abs32(a)) - 1
	aNrm := a << uint(aHead)
	bHead := clz32(abs32(b)) - 1
	bNrm := b << uint(bHead)
	bInv := (math.MaxInt32 >> 2) / (bNrm >> 16)
	result := smulwb(aNrm, bInv)
	aNrm -= smmul(bNrm, result) << 3
	result = smlawb(result, aNrm, bInv)
	lshift := 29 + int(aHead) - int(bHead) - q
	if lshift < 0 {
		return lshiftSat32(result, uint(-lshift))
	}
	if lshift < 32 {
		return result >> uint(lshift)
	}
	return 0
}

// inverse32VarQ is silk_INVERSE32_varQ: about (1 << q) / b. b must not
// be 0.
func inverse32VarQ(b int32, q int) int32 {
	bHead := clz32(abs32(b)) - 1
	bNrm := b << uint(bHead)
	bInv := (math.MaxInt32 >> 2) / (bNrm >> 16)
	result := bInv << 16
	errQ32 := (1<<29 - smulwb(bNrm, bInv)) << 3
	result = smlaww(result, errQ32, bInv)
	lshift := 61 - int(bHead) - q
	if lshift <= 0 {
		return lshiftSat32(result, uint(-lshift))
	}
	if lshift < 32 {
		return result >> uint(lshift)
	}
	return 0
}

// log2lin is silk_log2lin: about 2^(in/128).
func log2lin(inLogQ7 int32) int32 {
	if inLogQ7 < 0 {
		return 0
	}
	if inLogQ7 >= 3967 {
		return math.MaxInt32
	}
	out := int32(1) << uint(inLogQ7>>7)
	fracQ7 := inLogQ7 & 0x7f
	if inLogQ7 < 2048 {
		return out + out*smlawb(fracQ7, smulbb(fracQ7, 128-fracQ7), -174)>>7
	}
	return out + (out>>7)*smlawb(fracQ7, smulbb(fracQ7, 128-fracQ7), -174)
}

// sumSqrShift is silk_sum_sqr_shift: the energy of x, shifted right by
// shift to fit in 31 bits with two bits of headroom.
func sumSqrShift(x []int16) (energy int32, shift int) {
	n := len(x)
	shft := 31 - int(clz32(int32(n)))
	nrg := int32(n)
	i := 0
	for ; i < n-1; i += 2 {
		t := uint32(smulbb(int32(x[i]), int32(x[i])))
		t = uint32(smlabb(int32(t), int32(x[i+1]), int32(x[i+1])))
		nrg = int32(uint32(nrg) + t>>uint(shft))
	}
	if i < n {
		t := uint32(smulbb(int32(x[i]), int32(x[i])))
		nrg = int32(uint32(nrg) + t>>uint(shft))
	}
	shft = max(0, shft+3-int(clz32(nrg)))
	nrg = 0
	i = 0
	for ; i < n-1; i += 2 {
		t := uint32(smulbb(int32(x[i]), int32(x[i])))
		t = uint32(smlabb(int32(t), int32(x[i+1]), int32(x[i+1])))
		nrg = int32(uint32(nrg) + t>>uint(shft))
	}
	if i < n {
		t := uint32(smulbb(int32(x[i]), int32(x[i])))
		nrg = int32(uint32(nrg) + t>>uint(shft))
	}
	return nrg, shft
}
