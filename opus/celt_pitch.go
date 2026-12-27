package opus

const (
	plcPitchLagMax = 720
	plcPitchLagMin = 100
)

// pitchXcorr is celt_pitch_xcorr_c over xcorr_kernel_sse.
func pitchXcorr(x, y, xcorr []float32, n, maxPitch int) {
	i := 0
	for ; i < maxPitch-3; i += 4 {
		var sum [4]float32
		xcorrKernel(x, y[i:], &sum, n)
		copy(xcorr[i:i+4], sum[:])
	}
	for ; i < maxPitch; i++ {
		xcorr[i] = innerProd(x, y[i:], n)
	}
}

// autocorr is _celt_autocorr for float.
func autocorr(x, ac []float32, window []float32, ovl, lag, n int, xx []float32) {
	fastN := n - lag
	xp := x
	if ovl != 0 {
		copy(xx[:n], x[:n])
		for i := range ovl {
			w := window[i]
			xx[i] = float32(x[i] * w)
			xx[n-i-1] = float32(x[n-i-1] * w)
		}
		xp = xx
	}
	pitchXcorr(xp, xp, ac, fastN, lag+1)
	for k := 0; k <= lag; k++ {
		var d float32
		for i := k + fastN; i < n; i++ {
			d += float32(xp[i] * xp[i-k])
		}
		ac[k] += d
	}
}

// lpcFromAC is _celt_lpc for float.
func lpcFromAC(lpc, ac []float32, p int) {
	errv := ac[0]
	clear(lpc[:p])
	if !(ac[0] > 1e-10) {
		return
	}
	for i := range p {
		var rr float32
		for j := range i {
			rr += float32(lpc[j] * ac[i-j])
		}
		rr += ac[i+1]
		r := -(rr / errv)
		lpc[i] = r
		for j := range (i + 1) >> 1 {
			t1, t2 := lpc[j], lpc[i-1-j]
			lpc[j] = t1 + float32(r*t2)
			lpc[i-1-j] = t2 + float32(r*t1)
		}
		errv = errv - float32(float32(r*r)*errv)
		if errv <= float32(.001*ac[0]) {
			break
		}
	}
}

// fir is celt_fir_c over xcorr_kernel_sse: y = x filtered by num, x
// holding ord samples of history before x0.
func fir(x []float32, x0 int, num []float32, y []float32, n, ord int, rnum []float32) {
	for i := range ord {
		rnum[i] = num[ord-i-1]
	}
	i := 0
	for ; i < n-3; i += 4 {
		sum := [4]float32{x[x0+i], x[x0+i+1], x[x0+i+2], x[x0+i+3]}
		xcorrKernel(rnum, x[x0+i-ord:], &sum, ord)
		copy(y[i:i+4], sum[:])
	}
	for ; i < n; i++ {
		sum := x[x0+i]
		for j := range ord {
			sum += float32(rnum[j] * x[x0+i+j-ord])
		}
		y[i] = sum
	}
}

// iir is celt_iir (not SMALL_FOOTPRINT) in place on x, with y
// (n+ord values) and rden as scratch.
func iir(x []float32, den []float32, n, ord int, mem []float32, rden, y []float32) {
	for i := range ord {
		rden[i] = den[ord-i-1]
	}
	for i := range ord {
		y[i] = -mem[ord-i-1]
	}
	clear(y[ord : n+ord])
	i := 0
	for ; i < n-3; i += 4 {
		sum := [4]float32{x[i], x[i+1], x[i+2], x[i+3]}
		xcorrKernel(rden, y[i:], &sum, ord)
		y[i+ord] = -sum[0]
		x[i] = sum[0]
		sum[1] += float32(y[i+ord] * den[0])
		y[i+ord+1] = -sum[1]
		x[i+1] = sum[1]
		sum[2] += float32(y[i+ord+1] * den[0])
		sum[2] += float32(y[i+ord] * den[1])
		y[i+ord+2] = -sum[2]
		x[i+2] = sum[2]
		sum[3] += float32(y[i+ord+2] * den[0])
		sum[3] += float32(y[i+ord+1] * den[1])
		sum[3] += float32(y[i+ord] * den[2])
		y[i+ord+3] = -sum[3]
		x[i+3] = sum[3]
	}
	for ; i < n; i++ {
		sum := x[i]
		for j := range ord {
			sum -= float32(rden[j] * y[i+j])
		}
		y[i+ord] = sum
		x[i] = sum
	}
	for i := range ord {
		mem[i] = x[n-i-1]
	}
}

// fir5 is celt_fir5, in place.
func fir5(x []float32, num *[5]float32, n int) {
	var m0, m1, m2, m3, m4 float32
	for i := range n {
		sum := x[i]
		sum += float32(num[0] * m0)
		sum += float32(num[1] * m1)
		sum += float32(num[2] * m2)
		sum += float32(num[3] * m3)
		sum += float32(num[4] * m4)
		m4, m3, m2, m1 = m3, m2, m1, m0
		m0 = x[i]
		x[i] = sum
	}
}

// pitchDownsample is pitch_downsample for float.
func pitchDownsample(x [2][]float32, xlp []float32, n, c int) {
	h := n >> 1
	for i := 1; i < h; i++ {
		xlp[i] = float32(float32(.25*x[0][2*i-1])+float32(.25*x[0][2*i+1])) + float32(.5*x[0][2*i])
	}
	xlp[0] = float32(.25*x[0][1]) + float32(.5*x[0][0])
	if c == 2 {
		for i := 1; i < h; i++ {
			xlp[i] += float32(float32(.25*x[1][2*i-1])+float32(.25*x[1][2*i+1])) + float32(.5*x[1][2*i])
		}
		xlp[0] += float32(.25*x[1][1]) + float32(.5*x[1][0])
	}
	var ac [5]float32
	autocorr(xlp, ac[:], nil, 0, 4, h, nil)
	ac[0] = float32(ac[0] * 1.0001)
	for i := 1; i <= 4; i++ {
		f := float32(.008 * float32(i))
		ac[i] -= float32(float32(ac[i]*f) * f)
	}
	var lpc [4]float32
	lpcFromAC(lpc[:], ac[:], 4)
	tmp := float32(1)
	for i := range 4 {
		tmp = float32(.9 * tmp)
		lpc[i] = float32(lpc[i] * tmp)
	}
	const c1 = float32(.8)
	lpc2 := [5]float32{
		lpc[0] + .8,
		lpc[1] + float32(c1*lpc[0]),
		lpc[2] + float32(c1*lpc[1]),
		lpc[3] + float32(c1*lpc[2]),
		float32(c1 * lpc[3]),
	}
	fir5(xlp, &lpc2, h)
}

// findBestPitch is find_best_pitch for float.
func findBestPitch(xcorr, y []float32, n, maxPitch int, best *[2]int) {
	syy := float32(1)
	bestNum := [2]float32{-1, -1}
	var bestDen [2]float32
	best[0], best[1] = 0, 1
	for j := range n {
		syy += float32(y[j] * y[j])
	}
	for i := range maxPitch {
		if xcorr[i] > 0 {
			x16 := float32(xcorr[i] * 1e-12)
			num := float32(x16 * x16)
			if float32(num*bestDen[1]) > float32(bestNum[1]*syy) {
				if float32(num*bestDen[0]) > float32(bestNum[0]*syy) {
					bestNum[1], bestDen[1], best[1] = bestNum[0], bestDen[0], best[0]
					bestNum[0], bestDen[0], best[0] = num, syy, i
				} else {
					bestNum[1], bestDen[1], best[1] = num, syy, i
				}
			}
		}
		syy += float32(y[i+n]*y[i+n]) - float32(y[i]*y[i])
		syy = fmax(1, syy)
	}
}

// pitchSearch is pitch_search for float, with scratch for its
// decimated signals and correlations.
func pitchSearch(xlp, y []float32, n, maxPitch int, s *plcScratch) int {
	lag := n + maxPitch
	x4 := s.x4[:n>>2]
	y4 := s.y4[:lag>>2]
	xcorr := s.xcorr[:maxPitch>>1]
	for j := range x4 {
		x4[j] = xlp[2*j]
	}
	for j := range y4 {
		y4[j] = y[2*j]
	}
	var best [2]int
	pitchXcorr(x4, y4, xcorr, n>>2, maxPitch>>2)
	findBestPitch(xcorr, y4, n>>2, maxPitch>>2, &best)
	for i := range maxPitch >> 1 {
		xcorr[i] = 0
		if abs(i-2*best[0]) > 2 && abs(i-2*best[1]) > 2 {
			continue
		}
		xcorr[i] = fmax(-1, innerProd(xlp, y[i:], n>>1))
	}
	findBestPitch(xcorr, y, n>>1, maxPitch>>1, &best)
	offset := 0
	if best[0] > 0 && best[0] < (maxPitch>>1)-1 {
		a, b, c := xcorr[best[0]-1], xcorr[best[0]], xcorr[best[0]+1]
		if c-a > float32(.7*(b-a)) {
			offset = 1
		} else if a-c > float32(.7*(b-c)) {
			offset = -1
		}
	}
	return 2*best[0] - offset
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// plcScratch is the memory CELT's pitch-based concealment works in.
type plcScratch struct {
	lp    [decodeBufferSize >> 1]float32
	x4    [(decodeBufferSize - plcPitchLagMax) >> 2]float32
	y4    [decodeBufferSize >> 2]float32
	xcorr [(plcPitchLagMax - plcPitchLagMin) >> 1]float32
	exc   [maxPeriod + celtLPCOrder]float32
	fir   [maxPeriod]float32
	xx    [maxPeriod]float32
	rnum  [celtLPCOrder]float32
	iirY  [960 + overlap + celtLPCOrder]float32
	etmp  [overlap]float32
}

// plcPitch is celt_plc_pitch_search.
func plcPitch(mem [2][]float32, c int, s *plcScratch) int {
	pitchDownsample(mem, s.lp[:], decodeBufferSize, c)
	p := pitchSearch(s.lp[plcPitchLagMax>>1:], s.lp[:], decodeBufferSize-plcPitchLagMax, plcPitchLagMax-plcPitchLagMin, s)
	return plcPitchLagMax - p
}
