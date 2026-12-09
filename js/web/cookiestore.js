// The Cookie Store API: cookieStore, the CookieStore of a window, which
// reads and writes the cookies of its document in the browser's jar
// through the host (js/cookies.go), and fires a CookieChangeEvent for
// each change to the cookies the document sees, whoever made it, as
// Chrome has them.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs, illegal } = api;
const made = Symbol();
const failed = op => `Failed to execute '${op}' on 'CookieStore': `;
const sandboxed = h.sandboxed();
const usv = v => String(v).replace(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/g, '�');

// dictionary reads init, the dictionary dict of operation op, by
// members, each [name, convert, fallback, required], in the order of
// their names; it leaves out a member with no value and no fallback.
function dictionary(op, dict, init, members) {
	if (init != null && typeof init !== 'object' && typeof init !== 'function')
		throw new TypeError(failed(op) + `The provided value is not of type '${dict}'.`);
	const o = {};
	for (const [k, convert, fallback, required] of members) {
		const v = init?.[k];
		const bad = msg => { throw new TypeError(failed(op) + `Failed to read the '${k}' property from '${dict}': ${msg}`); };
		if (v !== undefined) o[k] = convert(v, bad);
		else if (required) bad('Required member is undefined.');
		else if (fallback !== undefined) o[k] = fallback;
	}
	return o;
}
const usvOrNull = v => v === null ? null : usv(v);
const bool = v => !!v;
const timeOrNull = (v, bad) => {
	if (v === null) return null;
	const n = Number(v);
	if (!Number.isFinite(n)) bad('The provided double value is non-finite.');
	return n;
};
const sameSite = (v, bad) => {
	const s = String(v);
	if (!['strict', 'lax', 'none'].includes(s)) bad(`The provided value '${s}' is not a valid enum value of type CookieSameSite.`);
	return s;
};
const initMembers = [['domain', usvOrNull, null], ['expires', timeOrNull, null], ['name', usv, undefined, true],
	['partitioned', bool, false], ['path', usv, '/'], ['sameSite', sameSite, 'strict'], ['value', usv, undefined, true]];
const deleteMembers = [['domain', usvOrNull, null], ['name', usv, undefined, true], ['partitioned', bool, false], ['path', usv, '/']];
const getMembers = [['name', usv], ['url', usv]];

// write keeps the cookie c, which operation op asks for, as Chrome
// checks it: its name and value, its domain against the document's
// host, its path, and the rules of the __Host- prefix.
function write(op, c) {
	const bad = msg => { throw new TypeError(failed(op) + msg); };
	const { name, value } = c;
	if (name === '' && value.includes('=')) bad("Cookie value cannot contain '=' if the name is empty");
	if (name === '' && value === '') bad('Cookie name and value both cannot be empty');
	if (name.includes('=')) bad("Cookie name cannot contain '='");
	if (c.domain !== null) {
		if (name.startsWith('__Host-')) bad('Cookies with "__Host-" prefix cannot have a domain');
		if (c.domain.startsWith('.')) bad('Cookie domain cannot start with "."');
		const host = new g.URL(h.cookieURL()).hostname;
		if (!host.endsWith('.' + c.domain) && host !== c.domain) bad('Cookie domain must domain-match current host');
	}
	let path = c.path;
	if (path !== '') {
		if (name.startsWith('__Host-') && path !== '/') bad('Cookies with "__Host-" prefix cannot have a non-"/" path');
		if (!path.startsWith('/')) bad('Cookie path must start with "/"');
		if (!path.endsWith('/')) path += '/';
	}
	switch (h.cookieSet(name, value, c.domain, path, c.expires, c.sameSite, c.partitioned)) {
	case 'malformed':
		bad('Cookie was malformed and could not be stored, due to problem(s) while parsing.');
	case 'refused':
		throw new DOMException(failed(op) + 'An unknown error occurred while writing the cookie.', 'UnknownError');
	}
	// The promise settles once the change events the write made have
	// fired, as in Chrome.
	return new Promise(resolve => h.cookieAfter(() => resolve()));
}

// read is the document's cookies operation op asks for: named name, if
// it is not undefined, for the URL url, which must be the document's.
function read(op, name, url) {
	if (url !== undefined) {
		const at = h.cookieURL();
		let u;
		try {
			u = new g.URL(url, g.document.baseURI);
		} catch {}
		const bare = s => s.replace(/#.*$/s, '');
		if (!u || !at || bare(u.href) !== bare(new g.URL(at).href)) throw new TypeError(failed(op) + 'URL must match the document URL');
	}
	const all = JSON.parse(h.cookieList());
	return name === undefined ? all : all.filter(c => c.name === name);
}

const denied = op => new DOMException(failed(op) + 'Access to the CookieStore API is denied in this context.', 'SecurityError');
const stores = new WeakSet();
// operation runs the body of operation op of store, which the arguments
// args, at least argc of them, give: a promise of what it gives.
function operation(store, op, argc, args, body) {
	try {
		if (!stores.has(store)) throw new TypeError(failed(op) + 'Illegal invocation');
		if (argc) needs(`'${op}' on 'CookieStore'`, argc, args.length, true);
		const result = body();
		if (sandboxed) throw denied(op);
		return Promise.resolve(result());
	} catch (e) {
		return Promise.reject(e);
	}
}
// options reads the argument of get or getAll: a name, or a dictionary.
const getOptions = (op, v) => v === undefined || v === null || typeof v === 'object' || typeof v === 'function'
	? dictionary(op, 'CookieStoreGetOptions', v, getMembers) : { name: usv(v) };

class CookieStore extends g.EventTarget {
	constructor(key) {
		if (key !== made) illegal('CookieStore');
		super();
		stores.add(this);
	}
	delete(name) {
		return operation(this, 'delete', 1, arguments, () => {
			const o = typeof name === 'object' && name !== null || typeof name === 'function'
				? dictionary('delete', 'CookieStoreDeleteOptions', name, deleteMembers) : { name: usv(name), domain: null, path: '/', partitioned: false };
			return () => write('delete', { ...o, value: 'deleted', expires: 0, sameSite: 'strict' });
		});
	}
	get(name = undefined) {
		return operation(this, 'get', 0, arguments, () => {
			const o = getOptions('get', name);
			if (!('name' in o) && !('url' in o)) throw new TypeError(failed('get') + 'CookieStoreGetOptions must not be empty');
			return () => read('get', o.name, o.url)[0] ?? null;
		});
	}
	getAll(name = undefined) {
		return operation(this, 'getAll', 0, arguments, () => {
			const o = getOptions('getAll', name);
			return () => read('getAll', o.name, o.url);
		});
	}
	set(name, value = undefined) {
		return operation(this, 'set', 1, arguments, () => {
			const c = arguments.length >= 2
				? { domain: null, expires: null, name: usv(name), partitioned: false, path: '/', sameSite: 'strict', value: usv(value) }
				: typeof name === 'object' || typeof name === 'function' || name === undefined
					? dictionary('set', 'CookieInit', name, initMembers)
					: (() => { throw new TypeError(failed('set') + "The provided value is not of type 'CookieInit'."); })();
			return () => write('set', c);
		});
	}
}
api.eventHandlers(CookieStore.prototype, ['change']);
api.afterConstructor(CookieStore, ['onchange']);

const store = new CookieStore(made);
if (!sandboxed) {
	h.cookieListen(h.window(), (item, deleted) => {
		const CookieChangeEvent = api.eventClass('CookieChangeEvent');
		const c = JSON.parse(item);
		api.fireNative(store, new CookieChangeEvent('change', deleted ? { deleted: [c] } : { changed: [c] }));
	});
}

return { CookieStore, store };
})
