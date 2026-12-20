// Text tracks, as Chrome has them: TextTrack, TextTrackList, TextTrackCue,
// TextTrackCueList and VTTCue, the tracks of media elements and of their
// track elements, which load WebVTT files the host parses (webvtt, through
// js/tracks.go), their automatic selection, and the cue timeline that
// fires cues' enter and exit and tracks' cuechange as the media plays
// (CueTimeline). Chrome has no VTTRegion.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs, setTimer, clearTimer } = api;
const H = api.host;
const made = Symbol();
const task = fn => setTimer(fn, 0, [], false);
const HTML = 'http://www.w3.org/1999/xhtml';
const media = () => shared.load('playback').members;
const kinds = ['subtitles', 'captions', 'descriptions', 'chapters', 'metadata'];
const NOT_LOADED = 0, LOADING = 1, LOADED = 2, FAILED = 3;

const exec = (op, iface) => `Failed to execute '${op}' on '${iface}': `;
const setting = (attr, iface) => `Failed to set the '${attr}' property on '${iface}': `;
const finite = (v, pre) => {
	v = +v;
	if (!Number.isFinite(v)) throw new TypeError(pre + 'The provided double value is non-finite.');
	return v;
};
// order puts proto's members in the order Chrome has them.
const order = (proto, names) => {
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(proto, k);
		delete proto[k];
		Object.defineProperty(proto, k, d);
	}
};
// setItems makes o's indexed properties the items of a.
const setItems = (o, a, old) => {
	for (let i = a.length; i < old; i++) delete o[i];
	a.forEach((x, i) => Object.defineProperty(o, i, { value: x, enumerable: true, configurable: true }));
};

// ── TextTrackCueList ──────────────────────────────────────────────────

const cueLists = new WeakMap();
const cueList = l => {
	const a = cueLists.get(l);
	if (!a) throw new TypeError('Illegal invocation');
	return a;
};
class TextTrackCueList {
	constructor(key) {
		if (key !== made) api.illegal('TextTrackCueList');
		cueLists.set(this, []);
	}
	get length() { return cueList(this).length; }
	getCueById(id) {
		const a = cueList(this);
		needs("'getCueById' on 'TextTrackCueList'", 1, arguments.length, true);
		id = String(id);
		return a.find(c => cue(c).id === id) ?? null;
	}
}
Object.defineProperty(TextTrackCueList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
function setCues(l, a) {
	setItems(l, a, cueList(l).length);
	cueLists.set(l, a);
}
// cueBefore is CueIsBefore, the order of a track's cues.
const cueBefore = (a, b) => a.start < b.start || a.start === b.start && a.end > b.end;
function listAdd(l, c) {
	const a = cueList(l);
	const d = cue(c);
	let i = a.length;
	while (i > 0 && cueBefore(d, cue(a[i - 1]))) i--;
	if (a[i - 1] === c) return;
	setCues(l, [...a.slice(0, i), c, ...a.slice(i)]);
}
function listRemove(l, c) {
	const a = cueList(l);
	if (!a.includes(c)) return false;
	setCues(l, a.filter(x => x !== c));
	return true;
}

// ── TextTrackCue and VTTCue ──────────────────────────────────────────

const cues = new WeakMap();
const cue = c => {
	const d = cues.get(c);
	if (!d) throw new TypeError('Illegal invocation');
	return d;
};
// change runs set, a change to cue c, taking c out of its track's
// timeline and putting it back, as CueWillChange and CueDidChange do,
// and to the place in its track's list its times give it if reorder.
function change(c, set, reorder = false) {
	const d = cue(c);
	const t = d.track && track(d.track);
	if (t) removeFromTimeline(t, c);
	set(d);
	if (!t) return;
	if (reorder && listRemove(t.cueList, c)) listAdd(t.cueList, c);
	if (t.mode !== 'disabled') addToTimeline(t, [c]);
}
class TextTrackCue extends g.EventTarget {
	constructor(key) {
		if (key !== made) api.illegal('TextTrackCue');
		super();
	}
	get track() { return cue(this).track; }
	get id() { return cue(this).id; }
	set id(v) {
		v = String(v);
		if (cue(this).id !== v) change(this, d => { d.id = v; });
	}
	get startTime() { return cue(this).start; }
	set startTime(v) {
		v = finite(v, setting('startTime', 'TextTrackCue'));
		if (cue(this).start !== v) change(this, d => { d.start = v; }, true);
	}
	get endTime() { return cue(this).end; }
	set endTime(v) {
		v = finite(v, setting('endTime', 'TextTrackCue'));
		if (cue(this).end !== v) change(this, d => { d.end = v; }, true);
	}
	get pauseOnExit() { return cue(this).pause; }
	set pauseOnExit(v) {
		v = !!v;
		if (cue(this).pause !== v) change(this, d => { d.pause = v; });
	}
}
api.eventHandlers(TextTrackCue.prototype, ['enter', 'exit']);

const autoOr = (v, attr) => {
	if (typeof v === 'number') return finite(v, setting(attr, 'VTTCue'));
	v = String(v);
	if (v !== 'auto') throw new TypeError(setting(attr, 'VTTCue') + `The provided value '${v}' is not a valid enum value of type AutoKeyword.`);
	return NaN;
};
const percentage = (v, attr) => {
	if (v < 0 || v > 100)
		throw new DOMException(setting(attr, 'VTTCue') + `The value provided (${v}) is outside the range [0, 100].`, 'IndexSizeError');
	return v;
};
const same = (a, b) => a === b || Number.isNaN(a) && Number.isNaN(b);

function makeCue(c, start, end, text) {
	cues.set(c, { id: '', start, end, pause: false, track: null, active: false, text,
		vertical: '', snap: true, line: NaN, position: NaN, size: 100, align: 'center' });
}
class VTTCue extends TextTrackCue {
	constructor(startTime, endTime, text) {
		needs('VTTCue', 3, arguments.length);
		const pre = "Failed to construct 'VTTCue': ";
		startTime = finite(startTime, pre);
		endTime = finite(endTime, pre);
		super(made);
		makeCue(this, startTime, endTime, String(text));
	}
	get vertical() { return cue(this).vertical; }
	set vertical(v) {
		v = String(v);
		if (!['', 'rl', 'lr'].includes(v) || cue(this).vertical === v) return;
		change(this, d => { d.vertical = v; });
	}
	get snapToLines() { return cue(this).snap; }
	set snapToLines(v) {
		v = !!v;
		if (cue(this).snap !== v) change(this, d => { d.snap = v; });
	}
	get line() {
		const v = cue(this).line;
		return Number.isNaN(v) ? 'auto' : v;
	}
	set line(v) {
		v = autoOr(v, 'line');
		if (!same(cue(this).line, v)) change(this, d => { d.line = v; });
	}
	get position() {
		const v = cue(this).position;
		return Number.isNaN(v) ? 'auto' : v;
	}
	set position(v) {
		v = autoOr(v, 'position');
		if (!Number.isNaN(v)) percentage(v, 'position');
		if (!same(cue(this).position, v)) change(this, d => { d.position = v; });
	}
	get size() { return cue(this).size; }
	set size(v) {
		v = percentage(finite(v, setting('size', 'VTTCue')), 'size');
		if (cue(this).size !== v) change(this, d => { d.size = v; });
	}
	get align() { return cue(this).align; }
	set align(v) {
		v = String(v);
		if (!['start', 'center', 'end', 'left', 'right'].includes(v) || cue(this).align === v) return;
		change(this, d => { d.align = v; });
	}
	get text() { return cue(this).text; }
	set text(v) {
		v = String(v);
		if (cue(this).text !== v) change(this, d => { d.text = v; });
	}
	// getCueAsHTML is a new fragment of the cue's text each time, as
	// VTTCue::getCueAsHTML copies the tree it keeps.
	getCueAsHTML() {
		const d = cue(this);
		const doc = api.document;
		const f = doc.createDocumentFragment();
		const build = (p, kids) => {
			for (const k of kids) {
				if (typeof k === 'string') p.appendChild(doc.createTextNode(k));
				else if (k[0] === null) p.appendChild(doc.createProcessingInstruction('timestamp', k[1]));
				else {
					const el = doc.createElementNS(HTML, k[0]);
					if (k[2] !== null) el.setAttribute('title', k[2]);
					if (k[3] !== null) el.setAttribute('lang', k[3]);
					if (k[1] !== null) el.setAttribute('class', k[1]);
					build(el, k.slice(4));
					p.appendChild(el);
				}
			}
		};
		build(f, h.vttTree(d.text));
		return f;
	}
}
order(VTTCue.prototype, 'text getCueAsHTML');

// ── TextTrack ───────────────────────────────────────────────────────────

const tracks = new WeakMap();
const track = t => {
	const d = tracks.get(t);
	if (!d) throw new TypeError('Illegal invocation');
	return d;
};
// The kind, label, language and id of a track element's track are its
// attributes, as HTMLTrackElement::ParseAttribute keeps them.
const attr = (el, name) => H.getAttr(api.ref(el), name);
function kindOf(t) {
	if (!t.el) return t.kind;
	const k = attr(t.el, 'kind');
	if (k === null) return 'subtitles';
	const l = k.replace(/[A-Z]/g, c => c.toLowerCase());
	return kinds.includes(l) ? l : 'metadata';
}
const isDefault = t => !!t.el && attr(t.el, 'default') !== null;
const isVisual = t => ['subtitles', 'captions'].includes(kindOf(t));

class TextTrack extends g.EventTarget {
	constructor(key, d) {
		if (key !== made) api.illegal('TextTrack');
		super();
		tracks.set(this, d);
	}
	get kind() { return kindOf(track(this)); }
	get label() { const t = track(this); return t.el ? attr(t.el, 'label') ?? '' : t.label; }
	get language() { const t = track(this); return t.el ? attr(t.el, 'srclang') ?? '' : t.language; }
	get id() { const t = track(this); return t.el ? attr(t.el, 'id') ?? '' : ''; }
	get mode() { return track(this).mode; }
	set mode(v) {
		const t = track(this);
		v = String(v);
		if (!['disabled', 'hidden', 'showing'].includes(v)) return;
		setMode(t, v);
		if (t.el && t.readiness === NOT_LOADED) scheduleLoad(t.el);
	}
	get cues() {
		const t = track(this);
		return t.mode === 'disabled' ? null : ensureCues(t);
	}
	get activeCues() {
		const t = track(this);
		if (!t.cueList || t.mode === 'disabled') return null;
		t.activeList ??= new TextTrackCueList(made);
		setCues(t.activeList, cueList(t.cueList).filter(c => cue(c).active));
		return t.activeList;
	}
	addCue(c) {
		const t = track(this);
		needs("'addCue' on 'TextTrack'", 1, arguments.length, true);
		if (!cues.has(c)) throw new TypeError(exec('addCue', 'TextTrack') + "parameter 1 is not of type 'TextTrackCue'.");
		const d = cue(c);
		if (Number.isNaN(d.start) || Number.isNaN(d.end)) return;
		if (d.track) removeCue(track(d.track), c);
		d.track = this;
		listAdd(ensureCues(t), c);
		if (t.mode !== 'disabled') addToTimeline(t, [c]);
	}
	removeCue(c) {
		const t = track(this);
		needs("'removeCue' on 'TextTrack'", 1, arguments.length, true);
		if (!cues.has(c)) throw new TypeError(exec('removeCue', 'TextTrack') + "parameter 1 is not of type 'TextTrackCue'.");
		if (cue(c).track !== this)
			throw new DOMException(exec('removeCue', 'TextTrack') + "The specified cue is not listed in the TextTrack's list of cues.", 'NotFoundError');
		removeCue(t, c);
	}
}
api.eventHandlers(TextTrack.prototype, ['cuechange']);
order(TextTrack.prototype, 'addCue removeCue');

function newTrack(d) {
	const o = new TextTrack(made, { kind: 'subtitles', label: '', language: '', el: null, mode: 'disabled', cueList: null,
		activeList: null, readiness: NOT_LOADED, configured: false, list: null, loading: 0, url: null, ...d });
	track(o).self = o;
	return o;
}
const ensureCues = t => t.cueList ??= new TextTrackCueList(made);
function removeCue(t, c) {
	listRemove(t.cueList, c);
	cue(c).track = null;
	removeFromTimeline(t, c);
}
// setMode is TextTrack::setMode.
function setMode(t, mode) {
	if (t.mode === mode) return;
	if (t.cueList && mediaOf(t)) {
		if (mode === 'disabled') removeFromTimeline(t, cueList(t.cueList));
	}
	t.mode = mode;
	if (mode !== 'disabled' && t.readiness === LOADED && t.cueList) addToTimeline(t, cueList(t.cueList));
	const el = mediaOf(t);
	if (!el) return;
	// HTMLMediaElement::TextTrackModeChanged.
	if (t.el) t.configured = true;
	trackEvent(listOf(el), 'change');
}
// reset is TextTrack::Reset, as its track element loads anew.
function reset(t) {
	if (!t.cueList) return;
	removeFromTimeline(t, cueList(t.cueList));
	for (const c of cueList(t.cueList)) cue(c).track = null;
	setCues(t.cueList, []);
	if (t.activeList) setCues(t.activeList, []);
}

// ── TextTrackList ─────────────────────────────────────────────────────

const lists = new WeakMap();
const list = l => {
	const a = lists.get(l);
	if (!a) throw new TypeError('Illegal invocation');
	return a;
};
// all are a list's tracks: its track elements' in their order, then
// those addTextTrack made.
const all = l => [...l.elements, ...l.added];
class TextTrackList extends g.EventTarget {
	constructor(key) {
		if (key !== made) api.illegal('TextTrackList');
		super();
	}
	get length() { const l = list(this); return l.elements.length + l.added.length; }
	getTrackById(id) {
		const l = list(this);
		needs("'getTrackById' on 'TextTrackList'", 1, arguments.length, true);
		id = String(id);
		return all(l).find(t => t.id === id) ?? null;
	}
}
api.eventHandlers(TextTrackList.prototype, ['change', 'addtrack', 'removetrack']);
order(TextTrackList.prototype, 'getTrackById');
Object.defineProperty(TextTrackList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });

// trackEvent queues event type at list l, a TrackEvent of track t if
// given, as TextTrackList::ScheduleTrackEvent does.
function trackEvent(l, type, t) {
	task(() => api.fireNative(l, t ? new g.TrackEvent(type, { track: t }) : new g.Event(type)));
}

const listOf = el => {
	let l = media().textTracksOf(el);
	if (!l) {
		l = new TextTrackList(made);
		lists.set(l, { el, elements: [], added: [] });
		media().setTextTracks(el, l);
	}
	return l;
};
const mediaOf = t => t.list ? list(t.list).el : null;
function refresh(l) {
	const d = list(l);
	setItems(l, all(d), d.length ?? 0);
	d.length = d.elements.length + d.added.length;
}
function append(el, o) {
	const l = listOf(el);
	const d = list(l), t = track(o);
	if (t.el) {
		const r = api.ref(t.el);
		const kids = H.children(H.parent(r), false);
		const i = kids.slice(0, kids.indexOf(r)).filter(isTrackElement).length;
		d.elements.splice(i, 0, o);
	} else d.added.push(o);
	t.list = l;
	refresh(l);
	trackEvent(l, 'addtrack', o);
}
function remove(el, o) {
	const l = media().textTracksOf(el);
	if (!l) return;
	const d = list(l), t = track(o);
	const a = t.el ? d.elements : d.added;
	const i = a.indexOf(o);
	if (i < 0) return;
	if (t.cueList) removeFromTimeline(t, cueList(t.cueList));
	t.list = null;
	a.splice(i, 1);
	refresh(l);
	trackEvent(l, 'removetrack', o);
}
const trackIndex = t => {
	const d = list(t.list);
	return all(d).indexOf(t.self);
};

// ── automatic track selection ───────────────────────────────────────

const languages = () => [...g.navigator.languages].map(s => s.toLowerCase());
// score is TextTrackSelectionScore: of a visual track whose language is
// one the user prefers.
function score(t) {
	const lang = t.self.language.toLowerCase();
	if (!isVisual(t) || !lang) return 0;
	const prefs = languages();
	const i = prefs.findIndex(p => p === lang || p.split('-')[0] === lang.split('-')[0]);
	return i < 0 ? 0 : prefs.length - i;
}
// select is AutomaticTrackSelection::Perform, with Chrome's default
// preferences.
function select(el) {
	const l = media().textTracksOf(el);
	if (!l || !list(l).elements.length && !list(l).added.length) return;
	const groups = new Map();
	for (const o of all(list(l))) {
		const t = track(o);
		const k = kindOf(t);
		const name = k === 'captions' ? 'subtitles' : k;
		let gr = groups.get(name);
		if (!gr) groups.set(name, gr = { tracks: [], visible: null, def: null });
		if (!gr.visible && t.mode === 'showing') gr.visible = t;
		if (!gr.def && isDefault(t)) gr.def = t;
		if (t.configured) continue;
		gr.tracks.push(t);
	}
	for (const name of ['subtitles', 'descriptions', 'chapters']) {
		const gr = groups.get(name);
		if (!gr || !gr.tracks.length) continue;
		let def = null;
		for (const t of gr.tracks) {
			if (score(t)) {
				if (!def && isDefault(t)) def = t;
			} else if (!gr.visible && !def && isDefault(t)) def = t;
		}
		if (def) setMode(def, 'showing'), loadIfNeeded(def);
	}
	for (const t of groups.get('metadata')?.tracks ?? [])
		if (t.mode === 'disabled' && isDefault(t)) setMode(t, 'hidden'), loadIfNeeded(t);
}
const loadIfNeeded = t => { if (t.el && t.readiness === NOT_LOADED) scheduleLoad(t.el); };

// ── track elements ───────────────────────────────────────────────────

const isTrackElement = r => H.type(r) === 1 && H.local(r) === 'track' && H.ns(r) === HTML;
const isMediaElement = r => H.type(r) === 1 && H.ns(r) === HTML && (H.local(r) === 'video' || H.local(r) === 'audio');
const elementTracks = new WeakMap();
// trackOf is the track of track element el, HTMLTrackElement::EnsureTrack.
function trackOf(el) {
	let o = elementTracks.get(el);
	if (!o) elementTracks.set(el, o = newTrack({ el }));
	return o;
}
function parentMedia(el) {
	const p = H.parent(api.ref(el));
	return p && isMediaElement(p) ? api.wrap(p) : null;
}
// scheduleLoad is HTMLTrackElement::ScheduleLoad.
function scheduleLoad(el) {
	const t = track(trackOf(el));
	if (t.loadTimer || t.mode === 'disabled' || !parentMedia(el)) return;
	t.loadTimer = task(() => {
		t.loadTimer = 0;
		loadTimerFired(el);
	});
}
function loadTimerFired(el) {
	const t = track(trackOf(el));
	const src = attr(el, 'src');
	let url = '';
	if (src) {
		try {
			url = new g.URL(src, api.document.baseURI).href;
		} catch {
			url = '';
		}
	}
	if (url === t.url && t.readiness !== NOT_LOADED) return;
	reset(t);
	t.url = url;
	setReadiness(el, LOADING);
	const m = parentMedia(el);
	const gen = ++t.loading;
	if (!m || !url) return completeLoad(el, false);
	const cors = attr(m, 'crossorigin');
	h.trackLoad(url, cors === null ? '' : cors.toLowerCase() === 'use-credentials' ? 'use-credentials' : 'anonymous', res => {
		if (t.loading !== gen) return;
		// TextTrackLoader hands over the cues, then completes, in a task.
		task(() => {
			if (t.loading !== gen) return;
			if (res) {
				const list = res.map(([id, start, end, text, vertical, line, snap, position, size, align]) => {
					const c = new VTTCue(start, end, text);
					Object.assign(cue(c), { id, vertical, line, snap, position, size, align, track: t.self });
					return c;
				});
				const l = ensureCues(t);
				for (const c of list) listAdd(l, c);
				if (t.mode !== 'disabled') addToTimeline(t, list);
			}
			completeLoad(el, !!res);
		});
	});
}
function completeLoad(el, ok) {
	track(trackOf(el)).loading++;
	setReadiness(el, ok ? LOADED : FAILED);
	api.fireNative(el, new g.Event(ok ? 'load' : 'error'));
}
function setReadiness(el, r) {
	const t = track(trackOf(el));
	t.readiness = r;
	const m = mediaOf(t);
	if (m && r !== LOADING) media().trackReadinessChanged(m, t.self);
}

// ── the cue timeline ──────────────────────────────────────────────────

const timelines = new WeakMap();
function timeline(el) {
	let tl = timelines.get(el);
	if (!tl) timelines.set(el, tl = { cues: new Set(), active: [], newly: new Set(), last: -1, next: null, timer: 0, ignoring: false, requested: false });
	return tl;
}
const high = d => Math.max(d.start, d.end);
function addToTimeline(t, list) {
	const el = mediaOf(t);
	if (!el) return;
	const tl = timeline(el);
	for (const c of list) {
		tl.newly.add(c);
		tl.cues.add(c);
	}
	if (!media().posterShown(el)) marchesOn(el);
}
function removeFromTimeline(t, list) {
	const el = mediaOf(t);
	if (!el) return;
	const tl = timeline(el);
	for (const c of Array.isArray(list) ? list : [list]) {
		tl.newly.delete(c);
		tl.cues.delete(c);
		const i = tl.active.indexOf(c);
		if (i >= 0) {
			tl.active.splice(i, 1);
			cue(c).active = false;
		}
	}
	if (!media().posterShown(el)) marchesOn(el);
}

// marchesOn is CueTimeline::InvokeTimeMarchesOn: the time marches on
// steps, then the timer for the next cue's start or end.
function marchesOn(el) {
	timeMarchesOn(el);
	setCueTimer(el);
}
function timeMarchesOn(el) {
	const tl = timeline(el);
	if (tl.ignoring) {
		tl.requested = true;
		return;
	}
	tl.ignoring = true;
	try {
		march(el);
	} finally {
		tl.ignoring = false;
		if (tl.requested) {
			tl.requested = false;
			if (!media().posterShown(el)) marchesOn(el);
		}
	}
}
function march(el) {
	const m = media();
	const tl = timeline(el);
	const now = m.getCurrentTime(el);
	tl.next = null;
	for (const c of tl.cues) {
		const d = cue(c);
		for (const p of [d.start, high(d)]) if (p > now && (tl.next === null || p < tl.next)) tl.next = p;
	}
	const current = m.readyState(el) !== 0
		? [...tl.cues].filter(c => cue(c).start <= now && now <= high(cue(c))) : [];
	const previous = tl.active;
	const last = tl.last, lastSeek = m.lastSeek(el);
	const missed = [];
	if (last >= 0 && lastSeek < now) {
		for (const c of tl.cues) {
			const d = cue(c);
			if (d.start <= now && last <= high(d) && d.start > Math.max(lastSeek, last) && high(d) < now && !tl.newly.has(c)) missed.push(c);
		}
	}
	tl.newly.clear();
	tl.last = now;
	let changed = missed.length > 0;
	for (const c of previous) if (!changed && !current.includes(c) && cue(c).active) changed = true;
	for (const c of current) if (!cue(c).active) changed = true;
	if (!changed) return;
	for (const c of previous)
		if (!m.paused(el) && cue(c).pause && cue(c).active && !current.includes(c)) m.pause(el);
	for (const c of missed) if (!m.paused(el) && cue(c).pause) m.pause(el);
	const events = [];
	for (const c of missed) {
		const d = cue(c);
		events.push([d.start, c]);
		if (d.start < d.end) events.push([d.end, c]);
	}
	for (const c of previous) if (!current.includes(c)) events.push([cue(c).end, c]);
	for (const c of current) if (!previous.includes(c)) events.push([cue(c).start, c]);
	const index = c => cueList(track(cue(c).track).cueList).indexOf(c);
	events.sort(([ta, a], [tb, b]) => {
		if (ta !== tb) return ta - tb;
		const xa = track(cue(a).track), xb = track(cue(b).track);
		if (xa !== xb) return trackIndex(xa) - trackIndex(xb);
		return index(a) - index(b);
	});
	const affected = [];
	for (const [time, c] of events) {
		const d = cue(c);
		const t = track(d.track);
		if (!affected.includes(t)) affected.push(t);
		if (d.start >= d.end) {
			cueEvent(el, c, 'enter');
			cueEvent(el, c, 'exit');
		} else cueEvent(el, c, time === d.start ? 'enter' : 'exit');
	}
	affected.sort((a, b) => trackIndex(a) - trackIndex(b));
	for (const t of affected) {
		m.queueEvent(el, t.self, 'cuechange');
		if (t.el) m.queueEvent(el, t.el, 'cuechange');
	}
	for (const c of current) cue(c).active = true;
	for (const c of previous) if (!current.includes(c)) cue(c).active = false;
	tl.active = current;
}
// cueEvent queues event type at cue c, which is not fired if its track
// is disabled by then (TextTrackCue::DispatchEventInternal).
function cueEvent(el, c, type) {
	media().queueEvent(el, c, type, () => {
		const t = cue(c).track;
		return !t || track(t).mode !== 'disabled';
	});
}
// timeout is CalculateEventTimeout, in milliseconds.
const timeout = (el, time) => Math.max(Math.ceil((time - media().getCurrentTime(el)) / media().getRate(el) * 1000), 1);
function setCueTimer(el) {
	const tl = timeline(el);
	clearTimer(tl.timer);
	tl.timer = 0;
	const m = media();
	if (tl.next === null || m.paused(el) || m.getRate(el) === 0) return;
	tl.timer = setTimer(() => {
		tl.timer = 0;
		marchesOn(el);
	}, timeout(el, tl.next), [], false);
}

// What media elements ask of their tracks (js/web/playback.js).
shared.textTracks = {
	marchesOn: el => { if (timelines.has(el) || media().textTracksOf(el)) marchesOn(el); },
	paused(el) {
		const tl = timelines.get(el);
		if (tl) clearTimer(tl.timer), tl.timer = 0;
	},
	rateChanged: el => { if (timelines.has(el)) setCueTimer(el); },
	// readyStateReset is CueTimeline::OnReadyStateReset.
	readyStateReset(el) {
		const tl = timelines.get(el);
		if (!tl) return;
		for (const c of tl.active) cue(c).active = false;
		tl.active = [];
		clearTimer(tl.timer);
		tl.timer = 0;
		tl.last = -1;
	},
	select,
	// selecting are the tracks not disabled as resource selection starts.
	selecting(el) {
		const l = media().textTracksOf(el);
		return l ? all(list(l)).filter(o => track(o).mode !== 'disabled') : [];
	},
	ready: o => ![NOT_LOADED, LOADING].includes(track(o).readiness),
};

// ── what media and track elements expose ──────────────────────────────

const kindError = k => new TypeError(exec('addTextTrack', 'HTMLMediaElement') + `The provided value '${k}' is not a valid enum value of type TextTrackKind.`);
shared.trackMembers = {
	textTracks: el => listOf(el),
	addTextTrack(el, args) {
		needs("'addTextTrack' on 'HTMLMediaElement'", 1, args.length, true);
		const kind = String(args[0]);
		if (!kinds.includes(kind)) throw kindError(kind);
		const o = newTrack({ kind, label: args.length > 1 && args[1] !== undefined ? String(args[1]) : '',
			language: args.length > 2 && args[2] !== undefined ? String(args[2]) : '', readiness: LOADED });
		append(el, o);
		setMode(track(o), 'hidden');
		return o;
	},
	track: el => trackOf(el),
	readyState: el => elementTracks.has(el) ? track(elementTracks.get(el)).readiness : NOT_LOADED,
	// inserted runs as track element el is put in a node, by a script or
	// the parser, either of which may tell of it again.
	inserted(el) {
		scheduleLoad(el);
		const m = parentMedia(el);
		const o = trackOf(el);
		if (!m || track(o).list) return;
		append(m, o);
		media().scheduleTrackLoad(m);
	},
	// taken runs as track element el leaves media element m.
	taken(m, el) {
		const o = elementTracks.get(el);
		if (!o) return;
		track(o).configured = false;
		remove(m, o);
		media().trackRemoved(m, o);
	},
	srcChanged: el => scheduleLoad(el),
};

return { TextTrack, TextTrackList, TextTrackCue, TextTrackCueList, VTTCue };
})
