// EventSource, as Chrome has it: an event stream the host
// (js/eventsource.go) reads as it comes, interpreted line by line as the
// HTML standard has it, asked for again as it ends.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs } = api;
const CONNECTING = 0, OPEN = 1, CLOSED = 2;
const failed = "Failed to construct 'EventSource': ";
const usv = v => String(v).replace(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/g, '�');
// reconnectDelay is how long Chrome waits to ask for a stream again
// that ended, unless the stream says otherwise.
const reconnectDelay = 3000;

const sources = new WeakMap();
const source = es => {
	const s = sources.get(es);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};

class EventSource extends g.EventTarget {
	constructor(url, init = undefined) {
		needs('EventSource', 1, arguments.length);
		const href = usv(url);
		if (init !== undefined && init !== null && typeof init !== 'object' && typeof init !== 'function')
			throw new TypeError(failed + "The provided value is not of type 'EventSourceInit'.");
		const withCredentials = !!init?.withCredentials;
		let u;
		try {
			u = new g.URL(href, h.base());
		} catch {
			throw new DOMException(failed + `Cannot open an EventSource to '${href}'. The URL is invalid.`, 'SyntaxError');
		}
		super();
		const s = { url: u.href, withCredentials, state: CONNECTING, retry: reconnectDelay, last: '', conn: 0 };
		sources.set(this, s);
		connect(this, s);
	}
	get url() { return source(this).url; }
	get withCredentials() { return source(this).withCredentials; }
	get readyState() { return source(this).state; }
	close() {
		const s = source(this);
		if (s.state === CLOSED) return;
		s.state = CLOSED;
		if (s.conn) h.esAbort(s.conn);
	}
}
for (const [i, k] of ['CONNECTING', 'OPEN', 'CLOSED'].entries()) {
	Object.defineProperty(EventSource, k, { value: i, enumerable: true, configurable: true });
	Object.defineProperty(EventSource.prototype, k, { value: i, enumerable: true, configurable: true });
}
api.eventHandlers(EventSource.prototype, ['open', 'message', 'error']);
for (const k of ['url', 'withCredentials', 'readyState', 'onopen', 'onmessage', 'onerror', 'CONNECTING', 'OPEN', 'CLOSED', 'close']) {
	const p = EventSource.prototype, d = Object.getOwnPropertyDescriptor(p, k);
	delete p[k];
	Object.defineProperty(p, k, d);
}

const fire = (es, e) => api.fireNative(es, e);

// connect asks for es's stream, of state s, or fails it for a URL whose
// scheme cannot have one.
function connect(es, s) {
	if (!/^(https?|data|blob):/i.test(s.url)) {
		api.setTimer(() => failConnection(es, s), 0, [], false);
		return;
	}
	const conn = s.conn = h.esOpen(s.url, s.withCredentials ? 'include' : 'same-origin', s.last, (kind, a, b, c) => {
		if (s.conn === conn) came(es, s, kind, a, b, c);
	});
}

function failConnection(es, s) {
	if (s.state === CLOSED) return;
	s.state = CLOSED;
	if (s.conn) h.esAbort(s.conn);
	fire(es, new g.Event('error'));
}

// reconnect asks for es's stream again once its reconnection time has
// passed, after an error event.
function reconnect(es, s) {
	if (s.state === CLOSED) return;
	s.state = CONNECTING;
	s.conn = 0;
	fire(es, new g.Event('error'));
	api.setTimer(() => {
		if (s.state === CONNECTING) connect(es, s);
	}, s.retry, [], false);
}

// came takes what came of es's stream: its response, its status, type
// and URL, a chunk of its body, its end, or its failing for good.
function came(es, s, kind, a, b, c) {
	switch (kind) {
	case 'response': {
		if (s.state === CLOSED) return;
		const [essence, charset] = mime(b);
		if (a !== 200 || essence !== 'text/event-stream' || charset !== undefined && charset.toLowerCase() !== 'utf-8') {
			failConnection(es, s);
			return;
		}
		s.origin = new g.URL(c).origin;
		s.decoder = new g.TextDecoder();
		Object.assign(s, { pending: '', cr: false, data: '', type: '', id: s.last });
		s.state = OPEN;
		fire(es, new g.Event('open'));
		return;
	}
	case 'chunk':
		if (s.state === OPEN) feed(es, s, s.decoder.decode(a, { stream: true }));
		return;
	case 'end':
		reconnect(es, s);
		return;
	case 'fail':
		failConnection(es, s);
	}
}

// mime is the essence of MIME type t, lower case, and its charset, if
// it names one.
function mime(t) {
	const [essence, ...params] = String(t ?? '').split(';');
	let charset;
	for (const p of params) {
		const i = p.indexOf('=');
		if (i < 0 || p.slice(0, i).trim().toLowerCase() !== 'charset') continue;
		charset = p.slice(i + 1).trim().replace(/^"(.*)"$/, '$1');
		break;
	}
	return [essence.trim().toLowerCase(), charset];
}

// feed interprets text, which came next in es's stream, line by line.
function feed(es, s, text) {
	if (s.cr && text[0] === '\n') text = text.slice(1);
	s.cr = false;
	let start = 0;
	for (let i = 0; i < text.length && s.state === OPEN; i++) {
		const c = text[i];
		if (c !== '\n' && c !== '\r') continue;
		const l = s.pending + text.slice(start, i);
		s.pending = '';
		if (c === '\r') {
			if (i + 1 === text.length) s.cr = true;
			else if (text[i + 1] === '\n') i++;
		}
		start = i + 1;
		line(es, s, l);
	}
	s.pending += text.slice(start);
}

function line(es, s, l) {
	if (l === '') {
		dispatch(es, s);
		return;
	}
	if (l[0] === ':') return;
	let field = l, value = '';
	const i = l.indexOf(':');
	if (i >= 0) {
		field = l.slice(0, i);
		value = l.slice(i + 1);
		if (value[0] === ' ') value = value.slice(1);
	}
	switch (field) {
	case 'event':
		s.type = value;
		break;
	case 'data':
		s.data += value + '\n';
		break;
	case 'id':
		if (!value.includes('\0')) s.id = value;
		break;
	case 'retry':
		if (/^[0-9]+$/.test(value)) s.retry = parseInt(value, 10);
	}
}

function dispatch(es, s) {
	s.last = s.id;
	const data = s.data, type = s.type || 'message';
	s.data = s.type = '';
	if (data === '') return;
	fire(es, new g.MessageEvent(type, { data: data.slice(0, -1), origin: s.origin, lastEventId: s.last }));
}

return { EventSource };
})
