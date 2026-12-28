package js

import (
	"encoding/binary"
	"math"
	"sync"
	"unsafe"

	"github.com/samyfodil/avrid/panics"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/audio"
)

// renderQuanta is how many render quanta an OfflineAudioContext renders
// per task, so that a long render leaves the page room to run, and
// lockQuanta how many of them it renders holding the graphs' lock, so
// that a device rendering a realtime context waits no longer.
const (
	renderQuanta = 2048
	lockQuanta   = 16
)

// audioHandles are what js/web/webaudio.js holds by id: contexts, nodes,
// params, buffers and periodic waves, and the outputs of AudioContexts.
// mu guards them and the graphs, which outputs render on goroutines of
// their own.
type audioHandles struct {
	mu      sync.Mutex
	objs    map[int]any
	nodes   map[*audio.Node]int
	next    int
	outputs map[int]*realtime
	// The page's media elements' audio and the mixers it plays to, used
	// on the page's goroutine only.
	elements  map[int]*elementAudio
	elementID int
	mixers    map[audio.Params]*mixerOut
}

func (h *audioHandles) keep(x any) int {
	if h.objs == nil {
		h.objs = map[int]any{}
		h.nodes = map[*audio.Node]int{}
	}
	h.next++
	h.objs[h.next] = x
	if n, ok := x.(*audio.Node); ok {
		h.nodes[n] = h.next
	}
	return h.next
}

// floatBytes is the bytes of f, which an ArrayBuffer over them shares.
func floatBytes(f []float32) []byte {
	if len(f) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&f[0])), 4*len(f))
}

func readFloats(b []byte) []float32 {
	f := make([]float32, len(b)/4)
	for i := range f {
		f[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return f
}

func writeFloats(b []byte, f []float32) {
	for i := range min(len(f), len(b)/4) {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f[i]))
	}
}

// webAudioHost gives js/web/webaudio.js the audio package's graphs. A call
// that fails returns ["!", name, message].
func (r *Runtime) webAudioHost(hostSet func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	h := &r.audio
	r.realtimeHost(hostSet)
	r.elementAudioHost(hostSet)
	set := func(name string, fn func(c wjs.FunctionCall) (wjs.Value, error)) {
		hostSet(name, func(c wjs.FunctionCall) (wjs.Value, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return fn(c)
		})
	}
	none := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) float64 {
		f, _ := c.Argument(i).ToNumber()
		return f
	}
	integer := func(c wjs.FunctionCall, i int) int { return int(num(c, i)) }
	obj := func(c wjs.FunctionCall, i int) any { return h.objs[integer(c, i)] }
	fail := func(err error) wjs.Value {
		if e, ok := err.(*audio.Error); ok {
			return r.val([]any{"!", e.Name, e.Msg})
		}
		return r.val([]any{"!", "Error", err.Error()})
	}
	result := func(err error) (wjs.Value, error) {
		if err != nil {
			return fail(err), nil
		}
		return none, nil
	}
	floats := func(c wjs.FunctionCall, i int) []float32 {
		b, _ := r.vm.Bytes(c.Argument(i))
		return readFloats(b)
	}
	doubles := func(c wjs.FunctionCall, i int) []float64 {
		b, _ := r.vm.Bytes(c.Argument(i))
		d := make([]float64, len(b)/8)
		for k := range d {
			d[k] = math.Float64frombits(binary.LittleEndian.Uint64(b[8*k:]))
		}
		return d
	}
	params := func(ps ...*audio.Param) []any {
		out := make([]any, len(ps))
		for i, p := range ps {
			out[i] = []any{h.keep(p), p.Default(), p.Min(), p.Max(), p.AudioRate(), p.FixedRate(), p.Name()}
		}
		return out
	}
	node := func(n *audio.Node, ps ...*audio.Param) wjs.Value {
		return r.val([]any{h.keep(n), n.Inputs(), n.Outputs(), n.ChannelCount(), int(n.Mode()), n.Discrete(), params(ps...)})
	}
	buffers := func(data [][]float32) ([]any, error) {
		out := make([]any, len(data))
		for i, d := range data {
			ab, err := r.vm.NewExternalArrayBuffer(floatBytes(d))
			if err != nil {
				return nil, err
			}
			out[i] = ab
		}
		return out, nil
	}

	// waContext(channels, length, rate) is a context's id, its
	// destination's and its listener's params.
	set("waContext", func(c wjs.FunctionCall) (wjs.Value, error) {
		ctx := audio.NewOffline(integer(c, 0), integer(c, 1), float32(num(c, 2)))
		l := ctx.Listener()
		d := ctx.Destination()
		return r.val([]any{h.keep(ctx), []any{h.keep(d), d.Inputs(), d.Outputs(), d.ChannelCount(), int(d.Mode()), d.Discrete(), []any{}},
			params(l.Params()...)}), nil
	})
	// waRender(context) renders a task's worth, and is why it stopped,
	// the frame it got to and the ids of the sources that ended.
	set("waRender", func(c wjs.FunctionCall) (wjs.Value, error) {
		ctx, _ := obj(c, 0).(*audio.Context)
		if ctx == nil {
			return none, nil
		}
		stop := audio.RenderPaused
		for left := renderQuanta; left > 0 && stop == audio.RenderPaused; left -= lockQuanta {
			stop = ctx.Render(min(left, lockQuanta))
			if stop == audio.RenderPaused && left > lockQuanta {
				h.mu.Unlock()
				h.mu.Lock()
			}
		}
		var ended, events []any
		for _, n := range ctx.Ended() {
			if id, ok := h.nodes[n]; ok {
				ended = append(ended, id)
			}
		}
		for _, e := range ctx.Events() {
			if id, ok := h.nodes[e.Node]; ok {
				events = append(events, []any{id, e.Index})
			}
		}
		return r.val([]any{stop, ctx.Frame(), ended, events}), nil
	})
	set("waRendered", func(c wjs.FunctionCall) (wjs.Value, error) {
		ctx, _ := obj(c, 0).(*audio.Context)
		if ctx == nil {
			return none, nil
		}
		out, err := buffers(ctx.Rendered())
		if err != nil {
			return none, err
		}
		return r.val(out), nil
	})
	set("waSuspend", func(c wjs.FunctionCall) (wjs.Value, error) {
		if ctx, _ := obj(c, 0).(*audio.Context); ctx != nil {
			ctx.Suspend(integer(c, 1))
		}
		return none, nil
	})
	set("waFrame", func(c wjs.FunctionCall) (wjs.Value, error) {
		if ctx, _ := obj(c, 0).(*audio.Context); ctx != nil {
			return r.val(ctx.Frame()), nil
		}
		return r.val(0), nil
	})
	// waBuffer(channels, length) is a buffer's id and an ArrayBuffer over
	// each of its channels.
	set("waBuffer", func(c wjs.FunctionCall) (wjs.Value, error) {
		b := &audio.Buffer{Rate: float32(num(c, 2)), Data: make([][]float32, integer(c, 0))}
		for i := range b.Data {
			b.Data[i] = make([]float32, integer(c, 1))
		}
		out, err := buffers(b.Data)
		if err != nil {
			return none, err
		}
		return r.val([]any{h.keep(b), out}), nil
	})
	// waDecode(data, rate, done) decodes an audio file for a context of
	// the sample rate, off the page's goroutine as Chrome decodes off its
	// main thread, and calls done in a task with the buffer's id, an
	// ArrayBuffer over each of its channels and its length, or with
	// nothing if it cannot be decoded.
	set("waDecode", func(c wjs.FunctionCall) (wjs.Value, error) {
		b, _ := r.vm.Bytes(c.Argument(0))
		data := append([]byte(nil), b...)
		rate := float32(num(c, 1))
		done := c.Argument(2).Keep()
		finish := func(b *audio.Buffer, ok bool) {
			if !ok {
				r.call(done)
				return
			}
			out, err := buffers(b.Data)
			if err != nil {
				r.report(err)
				r.call(done)
				return
			}
			r.call(done, r.val(h.keep(b)), r.val(out), r.val(len(b.Data[0])))
		}
		if !r.opt.Clock {
			r.queueTask(func() { finish(audio.Decode(data, rate)) })
			return none, nil
		}
		panics.Go(func() {
			b, ok := audio.Decode(data, rate)
			r.toMail(func() { finish(b, ok) })
		}, r.failLater)
		return none, nil
	})
	set("waWave", func(c wjs.FunctionCall) (wjs.Value, error) {
		ctx, _ := obj(c, 0).(*audio.Context)
		if ctx == nil {
			return none, nil
		}
		return r.val(h.keep(ctx.NewPeriodicWave(floats(c, 1), floats(c, 2), c.Argument(3).ToBoolean()))), nil
	})
	set("waNumber", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(audio.NumberString(num(c, 0), 6)), nil
	})
	set("waFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		id := integer(c, 0)
		if n, ok := h.objs[id].(*audio.Node); ok {
			delete(h.nodes, n)
		}
		delete(h.objs, id)
		return none, nil
	})
	// waNode(context, kind, ...) makes a node: its id, numbers of inputs
	// and outputs, channel count, mode and interpretation, and params.
	set("waNode", func(c wjs.FunctionCall) (wjs.Value, error) {
		ctx, _ := obj(c, 0).(*audio.Context)
		if ctx == nil {
			return none, nil
		}
		switch c.Argument(1).String() {
		case "gain":
			n, p := ctx.NewGain()
			return node(n, p), nil
		case "constant":
			n, p := ctx.NewConstantSource()
			return node(n, p), nil
		case "oscillator":
			n, f, d := ctx.NewOscillator(audio.OscSine)
			return node(n, f, d), nil
		case "buffersource":
			n, rate, d := ctx.NewBufferSource()
			return node(n, rate, d), nil
		case "biquad":
			n, p := ctx.NewBiquad()
			return node(n, p[:]...), nil
		case "compressor":
			n, p := ctx.NewCompressor()
			return node(n, p[:]...), nil
		case "analyser":
			return node(ctx.NewAnalyser()), nil
		case "stereopanner":
			n, p := ctx.NewStereoPanner()
			return node(n, p), nil
		case "splitter":
			return node(ctx.NewSplitter(integer(c, 2))), nil
		case "merger":
			return node(ctx.NewMerger(integer(c, 2))), nil
		case "delay":
			n, p, err := ctx.NewDelay(num(c, 2))
			if err != nil {
				return fail(err), nil
			}
			return node(n, p), nil
		case "waveshaper":
			return node(ctx.NewWaveShaper()), nil
		case "iir":
			n, err := ctx.NewIIRFilter(doubles(c, 2), doubles(c, 3))
			if err != nil {
				return fail(err), nil
			}
			return node(n), nil
		case "convolver":
			return node(ctx.NewConvolver()), nil
		case "panner":
			n, p := ctx.NewPanner()
			return node(n, p[:]...), nil
		case "silence":
			return node(ctx.NewSilence(integer(c, 2), integer(c, 3), integer(c, 4))), nil
		case "script":
			return node(ctx.NewScriptProcessor(integer(c, 2), integer(c, 3), integer(c, 4))), nil
		case "streamdest":
			n, _ := ctx.NewStreamDestination(integer(c, 2))
			return node(n), nil
		case "streamsrc":
			t, _ := obj(c, 2).(*audio.StreamTrack)
			return node(ctx.NewStreamSourceNode(audio.NewStreamSink(t, ctx.SampleRate(), num(c, 3)))), nil
		}
		return none, nil
	})
	// waTrack(op, id, ...) is a MediaStreamAudioDestinationNode's source
	// and its tracks: "source" the id of node id's, "new" the id of a new
	// track of source id, "enabled" and "stop" track id's.
	set("waTrack", func(c wjs.FunctionCall) (wjs.Value, error) {
		switch c.Argument(0).String() {
		case "source":
			if n, ok := obj(c, 1).(*audio.Node); ok && n.StreamSource() != nil {
				return r.val(h.keep(n.StreamSource())), nil
			}
		case "new":
			if s, ok := obj(c, 1).(*audio.StreamSource); ok {
				return r.val(h.keep(s.NewTrack())), nil
			}
		case "enabled":
			if t, ok := obj(c, 1).(*audio.StreamTrack); ok {
				t.SetEnabled(c.Argument(2).ToBoolean())
			}
		case "stop":
			if t, ok := obj(c, 1).(*audio.StreamTrack); ok {
				t.Stop()
			}
		}
		return r.val(0), nil
	})
	// waParam(param, op, ...) is an AudioParam's method or setter.
	set("waParam", func(c wjs.FunctionCall) (wjs.Value, error) {
		p, _ := obj(c, 0).(*audio.Param)
		if p == nil {
			return none, nil
		}
		v, t := float32(num(c, 2)), num(c, 3)
		switch c.Argument(1).String() {
		case "value":
			return r.val(p.Value()), nil
		case "setValue":
			return result(p.SetValue(v))
		case "setValueAtTime":
			return result(p.SetValueAtTime(v, t))
		case "linearRampToValueAtTime":
			return result(p.LinearRampToValueAtTime(v, t))
		case "exponentialRampToValueAtTime":
			return result(p.ExponentialRampToValueAtTime(v, t))
		case "setTargetAtTime":
			return result(p.SetTargetAtTime(v, t, num(c, 4)))
		case "setValueCurveAtTime":
			return result(p.SetValueCurveAtTime(floats(c, 2), t, num(c, 4)))
		case "cancelScheduledValues":
			return result(p.CancelScheduledValues(num(c, 2)))
		case "cancelAndHoldAtTime":
			return result(p.CancelAndHoldAtTime(num(c, 2)))
		case "rate":
			p.SetAudioRate(c.Argument(2).ToBoolean())
		}
		return none, nil
	})
	// waOp(node, op, ...) is the rest of an AudioNode's methods and
	// setters.
	set("waOp", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, _ := obj(c, 0).(*audio.Node)
		if n == nil {
			return none, nil
		}
		a := func(i int) float64 { return num(c, 2+i) }
		ai := func(i int) int { return integer(c, 2+i) }
		switch c.Argument(1).String() {
		case "connect":
			if dst, ok := obj(c, 3).(*audio.Node); ok {
				n.Connect(ai(0), dst, ai(2))
			}
		case "connectParam":
			if p, ok := obj(c, 3).(*audio.Param); ok {
				n.ConnectParam(ai(0), p)
			}
		case "disconnect":
			dst, _ := obj(c, 3).(*audio.Node)
			return r.val(n.Disconnect(ai(0), dst, ai(2))), nil
		case "disconnectParam":
			p, _ := obj(c, 3).(*audio.Param)
			return r.val(p != nil && n.DisconnectParam(ai(0), p)), nil
		case "connectedTo":
			dst, _ := obj(c, 3).(*audio.Node)
			return r.val(dst != nil && n.ConnectedTo(ai(0), dst, ai(2))), nil
		case "channelCount":
			n.SetChannelCount(ai(0))
		case "channelCountMode":
			n.SetMode(audio.Mode(ai(0)))
		case "channelInterpretation":
			n.SetDiscrete(c.Argument(2).ToBoolean())
		case "start":
			return result(n.Start(a(0)))
		case "stop":
			return result(n.Stop(a(0)))
		case "startGrain":
			return result(n.StartGrain(a(0), a(1), a(2), c.Argument(5).ToBoolean()))
		case "oscType":
			n.SetOscType(ai(0))
		case "periodicWave":
			if w, ok := obj(c, 2).(*audio.PeriodicWave); ok {
				n.SetPeriodicWave(w)
			}
		case "buffer":
			b, _ := obj(c, 2).(*audio.Buffer)
			n.SetBuffer(b)
		case "loop":
			n.SetLoop(c.Argument(2).ToBoolean())
		case "loopStart":
			n.SetLoopStart(a(0))
		case "loopEnd":
			n.SetLoopEnd(a(0))
		case "biquadType":
			n.SetBiquadType(ai(0))
		case "biquadResponse", "iirResponse":
			freq := floats(c, 2)
			mag, phase := make([]float32, len(freq)), make([]float32, len(freq))
			if c.Argument(1).String() == "iirResponse" {
				n.IIRResponse(freq, mag, phase)
			} else {
				n.FrequencyResponse(freq, mag, phase)
			}
			if b, ok := r.vm.Bytes(c.Argument(3)); ok {
				writeFloats(b, mag)
			}
			if b, ok := r.vm.Bytes(c.Argument(4)); ok {
				writeFloats(b, phase)
			}
		case "iirUnstable":
			return r.val(n.IIRUnstable()), nil
		case "reduction":
			return r.val(n.Reduction()), nil
		case "fftSize":
			return result(n.SetFFTSize(ai(0)))
		case "minDecibels":
			return result(n.SetMinDecibels(a(0)))
		case "maxDecibels":
			return result(n.SetMaxDecibels(a(0)))
		case "decibels":
			return result(n.SetDecibelRange(a(0), a(1)))
		case "smoothing":
			return result(n.SetSmoothing(a(0)))
		case "floatFrequency", "floatTime":
			b, ok := r.vm.Bytes(c.Argument(2))
			if !ok {
				return none, nil
			}
			f := make([]float32, len(b)/4)
			if c.Argument(1).String() == "floatTime" {
				n.FloatTimeDomainData(f)
			} else {
				n.FloatFrequencyData(f)
			}
			if b, ok := r.vm.Bytes(c.Argument(2)); ok {
				writeFloats(b, f)
			}
		case "byteFrequency", "byteTime":
			b, ok := r.vm.Bytes(c.Argument(2))
			if !ok {
				return none, nil
			}
			u := make([]byte, len(b))
			if c.Argument(1).String() == "byteTime" {
				n.ByteTimeDomainData(u)
			} else {
				n.ByteFrequencyData(u)
			}
			if b, ok := r.vm.Bytes(c.Argument(2)); ok {
				copy(b, u)
			}
		case "curve":
			if c.Argument(2).IsNull() {
				n.SetCurve(nil)
			} else {
				n.SetCurve(floats(c, 2))
			}
		case "oversample":
			n.SetOversample(ai(0))
		case "convolverBuffer":
			b, _ := obj(c, 2).(*audio.Buffer)
			return result(n.SetConvolverBuffer(b))
		case "normalize":
			n.SetNormalize(c.Argument(2).ToBoolean())
		case "scriptIn":
			in, _ := obj(c, 3).(*audio.Buffer)
			out, _ := obj(c, 4).(*audio.Buffer)
			var ind, outd [][]float32
			if in != nil {
				ind = in.Data
			}
			if out != nil {
				outd = out.Data
			}
			n.ProcessorInput(ai(0), ind, outd)
		case "scriptOut":
			if out, ok := obj(c, 3).(*audio.Buffer); ok {
				n.ProcessorOutput(ai(0), out.Data)
			}
		case "panningModel":
			n.SetPanningModel(ai(0))
		case "distanceModel":
			n.SetDistanceModel(ai(0))
		case "pannerSetting":
			return result(n.SetPannerSetting(ai(0), a(1)))
		}
		return none, nil
	})
}
