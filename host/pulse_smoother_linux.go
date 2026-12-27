package host

import "time"

var paEpoch = time.Now()

// paRTNow is pa_rtclock_now, monotonic microseconds; it starts far from 0,
// which the smoother takes for a time it has not set.
func paRTNow() uint64 { return uint64(time.Since(paEpoch)/time.Microsecond) + 1<<32 }

// paSmoother is libpulse's time smoother (pulsecore/time-smoother_2.c,
// which Chrome's libpulse is built with): it turns the server's sample
// counts into a sound card clock it interpolates between timing updates.
// The USB fix-up it has is never enabled for a stream, so it is left out.
type paSmoother struct {
	window          uint64
	rate, frameSize uint64

	init, paused bool

	startPos          float64
	startTime         uint64
	timeFactor        float64
	fixupTime         uint64
	resumeTime        uint64
	pauseTime         uint64
	smootherStartTime uint64
	lastTime          uint64

	timeVariance       float64
	timeFactorVariance float64
	kalmanVariance     float64
	driftFilter        float64
	driftFilter1       float64
}

func (s *paSmoother) reset(ts uint64) {
	*s = paSmoother{
		window: s.window, rate: s.rate, frameSize: s.frameSize,
		driftFilter: 1, driftFilter1: 1, timeFactor: 1, init: true,
		timeFactorVariance: 10000, kalmanVariance: 10000000, timeVariance: 100000,
		pauseTime: ts, resumeTime: ts,
		paused: s.rate == 0 || s.frameSize == 0,
	}
}

// setSampleSpec is pa_smoother_2_set_sample_spec.
func (s *paSmoother) setSampleSpec(ts uint64, frameSize, rate int) {
	if uint64(frameSize) != s.frameSize || uint64(rate) != s.rate {
		s.frameSize, s.rate = uint64(frameSize), uint64(rate)
		s.reset(ts)
	}
}

// put is pa_smoother_2_put: byteCount bytes have played at ts.
func (s *paSmoother) put(ts uint64, byteCount int64) {
	if s.paused {
		return
	}
	if s.init {
		s.resumeTime = ts
		if byteCount <= 0 {
			return
		}
		s.startPos = float64(byteCount)
		s.lastTime, s.startTime, s.smootherStartTime = ts, ts, ts
		s.init = false
		return
	}
	iteration := float64(ts) - float64(s.lastTime)
	if iteration <= 0 || ts < s.smootherStartTime+100*1000 {
		return
	}
	system := float64(ts - s.startTime)
	card := (float64(byteCount) - s.startPos) / float64(s.frameSize) / float64(s.rate) * 1e6
	filtered := card
	expected := system * s.timeFactor
	s.timeVariance = 0.9*s.timeVariance + 0.1*(card-expected)*(card-expected)
	if s.timeFactorVariance < 100 {
		filtered = (card*s.kalmanVariance + expected*s.timeVariance) / (s.kalmanVariance + s.timeVariance)
		s.kalmanVariance = s.kalmanVariance*s.timeVariance/(s.kalmanVariance+s.timeVariance) + s.timeVariance/4 + 500
	}
	temp := float64(s.window) / 6.2831853
	fc := iteration / (iteration + temp/8)
	fc1 := iteration / (iteration + temp)
	previous := s.timeFactor
	drift := (s.driftFilter1 + 1) * (1.5 - filtered/system)
	s.driftFilter = (1-fc)*s.driftFilter + fc*drift
	s.driftFilter1 = (1-fc)*s.driftFilter1 + fc*s.driftFilter
	s.timeFactor = (1-fc1)*s.timeFactor + fc1*(s.driftFilter1+3)/(s.driftFilter1+1)/2
	d := (s.timeFactor - previous) / iteration * 10000000000000
	s.timeFactorVariance = (1-fc1)*s.timeFactorVariance + fc1*d*d
	if ts > s.smootherStartTime+s.window {
		s.startPos += (float64(byteCount) - s.startPos) / float64(ts-s.startTime) * iteration
		s.startTime += uint64(iteration)
	}
	s.lastTime = ts
}

// get is pa_smoother_2_get: the sound card's time at ts, in microseconds.
// Its differences are signed where C's wrap.
func (s *paSmoother) get(ts uint64) uint64 {
	if s.frameSize == 0 || s.rate == 0 {
		return 0
	}
	if s.startTime == 0 {
		if ts >= s.resumeTime {
			return ts - s.resumeTime
		}
		return 0
	}
	t := float64(uint64(s.startPos / float64(s.frameSize) / float64(s.rate) * 1e6))
	paused := float64(int64(s.pauseTime-s.startTime-s.fixupTime)) * s.timeFactor
	switch {
	case s.paused:
		t += paused
	case s.init:
		t += paused + float64(int64(ts-s.resumeTime))*s.timeFactor
	default:
		t += float64(int64(ts-s.startTime)) * s.timeFactor
	}
	if t <= 0 {
		return 0
	}
	return uint64(t)
}

// pause is pa_smoother_2_pause.
func (s *paSmoother) pause(ts uint64) {
	if s.paused {
		return
	}
	if s.init {
		s.fixupTime += s.resumeTime - s.pauseTime
	} else {
		s.fixupTime = 0
	}
	s.smootherStartTime = 0
	s.resumeTime, s.pauseTime = ts, ts
	s.timeFactorVariance, s.kalmanVariance, s.timeVariance = 10000, 10000000, 100000
	s.init, s.paused = true, true
}

// resume is pa_smoother_2_resume.
func (s *paSmoother) resume(ts uint64) {
	if !s.paused || s.frameSize == 0 || s.rate == 0 {
		return
	}
	s.resumeTime = ts
	s.paused = false
}
