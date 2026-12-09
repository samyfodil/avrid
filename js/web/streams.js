// The Streams Standard: readable, writable and transform streams.
(function (h, g, api, internal) {
'use strict';
const { DOMException } = api;

const slots = new WeakMap();
const S = o => slots.get(o);
const queueTask = fn => Promise.resolve().then(fn);

function deferred() {
	let resolve, reject;
	const promise = new Promise((a, b) => { resolve = a; reject = b; });
	return { promise, resolve, reject };
}
const handled = p => { p.catch(() => {}); return p; };
const rejected = e => handled(Promise.reject(e));
const settled = d => { handled(d.promise); return d; };

function call(o, name, args, fallback) {
	const f = o?.[name];
	if (f === undefined) return fallback;
	if (typeof f !== 'function') throw new TypeError(`${name} must be a function`);
	return () => f.apply(o, args());
}
function promiseCall(fn) {
	try { return Promise.resolve(fn()); } catch (e) { return Promise.reject(e); }
}

function sizeAlgorithm(strategy) {
	const size = strategy?.size;
	if (size === undefined) return () => 1;
	if (typeof size !== 'function') throw new TypeError('size must be a function');
	return chunk => size(chunk);
}
function highWaterMark(strategy, dflt) {
	const v = strategy?.highWaterMark;
	if (v === undefined) return dflt;
	const n = Number(v);
	if (Number.isNaN(n) || n < 0) throw new RangeError('Invalid highWaterMark');
	return n;
}

// Queues with sizes.
function enqueueSized(c, chunk, size) {
	if (!Number.isFinite(size) || size < 0) throw new RangeError('The return value of size must be a finite, non-negative number.');
	c.queue.push({ chunk, size });
	c.queueTotal += size;
}
function dequeueSized(c) {
	const p = c.queue.shift();
	c.queueTotal = Math.max(0, c.queueTotal - p.size);
	return p.chunk;
}

// ── Readable streams ────────────────────────────────────────────────────

class ReadableStream {
	constructor(source = undefined, strategy = {}) {
		if (source === null) throw new TypeError("Failed to construct 'ReadableStream': cannot convert null to source");
		slots.set(this, { state: 'readable', reader: null, storedError: undefined, disturbed: false, controller: null });
		const type = source?.type;
		if (type !== undefined && String(type) !== 'bytes')
			throw new TypeError(`Failed to construct 'ReadableStream': The provided value '${type}' is not a valid enum value of type ReadableStreamType.`);
		if (type !== undefined) {
			if (strategy?.size !== undefined) throw new RangeError("Failed to construct 'ReadableStream': The strategy for a byte stream cannot have a size function.");
			setupByteController(this, source, highWaterMark(strategy, 0));
		} else {
			setupDefaultController(this, source, highWaterMark(strategy, 1), sizeAlgorithm(strategy));
		}
	}
	get locked() { return !!S(this).reader; }
	cancel(reason) {
		if (S(this).reader) return rejected(new TypeError('Cannot cancel a locked stream'));
		return cancelStream(this, reason);
	}
	getReader(options) {
		const mode = options?.mode;
		if (mode === undefined) return new ReadableStreamDefaultReader(this);
		if (String(mode) !== 'byob') throw new TypeError(`Failed to execute 'getReader' on 'ReadableStream': The provided value '${mode}' is not a valid enum value of type ReadableStreamReaderMode.`);
		return new ReadableStreamBYOBReader(this);
	}
	pipeThrough(transform, options = {}) {
		const { writable, readable } = transform ?? {};
		if (!(writable instanceof WritableStream) || !(readable instanceof ReadableStream))
			throw new TypeError("Failed to execute 'pipeThrough' on 'ReadableStream': Failed to read the 'readable' property from 'ReadableWritablePair'.");
		if (this.locked) throw new TypeError('Cannot pipe a locked stream');
		if (writable.locked) throw new TypeError('Cannot pipe to a locked stream');
		handled(pipe(this, writable, options));
		return readable;
	}
	pipeTo(dest, options = {}) {
		if (!(dest instanceof WritableStream)) return rejected(new TypeError("Failed to execute 'pipeTo' on 'ReadableStream': parameter 1 is not of type 'WritableStream'."));
		if (this.locked) return rejected(new TypeError('Cannot pipe a locked stream'));
		if (dest.locked) return rejected(new TypeError('Cannot pipe to a locked stream'));
		return pipe(this, dest, options);
	}
	tee() { return tee(this); }
	values(options) {
		const reader = new ReadableStreamDefaultReader(this);
		const preventCancel = !!options?.preventCancel;
		let ongoing = null, done = false;
		const next = () => {
			if (done) return Promise.resolve({ done: true, value: undefined });
			return reader.read().then(r => {
				if (r.done) {
					done = true;
					reader.releaseLock();
				}
				return r;
			}, e => {
				done = true;
				reader.releaseLock();
				throw e;
			});
		};
		const it = Object.create(asyncIteratorProto);
		it.next = () => (ongoing = ongoing ? ongoing.then(next, next) : next());
		it.return = value => {
			const ret = () => {
				if (done) return { done: true, value };
				done = true;
				if (!preventCancel) {
					const p = reader.cancel(value);
					reader.releaseLock();
					return p.then(() => ({ done: true, value }));
				}
				reader.releaseLock();
				return { done: true, value };
			};
			return (ongoing = ongoing ? ongoing.then(ret, ret) : Promise.resolve(ret()));
		};
		return it;
	}
}
const asyncIteratorProto = Object.create(Object.getPrototypeOf(Object.getPrototypeOf(async function* () {}).prototype));
ReadableStream.prototype[Symbol.asyncIterator] = ReadableStream.prototype.values;

function cancelStream(stream, reason) {
	const s = S(stream);
	s.disturbed = true;
	if (s.state === 'closed') return Promise.resolve();
	if (s.state === 'errored') return rejected(s.storedError);
	closeStream(stream);
	const r = s.reader;
	if (r && S(r).byob) {
		for (const req of S(r).requests) req.close(undefined);
		S(r).requests = [];
	}
	return S(s.controller).cancel(reason).then(() => undefined);
}

function closeStream(stream) {
	const s = S(stream);
	s.state = 'closed';
	const r = s.reader;
	if (!r) return;
	const rs = S(r);
	if (!rs.byob) {
		for (const req of rs.requests) req.close();
		rs.requests = [];
	}
	rs.closed.resolve();
}

function errorStream(stream, e) {
	const s = S(stream);
	s.state = 'errored';
	s.storedError = e;
	const r = s.reader;
	if (!r) return;
	const rs = S(r);
	rs.closed.reject(e);
	for (const req of rs.requests) req.error(e);
	rs.requests = [];
}

function addReadRequest(stream, req) { S(S(stream).reader).requests.push(req); }
function fulfillReadRequest(stream, chunk, done) {
	const rs = S(S(stream).reader);
	const req = rs.requests.shift();
	if (done) req.close(chunk);
	else req.chunk(chunk);
}
function readRequests(stream) {
	const r = S(stream).reader;
	return r ? S(r).requests.length : 0;
}
function hasReader(stream, byob) {
	const r = S(stream).reader;
	return !!r && !!S(r).byob === byob;
}

// Readers.
function initReader(reader, stream, byob) {
	if (S(stream).reader) throw new TypeError(`Failed to construct '${byob ? 'ReadableStreamBYOBReader' : 'ReadableStreamDefaultReader'}': ReadableStreamReader constructor can only accept readable streams that are not yet locked to a reader`);
	const rs = { stream, requests: [], closed: settled(deferred()), byob };
	slots.set(reader, rs);
	S(stream).reader = reader;
	const st = S(stream).state;
	if (st === 'closed') rs.closed.resolve();
	else if (st === 'errored') rs.closed.reject(S(stream).storedError);
}

function release(reader) {
	const rs = S(reader);
	const stream = rs.stream;
	const e = new TypeError('Releasing reader');
	const gone = new TypeError("This readable stream reader has been released and cannot be used to monitor the stream's state");
	if (S(stream).state === 'readable') rs.closed.reject(gone);
	else {
		rs.closed = settled(deferred());
		rs.closed.reject(gone);
	}
	const c = S(S(stream).controller);
	if (c.release) c.release(e);
	S(stream).reader = null;
	rs.stream = null;
	for (const req of rs.requests) req.error(e);
	rs.requests = [];
}

class ReadableStreamDefaultReader {
	constructor(stream) {
		api.needs('ReadableStreamDefaultReader', 1, arguments.length);
		if (!(stream instanceof ReadableStream)) throw new TypeError("Failed to construct 'ReadableStreamDefaultReader': parameter 1 is not of type 'ReadableStream'.");
		initReader(this, stream, false);
	}
	get closed() { return S(this).closed.promise; }
	read() {
		const rs = S(this);
		if (!rs.stream) return rejected(new TypeError('This readable stream reader has been released and cannot be used to read from its previous owner stream'));
		const d = deferred();
		const s = S(rs.stream);
		s.disturbed = true;
		if (s.state === 'closed') d.resolve({ done: true, value: undefined });
		else if (s.state === 'errored') d.reject(s.storedError);
		else S(s.controller).pull({
			chunk: value => d.resolve({ done: false, value }),
			close: () => d.resolve({ done: true, value: undefined }),
			error: e => d.reject(e),
		});
		return d.promise;
	}
	releaseLock() { if (S(this).stream) release(this); }
	cancel(reason) {
		const rs = S(this);
		if (!rs.stream) return rejected(new TypeError('This readable stream reader has been released and cannot be used to cancel its previous owner stream'));
		return cancelStream(rs.stream, reason);
	}
}

class ReadableStreamBYOBReader {
	constructor(stream) {
		api.needs('ReadableStreamBYOBReader', 1, arguments.length);
		if (!(stream instanceof ReadableStream)) throw new TypeError("Failed to construct 'ReadableStreamBYOBReader': parameter 1 is not of type 'ReadableStream'.");
		if (!(S(stream).controller instanceof ReadableByteStreamController))
			throw new TypeError("Failed to construct 'ReadableStreamBYOBReader': Cannot use a BYOB reader with a non-byte stream");
		initReader(this, stream, true);
	}
	get closed() { return S(this).closed.promise; }
	read(view, options) {
		if (!ArrayBuffer.isView(view)) return rejected(new TypeError("Failed to execute 'read' on 'ReadableStreamBYOBReader': parameter 1 is not of type 'ArrayBufferView'."));
		if (view.byteLength === 0) return rejected(new TypeError('This readable stream reader cannot be used to read as the view has byte length equal to 0'));
		if (view.buffer.byteLength === 0) return rejected(new TypeError('This readable stream reader cannot be used to read as the viewed array buffer is 0-byte length'));
		const min = options?.min ?? 1;
		const rs = S(this);
		if (!rs.stream) return rejected(new TypeError('This readable stream reader has been released and cannot be used to read from its previous owner stream'));
		const d = deferred();
		const s = S(rs.stream);
		s.disturbed = true;
		if (s.state === 'errored') d.reject(s.storedError);
		else S(s.controller).pullInto(view, min, {
			chunk: value => d.resolve({ done: false, value }),
			close: value => d.resolve({ done: true, value }),
			error: e => d.reject(e),
		});
		return d.promise;
	}
	releaseLock() { if (S(this).stream) release(this); }
	cancel(reason) {
		const rs = S(this);
		if (!rs.stream) return rejected(new TypeError('This readable stream reader has been released and cannot be used to cancel its previous owner stream'));
		return cancelStream(rs.stream, reason);
	}
}

// The default controller.
class ReadableStreamDefaultController {
	constructor() { api.illegal('ReadableStreamDefaultController'); }
	get desiredSize() { return desiredSize(S(this)); }
	close() {
		const c = S(this);
		if (!canClose(c)) throw new TypeError('Cannot close a readable stream that has already been requested to be closed');
		c.closeRequested = true;
		if (c.queue.length === 0) {
			clearAlgorithms(c);
			closeStream(c.stream);
		}
	}
	enqueue(chunk) {
		const c = S(this);
		if (!canClose(c)) throw new TypeError('Cannot enqueue a chunk into a readable stream that is closed or has been requested to be closed');
		defaultEnqueue(c, chunk);
	}
	error(e) { defaultError(S(this), e); }
}

function canClose(c) { return !c.closeRequested && S(c.stream).state === 'readable'; }
function desiredSize(c) {
	const st = S(c.stream).state;
	if (st === 'errored') return null;
	if (st === 'closed') return 0;
	return c.hwm - c.queueTotal;
}
function clearAlgorithms(c) {
	c.pullAlgorithm = c.cancelAlgorithm = undefined;
	c.size = undefined;
}

function defaultEnqueue(c, chunk) {
	const stream = c.stream;
	if (hasReader(stream, false) && readRequests(stream) > 0) fulfillReadRequest(stream, chunk, false);
	else {
		let size;
		try { size = c.size(chunk); } catch (e) { defaultError(c, e); throw e; }
		try { enqueueSized(c, chunk, size); } catch (e) { defaultError(c, e); throw e; }
	}
	pullIfNeeded(c);
}

function defaultError(c, e) {
	if (S(c.stream).state !== 'readable') return;
	c.queue = [];
	c.queueTotal = 0;
	clearAlgorithms(c);
	errorStream(c.stream, e);
}

function shouldPull(c) {
	if (!canClose(c) || !c.started) return false;
	const stream = c.stream;
	if (S(stream).reader && readRequests(stream) > 0) return true;
	if (c.byte && hasReader(stream, true) && c.pending.length > 0) return true;
	return desiredSize(c) > 0;
}

function pullIfNeeded(c) {
	if (!shouldPull(c)) return;
	if (c.pulling) {
		c.pullAgain = true;
		return;
	}
	c.pulling = true;
	promiseCall(c.pullAlgorithm).then(() => {
		c.pulling = false;
		if (c.pullAgain) {
			c.pullAgain = false;
			pullIfNeeded(c);
		}
	}, e => (c.byte ? byteError : defaultError)(c, e));
}

function startController(c, start) {
	Promise.resolve(start()).then(() => {
		c.started = true;
		pullIfNeeded(c);
	}, e => (c.byte ? byteError : defaultError)(c, e));
}

function setupDefaultController(stream, source, hwm, size) {
	const controller = Object.create(ReadableStreamDefaultController.prototype);
	const c = {
		stream, queue: [], queueTotal: 0, started: false, closeRequested: false, pulling: false, pullAgain: false,
		hwm, size,
		pullAlgorithm: call(source, 'pull', () => [controller], () => undefined),
	};
	const cancel = source?.cancel;
	c.cancelAlgorithm = reason => (typeof cancel === 'function' ? cancel.call(source, reason) : undefined);
	c.cancel = reason => {
		c.queue = [];
		c.queueTotal = 0;
		const p = promiseCall(() => c.cancelAlgorithm(reason));
		clearAlgorithms(c);
		return p;
	};
	c.pull = req => {
		if (c.queue.length > 0) {
			const chunk = dequeueSized(c);
			if (c.closeRequested && c.queue.length === 0) {
				clearAlgorithms(c);
				closeStream(stream);
			} else pullIfNeeded(c);
			req.chunk(chunk);
		} else {
			addReadRequest(stream, req);
			pullIfNeeded(c);
		}
	};
	slots.set(controller, c);
	S(stream).controller = controller;
	startController(c, call(source, 'start', () => [controller], () => undefined));
}

// The byte stream controller.
class ReadableByteStreamController {
	constructor() { api.illegal('ReadableByteStreamController'); }
	get byobRequest() {
		const c = S(this);
		if (!c.byobRequest && c.pending.length > 0) {
			const p = c.pending[0];
			const view = new Uint8Array(p.buffer, p.offset + p.filled, p.length - p.filled);
			const req = Object.create(ReadableStreamBYOBRequest.prototype);
			slots.set(req, { controller: this, view });
			c.byobRequest = req;
		}
		return c.byobRequest;
	}
	get desiredSize() { return desiredSize(S(this)); }
	close() {
		const c = S(this);
		if (c.closeRequested) throw new TypeError('Cannot close a readable stream that has already been requested to be closed');
		if (S(c.stream).state !== 'readable') throw new TypeError('Cannot close a readable stream that is not readable');
		if (c.queueTotal > 0) {
			c.closeRequested = true;
			return;
		}
		if (c.pending.length > 0 && c.pending[0].filled % c.pending[0].elem !== 0) {
			const e = new TypeError('Insufficient bytes to fill elements in the given buffer');
			byteError(c, e);
			throw e;
		}
		clearAlgorithms(c);
		closeStream(c.stream);
		closePending(c);
	}
	enqueue(chunk) {
		const c = S(this);
		if (!ArrayBuffer.isView(chunk)) throw new TypeError("Failed to execute 'enqueue' on 'ReadableByteStreamController': parameter 1 is not of type 'ArrayBufferView'.");
		if (chunk.byteLength === 0) throw new TypeError('chunk is empty');
		if (c.closeRequested) throw new TypeError('Cannot enqueue a chunk into a readable stream that is closed or has been requested to be closed');
		if (S(c.stream).state !== 'readable') throw new TypeError('Cannot enqueue a chunk into a readable stream that is not readable');
		const { byteOffset, byteLength } = chunk;
		byteEnqueue(c, new Uint8Array(chunk.buffer.transfer(), byteOffset, byteLength));
	}
	error(e) { byteError(S(this), e); }
}

class ReadableStreamBYOBRequest {
	constructor() { api.illegal('ReadableStreamBYOBRequest'); }
	get view() { return S(this)?.view ?? null; }
	respond(n) {
		const r = S(this);
		if (!r.controller) throw new TypeError('This BYOB request has been invalidated');
		respond(S(r.controller), Number(n));
	}
	respondWithNewView(view) {
		const r = S(this);
		if (!r.controller) throw new TypeError('This BYOB request has been invalidated');
		const c = S(r.controller);
		const p = c.pending[0];
		new Uint8Array(p.buffer, p.offset + p.filled, view.byteLength).set(new Uint8Array(view.buffer, view.byteOffset, view.byteLength));
		respond(c, view.byteLength);
	}
}

function invalidateRequest(c) {
	if (c.byobRequest) {
		const r = S(c.byobRequest);
		r.controller = null;
		r.view = null;
		c.byobRequest = null;
	}
}

function byteError(c, e) {
	if (S(c.stream).state !== 'readable') return;
	invalidateRequest(c);
	for (const p of c.pending) if (p.kind === 'byob') p.req.error(e);
	c.pending = [];
	c.queue = [];
	c.queueTotal = 0;
	clearAlgorithms(c);
	errorStream(c.stream, e);
}

function pendingView(p) {
	const bytes = p.filled - (p.filled % p.elem);
	return new p.ctor(p.buffer, p.offset, bytes / p.elem);
}

function closePending(c) {
	if (!hasReader(c.stream, true)) return;
	for (const p of c.pending) if (p.kind === 'byob') p.req.close(pendingView(p));
	c.pending = [];
}

// fillFromQueue moves queued bytes into pending pull p.
function fillFromQueue(c, p) {
	while (c.queue.length > 0 && p.filled < p.length) {
		const head = c.queue[0];
		const n = Math.min(head.chunk.length, p.length - p.filled);
		new Uint8Array(p.buffer, p.offset + p.filled, n).set(head.chunk.subarray(0, n));
		p.filled += n;
		c.queueTotal -= n;
		if (n === head.chunk.length) c.queue.shift();
		else head.chunk = head.chunk.subarray(n);
	}
	return p.filled >= p.min;
}

function settlePending(c) {
	while (c.pending.length > 0) {
		const p = c.pending[0];
		if (p.kind === 'none') {
			c.pending.shift();
			continue;
		}
		if (!fillFromQueue(c, p)) break;
		c.pending.shift();
		commit(c, p);
	}
	if (c.closeRequested && c.queueTotal === 0) {
		clearAlgorithms(c);
		closeStream(c.stream);
		closePending(c);
	}
}

function byteEnqueue(c, bytes) {
	invalidateRequest(c);
	const stream = c.stream;
	if (hasReader(stream, false) && readRequests(stream) > 0 && c.queue.length === 0) {
		if (c.pending.length > 0) c.pending.shift();
		fulfillReadRequest(stream, bytes, false);
	} else {
		c.queue.push({ chunk: bytes, size: bytes.length });
		c.queueTotal += bytes.length;
		if (hasReader(stream, false)) {
			while (readRequests(stream) > 0 && c.queue.length > 0) {
				const head = c.queue.shift();
				c.queueTotal -= head.chunk.length;
				fulfillReadRequest(stream, head.chunk, false);
			}
		} else if (hasReader(stream, true)) settlePending(c);
	}
	pullIfNeeded(c);
}

function respond(c, n) {
	const p = c.pending[0];
	const st = S(c.stream).state;
	if (st === 'closed') {
		if (n !== 0) throw new TypeError('bytesWritten must be 0 when calling respond() on a closed stream');
	} else if (n === 0 || p.filled + n > p.length) throw new RangeError('bytesWritten out of range');
	invalidateRequest(c);
	if (st === 'closed') {
		closePending(c);
		return;
	}
	p.filled += n;
	if (p.filled >= p.min || p.kind !== 'byob') {
		c.pending.shift();
		commit(c, p);
	}
	pullIfNeeded(c);
}

// commit hands a filled pull-into to the read it is for.
function commit(c, p) {
	if (p.kind === 'default') fulfillReadRequest(c.stream, new Uint8Array(p.buffer, p.offset, p.filled), false);
	else if (p.kind === 'byob') p.req.chunk(pendingView(p));
}

function setupByteController(stream, source, hwm) {
	const controller = Object.create(ReadableByteStreamController.prototype);
	const auto = source?.autoAllocateChunkSize;
	if (auto !== undefined && !(Number(auto) > 0)) throw new TypeError("Failed to construct 'ReadableStream': autoAllocateChunkSize must be greater than 0");
	const c = {
		stream, byte: true, queue: [], queueTotal: 0, pending: [], byobRequest: null,
		started: false, closeRequested: false, pulling: false, pullAgain: false, hwm,
		pullAlgorithm: call(source, 'pull', () => [controller], () => undefined),
	};
	const cancel = source?.cancel;
	c.cancelAlgorithm = reason => (typeof cancel === 'function' ? cancel.call(source, reason) : undefined);
	c.cancel = reason => {
		invalidateRequest(c);
		for (const p of c.pending) if (p.kind === 'byob') p.req.close(undefined);
		c.pending = [];
		c.queue = [];
		c.queueTotal = 0;
		const p = promiseCall(() => c.cancelAlgorithm(reason));
		clearAlgorithms(c);
		return p;
	};
	c.release = e => {
		for (const p of c.pending) if (p.kind === 'byob') p.req.error(e);
		if (c.pending.length > 0) {
			const p = c.pending[0];
			c.pending = [p];
			p.kind = 'none';
		}
	};
	c.pull = req => {
		if (c.queueTotal > 0) {
			const head = c.queue.shift();
			c.queueTotal -= head.chunk.length;
			if (c.queueTotal === 0 && c.closeRequested) {
				clearAlgorithms(c);
				closeStream(stream);
			} else pullIfNeeded(c);
			req.chunk(head.chunk);
			return;
		}
		if (auto !== undefined) {
			const buffer = new ArrayBuffer(Number(auto));
			c.pending.push({ buffer, offset: 0, length: buffer.byteLength, filled: 0, min: 1, elem: 1, ctor: Uint8Array, kind: 'default', req });
		}
		addReadRequest(stream, req);
		pullIfNeeded(c);
	};
	c.pullInto = (view, min, req) => {
		const elem = view.BYTES_PER_ELEMENT ?? 1;
		const ctor = view.constructor === DataView ? DataView : view.constructor;
		const offset = view.byteOffset, length = view.byteLength;
		const buffer = view.buffer.transfer ? view.buffer.transfer() : view.buffer;
		const p = { buffer, offset, length, filled: 0, min: min * elem, elem, ctor, kind: 'byob', req };
		if (c.pending.length > 0) {
			c.pending.push(p);
			return;
		}
		if (S(stream).state === 'closed') {
			req.close(ctor === DataView ? new DataView(buffer, p.offset, 0) : new ctor(buffer, p.offset, 0));
			return;
		}
		if (c.queueTotal > 0) {
			if (fillFromQueue(c, p)) {
				if (c.closeRequested && c.queueTotal === 0) {
					clearAlgorithms(c);
					closeStream(stream);
				} else pullIfNeeded(c);
				req.chunk(pendingView(p));
				return;
			}
			if (c.closeRequested) {
				const e = new TypeError('Insufficient bytes to fill elements in the given buffer');
				byteError(c, e);
				req.error(e);
				return;
			}
		}
		c.pending.push(p);
		pullIfNeeded(c);
	};
	slots.set(controller, c);
	S(stream).controller = controller;
	startController(c, call(source, 'start', () => [controller], () => undefined));
}

// ── tee and pipe ────────────────────────────────────────────────────────

function tee(stream) {
	const reader = new ReadableStreamDefaultReader(stream);
	let reading = false, again = false, canceled1 = false, canceled2 = false, reason1, reason2;
	const cancelled = deferred();
	let b1, b2;
	const byte = S(stream).controller instanceof ReadableByteStreamController;
	const pull = () => {
		if (reading) {
			again = true;
			return Promise.resolve();
		}
		reading = true;
		reader.read().then(({ value, done }) => {
			queueTask(() => {
				reading = false;
				if (done) {
					if (!canceled1) S(b1).controller.close();
					if (!canceled2) S(b2).controller.close();
					if (!canceled1 || !canceled2) cancelled.resolve();
					return;
				}
				const v2 = byte && !canceled1 ? value.slice() : value;
				if (!canceled1) S(b1).controller.enqueue(value);
				if (!canceled2) S(b2).controller.enqueue(v2);
				if (again) {
					again = false;
					pull();
				}
			});
		}, () => { reading = false; });
		return Promise.resolve();
	};
	const cancel = which => reason => {
		if (which === 1) {
			canceled1 = true;
			reason1 = reason;
		} else {
			canceled2 = true;
			reason2 = reason;
		}
		if (canceled1 && canceled2) cancelled.resolve(cancelStream(stream, [reason1, reason2]));
		return cancelled.promise;
	};
	const src = which => (byte ? { type: 'bytes', pull, cancel: cancel(which) } : { pull, cancel: cancel(which) });
	b1 = new ReadableStream(src(1));
	b2 = new ReadableStream(src(2));
	S(reader).closed.promise.catch(e => {
		S(S(b1).controller).byte ? byteError(S(S(b1).controller), e) : defaultError(S(S(b1).controller), e);
		S(S(b2).controller).byte ? byteError(S(S(b2).controller), e) : defaultError(S(S(b2).controller), e);
		if (!canceled1 || !canceled2) cancelled.resolve();
	});
	return [b1, b2];
}

function pipe(source, dest, options) {
	const preventClose = !!options?.preventClose, preventAbort = !!options?.preventAbort, preventCancel = !!options?.preventCancel;
	const signal = options?.signal;
	if (signal !== undefined && !(signal instanceof g.AbortSignal))
		return rejected(new TypeError("Failed to execute 'pipeTo' on 'ReadableStream': Failed to read the 'signal' property from 'StreamPipeOptions': Failed to convert value to 'AbortSignal'."));
	const reader = new ReadableStreamDefaultReader(source);
	const writer = new WritableStreamDefaultWriter(dest);
	S(source).disturbed = true;
	const done = deferred();
	let shuttingDown = false, current = Promise.resolve();
	const finalize = (isError, e) => {
		writer.releaseLock();
		reader.releaseLock();
		if (signal) signal.removeEventListener('abort', onAbort);
		if (isError) done.reject(e);
		else done.resolve();
	};
	const waitWrites = () => {
		const old = current;
		return old.then(() => (old !== current ? waitWrites() : undefined));
	};
	const shutdown = (action, isError, e) => {
		if (shuttingDown) return;
		shuttingDown = true;
		const go = () => {
			if (!action) {
				finalize(isError, e);
				return;
			}
			action().then(() => finalize(isError, e), err => finalize(true, err));
		};
		if (S(dest).state === 'writable' && !closeQueuedOrInFlight(S(dest))) waitWrites().then(go, go);
		else go();
	};
	const onAbort = () => {
		const e = signal.reason;
		const actions = [];
		if (!preventAbort) actions.push(() => (S(dest).state === 'writable' ? abortWritable(dest, e) : Promise.resolve()));
		if (!preventCancel) actions.push(() => (S(source).state === 'readable' ? cancelStream(source, e) : Promise.resolve()));
		shutdown(() => Promise.all(actions.map(a => a())), true, e);
	};
	if (signal) {
		if (signal.aborted) {
			onAbort();
			return done.promise;
		}
		signal.addEventListener('abort', onAbort);
	}
	const checkStates = () => {
		const ss = S(source), ds = S(dest);
		if (ss.state === 'errored') {
			if (!preventAbort) shutdown(() => abortWritable(dest, ss.storedError), true, ss.storedError);
			else shutdown(null, true, ss.storedError);
			return true;
		}
		if (ds.state === 'errored' || ds.state === 'erroring') {
			if (!preventCancel) shutdown(() => cancelStream(source, ds.storedError), true, ds.storedError);
			else shutdown(null, true, ds.storedError);
			return true;
		}
		if (ss.state === 'closed') {
			if (!preventClose) shutdown(() => closeWithErrorPropagation(writer));
			else shutdown();
			return true;
		}
		if (closeQueuedOrInFlight(ds) || ds.state === 'closed') {
			const e = new TypeError('the destination writable stream closed before all data could be piped to it');
			if (!preventCancel) shutdown(() => cancelStream(source, e), true, e);
			else shutdown(null, true, e);
			return true;
		}
		return false;
	};
	const step = () => {
		if (shuttingDown || checkStates()) return;
		writer.ready.then(() => {
			if (shuttingDown || checkStates()) return;
			reader.read().then(({ value, done: end }) => {
				if (end) {
					checkStates();
					return;
				}
				current = writer.write(value);
				handled(current);
				step();
			}, () => checkStates());
		}, () => checkStates());
	};
	S(reader).closed.promise.then(() => checkStates(), () => checkStates());
	S(writer).closed.promise.then(() => {}, () => checkStates());
	step();
	return done.promise;
}

// ── Writable streams ────────────────────────────────────────────────────

class WritableStream {
	constructor(sink = undefined, strategy = {}) {
		if (sink === null) throw new TypeError("Failed to construct 'WritableStream': cannot convert null to sink");
		if (sink?.type !== undefined) throw new RangeError("Failed to construct 'WritableStream': Invalid type is specified");
		slots.set(this, {
			state: 'writable', storedError: undefined, writer: null, controller: null,
			inFlightWrite: null, closeRequest: null, inFlightClose: null, pendingAbort: null,
			writeRequests: [], backpressure: false,
		});
		setupWritableController(this, sink, highWaterMark(strategy, 1), sizeAlgorithm(strategy));
	}
	get locked() { return !!S(this).writer; }
	abort(reason) {
		if (S(this).writer) return rejected(new TypeError('Cannot abort a locked stream'));
		return abortWritable(this, reason);
	}
	close() {
		if (S(this).writer) return rejected(new TypeError('Cannot close a locked stream'));
		if (closeQueuedOrInFlight(S(this))) return rejected(new TypeError('Cannot close an already-closing stream'));
		return closeWritable(this);
	}
	getWriter() { return new WritableStreamDefaultWriter(this); }
}

function closeQueuedOrInFlight(s) { return !!(s.closeRequest || s.inFlightClose); }
function hasInFlight(s) { return !!(s.inFlightWrite || s.inFlightClose); }

function abortWritable(stream, reason) {
	const s = S(stream);
	if (s.state === 'closed' || s.state === 'errored') return Promise.resolve();
	S(s.controller).abort.abort(reason);
	if (s.state === 'closed' || s.state === 'errored') return Promise.resolve();
	if (s.pendingAbort) return s.pendingAbort.d.promise;
	let wasAlreadyErroring = false;
	if (s.state === 'erroring') {
		wasAlreadyErroring = true;
		reason = undefined;
	}
	const d = deferred();
	s.pendingAbort = { d, reason, wasAlreadyErroring };
	if (!wasAlreadyErroring) startErroring(stream, reason);
	return d.promise;
}

function closeWritable(stream) {
	const s = S(stream);
	if (s.state === 'closed' || s.state === 'errored') return rejected(new TypeError('Cannot close a stream that is closed or errored'));
	const d = deferred();
	s.closeRequest = d;
	if (s.writer && s.backpressure && s.state === 'writable') S(s.writer).ready.resolve();
	const c = S(s.controller);
	enqueueSized(c, closeSentinel, 0);
	advanceQueue(c);
	return d.promise;
}
const closeSentinel = {};

function dealWithRejection(stream, e) {
	if (S(stream).state === 'writable') startErroring(stream, e);
	else finishErroring(stream);
}

function startErroring(stream, reason) {
	const s = S(stream);
	const c = S(s.controller);
	s.state = 'erroring';
	s.storedError = reason;
	if (s.writer) {
		const ws = S(s.writer);
		ws.ready = settled(deferred());
		ws.ready.reject(reason);
	}
	if (!hasInFlight(s) && c.started) finishErroring(stream);
}

function finishErroring(stream) {
	const s = S(stream);
	s.state = 'errored';
	const c = S(s.controller);
	c.queue = [];
	c.queueTotal = 0;
	const e = s.storedError;
	for (const r of s.writeRequests) r.reject(e);
	s.writeRequests = [];
	if (!s.pendingAbort) {
		rejectCloseAndClosed(stream);
		return;
	}
	const abort = s.pendingAbort;
	s.pendingAbort = null;
	if (abort.wasAlreadyErroring) {
		abort.d.reject(e);
		rejectCloseAndClosed(stream);
		return;
	}
	promiseCall(() => c.abortAlgorithm(abort.reason)).then(() => {
		abort.d.resolve();
		rejectCloseAndClosed(stream);
	}, err => {
		abort.d.reject(err);
		rejectCloseAndClosed(stream);
	});
	clearWritable(c);
}

function rejectCloseAndClosed(stream) {
	const s = S(stream);
	if (s.closeRequest) {
		s.closeRequest.reject(s.storedError);
		s.closeRequest = null;
	}
	if (s.writer) S(s.writer).closed.reject(s.storedError);
}

function updateBackpressure(stream, bp) {
	const s = S(stream);
	if (s.writer && bp !== s.backpressure) {
		const ws = S(s.writer);
		if (bp) ws.ready = settled(deferred());
		else ws.ready.resolve();
	}
	s.backpressure = bp;
}

class WritableStreamDefaultWriter {
	constructor(stream) {
		api.needs('WritableStreamDefaultWriter', 1, arguments.length);
		if (!(stream instanceof WritableStream)) throw new TypeError("Failed to construct 'WritableStreamDefaultWriter': parameter 1 is not of type 'WritableStream'.");
		const s = S(stream);
		if (s.writer) throw new TypeError("Failed to construct 'WritableStreamDefaultWriter': Cannot create writer when WritableStream is locked");
		const ws = { stream, ready: settled(deferred()), closed: settled(deferred()) };
		slots.set(this, ws);
		s.writer = this;
		if (s.state === 'writable') {
			if (closeQueuedOrInFlight(s) || !s.backpressure) ws.ready.resolve();
		} else if (s.state === 'erroring') ws.ready.reject(s.storedError);
		else if (s.state === 'closed') {
			ws.ready.resolve();
			ws.closed.resolve();
		} else {
			ws.ready.reject(s.storedError);
			ws.closed.reject(s.storedError);
		}
	}
	get closed() { return S(this).closed.promise; }
	get ready() { return S(this).ready.promise; }
	get desiredSize() {
		const ws = S(this);
		if (!ws.stream) throw new TypeError('This writable stream writer has been released and cannot be used to get the desired size');
		const s = S(ws.stream);
		if (s.state === 'errored' || s.state === 'erroring') return null;
		if (s.state === 'closed') return 0;
		const c = S(s.controller);
		return c.hwm - c.queueTotal;
	}
	abort(reason) {
		const ws = S(this);
		if (!ws.stream) return rejected(new TypeError('This writable stream writer has been released and cannot be used to abort its previous owner stream'));
		return abortWritable(ws.stream, reason);
	}
	close() {
		const ws = S(this);
		if (!ws.stream) return rejected(new TypeError('This writable stream writer has been released and cannot be used to close its previous owner stream'));
		if (closeQueuedOrInFlight(S(ws.stream))) return rejected(new TypeError('Cannot close an already-closing stream'));
		return closeWritable(ws.stream);
	}
	releaseLock() {
		const ws = S(this);
		if (!ws.stream) return;
		const s = S(ws.stream);
		const e = new TypeError('This writable stream writer has been released and cannot be used to monitor the stream\'s state');
		ws.ready = settled(deferred());
		ws.ready.reject(e);
		ws.closed = settled(deferred());
		ws.closed.reject(e);
		s.writer = null;
		ws.stream = null;
	}
	write(chunk) {
		const ws = S(this);
		if (!ws.stream) return rejected(new TypeError('This writable stream writer has been released and cannot be used to write to its previous owner stream'));
		const stream = ws.stream;
		const s = S(stream);
		const c = S(s.controller);
		let size;
		try { size = c.size(chunk); } catch (e) {
			if (s.state === 'writable') startErroring(stream, e);
			return rejected(e);
		}
		if (s.state === 'errored' || s.state === 'erroring') return rejected(s.storedError);
		if (s.state === 'closed') return rejected(new TypeError('Cannot write to a CLOSED writable stream'));
		if (closeQueuedOrInFlight(s)) return rejected(new TypeError('Cannot write to a closing writable stream'));
		const d = deferred();
		s.writeRequests.push(d);
		try { enqueueSized(c, chunk, size); } catch (e) {
			if (s.state === 'writable') startErroring(stream, e);
			return d.promise;
		}
		if (!closeQueuedOrInFlight(s) && s.state === 'writable') updateBackpressure(stream, c.hwm - c.queueTotal <= 0);
		advanceQueue(c);
		return d.promise;
	}
}

function closeWithErrorPropagation(writer) {
	const ws = S(writer);
	const s = S(ws.stream);
	if (closeQueuedOrInFlight(s) || s.state === 'closed') return Promise.resolve();
	if (s.state === 'errored') return rejected(s.storedError);
	return closeWritable(ws.stream);
}

class WritableStreamDefaultController {
	constructor() { api.illegal('WritableStreamDefaultController'); }
	get signal() { return S(this).abort.signal; }
	error(e) {
		const c = S(this);
		if (S(c.stream).state !== 'writable') return;
		clearWritable(c);
		startErroring(c.stream, e);
	}
}

function clearWritable(c) {
	c.writeAlgorithm = c.closeAlgorithm = c.abortAlgorithm = () => undefined;
	c.size = () => 1;
}

function advanceQueue(c) {
	const stream = c.stream;
	const s = S(stream);
	if (!c.started || s.inFlightWrite) return;
	if (s.state === 'erroring') {
		finishErroring(stream);
		return;
	}
	if (c.queue.length === 0) return;
	const chunk = c.queue[0].chunk;
	if (chunk === closeSentinel) {
		s.inFlightClose = s.closeRequest;
		s.closeRequest = null;
		dequeueSized(c);
		promiseCall(() => c.closeAlgorithm()).then(() => {
			s.inFlightClose.resolve();
			s.inFlightClose = null;
			if (s.state === 'erroring') {
				s.storedError = undefined;
				if (s.pendingAbort) {
					s.pendingAbort.d.resolve();
					s.pendingAbort = null;
				}
			}
			s.state = 'closed';
			if (s.writer) S(s.writer).closed.resolve();
		}, e => {
			s.inFlightClose.reject(e);
			s.inFlightClose = null;
			if (s.pendingAbort) {
				s.pendingAbort.d.reject(e);
				s.pendingAbort = null;
			}
			dealWithRejection(stream, e);
		});
		clearWritable(c);
		return;
	}
	s.inFlightWrite = s.writeRequests.shift();
	promiseCall(() => c.writeAlgorithm(chunk)).then(() => {
		s.inFlightWrite.resolve();
		s.inFlightWrite = null;
		const st = s.state;
		dequeueSized(c);
		if (!closeQueuedOrInFlight(s) && st === 'writable') updateBackpressure(stream, c.hwm - c.queueTotal <= 0);
		advanceQueue(c);
	}, e => {
		s.inFlightWrite.reject(e);
		s.inFlightWrite = null;
		if (s.state === 'writable') clearWritable(c);
		dealWithRejection(stream, e);
	});
}

function setupWritableController(stream, sink, hwm, size) {
	const controller = Object.create(WritableStreamDefaultController.prototype);
	const c = {
		stream, queue: [], queueTotal: 0, started: false, hwm, size,
		abort: new api.AbortController(),
	};
	const fn = name => {
		const f = sink?.[name];
		if (f !== undefined && typeof f !== 'function') throw new TypeError(`${name} must be a function`);
		return f;
	};
	const write = fn('write'), close = fn('close'), abort = fn('abort'), start = fn('start');
	c.writeAlgorithm = chunk => (write ? write.call(sink, chunk, controller) : undefined);
	c.closeAlgorithm = () => (close ? close.call(sink) : undefined);
	c.abortAlgorithm = reason => (abort ? abort.call(sink, reason) : undefined);
	slots.set(controller, c);
	S(stream).controller = controller;
	updateBackpressure(stream, hwm <= 0);
	const r = start ? start.call(sink, controller) : undefined;
	Promise.resolve(r).then(() => {
		c.started = true;
		advanceQueue(c);
	}, e => {
		c.started = true;
		dealWithRejection(stream, e);
	});
}

// ── Transform streams ───────────────────────────────────────────────────

class TransformStream {
	constructor(transformer = undefined, writableStrategy = {}, readableStrategy = {}) {
		if (transformer === null) throw new TypeError("Failed to construct 'TransformStream': cannot convert null to transformer");
		if (transformer?.readableType !== undefined) throw new RangeError("Failed to construct 'TransformStream': Invalid readableType is specified");
		if (transformer?.writableType !== undefined) throw new RangeError("Failed to construct 'TransformStream': Invalid writableType is specified");
		const controller = Object.create(TransformStreamDefaultController.prototype);
		const t = { backpressure: undefined, backpressureChange: null, controller, finish: null };
		slots.set(this, t);
		const start = deferred();
		const tc = { stream: this, transform: null, flush: null, cancel: null };
		slots.set(controller, tc);
		const fn = name => {
			const f = transformer?.[name];
			if (f !== undefined && typeof f !== 'function') throw new TypeError(`${name} must be a function`);
			return f;
		};
		const transform = fn('transform'), flush = fn('flush'), cancel = fn('cancel'), startFn = fn('start');
		tc.transform = chunk => (transform ? promiseCall(() => transform.call(transformer, chunk, controller))
			: promiseCall(() => controller.enqueue(chunk)));
		tc.flush = () => (flush ? promiseCall(() => flush.call(transformer, controller)) : Promise.resolve());
		tc.cancel = reason => (cancel ? promiseCall(() => cancel.call(transformer, reason)) : Promise.resolve());
		t.writable = new WritableStream({
			start: () => start.promise,
			write: chunk => {
				if (t.backpressure) {
					return t.backpressureChange.promise.then(() => {
						const ws = S(t.writable);
						if (ws.state === 'erroring') throw ws.storedError;
						return tc.transform(chunk).catch(e => {
							errorTransform(this, e);
							throw e;
						});
					});
				}
				return tc.transform(chunk).catch(e => {
					errorTransform(this, e);
					throw e;
				});
			},
			abort: reason => {
				if (t.finish) return t.finish.promise;
				const rc = S(S(t.readable).controller);
				t.finish = deferred();
				tc.cancel(reason).then(() => {
					if (S(t.readable).state === 'errored') t.finish.reject(S(t.readable).storedError);
					else {
						defaultError(rc, reason);
						t.finish.resolve();
					}
				}, e => {
					defaultError(rc, e);
					t.finish.reject(e);
				});
				return t.finish.promise;
			},
			close: () => {
				if (t.finish) return t.finish.promise;
				const rc = S(S(t.readable).controller);
				t.finish = deferred();
				tc.flush().then(() => {
					if (S(t.readable).state === 'errored') t.finish.reject(S(t.readable).storedError);
					else {
						if (canClose(rc)) controllerClose(rc);
						t.finish.resolve();
					}
				}, e => {
					defaultError(rc, e);
					t.finish.reject(e);
				});
				return t.finish.promise;
			},
		}, writableStrategy);
		t.readable = new ReadableStream({
			start: () => start.promise,
			pull: () => {
				setTransformBackpressure(this, false);
				return t.backpressureChange.promise;
			},
			cancel: reason => {
				if (t.finish) return t.finish.promise;
				t.finish = deferred();
				tc.cancel(reason).then(() => {
					const ws = S(t.writable);
					if (ws.state === 'errored') t.finish.reject(ws.storedError);
					else {
						errorWritableAndUnblock(this, reason);
						t.finish.resolve();
					}
				}, e => {
					errorWritableAndUnblock(this, e);
					t.finish.reject(e);
				});
				return t.finish.promise;
			},
		}, readableStrategy);
		setTransformBackpressure(this, true);
		start.resolve(startFn ? startFn.call(transformer, controller) : undefined);
	}
	get readable() { return S(this).readable; }
	get writable() { return S(this).writable; }
}

function controllerClose(rc) {
	rc.closeRequested = true;
	if (rc.queue.length === 0) {
		clearAlgorithms(rc);
		closeStream(rc.stream);
	}
}

function setTransformBackpressure(stream, bp) {
	const t = S(stream);
	if (t.backpressureChange) t.backpressureChange.resolve();
	t.backpressureChange = deferred();
	t.backpressure = bp;
}

function errorTransform(stream, e) {
	const t = S(stream);
	defaultError(S(S(t.readable).controller), e);
	errorWritableAndUnblock(stream, e);
}

function errorWritableAndUnblock(stream, e) {
	const t = S(stream);
	const wc = S(S(t.writable).controller);
	if (S(t.writable).state === 'writable') {
		clearWritable(wc);
		startErroring(t.writable, e);
	}
	if (t.backpressure) setTransformBackpressure(stream, false);
}

class TransformStreamDefaultController {
	constructor() { api.illegal('TransformStreamDefaultController'); }
	get desiredSize() { return desiredSize(S(S(S(S(this).stream).readable).controller)); }
	enqueue(chunk) {
		const stream = S(this).stream;
		const t = S(stream);
		const rc = S(S(t.readable).controller);
		if (!canClose(rc)) throw new TypeError('Readable side is not in a state that permits enqueue');
		try { defaultEnqueue(rc, chunk); } catch (e) {
			errorWritableAndUnblock(stream, e);
			throw S(t.readable).storedError;
		}
		const bp = !shouldPull(rc);
		if (bp !== t.backpressure) setTransformBackpressure(stream, true);
	}
	error(e) { errorTransform(S(this).stream, e); }
	terminate() {
		const stream = S(this).stream;
		const t = S(stream);
		const rc = S(S(t.readable).controller);
		if (canClose(rc)) controllerClose(rc);
		errorWritableAndUnblock(stream, new TypeError('TransformStream terminated'));
	}
}

// ── Queuing strategies ──────────────────────────────────────────────────

const strategies = new WeakMap();
function strategyHwm(init, what) {
	if (init === null || typeof init !== 'object' || !('highWaterMark' in init))
		throw new TypeError(`Failed to construct '${what}': Failed to read the 'highWaterMark' property from 'QueuingStrategyInit': Required member is undefined.`);
	return Number(init.highWaterMark);
}
const byteSize = function size(chunk) { return chunk.byteLength; };
const countSize = function size() { return 1; };
class ByteLengthQueuingStrategy {
	constructor(init) { api.needs('ByteLengthQueuingStrategy', 1, arguments.length); strategies.set(this, strategyHwm(init, 'ByteLengthQueuingStrategy')); }
	get highWaterMark() { return strategies.get(this); }
	get size() { return byteSize; }
}
class CountQueuingStrategy {
	constructor(init) { api.needs('CountQueuingStrategy', 1, arguments.length); strategies.set(this, strategyHwm(init, 'CountQueuingStrategy')); }
	get highWaterMark() { return strategies.get(this); }
	get size() { return countSize; }
}

for (const c of [ReadableStream, ReadableStreamDefaultReader, ReadableStreamBYOBReader, ReadableStreamBYOBRequest,
	ReadableByteStreamController, ReadableStreamDefaultController, TransformStream, TransformStreamDefaultController,
	WritableStream, WritableStreamDefaultWriter, WritableStreamDefaultController, ByteLengthQueuingStrategy, CountQueuingStrategy])
	Object.defineProperty(c.prototype, Symbol.toStringTag, { configurable: true, value: c.name });

// readAll is every byte of a readable stream of bytes.
internal.readAll = async stream => {
	const reader = stream.getReader();
	const chunks = [];
	let n = 0;
	for (;;) {
		const { value, done } = await reader.read();
		if (done) break;
		if (!(value instanceof Uint8Array)) throw new TypeError('Received non-Uint8Array chunk');
		chunks.push(value);
		n += value.length;
	}
	const out = new Uint8Array(n);
	let at = 0;
	for (const c of chunks) {
		out.set(c, at);
		at += c.length;
	}
	return out;
};
internal.disturbed = stream => S(stream).disturbed;

// ── transferring streams ────────────────────────────────────────────────

// A transferred stream is a pipe over a channel: the cross-realm
// transforms of the Streams Standard, a writable stream here whose chunks
// go over one port to a readable stream made of the other where the
// stream went, or the other way about.
const pipeTo = ReadableStream.prototype.pipeTo;
const pack = (port, type, value) => internal.portPost(port, { type, value });
function packHandlingError(port, type, value) {
	try {
		pack(port, type, value);
	} catch (e) {
		pack(port, 'error', e);
		throw e;
	}
}

function crossRealmReadable(port) {
	let controller;
	const stream = new ReadableStream({
		start: c => { controller = c; },
		pull: () => pack(port, 'pull'),
		cancel: reason => {
			try {
				packHandlingError(port, 'error', reason);
			} finally {
				internal.portClose(port);
			}
		},
	}, { highWaterMark: 0, size: () => 1 });
	internal.portSink(port, ({ type, value }) => {
		if (type === 'chunk') controller.enqueue(value);
		else if (type === 'close') {
			controller.close();
			internal.portClose(port);
		} else if (type === 'error') {
			controller.error(value);
			internal.portClose(port);
		}
	});
	return stream;
}

function crossRealmWritable(port) {
	let controller, backpressure = deferred();
	const relieve = () => {
		backpressure?.resolve();
		backpressure = undefined;
	};
	const relieved = () => {
		const d = deferred();
		d.resolve();
		return d;
	};
	const stream = new WritableStream({
		start: c => { controller = c; },
		write: chunk => {
			backpressure ??= relieved();
			return backpressure.promise.then(() => {
				backpressure = deferred();
				try {
					packHandlingError(port, 'chunk', chunk);
				} catch (e) {
					internal.portClose(port);
					throw e;
				}
			});
		},
		close: () => {
			pack(port, 'close');
			internal.portClose(port);
		},
		abort: reason => {
			try {
				packHandlingError(port, 'error', reason);
			} finally {
				internal.portClose(port);
			}
		},
	}, { highWaterMark: 1, size: () => 1 });
	internal.portSink(port, ({ type, value }) => {
		if (type === 'pull') relieve();
		else if (type === 'error') {
			controller.error(value);
			relieve();
		}
	});
	return stream;
}

// streamKind is the interface of the stream o is, or '' for another
// object, and streamLocked whether it is locked, a transform stream's
// readable or writable side.
internal.streamKind = o => {
	if (!slots.has(o)) return '';
	for (const C of [ReadableStream, WritableStream, TransformStream]) if (o instanceof C) return C.name;
	return '';
};
internal.streamLocked = o => {
	const t = S(o);
	return o instanceof TransformStream ? !!(S(t.readable).reader || S(t.writable).writer) : !!(t.reader || t.writer);
};
// sendStream sets stream o up to go over new channels: the ports to
// transfer, and start, which pipes it once they have moved.
internal.sendStream = o => {
	const out = (rs, start) => {
		const [a, b] = internal.channel();
		return { port: b, start: () => handled(start(a)) };
	};
	const sides = [];
	const readable = rs => sides.push(out(rs, a => pipeTo.call(rs, crossRealmWritable(a))));
	const writable = ws => sides.push(out(ws, a => pipeTo.call(crossRealmReadable(a), ws)));
	if (o instanceof TransformStream) {
		readable(S(o).readable);
		writable(S(o).writable);
	} else if (o instanceof ReadableStream) readable(o);
	else writable(o);
	return { ports: sides.map(x => x.port), start: () => sides.forEach(x => x.start()) };
};
// receiveStream is the stream of interface kind sent over ports.
internal.receiveStream = (kind, ports) => {
	if (kind === 'ReadableStream') return crossRealmReadable(ports[0]);
	if (kind === 'WritableStream') return crossRealmWritable(ports[0]);
	const t = Object.create(TransformStream.prototype);
	slots.set(t, { readable: crossRealmReadable(ports[0]), writable: crossRealmWritable(ports[1]) });
	return t;
};

return {
	ReadableStream, ReadableStreamDefaultReader, ReadableStreamBYOBReader, ReadableStreamBYOBRequest,
	ReadableByteStreamController, ReadableStreamDefaultController, TransformStream, TransformStreamDefaultController,
	WritableStream, WritableStreamDefaultWriter, WritableStreamDefaultController, ByteLengthQueuingStrategy, CountQueuingStrategy,
};
})
