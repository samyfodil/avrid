package audio

import (
	"math"
	"time"
)

// mediaClock is Chrome's AudioClock: where a media element's audio is
// played to, from the frames its renderer wrote at what rate and the
// output's delay, in µs as doubles.
type mediaClock struct {
	start       float64
	usPerFrame  float64
	front, back float64
	buffered    []clockRun
	total       int64
}

// clockRun is AudioClock::AudioData: frames written at one rate, 0 for
// silence.
type clockRun struct {
	frames int64
	rate   float64
}

func newMediaClock(start time.Duration, rate int) *mediaClock {
	s := float64(start.Microseconds())
	return &mediaClock{start: s, usPerFrame: 1e6 / float64(rate), front: s, back: s}
}

func (c *mediaClock) frontTime() time.Duration {
	return time.Duration(math.Round(c.front)) * time.Microsecond
}

func (c *mediaClock) backTime() time.Duration {
	return time.Duration(math.Round(c.back)) * time.Microsecond
}

// wrote is WroteAudio.
func (c *mediaClock) wrote(written, requested, delay int, rate float64) {
	if c.start == c.front && len(c.buffered) == 0 {
		c.push(int64(delay), 0)
	}
	c.pop(max(0, c.total-int64(delay)))
	c.push(int64(written), rate)
	c.push(int64(requested-written), 0)
	c.back += float64(written) * rate * c.usPerFrame
	c.front = max(c.front, c.back-c.bufferedMedia())
}

// compensate is CompensateForSuspendedWrites: what the output played
// while it was stopped, elapsed long, which a delay of delay frames
// follows.
func (c *mediaClock) compensate(elapsed time.Duration, delay int) {
	played := int64(math.Round(float64(elapsed.Microseconds()) / c.usPerFrame))
	if played < c.total || delay == 0 {
		return
	}
	c.wrote(0, 0, 0, 0)
	c.push(int64(delay), 0)
}

// untilPlayback is TimeUntilPlayback: how long before media time t is
// heard.
func (c *mediaClock) untilPlayback(t time.Duration) time.Duration {
	var frames int64
	ts, media := float64(t.Microseconds()), c.front
	for _, b := range c.buffered {
		if b.rate == 0 {
			frames += b.frames
			continue
		}
		delta := float64(b.frames) * b.rate * c.usPerFrame
		if ts <= media+delta {
			frames += int64(float64(b.frames) * (ts - media) / delta)
			break
		}
		media += delta
		frames += b.frames
	}
	return time.Duration(math.Round(float64(frames)*c.usPerFrame)) * time.Microsecond
}

func (c *mediaClock) push(frames int64, rate float64) {
	if frames == 0 {
		return
	}
	c.total += frames
	if n := len(c.buffered); n > 0 && c.buffered[n-1].rate == rate {
		c.buffered[n-1].frames += frames
		return
	}
	c.buffered = append(c.buffered, clockRun{frames, rate})
}

func (c *mediaClock) pop(frames int64) {
	c.total -= frames
	for frames > 0 && len(c.buffered) > 0 {
		n := min(c.buffered[0].frames, frames)
		c.buffered[0].frames -= n
		if c.buffered[0].frames == 0 {
			c.buffered = c.buffered[:copy(c.buffered, c.buffered[1:])]
		}
		frames -= n
	}
	if len(c.buffered) == 0 {
		c.total = 0
	}
}

func (c *mediaClock) bufferedMedia() float64 {
	var frames float64
	for _, b := range c.buffered {
		frames += float64(b.frames) * b.rate
	}
	return frames * c.usPerFrame
}
