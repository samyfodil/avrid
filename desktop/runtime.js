const base = '/__desktop/';

async function post(op, body) {
	const r = await fetch(base + op, {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body ?? {})});
	if (!r.ok) throw new Error(`desktop: ${op}: ${r.status} ${r.statusText}`);
	const answer = await r.json();
	if ('error' in answer) throw new Error(answer.error);
	return answer.result;
}

const go = {};
for (const [pkg, types] of Object.entries(bindings)) {
	go[pkg] = {};
	for (const [type, methods] of Object.entries(types)) {
		const t = go[pkg][type] = {};
		for (const m of methods) {
			const method = `${pkg}.${type}.${m}`;
			t[m] = (...args) => post('call', {method, args});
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
		await post('emit', {name, data});
	},
	WindowSetTitle: async title => { await post('title', {title: String(title)}); },
	Quit: async () => { await post('quit'); },
};

Object.defineProperty(window, 'go', {value: go, enumerable: true});
Object.defineProperty(window, 'runtime', {value: runtime, enumerable: true});

if (window === window.top) {
	(async () => {
		let after = 0;
		for (;;) {
			let events;
			try {
				events = await post('events', {after});
			} catch {
				await new Promise(r => setTimeout(r, 1000));
				continue;
			}
			for (const e of events) {
				after = e.id;
				dispatch(e.name, e.data);
			}
		}
	})();
	const ready = () => post('ready').catch(() => {});
	if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready, {once: true});
	else ready();
}
