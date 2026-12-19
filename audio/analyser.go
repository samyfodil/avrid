package audio

import (
	"math"
	"math/bits"
)

const (
	analyserMinFFT = 32
	analyserMaxFFT = 32768
	analyserInput  = analyserMaxFFT * 2
)

// analyser is AnalyserHandler with its RealtimeAnalyser.
type analyser struct {
	base
	input                   []float32
	write                   int
	down                    *bus
	fftSize                 int
	frame                   *fftFrame
	mags                    []float32
	minDB, maxDB, smoothing float64
	lastAnalysis            float64
	lastRate                float32
}

// NewAnalyser is an AnalyserNode.
func (c *Context) NewAnalyser() *Node {
	a := &analyser{
		input:        make([]float32, analyserInput),
		down:         newBus(1, quantum),
		fftSize:      2048,
		frame:        newFFTFrame(2048),
		mags:         make([]float32, 1024),
		minDB:        -100,
		maxDB:        -30,
		smoothing:    0.8,
		lastAnalysis: math.Inf(-1),
		lastRate:     c.rate,
	}
	n := c.newNode(a, []int{1}, []int{1})
	n.count = 2
	c.AutoPull(n)
	return n
}

func (n *Node) analyser() *analyser { return n.impl.(*analyser) }

func (a *analyser) tailTime() float64 { return analyserMaxFFT / float64(a.lastRate) }

func (a *analyser) process(n *Node, frames int) {
	a.lastRate = n.ctx.rate
	out := n.outputs[0].bus
	in := n.inputs[0].bus()
	a.down.zero()
	a.down.sumFrom(in, false)
	copy(a.input[a.write:], a.down.ch[0].data[:frames])
	a.write += frames
	if a.write >= analyserInput {
		a.write = 0
	}
	if !n.outputs[0].connected() {
		return
	}
	if !n.connectedInput(0) {
		out.zero()
		return
	}
	out.copyFrom(in, n.discrete)
}

// FFTSize is fftSize.
func (n *Node) FFTSize() int { return n.analyser().fftSize }

// SetFFTSize is the fftSize setter.
func (n *Node) SetFFTSize(size int) error {
	a := n.analyser()
	if size < analyserMinFFT || size > analyserMaxFFT {
		return &Error{"IndexSizeError", outsideRange("FFT size", float64(size), analyserMinFFT, true, analyserMaxFFT, true)}
	}
	if bits.OnesCount(uint(size)) != 1 {
		return &Error{"IndexSizeError", "The value provided (" + itoa(size) + ") is not a power of two."}
	}
	if size != a.fftSize {
		a.frame = newFFTFrame(size)
		a.mags = make([]float32, size/2)
		a.fftSize = size
	}
	return nil
}

// Decibels reports minDecibels and maxDecibels.
func (n *Node) Decibels() (float64, float64) {
	a := n.analyser()
	return a.minDB, a.maxDB
}

// SetMinDecibels is the minDecibels setter.
func (n *Node) SetMinDecibels(v float64) error {
	a := n.analyser()
	if !(v < a.maxDB) {
		return &Error{"IndexSizeError", maxBound("minDecibels", v, a.maxDB)}
	}
	a.minDB = v
	return nil
}

// SetMaxDecibels is the maxDecibels setter.
func (n *Node) SetMaxDecibels(v float64) error {
	a := n.analyser()
	if !(v > a.minDB) {
		return &Error{"IndexSizeError", minBound("maxDecibels", v, a.minDB)}
	}
	a.maxDB = v
	return nil
}

// SetDecibelRange sets both, as the AnalyserOptions constructor does.
func (n *Node) SetDecibelRange(lo, hi float64) error {
	if lo >= hi {
		return &Error{"IndexSizeError", "maxDecibels (" + NumberString(hi, 6) + ") must be greater than or equal to minDecibels ( " + NumberString(lo, 6) + ")."}
	}
	a := n.analyser()
	a.minDB, a.maxDB = lo, hi
	return nil
}

// Smoothing and SetSmoothing are smoothingTimeConstant.
func (n *Node) Smoothing() float64 { return n.analyser().smoothing }

func (n *Node) SetSmoothing(v float64) error {
	if !(v >= 0 && v <= 1) {
		return &Error{"IndexSizeError", outsideRange("smoothing value", v, 0, true, 1, true)}
	}
	n.analyser().smoothing = v
	return nil
}

func (a *analyser) analyse(now float64) {
	if !(now > a.lastAnalysis) {
		return
	}
	a.lastAnalysis = now
	n := a.fftSize
	tmp := make([]float32, n)
	if a.write < n {
		copy(tmp, a.input[a.write-n+analyserInput:])
		copy(tmp[n-a.write:], a.input[:a.write])
	} else {
		copy(tmp, a.input[a.write-n:a.write])
	}
	const alpha = 0.16
	a0, a1, a2 := 0.5*(1-alpha), 0.5, 0.5*alpha
	for i := range tmp {
		x := float64(i) / float64(n)
		w := a0 - float64(a1*math.Cos(2*math.Pi*x)) + float64(a2*math.Cos(2*math.Pi*2*x))
		tmp[i] *= float32(w)
	}
	a.frame.doFFT(tmp)
	a.frame.im[0] = 0
	scale := 1.0 / float64(n)
	k := clamp64(a.smoothing, 0, 1)
	for i := range a.mags {
		m := float64(hypot(float64(a.frame.re[i]), float64(a.frame.im[i])) * scale)
		v := float32(float64(k*float64(a.mags[i])) + float64((1-k)*m))
		a.mags[i] = finiteOr(v, 0)
	}
}

// FloatFrequencyData is getFloatFrequencyData at the context's time.
func (n *Node) FloatFrequencyData(dst []float32) {
	a := n.analyser()
	a.analyse(n.ctx.CurrentTime())
	for i := range min(len(dst), len(a.mags)) {
		dst[i] = linearToDecibels(a.mags[i])
	}
}

// ByteFrequencyData is getByteFrequencyData at the context's time.
func (n *Node) ByteFrequencyData(dst []byte) {
	a := n.analyser()
	a.analyse(n.ctx.CurrentTime())
	scale := 1.0
	if a.maxDB != a.minDB {
		scale = 1.0 / (a.maxDB - a.minDB)
	}
	for i := range min(len(dst), len(a.mags)) {
		db := float64(linearToDecibels(a.mags[i]))
		dst[i] = clampByte(float64(255*(db-a.minDB)) * scale)
	}
}

func clampByte(v float64) byte {
	switch {
	case v >= 255:
		return 255
	case v <= 0:
		return 0
	}
	return byte(int(v))
}

func (a *analyser) timeAt(i int) float32 {
	return a.input[(i+a.write-a.fftSize+analyserInput)%analyserInput]
}

// FloatTimeDomainData is getFloatTimeDomainData.
func (n *Node) FloatTimeDomainData(dst []float32) {
	a := n.analyser()
	for i := range min(len(dst), a.fftSize) {
		dst[i] = a.timeAt(i)
	}
}

// ByteTimeDomainData is getByteTimeDomainData.
func (n *Node) ByteTimeDomainData(dst []byte) {
	a := n.analyser()
	for i := range min(len(dst), a.fftSize) {
		dst[i] = clampByte(128 * (float64(a.timeAt(i)) + 1))
	}
}
