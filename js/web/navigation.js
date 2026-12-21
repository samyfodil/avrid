// The navigation API: the window's navigation, its entries of the session
// history, and the navigate event each navigation of the document fires
// first, which scripts may cancel, or intercept to stay in the document,
// as Chrome has them.
(function (h, g, api, shared) {
'use strict';
const { DOMException, EventTarget, Event, needs, illegal, document } = api;
const H = shared.history;
const made = Symbol();
const failed = (iface, op) => `Failed to execute '${op}' on '${iface}': `;
const aborted = () => new DOMException('Navigation was aborted', 'AbortError');
const invalid = (msg) => new DOMException(msg, 'InvalidStateError');
const sameOrigin = u => {
	try {
		return new g.URL(u).origin === H.here().origin;
	} catch {
		return false;
	}
};

// order puts the members names of C's prototype in that order, after the
// others.
const order = (C, names) => {
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(C.prototype, k);
		delete C.prototype[k];
		Object.defineProperty(C.prototype, k, d);
	}
};

// clone is the navigation API state v as it is kept, for operation op.
function clone(v, op) {
	try {
		return H.clone(v);
	} catch (e) {
		throw new DOMException(failed('Navigation', op) + `${typeof v === 'function' ? String(v) : e.message.replace(/ could not be cloned\.$/, '')} could not be cloned.`, 'DataCloneError');
	}
}

// ── entries ─────────────────────────────────────────────────────────────

// list is the entries of the session history the navigation API gives:
// the document's own, and those of other documents of its origin next to
// them.
// A document of an opaque origin has no entries, as Chrome's
// NavigationApi::HasEntriesAndEventsDisabled has it.
const opaque = !!h.sandboxed();
function list() {
	if (opaque) return [];
	const { before, after, entries } = H;
	let b = before.length;
	while (b > 0 && sameOrigin(before[b - 1].url)) b--;
	let a = 0;
	while (a < after.length && sameOrigin(after[a].url)) a++;
	return [...before.slice(b), ...entries, ...after.slice(0, a)];
}
const here = () => H.entries[H.current()];

const objects = new WeakMap(), records = new WeakMap();
const entryOf = rec => {
	let e = objects.get(rec);
	if (!e) {
		e = new NavigationHistoryEntry(made);
		objects.set(rec, e);
		records.set(e, rec);
	}
	return e;
};
const recordOf = o => records.get(o) ?? illegal('NavigationHistoryEntry');
const stateOf = rec => rec.navState === undefined ? undefined : H.clone(rec.navState);

class NavigationHistoryEntry extends EventTarget {
	constructor(t) {
		if (t !== made) illegal('NavigationHistoryEntry');
		super();
	}
	get key() { return recordOf(this).key; }
	get id() { return recordOf(this).id; }
	get url() { return recordOf(this).url; }
	get index() { return list().indexOf(recordOf(this)); }
	get sameDocument() { return H.ours.has(recordOf(this)); }
	getState() { return stateOf(recordOf(this)); }
}
api.eventHandlers(NavigationHistoryEntry.prototype, ['dispose']);
order(NavigationHistoryEntry, 'getState');

const destinations = new WeakMap();
const destinationOf = o => destinations.get(o) ?? illegal('NavigationDestination');
class NavigationDestination {
	constructor(t, d) {
		if (t !== made) illegal('NavigationDestination');
		destinations.set(this, d);
	}
	get key() { return destinationOf(this).key; }
	get id() { return destinationOf(this).id; }
	get url() { return destinationOf(this).url; }
	get index() { return destinationOf(this).index; }
	get sameDocument() { return destinationOf(this).sameDocument; }
	getState() { const d = destinationOf(this); return d.state === undefined ? undefined : H.clone(d.state); }
}

const transitions = new WeakMap();
const transitionOf = o => transitions.get(o) ?? illegal('NavigationTransition');
class NavigationTransition {
	constructor(t, d) {
		if (t !== made) illegal('NavigationTransition');
		transitions.set(this, d);
	}
	get navigationType() { return transitionOf(this).type; }
	get from() { return transitionOf(this).from; }
	get finished() { return transitionOf(this).finished; }
	get committed() { return transitionOf(this).committed; }
}

const activations = new WeakMap();
const activationOf = o => activations.get(o) ?? illegal('NavigationActivation');
class NavigationActivation {
	constructor(t, d) {
		if (t !== made) illegal('NavigationActivation');
		activations.set(this, d);
	}
	get entry() { return activationOf(this).entry; }
	get from() { return activationOf(this).from; }
	get navigationType() { return activationOf(this).type; }
}

// ── events ──────────────────────────────────────────────────────────────

const required = (iface, dict, init, k) => {
	if (init?.[k] === undefined) throw new TypeError(`Failed to construct '${iface}': Failed to read the '${k}' property from '${dict}': Required member is undefined.`);
	return init[k];
};
const types = ['push', 'replace', 'reload', 'traverse'];
const navType = (iface, v) => {
	const s = String(v);
	if (!types.includes(s)) throw new TypeError(`Failed to construct '${iface}': Failed to read the 'navigationType' property from '${iface}Init': The provided value '${s}' is not a valid enum value of type NavigationType.`);
	return s;
};

// navigations holds of each navigate event the browser fires the
// navigation it is of.
const navigations = new WeakMap();
const navEvents = new WeakMap();
const navEventOf = o => navEvents.get(o) ?? illegal('NavigateEvent');
class NavigateEvent extends Event {
	constructor(type, init) {
		needs('NavigateEvent', 2, arguments.length);
		super(type, init);
		const destination = required('NavigateEvent', 'NavigateEventInit', init, 'destination');
		if (!destinations.has(destination)) throw new TypeError("Failed to construct 'NavigateEvent': Failed to read the 'destination' property from 'NavigateEventInit': Failed to convert value to 'NavigationDestination'.");
		const signal = required('NavigateEvent', 'NavigateEventInit', init, 'signal');
		if (!(signal instanceof g.AbortSignal)) throw new TypeError("Failed to construct 'NavigateEvent': Failed to read the 'signal' property from 'NavigateEventInit': Failed to convert value to 'AbortSignal'.");
		navEvents.set(this, {
			navigationType: init.navigationType === undefined ? 'push' : navType('NavigateEvent', init.navigationType),
			destination, signal,
			canIntercept: !!init.canIntercept, userInitiated: !!init.userInitiated, hashChange: !!init.hashChange,
			formData: init.formData ?? null, downloadRequest: init.downloadRequest == null ? null : String(init.downloadRequest),
			info: init.info, hasUAVisualTransition: !!init.hasUAVisualTransition, sourceElement: init.sourceElement ?? null,
		});
	}
	get navigationType() { return navEventOf(this).navigationType; }
	get destination() { return navEventOf(this).destination; }
	get canIntercept() { return navEventOf(this).canIntercept; }
	get userInitiated() { return navEventOf(this).userInitiated; }
	get hashChange() { return navEventOf(this).hashChange; }
	get signal() { return navEventOf(this).signal; }
	get formData() { return navEventOf(this).formData; }
	get downloadRequest() { return navEventOf(this).downloadRequest; }
	get info() { return navEventOf(this).info; }
	intercept(options = undefined) {
		const e = navEventOf(this), nv = navigations.get(this), op = failed('NavigateEvent', 'intercept');
		if (!nv) throw invalid(op + 'intercept() may only be called on a trusted event.');
		if (!e.canIntercept) throw new DOMException(op + `A navigation with URL '${e.destination.url}' cannot be intercepted by in a window with origin '${H.here().origin}' and URL '${H.here().href}'.`, 'SecurityError');
		if (!nv.dispatching) throw invalid(op + 'intercept() may only be called while the navigate event is being dispatched.');
		if (this.defaultPrevented) throw invalid(op + 'intercept() may not be called on a canceled event.');
		const o = options ?? {};
		if (o.handler !== undefined) {
			if (typeof o.handler !== 'function') throw new TypeError(op + "Failed to read the 'handler' property from 'NavigationInterceptOptions': The provided value is not of type 'NavigationInterceptHandler'.");
			nv.handlers.push(o.handler);
		}
		for (const [k, vals] of [['focusReset', ['after-transition', 'manual']], ['scroll', ['after-transition', 'manual']]]) {
			if (o[k] === undefined) continue;
			const v = String(o[k]);
			if (!vals.includes(v)) throw new TypeError(op + `Failed to read the '${k}' property from 'NavigationInterceptOptions': The provided value '${v}' is not a valid enum value of type ${k === 'scroll' ? 'NavigationScrollBehavior' : 'NavigationFocusReset'}.`);
			nv[k] = v;
		}
		nv.intercepted = true;
	}
	scroll() {
		const nv = navigations.get(this), op = failed('NavigateEvent', 'scroll');
		if (!nv?.intercepted || !nv.done) throw invalid(op + 'scroll() must be called after commit.');
		if (nv.scrolled) throw invalid(op + 'scroll() already called.');
		scrollFor(nv);
	}
	get hasUAVisualTransition() { return navEventOf(this).hasUAVisualTransition; }
	get sourceElement() { return navEventOf(this).sourceElement; }
}

const changes = new WeakMap();
const changeOf = o => changes.get(o) ?? illegal('NavigationCurrentEntryChangeEvent');
class NavigationCurrentEntryChangeEvent extends Event {
	constructor(type, init) {
		needs('NavigationCurrentEntryChangeEvent', 2, arguments.length);
		super(type, init);
		const from = required('NavigationCurrentEntryChangeEvent', 'NavigationCurrentEntryChangeEventInit', init, 'from');
		if (!records.has(from)) throw new TypeError("Failed to construct 'NavigationCurrentEntryChangeEvent': Failed to read the 'from' property from 'NavigationCurrentEntryChangeEventInit': Failed to convert value to 'NavigationHistoryEntry'.");
		changes.set(this, { navigationType: init.navigationType == null ? null : navType('NavigationCurrentEntryChangeEvent', init.navigationType), from });
	}
	get navigationType() { return changeOf(this).navigationType; }
	get from() { return changeOf(this).from; }
}

// ── navigations ─────────────────────────────────────────────────────────

let navigation, ongoing = null, transition = null;

// result is a navigation's committed and finished promises, marked
// handled, with what settles them.
function result() {
	const r = { done: false };
	r.committed = new Promise((ok, no) => { r.commit = ok; r.failCommit = no; });
	r.finished = new Promise((ok, no) => { r.finish = ok; r.failFinish = no; });
	r.committed.catch(() => {});
	r.finished.catch(() => {});
	r.abort = (err = aborted()) => {
		if (!r.done) r.failCommit(err);
		r.failFinish(err);
	};
	return r;
}
const promises = r => ({ committed: r.committed, finished: r.finished });
const early = err => {
	const r = result();
	r.abort(err);
	return promises(r);
};

// messageOf is what navigateerror says of err, as Chrome has it.
const messageOf = err => err instanceof DOMException ? 'Uncaught ' : err instanceof Error ? `Uncaught ${err.name}: ${err.message}` : `Uncaught ${String(err)}`;

// fail ends navigation nv with err: its signal aborted if abort is set,
// navigateerror fired and its promises and transition rejected.
function fail(nv, err, abort) {
	if (ongoing === nv) ongoing = null;
	if (abort) nv.ac.abort(err);
	api.fireNative(navigation, new g.ErrorEvent('navigateerror', { message: messageOf(err), error: err, filename: '', lineno: 0, colno: 0 }));
	if (transition?.nv === nv) {
		if (!nv.done) transition.failCommit(err);
		transition.reject(err);
		transition = null;
	}
	nv.result?.abort(err);
}

// begin fires the navigate event of a navigation the document makes: kind
// push, replace, reload or traverse to url, staying in it if same, to
// entry if it is one, as how has it. It gives back the navigation unless
// it was canceled.
function begin({ kind, url, same, hashChange, entry, how }) {
	if (ongoing) fail(ongoing, aborted(), true);
	const traverse = kind === 'traverse';
	const nv = { kind, how, result: how.result, ac: new g.AbortController(), handlers: [], intercepted: false, dispatching: true, url };
	const state = traverse ? entry.navState : how.navState;
	const destination = new NavigationDestination(made, { url, key: entry?.key ?? '', id: entry?.id ?? '', index: entry ? list().indexOf(entry) : -1, sameDocument: same, state });
	let formData = null;
	if (how.form) {
		formData = new g.FormData();
		for (const [n, v, file, type] of how.form.entries) {
			if (file === undefined) formData.append(n, v);
			else formData.append(n, new g.File([v], file, { type }));
		}
	}
	const ev = new NavigateEvent('navigate', { cancelable: !traverse || same, navigationType: kind, destination, signal: nv.ac.signal,
		canIntercept: sameOrigin(url) && (!traverse || same), userInitiated: !!how.user, hashChange, formData, info: how.info, sourceElement: how.source ?? null });
	navigations.set(ev, nv);
	ongoing = nv;
	api.fireNative(navigation, ev);
	nv.dispatching = false;
	if (ongoing !== nv) return null;
	if (ev.defaultPrevented) {
		fail(nv, aborted(), true);
		return null;
	}
	if (nv.intercepted) {
		const t = { nv };
		const finished = new Promise((ok, no) => { t.resolve = ok; t.reject = no; });
		const committed = new Promise((ok, no) => { t.commit = ok; t.failCommit = no; });
		finished.catch(() => {});
		committed.catch(() => {});
		t.object = new NavigationTransition(made, { type: kind, from: entryOf(here()), finished, committed });
		transition = t;
	}
	nv.committed = c => committed(nv, c);
	return nv;
}

// committed carries on navigation nv once the document's session history
// has its entry, c the entry left and those dropped: currententrychange
// fires, the dropped entries are disposed of, and the navigation finishes
// once the handlers that intercepted it settle, else in a task of its own,
// or now for a traversal.
function committed(nv, c) {
	api.fireNative(navigation, new NavigationCurrentEntryChangeEvent('currententrychange', { navigationType: nv.kind, from: entryOf(c.from) }));
	for (const rec of c.dropped) {
		const e = objects.get(rec);
		if (e && rec !== here()) api.fireNative(e, new Event('dispose'));
	}
	nv.done = true;
	if (transition?.nv === nv) transition.commit();
	if (nv.result) {
		nv.result.done = true;
		nv.result.commit(entryOf(here()));
	}
	if (nv.intercepted) {
		const ps = nv.handlers.map(fn => {
			try {
				return Promise.resolve(fn());
			} catch (e) {
				return Promise.reject(e);
			}
		});
		Promise.all(ps).then(() => succeed(nv), e => {
			if (ongoing === nv) fail(nv, e, false);
		});
	} else if (nv.kind === 'traverse') succeed(nv);
	else H.task(() => succeed(nv));
}

// succeed ends navigation nv as done: after an intercepted one the focus
// is reset and the document scrolled, unless its handlers do that, then
// navigatesuccess fires and its transition and promises resolve.
function succeed(nv) {
	if (ongoing !== nv) return;
	ongoing = null;
	if (nv.intercepted) {
		if (nv.focusReset !== 'manual') {
			const f = document.activeElement;
			if (f && f !== document.body) f.blur();
		}
		if (nv.scroll !== 'manual' && !nv.scrolled) scrollFor(nv);
	}
	api.fireNative(navigation, new Event('navigatesuccess'));
	if (transition?.nv === nv) {
		const t = transition;
		transition = null;
		t.resolve();
	}
	nv.result?.finish(entryOf(here()));
}

// scrollFor scrolls the document as navigation nv has it: to the scroll
// position of the entry traversed or reloaded, else to the fragment of
// its URL or the top.
function scrollFor(nv) {
	nv.scrolled = true;
	if (nv.kind === 'traverse' || nv.kind === 'reload') H.restore(here());
	else if (nv.url.includes('#')) H.scrollToFragment(H.fragmentOf(nv.url));
	else g.scrollTo(0, 0);
}

// ── the window's navigation ─────────────────────────────────────────────

const op = name => failed('Navigation', name);
const isNavigation = o => {
	if (o !== navigation) illegal('Navigation');
};

// go traverses to entry rec as how has it, giving back its promises.
function go(rec, how) {
	const r = result();
	const i = H.entries.indexOf(rec);
	if (i >= 0) H.task(() => H.traverse(i, { ...how, result: r }));
	else {
		const b = H.before.indexOf(rec);
		h.traverse(b >= 0 ? b - H.before.length : H.after.indexOf(rec) + 1);
	}
	return promises(r);
}

class Navigation extends EventTarget {
	constructor(t) {
		if (t !== made) illegal('Navigation');
		super();
	}
	get currentEntry() { isNavigation(this); return opaque ? null : entryOf(here()); }
	get transition() { isNavigation(this); return transition?.object ?? null; }
	get activation() { isNavigation(this); return activation; }
	get canGoBack() { isNavigation(this); return list().indexOf(here()) > 0; }
	get canGoForward() { isNavigation(this); const l = list(); return l.indexOf(here()) < l.length - 1; }
	back(options = undefined) {
		isNavigation(this);
		const l = list(), i = l.indexOf(here());
		if (i <= 0) return early(invalid('Cannot go back'));
		return go(l[i - 1], { info: options?.info });
	}
	entries() { isNavigation(this); return list().map(entryOf); }
	forward(options = undefined) {
		isNavigation(this);
		const l = list(), i = l.indexOf(here());
		if (i < 0 || i >= l.length - 1) return early(invalid('Cannot go forward'));
		return go(l[i + 1], { info: options?.info });
	}
	navigate(url, options = undefined) {
		isNavigation(this);
		needs(`'navigate' on 'Navigation'`, 1, arguments.length, true);
		const o = options ?? {};
		const mode = o.history === undefined ? 'auto' : String(o.history);
		if (!['auto', 'push', 'replace'].includes(mode)) throw new TypeError(op('navigate') + `Failed to read the 'history' property from 'NavigationNavigateOptions': The provided value '${mode}' is not a valid enum value of type NavigationHistoryBehavior.`);
		let to;
		try {
			to = new g.URL(String(url), H.here().href);
		} catch {
			return early(new DOMException(op('navigate') + `Invalid URL '${String(url)}'.`, 'SyntaxError'));
		}
		if (to.protocol === 'javascript:') return early(aborted());
		let navState;
		try {
			navState = o.state === undefined ? undefined : clone(o.state, 'navigate');
		} catch (e) {
			return early(e);
		}
		const r = result();
		H.navigate(to.href, mode === 'replace' || mode === 'auto' && to.href === H.here().href, { info: o.info, navState, result: r });
		return promises(r);
	}
	reload(options = undefined) {
		isNavigation(this);
		const o = options ?? {};
		let navState = here().navState;
		try {
			if (o.state !== undefined) navState = clone(o.state, 'reload');
		} catch (e) {
			return early(e);
		}
		const r = result();
		H.navigate(H.here().href, false, { reload: true, info: o.info, navState, result: r });
		return promises(r);
	}
	traverseTo(key, options = undefined) {
		isNavigation(this);
		needs(`'traverseTo' on 'Navigation'`, 1, arguments.length, true);
		const rec = list().find(e => e.key === String(key));
		if (!rec) return early(invalid('Invalid key'));
		if (rec === here()) {
			const r = result();
			r.done = true;
			r.commit(entryOf(rec));
			r.finish(entryOf(rec));
			return promises(r);
		}
		return go(rec, { info: options?.info });
	}
	updateCurrentEntry(options) {
		isNavigation(this);
		needs(`'updateCurrentEntry' on 'Navigation'`, 1, arguments.length, true);
		if (options?.state === undefined) throw new TypeError(op('updateCurrentEntry') + "Failed to read the 'state' property from 'NavigationUpdateCurrentEntryOptions': Required member is undefined.");
		const rec = here();
		rec.navState = clone(options.state, 'updateCurrentEntry');
		api.fireNative(navigation, new NavigationCurrentEntryChangeEvent('currententrychange', { navigationType: null, from: entryOf(rec) }));
	}
}
api.eventHandlers(Navigation.prototype, ['navigate', 'navigatesuccess', 'navigateerror', 'currententrychange']);
order(Navigation, 'back entries forward navigate reload traverseTo updateCurrentEntry');
navigation = new Navigation(made);

// activation is how the document was reached: the entry it loaded as, the
// one it came from if of its origin, and how.
const { session } = H;
let from = null;
if (session.from.url && sameOrigin(session.from.url)) {
	const rec = list().find(e => e.key === session.from.key) ?? { url: session.from.url, key: session.from.key ?? '', id: session.from.id ?? '' };
	from = entryOf(rec);
}
const activation = new NavigationActivation(made, { from, entry: entryOf(H.activated), type: session.how || 'push' });

shared.navigation = { begin, object: navigation };

return { Navigation, NavigationHistoryEntry, NavigateEvent, NavigationDestination, NavigationTransition, NavigationActivation,
	NavigationCurrentEntryChangeEvent };
})
