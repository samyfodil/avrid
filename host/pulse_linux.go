package host

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/samyfodil/avrid/audio"
)

// AudioManagerPulse's constants (audio_manager_pulse.cc), and the rates and
// biggest buffer AudioParameters::IsValid takes (media::limits).
const (
	pulseMinRate                 = 3000
	pulseMaxRate                 = 768000
	pulseMinimumOutputBufferSize = 512
	pulseDefaultSampleRate       = 48000
	pulseDefaultChannelCount     = 2
)

const (
	paAutoTimingStart = 10 * time.Millisecond
	paAutoTimingEnd   = 1500 * time.Millisecond
	paSmootherHistory = 5000 * 1000
)

// paChannelMaps is pulse::ChannelLayoutToPAChannelMap of the layout
// ChannelLayoutConfig::Guess gives a channel count, for the counts it has a
// layout of that many channels for: mono, stereo, surround, quad, 5.0, 5.1,
// 6.1 and 7.1, in PulseAudio's positions.
var paChannelMaps = [...][]uint8{
	1: {0},
	2: {1, 2},
	3: {1, 2, 3},
	4: {1, 2, 5, 6},
	5: {1, 2, 3, 10, 11},
	6: {1, 2, 3, 7, 10, 11},
	7: {1, 2, 3, 7, 4, 10, 11},
	8: {1, 2, 3, 7, 5, 6, 10, 11},
}

// pulseDevice is Chrome's AudioManagerPulse: the default output of the
// PulseAudio server libpulse would connect to.
type pulseDevice struct{}

var errPulseNoOutput = errors.New("pulse: no output device")

// Preferred is what AudioSystemHelper::ComputeOutputParameters gives for
// the default device on Pulse: nothing where HasAudioOutputDevices finds no
// sink, else AudioManagerPulse::GetPreferredOutputStreamParameters with no
// input parameters: the server's default sample spec, as
// UpdateNativeAudioHardwareInfo reads it, in 512-frame buffers. It sets no
// hardware capabilities.
func (pulseDevice) Preferred() (audio.Params, error) {
	c, err := paConnect()
	if err != nil {
		return audio.Params{}, err
	}
	defer c.close()
	sinks := false
	err = c.do(paCmdGetSinkInfoList, nil, func(cmd uint32, r *paTagReader) error {
		sinks = cmd == paCmdReply && len(r.b) > 0
		return nil
	})
	if err != nil {
		return audio.Params{}, err
	}
	if !sinks {
		return audio.Params{}, errPulseNoOutput
	}
	p := audio.Params{Rate: pulseDefaultSampleRate, Channels: pulseDefaultChannelCount, Frames: pulseMinimumOutputBufferSize}
	err = c.do(paCmdGetServerInfo, nil, func(cmd uint32, r *paTagReader) error {
		if cmd != paCmdReply {
			return nil
		}
		for range 4 {
			r.str()
		}
		_, channels, rate := r.sampleSpec()
		r.str()
		r.str()
		r.u32()
		if c.version >= 15 {
			r.channelMap()
		}
		if !r.eof() {
			return errPulseProtocol
		}
		if rate != 0 {
			p.Rate = int(rate)
		}
		if channels != 0 {
			p.Channels = int(channels)
		}
		return nil
	})
	return p, err
}

// Open makes a playback stream as pulse::CreateOutputStream does, on a
// connection of its own: float32 samples at p's rate, Chrome's buffer
// attributes and flags, corked until started.
func (pulseDevice) Open(p audio.Params, r audio.Renderer) (audio.Stream, error) {
	if p.Rate < pulseMinRate || p.Rate > pulseMaxRate || p.Frames <= 0 || p.Frames > pulseMaxRate {
		return nil, fmt.Errorf("pulse: cannot play %d frames at %d Hz", p.Frames, p.Rate)
	}
	if p.Channels <= 0 || p.Channels >= len(paChannelMaps) {
		return nil, fmt.Errorf("pulse: cannot play %d channels", p.Channels)
	}
	c, err := paConnect()
	if err != nil {
		return nil, err
	}
	s := newPaStream(c, p, r)
	go s.timerLoop()
	c.mu.Lock()
	c.stream = s
	call := c.startCall(paCmdCreatePlaybackStream, s.createRequest, s.created)
	c.mu.Unlock()
	if err := c.wait(call); err != nil {
		c.close()
		return nil, err
	}
	return s, nil
}

type paCorrection struct {
	valid, corrupt bool
	tag            uint32
	value          int64
}

// paStream is a PulseAudioOutputStream over a pa_stream made with
// PA_STREAM_INTERPOLATE_TIMING, AUTO_TIMING_UPDATE, NOT_MONOTONIC,
// ADJUST_LATENCY and START_CORKED; c.mu guards it.
type paStream struct {
	c *paConn
	r audio.Renderer
	p audio.Params

	cmap      []uint8
	rate      int
	frameSize int
	bufBytes  int
	chunk     int
	out       []float32
	zeros     []float32
	wire      []byte

	// A stream faster than PA_RATE_MAX plays at it, resampled here.
	resampled []float32
	prev      []float32
	phase     uint64

	channel   uint32
	sinkInput uint32
	ready     bool
	started   bool
	closed    bool
	corked    bool
	suspended bool
	prebuf    uint32
	requested int64

	failErr       error
	reportPending bool
	failReported  bool

	timingValid        bool
	readCorrupt        bool
	writeCorrupt       bool
	sinkUsec           uint64
	transportUsec      uint64
	writeIndex         int64
	readIndex          int64
	corr               [paMaxCorrections]paCorrection
	curCorr            int
	readNotBefore      uint32
	writeNotBefore     uint32
	autoRequested      bool
	autoInterval       time.Duration
	timerOn            bool
	timer              *time.Timer
	smoother           paSmoother
	opMu               sync.Mutex
	maxlength, tlength uint32
	minreq             uint32
}

func newPaStream(c *paConn, p audio.Params, r audio.Renderer) *paStream {
	s := &paStream{c: c, r: r, p: p, cmap: paChannelMaps[p.Channels], rate: p.Rate, frameSize: 4 * p.Channels, corked: true}
	s.out = make([]float32, p.Frames*p.Channels)
	frames, most := p.Frames, p.Frames
	if p.Rate > paRateMax {
		s.rate = paRateMax
		frames = max(1, p.Frames*paRateMax/p.Rate)
		most = frames + 1
		s.resampled = make([]float32, most*p.Channels)
		s.prev = make([]float32, p.Channels)
	}
	s.bufBytes = frames * s.frameSize
	s.zeros = make([]float32, frames*p.Channels)
	// pa_stream_begin_write gives at most a mempool block, frame aligned, so
	// a bigger buffer goes as several writes.
	s.chunk = paMempoolBlockMax / s.frameSize * s.frameSize
	n := (most*s.frameSize + s.chunk - 1) / s.chunk
	s.wire = make([]byte, most*s.frameSize+n*paDescriptorSize)
	s.smoother.window = paSmootherHistory
	s.smoother.reset(paRTNow())
	s.timer = time.NewTimer(time.Hour)
	s.timer.Stop()
	return s
}

// createRequest is CREATE_PLAYBACK_STREAM as libpulse's create_stream sends
// it for Chrome's pa_stream_connect_playback: tlength three buffers, minreq
// half of one, the rest the server's choice, unless $PULSE_LATENCY_MSEC
// overrides them as patch_buffer_attr does.
func (s *paStream) createRequest(w *paTagWriter) {
	v := s.c.version
	maxlength, tlength, prebuf, minreq := uint32(paInvalidIndex), uint32(3*s.bufBytes), uint32(paInvalidIndex), uint32(s.bufBytes/2)
	if ms, err := strconv.ParseUint(os.Getenv("PULSE_LATENCY_MSEC"), 10, 32); err == nil && ms > 0 {
		tlength = uint32(ms * 1000 * uint64(s.rate) / 1e6 * uint64(s.frameSize))
		minreq = paInvalidIndex
	}
	w.sampleSpec(paSampleFloat32LE, uint8(s.p.Channels), uint32(s.rate))
	w.channelMap(s.cmap)
	w.u32(paInvalidIndex)
	if sink := os.Getenv("PULSE_SINK"); sink != "" {
		w.str(sink)
	} else {
		w.null()
	}
	w.u32(maxlength)
	w.boolean(true)
	w.u32(tlength)
	w.u32(prebuf)
	w.u32(minreq)
	w.u32(0)
	w.cvolume(s.p.Channels, paVolumeNorm)
	for range 7 {
		w.boolean(false)
	}
	w.boolean(false)
	w.boolean(true)
	w.proplist("media.name", "Playback", "application.icon_name", "avrid")
	if v >= 14 {
		w.boolean(false)
		w.boolean(false)
	}
	if v >= 15 {
		w.boolean(false)
		w.boolean(false)
		w.boolean(false)
	}
	if v >= 17 {
		w.boolean(false)
	}
	if v >= 18 {
		w.boolean(false)
	}
	if v >= 21 {
		w.u8(0)
	}
}

// created is pa_create_stream_callback, then create_stream_complete.
func (s *paStream) created(cmd uint32, r *paTagReader) error {
	if cmd != paCmdReply {
		return paReplyError(r)
	}
	s.channel = r.u32()
	s.sinkInput = r.u32()
	missing := r.u32()
	s.maxlength, s.tlength, s.prebuf, s.minreq = r.u32(), r.u32(), r.u32(), r.u32()
	format, channels, rate := r.sampleSpec()
	m := r.channelMap()
	r.u32()
	sink := r.str()
	s.suspended = r.boolean()
	r.usec()
	if s.c.version >= 21 {
		r.formatInfo()
	}
	if !r.eof() || s.channel == paInvalidIndex || s.sinkInput == paInvalidIndex || sink == nil ||
		format != paSampleFloat32LE || int(channels) != s.p.Channels || int(rate) != s.rate || !bytes.Equal(m, s.cmap) {
		return errPulseProtocol
	}
	s.requested = int64(missing)
	s.smoother.setSampleSpec(paRTNow(), s.frameSize, s.rate)
	s.ready = true
	if s.requested > 0 {
		s.fulfill()
	}
	s.autoInterval = paAutoTimingStart
	s.timerOn = true
	s.timer.Reset(s.autoInterval)
	s.requestTiming(true)
	s.checkSmoother(true, false, false)
	return s.c.err
}

func (s *paStream) Start() error {
	s.opMu.Lock()
	err := s.start()
	s.opMu.Unlock()
	s.reportFailure()
	return err
}

// start is PulseAudioOutputStream::Start: uncork, and render from then on.
func (s *paStream) start() error {
	c := s.c
	c.mu.Lock()
	if err := s.unusable(); err != nil || s.started {
		c.mu.Unlock()
		return err
	}
	s.started = true
	call := s.cork(false)
	c.mu.Unlock()
	return s.settle(call)
}

func (s *paStream) Stop() error {
	s.opMu.Lock()
	err := s.stop()
	s.opMu.Unlock()
	s.reportFailure()
	return err
}

// stop is PulseAudioOutputStream::Stop: stop rendering, so requests are
// filled with silence, then flush and cork.
func (s *paStream) stop() error {
	c := s.c
	c.mu.Lock()
	if !s.started || s.closed {
		c.mu.Unlock()
		return nil
	}
	s.started = false
	if err := s.unusable(); err != nil {
		c.mu.Unlock()
		return err
	}
	call := s.flush()
	c.mu.Unlock()
	if err := s.settle(call); err != nil {
		return err
	}
	c.mu.Lock()
	call = s.cork(true)
	c.mu.Unlock()
	return s.settle(call)
}

// Close is PulseAudioOutputStream::Reset: flush, delete the stream and
// disconnect, without waiting for the server to delete it.
func (s *paStream) Close() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	c := s.c
	c.mu.Lock()
	if s.closed {
		c.mu.Unlock()
		return nil
	}
	s.started = false
	s.closed = true
	var call *paCall
	if s.ready {
		call = s.flush()
	}
	c.mu.Unlock()
	if call != nil {
		c.wait(call)
	}
	c.mu.Lock()
	if s.ready {
		c.begin(paCmdDeletePlaybackStream)
		c.w.u32(s.channel)
		c.send()
	}
	c.mu.Unlock()
	c.close()
	return nil
}

// unusable is the error Start and Stop give a stream that failed or was
// closed; a failure is reported to the renderer, as Chrome's OnError is.
func (s *paStream) unusable() error {
	if s.closed {
		return errors.New("pulse: stream closed")
	}
	if s.failErr != nil {
		s.reportPending = true
	}
	return s.failErr
}

// settle waits for call as WaitForOperationCompletion does: only the stream
// or its connection failing is an error, not the server refusing the call.
func (s *paStream) settle(call *paCall) error {
	s.c.wait(call)
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.unusable()
}

func paAck(cmd uint32, r *paTagReader) error {
	if cmd != paCmdReply {
		return paReplyError(r)
	}
	if !r.eof() {
		return errPulseProtocol
	}
	return nil
}

// cork is pa_stream_cork.
func (s *paStream) cork(b bool) *paCall {
	s.requestTiming(true)
	s.corked = b
	call := s.c.startCall(paCmdCorkPlaybackStream, func(w *paTagWriter) {
		w.u32(s.channel)
		w.boolean(b)
	}, paAck)
	s.checkSmoother(false, false, false)
	s.requestTiming(true)
	return call
}

// flush is pa_stream_flush, which moves the server's write index.
func (s *paStream) flush() *paCall {
	s.requestTiming(true)
	call := s.c.startCall(paCmdFlushPlaybackStream, func(w *paTagWriter) { w.u32(s.channel) }, paAck)
	if s.corr[s.curCorr].valid {
		s.corr[s.curCorr].corrupt = true
	}
	if s.prebuf > 0 {
		s.checkSmoother(false, false, true)
	}
	if s.ready {
		s.writeNotBefore = s.c.ctag
		if s.timingValid {
			s.writeCorrupt = true
		}
		s.requestTiming(true)
	}
	return call
}

// died marks the stream failed, as PA_STREAM_FAILED; a stream that is
// rendering reports it, as PulseAudioOutputStream::StreamNotifyCallback does.
func (s *paStream) died(err error) {
	if s.failErr != nil {
		return
	}
	s.failErr = err
	s.ready = false
	s.timerOn = false
	s.timer.Stop()
	if s.started {
		s.reportPending = true
	}
}

// reportFailure calls Failed, once, outside the connection's lock.
func (s *paStream) reportFailure() {
	s.c.mu.Lock()
	report := s.reportPending && !s.failReported && !s.closed
	s.reportPending = false
	if report {
		s.failReported = true
	}
	err := s.failErr
	s.c.mu.Unlock()
	if report {
		s.r.Failed(err)
	}
}

// request is pa_command_request, and the write callback,
// PulseAudioOutputStream::FulfillWriteRequest.
func (s *paStream) request(r *paTagReader) error {
	ch, n := r.u32(), r.u32()
	if !r.eof() {
		return errPulseProtocol
	}
	if ch != s.channel || !s.ready {
		return nil
	}
	s.requested += int64(n)
	if s.requested > 0 {
		s.fulfill()
	}
	return nil
}

// fulfill writes whole buffers until the server has all it asked for:
// rendered ones while started, silence while not.
func (s *paStream) fulfill() {
	for s.requested > 0 && s.c.err == nil {
		src := s.zeros
		if s.started {
			// AudioOutputStream::BoundedDelay.
			d := min(s.latency(), 10*time.Second)
			s.r.Render(s.out, d, time.Now())
			src = s.out
			if s.resampled != nil {
				src = s.resample()
			}
		}
		if len(src) > 0 && !s.write(src) {
			return
		}
	}
}

// write sends samples as memblocks of at most a chunk each, in one write.
func (s *paStream) write(src []float32) bool {
	off := 0
	for rest := src; len(rest) > 0; {
		n := min(4*len(rest), s.chunk)
		h := s.wire[off:]
		binary.BigEndian.PutUint32(h, uint32(n))
		binary.BigEndian.PutUint32(h[4:], s.channel)
		clear(h[8:paDescriptorSize])
		p := h[paDescriptorSize : paDescriptorSize+n]
		for i, v := range rest[:n/4] {
			binary.LittleEndian.PutUint32(p[4*i:], math.Float32bits(v))
		}
		rest = rest[n/4:]
		off += paDescriptorSize + n
	}
	if s.c.write(s.wire[:off]) != nil {
		return false
	}
	for n := 4 * len(src); n > 0; n -= s.chunk {
		s.wrote(min(n, s.chunk))
	}
	return true
}

// resample turns a rendered buffer into frames at PA_RATE_MAX, each
// interpolated linearly between the two input frames around it, a frame
// late so that none needs the next buffer.
func (s *paStream) resample() []float32 {
	ch, frames := s.p.Channels, uint64(s.p.Frames)
	from, to, dst := uint64(s.p.Rate), uint64(s.rate), s.resampled[:0]
	for ; s.phase < frames*to; s.phase += from {
		i, f := s.phase/to, float32(s.phase%to)/float32(to)
		cur := s.out[int(i)*ch : int(i+1)*ch]
		last := s.prev
		if i > 0 {
			last = s.out[int(i-1)*ch : int(i)*ch]
		}
		for c := range ch {
			dst = append(dst, last[c]+f*(cur[c]-last[c]))
		}
	}
	s.phase -= frames * to
	copy(s.prev, s.out[len(s.out)-ch:])
	return dst
}

// wrote is what pa_stream_write keeps of a relative write of n bytes.
func (s *paStream) wrote(n int) {
	s.requested -= int64(n)
	if c := &s.corr[s.curCorr]; c.valid && !c.corrupt {
		c.value += int64(n)
	}
	if s.timingValid && !s.writeCorrupt {
		s.writeIndex += int64(n)
	}
	if !s.timingValid || s.writeCorrupt {
		s.requestTiming(true)
	}
}

func (s *paStream) usec(bytes int64) uint64 {
	if bytes < 0 {
		return 0
	}
	return uint64(bytes) / uint64(s.frameSize) * 1e6 / uint64(s.rate)
}

// latency is pulse::GetHardwareLatency, pa_stream_get_latency: how long
// until what is written next plays, 0 where it is not known.
func (s *paStream) latency() time.Duration {
	if !s.ready || !s.timingValid || s.writeCorrupt || s.readCorrupt {
		return 0
	}
	t := s.smoother.get(paRTNow())
	if w := s.usec(s.writeIndex); w > t {
		return time.Duration(w-t) * time.Microsecond
	}
	return 0
}

// calcBytes is libpulse's calc_bytes(s, true): the bytes played, as the
// last timing update has them.
func (s *paStream) calcBytes() int64 {
	t := s.usec(s.readIndex)
	if !s.corked && !s.suspended {
		if s.sinkUsec >= t {
			t = 0
		} else {
			t -= s.sinkUsec
		}
	}
	return int64(t * uint64(s.rate) / 1e6 * uint64(s.frameSize))
}

// checkSmoother is libpulse's check_smoother_status.
func (s *paStream) checkSmoother(aposteriori, forceStart, forceStop bool) {
	x := paRTNow()
	if s.timingValid {
		if aposteriori {
			x -= s.transportUsec
		} else {
			x += s.transportUsec
		}
	}
	if s.suspended || s.corked || forceStop {
		s.smoother.pause(x)
	} else if forceStart || s.prebuf == 0 {
		if !s.timingValid && !aposteriori && !forceStart && !forceStop {
			return
		}
		s.smoother.resume(x)
	}
}

// requestTiming is libpulse's requestedauto_timing_update.
func (s *paStream) requestTiming(force bool) {
	if s.ready && (force || !s.autoRequested) && s.updateTiming() {
		s.autoRequested = true
	}
	if !s.timerOn {
		return
	}
	if s.suspended && !force {
		s.timer.Stop()
		s.timerOn = false
		return
	}
	if force {
		s.autoInterval = paAutoTimingStart
	}
	s.timer.Reset(s.autoInterval)
	s.autoInterval = min(paAutoTimingEnd, 2*s.autoInterval)
}

func (s *paStream) startTimer() {
	if !s.timerOn {
		s.autoInterval = paAutoTimingStart
		s.timerOn = true
		s.timer.Reset(s.autoInterval)
		s.requestTiming(true)
	}
}

func (s *paStream) timerLoop() {
	for {
		select {
		case <-s.timer.C:
			s.c.mu.Lock()
			if s.timerOn {
				s.requestTiming(false)
			}
			s.c.mu.Unlock()
		case <-s.c.done:
			s.timer.Stop()
			return
		}
	}
}

// updateTiming is pa_stream_update_timing_info: GET_PLAYBACK_LATENCY, with a
// slot for what is written before its reply.
func (s *paStream) updateTiming() bool {
	i := (s.curCorr + 1) % paMaxCorrections
	if s.corr[i].valid || s.c.err != nil {
		return false
	}
	tag := s.c.begin(paCmdGetPlaybackLatency)
	s.c.w.u32(s.channel)
	s.c.w.timeval(time.Now())
	if s.c.send() != nil {
		return false
	}
	s.curCorr = i
	s.corr[i] = paCorrection{valid: true, tag: tag}
	return true
}

func (s *paStream) isTimingTag(tag uint32) bool {
	for i := range s.corr {
		if s.corr[i].valid && s.corr[i].tag == tag {
			return true
		}
	}
	return false
}

// timingReply is libpulse's stream_get_timing_info_callback.
func (s *paStream) timingReply(cmd, tag uint32, r *paTagReader) error {
	s.timingValid = false
	s.writeCorrupt, s.readCorrupt = true, true
	s.autoRequested = false
	if cmd != paCmdReply {
		return nil
	}
	s.sinkUsec = r.usec()
	r.usec()
	playing := r.boolean()
	local, remote := r.timeval(), r.timeval()
	s.writeIndex, s.readIndex = r.s64(), r.s64()
	underrunFor, playingFor := r.u64(), r.u64()
	if !r.eof() {
		return errPulseProtocol
	}
	s.timingValid = true
	s.writeCorrupt, s.readCorrupt = false, false
	sinceUnderrun := underrunFor
	if playing {
		sinceUnderrun = playingFor
	}
	now := time.Now()
	if !remote.Before(local) && !now.Before(remote) {
		s.transportUsec = uint64(remote.Sub(local) / time.Microsecond)
	} else {
		s.transportUsec = uint64(max(now.Sub(local), local.Sub(now))/time.Microsecond) / 2
	}
	if tag < s.readNotBefore {
		s.readCorrupt = true
	}
	if tag < s.writeNotBefore {
		s.writeCorrupt = true
	}
	ctag := tag
	for n, j := 0, (s.curCorr+1)%paMaxCorrections; n < paMaxCorrections; n, j = n+1, (j+1)%paMaxCorrections {
		c := &s.corr[j]
		if !c.valid || c.tag < ctag {
			continue
		}
		ctag = c.tag + 1
		if c.corrupt {
			s.writeCorrupt = true
		} else if !s.writeCorrupt {
			s.writeIndex += c.value
		}
	}
	for i := range s.corr {
		if s.corr[i].valid && s.corr[i].tag <= tag {
			s.corr[i].valid = false
		}
	}
	if !s.corked {
		x := paRTNow() - s.transportUsec
		u := x
		if su := s.usec(int64(sinceUnderrun)); su < s.sinkUsec {
			x += s.sinkUsec - su
		}
		if !playing {
			s.smoother.pause(x)
		}
		if !s.readCorrupt {
			s.smoother.put(u, s.calcBytes())
		}
		if playing {
			s.smoother.resume(x)
		}
	}
	return nil
}

// event handles the stream's other notifications, as libpulse's
// pa_command_stream_started, _overflow_or_underflow, _killed, _suspended,
// _moved and _buffer_attr do.
func (s *paStream) event(cmd uint32, r *paTagReader) error {
	ch := r.u32()
	var suspended bool
	switch cmd {
	case paCmdUnderflow:
		if s.c.version >= 23 {
			r.s64()
		}
	case paCmdPlaybackStreamSuspended:
		suspended = r.boolean()
	case paCmdPlaybackStreamMoved:
		r.u32()
		if r.str() == nil {
			return errPulseProtocol
		}
		suspended = r.boolean()
		fallthrough
	case paCmdPlaybackBufferAttr:
		maxlength, tlength, prebuf, minreq := r.u32(), r.u32(), r.u32(), r.u32()
		r.usec()
		if ch == s.channel && s.ready {
			s.maxlength, s.tlength, s.prebuf, s.minreq = maxlength, tlength, prebuf, minreq
		}
	}
	if !r.eof() {
		return errPulseProtocol
	}
	if ch != s.channel || !s.ready {
		return nil
	}
	switch cmd {
	case paCmdStarted:
		s.checkSmoother(true, true, false)
	case paCmdUnderflow, paCmdOverflow:
		if s.prebuf > 0 {
			s.checkSmoother(true, false, true)
		}
	case paCmdPlaybackStreamKilled:
		s.died(paErrKilled)
		return nil
	case paCmdPlaybackStreamSuspended, paCmdPlaybackStreamMoved:
		s.suspended = suspended
		if !suspended {
			s.startTimer()
		}
		s.checkSmoother(true, false, false)
	}
	s.requestTiming(true)
	return nil
}
