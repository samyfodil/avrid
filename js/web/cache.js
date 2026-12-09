// The Cache API: caches, the CacheStorage of the origin, and the caches it
// opens, whose requests and responses the host keeps (js/cachestorage.go)
// for the origin's pages, frames and workers, one for each URL, as Chrome
// keeps them.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs, illegal, setTimer } = api;
const made = Symbol();
const fail = (iface, op) => `Failed to execute '${op}' on '${iface}': `;
// tick settles as a task does, as the host answers.
const tick = () => new Promise(resolve => setTimer(resolve, 0, [], false));
const requestOf = r => r instanceof g.Request ? r : new g.Request(r);
const noFragment = u => u.replace(/#.*$/s, '');
const queryOf = (req, options) => req === undefined ? undefined : JSON.stringify({
	url: noFragment(req.url), method: req.method, headers: [...req.headers],
	ignoreSearch: !!options?.ignoreSearch, ignoreMethod: !!options?.ignoreMethod, ignoreVary: !!options?.ignoreVary,
});
// found is the responses, or with requests the requests, of the entries
// of the cache of handle that query matches, the first only unless all.
function found(handle, query, all, requests = false) {
	const [meta, ...bodies] = h.cacheMatch(handle, query, all, !requests);
	g.Response; // loads fetch.js, which gives shared its cachedResponse
	return JSON.parse(meta).map((e, i) => requests ? new g.Request(e.url, { method: e.method, headers: e.reqHeaders }) : shared.cachedResponse(e, bodies[i]));
}
// checkRequest throws what Chrome does for a request a cache cannot keep.
function checkRequest(req, op) {
	const scheme = new g.URL(req.url).protocol.slice(0, -1);
	if (scheme !== 'http' && scheme !== 'https') throw new TypeError(`${fail('Cache', op)}Request scheme '${scheme}' is unsupported`);
	if (req.method !== 'GET') throw new TypeError(`${fail('Cache', op)}Request method '${req.method}' is unsupported`);
}
// putting checks response, which a cache keeps for req, and takes its
// record and body, which then is used.
function putting(req, response, op) {
	const f = fail('Cache', op);
	if (response.status === 206) throw new TypeError(f + 'Partial response (status code 206) is unsupported');
	if ((response.headers.get('vary') ?? '').split(',').some(v => v.trim() === '*')) throw new TypeError(f + 'Vary header contains *');
	if (response.bodyUsed || response.body?.locked) throw new TypeError(f + 'Response body is already used');
	const { rec, body } = shared.cacheRecord(response);
	return body.then(bytes => [JSON.stringify({ url: noFragment(req.url), method: req.method, reqHeaders: [...req.headers], ...rec }), bytes]);
}

const handles = new WeakMap();
const handleOf = c => handles.get(c) ?? (() => { throw new TypeError('Illegal invocation'); })();
class Cache {
	constructor(key, handle) {
		if (key !== made) illegal('Cache');
		handles.set(this, handle);
	}
	async match(request, options = undefined) {
		needs("'match' on 'Cache'", 1, arguments.length, true);
		const handle = handleOf(this), query = queryOf(requestOf(request), options);
		await tick();
		return found(handle, query, false)[0];
	}
	async matchAll(request = undefined, options = undefined) {
		const handle = handleOf(this), query = queryOf(request === undefined ? undefined : requestOf(request), options);
		await tick();
		return found(handle, query, true);
	}
	async add(request) {
		needs("'add' on 'Cache'", 1, arguments.length, true);
		return addAll(this, [request], 'add');
	}
	async addAll(requests) {
		needs("'addAll' on 'Cache'", 1, arguments.length, true);
		if (requests === null || typeof requests !== 'object' && typeof requests !== 'function' || typeof requests[Symbol.iterator] !== 'function')
			throw new TypeError(fail('Cache', 'addAll') + 'The provided value cannot be converted to a sequence.');
		return addAll(this, [...requests], 'addAll');
	}
	async put(request, response) {
		needs("'put' on 'Cache'", 2, arguments.length, true);
		const handle = handleOf(this), req = requestOf(request);
		if (!(response instanceof g.Response)) throw new TypeError(fail('Cache', 'put') + "parameter 2 is not of type 'Response'.");
		checkRequest(req, 'put');
		const [entry, bytes] = await putting(req, response, 'put');
		await tick();
		h.cachePut(handle, entry, bytes);
	}
	async delete(request, options = undefined) {
		needs("'delete' on 'Cache'", 1, arguments.length, true);
		const handle = handleOf(this), query = queryOf(requestOf(request), options);
		await tick();
		return h.cacheRemove(handle, query);
	}
	async keys(request = undefined, options = undefined) {
		const handle = handleOf(this), query = queryOf(request === undefined ? undefined : requestOf(request), options);
		await tick();
		return found(handle, query, true, true);
	}
}
// addAll fetches requests and puts what they answer, all or none.
async function addAll(cache, list, op) {
	const handle = handleOf(cache), reqs = list.map(requestOf);
	for (const r of reqs) checkRequest(r, op);
	const responses = await Promise.all(reqs.map(r => g.fetch(r)));
	const urls = new Set();
	for (const [i, res] of responses.entries()) {
		if (!res.ok) throw new TypeError(fail('Cache', op) + 'Request failed');
		const u = noFragment(reqs[i].url);
		if (urls.has(u)) throw new DOMException(`${fail('Cache', op)}Cache.addAll(): duplicate requests (${u})`, 'InvalidStateError');
		urls.add(u);
	}
	const entries = await Promise.all(responses.map((res, i) => putting(reqs[i], res, op)));
	await tick();
	for (const [entry, bytes] of entries) h.cachePut(handle, entry, bytes);
}

class CacheStorage {
	constructor(key) { if (key !== made) illegal('CacheStorage'); }
	async match(request, options = undefined) {
		needs("'match' on 'CacheStorage'", 1, arguments.length, true);
		const query = queryOf(requestOf(request), options);
		await tick();
		const names = options?.cacheName !== undefined ? [String(options.cacheName)] : h.cacheNames();
		for (const n of names) {
			const handle = h.cacheOpen(n, false);
			const r = handle ? found(handle, query, false)[0] : undefined;
			if (r) return r;
		}
		return undefined;
	}
	async has(cacheName) {
		needs("'has' on 'CacheStorage'", 1, arguments.length, true);
		cacheName = String(cacheName);
		await tick();
		return h.cacheHas(cacheName);
	}
	async open(cacheName) {
		needs("'open' on 'CacheStorage'", 1, arguments.length, true);
		cacheName = String(cacheName);
		await tick();
		return new Cache(made, h.cacheOpen(cacheName, true));
	}
	async delete(cacheName) {
		needs("'delete' on 'CacheStorage'", 1, arguments.length, true);
		cacheName = String(cacheName);
		await tick();
		return h.cacheDelete(cacheName);
	}
	async keys() {
		await tick();
		return h.cacheNames();
	}
}

const caches = new CacheStorage(made);
return { CacheStorage, Cache, caches };
})
