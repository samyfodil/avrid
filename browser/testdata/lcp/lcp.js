const entries = [];
new PerformanceObserver(l => entries.push(...l.getEntries())).observe({ type: 'largest-contentful-paint', buffered: true });

function name(e) {
	if (!e.url) return '-';
	const u = new URL(e.url);
	return (u.origin === location.origin ? '' : '~') + u.pathname + u.search;
}

// report lists the entries, and whether the first came with the first
// contentful paint, or if after, not before it.
function report(after) {
	const fcp = performance.getEntriesByName('first-contentful-paint')[0];
	return entries.map(e => [e.size, e.id || '-', name(e), e.element ? e.element.tagName + (e.element.id ? '#' + e.element.id : '') : 'null',
		e.renderTime > 0 ? 'r' : 'r0', e.loadTime > 0 ? 'l' : 'l0', e.loadTime <= e.renderTime, e.startTime === (e.renderTime || e.loadTime),
		e.duration, e.name === '' && e.entryType].join(' ')).join(', ') + (!entries.length ? '' : after ? ' | first after fcp ' + (fcp && entries[0].startTime >= fcp.startTime) :
		' | first at fcp ' + (fcp && entries[0].startTime === fcp.startTime));
}

addEventListener('message', e => {
	if (e.data === 'report' && parent !== window) parent.postMessage(document.title + ': ' + report(), '*');
});

function at(ms, fn) { setTimeout(fn, ms); }

// start runs fn once the document loaded and its font did.
async function start(fn) {
	if (document.readyState !== 'complete') await new Promise(r => addEventListener('load', r, { once: true }));
	await document.fonts.load('20px A');
	fn();
}

function add(html) { document.body.insertAdjacentHTML('beforeend', html); }
