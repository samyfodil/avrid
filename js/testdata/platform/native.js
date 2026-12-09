const out = [];
const userFn = function (a) { return a; };
Element.prototype.myThing = function myThing() { return 1; };
const noop = () => {};
const xs = [fetch, Element, document.querySelector, Element.prototype.querySelector, Object.getOwnPropertyDescriptor(Node.prototype, 'firstChild').get, setTimeout, console.log, atob, structuredClone, Function.prototype.toString, MutationObserver, URL, URLSearchParams.prototype.get, TextDecoder, crypto.subtle.digest, ReadableStream, Headers.prototype.append, Response.json, addEventListener, requestAnimationFrame, localStorage.getItem, location.assign, history.pushState, Object.getOwnPropertyDescriptor(Document.prototype, 'cookie').set, Element.prototype.myThing, userFn, noop, Math.max, (function () {}).bind(null), EventTarget, Event, CustomEvent, Blob.prototype.text, WebAssembly.instantiate, Object.getOwnPropertyDescriptor(window, 'WebAssembly')?.get];
xs.forEach((f, i) => { try { out.push(i + ' ' + String(f).replace(/\s+/g, ' ').slice(0, 70)); } catch (e) { out.push(i + ' THROW ' + e.message); } });
out.push('call ' + (() => { try { return Function.prototype.toString.call({}); } catch (e) { return e.name; } })());
out.push(Function.prototype.toString.name + Function.prototype.toString.length + Object.getOwnPropertyDescriptor(Function.prototype, 'toString').enumerable + Object.getOwnPropertyDescriptor(Function.prototype, 'toString').writable);
console.log(out.join('\n'));
