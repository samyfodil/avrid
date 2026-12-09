// Web Locks: navigator.locks, the LockManager of the origin, whose locks
// the host keeps (js/locks.go) for the origin's pages, frames and
// workers, and the Lock each request is granted, as Chrome has them.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs, illegal, setTimer } = api;
const made = Symbol();
const failed = op => `Failed to execute '${op}' on 'LockManager': `;
const denied = op => new DOMException(failed(op) + 'Access to the Locks API is denied in this context.', 'SecurityError');

const locks = new WeakMap();
const lockOf = o => locks.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
class Lock {
	constructor(key, name, mode) {
		if (key !== made) illegal('Lock');
		locks.set(this, { name, mode });
	}
	get name() { return lockOf(this).name; }
	get mode() { return lockOf(this).mode; }
}

// requests are the requests the scripts made that wait or hold their
// locks, by id.
const requests = new Map();
let next = 0;
const allowed = h.lockListen((id, what) => {
	const q = requests.get(id);
	if (!q) return;
	if (what === 'stolen') {
		requests.delete(id);
		q.stolen = true;
		q.reject(new DOMException("Lock broken by another request with the 'steal' option.", 'AbortError'));
	} else run(q, new Lock(made, q.name, q.mode));
}, g.crypto.randomUUID());
// run calls q's callback with lock, null if it was not available, and
// settles q's promise as what that returns settles, letting go of the
// lock then.
function run(q, lock) {
	let p;
	try {
		p = Promise.resolve(q.callback.call(undefined, lock));
	} catch (e) {
		p = Promise.reject(e);
	}
	const done = () => {
		if (lock && !q.stolen) {
			requests.delete(q.id);
			h.lockRelease(q.id);
		}
	};
	p.then(v => (done(), q.resolve(v)), e => (done(), q.reject(e)));
}

const options = (o, bad) => {
	if (o != null && typeof o !== 'object' && typeof o !== 'function') bad("The provided value is not of type 'LockOptions'.");
	const read = (k, msg) => bad(`Failed to read the '${k}' property from 'LockOptions': ${msg}`);
	const ifAvailable = !!o?.ifAvailable;
	let mode = o?.mode;
	if (mode === undefined) mode = 'exclusive';
	else if (`${mode}` !== 'exclusive' && `${mode}` !== 'shared') read('mode', `The provided value '${mode}' is not a valid enum value of type LockMode.`);
	const signal = o?.signal;
	if (signal !== undefined && !(signal instanceof g.AbortSignal)) read('signal', "Failed to convert value to 'AbortSignal'.");
	return { ifAvailable, mode: `${mode}`, signal, steal: !!o?.steal };
};

const managers = new WeakSet();
class LockManager {
	constructor(key) {
		if (key !== made) illegal('LockManager');
		managers.add(this);
	}
	async query() {
		if (!managers.has(this)) throw new TypeError(failed('query') + 'Illegal invocation');
		if (!allowed) throw denied('query');
		return JSON.parse(h.lockQuery());
	}
	request(name, callback) {
		const bad = msg => { throw new TypeError(failed('request') + msg); };
		const unsupported = msg => { throw new DOMException(failed('request') + msg, 'NotSupportedError'); };
		try {
			if (!managers.has(this)) bad('Illegal invocation');
			needs("'request' on 'LockManager'", 2, arguments.length, true);
			name = `${name}`;
			let o;
			if (arguments.length > 2) {
				o = options(callback, bad);
				callback = arguments[2];
				if (typeof callback !== 'function') bad("parameter 3 is not of type 'Function'.");
			} else {
				if (typeof callback !== 'function') bad("parameter 2 is not of type 'Function'.");
				o = options(undefined, bad);
			}
			if (!allowed) throw denied('request');
			if (name.startsWith('-')) unsupported("Names cannot start with '-'.");
			if (o.steal && o.ifAvailable) unsupported("The 'steal' and 'ifAvailable' options cannot be used together.");
			if (o.steal && o.mode !== 'exclusive') unsupported("The 'steal' option may only be used with 'exclusive' locks.");
			if (o.signal && o.steal) unsupported("The 'signal' and 'steal' options cannot be used together.");
			if (o.signal && o.ifAvailable) unsupported("The 'signal' and 'ifAvailable' options cannot be used together.");
			if (o.signal?.aborted) return Promise.reject(o.signal.reason);
			const q = { id: ++next, name, mode: o.mode, callback, stolen: false };
			const p = new Promise((resolve, reject) => Object.assign(q, { resolve, reject }));
			requests.set(q.id, q);
			if (h.lockRequest(q.id, name, o.mode === 'shared', o.ifAvailable, o.steal) === 'unavailable') {
				requests.delete(q.id);
				setTimer(() => run(q, null), 0, [], false);
			}
			o.signal?.addEventListener('abort', () => {
				if (h.lockAbort(q.id)) {
					requests.delete(q.id);
					q.reject(o.signal.reason);
				}
			}, { once: true });
			return p;
		} catch (e) {
			return Promise.reject(e);
		}
	}
}

return { LockManager, Lock, locks: new LockManager(made) };
})
