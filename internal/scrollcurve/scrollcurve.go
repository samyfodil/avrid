// Package scrollcurve animates a scroll of the wheel, the keys or a
// script as Chrome does, by the curve cc's ScrollOffsetAnimationCurve
// draws for one: ease-in-out, for a wheel shorter the farther it goes,
// for a script longer, and keeping its speed as each notch or key moves
// its target on.
package scrollcurve

import (
	"math"
	"time"
)

// Curve is a scroll from one offset to another, as from when it
// started.
type Curve struct {
	bez       bezier
	from, to  [2]float64
	dur, last time.Duration
	kind      kind
}

type kind uint8

const (
	wheel kind = iota
	keys
	script
)

// points are the control points of kind k's ease-in-out: for a script's
// scroll, as desktop Chrome's ProgrammaticScrollAnimationOverride has
// them.
func (k kind) points() (x1, x2, y2 float64) {
	if k == script {
		return 0.4, 0, 1
	}
	return 0.42, 0.58, 1
}

// New is the curve of a wheel's scroll from offset from to offset to.
func New(from, to [2]float64) Curve { return newCurve(from, to, wheel) }

// NewKeys is the curve of a scroll the keys ask for, by a line, a page
// or to an end, from offset from to offset to.
func NewKeys(from, to [2]float64) Curve { return newCurve(from, to, keys) }

// NewScript is the curve of a smooth scroll a script asks for, from
// offset from to offset to.
func NewScript(from, to [2]float64) Curve { return newCurve(from, to, script) }

func newCurve(from, to [2]float64, k kind) Curve {
	x1, x2, y2 := k.points()
	c := Curve{bez: newBezier(x1, 0, x2, y2), from: from, to: to, kind: k}
	c.dur = c.segment(sub(to, from))
	return c
}

// Target is the offset the curve ends at.
func (c *Curve) Target() [2]float64 { return c.to }

// Duration is how long after it started the curve ends.
func (c *Curve) Duration() time.Duration { return c.dur }

// At is the offset t after the curve started.
func (c *Curve) At(t time.Duration) [2]float64 {
	d := c.dur - c.last
	t -= c.last
	if d <= 0 || t >= d {
		return c.to
	}
	if t <= 0 {
		return c.from
	}
	f := c.bez.solve(float64(t) / float64(d))
	return [2]float64{c.from[0] + (c.to[0]-c.from[0])*f, c.from[1] + (c.to[1]-c.from[1])*f}
}

// epsilon is how close cc counts two offsets the same.
const epsilon = float64(float32(0.01))

// Retarget moves the curve's end to offset to, t after it started, from
// where it is then and at the speed it goes then, as cc's UpdateTarget
// does for a notch turned while it runs.
func (c *Curve) Retarget(t time.Duration, to [2]float64) {
	delayed := max(c.last-t, 0)
	t = max(t, c.last)
	if math.Abs(maxDim(sub(c.to, to))) < epsilon {
		c.to = to
		return
	}
	at := c.At(t)
	delta := sub(to, at)
	if math.Abs(maxDim(delta)) < epsilon {
		c.last, c.dur, c.to = t, t, to
		return
	}
	if c.dur-c.last == 0 {
		c.dur, c.to = max(c.segment(delta)-delayed, 0), to
		return
	}
	v := c.velocity(t)
	d := min(max(c.segment(delta)-delayed, 0), velocityBound(v, delta))
	if d.Seconds() < epsilon {
		c.to, c.dur = to, t
		return
	}
	slope := min(max(v*d.Seconds()/maxDim(delta), -1000), 1000)
	x1, x2, y2 := c.kind.points()
	c.bez = newBezier(x1, x1*slope, x2, y2)
	c.from, c.to, c.dur, c.last = at, to, t+d, t
}

// velocity is how fast the curve moves t after it started, px/s along
// the axis it moves most.
func (c *Curve) velocity(t time.Duration) float64 {
	d := c.dur - c.last
	slope := c.bez.slope(float64(t-c.last) / float64(d))
	return slope * maxDim(sub(c.to, c.from)) / d.Seconds()
}

// velocityBound is how long a curve at speed v takes to go delta more,
// with some slack for its easing out, as cc bounds a retargeted one.
func velocityBound(v float64, delta [2]float64) time.Duration {
	m := maxDim(delta)
	if math.Abs(m) < epsilon {
		return 0
	}
	if math.Abs(v) < epsilon {
		return math.MaxInt64
	}
	b := m / v * float64(float32(2.5))
	if b < 0 {
		return math.MaxInt64
	}
	return seconds(b)
}

// seconds is s seconds as base::Seconds keeps them, in whole µs.
func seconds(s float64) time.Duration { return time.Duration(s*1e6) * time.Microsecond }

// segment is how long cc animates a scroll by delta: for the keys, 9
// frames of 60 a second; for a script, the square root of its px, up to
// desktop Chrome's 1.5s; for a wheel, 12 up to 120 px, falling to 6 by
// 480.
func (c *Curve) segment(delta [2]float64) time.Duration {
	switch c.kind {
	case keys:
		return seconds(9.0 / 60)
	case script:
		return seconds(min(math.Sqrt(math.Abs(maxDim(delta))), 1.5*60) / 60)
	}
	const slope = (6.0 - 12.0) / (480.0 - 120.0)
	frames := min(max(12-120*slope+math.Abs(maxDim(delta))*slope, 6), 12)
	return seconds(frames / 60)
}

// maxDim is delta along the axis it is longer on, y if neither.
func maxDim(d [2]float64) float64 {
	if math.Abs(d[0]) > math.Abs(d[1]) {
		return float64(float32(d[0]))
	}
	return float64(float32(d[1]))
}

func sub(a, b [2]float64) [2]float64 { return [2]float64{a[0] - b[0], a[1] - b[1]} }

// bezier is a cubic Bézier easing from (0, 0) to (1, 1), solved as
// gfx::CubicBezier solves one.
type bezier struct {
	ax, bx, cx, ay, by, cy float64
	samples                [11]float64
}

func newBezier(x1, y1, x2, y2 float64) bezier {
	var b bezier
	b.cx = 3 * x1
	b.bx = 3*(x2-x1) - b.cx
	b.ax = 1 - b.cx - b.bx
	b.cy = 3 * y1
	b.by = 3*(y2-y1) - b.cy
	b.ay = 1 - b.cy - b.by
	for i := range b.samples {
		b.samples[i] = b.x(float64(i) / float64(len(b.samples)-1))
	}
	return b
}

func (b *bezier) x(t float64) float64  { return ((b.ax*t+b.bx)*t + b.cx) * t }
func (b *bezier) y(t float64) float64  { return ((b.ay*t+b.by)*t + b.cy) * t }
func (b *bezier) dx(t float64) float64 { return (3*b.ax*t+2*b.bx)*t + b.cx }
func (b *bezier) dy(t float64) float64 { return (3*b.ay*t+2*b.by)*t + b.cy }

const bezEpsilon = 1e-7

// solveX is the t at which the curve is at x, in [0, 1].
func (b *bezier) solveX(x float64) float64 {
	const step = 1.0 / 10
	var t0, t1 float64
	t2 := x
	for i := 1; i < len(b.samples); i++ {
		if x <= b.samples[i] {
			t1 = step * float64(i)
			t0 = t1 - step
			t2 = t0 + (t1-t0)*(x-b.samples[i-1])/(b.samples[i]-b.samples[i-1])
			break
		}
	}
	var x2 float64
	for range 4 {
		x2 = b.x(t2) - x
		if math.Abs(x2) < bezEpsilon {
			return t2
		}
		d2 := b.dx(t2)
		if math.Abs(d2) < bezEpsilon {
			break
		}
		t2 -= x2 / d2
	}
	if math.Abs(x2) < bezEpsilon {
		return t2
	}
	for t0 < t1 {
		x2 = b.x(t2)
		if math.Abs(x2-x) < bezEpsilon {
			return t2
		}
		if x > x2 {
			t0 = t2
		} else {
			t1 = t2
		}
		t2 = (t1 + t0) * .5
	}
	return t2
}

// solve is the curve's y at x in [0, 1].
func (b *bezier) solve(x float64) float64 { return b.y(b.solveX(x)) }

// slope is dy/dx at x.
func (b *bezier) slope(x float64) float64 {
	t := b.solveX(min(max(x, 0), 1))
	dx, dy := b.dx(t), b.dy(t)
	if dx == 0 && dy == 0 {
		return 0
	}
	return dy / dx
}
