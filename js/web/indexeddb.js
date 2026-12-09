// IndexedDB: the window's indexedDB, the connections it opens to its
// origin's databases, the transactions, object stores, indexes, requests
// and cursors that read and write them, as Chrome has them. The databases
// are the host's (js/idb.go), which this asks to do each request as it
// comes to run.
(function (h, g, api, shared) {
'use strict';
const { DOMException, EventTarget, Event, needs, illegal } = api;
const made = Symbol();
const fail = (iface, op) => `Failed to execute '${op}' on '${iface}': `;
const exception = (iface, op, msg, name) => new DOMException(fail(iface, op) + msg, name);
const readError = (iface, prop, msg, name) => new DOMException(`Failed to read the '${prop}' property from '${iface}': ${msg}`, name);
const setError = (iface, prop, msg, name) => new DOMException(`Failed to set the '${prop}' property on '${iface}': ${msg}`, name);
const stringList = shared.stringList;

// order puts the members names of C's prototype in that order, after the
// others.
const order = (C, names) => {
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(C.prototype, k);
		delete C.prototype[k];
		Object.defineProperty(C.prototype, k, d);
	}
};

// The host's events for this window's requests and connections come
// through one function of the first window of the VM to listen, to that
// of the window each is of, as do its tasks, which the host queues with
// the page's others, in order.
const hub = api.shared.idb ??= { next: 0, waiting: new Map(), tasks: [] };
const task = fn => {
	hub.tasks.push(fn);
	h.idbTask();
};
if (!hub.listening) {
	hub.listening = true;
	h.idbListen(json => {
		if (!json) {
			try {
				hub.tasks.shift()();
			} catch (e) {
				api.reportError(e);
			}
			return;
		}
		const m = JSON.parse(json);
		hub.waiting.get(m.req !== undefined ? 'r' + m.req : 'c' + m.conn)?.(m);
	});
}

// ── keys ────────────────────────────────────────────────────────────────

// A key is kept encoded, as a string whose order is the keys': a tag, and
// for a number or date the bits of its float64, big-endian, the sign bit
// set for one not negative and every bit flipped for one negative; for a
// string its UTF-16 code units, big-endian, or for binary its bytes, each
// zero byte escaped as 0 1 and ended with 0 0; for an array its items'
// encodings, ended with 0. Each character is a byte.
const NUMBER = 0x10, DATE = 0x20, STRING = 0x30, BINARY = 0x40, ARRAY = 0x50;
const dv = new DataView(new ArrayBuffer(8));
const fromBytes = String.fromCharCode;

function numberBytes(n) {
	dv.setFloat64(0, n === 0 ? 0 : n);
	const neg = dv.getUint8(0) & 0x80;
	let s = '';
	for (let i = 0; i < 8; i++) {
		const b = dv.getUint8(i);
		s += fromBytes(neg ? ~b & 0xff : i === 0 ? b | 0x80 : b);
	}
	return s;
}

const byte = b => b === 0 ? '\0\x01' : fromBytes(b);

const dateValue = v => {
	try {
		return Date.prototype.getTime.call(v);
	} catch {
		return undefined;
	}
};
const bufferBytes = v => {
	if (v instanceof ArrayBuffer) return new Uint8Array(v);
	if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
	return null;
};

// encode is the key v converts to, as IndexedDB's "convert a value to a
// key" has it, encoded, or null for an invalid one.
function encode(v, seen = []) {
	if (typeof v === 'number') return Number.isNaN(v) ? null : fromBytes(NUMBER) + numberBytes(v);
	if (typeof v === 'string') {
		let s = fromBytes(STRING);
		for (let i = 0; i < v.length; i++) {
			const c = v.charCodeAt(i);
			s += byte(c >> 8) + byte(c & 0xff);
		}
		return s + '\0\0';
	}
	if (v === null || typeof v !== 'object') return null;
	const t = dateValue(v);
	if (t !== undefined) return Number.isNaN(t) ? null : fromBytes(DATE) + numberBytes(t);
	const b = bufferBytes(v);
	if (b) {
		if (b.buffer.detached) return null;
		let s = fromBytes(BINARY);
		for (const x of b) s += byte(x);
		return s + '\0\0';
	}
	if (Array.isArray(v)) {
		if (seen.includes(v)) return null;
		seen.push(v);
		let s = fromBytes(ARRAY);
		const n = Math.min(Math.max(Math.trunc(Number(v.length)) || 0, 0), Number.MAX_SAFE_INTEGER);
		for (let i = 0; i < n; i++) {
			if (!Object.prototype.hasOwnProperty.call(v, i)) return null;
			const k = encode(v[i], seen);
			if (k === null) return null;
			s += k;
		}
		seen.pop();
		return s + '\0';
	}
	return null;
}

// decode is the value of key k, as "convert a key to a value" has it.
function decode(k) {
	const at = { i: 0 };
	return decodeAt(k, at);
}

function decodeAt(k, at) {
	const tag = k.charCodeAt(at.i++);
	if (tag === NUMBER || tag === DATE) {
		const neg = !(k.charCodeAt(at.i) & 0x80);
		for (let j = 0; j < 8; j++) {
			const b = k.charCodeAt(at.i + j);
			dv.setUint8(j, neg ? ~b & 0xff : j === 0 ? b & 0x7f : b);
		}
		at.i += 8;
		const n = dv.getFloat64(0);
		return tag === DATE ? new Date(n) : n;
	}
	if (tag === ARRAY) {
		const out = [];
		while (k.charCodeAt(at.i) !== 0) out.push(decodeAt(k, at));
		at.i++;
		return out;
	}
	const bytes = [];
	for (;;) {
		const c = k.charCodeAt(at.i);
		if (c === 0) {
			const d = k.charCodeAt(at.i + 1);
			at.i += 2;
			if (d === 0) break;
			bytes.push(0);
		} else {
			bytes.push(c);
			at.i++;
		}
	}
	if (tag === BINARY) return new Uint8Array(bytes).buffer;
	let s = '';
	for (let j = 0; j + 1 < bytes.length; j += 2) s += fromBytes(bytes[j] << 8 | bytes[j + 1]);
	return s;
}

const cmp = (a, b) => a < b ? -1 : a > b ? 1 : 0;

// keyOf is the key v converts to, encoded, thrown for an invalid one as
// operation op of iface throws it.
function keyOf(v, iface, op) {
	const k = encode(v);
	if (k === null) throw exception(iface, op, 'The parameter is not a valid key.', 'DataError');
	return k;
}

// ── key paths ───────────────────────────────────────────────────────────

const identifier = /^[$_\p{ID_Start}][$‌‍\p{ID_Continue}]*$/u;
const validPath = p => typeof p === 'string' ? p === '' || p.split('.').every(s => identifier.test(s)) : Array.isArray(p) && p.length > 0 && p.every(s => typeof s === 'string' && validPath(s));

// keyPathOf is the key path v, a string or a sequence of strings, as an
// IDL (DOMString or sequence<DOMString>) converts it.
const keyPathOf = v => v !== null && typeof v === 'object' && typeof v[Symbol.iterator] === 'function' ? [...v].map(String) : String(v);

const FAILURE = Symbol('failure');

// evaluate is the value key path p gives for value v, or FAILURE.
function evaluate(v, p) {
	if (Array.isArray(p)) {
		const out = [];
		for (const q of p) {
			const r = evaluate(v, q);
			if (r === FAILURE) return FAILURE;
			out.push(r);
		}
		return out;
	}
	if (p === '') return v;
	for (const id of p.split('.')) {
		if (typeof v === 'string' && id === 'length') v = v.length;
		else if (Array.isArray(v) && id === 'length') v = v.length;
		else if ((id === 'size' || id === 'type') && v instanceof g.Blob) v = v[id];
		else if ((id === 'name' || id === 'lastModified') && v instanceof g.File) v = v[id];
		else {
			if (v === null || typeof v !== 'object' && typeof v !== 'function') return FAILURE;
			if (!Object.prototype.hasOwnProperty.call(v, id)) return FAILURE;
			v = v[id];
		}
	}
	return v;
}

// extract is the key key path p gives for value v, encoded: null if the
// value is not a valid key, FAILURE if there is none; with multi, the
// keys of each item of an array it gives, as a list.
function extract(v, p, multi) {
	const r = evaluate(v, p);
	if (r === FAILURE) return FAILURE;
	if (!multi || !Array.isArray(r)) return encode(r);
	const out = [];
	for (let i = 0; i < r.length; i++) {
		if (!Object.prototype.hasOwnProperty.call(r, i)) continue;
		const k = encode(r[i]);
		if (k !== null && !out.includes(k)) out.push(k);
	}
	return out;
}

// canInject reports whether a key can be put in value v at key path p.
function canInject(v, p) {
	const ids = p.split('.');
	for (const id of ids.slice(0, -1)) {
		if (v === null || typeof v !== 'object') return false;
		if (!Object.prototype.hasOwnProperty.call(v, id)) return true;
		v = v[id];
	}
	return v !== null && typeof v === 'object';
}

function inject(v, p, key) {
	const ids = p.split('.');
	for (const id of ids.slice(0, -1)) {
		if (!Object.prototype.hasOwnProperty.call(v, id)) Object.defineProperty(v, id, { value: {}, writable: true, enumerable: true, configurable: true });
		v = v[id];
	}
	Object.defineProperty(v, ids.at(-1), { value: key, writable: true, enumerable: true, configurable: true });
}

// indexKeys are the keys of value v in each index of store meta st, by
// name.
function indexKeys(st, v) {
	const out = {};
	for (const ix of st.indexes.values()) {
		const k = extract(v, ix.keyPath, ix.multiEntry);
		if (k === FAILURE || k === null) continue;
		out[ix.name] = Array.isArray(k) ? k : [k];
	}
	return out;
}

// pathOut is key path p as handle o gives it, the same array each time.
const paths = new WeakMap();
const pathOut = (o, p) => {
	if (!Array.isArray(p)) return p;
	let a = paths.get(o);
	if (!a) paths.set(o, a = [...p]);
	return a;
};

// ── key ranges ──────────────────────────────────────────────────────────

const ranges = new WeakMap();
const rangeOf = o => ranges.get(o) ?? illegal('IDBKeyRange');

class IDBKeyRange {
	constructor(t, r) {
		if (t !== made) illegal('IDBKeyRange');
		ranges.set(this, r);
	}
	get lower() { const r = rangeOf(this); return r.lower === '' ? undefined : decode(r.lower); }
	get upper() { const r = rangeOf(this); return r.upper === '' ? undefined : decode(r.upper); }
	get lowerOpen() { return rangeOf(this).lowerOpen; }
	get upperOpen() { return rangeOf(this).upperOpen; }
	includes(key) {
		const r = rangeOf(this);
		needs(`'includes' on 'IDBKeyRange'`, 1, arguments.length, true);
		return within(r, keyOf(key, 'IDBKeyRange', 'includes'));
	}
	static bound(lower, upper, lowerOpen = false, upperOpen = false) {
		needs(`'bound' on 'IDBKeyRange'`, 2, arguments.length, true);
		const l = keyOf(lower, 'IDBKeyRange', 'bound'), u = keyOf(upper, 'IDBKeyRange', 'bound');
		if (l > u) throw exception('IDBKeyRange', 'bound', 'The lower key is greater than the upper key.', 'DataError');
		if (l === u && (lowerOpen || upperOpen)) throw exception('IDBKeyRange', 'bound', 'The lower key and upper key are equal and one of the bounds is open.', 'DataError');
		return new IDBKeyRange(made, { lower: l, upper: u, lowerOpen: !!lowerOpen, upperOpen: !!upperOpen });
	}
	static lowerBound(lower, open = false) {
		needs(`'lowerBound' on 'IDBKeyRange'`, 1, arguments.length, true);
		return new IDBKeyRange(made, { lower: keyOf(lower, 'IDBKeyRange', 'lowerBound'), upper: '', lowerOpen: !!open, upperOpen: true });
	}
	static only(value) {
		needs(`'only' on 'IDBKeyRange'`, 1, arguments.length, true);
		const k = keyOf(value, 'IDBKeyRange', 'only');
		return new IDBKeyRange(made, { lower: k, upper: k, lowerOpen: false, upperOpen: false });
	}
	static upperBound(upper, open = false) {
		needs(`'upperBound' on 'IDBKeyRange'`, 1, arguments.length, true);
		return new IDBKeyRange(made, { lower: '', upper: keyOf(upper, 'IDBKeyRange', 'upperBound'), lowerOpen: true, upperOpen: !!open });
	}
}

function within(r, k) {
	if (r.lower !== '' && (k < r.lower || k === r.lower && r.lowerOpen)) return false;
	if (r.upper !== '' && (k > r.upper || k === r.upper && r.upperOpen)) return false;
	return true;
}

// queryOf is the key range v gives, as "convert a value to a key range"
// has it: null for undefined or null unless required.
function queryOf(v, iface, op, required) {
	if (v instanceof IDBKeyRange) return rangeOf(v);
	if (v === undefined || v === null) {
		if (required) throw exception(iface, op, 'No key or key range specified.', 'DataError');
		return null;
	}
	const k = keyOf(v, iface, op);
	return { lower: k, upper: k, lowerOpen: false, upperOpen: false };
}

const rangeJSON = r => r ? JSON.stringify({ Lower: r.lower, Upper: r.upper, LowerOpen: r.lowerOpen, UpperOpen: r.upperOpen }) : null;

// ── requests ────────────────────────────────────────────────────────────

const requests = new WeakMap();
const requestOf = o => requests.get(o) ?? illegal('IDBRequest');

class IDBRequest extends EventTarget {
	constructor(t, source, tx) {
		if (t !== made) illegal('IDBRequest');
		super();
		requests.set(this, { done: false, result: undefined, error: null, source, tx });
		api.setEventParent(this, () => requestOf(this).tx?.object ?? null);
	}
	get result() {
		const r = requestOf(this);
		if (!r.done) throw readError('IDBRequest', 'result', 'The request has not finished.', 'InvalidStateError');
		return r.result;
	}
	get error() {
		const r = requestOf(this);
		if (!r.done) throw readError('IDBRequest', 'error', 'The request has not finished.', 'InvalidStateError');
		return r.error;
	}
	get source() { return requestOf(this).source ?? null; }
	get transaction() { return requestOf(this).tx?.object ?? null; }
	get readyState() { return requestOf(this).done ? 'done' : 'pending'; }
}
api.eventHandlers(IDBRequest.prototype, ['success', 'error']);

class IDBOpenDBRequest extends IDBRequest {
	constructor(t) {
		if (t !== made) illegal('IDBOpenDBRequest');
		super(made, null, null);
	}
}
api.eventHandlers(IDBOpenDBRequest.prototype, ['blocked', 'upgradeneeded']);

class IDBVersionChangeEvent extends Event {
	#old;
	#new;
	#loss;
	#message;
	constructor(type, init = undefined) {
		needs('IDBVersionChangeEvent', 1, arguments.length);
		super(type, init);
		const o = init ?? {};
		this.#old = o.oldVersion === undefined ? 0 : Number(o.oldVersion);
		this.#new = o.newVersion === undefined || o.newVersion === null ? null : Number(o.newVersion);
		this.#loss = o.dataLoss === undefined ? 'none' : String(o.dataLoss);
		if (this.#loss !== 'none' && this.#loss !== 'total') throw new TypeError(`Failed to construct 'IDBVersionChangeEvent': Failed to read the 'dataLoss' property from 'IDBVersionChangeEventInit': The provided value '${this.#loss}' is not a valid enum value of type IDBDataLossAmount.`);
		this.#message = '';
	}
	get oldVersion() { return this.#old; }
	get newVersion() { return this.#new; }
	get dataLoss() { return this.#loss; }
	get dataLossMessage() { return this.#message; }
}

const versionEvent = (type, oldVersion, newVersion) => new IDBVersionChangeEvent(type, { oldVersion, newVersion });

// fire dispatches event ev at request r of transaction tx, tx active as
// it does, and aborts tx if a listener threw or, for an error event, no
// listener canceled it.
function fire(tx, target, ev) {
	if (tx && tx.state === 'inactive') tx.state = 'active';
	api.fireNative(target, ev);
	if (!tx || tx.state !== 'active') return;
	tx.state = 'inactive';
	if (api.listenersThrew(ev)) abort(tx, new DOMException('Uncaught exception in event handler.', 'AbortError'));
	else if (ev.type === 'error' && !ev.defaultPrevented) abort(tx, requestOf(target).error);
}

// ── transactions ────────────────────────────────────────────────────────

// A transaction's state: its connection, mode, the names of the object
// stores in its scope, its requests not yet done, and once it starts, its
// id in the host.
const txs = new WeakMap();
const txOf = o => txs.get(o) ?? illegal('IDBTransaction');
// live are the transactions not yet finished of the VM's windows, in the
// order they were made, which start as those before them whose scopes
// overlap theirs and one of which writes finish.
const live = hub.live ??= [];

class IDBTransaction extends EventTarget {
	constructor(t, tx) {
		if (t !== made) illegal('IDBTransaction');
		super();
		txs.set(this, tx);
		api.setEventParent(this, () => txOf(this).conn.object);
	}
	get objectStoreNames() {
		const tx = txOf(this);
		return stringList(tx.mode === 'versionchange' ? [...tx.conn.stores.keys()].sort() : tx.scope.slice());
	}
	get mode() { return txOf(this).mode; }
	get durability() { return txOf(this).durability; }
	get db() { return txOf(this).conn.object; }
	get error() { return txOf(this).error; }
	abort() {
		const tx = txOf(this);
		if (tx.state === 'committing' || tx.state === 'finished') throw exception('IDBTransaction', 'abort', 'The transaction has finished.', 'InvalidStateError');
		tx.state = 'inactive';
		abort(tx, null);
	}
	commit() {
		const tx = txOf(this);
		if (tx.state === 'committing' || tx.state === 'finished') throw exception('IDBTransaction', 'commit', 'The transaction has finished.', 'InvalidStateError');
		if (tx.state !== 'active') throw exception('IDBTransaction', 'commit', 'The transaction is not active.', 'InvalidStateError');
		commit(tx);
	}
	objectStore(name) {
		const tx = txOf(this);
		needs(`'objectStore' on 'IDBTransaction'`, 1, arguments.length, true);
		name = String(name);
		if (tx.state === 'finished' || tx.state === 'committing') throw exception('IDBTransaction', 'objectStore', 'The transaction has finished.', 'InvalidStateError');
		const meta = tx.conn.stores.get(name);
		if (!meta || tx.mode !== 'versionchange' && !tx.scope.includes(name)) throw exception('IDBTransaction', 'objectStore', 'The specified object store was not found.', 'NotFoundError');
		return storeHandle(tx, meta);
	}
}
api.eventHandlers(IDBTransaction.prototype, ['abort', 'complete', 'error']);
order(IDBTransaction, 'abort commit objectStore');

function newTx(conn, scope, mode, durability) {
	const tx = { conn, scope, mode, durability, state: 'active', requests: [], running: false, error: null, id: 0, stores: new Map() };
	tx.object = new IDBTransaction(made, tx);
	conn.txs.add(tx);
	live.push(tx);
	task(() => {
		if (tx.state === 'active') tx.state = 'inactive';
		pump(tx);
	});
	return tx;
}

const overlaps = (a, b) => a.mode === 'versionchange' || b.mode === 'versionchange' || a.scope.some(n => b.scope.includes(n));

// schedule starts each transaction that may.
function schedule() {
	for (let i = 0; i < live.length; i++) {
		const tx = live[i];
		if (tx.id || tx.state === 'finished') continue;
		const blocked = live.slice(0, i).some(u => u.conn.name === tx.conn.name && u.conn.origin === tx.conn.origin &&
			(tx.mode !== 'readonly' || u.mode !== 'readonly') && overlaps(tx, u));
		if (blocked) continue;
		tx.id = h.idbBegin(tx.conn.id);
		pump(tx);
	}
}

// request places a request, made by source, to do op, which gives its
// result or throws its error, in transaction tx.
function request(tx, source, op, r = null) {
	if (!r) r = new IDBRequest(made, source, tx);
	const rq = requestOf(r);
	rq.done = false;
	rq.op = op;
	tx.requests.push(r);
	pump(tx);
	return r;
}

// pump does the next request of transaction tx, once it started, firing
// success or error at it, and commits tx once it has none and is
// inactive, or committing. A request is done two tasks on, as Chrome's
// come back from its database's process, after a timer of no delay set
// as it is made.
function pump(tx) {
	if (!tx.id || tx.running || tx.state === 'finished') return;
	if (!tx.requests.length) {
		if (tx.state === 'inactive' || tx.state === 'committing') end(tx);
		return;
	}
	tx.running = true;
	task(() => task(() => {
		tx.running = false;
		if (tx.state === 'finished' || !tx.requests.length) return;
		const r = tx.requests.shift();
		if (typeof r === 'function') {
			r();
			pump(tx);
			return;
		}
		const rq = requestOf(r);
		try {
			rq.result = rq.op();
			rq.error = null;
		} catch (e) {
			rq.result = undefined;
			rq.error = e;
		}
		rq.done = true;
		if (rq.error) fire(tx, r, new Event('error', { bubbles: true, cancelable: true }));
		else fire(tx, r, new Event('success'));
		pump(tx);
	}));
}

function commit(tx) {
	tx.state = 'committing';
	pump(tx);
}

// end commits transaction tx, which has no requests left.
function end(tx) {
	if (tx.ended) return;
	tx.ended = true;
	tx.state = 'committing';
	h.idbEnd(tx.id, true);
	task(() => {
		if (tx.state !== 'committing') return;
		tx.state = 'finished';
		api.fireNative(tx.object, new Event('complete'));
		if (tx.upgrade) upgraded(tx, null);
	});
	finished(tx);
}

// abort aborts transaction tx with error, undoing what it did, as
// "abort a transaction" has it.
function abort(tx, error) {
	if (tx.id) h.idbEnd(tx.id, false);
	if (tx.upgrade) revert(tx);
	tx.state = 'finished';
	if (error) tx.error = error;
	const left = tx.requests.splice(0).filter(r => typeof r !== 'function');
	tx.ended = true;
	finished(tx);
	for (const r of left) {
		task(() => {
			const rq = requestOf(r);
			rq.done = true;
			rq.result = undefined;
			rq.error = new DOMException('The transaction was aborted, so the request cannot be fulfilled.', 'AbortError');
			api.fireNative(r, new Event('error', { bubbles: true, cancelable: true }));
		});
	}
	task(() => {
		api.fireNative(tx.object, new Event('abort', { bubbles: true }));
		if (tx.upgrade) upgraded(tx, new DOMException('Version change transaction was aborted in upgradeneeded event handler.', 'AbortError'));
	});
}

// finished takes transaction tx, which committed or aborted, from those
// live, starting those it held up, and closes its connection if closing.
function finished(tx) {
	const i = live.indexOf(tx);
	if (i >= 0) live.splice(i, 1);
	tx.conn.txs.delete(tx);
	if (tx.conn.closing && !tx.conn.txs.size) closed(tx.conn);
	schedule();
}

// ── databases ───────────────────────────────────────────────────────────

// A connection's state: its id in the host, its database's name and
// version, its object stores by name, each with its indexes, and its
// transactions not finished.
const conns = new WeakMap();
const connOf = o => conns.get(o) ?? illegal('IDBDatabase');

function storeMeta(s) {
	const st = { name: s.name, keyPath: s.keyPath, autoIncrement: s.autoIncrement, indexes: new Map() };
	for (const ix of s.indexes ?? []) st.indexes.set(ix.name, { ...ix, store: st });
	return st;
}

function connect(id, name, version, stores) {
	const conn = { id, name, origin: g.origin, version, stores: new Map(), txs: new Set(), closing: false };
	for (const s of stores ?? []) conn.stores.set(s.name, storeMeta(s));
	conn.object = new IDBDatabase(made, conn);
	hub.waiting.set('c' + id, m => {
		if (m.t !== 'versionchange' || conn.closing) return;
		api.fireNative(conn.object, versionEvent('versionchange', m.old, m.new));
	});
	return conn;
}

function closed(conn) {
	if (conn.gone) return;
	conn.gone = true;
	hub.waiting.delete('c' + conn.id);
	h.idbClosed(conn.id);
}

class IDBDatabase extends EventTarget {
	constructor(t, conn) {
		if (t !== made) illegal('IDBDatabase');
		super();
		conns.set(this, conn);
	}
	get name() { return connOf(this).name; }
	get version() { return connOf(this).version; }
	get objectStoreNames() { return stringList([...connOf(this).stores.keys()].sort()); }
	close() {
		const conn = connOf(this);
		conn.closing = true;
		if (!conn.txs.size) closed(conn);
	}
	createObjectStore(name, options = undefined) {
		const conn = connOf(this);
		needs(`'createObjectStore' on 'IDBDatabase'`, 1, arguments.length, true);
		name = String(name);
		const o = options ?? {};
		const keyPath = o.keyPath === undefined || o.keyPath === null ? null : keyPathOf(o.keyPath);
		const autoIncrement = !!o.autoIncrement;
		const tx = conn.upgrade;
		if (!tx) throw exception('IDBDatabase', 'createObjectStore', 'The database is not running a version change transaction.', 'InvalidStateError');
		if (tx.state !== 'active') throw exception('IDBDatabase', 'createObjectStore', 'The transaction is not active.', 'TransactionInactiveError');
		if (keyPath !== null && !validPath(keyPath)) throw exception('IDBDatabase', 'createObjectStore', 'The keyPath option is not a valid key path.', 'SyntaxError');
		if (conn.stores.has(name)) throw exception('IDBDatabase', 'createObjectStore', 'An object store with the specified name already exists.', 'ConstraintError');
		if (autoIncrement && (keyPath === '' || Array.isArray(keyPath))) throw exception('IDBDatabase', 'createObjectStore', 'The autoIncrement option was set but the keyPath option was empty or an array.', 'InvalidAccessError');
		h.idbSchema(tx.id, JSON.stringify({ op: 'createStore', store: name, keyPath, autoIncrement }));
		const meta = storeMeta({ name, keyPath, autoIncrement });
		meta.created = true;
		conn.stores.set(name, meta);
		return storeHandle(tx, meta);
	}
	deleteObjectStore(name) {
		const conn = connOf(this);
		needs(`'deleteObjectStore' on 'IDBDatabase'`, 1, arguments.length, true);
		name = String(name);
		const tx = conn.upgrade;
		if (!tx) throw exception('IDBDatabase', 'deleteObjectStore', 'The database is not running a version change transaction.', 'InvalidStateError');
		if (tx.state !== 'active') throw exception('IDBDatabase', 'deleteObjectStore', 'The transaction is not active.', 'TransactionInactiveError');
		const meta = conn.stores.get(name);
		if (!meta) throw exception('IDBDatabase', 'deleteObjectStore', 'The specified object store was not found.', 'NotFoundError');
		h.idbSchema(tx.id, JSON.stringify({ op: 'deleteStore', store: name }));
		conn.stores.delete(name);
		meta.deleted = true;
		for (const ix of meta.indexes.values()) ix.deleted = true;
	}
	transaction(storeNames, mode = undefined, options = undefined) {
		const conn = connOf(this);
		needs(`'transaction' on 'IDBDatabase'`, 1, arguments.length, true);
		const names = typeof storeNames !== 'string' && storeNames !== null && typeof storeNames === 'object' && typeof storeNames[Symbol.iterator] === 'function'
			? [...storeNames].map(String) : [String(storeNames)];
		mode = mode === undefined ? 'readonly' : String(mode);
		if (!['readonly', 'readwrite', 'versionchange'].includes(mode))
			throw new TypeError(fail('IDBDatabase', 'transaction') + `The provided value '${mode}' is not a valid enum value of type IDBTransactionMode.`);
		const durability = options?.durability === undefined ? 'default' : String(options.durability);
		if (!['default', 'strict', 'relaxed'].includes(durability))
			throw new TypeError(fail('IDBDatabase', 'transaction') + `Failed to read the 'durability' property from 'IDBTransactionOptions': The provided value '${durability}' is not a valid enum value of type IDBTransactionDurability.`);
		if (conn.upgrade && conn.upgrade.state !== 'finished') throw exception('IDBDatabase', 'transaction', 'A version change transaction is running.', 'InvalidStateError');
		if (conn.closing) throw exception('IDBDatabase', 'transaction', 'The database connection is closing.', 'InvalidStateError');
		const scope = [...new Set(names)].sort();
		for (const n of scope)
			if (!conn.stores.has(n)) throw exception('IDBDatabase', 'transaction', 'One of the specified object stores was not found.', 'NotFoundError');
		if (!scope.length) throw exception('IDBDatabase', 'transaction', 'The storeNames parameter was empty.', 'InvalidAccessError');
		if (mode === 'versionchange') throw new TypeError(fail('IDBDatabase', 'transaction') + "The mode provided ('versionchange') is not one of 'readonly' or 'readwrite'.");
		const tx = newTx(conn, scope, mode, durability);
		schedule();
		return tx.object;
	}
}
api.eventHandlers(IDBDatabase.prototype, ['abort', 'close', 'error', 'versionchange']);
order(IDBDatabase, 'close createObjectStore deleteObjectStore transaction');

// revert undoes what upgrade transaction tx did to its connection: its
// version, and its object stores and indexes, which take back their
// names.
function revert(tx) {
	const conn = tx.conn;
	conn.version = tx.oldVersion;
	conn.stores = new Map();
	for (const [meta, name, indexes] of tx.before) {
		meta.name = name;
		meta.deleted = false;
		meta.indexes = new Map();
		for (const [ix, n] of indexes) {
			ix.name = n;
			ix.deleted = false;
			meta.indexes.set(n, ix);
		}
		conn.stores.set(name, meta);
	}
	for (const handle of tx.stores.values()) {
		const s = handleOf(handle);
		if (s.meta.created) s.meta.deleted = true;
		for (const ixh of s.indexes.values()) if (indexOf(ixh).meta.created) indexOf(ixh).meta.deleted = true;
	}
}

// upgraded finishes the open request of upgrade transaction tx, which
// committed, or failed with error.
function upgraded(tx, error) {
	const conn = tx.conn, r = tx.openRequest, rq = requestOf(r);
	conn.upgrade = null;
	rq.tx = null;
	h.idbUpgraded(conn.id);
	if (error) {
		conn.closing = true;
		closed(conn);
		rq.result = undefined;
		rq.error = error;
		rq.done = true;
		api.fireNative(r, new Event('error', { bubbles: true, cancelable: true }));
		return;
	}
	rq.result = conn.object;
	rq.done = true;
	api.fireNative(r, new Event('success'));
}

// ── the factory ─────────────────────────────────────────────────────────

class IDBFactory {
	constructor(t) {
		if (t !== made) illegal('IDBFactory');
	}
	cmp(first, second) {
		needs(`'cmp' on 'IDBFactory'`, 2, arguments.length, true);
		return cmp(keyOf(first, 'IDBFactory', 'cmp'), keyOf(second, 'IDBFactory', 'cmp'));
	}
	databases() {
		if (sandboxed) return Promise.reject(new DOMException(fail('IDBFactory', 'databases') + 'Access to the IndexedDB API is denied in this context.', 'SecurityError'));
		return new Promise(ok => task(() => ok(JSON.parse(h.idbDatabases()) ?? [])));
	}
	deleteDatabase(name) {
		needs(`'deleteDatabase' on 'IDBFactory'`, 1, arguments.length, true);
		if (sandboxed) throw denied('deleteDatabase');
		return openRequest(String(name), 0, true);
	}
	open(name, version = undefined) {
		needs(`'open' on 'IDBFactory'`, 1, arguments.length, true);
		name = String(name);
		let v = 0;
		if (version !== undefined) {
			v = Math.trunc(Number(version));
			if (!Number.isFinite(Number(version)) || v < 0 || v > Number.MAX_SAFE_INTEGER)
				throw new TypeError(fail('IDBFactory', 'open') + "Value is outside the 'unsigned long long' value range.");
			if (v === 0) throw new TypeError(fail('IDBFactory', 'open') + 'The version provided must not be 0.');
		}
		if (sandboxed) throw denied('open');
		return openRequest(name, v, false);
	}
}

// A document sandboxed without allow-same-origin, of an opaque origin, may
// not open databases.
const sandboxed = h.sandboxed();
const denied = op => new DOMException(fail('IDBFactory', op) + 'access to the Indexed Database API is denied in this context.', 'SecurityError');

function openRequest(name, version, del) {
	const r = new IDBOpenDBRequest(made);
	const rq = requestOf(r);
	const id = ++hub.next;
	hub.waiting.set('r' + id, m => {
		switch (m.t) {
		case 'blocked':
			api.fireNative(r, versionEvent('blocked', m.old, m.new));
			return;
		case 'deleted':
			hub.waiting.delete('r' + id);
			rq.done = true;
			rq.result = undefined;
			api.fireNative(r, versionEvent('success', m.old, null));
			return;
		case 'error':
			hub.waiting.delete('r' + id);
			rq.done = true;
			rq.error = new DOMException(m.message, m.name);
			api.fireNative(r, new Event('error', { bubbles: true, cancelable: true }));
			return;
		case 'success': {
			hub.waiting.delete('r' + id);
			const conn = connect(m.conn, name, m.version, m.stores);
			rq.done = true;
			rq.result = conn.object;
			api.fireNative(r, new Event('success'));
			return;
		}
		case 'upgrade': {
			hub.waiting.delete('r' + id);
			const conn = connect(m.conn, name, m.new, m.stores);
			const tx = { conn, scope: [], mode: 'versionchange', durability: 'default', state: 'inactive', requests: [], running: false, error: null,
				id: m.tx, stores: new Map(), upgrade: true, openRequest: r, oldVersion: m.old };
			tx.before = [...conn.stores.values()].map(meta => [meta, meta.name, [...meta.indexes.values()].map(ix => [ix, ix.name])]);
			tx.object = new IDBTransaction(made, tx);
			conn.upgrade = tx;
			conn.txs.add(tx);
			live.push(tx);
			rq.tx = tx;
			rq.done = true;
			rq.result = conn.object;
			fire(tx, r, versionEvent('upgradeneeded', m.old, m.new));
			pump(tx);
		}
		}
	});
	h.idbOpen(name, version, id, del);
	return r;
}

// ── object stores ───────────────────────────────────────────────────────

const handles = new WeakMap();
const handleOf = o => handles.get(o) ?? illegal('IDBObjectStore');

// storeHandle is transaction tx's IDBObjectStore for store meta, the same
// each time.
function storeHandle(tx, meta) {
	let s = tx.stores.get(meta);
	if (!s) {
		s = new IDBObjectStore(made, { tx, meta, indexes: new Map() });
		tx.stores.set(meta, s);
	}
	return s;
}

// inactive is the error operation op of iface throws for transaction tx,
// not active.
const inactive = (tx, iface, op) => exception(iface, op, tx.state === 'finished' || tx.state === 'committing' ? 'The transaction has finished.' : 'The transaction is not active.', 'TransactionInactiveError');

// usable checks that store handle s may be used for operation op, which
// writes if write, as IndexedDB's object store operations check it first.
function usable(s, iface, op, write) {
	if (s.meta.deleted) throw exception(iface, op, iface === 'IDBIndex' ? 'The index or its object store has been deleted.' : 'The object store has been deleted.', 'InvalidStateError');
	if (s.tx.state !== 'active') throw inactive(s.tx, iface, op);
	if (write && s.tx.mode === 'readonly') throw exception(iface, op, 'The transaction is read-only.', 'ReadOnlyError');
}

// getAllArgs is the range, count and direction getAll and its kin take:
// a query and count, or their options.
function getAllArgs(iface, op, q, count, records) {
	let dir = 'next';
	const isOptions = records || q !== null && typeof q === 'object' && !(q instanceof IDBKeyRange) && encode(q) === null;
	if (isOptions && q !== undefined) {
		const o = q ?? {};
		q = o.query;
		count = o.count;
		if (o.direction !== undefined) dir = String(o.direction);
		if (!['next', 'nextunique', 'prev', 'prevunique'].includes(dir))
			throw new TypeError(fail(iface, op) + `Failed to read the 'direction' property from 'IDBGetAllOptions': The provided value '${dir}' is not a valid enum value of type IDBCursorDirection.`);
	}
	let n = 0;
	if (count !== undefined) {
		n = Math.trunc(Number(count));
		if (!Number.isFinite(Number(count)) || n < 0 || n > 0xffffffff) throw new TypeError(fail(iface, op) + "Value is outside the 'unsigned long' value range.");
	}
	return [queryOf(q, iface, op, false), n, dir];
}

class IDBObjectStore {
	constructor(t, s) {
		if (t !== made) illegal('IDBObjectStore');
		handles.set(this, s);
	}
	get name() { return handleOf(this).meta.name; }
	set name(v) {
		const s = handleOf(this);
		v = String(v);
		const tx = s.tx;
		if (tx.mode !== 'versionchange') throw setError('IDBObjectStore', 'name', 'The database is not running a version change transaction.', 'InvalidStateError');
		if (s.meta.deleted) throw setError('IDBObjectStore', 'name', 'The object store has been deleted.', 'InvalidStateError');
		if (tx.state !== 'active') throw setError('IDBObjectStore', 'name', 'The transaction is not active.', 'TransactionInactiveError');
		if (v === s.meta.name) return;
		if (tx.conn.stores.has(v)) throw setError('IDBObjectStore', 'name', 'An object store with the specified name already exists.', 'ConstraintError');
		h.idbSchema(tx.id, JSON.stringify({ op: 'renameStore', store: s.meta.name, to: v }));
		tx.conn.stores.delete(s.meta.name);
		s.meta.name = v;
		tx.conn.stores.set(v, s.meta);
	}
	get keyPath() { return pathOut(this, handleOf(this).meta.keyPath); }
	get indexNames() { return stringList([...handleOf(this).meta.indexes.keys()].sort()); }
	get transaction() { return handleOf(this).tx.object; }
	get autoIncrement() { return handleOf(this).meta.autoIncrement; }
	add(value, key = undefined) {
		needs(`'add' on 'IDBObjectStore'`, 1, arguments.length, true);
		return put(this, 'add', value, key, arguments.length > 1, true);
	}
	clear() {
		const s = handleOf(this);
		usable(s, 'IDBObjectStore', 'clear', true);
		return request(s.tx, this, () => {
			h.idbClear(s.tx.id, s.meta.name);
			return undefined;
		});
	}
	count(query = undefined) {
		const s = handleOf(this);
		usable(s, 'IDBObjectStore', 'count', false);
		const r = queryOf(query, 'IDBObjectStore', 'count', false);
		return request(s.tx, this, () => h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'count', 0, 'next'));
	}
	createIndex(name, keyPath, options = undefined) {
		const s = handleOf(this);
		needs(`'createIndex' on 'IDBObjectStore'`, 2, arguments.length, true);
		name = String(name);
		keyPath = keyPathOf(keyPath);
		const unique = !!options?.unique, multiEntry = !!options?.multiEntry;
		const tx = s.tx;
		if (tx.mode !== 'versionchange') throw exception('IDBObjectStore', 'createIndex', 'The database is not running a version change transaction.', 'InvalidStateError');
		if (s.meta.deleted) throw exception('IDBObjectStore', 'createIndex', 'The object store has been deleted.', 'InvalidStateError');
		if (tx.state !== 'active') throw exception('IDBObjectStore', 'createIndex', 'The transaction is not active.', 'TransactionInactiveError');
		if (s.meta.indexes.has(name)) throw exception('IDBObjectStore', 'createIndex', `An index with the specified name already exists.`, 'ConstraintError');
		if (!validPath(keyPath)) throw exception('IDBObjectStore', 'createIndex', 'The keyPath argument contains an invalid key path.', 'SyntaxError');
		if (Array.isArray(keyPath) && multiEntry) throw exception('IDBObjectStore', 'createIndex', 'The keyPath argument was an array and the multiEntry option is true.', 'InvalidAccessError');
		const ix = { name, keyPath, unique, multiEntry, store: s.meta, created: true };
		const keys = [];
		for (const [k, v] of h.idbScan(tx.id, s.meta.name)) {
			const ks = extract(v, keyPath, multiEntry);
			if (ks !== FAILURE && ks !== null) keys.push([k, Array.isArray(ks) ? ks : [ks]]);
		}
		const why = h.idbSchema(tx.id, JSON.stringify({ op: 'createIndex', store: s.meta.name, name, keyPath, unique, multiEntry, keys }));
		s.meta.indexes.set(name, ix);
		if (why) {
			tx.requests.push(() => abort(tx, new DOMException(why, 'ConstraintError')));
			pump(tx);
		}
		return indexHandle(s, ix);
	}
	delete(query) {
		const s = handleOf(this);
		needs(`'delete' on 'IDBObjectStore'`, 1, arguments.length, true);
		usable(s, 'IDBObjectStore', 'delete', true);
		const r = queryOf(query, 'IDBObjectStore', 'delete', true);
		return request(s.tx, this, () => {
			h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'delete', 0, 'next');
			return undefined;
		});
	}
	deleteIndex(name) {
		const s = handleOf(this);
		needs(`'deleteIndex' on 'IDBObjectStore'`, 1, arguments.length, true);
		name = String(name);
		const tx = s.tx;
		if (tx.mode !== 'versionchange') throw exception('IDBObjectStore', 'deleteIndex', 'The database is not running a version change transaction.', 'InvalidStateError');
		if (s.meta.deleted) throw exception('IDBObjectStore', 'deleteIndex', 'The object store has been deleted.', 'InvalidStateError');
		if (tx.state !== 'active') throw exception('IDBObjectStore', 'deleteIndex', 'The transaction is not active.', 'TransactionInactiveError');
		const ix = s.meta.indexes.get(name);
		if (!ix) throw exception('IDBObjectStore', 'deleteIndex', 'The specified index was not found.', 'NotFoundError');
		h.idbSchema(tx.id, JSON.stringify({ op: 'deleteIndex', store: s.meta.name, name }));
		s.meta.indexes.delete(name);
		ix.deleted = true;
	}
	get(query) {
		const s = handleOf(this);
		needs(`'get' on 'IDBObjectStore'`, 1, arguments.length, true);
		usable(s, 'IDBObjectStore', 'get', false);
		const r = queryOf(query, 'IDBObjectStore', 'get', true);
		return request(s.tx, this, () => h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'get', 1, 'next'));
	}
	getAll(query = undefined, count = undefined) {
		const s = handleOf(this);
		usable(s, 'IDBObjectStore', 'getAll', false);
		const [r, n, dir] = getAllArgs('IDBObjectStore', 'getAll', query, count, false);
		return request(s.tx, this, () => h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'getAll', n, dir));
	}
	getAllKeys(query = undefined, count = undefined) {
		const s = handleOf(this);
		usable(s, 'IDBObjectStore', 'getAllKeys', false);
		const [r, n, dir] = getAllArgs('IDBObjectStore', 'getAllKeys', query, count, false);
		return request(s.tx, this, () => h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'getAllKeys', n, dir).map(decode));
	}
	getKey(query) {
		const s = handleOf(this);
		needs(`'getKey' on 'IDBObjectStore'`, 1, arguments.length, true);
		usable(s, 'IDBObjectStore', 'getKey', false);
		const r = queryOf(query, 'IDBObjectStore', 'getKey', true);
		return request(s.tx, this, () => {
			const k = h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'getKey', 1, 'next');
			return k === undefined ? undefined : decode(k);
		});
	}
	index(name) {
		const s = handleOf(this);
		needs(`'index' on 'IDBObjectStore'`, 1, arguments.length, true);
		name = String(name);
		if (s.meta.deleted) throw exception('IDBObjectStore', 'index', 'The object store has been deleted.', 'InvalidStateError');
		if (s.tx.state === 'finished' || s.tx.state === 'committing') throw exception('IDBObjectStore', 'index', 'The transaction has finished.', 'InvalidStateError');
		const ix = s.meta.indexes.get(name);
		if (!ix) throw exception('IDBObjectStore', 'index', 'The specified index was not found.', 'NotFoundError');
		return indexHandle(s, ix);
	}
	openCursor(query = undefined, direction = undefined) {
		return openCursor(this, handleOf(this), null, 'IDBObjectStore', 'openCursor', query, direction, true);
	}
	openKeyCursor(query = undefined, direction = undefined) {
		return openCursor(this, handleOf(this), null, 'IDBObjectStore', 'openKeyCursor', query, direction, false);
	}
	put(value, key = undefined) {
		needs(`'put' on 'IDBObjectStore'`, 1, arguments.length, true);
		return put(this, 'put', value, key, arguments.length > 1, false);
	}
	getAllRecords(options = undefined) {
		const s = handleOf(this);
		usable(s, 'IDBObjectStore', 'getAllRecords', false);
		const [r, n, dir] = getAllArgs('IDBObjectStore', 'getAllRecords', options, undefined, true);
		return request(s.tx, this, () => h.idbQuery(s.tx.id, s.meta.name, null, rangeJSON(r), 'getAllRecords', n, dir).map(([k, p, v]) => new IDBRecord(made, decode(k), decode(p), v)));
	}
}

// put stores value under key, given if hasKey, as op, add if noOverwrite,
// of object store handle o does.
function put(o, op, value, key, hasKey, noOverwrite) {
	const s = handleOf(o);
	usable(s, 'IDBObjectStore', op, true);
	const meta = s.meta;
	const inline = meta.keyPath !== null;
	if (hasKey && key !== undefined && inline) throw exception('IDBObjectStore', op, 'The object store uses in-line keys and the key parameter was provided.', 'DataError');
	if ((!hasKey || key === undefined) && !inline && !meta.autoIncrement)
		throw exception('IDBObjectStore', op, 'The object store uses out-of-line keys and has no key generator and the key parameter was not provided.', 'DataError');
	let k = null;
	if (hasKey && key !== undefined) k = keyOf(key, 'IDBObjectStore', op);
	const clone = cloneFor(s.tx, value, 'IDBObjectStore', op);
	if (inline) {
		const kp = extract(clone, meta.keyPath, false);
		if (kp === null) throw exception('IDBObjectStore', op, "Evaluating the object store's key path yielded a value that is not a valid key.", 'DataError');
		if (kp !== FAILURE) k = kp;
		else if (!meta.autoIncrement) throw exception('IDBObjectStore', op, "Evaluating the object store's key path did not yield a value.", 'DataError');
		else if (!canInject(clone, meta.keyPath)) throw exception('IDBObjectStore', op, 'A generated key could not be inserted into the value.', 'DataError');
	}
	return request(s.tx, o, () => store(s.tx, meta, clone, k, noOverwrite));
}

// cloneFor is value cloned to be stored in transaction tx, which is
// inactive while it is.
function cloneFor(tx, value, iface, op) {
	tx.state = 'inactive';
	try {
		return shared.clone(value);
	} catch (e) {
		throw exception(iface, op, `${typeof value === 'function' ? String(value) : String(e?.message ?? e).replace(/ could not be cloned\.$/, '')} could not be cloned.`, 'DataCloneError');
	} finally {
		tx.state = 'active';
	}
}

// store stores clone under key k in the object store, generating a key if
// k is null, and gives the key.
function store(tx, meta, clone, k, noOverwrite) {
	if (k === null) {
		const n = h.idbNextKey(tx.id, meta.name);
		if (n < 0) throw new DOMException('Unable to generate key.', 'ConstraintError');
		if (meta.keyPath !== null) inject(clone, meta.keyPath, n);
		k = encode(n);
	}
	const why = h.idbPut(tx.id, meta.name, k, clone, JSON.stringify(indexKeys(meta, clone)), noOverwrite);
	if (why) throw new DOMException(why, 'ConstraintError');
	return decode(k);
}

// ── indexes ─────────────────────────────────────────────────────────────

const indexes = new WeakMap();
const indexOf = o => indexes.get(o) ?? illegal('IDBIndex');

function indexHandle(s, meta) {
	let x = s.indexes.get(meta);
	if (!x) {
		x = new IDBIndex(made, { store: s, meta, tx: s.tx });
		s.indexes.set(meta, x);
	}
	return x;
}

function usableIndex(x, op) {
	if (x.meta.deleted || x.store.meta.deleted) throw exception('IDBIndex', op, 'The index or its object store has been deleted.', 'InvalidStateError');
	if (x.tx.state !== 'active') throw inactive(x.tx, 'IDBIndex', op);
}

class IDBIndex {
	constructor(t, x) {
		if (t !== made) illegal('IDBIndex');
		indexes.set(this, x);
	}
	get name() { return indexOf(this).meta.name; }
	set name(v) {
		const x = indexOf(this);
		v = String(v);
		const tx = x.tx;
		if (tx.mode !== 'versionchange') throw setError('IDBIndex', 'name', 'The database is not running a version change transaction.', 'InvalidStateError');
		if (x.meta.deleted || x.store.meta.deleted) throw setError('IDBIndex', 'name', 'The index or its object store has been deleted.', 'InvalidStateError');
		if (tx.state !== 'active') throw setError('IDBIndex', 'name', 'The transaction is not active.', 'TransactionInactiveError');
		if (v === x.meta.name) return;
		const st = x.store.meta;
		if (st.indexes.has(v)) throw setError('IDBIndex', 'name', 'An index with the specified name already exists.', 'ConstraintError');
		h.idbSchema(tx.id, JSON.stringify({ op: 'renameIndex', store: st.name, name: x.meta.name, to: v }));
		st.indexes.delete(x.meta.name);
		x.meta.name = v;
		st.indexes.set(v, x.meta);
	}
	get objectStore() { return storeHandle(indexOf(this).tx, indexOf(this).store.meta); }
	get keyPath() { return pathOut(this, indexOf(this).meta.keyPath); }
	get multiEntry() { return indexOf(this).meta.multiEntry; }
	get unique() { return indexOf(this).meta.unique; }
	count(query = undefined) {
		const x = indexOf(this);
		usableIndex(x, 'count');
		const r = queryOf(query, 'IDBIndex', 'count', false);
		return request(x.tx, this, () => h.idbQuery(x.tx.id, x.store.meta.name, x.meta.name, rangeJSON(r), 'count', 0, 'next'));
	}
	get(query) {
		const x = indexOf(this);
		needs(`'get' on 'IDBIndex'`, 1, arguments.length, true);
		usableIndex(x, 'get');
		const r = queryOf(query, 'IDBIndex', 'get', true);
		return request(x.tx, this, () => h.idbQuery(x.tx.id, x.store.meta.name, x.meta.name, rangeJSON(r), 'get', 1, 'next'));
	}
	getAll(query = undefined, count = undefined) {
		const x = indexOf(this);
		usableIndex(x, 'getAll');
		const [r, n, dir] = getAllArgs('IDBIndex', 'getAll', query, count, false);
		return request(x.tx, this, () => h.idbQuery(x.tx.id, x.store.meta.name, x.meta.name, rangeJSON(r), 'getAll', n, dir));
	}
	getAllKeys(query = undefined, count = undefined) {
		const x = indexOf(this);
		usableIndex(x, 'getAllKeys');
		const [r, n, dir] = getAllArgs('IDBIndex', 'getAllKeys', query, count, false);
		return request(x.tx, this, () => h.idbQuery(x.tx.id, x.store.meta.name, x.meta.name, rangeJSON(r), 'getAllKeys', n, dir).map(decode));
	}
	getKey(query) {
		const x = indexOf(this);
		needs(`'getKey' on 'IDBIndex'`, 1, arguments.length, true);
		usableIndex(x, 'getKey');
		const r = queryOf(query, 'IDBIndex', 'getKey', true);
		return request(x.tx, this, () => {
			const k = h.idbQuery(x.tx.id, x.store.meta.name, x.meta.name, rangeJSON(r), 'getKey', 1, 'next');
			return k === undefined ? undefined : decode(k);
		});
	}
	openCursor(query = undefined, direction = undefined) {
		const x = indexOf(this);
		return openCursor(this, x.store, x, 'IDBIndex', 'openCursor', query, direction, true);
	}
	openKeyCursor(query = undefined, direction = undefined) {
		const x = indexOf(this);
		return openCursor(this, x.store, x, 'IDBIndex', 'openKeyCursor', query, direction, false);
	}
	getAllRecords(options = undefined) {
		const x = indexOf(this);
		usableIndex(x, 'getAllRecords');
		const [r, n, dir] = getAllArgs('IDBIndex', 'getAllRecords', options, undefined, true);
		return request(x.tx, this, () => h.idbQuery(x.tx.id, x.store.meta.name, x.meta.name, rangeJSON(r), 'getAllRecords', n, dir).map(([k, p, v]) => new IDBRecord(made, decode(k), decode(p), v)));
	}
}

const records = new WeakMap();
const recordOf = o => records.get(o) ?? illegal('IDBRecord');
class IDBRecord {
	constructor(t, key, primaryKey, value) {
		if (t !== made) illegal('IDBRecord');
		records.set(this, { key, primaryKey, value });
	}
	get key() { return recordOf(this).key; }
	get primaryKey() { return recordOf(this).primaryKey; }
	get value() { return recordOf(this).value; }
}

// ── cursors ─────────────────────────────────────────────────────────────

const cursors = new WeakMap();
const cursorOf = o => cursors.get(o) ?? illegal('IDBCursor');
const directions = ['next', 'nextunique', 'prev', 'prevunique'];

// openCursor opens a cursor over object store handle s, or index handle
// x of it, as source does for op.
function openCursor(source, s, x, iface, op, query, direction, values) {
	if (x) usableIndex(x, op);
	else usable(s, iface, op, false);
	const dir = direction === undefined ? 'next' : String(direction);
	if (!directions.includes(dir)) throw new TypeError(fail(iface, op) + `The provided value '${dir}' is not a valid enum value of type IDBCursorDirection.`);
	const range = queryOf(query, iface, op, false);
	const c = { source, s, x, range, dir, values, pos: '', posPrimary: '', key: undefined, primary: undefined, value: undefined, got: false, request: null };
	const cursor = values ? new IDBCursorWithValue(made, c) : new IDBCursor(made, c);
	c.object = cursor;
	c.request = request(s.tx, source, () => iterate(c, '', '', 1));
	return c.request;
}

// iterate moves cursor c, count entries on, or to the first not before key
// and primary, giving the cursor, or null past the end.
function iterate(c, key, primary, count) {
	const at = h.idbCursor(c.s.tx.id, c.s.meta.name, c.x ? c.x.meta.name : null, rangeJSON(c.range), c.dir, c.pos, c.posPrimary, key, primary, count, c.values);
	if (!at) {
		c.key = c.primary = c.value = undefined;
		c.encKey = c.encPrimary = undefined;
		return null;
	}
	c.pos = c.encKey = at[0];
	c.posPrimary = c.encPrimary = at[1];
	c.key = decode(at[0]);
	c.primary = decode(at[1]);
	if (c.values) c.value = at[2];
	c.got = true;
	return c.object;
}

function usableCursor(c, op, write) {
	const tx = c.s.tx;
	if (tx.state !== 'active') throw inactive(tx, 'IDBCursor', op);
	if (write && tx.mode === 'readonly') throw exception('IDBCursor', op, op === 'delete' ? 'The record may not be deleted inside a read-only transaction.' : 'The record may not be updated inside a read-only transaction.', 'ReadOnlyError');
	if (c.s.meta.deleted || c.x?.meta.deleted) throw exception('IDBCursor', op, "The cursor's source or effective object store has been deleted.", 'InvalidStateError');
}

// again places cursor c's request back in its transaction, to move it as
// key, primary and count have it.
function again(c, key, primary, count) {
	c.got = false;
	request(c.s.tx, c.source, () => iterate(c, key, primary, count), c.request);
}

class IDBCursor {
	constructor(t, c) {
		if (t !== made) illegal('IDBCursor');
		cursors.set(this, c);
	}
	get source() { return cursorOf(this).source; }
	get direction() { return cursorOf(this).dir; }
	get key() { return cursorOf(this).key; }
	get primaryKey() { return cursorOf(this).primary; }
	get request() { return cursorOf(this).request; }
	advance(count) {
		const c = cursorOf(this);
		needs(`'advance' on 'IDBCursor'`, 1, arguments.length, true);
		const n = Math.trunc(Number(count));
		if (!Number.isFinite(Number(count)) || n < 0 || n > 0xffffffff) throw new TypeError(fail('IDBCursor', 'advance') + "Value is outside the 'unsigned long' value range.");
		if (n === 0) throw new TypeError(fail('IDBCursor', 'advance') + 'A count argument with value 0 (zero) was supplied, must be greater than 0.');
		usableCursor(c, 'advance', false);
		if (!c.got) throw exception('IDBCursor', 'advance', 'The cursor is being iterated or has iterated past its end.', 'InvalidStateError');
		again(c, '', '', n);
	}
	continue(key = undefined) {
		const c = cursorOf(this);
		usableCursor(c, 'continue', false);
		if (!c.got) throw exception('IDBCursor', 'continue', 'The cursor is being iterated or has iterated past its end.', 'InvalidStateError');
		let k = '';
		if (key !== undefined) {
			k = keyOf(key, 'IDBCursor', 'continue');
			const back = c.dir.startsWith('prev');
			if (!back && k <= c.encKey) throw exception('IDBCursor', 'continue', "The parameter is less than or equal to this cursor's position.", 'DataError');
			if (back && k >= c.encKey) throw exception('IDBCursor', 'continue', "The parameter is greater than or equal to this cursor's position.", 'DataError');
		}
		again(c, k, '', 1);
	}
	continuePrimaryKey(key, primaryKey) {
		const c = cursorOf(this);
		needs(`'continuePrimaryKey' on 'IDBCursor'`, 2, arguments.length, true);
		usableCursor(c, 'continuePrimaryKey', false);
		if (!c.x) throw exception('IDBCursor', 'continuePrimaryKey', "The cursor's source is not an index.", 'InvalidAccessError');
		if (c.dir.endsWith('unique')) throw exception('IDBCursor', 'continuePrimaryKey', "The cursor's direction is not 'next' or 'prev'.", 'InvalidAccessError');
		if (!c.got) throw exception('IDBCursor', 'continuePrimaryKey', 'The cursor is being iterated or has iterated past its end.', 'InvalidStateError');
		const k = keyOf(key, 'IDBCursor', 'continuePrimaryKey'), p = keyOf(primaryKey, 'IDBCursor', 'continuePrimaryKey');
		const back = c.dir === 'prev';
		if (!back && (k < c.encKey || k === c.encKey && p <= c.encPrimary))
			throw exception('IDBCursor', 'continuePrimaryKey', "The parameter is less than or equal to this cursor's position.", 'DataError');
		if (back && (k > c.encKey || k === c.encKey && p >= c.encPrimary))
			throw exception('IDBCursor', 'continuePrimaryKey', "The parameter is greater than or equal to this cursor's position.", 'DataError');
		again(c, k, p, 1);
	}
	delete() {
		const c = cursorOf(this);
		usableCursor(c, 'delete', true);
		if (!c.got) throw exception('IDBCursor', 'delete', 'The cursor is being iterated or has iterated past its end.', 'InvalidStateError');
		if (!c.values) throw exception('IDBCursor', 'delete', 'The cursor is a key cursor.', 'InvalidStateError');
		const p = c.encPrimary, s = c.s;
		const range = JSON.stringify({ Lower: p, Upper: p, LowerOpen: false, UpperOpen: false });
		return request(s.tx, this, () => {
			h.idbQuery(s.tx.id, s.meta.name, null, range, 'delete', 0, 'next');
			return undefined;
		});
	}
	update(value) {
		const c = cursorOf(this);
		needs(`'update' on 'IDBCursor'`, 1, arguments.length, true);
		usableCursor(c, 'update', true);
		if (!c.got) throw exception('IDBCursor', 'update', 'The cursor is being iterated or has iterated past its end.', 'InvalidStateError');
		if (!c.values) throw exception('IDBCursor', 'update', 'The cursor is a key cursor.', 'InvalidStateError');
		const s = c.s;
		const clone = cloneFor(s.tx, value, 'IDBCursor', 'update');
		if (s.meta.keyPath !== null) {
			const kp = extract(clone, s.meta.keyPath, false);
			if (kp === FAILURE || kp === null || kp !== c.encPrimary)
				throw exception('IDBCursor', 'update', "The effective object store of this cursor uses in-line keys and evaluating the key path of the value parameter results in a different value than the cursor's effective key.", 'DataError');
		}
		const p = c.encPrimary;
		return request(s.tx, this, () => store(s.tx, s.meta, clone, p, false));
	}
}

class IDBCursorWithValue extends IDBCursor {
	constructor(t, c) {
		if (t !== made) illegal('IDBCursorWithValue');
		super(made, c);
	}
	get value() { return cursorOf(this).value; }
}

const factory = new IDBFactory(made);
return { IDBFactory, IDBDatabase, IDBTransaction, IDBObjectStore, IDBIndex, IDBCursor, IDBCursorWithValue, IDBKeyRange,
	IDBRequest, IDBOpenDBRequest, IDBVersionChangeEvent, IDBRecord, factory };
})
