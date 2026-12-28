package aac

import "math"

// exp2fi is exp2fi of aacsbr.c: 2^x as a float.
func exp2fi(x int) float32 {
	switch {
	case -126 <= x && x <= 128:
		return math.Float32frombits(uint32(x+127) << 23)
	case x > 128:
		return float32(math.Inf(1))
	case x > -150:
		return math.Float32frombits(1 << (x + 149))
	}
	return 0
}

var exp2Tab = [2]float64{1, math.Sqrt2}

// dequant is sbr_dequant: the envelope and noise scalefactors.
func (s *sbrContext) dequant(idAAC int) {
	d0, d1 := &s.data[0], &s.data[1]
	if idAAC == typeCPE && s.coupling {
		pan := 24
		if d0.ampRes != 0 {
			pan = 12
		}
		for e := 1; e <= d0.numEnv; e++ {
			for k := 0; k < s.n[d0.freqRes[e]]; k++ {
				q0, q1 := int(d0.envFacsQ[e][k]), int(d1.envFacsQ[e][k])
				var t1, t2 float32
				if d0.ampRes != 0 {
					t1 = exp2fi(q0 + 7)
					t2 = exp2fi(pan - q1)
				} else {
					t1 = float32(float64(exp2fi(q0>>1+7)) * exp2Tab[q0&1])
					t2 = float32(float64(exp2fi((pan-q1)>>1)) * exp2Tab[(pan-q1)&1])
				}
				if float64(t1) > 1e20 {
					t1 = 1
				}
				fac := t1 / (1 + t2)
				d0.envFacs[e][k] = fac
				d1.envFacs[e][k] = float32(fac * t2)
			}
		}
		for e := 1; e <= d0.numNoise; e++ {
			for k := 0; k < s.nQ; k++ {
				t1 := exp2fi(noiseFloorOffset - int(d0.noiseFacsQ[e][k]) + 1)
				t2 := exp2fi(12 - int(d1.noiseFacsQ[e][k]))
				fac := t1 / (1 + t2)
				d0.noiseFacs[e][k] = fac
				d1.noiseFacs[e][k] = float32(fac * t2)
			}
		}
		return
	}
	nch := 1
	if idAAC == typeCPE {
		nch = 2
	}
	for ch := 0; ch < nch; ch++ {
		d := &s.data[ch]
		for e := 1; e <= d.numEnv; e++ {
			for k := 0; k < s.n[d.freqRes[e]]; k++ {
				q := int(d.envFacsQ[e][k])
				var f float32
				if d.ampRes != 0 {
					f = exp2fi(q + 6)
				} else {
					f = float32(float64(exp2fi(q>>1+6)) * exp2Tab[q&1])
				}
				if float64(f) > 1e20 {
					f = 1
				}
				d.envFacs[e][k] = f
			}
		}
		for e := 1; e <= d.numNoise; e++ {
			for k := 0; k < s.nQ; k++ {
				d.noiseFacs[e][k] = exp2fi(noiseFloorOffset - int(d.noiseFacsQ[e][k]))
			}
		}
	}
}

// qmfAnalysis is sbr_qmf_analysis: 32 time slots of 32 subbands from 1024
// samples.
func (s *sbrContext) qmfAnalysis(in []float32, d *sbrData, w *[32][32][2]float32) {
	x, z := d.analysis[:], s.scratch[:]
	copy(x[:288], x[1024:])
	copy(x[288:], in[:1024])
	for i := 0; i < 32; i++ {
		vectorFmulReverse(z, sbrQMFWindowDS[:], x[32*i:32*i+320])
		sum64x5(z)
		qmfPreShuffle(z)
		s.mdctAna.transform(z[:64], z[64:128])
		qmfPostShuffle(&w[i], z)
	}
}

// qmfSynthesis is sbr_qmf_synthesis: 2048 samples, or 1024 downsampled,
// from 32 time slots of 64 subbands.
func (s *sbrContext) qmfSynthesis(out []float32, x *[2][38][64]float32, d *sbrData, div bool) {
	win, step, n, saved := sbrQMFWindowUS[:], 128, 64, 1280-128
	if div {
		win, step, n, saved = sbrQMFWindowDS[:], 64, 32, (1280-128)>>1
	}
	buf0, buf1 := s.scratch[:64], s.scratch[64:128]
	v0 := d.synth[:]
	for i := 0; i < 32; i++ {
		if d.synthOff < step {
			copy(v0[sbrSynthBuf-saved:], v0[:saved])
			d.synthOff = sbrSynthBuf - saved - step
		} else {
			d.synthOff -= step
		}
		v := v0[d.synthOff:]
		if div {
			re, im := &x[0][i], &x[1][i]
			for k := 0; k < 32; k++ {
				re[k] = negf(re[k])
				re[32+k] = im[31-k]
			}
			s.mdct.transform(buf0, re[:])
			qmfDeintNeg(v, buf0)
		} else {
			negOdd64(x[1][i][:])
			s.mdct.transform(buf0, x[0][i][:])
			s.mdct.transform(buf1, x[1][i][:])
			qmfDeintBfly(v, buf1, buf0)
		}
		o := out[i*n : i*n+n]
		vectorFmul(o, v, win)
		vectorFmulAdd(o, v[192>>s2i(div):], win[n:], o)
		vectorFmulAdd(o, v[256>>s2i(div):], win[2*n:], o)
		vectorFmulAdd(o, v[448>>s2i(div):], win[3*n:], o)
		vectorFmulAdd(o, v[512>>s2i(div):], win[4*n:], o)
		vectorFmulAdd(o, v[704>>s2i(div):], win[5*n:], o)
		vectorFmulAdd(o, v[768>>s2i(div):], win[6*n:], o)
		vectorFmulAdd(o, v[960>>s2i(div):], win[7*n:], o)
		vectorFmulAdd(o, v[1024>>s2i(div):], win[8*n:], o)
		vectorFmulAdd(o, v[1216>>s2i(div):], win[9*n:], o)
	}
}

func s2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// lfGen is sbr_lf_gen: the low band from this frame's and the last
// frame's QMF.
func (s *sbrContext) lfGen(d *sbrData) {
	s.xLow = [32][40][2]float32{}
	w := &d.w[d.yPos]
	for k := 0; k < s.kx[1]; k++ {
		for i := 8; i < 40; i++ {
			s.xLow[k][i] = w[i-8][k]
		}
	}
	w = &d.w[1-d.yPos]
	for k := 0; k < s.kx[0]; k++ {
		for i := 0; i < 8; i++ {
			s.xLow[k][i] = w[i+24][k]
		}
	}
}

// hfInverseFilter is sbr_hf_inverse_filter: the prediction coefficients
// of the low band (4.6.18.6.2).
func (s *sbrContext) hfInverseFilter() {
	var phi [3][2][2]float32
	for k := 0; k < min(s.k[0], 32); k++ {
		autocorrelate(&s.xLow[k], &phi)
		a0, a1 := &s.alpha0[k], &s.alpha1[k]
		dk := float32(phi[2][1][0]*phi[1][0][0]) -
			(float32(phi[1][1][0]*phi[1][1][0])+float32(phi[1][1][1]*phi[1][1][1]))/1.000001
		if dk == 0 {
			a1[0], a1[1] = 0, 0
		} else {
			re := float32(phi[0][0][0]*phi[1][1][0]) - float32(phi[0][0][1]*phi[1][1][1]) - float32(phi[0][1][0]*phi[1][0][0])
			im := float32(phi[0][0][0]*phi[1][1][1]) + float32(phi[0][0][1]*phi[1][1][0]) - float32(phi[0][1][1]*phi[1][0][0])
			a1[0] = re / dk
			a1[1] = im / dk
		}
		if phi[1][0][0] == 0 {
			a0[0], a0[1] = 0, 0
		} else {
			re := phi[0][0][0] + float32(a1[0]*phi[1][1][0]) + float32(a1[1]*phi[1][1][1])
			im := phi[0][0][1] + float32(a1[1]*phi[1][1][0]) - float32(a1[0]*phi[1][1][1])
			a0[0] = -re / phi[1][0][0]
			a0[1] = -im / phi[1][0][0]
		}
		if float32(a1[0]*a1[0])+float32(a1[1]*a1[1]) >= 16 ||
			float32(a0[0]*a0[0])+float32(a0[1]*a0[1]) >= 16 {
			*a0, *a1 = [2]float32{}, [2]float32{}
		}
	}
}

// chirp is sbr_chirp, the chirp factors (4.6.18.6.2).
func (s *sbrContext) chirp(d *sbrData) {
	bwTab := [4]float32{0, 0.75, 0.9, 0.98}
	for i := 0; i < s.nQ; i++ {
		var bw float32
		if d.invfMode[0][i]+d.invfMode[1][i] == 1 {
			bw = 0.6
		} else {
			bw = bwTab[d.invfMode[0][i]]
		}
		if bw < d.bw[i] {
			bw = float32(0.75*bw) + float32(0.25*d.bw[i])
		} else {
			bw = float32(0.90625*bw) + float32(0.09375*d.bw[i])
		}
		if bw < 0.015625 {
			bw = 0
		}
		d.bw[i] = bw
	}
}

// hfGenerate is sbr_hf_gen, the high band from patches of the low band
// (4.6.18.6.3).
func (s *sbrContext) hfGenerate(d *sbrData) {
	g, k := 0, s.kx[1]
	for j := 0; j < s.numPatches; j++ {
		for x := 0; x < int(s.patchNum[j]); x, k = x+1, k+1 {
			p := int(s.patchStart[j]) + x
			for g <= s.nQ && k >= int(s.fTableNoise[g]) {
				g++
			}
			g--
			if g < 0 || k >= 64 || p >= 32 {
				return
			}
			hfGen(&s.xHigh[k], &s.xLow[p], s.alpha0[p], s.alpha1[p], d.bw[g], 2*int(d.tEnv[0]), 2*int(d.tEnv[d.numEnv]))
		}
	}
	for ; k < s.m[1]+s.kx[1]; k++ {
		s.xHigh[k] = [40][2]float32{}
	}
}

// mapping is sbr_mapping: the envelope, noise and sinusoid data on the QMF
// subbands.
func (s *sbrContext) mapping(d *sbrData) bool {
	for e := 1; e < 8; e++ {
		d.sIndexMapped[e] = [48]uint8{}
	}
	kx := s.kx[1]
	for e := 0; e < d.numEnv; e++ {
		ilim := s.n[d.freqRes[e+1]]
		table := s.fTableLow[:]
		if d.freqRes[e+1] != 0 {
			table = s.fTableHigh[:]
		}
		if kx != int(table[0]) {
			s.turnoff()
			return false
		}
		for i := 0; i < ilim; i++ {
			for m := int(table[i]); m < int(table[i+1]); m++ {
				s.eOrigMapped[e][m-kx] = d.envFacs[e+1][i]
			}
		}
		k := 0
		if d.numNoise > 1 && d.tEnv[e] >= d.tQ[1] {
			k = 1
		}
		for i := 0; i < s.nQ; i++ {
			for m := int(s.fTableNoise[i]); m < int(s.fTableNoise[i+1]); m++ {
				s.qMapped[e][m-kx] = d.noiseFacs[k+1][i]
			}
		}
		if d.addHarmonicFlag {
			for i := 0; i < s.n[1]; i++ {
				mid := (int(s.fTableHigh[i])+int(s.fTableHigh[i+1]))>>1 - kx
				v := uint8(0)
				if e >= d.eA[1] || d.sIndexMapped[0][mid] == 1 {
					v = d.addHarmonic[i]
				}
				d.sIndexMapped[e+1][mid] = v
			}
		}
		for i := 0; i < ilim; i++ {
			present := uint8(0)
			for m := int(table[i]); m < int(table[i+1]); m++ {
				if d.sIndexMapped[e+1][m-kx] != 0 {
					present = 1
					break
				}
			}
			for m := int(table[i]); m < int(table[i+1]); m++ {
				s.sMapped[e][m-kx] = present
			}
		}
	}
	d.sIndexMapped[0] = d.sIndexMapped[d.numEnv]
	return true
}

// envEstimate is sbr_env_estimate, the energy of the generated high band
// (4.6.18.7.3).
func (s *sbrContext) envEstimate(d *sbrData) {
	kx := s.kx[1]
	for e := 0; e < d.numEnv; e++ {
		ilb := int(d.tEnv[e])*2 + envAdjOffset
		iub := int(d.tEnv[e+1])*2 + envAdjOffset
		if ilb >= 40 {
			return
		}
		if s.interpolFreq {
			recip := 0.5 / float32(int(d.tEnv[e+1])-int(d.tEnv[e]))
			for m := 0; m < s.m[1]; m++ {
				s.eCurr[e][m] = float32(sumSquare(s.xHigh[m+kx][ilb:], iub-ilb) * recip)
			}
			continue
		}
		size := 2 * (int(d.tEnv[e+1]) - int(d.tEnv[e]))
		table := s.fTableLow[:]
		if d.freqRes[e+1] != 0 {
			table = s.fTableHigh[:]
		}
		for p := 0; p < s.n[d.freqRes[e+1]]; p++ {
			var sum float32
			den := size * (int(table[p+1]) - int(table[p]))
			for k := int(table[p]); k < int(table[p+1]); k++ {
				sum += sumSquare(s.xHigh[k][ilb:], iub-ilb)
			}
			sum /= float32(den)
			for k := int(table[p]); k < int(table[p+1]); k++ {
				s.eCurr[e][k-kx] = sum
			}
		}
	}
}

const (
	fltMin = 0x1p-126
	fltEps = 0x1p-23
)

var limGain = func() [4]float32 {
	g := [4]float64{0.70795, 1.0, 1.41254, 10000000000}
	return [4]float32{float32(g[0]), float32(g[1]), float32(g[2]), float32(g[3])}
}()

// gainCalc is sbr_gain_calc: the gains, noise and sinusoid levels of each
// limiter band (4.6.18.7.4).
func (s *sbrContext) gainCalc(d *sbrData) {
	kx := s.kx[1]
	for e := 0; e < d.numEnv; e++ {
		delta := 1
		if e == d.eA[1] || e == d.eA[0] {
			delta = 0
		}
		eo, qmap, ec := &s.eOrigMapped[e], &s.qMapped[e], &s.eCurr[e]
		qm, sm, gain := &s.qM[e], &s.sM[e], &s.gain[e]
		for k := 0; k < s.nLim; k++ {
			lo, hi := int(s.fTableLim[k])-kx, int(s.fTableLim[k+1])-kx
			for m := lo; m < hi; m++ {
				temp := eo[m] / (1 + qmap[m])
				qm[m] = sqrtf(temp * qmap[m])
				sm[m] = sqrtf(temp * float32(d.sIndexMapped[e+1][m]))
				if s.sMapped[e][m] == 0 {
					gain[m] = sqrtf(eo[m] / ((1 + ec[m]) * (1 + float32(qmap[m]*float32(delta)))))
				} else {
					gain[m] = sqrtf(float32(eo[m]*qmap[m]) / ((1 + ec[m]) * (1 + qmap[m])))
				}
				gain[m] += fltMin
			}
			var sum0, sum1 float32
			for m := lo; m < hi; m++ {
				sum0 += eo[m]
				sum1 += ec[m]
			}
			gainMax := float32(limGain[s.limiterGains] * sqrtf((fltEps+sum0)/(fltEps+sum1)))
			gainMax = fmin(100000, gainMax)
			for m := lo; m < hi; m++ {
				qmMax := float32(qm[m]*gainMax) / gain[m]
				qm[m] = fmin(qm[m], qmMax)
				gain[m] = fmin(gain[m], gainMax)
			}
			sum0, sum1 = 0, 0
			for m := lo; m < hi; m++ {
				noise := float32(0)
				if delta != 0 && sm[m] == 0 {
					noise = 1
				}
				sum0 += eo[m]
				sum1 += (float32(float32(ec[m]*gain[m])*gain[m]) + float32(sm[m]*sm[m])) + float32(float32(noise*qm[m])*qm[m])
			}
			boost := sqrtf((fltEps + sum0) / (fltEps + sum1))
			boost = fmin(1.584893192, boost)
			for m := lo; m < hi; m++ {
				gain[m] = float32(gain[m] * boost)
				qm[m] = float32(qm[m] * boost)
				sm[m] = float32(sm[m] * boost)
			}
		}
	}
}

// fmin is FFMIN(a, b).
func fmin(a, b float32) float32 {
	if a > b {
		return b
	}
	return a
}

func sqrtf(x float32) float32 { return float32(math.Sqrt(float64(x))) }

var hSmooth = func() [5]float32 {
	h := [5]float64{0.33333333333333, 0.30150283239582, 0.21816949906249, 0.11516383427084, 0.03183050093751}
	return [5]float32{float32(h[0]), float32(h[1]), float32(h[2]), float32(h[3]), float32(h[4])}
}()

// hfAssemble is sbr_hf_assemble: the adjusted high band with noise and
// sinusoids added (4.6.18.7.5).
func (s *sbrContext) hfAssemble(y1 *[38][64][2]float32, d *sbrData) {
	hSL := 4
	if s.smoothingMode {
		hSL = 0
	}
	kx, mMax := s.kx[1], s.m[1]
	gt, qt := &d.gTemp, &d.qTemp
	noise, sine := d.indexNoise, d.indexSine
	t0 := 2 * int(d.tEnv[0])
	if s.reset {
		for i := 0; i < hSL; i++ {
			copy(gt[i+t0][:mMax], s.gain[0][:])
			copy(qt[i+t0][:mMax], s.qM[0][:])
		}
	} else if hSL != 0 {
		old := 2 * int(d.tEnvNumEnvOld)
		for i := 0; i < 4; i++ {
			gt[i+t0] = gt[i+old]
			qt[i+t0] = qt[i+old]
		}
	}
	for e := 0; e < d.numEnv; e++ {
		for i := 2 * int(d.tEnv[e]); i < 2*int(d.tEnv[e+1]); i++ {
			copy(gt[hSL+i][:mMax], s.gain[e][:])
			copy(qt[hSL+i][:mMax], s.qM[e][:])
		}
	}
	var gFiltTab, qFiltTab [48]float32
	for e := 0; e < d.numEnv; e++ {
		for i := 2 * int(d.tEnv[e]); i < 2*int(d.tEnv[e+1]); i++ {
			var gFilt, qFilt []float32
			if hSL != 0 && e != d.eA[0] && e != d.eA[1] {
				gFilt, qFilt = gFiltTab[:], qFiltTab[:]
				for m := 0; m < mMax; m++ {
					idx := i + hSL
					var g, q float32
					for j := 0; j <= hSL; j++ {
						g += float32(gt[idx-j][m] * hSmooth[j])
						q += float32(qt[idx-j][m] * hSmooth[j])
					}
					gFilt[m], qFilt[m] = g, q
				}
			} else {
				gFilt, qFilt = gt[i+hSL][:], qt[i][:]
			}
			y := y1[i][kx:]
			hfGFilt(y, &s.xHigh, kx, gFilt, mMax, i+envAdjOffset)
			if e != d.eA[0] && e != d.eA[1] {
				hfApplyNoise(y, s.sM[e][:], qFilt, noise, kx, mMax, sine)
			} else {
				idx := sine & 1
				a := 1 - ((sine + kx&1) & 2)
				b := (a ^ -idx) + idx
				fa, fb := float32(a), float32(b)
				in := &s.sM[e]
				m := 0
				for ; m+1 < mMax; m += 2 {
					y[m][idx] += float32(in[m] * fa)
					y[m+1][idx] += float32(in[m+1] * fb)
				}
				if mMax&1 != 0 {
					y[m][idx] += float32(in[m] * fa)
				}
			}
			noise = (noise + mMax) & 0x1ff
			sine = (sine + 1) & 3
		}
	}
	d.indexNoise, d.indexSine = noise, sine
}

// xGen is sbr_x_gen: the QMF matrix of the frame, low band and high band.
func (s *sbrContext) xGen(x *[2][38][64]float32, y0, y1 *[38][64][2]float32, d *sbrData) {
	iTemp := max(2*int(d.tEnvNumEnvOld)-32, 0)
	*x = [2][38][64]float32{}
	k := 0
	for ; k < s.kx[0]; k++ {
		for i := 0; i < iTemp; i++ {
			x[0][i][k] = s.xLow[k][i+envAdjOffset][0]
			x[1][i][k] = s.xLow[k][i+envAdjOffset][1]
		}
	}
	for ; k < s.kx[0]+s.m[0]; k++ {
		for i := 0; i < iTemp; i++ {
			x[0][i][k] = y0[i+32][k][0]
			x[1][i][k] = y0[i+32][k][1]
		}
	}
	for k = 0; k < s.kx[1]; k++ {
		for i := iTemp; i < 38; i++ {
			x[0][i][k] = s.xLow[k][i+envAdjOffset][0]
			x[1][i][k] = s.xLow[k][i+envAdjOffset][1]
		}
	}
	for ; k < s.kx[1]+s.m[1]; k++ {
		for i := iTemp; i < 32; i++ {
			x[0][i][k] = y1[i][k][0]
			x[1][i][k] = y1[i][k][1]
		}
	}
}

// apply is ff_aac_sbr_apply: l and r, each 1024 core samples, become 2048
// samples at twice the rate, or 1024 downsampled; with PS an SCE's r gets
// the right channel.
func (s *sbrContext) apply(m *m4aConfig, idAAC int, l, r []float32) {
	down := m.extSampleRate < s.sampleRate
	nch := 1
	if idAAC == typeCPE {
		nch = 2
	}
	if idAAC != s.idAAC {
		s.turnoff()
	}
	if s.start && !s.readyForDequant {
		s.turnoff()
	}
	if !s.kxAndMPushed {
		s.kx[0] = s.kx[1]
		s.m[0] = s.m[1]
	} else {
		s.kxAndMPushed = false
	}
	if s.start {
		s.dequant(idAAC)
		s.readyForDequant = false
	}
	for ch := 0; ch < nch; ch++ {
		d := &s.data[ch]
		in := l
		if ch != 0 {
			in = r
		}
		s.qmfAnalysis(in, d, &d.w[d.yPos])
		s.lfGen(d)
		d.yPos ^= 1
		if s.start {
			s.hfInverseFilter()
			s.chirp(d)
			s.hfGenerate(d)
			if s.mapping(d) {
				s.envEstimate(d)
				s.gainCalc(d)
				s.hfAssemble(&d.y[d.yPos], d)
			}
		}
		s.xGen(&s.x[ch], &d.y[1-d.yPos], &d.y[d.yPos], d)
	}
	if m.ps == 1 {
		if s.ps.start {
			s.ps.apply(&s.x[0], &s.x[1], s.kx[1]+s.m[1])
		} else {
			s.x[1] = s.x[0]
		}
		nch = 2
	}
	s.qmfSynthesis(l, &s.x[0], &s.data[0], down)
	if nch == 2 {
		s.qmfSynthesis(r, &s.x[1], &s.data[1], down)
	}
}
