package js

import (
	"math"
	"time"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/audio"
)

// fakeEpoch is the time a fake output's buffers are stamped from: the
// page's clock at 0.
var fakeEpoch = time.Unix(0, 0)

// outputParams is the format of the page's output: the device's, or
// Chrome's fake output's where there is none.
func (r *Runtime) outputParams() (audio.Params, audio.Device) {
	if d := audio.CurrentDevice(); d != nil {
		if p, err := d.Preferred(); err == nil && p.Rate > 0 && p.Frames > 0 {
			if r.page.MuteAudio() {
				return p, nil
			}
			return p, d
		}
	}
	return audio.FakeParams, nil
}

// A realtime is an AudioContext's output: its destination, played on the
// device's stream where there is one, else on a fake output that the
// page's clock drives, as Chrome's FakeAudioWorker does.
type realtime struct {
	r      *Runtime
	h      *audioHandles
	ctx    *audio.Context
	dest   *audio.Destination
	params audio.Params
	dev    audio.Device
	stream audio.Stream
	report wjs.Value

	process wjs.Value

	// Guarded by h.mu: whether the output runs, whether it renders on
	// the fake output, whether a resume waits for a render, the ended
	// sources and failure to report, and whether a report is posted.
	running, fake, unpause, failed, posted bool
	ended                                  []int

	// The fake output's clock: its generation, when it started and the
	// frames it has asked for.
	gen     int
	start   time.Duration
	elapsed int
	buf     []float32
}

// Render renders a buffer of the context on the output's goroutine.
func (o *realtime) Render(out []float32, delay time.Duration, at time.Time) {
	h := o.h
	h.mu.Lock()
	o.dest.Render(out, delay, at)
	for _, n := range o.ctx.Ended() {
		if id, ok := h.nodes[n]; ok {
			o.ended = append(o.ended, id)
		}
	}
	var events [][2]int
	for _, e := range o.ctx.Events() {
		if id, ok := h.nodes[e.Node]; ok {
			events = append(events, [2]int{id, e.Index})
		}
	}
	post := !o.posted && (o.unpause || len(o.ended) > 0)
	o.posted = o.posted || post
	h.mu.Unlock()
	// ScriptProcessorHandler::Process posts each audioprocess event in a
	// task of its own.
	for _, e := range events {
		o.post(func() { o.r.call(o.process, o.r.val(e[0]), o.r.val(e[1])) })
	}
	if post {
		o.post(o.deliver)
	}
}

// Failed has the context go on on the fake output, as Chrome's audio
// service does when a device fails.
func (o *realtime) Failed(error) {
	o.h.mu.Lock()
	o.failed = true
	o.h.mu.Unlock()
	o.r.toMail(func() {
		o.h.mu.Lock()
		run := o.running && !o.fake && o.failed
		o.h.mu.Unlock()
		if run {
			o.closeStream()
			o.h.mu.Lock()
			o.startFake()
			o.h.mu.Unlock()
		}
	})
}

// post runs task on the page's goroutine: in a task of its own, from
// the fake output, which runs there, or in the page's mail.
func (o *realtime) post(task func()) {
	o.h.mu.Lock()
	fake := o.fake
	o.h.mu.Unlock()
	if fake {
		o.r.queueTask(task)
		return
	}
	o.r.toMail(task)
}

// deliver tells webaudio.js what the renders since the last report did.
func (o *realtime) deliver() {
	h := o.h
	h.mu.Lock()
	ended, unpause := o.ended, o.unpause
	o.ended, o.unpause, o.posted = nil, false, false
	h.mu.Unlock()
	ids := make([]any, len(ended))
	for i, id := range ended {
		ids[i] = id
	}
	o.r.call(o.report, o.r.val(ids), o.r.val(unpause))
}

// begin starts the output: the device's stream, opened as it first
// starts, or the fake output.
func (o *realtime) begin() {
	h := o.h
	h.mu.Lock()
	if o.running {
		h.mu.Unlock()
		return
	}
	o.running = true
	dev := o.dev
	if o.failed {
		dev = nil
	}
	h.mu.Unlock()
	if dev != nil {
		if o.stream == nil {
			s, err := dev.Open(o.params, o)
			if err == nil {
				o.stream = s
			}
		}
		if o.stream != nil && o.stream.Start() == nil {
			return
		}
	}
	h.mu.Lock()
	o.startFake()
	h.mu.Unlock()
}

// end stops the output; once it returns, nothing renders.
func (o *realtime) end() {
	h := o.h
	h.mu.Lock()
	run, fake := o.running, o.fake
	o.running, o.fake = false, false
	o.gen++
	h.mu.Unlock()
	if run && !fake && o.stream != nil {
		o.stream.Stop()
	}
}

func (o *realtime) closeStream() {
	if o.stream != nil {
		o.stream.Close()
		o.stream = nil
	}
}

// startFake starts the fake output, with h.mu held: FakeAudioWorker
// asks for its first buffer at once.
func (o *realtime) startFake() {
	o.fake = true
	o.gen++
	o.start, o.elapsed = o.r.now, 0
	if o.buf == nil {
		o.buf = make([]float32, o.params.Frames*o.params.Channels)
	}
	gen := o.gen
	o.r.queueTask(func() { o.tick(gen) })
}

// framesTime is AudioTimestampHelper::FramesToTime, in whole µs.
func framesTime(frames, rate int) time.Duration {
	return time.Duration(int64(frames)*1e6/int64(rate)) * time.Microsecond
}

// tick is FakeAudioWorker::Worker::DoRead and FakeAudioOutputStream::
// CallOnMoreData: a buffer asked for at its time on the page's clock,
// whose delay is two buffers, and the next asked for a buffer later,
// with no drift.
func (o *realtime) tick(gen int) {
	h := o.h
	h.mu.Lock()
	if gen != o.gen {
		h.mu.Unlock()
		return
	}
	p := o.params
	read := o.start + framesTime(o.elapsed, p.Rate)
	o.elapsed += p.Frames
	next := o.start + framesTime(o.elapsed, p.Rate)
	h.mu.Unlock()
	now := o.r.now
	o.Render(o.buf, framesTime(2*p.Frames, p.Rate)+max(0, read-now), fakeEpoch.Add(now))
	h.mu.Lock()
	defer h.mu.Unlock()
	if gen != o.gen {
		return
	}
	if next <= now {
		o.elapsed = (int(int64(now-o.start)*int64(p.Rate)/int64(time.Second))/p.Frames + 1) * p.Frames
		next = o.start + framesTime(o.elapsed, p.Rate)
	}
	o.r.queueTaskIn(next-now, func() { o.tick(gen) })
}

// close stops the output and frees its stream.
func (o *realtime) close() {
	o.end()
	o.closeStream()
}

// close stops every context's output, as the page goes.
func (h *audioHandles) close() {
	h.mu.Lock()
	outs := make([]*realtime, 0, len(h.outputs))
	for _, o := range h.outputs {
		outs = append(outs, o)
	}
	h.outputs = nil
	h.mu.Unlock()
	for _, o := range outs {
		o.close()
	}
	h.closeElements()
}

// realtimeHost gives webaudio.js AudioContexts' outputs. Its functions
// take h.mu themselves, as stopping a stream waits for a render, which
// takes it.
func (r *Runtime) realtimeHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	h := &r.audio
	none := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) float64 {
		f, _ := c.Argument(i).ToNumber()
		return f
	}
	out := func(c wjs.FunctionCall) *realtime {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.outputs[int(num(c, 0))]
	}
	// waOutput(category, seconds, rate) is a context's sample rate, the
	// frames of its buffers and its destination's most channels: rate
	// if not 0, else the output's.
	set("waOutput", func(c wjs.FunctionCall) (wjs.Value, error) {
		p, _ := r.outputParams()
		rate := int(num(c, 2))
		if rate == 0 {
			rate = p.Rate
		}
		frames := audio.BufferFrames(audio.Latency{Category: int(num(c, 0)), Seconds: num(c, 1)}, rate, p)
		return r.val([]any{rate, frames, p.Channels}), nil
	})
	// waRealtime(context, frames, report, process) gives context, made by
	// waContext, an output of buffers of frames, which calls report with
	// the ids of the sources that ended and whether a render answered a
	// resume, and process with a ScriptProcessorNode's id and buffer index
	// for each audioprocess event.
	set("waRealtime", func(c wjs.FunctionCall) (wjs.Value, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		id := int(num(c, 0))
		ctx, _ := h.objs[id].(*audio.Context)
		if ctx == nil {
			return none, nil
		}
		hw, dev := r.outputParams()
		p := audio.Params{Rate: int(ctx.SampleRate()), Channels: 2, Frames: int(num(c, 1)), MinFrames: hw.MinFrames, MaxFrames: hw.MaxFrames}
		o := &realtime{r: r, h: h, ctx: ctx, params: p, dev: dev, report: c.Argument(2).Keep(), process: c.Argument(3).Keep()}
		o.dest = audio.NewDestination(ctx, p.Channels, p.Frames)
		if h.outputs == nil {
			h.outputs = map[int]*realtime{}
		}
		h.outputs[id] = o
		return none, nil
	})
	set("waStart", func(c wjs.FunctionCall) (wjs.Value, error) {
		if o := out(c); o != nil {
			o.begin()
		}
		return none, nil
	})
	set("waStop", func(c wjs.FunctionCall) (wjs.Value, error) {
		if o := out(c); o != nil {
			o.end()
		}
		return none, nil
	})
	set("waClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		h.mu.Lock()
		id := int(num(c, 0))
		o := h.outputs[id]
		delete(h.outputs, id)
		h.mu.Unlock()
		if o != nil {
			o.close()
		}
		return none, nil
	})
	// waPending has the next render report that it answered a resume.
	set("waPending", func(c wjs.FunctionCall) (wjs.Value, error) {
		if o := out(c); o != nil {
			h.mu.Lock()
			o.unpause = true
			h.mu.Unlock()
		}
		return none, nil
	})
	// waLatency is outputLatency, which AudioContext::outputLatency
	// quantizes to 8 ms.
	set("waLatency", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := out(c)
		if o == nil {
			return r.val(0), nil
		}
		h.mu.Lock()
		_, _, lat := o.dest.Position()
		h.mu.Unlock()
		const factor = 0.008
		return r.val(math.Round(lat/factor) * factor), nil
	})
	// waStamp is getOutputTimestamp's contextTime and performanceTime.
	set("waStamp", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := out(c)
		if o == nil {
			return r.val([]any{0, 0}), nil
		}
		h.mu.Lock()
		pos, at, _ := o.dest.Position()
		fake := o.fake
		h.mu.Unlock()
		perf := 0.0
		switch {
		case at.IsZero():
		case fake:
			perf = float64(at.Sub(fakeEpoch)) / float64(time.Millisecond)
		default:
			perf = r.ms() - float64(time.Since(at))/float64(time.Millisecond)
		}
		return r.val([]any{pos, max(perf, 0)}), nil
	})
}
