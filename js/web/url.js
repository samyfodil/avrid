// URL and URLSearchParams, of the URL Standard: the Go side parses.
(function (h, g, api, internal) {
'use strict';

const HREF = 0, ORIGIN = 1, PROTOCOL = 2, USERNAME = 3, PASSWORD = 4, HOST = 5, HOSTNAME = 6, PORT = 7,
	PATHNAME = 8, SEARCH = 9, HASH = 10;
const urls = new WeakMap();
const lists = new WeakMap();

const usv = v => String(v);

function fail(what, v) {
	return new TypeError(`Failed to ${what}: Invalid URL`);
}

class URLSearchParams {
	constructor(init = '') {
		let list = [];
		if (init instanceof URLSearchParams) list = lists.get(init).list.map(p => p.slice());
		else if (init !== null && (typeof init === 'object' || typeof init === 'function')) {
			if (typeof init[Symbol.iterator] === 'function') {
				for (const pair of init) {
					const p = [...pair];
					if (p.length !== 2)
						throw new TypeError("Failed to construct 'URLSearchParams': The provided value cannot be converted to a sequence.");
					list.push([usv(p[0]), usv(p[1])]);
				}
			} else {
				for (const k of Reflect.ownKeys(init)) {
					if (typeof k !== 'string') continue;
					const d = Reflect.getOwnPropertyDescriptor(init, k);
					if (d && d.enumerable) list.push([k, usv(init[k])]);
				}
			}
		} else list = parse(usv(init));
		lists.set(this, { list, url: null });
	}
	get size() { return lists.get(this).list.length; }
	append(name, value) {
		lists.get(this).list.push([usv(name), usv(value)]);
		update(this);
	}
	delete(name, value) {
		const s = lists.get(this);
		name = usv(name);
		s.list = s.list.filter(([k, v]) => !(k === name && (value === undefined || v === usv(value))));
		update(this);
	}
	get(name) {
		name = usv(name);
		const p = lists.get(this).list.find(([k]) => k === name);
		return p ? p[1] : null;
	}
	getAll(name) {
		name = usv(name);
		return lists.get(this).list.filter(([k]) => k === name).map(p => p[1]);
	}
	has(name, value) {
		name = usv(name);
		return lists.get(this).list.some(([k, v]) => k === name && (value === undefined || v === usv(value)));
	}
	set(name, value) {
		const s = lists.get(this);
		name = usv(name);
		value = usv(value);
		const i = s.list.findIndex(([k]) => k === name);
		if (i < 0) s.list.push([name, value]);
		else {
			s.list[i][1] = value;
			s.list = s.list.filter(([k], j) => j <= i || k !== name);
		}
		update(this);
	}
	sort() {
		const s = lists.get(this);
		const units = k => Array.from({ length: k.length }, (_, i) => k.charCodeAt(i));
		s.list = s.list.map((p, i) => [p, i]).sort((a, b) => {
			const x = units(a[0][0]), y = units(b[0][0]);
			for (let i = 0; i < Math.min(x.length, y.length); i++) if (x[i] !== y[i]) return x[i] - y[i];
			return x.length - y.length || a[1] - b[1];
		}).map(e => e[0]);
		update(this);
	}
	forEach(fn, self) {
		const s = lists.get(this);
		for (let i = 0; i < s.list.length; i++) fn.call(self, s.list[i][1], s.list[i][0], this);
	}
	*entries() {
		const s = lists.get(this);
		for (let i = 0; i < s.list.length; i++) yield s.list[i].slice();
	}
	*keys() { for (const [k] of this.entries()) yield k; }
	*values() { for (const [, v] of this.entries()) yield v; }
	toString() { return h.formEncode(lists.get(this).list.flat()); }
}
URLSearchParams.prototype[Symbol.iterator] = URLSearchParams.prototype.entries;
Object.defineProperty(URLSearchParams.prototype, Symbol.toStringTag, { configurable: true, value: 'URLSearchParams' });

function parse(s) {
	const flat = h.formDecode(s) ?? [];
	const list = [];
	for (let i = 0; i < flat.length; i += 2) list.push([flat[i], flat[i + 1]]);
	return list;
}

// update writes a URL's query from its search params.
function update(params) {
	const s = lists.get(params);
	if (!s.url) return;
	const q = h.formEncode(s.list.flat());
	const u = urls.get(s.url);
	u.parts = h.urlSet(u.parts[HREF], 'search', q) || u.parts;
}

class URL {
	constructor(url, base) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'URL': 1 argument required, but only 0 present.");
		url = usv(url);
		const parts = base === undefined ? h.urlParse(url) : h.urlParse(url, usv(base));
		if (!parts) throw fail("construct 'URL'", url);
		urls.set(this, { parts, params: null });
	}
	static canParse(url, base = undefined) {
		return !!(base === undefined ? h.urlParse(usv(url)) : h.urlParse(usv(url), usv(base)));
	}
	static parse(url, base = undefined) {
		try { return new URL(url, base); } catch { return null; }
	}
	get searchParams() {
		const u = urls.get(this);
		if (!u.params) {
			u.params = new URLSearchParams(u.parts[SEARCH]);
			lists.get(u.params).url = this;
		}
		return u.params;
	}
	toString() { return urls.get(this).parts[HREF]; }
	toJSON() { return urls.get(this).parts[HREF]; }
	get href() { return urls.get(this).parts[HREF]; }
	set href(v) {
		v = usv(v);
		const parts = h.urlParse(v);
		if (!parts) throw fail("set the 'href' property on 'URL'", v);
		const u = urls.get(this);
		u.parts = parts;
		reparse(u);
	}
	get origin() { return urls.get(this).parts[ORIGIN]; }
}

function reparse(u) {
	if (u.params) lists.get(u.params).list = parse(u.parts[SEARCH]);
}

for (const [name, i] of [['protocol', PROTOCOL], ['username', USERNAME], ['password', PASSWORD], ['host', HOST],
	['hostname', HOSTNAME], ['port', PORT], ['pathname', PATHNAME], ['search', SEARCH], ['hash', HASH]]) {
	Object.defineProperty(URL.prototype, name, api.accessors({
		get [name]() { return urls.get(this).parts[i]; },
		set [name](v) {
			const u = urls.get(this);
			u.parts = h.urlSet(u.parts[HREF], name, usv(v)) || u.parts;
			if (name === 'search') reparse(u);
		},
	}));
}
for (const k of ['href', 'origin', 'searchParams', 'toString', 'toJSON'])
	Object.defineProperty(URL.prototype, k, { enumerable: true });
Object.defineProperty(URL.prototype, Symbol.toStringTag, { configurable: true, value: 'URL' });
Object.assign(URL, {
	createObjectURL(blob) {
		if (internal.mseIs?.(blob)) {
			const u = h.mseURL();
			internal.mediaSources.set(u, blob);
			return u;
		}
		if (!(blob instanceof g.Blob)) throw new TypeError("Failed to execute 'createObjectURL' on 'URL': Overload resolution failed.");
		return h.objectURL(internal.blobBytes(blob), blob.type);
	},
	revokeObjectURL(url) {
		url = String(url);
		internal.mediaSources?.delete(url);
		h.revokeObjectURL(url);
	},
});

return { URL, URLSearchParams, webkitURL: URL };
})
