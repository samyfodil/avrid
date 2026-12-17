// URLPattern, as the URL Pattern Standard has it: patterns parsed into
// parts, compiled to regular expressions, and matched against URLs
// canonicalized as the URL parser canonicalizes them, as Chrome has it.
(function (h, g, api, shared) {
'use strict';
const at = "Failed to construct 'URLPattern': ";
const usv = v => String(v).toWellFormed();

// ── tokenizer ───────────────────────────────────────────────────────────

const isASCII = c => c.codePointAt(0) < 0x80;
const isNameCode = (c, first) =>
	first ? /[\p{ID_Start}$_]/u.test(c) : /[\p{ID_Continue}$‌‍]/u.test(c);

// tokenize is input's tokens, as code points, each {type, index, value}:
// strict throws a TypeError where lenient makes an invalid-char token.
function tokenize(input, strict) {
	const cps = Array.from(input), tokens = [];
	let index = 0, next = 0, c;
	const get = () => (c = cps[next++]);
	const seek = i => {
		next = i;
		get();
	};
	const add = (type, nextPos, valuePos, len = nextPos - valuePos) => {
		tokens.push({ type, index, value: cps.slice(valuePos, valuePos + len).join('') });
		index = nextPos;
	};
	const error = (nextPos, valuePos, msg) => {
		if (strict) throw new TypeError(`${msg} at index ${valuePos}.`);
		add('invalid-char', nextPos, valuePos);
	};
	while (index < cps.length) {
		seek(index);
		if (c === '*') {
			add('asterisk', next, index);
			continue;
		}
		if (c === '+' || c === '?') {
			add('other-modifier', next, index);
			continue;
		}
		if (c === '\\') {
			if (index === cps.length - 1) {
				error(next, index, 'Trailing escape character');
				continue;
			}
			const escaped = next;
			get();
			add('escaped-char', next, escaped);
			continue;
		}
		if (c === '{') {
			add('open', next, index);
			continue;
		}
		if (c === '}') {
			add('close', next, index);
			continue;
		}
		if (c === ':') {
			let pos = next;
			const start = pos;
			while (pos < cps.length) {
				seek(pos);
				if (!isNameCode(c, pos === start)) break;
				pos = next;
			}
			if (pos <= start) {
				error(start, index, 'Missing parameter name');
				continue;
			}
			add('name', pos, start);
			continue;
		}
		if (c === '(') {
			let depth = 1, pos = next, failed = false;
			const start = pos;
			while (pos < cps.length) {
				seek(pos);
				if (!isASCII(c)) {
					error(start, index, `Invalid non-ASCII character 0x${c.codePointAt(0).toString(16).padStart(2, '0')}`);
					failed = true;
					break;
				}
				if (pos === start && c === '?') {
					error(start, index, "Regex cannot start with '?'");
					failed = true;
					break;
				}
				if (c === '\\') {
					if (pos === cps.length - 1) {
						error(start, index, 'Trailing escape character');
						failed = true;
						break;
					}
					get();
					if (!isASCII(c)) {
						error(start, index, `Invalid non-ASCII character 0x${c.codePointAt(0).toString(16).padStart(2, '0')}`);
						failed = true;
						break;
					}
					pos = next;
					continue;
				}
				if (c === ')') {
					depth--;
					if (depth === 0) {
						pos = next;
						break;
					}
				} else if (c === '(') {
					depth++;
					if (pos === cps.length - 1) {
						error(start, index, 'Unbalanced regex');
						failed = true;
						break;
					}
					const tmp = next;
					get();
					if (c !== '?') {
						error(start, index, 'Unnamed capturing groups are not allowed');
						failed = true;
						break;
					}
					next = tmp;
				}
				pos = next;
			}
			if (failed) continue;
			if (depth !== 0) {
				error(start, index, 'Unbalanced regex');
				continue;
			}
			const len = pos - start - 1;
			if (len === 0) {
				error(start, index, 'Missing regex');
				continue;
			}
			add('regexp', pos, start, len);
			continue;
		}
		add('char', next, index);
	}
	add('end', index, index);
	return tokens;
}

// ── pattern strings ─────────────────────────────────────────────────────

const escapeRegexp = s => s.replace(/[.+*?^${}()[\]|/\\]/g, '\\$&');
const escapePattern = s => s.replace(/[+*?:{}()\\]/g, '\\$&');
const fullWildcard = '.*';
const segmentWildcard = o => '[^' + escapeRegexp(o.delimiter) + ']+?';
const modifierString = m => ({ none: '', optional: '?', 'zero-or-more': '*', 'one-or-more': '+' })[m];
const defaultOptions = { delimiter: '', prefix: '', ignoreCase: false };
const hostnameOptions = { delimiter: '.', prefix: '', ignoreCase: false };
const pathnameOptions = { delimiter: '/', prefix: '/', ignoreCase: false };

// parsePattern is pattern string input's parts, its fixed text encoded by
// encode.
function parsePattern(input, options, encode) {
	const tokens = tokenize(input, true), parts = [], names = new Set();
	const wildcard = segmentWildcard(options);
	let i = 0, pending = '', numeric = 0;
	const tryConsume = type => {
		const t = tokens[i];
		if (t.type !== type) return null;
		i++;
		return t;
	};
	const modifierToken = () => tryConsume('other-modifier') ?? tryConsume('asterisk');
	const regexpOrWildcard = name => {
		const t = tryConsume('regexp');
		return !name && !t ? tryConsume('asterisk') : t;
	};
	const required = type => {
		const t = tryConsume(type);
		if (!t) {
			const n = tokens[i];
			throw new TypeError(`Unexpected ${n.type === 'end' ? 'end of pattern' : `'${n.value}'`} at index ${n.index}, expected ${type === 'end' ? 'end of pattern' : `'}'`}.`);
		}
		return t;
	};
	const text = () => {
		let s = '';
		for (;;) {
			const t = tryConsume('char') ?? tryConsume('escaped-char');
			if (!t) return s;
			s += t.value;
		}
	};
	const flush = () => {
		if (pending === '') return;
		parts.push({ type: 'fixed-text', value: encode(pending), modifier: 'none', name: '', prefix: '', suffix: '' });
		pending = '';
	};
	const add = (prefix, name, re, suffix, mod) => {
		const modifier = mod ? { '?': 'optional', '*': 'zero-or-more', '+': 'one-or-more' }[mod.value] : 'none';
		if (!name && !re && modifier === 'none') {
			pending += prefix;
			return;
		}
		flush();
		if (!name && !re) {
			if (prefix === '') return;
			parts.push({ type: 'fixed-text', value: encode(prefix), modifier, name: '', prefix: '', suffix: '' });
			return;
		}
		let value = !re ? wildcard : re.type === 'asterisk' ? fullWildcard : re.value, type = 'regexp';
		if (value === wildcard) (type = 'segment-wildcard'), (value = '');
		else if (value === fullWildcard) (type = 'full-wildcard'), (value = '');
		let n = '';
		if (name) n = name.value;
		else if (re) n = String(numeric++);
		if (names.has(n)) throw new TypeError(`Duplicate group name '${n}' at index ${tokens[i].index}.`);
		names.add(n);
		parts.push({ type, value, modifier, name: n, prefix: encode(prefix), suffix: encode(suffix) });
	};
	while (i < tokens.length) {
		const char = tryConsume('char'), name = tryConsume('name'), re = regexpOrWildcard(name);
		if (name || re) {
			let prefix = char ? char.value : '';
			if (prefix !== '' && prefix !== options.prefix) {
				pending += prefix;
				prefix = '';
			}
			flush();
			add(prefix, name, re, '', modifierToken());
			continue;
		}
		const fixed = char ?? tryConsume('escaped-char');
		if (fixed) {
			pending += fixed.value;
			continue;
		}
		if (tryConsume('open')) {
			const prefix = text(), name = tryConsume('name'), re = regexpOrWildcard(name), suffix = text();
			required('close');
			add(prefix, name, re, suffix, modifierToken());
			continue;
		}
		flush();
		required('end');
	}
	return parts;
}

// regexpOf is the regular expression parts match, and the names of its
// groups in order.
function regexpOf(parts, options) {
	let re = '^';
	const names = [];
	for (const p of parts) {
		const mod = modifierString(p.modifier);
		if (p.type === 'fixed-text') {
			re += p.modifier === 'none' ? escapeRegexp(p.value) : `(?:${escapeRegexp(p.value)})${mod}`;
			continue;
		}
		names.push(p.name);
		const v = p.type === 'segment-wildcard' ? segmentWildcard(options) : p.type === 'full-wildcard' ? fullWildcard : p.value;
		if (p.prefix === '' && p.suffix === '') {
			re += p.modifier === 'none' || p.modifier === 'optional' ? `(${v})${mod}` : `((?:${v})${mod})`;
			continue;
		}
		const pre = escapeRegexp(p.prefix), suf = escapeRegexp(p.suffix);
		if (p.modifier === 'none' || p.modifier === 'optional') {
			re += `(?:${pre}(${v})${suf})${mod}`;
			continue;
		}
		re += `(?:${pre}((?:${v})(?:${suf}${pre}(?:${v}))*)${suf})`;
		if (p.modifier === 'zero-or-more') re += '?';
	}
	return [re + '$', names];
}

// patternOf is the pattern string of parts, normalized.
function patternOf(parts, options) {
	let s = '';
	parts.forEach((p, i) => {
		const prev = parts[i - 1] ?? null, next = parts[i + 1] ?? null;
		if (p.type === 'fixed-text') {
			s += p.modifier === 'none' ? escapePattern(p.value) : `{${escapePattern(p.value)}}${modifierString(p.modifier)}`;
			return;
		}
		const custom = !/^[0-9]/.test(p.name);
		let group = p.suffix !== '' || p.prefix !== '' && p.prefix !== options.prefix;
		if (!group && custom && p.type === 'segment-wildcard' && p.modifier === 'none' && next && next.prefix === '' && next.suffix === '') {
			if (next.type === 'fixed-text') group = next.value !== '' && isNameCode(Array.from(next.value)[0], false);
			else group = /^[0-9]/.test(next.name);
		}
		if (!group && p.prefix === '' && prev && prev.type === 'fixed-text' && prev.value !== '' && Array.from(prev.value).at(-1) === options.prefix) group = true;
		if (group) s += '{';
		s += escapePattern(p.prefix);
		if (custom) s += ':' + p.name;
		if (p.type === 'regexp') s += `(${p.value})`;
		else if (p.type === 'segment-wildcard' && !custom) s += `(${segmentWildcard(options)})`;
		else if (p.type === 'full-wildcard') {
			if (!custom && (!prev || prev.type === 'fixed-text' || prev.modifier !== 'none' || group || p.prefix !== '')) s += '*';
			else s += `(${fullWildcard})`;
		}
		if (p.type === 'segment-wildcard' && custom && p.suffix !== '' && isNameCode(Array.from(p.suffix)[0], false)) s += '\\';
		s += escapePattern(p.suffix);
		if (group) s += '}';
		s += modifierString(p.modifier);
	});
	return s;
}

let flags = 'v';
try {
	new RegExp('', 'v');
} catch {
	flags = 'u';
}

// compile is the component pattern string input gives, its fixed text
// encoded by encode, named what for its errors.
function compile(what, input, encode, options) {
	let parts;
	try {
		parts = parsePattern(input, options, encode);
	} catch (e) {
		throw new TypeError(`${at}Invalid ${what} pattern '${input}'. ${e.message}`);
	}
	const [source, names] = regexpOf(parts, options);
	let regexp;
	try {
		regexp = new RegExp(source, options.ignoreCase ? flags + 'i' : flags);
	} catch {
		throw new TypeError(`${at}Invalid ${what} pattern '${input}'. Invalid regular expression: /${source}/: ${options.ignoreCase ? flags + 'i' : flags}`);
	}
	return { pattern: patternOf(parts, options), regexp, names, regexpGroups: parts.some(p => p.type === 'regexp') };
}

// ── canonicalization ────────────────────────────────────────────────────

const special = { ftp: '21', file: null, http: '80', https: '443', ws: '80', wss: '443' };
const isSpecial = s => Object.hasOwn(special, s);
const invalid = (what, v) => new TypeError(`Invalid ${what} '${v}'.`);

function canonProtocol(v) {
	if (v === '') return v;
	let u;
	try {
		u = new g.URL(v + '://dummy.test');
	} catch {
		throw invalid('protocol', v);
	}
	return u.protocol.slice(0, -1);
}
function canonUserinfo(v, key) {
	if (v === '') return v;
	const u = new g.URL('https://dummy.test/');
	u[key] = v;
	return u[key];
}
function canonHostname(v) {
	if (v === '') return v;
	const u = new g.URL('https://dummy.invalid/');
	u.hostname = v;
	if (u.hostname === 'dummy.invalid' && v.toLowerCase() !== 'dummy.invalid') throw invalid('hostname', v);
	return u.hostname;
}
function canonIPv6(v) {
	let s = '';
	for (const c of v) {
		if (!/[0-9a-fA-F[\]:]/.test(c)) throw invalid('IPv6 hostname', v);
		s += c.toLowerCase();
	}
	return s;
}
function canonPort(v, protocol) {
	if (v === '') return v;
	const m = /^[0-9]*/.exec(v.replace(/[\t\n\r]/g, ''))[0];
	if (m === '' || Number(m) > 65535) throw invalid('port', v);
	const n = String(Number(m));
	return protocol !== undefined && special[protocol] === n ? '' : n;
}
function canonPathname(v) {
	if (v === '') return v;
	const lead = v[0] === '/';
	const u = new g.URL('https://dummy.test/');
	u.pathname = (lead ? '' : '/-') + v;
	return lead ? u.pathname : u.pathname.slice(2);
}
function canonOpaque(v) {
	if (v === '') return v;
	let s = '';
	for (const c of v.replace(/[\t\n\r]/g, '')) {
		const cp = c.codePointAt(0);
		s += cp < 0x20 || cp > 0x7e ? encodeURIComponent(c) : c;
	}
	return s;
}
function canonSearch(v) {
	if (v === '') return v;
	const u = new g.URL('https://dummy.test/');
	u.search = '?' + v;
	return u.search.slice(1);
}
function canonHash(v) {
	if (v === '') return v;
	const u = new g.URL('https://dummy.test/');
	u.hash = '#' + v;
	return u.hash.slice(1);
}

// ── URLPatternInit ──────────────────────────────────────────────────────

const comps = ['protocol', 'username', 'password', 'hostname', 'port', 'pathname', 'search', 'hash'];

// readInit is URLPatternInit v as a dictionary, in its members' order.
function readInit(v) {
	const init = {};
	if (v === undefined || v === null) return init;
	for (const k of ['baseURL', 'hash', 'hostname', 'password', 'pathname', 'port', 'protocol', 'search', 'username']) {
		const x = v[k];
		if (x !== undefined) init[k] = usv(x);
	}
	return init;
}

const absolutePath = (v, type) => v !== '' && (v[0] === '/' || type !== 'url' && v.length >= 2 && (v[0] === '\\' || v[0] === '{') && v[1] === '/');

// processInit is URLPatternInit init processed for a pattern or a url,
// type, over result.
function processInit(init, type, result = {}) {
	result = { ...result };
	const base = s => type === 'pattern' ? escapePattern(s) : s;
	const has = (...ks) => ks.some(k => Object.hasOwn(init, k));
	let baseURL = null;
	if (has('baseURL')) {
		try {
			baseURL = new g.URL(init.baseURL);
		} catch {
			throw new TypeError(`${at}Invalid baseURL '${init.baseURL}'.`);
		}
		if (!has('protocol')) result.protocol = base(baseURL.protocol.slice(0, -1));
		if (type !== 'pattern' && !has('protocol', 'hostname', 'port', 'username')) result.username = base(baseURL.username);
		if (type !== 'pattern' && !has('protocol', 'hostname', 'port', 'username', 'password')) result.password = base(baseURL.password);
		if (!has('protocol', 'hostname')) result.hostname = base(baseURL.hostname);
		if (!has('protocol', 'hostname', 'port')) result.port = baseURL.port;
		if (!has('protocol', 'hostname', 'port', 'pathname')) result.pathname = base(baseURL.pathname);
		if (!has('protocol', 'hostname', 'port', 'pathname', 'search')) result.search = base(baseURL.search.slice(1));
		if (!has('protocol', 'hostname', 'port', 'pathname', 'search', 'hash')) result.hash = base(baseURL.hash.slice(1));
	}
	const url = type !== 'pattern';
	if (has('protocol')) {
		const v = init.protocol.endsWith(':') ? init.protocol.slice(0, -1) : init.protocol;
		result.protocol = url ? canonProtocol(v) : v;
	}
	if (has('username')) result.username = url ? canonUserinfo(init.username, 'username') : init.username;
	if (has('password')) result.password = url ? canonUserinfo(init.password, 'password') : init.password;
	if (has('hostname')) result.hostname = url ? canonHostname(init.hostname) : init.hostname;
	if (has('port')) result.port = url ? canonPort(init.port, result.protocol) : init.port;
	if (has('pathname')) {
		let p = init.pathname;
		if (baseURL && !opaque(baseURL) && !absolutePath(p, type)) {
			const bp = base(baseURL.pathname), slash = bp.lastIndexOf('/');
			if (slash >= 0) p = bp.slice(0, slash + 1) + p;
		}
		result.pathname = !url ? p : result.protocol === undefined || result.protocol === '' || isSpecial(result.protocol) ? canonPathname(p) : canonOpaque(p);
	}
	if (has('search')) {
		const v = init.search.startsWith('?') ? init.search.slice(1) : init.search;
		result.search = url ? canonSearch(v) : v;
	}
	if (has('hash')) {
		const v = init.hash.startsWith('#') ? init.hash.slice(1) : init.hash;
		result.hash = url ? canonHash(v) : v;
	}
	return result;
}
// opaque reports whether URL u has an opaque path.
const opaque = u => !isSpecial(u.protocol.slice(0, -1)) && !u.href.slice(u.protocol.length).startsWith('/');

// ── constructor strings ─────────────────────────────────────────────────

// parseConstructor is constructor string input as a URLPatternInit.
function parseConstructor(input) {
	const tokens = tokenize(input, false), result = {}, cps = Array.from(input);
	let start = 0, i = 0, inc = 1, depth = 0, v6 = 0, specialScheme = false, state = 'init';
	const safe = k => tokens[k] ?? tokens[tokens.length - 1];
	const plain = (k, v) => {
		const t = safe(k);
		return t.value === v && (t.type === 'char' || t.type === 'escaped-char' || t.type === 'invalid-char');
	};
	const component = () => cps.slice(safe(start).index, tokens[i].index).join('');
	const rewind = () => {
		i = start;
		inc = 0;
	};
	const set = (next, skip) => {
		if (state !== 'init' && state !== 'authority' && state !== 'done') result[state] = component();
		if (state !== 'init' && next !== 'done') {
			const before = s => s.includes(state);
			if (before(['protocol', 'authority', 'username', 'password']) && ['port', 'pathname', 'search', 'hash'].includes(next) && !Object.hasOwn(result, 'hostname'))
				result.hostname = '';
			if (before(['protocol', 'authority', 'username', 'password', 'hostname', 'port']) && (next === 'search' || next === 'hash') && !Object.hasOwn(result, 'pathname'))
				result.pathname = specialScheme ? '/' : '';
			if (before(['protocol', 'authority', 'username', 'password', 'hostname', 'port', 'pathname']) && next === 'hash' && !Object.hasOwn(result, 'search'))
				result.search = '';
		}
		state = next;
		i += skip;
		start = i;
		inc = 0;
	};
	const searchPrefix = () => {
		if (plain(i, '?')) return true;
		if (tokens[i].value !== '?') return false;
		if (i - 1 < 0) return true;
		return !['name', 'regexp', 'close', 'asterisk'].includes(safe(i - 1).type);
	};
	while (i < tokens.length) {
		inc = 1;
		if (tokens[i].type === 'end') {
			if (state === 'init') {
				rewind();
				if (plain(i, '#')) set('hash', 1);
				else if (searchPrefix()) set('search', 1);
				else set('pathname', 0);
				i += inc;
				continue;
			}
			if (state === 'authority') {
				rewind();
				state = 'hostname';
				i += inc;
				continue;
			}
			set('done', 0);
			break;
		}
		if (tokens[i].type === 'open') {
			depth++;
			i += inc;
			continue;
		}
		if (depth > 0) {
			if (tokens[i].type === 'close') depth--;
			else {
				i += inc;
				continue;
			}
		}
		switch (state) {
		case 'init':
			if (plain(i, ':')) {
				rewind();
				state = 'protocol';
			}
			break;
		case 'protocol':
			if (plain(i, ':')) {
				const c = compile('protocol', component(), canonProtocol, defaultOptions);
				specialScheme = Object.keys(special).some(s => c.regexp.test(s));
				let next = 'pathname', skip = 1;
				if (plain(i + 1, '/') && plain(i + 2, '/')) (next = 'authority'), (skip = 3);
				else if (specialScheme) next = 'authority';
				set(next, skip);
			}
			break;
		case 'authority':
			if (plain(i, '@')) {
				rewind();
				state = 'username';
			} else if (plain(i, '/') || searchPrefix() || plain(i, '#')) {
				rewind();
				state = 'hostname';
			}
			break;
		case 'username':
			if (plain(i, ':')) set('password', 1);
			else if (plain(i, '@')) set('hostname', 1);
			break;
		case 'password':
			if (plain(i, '@')) set('hostname', 1);
			break;
		case 'hostname':
			if (plain(i, '[')) v6++;
			else if (plain(i, ']')) v6--;
			else if (plain(i, ':') && v6 === 0) set('port', 1);
			else if (plain(i, '/')) set('pathname', 0);
			else if (searchPrefix()) set('search', 1);
			else if (plain(i, '#')) set('hash', 1);
			break;
		case 'port':
			if (plain(i, '/')) set('pathname', 0);
			else if (searchPrefix()) set('search', 1);
			else if (plain(i, '#')) set('hash', 1);
			break;
		case 'pathname':
			if (searchPrefix()) set('search', 1);
			else if (plain(i, '#')) set('hash', 1);
			break;
		case 'search':
			if (plain(i, '#')) set('hash', 1);
			break;
		}
		i += inc;
	}
	if (Object.hasOwn(result, 'hostname') && !Object.hasOwn(result, 'port')) result.port = '';
	return result;
}

// ── URLPattern ──────────────────────────────────────────────────────────

const patterns = new WeakMap();
const own = o => patterns.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
const isV6 = v => {
	const c = Array.from(v);
	return c.length >= 2 && (c[0] === '[' || (c[0] === '{' || c[0] === '\\') && c[1] === '[');
};
const isDict = v => v === undefined || v === null || typeof v === 'object' || typeof v === 'function';
const readOptions = v => {
	if (!isDict(v)) throw new TypeError(at + "The provided value is not of type 'URLPatternOptions'.");
	return { ignoreCase: !!v?.ignoreCase };
};

class URLPattern {
	constructor(input = undefined, baseOrOptions = undefined, options = undefined) {
		let base = null, opts;
		if (arguments.length >= 3 || !isDict(baseOrOptions)) {
			base = usv(baseOrOptions);
			opts = readOptions(options);
		} else opts = readOptions(baseOrOptions);
		let init;
		if (typeof input === 'string' || !isDict(input)) {
			input = usv(input);
			init = parseConstructor(input);
			if (base === null && !Object.hasOwn(init, 'protocol'))
				throw new TypeError(`${at}Relative constructor string '${input}' must have a base URL passed as the second argument.`);
			if (base !== null) init.baseURL = base;
		} else {
			if (base !== null)
				throw new TypeError(`${at}Invalid second argument baseURL '${base}' provided with a URLPatternInit input. Use the URLPatternInit.baseURL property instead.`);
			init = readInit(input);
		}
		const p = processInit(init, 'pattern');
		for (const k of comps) p[k] ??= '*';
		if (isSpecial(p.protocol) && special[p.protocol] === p.port) p.port = '';
		const s = {};
		const withCase = o => ({ ...o, ignoreCase: opts.ignoreCase });
		s.protocol = compile('protocol', p.protocol, canonProtocol, defaultOptions);
		s.username = compile('username', p.username, v => canonUserinfo(v, 'username'), defaultOptions);
		s.password = compile('password', p.password, v => canonUserinfo(v, 'password'), defaultOptions);
		s.hostname = isV6(p.hostname) ? compile('hostname', p.hostname, canonIPv6, hostnameOptions) : compile('hostname', p.hostname, canonHostname, hostnameOptions);
		s.port = compile('port', p.port, v => canonPort(v, 'https'), defaultOptions);
		s.pathname = Object.keys(special).some(k => s.protocol.regexp.test(k))
			? compile('pathname', p.pathname, canonPathname, withCase(pathnameOptions))
			: compile('pathname', p.pathname, canonOpaque, withCase(defaultOptions));
		s.search = compile('search', p.search, canonSearch, withCase(defaultOptions));
		s.hash = compile('hash', p.hash, canonHash, withCase(defaultOptions));
		patterns.set(this, s);
	}
	get protocol() { return own(this).protocol.pattern; }
	get username() { return own(this).username.pattern; }
	get password() { return own(this).password.pattern; }
	get hostname() { return own(this).hostname.pattern; }
	get port() { return own(this).port.pattern; }
	get pathname() { return own(this).pathname.pattern; }
	get search() { return own(this).search.pattern; }
	get hash() { return own(this).hash.pattern; }
	get hasRegExpGroups() { return comps.some(k => own(this)[k].regexpGroups); }
	test(input = undefined, baseURL = undefined) {
		return match(own(this), input, baseURL, arguments.length > 1, 'test') !== null;
	}
	exec(input = undefined, baseURL = undefined) {
		return match(own(this), input, baseURL, arguments.length > 1, 'exec');
	}
}

// match is the URLPatternResult of input matched against pattern s, or
// null.
function match(s, input, baseURL, hasBase, op) {
	const inputs = [];
	let v;
	if (typeof input === 'string' || !isDict(input)) {
		input = usv(input);
		inputs.push(input);
		let base;
		if (hasBase && baseURL !== undefined) {
			baseURL = usv(baseURL);
			inputs.push(baseURL);
			try {
				base = new g.URL(baseURL);
			} catch {
				return null;
			}
		}
		let u;
		try {
			u = new g.URL(input, base);
		} catch {
			return null;
		}
		v = { protocol: u.protocol.slice(0, -1), username: u.username, password: u.password, hostname: u.hostname, port: u.port,
			pathname: u.pathname, search: u.search.slice(1), hash: u.hash.slice(1) };
	} else {
		const init = readInit(input);
		inputs.push(input);
		if (hasBase && baseURL !== undefined)
			throw new TypeError(`Failed to execute '${op}' on 'URLPattern': Invalid second argument baseURL '${usv(baseURL)}' provided with a URLPatternInit input. Use the URLPatternInit.baseURL property instead.`);
		try {
			v = processInit(init, 'url', Object.fromEntries(comps.map(k => [k, ''])));
		} catch {
			return null;
		}
	}
	const result = { inputs };
	for (const k of comps) {
		const m = s[k].regexp.exec(v[k]);
		if (!m) return null;
		const groups = {};
		s[k].names.forEach((n, i) => (groups[n] = m[i + 1]));
		result[k] = { input: v[k], groups };
	}
	return result;
}

Object.defineProperty(URLPattern.prototype, Symbol.toStringTag, { configurable: true, value: 'URLPattern' });
for (const k of ['test', 'exec', ...comps, 'hasRegExpGroups'])
	Object.defineProperty(URLPattern.prototype, k, { enumerable: true });

return { URLPattern };
})
