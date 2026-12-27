// Media Source Extensions, as Chrome has them: MediaSource, SourceBuffer
// and SourceBufferList, whose byte streams the host parses and buffers
// (media/msedemux.go, through js/mse.go), and what a media element that
// plays a MediaSource asks of it (js/web/playback.js).
(function (h, g, api, shared) {
'use strict';
const { DOMException, QuotaExceededError, needs, setTimer } = api;
const made = Symbol();
const task = fn => setTimer(fn, 0, [], false);
// mimeOf is ContentType::GetType: the type without its parameters.
const mimeOf = t => t.trim().split(';')[0].trim();

const removedMessage = 'This SourceBuffer has been removed from the parent media source.';
const updatingMessage = "This SourceBuffer is still processing an 'appendBuffer' or 'remove' operation.";
const notOpen = "The MediaSource's readyState is not 'open'.";
const anyUpdating = "The 'updating' attribute is true on one or more of this MediaSource's SourceBuffers.";

const invalid = (m, what, iface = 'SourceBuffer') => new DOMException(`${what} '${iface}': ${m}`, 'InvalidStateError');
const exec = op => `Failed to execute '${op}' on`;
const setting = attr => `Failed to set the '${attr}' property on`;

// The element hooks playback.js gives, once it has loaded.
const element = () => shared.mseElement;

// ── SourceBufferList ───────────────────────────────────────────────────

const lists = new WeakMap();
const list = l => {
	const a = lists.get(l);
	if (!a) throw new TypeError('Illegal invocation');
	return a;
};
class SourceBufferList extends g.EventTarget {
	constructor(key) {
		if (key !== made) api.illegal('SourceBufferList');
		super();
		lists.set(this, []);
	}
	get length() { return list(this).length; }
}
api.eventHandlers(SourceBufferList.prototype, ['addsourcebuffer', 'removesourcebuffer']);

// setItems makes l's items a, as its indexed properties.
function setItems(l, a) {
	const old = list(l);
	for (let i = a.length; i < old.length; i++) delete l[i];
	lists.set(l, a);
	a.forEach((sb, i) => Object.defineProperty(l, i, { value: sb, enumerable: true, configurable: true }));
}
const listEvent = (l, type) => task(() => api.fireNative(l, new g.Event(type)));
function listRemove(l, sb) {
	const a = list(l);
	if (!a.includes(sb)) return false;
	setItems(l, a.filter(x => x !== sb));
	listEvent(l, 'removesourcebuffer');
	return true;
}
// listClear is SourceBufferList::Clear, which fires removesourcebuffer
// even for an empty list.
function listClear(l) {
	setItems(l, []);
	listEvent(l, 'removesourcebuffer');
}

// ── MediaSource ─────────────────────────────────────────────────────────

const sources = new WeakMap();
const source = ms => {
	const s = sources.get(ms);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};

class MediaSource extends g.EventTarget {
	constructor() {
		if (!new.target) throw new TypeError("Failed to construct 'MediaSource': Please use the 'new' operator, this DOM object constructor cannot be called as a function.");
		super();
		sources.set(this, { state: 'closed', buffers: new SourceBufferList(made), active: new SourceBufferList(made), id: 0, el: null, live: null });
	}
	static isTypeSupported(type) {
		needs(`'isTypeSupported' on 'MediaSource'`, 1, arguments.length, true);
		return h.mseSupported(String(type));
	}
	static get canConstructInDedicatedWorker() { return true; }
	get sourceBuffers() { return source(this).buffers; }
	get activeSourceBuffers() { return source(this).active; }
	get readyState() { return source(this).state; }
	get duration() { return duration(source(this)); }
	set duration(v) {
		const s = source(this);
		v = +v;
		const pre = setting('duration');
		if (Number.isNaN(v)) throw new TypeError(`${pre} 'MediaSource': The duration is not a number.`);
		if (v < 0) throw new TypeError(`${pre} 'MediaSource': The duration provided (${v}) is less than the minimum bound (0).`);
		if (s.state !== 'open') throw invalid(notOpen, pre, 'MediaSource');
		if (updating(s)) throw invalid(anyUpdating, pre, 'MediaSource');
		durationChange(s, v, pre);
	}
	addSourceBuffer(type) {
		needs(`'addSourceBuffer' on 'MediaSource'`, 1, arguments.length, true);
		const s = source(this);
		type = String(type);
		const pre = exec('addSourceBuffer');
		if (type === '') throw new TypeError(`${pre} 'MediaSource': The type provided is empty`);
		if (!h.mseSupported(type)) throw new DOMException(`${pre} 'MediaSource': The type provided ('${type}') is unsupported.`, 'NotSupportedError');
		if (s.state !== 'open') throw invalid(notOpen, pre, 'MediaSource');
		const added = h.mseAdd(s.id, type);
		if (!added) throw new DOMException(`${pre} 'MediaSource': The type provided ('${mimeOf(type)}') is not supported for SourceBuffer creation.`, 'NotSupportedError');
		const [id, gen] = added;
		const sb = new SourceBuffer(made, this, id, gen);
		setItems(s.buffers, [...list(s.buffers), sb]);
		listEvent(s.buffers, 'addsourcebuffer');
		return sb;
	}
	removeSourceBuffer(sb) {
		needs(`'removeSourceBuffer' on 'MediaSource'`, 1, arguments.length, true);
		const s = source(this);
		const pre = exec('removeSourceBuffer');
		const b = buffers.get(sb);
		if (!b) throw new TypeError(`${pre} 'MediaSource': parameter 1 is not of type 'SourceBuffer'.`);
		if (!list(s.buffers).includes(sb)) throw new DOMException(`${pre} 'MediaSource': The SourceBuffer provided is not contained in this MediaSource.`, 'NotFoundError');
		abortIfUpdating(sb, b);
		listRemove(s.active, sb);
		listRemove(s.buffers, sb);
		removed(sb, b);
	}
	endOfStream(error = undefined) {
		const pre = exec('endOfStream');
		if (error !== undefined) {
			error = String(error);
			if (error !== 'network' && error !== 'decode')
				throw new TypeError(`${pre} 'MediaSource': The provided value '${error}' is not a valid enum value of type EndOfStreamError.`);
		}
		const s = source(this);
		if (s.state !== 'open') throw invalid(notOpen, pre, 'MediaSource');
		if (updating(s)) throw invalid(anyUpdating, pre, 'MediaSource');
		endOfStream(s, error ?? '');
	}
	setLiveSeekableRange(start, end) {
		needs(`'setLiveSeekableRange' on 'MediaSource'`, 2, arguments.length, true);
		const s = source(this);
		const pre = exec('setLiveSeekableRange');
		start = +start, end = +end;
		if (!Number.isFinite(start) || !Number.isFinite(end)) throw new TypeError(`${pre} 'MediaSource': The provided double value is non-finite.`);
		if (s.state !== 'open') throw invalid(notOpen, pre, 'MediaSource');
		if (start < 0 || start > end)
			throw new TypeError(`${pre} 'MediaSource': The start provided (${start}) is outside the range (0, ${end}).`);
		s.live = [start, end];
	}
	clearLiveSeekableRange() {
		const s = source(this);
		if (s.state !== 'open') throw invalid(notOpen, exec('clearLiveSeekableRange'), 'MediaSource');
		s.live = null;
	}
}
api.eventHandlers(MediaSource.prototype, ['sourceopen', 'sourceended', 'sourceclose']);

const duration = s => s.state === 'closed' ? NaN : h.mseDuration(s.id);
const updating = s => list(s.buffers).some(sb => buffers.get(sb).updating);
const msEvent = (ms, type) => task(() => api.fireNative(ms, new g.Event(type)));

// setState is MediaSource::SetReadyState with OnReadyStateChange.
function setState(s, next) {
	const old = s.state;
	if (old === next) return;
	s.state = next;
	const ms = s.ms;
	if (next === 'open') return msEvent(ms, 'sourceopen');
	if (old === 'open' && next === 'ended') return msEvent(ms, 'sourceended');
	listClear(s.active);
	for (const sb of list(s.buffers)) removed(sb, buffers.get(sb));
	listClear(s.buffers);
	if (s.id) h.mseFree(s.id);
	s.id = 0;
	s.el = null;
	s.live = null;
	msEvent(ms, 'sourceclose');
}

function openIfEnded(s) {
	if (s.state !== 'ended') return;
	setState(s, 'open');
	h.mseUnmarkEndOfStream(s.id);
}

// durationChange is MediaSource::DurationChangeAlgorithm.
function durationChange(s, v, pre) {
	if (v === duration(s)) return;
	let highest = 0;
	for (const sb of list(s.buffers)) highest = Math.max(highest, h.mseHighest(buffers.get(sb).id));
	if (v < highest)
		throw invalid('Setting duration below highest presentation timestamp of any buffered coded frames is disallowed. Instead, first do asynchronous remove(newDuration, oldDuration) on all sourceBuffers, where newDuration < oldDuration.', pre, 'MediaSource');
	h.mseSetDuration(s.id, v);
	if (s.el) element().duration(s.el, v);
}

// endOfStream is MediaSource::EndOfStreamAlgorithm: the demuxer has all
// its data, or errs.
function endOfStream(s, error) {
	setState(s, 'ended');
	const ok = h.mseEndOfStream(s.id, error);
	if (error === '' && s.el) element().duration(s.el, duration(s));
	if (!ok) pipelineError(s);
	else pipeline(s, false, true, true);
}

// pipeline tells s's element, in a task as Chrome's pipeline does, what
// came of the demuxer: its metadata, a new duration, new data.
function pipeline(s, metadata, grew, data) {
	const el = s.el, id = s.id;
	task(() => {
		if (s.el !== el || s.id !== id || !el) return;
		const e = element();
		if (metadata) e.metadata(el);
		if (grew) e.pipelineDuration(el);
		if (data && !metadata) e.update(el);
	});
}
function pipelineError(s) {
	const el = s.el, id = s.id;
	task(() => {
		if (s.el !== el || s.id !== id || !el) return;
		element().failed(el, h.mseError(id));
	});
}

// What playback.js asks of the MediaSource an element plays.
shared.mseIs = v => sources.has(v);
shared.mediaSources ??= new Map();
// mseAttach is StartAttachingToMediaElement then the demuxer's opening:
// false for a MediaSource another element has, or had and did not close.
shared.mseAttach = (ms, el) => {
	const s = source(ms);
	if (s.state !== 'closed' || s.el) return false;
	s.ms = ms;
	s.el = el;
	s.id = h.mseNew();
	setState(s, 'open');
	return true;
};
shared.mseDetach = ms => setState(source(ms), 'closed');
shared.mseDuration = ms => duration(source(ms));
shared.mseEnded = ms => source(ms).state === 'ended';
shared.mseMedia = ms => h.mseMedia(source(ms).id);
shared.mseId = ms => source(ms).id;
shared.mseBuffered = ms => {
	const s = source(ms);
	if (s.state === 'closed') return [];
	return pairs(h.mseRanges(list(s.active).map(sb => buffers.get(sb).id), s.state === 'ended'));
};
// mseSeekable is MediaSource::SeekableInternal.
shared.mseSeekable = ms => {
	const s = source(ms);
	const d = duration(s);
	if (Number.isNaN(d)) return [];
	if (d !== Infinity) return [[0, d]];
	const b = shared.mseBuffered(ms);
	if (s.live) return b.length ? [[Math.min(s.live[0], b[0][0]), Math.max(s.live[1], b[b.length - 1][1])]] : [[...s.live]];
	return b.length ? [[0, b[b.length - 1][1]]] : [];
};
const pairs = f => {
	const out = [];
	for (let i = 0; i + 1 < f.length; i += 2) out.push([f[i], f[i + 1]]);
	return out;
};

// ── SourceBuffer ────────────────────────────────────────────────────────

const buffers = new WeakMap();
const buffer = sb => {
	const b = buffers.get(sb);
	if (!b) throw new TypeError('Illegal invocation');
	return b;
};

class SourceBuffer extends g.EventTarget {
	constructor(key, ms, id, gen) {
		if (key !== made) api.illegal('SourceBuffer');
		super();
		buffers.set(this, { s: source(ms), id, gen, mode: gen ? 'sequence' : 'segments', updating: false, removed: false,
			start: 0, end: Infinity, pending: 0, removing: false, events: new Set(), active: false });
	}
	get mode() { return buffer(this).mode; }
	set mode(v) {
		const b = buffer(this);
		v = String(v);
		if (v !== 'segments' && v !== 'sequence') return;
		const pre = setting('mode');
		removedOrUpdating(b, pre);
		if (v === 'segments' && b.gen)
			throw new TypeError(`${pre} 'SourceBuffer': The mode value provided (segments) is invalid for a byte stream format that uses generated timestamps.`);
		openIfEnded(b.s);
		if (h.mseParsing(b.id))
			throw invalid("The mode may not be set while the SourceBuffer's append state is 'PARSING_MEDIA_SEGMENT'.", pre);
		h.mseSequence(b.id, v === 'sequence');
		b.mode = v;
	}
	get updating() { return buffer(this).updating; }
	get buffered() {
		const b = buffer(this);
		if (b.removed) throw invalid(removedMessage, "Failed to read the 'buffered' property from");
		return api.timeRanges(pairs(h.mseBuffered(b.id)));
	}
	get timestampOffset() {
		const b = buffer(this);
		return b.removed ? 0 : h.mseOffset(b.id);
	}
	set timestampOffset(v) {
		const b = buffer(this);
		const pre = setting('timestampOffset');
		v = +v;
		if (!Number.isFinite(v)) throw new TypeError(`${pre} 'SourceBuffer': The provided double value is non-finite.`);
		removedOrUpdating(b, pre);
		openIfEnded(b.s);
		if (h.mseParsing(b.id))
			throw invalid("The timestamp offset may not be set while the SourceBuffer's append state is 'PARSING_MEDIA_SEGMENT'.", pre);
		h.mseSetOffset(b.id, v);
	}
	get appendWindowStart() { return buffer(this).start; }
	set appendWindowStart(v) {
		const b = buffer(this);
		const pre = setting('appendWindowStart');
		v = +v;
		if (!Number.isFinite(v)) throw new TypeError(`${pre} 'SourceBuffer': The provided double value is non-finite.`);
		removedOrUpdating(b, pre);
		if (v < 0 || v >= b.end) throw new TypeError(`${pre} 'SourceBuffer': The value provided (${v}) is outside the range (0, ${b.end}].`);
		b.start = v;
		h.mseWindow(b.id, b.start, b.end);
	}
	get appendWindowEnd() { return buffer(this).end; }
	set appendWindowEnd(v) {
		const b = buffer(this);
		const pre = setting('appendWindowEnd');
		v = +v;
		removedOrUpdating(b, pre);
		if (Number.isNaN(v)) throw new TypeError(`${pre} 'SourceBuffer': The value provided is not a number.`);
		if (v <= b.start) throw new TypeError(`${pre} 'SourceBuffer': The value provided (${v}) is less than or equal to the minimum bound (${b.start}).`);
		b.end = v;
		h.mseWindow(b.id, b.start, b.end);
	}
	appendBuffer(data) {
		needs(`'appendBuffer' on 'SourceBuffer'`, 1, arguments.length, true);
		const b = buffer(this);
		const pre = exec('appendBuffer');
		let bytes;
		if (data instanceof g.ArrayBuffer) bytes = new Uint8Array(data.slice(0));
		else if (ArrayBuffer.isView(data)) bytes = new Uint8Array(data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength));
		else throw new TypeError(`${pre} 'SourceBuffer': The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.`);
		prepareAppend(this, b, pre, bytes.length);
		b.updating = true;
		sbEvent(this, b, 'updatestart');
		b.pending = task(() => {
			b.pending = 0;
			appendAsync(this, b, bytes);
		});
	}
	abort() {
		const b = buffer(this);
		const pre = exec('abort');
		if (b.removed) throw invalid(removedMessage, pre);
		if (b.s.state !== 'open') throw invalid("The parent media source's readyState is not 'open'.", pre);
		if (b.removing) throw invalid('Aborting asynchronous remove() operation is disallowed.', pre);
		abortIfUpdating(this, b);
		h.mseAbort(b.id);
		b.start = 0;
		b.end = Infinity;
		h.mseWindow(b.id, 0, Infinity);
	}
	remove(start, end) {
		needs(`'remove' on 'SourceBuffer'`, 2, arguments.length, true);
		const b = buffer(this);
		const pre = exec('remove');
		start = +start;
		end = +end;
		if (!Number.isFinite(start)) throw new TypeError(`${pre} 'SourceBuffer': The provided double value is non-finite.`);
		removedOrUpdating(b, pre);
		const d = duration(b.s);
		if (Number.isNaN(d) || start < 0 || start > d)
			throw new TypeError(`${pre} 'SourceBuffer': The start provided (${start}) is outside the range (0, ${Number.isNaN(d) ? 0 : d}).`);
		if (!(end > start))
			throw new TypeError(`${pre} 'SourceBuffer': The end value provided (${end}) must be greater than the start value provided (${start}).`);
		openIfEnded(b.s);
		b.updating = b.removing = true;
		sbEvent(this, b, 'updatestart');
		b.pending = task(() => {
			b.pending = 0;
			b.removing = false;
			h.mseRemoveRange(b.id, start, end);
			b.updating = false;
			sbEvent(this, b, 'update');
			sbEvent(this, b, 'updateend');
			pipeline(b.s, false, false, true);
		});
	}
	changeType(type) {
		needs(`'changeType' on 'SourceBuffer'`, 1, arguments.length, true);
		const b = buffer(this);
		const pre = exec('changeType');
		type = String(type);
		if (type === '') throw new TypeError(`${pre} 'SourceBuffer': The type provided is empty`);
		removedOrUpdating(b, pre);
		if (!h.mseSupported(type)) throw new DOMException(`${pre} 'SourceBuffer': Changing to the type provided ('${type}') is not supported.`, 'NotSupportedError');
		openIfEnded(b.s);
		if (h.mseParsing(b.id))
			throw invalid("The type may not be changed while the SourceBuffer's append state is 'PARSING_MEDIA_SEGMENT'.", pre);
		b.gen = h.mseChangeType(b.id, type);
		if (b.gen) {
			h.mseSequence(b.id, true);
			b.mode = 'sequence';
		}
	}
}
api.eventHandlers(SourceBuffer.prototype, ['updatestart', 'update', 'updateend', 'error', 'abort']);

function removedOrUpdating(b, pre) {
	if (b.removed) throw invalid(removedMessage, pre);
	if (b.updating) throw invalid(updatingMessage, pre);
}

// sbEvent queues event type at sb, as its event queue, which its removal
// closes, does.
function sbEvent(sb, b, type) {
	const e = { type };
	b.events.add(e);
	task(() => {
		if (b.events.delete(e)) api.fireNative(sb, new g.Event(type));
	});
}

// prepareAppend is SourceBuffer::PrepareAppend.
function prepareAppend(sb, b, pre, n) {
	removedOrUpdating(b, pre);
	const el = b.s.el;
	if (el && element().hasError(el)) throw invalid('The HTMLMediaElement.error attribute is not null.', pre);
	openIfEnded(b.s);
	if (!h.mseEvict(b.id, el ? element().position(el) : 0, n))
		throw new QuotaExceededError(`${pre} 'SourceBuffer': The SourceBuffer is full, and cannot free space to append additional buffers.`);
}

// appendAsync is SourceBuffer::AppendBufferAsyncPart: the demuxer parses
// what was appended.
function appendAsync(sb, b, bytes) {
	const s = b.s;
	const [ok, active, initialized, grew] = h.mseAppend(b.id, bytes);
	if (!ok) return appendError(sb, b);
	if (active && !b.active) {
		b.active = true;
		const all = list(s.buffers);
		const a = [...list(s.active), sb].sort((x, y) => all.indexOf(x) - all.indexOf(y));
		setItems(s.active, a);
		listEvent(s.active, 'addsourcebuffer');
	}
	b.updating = false;
	sbEvent(sb, b, 'update');
	sbEvent(sb, b, 'updateend');
	pipeline(s, initialized, grew, true);
}

// appendError is SourceBuffer::AppendError: the append fails, which ends
// the stream with a decode error.
function appendError(sb, b) {
	h.mseAbort(b.id);
	b.updating = false;
	sbEvent(sb, b, 'error');
	sbEvent(sb, b, 'updateend');
	const s = b.s;
	setState(s, 'ended');
	h.mseEndOfStream(s.id, 'decode');
	pipelineError(s);
}

function abortIfUpdating(sb, b) {
	if (!b.updating) return;
	if (b.pending) api.clearTimer(b.pending);
	b.pending = 0;
	b.updating = b.removing = false;
	sbEvent(sb, b, 'abort');
	sbEvent(sb, b, 'updateend');
}

// removed is SourceBuffer::RemovedFromMediaSource.
function removed(sb, b) {
	if (b.removed) return;
	if (b.pending) api.clearTimer(b.pending);
	b.pending = 0;
	b.updating = b.removing = false;
	b.events.clear();
	b.removed = true;
	if (b.s.id) h.mseRemove(b.s.id, b.id);
}

return { MediaSource, SourceBuffer, SourceBufferList };
})
