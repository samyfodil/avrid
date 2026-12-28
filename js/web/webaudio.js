// Web Audio, as Chrome has it: the contexts, nodes, params and buffers of
// the audio package's graphs (through js/webaudio.go), which an
// OfflineAudioContext renders a task's worth at a time.
(function (h, g, api, shared) {
'use strict';
const { DOMException, illegal, setTimer } = api;
const made = Symbol();
const task = fn => setTimer(fn, 0, [], false);

// ── conversions and errors ─────────────────────────────────────────────

const exec = (op, iface) => `Failed to execute '${op}' on '${iface}': `;
const setting = (attr, iface) => `Failed to set the '${attr}' property on '${iface}': `;
const making = iface => `Failed to construct '${iface}': `;
const fail = (pre, name, msg) => {
	const m = pre + msg;
	if (name === 'RangeError') return new RangeError(m);
	if (name === 'TypeError') return new TypeError(m);
	return new DOMException(m, name);
};
// call is what the host returned, or throws the error it reported.
const call = (pre, v) => {
	if (Array.isArray(v) && v[0] === '!') throw fail(pre, v[1], v[2]);
	return v;
};
const required = (pre, n, got) => {
	if (got < n) throw new TypeError(`${pre}${n} argument${n > 1 ? 's' : ''} required, but only ${got} present.`);
};
const ulong = v => {
	const n = Math.trunc(Number(v));
	return Number.isFinite(n) ? (n % 2 ** 32 + 2 ** 32) % 2 ** 32 : 0;
};
const double = (v, pre) => {
	const n = Number(v);
	if (!Number.isFinite(n)) throw new TypeError(pre + 'The provided double value is non-finite.');
	return n;
};
const float = (v, pre) => {
	const n = Number(v);
	if (!Number.isFinite(n)) throw new TypeError(pre + 'The provided float value is non-finite.');
	const f = Math.fround(n);
	if (!Number.isFinite(f)) throw new TypeError(pre + 'The provided double value is outside the range of float.');
	return f;
};
const oneOf = (v, values, type, pre) => {
	const s = String(v);
	if (!values.includes(s)) throw new TypeError(pre + `The provided value '${s}' is not a valid enum value of type ${type}.`);
	return s;
};
const sequence = (v, pre, convert) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		throw new TypeError(pre + 'The provided value cannot be converted to a sequence.');
	return Array.from(v, x => convert(x, pre));
};
const TypedArray = Object.getPrototypeOf(Uint8Array.prototype);
const typedTag = Object.getOwnPropertyDescriptor(TypedArray, Symbol.toStringTag).get;
const bufferOf = Object.getOwnPropertyDescriptor(TypedArray, 'buffer').get;
const isShared = b => typeof SharedArrayBuffer === 'function' && Object.prototype.toString.call(b) === '[object SharedArrayBuffer]';
// view is v if it is a typed array of type, not over shared memory.
const view = (v, type, pre, i) => {
	if (!ArrayBuffer.isView(v) || typedTag.call(v) !== type) throw new TypeError(pre + `parameter ${i} is not of type '${type}'.`);
	if (isShared(bufferOf.call(v))) throw new TypeError(pre + `The provided ArrayBufferView value must not be shared.`);
	return v;
};
const number = x => h.waNumber(x);
// dict reads the members of dictionary name from init, in order: each
// [member, convert, fallback, required].
function dict(pre, name, init, members) {
	if (init != null && typeof init !== 'object' && typeof init !== 'function')
		throw new TypeError(pre + `The provided value is not of type '${name}'.`);
	const out = {};
	for (const [k, convert, fallback, need] of members) {
		const v = init == null ? undefined : init[k];
		const at = `${pre}Failed to read the '${k}' property from '${name}': `;
		if (v === undefined) {
			if (need) throw new TypeError(at + 'Required member is undefined.');
			out[k] = fallback;
		} else out[k] = convert(v, at);
	}
	return out;
}
const asDouble = (v, at) => double(v, at);
const asFloat = (v, at) => float(v, at);
const asUlong = v => ulong(v);
const asBool = v => !!v;
const asEnum = (values, type) => (v, at) => oneOf(v, values, type, at);
const asFloats = (v, at) => sequence(v, at, float);
const asDoubles = (v, at) => sequence(v, at, double);
const asOf = (C, type, nullable = false) => (v, at) => {
	if (v === null && nullable) return null;
	if (!state(C).has(v)) throw new TypeError(at + `Failed to convert value to '${type}'.`);
	return v;
};

// Each interface's objects keep their state in a WeakMap of their own.
const states = new Map();
const state = C => {
	let m = states.get(C);
	if (!m) states.set(C, m = new WeakMap());
	return m;
};
const of = (C, o) => {
	const s = state(C).get(o);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};
// handles frees the host's side of an object once script lets it go.
const handles = new FinalizationRegistry(id => h.waFree(id));

const modes = ['max', 'clamped-max', 'explicit'];
const quantum = 128;
const minRate = 3000, maxRate = 768000, maxChannels = 32;
// maxSamples bounds the samples of a buffer, 2 GiB of them, past which
// allocating it fails, as it can in Chrome.
const maxSamples = 2 ** 29;

// ── BaseAudioContext, AudioContext, OfflineAudioContext ─────────────────

const contexts = new WeakMap();
const ctx = o => {
	const c = contexts.get(o);
	if (!c) throw new TypeError('Illegal invocation');
	return c;
};
// usable is a context's record for a node made in it, or the TypeError
// of the node's constructor.
const usable = (c, pre) => {
	const s = contexts.get(c);
	if (!s) throw new TypeError(pre + "parameter 1 is not of type 'BaseAudioContext'.");
	return s;
};

function setState(c, to) {
	if (c.state === 'closed' || c.state === to) return;
	c.state = to;
	task(() => api.fireNative(c.self, new g.Event('statechange')));
}

class BaseAudioContext extends g.EventTarget {
	constructor(key, init) {
		if (key !== made) illegal('BaseAudioContext');
		super();
		const id = h.waContext(init.channels, init.length, init.rate);
		const c = { self: this, id: id[0], rate: init.rate, length: init.length, offline: init.offline, state: 'suspended',
			started: false, suspends: new Map(), complete: null, frame: 0, sinkId: '', frames: init.frames, processors: new Map() };
		contexts.set(this, c);
		handles.register(this, id[0]);
		if (!init.offline)
			h.waRealtime(c.id, init.frames, (ended, unpaused) => report(c, ended, unpaused), (id, index) => processEvent(c, id, index));
		c.destination = node(AudioDestinationNode, c, id[1], []);
		c.maxChannels = init.offline ? init.channels : 2;
		const l = Object.create(AudioListener.prototype);
		state(AudioListener).set(l, { params: id[2].map(p => param(c, p)) });
		c.listener = l;
	}
	get destination() { return ctx(this).destination; }
	get currentTime() {
		const c = ctx(this);
		return h.waFrame(c.id) / c.rate;
	}
	get sampleRate() { return ctx(this).rate; }
	get listener() { return ctx(this).listener; }
	get state() { return ctx(this).state; }
	get audioWorklet() {
		const c = ctx(this);
		if (!c.worklet) {
			c.worklet = Object.create(AudioWorklet.prototype);
			state(AudioWorklet).set(c.worklet, { c });
		}
		return c.worklet;
	}
	createAnalyser() { return new AnalyserNode(this); }
	createBiquadFilter() { return new BiquadFilterNode(this); }
	createBuffer(numberOfChannels, numberOfFrames, sampleRate) {
		ctx(this);
		const pre = exec('createBuffer', 'BaseAudioContext');
		required(pre, 3, arguments.length);
		return newBuffer(pre, ulong(numberOfChannels), ulong(numberOfFrames), float(sampleRate, pre), true);
	}
	createBufferSource() { return new AudioBufferSourceNode(this); }
	createChannelMerger(numberOfInputs = 6) { return new ChannelMergerNode(this, { numberOfInputs: ulong(numberOfInputs) }); }
	createChannelSplitter(numberOfOutputs = 6) { return new ChannelSplitterNode(this, { numberOfOutputs: ulong(numberOfOutputs) }); }
	createConstantSource() { return new ConstantSourceNode(this); }
	createConvolver() { return new ConvolverNode(this); }
	createDelay(maxDelayTime = 1) {
		const pre = exec('createDelay', 'BaseAudioContext');
		return makeDelay(this, pre, double(maxDelayTime, pre), 0);
	}
	createDynamicsCompressor() { return new DynamicsCompressorNode(this); }
	createGain() { return new GainNode(this); }
	createIIRFilter(feedForward, feedBack) {
		const pre = exec('createIIRFilter', 'BaseAudioContext');
		required(pre, 2, arguments.length);
		return makeIIR(this, pre, sequence(feedForward, pre, double), sequence(feedBack, pre, double));
	}
	createOscillator() { return new OscillatorNode(this); }
	createPanner() { return new PannerNode(this); }
	createPeriodicWave(real, imag, constraints = {}) {
		const pre = exec('createPeriodicWave', 'BaseAudioContext');
		required(pre, 2, arguments.length);
		const re = sequence(real, pre, float), im = sequence(imag, pre, float);
		const o = dict(pre, 'PeriodicWaveConstraints', constraints, [['disableNormalization', asBool, false]]);
		return makeWave(ctx(this), pre, re, im, o.disableNormalization);
	}
	createScriptProcessor(bufferSize = 0, numberOfInputChannels = 2, numberOfOutputChannels = 2) {
		const c = ctx(this);
		const pre = exec('createScriptProcessor', 'BaseAudioContext');
		let size = ulong(bufferSize);
		const ins = ulong(numberOfInputChannels), outs = ulong(numberOfOutputChannels);
		// ScriptProcessorNode::Create: for 0, ChooseBufferSize of the
		// destination's callback buffer, or 256 offline.
		if (size === 0) size = c.offline ? 256 : Math.min(16384, Math.max(256, 2 ** Math.trunc(Math.log2(4 * c.frames) + 0.5)));
		else if (![256, 512, 1024, 2048, 4096, 8192, 16384].includes(size))
			throw new DOMException(pre + `buffer size (${size}) must be 0 or a power of two between 256 and 16384.`, 'IndexSizeError');
		if (ins === 0 && outs === 0) throw new DOMException(pre + 'number of input channels and output channels cannot both be zero.', 'IndexSizeError');
		if (ins > maxChannels) throw new DOMException(pre + `number of input channels (${ins}) exceeds maximum (${maxChannels}).`, 'IndexSizeError');
		if (outs > maxChannels) throw new DOMException(pre + `number of output channels (${outs}) exceeds maximum (${maxChannels}).`, 'IndexSizeError');
		const n = Object.create(ScriptProcessorNode.prototype);
		make(n, c, '', 'script', size, ins, outs);
		const s = nodeOf(n);
		Object.assign(s, { count: ins, mode: 'explicit', fixedCount: true, bufferSize: size, inChannels: ins, outChannels: outs,
			input: ins ? newBuffer('', ins, size, c.rate) : null, output: outs ? newBuffer('', outs, size, c.rate) : null });
		c.processors.set(s.id, n);
		return n;
	}
	createStereoPanner() { return new StereoPannerNode(this); }
	createWaveShaper() { return new WaveShaperNode(this); }
	decodeAudioData(audioData, successCallback, errorCallback) {
		const c = ctx(this);
		const pre = exec('decodeAudioData', 'BaseAudioContext');
		if (arguments.length < 1) return Promise.reject(new TypeError(pre + '1 argument required, but only 0 present.'));
		if (Object.prototype.toString.call(audioData) !== '[object ArrayBuffer]')
			return Promise.reject(new TypeError(pre + "parameter 1 is not of type 'ArrayBuffer'."));
		const onError = errorCallback == null ? null : errorCallback;
		const onSuccess = successCallback == null ? null : successCallback;
		if (onSuccess !== null && typeof onSuccess !== 'function')
			return Promise.reject(new TypeError(pre + "parameter 2 is not a function."));
		if (onError !== null && typeof onError !== 'function')
			return Promise.reject(new TypeError(pre + "parameter 3 is not a function."));
		let e, data;
		if (audioData.detached) e = new DOMException('Cannot decode detached ArrayBuffer', 'DataCloneError');
		else data = audioData.transfer();
		return new Promise((resolve, reject) => {
			if (e) {
				if (onError) onError.call(c.self, e);
				reject(e);
				return;
			}
			h.waDecode(data, c.rate, (id, abs, length) => {
				if (id === undefined) {
					const err = new DOMException('Unable to decode audio data', 'EncodingError');
					reject(err);
					if (onError) onError.call(c.self, err);
					return;
				}
				const b = Object.create(AudioBuffer.prototype);
				state(AudioBuffer).set(b, { id, rate: c.rate, length, channels: abs.map(ab => new Float32Array(ab)) });
				handles.register(b, id);
				resolve(b);
				if (onSuccess) onSuccess.call(c.self, b);
			});
		});
	}
}
api.eventHandlers(BaseAudioContext.prototype, ['statechange']);

const latencies = ['balanced', 'interactive', 'playback'];
class AudioContext extends BaseAudioContext {
	constructor(contextOptions = {}) {
		const pre = making('AudioContext');
		const o = dict(pre, 'AudioContextOptions', contextOptions, [
			['latencyHint', (v, at) => typeof v === 'number' ? double(v, at) : oneOf(v, latencies, 'AudioContextLatencyCategory', at), 'interactive'],
			['sampleRate', asFloat, undefined],
			['sinkId', v => v, ''],
		]);
		if (o.sampleRate !== undefined && !(o.sampleRate >= minRate && o.sampleRate <= maxRate))
			throw new DOMException(pre + `The hardware sample rate provided (${o.sampleRate}) is outside the range [${minRate}, ${maxRate}].`, 'NotSupportedError');
		const hint = o.latencyHint;
		const [rate, frames, channels] = h.waOutput(typeof hint === 'number' ? 3 : ['interactive', 'balanced', 'playback'].indexOf(hint), typeof hint === 'number' ? hint : 0, o.sampleRate ?? 0);
		super(made, { channels: 2, length: 0, rate, offline: false, frames });
		const c = ctx(this);
		// AudioContext::AudioContext: the document's user activation lets
		// it start, as Chrome's autoplay policy has it.
		Object.assign(c, { latency: frames / rate, maxChannels: channels, pending: [], gesture: !h.activation()[0], byUser: false, rendering: false });
		if (!c.gesture) {
			startRendering(c);
			setState(c, 'running');
		}
	}
	get baseLatency() { return ctx(this).latency; }
	get outputLatency() { return h.waLatency(ctx(this).id); }
	get sinkId() { return ctx(this).sinkId; }
	getOutputTimestamp() {
		const [contextTime, performanceTime] = h.waStamp(ctx(this).id);
		return { contextTime, performanceTime };
	}
	resume() {
		const c = ctx(this);
		if (c.state === 'closed') return Promise.reject(new DOMException('Cannot resume a closed AudioContext.', 'InvalidStateError'));
		if (c.state === 'running') return Promise.resolve();
		c.byUser = false;
		if (allowedToStart(c)) startRendering(c);
		// The promise settles as the destination next renders, as
		// AudioContext::ResolvePromisesForUnpause has it.
		return new Promise((resolve, reject) => {
			c.pending.push({ resolve, reject });
			h.waPending(c.id);
		});
	}
	suspend() {
		const c = ctx(this);
		if (c.state === 'closed') return Promise.reject(new DOMException('Cannot suspend a closed AudioContext.', 'InvalidStateError'));
		c.byUser = true;
		if (c.state === 'running') {
			stopRendering(c);
			setState(c, 'suspended');
		}
		return Promise.resolve();
	}
	close() {
		const c = ctx(this);
		if (c.state === 'closed') return Promise.reject(new DOMException('Cannot close a closed AudioContext.', 'InvalidStateError'));
		c.rendering = false;
		h.waClose(c.id);
		setState(c, 'closed');
		return Promise.resolve();
	}
	setSinkId(sinkId) {
		const c = ctx(this);
		const pre = exec('setSinkId', 'AudioContext');
		if (arguments.length < 1) return Promise.reject(new TypeError(pre + '1 argument required, but only 0 present.'));
		if (c.state === 'closed') return Promise.reject(new DOMException(pre + 'Cannot proceed setSinkId on a closed AudioContext.', 'InvalidStateError'));
		if (typeof sinkId === 'object' && sinkId !== null) {
			const type = oneOf(sinkId.type, ['none'], 'AudioSinkType', pre + "Failed to read the 'type' property from 'AudioSinkOptions': ");
			const info = Object.create(AudioSinkInfo.prototype);
			state(AudioSinkInfo).set(info, { type });
			c.sinkId = info;
			return Promise.resolve();
		}
		const id = String(sinkId);
		if (id !== '' && id !== 'default')
			return Promise.reject(new DOMException(`AudioContext.setSinkId(): failed: the device ${id} is not found.`, 'NotFoundError'));
		c.sinkId = id === 'default' ? '' : id;
		return Promise.resolve();
	}
	createMediaElementSource(mediaElement) {
		const c = ctx(this);
		const pre = exec('createMediaElementSource', 'AudioContext');
		required(pre, 1, arguments.length);
		if (mediaElement instanceof g.HTMLMediaElement) taken(mediaElement, pre);
		return new MediaElementAudioSourceNode(this, { mediaElement });
	}
	createMediaStreamSource(mediaStream) {
		const pre = exec('createMediaStreamSource', 'AudioContext');
		required(pre, 1, arguments.length);
		return new MediaStreamAudioSourceNode(this, { mediaStream });
	}
	createMediaStreamDestination() { return new MediaStreamAudioDestinationNode(this); }
}
api.eventHandlers(AudioContext.prototype, ['sinkchange', 'error']);

// allowedToStart is AudioContext::MaybeAllowAutoplayWithUnlockType and
// IsAllowedToStart under Chrome's default policy, which needs the
// document's user activation.
function allowedToStart(c) {
	if (c.gesture && h.activation()[0]) c.gesture = false;
	return !c.gesture;
}
function startRendering(c) {
	if (c.rendering) return;
	c.rendering = true;
	h.waStart(c.id);
}
function stopRendering(c) {
	if (!c.rendering) return;
	c.rendering = false;
	h.waStop(c.id);
}
// report is what a realtime context's renders did: the sources that
// ended, and whether a render answered a resume, which
// BaseAudioContext::PerformCleanupOnMainThread settles.
function report(c, ended, unpaused) {
	for (const id of ended) {
		const n = c.sources?.get(id);
		c.sources?.delete(id);
		if (n) api.fireNative(n, new g.Event('ended'));
	}
	if (!unpaused || !c.pending.length) return;
	const list = c.pending;
	c.pending = [];
	for (const p of list) {
		if (c.state === 'closed') p.reject(new DOMException('Cannot resume a context that has been closed', 'InvalidStateError'));
		else {
			setState(c, 'running');
			p.resolve();
		}
	}
}
// sourceStarted is AudioContext::NotifySourceNodeStart: a source that
// starts lets a context the page may now play start.
function sourceStarted(c) {
	if (c.offline || c.state === 'closed' || !c.gesture) return;
	if (allowedToStart(c) && c.state === 'suspended' && !c.byUser) {
		startRendering(c);
		setState(c, 'running');
	}
}

class OfflineAudioContext extends BaseAudioContext {
	constructor(numberOfChannels, numberOfFrames, sampleRate) {
		const pre = making('OfflineAudioContext');
		let ch, len, rate;
		if (arguments.length === 0) throw new TypeError(pre + '1 argument required, but only 0 present.');
		if (arguments.length === 1) {
			const v = numberOfChannels;
			if (v != null && typeof v !== 'object' && typeof v !== 'function') throw new TypeError(pre + 'Overload resolution failed.');
			const o = dict(pre, 'OfflineAudioContextOptions', v, [
				['length', asUlong, undefined, true],
				['numberOfChannels', asUlong, 1],
				['renderSizeHint', v => v, 'default'],
				['sampleRate', asFloat, undefined, true],
			]);
			[ch, len, rate] = [o.numberOfChannels, o.length, o.sampleRate];
		} else if (arguments.length === 2) {
			throw new TypeError(pre + 'Overload resolution failed.');
		} else [ch, len, rate] = [ulong(numberOfChannels), ulong(numberOfFrames), float(sampleRate, pre)];
		if (len < 1) throw new DOMException(pre + `The number of frames provided (${len}) is less than the minimum bound (1).`, 'NotSupportedError');
		if (ch < 1 || ch > maxChannels)
			throw new DOMException(pre + `The number of channels provided (${ch}) is outside the range [1, ${maxChannels}].`, 'NotSupportedError');
		if (!(rate >= minRate && rate <= maxRate))
			throw new DOMException(pre + `The sampleRate provided (${number(rate)}) is outside the range [${minRate}, ${maxRate}].`, 'NotSupportedError');
		super(made, { channels: ch, length: len, rate, offline: true });
		ctx(this).channels = ch;
	}
	get length() { return ctx(this).length; }
	startRendering() {
		const c = ctx(this);
		const pre = exec('startRendering', 'OfflineAudioContext');
		if (c.state === 'closed') return Promise.reject(new DOMException(pre + 'cannot call startRendering on an OfflineAudioContext in a stopped state.', 'InvalidStateError'));
		if (c.state !== 'suspended') return Promise.reject(new DOMException(pre + `cannot startRendering when an OfflineAudioContext is ${c.state}`, 'InvalidStateError'));
		if (c.started) return Promise.reject(new DOMException(pre + 'cannot call startRendering more than once', 'InvalidStateError'));
		if (c.channels * c.length > maxSamples)
			return Promise.reject(new DOMException(pre + `startRendering failed to create AudioBuffer(${c.channels}, ${c.length}, ${number(c.rate)})`, 'NotSupportedError'));
		c.started = true;
		setState(c, 'running');
		const p = new Promise((resolve, reject) => { c.complete = { resolve, reject }; });
		render(c);
		return p;
	}
	suspend(suspendTime) {
		const c = ctx(this);
		const pre = exec('suspend', 'OfflineAudioContext');
		if (arguments.length < 1) return Promise.reject(new TypeError(pre + '1 argument required, but only 0 present.'));
		let when;
		try { when = double(suspendTime, pre); } catch (e) { return Promise.reject(e); }
		const bad = m => Promise.reject(new DOMException(pre + m, 'InvalidStateError'));
		if (c.state === 'closed') return bad('the rendering is already finished');
		if (when < 0) return bad(`negative suspend time (${number(when)}) is not allowed`);
		const duration = Math.fround(c.length / c.rate);
		if (duration <= when)
			return bad(`cannot schedule a suspend at ${when} seconds because it is greater than or equal to the total render duration of ${c.length} frames (${duration} seconds)`);
		let frame = Math.trunc(when * c.rate);
		frame = quantum * Math.ceil(frame / quantum);
		const now = h.waFrame(c.id);
		if (frame < now)
			return bad(`suspend(${number(when)}) failed to suspend at frame ${frame} because it is earlier than the current frame of ${Math.min(now, c.length)} (${number(Math.min(now / c.rate, c.length / c.rate))} seconds)`);
		if (c.suspends.has(frame)) return bad(`cannot schedule more than one suspend at frame ${frame} (${number(when)} seconds)`);
		return new Promise(resolve => {
			c.suspends.set(frame, resolve);
			h.waSuspend(c.id, frame);
		});
	}
	resume() {
		const c = ctx(this);
		const pre = exec('resume', 'OfflineAudioContext');
		if (!c.started) return Promise.reject(new DOMException(pre + 'cannot resume an offline context that has not started', 'InvalidStateError'));
		if (c.state === 'closed') return Promise.reject(new DOMException(pre + 'cannot resume a closed offline context', 'InvalidStateError'));
		if (c.state === 'running') return Promise.resolve();
		setState(c, 'running');
		render(c);
		return Promise.resolve();
	}
}
api.eventHandlers(OfflineAudioContext.prototype, ['complete']);

// render is Chrome's rendering thread, which runs ahead of the page: it
// renders a task's worth of c and goes on in another task, or posts the
// tasks of a suspend or of the end.
function render(c) {
	const [stop, frame, ended, events] = h.waRender(c.id);
	for (const id of ended ?? []) {
		const n = c.sources?.get(id);
		c.sources?.delete(id);
		if (n) task(() => api.fireNative(n, new g.Event('ended')));
	}
	// ScriptProcessorHandler::Process waits on an OfflineAudioContext for
	// each audioprocess event it posts.
	for (const [id, index] of events ?? []) task(() => processEvent(c, id, index));
	if (stop === 2 || stop === 3) task(() => render(c));
	else if (stop === 1) task(() => {
		const resolve = c.suspends.get(frame);
		c.suspends.delete(frame);
		setState(c, 'suspended');
		if (resolve) resolve();
	});
	else task(() => complete(c));
}

// processEvent is ScriptProcessorHandler::FireProcessEvent and
// ScriptProcessorNode::DispatchEvent: the node's input buffer index
// copied into the event's inputBuffer, its outputBuffer cleared, and
// what that holds after the event copied into its output buffer index.
// The event's buffers are the same each time, but for one detached.
function processEvent(c, id, index) {
	const n = c.processors.get(id);
	if (!n) return;
	const s = nodeOf(n);
	const fresh = (b, ch) => b && of(AudioBuffer, b).channels.some(a => a.length === 0) ? newBuffer('', ch, s.bufferSize, c.rate) : b;
	s.input = fresh(s.input, s.inChannels);
	const playbackTime = (h.waFrame(c.id) + s.bufferSize) / c.rate;
	h.waOp(s.id, 'scriptIn', index, s.input ? bufferID(s.input) : 0, s.output ? bufferID(s.output) : 0);
	const e = Reflect.construct(g.Event, ['audioprocess', { bubbles: true }], AudioProcessingEvent);
	state(AudioProcessingEvent).set(e, { inputBuffer: s.input, outputBuffer: s.output, playbackTime });
	api.fireNative(n, e);
	s.output = fresh(s.output, s.outChannels);
	if (s.output) h.waOp(s.id, 'scriptOut', index, bufferID(s.output));
}

// complete is OfflineAudioContext::FireCompletionEvent.
function complete(c) {
	setState(c, 'closed');
	const b = Object.create(AudioBuffer.prototype);
	state(AudioBuffer).set(b, { id: 0, rate: c.rate, length: c.length, channels: h.waRendered(c.id).map(ab => new Float32Array(ab)) });
	api.fireNative(c.self, new OfflineAudioCompletionEvent('complete', { renderedBuffer: b }));
	c.complete.resolve(b);
	c.started = false;
}

class AudioSinkInfo {
	constructor(key) { if (key !== made) illegal('AudioSinkInfo'); }
	get type() { return of(AudioSinkInfo, this).type; }
}

class OfflineAudioCompletionEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('OfflineAudioCompletionEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'OfflineAudioCompletionEventInit', eventInitDict, [
			['renderedBuffer', asOf(AudioBuffer, 'AudioBuffer'), undefined, true],
		]);
		super(type, eventInitDict);
		state(OfflineAudioCompletionEvent).set(this, o);
	}
	get renderedBuffer() { return of(OfflineAudioCompletionEvent, this).renderedBuffer; }
}

class AudioProcessingEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('AudioProcessingEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'AudioProcessingEventInit', eventInitDict, [
			['inputBuffer', asOf(AudioBuffer, 'AudioBuffer'), undefined, true],
			['outputBuffer', asOf(AudioBuffer, 'AudioBuffer'), undefined, true],
			['playbackTime', asDouble, undefined, true],
		]);
		super(type, eventInitDict);
		state(AudioProcessingEvent).set(this, o);
	}
	get playbackTime() { return of(AudioProcessingEvent, this).playbackTime; }
	get inputBuffer() { return of(AudioProcessingEvent, this).inputBuffer; }
	get outputBuffer() { return of(AudioProcessingEvent, this).outputBuffer; }
}

// ── AudioBuffer ────────────────────────────────────────────────────────

function newBuffer(pre, ch, len, rate, factory, b = Object.create(AudioBuffer.prototype)) {
	if (ch < 1 || ch > maxChannels)
		throw new DOMException(pre + `The number of channels provided (${ch}) is outside the range [1, ${maxChannels}].`, 'NotSupportedError');
	if (!(rate >= minRate && rate <= maxRate))
		throw new DOMException(pre + `The sample rate provided (${number(rate)}) is outside the range [${minRate}, ${maxRate}].`, 'NotSupportedError');
	if (len < 1)
		throw new DOMException(pre + `The number of frames provided (${len}) is less than ${factory ? 'or equal to ' : ''}the minimum bound (${factory ? 0 : 1}).`, 'NotSupportedError');
	if (ch * len > maxSamples)
		throw new DOMException(pre + `createBuffer(${ch}, ${len}, ${number(rate)}) failed.`, 'NotSupportedError');
	const [id, abs] = h.waBuffer(ch, len, rate);
	state(AudioBuffer).set(b, { id, rate, length: len, channels: abs.map(ab => new Float32Array(ab)) });
	handles.register(b, id);
	return b;
}
// bufferID is the host's id of b, which a rendered buffer has not got
// until a node takes it.
function bufferID(b) {
	const s = of(AudioBuffer, b);
	if (!s.id) {
		const [id, abs] = h.waBuffer(s.channels.length, s.length, s.rate);
		abs.forEach((ab, i) => new Float32Array(ab).set(s.channels[i]));
		s.channels = abs.map(ab => new Float32Array(ab));
		s.id = id;
		handles.register(b, id);
	}
	return s.id;
}

class AudioBuffer {
	constructor(options) {
		const pre = making('AudioBuffer');
		required(pre, 1, arguments.length);
		const o = dict(pre, 'AudioBufferOptions', options, [
			['length', asUlong, undefined, true],
			['numberOfChannels', asUlong, 1],
			['sampleRate', asFloat, undefined, true],
		]);
		newBuffer(pre, o.numberOfChannels, o.length, o.sampleRate, false, this);
	}
	get length() { return of(AudioBuffer, this).length; }
	get duration() {
		const s = of(AudioBuffer, this);
		return s.length / s.rate;
	}
	get sampleRate() { return of(AudioBuffer, this).rate; }
	get numberOfChannels() { return of(AudioBuffer, this).channels.length; }
	getChannelData(channelIndex) {
		const s = of(AudioBuffer, this);
		const pre = exec('getChannelData', 'AudioBuffer');
		required(pre, 1, arguments.length);
		const i = ulong(channelIndex);
		if (i >= s.channels.length)
			throw new DOMException(pre + `channel index (${i}) exceeds number of channels (${s.channels.length})`, 'IndexSizeError');
		return s.channels[i];
	}
	copyFromChannel(destination, channelNumber, bufferOffset = 0) {
		const s = of(AudioBuffer, this);
		const pre = exec('copyFromChannel', 'AudioBuffer');
		required(pre, 2, arguments.length);
		view(destination, 'Float32Array', pre, 1);
		const ch = ulong(channelNumber), off = ulong(bufferOffset);
		if (ch >= s.channels.length)
			throw new DOMException(pre + `The channelNumber provided (${ch}) is outside the range [0, ${s.channels.length - 1}].`, 'IndexSizeError');
		if (off >= s.length) return;
		const src = s.channels[ch];
		const n = Math.min(s.length - off, destination.length);
		for (let i = 0; i < n; i++) destination[i] = src[off + i];
	}
	copyToChannel(source, channelNumber, bufferOffset = 0) {
		const s = of(AudioBuffer, this);
		const pre = exec('copyToChannel', 'AudioBuffer');
		required(pre, 2, arguments.length);
		view(source, 'Float32Array', pre, 1);
		const ch = ulong(channelNumber), off = ulong(bufferOffset);
		if (ch >= s.channels.length)
			throw new DOMException(pre + `The channelNumber provided (${ch}) is outside the range [0, ${s.channels.length - 1}].`, 'IndexSizeError');
		if (off >= s.length) return;
		const dst = s.channels[ch];
		const n = Math.min(s.length - off, source.length);
		for (let i = 0; i < n; i++) dst[off + i] = source[i];
	}
}

// ── AudioParam ─────────────────────────────────────────────────────────

function param(c, [id, def, min, max, audioRate, fixed, name]) {
	const p = Object.create(AudioParam.prototype);
	state(AudioParam).set(p, { c, id, def, min, max, rate: audioRate ? 'a-rate' : 'k-rate', fixed, name });
	handles.register(p, id);
	return p;
}
const paramOp = (p, op, args) => {
	const s = of(AudioParam, p);
	const pre = exec(op, 'AudioParam');
	call(pre, h.waParam(s.id, op, ...args));
	return p;
};

class AudioParam {
	constructor(key) { if (key !== made) illegal('AudioParam'); }
	get value() { return h.waParam(of(AudioParam, this).id, 'value'); }
	set value(v) {
		const s = of(AudioParam, this);
		const pre = setting('value', 'AudioParam');
		call(pre, h.waParam(s.id, 'setValue', float(v, pre)));
	}
	get automationRate() { return of(AudioParam, this).rate; }
	set automationRate(v) {
		const s = of(AudioParam, this);
		const r = String(v);
		if (r !== 'a-rate' && r !== 'k-rate') return;
		if (s.fixed)
			throw new DOMException(setting('automationRate', 'AudioParam') + `${s.name}.automationRate is fixed and cannot be changed to "${r}"`, 'InvalidStateError');
		s.rate = r;
		h.waParam(s.id, 'rate', r === 'a-rate');
	}
	get defaultValue() { return of(AudioParam, this).def; }
	get minValue() { return of(AudioParam, this).min; }
	get maxValue() { return of(AudioParam, this).max; }
	setValueAtTime(value, time) {
		of(AudioParam, this);
		const pre = exec('setValueAtTime', 'AudioParam');
		required(pre, 2, arguments.length);
		return paramOp(this, 'setValueAtTime', [float(value, pre), double(time, pre)]);
	}
	linearRampToValueAtTime(value, time) {
		of(AudioParam, this);
		const pre = exec('linearRampToValueAtTime', 'AudioParam');
		required(pre, 2, arguments.length);
		return paramOp(this, 'linearRampToValueAtTime', [float(value, pre), double(time, pre)]);
	}
	exponentialRampToValueAtTime(value, time) {
		of(AudioParam, this);
		const pre = exec('exponentialRampToValueAtTime', 'AudioParam');
		required(pre, 2, arguments.length);
		return paramOp(this, 'exponentialRampToValueAtTime', [float(value, pre), double(time, pre)]);
	}
	setTargetAtTime(target, time, timeConstant) {
		of(AudioParam, this);
		const pre = exec('setTargetAtTime', 'AudioParam');
		required(pre, 3, arguments.length);
		return paramOp(this, 'setTargetAtTime', [float(target, pre), double(time, pre), double(timeConstant, pre)]);
	}
	setValueCurveAtTime(values, time, duration) {
		of(AudioParam, this);
		const pre = exec('setValueCurveAtTime', 'AudioParam');
		required(pre, 3, arguments.length);
		const curve = new Float32Array(sequence(values, pre, float));
		return paramOp(this, 'setValueCurveAtTime', [curve, double(time, pre), double(duration, pre)]);
	}
	cancelScheduledValues(cancelTime) {
		of(AudioParam, this);
		const pre = exec('cancelScheduledValues', 'AudioParam');
		required(pre, 1, arguments.length);
		return paramOp(this, 'cancelScheduledValues', [double(cancelTime, pre)]);
	}
	cancelAndHoldAtTime(cancelTime) {
		of(AudioParam, this);
		const pre = exec('cancelAndHoldAtTime', 'AudioParam');
		required(pre, 1, arguments.length);
		return paramOp(this, 'cancelAndHoldAtTime', [double(cancelTime, pre)]);
	}
}

class AudioParamMap {
	constructor(key) { if (key !== made) illegal('AudioParamMap'); }
	get size() { return of(AudioParamMap, this).size; }
	entries() { return of(AudioParamMap, this).entries(); }
	forEach(callback, thisArg) {
		const m = of(AudioParamMap, this);
		if (typeof callback !== 'function') throw new TypeError(exec('forEach', 'AudioParamMap') + "The callback provided as parameter 1 is not a function.");
		for (const [k, v] of m) callback.call(thisArg, v, k, this);
	}
	get(key) { return of(AudioParamMap, this).get(String(key)); }
	has(key) { return of(AudioParamMap, this).has(String(key)); }
	keys() { return of(AudioParamMap, this).keys(); }
	values() { return of(AudioParamMap, this).values(); }
}
Object.defineProperty(AudioParamMap.prototype, Symbol.iterator, { configurable: true, writable: true, value: AudioParamMap.prototype.entries });

// at sets each of ps to the value of vs at the context's current time,
// as setPosition and setOrientation do.
function at(ps, vs) {
	ps.forEach((p, i) => {
		const s = of(AudioParam, p);
		const now = s.c.offline ? h.waFrame(s.c.id) / s.c.rate : 0;
		h.waParam(s.id, 'setValueAtTime', vs[i], now);
	});
}

class AudioListener {
	constructor(key) { if (key !== made) illegal('AudioListener'); }
	setPosition(x, y, z) {
		const s = of(AudioListener, this);
		const pre = exec('setPosition', 'AudioListener');
		required(pre, 3, arguments.length);
		at(s.params.slice(0, 3), [x, y, z].map(v => float(v, pre)));
	}
	setOrientation(x, y, z, xUp, yUp, zUp) {
		const s = of(AudioListener, this);
		const pre = exec('setOrientation', 'AudioListener');
		required(pre, 6, arguments.length);
		at(s.params.slice(3), [x, y, z, xUp, yUp, zUp].map(v => float(v, pre)));
	}
}
['positionX', 'positionY', 'positionZ', 'forwardX', 'forwardY', 'forwardZ', 'upX', 'upY', 'upZ'].forEach((k, i) =>
	Object.defineProperty(AudioListener.prototype, k, { configurable: true, enumerable: true,
		get: api.accessors({ get [k]() { return of(AudioListener, this).params[i]; } }).get }));

class PeriodicWave {
	constructor(context, options = {}) {
		const pre = making('PeriodicWave');
		required(pre, 1, arguments.length);
		const c = usable(context, pre);
		const o = dict(pre, 'PeriodicWaveOptions', options, [
			['disableNormalization', asBool, false],
			['imag', asFloats, undefined],
			['real', asFloats, undefined],
		]);
		let re = o.real, im = o.imag;
		if (re === undefined && im === undefined) re = im = [0, 0];
		else if (re === undefined) re = im.map(() => 0);
		else if (im === undefined) im = re.map(() => 0);
		makeWave(c, pre, re, im, o.disableNormalization, this);
	}
}
function makeWave(c, pre, re, im, disable, w = Object.create(PeriodicWave.prototype)) {
	if (re.length !== im.length)
		throw new DOMException(pre + `length of real array (${re.length}) and length of imaginary array (${im.length}) must match.`, 'IndexSizeError');
	if (re.length < 2) throw new DOMException(pre + `The length of the real array provided (${re.length}) is less than the minimum bound (2).`, 'IndexSizeError');
	const id = h.waWave(c.id, new Float32Array(re), new Float32Array(im), disable);
	state(PeriodicWave).set(w, { id, c });
	handles.register(w, id);
	return w;
}

// ── AudioNode ──────────────────────────────────────────────────────────

const nodes = new WeakMap();
const nodeOf = n => {
	const s = nodes.get(n);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};

// node gives n, of interface C, the record of the host's node made by
// waNode's result v, and its params.
function node(C, c, v, extra = {}) {
	const n = typeof C === 'function' ? Object.create(C.prototype) : C;
	const [id, ins, outs, count, mode, discrete, ps] = v;
	nodes.set(n, { c, id, ins, outs, count, mode: modes[mode], interp: discrete ? 'discrete' : 'speakers', params: ps.map(p => param(c, p)),
		...extra });
	handles.register(n, id);
	return n;
}
function make(n, c, pre, kind, ...args) {
	return node(n, c, call(pre, h.waNode(c.id, kind, ...args)));
}

// channelRules are, by interface, how its nodes' channel options may
// change, where they differ from AudioNode's.
const pairOnly = (name, what, label = 'channelCount') => ({
	count: (s, v) => (v < 1 || v > 2) && ['NotSupportedError', `The ${label} provided (${v}) is outside the range [1, 2].`],
	mode: (s, v) => v === 'max' && ['NotSupportedError', what],
});
const channelRules = new Map();
function rules(n) {
	for (let p = Object.getPrototypeOf(n); p; p = Object.getPrototypeOf(p)) {
		const r = channelRules.get(p.constructor);
		if (r) return r;
	}
	return {};
}

// options applies AudioNodeOptions o to node n, as its constructor does.
function channelOptions(n, pre, o) {
	if (o.channelCount !== undefined) setCount(n, pre, o.channelCount);
	if (o.channelCountMode !== undefined) setMode(n, pre, o.channelCountMode);
	if (o.channelInterpretation !== undefined) setInterp(n, pre, o.channelInterpretation);
}
const nodeMembers = [
	['channelCount', asUlong, undefined],
	['channelCountMode', asEnum(modes, 'ChannelCountMode'), undefined],
	['channelInterpretation', asEnum(['speakers', 'discrete'], 'ChannelInterpretation'), undefined],
];
// options reads the dictionary name of a node's constructor: AudioNodeOptions'
// members, then its own.
const nodeOptions = (pre, name, init, own) => {
	dict(pre, name, init, []);
	return { ...dict(pre, 'AudioNodeOptions', init, nodeMembers), ...dict(pre, name, init, own) };
};

function setCount(n, pre, v) {
	const s = nodeOf(n);
	const r = rules(n).count?.(s, v);
	if (r) throw new DOMException(pre + r[1], r[0]);
	if (!rules(n).count && (v < 1 || v > maxChannels))
		throw new DOMException(pre + `The channel count provided (${v}) is outside the range [1, ${maxChannels}].`, 'NotSupportedError');
	s.count = v;
	h.waOp(s.id, 'channelCount', v);
}
function setMode(n, pre, v) {
	const s = nodeOf(n);
	const r = rules(n).mode?.(s, v);
	if (r) throw new DOMException(pre + r[1], r[0]);
	s.mode = v;
	h.waOp(s.id, 'channelCountMode', modes.indexOf(v));
}
function setInterp(n, pre, v) {
	const s = nodeOf(n);
	const r = rules(n).interp?.(s, v);
	if (r) throw new DOMException(pre + r[1], r[0]);
	s.interp = v;
	h.waOp(s.id, 'channelInterpretation', v === 'discrete');
}

class AudioNode extends g.EventTarget {
	constructor(key) {
		if (key !== made) illegal('AudioNode');
		super();
	}
	connect(destination, output = 0, input = 0) {
		const s = nodeOf(this);
		const pre = exec('connect', 'AudioNode');
		required(pre, 1, arguments.length);
		const d = nodes.get(destination);
		const p = d ? null : state(AudioParam).get(destination);
		if (!d && !p) throw new TypeError(pre + 'Overload resolution failed.');
		const o = ulong(output);
		if (d) {
			const i = ulong(input);
			if (o >= s.outs) throw new DOMException(pre + `output index (${o}) exceeds number of outputs (${s.outs}).`, 'IndexSizeError');
			if (i >= d.ins) throw new DOMException(pre + `input index (${i}) exceeds number of inputs (${d.ins}).`, 'IndexSizeError');
			if (d.c !== s.c) throw new DOMException(pre + 'cannot connect to an AudioNode belonging to a different audio context.', 'InvalidAccessError');
			if (s.outChannels === 0)
				throw new DOMException(pre + 'cannot connect a ScriptProcessorNode with 0 output channels to any destination node.', 'InvalidAccessError');
			h.waOp(s.id, 'connect', o, d.id, i);
			return destination;
		}
		if (o >= s.outs) throw new DOMException(pre + `output index (${o}) exceeds number of outputs (${s.outs}).`, 'IndexSizeError');
		if (p.c !== s.c) throw new DOMException(pre + 'cannot connect to an AudioParam belonging to a different audio context.', 'InvalidAccessError');
		h.waOp(s.id, 'connectParam', o, p.id);
	}
	disconnect(destinationOrOutput, output, input) {
		const s = nodeOf(this);
		const pre = exec('disconnect', 'AudioNode');
		const outRange = o => {
			if (o >= s.outs)
				throw new DOMException(pre + `The output index provided (${o}) is outside the range [0, ${s.outs - 1}].`, 'IndexSizeError');
		};
		if (arguments.length === 0) {
			h.waOp(s.id, 'disconnect', -1, 0, -1);
			return;
		}
		const d = nodes.get(destinationOrOutput);
		const p = d ? null : state(AudioParam).get(destinationOrOutput);
		if (!d && !p) {
			const o = ulong(destinationOrOutput);
			outRange(o);
			h.waOp(s.id, 'disconnect', o, 0, -1);
			return;
		}
		if (d) {
			if (d.c !== s.c) throw new DOMException(pre + 'cannot disconnect from an AudioNode belonging to a different audio context.', 'InvalidAccessError');
			if (arguments.length === 1) {
				if (!h.waOp(s.id, 'disconnect', -1, d.id, -1))
					throw new DOMException(pre + 'the given destination is not connected.', 'InvalidAccessError');
				return;
			}
			const o = ulong(output);
			outRange(o);
			if (arguments.length === 2) {
				if (!h.waOp(s.id, 'disconnect', o, d.id, -1))
					throw new DOMException(pre + `output (${o}) is not connected to the given destination.`, 'InvalidAccessError');
				return;
			}
			const i = ulong(input);
			if (i >= d.ins)
				throw new DOMException(pre + `The input index provided (${i}) is outside the range [0, ${d.ins - 1}].`, 'IndexSizeError');
			if (!h.waOp(s.id, 'disconnect', o, d.id, i))
				throw new DOMException(pre + `output (${o}) is not connected to the input (${i}) of the destination.`, 'InvalidAccessError');
			return;
		}
		if (p.c !== s.c) throw new DOMException(pre + 'cannot disconnect from an AudioParam belonging to a different audio context.', 'InvalidAccessError');
		if (arguments.length === 1) {
			if (!h.waOp(s.id, 'disconnectParam', -1, p.id))
				throw new DOMException(pre + 'the given AudioParam is not connected.', 'InvalidAccessError');
			return;
		}
		const o = ulong(output);
		outRange(o);
		if (!h.waOp(s.id, 'disconnectParam', o, p.id))
			throw new DOMException(pre + `specified destination AudioParam and node output (${o}) are not connected.`, 'InvalidAccessError');
	}
	get context() { return nodeOf(this).c.self; }
	get numberOfInputs() { return nodeOf(this).ins; }
	get numberOfOutputs() { return nodeOf(this).outs; }
	get channelCount() { return nodeOf(this).count; }
	set channelCount(v) { nodeOf(this); setCount(this, setting('channelCount', 'AudioNode'), ulong(v)); }
	get channelCountMode() { return nodeOf(this).mode; }
	set channelCountMode(v) {
		nodeOf(this);
		const m = String(v);
		if (modes.includes(m)) setMode(this, setting('channelCountMode', 'AudioNode'), m);
	}
	get channelInterpretation() { return nodeOf(this).interp; }
	set channelInterpretation(v) {
		nodeOf(this);
		const m = String(v);
		if (m === 'speakers' || m === 'discrete') setInterp(this, setting('channelInterpretation', 'AudioNode'), m);
	}
}

class AudioScheduledSourceNode extends AudioNode {
	constructor(key) {
		if (key !== made) illegal('AudioScheduledSourceNode');
		super(made);
	}
	start(when = 0) {
		const s = nodeOf(this);
		const pre = exec('start', 'AudioScheduledSourceNode');
		call(pre, h.waOp(s.id, 'start', double(when, pre)));
		source(s, this);
		sourceStarted(s.c);
	}
	stop(when = 0) {
		const s = nodeOf(this);
		const pre = exec('stop', 'AudioScheduledSourceNode');
		call(pre, h.waOp(s.id, 'stop', double(when, pre)));
	}
}
api.eventHandlers(AudioScheduledSourceNode.prototype, ['ended']);
// source has the context fire n's ended event when it ends.
function source(s, n) {
	(s.c.sources ??= new Map()).set(s.id, n);
}

class AudioDestinationNode extends AudioNode {
	constructor(key) {
		if (key !== made) illegal('AudioDestinationNode');
		super(made);
	}
	get maxChannelCount() { return nodeOf(this).c.maxChannels; }
}
channelRules.set(AudioDestinationNode, {
	count: (s, v) => {
		if (s.c.offline) return (v < 1 || v > maxChannels) && ['NotSupportedError', `The channel count provided (${v}) is outside the range [1, ${maxChannels}].`];
		return (v < 1 || v > s.c.maxChannels) && ['IndexSizeError', `The channel count provided (${v}) is outside the range [1, ${s.c.maxChannels}].`];
	},
});

// ctorOf starts a node constructor's work: its context's record, the
// arguments checked.
const ctorOf = (name, context, n) => {
	const pre = making(name);
	required(pre, 1, n);
	return [pre, usable(context, pre)];
};
const params = n => nodeOf(n).params;
const paramAttr = (C, names, at = names.map((_, i) => i)) => names.forEach((k, j) => {
	const i = at[j];
	Object.defineProperty(C.prototype, k, { configurable: true, enumerable: true,
		get: api.accessors({ get [k]() { return params(this)[i]; } }).get });
});
const setParams = (n, o, names) => names.forEach((k, i) => {
	if (o[k] !== undefined) params(n)[i].value = o[k];
});

class GainNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('GainNode', context, arguments.length);
		const o = nodeOptions(pre, 'GainOptions', options, [['gain', asFloat, undefined]]);
		super(made);
		make(this, c, pre, 'gain');
		channelOptions(this, pre, o);
		setParams(this, o, ['gain']);
	}
}
paramAttr(GainNode, ['gain']);

class ConstantSourceNode extends AudioScheduledSourceNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('ConstantSourceNode', context, arguments.length);
		const o = dict(pre, 'ConstantSourceOptions', options, [['offset', asFloat, undefined]]);
		super(made);
		make(this, c, pre, 'constant');
		setParams(this, o, ['offset']);
	}
}
paramAttr(ConstantSourceNode, ['offset']);

const oscTypes = ['sine', 'square', 'sawtooth', 'triangle', 'custom'];
class OscillatorNode extends AudioScheduledSourceNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('OscillatorNode', context, arguments.length);
		const o = nodeOptions(pre, 'OscillatorOptions', options, [
			['detune', asFloat, undefined],
			['frequency', asFloat, undefined],
			['periodicWave', asOf(PeriodicWave, 'PeriodicWave'), undefined],
			['type', asEnum(oscTypes, 'OscillatorType'), 'sine'],
		]);
		if (o.type === 'custom' && !o.periodicWave)
			throw new DOMException(pre + 'A PeriodicWave must be specified if the type is set to "custom"', 'InvalidStateError');
		super(made);
		make(this, c, pre, 'oscillator');
		nodeOf(this).type = 'sine';
		channelOptions(this, pre, o);
		if (o.periodicWave) this.setPeriodicWave(o.periodicWave);
		else if (o.type !== 'sine') this.type = o.type;
		setParams(this, o, ['frequency', 'detune']);
	}
	get type() { return nodeOf(this).type; }
	set type(v) {
		const s = nodeOf(this);
		const t = String(v);
		if (!oscTypes.includes(t)) return;
		if (t === 'custom') {
			throw new DOMException(setting('type', 'OscillatorNode') + "'type' cannot be set directly to 'custom'.  Use setPeriodicWave() to create a custom Oscillator type.", 'InvalidStateError');
		}
		s.type = t;
		h.waOp(s.id, 'oscType', oscTypes.indexOf(t));
	}
	setPeriodicWave(periodicWave) {
		const s = nodeOf(this);
		const pre = exec('setPeriodicWave', 'OscillatorNode');
		required(pre, 1, arguments.length);
		const w = state(PeriodicWave).get(periodicWave);
		if (!w) throw new TypeError(pre + "parameter 1 is not of type 'PeriodicWave'.");
		s.type = 'custom';
		h.waOp(s.id, 'periodicWave', w.id);
	}
}
paramAttr(OscillatorNode, ['frequency', 'detune']);

class AudioBufferSourceNode extends AudioScheduledSourceNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('AudioBufferSourceNode', context, arguments.length);
		const o = dict(pre, 'AudioBufferSourceOptions', options, [
			['buffer', asOf(AudioBuffer, 'AudioBuffer', true), null],
			['detune', asFloat, undefined],
			['loop', asBool, false],
			['loopEnd', asDouble, 0],
			['loopStart', asDouble, 0],
			['playbackRate', asFloat, undefined],
		]);
		super(made);
		make(this, c, pre, 'buffersource');
		Object.assign(nodeOf(this), { buffer: null, loop: false, loopStart: 0, loopEnd: 0 });
		if (o.buffer) this.buffer = o.buffer;
		setParams(this, o, ['playbackRate', 'detune']);
		this.loop = o.loop;
		this.loopStart = o.loopStart;
		this.loopEnd = o.loopEnd;
	}
	get buffer() { return nodeOf(this).buffer; }
	set buffer(v) {
		const s = nodeOf(this);
		const pre = setting('buffer', 'AudioBufferSourceNode');
		if (v !== null && !state(AudioBuffer).has(v)) throw new TypeError(pre + "The provided value is not of type 'AudioBuffer'.");
		if (v !== null && s.bufferSet)
			throw new DOMException(pre + 'Cannot set buffer to non-null after it has been already been set to a non-null buffer', 'InvalidStateError');
		if (v !== null) s.bufferSet = true;
		s.buffer = v;
		h.waOp(s.id, 'buffer', v === null ? 0 : bufferID(v));
	}
	get loop() { return nodeOf(this).loop; }
	set loop(v) {
		const s = nodeOf(this);
		s.loop = !!v;
		h.waOp(s.id, 'loop', s.loop);
	}
	get loopStart() { return nodeOf(this).loopStart; }
	set loopStart(v) {
		const s = nodeOf(this);
		s.loopStart = double(v, setting('loopStart', 'AudioBufferSourceNode'));
		h.waOp(s.id, 'loopStart', s.loopStart);
	}
	get loopEnd() { return nodeOf(this).loopEnd; }
	set loopEnd(v) {
		const s = nodeOf(this);
		s.loopEnd = double(v, setting('loopEnd', 'AudioBufferSourceNode'));
		h.waOp(s.id, 'loopEnd', s.loopEnd);
	}
	start(when = 0, grainOffset, grainDuration) {
		const s = nodeOf(this);
		const pre = exec('start', 'AudioBufferSourceNode');
		const w = double(when, pre);
		const off = grainOffset === undefined ? 0 : double(grainOffset, pre);
		const given = grainDuration !== undefined;
		const d = given ? double(grainDuration, pre) : 0;
		call(pre, h.waOp(s.id, 'startGrain', w, off, d, given));
		source(s, this);
		sourceStarted(s.c);
	}
}
paramAttr(AudioBufferSourceNode, ['playbackRate', 'detune']);

const biquadTypes = ['lowpass', 'highpass', 'bandpass', 'lowshelf', 'highshelf', 'peaking', 'notch', 'allpass'];
// response checks the arrays of getFrequencyResponse.
function response(pre, f, mag, phase) {
	view(f, 'Float32Array', pre, 1);
	view(mag, 'Float32Array', pre, 2);
	view(phase, 'Float32Array', pre, 3);
	const n = f.length;
	if (mag.length !== n)
		throw new DOMException(pre + `The magResponse length provided (${mag.length}) is outside the range [${n}, ${n}].`, 'InvalidAccessError');
	if (phase.length !== n)
		throw new DOMException(pre + `The phaseResponse length provided (${phase.length}) is outside the range [${n}, ${n}].`, 'InvalidAccessError');
}
class BiquadFilterNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('BiquadFilterNode', context, arguments.length);
		const o = nodeOptions(pre, 'BiquadFilterOptions', options, [
			['Q', asFloat, undefined],
			['detune', asFloat, undefined],
			['frequency', asFloat, undefined],
			['gain', asFloat, undefined],
			['type', asEnum(biquadTypes, 'BiquadFilterType'), 'lowpass'],
		]);
		super(made);
		make(this, c, pre, 'biquad');
		nodeOf(this).type = 'lowpass';
		channelOptions(this, pre, o);
		this.type = o.type;
		setParams(this, o, ['frequency', 'Q', 'gain', 'detune']);
	}
	get type() { return nodeOf(this).type; }
	set type(v) {
		const s = nodeOf(this);
		const t = String(v);
		if (!biquadTypes.includes(t)) return;
		s.type = t;
		h.waOp(s.id, 'biquadType', biquadTypes.indexOf(t));
	}
	getFrequencyResponse(frequencyHz, magResponse, phaseResponse) {
		const s = nodeOf(this);
		const pre = exec('getFrequencyResponse', 'BiquadFilterNode');
		required(pre, 3, arguments.length);
		response(pre, frequencyHz, magResponse, phaseResponse);
		h.waOp(s.id, 'biquadResponse', frequencyHz, magResponse, phaseResponse);
	}
}
// BiquadFilterNode's params are made frequency, Q, gain, detune.
paramAttr(BiquadFilterNode, ['frequency', 'detune', 'Q', 'gain'], [0, 3, 1, 2]);

class DynamicsCompressorNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('DynamicsCompressorNode', context, arguments.length);
		const o = nodeOptions(pre, 'DynamicsCompressorOptions', options, [
			['attack', asFloat, undefined],
			['knee', asFloat, undefined],
			['ratio', asFloat, undefined],
			['release', asFloat, undefined],
			['threshold', asFloat, undefined],
		]);
		super(made);
		make(this, c, pre, 'compressor');
		channelOptions(this, pre, o);
		setParams(this, o, ['threshold', 'knee', 'ratio', 'attack', 'release']);
	}
	get reduction() { return h.waOp(nodeOf(this).id, 'reduction'); }
}
paramAttr(DynamicsCompressorNode, ['threshold', 'knee', 'ratio', 'attack', 'release']);
channelRules.set(DynamicsCompressorNode, pairOnly('DynamicsCompressorNode', "The provided value 'max' is not an allowed value for ChannelCountMode"));

class AnalyserNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('AnalyserNode', context, arguments.length);
		const o = nodeOptions(pre, 'AnalyserOptions', options, [
			['fftSize', asUlong, 2048],
			['maxDecibels', asDouble, -30],
			['minDecibels', asDouble, -100],
			['smoothingTimeConstant', asDouble, 0.8],
		]);
		super(made);
		make(this, c, pre, 'analyser');
		Object.assign(nodeOf(this), { fft: 2048, minDb: -100, maxDb: -30, smoothing: 0.8 });
		channelOptions(this, pre, o);
		const s = nodeOf(this);
		call(pre, h.waOp(s.id, 'fftSize', o.fftSize));
		s.fft = o.fftSize;
		call(pre, h.waOp(s.id, 'decibels', o.minDecibels, o.maxDecibels));
		s.minDb = o.minDecibels;
		s.maxDb = o.maxDecibels;
		call(pre, h.waOp(s.id, 'smoothing', o.smoothingTimeConstant));
		s.smoothing = o.smoothingTimeConstant;
	}
	get fftSize() { return nodeOf(this).fft; }
	set fftSize(v) {
		const s = nodeOf(this);
		const n = ulong(v);
		call(setting('fftSize', 'AnalyserNode'), h.waOp(s.id, 'fftSize', n));
		s.fft = n;
	}
	get frequencyBinCount() { return nodeOf(this).fft / 2; }
	get minDecibels() { return nodeOf(this).minDb; }
	set minDecibels(v) {
		const s = nodeOf(this);
		const pre = setting('minDecibels', 'AnalyserNode');
		const d = double(v, pre);
		call(pre, h.waOp(s.id, 'minDecibels', d));
		s.minDb = d;
	}
	get maxDecibels() { return nodeOf(this).maxDb; }
	set maxDecibels(v) {
		const s = nodeOf(this);
		const pre = setting('maxDecibels', 'AnalyserNode');
		const d = double(v, pre);
		call(pre, h.waOp(s.id, 'maxDecibels', d));
		s.maxDb = d;
	}
	get smoothingTimeConstant() { return nodeOf(this).smoothing; }
	set smoothingTimeConstant(v) {
		const s = nodeOf(this);
		const pre = setting('smoothingTimeConstant', 'AnalyserNode');
		const d = double(v, pre);
		call(pre, h.waOp(s.id, 'smoothing', d));
		s.smoothing = d;
	}
	getFloatFrequencyData(array) { analyse(this, 'getFloatFrequencyData', 'Float32Array', 'floatFrequency', arguments.length, array); }
	getByteFrequencyData(array) { analyse(this, 'getByteFrequencyData', 'Uint8Array', 'byteFrequency', arguments.length, array); }
	getFloatTimeDomainData(array) { analyse(this, 'getFloatTimeDomainData', 'Float32Array', 'floatTime', arguments.length, array); }
	getByteTimeDomainData(array) { analyse(this, 'getByteTimeDomainData', 'Uint8Array', 'byteTime', arguments.length, array); }
}
function analyse(n, op, type, what, got, array) {
	const s = nodeOf(n);
	const pre = exec(op, 'AnalyserNode');
	required(pre, 1, got);
	view(array, type, pre, 1);
	h.waOp(s.id, what, array);
}

class StereoPannerNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('StereoPannerNode', context, arguments.length);
		const o = nodeOptions(pre, 'StereoPannerOptions', options, [['pan', asFloat, undefined]]);
		super(made);
		make(this, c, pre, 'stereopanner');
		channelOptions(this, pre, o);
		setParams(this, o, ['pan']);
	}
}
paramAttr(StereoPannerNode, ['pan']);
channelRules.set(StereoPannerNode, pairOnly('StereoPannerNode', "StereoPanner: 'max' is not allowed"));

class ChannelSplitterNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('ChannelSplitterNode', context, arguments.length);
		const o = nodeOptions(pre, 'ChannelSplitterOptions', options, [['numberOfOutputs', asUlong, 6]]);
		const k = o.numberOfOutputs;
		if (k < 1 || k > maxChannels)
			throw new DOMException(pre + `The number of outputs provided (${k}) is outside the range [1, ${maxChannels}].`, 'IndexSizeError');
		super(made);
		make(this, c, pre, 'splitter', k);
		channelOptions(this, pre, o);
	}
}
channelRules.set(ChannelSplitterNode, {
	count: (s, v) => v !== s.outs && ['InvalidStateError', `ChannelSplitter: channelCount cannot be changed from ${s.outs}`],
	mode: (s, v) => v !== 'explicit' && ['InvalidStateError', "ChannelSplitter: channelCountMode cannot be changed from 'explicit'"],
	interp: (s, v) => v !== 'discrete' && ['InvalidStateError', "ChannelSplitter: channelInterpretation cannot be changed from 'discrete'"],
});

class ChannelMergerNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('ChannelMergerNode', context, arguments.length);
		const o = nodeOptions(pre, 'ChannelMergerOptions', options, [['numberOfInputs', asUlong, 6]]);
		const k = o.numberOfInputs;
		if (k < 1 || k > maxChannels)
			throw new DOMException(pre + `The number of inputs provided (${k}) is outside the range [1, ${maxChannels}].`, 'IndexSizeError');
		super(made);
		make(this, c, pre, 'merger', k);
		channelOptions(this, pre, o);
	}
}
channelRules.set(ChannelMergerNode, {
	count: (s, v) => v !== 1 && ['InvalidStateError', 'ChannelMerger: channelCount cannot be changed from 1'],
	mode: (s, v) => v !== 'explicit' && ['InvalidStateError', "ChannelMerger: channelCountMode cannot be changed from 'explicit'"],
});

function makeDelay(context, pre, max, delay, o, n = Object.create(DelayNode.prototype)) {
	const c = usable(context, pre);
	if (!(max > 0 && max < 180))
		throw new DOMException(pre + `The max delay time provided (${number(max)}) is outside the range (0, 180).`, 'NotSupportedError');
	make(n, c, pre, 'delay', max);
	if (o) channelOptions(n, pre, o);
	if (delay !== undefined && delay !== 0) params(n)[0].value = delay;
	return n;
}
class DelayNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre] = ctorOf('DelayNode', context, arguments.length);
		const o = nodeOptions(pre, 'DelayOptions', options, [
			['delayTime', asDouble, 0],
			['maxDelayTime', asDouble, 1],
		]);
		if (!(o.maxDelayTime > 0 && o.maxDelayTime < 180))
			throw new DOMException(pre + `The max delay time provided (${number(o.maxDelayTime)}) is outside the range (0, 180).`, 'NotSupportedError');
		super(made);
		makeDelay(context, pre, o.maxDelayTime, o.delayTime, o, this);
	}
}
paramAttr(DelayNode, ['delayTime']);

const oversamples = ['none', '2x', '4x'];
class WaveShaperNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('WaveShaperNode', context, arguments.length);
		const o = nodeOptions(pre, 'WaveShaperOptions', options, [
			['curve', asFloats, undefined],
			['oversample', asEnum(oversamples, 'OverSampleType'), 'none'],
		]);
		super(made);
		make(this, c, pre, 'waveshaper');
		Object.assign(nodeOf(this), { curve: null, oversample: 'none' });
		channelOptions(this, pre, o);
		if (o.curve) setCurve(this, pre, new Float32Array(o.curve));
		this.oversample = o.oversample;
	}
	get curve() {
		const c = nodeOf(this).curve;
		return c && c.slice();
	}
	set curve(v) {
		const pre = setting('curve', 'WaveShaperNode');
		nodeOf(this);
		if (v !== null && (!ArrayBuffer.isView(v) || typedTag.call(v) !== 'Float32Array'))
			throw new TypeError(pre + "Failed to convert value to 'Float32Array'.");
		if (v !== null) view(v, 'Float32Array', pre, 1);
		setCurve(this, pre, v);
	}
	get oversample() { return nodeOf(this).oversample; }
	set oversample(v) {
		const s = nodeOf(this);
		const t = String(v);
		if (!oversamples.includes(t)) return;
		s.oversample = t;
		h.waOp(s.id, 'oversample', oversamples.indexOf(t));
	}
}
function setCurve(n, pre, v) {
	const s = nodeOf(n);
	if (v !== null && v.length < 2)
		throw new DOMException(pre + `The curve length provided (${v.length}) is less than the minimum bound (2).`, 'InvalidAccessError');
	s.curve = v && v.slice();
	h.waOp(s.id, 'curve', v === null ? null : s.curve);
}

function makeIIR(context, pre, ff, fb, o, n = Object.create(IIRFilterNode.prototype)) {
	const c = usable(context, pre);
	make(n, c, pre, 'iir', new Float64Array(ff), new Float64Array(fb));
	if (o) channelOptions(n, pre, o);
	return n;
}
class IIRFilterNode extends AudioNode {
	constructor(context, options) {
		const pre = making('IIRFilterNode');
		required(pre, 2, arguments.length);
		usable(context, pre);
		const o = nodeOptions(pre, 'IIRFilterOptions', options, [
			['feedback', asDoubles, undefined, true],
			['feedforward', asDoubles, undefined, true],
		]);
		super(made);
		makeIIR(context, pre, o.feedforward, o.feedback, o, this);
	}
	getFrequencyResponse(frequencyHz, magResponse, phaseResponse) {
		const s = nodeOf(this);
		const pre = exec('getFrequencyResponse', 'IIRFilterNode');
		required(pre, 3, arguments.length);
		response(pre, frequencyHz, magResponse, phaseResponse);
		h.waOp(s.id, 'iirResponse', frequencyHz, magResponse, phaseResponse);
	}
}

class ConvolverNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('ConvolverNode', context, arguments.length);
		const o = nodeOptions(pre, 'ConvolverOptions', options, [
			['buffer', asOf(AudioBuffer, 'AudioBuffer', true), undefined],
			['disableNormalization', asBool, false],
		]);
		super(made);
		make(this, c, pre, 'convolver');
		Object.assign(nodeOf(this), { buffer: null, normalize: true });
		channelOptions(this, pre, o);
		this.normalize = !o.disableNormalization;
		if (o.buffer) setConvolver(this, pre, o.buffer);
	}
	get buffer() { return nodeOf(this).buffer; }
	set buffer(v) {
		nodeOf(this);
		const pre = setting('buffer', 'ConvolverNode');
		if (v !== null && !state(AudioBuffer).has(v)) throw new TypeError(pre + "The provided value is not of type 'AudioBuffer'.");
		setConvolver(this, pre, v);
	}
	get normalize() { return nodeOf(this).normalize; }
	set normalize(v) {
		const s = nodeOf(this);
		s.normalize = !!v;
		h.waOp(s.id, 'normalize', s.normalize);
	}
}
function setConvolver(n, pre, b) {
	const s = nodeOf(n);
	call(pre, h.waOp(s.id, 'convolverBuffer', b === null ? 0 : bufferID(b)));
	s.buffer = b;
}
channelRules.set(ConvolverNode, pairOnly('ConvolverNode', "ConvolverNode: channelCountMode cannot be changed to 'max'"));

const panningModels = ['equalpower', 'HRTF'];
const distanceModels = ['linear', 'inverse', 'exponential'];
const pannerSettings = ['refDistance', 'maxDistance', 'rolloffFactor', 'coneInnerAngle', 'coneOuterAngle', 'coneOuterGain'];
class PannerNode extends AudioNode {
	constructor(context, options = {}) {
		const [pre, c] = ctorOf('PannerNode', context, arguments.length);
		const o = nodeOptions(pre, 'PannerOptions', options, [
			['coneInnerAngle', asDouble, 360],
			['coneOuterAngle', asDouble, 360],
			['coneOuterGain', asDouble, 0],
			['distanceModel', asEnum(distanceModels, 'DistanceModelType'), 'inverse'],
			['maxDistance', asDouble, 10000],
			['orientationX', asFloat, undefined],
			['orientationY', asFloat, undefined],
			['orientationZ', asFloat, undefined],
			['panningModel', asEnum(panningModels, 'PanningModelType'), 'equalpower'],
			['positionX', asFloat, undefined],
			['positionY', asFloat, undefined],
			['positionZ', asFloat, undefined],
			['refDistance', asDouble, 1],
			['rolloffFactor', asDouble, 1],
		]);
		super(made);
		make(this, c, pre, 'panner');
		Object.assign(nodeOf(this), { panningModel: 'equalpower', distanceModel: 'inverse', settings: [1, 10000, 1, 360, 360, 0] });
		channelOptions(this, pre, o);
		this.panningModel = o.panningModel;
		this.distanceModel = o.distanceModel;
		setParams(this, o, ['positionX', 'positionY', 'positionZ', 'orientationX', 'orientationY', 'orientationZ']);
		for (const k of pannerSettings) pannerSet(this, pre, k, o[k]);
	}
	get panningModel() { return nodeOf(this).panningModel; }
	set panningModel(v) {
		const s = nodeOf(this);
		const t = String(v);
		if (!panningModels.includes(t)) return;
		s.panningModel = t;
		h.waOp(s.id, 'panningModel', panningModels.indexOf(t));
	}
	get distanceModel() { return nodeOf(this).distanceModel; }
	set distanceModel(v) {
		const s = nodeOf(this);
		const t = String(v);
		if (!distanceModels.includes(t)) return;
		s.distanceModel = t;
		h.waOp(s.id, 'distanceModel', distanceModels.indexOf(t));
	}
	setPosition(x, y, z) {
		nodeOf(this);
		const pre = exec('setPosition', 'PannerNode');
		required(pre, 3, arguments.length);
		at(params(this).slice(0, 3), [x, y, z].map(v => float(v, pre)));
	}
	setOrientation(x, y, z) {
		nodeOf(this);
		const pre = exec('setOrientation', 'PannerNode');
		required(pre, 3, arguments.length);
		at(params(this).slice(3), [x, y, z].map(v => float(v, pre)));
	}
}
function pannerSet(n, pre, k, v) {
	const s = nodeOf(n);
	const i = pannerSettings.indexOf(k);
	call(pre, h.waOp(s.id, 'pannerSetting', i, v));
	s.settings[i] = v;
}
paramAttr(PannerNode, ['positionX', 'positionY', 'positionZ', 'orientationX', 'orientationY', 'orientationZ']);
for (const k of pannerSettings)
	Object.defineProperty(PannerNode.prototype, k, { configurable: true, enumerable: true, ...api.accessors({
		get [k]() { return nodeOf(this).settings[pannerSettings.indexOf(k)]; },
		set [k](v) {
			nodeOf(this);
			const pre = setting(k, 'PannerNode');
			pannerSet(this, pre, k, double(v, pre));
		},
	}) });
channelRules.set(PannerNode, pairOnly('PannerNode', "Panner: 'max' is not allowed"));

// taken is MediaElementAudioSourceNode::Create's test: an element gives
// its audio to one node.
function taken(el, pre) {
	if (shared.load('playback').members.sourceNode(el))
		throw new DOMException(pre + 'HTMLMediaElement already connected previously to a different MediaElementSourceNode.', 'InvalidStateError');
}
class MediaElementAudioSourceNode extends AudioNode {
	constructor(context, options) {
		const pre = making('MediaElementAudioSourceNode');
		required(pre, 2, arguments.length);
		const c = usable(context, pre);
		if (c.offline) throw new TypeError(pre + "parameter 1 is not of type 'AudioContext'.");
		const o = dict(pre, 'MediaElementAudioSourceOptions', options, [
			['mediaElement', (v, at) => {
				if (!(v instanceof g.HTMLMediaElement)) throw new TypeError(at + "Failed to convert value to 'HTMLMediaElement'.");
				return v;
			}, undefined, true],
		]);
		taken(o.mediaElement, pre);
		super(made);
		make(this, c, '', 'elementsrc');
		nodeOf(this).element = o.mediaElement;
		shared.load('playback').members.setSourceNode(o.mediaElement, this, nodeOf(this).id);
	}
	get mediaElement() { return nodeOf(this).element; }
}

class MediaStreamAudioSourceNode extends AudioNode {
	constructor(context, options) {
		const pre = making('MediaStreamAudioSourceNode');
		required(pre, 2, arguments.length);
		const c = usable(context, pre);
		if (c.offline) throw new TypeError(pre + "parameter 1 is not of type 'AudioContext'.");
		const o = dict(pre, 'MediaStreamAudioSourceOptions', options, [
			['mediaStream', (v, at) => {
				if (!(v instanceof g.MediaStream)) throw new TypeError(at + "Failed to convert value to 'MediaStream'.");
				return v;
			}, undefined, true],
		]);
		const tracks = o.mediaStream.getAudioTracks();
		if (tracks.length === 0)
			throw new DOMException(pre + 'MediaStream has no audio track', 'InvalidStateError');
		// MediaStreamAudioSourceNode::Create takes the track of the least
		// id.
		let track = tracks[0];
		for (const t of tracks) if (t.id < track.id) track = t;
		super(made);
		make(this, c, '', 'streamsrc', shared.webAudioTrackOf(track), c.frames / c.rate);
		Object.assign(nodeOf(this), { stream: o.mediaStream, track });
	}
	get mediaStream() { return nodeOf(this).stream; }
}

class MediaStreamAudioDestinationNode extends AudioNode {
	constructor(context, options = {}) {
		const pre = making('MediaStreamAudioDestinationNode');
		required(pre, 1, arguments.length);
		const c = usable(context, pre);
		if (c.offline) throw new TypeError(pre + "parameter 1 is not of type 'AudioContext'.");
		const o = nodeOptions(pre, 'AudioNodeOptions', options, []);
		super(made);
		make(this, c, '', 'streamdest', 2);
		channelOptions(this, pre, o);
		g.MediaStream;
		nodeOf(this).stream = shared.webAudioStream(c.rate, streamAudio(h.waTrack('source', nodeOf(this).id)));
	}
	get stream() { return nodeOf(this).stream; }
}
channelRules.set(MediaStreamAudioDestinationNode, {
	count: (s, v) => (v < 1 || v > 8) && ['NotSupportedError', `The channel count provided (${v}) is outside the range [1, 8].`],
});
// streamAudio is what a MediaStreamAudioDestinationNode's track takes its
// audio from, the host's source id: track gives the host's track of a
// track's component, made as a node first takes audio from it, which
// enabled and stop keep up with the component.
function streamAudio(id) {
	const a = {
		track(comp) {
			if (!comp.audio) {
				comp.audio = h.waTrack('new', id);
				handles.register(comp, comp.audio);
				a.enabled(comp);
				if (!comp.live) a.stop(comp);
			}
			return comp.audio;
		},
		enabled(comp) { if (comp.audio) h.waTrack('enabled', comp.audio, comp.enabled); },
		stop(comp) { if (comp.audio) h.waTrack('stop', comp.audio); },
	};
	handles.register(a, id);
	return a;
}

class ScriptProcessorNode extends AudioNode {
	constructor(key) {
		if (key !== made) illegal('ScriptProcessorNode');
		super(made);
	}
	get bufferSize() { return nodeOf(this).bufferSize; }
}
api.eventHandlers(ScriptProcessorNode.prototype, ['audioprocess']);
channelRules.set(ScriptProcessorNode, {
	count: (s, v) => v !== s.count && ['NotSupportedError', `channelCount cannot be changed from ${s.count} to ${v}`],
	mode: (s, v) => v !== 'explicit' && ['NotSupportedError', `channelCountMode cannot be changed from 'explicit' to '${v}'`],
});

// A Worklet runs none of its modules here: addModule resolves but
// registers no processor, so no AudioWorkletNode can be made.
class Worklet {
	constructor(key) { if (key !== made) illegal('Worklet'); }
	addModule(moduleURL, options = {}) {
		const pre = exec('addModule', 'Worklet');
		if (arguments.length < 1) return Promise.reject(new TypeError(pre + '1 argument required, but only 0 present.'));
		const w = state(AudioWorklet).get(this);
		return new Promise(resolve => task(() => {
			if (w) w.loaded = true;
			resolve();
		}));
	}
}
class AudioWorklet extends Worklet {
	constructor(key) {
		if (key !== made) illegal('AudioWorklet');
		super(made);
	}
}
class AudioWorkletNode extends AudioNode {
	constructor(context, name, options = {}) {
		const pre = making('AudioWorkletNode');
		required(pre, 2, arguments.length);
		const c = usable(context, pre);
		const n = String(name);
		if (!c.worklet || !state(AudioWorklet).get(c.worklet).loaded)
			throw new DOMException(pre + 'AudioWorkletNode cannot be created: AudioWorklet does not have a valid AudioWorkletGlobalScope. Load a script via audioWorklet.addModule() first.', 'InvalidStateError');
		throw new DOMException(pre + `AudioWorkletNode cannot be created: The node name '${n}' is not defined in AudioWorkletGlobalScope.`, 'InvalidStateError');
	}
	get parameters() { return nodeOf(this).parameters; }
	get port() { return nodeOf(this).port; }
}
api.eventHandlers(AudioWorkletNode.prototype, ['processorerror']);

return {
	BaseAudioContext, AudioContext, OfflineAudioContext, AudioNode, AudioScheduledSourceNode, AudioParam, AudioParamMap,
	AudioBuffer, AudioBufferSourceNode, AudioDestinationNode, AudioListener, AnalyserNode, BiquadFilterNode, ChannelMergerNode,
	ChannelSplitterNode, ConstantSourceNode, ConvolverNode, DelayNode, DynamicsCompressorNode, GainNode, IIRFilterNode,
	MediaElementAudioSourceNode, MediaStreamAudioDestinationNode, MediaStreamAudioSourceNode, OscillatorNode, PannerNode,
	PeriodicWave, ScriptProcessorNode, StereoPannerNode, WaveShaperNode, AudioWorklet, AudioWorkletNode, AudioProcessingEvent,
	OfflineAudioCompletionEvent, AudioSinkInfo, Worklet,
};
})
