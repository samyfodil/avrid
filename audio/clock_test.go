package audio

import (
	"testing"
	"time"
)

// The expectations are those of Chrome 143's audio_clock_unittest.cc, at
// 10 frames a second.
func TestMediaClock(t *testing.T) {
	ms := func(d time.Duration) int64 { return d.Milliseconds() }
	c := newMediaClock(0, 10)
	for i, w := range []struct {
		rate        float64
		front, back int64
	}{
		{1, 0, 1000}, {1, 0, 2000}, {1, 0, 3000}, {1, 1000, 4000}, {1, 2000, 5000},
		{0.5, 3000, 5500}, {0.5, 4000, 6000}, {0.5, 5000, 6500}, {0.5, 5500, 7000},
		{2, 6000, 9000}, {2, 6500, 11000},
	} {
		c.wrote(10, 10, 20, w.rate)
		if f, b := ms(c.frontTime()), ms(c.backTime()); f != w.front || b != w.back {
			t.Errorf("playback %d: front %d back %d, want %d %d", i, f, b, w.front, w.back)
		}
	}

	c = newMediaClock(0, 10)
	c.wrote(10, 10, 60, 1)
	c.wrote(0, 10, 60, 1)
	c.wrote(10, 10, 60, 0.5)
	c.wrote(0, 10, 60, 0.5)
	c.wrote(10, 10, 60, 2)
	if f, b := ms(c.frontTime()), ms(c.backTime()); f != 0 || b != 3500 {
		t.Errorf("front %d back %d, want 0 3500", f, b)
	}
	for _, w := range [][2]int64{{0, 2000}, {500, 2500}, {1000, 3000}, {1250, 4500}, {1500, 5000}, {2500, 6500}, {3500, 7000}} {
		if got := ms(c.untilPlayback(time.Duration(w[0]) * time.Millisecond)); got != w[1] {
			t.Errorf("until %d: %d, want %d", w[0], got, w[1])
		}
	}

	c = newMediaClock(0, 10)
	c.wrote(10, 10, 60, 1)
	if got := ms(c.untilPlayback(0)); got != 6000 {
		t.Errorf("until 0: %d, want 6000", got)
	}
	for i := int64(1000); i <= 6000; i += 1000 {
		c.compensate(time.Duration(i)*time.Millisecond, 2)
		if got := ms(c.untilPlayback(0)); got != 6000-(i-1000) {
			t.Errorf("compensated %d: %d, want %d", i, got, 6000-(i-1000))
		}
		c.wrote(0, 10, 60, 1)
	}
	c.compensate(7000*time.Millisecond, 2)
	if got := ms(c.untilPlayback(time.Second)); got != 200 {
		t.Errorf("compensated: %d, want 200", got)
	}
}
