// The CSS Object Model's rules: a style sheet's rules as scripts read and
// change them, parsed from its text the first time a script reads them.
// Once a script changes the rules of the sheet of a style or link element
// in the document, the page is styled by the rules the Go side then has:
// a rule's text as written while no script changed it, else as the CSSOM
// serializes it.
(function (h, g, api, shared) {
'use strict';
const H = api.host;
const S = api.shared;
const { DOMException, document, illegal } = api;
const { made, sheetOwners, sheetSources, sheetDisabled, MediaList, mediaQueries } = shared.cssom;

// ── tokens ──────────────────────────────────────────────────────────────

// tokenize splits CSS text into the tokens of CSS Syntax, comments left
// out, each {t, v, s}: its type, its text and, for strings, URLs, names,
// at-keywords, functions and hashes, its value. It works on char codes,
// NaN past the end, which no test below admits.
const nameStart = c => c >= 97 && c <= 122 || c >= 65 && c <= 90 || c === 95 || c >= 0x80;
const nameChar = c => nameStart(c) || c >= 48 && c <= 57 || c === 45;
const digit = c => c >= 48 && c <= 57;
const space = c => c === 32 || c === 9 || c === 10;
const number = /[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:[eE][+-]?\d+)?/y;
const punct = '{}()[];:,';
function tokenize(src) {
	if (/[\r\f\0]/.test(src)) src = src.replace(/\r\n?|\f/g, '\n').replace(/\0/g, '�');
	const out = [], n = src.length;
	const at = j => src.charCodeAt(j);
	let i = 0;
	const escaped = j => at(j) === 92 && j + 1 < n && at(j + 1) !== 10;
	const identAt = j => at(j) === 45 ? nameStart(at(j + 1)) || at(j + 1) === 45 || escaped(j + 1) : nameStart(at(j)) || escaped(j);
	const escape = () => {
		const m = /^[0-9a-fA-F]{1,6}/.exec(src.slice(i, i + 6));
		if (m) {
			i += m[0].length;
			if (space(at(i))) i++;
			const cp = parseInt(m[0], 16);
			return String.fromCodePoint(cp === 0 || cp > 0x10ffff || cp >= 0xd800 && cp <= 0xdfff ? 0xfffd : cp);
		}
		return i < n ? src[i++] : '�';
	};
	const name = () => {
		let v = '', from = i;
		for (;;) {
			if (nameChar(at(i))) i++;
			else if (escaped(i)) {
				v += src.slice(from, i);
				i++;
				v += escape();
				from = i;
			} else return v + src.slice(from, i);
		}
	};
	while (i < n) {
		const start = i, c = at(i);
		let t, s;
		if (c === 47 && at(i + 1) === 42) {
			const e = src.indexOf('*/', i + 2);
			i = e < 0 ? n : e + 2;
			continue;
		}
		if (space(c)) {
			while (space(at(i))) i++;
			t = 'ws';
		} else if (c === 34 || c === 39) {
			i++;
			s = '';
			t = 'str';
			let from = i;
			for (;;) {
				const d = at(i);
				if (i >= n || d === c) { s += src.slice(from, i); i++; break; }
				if (d === 10) { s += src.slice(from, i); t = 'bad-str'; break; }
				if (d === 92) {
					s += src.slice(from, i);
					if (at(i + 1) === 10) i += 2;
					else if (i + 1 >= n) i++;
					else { i++; s += escape(); }
					from = i;
				} else i++;
			}
		} else if ((digit(c) || (c === 46 || c === 43 || c === 45) && (digit(at(i + 1)) || c !== 46 && at(i + 1) === 46 && digit(at(i + 2)))) && (number.lastIndex = i, number.test(src))) {
			i = number.lastIndex;
			if (identAt(i)) { name(); t = 'dim'; }
			else if (at(i) === 37) { i++; t = 'pct'; }
			else t = 'num';
		} else if (identAt(i)) {
			s = name();
			if (at(i) === 40) {
				i++;
				if (s.length === 3 && s.toLowerCase() === 'url') {
					let j = i;
					while (space(at(j))) j++;
					if (at(j) !== 34 && at(j) !== 39) {
						i = j;
						let u = '';
						t = 'url';
						for (;;) {
							const d = at(i);
							if (i >= n) break;
							if (d === 41) { i++; break; }
							if (space(d)) {
								while (space(at(i))) i++;
								if (at(i) === 41 || i >= n) { i++; break; }
								t = 'bad-url';
							} else if (d === 34 || d === 39 || d === 40 || d < 32) { t = 'bad-url'; i++; }
							else if (d === 92) {
								if (escaped(i)) { i++; u += escape(); }
								else { t = 'bad-url'; i++; }
							} else { u += src[i]; i++; }
						}
						if (t === 'bad-url') {
							for (; i < n && at(i - 1) !== 41; i++) if (at(i) === 92) i++;
						}
						s = u;
					} else t = 'func';
				} else t = 'func';
			} else t = 'ident';
		} else if (c === 64 && identAt(i + 1)) {
			i++;
			s = name();
			t = 'at';
		} else if (c === 35 && (nameChar(at(i + 1)) || escaped(i + 1))) {
			i++;
			s = name();
			t = 'hash';
		} else if (c === 60 && src.startsWith('<!--', i)) {
			i += 4;
			t = 'cdo';
		} else if (c === 45 && src.startsWith('-->', i)) {
			i += 3;
			t = 'cdc';
		} else if (c === 92 && !escaped(i)) {
			i++;
			t = 'delim';
		} else {
			i++;
			const p = punct.indexOf(src[start]);
			t = p >= 0 ? punct[p] : 'delim';
		}
		out.push({ t, v: src.slice(start, i), s });
	}
	return out;
}

// matching is, for each opening token of toks, the index of the token
// that closes it, toks.length if none does.
const opens = t => t === '{' || t === '[' || t === '(' || t === 'func';
function matching(toks) {
	const m = new Int32Array(toks.length), stack = [];
	for (let i = 0; i < toks.length; i++) {
		const t = toks[i].t;
		if (opens(t)) stack.push(i);
		else if (t === '}' || t === ']' || t === ')') {
			const want = t === '}' ? '{' : t === ']' ? '[' : '(';
			for (let k = stack.length - 1; k >= 0; k--) {
				const o = toks[stack[k]].t;
				if (o === want || want === '(' && o === 'func') {
					while (stack.length > k) m[stack.pop()] = i;
					break;
				}
			}
		}
	}
	for (const k of stack) m[k] = toks.length;
	return m;
}

// quote is string s as CSS serializes a string.
const quote = s => '"' + s.replace(/[\\"]|[\x01-\x1f\x7f]/g, c => c === '\\' || c === '"' ? '\\' + c : '\\' + c.charCodeAt(0).toString(16) + ' ') + '"';

// text is the source of toks[a, b), whitespace trimmed and collapsed,
// strings and URLs quoted as CSS serializes them, with commas followed
// by a space and no space inside brackets.
function text(toks, a, b) {
	let out = '', gap = false;
	for (let i = a; i < b; i++) {
		const t = toks[i];
		if (t.t === 'ws') { gap = true; continue; }
		if (gap && out && !out.endsWith('(') && !out.endsWith('[') && t.t !== ')' && t.t !== ']' && t.t !== ',') out += ' ';
		gap = false;
		if (t.t === 'str') out += quote(t.s);
		else if (t.t === 'url') out += 'url(' + quote(t.s) + ')';
		else if (t.t === ',') { out += ','; gap = true; }
		else out += t.v;
	}
	return out;
}

// raw is the source of toks[a, b) as written, comments left out, trimmed.
function raw(toks, a, b) {
	let out = '';
	for (let i = a; i < b; i++) out += toks[i].v;
	return out.trim();
}

const trim = (toks, a, b) => {
	while (a < b && toks[a].t === 'ws') a++;
	while (b > a && toks[b - 1].t === 'ws') b--;
	return [a, b];
};

// ── selectors ───────────────────────────────────────────────────────────

const legacyPseudo = new Set(['before', 'after', 'first-line', 'first-letter']);
const selectorArgs = new Set(['not', 'is', 'where', 'has', 'matches', 'any', '-webkit-any', 'host', 'host-context', 'slotted', 'cue', 'current', 'past', 'future']);

// selector is selector list toks[a, b) as Chrome serializes it.
function selector(toks, a, b, m) {
	[a, b] = trim(toks, a, b);
	let out = '', gap = false, compound = true;
	for (let i = a; i < b; i++) {
		const t = toks[i];
		if (t.t === 'ws') { gap = true; continue; }
		const comb = t.t === 'delim' && (t.v === '>' || t.v === '+' || t.v === '~') || t.t === ',';
		if (comb) {
			out = out.trimEnd() + (t.t === ',' ? ', ' : (out ? ' ' : '') + t.v + ' ');
			gap = false;
			compound = true;
			continue;
		}
		if (gap && out && !out.endsWith(' ')) {
			out += ' ';
			compound = true;
		}
		gap = false;
		if (t.t === 'ident' && compound) out += t.v.toLowerCase();
		else if (t.t === ':') {
			const pe = toks[i + 1]?.t === ':';
			if (pe) i++;
			const n = toks[i + 1];
			if (n?.t === 'ident') {
				const k = n.s.toLowerCase();
				out += (pe || legacyPseudo.has(k) ? '::' : ':') + k;
				i++;
			} else if (n?.t === 'func') {
				const k = n.s.toLowerCase(), e = m[i + 1];
				out += (pe ? '::' : ':') + k + '(' + (selectorArgs.has(k) ? selector(toks, i + 2, e, m) : text(toks, i + 2, e).replace(/\s*([+-])\s*/g, '$1').replace(/^\+/, '')) + ')';
				i = e;
			} else out += pe ? '::' : ':';
		} else if (t.t === '[') {
			out += attribute(toks, i + 1, m[i]);
			i = m[i];
		} else if (t.t === 'func') {
			out += t.v + text(toks, i + 1, m[i]) + ')';
			i = m[i];
		} else out += t.t === 'str' ? quote(t.s) : t.v;
		compound = false;
	}
	return out.trim();
}

// attribute is attribute selector toks[a, b), inside its brackets, as
// Chrome serializes it.
function attribute(toks, a, b) {
	const p = [];
	for (let i = a; i < b; i++) if (toks[i].t !== 'ws') p.push(toks[i]);
	let k = 0, name = '';
	while (k < p.length && !(p[k].t === 'delim' && p[k].v === '=') && !(p[k].t === 'delim' && '~|^$*'.includes(p[k].v) && p[k + 1]?.v === '=' && (p[k].v !== '|' || p.length > k + 2))) name += p[k++].v;
	if (k >= p.length) return '[' + name + ']';
	let op = p[k++].v;
	if (op !== '=') op += p[k++].v;
	const v = p[k++];
	const flag = p[k] ? ' ' + p[k].v.toLowerCase() : '';
	return '[' + name + op + quote(v ? v.s ?? v.v : '') + flag + ']';
}

// validSelector reports whether selector list sel is one Chrome takes,
// the nesting selector and selectors relative to a parent rule as the
// :scope they stand for, and namespace prefixes the sheet declares as
// any namespace.
function validSelector(sel, nested, ns) {
	let s = sel.replace(/&/g, ':scope');
	if (ns.size) s = s.replace(/([\w-]+)\|(?!=)/g, (all, p) => ns.has(p) ? '*|' : all);
	if (nested) s = s.split(',').map(x => /^\s*[>+~]/.test(x) ? ':scope ' + x : x).join(',');
	return s !== '' && H.validSelector(s);
}

// ── rules ───────────────────────────────────────────────────────────────

// Each rule's state, in st: kind, the sheet and rule it is in, the text it
// was parsed from, src, while no script changed it, and what its kind has.
const st = S.cssomRules ??= new WeakMap();
const sheets = S.cssomSheets ??= new WeakMap();
const ruleOf = (C, s) => {
	const r = Object.create(C.prototype);
	st.set(r, s);
	return r;
};

// keyText is the keyframe selector of toks[a, b) as Chrome serializes it,
// null if it is not one.
function keyText(toks, a, b) {
	const keys = [];
	let cur = null;
	for (let i = a; i < b; i++) {
		const t = toks[i];
		if (t.t === 'ws') continue;
		if (t.t === ',') {
			if (cur === null) return null;
			keys.push(cur);
			cur = null;
		} else if (cur !== null) return null;
		else if (t.t === 'ident' && /^(from|to)$/i.test(t.s)) cur = t.s.toLowerCase() === 'from' ? '0%' : '100%';
		else if (t.t === 'pct' && parseFloat(t.v) >= 0 && parseFloat(t.v) <= 100) cur = parseFloat(t.v) + '%';
		else return null;
	}
	if (cur === null) return null;
	keys.push(cur);
	return keys.join(', ');
}

const propertyValid = (name, value) => name.startsWith('--') || H.supportsDecl(name, value);

// declarations parses the contents of a block, toks[a, b), into its
// declarations, the ones valid(name, value) refuses left out, and, if
// rules is given, its nested rules and the declarations after them.
function declarations(toks, a, b, m, valid, cx, rules = null) {
	const props = valid === propertyValid || valid === keyframeValid;
	let decls = new Map(), raw = [];
	const out = decls, groups = [[decls, raw]];
	for (let i = a; i < b;) {
		const t = toks[i];
		if (t.t === 'ws' || t.t === ';') { i++; continue; }
		if (t.t === 'at') {
			let j = i + 1;
			while (j < b && toks[j].t !== ';' && toks[j].t !== '{') j = toks[j].t === '(' || toks[j].t === '[' || toks[j].t === 'func' ? m[j] + 1 : j + 1;
			if (rules && toks[j]?.t === '{') {
				const r = atRule(toks, i, j, m, { ...cx, nested: true });
				if (r) {
					rules.push(r);
					decls = null;
				}
				i = m[j] + 1;
			} else i = j + 1;
			continue;
		}
		const custom = t.t === 'ident' && t.s.startsWith('--');
		let j = i;
		while (j < b && toks[j].t !== ';' && (custom || toks[j].t !== '{')) j = toks[j].t === '(' || toks[j].t === '[' || toks[j].t === 'func' || toks[j].t === '{' ? m[j] + 1 : j + 1;
		j = Math.min(j, b);
		if (toks[j]?.t === '{' && j < b) {
			if (rules) {
				const r = styleRule(toks, i, j, m, { ...cx, nested: true });
				if (r) {
					rules.push(r);
					decls = null;
				}
			}
			i = m[j] + 1;
			continue;
		}
		const d = declaration(toks, i, j, props ? null : valid);
		if (d) {
			if (!decls) {
				decls = new Map();
				groups.push([decls, raw = []]);
				rules.push(ruleOf(CSSNestedDeclarations, { kind: 'nested-decls', decls, src: null }));
			}
			if (props) raw.push([d[0], d[1].value, !!d[1].important]);
			else {
				decls.delete(d[0]);
				decls.set(d[0], d[1]);
			}
		}
		i = j + 1;
	}
	if (props) {
		for (const [map, list] of groups) {
			for (const [k, v] of api.declBlock(list, valid === keyframeValid)) map.set(k, v);
		}
	}
	return out;
}

// declaration is [name, {value, important}] of declaration toks[a, b),
// null if it is none or valid refuses it.
function declaration(toks, a, b, valid) {
	[a, b] = trim(toks, a, b);
	if (toks[a]?.t !== 'ident') return null;
	let k = a + 1;
	while (k < b && toks[k].t === 'ws') k++;
	if (toks[k]?.t !== ':') return null;
	const name = toks[a].s.startsWith('--') ? toks[a].s : toks[a].s.toLowerCase();
	let [v0, v1] = trim(toks, k + 1, b), important = '';
	if (v1 - 1 > v0 && toks[v1 - 1].t === 'ident' && toks[v1 - 1].s.toLowerCase() === 'important') {
		let e = v1 - 2;
		while (e > v0 && toks[e].t === 'ws') e--;
		if (toks[e]?.t === 'delim' && toks[e].v === '!') {
			important = 'important';
			[v0, v1] = trim(toks, v0, e);
		}
	}
	const value = name.startsWith('--') ? raw(toks, v0, v1) : text(toks, v0, v1);
	if (value === '' && !name.startsWith('--') || valid && !valid(name, value, important)) return null;
	return [name, { value, important }];
}

const anyDescriptor = () => true;
const keyframeValid = (name, value, important) => !important && propertyValid(name, value);

// styleRule is the style rule of prelude toks[a, j) and the block at j,
// null if its selector is not valid.
function styleRule(toks, a, j, m, cx) {
	const sel = selector(toks, a, j, m);
	if (!validSelector(sel, cx.nested, cx.ns)) return null;
	const rules = [];
	const s = { kind: 'style', sel, decls: null, rules, src: raw(toks, a, Math.min(m[j] + 1, toks.length)) + (m[j] >= toks.length ? '}' : '') };
	s.decls = declarations(toks, j + 1, m[j], m, propertyValid, cx, rules);
	const r = ruleOf(CSSStyleRule, s);
	for (const c of rules) st.get(c).parent = r;
	return r;
}

// lazyStyle is the prototype of the state of a style rule given in the
// shape plainRule admits, whose block, with no nested rules, is parsed
// the first time its declarations are read, as those of the rules that
// CSS-in-JS libraries insert by the thousand seldom are.
const lazyStyle = {
	get decls() {
		if (this.d === null) {
			const toks = tokenize(this.body);
			this.d = declarations(toks, 0, toks.length, matching(toks), propertyValid, {}, []);
		}
		return this.d;
	},
	set decls(v) { this.d = v; },
};
// plainRule is a rule whose prelude and block a tokenizer splits where
// these do: no strings, escapes, comments or line ends to normalize, no
// URL in its prelude or open at the end of its block, no braces in its
// block and nothing after it. quickStyle also wants no bracket left open
// in its prelude, which would take in the block.
const plainRule = /^([^"'\\{}@;/<\r\f\0]*)\{([^"'\\{}\r\f\0]*)\}[ \t\n]*$/;

// quickStyle is the style rule of text if plainRule admits it, null if
// its selector is not valid, undefined if text needs the full parser.
function quickStyle(text, cx) {
	const q = plainRule.exec(text);
	if (!q || q[2].includes('/*') || /url\(/i.test(q[1]) || /url\([^)]*$/i.test(q[2])) return undefined;
	const toks = tokenize(q[1]), m = matching(toks);
	if (m.some((e, k) => e === toks.length && opens(toks[k].t))) return undefined;
	const sel = selector(toks, 0, toks.length, m);
	if (!validSelector(sel, cx.nested, cx.ns)) return null;
	const s = Object.create(lazyStyle);
	Object.assign(s, { kind: 'style', sel, d: null, body: q[2], rules: [], src: text.slice(0, q[1].length + q[2].length + 2).trim() });
	return ruleOf(CSSStyleRule, s);
}

// group is the rules of block toks[j + 1, m[j]) of a grouping rule.
function group(toks, j, m, cx) {
	if (cx.nested) {
		const rules = [], decls = declarations(toks, j + 1, m[j], m, propertyValid, cx, rules);
		if (decls.size) rules.unshift(ruleOf(CSSNestedDeclarations, { kind: 'nested-decls', decls, src: null }));
		return rules;
	}
	return ruleList(toks, j + 1, m[j], m, { ...cx, top: false });
}

// groupKinds and descriptorKinds are the interfaces of the grouping
// rules and those of descriptors, set once the classes are.
let groupKinds, descriptorKinds;

// atRule is the at-rule of toks[a, j), j at the ; or { that ends its
// prelude, null if it is none Chrome keeps.
function atRule(toks, a, j, m, cx) {
	const name = toks[a].s.toLowerCase(), block = toks[j]?.t === '{';
	const end = Math.min(block ? m[j] + 1 : j + 1, toks.length);
	const src = raw(toks, a, end) + (block && m[j] >= toks.length ? '}' : '') + (!block && toks[j]?.t !== ';' ? ';' : '');
	const [p0, p1] = trim(toks, a + 1, j);
	const prelude = text(toks, p0, p1);
	let r;
	const make = (C, s) => {
		s.src = src;
		r = ruleOf(C, s);
		for (const c of s.rules ?? []) st.get(c).parent = r;
		for (const c of s.frames ?? []) st.get(c).parent = r;
		return r;
	};
	if (block) {
		if (name in groupKinds) {
			if (cx.nested && name === 'scope') return null;
			const s = { kind: name, rules: group(toks, j, m, cx) };
			if (name === 'media') s.media = mediaQueries(raw(toks, p0, p1));
			else if (name === 'supports') s.cond = prelude;
			else if (name === 'container') {
				s.cond = queryText(prelude);
				const mm = /^(?!not\b|style\()([-\w]+)\s+/i.exec(s.cond);
				s.name = mm ? mm[1] : '';
			} else if (name === 'scope') {
				const mm = /^(?:\(([^)]*)\))?\s*(?:to\s*\(([^)]*)\))?$/i.exec(prelude);
				if (!mm) return null;
				s.start = mm[1] === undefined ? null : mm[1].trim();
				s.end = mm[2] === undefined ? null : mm[2].trim();
			} else if (prelude) return null;
			return make(groupKinds[name], s);
		}
		if (name === 'layer') {
			if (/,/.test(prelude)) return null;
			return make(CSSLayerBlockRule, { kind: 'layer', name: prelude, rules: group(toks, j, m, cx) });
		}
		if (cx.nested) return null;
		if (name in descriptorKinds) {
			if ((name === 'property' && !/^--/.test(prelude)) || (name !== 'font-face' && name !== 'view-transition' && !prelude)) return null;
			return make(descriptorKinds[name], { kind: name, name: prelude, decls: declarations(toks, j + 1, m[j], m, anyDescriptor, cx) });
		}
		if (name === 'page') return make(CSSPageRule, { kind: 'page', sel: prelude, decls: declarations(toks, j + 1, m[j], m, anyDescriptor, cx) });
		if (name === 'position-try') return make(CSSPositionTryRule, { kind: name, name: prelude, decls: declarations(toks, j + 1, m[j], m, propertyValid, cx) });
		if (name === 'keyframes' || name === '-webkit-keyframes') {
			const kname = toks[p0]?.t === 'str' ? toks[p0].s : prelude;
			if (!kname || p1 - p0 > 1) return null;
			const frames = [];
			for (let i = j + 1; i < m[j];) {
				let k = i;
				while (k < m[j] && toks[k].t !== '{') k++;
				if (k >= m[j]) break;
				const key = keyText(toks, i, k);
				if (key !== null) frames.push(ruleOf(CSSKeyframeRule, { kind: 'keyframe', key, decls: declarations(toks, k + 1, m[k], m, keyframeValid, cx), src: null }));
				i = m[k] + 1;
			}
			return make(CSSKeyframesRule, { kind: 'keyframes', name: kname, vendor: name !== 'keyframes', frames });
		}
		return null;
	}
	if (cx.nested) return null;
	if (name === 'layer') {
		const names = prelude.split(',').map(x => x.trim());
		if (!prelude || names.some(x => !x)) return null;
		return make(CSSLayerStatementRule, { kind: 'layer-statement', names });
	}
	if (name === 'import') {
		const t = toks[p0];
		const href = t?.t === 'str' || t?.t === 'url' ? t.s : t?.t === 'func' && t.s.toLowerCase() === 'url' ? toks.slice(p0 + 1, m[p0]).find(x => x.t === 'str')?.s : null;
		if (href == null) return null;
		let i = t.t === 'func' ? m[p0] + 1 : p0 + 1, layer = null, supports = null;
		while (i < p1 && toks[i].t === 'ws') i++;
		if (toks[i]?.t === 'ident' && toks[i].s.toLowerCase() === 'layer') { layer = ''; i++; }
		else if (toks[i]?.t === 'func' && toks[i].s.toLowerCase() === 'layer') { layer = text(toks, i + 1, m[i]); i = m[i] + 1; }
		while (i < p1 && toks[i].t === 'ws') i++;
		if (toks[i]?.t === 'func' && toks[i].s.toLowerCase() === 'supports') { supports = text(toks, i + 1, m[i]); i = m[i] + 1; }
		return make(CSSImportRule, { kind: 'import', href, layer, supports, media: mediaQueries(raw(toks, i, p1)), imported: undefined });
	}
	if (name === 'namespace') {
		let i = p0, prefix = '';
		if (toks[i]?.t === 'ident') {
			prefix = toks[i].s;
			i++;
			while (i < p1 && toks[i].t === 'ws') i++;
		}
		const t = toks[i];
		const uri = t?.t === 'str' || t?.t === 'url' ? t.s : t?.t === 'func' && t.s.toLowerCase() === 'url' ? toks.slice(i + 1, m[i]).find(x => x.t === 'str')?.s : null;
		if (uri == null || i + 1 < p1 && t.t !== 'func') return null;
		cx.ns.set(prefix, uri);
		return make(CSSNamespaceRule, { kind: 'namespace', prefix, uri });
	}
	return null;
}

// queryText is container or media condition text as Chrome serializes it.
const queryText = s => s.replace(/\(\s*/g, '(').replace(/\s*\)/g, ')').replace(/\s*:\s*/g, ': ');

// ruleList parses the rules of toks[a, b), at the top of a sheet if cx.top.
function ruleList(toks, a, b, m, cx) {
	const out = [];
	for (let i = a; i < b;) {
		const t = toks[i];
		if (t.t === 'ws' || cx.top && (t.t === 'cdo' || t.t === 'cdc')) { i++; continue; }
		let j = i + (t.t === 'at' ? 1 : 0);
		while (j < b && toks[j].t !== '{' && !(t.t === 'at' && toks[j].t === ';')) j = toks[j].t === '(' || toks[j].t === '[' || toks[j].t === 'func' ? m[j] + 1 : j + 1;
		if (j >= b && t.t !== 'at') break;
		const r = t.t === 'at' ? atRule(toks, i, j, m, cx) : styleRule(toks, i, j, m, cx);
		i = toks[j]?.t === '{' ? m[j] + 1 : j + 1;
		if (!r) continue;
		const k = st.get(r).kind;
		if (cx.top) {
			if (k === 'import' && (cx.noImports || !orderOK(out, out.length, k))) continue;
			if (k === 'namespace' && !orderOK(out, out.length, k)) continue;
		} else if (k === 'import' || k === 'namespace') continue;
		out.push(r);
	}
	return out;
}

// parseOne parses text as the one rule of a sheet or rule, null if it is
// none, or not one alone.
function parseOne(src, cx) {
	const quick = quickStyle(src, cx);
	if (quick !== undefined) return quick;
	const toks = tokenize(src), m = matching(toks);
	let [a, b] = trim(toks, 0, toks.length);
	if (a >= b) return null;
	const t = toks[a];
	let j = a + (t.t === 'at' ? 1 : 0);
	while (j < b && toks[j].t !== '{' && !(t.t === 'at' && toks[j].t === ';')) j = toks[j].t === '(' || toks[j].t === '[' || toks[j].t === 'func' ? m[j] + 1 : j + 1;
	if (j >= b && t.t !== 'at') return null;
	const end = toks[j]?.t === '{' ? m[j] + 1 : j + 1;
	if (trim(toks, end, b)[0] < b) return null;
	return t.t === 'at' ? atRule(toks, a, j, m, cx) : styleRule(toks, a, j, m, cx);
}

// ── serializing ─────────────────────────────────────────────────────────

const declText = d => api.declText(d);
const blockOf = (head, d) => { const t = declText(d); return `${head} { ${t ? t + ' ' : ''}}`; };
const groupOf = (head, rules, go) => `${head} {\n${rules.map(r => '  ' + cssText(r, go) + '\n').join('')}}`;

// cssText is rule r's text as the CSSOM serializes it or, if go, as the
// page is styled by it: as written while no script changed it.
function cssText(r, go = false) {
	const s = st.get(r);
	if (go && !s.dirty && s.src) return s.src;
	switch (s.kind) {
	case 'style': {
		if (!s.rules.length) return blockOf(s.sel, s.decls);
		const d = declText(s.decls);
		return `${s.sel} {\n${d ? '  ' + d + '\n' : ''}${s.rules.map(c => '  ' + cssText(c, go) + '\n').join('')}}`;
	}
	case 'nested-decls': return declText(s.decls);
	case 'import': {
		let t = '@import url(' + quote(s.href) + ')';
		if (s.layer !== null) t += s.layer ? ` layer(${s.layer})` : ' layer';
		if (s.supports !== null) t += ` supports(${s.supports})`;
		if (s.media.length) t += ' ' + s.media.join(', ');
		return t + ';';
	}
	case 'namespace': return `@namespace ${s.prefix ? s.prefix + ' ' : ''}url(${quote(s.uri)});`;
	case 'media': return groupOf('@media ' + s.media.join(', '), s.rules, go);
	case 'supports': return groupOf('@supports ' + s.cond, s.rules, go);
	case 'container': return groupOf('@container ' + s.cond, s.rules, go);
	case 'starting-style': return groupOf('@starting-style', s.rules, go);
	case 'scope': return groupOf('@scope' + (s.start !== null ? ` (${s.start})` : '') + (s.end !== null ? ` to (${s.end})` : ''), s.rules, go);
	case 'layer': return groupOf('@layer' + (s.name ? ' ' + s.name : ''), s.rules, go);
	case 'layer-statement': return `@layer ${s.names.join(', ')};`;
	case 'keyframes': return `@${s.vendor ? '-webkit-' : ''}keyframes ${s.name} { \n${s.frames.map(f => '  ' + cssText(f, go) + '\n').join('')}}`;
	case 'keyframe': return blockOf(s.key, s.decls);
	case 'page': return blockOf('@page' + (s.sel ? ' ' + s.sel : ''), s.decls);
	default: return blockOf('@' + s.kind + (s.name ? ' ' + s.name : ''), s.decls);
	}
}

// ── changes ─────────────────────────────────────────────────────────────

// changed notes that a script changed rule r, which the page, if its
// sheet styles it, is then styled by.
function changed(r) {
	let top = r;
	for (;;) {
		const s = st.get(top);
		s.dirty = true;
		if (!s.parent) break;
		top = s.parent;
	}
	const sh = st.get(top).sheet;
	if (!sh) return;
	const s = sheets.get(sh);
	const i = s.rules.indexOf(top);
	if (i >= 0) sync(s, [i, 1, top, s.rules.length]);
}

// sync gives the Go side the rules of sheet state s, if it is that of an
// element in the document, as edit [i, del, rule, count] changes those
// it had, all of them if it cannot.
function sync(s, edit = null) {
	if (s.constructed) return pushConstructed(s);
	const o = sheetOwners.get(s.sheet);
	if (!o || !H.connected(api.ref(o))) return;
	const ref = api.ref(o), src = sheetSources.get(s.sheet);
	if (edit && s.synced && H.sheetEdit(ref, src, edit[0], edit[1], edit[2] ? cssText(edit[2], true) : '', edit[3])) return;
	H.sheetSet(ref, src, s.rules.map(r => cssText(r, true)).join('\0'), s.rules.length, sheetDisabled.get(s.sheet) ?? false);
	s.synced = true;
}

// pushConstructed gives the page the media, rules, disabled flag and base
// URL of the state s of a constructed sheet, if a document or shadow root
// adopted it.
function pushConstructed(s) {
	const id = S.sheetIds?.get(s.sheet);
	if (id === undefined) return;
	const media = s.media ? s.media.mediaText : S.sheetMedia?.get(s.sheet) ?? '';
	H.constructedSet(id, media, s.rules.map(r => cssText(r, true)).join('\n'), sheetDisabled.get(s.sheet) ?? false, S.sheetBase?.get(s.sheet) ?? '');
}

// ── sheets ──────────────────────────────────────────────────────────────

// state is the state of sheet: its rules, parsed from its owner's text or
// file the first time it is asked for, its URL, whether its rules are
// scripts' to read, its namespaces, and whether the Go side has them.
function state(sheet) {
	let s = sheets.get(sheet);
	if (s) return s;
	s = { sheet, rules: [], list: null, ns: new Map(), href: null, clean: true, synced: false, ownerRule: null, parent: null, media: null, constructed: false };
	sheets.set(sheet, s);
	const o = sheetOwners.get(sheet);
	if (o) {
		const t = H.sheetText(api.ref(o));
		if (t) {
			s.href = t[1] || null;
			s.clean = t[2] || o.hasAttribute('crossorigin');
			adopt(s, parseSheet(t[0], s));
		}
	} else s.constructed = !sheetSources.has(sheet);
	return s;
}

// parseSheet parses text into the top-level rules of sheet state s.
function parseSheet(src, s, noImports = false) {
	const toks = tokenize(src);
	s.ns = new Map();
	return ruleList(toks, 0, toks.length, matching(toks), { top: true, nested: false, ns: s.ns, noImports });
}

// adopt makes rules those of sheet state s.
function adopt(s, rules) {
	s.rules = rules;
	for (const r of rules) own(r, s.sheet);
}
// own makes rule r and those in it rules of sheet.
function own(r, sheet) {
	const x = st.get(r);
	x.sheet = sheet;
	for (const c of x.rules ?? x.frames ?? []) own(c, sheet);
}

const base = s => s.href ?? document.baseURI;
const cssomOf = sheet => {
	if (!(sheet instanceof g.CSSStyleSheet)) throw new TypeError('Illegal invocation');
	return state(sheet);
};

// orderOK reports whether a rule of kind k may be at index i of rules,
// as @import and @namespace rules must come first.
function orderOK(rules, i, k) {
	const kind = r => st.get(r).kind, early = x => x === 'import' || x === 'layer-statement';
	if (k === 'import') return rules.slice(0, i).every(r => early(kind(r)));
	if (k === 'namespace') return rules.slice(0, i).every(r => early(kind(r)) || kind(r) === 'namespace') && rules.slice(i).every(r => kind(r) === 'namespace');
	const next = rules[i] && kind(rules[i]);
	return next !== 'import' && next !== 'namespace';
}

const fail = (iface, op, msg, name) => new DOMException(`Failed to execute '${op}' on '${iface}': ${msg}`, name);
const need = (args, n, iface, op) => {
	if (args.length < n) throw new TypeError(`Failed to execute '${op}' on '${iface}': ${n} argument${n > 1 ? 's' : ''} required, but only ${args.length} present.`);
};

// insertInto inserts rule text at index into rules, a sheet's if top, as
// method op of interface iface, and returns the rule.
function insertInto(rules, text, index, cx, iface, op, top) {
	index = index >>> 0;
	if (index > rules.length) throw fail(iface, op, `The index provided (${index}) is larger than the maximum index (${rules.length}).`, 'IndexSizeError');
	const r = parseOne(text, cx);
	if (!r) throw fail(iface, op, `Failed to parse the rule '${text}'.`, 'SyntaxError');
	const k = st.get(r).kind;
	if (k === 'import' && cx.constructed) throw fail(iface, op, "Can't insert @import rules into a constructed stylesheet.", 'SyntaxError');
	if (top ? !orderOK(rules, index, k) : k === 'import' || k === 'namespace')
		throw fail(iface, op, 'Failed to insert the rule.', 'HierarchyRequestError');
	rules.splice(index, 0, r);
	return r;
}

function deleteFrom(rules, index, iface, op) {
	index = index >>> 0;
	if (index >= rules.length) throw fail(iface, op, `The index provided (${index}) is larger than the maximum index (${rules.length - 1}).`, 'IndexSizeError');
	return rules.splice(index, 1)[0];
}

const access = (s, what) => {
	if (!s.clean) throw new DOMException(what, 'SecurityError');
};

function sheetInsert(sheet, args, op = 'insertRule') {
	const s = cssomOf(sheet);
	need(args, 1, 'CSSStyleSheet', op);
	access(s, `Failed to execute '${op}' on 'CSSStyleSheet': Cannot access StyleSheet to ${op}`);
	const index = args.length > 1 ? Number(args[1]) : 0;
	const r = insertInto(s.rules, String(args[0]), index, { top: true, nested: false, ns: s.ns, constructed: s.constructed }, 'CSSStyleSheet', op, true);
	own(r, sheet);
	const i = index >>> 0;
	sync(s, [i, 0, r, s.rules.length - 1]);
	return i;
}

function sheetDelete(sheet, args, op = 'deleteRule') {
	const s = cssomOf(sheet);
	need(args, 1, 'CSSStyleSheet', op);
	access(s, `Failed to execute '${op}' on 'CSSStyleSheet': Cannot access StyleSheet to ${op}`);
	const i = Number(args[0]) >>> 0;
	const r = deleteFrom(s.rules, i, 'CSSStyleSheet', op);
	const x = st.get(r);
	x.sheet = null;
	x.parent = null;
	sync(s, [i, 1, null, s.rules.length + 1]);
}

// A CSSRuleList is a live view of the rules of a sheet or grouping rule,
// which rules(list) gives.
const lists = S.cssomLists ??= new WeakMap(); // list → {s, key}: s[key] is the rules it shows
const rulesOf = l => { const b = lists.get(l); return b.s[b.key]; };
class CSSRuleList {
	constructor(t) { if (t !== made) illegal('CSSRuleList'); }
	get length() { return rulesOf(this).length; }
	item(i) { return rulesOf(this)[i >>> 0] ?? null; }
}
Object.defineProperty(CSSRuleList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
const index = k => typeof k === 'string' && String(k >>> 0) === k && (k >>> 0) !== 0xffffffff;
// listOf is the one CSSRuleList of state s, which shows s.rules or, for
// keyframes, s.frames.
function listOf(s, key = 'rules') {
	if (s.list) return s.list;
	const l = new CSSRuleList(made), box = { s, key };
	const p = new Proxy(l, {
		get(t, k, recv) { return index(k) ? s[key][k] : Reflect.get(t, k, recv === p ? t : recv); },
		has(t, k) { return index(k) ? +k < s[key].length : Reflect.has(t, k); },
		ownKeys(t) { return [...s[key].keys()].map(String).concat(Reflect.ownKeys(t)); },
		getOwnPropertyDescriptor(t, k) {
			if (index(k)) return +k < s[key].length ? { value: s[key][k], writable: false, enumerable: true, configurable: true } : undefined;
			return Reflect.getOwnPropertyDescriptor(t, k);
		},
		set(t, k, v) { return index(k) ? true : Reflect.set(t, k, v, t); },
		defineProperty(t, k, d) { return index(k) ? false : Reflect.defineProperty(t, k, d); },
	});
	lists.set(l, box);
	lists.set(p, box);
	return s.list = p;
}

// ── the rules' interfaces ───────────────────────────────────────────────

const of = (r, C) => {
	const s = st.get(r);
	if (!s || !(r instanceof C)) throw new TypeError('Illegal invocation');
	return s;
};
const types = { style: 1, import: 3, media: 4, 'font-face': 5, page: 6, keyframes: 7, keyframe: 8, margin: 9, namespace: 10, 'counter-style': 11, supports: 12, 'font-feature-values': 14 };
const constants = { STYLE_RULE: 1, CHARSET_RULE: 2, IMPORT_RULE: 3, MEDIA_RULE: 4, FONT_FACE_RULE: 5, PAGE_RULE: 6, MARGIN_RULE: 9, NAMESPACE_RULE: 10, KEYFRAMES_RULE: 7, KEYFRAME_RULE: 8, COUNTER_STYLE_RULE: 11, FONT_FEATURE_VALUES_RULE: 14, SUPPORTS_RULE: 12 };

class CSSRule {
	constructor() { illegal('CSSRule'); }
	get type() { return types[of(this, CSSRule).kind] ?? 0; }
	get cssText() { of(this, CSSRule); return cssText(this); }
	set cssText(v) {}
	get parentRule() { return of(this, CSSRule).parent ?? null; }
	get parentStyleSheet() {
		let s = of(this, CSSRule);
		while (s.parent) s = st.get(s.parent);
		return s.sheet ?? null;
	}
}
for (const [k, v] of Object.entries(constants)) {
	Object.defineProperty(CSSRule, k, { value: v, enumerable: true });
	Object.defineProperty(CSSRule.prototype, k, { value: v, enumerable: true });
}

// cxOf is the context rules inserted into rule state s parse in.
const cxOf = s => {
	let top = s, nested = s.kind === 'style';
	while (top.parent) {
		top = st.get(top.parent);
		nested ||= top.kind === 'style';
	}
	const sh = top.sheet && sheets.get(top.sheet);
	return { top: false, nested, ns: sh?.ns ?? new Map() };
};
// groupInsert and groupDelete are the insertRule and deleteRule of
// grouping and style rules.
function groupInsert(r, args, iface) {
	const s = of(r, CSSRule);
	need(args, 1, iface, 'insertRule');
	const index = args.length > 1 ? Number(args[1]) : 0;
	const c = insertInto(s.rules, String(args[0]), index, cxOf(s), iface, 'insertRule', false);
	st.get(c).parent = r;
	changed(r);
	return index >>> 0;
}
function groupDelete(r, args, iface) {
	const s = of(r, CSSRule);
	need(args, 1, iface, 'deleteRule');
	st.get(deleteFrom(s.rules, Number(args[0]), iface, 'deleteRule')).parent = null;
	changed(r);
}

class CSSGroupingRule extends CSSRule {
	constructor() { illegal('CSSGroupingRule'); }
	get cssRules() { return listOf(of(this, CSSGroupingRule)); }
	insertRule(rule, index = 0) { return groupInsert(this, arguments, 'CSSGroupingRule'); }
	deleteRule(index) { groupDelete(this, arguments, 'CSSGroupingRule'); }
}
class CSSConditionRule extends CSSGroupingRule {
	constructor() { illegal('CSSConditionRule'); }
	get conditionText() {
		const s = of(this, CSSConditionRule);
		return s.kind === 'media' ? s.media.join(', ') : s.cond;
	}
}
class CSSMediaRule extends CSSConditionRule {
	constructor() { illegal('CSSMediaRule'); }
	get media() {
		const s = of(this, CSSMediaRule);
		return s.mediaList ??= new MediaList(made, s.media.join(', '), () => {
			s.media = s.mediaList.mediaText ? mediaQueries(s.mediaList.mediaText) : [];
			changed(this);
		});
	}
}
class CSSSupportsRule extends CSSConditionRule { constructor() { illegal('CSSSupportsRule'); } }
class CSSContainerRule extends CSSConditionRule {
	constructor() { illegal('CSSContainerRule'); }
	get containerName() { return of(this, CSSContainerRule).name; }
	get containerQuery() {
		const s = of(this, CSSContainerRule);
		return s.name ? s.cond.slice(s.name.length).trim() : s.cond;
	}
}
class CSSLayerBlockRule extends CSSGroupingRule {
	constructor() { illegal('CSSLayerBlockRule'); }
	get name() { return of(this, CSSLayerBlockRule).name; }
}
class CSSScopeRule extends CSSGroupingRule {
	constructor() { illegal('CSSScopeRule'); }
	get start() { return of(this, CSSScopeRule).start; }
	get end() { return of(this, CSSScopeRule).end; }
}
class CSSStartingStyleRule extends CSSGroupingRule { constructor() { illegal('CSSStartingStyleRule'); } }
class CSSFunctionRule extends CSSGroupingRule {
	constructor() { illegal('CSSFunctionRule'); }
	get name() { return of(this, CSSFunctionRule).name; }
	get returnType() { return '*'; }
	getParameters() { return []; }
}

// styleOf is the one CSSStyleDeclaration of the declarations of rule r,
// whose changes valid lets in.
function styleOf(r, C, valid = propertyValid) {
	const s = of(r, C);
	return s.style ??= api.declarations({
		text: () => declText(s.decls),
		setText: v => {
			const toks = tokenize(v);
			s.decls = declarations(toks, 0, toks.length, matching(toks), valid, { nested: false, ns: new Map() });
			changed(r);
		},
		map: () => new Map(s.decls),
		setMap: m => {
			s.decls = m;
			changed(r);
		},
		props: valid === propertyValid || valid === keyframeValid,
		noImportant: valid === keyframeValid,
		valid: (p, v) => valid(p, v, ''),
	});
}

class CSSStyleRule extends CSSRule {
	constructor() { illegal('CSSStyleRule'); }
	get selectorText() { return of(this, CSSStyleRule).sel; }
	set selectorText(v) {
		const s = of(this, CSSStyleRule);
		const toks = tokenize(String(v)), sel = selector(toks, 0, toks.length, matching(toks));
		if (!validSelector(sel, cxOf(s).nested && !!s.parent, cxOf(s).ns)) return;
		s.sel = sel;
		changed(this);
	}
	get style() { return styleOf(this, CSSStyleRule); }
	set style(v) { this.style.cssText = v; }
	get styleMap() {
		const s = of(this, CSSStyleRule);
		return shared.typedomModule().ruleStyleMap(this, () => new Map(s.decls), m => {
			s.decls = m;
			changed(this);
		});
	}
	get cssRules() { return listOf(of(this, CSSStyleRule)); }
	insertRule(rule, index = 0) { return groupInsert(this, arguments, 'CSSStyleRule'); }
	deleteRule(index) { groupDelete(this, arguments, 'CSSStyleRule'); }
}
class CSSNestedDeclarations extends CSSRule {
	constructor() { illegal('CSSNestedDeclarations'); }
	get style() { return styleOf(this, CSSNestedDeclarations); }
	set style(v) { this.style.cssText = v; }
}
class CSSPageRule extends CSSGroupingRule {
	constructor() { illegal('CSSPageRule'); }
	get selectorText() { return of(this, CSSPageRule).sel; }
	set selectorText(v) {
		of(this, CSSPageRule).sel = String(v).trim().replace(/\s+/g, ' ');
		changed(this);
	}
	get style() { return styleOf(this, CSSPageRule, anyDescriptor); }
	set style(v) { this.style.cssText = v; }
	get cssRules() { return listOf(of(this, CSSPageRule)); }
}
class CSSMarginRule extends CSSRule {
	constructor() { illegal('CSSMarginRule'); }
	get name() { return of(this, CSSMarginRule).name; }
	get style() { return styleOf(this, CSSMarginRule, anyDescriptor); }
}
class CSSFontFaceRule extends CSSRule {
	constructor() { illegal('CSSFontFaceRule'); }
	get style() { return styleOf(this, CSSFontFaceRule, anyDescriptor); }
	set style(v) { this.style.cssText = v; }
}
class CSSPositionTryRule extends CSSRule {
	constructor() { illegal('CSSPositionTryRule'); }
	get name() { return of(this, CSSPositionTryRule).name; }
	get style() { return styleOf(this, CSSPositionTryRule); }
	set style(v) { this.style.cssText = v; }
}
class CSSFunctionDeclarations extends CSSRule {
	constructor() { illegal('CSSFunctionDeclarations'); }
	get style() { return styleOf(this, CSSFunctionDeclarations); }
}
const descriptor = (r, C, k) => of(r, C).decls.get(k)?.value ?? '';
class CSSPropertyRule extends CSSRule {
	constructor() { illegal('CSSPropertyRule'); }
	get name() { return of(this, CSSPropertyRule).name; }
	get syntax() { return descriptor(this, CSSPropertyRule, 'syntax'); }
	get inherits() { return descriptor(this, CSSPropertyRule, 'inherits').toLowerCase() === 'true'; }
	get initialValue() { return of(this, CSSPropertyRule).decls.get('initial-value')?.value ?? null; }
}
class CSSCounterStyleRule extends CSSRule {
	constructor() { illegal('CSSCounterStyleRule'); }
	get name() { return of(this, CSSCounterStyleRule).name; }
	set name(v) {
		of(this, CSSCounterStyleRule).name = String(v);
		changed(this);
	}
}
for (const k of ['system', 'symbols', 'additiveSymbols', 'negative', 'prefix', 'suffix', 'range', 'pad', 'speakAs', 'fallback']) {
	const d = k.replace(/[A-Z]/g, c => '-' + c.toLowerCase());
	Object.defineProperty(CSSCounterStyleRule.prototype, k, {
		configurable: true,
		...api.accessors({
			get [k]() { return descriptor(this, CSSCounterStyleRule, d); },
			set [k](v) {
				const s = of(this, CSSCounterStyleRule);
				s.decls.set(d, { value: String(v), important: '' });
				changed(this);
			},
		}),
	});
}
class CSSFontPaletteValuesRule extends CSSRule {
	constructor() { illegal('CSSFontPaletteValuesRule'); }
	get name() { return of(this, CSSFontPaletteValuesRule).name; }
	get fontFamily() { return descriptor(this, CSSFontPaletteValuesRule, 'font-family'); }
	get basePalette() { return descriptor(this, CSSFontPaletteValuesRule, 'base-palette'); }
	get overrideColors() { return descriptor(this, CSSFontPaletteValuesRule, 'override-colors'); }
}
class CSSFontFeatureValuesRule extends CSSRule {
	constructor() { illegal('CSSFontFeatureValuesRule'); }
	get fontFamily() { return of(this, CSSFontFeatureValuesRule).name; }
}
class CSSViewTransitionRule extends CSSRule {
	constructor() { illegal('CSSViewTransitionRule'); }
	get navigation() { return descriptor(this, CSSViewTransitionRule, 'navigation'); }
	get types() { return Object.freeze(descriptor(this, CSSViewTransitionRule, 'types').split(/\s+/).filter(Boolean)); }
}
class CSSLayerStatementRule extends CSSRule {
	constructor() { illegal('CSSLayerStatementRule'); }
	get nameList() { return Object.freeze([...of(this, CSSLayerStatementRule).names]); }
}
class CSSNamespaceRule extends CSSRule {
	constructor() { illegal('CSSNamespaceRule'); }
	get namespaceURI() { return of(this, CSSNamespaceRule).uri; }
	get prefix() { return of(this, CSSNamespaceRule).prefix; }
}
class CSSImportRule extends CSSRule {
	constructor() { illegal('CSSImportRule'); }
	get href() { return of(this, CSSImportRule).href; }
	get media() {
		const s = of(this, CSSImportRule);
		return s.mediaList ??= new MediaList(made, s.media.join(', '), () => {
			s.media = mediaQueries(s.mediaList.mediaText);
			changed(this);
		});
	}
	get layerName() { return of(this, CSSImportRule).layer; }
	get supportsText() { return of(this, CSSImportRule).supports; }
	get styleSheet() {
		const s = of(this, CSSImportRule);
		if (s.imported === undefined) {
			s.imported = null;
			let top = s;
			while (top.parent) top = st.get(top.parent);
			const parent = top.sheet;
			let url;
			try { url = new g.URL(s.href, parent ? base(state(parent)) : document.baseURI).href; } catch { return null; }
			const o = parent && sheetOwners.get(parent);
			const f = H.sheetFile(url, o ? api.ref(o) : 0);
			if (!f) return null;
			const sheet = new g.CSSStyleSheet();
			S.constructedIn.delete(sheet);
			sheetSources.set(sheet, 0);
			const x = state(sheet);
			Object.assign(x, { href: url, clean: f[1], ownerRule: this, parent, constructed: false });
			adopt(x, parseSheet(f[0], x));
			s.imported = sheet;
		}
		return s.imported;
	}
}
class CSSKeyframeRule extends CSSRule {
	constructor() { illegal('CSSKeyframeRule'); }
	get keyText() { return of(this, CSSKeyframeRule).key; }
	set keyText(v) {
		const s = of(this, CSSKeyframeRule), toks = tokenize(String(v)), k = keyText(toks, 0, toks.length);
		if (k === null) throw new DOMException(`Failed to set the 'keyText' property on 'CSSKeyframeRule': The key '${v}' is invalid and cannot be parsed`, 'SyntaxError');
		s.key = k;
		changed(this);
	}
	get style() { return styleOf(this, CSSKeyframeRule, keyframeValid); }
	set style(v) { this.style.cssText = v; }
}
const keyOf = k => {
	const toks = tokenize(String(k));
	return keyText(toks, 0, toks.length);
};
class CSSKeyframesRule extends CSSRule {
	constructor() { illegal('CSSKeyframesRule'); }
	get name() { return of(this, CSSKeyframesRule).name; }
	set name(v) {
		of(this, CSSKeyframesRule).name = String(v);
		changed(this);
	}
	get cssRules() { return listOf(of(this, CSSKeyframesRule), 'frames'); }
	get length() { return of(this, CSSKeyframesRule).frames.length; }
	appendRule(rule) {
		const s = of(this, CSSKeyframesRule);
		need(arguments, 1, 'CSSKeyframesRule', 'appendRule');
		const toks = tokenize(String(rule)), m = matching(toks), [a, b] = trim(toks, 0, toks.length);
		let k = a;
		while (k < b && toks[k].t !== '{') k++;
		if (k >= b || trim(toks, m[k] + 1, b)[0] < b) return;
		const key = keyText(toks, a, k);
		if (key === null) return;
		const f = ruleOf(CSSKeyframeRule, { kind: 'keyframe', key, decls: declarations(toks, k + 1, m[k], m, keyframeValid, {}), src: null, parent: this });
		s.frames.push(f);
		changed(this);
	}
	deleteRule(select) {
		const s = of(this, CSSKeyframesRule);
		need(arguments, 1, 'CSSKeyframesRule', 'deleteRule');
		const k = keyOf(select);
		for (let i = s.frames.length - 1; i >= 0; i--)
			if (k !== null && st.get(s.frames[i]).key === k) {
				st.get(s.frames.splice(i, 1)[0]).parent = null;
				changed(this);
				return;
			}
	}
	findRule(select) {
		const s = of(this, CSSKeyframesRule);
		need(arguments, 1, 'CSSKeyframesRule', 'findRule');
		const k = keyOf(select);
		for (let i = s.frames.length - 1; i >= 0; i--) if (k !== null && st.get(s.frames[i]).key === k) return s.frames[i];
		return null;
	}
}
groupKinds = { media: CSSMediaRule, supports: CSSSupportsRule, container: CSSContainerRule, 'starting-style': CSSStartingStyleRule, scope: CSSScopeRule };
descriptorKinds = { 'font-face': CSSFontFaceRule, property: CSSPropertyRule, 'counter-style': CSSCounterStyleRule, 'font-palette-values': CSSFontPaletteValuesRule, 'view-transition': CSSViewTransitionRule };

// A keyframes rule is indexed by its keyframes, as a CSSRuleList is.
const keyframesProto = CSSKeyframesRule.prototype;
Object.defineProperty(keyframesProto, Symbol.iterator, { configurable: true, writable: true, value: function* () { yield* of(this, CSSKeyframesRule).frames; } });

// ── the sheet's members, which web.js's CSSStyleSheet calls ─────────────

return {
	CSSRule, CSSRuleList, CSSGroupingRule, CSSConditionRule, CSSMediaRule, CSSSupportsRule, CSSContainerRule,
	CSSLayerBlockRule, CSSScopeRule, CSSStartingStyleRule, CSSFunctionRule, CSSStyleRule, CSSNestedDeclarations,
	CSSPageRule, CSSMarginRule, CSSFontFaceRule, CSSPositionTryRule, CSSFunctionDeclarations, CSSPropertyRule,
	CSSCounterStyleRule, CSSFontPaletteValuesRule, CSSFontFeatureValuesRule, CSSViewTransitionRule,
	CSSLayerStatementRule, CSSNamespaceRule, CSSImportRule, CSSKeyframeRule, CSSKeyframesRule,
	cssRules(sheet, what) {
		const s = cssomOf(sheet);
		access(s, `Failed to read the '${what}' property from 'CSSStyleSheet': Cannot access rules`);
		return listOf(s);
	},
	insertRule: sheetInsert,
	deleteRule: sheetDelete,
	addRule(sheet, args) {
		const s = cssomOf(sheet);
		const sel = String(args[0]), style = args.length > 1 ? String(args[1]) : 'undefined';
		const at = args.length > 2 && args[2] !== undefined ? Number(args[2]) : s.rules.length;
		sheetInsert(sheet, [`${sel} { ${style} }`, at], 'addRule');
		return -1;
	},
	replaceSync(sheet, args) {
		const s = cssomOf(sheet);
		need(args, 1, 'CSSStyleSheet', 'replaceSync');
		if (!s.constructed) throw new DOMException("Failed to execute 'replaceSync' on 'CSSStyleSheet': Can't call replaceSync on non-constructed CSSStyleSheets.", 'NotAllowedError');
		adopt(s, parseSheet(String(args[0]), s, true));
		pushConstructed(s);
	},
	replace(sheet, args) {
		try {
			const s = cssomOf(sheet);
			need(args, 1, 'CSSStyleSheet', 'replace');
			if (!s.constructed) throw new DOMException("Failed to execute 'replace' on 'CSSStyleSheet': Can't call replace on non-constructed CSSStyleSheets.", 'NotAllowedError');
			adopt(s, parseSheet(String(args[0]), s, true));
			pushConstructed(s);
			return Promise.resolve(sheet);
		} catch (e) {
			return Promise.reject(e);
		}
	},
	setDisabled(sheet, v) {
		sheetDisabled.set(sheet, v);
		const s = sheets.get(sheet);
		const o = sheetOwners.get(sheet);
		if (!o) return pushConstructed(state(sheet));
		if (s?.synced) sync(s);
		else H.sheetSet(api.ref(o), sheetSources.get(sheet), null, 0, v);
	},
	hrefOf: sheet => sheets.get(sheet)?.href ?? null,
	mediaOf: sheet => {
		const s = cssomOf(sheet);
		return s.media ??= new MediaList(made, S.sheetMedia?.get(sheet) ?? '', () => pushConstructed(s));
	},
	pushConstructed: sheet => pushConstructed(state(sheet)),
	parentOf: sheet => sheets.get(sheet)?.parent ?? null,
	ownerRuleOf: sheet => sheets.get(sheet)?.ownerRule ?? null,
};
})
