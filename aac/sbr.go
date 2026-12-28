package aac

import (
	"math"
	"slices"
	"sync"

	"github.com/samyfodil/avrid/kern"
)

// Spectral band replication (ISO/IEC 14496-3 subpart 4, 4.6.18) as
// FFmpeg's aacsbr_template.c and aacsbr.c decode it.

const (
	sbrSynthBuf      = (1280 - 128) * 2
	envAdjOffset     = 2 // ENVELOPE_ADJUSTMENT_OFFSET
	noiseFloorOffset = 6
)

// Frame classes.
const (
	fixfix = iota
	fixvar
	varfix
	varvar
)

// The SBR Huffman codebooks, in sbrHuffman's order.
const (
	tEnv15 = iota
	fEnv15
	tEnvBal15
	fEnvBal15
	tEnv30
	fEnv30
	tEnvBal30
	fEnvBal30
	tNoise30
	tNoiseBal30
)

var (
	sbrVLCOnce sync.Once
	sbrVLC     [10]vlcSyms
	psVLC      [10]vlcSyms
)

// vlcSyms is a codebook of ff_vlc_init_tables_from_lengths: the codes are
// given out in the order of the table, and decode gives the symbol plus
// an offset.
type vlcSyms struct {
	v    *vlc
	syms []int16
}

func newVLCSyms(tab [][2]uint8, offset int) vlcSyms {
	codes := make([]uint32, len(tab))
	lens := make([]uint8, len(tab))
	syms := make([]int16, len(tab))
	var code uint32
	for i, e := range tab {
		n := e[1]
		codes[i] = code >> (32 - n)
		lens[i] = n
		syms[i] = int16(int(e[0]) + offset)
		code += 1 << (32 - n)
	}
	return vlcSyms{newVLC(codes, lens, 9), syms}
}

func (v *vlcSyms) decode(r *bitReader) int { return int(v.syms[v.v.decode(r)]) }

func initSBRTables() {
	sbrVLCOnce.Do(func() {
		sizes := [10]int{121, 121, 49, 49, 63, 63, 25, 25, 63, 25}
		offsets := [10]int{-60, -60, -24, -24, -31, -31, -12, -12, -31, -12}
		t := sbrHuffman[:]
		for i := range sbrVLC {
			sbrVLC[i] = newVLCSyms(t[:sizes[i]], offsets[i])
			t = t[sizes[i]:]
		}
		psSizes := [10]int{61, 61, 29, 29, 15, 15, 8, 8, 8, 8}
		psOffsets := [10]int{-30, -30, -14, -14, -7, -7, 0, 0, 0, 0}
		t = psHuffman[:]
		for i := range psVLC {
			psVLC[i] = newVLCSyms(t[:psSizes[i]], psOffsets[i])
			t = t[psSizes[i]:]
		}
		initPSTables()
	})
}

// sbrSpectrum is SpectrumParameters.
type sbrSpectrum struct {
	startFreq, stopFreq, xoverBand, freqScale, alterScale, noiseBands uint8
}

// sbrData is SBRData, a channel's SBR state.
type sbrData struct {
	frameClass      int
	addHarmonicFlag bool
	numEnv          int
	freqRes         [9]uint8
	numNoise        int
	dfEnv           [9]uint8
	dfNoise         [2]uint8
	invfMode        [2][5]uint8
	addHarmonic     [48]uint8
	ampRes          int
	synth           [sbrSynthBuf]float32
	analysis        [1312]float32
	synthOff        int
	eA              [2]int
	bw              [5]float32
	w               [2][32][32][2]float32
	yPos            int
	y               [2][38][64][2]float32
	gTemp, qTemp    [42][48]float32
	sIndexMapped    [9][48]uint8
	envFacsQ        [9][48]uint8
	envFacs         [9][48]float32
	noiseFacsQ      [3][5]uint8
	noiseFacs       [3][5]float32
	tEnv            [9]uint8
	tEnvNumEnvOld   uint8
	tQ              [3]uint8
	indexNoise      int
	indexSine       int
}

// sbrContext is SpectralBandReplication, the SBR state of a channel
// element.
type sbrContext struct {
	sampleRate      int
	start           bool
	readyForDequant bool
	idAAC           int
	reset           bool
	spectrum        sbrSpectrum
	ampResHeader    int
	limiterBands    int
	limiterGains    int
	interpolFreq    bool
	smoothingMode   bool
	coupling        bool
	k               [3]int
	kx, m           [2]int
	kxAndMPushed    bool
	nMaster         int
	data            [2]sbrData
	ps              psContext
	n               [2]int
	nQ, nLim        int
	fMaster         [49]uint16
	fTableLow       [25]uint16
	fTableHigh      [49]uint16
	fTableNoise     [6]uint16
	fTableLim       [30]uint16
	numPatches      int
	patchNum        [6]uint8
	patchStart      [6]uint8
	xLow            [32][40][2]float32
	xHigh           [64][40][2]float32
	x               [2][2][38][64]float32
	alpha0, alpha1  [64][2]float32
	eOrigMapped     [8][48]float32
	qMapped         [8][48]float32
	sMapped         [8][48]uint8
	eCurr           [8][48]float32
	qM, sM, gain    [8][48]float32
	scratch         [5 * 64]float32
	mdct, mdctAna   *mdct
}

// newSBR is ff_aac_sbr_ctx_alloc_init.
func newSBR(typ int) *sbrContext {
	initSBRTables()
	s := &sbrContext{idAAC: typ}
	s.kx[0] = s.kx[1]
	s.turnoff()
	s.data[0].synthOff = sbrSynthBuf - (1280 - 128)
	s.data[1].synthOff = sbrSynthBuf - (1280 - 128)
	s.mdct = newMDCT(64, true, float32(1.0/(64*32768)))
	s.mdctAna = newMDCT(64, true, -2*32768)
	return s
}

// turnoff is sbr_turnoff: pure upsampling until the next header.
func (s *sbrContext) turnoff() {
	s.start = false
	s.readyForDequant = false
	s.kx[1] = 32
	s.m[1] = 0
	s.data[0].eA[1], s.data[1].eA[1] = -1, -1
	s.spectrum = sbrSpectrum{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
}

// decodeExtension is ff_aac_sbr_decode_extension.
func (s *sbrContext) decodeExtension(m *m4aConfig, r *bitReader, crc bool, cnt, idAAC int) {
	s.reset = false
	if s.sampleRate == 0 {
		s.sampleRate = 2 * m.sampleRate
	}
	if m.extSampleRate == 0 {
		m.extSampleRate = 2 * m.sampleRate
	}
	bits := 0
	if crc {
		r.skip(10)
		bits += 10
	}
	s.kx[0] = s.kx[1]
	s.m[0] = s.m[1]
	s.kxAndMPushed = true
	bits++
	if r.flag() {
		bits += s.readHeader(r)
	}
	if s.reset {
		s.resetTables()
	}
	if s.start {
		bits += s.readData(m, r, idAAC)
	}
	align := (cnt<<3 - 4 - bits) & 7
	if (bits+align+4)>>3 > cnt {
		s.turnoff()
	}
}

// readHeader is read_sbr_header.
func (s *sbrContext) readHeader(r *bitReader) int {
	start := r.pos
	oldLimiter := s.limiterBands
	s.start = true
	s.readyForDequant = false
	old := s.spectrum
	sp := &s.spectrum
	s.ampResHeader = int(r.bit())
	sp.startFreq = uint8(r.bits(4))
	sp.stopFreq = uint8(r.bits(4))
	sp.xoverBand = uint8(r.bits(3))
	r.skip(2)
	extra1, extra2 := r.flag(), r.flag()
	if extra1 {
		sp.freqScale = uint8(r.bits(2))
		sp.alterScale = uint8(r.bit())
		sp.noiseBands = uint8(r.bits(2))
	} else {
		sp.freqScale, sp.alterScale, sp.noiseBands = 2, 1, 2
	}
	if old != *sp {
		s.reset = true
	}
	if extra2 {
		s.limiterBands = int(r.bits(2))
		s.limiterGains = int(r.bits(2))
		s.interpolFreq = r.flag()
		s.smoothingMode = r.flag()
	} else {
		s.limiterBands, s.limiterGains = 2, 2
		s.interpolFreq, s.smoothingMode = true, true
	}
	if s.limiterBands != oldLimiter && !s.reset {
		s.makeFTableLim()
	}
	return r.pos - start
}

// resetTables is sbr_reset.
func (s *sbrContext) resetTables() {
	if !s.makeFMaster() || !s.makeFDerived() {
		s.turnoff()
	}
}

// makeBands is make_bands.
func makeBands(bands []int16, start, stop, num int) {
	if num <= 0 {
		return
	}
	base := kern.Powf(float32(stop)/float32(start), 1/float32(num))
	prod := float32(start)
	previous := start
	for k := 0; k < num-1; k++ {
		prod *= base
		present := lrintf(prod)
		bands[k] = int16(present - previous)
		previous = present
	}
	bands[num-1] = int16(stop - previous)
}

func lrintf(x float32) int { return int(math.RoundToEven(float64(x))) }

func checkNMaster(nMaster, xover int) bool { return nMaster > 0 && xover < nMaster }

// makeFMaster is sbr_make_f_master, the master frequency band table
// (4.6.18.3.2.1).
func (s *sbrContext) makeFMaster() bool {
	sp := &s.spectrum
	var offset *[16]int8
	switch s.sampleRate {
	case 16000:
		offset = &sbrOffset[0]
	case 22050:
		offset = &sbrOffset[1]
	case 24000:
		offset = &sbrOffset[2]
	case 32000:
		offset = &sbrOffset[3]
	case 44100, 48000, 64000:
		offset = &sbrOffset[4]
	case 88200, 96000, 128000, 176400, 192000:
		offset = &sbrOffset[5]
	default:
		return false
	}
	temp := 5000
	if s.sampleRate < 32000 {
		temp = 3000
	} else if s.sampleRate < 64000 {
		temp = 4000
	}
	startMin := (temp<<7 + s.sampleRate>>1) / s.sampleRate
	stopMin := (temp<<8 + s.sampleRate>>1) / s.sampleRate
	s.k[0] = startMin + int(offset[sp.startFreq])
	switch {
	case sp.stopFreq < 14:
		var stopDk [13]int16
		s.k[2] = stopMin
		makeBands(stopDk[:], stopMin, 64, 13)
		slices.Sort(stopDk[:])
		for k := 0; k < int(sp.stopFreq); k++ {
			s.k[2] += int(stopDk[k])
		}
	case sp.stopFreq == 14:
		s.k[2] = 2 * s.k[0]
	case sp.stopFreq == 15:
		s.k[2] = 3 * s.k[0]
	default:
		return false
	}
	s.k[2] = min(64, s.k[2])
	maxQMF := 32
	if s.sampleRate <= 32000 {
		maxQMF = 48
	} else if s.sampleRate == 44100 {
		maxQMF = 35
	}
	if uint32(s.k[2]-s.k[0]) > uint32(maxQMF) {
		return false
	}
	xover := int(sp.xoverBand)
	if sp.freqScale == 0 {
		dk := int(sp.alterScale) + 1
		s.nMaster = (s.k[2] - s.k[0] + dk&2) >> dk << 1
		if !checkNMaster(s.nMaster, xover) {
			return false
		}
		for k := 1; k <= s.nMaster; k++ {
			s.fMaster[k] = uint16(dk)
		}
		k2diff := s.k[2] - s.k[0] - s.nMaster*dk
		if k2diff < 0 {
			s.fMaster[1]--
			if k2diff < -1 {
				s.fMaster[2]--
			}
		} else if k2diff != 0 {
			s.fMaster[s.nMaster]++
		}
		s.fMaster[0] = uint16(s.k[0])
		for k := 1; k <= s.nMaster; k++ {
			s.fMaster[k] += s.fMaster[k-1]
		}
		return true
	}
	halfBands := 7 - int(sp.freqScale)
	twoRegions := 49*s.k[2] > 110*s.k[0]
	if twoRegions {
		s.k[1] = 2 * s.k[0]
	} else {
		s.k[1] = s.k[2]
	}
	nb0 := lrintf(float32(halfBands)*kern.Log2f(float32(s.k[1])/float32(s.k[0]))) * 2
	if nb0 <= 0 || nb0 > 48 {
		return false
	}
	var vk0 [49]int16
	makeBands(vk0[1:], s.k[0], s.k[1], nb0)
	slices.Sort(vk0[1 : nb0+1])
	vdk0Max := int(vk0[nb0])
	vk0[0] = int16(s.k[0])
	for k := 1; k <= nb0; k++ {
		if vk0[k] <= 0 {
			return false
		}
		vk0[k] += vk0[k-1]
	}
	if !twoRegions {
		s.nMaster = nb0
		if !checkNMaster(s.nMaster, xover) {
			return false
		}
		for k := 0; k <= nb0; k++ {
			s.fMaster[k] = uint16(vk0[k])
		}
		return true
	}
	invwarp := float32(1)
	if sp.alterScale != 0 {
		invwarp = 0.76923076923076923077
	}
	nb1 := lrintf(float32(float32(halfBands)*invwarp)*kern.Log2f(float32(s.k[2])/float32(s.k[1]))) * 2
	if nb1 < 0 || nb0+nb1 > 48 {
		return false
	}
	var vk1 [49]int16
	makeBands(vk1[1:], s.k[1], s.k[2], nb1)
	if nb1 > 0 {
		if vdk1Min := int(slices.Min(vk1[1 : nb1+1])); vdk1Min < vdk0Max {
			slices.Sort(vk1[1 : nb1+1])
			change := min(vdk0Max-int(vk1[1]), int(vk1[nb1]-vk1[1])>>1)
			vk1[1] += int16(change)
			vk1[nb1] -= int16(change)
		}
		slices.Sort(vk1[1 : nb1+1])
	}
	vk1[0] = int16(s.k[1])
	for k := 1; k <= nb1; k++ {
		if vk1[k] <= 0 {
			return false
		}
		vk1[k] += vk1[k-1]
	}
	s.nMaster = nb0 + nb1
	if !checkNMaster(s.nMaster, xover) {
		return false
	}
	for k := 0; k <= nb0; k++ {
		s.fMaster[k] = uint16(vk0[k])
	}
	for k := 1; k <= nb1; k++ {
		s.fMaster[nb0+k] = uint16(vk1[k])
	}
	return true
}

// calcPatches is sbr_hf_calc_npatches, the patch construction of
// 4.6.18.6.3.
func (s *sbrContext) calcPatches() bool {
	lastK, lastMSB, sb := -1, -1, 0
	msb, usb := s.k[0], s.kx[1]
	goalSB := ((1000 << 11) + s.sampleRate>>1) / s.sampleRate
	s.numPatches = 0
	var k int
	if goalSB < s.kx[1]+s.m[1] {
		for k = 0; int(s.fMaster[k]) < goalSB; k++ {
		}
	} else {
		k = s.nMaster
	}
	for {
		odd := 0
		if k == lastK && msb == lastMSB {
			return false
		}
		lastK, lastMSB = k, msb
		for i := k; i >= 0 && (i == k || uint32(sb) > uint32(s.k[0]-1+msb-odd)); i-- {
			sb = int(s.fMaster[i])
			odd = (sb + s.k[0]) & 1
		}
		if s.numPatches > 5 {
			return false
		}
		n := max(sb-usb, 0)
		s.patchNum[s.numPatches] = uint8(n)
		s.patchStart[s.numPatches] = uint8(s.k[0] - odd - n)
		if n > 0 {
			usb, msb = sb, sb
			s.numPatches++
		} else {
			msb = s.kx[1]
		}
		if int(s.fMaster[k])-sb < 3 {
			k = s.nMaster
		}
		if sb == s.kx[1]+s.m[1] {
			break
		}
	}
	if s.numPatches > 1 && s.patchNum[s.numPatches-1] < 3 {
		s.numPatches--
	}
	return true
}

// makeFDerived is sbr_make_f_derived, the derived frequency band tables
// (4.6.18.3.2.2).
func (s *sbrContext) makeFDerived() bool {
	xover := int(s.spectrum.xoverBand)
	s.n[1] = s.nMaster - xover
	s.n[0] = (s.n[1] + 1) >> 1
	copy(s.fTableHigh[:s.n[1]+1], s.fMaster[xover:])
	s.m[1] = int(s.fTableHigh[s.n[1]]) - int(s.fTableHigh[0])
	s.kx[1] = int(s.fTableHigh[0])
	if s.kx[1]+s.m[1] > 64 || s.kx[1] > 32 {
		return false
	}
	s.fTableLow[0] = s.fTableHigh[0]
	odd := s.n[1] & 1
	for k := 1; k <= s.n[0]; k++ {
		s.fTableLow[k] = s.fTableHigh[2*k-odd]
	}
	s.nQ = max(1, lrintf(float32(s.spectrum.noiseBands)*kern.Log2f(float32(s.k[2])/float32(s.kx[1]))))
	if s.nQ > 5 {
		s.nQ = 1
		return false
	}
	s.fTableNoise[0] = s.fTableLow[0]
	temp := 0
	for k := 1; k <= s.nQ; k++ {
		temp += (s.n[0] - temp) / (s.nQ + 1 - k)
		s.fTableNoise[k] = s.fTableLow[temp]
	}
	if !s.calcPatches() {
		return false
	}
	s.makeFTableLim()
	s.data[0].indexNoise = 0
	s.data[1].indexNoise = 0
	return true
}

func inTable(t []int16, v uint16) bool {
	for _, x := range t {
		if x == int16(v) {
			return true
		}
	}
	return false
}

// makeFTableLim is sbr_make_f_tablelim, the limiter band table
// (4.6.18.3.2.3).
func (s *sbrContext) makeFTableLim() {
	if s.limiterBands == 0 {
		s.fTableLim[0] = s.fTableLow[0]
		s.fTableLim[1] = s.fTableLow[s.n[0]]
		s.nLim = 1
		return
	}
	warped := [3]float32{1.32715174233856803909, 1.18509277094158210129, 1.11987160404675912501}[s.limiterBands-1]
	var borders [7]int16
	borders[0] = int16(s.kx[1])
	for k := 1; k <= s.numPatches; k++ {
		borders[k] = borders[k-1] + int16(s.patchNum[k-1])
	}
	lim := s.fTableLim[:]
	copy(lim, s.fTableLow[:s.n[0]+1])
	for k := 1; k < s.numPatches; k++ {
		lim[s.n[0]+k] = uint16(borders[k])
	}
	slices.Sort(lim[:s.numPatches+s.n[0]])
	s.nLim = s.n[0] + s.numPatches - 1
	pb := borders[:s.numPatches+1]
	in, out := 1, 0
	for out < s.nLim {
		switch {
		case float32(lim[in]) >= float32(float32(lim[out])*warped):
			out++
			lim[out] = lim[in]
			in++
		case lim[in] == lim[out] || !inTable(pb, lim[in]):
			in++
			s.nLim--
		case !inTable(pb, lim[out]):
			lim[out] = lim[in]
			in++
			s.nLim--
		default:
			out++
			lim[out] = lim[in]
			in++
		}
	}
}

var ceilLog2 = [6]int{0, 1, 2, 2, 3, 3}

// readGrid is read_sbr_grid.
func (s *sbrContext) readGrid(r *bitReader, d *sbrData) bool {
	pointer := 0
	absBordTrail := 16
	numEnvOld := d.numEnv
	d.freqRes[0] = d.freqRes[d.numEnv]
	d.ampRes = s.ampResHeader
	d.tEnvNumEnvOld = d.tEnv[numEnvOld]
	class := int(r.bits(2))
	switch class {
	case fixfix:
		numEnv := 1 << r.bits(2)
		if numEnv > 5 {
			return false
		}
		d.numEnv = numEnv
		if numEnv == 1 {
			d.ampRes = 0
		}
		d.tEnv[0] = 0
		d.tEnv[numEnv] = uint8(absBordTrail)
		absBordTrail = (absBordTrail + numEnv>>1) / numEnv
		for i := 0; i < numEnv-1; i++ {
			d.tEnv[i+1] = d.tEnv[i] + uint8(absBordTrail)
		}
		d.freqRes[1] = uint8(r.bit())
		for i := 1; i < numEnv; i++ {
			d.freqRes[i+1] = d.freqRes[1]
		}
	case fixvar:
		absBordTrail += int(r.bits(2))
		numRelTrail := int(r.bits(2))
		d.numEnv = numRelTrail + 1
		d.tEnv[0] = 0
		d.tEnv[d.numEnv] = uint8(absBordTrail)
		for i := 0; i < numRelTrail; i++ {
			d.tEnv[d.numEnv-1-i] = d.tEnv[d.numEnv-i] - 2*uint8(r.bits(2)) - 2
		}
		pointer = int(r.bits(ceilLog2[d.numEnv]))
		for i := 0; i < d.numEnv; i++ {
			d.freqRes[d.numEnv-i] = uint8(r.bit())
		}
	case varfix:
		d.tEnv[0] = uint8(r.bits(2))
		numRelLead := int(r.bits(2))
		d.numEnv = numRelLead + 1
		d.tEnv[d.numEnv] = uint8(absBordTrail)
		for i := 0; i < numRelLead; i++ {
			d.tEnv[i+1] = d.tEnv[i] + 2*uint8(r.bits(2)) + 2
		}
		pointer = int(r.bits(ceilLog2[d.numEnv]))
		for i := 1; i <= d.numEnv; i++ {
			d.freqRes[i] = uint8(r.bit())
		}
	case varvar:
		d.tEnv[0] = uint8(r.bits(2))
		absBordTrail += int(r.bits(2))
		numRelLead := int(r.bits(2))
		numRelTrail := int(r.bits(2))
		numEnv := numRelLead + numRelTrail + 1
		if numEnv > 5 {
			return false
		}
		d.numEnv = numEnv
		d.tEnv[numEnv] = uint8(absBordTrail)
		for i := 0; i < numRelLead; i++ {
			d.tEnv[i+1] = d.tEnv[i] + 2*uint8(r.bits(2)) + 2
		}
		for i := 0; i < numRelTrail; i++ {
			d.tEnv[numEnv-1-i] = d.tEnv[numEnv-i] - 2*uint8(r.bits(2)) - 2
		}
		pointer = int(r.bits(ceilLog2[numEnv]))
		for i := 1; i <= numEnv; i++ {
			d.freqRes[i] = uint8(r.bit())
		}
	}
	d.frameClass = class
	if pointer > d.numEnv+1 {
		return false
	}
	for i := 1; i <= d.numEnv; i++ {
		if d.tEnv[i-1] >= d.tEnv[i] {
			return false
		}
	}
	d.numNoise = 1
	if d.numEnv > 1 {
		d.numNoise = 2
	}
	d.tQ[0] = d.tEnv[0]
	d.tQ[d.numNoise] = d.tEnv[d.numEnv]
	if d.numNoise > 1 {
		var idx int
		switch {
		case class == fixfix:
			idx = d.numEnv >> 1
		case class&1 != 0:
			idx = d.numEnv - max(pointer-1, 1)
		case pointer == 0:
			idx = 1
		case pointer == 1:
			idx = d.numEnv - 1
		default:
			idx = pointer - 1
		}
		d.tQ[1] = d.tEnv[idx]
	}
	d.eA[0] = 0
	if d.eA[1] != numEnvOld {
		d.eA[0] = -1
	}
	d.eA[1] = -1
	if class&1 != 0 && pointer != 0 {
		d.eA[1] = d.numEnv + 1 - pointer
	} else if class == varfix && pointer > 1 {
		d.eA[1] = pointer - 1
	}
	return true
}

// copyGrid is copy_sbr_grid.
func copyGrid(dst, src *sbrData) {
	dst.freqRes[0] = dst.freqRes[dst.numEnv]
	dst.tEnvNumEnvOld = dst.tEnv[dst.numEnv]
	dst.eA[0] = 0
	if dst.eA[1] != dst.numEnv {
		dst.eA[0] = -1
	}
	copy(dst.freqRes[1:], src.freqRes[1:])
	dst.tEnv = src.tEnv
	dst.tQ = src.tQ
	dst.numEnv = src.numEnv
	dst.ampRes = src.ampRes
	dst.numNoise = src.numNoise
	dst.frameClass = src.frameClass
	dst.eA[1] = src.eA[1]
}

// readDtdf is read_sbr_dtdf.
func readDtdf(r *bitReader, d *sbrData) {
	for i := 0; i < d.numEnv; i++ {
		d.dfEnv[i] = uint8(r.bit())
	}
	for i := 0; i < d.numNoise; i++ {
		d.dfNoise[i] = uint8(r.bit())
	}
}

// readInvf is read_sbr_invf.
func (s *sbrContext) readInvf(r *bitReader, d *sbrData) {
	d.invfMode[1] = d.invfMode[0]
	for i := 0; i < s.nQ; i++ {
		d.invfMode[0][i] = uint8(r.bits(2))
	}
}

// readEnvelope is read_sbr_envelope.
func (s *sbrContext) readEnvelope(r *bitReader, d *sbrData, ch int) bool {
	delta := 1
	if ch == 1 && s.coupling {
		delta = 2
	}
	odd := s.n[1] & 1
	var bits int
	var th, fh *vlcSyms
	switch {
	case s.coupling && ch != 0 && d.ampRes != 0:
		bits, th, fh = 5, &sbrVLC[tEnvBal30], &sbrVLC[fEnvBal30]
	case s.coupling && ch != 0:
		bits, th, fh = 6, &sbrVLC[tEnvBal15], &sbrVLC[fEnvBal15]
	case d.ampRes != 0:
		bits, th, fh = 6, &sbrVLC[tEnv30], &sbrVLC[fEnv30]
	default:
		bits, th, fh = 7, &sbrVLC[tEnv15], &sbrVLC[fEnv15]
	}
	for i := 0; i < d.numEnv; i++ {
		res := d.freqRes[i+1]
		cur, prev := &d.envFacsQ[i+1], &d.envFacsQ[i]
		n := s.n[res]
		if d.dfEnv[i] != 0 {
			for j := 0; j < n; j++ {
				k := j
				switch {
				case res == d.freqRes[i]:
				case res != 0:
					k = (j + odd) >> 1
				case j != 0:
					k = 2*j - odd
				}
				cur[j] = uint8(int(prev[k]) + delta*th.decode(r))
				if cur[j] > 127 {
					return false
				}
			}
		} else {
			cur[0] = uint8(delta * int(r.bits(bits)))
			for j := 1; j < n; j++ {
				cur[j] = uint8(int(cur[j-1]) + delta*fh.decode(r))
				if cur[j] > 127 {
					return false
				}
			}
		}
	}
	d.envFacsQ[0] = d.envFacsQ[d.numEnv]
	return true
}

// readNoise is read_sbr_noise.
func (s *sbrContext) readNoise(r *bitReader, d *sbrData, ch int) bool {
	delta := 1
	th, fh := &sbrVLC[tNoise30], &sbrVLC[fEnv30]
	if s.coupling && ch != 0 {
		th, fh = &sbrVLC[tNoiseBal30], &sbrVLC[fEnvBal30]
		if ch == 1 {
			delta = 2
		}
	}
	for i := 0; i < d.numNoise; i++ {
		cur, prev := &d.noiseFacsQ[i+1], &d.noiseFacsQ[i]
		if d.dfNoise[i] != 0 {
			for j := 0; j < s.nQ; j++ {
				cur[j] = uint8(int(prev[j]) + delta*th.decode(r))
				if cur[j] > 30 {
					return false
				}
			}
		} else {
			cur[0] = uint8(delta * int(r.bits(5)))
			for j := 1; j < s.nQ; j++ {
				cur[j] = uint8(int(cur[j-1]) + delta*fh.decode(r))
				if cur[j] > 30 {
					return false
				}
			}
		}
	}
	d.noiseFacsQ[0] = d.noiseFacsQ[d.numNoise]
	return true
}

func (s *sbrContext) readHarmonic(r *bitReader, d *sbrData) {
	if d.addHarmonicFlag = r.flag(); d.addHarmonicFlag {
		for i := 0; i < s.n[1]; i++ {
			d.addHarmonic[i] = uint8(r.bit())
		}
	}
}

// readSCE is read_sbr_single_channel_element.
func (s *sbrContext) readSCE(r *bitReader) bool {
	if r.flag() {
		r.skip(4)
	}
	d := &s.data[0]
	if !s.readGrid(r, d) {
		return false
	}
	readDtdf(r, d)
	s.readInvf(r, d)
	if !s.readEnvelope(r, d, 0) || !s.readNoise(r, d, 0) {
		return false
	}
	s.readHarmonic(r, d)
	return true
}

// readCPE is read_sbr_channel_pair_element.
func (s *sbrContext) readCPE(r *bitReader) bool {
	if r.flag() {
		r.skip(8)
	}
	d0, d1 := &s.data[0], &s.data[1]
	if s.coupling = r.flag(); s.coupling {
		if !s.readGrid(r, d0) {
			return false
		}
		copyGrid(d1, d0)
		readDtdf(r, d0)
		readDtdf(r, d1)
		s.readInvf(r, d0)
		d1.invfMode[1] = d1.invfMode[0]
		d1.invfMode[0] = d0.invfMode[0]
		if !s.readEnvelope(r, d0, 0) || !s.readNoise(r, d0, 0) ||
			!s.readEnvelope(r, d1, 1) || !s.readNoise(r, d1, 1) {
			return false
		}
	} else {
		if !s.readGrid(r, d0) || !s.readGrid(r, d1) {
			return false
		}
		readDtdf(r, d0)
		readDtdf(r, d1)
		s.readInvf(r, d0)
		s.readInvf(r, d1)
		if !s.readEnvelope(r, d0, 0) || !s.readEnvelope(r, d1, 1) ||
			!s.readNoise(r, d0, 0) || !s.readNoise(r, d1, 1) {
			return false
		}
	}
	s.readHarmonic(r, d0)
	s.readHarmonic(r, d1)
	return true
}

// readData is read_sbr_data: the bits it reads.
func (s *sbrContext) readData(m *m4aConfig, r *bitReader, idAAC int) int {
	start := r.pos
	s.idAAC = idAAC
	s.readyForDequant = true
	ok := false
	switch idAAC {
	case typeSCE, typeCCE:
		ok = s.readSCE(r)
	case typeCPE:
		ok = s.readCPE(r)
	}
	if !ok {
		s.turnoff()
		return r.pos - start
	}
	if r.flag() {
		left := int(r.bits(4))
		if left == 15 {
			left += int(r.bits(8))
		}
		left <<= 3
		for left > 7 {
			left -= 2
			if r.bits(2) == 2 && m.ps != 0 {
				left -= s.ps.readData(r, left)
			} else {
				r.skip(left)
				left = 0
			}
		}
		if left > 0 {
			r.skip(left)
		}
	}
	return r.pos - start
}
