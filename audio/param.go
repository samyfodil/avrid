package audio

import (
	"math"
	"slices"
)

// An Error is a DOMException or RangeError a method throws: Name is the
// exception's name, Msg Chrome's message after "Failed to execute ...: ".
type Error struct {
	Name, Msg string
}

func (e *Error) Error() string { return e.Name + ": " + e.Msg }

type eventType uint8

const (
	evSetValue eventType = iota
	evLinearRamp
	evExponentialRamp
	evSetTarget
	evSetValueCurve
	evSetValueCurveEnd
	evCancelValues
	evNone
)

// event is AudioParamHandler::ParamEvent.
type event struct {
	typ          eventType
	value        float32
	time         float64
	initial      float32
	callTime     float64
	timeConstant float64
	duration     float64
	curve        []float32
	curveRate    float64
	curveEnd     float32
	saved        *event
	cancelled    bool
	isNew        bool
}

// A Param is an AudioParam's handler: its intrinsic value, its timeline of
// events, and the outputs connected to it.
type Param struct {
	ctx       *Context
	name      string
	value     float32
	def       float32
	min, max  float32
	audioRate bool
	fixedRate bool
	events    []*event
	conns     []*output
}

// NewParam is a param of ctx with default value def, its range and rate.
func (c *Context) newParam(name string, def, lo, hi float32, audioRate, fixed bool) *Param {
	return &Param{ctx: c, name: name, value: def, def: def, min: lo, max: hi, audioRate: audioRate, fixedRate: fixed}
}

// Name is the param's name in Chrome's messages, as "Gain.gain".
func (p *Param) Name() string { return p.name }

// Default is defaultValue.
func (p *Param) Default() float32 { return p.def }

// Min is minValue.
func (p *Param) Min() float32 { return p.min }

// Max is maxValue.
func (p *Param) Max() float32 { return p.max }

// AudioRate is whether automationRate is "a-rate".
func (p *Param) AudioRate() bool { return p.audioRate }

// FixedRate is whether automationRate cannot change.
func (p *Param) FixedRate() bool { return p.fixedRate }

// SetAudioRate sets automationRate.
func (p *Param) SetAudioRate(a bool) { p.audioRate = a }

// Value is the param's value as the main thread reads it: the intrinsic
// value the last render left.
func (p *Param) Value() float32 { return p.value }

// SetIntrinsic sets the intrinsic value, clamped to the param's range.
func (p *Param) SetIntrinsic(v float32) { p.value = clampTo(v, p.min, p.max) }

// SetValue is the value setter: the intrinsic value, and a setValueAtTime
// at the current time.
func (p *Param) SetValue(v float32) error {
	p.SetIntrinsic(v)
	return p.SetValueAtTime(p.value, p.ctx.CurrentTime())
}

func nonNegative(t float64, what string) error {
	if t >= 0 {
		return nil
	}
	return &Error{"RangeError", what + " must be a finite non-negative number: " + NumberString(t, 6)}
}

func (p *Param) clamped(t float64) float64 { return max(t, p.ctx.CurrentTime()) }

// SetValueAtTime is setValueAtTime.
func (p *Param) SetValueAtTime(v float32, t float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	return p.insert(&event{typ: evSetValue, value: v, time: p.clamped(t)})
}

// LinearRampToValueAtTime is linearRampToValueAtTime.
func (p *Param) LinearRampToValueAtTime(v float32, t float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	return p.insert(&event{typ: evLinearRamp, value: v, time: p.clamped(t), initial: p.value, callTime: p.ctx.CurrentTime()})
}

// ExponentialRampToValueAtTime is exponentialRampToValueAtTime.
func (p *Param) ExponentialRampToValueAtTime(v float32, t float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	if v == 0 {
		d := float64(math.SmallestNonzeroFloat32)
		return &Error{"RangeError", "The float target value provided (" + NumberString(float64(v), 6) + ") should not be in the range (" +
			NumberString(-d, 6) + ", " + NumberString(d, 6) + ")."}
	}
	return p.insert(&event{typ: evExponentialRamp, value: v, time: p.clamped(t), initial: p.value, callTime: p.ctx.CurrentTime()})
}

// SetTargetAtTime is setTargetAtTime.
func (p *Param) SetTargetAtTime(target float32, t, tc float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	if err := nonNegative(tc, "Time constant"); err != nil {
		return err
	}
	t = p.clamped(t)
	if tc == 0 {
		return p.insert(&event{typ: evSetValue, value: target, time: t})
	}
	return p.insert(&event{typ: evSetTarget, value: target, time: t, timeConstant: tc})
}

// SetValueCurveAtTime is setValueCurveAtTime.
func (p *Param) SetValueCurveAtTime(curve []float32, t, d float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	if !(d > 0) {
		return &Error{"RangeError", "Duration must be a finite positive number: " + NumberString(d, 6)}
	}
	if len(curve) < 2 {
		return &Error{"InvalidStateError", "The curve length provided (" + itoa(len(curve)) + ") is less than the minimum bound (2)."}
	}
	t = p.clamped(t)
	c := slices.Clone(curve)
	ev := &event{typ: evSetValueCurve, time: t, duration: d, curve: c, curveRate: float64(len(c)-1) / d, curveEnd: c[len(c)-1]}
	if err := p.insert(ev); err != nil {
		return err
	}
	return p.insert(&event{typ: evSetValueCurveEnd, value: c[len(c)-1], time: t + d})
}

func (e *event) String() string {
	args := NumberString(float64(e.value), 6) + ", " + NumberString(e.time, 16)
	var s string
	switch e.typ {
	case evSetValue:
		s = "setValueAtTime"
	case evLinearRamp:
		s = "linearRampToValueAtTime"
	case evExponentialRamp:
		s = "exponentialRampToValue"
	case evSetTarget:
		s = "setTargetAtTime"
		args += ", " + NumberString(e.timeConstant, 16)
	case evSetValueCurve:
		s = "setValueCurveAtTime"
		args = "..., " + NumberString(e.time, 16) + ", " + NumberString(e.duration, 16)
	}
	return s + "(" + args + ")"
}

// insert is InsertEvent.
func (p *Param) insert(ev *event) error {
	if len(p.events) == 0 && (ev.typ == evLinearRamp || ev.typ == evExponentialRamp) {
		p.events = append(p.events, &event{typ: evSetValue, value: ev.initial, time: p.ctx.CurrentTime(), isNew: true})
	}
	if len(p.events) == 0 {
		ev.isNew = true
		p.events = append(p.events, ev)
		return nil
	}
	at := len(p.events)
	ub := at - 1
	if p.events[len(p.events)-1].time > ev.time {
		at = sortSearch(p.events, ev.time)
		ub = at
	}
	overlap := func(other *event) error {
		return &Error{"NotSupportedError", ev.String() + " overlaps " + other.String()}
	}
	if ev.typ == evSetValueCurve {
		end := ev.time + ev.duration
		for i := ub; i >= 0; i-- {
			e := p.events[i]
			if e.typ == evSetValueCurveEnd || e.typ == evCancelValues {
				continue
			}
			if e.typ == evSetValueCurve {
				if ev.time < e.time+e.duration && e.time < end {
					return overlap(e)
				}
			} else if e.time > ev.time && e.time < end {
				return overlap(e)
			}
			if e.time < ev.time {
				break
			}
		}
	} else {
		for i := ub; i >= 0; i-- {
			e := p.events[i]
			if e.typ == evSetValueCurveEnd || e.typ == evCancelValues {
				continue
			}
			if e.typ == evSetValueCurve && ev.typ != evSetValueCurveEnd && ev.time >= e.time && ev.time < e.time+e.duration {
				return overlap(e)
			}
			if e.time < ev.time {
				break
			}
		}
	}
	ev.isNew = true
	p.events = slices.Insert(p.events, at, ev)
	return nil
}

// sortSearch is std::upper_bound by time.
func sortSearch(evs []*event, t float64) int {
	lo, hi := 0, len(evs)
	for lo < hi {
		m := (lo + hi) / 2
		if t < evs[m].time {
			hi = m
		} else {
			lo = m + 1
		}
	}
	return lo
}

// CancelScheduledValues is cancelScheduledValues.
func (p *Param) CancelScheduledValues(t float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	t = p.clamped(t)
	for i, e := range p.events {
		if e.time >= t || e.typ == evSetValueCurve && e.time <= t && e.time+e.duration > t {
			p.events = p.events[:i]
			break
		}
	}
	return nil
}

// CancelAndHoldAtTime is cancelAndHoldAtTime.
func (p *Param) CancelAndHoldAtTime(t float64) error {
	if err := nonNegative(t, "Time"); err != nil {
		return err
	}
	t = p.clamped(t)
	i := 0
	for ; i < len(p.events); i++ {
		if p.events[i].time > t {
			break
		}
	}
	idx := i
	if i > 0 && (p.events[i-1].typ == evSetTarget || p.events[i-1].typ == evSetValueCurve) {
		idx = i - 1
	} else if i >= len(p.events) {
		return nil
	}
	c := p.events[idx]
	var ev, set *event
	switch c.typ {
	case evLinearRamp, evExponentialRamp:
		saved := *c
		saved.saved, saved.cancelled, saved.isNew = nil, false, false
		ev = &event{typ: evCancelValues, time: t, saved: &saved}
	case evSetTarget:
		if c.time < t {
			idx++
			ev = &event{typ: evCancelValues, time: t}
		}
	case evSetValueCurve:
		if c.time < t {
			if t > c.time+c.duration {
				idx++
			} else {
				d := t - c.time
				end := valueCurveAtTime(t, c.time, c.duration, c.curve)
				nc := *c
				nc.duration, nc.curveEnd, nc.isNew = d, end, false
				ev = &nc
				set = &event{typ: evSetValue, value: end, time: c.time + d}
			}
		}
	}
	if idx < len(p.events) {
		p.events = p.events[:idx]
	}
	if ev != nil {
		p.insert(ev)
		if set != nil {
			p.insert(set)
		}
	}
	return nil
}

func linearRampAtTime(t float64, v1 float32, t1 float64, v2 float32, t2 float64) float32 {
	return float32(float64(v1) + float64(v2-v1)*(t-t1)/(t2-t1))
}

func exponentialRampAtTime(t float64, v1 float32, t1 float64, v2 float32, t2 float64) float32 {
	if v1 == 0 || math.Signbit(float64(v1)) != math.Signbit(float64(v2)) {
		return v1
	}
	return float32(float64(v1) * fdPow(float64(v2/v1), (t-t1)/(t2-t1)))
}

func valueCurveAtTime(t, t1, d float64, curve []float32) float32 {
	idx := float64(float64(len(curve)-1) / d * (t - t1))
	k := min(int(idx), len(curve)-1)
	k1 := min(k+1, len(curve)-1)
	c0, c1 := curve[k], curve[k1]
	delta := min(idx-float64(k), 1)
	return float32(float64(c0) + float64(float64(c1-c0)*delta))
}

func discreteTimeConstant(tc, rate float64) float64 { return 1 - fdExp(-1/(rate*tc)) }

func abs32(v float32) float32 { return math.Float32frombits(math.Float32bits(v) &^ (1 << 31)) }

func hasSetTargetConverged(v, target float32, now, start, tc float64) bool {
	const threshold float32 = 4.539992976248485e-05
	if now > start+float64(10*tc) {
		return true
	}
	if target == 0 && abs32(v) < threshold {
		return true
	}
	return target != 0 && abs32(target-v) < float32(threshold*abs32(v))
}
