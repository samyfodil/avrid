// The shapes of the interfaces that match Chrome's, and of the objects
// whose members WebIDL puts on them rather than on their prototypes.
const out = [];
const fl = d => ('value' in d ? (typeof d.value === 'function' ? `f:${d.value.name}/${d.value.length}${Object.hasOwn(d.value, 'prototype') ? 'p' : ''}` : 'v') :
	`a:${d.get ? d.get.name : '-'}/${d.set ? d.set.name : '-'}`) + (d.writable ? 'w' : '') + (d.enumerable ? 'e' : '') + (d.configurable ? 'c' : '');
const keys = o => Reflect.ownKeys(o).map(k => `${String(k)}=${fl(Object.getOwnPropertyDescriptor(o, k))}`).join(' ');
for (const name of ['AbortController', 'AbstractRange', 'AnimationEvent', 'Attr', 'Audio', 'BarProp', 'CDATASection', 'Comment', 'ContentVisibilityAutoStateChangeEvent', 'CustomEvent', 'DOMException', 'DOMParser', 'DOMPoint', 'DOMPointReadOnly', 'DOMRect', 'DOMRectReadOnly', 'DragEvent', 'External', 'FocusEvent', 'FontFaceSetLoadEvent', 'HTMLAllCollection', 'HTMLAudioElement', 'HTMLDataElement', 'HTMLDataListElement', 'HTMLDocument', 'HTMLHeadElement', 'HTMLPictureElement', 'HTMLQuoteElement', 'HTMLSpanElement', 'HTMLTitleElement', 'HashChangeEvent', 'Location', 'MediaQueryList', 'MediaQueryListEvent', 'MimeType', 'MutationRecord', 'NavigatorUAData', 'PerformanceEntry', 'PerformanceMark', 'PerformanceMeasure', 'PerformanceResourceTiming', 'PermissionStatus', 'Permissions', 'ProgressEvent', 'PromiseRejectionEvent', 'ResizeObserverSize', 'SVGDefsElement', 'SVGDescElement', 'SVGGElement', 'SVGPathElement', 'SVGPoint', 'SVGSwitchElement', 'SVGTSpanElement', 'SVGTextElement', 'SVGTitleElement', 'StaticRange', 'SubmitEvent', 'TransitionEvent', 'UserActivation', 'VisualViewport', 'XMLDocument', 'XMLHttpRequestEventTarget', 'XMLHttpRequestUpload', 'XMLSerializer']) {
	const C = window[name];
	let call;
	try { C(); call = 'ok'; } catch (e) { call = e.constructor.name; }
	out.push(`${name} len=${C.length} parent=${Object.getPrototypeOf(C).name || '-'} call=${call} | ${keys(C.prototype)} || ${keys(C)}`);
}
const e = new Event('x');
out.push('event ' + keys(e) + ' ' + (Object.getOwnPropertyDescriptor(e, 'isTrusted').get === Object.getOwnPropertyDescriptor(new CustomEvent('y'), 'isTrusted').get));
out.push('location ' + keys(location) + ' ' + (location.toString === location.toString));
out.push('document ' + keys(document));
out.push('new Document ' + keys(new Document()) + ' ' + new Document().location + ' ' + new Document().contentType);
out.push('html document ' + keys(document.implementation.createHTMLDocument('')) + ' ' + document.implementation.createHTMLDocument('').location);
const x = new DOMParser().parseFromString('<a/>', 'text/xml');
out.push('xml ' + [Object.getPrototypeOf(x).constructor.name, x.contentType, document.implementation.createDocument(null, '').contentType,
	document.implementation.createDocument('http://www.w3.org/2000/svg', 'svg').contentType, Object.getPrototypeOf(document).constructor.name].join(','));
const de = new DOMException('m', 'NotFoundError');
out.push('domexception ' + keys(de) + ' ' + [de.code, de.name, de.message, String(de), de instanceof Error, Object.prototype.toString.call(de),
	new DOMException().name, new DOMException(undefined, undefined).message, new DOMException('a', 'Bogus').code, DOMException.NOT_FOUND_ERR, de.NOT_FOUND_ERR].join(','));
try { Object.getOwnPropertyDescriptor(DOMException.prototype, 'code').get.call({}); } catch (err) { out.push('domexception code ' + err.constructor.name); }
const r = new DOMRect(1, 2, -3, 4);
out.push('rect ' + keys(r) + ' ' + JSON.stringify(r) + ' ' + JSON.stringify(DOMRect.fromRect({ x: 5 })) + ' ' + (DOMRectReadOnly.fromRect() instanceof DOMRect));
r.x = 10;
out.push('rect set ' + r.left + ' ' + r.right);
const pt = new DOMPoint(1, 2).matrixTransform(new DOMMatrix([2, 0, 0, 2, 5, 6]));
out.push('point ' + Object.prototype.toString.call(pt) + ' ' + JSON.stringify(pt));
out.push('rects ' + Object.prototype.toString.call(document.body.getClientRects()));
out.push('ancestorOrigins ' + Object.prototype.toString.call(location.ancestorOrigins) + ' ' + location.ancestorOrigins.length + ' ' + (location.ancestorOrigins === location.ancestorOrigins));
out.push('which ' + [new MouseEvent('click', { button: 2 }).which, new UIEvent('x').which, new KeyboardEvent('keydown').which].join(','));
const nav = performance.getEntriesByType('navigation')[0];
out.push('navigation ' + (nav instanceof PerformanceResourceTiming) + ' ' + Object.keys(nav.toJSON()).join(','));
out.push('mark ' + Object.keys(performance.mark('m', { detail: 1 }).toJSON()).join(','));
out.push('iterators ' + [DOMRectList, DOMStringList, FileList, StyleSheetList, MediaList].map(C => C.prototype[Symbol.iterator] === Array.prototype.values).join(','));
const a = document.createAttribute('x');
out.push('attr ' + [a.nodeType, a.nodeName, a.parentNode, a.childNodes.length, a.hasChildNodes(), a.isConnected, a.textContent, a.ownerDocument === document,
	a.cloneNode().name, a.isEqualNode(document.createAttribute('x')), a.contains(a), a.getRootNode() === a].join(','));
out.push('baseURI ' + [document.body.baseURI === location.href, a.baseURI === location.href, document.baseURI === location.href].join(','));
out.push('window ' + [window instanceof EventTarget, window instanceof Window, Object.hasOwn(EventTarget, Symbol.hasInstance)].join(','));
console.log(out.join('\n'));
