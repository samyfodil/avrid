// Go's functions are on every window; only the app's documents keep them.
const name = (path, type, m) => `avrid.${path ? path.replaceAll('/', '.') + '.' : ''}${type}.${m}`;
const taken = {};
const take = name => {
	taken[name] = window[name];
	delete window[name];
};
for (const op of ['emit', 'ready', 'title', 'quit', 'close', 'size', 'minSize', 'maxSize', 'move', 'center', 'minimize', 'getSize', 'getPosition',
	'toggleMaximize', 'startMove', 'startResize', 'openFile', 'openDirectory', 'saveFile', 'message', 'openURL'])
	take(ops + op);
for (const [path, types] of Object.entries(bindings))
	for (const [type, methods] of Object.entries(types))
		for (const m of methods) take(name(path, type, m));
if (location.origin !== origin) return;
const op = name => taken[ops + name];

// avrid has the bound types by their packages' paths: avrid.Greeter for
// one at the root, avrid.store.Store for one in store.
const avrid = {};
for (const [path, types] of Object.entries(bindings)) {
	let o = avrid;
	for (const seg of path ? path.split('/') : []) o = o[seg] ??= {};
	for (const [type, methods] of Object.entries(types)) {
		const t = o[type] = {};
		for (const m of methods) t[m] = taken[name(path, type, m)];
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
	WindowSetSize: (w, h) => { op('size')(Number(w), Number(h)); },
	WindowGetSize: () => Promise.resolve(op('getSize')()),
	WindowSetMinSize: (w, h) => { op('minSize')(Number(w), Number(h)); },
	WindowSetMaxSize: (w, h) => { op('maxSize')(Number(w), Number(h)); },
	WindowSetPosition: (x, y) => { op('move')(Number(x), Number(y)); },
	WindowGetPosition: () => Promise.resolve(op('getPosition')()),
	WindowCenter: () => { op('center')(); },
	WindowMinimize: () => { op('minimize')(); },
	WindowToggleMaximize: () => { op('toggleMaximize')(); },
	WindowStartMove: () => { op('startMove')(); },
	WindowStartResize: edge => { op('startResize')(String(edge)); },
	WindowClose: () => { op('close')(); },
	OpenFileDialog: accept => op('openFile')(String(accept ?? ''), false),
	OpenMultipleFilesDialog: accept => op('openFile')(String(accept ?? ''), true),
	OpenDirectoryDialog: () => op('openDirectory')(),
	SaveFileDialog: name => op('saveFile')(String(name ?? '')),
	MessageDialog: ({type = 'info', title = '', message = '', cancel = false} = {}) =>
		op('message')(String(type), String(title), String(message), Boolean(cancel)),
	OpenURL: url => op('openURL')(String(url ?? '')),
	OnDrop: callback => listen('avrid:drop', callback, -1),
	Quit: () => { quit(); },
};

Object.defineProperty(window, 'avrid', {value: avrid, enumerable: true});
Object.defineProperty(window, 'runtime', {value: runtime, enumerable: true});

// The events Go emits come to the top window once its document is parsed
// and its scripts listen.
if (window === window.top) {
	const ready = () => op('ready')(dispatch);
	if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready, {once: true});
	else ready();
}
