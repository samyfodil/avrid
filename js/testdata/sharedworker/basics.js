// SharedWorker: connecting twice to one worker, its global, messages both
// ways, names, errors and the members of each interface.
const out = [];
const t = (k, v) => out.push(k + ' = ' + (typeof v === 'string' ? JSON.stringify(v) : String(v)));
const own = o => Object.getOwnPropertyNames(o).sort().join(',');
t('interface', own(SharedWorker.prototype));
t('length', SharedWorker.length);
for (const args of [[], [{}], ['data:,x', { type: 'bogus' }], ['http://other.example/w.js']]) {
	try {
		new SharedWorker(...args);
		t('err ' + args.length, 'ok');
	} catch (e) {
		t('err ' + JSON.stringify(args), e.name + ': ' + e.message);
	}
}
try { SharedWorker('x'); } catch (e) { t('call', e.name + ': ' + e.message); }
const src = `
let n = 0;
const ports = [];
onconnect = e => {
	n++;
	const p = e.ports[0];
	ports.push(p);
	p.postMessage({ n, name, ports: e.ports.length, data: e.data, origin: e.origin, type: e.type, isTrusted: e.isTrusted,
		ctor: e.constructor.name, global: self.constructor.name, proto: Object.getPrototypeOf(self.constructor.prototype).constructor.name,
		hasPost: typeof self.postMessage, hasClose: typeof self.close, onc: typeof self.onconnect, src: e.source === p });
	p.onmessage = m => {
		if (m.data === 'all') for (const q of ports) q.postMessage('to all');
		else p.postMessage('echo ' + m.data);
	};
};`;
const url = URL.createObjectURL(new Blob([src], { type: 'text/javascript' }));
const a = new SharedWorker(url, 'one'), b = new SharedWorker(url, { name: 'one' }), c = new SharedWorker(url, 'two');
t('port', [a.port.constructor.name, a.port === a.port, typeof a.onerror, a instanceof EventTarget].join());
const msgs = [];
const done = new Promise(res => {
	let want = 7;
	const got = (who, d) => { msgs.push(who + ': ' + JSON.stringify(d)); if (--want === 0) res(); };
	a.port.onmessage = e => got('a', e.data);
	b.port.onmessage = e => got('b', e.data);
	c.port.onmessage = e => got('c', e.data);
	a.port.postMessage('hi');
	b.port.postMessage('all');
});
Promise.race([done, new Promise(r => setTimeout(r, 30000))]).then(() => {
	for (const m of msgs.sort()) out.push(m);
	console.log(out.join('\n'));
});
