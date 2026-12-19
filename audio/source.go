package audio

import (
	"math"
	"strconv"
)

type playState uint8

const (
	stateUnscheduled playState = iota
	stateScheduled
	statePlaying
	stateFinished
)

// unknownTime is kUnknownTime: no stop time yet.
const unknownTime = -1.0

// extraStopFrames is kExtraStopFrames: how long past its stop time a
// source nothing pulls is finished.
const extraStopFrames = 256

// schedule is AudioScheduledSourceHandler's state.
type schedule struct {
	state      playState
	start, end float64
}

type scheduled interface{ sched() *schedule }

type stoppable interface{ handleStoppable(n *Node) }

func (s *schedule) sched() *schedule { return s }

func (s *schedule) playingOrScheduled() bool {
	return s.state == stateScheduled || s.state == statePlaying
}

// timeToFrame is audio_utilities::TimeToSampleFrame, rounding up.
func timeToFrame(t, rate float64) int {
	return int(math.Ceil(oversampledFrame(t, rate)))
}

// nearestFrame is TimeToSampleFrame rounding to the nearest frame.
func nearestFrame(t, rate float64) int {
	return int(math.Round(oversampledFrame(t, rate)))
}

func oversampledFrame(t, rate float64) float64 {
	return math.Round(t*rate*1024) / 1024
}

// Start is AudioScheduledSourceNode.start.
func (n *Node) Start(when float64) error {
	s := n.impl.(scheduled).sched()
	if s.state != stateUnscheduled {
		return &Error{"InvalidStateError", "cannot call start more than once."}
	}
	if when < 0 {
		return &Error{"RangeError", minBound("start time", when, 0)}
	}
	s.start = max(when, n.ctx.CurrentTime())
	s.state = stateScheduled
	n.ctx.sources = append(n.ctx.sources, n)
	return nil
}

// Stop is AudioScheduledSourceNode.stop.
func (n *Node) Stop(when float64) error {
	s := n.impl.(scheduled).sched()
	if s.state == stateUnscheduled {
		return &Error{"InvalidStateError", "cannot call stop without calling start first."}
	}
	if when < 0 {
		return &Error{"RangeError", minBound("stop time", when, 0)}
	}
	s.end = when
	return nil
}

// minBound is ExceptionMessages::IndexExceedsMinimumBound.
func minBound(name string, given, bound float64) string {
	eq := ""
	if given == bound {
		eq = "or equal to "
	}
	return "The " + name + " provided (" + FormatNumber(given) + ") is less than " + eq + "the minimum bound (" + FormatNumber(bound) + ")."
}

// FormatNumber is ExceptionMessages::FormatNumber.
func FormatNumber(x float64) string {
	if x > 1e20 || x < -1e20 {
		return strconv.FormatFloat(x, 'e', 6, 64)
	}
	return NumberString(x, 6)
}

func (n *Node) finish(s *schedule) {
	if s.state == stateFinished {
		return
	}
	s.state = stateFinished
	n.ctx.ended = append(n.ctx.ended, n)
}

// handleStoppable is HandleStoppableSourceNode, as oscillators and
// constant sources have it.
func (s *schedule) handleStoppable(n *Node) {
	if s.end != unknownTime && s.playingOrScheduled() && n.ctx.CurrentTime() >= s.end+extraStopFrames/float64(n.ctx.rate) {
		n.finish(s)
	}
}

// update is UpdateSchedulingInfo: where in this quantum the source plays,
// with the frames outside it zeroed.
func (s *schedule) update(n *Node, frames int, out *bus) (offset, nonSilent int, startOffset float64) {
	rate := float64(n.ctx.rate)
	qStart := n.ctx.frame
	qEnd := qStart + frames
	startFrame := timeToFrame(s.start, rate)
	endFrame := 0
	if s.end != unknownTime {
		endFrame = timeToFrame(s.end, rate)
		if endFrame <= qStart {
			n.finish(s)
		}
	}
	if s.state == stateUnscheduled || s.state == stateFinished || startFrame >= qEnd {
		out.zero()
		return 0, 0, 0
	}
	if s.state == stateScheduled {
		s.state = statePlaying
		startOffset = float64(s.start*rate) - float64(startFrame)
	}
	if startFrame > qStart {
		offset = startFrame - qStart
	}
	offset = min(offset, frames)
	nonSilent = frames - offset
	if nonSilent == 0 {
		out.zero()
		return offset, 0, startOffset
	}
	for _, c := range out.ch {
		clear(c.mutable()[:offset])
	}
	if s.end != unknownTime && endFrame >= qStart && endFrame < qEnd {
		zs := endFrame - qStart
		nz := frames - zs
		if nz > nonSilent {
			nonSilent = 0
		} else {
			nonSilent -= nz
		}
		for _, c := range out.ch {
			clear(c.mutable()[zs:])
		}
		n.finish(s)
	}
	return offset, nonSilent, startOffset
}

// outsideRange is ExceptionMessages::IndexOutsideRange.
func outsideRange(name string, given, lo float64, loIncl bool, hi float64, hiIncl bool) string {
	l, r := "(", ")."
	if loIncl {
		l = "["
	}
	if hiIncl {
		r = "]."
	}
	return "The " + name + " provided (" + FormatNumber(given) + ") is outside the range " + l + FormatNumber(lo) + ", " + FormatNumber(hi) + r
}

// maxBound is ExceptionMessages::IndexExceedsMaximumBound.
func maxBound(name string, given, bound float64) string {
	eq := ""
	if given == bound {
		eq = "or equal to "
	}
	return "The " + name + " provided (" + FormatNumber(given) + ") is greater than " + eq + "the maximum bound (" + FormatNumber(bound) + ")."
}
