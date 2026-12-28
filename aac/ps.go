package aac

import "github.com/samyfodil/avrid/kern"

// Parametric stereo (ISO/IEC 14496-3 subpart 8, 8.6.4) as FFmpeg's
// aacps_common.c and aacps.c decode it, with the PSDSPContext functions
// ff_psdsp_init_x86 picks on a CPU with SSE4 and FMA3.

// Huffman codebooks of PS, in psHuffman's order.
const (
	huffIIDDf1 = iota
	huffIIDDt1
	huffIIDDf0
	huffIIDDt0
	huffICCDf
	huffICCDt
	huffIPDDf
	huffIPDDt
	huffOPDDf
	huffOPDDt
)

var (
	psNumEnvTab    = [2][4]int{{0, 1, 2, 4}, {1, 2, 3, 4}}
	psNrIIDICCPar  = [6]int{10, 20, 34, 10, 20, 34}
	psNrIPDOPDPar  = [6]int{5, 11, 17, 5, 11, 17}
	psHuffIID      = [4]int{huffIIDDf0, huffIIDDf1, huffIIDDt0, huffIIDDt1}
	psLog2Tab      = [5]uint{0, 0, 1, 1, 2}
	psNrParBands   = [2]int{20, 34}
	psNrIPDOPDBand = [2]int{11, 17}
	psNrBands      = [2]int{71, 91}
	psDecayCutoff  = [2]int{10, 32}
	psNrAllpass    = [2]int{30, 50}
	psShortDelay   = [2]int{42, 62}
	psG1Q2         = [7]float32{0, 0.01899487526049, 0, -0.07293139167538, 0, 0.30596630545168, 0.5}
	psAllpassA     = [3]float32{0.65143905753106, 0.56471812200776, 0.48954165955695}
)

// psContext is PSContext with its PSCommonContext.
type psContext struct {
	start          bool
	enableIID      bool
	iidQuant       int
	nrIIDPar       int
	nrIPDOPDPar    int
	enableICC      bool
	iccMode        int
	nrICCPar       int
	enableExt      bool
	frameClass     int
	numEnvOld      int
	numEnv         int
	enableIPDOPD   bool
	borderPosition [6]int
	iidPar         [5][34]int8
	iccPar         [5][34]int8
	ipdPar         [5][34]int8
	opdPar         [5][34]int8
	is34           int
	is34Old        int

	inBuf         [5][44][2]float32
	delay         [91][46][2]float32
	apDelay       [50][3][37][2]float32
	peakDecayNrg  [34]float32
	powerSmooth   [34]float32
	peakDecayDiff [34]float32
	h11, h12      [2][6][34]float32
	h21, h22      [2][6][34]float32
	lBuf, rBuf    [91][32][2]float32
	opdHist       [34]int8
	ipdHist       [34]int8
	power         [34][32]float32
	transientGain [34][32]float32
	iidMapped     [5][34]int8
	iccMapped     [5][34]int8
	ipdMapped     [5][34]int8
	opdMapped     [5][34]int8
}

// readPar is read_iid_data, read_icc_data and read_ipdopd_data.
func (p *psContext) readPar(r *bitReader, par *[5][34]int8, num, table, e int, dt bool, check func(int8) bool, mask int) bool {
	v := &psVLC[table]
	if dt {
		prev := e - 1
		if e == 0 {
			prev = p.numEnvOld - 1
		}
		prev = max(prev, 0)
		for b := 0; b < num; b++ {
			val := int(par[prev][b]) + v.decode(r)
			if mask != 0 {
				val &= mask
			}
			par[e][b] = int8(val)
			if check != nil && check(par[e][b]) {
				return false
			}
		}
		return true
	}
	val := 0
	for b := 0; b < num; b++ {
		val += v.decode(r)
		if mask != 0 {
			val &= mask
		}
		par[e][b] = int8(val)
		if check != nil && check(par[e][b]) {
			return false
		}
	}
	return true
}

func (p *psContext) badIID(v int8) bool { return max(int(v), -int(v)) > 7+8*p.iidQuant }

func badICC(v int8) bool { return uint8(v) > 7 }

// readExtension is ps_read_extension_data.
func (p *psContext) readExtension(r *bitReader, id uint32) int {
	start := r.pos
	if id != 0 {
		return 0
	}
	p.enableIPDOPD = r.flag()
	if p.enableIPDOPD {
		for e := 0; e < p.numEnv; e++ {
			dt := r.flag()
			t := huffIPDDf
			if dt {
				t = huffIPDDt
			}
			p.readPar(r, &p.ipdPar, p.nrIPDOPDPar, t, e, dt, nil, 7)
			dt = r.flag()
			t = huffOPDDf
			if dt {
				t = huffOPDDt
			}
			p.readPar(r, &p.opdPar, p.nrIPDOPDPar, t, e, dt, nil, 7)
		}
	}
	r.skip(1)
	return r.pos - start
}

// readData is ff_ps_read_data: the bits of the host it takes.
func (p *psContext) readData(host *bitReader, left int) int {
	r := *host
	header, ok := p.parse(&r)
	if ok {
		if n := r.pos - host.pos; n <= left {
			if header {
				p.start = true
			}
			host.skip(n)
			return n
		}
	}
	p.start = false
	host.skip(left)
	p.iidPar, p.iccPar = [5][34]int8{}, [5][34]int8{}
	p.ipdPar, p.opdPar = [5][34]int8{}, [5][34]int8{}
	return left
}

func (p *psContext) parse(r *bitReader) (header, ok bool) {
	header = r.flag()
	if header {
		if p.enableIID = r.flag(); p.enableIID {
			mode := int(r.bits(3))
			if mode > 5 {
				return header, false
			}
			p.nrIIDPar = psNrIIDICCPar[mode]
			p.iidQuant = 0
			if mode > 2 {
				p.iidQuant = 1
			}
			p.nrIPDOPDPar = psNrIPDOPDPar[mode]
		}
		if p.enableICC = r.flag(); p.enableICC {
			p.iccMode = int(r.bits(3))
			if p.iccMode > 5 {
				return header, false
			}
			p.nrICCPar = psNrIIDICCPar[p.iccMode]
		}
		p.enableExt = r.flag()
	}
	p.frameClass = int(r.bit())
	p.numEnvOld = p.numEnv
	p.numEnv = psNumEnvTab[p.frameClass][r.bits(2)]
	p.borderPosition[0] = -1
	if p.frameClass != 0 {
		for e := 1; e <= p.numEnv; e++ {
			p.borderPosition[e] = int(r.bits(5))
			if p.borderPosition[e] < p.borderPosition[e-1] {
				return header, false
			}
		}
	} else {
		for e := 1; e <= p.numEnv; e++ {
			p.borderPosition[e] = (e*32)>>psLog2Tab[p.numEnv] - 1
		}
	}
	if p.enableIID {
		for e := 0; e < p.numEnv; e++ {
			dt := r.flag()
			t := psHuffIID[2*s2i(dt)+p.iidQuant]
			if !p.readPar(r, &p.iidPar, p.nrIIDPar, t, e, dt, p.badIID, 0) {
				return header, false
			}
		}
	} else {
		p.iidPar = [5][34]int8{}
	}
	if p.enableICC {
		for e := 0; e < p.numEnv; e++ {
			dt := r.flag()
			t := huffICCDf
			if dt {
				t = huffICCDt
			}
			if !p.readPar(r, &p.iccPar, p.nrICCPar, t, e, dt, badICC, 0) {
				return header, false
			}
		}
	} else {
		p.iccPar = [5][34]int8{}
	}
	if p.enableExt {
		cnt := int(r.bits(4))
		if cnt == 15 {
			cnt += int(r.bits(8))
		}
		cnt *= 8
		for cnt > 7 {
			id := r.bits(2)
			cnt -= 2 + p.readExtension(r, id)
		}
		if cnt < 0 {
			return header, false
		}
		r.skip(cnt)
	}
	if p.numEnv == 0 || p.borderPosition[p.numEnv] < 31 {
		source := p.numEnvOld - 1
		if p.numEnv != 0 {
			source = p.numEnv - 1
		}
		if source >= 0 && source != p.numEnv {
			if p.enableIID {
				p.iidPar[p.numEnv] = p.iidPar[source]
			}
			if p.enableICC {
				p.iccPar[p.numEnv] = p.iccPar[source]
			}
			if p.enableIPDOPD {
				p.ipdPar[p.numEnv] = p.ipdPar[source]
				p.opdPar[p.numEnv] = p.opdPar[source]
			}
		}
		if p.enableIID {
			for b := 0; b < p.nrIIDPar; b++ {
				if p.badIID(p.iidPar[p.numEnv][b]) {
					return header, false
				}
			}
		}
		if p.enableICC {
			for b := 0; b < p.nrIIDPar; b++ {
				if badICC(p.iccPar[p.numEnv][b]) {
					return header, false
				}
			}
		}
		p.numEnv++
		p.borderPosition[p.numEnv] = 31
	}
	p.is34Old = p.is34
	if p.enableIID || p.enableICC {
		p.is34 = 0
		if p.enableIID && p.nrIIDPar == 34 || p.enableICC && p.nrICCPar == 34 {
			p.is34 = 1
		}
	}
	if !p.enableIPDOPD {
		p.ipdPar, p.opdPar = [5][34]int8{}, [5][34]int8{}
	}
	return header, true
}

// hybridAnalysisFMA is ff_ps_hybrid_analysis_fma3: n filtered values of
// in[0..12] into out; each lane sums its products by fused multiply-adds,
// the even and odd taps apart.
func hybridAnalysisFMA(out *[12][2]float32, in [][2]float32, filter [][8][2]float32) {
	in = in[:13]
	var re0, re1, im0, im1 [6]float32
	for j := 0; j < 6; j++ {
		re0[j] = in[j][0] + in[12-j][0]
		re1[j] = in[j][1] - in[12-j][1]
		im0[j] = in[j][1] + in[12-j][1]
		im1[j] = in[j][0] - in[12-j][0]
	}
	for i := range filter {
		f := &filter[i]
		var a, b, c, d [2]float32
		for h := 0; h < 2; h++ {
			a[h] = float32(f[h][1] * re1[h])
			b[h] = float32(f[h][0] * re0[h])
			c[h] = float32(f[h][1] * im1[h])
			d[h] = float32(f[h][0] * im0[h])
		}
		for j := 2; j < 6; j++ {
			h := j & 1
			a[h] = kern.FMA32(f[j][1], re1[j], a[h])
			b[h] = kern.FMA32(f[j][0], re0[j], b[h])
			c[h] = kern.FMA32(f[j][1], im1[j], c[h])
			d[h] = kern.FMA32(f[j][0], im0[j], d[h])
		}
		re := (b[1] - a[1]) + (b[0] - a[0])
		im := (d[1] + c[1]) + (d[0] + c[0])
		out[i][0] = kern.FMA32(in[6][0], f[6][0], re)
		out[i][1] = kern.FMA32(in[6][1], f[6][0], im)
	}
}

// hybrid2 is hybrid2_re.
func hybrid2(in [][2]float32, out *[91][32][2]float32, o int, reverse bool) {
	f := &psG1Q2
	sum, diff := o, o+1
	if reverse {
		sum, diff = o+1, o
	}
	for i := 0; i < 32; i++ {
		x := in[i:]
		reIn := float32(f[6] * x[6][0])
		imIn := float32(f[6] * x[6][1])
		var reOp, imOp float32
		for j := 0; j < 6; j += 2 {
			reOp += float32(f[j+1] * (x[j+1][0] + x[12-j-1][0]))
			imOp += float32(f[j+1] * (x[j+1][1] + x[12-j-1][1]))
		}
		out[sum][i] = [2]float32{reIn + reOp, imIn + imOp}
		out[diff][i] = [2]float32{reIn - reOp, imIn - imOp}
	}
}

// hybridAnalysis is hybrid_analysis: the QMF subbands of the lowest bands
// split further, the others interleaved after them.
func (p *psContext) hybridAnalysis(out *[91][32][2]float32, l *[2][38][64]float32, is34 int) {
	in := &p.inBuf
	for i := 0; i < 5; i++ {
		for j := 0; j < 38; j++ {
			in[i][j+6] = [2]float32{l[0][j][i], l[1][j][i]}
		}
	}
	var t [12][2]float32
	split := func(in [][2]float32, o int, filter [][8][2]float32) {
		for i := 0; i < 32; i++ {
			hybridAnalysisFMA(&t, in[i:], filter)
			for q := range filter {
				out[o+q][i] = t[q]
			}
		}
	}
	first, k0 := 7, 3
	if is34 != 0 {
		split(in[0][:], 0, psF34012[:])
		split(in[1][:], 12, psF3418[:])
		split(in[2][:], 20, psF3424[:])
		split(in[3][:], 24, psF3424[:])
		split(in[4][:], 28, psF3424[:])
		first, k0 = 27, 5
	} else {
		for i := 0; i < 32; i++ {
			hybridAnalysisFMA(&t, in[0][i:], psF2008[:])
			out[0][i] = t[6]
			out[1][i] = t[7]
			out[2][i] = t[0]
			out[3][i] = t[1]
			out[4][i] = [2]float32{t[2][0] + t[5][0], t[2][1] + t[5][1]}
			out[5][i] = [2]float32{t[3][0] + t[4][0], t[3][1] + t[4][1]}
		}
		hybrid2(in[1][:], out, 6, true)
		hybrid2(in[2][:], out, 8, false)
	}
	for i := k0; i < 64; i++ {
		for j := 0; j < 32; j++ {
			out[first+i][j] = [2]float32{l[0][j][i], l[1][j][i]}
		}
	}
	for i := 0; i < 5; i++ {
		copy(in[i][:6], in[i][32:38])
	}
}

// hybridSynthesis is hybrid_synthesis: the split bands summed back.
func hybridSynthesis(out *[2][38][64]float32, in *[91][32][2]float32, is34 int) {
	first, k0 := 7, 3
	if is34 != 0 {
		first, k0 = 27, 5
		for n := 0; n < 32; n++ {
			for b := 0; b < 5; b++ {
				out[0][n][b], out[1][n][b] = 0, 0
			}
			sum := func(b, from, cnt int) {
				for i := from; i < from+cnt; i++ {
					out[0][n][b] += in[i][n][0]
					out[1][n][b] += in[i][n][1]
				}
			}
			sum(0, 0, 12)
			sum(1, 12, 8)
			for i := 0; i < 4; i++ {
				out[0][n][2] += in[20+i][n][0]
				out[1][n][2] += in[20+i][n][1]
				out[0][n][3] += in[24+i][n][0]
				out[1][n][3] += in[24+i][n][1]
				out[0][n][4] += in[28+i][n][0]
				out[1][n][4] += in[28+i][n][1]
			}
		}
	} else {
		for n := 0; n < 32; n++ {
			for c := 0; c < 2; c++ {
				out[c][n][0] = in[0][n][c] + in[1][n][c] + in[2][n][c] + in[3][n][c] + in[4][n][c] + in[5][n][c]
				out[c][n][1] = in[6][n][c] + in[7][n][c]
				out[c][n][2] = in[8][n][c] + in[9][n][c]
			}
		}
	}
	for i := k0; i < 64; i++ {
		for n := 0; n < 32; n++ {
			out[0][n][i] = in[first+i][n][0]
			out[1][n][i] = in[first+i][n][1]
		}
	}
}

// decorrelate is ps_decorrelate_c: the all-pass filtered s through link
// delays, scaled by the transient gains.
func decorrelate(out [][2]float32, delay [][2]float32, ap *[3][37][2]float32, phi [2]float32, q *[3][2]float32, gain []float32, slope float32) {
	var ag [3]float32
	for m := range ag {
		ag[m] = psAllpassA[m] * slope
	}
	for n := 0; n < 32; n++ {
		re := float32(delay[n][0]*phi[0]) - float32(delay[n][1]*phi[1])
		im := float32(delay[n][0]*phi[1]) + float32(delay[n][1]*phi[0])
		for m := 0; m < 3; m++ {
			aRe, aIm := float32(ag[m]*re), float32(ag[m]*im)
			ld := ap[m][n+2-m]
			apdRe, apdIm := re, im
			re = float32(ld[0]*q[m][0]) - float32(ld[1]*q[m][1])
			re -= aRe
			im = float32(ld[0]*q[m][1]) + float32(ld[1]*q[m][0])
			im -= aIm
			ap[m][n+5][0] = apdRe + float32(ag[m]*re)
			ap[m][n+5][1] = apdIm + float32(ag[m]*im)
		}
		out[n][0] = float32(gain[n] * re)
		out[n][1] = float32(gain[n] * im)
	}
}

// decorrelation is decorrelation: transient detection and the
// decorrelated signal of s (8.6.4.5.2).
func (p *psContext) decorrelation(out, s *[91][32][2]float32, is34 int) {
	kToI := psKToI20[:]
	if is34 != 0 {
		kToI = psKToI34[:]
	}
	p.power = [34][32]float32{}
	if is34 != p.is34Old {
		p.peakDecayNrg = [34]float32{}
		p.powerSmooth = [34]float32{}
		p.peakDecayDiff = [34]float32{}
		p.delay = [91][46][2]float32{}
		p.apDelay = [50][3][37][2]float32{}
	}
	for k := 0; k < psNrBands[is34]; k++ {
		pw := &p.power[kToI[k]]
		for n := 0; n < 32; n++ {
			x := s[k][n]
			pw[n] += float32(x[0]*x[0]) + float32(x[1]*x[1])
		}
	}
	const peakDecay = float32(0.76592833836465)
	for i := 0; i < psNrParBands[is34]; i++ {
		for n := 0; n < 32; n++ {
			pw := p.power[i][n]
			decayed := float32(peakDecay * p.peakDecayNrg[i])
			if decayed > pw {
				p.peakDecayNrg[i] = decayed
			} else {
				p.peakDecayNrg[i] = pw
			}
			p.powerSmooth[i] += float32(0.25 * (pw - p.powerSmooth[i]))
			p.peakDecayDiff[i] += float32(0.25 * (p.peakDecayNrg[i] - pw - p.peakDecayDiff[i]))
			denom := float32(1.5 * p.peakDecayDiff[i])
			if denom > p.powerSmooth[i] {
				p.transientGain[i][n] = p.powerSmooth[i] / denom
			} else {
				p.transientGain[i][n] = 1
			}
		}
	}
	k := 0
	for ; k < psNrAllpass[is34]; k++ {
		slope := 1 - float32(0.05*float32(k-psDecayCutoff[is34]))
		slope = min(max(slope, 0), 1)
		p.shiftDelay(k, s)
		for m := 0; m < 3; m++ {
			copy(p.apDelay[k][m][:5], p.apDelay[k][m][32:])
		}
		decorrelate(out[k][:], p.delay[k][14-2:], &p.apDelay[k], psPhiFract[is34][k], &psQFractAllpass[is34][k], p.transientGain[kToI[k]][:], slope)
	}
	for ; k < psNrBands[is34]; k++ {
		p.shiftDelay(k, s)
		d := p.delay[k][14-1:]
		if k < psShortDelay[is34] {
			d = p.delay[k][14-14:]
		}
		g := &p.transientGain[kToI[k]]
		for n := 0; n < 32; n++ {
			out[k][n] = [2]float32{float32(d[n][0] * g[n]), float32(d[n][1] * g[n])}
		}
	}
}

func (p *psContext) shiftDelay(k int, s *[91][32][2]float32) {
	copy(p.delay[k][:14], p.delay[k][32:])
	copy(p.delay[k][14:], s[k][:])
}

func remapIdx20to34(dst, par *[34]int8, full bool) {
	if full {
		dst[33], dst[32] = par[19], par[19]
		dst[31], dst[30], dst[29], dst[28] = par[18], par[18], par[18], par[18]
		dst[27], dst[26] = par[17], par[17]
		dst[25], dst[24] = par[16], par[16]
		dst[23], dst[22] = par[15], par[15]
		dst[21], dst[20] = par[14], par[14]
		dst[19] = par[13]
		dst[18] = par[12]
		dst[17] = par[11]
	}
	dst[16] = par[10]
	dst[15], dst[14] = par[9], par[9]
	dst[13], dst[12] = par[8], par[8]
	dst[11] = par[7]
	dst[10] = par[6]
	dst[9], dst[8] = par[5], par[5]
	dst[7], dst[6] = par[4], par[4]
	dst[5] = par[3]
	dst[4] = (par[2] + par[3]) / 2
	dst[3] = par[2]
	dst[2] = par[1]
	dst[1] = (par[0] + par[1]) / 2
	dst[0] = par[0]
}

func remapIdx10to34(dst, par *[34]int8, full bool) {
	if full {
		for i := 28; i <= 33; i++ {
			dst[i] = par[9]
		}
		for i := 24; i <= 27; i++ {
			dst[i] = par[8]
		}
		for i := 20; i <= 23; i++ {
			dst[i] = par[7]
		}
		dst[19], dst[18] = par[6], par[6]
		dst[17], dst[16] = par[5], par[5]
	} else {
		dst[16] = 0
	}
	for i := 12; i <= 15; i++ {
		dst[i] = par[4]
	}
	dst[11], dst[10] = par[3], par[3]
	for i := 6; i <= 9; i++ {
		dst[i] = par[2]
	}
	dst[5], dst[4], dst[3] = par[1], par[1], par[1]
	dst[2], dst[1], dst[0] = par[0], par[0], par[0]
}

func remapIdx34to20(dst, par *[34]int8, full bool) {
	i8 := func(v int) int8 { return int8(v) }
	dst[0] = i8((2*int(par[0]) + int(par[1])) / 3)
	dst[1] = i8((int(par[1]) + 2*int(par[2])) / 3)
	dst[2] = i8((2*int(par[3]) + int(par[4])) / 3)
	dst[3] = i8((int(par[4]) + 2*int(par[5])) / 3)
	dst[4] = i8((int(par[6]) + int(par[7])) / 2)
	dst[5] = i8((int(par[8]) + int(par[9])) / 2)
	dst[6] = par[10]
	dst[7] = par[11]
	dst[8] = i8((int(par[12]) + int(par[13])) / 2)
	dst[9] = i8((int(par[14]) + int(par[15])) / 2)
	dst[10] = par[16]
	if full {
		dst[11] = par[17]
		dst[12] = par[18]
		dst[13] = par[19]
		dst[14] = i8((int(par[20]) + int(par[21])) / 2)
		dst[15] = i8((int(par[22]) + int(par[23])) / 2)
		dst[16] = i8((int(par[24]) + int(par[25])) / 2)
		dst[17] = i8((int(par[26]) + int(par[27])) / 2)
		dst[18] = i8((int(par[28]) + int(par[29]) + int(par[30]) + int(par[31])) / 4)
		dst[19] = i8((int(par[32]) + int(par[33])) / 2)
	}
}

func remapIdx10to20(dst, par *[34]int8, full bool) {
	b := 9
	if !full {
		b = 4
		dst[10] = 0
	}
	for ; b >= 0; b-- {
		dst[2*b+1], dst[2*b] = par[b], par[b]
	}
}

// remap is remap34 and remap20: the parameters on is34's bands, in dst
// or, when they are already, par itself.
func remap(dst, par *[5][34]int8, num, numEnv int, full bool, is34 int) *[5][34]int8 {
	var f func(dst, par *[34]int8, full bool)
	switch {
	case is34 != 0 && (num == 20 || num == 11):
		f = remapIdx20to34
	case is34 != 0 && (num == 10 || num == 5):
		f = remapIdx10to34
	case is34 == 0 && (num == 34 || num == 17):
		f = remapIdx34to20
	case is34 == 0 && (num == 10 || num == 5):
		f = remapIdx10to20
	default:
		return par
	}
	for e := 0; e < numEnv; e++ {
		f(&dst[e], &par[e], full)
	}
	return dst
}

func halfSum(a, b float32) float32 { return float32((a + b) * 0.5) }

// mapVal20to34 is map_val_20_to_34.
func mapVal20to34(p *[34]float32) {
	p[33], p[32] = p[19], p[19]
	p[31], p[30], p[29], p[28] = p[18], p[18], p[18], p[18]
	p[27], p[26] = p[17], p[17]
	p[25], p[24] = p[16], p[16]
	p[23], p[22] = p[15], p[15]
	p[21], p[20] = p[14], p[14]
	p[19] = p[13]
	p[18] = p[12]
	p[17] = p[11]
	p[16] = p[10]
	p[15], p[14] = p[9], p[9]
	p[13], p[12] = p[8], p[8]
	p[11] = p[7]
	p[10] = p[6]
	p[9], p[8] = p[5], p[5]
	p[7], p[6] = p[4], p[4]
	p[5] = p[3]
	p[4] = halfSum(p[2], p[3])
	p[3] = p[2]
	p[2] = p[1]
	p[1] = halfSum(p[0], p[1])
}

// mapVal34to20 is map_val_34_to_20.
func mapVal34to20(p *[34]float32) {
	p[0] = float32((float32(2*p[0]) + p[1]) * 0.33333333)
	p[1] = float32((p[1] + float32(2*p[2])) * 0.33333333)
	p[2] = float32((float32(2*p[3]) + p[4]) * 0.33333333)
	p[3] = float32((p[4] + float32(2*p[5])) * 0.33333333)
	p[4] = halfSum(p[6], p[7])
	p[5] = halfSum(p[8], p[9])
	p[6] = p[10]
	p[7] = p[11]
	p[8] = halfSum(p[12], p[13])
	p[9] = halfSum(p[14], p[15])
	p[10] = p[16]
	p[11] = p[17]
	p[12] = p[18]
	p[13] = p[19]
	p[14] = halfSum(p[20], p[21])
	p[15] = halfSum(p[22], p[23])
	p[16] = halfSum(p[24], p[25])
	p[17] = halfSum(p[26], p[27])
	p[18] = float32((p[28] + p[29] + p[30] + p[31]) * 0.25)
	p[19] = halfSum(p[32], p[33])
}

// stereoProcessing is stereo_processing: the mixing matrices from the
// parameters, interpolated across each envelope (8.6.4.6).
func (p *psContext) stereoProcessing(l, r *[91][32][2]float32, is34 int) {
	kToI := psKToI20[:]
	if is34 != 0 {
		kToI = psKToI34[:]
	}
	lut := &psHA
	if p.iccMode >= 3 {
		lut = &psHB
	}
	hs := [4]*[2][6][34]float32{&p.h11, &p.h12, &p.h21, &p.h22}
	if p.numEnvOld != 0 {
		for _, h := range hs {
			h[0][0] = h[0][p.numEnvOld]
			h[1][0] = h[1][p.numEnvOld]
		}
	}
	iid := remap(&p.iidMapped, &p.iidPar, p.nrIIDPar, p.numEnv, true, is34)
	icc := remap(&p.iccMapped, &p.iccPar, p.nrICCPar, p.numEnv, true, is34)
	ipd, opd := &p.ipdMapped, &p.opdMapped
	if p.enableIPDOPD {
		ipd = remap(&p.ipdMapped, &p.ipdPar, p.nrIPDOPDPar, p.numEnv, false, is34)
		opd = remap(&p.opdMapped, &p.opdPar, p.nrIPDOPDPar, p.numEnv, false, is34)
	}
	if is34 != 0 && p.is34Old == 0 {
		for _, h := range hs {
			mapVal20to34(&h[0][0])
			mapVal20to34(&h[1][0])
		}
		p.ipdHist, p.opdHist = [34]int8{}, [34]int8{}
	} else if is34 == 0 && p.is34Old != 0 {
		for _, h := range hs {
			mapVal34to20(&h[0][0])
			mapVal34to20(&h[1][0])
		}
		p.ipdHist, p.opdHist = [34]int8{}, [34]int8{}
	}
	for e := 0; e < p.numEnv; e++ {
		for b := 0; b < psNrParBands[is34]; b++ {
			hv := lut[int(iid[e][b])+7+23*p.iidQuant][icc[e][b]]
			h11, h12, h21, h22 := hv[0], hv[1], hv[2], hv[3]
			if p.enableIPDOPD && b < psNrIPDOPDBand[is34] {
				opdIdx := int(p.opdHist[b])*8 + int(opd[e][b])
				ipdIdx := int(p.ipdHist[b])*8 + int(ipd[e][b])
				opdRe, opdIm := pdReSmooth[opdIdx], pdImSmooth[opdIdx]
				ipdRe, ipdIm := pdReSmooth[ipdIdx], pdImSmooth[ipdIdx]
				p.opdHist[b] = int8(opdIdx & 0x3f)
				p.ipdHist[b] = int8(ipdIdx & 0x3f)
				adjRe := float32(opdRe*ipdRe) + float32(opdIm*ipdIm)
				adjIm := float32(opdIm*ipdRe) - float32(opdRe*ipdIm)
				p.h11[1][e+1][b] = float32(h11 * opdIm)
				h11 = float32(h11 * opdRe)
				p.h12[1][e+1][b] = float32(h12 * adjIm)
				h12 = float32(h12 * adjRe)
				p.h21[1][e+1][b] = float32(h21 * opdIm)
				h21 = float32(h21 * opdRe)
				p.h22[1][e+1][b] = float32(h22 * adjIm)
				h22 = float32(h22 * adjRe)
			}
			p.h11[0][e+1][b] = h11
			p.h12[0][e+1][b] = h12
			p.h21[0][e+1][b] = h21
			p.h22[0][e+1][b] = h22
		}
		start, stop := p.borderPosition[e], p.borderPosition[e+1]
		width := float32(1)
		if stop != start {
			width = 1 / float32(stop-start)
		}
		for k := 0; k < psNrBands[is34]; k++ {
			b := int(kToI[k])
			var h, step [2][4]float32
			for i, hm := range hs {
				h[0][i] = hm[0][e][b]
			}
			if p.enableIPDOPD {
				neg := is34 != 0 && k <= 13 && k >= 9 || is34 == 0 && k <= 1
				for i, hm := range hs {
					h[1][i] = hm[1][e][b]
					if neg {
						h[1][i] = -h[1][i]
					}
				}
			}
			for i, hm := range hs {
				step[0][i] = float32((hm[0][e+1][b] - h[0][i]) * width)
				if p.enableIPDOPD {
					step[1][i] = float32((hm[1][e+1][b] - h[1][i]) * width)
				}
			}
			if stop == start {
				continue
			}
			lk, rk := l[k][1+start:1+stop], r[k][1+start:1+stop]
			if p.enableIPDOPD {
				stereoInterpolateIPDOPD(lk, rk, &h, &step)
			} else {
				stereoInterpolate(lk, rk, &h, &step)
			}
		}
	}
}

// stereoInterpolate is ff_ps_stereo_interpolate_sse3.
func stereoInterpolate(l, r [][2]float32, h, step *[2][4]float32) {
	h0, h1, h2, h3 := h[0][0], h[0][1], h[0][2], h[0][3]
	r = r[:len(l)]
	for n := range l {
		h0 += step[0][0]
		h1 += step[0][1]
		h2 += step[0][2]
		h3 += step[0][3]
		lRe, lIm, rRe, rIm := l[n][0], l[n][1], r[n][0], r[n][1]
		l[n][0] = float32(h0*lRe) + float32(h2*rRe)
		l[n][1] = float32(h0*lIm) + float32(h2*rIm)
		r[n][0] = float32(h1*lRe) + float32(h3*rRe)
		r[n][1] = float32(h1*lIm) + float32(h3*rIm)
	}
}

// stereoInterpolateIPDOPD is ff_ps_stereo_interpolate_ipdopd_sse3.
func stereoInterpolateIPDOPD(l, r [][2]float32, h, step *[2][4]float32) {
	a, b := h[0], h[1]
	r = r[:len(l)]
	for n := range l {
		for i := 0; i < 4; i++ {
			a[i] += step[0][i]
			b[i] += step[1][i]
		}
		lRe, lIm, rRe, rIm := l[n][0], l[n][1], r[n][0], r[n][1]
		l[n][0] = float32(a[0]*lRe) + float32(a[2]*rRe) - float32(b[0]*lIm) - float32(b[2]*rIm)
		l[n][1] = float32(a[0]*lIm) + float32(a[2]*rIm) + float32(b[0]*lRe) + float32(b[2]*rRe)
		r[n][0] = float32(a[1]*lRe) + float32(a[3]*rRe) - float32(b[1]*lIm) - float32(b[3]*rIm)
		r[n][1] = float32(a[1]*lIm) + float32(a[3]*rIm) + float32(b[1]*lRe) + float32(b[3]*rRe)
	}
}

// apply is ff_ps_apply: l becomes the left channel's QMF matrix and r the
// right's, both from l, for the top subbands.
func (p *psContext) apply(l, r *[2][38][64]float32, top int) {
	is34 := p.is34
	top += psNrBands[is34] - 64
	for k := top; k < psNrBands[is34]; k++ {
		p.delay[k] = [46][2]float32{}
	}
	for k := top; k < psNrAllpass[is34]; k++ {
		p.apDelay[k] = [3][37][2]float32{}
	}
	p.hybridAnalysis(&p.lBuf, l, is34)
	p.decorrelation(&p.rBuf, &p.lBuf, is34)
	p.stereoProcessing(&p.lBuf, &p.rBuf, is34)
	hybridSynthesis(l, &p.lBuf, is34)
	hybridSynthesis(r, &p.rBuf, is34)
}
