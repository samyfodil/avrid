// Service workers: navigator.serviceWorker's container and the
// registrations and workers it gives, and a service worker's global, its
// clients and the events it hears, over the registrations the host keeps
// for each origin (js/serviceworker.go), as Chrome has them.
(function (h, g, api, shared) {
'use strict';
const { DOMException, EventTarget, Event, needs, illegal } = api;
const made = Symbol();
const handlers = api.eventHandlers;

// The objects of the registrations and workers, by their ids, as each
// realm has one of each.
const regs = new Map();
const workers = new Map();
const regState = new WeakMap();
const workerState = new WeakMap();
const of = (map, o, name) => map.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();

class ServiceWorker extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('ServiceWorker');
		super();
	}
	get scriptURL() { return of(workerState, this).script; }
	get state() { return of(workerState, this).state; }
	postMessage(message, transfer = undefined) {
		needs("'postMessage' on 'ServiceWorker'", 1, arguments.length, true);
		const s = of(workerState, this);
		api.sendAway(message, api.transferOf(transfer, 'ServiceWorker'), (m, b, move) => h.swPostWorker(s.id, m, b, move), 'ServiceWorker');
	}
}
handlers(ServiceWorker.prototype, ['statechange', 'error']);
Object.defineProperty(ServiceWorker.prototype, Symbol.toStringTag, { configurable: true, value: 'ServiceWorker' });

// worker is the ServiceWorker of info, [id, script, state], made or
// updated; null for none. One whose state changed is added to changed,
// for statechange to be fired at it, or fired at now without changed.
function worker(info, changed = null) {
	if (!info) return null;
	const [id, script, state] = info;
	let w = workers.get(id);
	if (!w) {
		w = new ServiceWorker(made);
		workerState.set(w, { id, script, state });
		workers.set(id, w);
		return w;
	}
	const s = workerState.get(w);
	if (s.state !== state) {
		s.state = state;
		if (changed) changed.push(w);
		else api.fireNative(w, new Event('statechange'));
	}
	return w;
}

class NavigationPreloadManager {
	constructor(key) { if (key !== made) illegal('NavigationPreloadManager'); }
	enable() { return Promise.resolve(); }
	disable() { return Promise.resolve(); }
	setHeaderValue(value) { needs("'setHeaderValue' on 'NavigationPreloadManager'", 1, arguments.length, true); return Promise.resolve(); }
	getState() { return Promise.resolve({ enabled: false, headerValue: 'true' }); }
}
Object.defineProperty(NavigationPreloadManager.prototype, Symbol.toStringTag, { configurable: true, value: 'NavigationPreloadManager' });

class ServiceWorkerRegistration extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('ServiceWorkerRegistration');
		super();
	}
	get installing() { return of(regState, this).installing; }
	get waiting() { return of(regState, this).waiting; }
	get active() { return of(regState, this).active; }
	get scope() { return of(regState, this).scope; }
	get updateViaCache() { return of(regState, this).updateViaCache; }
	get navigationPreload() { const s = of(regState, this); return s.preload ??= new NavigationPreloadManager(made); }
	update() {
		const s = of(regState, this);
		return pending(pid => h.swUpdate(pid, s.id)).then(info => registration(info));
	}
	unregister() {
		const s = of(regState, this);
		return Promise.resolve().then(() => h.swUnregister(s.id));
	}
	showNotification(title, options = undefined) {
		const s = of(regState, this);
		return api.persistentNotes.show(s.id, s.active, arguments);
	}
	getNotifications(filter = undefined) {
		return api.persistentNotes.list(of(regState, this).id, filter);
	}
}
handlers(ServiceWorkerRegistration.prototype, ['updatefound']);
Object.defineProperty(ServiceWorkerRegistration.prototype, Symbol.toStringTag, { configurable: true, value: 'ServiceWorkerRegistration' });

// registration is the ServiceWorkerRegistration of info, made or
// updated: its workers set, and updatefound fired as a new one installs.
function registration(info) {
	const [id, scope, updateViaCache, installing, waiting, active] = info;
	let r = regs.get(id);
	if (!r) {
		r = new ServiceWorkerRegistration(made);
		regState.set(r, { id, scope });
		regs.set(id, r);
	}
	const s = regState.get(r);
	const was = s.installing;
	s.updateViaCache = updateViaCache;
	const changed = [];
	[s.installing, s.waiting, s.active] = [installing, waiting, active].map(i => worker(i, changed));
	for (const w of changed) api.fireNative(w, new Event('statechange'));
	if (s.installing && s.installing !== was && workerState.get(s.installing).state === 'installing') api.fireNative(r, new Event('updatefound'));
	return r;
}

// The promises the host settles, by id.
const promises = new Map();
let nextPromise = 0;
function pending(start) {
	return new Promise((resolve, reject) => {
		const id = ++nextPromise;
		promises.set(id, { resolve, reject });
		start(id);
	});
}
function settle(id, ok, value) {
	const p = promises.get(id);
	if (!p) return;
	promises.delete(id);
	if (ok) p.resolve(value);
	else p.reject(value[0] === 'TypeError' ? new TypeError(value[1]) : new DOMException(value[1], value[0]));
}

// heard is what the host tells of the origin's service workers.
let heard = () => {};
const listen = h.swListen((kind, ...args) => heard(kind, ...args));

let containerHooks;
const scriptURLs = ['http:', 'https:'];
const viaCache = ['imports', 'all', 'none'];

class ServiceWorkerContainer extends EventTarget {
	#controller = null;
	#ready;
	#readyResolve;
	#queue = [];
	#started = false;
	constructor(key) {
		if (key !== made) illegal('ServiceWorkerContainer');
		super();
		this.#ready = new Promise(r => { this.#readyResolve = r; });
	}
	get controller() { return this.#controller; }
	get ready() { return this.#ready; }
	register(scriptURL, options = undefined) {
		needs("'register' on 'ServiceWorkerContainer'", 1, arguments.length, true);
		const failed = m => `Failed to execute 'register' on 'ServiceWorkerContainer': ${m}`;
		try {
			const o = options ?? {};
			const type = o.type === undefined ? 'classic' : String(o.type);
			if (type !== 'classic' && type !== 'module')
				throw new TypeError(failed(`Failed to read the 'type' property from 'RegistrationOptions': The provided value '${type}' is not a valid enum value of type WorkerType.`));
			const uvc = o.updateViaCache === undefined ? 'imports' : String(o.updateViaCache);
			if (!viaCache.includes(uvc))
				throw new TypeError(failed(`Failed to read the 'updateViaCache' property from 'RegistrationOptions': The provided value '${uvc}' is not a valid enum value of type ServiceWorkerUpdateViaCache.`));
			const here = g.location.href, origin = g.location.origin;
			let script;
			try {
				script = new g.URL(String(scriptURL), here);
			} catch (e) {
				throw new TypeError(`Failed to register a ServiceWorker: The URL protocol of the script ('${String(scriptURL)}') is not supported.`);
			}
			if (!scriptURLs.includes(script.protocol))
				throw new TypeError(`Failed to register a ServiceWorker: The URL protocol of the script ('${script.href}') is not supported.`);
			if (script.origin !== origin)
				throw new DOMException(`Failed to register a ServiceWorker: The origin of the provided scriptURL ('${script.origin}') does not match the current origin ('${origin}').`, 'SecurityError');
			let scope;
			try {
				scope = o.scope === undefined ? new g.URL('./', script) : new g.URL(String(o.scope), here);
			} catch (e) {
				throw new TypeError(`Failed to register a ServiceWorker: The provided scope ('${String(o.scope)}') is not a valid URL.`);
			}
			if (!scriptURLs.includes(scope.protocol))
				throw new TypeError(`Failed to register a ServiceWorker: The URL protocol of the scope ('${scope.href}') is not supported.`);
			if (scope.origin !== origin)
				throw new DOMException(`Failed to register a ServiceWorker: The origin of the provided scope ('${scope.origin}') does not match the current origin ('${origin}').`, 'SecurityError');
			script.hash = '';
			scope.hash = '';
			return pending(pid => h.swRegister(pid, script.href, scope.href, type === 'module', uvc)).then(info => registration(info));
		} catch (e) {
			return Promise.reject(e);
		}
	}
	getRegistration(clientURL = undefined) {
		let u = g.location.href;
		if (clientURL !== undefined) {
			try {
				u = new g.URL(String(clientURL), u);
			} catch (e) {
				return Promise.reject(new TypeError(`Failed to execute 'getRegistration' on 'ServiceWorkerContainer': The provided documentURL ('${String(clientURL)}') is not a valid URL.`));
			}
			if (u.origin !== g.location.origin)
				return Promise.reject(new DOMException("Failed to execute 'getRegistration' on 'ServiceWorkerContainer': The origin of the provided documentURL ('" + u.origin + "') does not match the current origin ('" + g.location.origin + "').", 'SecurityError'));
			u = u.href;
		}
		const [info] = h.swRegistrations(u);
		return Promise.resolve().then(() => info ? registration(info) : undefined);
	}
	getRegistrations() {
		const infos = h.swRegistrations();
		return Promise.resolve().then(() => infos.map(registration));
	}
	startMessages() {
		if (this.#started) return;
		this.#started = true;
		const q = this.#queue;
		this.#queue = [];
		for (const e of q) api.fireNative(this, e);
	}
	static {
		containerHooks = {
			controller: (c, v) => { c.#controller = v; },
			ready: (c, r) => c.#readyResolve(r),
			message: (c, e) => c.#started ? api.fireNative(c, e) : c.#queue.push(e),
		};
	}
}
handlers(ServiceWorkerContainer.prototype, ['controllerchange', 'messageerror']);
{
	const d = Object.getOwnPropertyDescriptor(ServiceWorkerContainer.prototype, 'onmessage') ?? (handlers(ServiceWorkerContainer.prototype, ['message']), Object.getOwnPropertyDescriptor(ServiceWorkerContainer.prototype, 'onmessage'));
	Object.defineProperty(ServiceWorkerContainer.prototype, 'onmessage', {
		...d,
		set: { set onmessage(v) { d.set.call(this, v); this.startMessages(); } }.__lookupSetter__('onmessage'),
	});
}
Object.defineProperty(ServiceWorkerContainer.prototype, Symbol.toStringTag, { configurable: true, value: 'ServiceWorkerContainer' });

const out = { ServiceWorker, ServiceWorkerRegistration, ServiceWorkerContainer, NavigationPreloadManager };

// ── a window's container ──────────────────────────────────────────────

if (listen && listen[0] === 'window') {
	const [, clientId, ctl] = listen;
	const container = new ServiceWorkerContainer(made);
	out.container = container;
	containerHooks.controller(container, worker(ctl));
	const here = g.location.href;
	// ready resolves with the registration whose scope the window is in
	// once it has an active worker, as the window hears of it.
	const known = new Map(h.swRegistrations().map(info => [info[0], info]));
	let readied = false;
	const ready = () => {
		if (readied) return;
		let best;
		for (const info of known.values())
			if (here.startsWith(info[1]) && (!best || info[1].length > best[1].length)) best = info;
		if (best && best[5]) {
			readied = true;
			containerHooks.ready(container, registration(best));
		}
	};
	ready();
	// Messages wait for the document to be parsed, then come as they do.
	if (g.document.readyState === 'loading') g.document.addEventListener('DOMContentLoaded', () => container.startMessages(), { once: true });
	else Promise.resolve().then(() => container.startMessages());
	heard = (kind, ...args) => {
		switch (kind) {
		case 'reg': {
			const info = args[0];
			if (info[6]) known.delete(info[0]);
			else known.set(info[0], info);
			if (regs.has(info[0]) || info[5]) registration(info);
			ready();
			break;
		}
		case 'controller':
			containerHooks.controller(container, worker(args[0]));
			api.fireNative(container, new Event('controllerchange'));
			break;
		case 'settle':
			settle(...args);
			break;
		case 'message': {
			const [[data], origin, info, ports] = args;
			const e = new g.MessageEvent('message', { data, origin, ports: [...(ports ?? [])] });
			api.setMessageSource(e, worker(info));
			containerHooks.message(container, e);
			break;
		}
		}
	};
	void clientId;
}

// ── a service worker's global ─────────────────────────────────────────

if (listen && listen[0] === 'service') {
	const [, regInfo, selfInfo] = listen;
	const self = worker(selfInfo);
	const reg = registration(regInfo);

	class ExtendableEvent extends Event {
		constructor(type, init = undefined) {
			needs('ExtendableEvent', 1, arguments.length);
			super(type, init);
			lives.set(this, { promises: [], open: false });
		}
		waitUntil(f) {
			needs("'waitUntil' on 'ExtendableEvent'", 1, arguments.length, true);
			const l = lives.get(this);
			if (!l) throw new TypeError('Illegal invocation');
			if (!this.isTrusted) throw new DOMException("Failed to execute 'waitUntil' on 'ExtendableEvent': The event handler is already finished.", 'InvalidStateError');
			if (!l.open && l.promises.length === 0) throw new DOMException("Failed to execute 'waitUntil' on 'ExtendableEvent': The event handler is already finished and no extend lifetime promises are outstanding.", 'InvalidStateError');
			l.promises.push(Promise.resolve(f));
		}
	}
	const lives = new WeakMap();
	class InstallEvent extends ExtendableEvent {
		addRoutes() { return Promise.resolve(); }
	}
	const fetches = new WeakMap();
	class FetchEvent extends ExtendableEvent {
		constructor(type, init) {
			needs('FetchEvent', 2, arguments.length);
			if (!(init?.request instanceof g.Request)) throw new TypeError("Failed to construct 'FetchEvent': Failed to read the 'request' property from 'FetchEventInit': Required member is undefined.");
			super(type, init);
			fetches.set(this, { request: init.request, clientId: String(init.clientId ?? ''), resultingClientId: String(init.resultingClientId ?? ''),
				handled: init.handled ?? Promise.resolve(), preload: init.preloadResponse ?? Promise.resolve(), responded: false, open: false });
		}
		get request() { return of(fetches, this).request; }
		get clientId() { return of(fetches, this).clientId; }
		get resultingClientId() { return of(fetches, this).resultingClientId; }
		get replacesClientId() { return ''; }
		get handled() { return of(fetches, this).handled; }
		get preloadResponse() { return of(fetches, this).preload; }
		respondWith(r) {
			needs("'respondWith' on 'FetchEvent'", 1, arguments.length, true);
			const f = of(fetches, this);
			if (!f.open) throw new DOMException("Failed to execute 'respondWith' on 'FetchEvent': The event handler is already finished.", 'InvalidStateError');
			if (f.responded) throw new DOMException("Failed to execute 'respondWith' on 'FetchEvent': respondWith() was already called.", 'InvalidStateError');
			f.responded = true;
			f.response = Promise.resolve(r);
			this.stopImmediatePropagation();
		}
	}
	const messages = new WeakMap();
	class ExtendableMessageEvent extends ExtendableEvent {
		constructor(type, init = undefined) {
			needs('ExtendableMessageEvent', 1, arguments.length);
			super(type, init);
			messages.set(this, { data: init?.data ?? null, origin: String(init?.origin ?? ''), lastEventId: String(init?.lastEventId ?? ''),
				source: init?.source ?? null, ports: Object.freeze([...(init?.ports ?? [])]) });
		}
		get data() { return of(messages, this).data; }
		get origin() { return of(messages, this).origin; }
		get lastEventId() { return of(messages, this).lastEventId; }
		get source() { return of(messages, this).source; }
		get ports() { return of(messages, this).ports; }
	}

	// NotificationEvent is the event of a click on a notification the
	// registration shows, or its close, as Blink's NotificationEvent has
	// it; the user's activation, which a click gives, lets the worker
	// open or focus a window once while it lasts, as WaitUntilObserver
	// allows it for kWindowInteractionTimeout or until the event's
	// promises settle.
	const noteEvents = new WeakMap();
	class NotificationEvent extends ExtendableEvent {
		constructor(type, init) {
			needs('NotificationEvent', 2, arguments.length);
			const read = "Failed to construct 'NotificationEvent': Failed to read the 'notification' property from 'NotificationEventInit': ";
			const n = init?.notification;
			if (n === undefined) throw new TypeError(read + 'Required member is undefined.');
			if (!(n instanceof g.Notification)) throw new TypeError(read + "Failed to convert value to 'Notification'.");
			super(type, init);
			noteEvents.set(this, { notification: n, action: init.action === undefined ? '' : String(init.action),
				reply: init.reply === undefined ? '' : init.reply === null ? null : String(init.reply) });
		}
		get notification() { return of(noteEvents, this).notification; }
		get action() { return of(noteEvents, this).action; }
		get reply() { return of(noteEvents, this).reply; }
	}
	const windowTimeout = 10000;
	let interactions = 0;
	const interact = () => interactions > 0 && interactions--;

	const clientState = new WeakMap();
	class Client {
		constructor(key) { if (key !== made) illegal('Client'); }
		get id() { return of(clientState, this).id; }
		get url() { return of(clientState, this).url; }
		get type() { return of(clientState, this).type; }
		get frameType() { return of(clientState, this).frameType; }
		postMessage(message, transfer = undefined) {
			needs("'postMessage' on 'Client'", 1, arguments.length, true);
			const id = of(clientState, this).id;
			api.sendAway(message, api.transferOf(transfer, 'Client'), (m, b, move) => h.swPostClient(id, m, b, move), 'Client');
		}
	}
	class WindowClient extends Client {
		get focused() { return of(clientState, this).focused; }
		get visibilityState() { return of(clientState, this) && 'visible'; }
		focus() {
			const s = of(clientState, this);
			if (!interact()) return Promise.reject(new DOMException("Failed to execute 'focus' on 'WindowClient': Not allowed to focus a window.", 'InvalidAccessError'));
			return pending(pid => h.swFocus(pid, s.id)).then(client);
		}
		navigate(url) {
			needs("'navigate' on 'WindowClient'", 1, arguments.length, true);
			return Promise.reject(new TypeError("Failed to execute 'navigate' on 'WindowClient': Cannot navigate a client the service worker does not control."));
		}
	}
	const client = info => {
		if (!info) return null;
		const c = new WindowClient(made);
		const [id, url, type, frameType, focused = false] = info;
		clientState.set(c, { id, url, type, frameType, focused });
		return c;
	};
	class Clients {
		constructor(key) { if (key !== made) illegal('Clients'); }
		get(id) {
			needs("'get' on 'Clients'", 1, arguments.length, true);
			id = String(id);
			const info = h.swClients(true, 'all').find(c => c[0] === id);
			return Promise.resolve().then(() => info ? client(info) : undefined);
		}
		matchAll(options = undefined) {
			const all = !!options?.includeUncontrolled;
			const type = options?.type === undefined ? 'window' : String(options.type);
			if (!['window', 'worker', 'sharedworker', 'all'].includes(type))
				return Promise.reject(new TypeError(`Failed to execute 'matchAll' on 'Clients': Failed to read the 'type' property from 'ClientQueryOptions': The provided value '${type}' is not a valid enum value of type ClientType.`));
			const infos = h.swClients(all, type);
			return Promise.resolve().then(() => infos.map(client));
		}
		// ServiceWorkerClients::openWindow
		openWindow(url) {
			needs("'openWindow' on 'Clients'", 1, arguments.length, true);
			let u;
			try {
				u = new g.URL(String(url), g.location.href).href;
			} catch (e) {
				return Promise.reject(new TypeError(`Failed to execute 'openWindow' on 'Clients': The URL '${url}' is invalid.`));
			}
			if (u === 'about:blank') return Promise.reject(new TypeError("Failed to execute 'openWindow' on 'Clients': 'about:blank' is not allowed."));
			if (!interact()) return Promise.reject(new DOMException("Failed to execute 'openWindow' on 'Clients': Not allowed to open a window.", 'InvalidAccessError'));
			return pending(pid => h.swOpenWindow(pid, u)).then(client);
		}
		claim() {
			return Promise.resolve().then(() => {
				if (!h.swClaim()) throw new DOMException("Failed to execute 'claim' on 'Clients': Only the active worker can claim clients.", 'InvalidStateError');
			});
		}
	}
	for (const C of [ExtendableEvent, InstallEvent, FetchEvent, ExtendableMessageEvent, NotificationEvent, Client, WindowClient, Clients])
		Object.defineProperty(C.prototype, Symbol.toStringTag, { configurable: true, value: C.name });
	const clients = new Clients(made);
	Object.assign(out, { ExtendableEvent, InstallEvent, FetchEvent, ExtendableMessageEvent, NotificationEvent, Client, WindowClient, Clients });
	out.scope = {
		clients, registration: reg, serviceWorker: self,
		skipWaiting() { return Promise.resolve().then(() => { h.swSkipWaiting(); }); },
	};

	// extend runs e's listeners and waits on the promises they gave
	// waitUntil, settling as they all do: whether all fulfilled.
	const extend = e => {
		const l = lives.get(e);
		l.open = true;
		api.fireNative(g, e);
		l.open = false;
		const settleAll = () => {
			const ps = l.promises.splice(0);
			if (!ps.length) return Promise.resolve(true);
			return Promise.allSettled(ps).then(rs => settleAll().then(ok => ok && rs.every(r => r.status === 'fulfilled')));
		};
		return settleAll();
	};
	const network = (id, kind) => h.swRespond(id, kind);
	heard = (kind, ...args) => {
		switch (kind) {
		case 'reg':
			if (regs.has(args[0][0])) registration(args[0]);
			break;
		case 'settle':
			settle(...args);
			break;
		case 'install':
		case 'activate': {
			const [id] = args;
			const e = new (kind === 'install' ? InstallEvent : ExtendableEvent)(kind);
			extend(e).then(ok => h.swDone(id, ok));
			break;
		}
		case 'fetch': {
			const [id, [method, url, headers, mode, credentials, destination, cache, referrer, referrerPolicy], body, clientId, resultingClientId] = args;
			const init = { method, headers, credentials: credentials || 'same-origin', cache: cache || 'default' };
			if (body && method !== 'GET' && method !== 'HEAD') init.body = body;
			let req;
			try {
				req = new g.Request(url, init);
			} catch (e) {
				network(id, 'fallback');
				break;
			}
			const rec = api.requestRecord(req);
			rec.mode = mode || 'cors';
			rec.destination = destination === 'empty' ? '' : destination || '';
			if (referrer) rec.referrer = referrer;
			if (referrerPolicy) rec.referrerPolicy = referrerPolicy;
			let resolveHandled;
			const handled = new Promise(r => { resolveHandled = r; });
			const e = new FetchEvent('fetch', { request: req, clientId, resultingClientId, handled, cancelable: true });
			const f = fetches.get(e);
			f.open = true;
			lives.get(e).open = true;
			api.fireNative(g, e);
			lives.get(e).open = false;
			f.open = false;
			if (!f.responded) {
				resolveHandled();
				network(id, 'fallback');
				break;
			}
			f.response.then(async r => {
				if (!(r instanceof g.Response) || r.type === 'error') return network(id, 'error');
				const buf = await r.arrayBuffer();
				const pairs = [...r.headers];
				h.swRespond(id, 'response', r.status, r.statusText, pairs, buf);
				resolveHandled();
			}).catch(() => network(id, 'error'));
			break;
		}
		case 'message': {
			const [[data], origin, from, ports] = args;
			const e = new ExtendableMessageEvent('message', { data, origin, source: client(from), ports: [...(ports ?? [])] });
			extend(e);
			break;
		}
		case 'notificationclick':
		case 'notificationclose': {
			const [id, desc, data, i] = args;
			const n = api.persistentNotes.made(id, desc, data);
			const e = new NotificationEvent(kind, { notification: n, action: n.actions[i]?.action ?? '' });
			noteEvents.get(e).reply = null;
			if (kind === 'notificationclose') {
				extend(e);
				break;
			}
			interactions++;
			let spent = false;
			const spend = () => {
				if (!spent) interact();
				spent = true;
			};
			const timer = setTimeout(spend, windowTimeout);
			extend(e).then(() => {
				clearTimeout(timer);
				spend();
			});
			break;
		}
		}
	};
}

return out;
})
