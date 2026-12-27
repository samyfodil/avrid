package audio

import (
	"math"
	"time"
)

// AlgorithmParams are AudioRendererAlgorithmParameters: how much decoded
// audio the queue holds.
type AlgorithmParams struct {
	MaxCapacity                  time.Duration
	StartingCapacity             time.Duration
	StartingCapacityForEncrypted time.Duration
}

// DefaultAlgorithmParams are the sizes AudioRendererAlgorithm has on
// desktop.
var DefaultAlgorithmParams = AlgorithmParams{3 * time.Second, 200 * time.Millisecond, 500 * time.Millisecond}

type fillMode uint8

const (
	fillPassthrough fillMode = iota
	fillResampler
	fillWSOLA
)

const (
	olaWindowDuration   = 20 * time.Millisecond
	wsolaSearchInterval = 30 * time.Millisecond
	// excludeIntervalFrames is GetOptimalBlock's kExcludeIntervalLengthFrames.
	excludeIntervalFrames = 160
)

// RendererAlgorithm is media::AudioRendererAlgorithm: the queue of
// decoded audio a media element's audio renderer plays from, which it
// stretches for a playback rate by WSOLA when the pitch is kept and
// resamples when it is not. Audio is planar float32.
type RendererAlgorithm struct {
	params    AlgorithmParams
	channels  int
	rate      int
	queue     frameQueue
	hasHint   bool
	keepPitch bool

	threshold, minThreshold, capacity int
	initialCapacity, maxCapacity      int

	outputTime                float64
	searchCenterOffset        int
	searchIndex, targetIndex  int
	candidates                int
	olaWindowSize, olaHopSize int
	completeFrames            int
	eos                       bool
	resampler                 mediaResampler
	resampling                bool
	resamplerOnlyHasSilence   bool
	wsolaOutput               [][]float32
	olaWindow, transWindow    []float32
	optimal, search, target   [][]float32
	mask                      []bool
	ws                        wsolaSearch
	effectiveRate             float64
	lastMode                  fillMode
}

// NewRendererAlgorithm returns an algorithm with params' queue sizes.
func NewRendererAlgorithm(params AlgorithmParams) *RendererAlgorithm {
	return &RendererAlgorithm{params: params, keepPitch: true}
}

func timeToFrames(d time.Duration, rate int) int {
	return int(math.Round(float64(d.Microseconds()) / 1e6 * float64(rate)))
}

func framesToTime(frames int64, rate int) time.Duration {
	return time.Duration(frames*1000000/int64(rate)) * time.Microsecond
}

// Initialize is AudioRendererAlgorithm::Initialize for audio of channels
// channels at sampleRate, played framesPerBuffer frames at a time.
func (a *RendererAlgorithm) Initialize(channels, sampleRate, framesPerBuffer int, encrypted bool) {
	a.channels = channels
	a.rate = sampleRate
	a.minThreshold = framesPerBuffer * 2
	start := a.params.StartingCapacity
	if encrypted {
		start = a.params.StartingCapacityForEncrypted
	}
	a.initialCapacity = max(a.minThreshold, timeToFrames(start, sampleRate))
	a.capacity, a.threshold = a.initialCapacity, a.initialCapacity
	a.maxCapacity = max(a.initialCapacity, timeToFrames(a.params.MaxCapacity, sampleRate))
	a.candidates = timeToFrames(wsolaSearchInterval, sampleRate)
	a.olaWindowSize = timeToFrames(olaWindowDuration, sampleRate)
	a.olaWindowSize += a.olaWindowSize & 1
	a.olaHopSize = a.olaWindowSize / 2
	a.searchCenterOffset = a.candidates/2 + (a.olaWindowSize/2 - 1)
	a.queue.init(channels)
	if len(a.olaWindow) != a.olaWindowSize || len(a.wsolaOutput) != channels {
		a.olaWindow = nil
	}
	if len(a.mask) != channels {
		mask := make([]bool, channels)
		for i := range mask {
			mask[i] = true
		}
		a.SetChannelMask(mask)
	}
}

// SetChannelMask is SetChannelMask: WSOLA skips the channels that are
// false, which the renderer mixes away.
func (a *RendererAlgorithm) SetChannelMask(mask []bool) {
	a.mask = append(a.mask[:0], mask...)
	if a.olaWindow != nil {
		a.createSearchWrappers()
	}
}

// MarkEndOfStream is MarkEndOfStream.
func (a *RendererAlgorithm) MarkEndOfStream() { a.eos = true }

// SetPreservesPitch is SetPreservesPitch.
func (a *RendererAlgorithm) SetPreservesPitch(keep bool) { a.keepPitch = keep }

// EnqueueBuffer is EnqueueBuffer: it copies frames frames of planes, a
// decoded buffer whose first frame is at timestamp.
func (a *RendererAlgorithm) EnqueueBuffer(planes [][]float32, frames int, timestamp time.Duration) {
	a.queue.append(planes, frames, timestamp)
}

// FlushBuffers is FlushBuffers.
func (a *RendererAlgorithm) FlushBuffers() {
	a.queue.clear()
	a.resetWSOLA()
	a.resampling = false
	a.eos = false
	if !a.hasHint {
		a.capacity, a.threshold = a.initialCapacity, a.initialCapacity
	}
}

func (a *RendererAlgorithm) resetWSOLA() {
	a.outputTime = 0
	a.searchIndex = 0
	a.targetIndex = 0
	for _, c := range a.wsolaOutput {
		clear(c)
	}
	a.completeFrames = 0
}

// SetLatencyHint is SetLatencyHint; ok false clears the hint.
func (a *RendererAlgorithm) SetLatencyHint(hint time.Duration, ok bool) {
	a.hasHint = ok
	if !ok {
		a.capacity, a.threshold = a.initialCapacity, a.initialCapacity
		return
	}
	f := timeToFrames(hint, a.rate)
	switch {
	case f > a.maxCapacity:
		a.threshold = a.maxCapacity
	case f < a.minThreshold:
		a.threshold = a.minThreshold
	default:
		a.threshold = f
	}
	a.capacity = max(a.threshold, a.initialCapacity)
}

// IsQueueAdequateForPlayback is IsQueueAdequateForPlayback.
func (a *RendererAlgorithm) IsQueueAdequateForPlayback() bool { return a.queue.frames >= a.threshold }

// QueuePlaybackThreshold is QueuePlaybackThreshold.
func (a *RendererAlgorithm) QueuePlaybackThreshold() int { return a.threshold }

// IsQueueFull is IsQueueFull.
func (a *RendererAlgorithm) IsQueueFull() bool { return a.queue.frames >= a.capacity }

// QueueCapacity is QueueCapacity.
func (a *RendererAlgorithm) QueueCapacity() int { return a.capacity }

// IncreasePlaybackThreshold is IncreasePlaybackThreshold, which the
// renderer calls on an underflow: it doubles the queue up to its maximum.
func (a *RendererAlgorithm) IncreasePlaybackThreshold() {
	a.capacity = min(2*a.capacity, a.maxCapacity)
	a.threshold = a.capacity
}

// MemoryUsage is GetMemoryUsage.
func (a *RendererAlgorithm) MemoryUsage() int64 {
	return int64(a.BufferedFrames()) * int64(a.channels) * 4
}

// BufferedFrames is BufferedFrames: the queue's frames and the
// resampler's.
func (a *RendererAlgorithm) BufferedFrames() int {
	n := a.queue.frames
	if a.resampling {
		n += int(a.resampler.bufferedFrames())
	}
	return n
}

// DelayInFrames is DelayInFrames.
func (a *RendererAlgorithm) DelayInFrames(rate float64) float64 {
	if a.almostOne(rate) {
		return float64(a.queue.frames)
	}
	out := float32(float64(a.BufferedFrames()) / rate)
	unconverted := float32(float64(out) - a.outputTime)
	return float64(unconverted + float32(a.completeFrames))
}

// FrontTimestamp is FrontTimestamp: the time of the next frame queued.
func (a *RendererAlgorithm) FrontTimestamp() (time.Duration, bool) {
	return a.queue.frontTimestamp(a.rate)
}

// SampleRate is samples_per_second.
func (a *RendererAlgorithm) SampleRate() int { return a.rate }

// EffectivePlaybackRate is effective_playback_rate: the input frames the
// last FillBuffer used for each frame it wrote.
func (a *RendererAlgorithm) EffectivePlaybackRate() float64 { return a.effectiveRate }

func (a *RendererAlgorithm) almostOne(rate float64) bool {
	slower := int(math.Ceil(float64(a.olaWindowSize) * rate))
	faster := int(math.Ceil(float64(a.olaWindowSize) / rate))
	return a.olaWindowSize <= faster && slower >= a.olaWindowSize
}

// chooseBufferMode is ChooseBufferMode.
func (a *RendererAlgorithm) chooseBufferMode(rate float64) fillMode {
	switch {
	case !a.keepPitch:
		return fillResampler
	case a.almostOne(rate):
		return fillPassthrough
	}
	return fillWSOLA
}

// setFillBufferMode is SetFillBufferMode.
func (a *RendererAlgorithm) setFillBufferMode(mode fillMode) {
	if a.lastMode == mode {
		return
	}
	if a.lastMode == fillWSOLA {
		a.resetWSOLA()
		a.effectiveRate = 0
	}
	a.resampling = false
	a.lastMode = mode
}

// FillBuffer is FillBuffer: it writes up to frames frames played at rate
// to dest from offset on, and returns how many it wrote.
func (a *RendererAlgorithm) FillBuffer(dest [][]float32, offset, frames int, rate float64) int {
	if rate == 0 {
		return 0
	}
	mode := a.chooseBufferMode(rate)
	a.setFillBufferMode(mode)
	switch mode {
	case fillPassthrough:
		n := a.queue.read(min(a.queue.frames, frames), dest, offset)
		a.effectiveRate = 1
		return n
	case fillResampler:
		a.effectiveRate = rate
		return a.resampleAndFill(dest, offset, frames, rate)
	}
	return a.runWSOLAAndFill(dest, offset, frames, rate)
}

// onResamplerRead is OnResamplerRead.
func (a *RendererAlgorithm) onResamplerRead(dest [][]float32) {
	n := len(dest[0])
	read := a.queue.read(n, dest, 0)
	if read < n {
		for _, c := range dest {
			clear(c[read:])
		}
	}
	a.resamplerOnlyHasSilence = read == 0
}

// resampleAndFill is ResampleAndFill.
func (a *RendererAlgorithm) resampleAndFill(dest [][]float32, offset, frames int, rate float64) int {
	if !a.resampling {
		a.resampler.reset(a.channels, rate)
		a.resampling = true
	}
	if a.eos && a.resamplerOnlyHasSilence && a.queue.frames == 0 {
		return 0
	}
	if !a.eos && a.queue.frames < a.resampler.maxInputFramesRequested(frames) {
		return 0
	}
	a.resampler.setRatio(rate)
	a.resampler.resample(dest, offset, frames, a)
	return frames
}

// runWSOLAAndFill is RunWsolaAndFill.
func (a *RendererAlgorithm) runWSOLAAndFill(dest [][]float32, offset, frames int, rate float64) int {
	if a.olaWindow == nil {
		a.allocWSOLA()
	}
	initial := a.queue.frames
	rendered := 0
	for {
		rendered += a.writeCompletedFramesTo(frames-rendered, offset+rendered, dest)
		if rendered >= frames || !a.runOneWSOLAIteration(rate) {
			break
		}
	}
	if rendered > 0 {
		a.effectiveRate = float64(initial-a.queue.frames) / float64(rendered)
	} else {
		a.effectiveRate = rate
	}
	return rendered
}

func newPlanes(channels, frames int) [][]float32 {
	p := make([][]float32, channels)
	for c := range p {
		p[c] = make([]float32, frames)
	}
	return p
}

func (a *RendererAlgorithm) allocWSOLA() {
	a.olaWindow = make([]float32, a.olaWindowSize)
	periodicHanning(a.olaWindow)
	a.transWindow = make([]float32, 2*a.olaWindowSize)
	periodicHanning(a.transWindow)
	a.wsolaOutput = newPlanes(a.channels, a.olaWindowSize+a.olaHopSize)
	a.optimal = newPlanes(a.channels, a.olaWindowSize)
	a.search = newPlanes(a.channels, a.candidates+a.olaWindowSize-1)
	a.target = newPlanes(a.channels, a.olaWindowSize)
	a.createSearchWrappers()
}

// createSearchWrappers is CreateSearchWrappers: the search sees only the
// masked channels.
func (a *RendererAlgorithm) createSearchWrappers() {
	w := &a.ws
	w.target, w.search = w.target[:0], w.search[:0]
	for c := range a.channels {
		if a.mask[c] {
			w.target = append(w.target, a.target[c])
			w.search = append(w.search, a.search[c])
		}
	}
	n := len(w.target)
	w.block, w.cands = a.olaWindowSize, a.candidates
	w.energyTarget = make([]float32, n)
	w.dot = make([]float32, n)
	w.energyCands = make([]float32, n*a.candidates)
}

func (a *RendererAlgorithm) canPerformWSOLA() bool {
	searchSize := a.candidates + a.olaWindowSize - 1
	n := a.queue.frames
	return a.targetIndex+a.olaWindowSize <= n && a.searchIndex+searchSize <= n
}

// runOneWSOLAIteration is RunOneWsolaIteration.
func (a *RendererAlgorithm) runOneWSOLAIteration(rate float64) bool {
	if !a.canPerformWSOLA() {
		return false
	}
	a.getOptimalBlock()
	hop := a.olaHopSize
	for k := range a.channels {
		if !a.mask[k] {
			continue
		}
		opt := a.optimal[k]
		out := a.wsolaOutput[k][a.completeFrames:]
		for n := range hop {
			out[n] = float32(out[n]*a.olaWindow[hop+n]) + float32(opt[n]*a.olaWindow[n])
		}
		copy(out[hop:2*hop], opt[hop:2*hop])
	}
	a.completeFrames += hop
	a.updateOutputTime(rate, float64(hop))
	a.removeOldInputFrames(rate)
	return true
}

// updateOutputTime is UpdateOutputTime.
func (a *RendererAlgorithm) updateOutputTime(rate, change float64) {
	a.outputTime += change
	center := int(float64(a.outputTime*rate) + 0.5)
	a.searchIndex = center - a.searchCenterOffset
}

// removeOldInputFrames is RemoveOldInputFrames.
func (a *RendererAlgorithm) removeOldInputFrames(rate float64) {
	earliest := min(a.targetIndex, a.searchIndex)
	if earliest <= 0 {
		return
	}
	a.queue.seek(earliest)
	a.targetIndex -= earliest
	a.updateOutputTime(rate, -(float64(earliest) / rate))
}

// writeCompletedFramesTo is WriteCompletedFramesTo.
func (a *RendererAlgorithm) writeCompletedFramesTo(frames, offset int, dest [][]float32) int {
	n := min(a.completeFrames, frames)
	if n == 0 {
		return 0
	}
	for c, out := range a.wsolaOutput {
		copy(dest[c][offset:offset+n], out[:n])
	}
	for k, out := range a.wsolaOutput {
		if a.mask[k] {
			copy(out, out[n:])
		}
	}
	a.completeFrames -= n
	return n
}

func (a *RendererAlgorithm) targetIsWithinSearchRegion() bool {
	searchSize := a.candidates + a.olaWindowSize - 1
	return a.targetIndex >= a.searchIndex && a.targetIndex+a.olaWindowSize <= a.searchIndex+searchSize
}

// getOptimalBlock is GetOptimalBlock.
func (a *RendererAlgorithm) getOptimalBlock() {
	var opt int
	if a.targetIsWithinSearchRegion() {
		opt = a.targetIndex
		a.peekWithZeroPrepend(opt, a.optimal)
	} else {
		a.peekWithZeroPrepend(a.targetIndex, a.target)
		a.peekWithZeroPrepend(a.searchIndex, a.search)
		last := a.targetIndex - a.olaHopSize - a.searchIndex
		opt = a.ws.optimalIndex(last-excludeIntervalFrames/2, last+excludeIntervalFrames/2)
		opt += a.searchIndex
		a.peekWithZeroPrepend(opt, a.optimal)
		w := a.olaWindowSize
		for k := range a.channels {
			if !a.mask[k] {
				continue
			}
			o, t := a.optimal[k][:w], a.target[k][:w]
			for n := range w {
				o[n] = float32(o[n]*a.transWindow[n]) + float32(t[n]*a.transWindow[w+n])
			}
		}
	}
	a.targetIndex = opt + a.olaHopSize
}

// peekWithZeroPrepend is PeekAudioWithZeroPrepend: dest's frames from
// offset on, the frames before the queue's first zero.
func (a *RendererAlgorithm) peekWithZeroPrepend(offset int, dest [][]float32) {
	write := 0
	n := len(dest[0])
	if offset < 0 {
		z := min(-offset, n)
		offset = 0
		n -= z
		write = z
		for _, c := range dest {
			clear(c[:z])
		}
	}
	a.queue.peek(offset, n, dest, write)
}

// frameQueue is AudioBufferQueue over planar float32: each channel's
// frames contiguous from head, and the buffers they came in for their
// timestamps.
type frameQueue struct {
	buf      [][]float32
	head     int
	frames   int
	bufs     []queuedBuffer
	front    int
	frontOff int
}

type queuedBuffer struct {
	ts     time.Duration
	frames int
}

func (q *frameQueue) init(channels int) {
	if len(q.buf) != channels {
		q.buf = make([][]float32, channels)
	}
	q.clear()
}

func (q *frameQueue) clear() {
	q.head, q.frames = 0, 0
	q.bufs = q.bufs[:0]
	q.front, q.frontOff = 0, 0
}

func (q *frameQueue) append(planes [][]float32, frames int, ts time.Duration) {
	if frames <= 0 || len(q.buf) == 0 {
		return
	}
	if q.front > 0 && len(q.bufs) == cap(q.bufs) {
		q.bufs = q.bufs[:copy(q.bufs, q.bufs[q.front:])]
		q.front = 0
	}
	q.bufs = append(q.bufs, queuedBuffer{ts, frames})
	need := q.frames + frames
	if size := len(q.buf[0]); q.head+need > size {
		for c, b := range q.buf {
			if need > size {
				nb := make([]float32, max(2*size, need, 4096))
				copy(nb, b[q.head:q.head+q.frames])
				q.buf[c] = nb
			} else {
				copy(b, b[q.head:q.head+q.frames])
			}
		}
		q.head = 0
	}
	for c, b := range q.buf {
		copy(b[q.head+q.frames:q.head+need], planes[c][:frames])
	}
	q.frames = need
}

func (q *frameQueue) peek(offset, n int, dest [][]float32, write int) int {
	n = max(0, min(n, q.frames-offset))
	for c, b := range q.buf {
		copy(dest[c][write:write+n], b[q.head+offset:q.head+offset+n])
	}
	return n
}

func (q *frameQueue) read(n int, dest [][]float32, write int) int {
	n = q.peek(0, n, dest, write)
	q.seek(n)
	return n
}

func (q *frameQueue) seek(n int) {
	q.head += n
	q.frames -= n
	q.frontOff += n
	for q.front < len(q.bufs) && q.frontOff >= q.bufs[q.front].frames {
		q.frontOff -= q.bufs[q.front].frames
		q.front++
	}
	if q.front == len(q.bufs) {
		q.bufs = q.bufs[:0]
		q.front, q.frontOff = 0, 0
	}
	if q.frames == 0 {
		q.head = 0
	}
}

func (q *frameQueue) frontTimestamp(rate int) (time.Duration, bool) {
	if q.front == len(q.bufs) {
		return 0, false
	}
	b := q.bufs[q.front]
	return b.ts + framesToTime(int64(q.frontOff), rate), true
}
