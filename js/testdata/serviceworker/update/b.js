const events = [];
self.oninstall = e => events.push(['install', registration.active && registration.active.scriptURL.split('/').pop(), registration.installing === serviceWorker]);
self.onactivate = e => events.push(['activate', registration.active === serviceWorker, serviceWorker.state]);
self.onmessage = async e => {
	if (e.data === 'skip') {
		const p = skipWaiting();
		events.push(['skip', p instanceof Promise]);
		await p;
		e.source.postMessage('skipped');
	} else if (e.data === 'events') e.source.postMessage(events);
};
self.onfetch = e => e.respondWith(new Response('b'));
