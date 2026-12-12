// WebSocket, as Chrome has it: a connection the host (js/websocket.go)
// opens through the browser and reads and writes on goroutines of its
// own, which tells it what happens to the connection, a task at a time.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs } = api;
const CONNECTING = 0, OPEN = 1, CLOSING = 2, CLOSED = 3;
const failed = op => op === 'construct' ? "Failed to construct 'WebSocket': " : `Failed to execute '${op}' on 'WebSocket': `;
const usv = v => String(v).replace(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/g, '�');
// utf8 is the length of USV string s in UTF-8.
const utf8 = s => {
	let n = 0;
	for (let i = 0; i < s.length; i++) {
		const c = s.charCodeAt(i);
		if (c < 0x80) n += 1;
		else if (c < 0x800) n += 2;
		else if (c >= 0xD800 && c <= 0xDBFF) { n += 4; i++; }
		else n += 3;
	}
	return n;
};
// clamp is v as a [Clamp] unsigned short.
const clamp = v => {
	let x = Number(v);
	if (Number.isNaN(x)) return 0;
	x = Math.min(Math.max(x, 0), 65535);
	const f = Math.floor(x), d = x - f;
	return d > 0.5 || d === 0.5 && f % 2 === 1 ? f + 1 : f;
};
const separators = '()<>@,;:\\"/[]?={} \t';
const validProtocol = p => p.length > 0 && [...p].every(c => c > ' ' && c < '\x7f' && !separators.includes(c));
// escaped is protocol p as Chrome shows it in its errors.
const escaped = p => p.replace(/[^\x20-\x7e]|\\/g, c => c === '\\' ? '\\\\' : '\\u' + c.charCodeAt(0).toString(16).toUpperCase().padStart(4, '0'));
const bufferLength = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
const isBuffer = v => {
	try {
		bufferLength.call(v);
		return true;
	} catch {
		return false;
	}
};
// trustworthy reports whether URL u is potentially trustworthy, which a
// page over HTTPS may open a socket to without TLS.
const trustworthy = u => {
	const host = u.hostname;
	return host === 'localhost' || host.endsWith('.localhost') || /^127\.\d+\.\d+\.\d+$/.test(host) || host === '[::1]';
};

const sockets = new WeakMap();
const socket = (ws, op) => {
	const s = sockets.get(ws);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};

class WebSocket extends g.EventTarget {
	constructor(url, protocols = undefined) {
		needs('WebSocket', 1, arguments.length);
		const href = usv(url);
		let list = [];
		if (protocols !== undefined) {
			if (protocols !== null && (typeof protocols === 'object' || typeof protocols === 'function') && protocols[Symbol.iterator] !== undefined)
				list = [...protocols].map(p => String(p));
			else list = [String(protocols)];
		}
		let u;
		try {
			u = new g.URL(href, h.base());
		} catch {
			throw new DOMException(failed('construct') + `The URL '${href}' is invalid.`, 'SyntaxError');
		}
		if (u.protocol === 'http:') u.protocol = 'ws:';
		else if (u.protocol === 'https:') u.protocol = 'wss:';
		if (u.protocol !== 'ws:' && u.protocol !== 'wss:')
			throw new DOMException(failed('construct') + `The URL's scheme must be either 'http', 'https', 'ws', or 'wss'. '${u.protocol.slice(0, -1)}' is not allowed.`, 'SyntaxError');
		const at = u.href.indexOf('#');
		if (at >= 0)
			throw new DOMException(failed('construct') + `The URL contains a fragment identifier ('${u.href.slice(at + 1)}'). Fragment identifiers are not allowed in WebSocket URLs.`, 'SyntaxError');
		for (const p of list)
			if (!validProtocol(p)) throw new DOMException(failed('construct') + `The subprotocol '${escaped(p)}' is invalid.`, 'SyntaxError');
		const seen = new Set();
		for (const p of list) {
			if (seen.has(p)) throw new DOMException(failed('construct') + `The subprotocol '${escaped(p)}' is duplicated.`, 'SyntaxError');
			seen.add(p);
		}
		if (u.protocol === 'ws:' && g.location.protocol === 'https:' && !trustworthy(u))
			throw new DOMException(failed('construct') + 'An insecure WebSocket connection may not be initiated from a page loaded over HTTPS.', 'SecurityError');
		super();
		const s = { url: u.href, origin: u.protocol + '//' + u.host, state: CONNECTING, buffered: 0, after: 0, binaryType: 'blob',
			protocol: '', extensions: '', aborted: false };
		sockets.set(this, s);
		s.id = h.wsOpen(u.href, list, (kind, sent, a, b, c, d) => happened(this, s, kind, sent, a, b, c, d));
	}
	get url() { return socket(this).url; }
	get readyState() { return socket(this).state; }
	get bufferedAmount() {
		const s = socket(this);
		return s.routed ? 0 : s.buffered + s.after;
	}
	get extensions() { return socket(this).extensions; }
	get protocol() { return socket(this).protocol; }
	get binaryType() { return socket(this).binaryType; }
	set binaryType(v) {
		const s = socket(this);
		v = String(v);
		if (v === 'blob' || v === 'arraybuffer') s.binaryType = v;
	}
	close(code = undefined, reason = undefined) {
		const s = socket(this);
		let n = arguments.length;
		while (n > 0 && arguments[n - 1] === undefined) n--;
		let c = 1005, r = '';
		if (n >= 1) {
			c = clamp(code);
			if (n >= 2) r = usv(reason);
			if (c !== 1000 && (c < 3000 || c > 4999))
				throw new DOMException(failed('close') + `The close code must be either 1000, or between 3000 and 4999. ${c} is neither.`, 'InvalidAccessError');
			if (utf8(r) > 123) throw new DOMException(failed('close') + 'The close reason must not be greater than 123 UTF-8 bytes.', 'SyntaxError');
		}
		if (s.state === CLOSING || s.state === CLOSED) return;
		if (s.state === CONNECTING) {
			s.state = CLOSING;
			s.aborted = true;
			h.wsAbort(s.id, c, r);
			return;
		}
		s.state = CLOSING;
		h.wsClose(s.id, c, r);
	}
	send(data) {
		const s = socket(this);
		needs("'send' on 'WebSocket'", 1, arguments.length, true);
		let out, n;
		const blob = data !== null && typeof data === 'object' ? shared.blobBytes?.(data) : undefined;
		if (blob) out = blob.slice().buffer;
		else if (isBuffer(data)) out = data.slice(0);
		else if (ArrayBuffer.isView(data)) out = new Uint8Array(data.buffer, data.byteOffset, data.byteLength).slice().buffer;
		else out = usv(data);
		n = typeof out === 'string' ? utf8(out) : out.byteLength;
		if (s.state === CONNECTING) throw new DOMException(failed('send') + 'Still in CONNECTING state.', 'InvalidStateError');
		if (s.state === CLOSING || s.state === CLOSED) {
			if (s.routed) throw new DOMException('WebSocket is already in CLOSING or CLOSED state.');
			s.after += n;
			return;
		}
		s.buffered += n;
		h.wsSend(s.id, out);
	}
}
for (const [i, k] of ['CONNECTING', 'OPEN', 'CLOSING', 'CLOSED'].entries()) {
	Object.defineProperty(WebSocket, k, { value: i, enumerable: true, configurable: true });
	Object.defineProperty(WebSocket.prototype, k, { value: i, enumerable: true, configurable: true });
}
api.eventHandlers(WebSocket.prototype, ['open', 'error', 'close', 'message']);
// The prototype's members in Chrome's order.
for (const k of ['url', 'readyState', 'bufferedAmount', 'onopen', 'onerror', 'onclose', 'extensions', 'protocol', 'onmessage',
	'binaryType', 'CONNECTING', 'OPEN', 'CLOSING', 'CLOSED', 'close', 'send']) {
	const p = WebSocket.prototype, d = Object.getOwnPropertyDescriptor(p, k);
	delete p[k];
	Object.defineProperty(p, k, d);
}

// happened fires the events of what happened to ws, of state s, as the
// host tells it, sent the bytes of its messages that went meanwhile.
function happened(ws, s, kind, sent, a, b, c, d) {
	s.buffered -= sent;
	switch (kind) {
	case 'open':
		if (s.state !== CONNECTING) return;
		s.state = OPEN;
		s.protocol = a;
		s.extensions = b;
		s.routed = c;
		api.fireNative(ws, new g.Event('open'));
		return;
	case 'message':
		if (s.state !== OPEN) return;
		api.fireNative(ws, new g.MessageEvent('message', {
			data: typeof a === 'string' || s.binaryType === 'arraybuffer' ? a : new g.Blob([a]), origin: s.origin }));
		return;
	case 'closing':
		if (s.state === OPEN) s.state = CLOSING;
		return;
	case 'error':
		api.fireNative(ws, new g.Event('error'));
		return;
	case 'closed':
		// A route stands in for the socket and closes it as it says.
		if (d) api.fireNative(ws, new g.Event('error'));
		s.state = CLOSED;
		api.fireNative(ws, new g.CloseEvent('close', { wasClean: c, code: a, reason: b }));
		return;
	case 'close': {
		let code = a, reason = b, error = d;
		if (s.aborted) {
			code = 1006;
			reason = '';
			error = true;
		}
		const clean = c && !error && s.state === CLOSING && s.buffered === 0 && code !== 1006;
		s.state = CLOSED;
		if (error) api.fireNative(ws, new g.Event('error'));
		api.fireNative(ws, new g.CloseEvent('close', { wasClean: clean, code, reason }));
	}
	}
}

return { WebSocket };
})
