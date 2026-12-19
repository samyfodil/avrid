const events = [];
const seen = [];
const own = o => Object.getOwnPropertyNames(o).filter(k => k !== 'constructor').sort().join(',');
const err = e => e ? e.name + ': ' + e.message : 'none';
self.addEventListener('install', e => {
	events.push(['install', e.constructor.name, typeof e.waitUntil, e.cancelable, e.isTrusted]);
	e.waitUntil(new Promise(r => setTimeout(r, 10)));
});
self.addEventListener('activate', e => events.push(['activate', e.constructor.name, registration.active && registration.active.state]));
self.addEventListener('fetch', e => {
	const u = new URL(e.request.url).pathname.slice(1);
	seen.push([u, e.request.method, e.request.mode, e.request.destination, e.constructor.name, typeof e.clientId, e.resultingClientId, e.request.headers.get('x-a')]);
	if (u === 'pass.txt') return;
	if (u === 'error') return e.respondWith(Response.error());
	if (u === 'status404') return e.respondWith(new Response('nope', { status: 404, statusText: 'Gone', headers: { 'x-sw': '1' } }));
	if (u === 'late') {
		setTimeout(() => { try { e.respondWith(new Response('late')); } catch (x) { seen.push(err(x)); } }, 0);
		return;
	}
	if (u === 'post') return e.respondWith(e.request.text().then(t => new Response('posted ' + t)));
	e.respondWith(new Response('sw ' + u, { headers: { 'x-sw': '1' } }));
	try { e.respondWith(new Response('twice')); } catch (x) { seen.push(err(x)); }
});
self.addEventListener('message', async e => {
	const reply = v => e.source.postMessage(v);
	switch (e.data) {
	case 'shape':
		return reply([String(self), own(ServiceWorkerGlobalScope.prototype), Object.getPrototypeOf(ServiceWorkerGlobalScope.prototype).constructor.name, e.constructor.name, e.source.constructor.name, e.origin, typeof self.postMessage, typeof self.close, registration.scope, self.serviceWorker && self.serviceWorker.state, own(Clients.prototype), own(Client.prototype), own(WindowClient.prototype)]);
	case 'events':
		return reply(events);
	case 'claim':
		await clients.claim();
		return reply('claimed');
	case 'seen':
		return reply(seen);
	case 'clients': {
		const all = await clients.matchAll();
		const any = await clients.matchAll({ includeUncontrolled: true, type: 'all' });
		const one = await clients.get(e.source.id);
		return reply([all.length, any.length, all.map(c => [c.url, c.type, c.frameType, c.constructor.name, typeof c.id]), one === undefined ? 'undefined' : one.url, String(await clients.get('nope'))]);
	}
	}
});
