const desktop = window.__avridDesktop;
delete window.__avridDesktop;
// Only the app's own documents talk to Go, not the about:blank the window
// opens on.
if (location.origin !== origin) return;
const call = (op, ...args) => desktop(op, ...args);

const go = {};
for (const [pkg, types] of Object.entries(bindings)) {
	go[pkg] = {};
	for (const [type, methods] of Object.entries(types)) {
		const t = go[pkg][type] = {};
		for (const m of methods) {
			const method = `${pkg}.${type}.${m}`;
			t[m] = (...args) => call('call', method, args);
		}
	}
}

const listeners = new Map();

function listen(name, callback, times) {
	const l = {callback, times};
	if (!listeners.has(name)) listeners.set(name, []);
	listeners.get(name).push(l);
	return () => {
		const ls = listeners.get(name);
		const i = ls ? ls.indexOf(l) : -1;
		if (i >= 0) ls.splice(i, 1);
		if (ls && ls.length === 0) listeners.delete(name);
	};
}

function dispatch(name, data) {
	const ls = listeners.get(name);
	if (!ls) return;
	for (const l of [...ls]) {
		if (l.times > 0 && --l.times === 0) ls.splice(ls.indexOf(l), 1);
		try {
			l.callback(data);
		} catch (e) {
			console.error(e);
		}
	}
	if (ls.length === 0) listeners.delete(name);
}

const runtime = {
	EventsOn: (name, callback) => listen(name, callback, -1),
	EventsOnce: (name, callback) => listen(name, callback, 1),
	EventsOnMultiple: (name, callback, times) => listen(name, callback, times),
	EventsOff: (...names) => names.forEach(n => listeners.delete(n)),
	EventsEmit: async (name, data) => {
		dispatch(name, data);
		await call('emit', name, data ?? null);
	},
	WindowSetTitle: async title => { await call('title', String(title)); },
	Quit: async () => { await call('quit'); },
};

Object.defineProperty(window, 'go', {value: go, enumerable: true});
Object.defineProperty(window, 'runtime', {value: runtime, enumerable: true});

// The events Go emits come to the top window once its document is parsed
// and its scripts listen: Go calls the function under this symbol with
// them, and keeps them until it is there.
if (window === window.top) {
	const ready = () => {
		Object.defineProperty(window, Symbol.for('avrid.desktop.events'), {value: evs => evs.forEach(e => dispatch(e.name, e.data))});
		call('ready').catch(() => {});
	};
	if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready, {once: true});
	else ready();
}
