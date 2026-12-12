// Go's functions are on every window; only the app's documents keep them.
const taken = {};
const take = name => {
	taken[name] = window[name];
	delete window[name];
};
for (const op of ['emit', 'ready', 'title', 'quit']) take(ops + op);
for (const [pkg, types] of Object.entries(bindings))
	for (const [type, methods] of Object.entries(types))
		for (const m of methods) take(`${pkg}.${type}.${m}`);
if (location.origin !== origin) return;
const op = name => taken[ops + name];

const go = {};
for (const [pkg, types] of Object.entries(bindings)) {
	go[pkg] = {};
	for (const [type, methods] of Object.entries(types)) {
		const t = go[pkg][type] = {};
		for (const m of methods) t[m] = taken[`${pkg}.${type}.${m}`];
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

const emit = op('emit'), title = op('title'), quit = op('quit');
const runtime = {
	EventsOn: (name, callback) => listen(name, callback, -1),
	EventsOnce: (name, callback) => listen(name, callback, 1),
	EventsOnMultiple: (name, callback, times) => listen(name, callback, times),
	EventsOff: (...names) => names.forEach(n => listeners.delete(n)),
	EventsEmit: (name, data) => {
		dispatch(name, data);
		emit(name, data);
	},
	WindowSetTitle: t => { title(String(t)); },
	Quit: () => { quit(); },
};

Object.defineProperty(window, 'go', {value: go, enumerable: true});
Object.defineProperty(window, 'runtime', {value: runtime, enumerable: true});

// The events Go emits come to the top window once its document is parsed
// and its scripts listen.
if (window === window.top) {
	const ready = () => op('ready')(dispatch);
	if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready, {once: true});
	else ready();
}
