self.onmessage = async e => {
	if (e.data === 'claim') {
		await clients.claim();
		e.source.postMessage('claimed');
	}
};
self.onfetch = e => e.respondWith(new Response('a'));
