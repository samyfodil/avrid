package scan

import (
	"math"
	"math/bits"
)

// Skia's 16.16 (SkFixed) and 26.6 (SkFDot6) fixed point. All arithmetic is
// int32 with C's wrapping behavior, which is what Skia's release builds do.

const (
	fixed1    = 1 << 16
	fixedHalf = 1 << 15
	maxS32    = math.MaxInt32
	minS32    = -math.MaxInt32
)

func leftShift(v int32, s uint) int32 { return int32(uint32(v) << s) }

func abs32(v int32) int32 {
	if v < 0 {
		v = -v
	}
	return v
}

func pin64to32(v int64) int32 {
	if v < minS32 {
		return minS32
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(v)
}

func satAdd(a, b int32) int32 { return pin64to32(int64(a) + int64(b)) }
func satSub(a, b int32) int32 { return pin64to32(int64(a) - int64(b)) }

func fixedMul(a, b int32) int32 { return int32(int64(a) * int64(b) >> 16) }

func fixedDiv(n, d int32) int32 {
	if d == 0 {
		if n < 0 {
			return minS32
		}
		return maxS32
	}
	return pin64to32((int64(n) << 16) / int64(d))
}

func fdot6Div(a, b int32) int32 {
	if b == 0 {
		return fixedDiv(a, b)
	}
	if a == int32(int16(a)) {
		return leftShift(a, 16) / b
	}
	return fixedDiv(a, b)
}

func fixedRoundToInt(x int32) int32 { return (x + fixedHalf) >> 16 }
func fixedCeilToInt(x int32) int32  { return (x + fixed1 - 1) >> 16 }
func fixedFloorToInt(x int32) int32 { return x >> 16 }

func fixedCeilToFixed(x int32) int32  { return int32(uint32(x+fixed1-1) & 0xFFFF0000) }
func fixedFloorToFixed(x int32) int32 { return int32(uint32(x) & 0xFFFF0000) }
func fixedRoundToFixed(x int32) int32 { return int32(uint32(x+fixedHalf) & 0xFFFF0000) }

func intToFixed(n int32) int32 { return int32(uint32(n) << 16) }

func fdot6ToFixed(x int32) int32 { return leftShift(x, 10) }
func fixedToFDot6(x int32) int32 { return x >> 10 }
func fdot6Round(x int32) int32   { return (x + 32) >> 6 }

func clz32(x uint32) int32 { return int32(bits.LeadingZeros32(x)) }

// f2i converts as x86 cvttss2si does: truncation, with NaN and out of range
// values giving MinInt32. Go leaves those cases to the platform.
func f2i(f float32) int32 {
	if !(f >= -2147483648 && f < 2147483648) {
		return math.MinInt32
	}
	return int32(f)
}

func floatSat2int(x float32) int32 {
	const maxF = 2147483520
	const minF = -2147483520
	if !(x < maxF) {
		x = maxF
	}
	if !(x > minF) {
		x = minF
	}
	return int32(x)
}

func doubleSat2int(x float64) int32 {
	if !(x < math.MaxInt32) {
		x = math.MaxInt32
	}
	if !(x > math.MinInt32) {
		x = math.MinInt32
	}
	return int32(x)
}

func isFinite32(f float32) bool { return f-f == 0 }

func fminf(a, b float32) float32 {
	if a != a {
		return b
	}
	if b != b {
		return a
	}
	if a < b {
		return a
	}
	return b
}

func fmaxf(a, b float32) float32 {
	if a != a {
		return b
	}
	if b != b {
		return a
	}
	if a > b {
		return a
	}
	return b
}

func min32(a, b int32) int32 {
	if b < a {
		return b
	}
	return a
}

func max32(a, b int32) int32 {
	if a < b {
		return b
	}
	return a
}
