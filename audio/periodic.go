package audio

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// A PeriodicWave is PeriodicWaveImpl: band-limited wave tables, one per
// range of fundamental frequencies, each with the partials that stay
// under Nyquist.
type PeriodicWave struct {
	rate       float32
	lowest     float32
	rateScale  float32
	ranges     int
	tables     [][]float32
	centsRange float32
}

const (
	waveSine = iota
	waveSquare
	waveSawtooth
	waveTriangle
)

func newPeriodicWave(rate float32) *PeriodicWave {
	w := &PeriodicWave{rate: rate, centsRange: 1200 / 3}
	nyquist := float32(0.5 * float64(rate))
	w.lowest = nyquist / float32(w.size()/2)
	w.rateScale = float32(w.size()) / rate
	w.ranges = int(uint32(0.5 + float64(3*kern.Log2f(float32(w.size())))))
	return w
}

func (w *PeriodicWave) size() int {
	switch {
	case w.rate <= 24000:
		return 2048
	case w.rate <= 88200:
		return 4096
	}
	return 16384
}

// NewPeriodicWave is createPeriodicWave: real and imag of equal length,
// at least 2, which the caller has checked.
func (c *Context) NewPeriodicWave(real, imag []float32, disableNormalization bool) *PeriodicWave {
	w := newPeriodicWave(c.rate)
	w.createTables(real, imag, disableNormalization)
	return w
}

// basicWave is BaseAudioContext::GetPeriodicWave: the context's table for
// a basic type, made once.
func (c *Context) basicWave(shape int) *PeriodicWave {
	if w := c.waves[shape]; w != nil {
		return w
	}
	w := newPeriodicWave(c.rate)
	half := w.size() / 2
	real := make([]float32, half)
	imag := make([]float32, half)
	const piFloat = float32(math.Pi)
	for n := 1; n < half; n++ {
		pi := 2 / float32(float32(n)*piFloat)
		var b float32
		switch shape {
		case waveSine:
			if n == 1 {
				b = 1
			}
		case waveSquare:
			if n&1 != 0 {
				b = 2 * pi
			}
		case waveSawtooth:
			b = pi
			if n&1 == 0 {
				b = -pi
			}
		case waveTriangle:
			if n&1 != 0 {
				b = 2 * float32(pi*pi)
				if (n-1)>>1&1 != 0 {
					b = -b
				}
			}
		}
		imag[n] = b
	}
	w.createTables(real, imag, false)
	c.waves[shape] = w
	return w
}

func (w *PeriodicWave) partialsForRange(r int) int {
	cull := float32(r) * w.centsRange
	scale := float32(math.Pow(2, float64(-cull/1200)))
	return int(uint32(scale * float32(w.size()/2)))
}

// createTables is CreateBandLimitedTables.
func (w *PeriodicWave) createTables(realData, imagData []float32, disableNormalization bool) {
	size := w.size()
	half := size / 2
	n := min(len(realData), half)
	norm := float32(0.5)
	f := newFFT(size)
	real := make([]float32, half)
	imag := make([]float32, half)
	packed := make([]float32, size)
	w.tables = make([][]float32, w.ranges)
	for r := range w.ranges {
		vsmul(realData[:n], float32(size), real[:n])
		vsmul(imagData[:n], -float32(size), imag[:n])
		for i := min(n, w.partialsForRange(r)+1); i < half; i++ {
			real[i], imag[i] = 0, 0
		}
		real[0], imag[0] = 0, 0
		for k := range half {
			packed[2*k], packed[2*k+1] = real[k], imag[k]
		}
		data := make([]float32, size)
		f.backward(packed, data)
		vsmul(data, float32(1/float64(size)), data)
		if !disableNormalization && r == 0 {
			if m := vmaxmgv(data, 0); m != 0 {
				norm = 1 / m
			}
		}
		vsmul(data, norm, data)
		w.tables[r] = data
	}
}

// waveData is WaveDataForFundamentalFrequency: the tables either side of
// frequency and where it falls between them.
func (w *PeriodicWave) waveData(freq float32) (lower, higher []float32, factor float32) {
	freq = abs32(freq)
	ratio := float32(0.5)
	if freq > 0 {
		ratio = freq / w.lowest
	}
	cents := float32(kern.Log2f(ratio) * 1200)
	pitch := 1 + cents/w.centsRange
	pitch = max(pitch, 0)
	pitch = min(pitch, float32(w.ranges-1))
	r1 := int(uint32(pitch))
	r2 := r1
	if r1 < w.ranges-1 {
		r2 = r1 + 1
	}
	return w.tables[r2], w.tables[r1], pitch - float32(r1)
}

// waveData4 is the SSE WaveDataForFundamentalFrequency for four
// frequencies, which divides by the cents per range as SSE does but
// clamps the pitch with SSE's max and min.
func (w *PeriodicWave) waveData4(freq [4]float32) (lower, higher [4][]float32, factor [4]float32) {
	last := float32(w.ranges - 1)
	for k, f := range freq {
		f = abs32(f)
		ratio := float32(0.5)
		if f > 0 {
			ratio = f / w.lowest
		}
		cents := float32(kern.Log2f(ratio) * 1200)
		pitch := 1 + cents/w.centsRange
		if !(pitch > 0) {
			pitch = 0
		}
		if !(pitch < last) {
			pitch = last
		}
		r1 := int(int32(pitch))
		r2 := int(int32(min(float32(r1+1), last)))
		factor[k] = pitch - float32(r1)
		lower[k] = w.tables[r2]
		higher[k] = w.tables[r1]
	}
	return
}
