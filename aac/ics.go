package aac

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// Window sequences.
const (
	onlyLong = iota
	longStart
	eightShort
	longStop
)

// Band types.
const (
	zeroBT       = 0
	escBT        = 11
	noiseBT      = 13
	intensityBT2 = 14
	intensityBT  = 15
)

const maxLTPLongSFB = 40

type ltpInfo struct {
	present bool
	lag     int
	coef    float32
	used    [maxLTPLongSFB]bool
}

// ics is IndividualChannelStream.
type ics struct {
	maxSFB           int
	windowSequence   [2]int
	useKBWindow      [2]bool
	numWindowGroups  int
	groupLen         [8]int
	ltp              ltpInfo
	swbOffset        []uint16
	numSWB           int
	numWindows       int
	tnsMaxBands      int
	predictorPresent bool
	predictorInit    bool
	predictorReset   int
	predictionUsed   [41]bool
}

// tnsData is TemporalNoiseShaping.
type tnsData struct {
	present   bool
	nFilt     [8]int
	length    [8][4]int
	direction [8][4]bool
	order     [8][4]int
	coef      [8][4][20]float32
}

type pulseData struct {
	n   int
	pos [4]int
	amp [4]int
}

type predictorState struct {
	cor0, cor1, var0, var1, r0, r1 float32
}

// channel is SingleChannelElement.
type channel struct {
	ics      ics
	tns      tnsData
	bandType [128]uint8
	sfo      [128]int
	sf       [128]float32
	coeffs   [1024]float32
	saved    [1536]float32
	retBuf   [2048]float32
	ltpState [3072]float32
	pred     *[672]predictorState
	output   []float32
}

type coupling struct {
	point      int
	numCoupled int
	typ        [8]int
	idSelect   [8]int
	chSelect   [8]int
	gain       [16][120]float32
}

// element is ChannelElement with its SBR context.
type element struct {
	typ       int
	present   bool
	msMask    [128]bool
	maxSFBSte int
	ch        [2]channel
	coup      coupling
	sbr       *sbrContext
}

// decodeICSInfo is decode_ics_info.
func (d *Decoder) decodeICSInfo(s *ics, r *bitReader) error {
	m := &d.oc[1].m4ac
	aot, si := m.objectType, m.samplingIndex
	if aot != aotERELD {
		r.skip(1)
		s.windowSequence[1] = s.windowSequence[0]
		s.windowSequence[0] = int(r.bits(2))
		if aot == aotERLD && s.windowSequence[0] != onlyLong {
			s.windowSequence[0] = onlyLong
			return errInvalid
		}
		s.useKBWindow[1] = s.useKBWindow[0]
		s.useKBWindow[0] = r.flag()
	}
	s.numWindowGroups = 1
	s.groupLen[0] = 1
	fail := func(err error) error {
		s.maxSFB = 0
		return err
	}
	if s.windowSequence[0] == eightShort {
		s.maxSFB = int(r.bits(4))
		for i := 0; i < 7; i++ {
			if r.flag() {
				s.groupLen[s.numWindowGroups-1]++
			} else {
				s.numWindowGroups++
				s.groupLen[s.numWindowGroups-1] = 1
			}
		}
		s.numWindows = 8
		if m.frameLengthShort {
			s.swbOffset, s.numSWB = swbOffset120[si], int(numSWB128[si])
		} else {
			s.swbOffset, s.numSWB = swbOffset128[si], int(numSWB128[si])
		}
		s.tnsMaxBands = int(tnsMaxBands128[si])
		s.predictorPresent = false
	} else {
		s.maxSFB = int(r.bits(6))
		s.numWindows = 1
		if aot == aotERLD || aot == aotERELD {
			if m.frameLengthShort {
				s.swbOffset, s.numSWB, s.tnsMaxBands = swbOffset480[si], int(numSWB480[si]), int(tnsMaxBands480[si])
			} else {
				s.swbOffset, s.numSWB, s.tnsMaxBands = swbOffset512[si], int(numSWB512[si]), int(tnsMaxBands512[si])
			}
			if s.numSWB == 0 || s.swbOffset == nil {
				return fail(errInvalid)
			}
		} else {
			if m.frameLengthShort {
				s.numSWB, s.swbOffset = int(numSWB960[si]), swbOffset960[si]
			} else {
				s.numSWB, s.swbOffset = int(numSWB1024[si]), swbOffset1024[si]
			}
			s.tnsMaxBands = int(tnsMaxBands1024[si])
		}
		if aot != aotERELD {
			s.predictorPresent = r.flag()
			s.predictorReset = 0
		}
		if s.predictorPresent {
			switch aot {
			case aotMain:
				if r.flag() {
					s.predictorReset = int(r.bits(5))
					if s.predictorReset == 0 || s.predictorReset > 30 {
						return fail(errInvalid)
					}
				}
				for sfb := 0; sfb < min(s.maxSFB, int(predSFBMax[si])); sfb++ {
					s.predictionUsed[sfb] = r.flag()
				}
			case aotLC, aotERLC:
				return fail(errInvalid)
			default:
				if aot == aotERLD {
					return fail(errUnsupported)
				}
				if s.ltp.present = r.flag(); s.ltp.present {
					decodeLTP(&s.ltp, r, s.maxSFB)
				}
			}
		}
	}
	if s.maxSFB > s.numSWB {
		return fail(errInvalid)
	}
	return nil
}

func decodeLTP(l *ltpInfo, r *bitReader, maxSFB int) {
	l.lag = int(r.bits(11))
	l.coef = ltpCoef[r.bits(3)]
	for sfb := 0; sfb < min(maxSFB, maxLTPLongSFB); sfb++ {
		l.used[sfb] = r.flag()
	}
}

// decodeBandTypes is decode_band_types.
func decodeBandTypes(c *channel, r *bitReader) error {
	s := &c.ics
	bits := 5
	if s.windowSequence[0] == eightShort {
		bits = 3
	}
	for g := 0; g < s.numWindowGroups; g++ {
		for k := 0; k < s.maxSFB; {
			end := k
			t := uint8(r.bits(4))
			if t == 12 {
				return errInvalid
			}
			for {
				incr := int(r.bits(bits))
				end += incr
				if r.left() < 0 || end > s.maxSFB {
					return errInvalid
				}
				if incr != 1<<bits-1 {
					break
				}
			}
			for ; k < end; k++ {
				c.bandType[g*s.maxSFB+k] = t
			}
		}
	}
	return nil
}

// decodeScalefactors is decode_scalefactors, then dequant_scalefactors.
func decodeScalefactors(c *channel, r *bitReader, globalGain int) error {
	s := &c.ics
	offset := [3]int{globalGain, globalGain - 90, 0}
	noiseFlag := 1
	for g := 0; g < s.numWindowGroups; g++ {
		for sfb := 0; sfb < s.maxSFB; sfb++ {
			idx := g*s.maxSFB + sfb
			switch c.bandType[idx] {
			case zeroBT:
				c.sfo[idx] = 0
			case intensityBT, intensityBT2:
				offset[2] += scalefactorVLC.decode(r) - 60
				c.sfo[idx] = min(max(offset[2], -155), 100) - 100
			case noiseBT:
				if noiseFlag > 0 {
					offset[1] += int(r.bits(9)) - 256
				} else {
					offset[1] += scalefactorVLC.decode(r) - 60
				}
				noiseFlag--
				c.sfo[idx] = min(max(offset[1], -100), 155)
			default:
				offset[0] += scalefactorVLC.decode(r) - 60
				if uint(offset[0]) > 255 {
					return errInvalid
				}
				c.sfo[idx] = offset[0] - 100
			}
		}
	}
	idx := 0
	for g := 0; g < s.numWindowGroups; g++ {
		for sfb := 0; sfb < s.maxSFB; sfb, idx = sfb+1, idx+1 {
			switch c.bandType[g*s.maxSFB+sfb] {
			case zeroBT:
				c.sf[idx] = 0
			case intensityBT, intensityBT2:
				c.sf[idx] = pow2SF[-c.sfo[idx]-100+200]
			default:
				c.sf[idx] = -pow2SF[c.sfo[idx]+200]
			}
		}
	}
	return nil
}

func decodePulses(p *pulseData, r *bitReader, swb []uint16, numSWB int) bool {
	p.n = int(r.bits(2)) + 1
	sw := int(r.bits(6))
	if sw >= numSWB {
		return false
	}
	p.pos[0] = int(swb[sw]) + int(r.bits(5))
	if p.pos[0] >= int(swb[numSWB]) {
		return false
	}
	p.amp[0] = int(r.bits(4))
	for i := 1; i < p.n; i++ {
		p.pos[i] = int(r.bits(5)) + p.pos[i-1]
		if p.pos[i] >= int(swb[numSWB]) {
			return false
		}
		p.amp[i] = int(r.bits(4))
	}
	return true
}

// decodeTNS is ff_aac_decode_tns.
func (d *Decoder) decodeTNS(t *tnsData, r *bitReader, s *ics) error {
	is8 := 0
	if s.windowSequence[0] == eightShort {
		is8 = 1
	}
	maxOrder := 12
	if is8 == 1 {
		maxOrder = 7
	} else if d.oc[1].m4ac.objectType == aotMain {
		maxOrder = 20
	}
	for w := 0; w < s.numWindows; w++ {
		t.nFilt[w] = int(r.bits(2 - is8))
		if t.nFilt[w] == 0 {
			continue
		}
		res := int(r.bit())
		for f := 0; f < t.nFilt[w]; f++ {
			t.length[w][f] = int(r.bits(6 - 2*is8))
			t.order[w][f] = int(r.bits(5 - 2*is8))
			if t.order[w][f] > maxOrder {
				t.order[w][f] = 0
				return errInvalid
			}
			if t.order[w][f] != 0 {
				t.direction[w][f] = r.flag()
				compress := int(r.bit())
				n := res + 3 - compress
				tab := tnsCoefs[2*compress+res]
				for i := 0; i < t.order[w][f]; i++ {
					t.coef[w][f][i] = tab[r.bits(n)]
				}
			}
		}
	}
	return nil
}

func decodeGainControl(c *channel, r *bitReader) {
	modes := [4][3]int{{1, 0, 5}, {2, 1, 2}, {8, 0, 2}, {2, 1, 5}}
	m := modes[c.ics.windowSequence[0]]
	bands := int(r.bits(2))
	for b := 0; b < bands; b++ {
		for w := 0; w < m[0]; w++ {
			n := int(r.bits(3))
			for a := 0; a < n; a++ {
				if w == 0 && m[1] != 0 {
					r.skip(8)
				} else {
					r.skip(4 + m[2])
				}
			}
		}
	}
}

// decodeICS is ff_aac_decode_ics.
func (d *Decoder) decodeICS(c *channel, r *bitReader, commonWindow bool) error {
	aot := d.oc[1].m4ac.objectType
	eld := aot == aotERELD
	er := aot == aotERLC || aot == aotERLTP || aot == aotERLD || aot == aotERELD
	s, t := &c.ics, &c.tns
	err := func() error {
		gain := int(r.bits(8))
		if !commonWindow {
			if err := d.decodeICSInfo(s, r); err != nil {
				return err
			}
		}
		if err := decodeBandTypes(c, r); err != nil {
			return err
		}
		if err := decodeScalefactors(c, r, gain); err != nil {
			return err
		}
		var pulse *pulseData
		if !eld && r.flag() {
			if s.windowSequence[0] == eightShort {
				return errInvalid
			}
			if !decodePulses(&d.pulse, r, s.swbOffset, s.numSWB) {
				return errInvalid
			}
			pulse = &d.pulse
		}
		t.present = r.flag()
		if t.present && !er {
			if err := d.decodeTNS(t, r, s); err != nil {
				return err
			}
		}
		if !eld && r.flag() {
			decodeGainControl(c, r)
		}
		if t.present && er {
			if err := d.decodeTNS(t, r, s); err != nil {
				return err
			}
		}
		if err := d.decodeSpectrum(c, r, pulse); err != nil {
			return err
		}
		if aot == aotMain && !commonWindow {
			d.applyPrediction(c)
		}
		return nil
	}()
	if err != nil {
		c.sfo = [128]int{}
		t.present = false
	}
	return err
}

func lcgRandom(x uint32) uint32 { return x*1664525 + 1013904223 }

// decodeSpectrum is decode_spectrum_and_dequant: the coefficients
// dequantized and scaled as the float decoder computes them, signed zeros
// included.
func (d *Decoder) decodeSpectrum(c *channel, r *bitReader, pulse *pulseData) error {
	s := &c.ics
	coef := c.coeffs[:]
	offsets := s.swbOffset
	stride := 1024 / s.numWindows
	for g := 0; g < s.numWindows; g++ {
		clear(coef[g*128+int(offsets[s.maxSFB]) : g*128+stride])
	}
	base, idx := 0, 0
	for g := 0; g < s.numWindowGroups; g++ {
		glen := s.groupLen[g]
		for i := 0; i < s.maxSFB; i, idx = i+1, idx+1 {
			bt := int(c.bandType[idx])
			start, n := int(offsets[i]), int(offsets[i+1])-int(offsets[i])
			sf := c.sf[idx]
			for w := 0; w < glen; w++ {
				cf := coef[base+w*128+start : base+w*128+start+n]
				switch {
				case bt >= intensityBT2 || bt == zeroBT:
					clear(cf)
				case bt == noiseBT:
					for k := range cf {
						d.randomState = lcgRandom(d.randomState)
						cf[k] = float32(int32(d.randomState))
					}
					energy := scalarProduct(cf, cf, n)
					vectorFmulScalar(cf, cf, sf/float32(math.Sqrt(float64(energy))))
				default:
					if err := decodeBand(cf, r, bt, sf); err != nil {
						return err
					}
				}
			}
		}
		base += glen << 7
	}
	if pulse != nil {
		idx := 0
		for i := 0; i < pulse.n; i++ {
			p := pulse.pos[i]
			co := coef[p]
			for int(offsets[idx+1]) <= p {
				idx++
			}
			if c.bandType[idx] != noiseBT && c.sf[idx] != 0 {
				sf := c.sf[idx]
				ico := float32(-pulse.amp[i])
				if co != 0 {
					co /= sf
					q := float32(math.Sqrt(float64(float32(math.Sqrt(float64(abs32(co)))))))
					if co > 0 {
						ico = co/q - ico
					} else {
						ico = co/q + ico
					}
				}
				coef[p] = float32(kern.Cbrtf(abs32(ico))*ico) * sf
			}
		}
	}
	return nil
}

func abs32(x float32) float32 { return math.Float32frombits(math.Float32bits(x) &^ (1 << 31)) }

func neg32(x float32, sign bool) float32 {
	if sign {
		return math.Float32frombits(math.Float32bits(x) ^ 1<<31)
	}
	return x
}

// decodeBand reads one band's codewords of codebook bt (1 to 11) into cf.
func decodeBand(cf []float32, r *bitReader, bt int, sf float32) error {
	v := spectralVLC[bt-1]
	switch bt {
	case 1, 2:
		for k := 0; k < len(cf); k += 4 {
			x := v.decode(r)
			cf[k] = vector0Vals[x/27] * sf
			cf[k+1] = vector0Vals[x/9%3] * sf
			cf[k+2] = vector0Vals[x/3%3] * sf
			cf[k+3] = vector0Vals[x%3] * sf
		}
	case 3, 4:
		for k := 0; k < len(cf); k += 4 {
			x := v.decode(r)
			q := [4]int{x / 27, x / 9 % 3, x / 3 % 3, x % 3}
			var bits uint32
			if q != [4]int{} {
				bits = r.show(4)
			}
			nz := 0
			for j, a := range q {
				cf[k+j] = vector10Vals[a] * neg32(sf, bits<<nz&8 != 0)
				if a != 0 {
					nz++
				}
			}
			r.skip(nz)
		}
	case 5, 6:
		for k := 0; k < len(cf); k += 2 {
			x := v.decode(r)
			cf[k] = vector4Vals[x/9] * sf
			cf[k+1] = vector4Vals[x%9] * sf
		}
	case 7, 8, 9, 10:
		mod := 8
		if bt > 8 {
			mod = 13
		}
		for k := 0; k < len(cf); k += 2 {
			x := v.decode(r)
			a, b := x/mod, x%mod
			sa, sb := false, false
			if a != 0 {
				sa = r.flag()
			}
			if b != 0 {
				sb = r.flag()
			}
			cf[k] = vector10Vals[a] * neg32(sf, sa)
			cf[k+1] = vector10Vals[b] * neg32(sf, sb)
		}
	default:
		for k := 0; k < len(cf); k += 2 {
			x := v.decode(r)
			q := [2]int{x / 17, x % 17}
			if x == 0 {
				cf[k], cf[k+1] = 0, 0
				continue
			}
			nnz := 0
			for _, a := range q {
				if a != 0 {
					nnz++
				}
			}
			bits := r.bits(nnz) << (32 - nnz)
			for j, a := range q {
				var m float32
				if a == 16 {
					w := r.word(r.pos)
					b := 0
					for b < 32 && w<<b&(1<<31) != 0 {
						b++
					}
					if b > 8 {
						return errInvalid
					}
					r.skip(b + 1)
					b += 4
					n := 1<<b + int(r.bits(b))
					m = cbrtTab[n]
				} else {
					m = vector10Vals[a]
				}
				cf[k+j] = neg32(m, bits&(1<<31) != 0)
				if a != 0 {
					bits <<= 1
				}
			}
		}
		vectorFmulScalar(cf, cf, sf)
	}
	return nil
}
