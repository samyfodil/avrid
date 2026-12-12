package kern

// CoverMask sets mask[i] to the 8-bit mask of a shadow pixel from its
// clip coverage acc[i], 255 being full, and its shadow coverage cov[i]:
// with a = float32(min(acc[i], 255)), m = (k[0] + k[1]*a) * (k[2] +
// k[3]*cov[i]), each factor rounded once, and mask[i] = byte(min(m+0.5,
// 255)). k[1] and k[3] are 1 or -1 and k[0] and k[2] 0, 1 or 255, so a
// factor is 255-a, a, 1-cov or cov. It returns the bounds lo, hi of the
// mask's nonzero bytes, lo == hi if there are none. len(acc) ==
// len(cov) == len(mask).
func CoverMask(mask []byte, acc []uint16, cov []float32, k *[4]float32) (lo, hi int) {
	n := len(mask)
	acc, cov = acc[:n], cov[:n]
	m := 0
	if gradAsm {
		m = n &^ 7
		for i := 0; i < m; i += chunk {
			c := min(chunk, m-i)
			coverMask8(&mask[i], &acc[i], &cov[i], c, k)
		}
	}
	coverMaskRef(mask[m:], acc[m:], cov[m:], k)
	for lo < n && mask[lo] == 0 {
		lo++
	}
	hi = n
	for hi > lo && mask[hi-1] == 0 {
		hi--
	}
	return lo, hi
}

func coverMaskRef(mask []byte, acc []uint16, cov []float32, k *[4]float32) {
	for i := range mask {
		a := float32(min(acc[i], 255))
		m := float32(FMA32(k[1], a, k[0]) * FMA32(k[3], cov[i], k[2]))
		mask[i] = byte(min(m+0.5, 255))
	}
}

// FullRun is the length of the run of 255s that cov starts with.
func FullRun(cov []byte) int {
	if fullRunAsm && len(cov) >= 16 {
		return fullRun16(&cov[0], len(cov))
	}
	return fullRunRef(cov)
}

func fullRunRef(cov []byte) int {
	for i, v := range cov {
		if v != 255 {
			return i
		}
	}
	return len(cov)
}
