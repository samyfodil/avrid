package audio

import (
	"math"
	"slices"
)

// The render side of AudioParamHandler: values from the timeline and from
// the outputs connected to the param, quantum by quantum.

// hasSampleAccurateValues is HasSampleAccurateValues: whether the param
// changes within the current quantum.
func (p *Param) hasSampleAccurateValues() bool {
	if len(p.conns) > 0 {
		return true
	}
	if len(p.events) == 0 {
		return false
	}
	frame := float64(p.ctx.frame)
	rate := float64(p.ctx.rate)
	end := (frame + quantum) / rate
	e0 := p.events[0]
	if e0.time > end {
		switch e0.typ {
		case evSetTarget, evSetValue, evSetValueCurve:
			return false
		}
	}
	if len(p.events) >= 2 {
		return true
	}
	switch e0.typ {
	case evSetTarget:
		return e0.time <= end
	case evSetValueCurve:
		now := frame / rate
		return e0.time <= now && now < e0.time+e0.duration
	}
	return !(e0.time < frame/rate)
}

// audioValue is Value() on the render thread: the timeline's value now,
// kept as the intrinsic value.
func (p *Param) audioValue() float32 {
	v := p.value
	if ok, tv := p.valueForContextTime(v); ok {
		v = tv
	}
	p.SetIntrinsic(v)
	return v
}

// finalValue is FinalValue: the k-rate value with the connected outputs.
func (p *Param) finalValue() float32 {
	v := []float32{p.value}
	p.calculateFinalValues(v, false)
	return v[0]
}

// sampleAccurateValues is CalculateSampleAccurateValues.
func (p *Param) sampleAccurateValues(values []float32) {
	p.calculateFinalValues(values, p.audioRate)
}

// calculateFinalValues is CalculateFinalValues.
func (p *Param) calculateFinalValues(values []float32, sampleAccurate bool) {
	if sampleAccurate {
		p.SetIntrinsic(p.valuesForFrameRange(p.ctx.frame, p.ctx.frame+len(values), p.value, values, float64(p.ctx.rate), float64(p.ctx.rate)))
	} else {
		v := p.value
		if ok, tv := p.valueForContextTime(v); ok {
			v = tv
		}
		for i := range values {
			values[i] = v
		}
		p.SetIntrinsic(v)
	}
	if len(p.conns) == 0 {
		return
	}
	n := len(values)
	if !sampleAccurate {
		n = 1
	}
	sum := &bus{ch: []*channel{{data: values[:n]}}}
	for _, o := range p.conns {
		b := o.pull(quantum)
		src := &bus{ch: make([]*channel, len(b.ch))}
		for i, c := range b.ch {
			src.ch[i] = &channel{data: c.data[:n], silent: c.silent}
		}
		sum.sumFrom(src, false)
	}
	if !sampleAccurate {
		for i := range values {
			values[i] = values[0]
		}
	}
	for i, v := range values {
		if v != v {
			values[i] = p.def
		}
	}
	vclip(values, 0, p.min, p.max, values)
}

// valueForContextTime is ValueForContextTime: the timeline's k-rate value.
func (p *Param) valueForContextTime(def float32) (bool, float32) {
	if len(p.events) == 0 || p.ctx.CurrentTime() < p.events[0].time {
		return false, def
	}
	rate := float64(p.ctx.rate)
	v := []float32{0}
	p.valuesForFrameRange(p.ctx.frame, p.ctx.frame+1, def, v, rate, rate/quantum)
	return true, v[0]
}

// valuesForFrameRange is ValuesForFrameRange: values from frame start to
// end, clamped to the param's range, and the last before clamping.
func (p *Param) valuesForFrameRange(start, end int, def float32, values []float32, rate, controlRate float64) float32 {
	last := p.valuesImpl(start, end, def, values, rate, controlRate)
	vclip(values, 0, p.min, p.max, values)
	return last
}

func fill(s []float32, v float32) {
	for i := range s {
		s[i] = v
	}
}

// valuesImpl is ValuesForFrameRangeImpl.
func (p *Param) valuesImpl(start, end int, def float32, values []float32, rate, controlRate float64) float32 {
	if len(p.events) == 0 || float64(end)/rate <= p.events[0].time {
		fill(values, def)
		return def
	}
	nEvents := len(p.events)
	p.clampNewEvents(float64(start) / rate)
	if p.allInThePast(float64(start)/rate, rate, &def, values) {
		return def
	}
	frame, w := start, 0
	if t0 := p.events[0].time; t0 > float64(start)/rate {
		fillEnd := end
		if ef := math.Ceil(t0 * rate); float64(end) > ef {
			fillEnd = int(ef)
		}
		to := min(fillEnd-start, len(values))
		fill(values[w:to], def)
		w = to
		frame += to
	}
	value := def
	lastSkipped := 0
	for i := 0; i < nEvents && w < len(values); i++ {
		ev := p.events[i]
		var next *event
		if i < nEvents-1 {
			next = p.events[i+1]
		}
		if !eventCurrent(ev, next, frame, rate) {
			lastSkipped = i
			continue
		}
		nextType := evNone
		if next != nil {
			nextType = next.typ
		}
		if ev.typ == evSetTarget && (nextType == evLinearRamp || nextType == evExponentialRamp) {
			if math.Abs(float64(2*rate*ev.time)-float64(2*frame)+1) <= 1 {
				value = float32(float64(ev.value) + float64(float64(value-ev.value)*fdExp(-(float64(frame)/rate-ev.time)/ev.timeConstant)))
			} else {
				dtc := float32(discreteTimeConstant(ev.timeConstant, controlRate))
				value += float32((ev.value - value) * dtc)
			}
			ev = &event{typ: evSetValue, value: value, time: float64(frame) / rate}
			p.events[i] = ev
		}
		v1, t1 := ev.value, ev.time
		v2, t2 := v1, float64(end)/rate+1
		if next != nil {
			v2, t2 = next.value, next.time
		}
		v2, t2, nextType = p.handleCancelValues(ev, next, v2, t2, nextType)
		fillEnd := end
		if float64(end) > t2*rate {
			fillEnd = int(math.Ceil(t2 * rate))
		}
		to := min(fillEnd-start, len(values))
		switch {
		case nextType == evLinearRamp:
			frame, value, w = linearRamp(to, t1, t2, v1, v2, rate, values, frame, value, w)
		case nextType == evExponentialRamp:
			frame, value, w = exponentialRamp(to, t1, t2, v1, v2, rate, values, frame, value, w)
		default:
			switch ev.typ {
			case evSetValue, evSetValueCurveEnd, evLinearRamp, evExponentialRamp:
				frame = fillEnd
				value = ev.value
				fill(values[w:to], value)
				w = to
			case evCancelValues:
				frame, value, w = p.cancelValues(to, t1, rate, controlRate, fillEnd, ev, i, values, frame, value, w)
			case evSetTarget:
				frame, value, w = setTarget(to, t1, v1, rate, controlRate, fillEnd, ev, values, frame, value, w)
			case evSetValueCurve:
				frame, value, w = setValueCurve(to, t1, rate, start, end, fillEnd, ev, values, frame, value, w)
			}
		}
	}
	if lastSkipped > 0 {
		p.removeOld(lastSkipped - 1)
	}
	fill(values[w:], value)
	return values[len(values)-1]
}

// clampNewEvents is ClampNewEventsToCurrentTime.
func (p *Param) clampNewEvents(now float64) {
	clamped := false
	for _, e := range p.events {
		if !e.isNew {
			continue
		}
		e.isNew = false
		if e.time < now {
			e.time = now
			clamped = true
		}
	}
	if clamped {
		slices.SortStableFunc(p.events, func(a, b *event) int {
			switch {
			case a.time < b.time:
				return -1
			case b.time < a.time:
				return 1
			}
			return 0
		})
	}
}

// allInThePast is HandleAllEventsInThePast.
func (p *Param) allInThePast(now, rate float64, def *float32, values []float32) bool {
	last := p.events[len(p.events)-1]
	if !(last.time+1.5*quantum/rate < now) {
		return false
	}
	if last.typ == evSetTarget {
		if !hasSetTargetConverged(*def, last.value, now, last.time, last.timeConstant) {
			return false
		}
		*def = last.value
	}
	fill(values, *def)
	p.removeOld(len(p.events))
	return true
}

func eventCurrent(ev, next *event, frame int, rate float64) bool {
	if next != nil && next.time < float64(frame)/rate {
		ef := float64(ev.time * rate)
		f := float64(frame)
		return (ev.typ == evSetValue || ev.typ == evSetValueCurveEnd) && ef <= f && f < ef+1
	}
	return true
}

// handleCancelValues is HandleCancelValues: the end of a ramp a cancel
// cut short.
func (p *Param) handleCancelValues(ev, next *event, v2 float32, t2 float64, nextType eventType) (float32, float64, eventType) {
	if next == nil || next.typ != evCancelValues || next.saved == nil {
		return v2, t2, nextType
	}
	switch ev.typ {
	case evCancelValues, evLinearRamp, evExponentialRamp, evSetValueCurveEnd, evSetValue:
		saved := next.saved
		t2 = next.time
		nextType = saved.typ
		if next.cancelled {
			v2 = next.value
		} else {
			switch saved.typ {
			case evLinearRamp:
				v2 = linearRampAtTime(next.time, ev.value, ev.time, saved.value, saved.time)
			case evExponentialRamp:
				v2 = exponentialRampAtTime(next.time, ev.value, ev.time, saved.value, saved.time)
			}
			next.value, next.cancelled = v2, true
		}
	}
	return v2, t2, nextType
}

// linearRamp is ProcessLinearRamp, its first frames four at a time as
// SSE adds them.
func linearRamp(to int, t1, t2 float64, v1, v2 float32, rate float64, values []float32, frame int, value float32, w int) (int, float32, int) {
	dt := t2 - t1
	var k float32
	if dt > math.SmallestNonzeroFloat32*(1<<23) {
		k = float32(1 / dt)
	}
	delta := v2 - v1
	if to > w {
		inv := float32(1 / rate)
		base := float32(float64(frame)/rate - t1)
		kd := float32(k * delta)
		inc := float32(4 / rate * float64(k) * float64(delta))
		var lane [4]float32
		for l := range lane {
			lane[l] = float32(float32(float32(inv*float32(l))+base)*kd) + v1
		}
		trunc := w + (to-w)/4*4
		frame += trunc - w
		for ; w < trunc; w += 4 {
			copy(values[w:w+4], lane[:])
			for l := range lane {
				lane[l] += inc
			}
		}
	}
	if w >= 1 {
		value = values[w-1]
	}
	for ; w < to; w++ {
		x := float32((float64(frame)/rate - t1) * float64(k))
		value = v1 + float32(x*delta)
		frame++
		values[w] = value
	}
	return frame, value, to
}

// exponentialRamp is ProcessExponentialRamp.
func exponentialRamp(to int, t1, t2 float64, v1, v2 float32, rate float64, values []float32, frame int, value float32, w int) (int, float32, int) {
	if float32(v1*v2) <= 0 || t1 >= t2 {
		value = v1
		fill(values[w:to], value)
		return frame, value, to
	}
	dt := t2 - t1
	n := dt * rate
	mult := fdPow(float64(v2/v1), 1/n)
	value = float32(float64(v1) * fdPow(float64(v2)/float64(v1), (float64(frame)/rate-t1)/dt))
	acc := float64(value)
	for ; w < to; w++ {
		value = float32(acc)
		acc *= mult
		frame++
		values[w] = value
	}
	if float64(frame) > float64(t2*rate)-0.5 {
		value = v2
	}
	return frame, value, to
}

// setTarget is ProcessSetTarget, four frames at a time as SSE takes them.
func setTarget(to int, t1 float64, target float32, rate, controlRate float64, fillEnd int, ev *event, values []float32, frame int, value float32, w int) (int, float32, int) {
	tc := float32(ev.timeConstant)
	dtc := float32(discreteTimeConstant(float64(tc), controlRate))
	if start := float64(t1 * rate); start <= float64(frame) && float64(frame) < start+1 {
		value = float32(float64(target) + float64(float64(value-target)*fdExp(-(float64(frame)/rate-t1)/float64(tc))))
	} else {
		value += float32((target - value) * dtc)
	}
	if hasSetTargetConverged(value, target, float64(frame)/rate, t1, float64(tc)) {
		frame += to - w
		fill(values[w:to], target)
		return frame, value, to
	}
	if to > w {
		c0 := dtc
		c1 := float32(c0 * (2 - c0))
		c2 := float32(c0 * (float32((c0-3)*c0) + 3))
		c3 := float32(c0 * (float32(c0*(float32((4-c0)*c0)-6)) + 4))
		c := [4]float32{0, c0, c1, c2}
		trunc := w + (to-w)/4*4
		for ; w < trunc; w += 4 {
			d := target - value
			for l := range c {
				values[w+l] = value + float32(d*c[l])
			}
			value += float32(d * c3)
		}
	}
	for ; w < to; w++ {
		values[w] = value
		value += float32((target - value) * dtc)
	}
	if w >= 1 {
		value = values[w-1]
	}
	return fillEnd, value, to
}

// setValueCurve is ProcessSetValueCurve, four frames at a time in floats
// as SSE takes them, then the rest in doubles.
func setValueCurve(to int, t1, rate float64, start, end, fillEnd int, ev *event, values []float32, frame int, value float32, w int) (int, float32, int) {
	curve := ev.curve
	perFrame := ev.curveRate / rate
	if len(curve) == 0 || ev.duration <= 0 || rate <= 0 {
		fill(values[w:to], value)
		return fillEnd, value, to
	}
	nextTo := to
	if cf := math.Ceil(rate * (t1 + ev.duration)); float64(end) > cf {
		fillEnd = int(cf)
	} else {
		fillEnd = end
	}
	to = 0
	if fillEnd >= start {
		to = fillEnd - start
	}
	to = min(to, len(values))
	idx := 0.0
	if t1 < float64(frame)/rate {
		idx = perFrame * (float64(frame) - float64(t1*rate))
	}
	value = ev.curveEnd
	k := 0
	if to > w {
		vIdx, vPer, last := float32(idx), float32(perFrame), float32(len(curve)-1)
		minf := func(a, b float32) float32 {
			if a < b {
				return a
			}
			return b
		}
		steps := (to - w) / 4 * 4
		trunc := w + steps
		lk := [4]float32{0, 1, 2, 3}
		for ; w < trunc; w += 4 {
			for l := range lk {
				cur := vIdx + float32(lk[l]*vPer)
				i0 := int32(minf(cur, last))
				i1 := int32(minf(cur+1, last))
				c0, c1 := curve[i0], curve[i1]
				d := minf(cur-float32(i0), 1)
				values[w+l] = c0 + float32((c1-c0)*d)
				lk[l] += 4
			}
		}
		k = steps
	}
	if w >= 1 {
		value = values[w-1]
	}
	for ; w < to; w++ {
		cur := idx + float64(float64(k)*perFrame)
		var i0 int
		if cur < float64(len(curve)) {
			i0 = int(uint32(cur))
		} else {
			i0 = len(curve) - 1
		}
		i1 := min(i0+1, len(curve)-1)
		c0, c1 := curve[i0], curve[i1]
		d := min(cur-float64(i0), 1)
		k++
		value = float32(float64(c0) + float64(float64(c1-c0)*d))
		values[w] = value
	}
	if w < nextTo {
		value = ev.curveEnd
		fill(values[w:nextTo], value)
		w = nextTo
	}
	frame += nextTo
	return frame, value, w
}

// cancelValues is ProcessCancelValues.
func (p *Param) cancelValues(to int, t1, rate, controlRate float64, fillEnd int, ev *event, i int, values []float32, frame int, value float32, w int) (int, float32, int) {
	if ev.cancelled {
		value = ev.value
	} else if cf := float64(t1 * rate); i >= 1 && cf <= float64(frame) && float64(frame) < cf+1 {
		if prev := p.events[i-1]; prev.typ == evSetTarget {
			dtc := float32(discreteTimeConstant(float64(float32(prev.timeConstant)), controlRate))
			value += float32((prev.value - value) * dtc)
		}
	}
	fill(values[w:to], value)
	return fillEnd, value, to
}

// removeOld is RemoveOldEvents: up to n events, never the last.
func (p *Param) removeOld(n int) {
	if len(p.events) > 1 {
		p.events = p.events[min(n, len(p.events)-1):]
	}
}
