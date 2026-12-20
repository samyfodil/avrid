// The Web Animations API: animations, keyframe effects and the document's
// timeline, timed here as the spec has them, in seconds as Chrome keeps
// them, the Go side applying each effect's keyframes to its target at the
// progress worked out here.
(function (h, g, api, shared) {
'use strict';
const H = api.host;
const { DOMException, EventTarget, Element, Document, needs, illegal } = api;
const made = Symbol();
const sec = ms => ms / 1000;
const fail = (op, msg) => new TypeError(`Failed to ${op}: ${msg}`);
const invalid = (op, msg) => new DOMException(`Failed to ${op}: ${msg}`, 'InvalidStateError');
const abortError = () => new DOMException('The user aborted a request.', 'AbortError');

// ── easing ──────────────────────────────────────────────────────────────

const keywords = { linear: [0, 0, 1, 1], ease: [0.25, 0.1, 0.25, 1], 'ease-in': [0.42, 0, 1, 1], 'ease-out': [0, 0, 0.58, 1],
	'ease-in-out': [0.42, 0, 0.58, 1] };
const linearEasing = { text: 'linear', bez: keywords.linear };
const num = s => /^[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?$/.test(s) ? Number(s) : NaN;
const positions = ['start', 'end', 'jump-start', 'jump-end', 'jump-none', 'jump-both'];

// parseEasing is easing function s parsed, its text as Chrome serializes
// it, or null if it is not one.
function parseEasing(s) {
	const k = String(s).trim().toLowerCase();
	if (Object.hasOwn(keywords, k)) return { text: k, bez: keywords[k] };
	if (k === 'step-start') return { text: 'steps(1, start)', steps: 1, jump: 'start' };
	if (k === 'step-end') return { text: 'steps(1)', steps: 1, jump: 'end' };
	const m = /^([a-z-]+)\(([^()]*)\)$/.exec(k);
	if (!m) return null;
	const args = m[2].split(',').map(x => x.trim());
	switch (m[1]) {
	case 'cubic-bezier': {
		const p = args.map(num);
		if (p.length !== 4 || p.some(Number.isNaN) || p[0] < 0 || p[0] > 1 || p[2] < 0 || p[2] > 1) return null;
		return { text: `cubic-bezier(${p.join(', ')})`, bez: p };
	}
	case 'steps': {
		const pos = args.length === 2 ? args[1] : 'end';
		if (args.length > 2 || !/^[+-]?\d+$/.test(args[0]) || !positions.includes(pos)) return null;
		const n = Number(args[0]);
		if (n < (pos === 'jump-none' ? 2 : 1)) return null;
		const end = pos === 'end' || pos === 'jump-end';
		const jump = end ? 'end' : pos === 'start' ? 'start' : pos.slice(5);
		return { text: end ? `steps(${n})` : `steps(${n}, ${pos})`, steps: n, jump };
	}
	case 'linear':
		return parseLinear(args);
	}
	return null;
}

// parseLinear is the linear() easing function of stops args, its points
// each [output, input] with the inputs the spec fills in.
function parseLinear(args) {
	const pts = [];
	for (const a of args) {
		let out = null;
		const ins = [];
		for (const p of a.split(/\s+/)) {
			if (p.endsWith('%')) {
				const x = num(p.slice(0, -1));
				if (Number.isNaN(x)) return null;
				ins.push(x / 100);
			} else {
				if (out !== null || Number.isNaN(out = num(p))) return null;
			}
		}
		if (out === null || ins.length > 2) return null;
		if (!ins.length) pts.push([out, null]);
		for (const i of ins) pts.push([out, i]);
	}
	if (args.length < 2) return null;
	pts[0][1] ??= 0;
	pts.at(-1)[1] ??= 1;
	let top = -Infinity;
	for (const p of pts) if (p[1] !== null) p[1] = top = Math.max(p[1], top);
	for (let i = 1, prev = 0; i < pts.length; i++) {
		if (pts[i][1] === null) continue;
		for (let j = prev + 1; j < i; j++) pts[j][1] = pts[prev][1] + (pts[i][1] - pts[prev][1]) * (j - prev) / (i - prev);
		prev = i;
	}
	return { text: `linear(${args.join(', ')})`, lin: pts };
}

function bezier([x1, y1, x2, y2], x) {
	if (x1 === y1 && x2 === y2) return x;
	if (x < 0) return x * (x1 > 0 ? y1 / x1 : y1 === 0 && x2 > 0 ? y2 / x2 : 0);
	if (x > 1) return 1 + (x - 1) * (x2 < 1 ? (y2 - 1) / (x2 - 1) : y2 === 1 && x1 < 1 ? (y1 - 1) / (x1 - 1) : 0);
	const bx = t => ((1 - 3 * x2 + 3 * x1) * t + (3 * x2 - 6 * x1)) * t * t + 3 * x1 * t;
	const by = t => ((1 - 3 * y2 + 3 * y1) * t + (3 * y2 - 6 * y1)) * t * t + 3 * y1 * t;
	const dx = t => (3 * (1 - 3 * x2 + 3 * x1) * t + 2 * (3 * x2 - 6 * x1)) * t + 3 * x1;
	let t = x;
	for (let i = 0; i < 8; i++) {
		const f = bx(t) - x;
		if (Math.abs(f) < 1e-7) return by(t);
		const d = dx(t);
		if (Math.abs(d) < 1e-6) break;
		t -= f / d;
	}
	let lo = 0, hi = 1;
	t = x;
	for (let i = 0; i < 64; i++) {
		const v = bx(t);
		if (Math.abs(v - x) < 1e-7) break;
		if (v < x) lo = t;
		else hi = t;
		t = (lo + hi) / 2;
	}
	return by(t);
}

// ease is easing e at input progress x, before set as the spec's before
// flag is, which steps take.
function ease(e, x, before) {
	if (e.steps) {
		const n = e.steps;
		let step = Math.floor(x * n);
		if (e.jump === 'start' || e.jump === 'both') step++;
		if (before && (x * n) % 1 === 0) step--;
		if (x >= 0 && step < 0) step = 0;
		const jumps = e.jump === 'none' ? n - 1 : e.jump === 'both' ? n + 1 : n;
		if (x <= 1 && step > jumps) step = jumps;
		return step / jumps;
	}
	if (e.lin) {
		const p = e.lin;
		let a, b;
		if (x < p[0][1]) [a, b] = [p[0], p[1]];
		else if (x >= p.at(-1)[1]) [a, b] = [p.at(-2), p.at(-1)];
		else {
			let i = 0;
			while (i + 2 < p.length && p[i + 1][1] <= x) i++;
			[a, b] = [p[i], p[i + 1]];
		}
		return a[1] === b[1] ? b[0] : a[0] + (b[0] - a[0]) * (x - a[1]) / (b[1] - a[1]);
	}
	return bezier(e.bez, x);
}

// ── timing ──────────────────────────────────────────────────────────────

const fills = ['none', 'forwards', 'backwards', 'both', 'auto'];
const directions = ['normal', 'reverse', 'alternate', 'alternate-reverse'];
const composites = ['replace', 'add', 'accumulate'];

const defaultTiming = () => ({ delay: 0, direction: 'normal', duration: 'auto', easing: linearEasing, endDelay: 0, fill: 'auto',
	iterationStart: 0, iterations: 1 });

function enumIn(v, member, type, values, op, dict) {
	const s = String(v);
	if (!values.includes(s)) throw fail(op, `Failed to read the '${member}' property from '${dict}': The provided value '${s}' is not a valid enum value of type ${type}.`);
	return s;
}
function finiteIn(v, member, op, dict) {
	const x = Number(v);
	if (!Number.isFinite(x)) throw fail(op, `Failed to read the '${member}' property from '${dict}': The provided double value is non-finite.`);
	return x;
}

// readTiming is the members dictionary o of type dict gives, read in the
// order WebIDL reads them and checked, its times in seconds.
function readTiming(o, op, dict) {
	const t = {};
	if (o == null) return t;
	if (typeof o !== 'object' && typeof o !== 'function') throw fail(op, `The provided value is not of type '${dict}'.`);
	let v;
	if ((v = o.delay) !== undefined) t.delay = finiteIn(v, 'delay', op, dict);
	if ((v = o.direction) !== undefined) t.direction = enumIn(v, 'direction', 'PlaybackDirection', directions, op, dict);
	if ((v = o.duration) !== undefined) t.duration = typeof v === 'number' ? v : String(v);
	if ((v = o.easing) !== undefined) t.easing = String(v);
	if ((v = o.endDelay) !== undefined) t.endDelay = finiteIn(v, 'endDelay', op, dict);
	if ((v = o.fill) !== undefined) t.fill = enumIn(v, 'fill', 'FillMode', fills, op, dict);
	if ((v = o.iterationStart) !== undefined) t.iterationStart = finiteIn(v, 'iterationStart', op, dict);
	if ((v = o.iterations) !== undefined) t.iterations = Number(v);
	return t;
}

// checkTiming checks timing members t, as Chrome does once it has read
// them, putting them in seconds and their easing parsed.
function checkTiming(t, op) {
	if (t.iterationStart < 0) throw fail(op, 'iterationStart must be non-negative');
	if (Number.isNaN(t.iterations) || t.iterations < 0) throw fail(op, 'iterationCount must be non-negative');
	if ('duration' in t && (typeof t.duration === 'string' ? t.duration !== 'auto' : Number.isNaN(t.duration) || t.duration < 0))
		throw fail(op, 'duration must be non-negative or auto');
	if ('easing' in t) {
		const e = parseEasing(t.easing);
		if (!e) throw fail(op, `'${t.easing}' is not a valid value for easing`);
		t.easing = e;
	}
	if ('delay' in t) t.delay = sec(t.delay);
	if ('endDelay' in t) t.endDelay = sec(t.endDelay);
	if (typeof t.duration === 'number') t.duration = sec(t.duration);
	return t;
}

// readOptions is the timing and other options of an effect, options o:
// a duration or a dictionary, with an animation's id and timeline if anim.
function readOptions(o, op, anim) {
	const out = { timing: defaultTiming(), composite: 'replace', pseudo: null, id: '', timeline: undefined };
	if (o != null && typeof o !== 'object' && typeof o !== 'function') {
		const d = Number(o);
		if (Number.isNaN(d) || d < 0) throw fail(op, 'duration must be non-negative or auto');
		out.timing.duration = sec(d);
		return out;
	}
	const dict = anim ? 'KeyframeAnimationOptions' : 'KeyframeEffectOptions';
	const t = readTiming(o, op, 'EffectTiming');
	if (o != null) {
		let v;
		if ((v = o.composite) !== undefined) out.composite = enumIn(v, 'composite', 'CompositeOperation', composites, op, dict);
		if (anim && (v = o.id) !== undefined) out.id = String(v);
		if ((v = o.pseudoElement) !== undefined) out.pseudo = pseudoOf(v, op);
		if (anim && (v = o.timeline) !== undefined) {
			if (v !== null && !T.has(v)) throw fail(op, `Failed to read the 'timeline' property from '${dict}': Failed to convert value to 'AnimationTimeline'.`);
			out.timeline = v;
		}
	}
	Object.assign(out.timing, checkTiming(t, op));
	return out;
}

function pseudoOf(v, op) {
	if (v === null) return null;
	const s = String(v);
	if (!/^::?[a-z-]+$/i.test(s)) throw new DOMException(`Failed to ${op}: A valid pseudo-selector must be null or start with ::.`, 'SyntaxError');
	return s.startsWith('::') ? s : ':' + s;
}

// endOf is the end time of an effect timed t.
function endOf(t) {
	const dur = t.duration === 'auto' ? 0 : t.duration;
	const active = dur === 0 || t.iterations === 0 ? 0 : dur * t.iterations;
	return Math.max(t.delay + active + t.endDelay, 0);
}

// timeAt is where effect es is at its animation's current time: its
// phase, active duration, end, local and active times, iteration and
// progress, the iteration progress its easing transformed.
function timeAt(es) {
	const t = es.timing;
	const dur = t.duration === 'auto' ? 0 : t.duration;
	const active = dur === 0 || t.iterations === 0 ? 0 : dur * t.iterations;
	const end = Math.max(t.delay + active + t.endDelay, 0);
	const s = es.anim;
	const local = s ? currentTime(s) : null;
	const out = { phase: 'idle', active, end, local, at: null, iteration: null, progress: null };
	if (local == null) return out;
	const backwards = s.rate < 0;
	const before = Math.max(Math.min(t.delay, end), 0), after = Math.max(Math.min(t.delay + active, end), 0);
	const phase = out.phase = local < before || backwards && local === before ? 'before' :
		local > after || !backwards && local === after ? 'after' : 'active';
	const fill = t.fill === 'auto' ? 'none' : t.fill;
	let at = null;
	if (phase === 'before') {
		if (fill === 'backwards' || fill === 'both') at = Math.max(local - t.delay, 0);
	} else if (phase === 'active') at = local - t.delay;
	else if (fill === 'forwards' || fill === 'both') at = Math.max(Math.min(local - t.delay, active), 0);
	if (at == null) return out;
	out.at = at;
	const overall = (dur === 0 ? phase === 'before' ? 0 : t.iterations : at / dur) + t.iterationStart;
	let simple = overall === Infinity ? t.iterationStart % 1 : overall % 1;
	if (simple === 0 && phase !== 'before' && at === active && t.iterations !== 0) simple = 1;
	const iteration = out.iteration = phase === 'after' && t.iterations === Infinity ? Infinity :
		simple === 1 ? Math.floor(overall) - 1 : Math.floor(overall);
	let forwards = t.direction === 'normal';
	if (t.direction === 'alternate' || t.direction === 'alternate-reverse') {
		const d = t.direction === 'alternate-reverse' ? iteration + 1 : iteration;
		forwards = d === Infinity || d % 2 === 0;
	}
	const directed = forwards ? simple : 1 - simple;
	out.progress = ease(t.easing, directed, phase === 'before' && forwards || phase === 'after' && !forwards);
	return out;
}

const timingOut = t => ({ delay: t.delay * 1000, direction: t.direction, duration: t.duration === 'auto' ? 'auto' : t.duration * 1000,
	easing: t.easing.text, endDelay: t.endDelay * 1000, fill: t.fill, iterationStart: t.iterationStart, iterations: t.iterations });

// ── keyframes ───────────────────────────────────────────────────────────

const unanimatable = /^(?:animation|transition|container|scroll-timeline|view-timeline)(?:-.*)?$|^(?:contain|direction|unicode-bidi|will-change|writing-mode|text-orientation|text-combine-upright|timeline-scope|all|-webkit-writing-mode|-webkit-text-orientation)$/;

// cssProperty is the CSS property keyframe member key animates, as
// Chrome reads keyframes, or null if it animates none.
function cssProperty(key) {
	if (key.startsWith('--')) return key.length > 2 ? key : null;
	if (key === 'cssFloat') return 'float';
	if (key === 'cssOffset') return H.isProperty('offset') ? 'offset' : null;
	if (!/^[a-z][a-zA-Z0-9]*$/.test(key) || key === 'float' || key === 'offset' || key === 'easing' || key === 'composite') return null;
	let name = key.replace(/[A-Z]/g, c => '-' + c.toLowerCase());
	if (name.startsWith('webkit-')) name = '-' + name;
	if (name.startsWith('-webkit-') && H.isProperty(name.slice(8))) name = name.slice(8);
	return H.isProperty(name) && !unanimatable.test(name) ? name : null;
}

// idlName is the keyframe member that animates CSS property name.
const idlName = name => name.startsWith('--') ? name : name === 'float' ? 'cssFloat' : name === 'offset' ? 'cssOffset' :
	name.replace(/^-webkit-/, 'webkit-').replace(/-([a-z])/g, (_, c) => c.toUpperCase());

const isSequence = v => v != null && typeof v === 'object' && typeof v[Symbol.iterator] === 'function';

// readProps is the properties keyframe k animates and their values, a
// list of them if lists, in the order of their members' names.
function readProps(k, lists) {
	const names = [];
	for (const key of Object.keys(k)) {
		const css = cssProperty(key);
		if (css) names.push([key, css]);
	}
	names.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0);
	return names.map(([key, css]) => {
		const v = k[key];
		return [css, lists ? isSequence(v) ? Array.from(v, String) : [String(v)] : String(v)];
	});
}

const valid = (css, v) => css.startsWith('--') || H.supportsDecl(css, v);

// processKeyframes is the keyframes of keyframes argument input, as the
// spec processes them: each {offset, computed, easing, ease, composite,
// props}, props [property, value] pairs.
function processKeyframes(input, op) {
	if (input == null) return [];
	if (typeof input !== 'object' && typeof input !== 'function') throw fail(op, "The provided value is not of type 'object'.");
	let list;
	let given = true;
	const iter = input[Symbol.iterator];
	let unused = [];
	if (iter != null) {
		if (typeof iter !== 'function') throw fail(op, 'The object must have a callable @@iterator property.');
		list = [];
		for (const k of { [Symbol.iterator]: () => iter.call(input) }) {
			if (k != null && typeof k !== 'object' && typeof k !== 'function') throw fail(op, 'Keyframes must be objects.');
			const kf = { offset: null, computed: null, easing: 'linear', composite: 'auto', props: [] };
			if (k != null) {
				let v;
				if ((v = k.composite) !== undefined) kf.composite = enumIn(v, 'composite', 'CompositeOperationOrAuto', [...composites, 'auto'], op, 'BaseKeyframe');
				if ((v = k.easing) !== undefined) kf.easing = String(v);
				if ((v = k.offset) != null) kf.offset = finiteIn(v, 'offset', op, 'BaseKeyframe');
				kf.props = readProps(k, false).filter(([css, v]) => valid(css, v));
			}
			list.push(kf);
		}
	} else {
		const listOf = (v, conv) => v === undefined ? [] : isSequence(v) ? Array.from(v, conv) : [conv(v)];
		const dict = 'BasePropertyIndexedKeyframe';
		const comp = listOf(input.composite, v => enumIn(v, 'composite', 'CompositeOperationOrAuto', [...composites, 'auto'], op, dict));
		const eas = listOf(input.easing, String);
		const off = listOf(input.offset, v => v == null ? null : finiteIn(v, 'offset', op, dict));
		const frames = new Map();
		for (const [css, vals] of readProps(input, true)) {
			vals.forEach((v, i) => {
				const at = vals.length === 1 ? 1 : i / (vals.length - 1);
				let kf = frames.get(at);
				if (!kf) frames.set(at, kf = { offset: null, computed: at, easing: 'linear', composite: 'auto', props: [] });
				if (valid(css, v)) kf.props.push([css, v]);
			});
		}
		list = [...frames.values()].sort((a, b) => a.computed - b.computed);
		given = off.some(o => o != null);
		off.forEach((o, i) => { if (i < list.length) list[i].offset = o; });
		if (eas.length) list.forEach((k, i) => { k.easing = eas[i % eas.length]; });
		unused = eas.slice(list.length);
		if (comp.length) list.forEach((k, i) => { k.composite = comp[i % comp.length]; });
	}
	let last = -Infinity;
	for (const k of list) {
		if (k.offset == null) continue;
		if (k.offset < last) throw fail(op, 'Offsets must be monotonically non-decreasing.');
		last = k.offset;
	}
	if (list.some(k => k.offset != null && (k.offset < 0 || k.offset > 1))) throw fail(op, 'Offsets must be null or in the range [0,1].');
	for (const k of list) {
		const e = parseEasing(k.easing);
		if (!e) throw fail(op, `'${k.easing}' is not a valid value for easing`);
		k.ease = e;
		k.easing = e.text;
	}
	for (const s of unused) if (!parseEasing(s)) throw fail(op, `'${s}' is not a valid value for easing`);
	if (given) computeOffsets(list);
	return list;
}

// computeOffsets gives keyframes list their computed offsets: their own,
// those at the ends 0 and 1, and the others spaced evenly between.
function computeOffsets(list) {
	const n = list.length;
	for (const k of list) k.computed = k.offset;
	if (n > 1 && list[0].computed == null) list[0].computed = 0;
	if (n && list[n - 1].computed == null) list[n - 1].computed = 1;
	for (let i = 1, prev = 0; i < n; i++) {
		if (list[i].computed == null) continue;
		const a = list[prev].computed, b = list[i].computed;
		for (let j = prev + 1; j < i; j++) list[j].computed = a + (b - a) * (j - prev) / (i - prev);
		prev = i;
	}
}

const keyframesOut = frames => frames.map(k => {
	const o = { offset: k.offset, easing: k.easing, composite: k.composite };
	for (const [css, v] of k.props) o[idlName(css)] = v;
	o.computedOffset = k.computed;
	return o;
});

// ── the timeline ────────────────────────────────────────────────────────

// T holds each timeline's document and origin, in seconds.
const T = new WeakMap();
const timelines = new WeakMap();
const document = api.document;

// timelineTime is timeline tl's time, in seconds, null if it is inactive:
// the time of the task or frame running, as the document's is.
function timelineTime(tl) {
	const t = tl && T.get(tl);
	if (!t || t.doc !== document) return null;
	return sec(h.timelineTime()) - t.origin;
}

class AnimationTimeline {
	constructor(key = undefined) {
		if (key !== made) illegal('AnimationTimeline');
	}
	get currentTime() {
		if (!T.has(this)) throw new TypeError('Illegal invocation');
		const t = timelineTime(this);
		return t == null ? null : t * 1000;
	}
	get duration() {
		if (!T.has(this)) throw new TypeError('Illegal invocation');
		return null;
	}
}

class DocumentTimeline extends AnimationTimeline {
	constructor(options = undefined) {
		super(made);
		let origin = 0;
		if (options != null) {
			if (typeof options !== 'object' && typeof options !== 'function') throw fail("construct 'DocumentTimeline'", "The provided value is not of type 'DocumentTimelineOptions'.");
			if (options.originTime !== undefined) origin = finiteIn(options.originTime, 'originTime', "construct 'DocumentTimeline'", 'DocumentTimelineOptions');
		}
		T.set(this, { doc: document, origin: sec(origin) });
	}
}

function timelineOf(doc) {
	let tl = timelines.get(doc);
	if (!tl) {
		tl = new DocumentTimeline();
		T.get(tl).doc = doc;
		timelines.set(doc, tl);
	}
	return tl;
}

// ── animations ──────────────────────────────────────────────────────────

// A holds the state of each animation, E of each effect.
const A = new WeakMap();
const E = new WeakMap();
const stateOf = (o, m) => {
	const s = m.get(o);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};
let seq = 0, effectIds = 0;

const pending = () => {
	const d = { pending: true };
	d.p = new Promise((y, n) => { d.resolve = y; d.reject = n; });
	return d;
};
const resolved = v => ({ pending: false, p: Promise.resolve(v), resolve() {}, reject() {} });

const tlTime = s => timelineTime(s.timeline);
const effRate = s => s.pendingRate ?? s.rate;
const effectEnd = s => s.effect ? endOf(s.effect.timing) : 0;

function currentTime(s) {
	if (s.hold != null) return s.hold;
	const tt = tlTime(s);
	return tt == null || s.start == null ? null : (tt - s.start) * s.rate;
}

function playState(s) {
	const ct = currentTime(s);
	const busy = s.pendingPlay || s.pendingPause;
	if (ct == null && s.start == null && !busy) return 'idle';
	if (s.pendingPause || s.start == null && !s.pendingPlay) return 'paused';
	const r = effRate(s);
	if (ct != null && (r > 0 && ct >= effectEnd(s) || r < 0 && ct <= 0)) return 'finished';
	return 'running';
}

function applyRate(s) {
	if (s.pendingRate != null) {
		s.rate = s.pendingRate;
		s.pendingRate = null;
	}
}

function resolveReady(s) {
	if (s.ready.pending) {
		s.ready.pending = false;
		s.ready.resolve(s.anim);
	}
}

function silentlySetCurrent(s, t) {
	if (t == null) {
		if (currentTime(s) != null) throw new TypeError("Failed to set the 'currentTime' property on 'Animation': currentTime may not be changed from resolved to unresolved");
		return;
	}
	const tt = tlTime(s);
	if (s.hold != null || s.start == null || tt == null || s.rate === 0) s.hold = t;
	else s.start = tt - t / s.rate;
	if (tt == null) s.start = null;
	s.prev = null;
}

function setCurrent(s, t) {
	silentlySetCurrent(s, t);
	if (s.pendingPause) {
		s.hold = t;
		applyRate(s);
		s.start = null;
		s.pendingPause = false;
		resolveReady(s);
	}
	updateFinished(s, true, false);
}

function setStart(s, t) {
	const tt = tlTime(s);
	if (tt == null && t != null) s.hold = null;
	const prev = currentTime(s);
	applyRate(s);
	s.start = t;
	if (t == null) s.hold = prev;
	else if (s.rate !== 0) s.hold = null;
	if (s.pendingPlay || s.pendingPause) {
		s.pendingPlay = s.pendingPause = false;
		resolveReady(s);
	}
	updateFinished(s, true, false);
}

function play(s, autoRewind, op) {
	const abortedPause = s.pendingPause;
	let hasPendingReady = false, seek = null;
	const r = effRate(s), ct = currentTime(s), end = effectEnd(s);
	if (r > 0 && autoRewind && (ct == null || ct < 0 || ct >= end)) seek = 0;
	else if (r < 0 && autoRewind && (ct == null || ct <= 0 || ct > end)) {
		if (end === Infinity) throw invalid(op, 'Cannot play reversed Animation with infinite target effect end.');
		seek = end;
	} else if (r === 0 && ct == null) seek = 0;
	if (seek != null) {
		s.start = null;
		s.hold = seek;
	}
	if (s.hold != null) s.start = null;
	if (s.pendingPlay || s.pendingPause) {
		s.pendingPlay = s.pendingPause = false;
		hasPendingReady = true;
	}
	if (s.hold == null && seek == null && !abortedPause && s.pendingRate == null) return;
	if (!hasPendingReady) s.ready = pending();
	s.pendingPlay = true;
	updateFinished(s, false, false);
}

function pause(s, op) {
	if (s.pendingPause) return;
	let seek = null;
	if (currentTime(s) == null) {
		if (s.rate >= 0) seek = 0;
		else if ((seek = effectEnd(s)) === Infinity) throw invalid(op, 'Cannot pause, Animation has infinite target effect end.');
	}
	if (seek != null) s.hold = seek;
	let hasPendingReady = false;
	if (s.pendingPlay) {
		s.pendingPlay = false;
		hasPendingReady = true;
	}
	if (!hasPendingReady) s.ready = pending();
	s.pendingPause = true;
	updateFinished(s, false, false);
}

// runPending runs the pending play or pause task of animation s, ready at
// timeline time ready.
function runPending(s, ready) {
	if (s.pendingPlay) {
		s.pendingPlay = false;
		if (s.hold != null) {
			applyRate(s);
			s.start = s.rate === 0 ? ready : ready - s.hold / s.rate;
			if (s.rate !== 0) s.hold = null;
		} else if (s.start != null && s.pendingRate != null) {
			const match = (ready - s.start) * s.rate;
			applyRate(s);
			if (s.rate === 0) {
				s.hold = match;
				s.start = ready;
			} else s.start = ready - match / s.rate;
		}
	} else {
		s.pendingPause = false;
		if (s.start != null && s.hold == null) s.hold = (ready - s.start) * s.rate;
		applyRate(s);
		s.start = null;
	}
	resolveReady(s);
	updateFinished(s, false, false);
}

function finish(s, op) {
	const end = effectEnd(s);
	if (effRate(s) === 0) throw invalid(op, 'Cannot finish Animation with a playbackRate of 0.');
	if (effRate(s) > 0 && end === Infinity) throw invalid(op, 'Cannot finish Animation with an infinite target effect end.');
	applyRate(s);
	const limit = s.rate > 0 ? end : 0;
	silentlySetCurrent(s, limit);
	const tt = tlTime(s);
	if (s.start == null && tt != null) s.start = tt - limit / s.rate;
	if (s.pendingPause && s.start != null) {
		s.hold = null;
		s.pendingPause = false;
		resolveReady(s);
	}
	if (s.pendingPlay && s.start != null) {
		s.pendingPlay = false;
		resolveReady(s);
	}
	updateFinished(s, true, true);
}

function resetPending(s) {
	if (!s.pendingPlay && !s.pendingPause) return;
	s.pendingPlay = s.pendingPause = false;
	applyRate(s);
	const r = s.ready;
	r.pending = false;
	r.p.catch(() => {});
	r.reject(abortError());
	s.ready = resolved(s.anim);
}

function cancel(s) {
	if (playState(s) !== 'idle') {
		resetPending(s);
		const f = s.finished;
		f.p.catch(() => {});
		f.reject(abortError());
		s.finished = pending();
		const tt = tlTime(s);
		queueEvent(s, 'cancel', null, tt ?? 0);
	}
	s.hold = s.start = null;
	touch(s);
}

function setRate(s, r) {
	s.pendingRate = null;
	const prev = currentTime(s);
	s.rate = r;
	if (prev != null) setCurrent(s, prev);
	else touch(s);
}

function updateRate(s, r) {
	const was = playState(s);
	s.pendingRate = r;
	if (s.pendingPlay || s.pendingPause) return;
	if (was === 'idle' || was === 'paused' || currentTime(s) == null) {
		applyRate(s);
		touch(s);
	} else if (was === 'finished') {
		const tt = tlTime(s);
		const unconstrained = tt == null || s.start == null ? null : (tt - s.start) * s.rate;
		s.start = r === 0 || unconstrained == null ? tt : tt - unconstrained / r;
		applyRate(s);
		updateFinished(s, false, false);
	} else play(s, false, "execute 'updatePlaybackRate' on 'Animation'");
}

function updateFinished(s, didSeek, sync) {
	const tt = tlTime(s);
	const unconstrained = didSeek ? currentTime(s) : tt == null || s.start == null ? null : (tt - s.start) * s.rate;
	if (unconstrained != null && s.start != null && !s.pendingPlay && !s.pendingPause) {
		const end = effectEnd(s);
		if (s.rate > 0 && unconstrained >= end) s.hold = didSeek ? unconstrained : s.prev == null ? end : Math.max(s.prev, end);
		else if (s.rate < 0 && unconstrained <= 0) s.hold = didSeek ? unconstrained : s.prev == null ? 0 : Math.min(s.prev, 0);
		else if (s.rate !== 0 && tt != null) {
			if (didSeek && s.hold != null) s.start = tt - s.hold / s.rate;
			s.hold = null;
		}
	}
	s.prev = currentTime(s);
	const finished = playState(s) === 'finished';
	if (finished && s.finished.pending) {
		if (sync) {
			notify.delete(s);
			finishNotify(s);
		} else queueNotify(s);
	}
	if (!finished && !s.finished.pending) s.finished = pending();
	touch(s);
}

const notify = new Set();
let notifyQueued = false;
function queueNotify(s) {
	notify.add(s);
	if (!notifyQueued) {
		notifyQueued = true;
		g.queueMicrotask(flushNotify);
	}
}
function flushNotify() {
	notifyQueued = false;
	const list = [...notify];
	notify.clear();
	for (const s of list) finishNotify(s);
	flush();
}

function finishNotify(s) {
	if (playState(s) !== 'finished' || !s.finished.pending) return;
	s.finished.pending = false;
	s.finished.resolve(s.anim);
	const tt = tlTime(s);
	const end = s.start != null && s.rate !== 0 ? s.start + (s.rate > 0 ? effectEnd(s) : 0) / s.rate : tt ?? 0;
	queueEvent(s, 'finish', currentTime(s), end);
}

// events are the animation events waiting for the next frame, each at
// the timeline time it is scheduled for.
const events = [];
function queueEvent(s, type, ct, time) {
	const tt = tlTime(s);
	const Ev = api.eventClass('AnimationPlaybackEvent');
	events.push({ s, time, ev: new Ev(type, { currentTime: ct == null ? null : ct * 1000, timelineTime: tt == null ? null : tt * 1000 }) });
	h.wantAnimationFrame();
}

// ── the effects' targets ────────────────────────────────────────────────

// live are the animations that are pending, running, relevant or in
// effect, the ones the frames update; on are the effects on each
// element, and shown those the Go side applies to it.
const live = new Set();
const on = new WeakMap();
const shown = new WeakMap();
const dirty = new Set();

function current(s, r) {
	return r.phase === 'active' || r.phase === 'before' && s.rate > 0 || r.phase === 'after' && s.rate < 0;
}

function relevant(s) {
	const es = s.effect;
	if (!es || s.replace === 'removed') return false;
	const r = timeAt(es);
	return r.at != null || current(s, r);
}

const needsFrame = s => s.pendingPlay || s.pendingPause || tlTime(s) != null && playState(s) === 'running';

// touch notes animation s changed: whether it is live, and its effect's
// target to style again.
function touch(s) {
	if (needsFrame(s) || relevant(s)) {
		live.add(s);
		if (needsFrame(s)) h.wantAnimationFrame();
	} else live.delete(s);
	if (s.effect?.target) dirty.add(s.effect.target);
}

const bySeq = (a, b) => a.seq - b.seq;

// push gives the Go side the effects on element el, in composite order,
// with their progress, sending the keyframes of each it has not had.
function push(el) {
	const ref = api.ref(el);
	const effects = [...on.get(el) ?? []].filter(es => es.anim && es.pseudo == null && !es.css).sort((a, b) => a.anim.seq - b.anim.seq);
	const out = [], now = new Set();
	for (const es of effects) {
		const s = es.anim;
		if (s.replace === 'removed') continue;
		const r = timeAt(es);
		if (r.progress == null) continue;
		if (es.sent !== es.version) {
			H.keyframes(es.id, es.frames.map(k => [k.computed, k.easing, ...k.props.flat()]));
			es.sent = es.version;
		}
		es.shownOn = el;
		out.push(es.id, r.progress, playState(s) === 'running');
		now.add(es);
	}
	for (const es of shown.get(el) ?? []) {
		if (now.has(es) || es.shownOn !== el) continue;
		es.shownOn = null;
		es.sent = -1;
		H.keyframes(es.id, null);
	}
	if (now.size || shown.has(el)) {
		if (ref) H.effects(ref, out);
		if (now.size) shown.set(el, now);
		else shown.delete(el);
	}
}

function flush() {
	for (const el of dirty) push(el);
	dirty.clear();
	for (const s of cssOut) cssPush(s);
	cssOut.clear();
}

function setTarget(es, el) {
	if (es.target === el) return;
	if (es.target) {
		on.get(es.target)?.delete(es);
		dirty.add(es.target);
	}
	es.target = el;
	if (el) {
		let set = on.get(el);
		if (!set) on.set(el, set = new Set());
		set.add(es);
	}
	if (es.anim) touch(es.anim);
}

function setEffect(s, es) {
	const old = s.effect;
	if (old === es) return;
	if (es?.anim) setEffect(es.anim, null);
	if (old) {
		old.anim = null;
		if (old.target) dirty.add(old.target);
	}
	s.effect = es;
	if (es) es.anim = s;
	updateFinished(s, false, false);
}

// removeReplaced removes the finished animations filling whose every
// property a later one's effect on the same element replaces: not those
// of CSS that an element owns.
function removeReplaced() {
	const list = [...live].filter(s => s.replace !== 'removed' && s.timeline && playState(s) === 'finished' && s.effect?.target &&
		timeAt(s.effect).at != null && !(s.css && !s.css.gone)).sort(bySeq);
	for (let i = 0; i < list.length; i++) {
		const s = list[i], es = s.effect;
		if (s.replace !== 'active') continue;
		const later = new Set();
		for (let j = i + 1; j < list.length; j++) {
			const o = list[j].effect;
			if (o.target === es.target && o.pseudo === es.pseudo) for (const k of o.frames) for (const [css] of k.props) later.add(css);
		}
		if (es.frames.every(k => k.props.every(([css]) => later.has(css)))) {
			s.replace = 'removed';
			queueEvent(s, 'remove', currentTime(s), tlTime(s) ?? 0);
			touch(s);
		}
	}
}

// frame updates the animations at the start of the frame at time now,
// in milliseconds, as the spec's "update animations and send events"
// does: their pending tasks run, their finished states, the animations
// replaced removed, and the events they queued dispatched.
function frame(now) {
	const t = sec(now);
	if (cssMade.size) cssSync(cssRecords(false));
	for (const s of [...live].sort(bySeq)) {
		if (tlTime(s) == null || s.css && !s.css.script) continue;
		if (s.pendingPlay || s.pendingPause) runPending(s, t);
		else updateFinished(s, false, false);
		if (s.css) cssOut.add(s);
	}
	const list = [...notify];
	notify.clear();
	for (const s of list) finishNotify(s);
	removeReplaced();
	flush();
	H.checkpoint();
	const queue = events.splice(0).sort((a, b) => a.time - b.time);
	for (const e of queue) api.fireNative(e.s.anim, e.ev);
}

class Animation extends EventTarget {
	constructor(effect = null, timeline = undefined) {
		super();
		if (effect != null && !E.has(effect)) throw new TypeError("Failed to construct 'Animation': parameter 1 is not of type 'AnimationEffect'.");
		if (timeline === undefined) timeline = timelineOf(document);
		else if (timeline !== null && !T.has(timeline)) throw new TypeError("Failed to construct 'Animation': parameter 2 is not of type 'AnimationTimeline'.");
		const s = { anim: this, seq: ++seq, effect: null, timeline, start: null, hold: null, rate: 1, pendingRate: null, pendingPlay: false,
			pendingPause: false, prev: null, replace: 'active', id: '', ready: resolved(this), finished: pending() };
		A.set(this, s);
		if (effect != null) setEffect(s, E.get(effect));
		flush();
	}
	get id() { return stateOf(this, A).id; }
	set id(v) { stateOf(this, A).id = String(v); }
	get effect() { return stateOf(this, A).effect?.fx ?? null; }
	set effect(v) {
		const s = stateOf(this, A);
		if (v != null && !E.has(v)) throw new TypeError("Failed to set the 'effect' property on 'Animation': The provided value is not of type 'AnimationEffect'.");
		setEffect(s, v == null ? null : E.get(v));
		flush();
	}
	get timeline() { return stateOf(this, A).timeline; }
	set timeline(v) {
		const s = stateOf(this, A);
		if (v !== null && !T.has(v)) throw new TypeError("Failed to set the 'timeline' property on 'Animation': The provided value is not of type 'AnimationTimeline'.");
		if (v === s.timeline) return;
		s.timeline = v;
		if (s.start != null) s.hold = null;
		updateFinished(s, false, false);
		flush();
	}
	get startTime() {
		const t = stateOf(this, A).start;
		return t == null ? null : t * 1000;
	}
	set startTime(v) {
		const s = own(stateOf(this, A));
		setStart(s, v == null ? null : sec(finiteIn(v, 'startTime', "set the 'startTime' property on 'Animation'", 'CSSNumberish')));
		flush();
	}
	get currentTime() {
		const t = currentTime(stateOf(this, A));
		return t == null ? null : t * 1000;
	}
	set currentTime(v) {
		const s = own(stateOf(this, A));
		setCurrent(s, v == null ? null : sec(finiteIn(v, 'currentTime', "set the 'currentTime' property on 'Animation'", 'CSSNumberish')));
		flush();
	}
	get playbackRate() { return stateOf(this, A).rate; }
	set playbackRate(v) {
		const s = own(stateOf(this, A));
		setRate(s, finiteIn(v, 'playbackRate', "set the 'playbackRate' property on 'Animation'", 'Animation'));
		flush();
	}
	get playState() { return playState(stateOf(this, A)); }
	get replaceState() { return stateOf(this, A).replace; }
	get pending() {
		const s = stateOf(this, A);
		return s.pendingPlay || s.pendingPause;
	}
	get ready() { return stateOf(this, A).ready.p; }
	get finished() { return stateOf(this, A).finished.p; }
	cancel() {
		cancel(own(stateOf(this, A)));
		flush();
	}
	finish() {
		finish(own(stateOf(this, A)), "execute 'finish' on 'Animation'");
		flush();
	}
	play() {
		play(own(stateOf(this, A)), true, "execute 'play' on 'Animation'");
		flush();
	}
	pause() {
		pause(own(stateOf(this, A)), "execute 'pause' on 'Animation'");
		flush();
	}
	updatePlaybackRate(playbackRate) {
		needs("'updatePlaybackRate' on 'Animation'", 1, arguments.length, true);
		updateRate(own(stateOf(this, A)), finiteIn(playbackRate, 'playbackRate', "execute 'updatePlaybackRate' on 'Animation'", 'Animation'));
		flush();
	}
	reverse() {
		const s = own(stateOf(this, A));
		const op = "execute 'reverse' on 'Animation'";
		if (tlTime(s) == null) throw invalid(op, 'Cannot reverse an animation with no active timeline.');
		const orig = s.pendingRate;
		s.pendingRate = -effRate(s);
		try {
			play(s, true, op);
		} catch (e) {
			s.pendingRate = orig;
			throw e;
		}
		flush();
	}
	persist() {
		const s = stateOf(this, A);
		s.replace = 'persisted';
		touch(s);
		flush();
	}
	commitStyles() {
		const s = stateOf(this, A), es = s.effect;
		const op = "execute 'commitStyles' on 'Animation'";
		if (!es?.target) return;
		if (es.pseudo != null) throw new DOMException(`Failed to ${op}: Animation not associated with a styled element`, 'NoModificationAllowedError');
		const el = es.target;
		const cs = g.getComputedStyle(el);
		if (!el.isConnected || cs.display !== 'contents' && el.getClientRects().length === 0) throw invalid(op, 'Target element is not rendered.');
		const props = new Set();
		for (const k of es.frames) for (const [css] of k.props) props.add(css);
		for (const p of props) el.style.setProperty(p, cs.getPropertyValue(p));
	}
}
api.eventHandlers(Animation.prototype, ['finish', 'cancel', 'remove']);

// ── effects ─────────────────────────────────────────────────────────────

class AnimationEffect {
	constructor(key = undefined) {
		if (key !== made) illegal('AnimationEffect');
	}
	getTiming() { return timingOut(cssFresh(stateOf(this, E)).timing); }
	getComputedTiming() {
		const es = cssFresh(stateOf(this, E)), t = es.timing, r = timeAt(es);
		return { delay: t.delay * 1000, direction: t.direction, duration: t.duration === 'auto' ? 0 : t.duration * 1000, easing: t.easing.text,
			endDelay: t.endDelay * 1000, fill: t.fill === 'auto' ? 'none' : t.fill, iterationStart: t.iterationStart, iterations: t.iterations,
			activeDuration: r.active * 1000, currentIteration: r.iteration, endTime: r.end * 1000, localTime: r.local == null ? null : r.local * 1000,
			progress: r.progress };
	}
	updateTiming(timing = undefined) {
		const es = stateOf(this, E);
		const op = "execute 'updateTiming' on 'AnimationEffect'";
		const t = checkTiming(readTiming(timing, op, 'OptionalEffectTiming'), op);
		Object.assign(es.timing, t);
		if (es.css) cssTimingOut(es, t);
		if (es.anim) updateFinished(es.anim, false, false);
		flush();
	}
}

// cssFresh is effect es, its timing that of the document styled now if
// it is a CSS animation's or transition's.
function cssFresh(es) {
	if (es.css && es.anim?.css && !es.anim.css.gone) cssSync(cssRecords(true));
	return es;
}

function newEffect(fx, target, frames, o) {
	const es = { fx, id: ++effectIds, target: null, pseudo: o.pseudo, frames, composite: o.composite, timing: o.timing, anim: null, version: 0,
		sent: -1, shownOn: null };
	E.set(fx, es);
	setTarget(es, target);
	return es;
}

class KeyframeEffect extends AnimationEffect {
	constructor(target, keyframes = undefined, options = undefined) {
		super(made);
		const op = "construct 'KeyframeEffect'";
		needs('KeyframeEffect', 1, arguments.length);
		if (arguments.length === 1) {
			const src = E.get(target);
			if (!src || !(target instanceof KeyframeEffect)) throw fail(op, "parameter 1 is not of type 'KeyframeEffect'.");
			newEffect(this, src.target, src.frames.map(k => ({ ...k, props: k.props.slice() })),
				{ timing: { ...src.timing }, composite: src.composite, pseudo: src.pseudo });
			return;
		}
		if (target !== null && target !== undefined && !(target instanceof Element)) throw fail(op, "parameter 1 is not of type 'Element'.");
		const o = readOptions(options, op, false);
		newEffect(this, target ?? null, processKeyframes(keyframes, op), o);
	}
	get target() { return stateOf(this, E).target; }
	set target(v) {
		const es = stateOf(this, E);
		if (v != null && !(v instanceof Element)) throw new TypeError("Failed to set the 'target' property on 'KeyframeEffect': The provided value is not of type 'Element'.");
		setTarget(es, v ?? null);
		flush();
	}
	get pseudoElement() { return stateOf(this, E).pseudo; }
	set pseudoElement(v) {
		const es = stateOf(this, E);
		es.pseudo = pseudoOf(v, "set the 'pseudoElement' property on 'KeyframeEffect'");
		if (es.target) dirty.add(es.target);
		flush();
	}
	get composite() { return stateOf(this, E).composite; }
	set composite(v) {
		const es = stateOf(this, E);
		if (composites.includes(String(v))) es.composite = String(v);
	}
	getKeyframes() { return keyframesOut(stateOf(this, E).frames); }
	setKeyframes(keyframes) {
		const es = stateOf(this, E);
		needs("'setKeyframes' on 'KeyframeEffect'", 1, arguments.length, true);
		es.frames = processKeyframes(keyframes, "execute 'setKeyframes' on 'KeyframeEffect'");
		es.version++;
		if (es.target) dirty.add(es.target);
		flush();
	}
}

// ── CSS animations and transitions ──────────────────────────────────────

// The Go side runs CSS animations and transitions on clocks of its own.
// cssMade holds the CSSAnimation and CSSTransition objects made for them,
// by id: each follows its clock until a script plays, pauses, seeks or
// cancels it, after which the Go side follows the script's, as cssOut
// sends it.
const cssMade = new Map();
const cssOut = new Set();
const cssPseudos = [null, '::before', '::after', '::marker', '::first-line', '::first-letter', '::backdrop'];

const cssOf = (o, transition) => {
	const c = A.get(o)?.css;
	if (!c || c.transition !== transition) throw new TypeError('Illegal invocation');
	return c;
};

// As Chrome does, these style the document before they answer the play
// state, and a CSS animation also before whether it is pending.
class CSSAnimation extends Animation {
	constructor(key = undefined) {
		if (key !== made) illegal('CSSAnimation');
		super();
	}
	get animationName() { return cssOf(this, false).name; }
	get playState() {
		cssOf(this, false);
		cssSync(cssRecords(true));
		return super.playState;
	}
	get pending() {
		cssOf(this, false);
		cssSync(cssRecords(true));
		return super.pending;
	}
}

class CSSTransition extends Animation {
	constructor(key = undefined) {
		if (key !== made) illegal('CSSTransition');
		super();
	}
	get transitionProperty() { return cssOf(this, true).name; }
	get playState() {
		cssOf(this, true);
		cssSync(cssRecords(true));
		return super.playState;
	}
}

// cssRecords are the Go side's CSS animations and transitions by id, the
// document styled first if fresh.
function cssRecords(fresh) {
	const v = H.cssAnims(sec(h.timelineTime()), fresh);
	const out = new Map();
	for (let i = 0; i + 18 <= v.length; i += 18) {
		const r = { id: v[i], owner: api.wrap(v[i + 1]), pseudo: cssPseudos[v[i + 2]] ?? null, transition: v[i + 3], name: v[i + 4],
			index: v[i + 5], gen: v[i + 6], duration: v[i + 7], delay: v[i + 8], iterations: v[i + 9], direction: v[i + 10], fill: v[i + 11],
			easing: v[i + 12], start: v[i + 13], hold: v[i + 14], held: v[i + 15], fresh: v[i + 16], cancelled: v[i + 17] };
		out.set(r.id, r);
	}
	return out;
}

// cssTiming is the timing of the effect of r: an animation's timing
// function eases its keyframes, a transition's the effect. over is what
// updateTiming set, which the animation's properties no longer change.
const cssTiming = (r, over) => ({ delay: r.delay, direction: r.direction, duration: r.duration,
	easing: r.transition ? parseEasing(r.easing) ?? linearEasing : linearEasing, endDelay: 0, fill: r.fill, iterationStart: 0,
	iterations: r.iterations, ...over });

// cssTimingOut gives the Go side timing t that updateTiming set on the
// effect es of a CSS animation, as Blink's CSSAnimation then ignores
// the animation-* properties it sets.
function cssTimingOut(es, t) {
	es.cssOver = { ...es.cssOver, ...t };
	const c = es.anim?.css;
	if (!c || c.gone || c.transition) return;
	const keys = ['duration', 'delay', 'endDelay', 'iterations', 'iterationStart', 'direction', 'fill', 'easing'];
	let set = 0;
	keys.forEach((k, i) => { if (k in t) set |= 1 << i; });
	const e = t.easing;
	if (e && !e.bez && !e.steps) set &= ~128;
	H.setCSSAnimTiming(c.id, set, t.duration === 'auto' ? 0 : t.duration ?? 0, t.delay ?? 0, t.endDelay ?? 0, t.iterations ?? 1,
		t.iterationStart ?? 0, t.direction ?? 'normal', t.fill ?? 'none', ...(e?.bez ?? [0, 0, 1, 1]), e?.steps ?? 0, e?.jump ?? 'end');
}

function cssMake(r) {
	const a = new (r.transition ? CSSTransition : CSSAnimation)(made);
	const s = A.get(a);
	s.css = { id: r.id, owner: r.owner, pseudo: r.pseudo, transition: r.transition, name: r.name, index: r.index, gen: r.gen,
		script: false, gone: false, sent: '' };
	const fx = Object.create(KeyframeEffect.prototype);
	const es = { fx, id: ++effectIds, target: r.owner, pseudo: r.pseudo, frames: [], composite: 'replace', timing: cssTiming(r), anim: s,
		version: 0, sent: -1, shownOn: null, css: true };
	E.set(fx, es);
	s.effect = es;
	cssMade.set(r.id, a);
	cssFollow(s, r);
	return a;
}

// cssFollow sets the clock of s to the Go side's, r: one made since the
// last frame is pending, its start time not known yet.
function cssFollow(s, r) {
	s.effect.timing = cssTiming(r, s.effect.cssOver);
	if (r.fresh) {
		s.start = null;
		s.hold = r.held ? r.hold : 0;
		s.pendingPlay = !r.held;
		s.pendingPause = r.held;
		if (!s.ready.pending) s.ready = pending();
	} else {
		s.pendingPlay = s.pendingPause = false;
		s.start = r.held ? null : r.start;
		s.hold = r.held ? r.hold : null;
		resolveReady(s);
	}
	updateFinished(s, false, false);
}

// cssSync brings the objects made up to the Go side's records recs, as
// their animations' timing changed, and cancels those whose animations
// it no longer has: a transition that ended stays finished.
function cssSync(recs) {
	for (const [id, a] of cssMade) {
		const s = A.get(a), r = recs.get(id);
		if (r) {
			if (s.css.script) s.effect.timing = cssTiming(r, s.effect.cssOver);
			else cssFollow(s, r);
			continue;
		}
		cssMade.delete(id);
		s.css.gone = true;
		const ct = currentTime(s);
		if (ct != null && s.css.transition && !s.css.script && ct >= effectEnd(s)) continue;
		// Chrome keeps an animation a script paused, styling nothing.
		if (s.css.script && !s.css.transition && playState(s) === 'paused') continue;
		cancel(s);
	}
}

// own makes s, if it is of a CSS animation or transition, a script's to
// play: its clock the Go side's last, cssOut then sending what the script
// does with it.
function own(s) {
	const c = s.css;
	if (!c) return s;
	cssSync(cssRecords(true));
	if (c.gone) return s;
	c.script = true;
	cssOut.add(s);
	return s;
}

// cssPush gives the Go side the clock of s as a script left it: started
// at its start time if it plays at rate 1, else held at its current time,
// which the frames then move on, or cancelled if idle.
function cssPush(s) {
	const c = s.css;
	if (!c || c.gone || !c.script) return;
	const ct = currentTime(s);
	const set = ct == null ? [0, 0, true, true] : s.hold == null && s.start != null && s.rate === 1 ? [s.start, 0, false, false] : [0, ct, true, false];
	const key = set.join();
	if (key === c.sent) return;
	c.sent = key;
	H.setCSSAnim(c.id, ...set);
	if (ct == null && c.transition) {
		c.gone = true;
		cssMade.delete(c.id);
	}
}

// compositeOrder orders animations s and o as Chrome composites them:
// CSS transitions, then CSS animations, each by their elements' tree
// order, then the animations of scripts, by when they were made.
function compositeOrder(s, o) {
	const kind = x => x.css && !x.css.gone ? x.css.transition ? 0 : 1 : 2;
	const k = kind(s);
	if (k !== kind(o)) return k - kind(o);
	if (k === 2) return s.seq - o.seq;
	const a = s.css, b = o.css;
	const t = treeOrder(a.owner, a.pseudo, b.owner, b.pseudo);
	if (t || k === 1) return t || a.index - b.index;
	return a.gen - b.gen || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
}

const pseudoRank = p => p == null ? 0 : p === '::marker' ? 1 : p === '::before' ? 2 : p === '::after' ? 4 : 3;

// treeOrder orders pseudo-element p of element a and q of b in tree
// order, an element's ::after after its descendants.
function treeOrder(a, p, b, q) {
	if (a === b) return pseudoRank(p) - pseudoRank(q);
	if (a.contains(b)) return p === '::after' ? 1 : -1;
	if (b.contains(a)) return q === '::after' ? -1 : 1;
	return a.compareDocumentPosition(b) & 4 ? -1 : 1;
}

// ── what the prelude and web.js call ────────────────────────────────────

function animate(el, args) {
	const op = "execute 'animate' on 'Element'";
	needs("'animate' on 'Element'", 1, args.length, true);
	const o = readOptions(args[1], op, true);
	const frames = processKeyframes(args[0], op);
	const fx = Object.create(KeyframeEffect.prototype);
	newEffect(fx, el, frames, o);
	const a = new Animation(fx, o.timeline === undefined ? timelineOf(el.ownerDocument) : o.timeline);
	const s = A.get(a);
	s.id = o.id;
	play(s, true, "execute 'play' on 'Animation'");
	flush();
	return a;
}

function getAnimations(o, opts) {
	let subtree = false;
	if (opts != null) {
		if (typeof opts !== 'object' && typeof opts !== 'function') throw new TypeError("Failed to execute 'getAnimations' on 'Element': The provided value is not of type 'GetAnimationsOptions'.");
		subtree = !!opts.subtree;
	}
	const recs = cssRecords(true);
	cssSync(recs);
	for (const r of recs.values()) if (!r.cancelled && !cssMade.has(r.id)) cssMake(r);
	const out = [];
	for (const s of [...live].sort(compositeOrder)) {
		const t = s.effect?.target;
		if (!t || !relevant(s)) continue;
		if (o instanceof Element ? t === o && (s.effect.pseudo == null || subtree) || subtree && o.contains(t) :
			o instanceof Document ? t.isConnected && t.getRootNode() === o : t.getRootNode() === o)
			out.push(s.anim);
	}
	return out;
}

shared.animations = { animate, getAnimations, timeline: timelineOf, frame };

return { Animation, AnimationEffect, KeyframeEffect, AnimationTimeline, DocumentTimeline, CSSAnimation, CSSTransition };
})
