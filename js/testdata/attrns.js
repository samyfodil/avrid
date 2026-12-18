// Attributes in namespaces: the *NS methods, Attr nodes, named node
// maps, serialization, mutation records and the errors of each.
const X = 'http://www.w3.org/1999/xlink', XML = 'http://www.w3.org/XML/1998/namespace', XMLNS = 'http://www.w3.org/2000/xmlns/';
const SVG = 'http://www.w3.org/2000/svg', U = 'urn:x';
const out = [];
const t = (name, fn) => {
	let v;
	try {
		v = fn();
	} catch (e) {
		v = '! ' + e.name + ': ' + e.message;
	}
	out.push(name + ' = ' + (typeof v === 'string' ? JSON.stringify(v) : String(v)));
};
const attrs = el => [...el.attributes].map(a => `${a.namespaceURI}|${a.prefix}|${a.localName}|${a.name}=${a.value}`).join(', ');
const u = document.createElementNS(SVG, 'use');
u.setAttribute('href', '#a');
t('plain', () => [u.getAttributeNS(X, 'href'), u.getAttributeNS(null, 'href'), u.getAttributeNS('', 'href'), u.hasAttributeNS(X, 'href')].join());
u.setAttributeNS(X, 'xlink:href', '#b');
t('both', () => attrs(u));
t('get', () => [u.getAttribute('href'), u.getAttribute('xlink:href'), u.getAttributeNS(X, 'href'), u.getAttributeNS(null, 'href')].join());
t('names', () => u.getAttributeNames().join());
t('outer', () => u.outerHTML);
u.setAttributeNS(X, 'q:href', '#c');
t('prefix kept', () => attrs(u));
t('node ns', () => { const a = u.getAttributeNodeNS(X, 'href'); return [a.name, a.prefix, a.localName, a.namespaceURI, a.value].join(); });
t('node by qname', () => u.getAttributeNode('xlink:href')?.value ?? 'null');
t('node by qname2', () => u.getAttributeNode('q:href')?.value ?? 'null');
t('map ns', () => u.attributes.getNamedItemNS(X, 'href').value);
t('map named', () => [u.attributes['href']?.value, u.attributes['q:href']?.value].join());
u.removeAttributeNS(X, 'href');
t('removed', () => attrs(u));
u.setAttributeNS(U, 'p:a', '1');
u.setAttributeNS(U, 'b', '2');
u.setAttributeNS(null, 'a', '3');
t('custom', () => attrs(u));
t('custom get', () => [u.getAttributeNS(U, 'a'), u.getAttribute('p:a'), u.getAttribute('a'), u.getAttributeNS(U, 'p:a')].join());
u.setAttributeNS(U, 'z:a', '4');
t('custom reprefix', () => attrs(u));
t('custom outer', () => u.outerHTML);
t('xml', () => { const e = document.createElementNS(SVG, 'g'); e.setAttributeNS(XML, 'xml:lang', 'fr'); e.setAttributeNS(XMLNS, 'xmlns:q', U); return attrs(e) + ' ' + e.outerHTML; });
for (const [ns, q] of [[null, 'p:a'], [U, 'xml:a'], [U, 'xmlns:a'], [U, 'xmlns'], [XMLNS, 'a'], [XMLNS, 'q:a'], [null, '1a'], [U, 'a:'], [U, ':a'], [U, 'a:b:c'], ['', 'p:a'], [XML, 'x:lang']]) {
	t(`err ${ns} ${q}`, () => { document.createElementNS(SVG, 'g').setAttributeNS(ns, q, 'v'); return 'ok'; });
}
const h = document.createElement('div');
h.setAttributeNS(null, 'DATA-X', '1');
h.setAttribute('Data-Y', '2');
h.setAttributeNS(U, 'P:Q', '3');
t('html case', () => attrs(h) + ' ' + [h.getAttribute('DATA-X'), h.getAttribute('data-x'), h.getAttribute('P:Q'), h.getAttribute('p:q'), h.getAttributeNS(null, 'data-x'), h.getAttributeNS(U, 'Q')].join());
t('html outer', () => h.outerHTML);
t('html remove', () => { h.removeAttribute('P:Q'); h.removeAttribute('p:q'); return attrs(h); });
t('toggle', () => { const e = document.createElementNS(SVG, 'g'); e.setAttributeNS(U, 'p:a', '1'); e.toggleAttribute('p:a'); return attrs(e); });
t('set plain over ns', () => { const e = document.createElementNS(SVG, 'g'); e.setAttributeNS(U, 'p:a', '1'); e.setAttribute('p:a', '2'); return attrs(e); });
t('clone', () => { const e = document.createElementNS(SVG, 'g'); e.setAttributeNS(X, 'xlink:title', 't'); return attrs(e.cloneNode()); });
t('parsed', () => { const d = document.createElement('div'); d.innerHTML = '<svg><a xlink:href="#q" xml:space="preserve" xmlns:xlink="http://www.w3.org/1999/xlink" foo:bar="1"></a></svg>'; const a = d.querySelector('a'); return attrs(a) + ' ' + d.innerHTML; });
t('selector', () => { const d = document.createElement('div'); d.innerHTML = '<svg><a xlink:href="#q"></a><a href="#r"></a></svg>'; return [d.querySelectorAll('[href]').length, d.querySelectorAll('[*|href]').length].join(); });
const mo = new MutationObserver(() => {});
const g = document.createElementNS(SVG, 'g');
document.body.append(g);
mo.observe(g, { attributes: true, attributeOldValue: true });
g.setAttributeNS(X, 'xlink:href', '1');
g.setAttributeNS(X, 'xlink:href', '2');
g.removeAttributeNS(X, 'href');
g.setAttribute('href', '3');
t('records', () => mo.takeRecords().map(r => `${r.attributeName}|${r.attributeNamespace}|${r.oldValue}`).join(', '));
t('filter', () => {
	const e = document.createElementNS(SVG, 'g');
	const m = new MutationObserver(() => {});
	m.observe(e, { attributeFilter: ['href'] });
	e.setAttributeNS(X, 'xlink:href', '1');
	e.setAttributeNS(U, 'p:x', '1');
	return m.takeRecords().map(r => `${r.attributeName}|${r.attributeNamespace}`).join(', ');
});
t('attr ns setter', () => { const a = document.createAttributeNS(X, 'xlink:href'); a.value = 'v'; const e = document.createElementNS(SVG, 'g'); e.setAttributeNodeNS(a); return attrs(e) + ' ' + [a.ownerElement === e, a.prefix].join(); });
t('createAttributeNS', () => { const a = document.createAttributeNS(U, 'p:x'); return [a.name, a.prefix, a.localName, a.namespaceURI].join(); });
t('createAttributeNS bad', () => document.createAttributeNS(null, 'p:x'));
t('lookup', () => {
	const d = document.createElement('div');
	d.innerHTML = '<svg xmlns:xlink="http://www.w3.org/1999/xlink"><g><a></a></g></svg>';
	const a = d.querySelector('a'), g = d.querySelector('g');
	g.setAttributeNS(XMLNS, 'xmlns:q', U);
	g.setAttributeNS(XMLNS, 'xmlns', 'urn:def');
	return [a.lookupNamespaceURI('xlink'), a.lookupNamespaceURI('q'), a.lookupNamespaceURI(null), a.lookupNamespaceURI('xml'), a.lookupNamespaceURI('zz'),
		a.lookupPrefix(U), a.lookupPrefix(X), a.lookupPrefix(SVG), a.isDefaultNamespace(SVG), a.isDefaultNamespace('urn:def'), d.lookupNamespaceURI('xlink')].join();
});
console.log(out.join('\n'));
