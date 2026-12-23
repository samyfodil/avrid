// Headers, Response and FormData, of the Fetch Standard and XHR.
(function (h, g, api, internal) {
'use strict';

// ── Headers ─────────────────────────────────────────────────────────────

const headerName = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;
const normalize = v => String(v).replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, '');
const headerLists = new WeakMap();

function check(name, value, what) {
	if (!headerName.test(name)) throw new TypeError(`Failed to ${what} 'Headers': Invalid name`);
	if (value !== undefined && /[\0\n\r]/.test(value)) throw new TypeError(`Failed to ${what} 'Headers': Invalid value`);
}

function append(headers, name, value, what) {
	name = String(name);
	value = normalize(value);
	check(name, value, what);
	const hs = headerLists.get(headers);
	guarded(hs, 'append');
	hs.list.push([name.toLowerCase(), value]);
}

function guarded(hs, what) {
	if (hs.guard === 'immutable') throw new TypeError(`Failed to execute '${what}' on 'Headers': Headers are immutable`);
}

class Headers {
	constructor(init) {
		headerLists.set(this, { list: [], guard: 'none' });
		if (init === undefined || init === null) return;
		fill(this, init);
	}
	append(name, value) { append(this, name, value, "execute 'append' on"); }
	delete(name) {
		name = String(name);
		check(name, undefined, "execute 'delete' on");
		const hs = headerLists.get(this);
		guarded(hs, 'delete');
		const k = name.toLowerCase();
		hs.list = hs.list.filter(([n]) => n !== k);
	}
	get(name) {
		name = String(name);
		check(name, undefined, "execute 'get' on");
		const k = name.toLowerCase();
		const vs = headerLists.get(this).list.filter(([n]) => n === k).map(p => p[1]);
		return vs.length ? vs.join(', ') : null;
	}
	getSetCookie() {
		return headerLists.get(this).list.filter(([n]) => n === 'set-cookie').map(p => p[1]);
	}
	has(name) {
		name = String(name);
		check(name, undefined, "execute 'has' on");
		const k = name.toLowerCase();
		return headerLists.get(this).list.some(([n]) => n === k);
	}
	set(name, value) {
		name = String(name);
		value = normalize(value);
		check(name, value, "execute 'set' on");
		const hs = headerLists.get(this);
		guarded(hs, 'set');
		const k = name.toLowerCase();
		const i = hs.list.findIndex(([n]) => n === k);
		if (i < 0) hs.list.push([k, value]);
		else {
			hs.list[i][1] = value;
			hs.list = hs.list.filter(([n], j) => j <= i || n !== k);
		}
	}
	forEach(fn, self) {
		for (const [k, v] of sorted(this)) fn.call(self, v, k, this);
	}
	*entries() { yield* sorted(this); }
	*keys() { for (const [k] of sorted(this)) yield k; }
	*values() { for (const [, v] of sorted(this)) yield v; }
}
Headers.prototype[Symbol.iterator] = Headers.prototype.entries;
Object.defineProperty(Headers.prototype, Symbol.toStringTag, { configurable: true, value: 'Headers' });

function fill(headers, init) {
	if (typeof init !== 'object' && typeof init !== 'function')
		throw new TypeError("Failed to construct 'Headers': The provided value is not of type '(record<ByteString, ByteString> or sequence<sequence<ByteString>>)'.");
	if (typeof init[Symbol.iterator] === 'function') {
		for (const pair of init) {
			const p = [...pair];
			if (p.length !== 2) throw new TypeError("Failed to construct 'Headers': Invalid value");
			append(headers, p[0], p[1], 'construct');
		}
	} else {
		for (const k of Reflect.ownKeys(init)) {
			const d = Reflect.getOwnPropertyDescriptor(init, k);
			if (typeof k === 'string' && d?.enumerable) append(headers, k, init[k], 'construct');
		}
	}
}

function sorted(headers) {
	const list = headerLists.get(headers).list;
	const names = [...new Set(list.map(p => p[0]))].sort();
	const out = [];
	for (const n of names) {
		if (n === 'set-cookie') for (const [k, v] of list) { if (k === n) out.push([n, v]); }
		else out.push([n, list.filter(p => p[0] === n).map(p => p[1]).join(', ')]);
	}
	return out;
}

function immutable(headers) {
	headerLists.get(headers).guard = 'immutable';
	return headers;
}

// ── FormData ────────────────────────────────────────────────────────────

const forms = new WeakMap();

function entry(name, value, filename, what) {
	name = String(name);
	if (value instanceof g.Blob) {
		if (!(value instanceof g.File) || filename !== undefined)
			value = new g.File([value], filename !== undefined ? String(filename) : value instanceof g.File ? value.name : 'blob',
				{ type: value.type, lastModified: value instanceof g.File ? value.lastModified : undefined });
	} else {
		if (filename !== undefined) throw new TypeError(`Failed to execute '${what}' on 'FormData': parameter 2 is not of type 'Blob'.`);
		value = String(value);
	}
	return [name, value];
}

// entryList is the entry list of a form the host made, as it gives it:
// its files the Files of their inputs.
const entryList = list => list.map(e => [e[0], e.length === 2 ? e[1] : e.length === 1
	? new g.File([], '', { type: 'application/octet-stream' })
	: e.length === 3 ? api.filesOf(api.wrap(e[1]))[e[2]]
	: relativeTo(new g.File([e[3]], e[1], { type: e[2], lastModified: e[4] }), e[5])]);
const relativeTo = (f, path) => (path && internal.relativePath(f, path), f);

// fireFormData fires formdata at form with fire, for its listeners to
// change entry list list through a FormData of it.
function fireFormData(form, list, fire) {
	const seen = new FormData();
	forms.set(seen, list);
	fire(form, new (api.eventClass('FormDataEvent'))('formdata', { bubbles: true, formData: seen }));
}

// formdata fires formdata at a form submitting, with fire, giving back
// the entries its listeners leave as the host takes them.
internal.formdata = (form, list, fire) => {
	const l = entryList(list);
	fireFormData(form, l, fire);
	return l.map(([k, v]) => typeof v === 'string' ? [k, v] : [k, v.name, v.type, internal.blobBytes(v), v.lastModified, v.webkitRelativePath]);
};

class FormData {
	constructor(form, submitter) {
		const list = [];
		forms.set(this, list);
		if (form === undefined) return;
		if (!(form instanceof api.Element) || form.localName !== 'form')
			throw new TypeError("Failed to construct 'FormData': parameter 1 is not of type 'HTMLFormElement'.");
		if (submitter != null && !(submitter instanceof g.HTMLElement))
			throw new TypeError("Failed to construct 'FormData': parameter 2 is not of type 'HTMLElement'.");
		const f = api.ref(form);
		const got = api.host.formEntries(f, submitter == null ? 0 : api.ref(submitter));
		if (got === -1) throw new TypeError("Failed to construct 'FormData': The specified element is not a submit button.");
		if (got === -2)
			throw new api.DOMException("Failed to construct 'FormData': The specified element is not owned by this form element.", 'NotFoundError');
		if (got === null)
			throw new api.DOMException("Failed to construct 'FormData': The form is constructing entry list.", 'InvalidStateError');
		const l = entryList(got);
		try {
			fireFormData(form, l, api.fireTrusted);
		} finally {
			api.host.formEntriesDone(f);
		}
		forms.set(this, l.slice());
	}
	append(name, value, filename) { forms.get(this).push(entry(name, value, filename, 'append')); }
	delete(name) {
		name = String(name);
		const list = forms.get(this);
		for (let i = list.length - 1; i >= 0; i--) if (list[i][0] === name) list.splice(i, 1);
	}
	get(name) {
		name = String(name);
		const e = forms.get(this).find(([k]) => k === name);
		return e ? e[1] : null;
	}
	getAll(name) {
		name = String(name);
		return forms.get(this).filter(([k]) => k === name).map(e => e[1]);
	}
	has(name) {
		name = String(name);
		return forms.get(this).some(([k]) => k === name);
	}
	set(name, value, filename) {
		const e = entry(name, value, filename, 'set');
		const list = forms.get(this);
		const i = list.findIndex(([k]) => k === e[0]);
		if (i < 0) list.push(e);
		else {
			list[i] = e;
			for (let j = list.length - 1; j > i; j--) if (list[j][0] === e[0]) list.splice(j, 1);
		}
	}
	forEach(fn, self) {
		const list = forms.get(this);
		for (let i = 0; i < list.length; i++) fn.call(self, list[i][1], list[i][0], this);
	}
	*entries() {
		const list = forms.get(this);
		for (let i = 0; i < list.length; i++) yield [list[i][0], list[i][1]];
	}
	*keys() { for (const [k] of this.entries()) yield k; }
	*values() { for (const [, v] of this.entries()) yield v; }
}
FormData.prototype[Symbol.iterator] = FormData.prototype.entries;
Object.defineProperty(FormData.prototype, Symbol.toStringTag, { configurable: true, value: 'FormData' });

const enc = s => new Uint8Array(h.encode(s));

function concat(parts) {
	const n = parts.reduce((a, p) => a + p.length, 0);
	const out = new Uint8Array(n);
	let at = 0;
	for (const p of parts) {
		out.set(p, at);
		at += p.length;
	}
	return out;
}

function multipart(fd) {
	const boundary = '----WebKitFormBoundary' + Array.from(crypto.getRandomValues(new Uint8Array(16)),
		b => 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789AB'[b & 63]).join('');
	const esc = s => s.replace(/\r\n|\r|\n/g, '\r\n').replace(/\n/g, '%0A').replace(/\r/g, '%0D').replace(/"/g, '%22');
	const parts = [];
	for (const [k, v] of forms.get(fd)) {
		let head = `--${boundary}\r\nContent-Disposition: form-data; name="${esc(k)}"`;
		if (typeof v === 'string') {
			parts.push(enc(`${head}\r\n\r\n${v.replace(/\r\n|\r|\n/g, '\r\n')}\r\n`));
		} else {
			head += `; filename="${esc(v.webkitRelativePath || v.name)}"\r\nContent-Type: ${v.type || 'application/octet-stream'}\r\n\r\n`;
			parts.push(enc(head), internal.blobBytes(v), enc('\r\n'));
		}
	}
	parts.push(enc(`--${boundary}--\r\n`));
	return { bytes: concat(parts), type: `multipart/form-data; boundary=${boundary}` };
}

function parseMultipart(bytes, type) {
	const m = /boundary=(?:"([^"]+)"|([^;\s]+))/i.exec(type);
	if (!m) throw new TypeError('Failed to fetch');
	const boundary = enc('--' + (m[1] ?? m[2]));
	const fd = new FormData();
	const find = (from, needle) => {
		outer: for (let i = from; i <= bytes.length - needle.length; i++) {
			for (let j = 0; j < needle.length; j++) if (bytes[i + j] !== needle[j]) continue outer;
			return i;
		}
		return -1;
	};
	const dec = new g.TextDecoder();
	let at = find(0, boundary);
	if (at < 0) throw new TypeError('Failed to fetch');
	for (;;) {
		at += boundary.length;
		if (bytes[at] === 45 && bytes[at + 1] === 45) break;
		at += 2;
		const headEnd = find(at, enc('\r\n\r\n'));
		if (headEnd < 0) throw new TypeError('Failed to fetch');
		const head = dec.decode(bytes.subarray(at, headEnd));
		const next = find(headEnd + 4, boundary);
		if (next < 0) throw new TypeError('Failed to fetch');
		const body = bytes.subarray(headEnd + 4, next - 2);
		const name = /name="([^"]*)"/i.exec(head)?.[1];
		const filename = /filename="([^"]*)"/i.exec(head)?.[1];
		const ctype = /content-type:\s*([^\r\n]*)/i.exec(head)?.[1] ?? '';
		if (name !== undefined) {
			if (filename !== undefined) fd.append(name, new g.File([body], filename, { type: ctype }));
			else fd.append(name, dec.decode(body));
		}
		at = next;
	}
	return fd;
}

// ── Bodies ──────────────────────────────────────────────────────────────

// extract is a body's bytes, or stream, and the type it implies.
function extract(body) {
	if (body instanceof g.ReadableStream) return { stream: body, type: null };
	if (typeof body === 'string') return { bytes: enc(body), type: 'text/plain;charset=UTF-8' };
	if (body instanceof g.URLSearchParams) return { bytes: enc(String(body)), type: 'application/x-www-form-urlencoded;charset=UTF-8' };
	if (body instanceof g.Blob) return { bytes: internal.blobBytes(body), type: body.type || null };
	if (body instanceof ArrayBuffer) return { bytes: new Uint8Array(body.slice(0)), type: null };
	if (ArrayBuffer.isView(body)) return { bytes: new Uint8Array(body.buffer.slice(body.byteOffset, body.byteOffset + body.byteLength)), type: null };
	if (body instanceof FormData) return multipart(body);
	return { bytes: enc(String(body)), type: 'text/plain;charset=UTF-8' };
}

const bodies = new WeakMap();

function bytesStream(bytes) {
	return new g.ReadableStream({
		type: 'bytes',
		start(c) {
			if (bytes.length) c.enqueue(bytes.slice());
			c.close();
		},
	});
}

async function consume(o, what) {
	const b = bodies.get(o);
	const fail = why => new TypeError(`Failed to execute '${what}' on '${o.constructor.name}': body stream ${why}`);
	if (b.used || (b.stream && internal.disturbed(b.stream))) throw fail('already read');
	if (b.stream?.locked) throw fail('is locked');
	if (!b.stream && !b.bytes) return new Uint8Array(0);
	b.used = true;
	if (b.stream) return internal.readAll(b.stream);
	return b.bytes ?? new Uint8Array(0);
}

const mimeOf = o => bodies.get(o).headers.get('content-type') ?? '';

class Body {
	get body() {
		const b = bodies.get(this);
		if (!b.stream && b.bytes) b.stream = bytesStream(b.bytes);
		return b.stream ?? null;
	}
	get bodyUsed() {
		const b = bodies.get(this);
		return b.used || (!!b.stream && internal.disturbed(b.stream));
	}
	async arrayBuffer() { return (await consume(this, 'arrayBuffer')).slice().buffer; }
	async bytes() { return (await consume(this, 'bytes')).slice(); }
	async text() { return new g.TextDecoder().decode(await consume(this, 'text')); }
	async json() { return JSON.parse(await this.text()); }
	async blob() {
		const bytes = await consume(this, 'blob');
		return internal.blob(bytes.slice(), mimeOf(this));
	}
	async formData() {
		const bytes = await consume(this, 'formData');
		const type = mimeOf(this);
		if (/^multipart\/form-data/i.test(type)) return parseMultipart(bytes, type);
		if (/^application\/x-www-form-urlencoded/i.test(type)) {
			const fd = new FormData();
			for (const [k, v] of new g.URLSearchParams(new g.TextDecoder().decode(bytes))) fd.append(k, v);
			return fd;
		}
		throw new TypeError("Failed to execute 'formData' on 'Response': invalid MIME type");
	}
}

// ── Response ────────────────────────────────────────────────────────────

const statusTexts = {
	100: 'Continue', 101: 'Switching Protocols', 200: 'OK', 201: 'Created', 202: 'Accepted', 203: 'Non-Authoritative Information',
	204: 'No Content', 205: 'Reset Content', 206: 'Partial Content', 300: 'Multiple Choices', 301: 'Moved Permanently',
	302: 'Found', 303: 'See Other', 304: 'Not Modified', 307: 'Temporary Redirect', 308: 'Permanent Redirect',
	400: 'Bad Request', 401: 'Unauthorized', 403: 'Forbidden', 404: 'Not Found', 405: 'Method Not Allowed',
	406: 'Not Acceptable', 408: 'Request Timeout', 409: 'Conflict', 410: 'Gone', 413: 'Payload Too Large',
	415: 'Unsupported Media Type', 429: 'Too Many Requests', 500: 'Internal Server Error', 501: 'Not Implemented',
	502: 'Bad Gateway', 503: 'Service Unavailable', 504: 'Gateway Timeout',
};
internal.statusText = s => statusTexts[s] ?? '';

class Response {
	constructor(body = null, init = {}) {
		const status = init?.status === undefined ? 200 : Number(init.status) | 0;
		if (status < 200 || status > 599)
			throw new RangeError(`Failed to construct 'Response': The status provided (${status}) is outside the range [200, 599].`);
		const statusText = init?.statusText === undefined ? '' : String(init.statusText);
		if (/[^\t\x20-\x7e\x80-\xff]/.test(statusText)) throw new TypeError("Failed to construct 'Response': Invalid statusText");
		const headers = new Headers(init?.headers);
		const b = { headers, status, statusText, type: 'default', url: '', urls: [], used: false, bytes: null, stream: null };
		if (body !== null && body !== undefined) {
			if ([101, 103, 204, 205, 304].includes(status))
				throw new TypeError("Failed to construct 'Response': Response with null body status cannot have body");
			const x = extract(body);
			b.bytes = x.bytes ?? null;
			b.stream = x.stream ?? null;
			if (x.type && !headers.has('content-type')) headers.append('content-type', x.type);
		}
		bodies.set(this, b);
	}
	get type() { return bodies.get(this).type; }
	get url() { return bodies.get(this).url; }
	get redirected() { return bodies.get(this).urls.length > 1; }
	get status() { return bodies.get(this).status; }
	get ok() { const s = bodies.get(this).status; return s >= 200 && s < 300; }
	get statusText() { return bodies.get(this).statusText; }
	get headers() { return bodies.get(this).headers; }
	clone() {
		const b = bodies.get(this);
		if (this.bodyUsed || b.stream?.locked) throw new TypeError("Failed to execute 'clone' on 'Response': Response body is already used");
		const out = Object.create(Response.prototype);
		const c = { ...b, headers: new Headers(b.headers) };
		if (b.stream) [b.stream, c.stream] = b.stream.tee();
		if (headerLists.get(b.headers).guard === 'immutable') immutable(c.headers);
		bodies.set(out, c);
		return out;
	}
	static error() {
		const r = new Response(null, { status: 200 });
		const b = bodies.get(r);
		b.status = 0;
		b.type = 'error';
		immutable(b.headers);
		return r;
	}
	static redirect(url, status = 302) {
		const u = new g.URL(String(url), h.base());
		if (![301, 302, 303, 307, 308].includes(status)) throw new RangeError("Failed to execute 'redirect' on 'Response': Invalid status code");
		const r = new Response(null, { status, headers: { location: u.href } });
		immutable(bodies.get(r).headers);
		return r;
	}
	static json(data, init = {}) {
		const s = JSON.stringify(data);
		if (s === undefined) throw new TypeError("Failed to execute 'json' on 'Response': The data is not JSON serializable");
		const r = new Response(s, init);
		bodies.get(r).headers.set('content-type', 'application/json');
		return r;
	}
}
// Response has the members of the Body mixin, its operations among its
// own in the order Chrome lists them.
{
	const p = Response.prototype, clone = Object.getOwnPropertyDescriptor(p, 'clone');
	const d = Object.getOwnPropertyDescriptors(Body.prototype);
	delete p.clone;
	for (const k of ['body', 'bodyUsed', 'arrayBuffer', 'blob']) Object.defineProperty(p, k, d[k]);
	Object.defineProperty(p, 'clone', clone);
	for (const k of ['formData', 'json', 'text', 'bytes']) Object.defineProperty(p, k, d[k]);
}

// response makes the Response fetch resolves with, from what the host
// answered.
internal.response = (res, body, url, urls) => {
	const r = new Response(null);
	const b = bodies.get(r);
	b.status = res.status;
	b.statusText = res.statusText;
	for (const [k, v] of res.headers) headerLists.get(b.headers).list.push([String(k).toLowerCase(), String(v)]);
	immutable(b.headers);
	b.bytes = body ? new Uint8Array(body) : null;
	b.type = res.type ?? 'basic';
	b.url = url;
	b.urls = urls;
	return r;
};
// cacheRecord is what the Cache API keeps of response r, with its body,
// read to the end as it is taken, none if it has none; cachedResponse is
// the Response of record e and body bytes.
internal.cacheRecord = r => {
	const b = bodies.get(r);
	const rec = { status: b.status, statusText: b.statusText, type: b.type, headers: headerLists.get(b.headers).list.map(([k, v]) => [k, v]),
		urls: b.urls, null: !b.stream && !b.bytes };
	return { rec, body: rec.null ? Promise.resolve(null) : consume(r, 'put') };
};
internal.cachedResponse = (e, bytes) => {
	const r = new Response(null);
	const b = bodies.get(r);
	b.status = e.status;
	b.statusText = e.statusText;
	b.type = e.type;
	for (const [k, v] of e.headers) headerLists.get(b.headers).list.push([k, v]);
	b.bytes = e.null ? null : new Uint8Array(bytes);
	b.urls = e.urls ?? [];
	b.url = b.urls.at(-1) ?? '';
	return r;
};
internal.extract = extract;
internal.Body = Body;
internal.bodies = bodies;

return { Headers, Response, FormData };
})
