package audio

import "math"

// delayLine is the platform Delay for one channel.
type delayLine struct {
	buf         []float32
	maxTime     float32
	rate        float32
	write       int
	desired     float64
	times, temp []float32
}

func newDelayLine(maxTime float64, rate float32) *delayLine {
	n := quantum + timeToFrame(maxTime, float64(rate))
	return &delayLine{
		buf:     make([]float32, n),
		maxTime: float32(maxTime),
		rate:    rate,
		times:   make([]float32, quantum),
		temp:    make([]float32, quantum),
	}
}

func (d *delayLine) copyIn(src []float32) {
	k := copy(d.buf[d.write:], src)
	copy(d.buf, src[k:])
}

// processARate is Delay::ProcessARate with its SSE2 vector loop over
// whole groups of four and the scalar loop for the rest.
func (d *delayLine) processARate(src, dst []float32) {
	frames := len(src)
	n := len(d.buf)
	maxTime := d.maxTime
	times := d.times[:frames]
	for i, t := range times {
		if t != t {
			times[i] = maxTime
		}
	}
	d.copyIn(src)
	w := d.write
	nf := float32(n)
	k := 0
	for ; k+4 <= frames; k += 4 {
		for m := range 4 {
			wi := w + k + m
			for wi >= n {
				wi -= n
			}
			dt := times[k+m]
			if !(dt > 0) {
				dt = 0
			}
			pos := float32(wi) + (nf - float32(dt*d.rate))
			if pos >= nf {
				pos -= nf
			}
			r1 := int(int32(pos))
			if r1 >= n {
				r1 -= n
			}
			r2 := r1 + 1
			if r2 >= n {
				r2 -= n
			}
			f := pos - float32(r1)
			s1, s2 := d.buf[r1], d.buf[r2]
			dst[k+m] = s1 + float32(f*(s2-s1))
		}
	}
	w += k
	if w >= n {
		w -= n
	}
	for i := k; i < frames; i++ {
		dt := math.Max(float64(times[i]), 0)
		pos := float64(w+n) - float64(dt*float64(d.rate))
		if pos >= float64(n) {
			pos -= float64(n)
		}
		r1 := int(pos)
		r2 := r1 + 1
		if r2 >= n {
			r2 -= n
		}
		f := float32(pos - float64(r1))
		s1, s2 := d.buf[r1], d.buf[r2]
		w++
		if w >= n {
			w -= n
		}
		dst[i] = s1 + float32(f*(s2-s1))
	}
	d.write = w
}

// processKRate is Delay::ProcessKRate.
func (d *delayLine) processKRate(src, dst []float32) {
	frames := len(src)
	n := len(d.buf)
	rate := d.rate
	t := clamp64(d.desired/float64(rate), 0, float64(d.maxTime))
	pos := float64(d.write+n) - float64(t*float64(rate))
	if pos >= float64(n) {
		pos -= float64(n)
	}
	r1 := int(pos)
	f := float32(pos - float64(r1))
	d.copyIn(src)
	d.write += frames
	if d.write >= n {
		d.write -= n
	}
	k := copy(dst, d.buf[r1:])
	copy(dst[k:], d.buf)
	if f != 0 {
		r2 := (r1 + 1) % n
		s2 := d.temp[:frames]
		k := copy(s2, d.buf[r2:])
		copy(s2[k:], d.buf)
		vsub(s2, dst, s2)
		vsma(s2, f, dst)
	}
}

// delay is DelayHandler.
type delay struct {
	base
	time    *Param
	maxTime float64
	kernels []*delayLine
	rate    float32
	scratch []float32
}

// NewDelay is a DelayNode with maxDelayTime max, and its delayTime.
func (c *Context) NewDelay(max float64) (*Node, *Param, error) {
	if max <= 0 || max >= 180 {
		return nil, nil, &Error{"NotSupportedError", outsideRange("max delay time", max, 0, false, 180, false)}
	}
	d := &delay{
		time:    c.newParam("Delay.delayTime", 0, 0, float32(max), true, false),
		maxTime: max,
		rate:    c.rate,
		kernels: []*delayLine{newDelayLine(max, c.rate)},
		scratch: make([]float32, quantum),
	}
	return c.newNode(d, []int{1}, []int{1}), d.time, nil
}

func (d *delay) tailTime() float64 { return d.maxTime }

func (d *delay) checkInputChannels(n *Node, i int) {
	c := n.inputs[0].channels()
	if c == n.outputs[0].bus.channels() && c == len(d.kernels) {
		return
	}
	n.outputs[0].setChannels(c)
	d.kernels = make([]*delayLine, c)
	for i := range d.kernels {
		d.kernels[i] = newDelayLine(d.maxTime, d.rate)
	}
}

func (d *delay) processOnlyParams(n *Node, frames int) {
	d.time.sampleAccurateValues(d.scratch[:frames])
}

func (d *delay) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if len(d.kernels) != out.channels() {
		out.zero()
		return
	}
	in := n.inputs[0].bus()
	if !n.connectedInput(0) {
		in.zero()
	}
	for i, k := range d.kernels {
		src, dst := in.ch[i].data[:frames], out.ch[i].mutable()[:frames]
		if d.time.audioRate {
			d.time.sampleAccurateValues(k.times[:frames])
			k.processARate(src, dst)
		} else {
			k.desired = float64(d.time.finalValue()) * float64(k.rate)
			k.processKRate(src, dst)
		}
	}
}
