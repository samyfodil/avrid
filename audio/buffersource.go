package audio

import "math"

// A Buffer is an AudioBuffer's samples, channel by channel, at Rate. A
// source shares them, as Chrome's SharedAudioBuffer does, so writes to
// the channels show in what plays.
type Buffer struct {
	Rate float32
	Data [][]float32
}

func (b *Buffer) length() int { return len(b.Data[0]) }

func (b *Buffer) duration() float64 { return float64(b.length()) / float64(b.Rate) }

// bufferSource is AudioBufferSourceHandler.
type bufferSource struct {
	base
	schedule
	rate, detune *Param
	buf          *Buffer
	bufSet       bool

	loop, didLoop      bool
	loopStart, loopEnd float64
	index              float64
	grain              bool
	grainOffset        float64
	grainDuration      float64
	durationGiven      bool
	minRate            float64
}

const maxPlaybackRate = 1024.0

// NewBufferSource is an AudioBufferSourceNode, its playbackRate and
// detune.
func (c *Context) NewBufferSource() (*Node, *Param, *Param) {
	s := &bufferSource{
		schedule:      schedule{end: unknownTime},
		rate:          c.newParam("AudioBufferSource.playbackRate", 1, -maxFloat, maxFloat, false, true),
		detune:        c.newParam("AudioBufferSource.detune", 0, -maxFloat, maxFloat, false, true),
		grainDuration: 0.020,
		minRate:       1,
	}
	return c.newNode(s, nil, []int{1}), s.rate, s.detune
}

func (n *Node) bufferSource() *bufferSource { return n.impl.(*bufferSource) }

// SetBuffer is the buffer setter; it reports false for a second non-null
// buffer.
func (n *Node) SetBuffer(b *Buffer) bool {
	s := n.bufferSource()
	if b != nil && s.bufSet {
		return false
	}
	s.buf = b
	if b != nil {
		s.bufSet = true
		n.outputs[0].setChannels(len(b.Data))
		if s.grain {
			s.clampGrain()
		}
	}
	s.index = 0
	return true
}

// SetLoop sets loop.
func (n *Node) SetLoop(l bool) {
	s := n.bufferSource()
	s.loop = l
	if l {
		s.didLoop = true
	}
}

// SetLoopStart and SetLoopEnd set loopStart and loopEnd.
func (n *Node) SetLoopStart(t float64) { n.bufferSource().loopStart = t }

func (n *Node) SetLoopEnd(t float64) { n.bufferSource().loopEnd = t }

// StartGrain is start(when, offset[, duration]).
func (n *Node) StartGrain(when, offset, duration float64, durationGiven bool) error {
	s := n.bufferSource()
	if s.state != stateUnscheduled {
		return &Error{"InvalidStateError", "cannot call start more than once."}
	}
	switch {
	case when < 0:
		return &Error{"RangeError", minBound("start time", when, 0)}
	case offset < 0:
		return &Error{"RangeError", minBound("offset", offset, 0)}
	case duration < 0:
		return &Error{"RangeError", minBound("duration", duration, 0)}
	}
	if !durationGiven && s.buf != nil {
		duration = s.buf.duration()
	} else if !durationGiven {
		duration = 0
	}
	s.durationGiven = durationGiven
	s.grain = true
	s.grainOffset = offset
	s.grainDuration = duration
	s.start = max(when, n.ctx.CurrentTime())
	if s.buf != nil {
		s.clampGrain()
	}
	s.state = stateScheduled
	n.ctx.sources = append(n.ctx.sources, n)
	return nil
}

func clamp64(v, lo, hi float64) float64 {
	if v >= hi {
		return hi
	}
	if v <= lo {
		return lo
	}
	return v
}

func (s *bufferSource) clampGrain() {
	d := s.buf.duration()
	s.grainOffset = clamp64(s.grainOffset, 0, d)
	if !s.durationGiven {
		s.grainDuration = d - s.grainOffset
	}
	if s.durationGiven && s.loop {
		s.grainDuration = clamp64(s.grainDuration, 0, math.Inf(1))
		s.end = s.start + s.grainDuration
	} else {
		s.grainDuration = clamp64(s.grainDuration, 0, d-s.grainOffset)
	}
	s.index = float64(nearestFrame(s.grainOffset, float64(s.buf.Rate)))
}

func (s *bufferSource) propagatesSilence(*Node) bool {
	return !s.playingOrScheduled() || s.state == stateFinished || s.buf == nil
}

func (s *bufferSource) handleStoppable(n *Node) {
	now := n.ctx.CurrentTime()
	if s.end != unknownTime && now > s.end {
		n.finish(&s.schedule)
		return
	}
	if !s.didLoop && s.buf != nil && s.playingOrScheduled() && s.minRate > 0 {
		stop := s.start + s.buf.duration()/s.minRate
		stop += extraStopFrames / float64(n.ctx.rate)
		if now > stop {
			n.finish(&s.schedule)
		}
	}
}

func (s *bufferSource) playbackRate(n *Node) float64 {
	factor := 1.0
	if s.buf != nil {
		factor = float64(s.buf.Rate) / float64(n.ctx.rate)
	}
	r := factor * float64(s.rate.finalValue())
	r *= fdPow(2, float64(s.detune.finalValue()/1200))
	r = clamp64(r, 0, maxPlaybackRate)
	s.minRate = min(s.minRate, r)
	return r
}

func (s *bufferSource) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if s.buf == nil || out.channels() != len(s.buf.Data) {
		out.zero()
		return
	}
	offset, cnt, startOffset := s.schedule.update(n, frames, out)
	if cnt == 0 {
		out.zero()
		return
	}
	if !s.render(n, out, offset, cnt, startOffset) {
		out.zero()
		return
	}
	out.clearSilent()
}

// silenceUnlessLooping is RenderSilenceAndFinishIfNotLooping.
func (s *bufferSource) silenceUnlessLooping(n *Node, dst [][]float32, at, frames int) bool {
	if s.loop {
		return false
	}
	if frames > 0 {
		for _, d := range dst {
			clear(d[at : at+frames])
		}
	}
	n.finish(&s.schedule)
	return true
}

// render is RenderFromBuffer.
func (s *bufferSource) render(n *Node, out *bus, at, frames int, startOffset float64) bool {
	dst := make([][]float32, out.channels())
	for i, c := range out.ch {
		dst[i] = c.mutable()
	}
	for _, d := range dst {
		clear(d[:at])
	}
	src := s.buf.Data
	length := s.buf.length()
	bufRate := float64(s.buf.Rate)
	end := length
	if s.grain {
		end = min(nearestFrame(s.grainOffset+s.grainDuration, bufRate), math.MaxUint32)
	}
	end = min(end, length)
	vEnd, vDelta := float64(end), float64(end)
	if s.loop && (s.loopStart != 0 || s.loopEnd != 0) && s.loopStart >= 0 && s.loopEnd > 0 && s.loopStart < s.loopEnd {
		ls, le := float64(s.loopStart*bufRate), float64(s.loopEnd*bufRate)
		vEnd = min(le, vEnd)
		vDelta = vEnd - ls
	}
	if s.loop && s.index >= vEnd {
		s.index = 0
		if s.loopStart >= 0 {
			s.index = s.loopStart * bufRate
		}
		s.index = min(s.index, float64(length-1))
	}
	rate := s.playbackRate(n)
	if rate > vDelta {
		return false
	}
	idx := s.index
	if startOffset < 0 && rate != 0 {
		idx += math.Abs(startOffset * rate)
	}
	w := at
	if rate == 1 && idx == math.Floor(idx) && vDelta == math.Floor(vDelta) && vEnd == math.Floor(vEnd) {
		ri := int(uint32(idx))
		delta := int(uint32(vDelta))
		end = int(uint32(vEnd))
		for frames > 0 {
			k := max(0, min(frames, end-ri))
			for i, d := range dst {
				copy(d[w:w+k], src[i][ri:ri+k])
			}
			w += k
			ri += k
			frames -= k
			if ri >= end {
				ri -= delta
				if s.silenceUnlessLooping(n, dst, w, frames) {
					break
				}
			}
		}
		idx = float64(ri)
	} else {
		for ; frames > 0; frames-- {
			ri := uint32(idx)
			f := idx - float64(ri)
			ri2 := ri + 1
			if int(ri2) >= length {
				if s.loop {
					ri2 = uint32(idx + 1 - vDelta)
				} else {
					ri2 = ri
				}
			}
			if int(ri) >= length || int(ri2) >= length {
				break
			}
			for i, d := range dst {
				sv := src[i]
				var v float64
				if ri == ri2 && ri >= 1 {
					s1, s2 := float64(sv[ri-1]), float64(sv[ri])
					v = s2 + float64((s2-s1)*f)
				} else {
					v = float64((1-f)*float64(sv[ri])) + float64(f*float64(sv[ri2]))
				}
				d[w] = float32(clamp64(v, -maxFloat, maxFloat))
			}
			w++
			idx += rate
			if idx >= vEnd {
				idx -= vDelta
				if s.silenceUnlessLooping(n, dst, w, frames-1) {
					break
				}
			}
		}
	}
	s.index = idx
	return true
}
