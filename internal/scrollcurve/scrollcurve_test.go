package scrollcurve

import (
	"math"
	"testing"
	"time"
)

// TestDuration checks how long a notch's scroll takes, by how far it
// goes, as cc's kInverseDelta has it.
func TestDuration(t *testing.T) {
	for d, want := range map[float64]time.Duration{
		53:  200 * time.Millisecond,
		120: 200 * time.Millisecond,
		300: 150 * time.Millisecond,
		480: 100 * time.Millisecond,
		900: 100 * time.Millisecond,
	} {
		c := New([2]float64{0, 0}, [2]float64{0, d})
		if got := c.Duration(); got != want {
			t.Errorf("%v px: %v, want %v", d, got, want)
		}
	}
}

// TestKeysDuration checks a scroll the keys ask for takes 150ms however
// far it goes, as cc's kConstant has it.
func TestKeysDuration(t *testing.T) {
	for _, d := range []float64{40, 262, 2900} {
		c := NewKeys([2]float64{0, 0}, [2]float64{0, d})
		if got := c.Duration(); got != 150*time.Millisecond {
			t.Errorf("%v px: %v, want 150ms", d, got)
		}
	}
}

// TestScriptDuration checks a script's smooth scroll takes the square
// root of its px in frames, as cc's kDeltaBased has it, up to 1.5s.
func TestScriptDuration(t *testing.T) {
	for _, c := range []struct {
		d    float64
		want time.Duration
	}{{100, 166666 * time.Microsecond}, {3600, time.Second}, {90000, 1500 * time.Millisecond}} {
		cv := NewScript([2]float64{0, 0}, [2]float64{0, c.d})
		if got := cv.Duration(); got != c.want {
			t.Errorf("%v px: %v, want %v", c.d, got, c.want)
		}
	}
}

// TestEaseInOut checks the curve eases in and out about its middle.
func TestEaseInOut(t *testing.T) {
	c := New([2]float64{0, 200}, [2]float64{0, 80})
	if got := c.At(100 * time.Millisecond)[1]; math.Abs(got-140) > 1e-6 {
		t.Errorf("halfway at %v, want 140", got)
	}
	a, b := 200-c.At(20 * time.Millisecond)[1], c.At(180 * time.Millisecond)[1]-80
	if math.Abs(a-b) > 1e-6 || a <= 0 || a > 5 {
		t.Errorf("%v in after 20ms, %v out 20ms before the end", a, b)
	}
	if got := c.At(time.Second); got != [2]float64{0, 80} {
		t.Errorf("ends at %v", got)
	}
}

// TestRetargetKeepsSpeed checks a notch turned while the curve runs
// carries on from where it is at the speed it goes, to the new target.
func TestRetargetKeepsSpeed(t *testing.T) {
	c := New([2]float64{0, 0}, [2]float64{0, 120})
	at := 60 * time.Millisecond
	const h = 10 * time.Microsecond
	before := c.At(at)[1]
	v0 := (before - c.At(at - h)[1]) / h.Seconds()
	c.Retarget(at, [2]float64{0, 240})
	if got := c.At(at)[1]; math.Abs(got-before) > 1e-9 {
		t.Errorf("jumped from %v to %v", before, got)
	}
	v1 := (c.At(at + h)[1] - c.At(at)[1]) / h.Seconds()
	if math.Abs(v1-v0)/v0 > 0.01 {
		t.Errorf("speed %v px/s before, %v after", v0, v1)
	}
	if c.Target() != [2]float64{0, 240} || c.At(c.Duration())[1] != 240 {
		t.Errorf("ends at %v by %v", c.At(c.Duration()), c.Duration())
	}
	if c.Duration() <= at || c.Duration() > at+200*time.Millisecond {
		t.Errorf("ends %v after it started", c.Duration())
	}
}
