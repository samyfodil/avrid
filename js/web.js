// The web platform beyond the DOM, which package js gives a page's
// scripts: h is the Go side, g the global object, and api what the
// prelude shares.
(function (h, g, api) {
'use strict';
const S = api.shared;
const { DOMException, QuotaExceededError, Event, EventTarget, document, setTimer, clearTimer } = api;
const task = fn => setTimer(fn, 0, [], false);

function define(name, value) {
	Object.defineProperty(g, name, { configurable: true, writable: true, value });
}
// accessors is the descriptor of the one property of o, an object literal
// whose computed keys give its getter and setter the names WebIDL gives;
// defineAll defines the properties of such a literal on o, enumerable as
// enumerable says.
const { accessors } = api;
const defineAll = (o, props, enumerable = true) => {
	for (const k of Reflect.ownKeys(props)) Object.defineProperty(o, k, { ...Object.getOwnPropertyDescriptor(props, k), enumerable });
};

// clockDate has Date, and the date Intl.DateTimeFormat formats by
// default, read the page's clock (js/clock.go) in place of the system's,
// as Playwright's clock has them.
function clockDate() {
	if (g.Date.isFake) return;
	const NativeDate = g.Date;
	const { now } = { now() { return Math.floor(h.wallNow()); } };
	function Date(year, month, date, hours, minutes, seconds, ms) {
		if (new.target === undefined) return new NativeDate(now()).toString();
		return Reflect.construct(NativeDate, arguments.length ? arguments : [now()], new.target);
	}
	for (const k of Reflect.ownKeys(NativeDate)) {
		if (k !== 'length' && k !== 'name' && k !== 'prototype') Object.defineProperty(Date, k, Object.getOwnPropertyDescriptor(NativeDate, k));
	}
	Object.defineProperty(Date, 'prototype', { value: NativeDate.prototype });
	Object.defineProperty(Date, 'now', { value: now, writable: true, configurable: true });
	Object.defineProperty(Date, 'isFake', { value: true, writable: true, configurable: true });
	define('Date', Date);
	const dtf = g.Intl.DateTimeFormat.prototype;
	const format = Object.getOwnPropertyDescriptor(dtf, 'format').get;
	Object.defineProperty(dtf, 'format', { configurable: true, get: Object.getOwnPropertyDescriptor({ get format() {
		const f = format.call(this);
		return d => f(d === undefined ? now() : d);
	} }, 'format').get });
	const parts = dtf.formatToParts;
	Object.defineProperty(dtf, 'formatToParts', { configurable: true, writable: true, value: { formatToParts(d) { return parts.call(this, d === undefined ? now() : d); } }.formatToParts });
}
if (h.fakeClock()) clockDate();

// made is the key that makes the instances of interfaces scripts may not
// construct.
const made = Symbol();
const { illegal, below, needs } = api;

// ── the platform's functions print as built-ins do ────────────────────

// A function is the platform's when its text is in the platform's
// scripts and the global object of a window of the page, an interface or
// object on it, or a module's exports hold it; natives remembers the name
// it prints with, or null.
const natives = S.natives ??= new WeakMap();
const windows = S.windows ??= new Set();
windows.add({ g, modules: () => modules.values(), closed });
// closed lets go of what this window's objects hold in the tables the
// windows share once the window closed, as Chrome stops them when their
// context is destroyed (ExecutionContextLifecycleObserver::ContextDestroyed):
// its observers, media query lists and broadcast channels are told nothing
// more, what its channels post goes nowhere, and its workers end. Else they
// keep its realm.
function closed() {
	for (const o of resizing) if (o instanceof ResizeObserver) resizing.delete(o);
	for (const o of intersecting) if (o instanceof IntersectionObserver) intersecting.delete(o);
	for (const l of watched) if (l instanceof MediaQueryList) watched.delete(l);
	for (const o of perfObservers) if (o instanceof PerformanceObserver) perfObservers.delete(o);
	for (const set of channels.values()) {
		for (const c of set) {
			if (!(c instanceof BroadcastChannel)) continue;
			broadcast.get(c).gone = true;
			unlist(c);
		}
	}
	for (const w of workers.values()) if (w instanceof Worker) w.terminate();
}
const sourceText = Function.prototype.toString;
const nameOf = fn => {
	const n = Object.getOwnPropertyDescriptor(fn, 'name')?.value;
	return typeof n === 'string' ? n : '';
};
function* holders() {
	const near = function* (v, g) {
		if (v === null || (typeof v !== 'object' && typeof v !== 'function') || v === g) return;
		yield v;
		const p = typeof v === 'function' ? v.prototype : Object.getPrototypeOf(v);
		if (p !== null && typeof p === 'object') yield p;
	};
	for (const w of windows) {
		for (let o = w.g; o !== null; o = Object.getPrototypeOf(o)) {
			yield o;
			for (const k of Object.getOwnPropertyNames(o)) yield* near(Object.getOwnPropertyDescriptor(o, k).value, w.g);
		}
		for (const e of w.modules()) for (const v of Object.values(e)) yield* near(v, w.g);
	}
}
function owner(fn) {
	const name = nameOf(fn);
	const key = name.replace(/^[gs]et /, '');
	for (const o of holders()) {
		const d = Object.getOwnPropertyDescriptor(o, key);
		if (d && (d.value === fn || d.get === fn || d.set === fn)) return name;
	}
	if (name !== 'get' && name !== 'set') return null;
	for (const o of holders()) {
		for (const k of Reflect.ownKeys(o)) {
			const d = Object.getOwnPropertyDescriptor(o, k);
			if (typeof k === 'string' && (d.get === fn || d.set === fn)) return `${d.get === fn ? 'get' : 'set'} ${k}`;
		}
	}
	return null;
}
const toString = {
	toString() {
		const src = sourceText.call(this);
		if (src.endsWith('{ [native code] }')) return nameOf(this).startsWith('bound ') ? 'function () { [native code] }' : src;
		let n = natives.get(this);
		if (n === undefined) {
			// The members [LegacyUnforgeable] puts on instances are the
			// platform's too, though no interface holds them.
			n = api.unforgeable.has(this) ? nameOf(this) : h.platformSource(src) ? owner(this) : null;
			natives.set(this, n);
		}
		return n === null ? src : `function ${n}() { [native code] }`;
	},
}.toString;
natives.set(toString, 'toString');
Object.defineProperty(Function.prototype, 'toString', { value: toString });
const native = fn => (natives.set(fn, nameOf(fn)), fn);
// handlers gives prototype p an on<type> event handler attribute for each
// of types.
const handlers = api.eventHandlers;

// ── interfaces as WebIDL has them ─────────────────────────────────────

// shape gives interface C, named name, the shape WebIDL and Chrome give
// interface objects and prototypes: their attributes and operations
// enumerable, before the prototype's constructor, constants read-only and
// not configurable, the class string the interface's name before its
// iterators, and the constructor the length its required arguments give.
const shaped = S.shaped ??= new WeakSet();
// late holds the members of an interface's prototype that come after its
// constructor, as those of partial interfaces Chrome adds later do.
const late = S.late ??= new WeakMap();
api.afterConstructor = (C, keys) => late.set(C, keys);
const constant = /^[A-Z][A-Z0-9_]*$/;
function shape(name, C) {
	if (!/^[A-Z]/.test(name) || typeof C !== 'function') return;
	Object.defineProperty(C, 'length', { value: ctorLengths[name] ?? 0 });
	const p = C.prototype;
	if (!p || typeof p !== 'object' || Object.getOwnPropertyDescriptor(p, 'constructor')?.value !== C || shaped.has(C)) return;
	shaped.add(C);
	for (const o of [C, p])
		for (const k of Object.getOwnPropertyNames(o)) {
			if (k === 'constructor' || o === C && (k === 'length' || k === 'name' || k === 'prototype')) continue;
			const d = Object.getOwnPropertyDescriptor(o, k);
			if (!d.configurable) continue;
			if (constant.test(k) && typeof d.value === 'number') Object.defineProperty(o, k, { writable: false, enumerable: true, configurable: false });
			else if (!d.enumerable) Object.defineProperty(o, k, { enumerable: true });
		}
	const ctor = Object.getOwnPropertyDescriptor(p, 'constructor');
	delete p.constructor;
	Object.defineProperty(p, 'constructor', ctor);
	for (const k of late.get(C) ?? []) {
		const d = Object.getOwnPropertyDescriptor(p, k);
		delete p[k];
		Object.defineProperty(p, k, d);
	}
	Object.defineProperty(p, Symbol.toStringTag, { configurable: true, value: name });
	for (const k of [Symbol.iterator, Symbol.asyncIterator]) {
		const d = Object.getOwnPropertyDescriptor(p, k);
		if (!d) continue;
		delete p[k];
		Object.defineProperty(p, k, d);
	}
}
api.shape = shape;
// ctorLengths are the lengths of the constructors of interfaces that
// require arguments, as Chrome gives them; every other has length 0.
const ctorLengths = {
	AnalyserNode: 1, AnimationEvent: 1, AnimationPlaybackEvent: 1, AudioBuffer: 1, AudioBufferSourceNode: 1,
	AudioData: 1, AudioDecoder: 1, AudioEncoder: 1, AudioProcessingEvent: 2, AudioWorkletNode: 2,
	BeforeInstallPromptEvent: 1, BiquadFilterNode: 1, BlobEvent: 2, BroadcastChannel: 1, ByteLengthQueuingStrategy: 1,
	CSSKeywordValue: 1, CSSMathClamp: 3, CSSMathInvert: 1, CSSMathNegate: 1, CSSMatrixComponent: 1, CSSPerspective: 1,
	CSSPositionValue: 2, CSSRotate: 1, CSSScale: 2, CSSSkew: 2, CSSSkewX: 1, CSSSkewY: 1, CSSTransformValue: 1,
	CSSTranslate: 2, CSSUnitValue: 2, CSSUnparsedValue: 1, CSSVariableReferenceValue: 1, ChannelMergerNode: 1,
	ChannelSplitterNode: 1, CharacterBoundsUpdateEvent: 1, ClipboardEvent: 1, ClipboardItem: 1, CloseEvent: 1,
	CommandEvent: 1, CompositionEvent: 1, CompressionStream: 1, ConstantSourceNode: 1,
	ContentVisibilityAutoStateChangeEvent: 1, ConvolverNode: 1, CookieChangeEvent: 1, CountQueuingStrategy: 1,
	CustomEvent: 1, DOMError: 1, DecompressionStream: 1, DelayNode: 1, DeviceMotionEvent: 1, DeviceOrientationEvent: 1,
	DocumentPictureInPictureEvent: 2, DragEvent: 1, DynamicsCompressorNode: 1, EncodedAudioChunk: 1,
	EncodedVideoChunk: 1, ErrorEvent: 1, Event: 1, EventSource: 1, FederatedCredential: 1, File: 2,
	FileSystemObserver: 1, FocusEvent: 1, FontFace: 2, FontFaceSetLoadEvent: 1, FormDataEvent: 2, GPUInternalError: 1,
	GPUOutOfMemoryError: 1, GPUPipelineError: 1, GPUUncapturedErrorEvent: 2, GPUValidationError: 1, GainNode: 1,
	GamepadEvent: 1, HIDConnectionEvent: 2, HashChangeEvent: 1, IDBVersionChangeEvent: 1, IIRFilterNode: 2,
	ImageCapture: 1, ImageData: 2, ImageDecoder: 1, InputEvent: 1, InterestEvent: 1, IntersectionObserver: 1,
	KeyboardEvent: 1, KeyframeEffect: 1, MIDIConnectionEvent: 1, MIDIMessageEvent: 1, MediaElementAudioSourceNode: 2,
	MediaEncryptedEvent: 1, MediaKeyMessageEvent: 2, MediaQueryListEvent: 1, MediaRecorder: 1,
	MediaStreamAudioDestinationNode: 1, MediaStreamAudioSourceNode: 2, MediaStreamEvent: 1, MediaStreamTrackEvent: 2,
	MediaStreamTrackGenerator: 1, MediaStreamTrackProcessor: 1, MessageEvent: 1, MouseEvent: 1, MutationObserver: 1,
	NavigateEvent: 2, NavigationCurrentEntryChangeEvent: 2, Notification: 1, NotificationEvent: 2, Observable: 1,
	OfflineAudioCompletionEvent: 2, OfflineAudioContext: 1, OffscreenCanvas: 2, OscillatorNode: 1,
	OverconstrainedError: 1, PageRevealEvent: 1, PageSwapEvent: 1, PageTransitionEvent: 1, PannerNode: 1,
	PasswordCredential: 1, PaymentMethodChangeEvent: 1, PaymentRequest: 1, PaymentRequestUpdateEvent: 1,
	PerformanceMark: 1, PerformanceObserver: 1, PeriodicWave: 1, PictureInPictureEvent: 2, PointerEvent: 1,
	PopStateEvent: 1, PresentationConnectionAvailableEvent: 2, PresentationConnectionCloseEvent: 2,
	PresentationRequest: 1, PressureObserver: 1, Profiler: 1, ProgressEvent: 1, PromiseRejectionEvent: 2,
	RTCDTMFToneChangeEvent: 2, RTCDataChannelEvent: 2, RTCEncodedAudioFrame: 1, RTCEncodedVideoFrame: 1, RTCError: 1,
	RTCErrorEvent: 2, RTCPeerConnectionIceErrorEvent: 2, RTCPeerConnectionIceEvent: 1, RTCRtpScriptTransform: 1,
	RTCTrackEvent: 2, ReadableStreamBYOBReader: 1, ReadableStreamDefaultReader: 1, ReportingObserver: 1, Request: 1,
	ResizeObserver: 1, SecurityPolicyViolationEvent: 1, SensorErrorEvent: 2, SharedStorageAppendMethod: 2,
	SharedStorageDeleteMethod: 1, SharedStorageSetMethod: 2, SharedWorker: 1, SpeechRecognitionErrorEvent: 1,
	SpeechRecognitionEvent: 1, SpeechRecognitionPhrase: 1, SpeechSynthesisErrorEvent: 2, SpeechSynthesisEvent: 2,
	StaticRange: 1, StereoPannerNode: 1, StorageEvent: 1, SubmitEvent: 1, TaskPriorityChangeEvent: 2,
	TextFormatUpdateEvent: 1, TextUpdateEvent: 1, ToggleEvent: 1, Touch: 1, TouchEvent: 1, TrackEvent: 1,
	TransitionEvent: 1, UIEvent: 1, URL: 1, USBAlternateInterface: 2, USBConfiguration: 2, USBConnectionEvent: 2,
	USBEndpoint: 3, USBInTransferResult: 1, USBInterface: 2, USBIsochronousInTransferPacket: 1,
	USBIsochronousInTransferResult: 1, USBIsochronousOutTransferPacket: 1, USBIsochronousOutTransferResult: 1,
	USBOutTransferResult: 1, VTTCue: 3, VideoDecoder: 1, VideoEncoder: 1, VideoFrame: 1,
	VirtualKeyboardGeometryChangeEvent: 1, WaveShaperNode: 1, WebGLContextEvent: 1, WebKitMutationObserver: 1,
	WebSocket: 1, WebSocketStream: 1, WebTransport: 1, WheelEvent: 1, WindowControlsOverlayGeometryChangeEvent: 2,
	Worker: 1, WritableStreamDefaultWriter: 1, XRInputSourceEvent: 2, XRInputSourcesChangeEvent: 2,
	XRReferenceSpaceEvent: 2, XRSessionEvent: 2, XRWebGLBinding: 2, XRWebGLLayer: 2
};
// constructors are the interfaces that have constructors, as Chrome has
// them: those of ctorLengths and these.
const constructors = new Set([...Object.keys(ctorLengths), ...(
	'AbortController AbsoluteOrientationSensor Accelerometer Animation Audio AudioContext Blob CSSMathMax CSSMathMin ' +
	'CSSMathProduct CSSMathSum CSSStyleSheet CaptureController CloseWatcher Comment DOMException DOMMatrix ' +
	'DOMMatrixReadOnly DOMParser DOMPoint DOMPointReadOnly DOMQuad DOMRect DOMRectReadOnly DataTransfer Document ' +
	'DocumentFragment DocumentTimeline EditContext EventTarget EyeDropper FileReader FormData GravitySensor Gyroscope ' +
	'HTMLAnchorElement HTMLAreaElement HTMLAudioElement HTMLBRElement HTMLBaseElement HTMLBodyElement ' +
	'HTMLButtonElement HTMLCanvasElement HTMLDListElement HTMLDataElement HTMLDataListElement HTMLDetailsElement ' +
	'HTMLDialogElement HTMLDirectoryElement HTMLDivElement HTMLElement HTMLEmbedElement HTMLFencedFrameElement ' +
	'HTMLFieldSetElement HTMLFontElement HTMLFormElement HTMLFrameElement HTMLFrameSetElement HTMLHRElement ' +
	'HTMLHeadElement HTMLHeadingElement HTMLHtmlElement HTMLIFrameElement HTMLImageElement HTMLInputElement ' +
	'HTMLLIElement HTMLLabelElement HTMLLegendElement HTMLLinkElement HTMLMapElement HTMLMarqueeElement ' +
	'HTMLMenuElement HTMLMetaElement HTMLMeterElement HTMLModElement HTMLOListElement HTMLObjectElement ' +
	'HTMLOptGroupElement HTMLOptionElement HTMLOutputElement HTMLParagraphElement HTMLParamElement HTMLPictureElement ' +
	'HTMLPreElement HTMLProgressElement HTMLQuoteElement HTMLScriptElement HTMLSelectElement ' +
	'HTMLSelectedContentElement HTMLSlotElement HTMLSourceElement HTMLSpanElement HTMLStyleElement ' +
	'HTMLTableCaptionElement HTMLTableCellElement HTMLTableColElement HTMLTableElement HTMLTableRowElement ' +
	'HTMLTableSectionElement HTMLTemplateElement HTMLTextAreaElement HTMLTimeElement HTMLTitleElement ' +
	'HTMLTrackElement HTMLUListElement HTMLVideoElement Headers Highlight IdentityCredentialError IdleDetector Image ' +
	'InputDeviceCapabilities LinearAccelerationSensor MediaMetadata MediaSource MediaStream MessageChannel Option ' +
	'Path2D QuotaExceededError RTCIceCandidate RTCPeerConnection RTCSessionDescription Range ReadableStream ' +
	'RelativeOrientationSensor Response ScrollTimeline SharedStorageClearMethod SpeechGrammar SpeechGrammarList ' +
	'SpeechRecognition SpeechSynthesisUtterance TaskController Text TextDecoder TextDecoderStream TextEncoder ' +
	'TextEncoderStream TextFormat TransformStream URLPattern URLSearchParams VideoColorSpace ViewTimeline ' +
	'WebSocketError WebTransportError WritableStream XMLHttpRequest XMLSerializer XPathEvaluator XRRay ' +
	'XRRigidTransform XSLTProcessor'
).split(' ')]);

// ── Interfaces in modules of their own ────────────────────────────────

const modules = new Map();
const shared = { native, load: m => load(m) };
api.eventClass = name => load('events')[name];
api.setEventClass(api.eventClass);
const load = m => {
	let e = modules.get(m);
	if (!e) {
		e = h.module(m)(h, g, api, shared);
		modules.set(m, e);
		for (const [k, v] of Object.entries(e)) {
			shape(k, v);
			if (typeof v === 'function') api.platform.add(v);
		}
	}
	return e;
};

for (const [name, m] of h.platform) {
	const settle = value => Object.defineProperty(g, name, { configurable: true, writable: true, value });
	Object.defineProperty(g, name, { ...accessors({
		get [name]() {
			const v = load(m)[name];
			settle(v);
			return v;
		},
		set [name](v) { settle(v); },
	}), enumerable: false });
}
define('createImageBitmap', native({ createImageBitmap(image) { return load('canvas').createImageBitmap.apply(this, arguments); } }.createImageBitmap));
shared.typedomModule = () => (load('typedom'), shared.typedom);
api.setModules(shared.typedomModule, () => (load('svgdom'), shared.svgdom));
// The CSS namespace's unit factories, of CSS Typed OM, CSS.px(1) and the
// like.
if (g.CSS)
	for (const name of ('number percent em ex ch ic rem rex rch ric lh rlh cap rcap vw vh vi vb vmin vmax svw svh svi svb svmin svmax ' +
		'lvw lvh lvi lvb lvmin lvmax dvw dvh dvi dvb dvmin dvmax cqw cqh cqi cqb cqmin cqmax cm mm Q in pt pc px deg grad rad turn s ms ' +
		'Hz kHz dpi dpcm dppx x fr').split(' '))
		Object.defineProperty(g.CSS, name, { configurable: true, enumerable: true, writable: true,
			value: native({ [name](value) { return load('typedom').factories[name].apply(this, arguments); } }[name]) });

// The Web Animations API is loaded as a script first makes an animation,
// lists them or asks for a timeline; animations(now) updates its
// animations as a frame starts.
api.onAnimations({
	animate: (el, args) => (load('animation'), shared.animations.animate(el, args)),
	getAnimations: (o, opts) => (load('animation'), shared.animations.getAnimations(o, opts)),
	timeline: d => (load('animation'), shared.animations.timeline(d)),
});
const animations = now => {
	if (modules.has('animation')) shared.animations.frame(now);
};

// ── base64 ──────────────────────────────────────────────────────────────

define('btoa', { btoa(s) {
	if (arguments.length === 0) throw new TypeError("btoa: 1 argument required, but only 0 present.");
	s = String(s);
	if (/[^\0-\xff]/.test(s))
		throw new DOMException('The string to be encoded contains characters outside of the Latin1 range.', 'InvalidCharacterError');
	const b = new Uint8Array(s.length);
	for (let i = 0; i < s.length; i++) b[i] = s.charCodeAt(i);
	return b.toBase64();
} }.btoa);

define('atob', { atob(s) {
	if (arguments.length === 0) throw new TypeError("atob: 1 argument required, but only 0 present.");
	s = String(s).replace(/[\t\n\f\r ]+/g, '');
	if (s.length % 4 === 0) s = s.replace(/==?$/, '');
	if (s.length % 4 === 1 || /[^A-Za-z0-9+/]/.test(s))
		throw new DOMException('The string to be decoded is not correctly encoded.', 'InvalidCharacterError');
	const b = Uint8Array.fromBase64(s);
	let out = '';
	for (let i = 0; i < b.length; i += 8192) out += String.fromCharCode.apply(null, b.subarray(i, i + 8192));
	return out;
} }.atob);

// ── crypto ──────────────────────────────────────────────────────────────

const integers = [Int8Array, Uint8Array, Uint8ClampedArray, Int16Array, Uint16Array, Int32Array, Uint32Array,
	BigInt64Array, BigUint64Array];

const cryptos = S.cryptos ??= new WeakSet();
const random = a => {
	new Uint8Array(a.buffer, a.byteOffset, a.byteLength).set(new Uint8Array(h.random(a.byteLength)));
	return a;
};
class Crypto {
	constructor(key) {
		if (key !== made) illegal('Crypto');
		cryptos.add(this);
	}
	getRandomValues(array) {
		if (!cryptos.has(this)) throw new TypeError('Illegal invocation');
		const pre = "Failed to execute 'getRandomValues' on 'Crypto': ";
		needs("'getRandomValues' on 'Crypto'", 1, arguments.length, true);
		if (!ArrayBuffer.isView(array)) throw new TypeError(`${pre}parameter 1 is not of type 'ArrayBufferView'.`);
		if (!integers.some(c => array instanceof c)) {
			const kind = array instanceof DataView ? 'DataView' : array[Symbol.toStringTag].replace(/Array$/, '');
			throw new DOMException(`${pre}The provided ArrayBufferView is of type '${kind}', which is not an integer array type.`, 'TypeMismatchError');
		}
		if (array.byteLength > 65536)
			throw new QuotaExceededError(`${pre}The ArrayBufferView's byte length (${array.byteLength}) exceeds the number of bytes of entropy available via this API (65536).`);
		return random(array);
	}
	get subtle() {
		if (!cryptos.has(this)) throw new TypeError('Illegal invocation');
		return load('subtle').subtle;
	}
	randomUUID() {
		if (!cryptos.has(this)) throw new TypeError('Illegal invocation');
		return uuid();
	}
}
// uuid is a random version 4 UUID.
function uuid() {
	const b = random(new Uint8Array(16));
	b[6] = b[6] & 0x0f | 0x40;
	b[8] = b[8] & 0x3f | 0x80;
	const x = Array.from(b, v => v.toString(16).padStart(2, '0')).join('');
	return `${x.slice(0, 8)}-${x.slice(8, 12)}-${x.slice(12, 16)}-${x.slice(16, 20)}-${x.slice(20)}`;
}
if (!h.secure()) for (const k of ['subtle', 'randomUUID']) delete Crypto.prototype[k];
const crypto = new Crypto(made);
define('Crypto', Crypto);
Object.defineProperty(g, 'crypto', accessors({ get crypto() { return crypto; } }));

// ── structured cloning ──────────────────────────────────────────────────

// writers give, for an object of the platform that is serializable, the
// interface it is written as and its data, or undefined for another;
// readers make an object of each such interface from its data.
const writers = [];
const readers = new Map();
shared.serializable = (write, read) => {
	writers.push(write);
	for (const [k, f] of Object.entries(read)) readers.set(k, f);
};
const moduleOf = new Map(h.platform);
// clones.transferring is the transfer of the message being written, which
// the windows of the VM share: its ports, those made of them as it is
// read here, and its streams.
const clones = S.clones ??= { transferring: null };
// proxied are the interfaces whose objects are proxies here, which warp
// names by their targets' constructors as V8 names any proxy, and what
// Chrome says of them.
const proxied = {
	Storage: 'Storage object', CSSStyleDeclaration: 'CSSStyleDeclaration object', CSSComputedStyle: 'CSSStyleDeclaration object',
	DOMStringMap: 'DOMStringMap object', NamedNodeMap: 'NamedNodeMap object', DataTransferItemList: 'DataTransferItemList object',
	WindowProxy: '[object Window]',
};
const cloneError = m => new DOMException(m.replace(/^#<(\w+)>(?= could not be cloned\.$)/, (all, n) => Object.hasOwn(proxied, n) ? proxied[n] : all), 'DataCloneError');
const transferOnly = new Set(['MessagePort', 'ReadableStream', 'WritableStream', 'TransformStream', 'OffscreenCanvas',
	'MediaStreamTrack', 'MediaSourceHandle', 'RTCDataChannel']);

// interfaceName is the interface of the platform an object is of, the
// nearest on its prototype chain, or ''.
function interfaceName(o) {
	for (let p = Object.getPrototypeOf(o); p !== null; p = Object.getPrototypeOf(p)) {
		const c = Object.getOwnPropertyDescriptor(p, 'constructor')?.value;
		if (shaped.has(c)) return Object.getOwnPropertyDescriptor(p, Symbol.toStringTag)?.value ?? c.name;
	}
	return '';
}

// serialize is what an object is written as: undefined for one not of
// the platform, which is written as any object is, [interface, data] for
// one that is serializable, or a port the message transfers; another
// cannot be cloned.
function serialize(o) {
	for (const w of writers) {
		const d = w(o);
		if (d !== undefined) return d;
	}
	const x = clones.transferring;
	const i = x && ports.has(o) ? x.ports.indexOf(o) : -1;
	if (i >= 0) return ['MessagePort', i];
	const j = x ? x.streams.indexOf(o) : -1;
	if (j >= 0) return [shared.streamKind(o), x.sent[j].ports.map(p => x.ports.indexOf(p))];
	if (x && x.canvases.includes(o)) return ['OffscreenCanvas', shared.offscreenWire(o)];
	for (const w of sameVM.values()) if (w === o) throw cloneError('[object Window] could not be cloned.');
	// One of a serializable interface its writer did not take, or a port
	// that is not one, was not made by the platform.
	const name = interfaceName(o);
	if (name === '' || (name === 'MessagePort' ? !ports.has(o) : readers.has(name) && !transferOnly.has(name))) return undefined;
	if (transferOnly.has(name)) throw cloneError(`A${/^[AEIOU]/.test(name) ? 'n' : ''} ${name} could not be cloned because it was not transferred.`);
	throw cloneError(`${name} object could not be cloned.`);
}

// revive makes the object of the platform of a message read here, with
// the ports the message brought from another runtime, or that are made
// of those it moved within this one.
function revive([name, data], arrived) {
	const x = clones.transferring;
	const port = i => arrived ? arrived[i] : (x.moved[i] ??= adopt(x.ports[i]));
	if (name === 'MessagePort') return port(data);
	if (name === 'ReadableStream' || name === 'WritableStream' || name === 'TransformStream') {
		load('streams');
		return shared.receiveStream(name, data.map(port));
	}
	if (!readers.has(name)) load(moduleOf.get(name));
	return readers.get(name)(data);
}

// failedClone is error e, of cloning for operation op on interface
// iface, as Chrome throws it.
function failedClone(e, op, iface) {
	if (!(e instanceof DOMException) || e.name !== 'DataCloneError') return e;
	return new DOMException(`Failed to execute '${op}' on '${iface}': ${e.message}`, 'DataCloneError');
}

// transferList is the transfer of a message op on iface posts, checked:
// its ArrayBuffers, its ports, none from, its streams, its ImageBitmaps
// and its OffscreenCanvases. member names the dictionary that held it.
function transferList(t, op, iface, from = null, member = '') {
	const none = { buffers: [], ports: [], bitmaps: [], streams: [], canvases: [] };
	if (t === undefined) return none;
	const failed = `Failed to execute '${op}' on '${iface}': ${member && `Failed to read the 'transfer' property from '${member}': `}`;
	if (t === null || typeof t !== 'object' && typeof t !== 'function' || typeof t[Symbol.iterator] !== 'function')
		throw new TypeError(failed + 'The provided value cannot be converted to a sequence.');
	const list = [...t];
	if (list.some(v => v === null || typeof v !== 'object' && typeof v !== 'function')) throw new TypeError(failed + "Failed to convert value to 'object'.");
	const bitmapOf = shared.bitmapOf;
	list.forEach((v, i) => {
		const at = `Failed to execute '${op}' on '${iface}': `;
		const kind = h.bufferState(v);
		if (kind) {
			if (none.buffers.includes(v)) throw cloneError(`${at}ArrayBuffer at index ${i} is a duplicate of an earlier ArrayBuffer.`);
			if (kind === 2) throw cloneError(`${at}ArrayBuffer at index ${i} is already detached.`);
			if (kind === 3) throw new TypeError(`${at}ArrayBuffer at index ${i} is not detachable and could not be transferred.`);
			none.buffers.push(v);
		} else if (ports.has(v)) {
			if (v === from) throw cloneError(`${at}Port at index ${i} contains the source port.`);
			if (none.ports.includes(v)) throw cloneError(`${at}Message port at index ${i} is a duplicate of an earlier port.`);
			none.ports.push(v);
		} else if (shared.streamKind?.(v)) {
			const kind = shared.streamKind(v);
			if (none.streams.includes(v)) throw cloneError(`${at}${kind} at index ${i} is a duplicate of an earlier ${kind}.`);
			if (shared.streamLocked(v)) throw cloneError(`${at}A ${kind} could not be cloned because it was locked`);
			none.streams.push(v);
		} else if (bitmapOf?.(v)) {
			if (none.bitmaps.includes(v)) throw cloneError(`${at}ImageBitmap at index ${i} is a duplicate of an earlier ImageBitmap.`);
			none.bitmaps.push(v);
		} else if (shared.offscreenSent?.(v)) {
			const sent = shared.offscreenSent(v);
			if (none.canvases.includes(v)) throw cloneError(`${at}OffscreenCanvas at index ${i} is a duplicate of an earlier OffscreenCanvas.`);
			if (sent === 'detached') throw cloneError(`${at}An OffscreenCanvas could not be transferred because it was detached.`);
			if (sent === 'context') throw new DOMException(`${at}An OffscreenCanvas could not be transferred because it had a rendering context.`, 'InvalidStateError');
			none.canvases.push(v);
		} else throw cloneError(`${at}Value at index ${i} does not have a transferable type.`);
	});
	return none;
}

// transferSet sets up the transfer of t for a message written with it:
// its ports, then those of channels its streams go over, which start
// once the message has moved.
function transferSet(t) {
	const sent = t.streams.map(o => shared.sendStream(o));
	return { ports: [...t.ports, ...sent.flatMap(x => x.ports)], streams: t.streams, canvases: t.canvases, sent, moved: [] };
}
const started = x => {
	for (const s of x.sent) s.start();
};

// cloneWith is v cloned here with transfer t, which moves: its
// ArrayBuffers detached, its ports made anew, its ImageBitmaps closed and
// its streams sent over channels; and the ports made of t's.
function cloneWith(v, t) {
	const was = clones.transferring;
	const x = clones.transferring = transferSet(t);
	try {
		const data = h.clone(v, t.buffers);
		const ps = x.ports.map((p, i) => x.moved[i] ?? adopt(p));
		for (const b of t.bitmaps) b.close();
		for (const c of t.canvases) shared.offscreenMoved(c);
		started(x);
		return [data, ps.slice(0, t.ports.length)];
	} finally {
		clones.transferring = was;
	}
}

// sendAway has post send msg to another runtime with transfer t: post
// takes the message, with how many of the ports it brings are t's, t's
// ArrayBuffers and the function that moves the ports once the message
// is written, giving their ends.
function sendAway(msg, t, post) {
	const was = clones.transferring;
	const x = clones.transferring = transferSet(t);
	try {
		post([msg, t.ports.length], t.buffers, () => moved(x.ports));
		for (const b of t.bitmaps) b.close();
		for (const c of t.canvases) shared.offscreenMoved(c);
		started(x);
	} finally {
		clones.transferring = was;
	}
}

function clone(v) {
	return cloneWith(v, transferList(undefined))[0];
}

// The serializable interfaces the prelude has.
{
	const { DOMRect, DOMRectReadOnly, DOMPoint, DOMPointReadOnly, DOMQuad, fileList, listFiles } = api;
	const { geometry, quads, domExceptions, quotas } = S;
	shared.serializable(o => {
		const c = geometry.get(o);
		if (c) {
			const C = [DOMPoint, DOMPointReadOnly, DOMRect, DOMRectReadOnly].find(C => o instanceof C);
			return C && [C.name, [...c]];
		}
		const q = quads.get(o);
		if (q) return ['DOMQuad', q.map(p => [p.x, p.y, p.z, p.w])];
		const e = domExceptions.get(o);
		if (e) return quotas.has(o) ? undefined : ['DOMException', [e.name, e.message]];
		const files = listFiles(o);
		return files && ['FileList', files];
	}, {
		DOMPoint: c => new DOMPoint(...c),
		DOMPointReadOnly: c => new DOMPointReadOnly(...c),
		DOMRect: c => new DOMRect(...c),
		DOMRectReadOnly: c => new DOMRectReadOnly(...c),
		DOMQuad: ps => new DOMQuad(...ps.map(([x, y, z, w]) => ({ x, y, z, w }))),
		DOMException: ([name, message]) => new DOMException(message, name),
		FileList: files => fileList(files),
	});
}

shared.clone = v => h.clone(v, []);
define('structuredClone', { structuredClone(value, options = undefined) {
	const iface = scope === null ? 'Window' : 'WorkerGlobalScope';
	if (arguments.length === 0) throw new TypeError(`Failed to execute 'structuredClone' on '${iface}': 1 argument required, but only 0 present.`);
	if (options !== undefined && options !== null && typeof options !== 'object' && typeof options !== 'function')
		throw new TypeError(`Failed to execute 'structuredClone' on '${iface}': The provided value is not of type 'StructuredSerializeOptions'.`);
	const t = transferList(options?.transfer, 'structuredClone', iface, null, 'StructuredSerializeOptions');
	try {
		return cloneWith(value, t)[0];
	} catch (e) {
		throw failedClone(e, 'structuredClone', iface);
	}
} }.structuredClone);

// ── events of the window ────────────────────────────────────────────────

class HashChangeEvent extends Event {
	#old; #new;
	constructor(type, init) {
		needs('HashChangeEvent', 1, arguments.length);
		super(type, init);
		this.#old = String(init?.oldURL ?? '');
		this.#new = String(init?.newURL ?? '');
	}
	get oldURL() { return this.#old; }
	get newURL() { return this.#new; }
}

class PopStateEvent extends Event {
	#state;
	constructor(type, init) {
		needs('PopStateEvent', 1, arguments.length);
		super(type, init);
		this.#state = init?.state ?? null;
	}
	get state() { return this.#state; }
}

class MediaQueryListEvent extends Event {
	#media; #matches;
	constructor(type, init) {
		needs('MediaQueryListEvent', 1, arguments.length);
		super(type, init);
		this.#media = String(init?.media ?? '');
		this.#matches = !!init?.matches;
	}
	get media() { return this.#media; }
	get matches() { return this.#matches; }
}

for (const c of [HashChangeEvent, PopStateEvent, MediaQueryListEvent]) define(c.name, c);

// ── location and history ────────────────────────────────────────────────

let url = null;
const here = () => url || (url = new g.URL(h.url()));
// session is the session history the document loads into: the entries
// of other documents before its own and after them, nearest last and
// first, the entry it loads as and the one it came from, and how.
const session = JSON.parse(h.history());
const before = session.before ?? [], after = session.after ?? [];
// A document a traversal loads again takes back the entries of its own it
// had, session.own, at entry ownAt of them.
const own = session.own ?? [];
const entries = own.length === 0 ? [{ url: h.url(), state: h.historyState(0) ?? null, navState: h.historyState(1), key: session.entry.key || uuid(), id: session.entry.id || uuid(),
	restoration: session.entry.restoration, initiator: session.entry.initiator, referrer: session.entry.referrer, post: session.entry.post }] :
	own.map((e, k) => ({ url: k === (session.ownAt ?? 0) ? h.url() : e.url, state: h.historyState(0, k) ?? null, navState: h.historyState(1, k), key: e.key || uuid(), id: e.id || uuid(),
		restoration: e.restoration, initiator: e.initiator, referrer: e.referrer, scroll: e.scroll, post: e.post }));
let current = own.length === 0 ? 0 : session.ownAt ?? 0;
const activated = entries[current];
const ours = new WeakSet(entries);

// setURL gives the document URL u, as a new entry of the session history
// if push is set, the document now at its own entry current.
function setURL(u, push) {
	url = u;
	h.setURL(u.href, push, current);
}

const noHash = u => u.href.slice(0, u.href.length - u.hash.length - (u.href.endsWith('#') ? 1 : 0));
const fragmentOf = href => {
	const i = href.indexOf('#');
	return i < 0 ? null : href.slice(i + 1);
};
const hashChange = to => noHash(to) === noHash(here()) && to.href.includes('#') && fragmentOf(to.href) !== fragmentOf(here().href);

// nav is the navigation API's, once a script has asked for it, which
// fires its events as the document navigates: begin fires navigate,
// giving back null if it was canceled, else the navigation, which stays in
// the document if intercepted, and whose committed fires what follows.
const nav = () => modules.has('navigation') ? shared.navigation : null;

// commit takes the document's own session history to URL to: a new entry
// after the current one for push, which drops those after it, the current
// one changed for replace and reload, or to entry i for traverse; o gives
// the new entry's classic and navigation API state. It gives back the
// entry left and those dropped.
function commit(kind, to, o = {}) {
	const from = entries[current];
	let dropped = [];
	if (kind === 'traverse') {
		leave();
		current = o.i;
		to = new g.URL(entries[current].url);
	} else if (kind === 'push') {
		leave();
		dropped = [...entries.splice(current + 1), ...after.splice(0)];
		entries.push({ url: to.href, state: o.state ?? null, restoration: from.restoration, key: uuid(), id: uuid(), navState: o.navState, initiator: here().origin,
			referrer: from.referrer });
		current++;
	} else if (kind === 'reload') {
		from.navState = o.navState;
	} else {
		entries[current] = { ...from, url: to.href, state: o.state ?? null, id: uuid(), navState: o.navState, initiator: here().origin };
		dropped = [from];
	}
	ours.add(entries[current]);
	setURL(to, kind === 'push');
	return { kind, from, dropped };
}

// navigate goes to u, in place of the current entry if replace is set: to
// a fragment of the document, popstate fired and then the element it
// names scrolled to, running the script of a javascript: URL in a task,
// else to another document through the host, unless the navigation API's
// navigate event is canceled or intercepted, which keeps it in the
// document. how has the element that navigates it, a form's submission,
// whether it reloads the document, and what the navigation API gives.
function navigate(u, replace, how = {}) {
	// A URL is parsed against the document's base URL, which an
	// about:blank document has from its creator.
	const to = new g.URL(String(u), h.base());
	if (to.protocol === 'javascript:') {
		if (how.form) h.post(how.form.id, null);
		how.result?.abort();
		task(() => runURL(to.href));
		return;
	}
	const kind = how.reload ? 'reload' : replace || !how.form && to.href === here().href ? 'replace' : 'push';
	const same = !how.form && !how.reload && noHash(to) === noHash(here()) && to.href.includes('#');
	if (how.navState === undefined && (same || how.reload)) how = { ...how, navState: here().navState };
	const n = nav();
	const v = n?.begin({ kind, url: to.href, same, hashChange: same && hashChange(to), how });
	if (n && !v) {
		if (how.form) h.post(how.form.id, null);
		return;
	}
	if (v?.intercepted) {
		if (how.form) h.post(how.form.id, null);
		v.committed(commit(kind, to, { navState: how.navState }));
		return;
	}
	if (!same) {
		if (kind === 'reload' && how.navState !== undefined) entries[current].navState = how.navState;
		if (how.form) h.post(how.form.id, to.href);
		else h.navigate(to.href, kind);
		return;
	}
	const old = here().href;
	const c = commit(kind, to, { navState: how.navState });
	v?.committed(c);
	api.fireNative(g, new PopStateEvent('popstate', { state: null }));
	scrollToFragment(to.hash.slice(1));
	if (old !== to.href) task(() => api.fireNative(g, new HashChangeEvent('hashchange', { oldURL: old, newURL: to.href })));
}

// refreshing is the declarative refresh the document waits to make, as a
// meta element or its Refresh header asks: to url, delay seconds after it
// has loaded. One asked for later takes its place unless it waits longer,
// as Chrome's HttpRefreshScheduler::Schedule has it.
let refreshing = null, loadedOnce = false;
function refresh(content) {
	const r = parseRefresh(String(content));
	if (!r || refreshing && refreshing.delay < r.delay) return;
	if (refreshing?.timer) clearTimer(refreshing.timer);
	refreshing = r;
	if (loadedOnce) refreshAfter();
}
function refreshAfter() {
	const r = refreshing;
	r.timer = setTimer(() => {
		if (refreshing !== r) return;
		refreshing = null;
		// To the document's own URL, it reloads it; else it goes in place of
		// the current entry if within a second, as Chrome's
		// HttpRefreshScheduler::NavigateTask has it.
		if (noHash(r.url) === noHash(here()) && !here().href.startsWith('about:')) navigate(r.url.href, false, { reload: true });
		else navigate(r.url.href, r.delay <= 1);
	}, r.delay * 1000, [], false);
}
// loaded starts the refresh the document waits for, once it has loaded.
function loaded() {
	loadedOnce = true;
	if (refreshing) refreshAfter();
}

// parseRefresh is the delay, whole seconds, and URL that content, a
// declarative refresh's, asks for, or null if it is none, as the HTML
// standard's shared declarative refresh steps parse it.
function parseRefresh(s) {
	const space = c => c === ' ' || c === '\t' || c === '\n' || c === '\f' || c === '\r';
	const digit = c => c >= '0' && c <= '9';
	let i = 0;
	const skip = () => { while (i < s.length && space(s[i])) i++; };
	skip();
	const start = i;
	while (i < s.length && digit(s[i])) i++;
	if (i === start && s[i] !== '.') return null;
	const delay = i === start ? 0 : parseInt(s.slice(start, i), 10);
	while (i < s.length && (digit(s[i]) || s[i] === '.')) i++;
	let u = here().href;
	if (i < s.length) {
		if (s[i] !== ';' && s[i] !== ',' && !space(s[i])) return null;
		skip();
		if (s[i] === ';' || s[i] === ',') i++;
		skip();
	}
	if (i < s.length) {
		u = s.slice(i);
		const at = (c, j) => s[j]?.toLowerCase() === c;
		let quoted = false;
		if (at('u', i) && at('r', i + 1) && at('l', i + 2)) {
			let j = i + 3;
			while (j < s.length && space(s[j])) j++;
			if (s[j] === '=') {
				j++;
				while (j < s.length && space(s[j])) j++;
				i = j;
				quoted = true;
			}
		} else quoted = true;
		if (quoted) {
			let q = '';
			if (s[i] === '"' || s[i] === "'") q = s[i++];
			u = s.slice(i);
			if (q && u.includes(q)) u = u.slice(0, u.indexOf(q));
		}
	}
	try {
		return { delay, url: new g.URL(u, document.baseURI) };
	} catch {
		return null;
	}
}

// runURL runs the script of javascript: URL u, percent-decoded, as a
// classic script of the window.
function runURL(u) {
	let src = u.slice('javascript:'.length);
	try {
		src = decodeURIComponent(src);
	} catch {}
	try {
		(0, g.eval)(src);
	} catch (e) {
		api.reportError(e);
	}
}

// scrollToFragment makes the element fragment indicates the document's
// target, which :target matches, and unless scroll is false scrolls it
// into view, or to the top of the document for an empty fragment or top.
function scrollToFragment(frag, scroll = true) {
	const el = indicated(frag);
	api.host.target(el && el !== 'top' ? api.ref(el) : 0);
	if (!scroll) return;
	if (el === 'top') g.scrollTo(0, 0);
	else if (el) el.scrollIntoView();
}

// indicated is the element fragment frag indicates, 'top' for the top of
// the document, or null, as HTML finds them: by id, then the name of an
// a element, as it is and percent-decoded.
function indicated(frag) {
	if (frag === '') return 'top';
	const find = f => document.getElementById(f) ?? [...document.getElementsByName(f)].find(e => e.localName === 'a' && e.namespaceURI === HTML) ?? null;
	let d = frag;
	try {
		d = decodeURIComponent(frag);
	} catch {}
	return find(frag) ?? (d !== frag ? find(d) : null) ?? (d.toLowerCase() === 'top' ? 'top' : null);
}

// A Location's members are its own, as [LegacyUnforgeable] makes them,
// in the order Chrome gives them, with Object.prototype's valueOf and an
// undefined @@toPrimitive, as HTML has them.
// A DOMStringList is a list of strings scripts may read but not change.
const stringLists = S.stringLists ??= new WeakMap();
const strings = o => stringLists.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
class DOMStringList {
	constructor(t, list) {
		if (t !== made) illegal('DOMStringList');
		stringLists.set(this, list);
		list.forEach((v, i) => Object.defineProperty(this, i, { enumerable: true, value: v }));
	}
	get length() { return strings(this).length; }
	contains(s) { return strings(this).includes(String(s)); }
	item(i) { return strings(this)[i >>> 0] ?? null; }
}
Object.defineProperty(DOMStringList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
define('DOMStringList', DOMStringList);
shared.stringList = list => new DOMStringList(made, list);

const locationMember = o => {
	if (o !== location) throw new TypeError('Illegal invocation');
	return here();
};
const setComponent = (name, v) => {
	const u = new g.URL(locationMember(location).href);
	u[name] = v;
	navigate(u.href, false);
};
const locationMembers = Object.getOwnPropertyDescriptors({
	get ancestorOrigins() { locationMember(this); return new DOMStringList(made, []); },
	get href() { return locationMember(this).href; },
	set href(v) { locationMember(this); navigate(v, false); },
	get origin() { return locationMember(this).origin; },
	get protocol() { return locationMember(this).protocol; },
	set protocol(v) { locationMember(this); setComponent('protocol', v); },
	get host() { return locationMember(this).host; },
	set host(v) { locationMember(this); setComponent('host', v); },
	get hostname() { return locationMember(this).hostname; },
	set hostname(v) { locationMember(this); setComponent('hostname', v); },
	get port() { return locationMember(this).port; },
	set port(v) { locationMember(this); setComponent('port', v); },
	get pathname() { return locationMember(this).pathname; },
	set pathname(v) { locationMember(this); setComponent('pathname', v); },
	get search() { return locationMember(this).search; },
	set search(v) { locationMember(this); setComponent('search', v); },
	get hash() { return locationMember(this).hash; },
	set hash(v) {
		// The fragment is set even to nothing, as in href#, and left if it
		// is the same.
		const cur = locationMember(this).href, to = new g.URL(noHash(here()) + '#' + String(v).replace(/^#/, '')).href;
		if (fragmentOf(to) !== fragmentOf(cur)) navigate(to, false);
	},
	assign(v) { locationMember(this); navigate(v, false); },
	reload() { navigate(locationMember(this).href, false, { reload: true }); },
	replace(v) { locationMember(this); navigate(v, true); },
	toString() { return locationMember(this).href; },
});
for (const d of Object.values(locationMembers)) {
	d.configurable = false;
	if ('value' in d) d.writable = false;
	for (const fn of [d.get, d.set, d.value]) if (fn) native(fn);
}
class Location {
	constructor(t) {
		if (t !== made) illegal('Location');
		Object.defineProperties(this, {
			valueOf: { value: Object.prototype.valueOf },
			...locationMembers,
			[Symbol.toPrimitive]: { value: undefined },
		});
	}
}

const location = new Location(made);
Object.defineProperty(g, 'location', { ...accessors({
	get location() { return location; },
	set location(v) { navigate(v, false); },
}), enumerable: false });

function change(state, u, push) {
	const what = push ? 'pushState' : 'replaceState';
	try {
		state = clone(state);
	} catch (e) {
		throw failedClone(e, what, 'History');
	}
	let to = here();
	if (u != null) {
		to = new g.URL(String(u), document.baseURI);
		if (to.origin !== here().origin || to.protocol !== here().protocol)
			throw new DOMException(`Failed to execute '${what}' on 'History': A history state object with URL '${to.href}' cannot be created in a document with origin '${here().origin}' and URL '${here().href}'.`, 'SecurityError');
	}
	const kind = push ? 'push' : 'replace';
	const n = nav();
	const v = n?.begin({ kind, url: to.href, same: true, hashChange: hashChange(to), how: {} });
	if (n && !v) return;
	const c = commit(kind, to, { state });
	v?.committed(c);
}

// leave keeps in the current entry of the session history where the
// document is scrolled to, which traversing back to it restores if the
// entry's scroll restoration mode, which entries pushed after it take, is
// auto.
function leave() {
	entries[current].scroll = api.host.scroll();
}

// traverse goes to entry i of the session history, as how has it from
// the navigation API: popstate fires, then the scroll position kept in it
// is restored unless scripts restore it themselves, the document scrolled
// to its fragment otherwise, which is its target, and hashchange fires if
// only that changed; a navigation the navigation API intercepts restores
// the scroll position once it is done.
function traverse(i, how = {}) {
	if (i < 0 || i >= entries.length || i === current) return;
	const old = here(), e = entries[i], to = new g.URL(e.url);
	const n = nav();
	const v = n?.begin({ kind: 'traverse', url: e.url, same: true, hashChange: hashChange(to), entry: e, how });
	if (n && !v) return;
	const c = commit('traverse', null, { i });
	v?.committed(c);
	api.fireNative(g, new PopStateEvent('popstate', { state: e.state }));
	if (!v?.intercepted) restore(e);
	if (noHash(old) === noHash(here()) && old.hash !== here().hash) api.fireNative(g, new HashChangeEvent('hashchange', { oldURL: old.href, newURL: here().href }));
}

// restore restores the scroll position entry e keeps if its scroll
// restoration mode is auto, else scrolls to its fragment, which is the
// document's target.
function restore(e) {
	const kept = (e.restoration ?? 'auto') === 'auto' && e.scroll;
	if (e.url.includes('#')) scrollToFragment(fragmentOf(e.url), !kept);
	else api.host.target(0);
	if (kept) g.scrollTo({left: e.scroll[0], top: e.scroll[1], behavior: 'instant'});
}

// histories holds of each window's History the session history it works
// on, which its members, of whichever window's realm, read and change.
const histories = S.histories ??= new WeakMap();
const historyOf = o => histories.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
class History {
	constructor(key) { if (key !== made) illegal('History'); }
	get length() { return historyOf(this).length(); }
	get state() { const s = historyOf(this); return s.entries[s.current()].state; }
	get scrollRestoration() { return historyOf(this).restoration(); }
	set scrollRestoration(v) { if (v === 'auto' || v === 'manual') historyOf(this).restoration(v); }
	pushState(state, title, u = undefined) {
		const s = historyOf(this);
		if (arguments.length < 2) throw new TypeError("Failed to execute 'pushState' on 'History': 2 arguments required.");
		s.change(state, u, true);
	}
	replaceState(state, title, u = undefined) {
		const s = historyOf(this);
		if (arguments.length < 2) throw new TypeError("Failed to execute 'replaceState' on 'History': 2 arguments required.");
		s.change(state, u, false);
	}
	back() { this.go(-1); }
	forward() { this.go(1); }
	go(d = undefined) {
		historyOf(this).go(d | 0);
	}
}
define('History', History);
define('Location', Location);
const history = new History(made);
histories.set(history, {
	entries,
	length: () => {
		const n = h.sessionLength();
		return n >= 0 ? n : before.length + entries.length + after.length;
	},
	current: () => current,
	restoration: v => v === undefined ? entries[current].restoration ?? 'auto' : (entries[current].restoration = v),
	change,
	go(d, how = {}) {
		if (d === 0) {
			navigate(here().href, false, { reload: true });
			return;
		}
		// The joint session history of the page and its frames decides
		// which documents go where; this one goes to entry i of its own.
		const i = h.sessionGo(d);
		if (i >= 0) task(() => traverse(i, how));
	},
});
shared.history = { entries, before, after, session, activated, ours, current: () => current, here, navigate, traverse, restore, commit,
	scrollToFragment, fragmentOf, go: (d, how) => historyOf(history).go(d, how), clone, task };
define('history', history);
Object.defineProperty(g, 'navigation', accessors({ get navigation() { return load('navigation') && shared.navigation.object; } }));
Object.defineProperty(g, 'indexedDB', accessors({ get indexedDB() { return load('indexeddb').factory; } }));

// ── storage ─────────────────────────────────────────────────────────────

const areas = S.areas ??= new WeakMap();
const area = s => {
	const a = areas.get(s);
	if (a === undefined) throw new TypeError('Illegal invocation');
	return a;
};

class Storage {
	constructor() { illegal('Storage'); }
	get length() { return h.storageKeys(area(this)).length; }
	key(i) { return h.storageKeys(area(this))[i >>> 0] ?? null; }
	getItem(k) { return h.storageGet(area(this), String(k)); }
	setItem(k, v) {
		k = String(k);
		if (!h.storageSet(area(this), k, String(v), myWin))
			throw new QuotaExceededError(`Failed to execute 'setItem' on 'Storage': Setting the value of '${k}' exceeded the quota.`);
	}
	removeItem(k) { h.storageRemove(area(this), String(k), myWin); }
	clear() { h.storageClear(area(this), myWin); }
}

// storage is the Storage of area session, whose keys are its properties
// too.
function storage(session) {
	const s = Object.create(Storage.prototype);
	const own = k => typeof k === 'symbol' || k in Storage.prototype;
	const p = new Proxy(s, {
		get: (t, k) => own(k) ? Reflect.get(t, k, p) : h.storageGet(session, k) ?? undefined,
		set: (t, k, v) => {
			if (own(k)) return Reflect.set(t, k, v, p);
			p.setItem(k, v);
			return true;
		},
		has: (t, k) => own(k) || h.storageGet(session, k) !== null,
		deleteProperty: (t, k) => {
			if (!own(k)) h.storageRemove(session, k, myWin);
			return true;
		},
		ownKeys: () => h.storageKeys(session),
		getOwnPropertyDescriptor: (t, k) => {
			if (own(k)) return undefined;
			const v = h.storageGet(session, k);
			return v === null ? undefined : { value: v, writable: true, enumerable: true, configurable: true };
		},
		defineProperty: (t, k, d) => {
			if (own(k)) return false;
			p.setItem(k, d.value);
			return true;
		},
	});
	areas.set(p, session);
	return p;
}
define('Storage', Storage);
const localArea = storage(false), sessionArea = storage(true);
// A document of an opaque origin, sandboxed without allow-same-origin, at a
// data: URL or Chrome's error page, has no storage or cookies, as
// LocalDOMWindow::localStorage and Document::cookie say why.
const sandboxed = h.sandboxed();
const sandboxError = (what, cookie) => new DOMException(`Failed to ${what}: ${sandboxed === 'sandbox' ? "The document is sandboxed and lacks the 'allow-same-origin' flag."
	: sandboxed === 'data' ? `${cookie ? 'Cookies are' : 'Storage is'} disabled inside 'data:' URLs.` : 'Access is denied for this document.'}`, 'SecurityError');
Object.defineProperty(g, 'localStorage', accessors({ get localStorage() {
	if (sandboxed) throw sandboxError("read the 'localStorage' property from 'Window'");
	return localArea;
} }));
Object.defineProperty(g, 'sessionStorage', accessors({ get sessionStorage() {
	if (sandboxed) throw sandboxError("read the 'sessionStorage' property from 'Window'");
	return sessionArea;
} }));
// A window hears of the changes other windows make to the storage it has.
if (h.workerScope() === null) {
	h.storageListen(h.window(), (session, key, oldValue, newValue, url) =>
		api.fireNative(g, new g.StorageEvent('storage', { key, oldValue, newValue, url, storageArea: session ? sessionArea : localArea })));
}

// ── cookies ─────────────────────────────────────────────────────────────

// The page's cookies are the browser's, which its requests send and take
// too, less those only HTTP may see.
Object.defineProperty(api.Document.prototype, 'cookie', accessors({
	get cookie() {
		if (sandboxed) throw sandboxError("read the 'cookie' property from 'Document'", true);
		return h.cookie();
	},
	set cookie(v) {
		if (sandboxed) throw sandboxError("set the 'cookie' property on 'Document'", true);
		h.setCookie(String(v));
	},
}));

// ── navigator ───────────────────────────────────────────────────────────

const secure = h.secure();
define('isSecureContext', secure);
// The event handlers only a secure context has.
if (!secure) {
	for (const o of [g.HTMLElement.prototype, g.SVGElement.prototype, g.MathMLElement.prototype, g.Document.prototype, g]) delete o.onpointerrawupdate;
	for (const k of ['ondevicemotion', 'ondeviceorientation', 'ondeviceorientationabsolute', 'DeviceMotionEvent',
		'DeviceMotionEventAcceleration', 'DeviceMotionEventRotationRate', 'DeviceOrientationEvent', 'ServiceWorker',
		'ServiceWorkerContainer', 'ServiceWorkerRegistration', 'NavigationPreloadManager']) delete g[k];
}

// iface defines interfaces.
const iface = (...cs) => {
	for (const c of cs) define(c.name, c);
};
const argsNeeded = (iface, op, n, got) => {
	if (got >= n) return;
	const what = op === 'constructor' ? `construct '${iface}'` : `execute '${op}' on '${iface}'`;
	throw new TypeError(`Failed to ${what}: ${n} argument${n > 1 ? 's' : ''} required, but only ${got} present.`);
};

// The async clipboard: what navigator.clipboard reads and writes of the
// page's clipboard, which it shares with copy and paste (js/clipboard.go),
// as Chrome has it: text, markup, PNG and SVG images, and types of the
// page's own, named "web " and a MIME type.
const clipFail = (op, msg, name) => name ? new DOMException(`Failed to execute '${op}' on 'Clipboard': ${msg}`, name)
	: new TypeError(`Failed to execute '${op}' on 'Clipboard': ${msg}`);
const clipKinds = ['text/plain', 'text/html', 'image/png', 'image/svg+xml'];
const webType = t => /^web [!#$%&'*+.^_`|~0-9a-z-]+\/[!#$%&'*+.^_`|~0-9a-z-]+$/.test(t);
const itemData = new WeakMap();
class ClipboardItem {
	constructor(items, options) {
		argsNeeded('ClipboardItem', 'constructor', 1, arguments.length);
		if (items === null || typeof items !== 'object' && typeof items !== 'function') throw new TypeError("Failed to construct 'ClipboardItem': The provided value is not of type '(record<DOMString, (Blob or DOMString or Promise<Blob or DOMString>)>)'.");
		const data = new Map();
		for (const k of Object.keys(items)) data.set(k, items[k]);
		if (!data.size) throw new TypeError("Failed to construct 'ClipboardItem': Empty dictionary argument");
		itemData.set(this, { data, types: Object.freeze([...data.keys()]) });
	}
	get types() { return itemOf(this).types; }
	getType(type) {
		const it = itemOf(this);
		argsNeeded('ClipboardItem', 'getType', 1, arguments.length);
		type = String(type);
		if (!it.data.has(type)) return Promise.reject(new DOMException("Failed to execute 'getType' on 'ClipboardItem': The type was not found", 'NotFoundError'));
		return Promise.resolve(it.data.get(type)).then(v => v instanceof g.Blob ? v : new g.Blob([String(v)], { type }));
	}
	static supports(type) {
		argsNeeded('ClipboardItem', 'supports', 1, arguments.length);
		type = String(type);
		return clipKinds.includes(type) || webType(type);
	}
}
const itemOf = o => {
	const it = itemData.get(o);
	if (!it) throw new TypeError('Illegal invocation');
	return it;
};
// readable reports whether the page may read the clipboard, or rejects
// op.
const readable = op => permissionState('clipboard-read') === 'granted' ? null : Promise.reject(clipFail(op, 'Read permission denied.', 'NotAllowedError'));
// htmlDocument is markup as a document of its own serializes it.
const htmlDocument = s => new g.DOMParser().parseFromString(s, 'text/html').documentElement.outerHTML;
class Clipboard extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('Clipboard');
		super();
	}
	read(options) {
		return readable('read') ?? Promise.resolve().then(() => {
			const raw = new Set(options?.unsanitized ?? []);
			const data = new Map();
			// Chrome reads the page's own types first, then the system's in
			// an order of its own.
			const rank = t => ['text/plain', 'text/html', 'image/svg+xml', 'image/png'].indexOf(t);
			for (const [t, v] of h.clipRead().sort((a, b) => rank(a[0]) - rank(b[0]))) {
				if (!clipKinds.includes(t) && !webType(t)) continue;
				let x = v;
				if (t === 'text/html' && !raw.has(t)) x = sanitized(v);
				data.set(t, new g.Blob([x], { type: t.startsWith('web ') ? t.slice(4) : t }));
			}
			if (!data.size) return [];
			const it = Object.create(ClipboardItem.prototype);
			itemData.set(it, { data, types: Object.freeze([...data.keys()]) });
			return [it];
		});
	}
	readText() {
		return readable('readText') ?? Promise.resolve(h.clipRead().find(x => x[0] === 'text/plain')?.[1] ?? '');
	}
	write(items) {
		if (arguments.length < 1) return Promise.reject(clipFail('write', '1 argument required, but only 0 present.'));
		let list;
		try {
			list = Array.from(items, x => {
				if (!itemData.has(x)) throw clipFail('write', "Failed to convert value to 'ClipboardItem'.");
				return x;
			});
		} catch (e) {
			return Promise.reject(e instanceof TypeError && e.message.startsWith('Failed') ? e : clipFail('write', "The provided value cannot be converted to a sequence."));
		}
		if (!list.length) return Promise.resolve();
		if (list.length > 1) return Promise.reject(clipFail('write', 'Support for multiple ClipboardItems is not implemented.', 'NotAllowedError'));
		const { data } = itemData.get(list[0]);
		for (const t of data.keys()) if (!clipKinds.includes(t) && !webType(t)) return Promise.reject(clipFail('write', `Type ${t} not supported on write.`, 'NotAllowedError'));
		return Promise.all([...data].map(([t, v]) => Promise.resolve(v).then(async x => {
			const want = t.startsWith('web ') ? t.slice(4) : t;
			if (x instanceof g.Blob) {
				if (x.type !== want) throw clipFail('write', `Type ${t} does not match the blob's type ${x.type}`, 'NotAllowedError');
				x = t.startsWith('image/') ? await x.arrayBuffer() : await x.text();
			} else x = String(x);
			return [t, t === 'text/html' ? htmlDocument(x) : x];
		}))).then(all => { h.clipWrite(all); });
	}
	writeText(data) {
		if (arguments.length < 1) return Promise.reject(clipFail('writeText', '1 argument required, but only 0 present.'));
		h.clipWrite([['text/plain', String(data)]]);
		return Promise.resolve();
	}
}
// sanitized is markup as the clipboard's scripts read it: its body's
// content, with no scripts and no event handlers.
function sanitized(s) {
	const d = new g.DOMParser().parseFromString(s, 'text/html');
	for (const x of [...d.querySelectorAll('script')]) x.remove();
	for (const x of d.querySelectorAll('*')) for (const a of [...x.attributes]) if (/^on/i.test(a.name)) x.removeAttribute(a.name);
	return d.body?.innerHTML ?? '';
}
const clipboard = new Clipboard(made);

const [userAgent, platform, ...languages] = h.agent();
Object.freeze(languages);
const [cores, deviceMemory] = h.device();

// The plugins and MIME types Chrome 143 gives with its PDF viewer, as
// Blink's NavigatorPlugins lists them where the viewer is on: five
// plugins of the internal PDF viewer, each with application/pdf and
// text/pdf, and those two MIME types, of the first.
const pdfPluginNames = ['PDF Viewer', 'Chrome PDF Viewer', 'Chromium PDF Viewer', 'Microsoft Edge PDF Viewer', 'WebKit built-in PDF'];
const pdfTypes = ['application/pdf', 'text/pdf'];
const pluginOf = new WeakMap(), mimeOf = new WeakMap();
const index = i => { const n = Number(i) >>> 0; return n; };
// listed gives o the items of list as its indexed properties, enumerable,
// and as its named ones by name, not, as a legacy platform object has
// them.
function listed(o, list, name) {
	list.forEach((x, i) => Object.defineProperty(o, i, { value: x, enumerable: true, configurable: true }));
	for (const x of list) if (!Object.hasOwn(o, name(x))) Object.defineProperty(o, name(x), { value: x, configurable: true });
}
class PluginArray {
	constructor(key) { if (key !== made) illegal('PluginArray'); }
	get length() { return pluginList.length; }
	item(i) { argsNeeded('PluginArray', 'item', 1, arguments.length); return pluginList[index(i)] ?? null; }
	namedItem(n) { argsNeeded('PluginArray', 'namedItem', 1, arguments.length); return pluginList.find(p => pluginOf.get(p).name === String(n)) ?? null; }
	refresh() {}
}
class MimeTypeArray {
	constructor(key) { if (key !== made) illegal('MimeTypeArray'); }
	get length() { return mimeList.length; }
	item(i) { argsNeeded('MimeTypeArray', 'item', 1, arguments.length); return mimeList[index(i)] ?? null; }
	namedItem(n) { argsNeeded('MimeTypeArray', 'namedItem', 1, arguments.length); return mimeList.find(m => mimeOf.get(m).type === String(n)) ?? null; }
}
const ownPlugin = o => { const p = pluginOf.get(o); if (!p) illegal('Plugin'); return p; };
const ownMime = o => { const m = mimeOf.get(o); if (!m) illegal('MimeType'); return m; };
class Plugin {
	constructor() { illegal('Plugin'); }
	get name() { return ownPlugin(this).name; }
	get filename() { ownPlugin(this); return 'internal-pdf-viewer'; }
	get description() { ownPlugin(this); return 'Portable Document Format'; }
	get length() { return ownPlugin(this).types.length; }
	item(i) { argsNeeded('Plugin', 'item', 1, arguments.length); return ownPlugin(this).types[index(i)] ?? null; }
	namedItem(n) { argsNeeded('Plugin', 'namedItem', 1, arguments.length); return ownPlugin(this).types.find(m => mimeOf.get(m).type === String(n)) ?? null; }
}
class MimeType {
	constructor() { illegal('MimeType'); }
	get type() { return ownMime(this).type; }
	get suffixes() { ownMime(this); return 'pdf'; }
	get description() { ownMime(this); return 'Portable Document Format'; }
	get enabledPlugin() { return ownMime(this).plugin; }
}
for (const c of [PluginArray, MimeTypeArray, Plugin])
	Object.defineProperty(c.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
const mimeTypeFor = (type, plugin) => { const m = Object.create(MimeType.prototype); mimeOf.set(m, { type, plugin }); return m; };
const pluginList = pdfPluginNames.map(name => {
	const p = Object.create(Plugin.prototype), d = { name, types: [] };
	pluginOf.set(p, d);
	d.types = pdfTypes.map(t => mimeTypeFor(t, p));
	listed(p, d.types, m => mimeOf.get(m).type);
	return p;
});
const mimeList = pdfTypes.map(t => mimeTypeFor(t, pluginList[0]));
const plugins = new PluginArray(made), mimeTypes = new MimeTypeArray(made);
listed(plugins, pluginList, p => pluginOf.get(p).name);
listed(mimeTypes, mimeList, m => mimeOf.get(m).type);

// The network's quality as Chrome gives it, with noise of the page's host.
class NetworkInformation extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('NetworkInformation');
		super();
	}
	get effectiveType() { return h.network()[0]; }
	get rtt() { return Number(h.network()[1]); }
	get downlink() { return Number(h.network()[2]); }
	get saveData() { return false; }
}
handlers(NetworkInformation.prototype, ['change']);
const connection = new NetworkInformation(made);

// The page's permissions as Chrome has them where it may ask the user for
// one: for each it knows, the name its PermissionStatus gives, Chrome's
// own, and its state in a secure context, those it would ask for being
// prompt; and the reasons it gives for those it has turned off. An
// insecure context has none but local network access, which it may still
// ask for. Of those, only notifications are asked for, of the browser's
// notifier, which denies them where there is none, as headless Chrome
// denies them.
const permissionStates = {
	accelerometer: ['sensors', 'granted'], 'background-fetch': ['background_fetch', 'granted'],
	'background-sync': ['background_sync', 'granted'], camera: ['video_capture', 'prompt'],
	'captured-surface-control': ['captured-surface-control', 'prompt'], 'clipboard-read': ['clipboard_read', 'prompt'],
	'clipboard-write': ['clipboard_write', 'granted'], 'display-capture': ['display_capture', 'prompt'],
	fullscreen: ['fullscreen', 'denied'], geolocation: ['geolocation', 'prompt'], gyroscope: ['sensors', 'granted'],
	'idle-detection': ['idle_detection', 'prompt'], 'keyboard-lock': ['keyboard-lock', 'granted'],
	'local-fonts': ['local_fonts', 'prompt'], 'local-network-access': ['local-network-access', 'prompt'],
	magnetometer: ['sensors', 'granted'], microphone: ['audio_capture', 'prompt'], midi: ['midi', 'prompt'],
	notifications: ['notifications', 'prompt'], 'payment-handler': ['payment_handler', 'granted'],
	'periodic-background-sync': ['periodic_background_sync', 'denied'], 'persistent-storage': ['durable_storage', 'prompt'],
	'pointer-lock': ['pointer-lock', 'granted'], push: ['notifications', 'prompt'], 'screen-wake-lock': ['screen_wake_lock', 'granted'],
	'storage-access': ['storage-access', 'granted'], 'top-level-storage-access': ['top-level-storage-access', 'prompt'],
	'window-management': ['window-management', 'prompt'],
};
const permissionsOff = {
	'ambient-light-sensor': 'GenericSensorExtraClasses flag is not enabled.', nfc: 'Web NFC is not enabled.',
	'speaker-selection': 'The Speaker Selection API is not enabled.', 'system-wake-lock': 'System Wake Lock is not enabled.',
	'web-app-installation': 'The Web App Install API is not enabled.',
};
// granted are the permissions the page was given beyond Chrome's own.
const granted = new Set(secure ? h.granted() ?? [] : []);
// notifyPermission is Notification.permission, as Notification::permission
// has it: denied in an insecure context, else what the page was given or
// the user decided for its origin, and default if neither, but denied in
// a frame of another origin than its top's, unless asking for the
// permission's state, which the frame may not ask for.
const notifyPermission = (asking = false) => {
	if (!secure) return 'denied';
	if (granted.has('notifications')) return 'granted';
	const [decided, crossOrigin] = h.notifyState();
	return decided || (crossOrigin && !asking ? 'denied' : 'default');
};
// notifyStatuses are the PermissionStatus objects of notifications, told
// as the user decides.
const notifyStatuses = new Set();
const permissionState = name => {
	const [chromeName, state] = permissionStates[name];
	if (chromeName === 'notifications') return { default: 'prompt', denied: 'denied', granted: 'granted' }[notifyPermission(true)];
	if (granted.has(name)) return 'granted';
	return secure || name === 'local-network-access' ? state : 'denied';
};

// permissionChanged sets the state of a PermissionStatus, firing its
// change event if it is another.
let permissionChanged;
class PermissionStatus extends EventTarget {
	#name; #state;
	constructor(key, name, state) {
		if (key !== made) illegal('PermissionStatus');
		super();
		this.#name = name;
		this.#state = state;
	}
	get name() { return this.#name; }
	get state() { return this.#state; }
	static {
		permissionChanged = (s, state) => {
			if (s.#state === state) return;
			s.#state = state;
			api.fireNative(s, new Event('change'));
		};
	}
}
handlers(PermissionStatus.prototype, ['change']);

class Permissions {
	constructor(key) { if (key !== made) illegal('Permissions'); }
	query(d) {
		const fail = m => Promise.reject(new TypeError(`Failed to execute 'query' on 'Permissions': ${m}`));
		if (arguments.length === 0) return fail('1 argument required, but only 0 present.');
		if (d === null || typeof d !== 'object' && typeof d !== 'function') return fail("parameter 1 is not of type 'object'.");
		const read = "Failed to read the 'name' property from 'PermissionDescriptor': ";
		if (d.name === undefined) return fail(read + 'Required member is undefined.');
		const name = String(d.name);
		if (Object.hasOwn(permissionsOff, name)) return fail(permissionsOff[name]);
		if (!Object.hasOwn(permissionStates, name))
			return fail(read + `The provided value '${name}' is not a valid enum value of type PermissionName.`);
		if (name === 'push' && !d.userVisibleOnly)
			return Promise.reject(new DOMException("Failed to execute 'query' on 'Permissions': Push Permission without userVisibleOnly:true isn't supported yet.", 'NotSupportedError'));
		if (name === 'fullscreen' && !d.allowWithoutGesture) return fail('Fullscreen Permission only supports allowWithoutGesture:true.');
		if (name === 'top-level-storage-access') {
			let o = 'null';
			try { o = new g.URL(String(d.requestedOrigin)).origin; } catch (e) {}
			if (o === 'null') return fail('The requested origin is invalid.');
		}
		const status = new PermissionStatus(made, permissionStates[name][0], permissionState(name));
		if (status.name === 'notifications') notifyStatuses.add(status);
		return Promise.resolve(status);
	}
}
const permissions = new Permissions(made);

// Whether the user has ever activated the page, and lately enough for it
// to do what only the user may ask for.
class UserActivation {
	constructor(key) { if (key !== made) illegal('UserActivation'); }
	get hasBeenActive() { return h.activation()[0]; }
	get isActive() { return h.activation()[1]; }
}
const userActivation = new UserActivation(made);

// showPicker asks what Chrome asks first, then shows a file input's
// picker as a click on it does; avrid has no other pickers, as headless
// Chrome shows none.
{
	const immutable = el => el.matches(':disabled') || el.localName === 'input' && el.hasAttribute('readonly') &&
		/^(text|search|url|tel|email|password|date|month|week|time|datetime-local|number)$/.test(el.type);
	for (const [C, what] of [[g.HTMLInputElement, "Failed to execute 'showPicker' on 'HTMLInputElement': HTMLInputElement::showPicker() "],
		[g.HTMLSelectElement, "Failed to execute 'showPicker' on 'HTMLSelectElement': showPicker() "]])
		defineAll(C.prototype, {
			showPicker() {
				if (immutable(this)) throw new DOMException(what + 'cannot be used on immutable controls.', 'InvalidStateError');
				if (!h.activation()[1]) throw new DOMException(what + 'requires a user gesture.', 'NotAllowedError');
				h.showPicker(api.ref(this));
			},
		});
}

class Navigator {
	constructor(key) { if (key !== made) illegal('Navigator'); }
	get userAgent() { return userAgent; }
	get appCodeName() { return 'Mozilla'; }
	get appName() { return 'Netscape'; }
	get appVersion() { return userAgent.replace(/^Mozilla\//, ''); }
	get product() { return 'Gecko'; }
	get productSub() { return '20030107'; }
	get vendor() { return 'Google Inc.'; }
	get vendorSub() { return ''; }
	get platform() { return platform; }
	get language() { return languages[0]; }
	get languages() { return languages; }
	get onLine() { return true; }
	get cookieEnabled() { return true; }
	get doNotTrack() { return null; }
	get hardwareConcurrency() { return cores; }
	get maxTouchPoints() { return 0; }
	get deviceMemory() { return deviceMemory; }
	get webdriver() { return false; }
	get pdfViewerEnabled() { return true; }
	get plugins() { return plugins; }
	get mimeTypes() { return mimeTypes; }
	get connection() { return connection; }
	get permissions() { return permissions; }
	get userActivation() { return userActivation; }
	get clipboard() { return clipboard; }
	get gpu() { return load('webgpu').gpu; }
	get scheduling() { return api.scheduling; }
	javaEnabled() { return false; }
	sendBeacon(url, data = null) {
		needs("'sendBeacon' on 'Navigator'", 1, arguments.length, true);
		const fail = m => { throw new TypeError(`Failed to execute 'sendBeacon' on 'Navigator': ${m}`); };
		let u;
		try {
			u = new g.URL(String(url), here().href);
		} catch {
			fail('The URL argument is ill-formed or unsupported.');
		}
		if (u.protocol !== 'http:' && u.protocol !== 'https:') fail('Beacons are only supported over HTTP(S).');
		if (data instanceof g.ReadableStream) fail('sendBeacon cannot have a ReadableStream body.');
		const size = beaconSize(data);
		if (beaconBytes + size > beaconQuota) return false;
		beaconBytes += size;
		bodyOf(data).then(({ bytes, type }) => {
			const mode = type === null || corsSafeType(type) ? 'no-cors' : 'cors';
			h.beacon(u.href, type, bytes, mode, () => { beaconBytes -= size; });
		}, () => { beaconBytes -= size; });
		return true;
	}
	vibrate(pattern) { return false; }
}
// The bytes of the beacons on their way, which Chrome holds to its quota
// for keepalive requests.
let beaconBytes = 0;
const beaconQuota = 65536;
// beaconSize is how many bytes beacon data is, as encoded.
function beaconSize(data) {
	if (data == null) return 0;
	if (data instanceof ArrayBuffer || ArrayBuffer.isView(data)) return data.byteLength;
	if (data instanceof g.Blob) return data.size;
	if (data instanceof g.FormData) {
		let n = 0;
		for (const [k, v] of data) n += 100 + k.length + (typeof v === 'string' ? new g.TextEncoder().encode(v).length : v.size);
		return n;
	}
	return new g.TextEncoder().encode(String(data)).length;
}
// corsSafeType reports whether content type t is one a no-cors request
// may send, as the Fetch standard's CORS-safelisted request headers have
// it.
function corsSafeType(t) {
	const essence = String(t).split(';')[0].trim().toLowerCase();
	return essence === 'application/x-www-form-urlencoded' || essence === 'multipart/form-data' || essence === 'text/plain';
}
// What only a secure context has.
if (!secure) for (const k of ['deviceMemory', 'clipboard', 'gpu']) delete Navigator.prototype[k];
iface(Navigator, Clipboard, ClipboardItem, PluginArray, MimeTypeArray, Plugin, MimeType, NetworkInformation, PermissionStatus, Permissions, UserActivation);
if (!secure) delete g.Clipboard, delete g.ClipboardItem;
define('navigator', new Navigator(made));

// ── the screen and the window on it ─────────────────────────────────────

const orientationTypes = ['any', 'natural', 'landscape', 'portrait', 'portrait-primary', 'portrait-secondary',
	'landscape-primary', 'landscape-secondary'];
class ScreenOrientation extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('ScreenOrientation');
		super();
	}
	get type() {
		const [w, ht] = h.screen();
		return w >= ht ? 'landscape-primary' : 'portrait-primary';
	}
	get angle() { return 0; }
	lock(o) {
		try {
			argsNeeded('ScreenOrientation', 'lock', 1, arguments.length);
			if (!orientationTypes.includes(String(o)))
				throw new TypeError(`Failed to execute 'lock' on 'ScreenOrientation': The provided value '${String(o)}' is not a valid enum value of type OrientationLockType.`);
		} catch (e) {
			return Promise.reject(e);
		}
		return Promise.reject(new DOMException('screen.orientation.lock() is not available on this device.', 'NotSupportedError'));
	}
	unlock() {}
}
handlers(ScreenOrientation.prototype, ['change']);
const orientation = new ScreenOrientation(made);

// The screen, as the window system gives it: its size, the area of it
// windows may take, and its colors, 24 bits of them as Chrome has.
class Screen extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('Screen');
		super();
	}
	get width() { return h.screen()[0]; }
	get height() { return h.screen()[1]; }
	get availLeft() { return h.screen()[2]; }
	get availTop() { return h.screen()[3]; }
	get availWidth() { return h.screen()[4]; }
	get availHeight() { return h.screen()[5]; }
	get colorDepth() { return 24; }
	get pixelDepth() { return 24; }
	get orientation() { return orientation; }
	get isExtended() { return false; }
}
handlers(Screen.prototype, ['change']);
if (!secure) delete Screen.prototype.isExtended, delete Screen.prototype.onchange;
iface(Screen, ScreenOrientation);
// replaceable gives the window attribute k, which a script that sets it
// replaces with what it sets, as WebIDL has [Replaceable].
const replaceable = (k, get) => Object.defineProperty(g, k, accessors({
	get [k]() { return get(); },
	set [k](v) { Object.defineProperty(g, k, { configurable: true, enumerable: true, writable: true, value: v }); },
}));
const theScreen = new Screen(made);
replaceable('screen', () => theScreen);
for (const [k, i] of [['screenX', 6], ['screenLeft', 6], ['screenY', 7], ['screenTop', 7], ['outerWidth', 8], ['outerHeight', 9]])
	replaceable(k, () => h.screen()[i]);

// ── the window ──────────────────────────────────────────────────────────

// The window's bars, each visible as a browser's are; external, for the
// search providers browsers no longer let pages add; and styleMedia, a
// StyleMedia, an interface without an interface object.
class BarProp {
	constructor(key) { if (key !== made) illegal('BarProp'); }
	get visible() { return true; }
}
class External {
	constructor(key) { if (key !== made) illegal('External'); }
	AddSearchProvider() {}
	IsSearchProviderInstalled() {}
}
const styleMedia = Object.create(Object.defineProperties({
	get type() { return 'screen'; },
	matchMedium() { return matchMedia(String(arguments[0])).matches; },
}, { [Symbol.toStringTag]: { configurable: true, value: 'StyleMedia' } }));

// The visual viewport: the layout viewport less its scroll bars, which
// the page is not zoomed into.
class VisualViewport extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('VisualViewport');
		super();
	}
	get offsetLeft() { return 0; }
	get offsetTop() { return 0; }
	get pageLeft() { return api.host.scroll(true)[0]; }
	get pageTop() { return api.host.scroll(true)[1]; }
	get width() { return document.documentElement?.clientWidth ?? h.viewport()[0]; }
	get height() { return document.documentElement?.clientHeight ?? h.viewport()[1]; }
	get scale() { return 1; }
}
handlers(VisualViewport.prototype, ['resize', 'scroll', 'scrollend']);
iface(BarProp, External, VisualViewport);
const visualViewport = new VisualViewport(made);

const bars = new BarProp(made), external = new External(made), clientInformation = g.navigator;
let status = '';
for (const k of ['locationbar', 'menubar', 'personalbar', 'scrollbars', 'statusbar', 'toolbar']) replaceable(k, () => bars);
replaceable('external', () => external);
replaceable('clientInformation', () => clientInformation);
replaceable('visualViewport', () => visualViewport);
replaceable('origin', () => h.origin() || here().origin);
replaceable('scheduler', () => api.scheduler);
// What Chrome 143 does not have: ShadowRealm and Temporal, and
// SharedArrayBuffer but where a page is cross-origin isolated.
for (const k of ['ShadowRealm', 'Temporal', 'SharedArrayBuffer']) delete g[k];

// document.domain is the host of the window's origin, '' for an opaque one,
// until a script sets it to that host or a suffix of it that is no public
// suffix, as Chrome lets it be set: each document of the window has it.
let domain = null;
const originHost = () => {
	const o = h.origin() || here().origin;
	return o === 'null' ? '' : new g.URL(o).hostname;
};
const nodeType = Object.getOwnPropertyDescriptor(g.Node.prototype, 'nodeType').get;
const isDocument = o => api.ref(o) !== 0 && nodeType.call(o) === 9;
Object.defineProperty(g.Document.prototype, 'domain', accessors({
	get domain() {
		if (!isDocument(this)) throw new TypeError('Illegal invocation');
		return domain ?? originHost();
	},
	set domain(v) {
		if (!isDocument(this)) throw new TypeError('Illegal invocation');
		const fail = m => new DOMException(`Failed to set the 'domain' property on 'Document': ${m}`, 'SecurityError');
		if (this !== document) throw fail('A browsing context is required to set a domain.');
		const raw = String(v);
		if (raw === '') throw fail("'' is an empty domain.");
		const c = H.canonicalDomain(raw);
		if (!c) throw fail(`'${raw}' could not be parsed properly.`);
		const [d, publicSuffix] = c, host = originHost();
		const ip = s => s.startsWith('[') || /^[\d.]+$/.test(s);
		if (d !== host && (ip(host) || !host.endsWith('.' + d))) throw fail(`'${d}' is not a suffix of '${domain ?? host}'.`);
		if (publicSuffix && !ip(d)) throw fail(`'${d}' is a top-level domain.`);
		domain = d;
	},
}));
defineAll(g, {
	get status() { return status; },
	set status(v) { status = String(v); },
	get styleMedia() { return styleMedia; },
	get originAgentCluster() { return secure; },
	get crossOriginIsolated() { return false; },
	get credentialless() { return false; },
	get closed() { return !h.related(h.window(), 2); },
});
replaceable('offscreenBuffering', () => true);
Object.defineProperty(g, 'offscreenBuffering', { enumerable: false });

// What a window does that a page shown in a browser's own window may not
// have it do: move or resize that window; it may print, by the host's own
// means, close a window a script opened, open one, a popup, where its host
// has tabs to open, open a page in its own place, find text and draw frames
// under their old names.
{
	const raf = g.requestAnimationFrame, caf = g.cancelAnimationFrame;
	const ops = {
		moveTo(x, y) { argsNeeded('Window', 'moveTo', 2, arguments.length); },
		moveBy(x, y) { argsNeeded('Window', 'moveBy', 2, arguments.length); },
		resizeTo(x, y) { argsNeeded('Window', 'resizeTo', 2, arguments.length); },
		resizeBy(x, y) { argsNeeded('Window', 'resizeBy', 2, arguments.length); },
		close() { h.closeWindow(h.window()); },
		stop() {},
		print() { h.print(); },
		captureEvents() {},
		releaseEvents() {},
		open() {
			const [u = '', target = '_blank', features = ''] = arguments;
			const name = String(target) || '_blank', t = name.toLowerCase();
			if (t === '_self' || t === '_top' || t === '_parent' || t === String(g.name).toLowerCase()) {
				if (String(u) !== '') navigate(String(u), false);
				return g;
			}
			// A URL that does not parse opens an error page, as in Chrome.
			let url = String(u);
			try {
				if (url !== '') url = new g.URL(url, h.base()).href;
			} catch {}
			// The features that matter here, booleans as HTML's "parse a
			// boolean feature" has them.
			const on = {};
			for (const f of String(features).toLowerCase().split(/[\s,;]+/)) {
				const [k, v] = f.split('=');
				if (k === 'noopener' || k === 'noreferrer')
					on[k] = v === undefined || v === '' || v === 'yes' || v === 'true' || (parseInt(v, 10) || 0) !== 0;
			}
			const id = h.openWindow(url, name, !!on.noopener, !!on.noreferrer);
			return id ? windowOf(id) : null;
		},
		find() {
			const [what = '', caseSensitive = false, backwards = false, wrapAround = false] = arguments;
			const s = String(what), sel = g.getSelection();
			if (s === '' || !document.body) return false;
			const fold = x => caseSensitive ? x : x.toLowerCase(), want = fold(s);
			const texts = [], walker = document.createTreeWalker(document.body, 4);
			for (let n = walker.nextNode(); n; n = walker.nextNode())
				if (!n.parentElement.closest('script,style,template,noscript,textarea') && n.parentElement.getClientRects().length) texts.push(n);
			const from = sel.rangeCount ? sel.getRangeAt(0) : null;
			const search = (n, lo, hi) => {
				const d = fold(n.data).slice(0, hi ?? n.data.length);
				const i = backwards ? d.lastIndexOf(want) : d.indexOf(want, lo);
				if (i < 0 || i < lo) return false;
				sel.setBaseAndExtent(n, i, n, i + s.length);
				return true;
			};
			const pass = whole => {
				for (const n of backwards ? texts.toReversed() : texts) {
					if (whole || !from) {
						if (search(n, 0)) return true;
						continue;
					}
					if (backwards) {
						if (n === from.startContainer) { if (search(n, 0, from.startOffset)) return true; }
						else if (from.comparePoint(n, n.data.length) < 0 && search(n, 0)) return true;
					} else if (n === from.endContainer) { if (search(n, from.endOffset)) return true; }
					else if (from.comparePoint(n, 0) > 0 && search(n, 0)) return true;
				}
				return false;
			};
			return pass(false) || (wrapAround && pass(true));
		},
		webkitRequestAnimationFrame(callback) { return raf(callback); },
		webkitCancelAnimationFrame(handle) { caf(handle); },
	};
	for (const [k, f] of Object.entries(ops)) Object.defineProperty(g, k, { configurable: true, enumerable: true, writable: true, value: native(f) });
}

// ── user agent client hints ─────────────────────────────────────────────

// The user agent's brands, its platform and, asked for, its other client
// hints, which secure contexts see as Chrome gives them, as the browser
// sends them in Sec-CH-UA headers.
const [uaPlatform, uaPlatformVersion, uaArch, uaBitness, uaFullVersion, ...uaBrands] = h.uaData();
const brandList = full => {
	const out = [];
	for (let i = full ? 6 : 0; i < (full ? 12 : 6); i += 2) out.push({ brand: uaBrands[i], version: uaBrands[i + 1] });
	return out;
};
const brands = Object.freeze(brandList(false));
const failed = m => new TypeError(`Failed to execute 'getHighEntropyValues' on 'NavigatorUAData': ${m}`);

class NavigatorUAData {
	constructor(key) { if (key !== made) illegal('NavigatorUAData'); }
	get brands() { return brands; }
	get mobile() { return false; }
	get platform() { return uaPlatform; }
	getHighEntropyValues(hints) {
		if (arguments.length === 0) return Promise.reject(failed('1 argument required, but only 0 present.'));
		if (hints == null || typeof hints[Symbol.iterator] !== 'function')
			return Promise.reject(failed('The provided value cannot be converted to a sequence.'));
		const asked = new Set(Array.from(hints, String));
		const all = {
			architecture: uaArch, bitness: uaBitness, brands: brandList(false), formFactors: ['Desktop'],
			fullVersionList: brandList(true), mobile: false, model: '', platform: uaPlatform,
			platformVersion: uaPlatformVersion, uaFullVersion, wow64: false,
		};
		const out = {};
		for (const k of Object.keys(all)) if (k === 'brands' || k === 'mobile' || k === 'platform' || asked.has(k)) out[k] = all[k];
		return Promise.resolve(out);
	}
	toJSON() { return { brands: brandList(false), mobile: false, platform: uaPlatform }; }
}
Object.defineProperty(NavigatorUAData.prototype, Symbol.toStringTag, { configurable: true, value: 'NavigatorUAData' });
if (secure) {
	define('NavigatorUAData', NavigatorUAData);
	const uaData = new NavigatorUAData(made);
	Object.defineProperty(Navigator.prototype, 'userAgentData', accessors({ get userAgentData() { return uaData; } }));
	Object.defineProperty(g, 'caches', accessors({ get caches() {
		if (sandboxed) throw new DOMException("Failed to read the 'caches' property from 'Window': Cache storage is disabled because the context is sandboxed and lacks the 'allow-same-origin' flag.", 'SecurityError');
		return load('cache').caches;
	} }));
	Object.defineProperty(Navigator.prototype, 'locks', accessors({ get locks() { return load('locks').locks; } }));
	if (h.workerScope() === null)
		Object.defineProperty(Navigator.prototype, 'serviceWorker', accessors({ get serviceWorker() { return load('serviceworker').container; } }));
	// cookieStore is a window's, and a service worker's, which there are
	// none of.
	if (h.workerScope() === null) Object.defineProperty(g, 'cookieStore', accessors({ get cookieStore() { return load('cookiestore').store; } }));
	else for (const k of ['CookieStore', 'CookieChangeEvent']) delete g[k];
	Object.defineProperty(Navigator.prototype, 'storage', accessors({ get storage() { return load('storage').manager; } }));
	// Access handles are dedicated workers' only; the pickers windows'.
	if (h.workerScope() === null) {
		delete g.FileSystemSyncAccessHandle;
		const pickers = {
			showOpenFilePicker(options = undefined) { return load('storage').pick('showOpenFilePicker', options); },
			showSaveFilePicker(options = undefined) { return load('storage').pick('showSaveFilePicker', options); },
			showDirectoryPicker(options = undefined) { return load('storage').pick('showDirectoryPicker', options); },
		};
		for (const k in pickers) Object.defineProperty(g, k, { configurable: true, enumerable: true, writable: true, value: native(pickers[k]) });
	}
} else {
	// The Cache API, Web Locks, StorageManager, the file system and the
	// Cookie Store API are secure contexts' only.
	for (const k of ['CacheStorage', 'Cache', 'LockManager', 'Lock', 'StorageManager', 'FileSystemHandle', 'FileSystemFileHandle',
		'FileSystemDirectoryHandle', 'FileSystemWritableFileStream', 'FileSystemSyncAccessHandle', 'CookieStore', 'CookieChangeEvent',
		'PaymentRequest', 'PaymentRequestUpdateEvent', 'PaymentMethodChangeEvent', 'PaymentAddress', 'PaymentResponse', 'PaymentManager'])
		delete g[k];
}
// trackElementMembers gives track elements their readyState and track,
// of the text tracks module.
function trackElementMembers(tracks) {
	const T = g.HTMLTrackElement;
	const own = el => {
		if (!(el instanceof T)) throw new TypeError('Illegal invocation');
		return el;
	};
	Object.defineProperties(T.prototype, {
		readyState: accessors({ get readyState() { return own(this) && modules.has('tracks') ? tracks().readyState(this) : 0; } }),
		track: accessors({ get track() { return tracks().track(own(this)); } }),
	});
	['NONE', 'LOADING', 'LOADED', 'ERROR'].forEach((k, i) => {
		Object.defineProperty(T, k, { enumerable: true, value: i });
		Object.defineProperty(T.prototype, k, { enumerable: true, configurable: true, value: i });
	});
	for (const k of 'kind src srclang label default readyState track NONE LOADING LOADED ERROR'.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(T.prototype, k);
		delete T.prototype[k];
		Object.defineProperty(T.prototype, k, k === k.toUpperCase() ? { ...d, configurable: false } : d);
	}
}
// mediaElementMembers gives media elements the members other
// specifications give them, srcObject, sinkId and, in secure contexts,
// mediaKeys, as there are no speakers, no key system and only the streams
// scripts make, and puts the members in the order Chrome has them.
function mediaElementMembers() {
	const M = g.HTMLMediaElement, objects = new WeakMap();
	const method = f => ({ configurable: true, enumerable: true, writable: true, value: f });
	const failed = op => `Failed to execute '${op}' on 'HTMLMediaElement': `;
	const media = () => load('playback').members;
	const tracks = () => (load('tracks'), shared.trackMembers);
	// own is el, if it is a media element, as the brand check of its
	// members.
	const own = el => {
		if (!(el instanceof M)) throw new TypeError('Illegal invocation');
		return el;
	};
	const getter = (k, f) => accessors({ get [k]() { return f(own(this)); } });
	const double = (k, v) => {
		v = +v;
		if (!Number.isFinite(v)) throw new TypeError(`Failed to set the '${k}' property on 'HTMLMediaElement': The provided double value is non-finite.`);
		return v;
	};
	Object.defineProperties(M.prototype, {
		error: getter('error', el => media().error(el)),
		currentSrc: getter('currentSrc', el => media().currentSrc(el)),
		networkState: getter('networkState', el => media().networkState(el)),
		buffered: getter('buffered', el => media().buffered(el)),
		readyState: getter('readyState', el => media().readyState(el)),
		seeking: getter('seeking', el => media().seeking(el)),
		currentTime: accessors({
			get currentTime() { return media().getCurrentTime(own(this)); },
			set currentTime(v) { media().setCurrentTime(own(this), double('currentTime', v)); },
		}),
		duration: getter('duration', el => media().duration(el)),
		paused: getter('paused', el => media().paused(el)),
		defaultPlaybackRate: accessors({
			get defaultPlaybackRate() { return media().getDefaultRate(own(this)); },
			set defaultPlaybackRate(v) { media().setDefaultRate(own(this), double('defaultPlaybackRate', v)); },
		}),
		playbackRate: accessors({
			get playbackRate() { return media().getRate(own(this)); },
			set playbackRate(v) { media().setRate(own(this), double('playbackRate', v)); },
		}),
		played: getter('played', el => media().played(el)),
		seekable: getter('seekable', el => media().seekable(el)),
		ended: getter('ended', el => media().ended(el)),
		volume: accessors({
			get volume() { return media().getVolume(own(this)); },
			set volume(v) { media().setVolume(own(this), double('volume', v)); },
		}),
		muted: accessors({
			get muted() { return media().getMuted(own(this)); },
			set muted(v) { media().setMuted(own(this), !!v); },
		}),
		load: method({ load() { media().load(own(this)); } }.load),
		play: method({ play() {
			try {
				own(this);
			} catch (e) {
				return Promise.reject(e);
			}
			return media().play(this);
		} }.play),
		pause: method({ pause() { media().pause(own(this)); } }.pause),
		canPlayType: method({ canPlayType(type) {
			needs("'canPlayType' on 'HTMLMediaElement'", 1, arguments.length, true);
			own(this);
			return h.canPlayType(`${type}`);
		} }.canPlayType),
	});
	Object.defineProperties(g.HTMLVideoElement.prototype, {
		videoWidth: accessors({ get videoWidth() { return media().videoWidth(own(this)); } }),
		videoHeight: accessors({ get videoHeight() { return media().videoHeight(own(this)); } }),
		webkitDecodedFrameCount: accessors({ get webkitDecodedFrameCount() { return media().quality(own(this)).totalVideoFrames; } }),
		webkitDroppedFrameCount: accessors({ get webkitDroppedFrameCount() { return media().quality(own(this)).droppedVideoFrames; } }),
		getVideoPlaybackQuality: method({ getVideoPlaybackQuality() { return media().quality(own(this)); } }.getVideoPlaybackQuality),
		requestVideoFrameCallback: method({ requestVideoFrameCallback(callback) {
			needs("'requestVideoFrameCallback' on 'HTMLVideoElement'", 1, arguments.length, true);
			if (typeof callback !== 'function')
				throw new TypeError("Failed to execute 'requestVideoFrameCallback' on 'HTMLVideoElement': The callback provided as parameter 1 is not a function.");
			return media().requestFrame(own(this), callback);
		} }.requestVideoFrameCallback),
		cancelVideoFrameCallback: method({ cancelVideoFrameCallback(handle) {
			needs("'cancelVideoFrameCallback' on 'HTMLVideoElement'", 1, arguments.length, true);
			media().cancelFrame(own(this), handle >>> 0);
		} }.cancelVideoFrameCallback),
	});
	Object.defineProperties(M.prototype, {
		preservesPitch: accessors({ get preservesPitch() { return media().getPitch(own(this)); }, set preservesPitch(v) { media().setPitch(own(this), !!v); } }),
		webkitAudioDecodedByteCount: accessors({ get webkitAudioDecodedByteCount() { return 0; } }),
		webkitVideoDecodedByteCount: accessors({ get webkitVideoDecodedByteCount() { return 0; } }),
		srcObject: accessors({
			get srcObject() { return objects.get(this) ?? null; },
			set srcObject(v) {
				if (v != null && !load('media').isStream(v))
					throw new TypeError("Failed to set the 'srcObject' property on 'HTMLMediaElement': The provided value is not of type '(MediaSourceHandle or MediaStream)'.");
				objects.set(this, v ?? null);
				load('playback').members.srcObjectChanged(this, v ?? null);
			},
		}),
		textTracks: accessors({ get textTracks() { return tracks().textTracks(own(this)); } }),
		addTextTrack: method({ addTextTrack(kind) { return tracks().addTextTrack(own(this), arguments); } }.addTextTrack),
		captureStream: method({ captureStream() { return media().captureStream(own(this)); } }.captureStream),
		sinkId: accessors({ get sinkId() { return ''; } }),
		setSinkId: method({ async setSinkId(sinkId) {
			needs("'setSinkId' on 'HTMLMediaElement'", 1, arguments.length, true);
			if (`${sinkId}` !== '') throw new DOMException('Requested device not found', 'NotFoundError');
		} }.setSinkId),
	});
	const order = names => {
		for (const k of names.split(' ')) {
			const d = Object.getOwnPropertyDescriptor(M.prototype, k);
			if (!d) continue;
			delete M.prototype[k];
			Object.defineProperty(M.prototype, k, d);
		}
	};
	trackElementMembers(tracks);
	order('error src currentSrc crossOrigin networkState preload buffered readyState seeking currentTime duration paused ' +
		'defaultPlaybackRate playbackRate played seekable ended autoplay loop preservesPitch controls controlsList volume muted ' +
		'defaultMuted textTracks webkitAudioDecodedByteCount webkitVideoDecodedByteCount onencrypted onwaitingforkey srcObject ' +
		'NETWORK_EMPTY NETWORK_IDLE NETWORK_LOADING NETWORK_NO_SOURCE HAVE_NOTHING HAVE_METADATA HAVE_CURRENT_DATA ' +
		'HAVE_FUTURE_DATA HAVE_ENOUGH_DATA addTextTrack canPlayType captureStream load pause play sinkId remote ' +
		'disableRemotePlayback setSinkId');
	if (!secure) return;
	shape('HTMLMediaElement', M);
	Object.defineProperties(M.prototype, {
		mediaKeys: accessors({ get mediaKeys() { return null; } }),
		setMediaKeys: method({ async setMediaKeys(mediaKeys) {
			needs("'setMediaKeys' on 'HTMLMediaElement'", 1, arguments.length, true);
			if (mediaKeys != null) throw new TypeError(failed('setMediaKeys') + "parameter 1 is not of type 'MediaKeys'.");
		} }.setMediaKeys),
	});
}
Object.defineProperty(Navigator.prototype, 'mediaCapabilities', accessors({ get mediaCapabilities() { return load('media').capabilities; } }));
if (h.workerScope() === null) {
	const method = f => ({ configurable: true, enumerable: true, writable: true, value: f });
	Object.defineProperties(Navigator.prototype, {
		webkitTemporaryStorage: accessors({ get webkitTemporaryStorage() { return load('storage').deprecatedQuota; } }),
		webkitPersistentStorage: accessors({ get webkitPersistentStorage() { return load('storage').deprecatedQuota; } }),
		mediaSession: accessors({ get mediaSession() { return load('media').session; } }),
		getUserMedia: method({ getUserMedia(constraints, successCallback, errorCallback) { return load('media').getUserMedia.apply(this, arguments); } }.getUserMedia),
		webkitGetUserMedia: method({ webkitGetUserMedia(constraints, successCallback, errorCallback) { return load('media').webkitGetUserMedia.apply(this, arguments); } }.webkitGetUserMedia),
	});
	if (secure) Object.defineProperties(Navigator.prototype, {
		mediaDevices: accessors({ get mediaDevices() { return load('media').devices; } }),
		requestMediaKeySystemAccess: method({ requestMediaKeySystemAccess(keySystem, supportedConfigurations) {
			return load('media').requestMediaKeySystemAccess.apply(this, arguments);
		} }.requestMediaKeySystemAccess),
	});
	else for (const k of ['MediaDevices', 'MediaDeviceInfo', 'InputDeviceInfo', 'MediaKeySystemAccess', 'MediaKeys', 'MediaKeySession',
		'MediaKeyStatusMap', 'MediaKeyMessageEvent', 'MediaEncryptedEvent'])
		delete g[k];
}
// Navigator's and Crypto's members are in the order Chrome has them,
// those of secure contexts after their constructors.
const chromeOrder = (name, C, names) => {
	shape(name, C);
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(C.prototype, k);
		if (!d) continue;
		delete C.prototype[k];
		Object.defineProperty(C.prototype, k, d);
	}
};
chromeOrder('Navigator', Navigator, 'vendorSub productSub vendor maxTouchPoints scheduling userActivation doNotTrack plugins ' +
	'mimeTypes pdfViewerEnabled webkitTemporaryStorage webkitPersistentStorage hardwareConcurrency cookieEnabled appCodeName appName ' +
	'appVersion platform product userAgent language languages onLine webdriver connection javaEnabled sendBeacon vibrate constructor ' +
	'clipboard mediaDevices storage ' +
	'deviceMemory userAgentData locks mediaCapabilities mediaSession permissions gpu getUserMedia requestMediaKeySystemAccess ' +
	'webkitGetUserMedia');
chromeOrder('Crypto', Crypto, 'getRandomValues constructor subtle randomUUID');

// ── media queries ───────────────────────────────────────────────────────

const watched = S.watched ??= new Set();

// mediaChanged tells MediaQueryList l's listeners if its query's result
// changed.
let mediaChanged;
class MediaQueryList extends EventTarget {
	#media; #last; #onchange;
	constructor(t, q) {
		if (t !== made) illegal('MediaQueryList');
		super();
		this.#media = q;
		this.#last = h.media(q);
		this.#onchange = null;
		api.onListen.set(this, type => { if (type === 'change') watched.add(this); });
	}
	get media() { return this.#media; }
	get matches() { return h.media(this.#media); }
	get onchange() { return this.#onchange; }
	set onchange(f) {
		if (this.#onchange) this.removeEventListener('change', this.#onchange);
		this.#onchange = typeof f === 'function' ? f : null;
		if (this.#onchange) this.addEventListener('change', this.#onchange);
	}
	addListener(cb) { this.addEventListener('change', cb); }
	removeListener(cb) { this.removeEventListener('change', cb); }
	static {
		mediaChanged = l => {
			const m = h.media(l.#media);
			if (m === l.#last) return;
			l.#last = m;
			api.fireNative(l, new MediaQueryListEvent('change', { media: l.#media, matches: m }));
		};
	}
}
define('MediaQueryList', MediaQueryList);
function matchMedia(q) {
	if (arguments.length === 0) throw new TypeError("Failed to execute 'matchMedia' on 'Window': 1 argument required, but only 0 present.");
	return new MediaQueryList(made, mediaQueries(String(q)).join(', '));
}
define('matchMedia', { matchMedia(q) { return matchMedia(q); } }.matchMedia);

// ── performance ─────────────────────────────────────────────────────────

// The page's clock and its performance timeline: the marks and measures
// scripts make, the document's navigation, the resources it fetched, its
// first paints and its visibility, which observers of their type are told
// of, and the interfaces of the entries of every type Chrome supports.
let setDuration;
class PerformanceEntry {
	#name; #type; #start; #duration;
	constructor(name, type, start, duration) {
		if (below(PerformanceEntry, new.target) === 'PerformanceEntry') illegal('PerformanceEntry');
		this.#name = name;
		this.#type = type;
		this.#start = start;
		this.#duration = duration;
	}
	get name() { return this.#name; }
	get entryType() { return this.#type; }
	get startTime() { return this.#start; }
	get duration() { return this.#duration; }
	static { setDuration = (e, d) => { e.#duration = d; }; }
	toJSON() { return { name: this.name, entryType: this.entryType, startTime: this.startTime, duration: this.duration }; }
}
class PerformanceMark extends PerformanceEntry {
	constructor(name, opts) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'PerformanceMark': 1 argument required, but only 0 present.");
		name = String(name);
		notMarkName(name, "Failed to construct 'PerformanceMark'");
		const start = opts?.startTime === undefined ? api.host.now() : +opts.startTime;
		if (!(start >= 0)) throw new TypeError("Failed to construct 'PerformanceMark': 'startTime' cannot be negative.");
		super(name, 'mark', start, 0);
		this.#detail = opts?.detail === undefined ? null : g.structuredClone(opts.detail);
	}
	#detail;
	get detail() { return this.#detail; }
}
class PerformanceMeasure extends PerformanceEntry {
	#detail;
	constructor(t, name, start, duration, detail) {
		if (t !== made) illegal('PerformanceMeasure');
		super(name, 'measure', start, duration);
		this.#detail = detail;
	}
	get detail() { return this.#detail; }
}
// The legacy timing's attributes, in the order Chrome's toJSON gives them,
// which measure takes as marks and a mark may not be named.
const legacyNames = ['connectStart', 'secureConnectionStart', 'unloadEventEnd', 'domainLookupStart', 'domainLookupEnd', 'responseStart',
	'connectEnd', 'responseEnd', 'requestStart', 'domLoading', 'redirectStart', 'loadEventEnd', 'domComplete', 'navigationStart',
	'loadEventStart', 'domContentLoadedEventEnd', 'unloadEventStart', 'redirectEnd', 'domInteractive', 'fetchStart',
	'domContentLoadedEventStart'];
const markedPhases = ['domInteractive', 'domContentLoadedEventStart', 'domContentLoadedEventEnd', 'domComplete', 'loadEventStart', 'loadEventEnd'];
// legacyTime is the legacy timing's attribute k, in ms since the epoch:
// 0 for unloading and for a redirect, a secure connection or a phase the
// runtime marks not had; the time origin for the phases of the
// document's fetch not timed.
const legacyTime = k => {
	if (k.startsWith('unload')) return 0;
	if (k === 'navigationStart') return Math.round(timeOrigin);
	if (k === 'domLoading') k = 'responseStart';
	const v = navPhases[k];
	if (markedPhases.includes(k)) return Object.hasOwn(navPhases, k) ? Math.round(timeOrigin + v) : 0;
	if (k.startsWith('redirect') || k === 'secureConnectionStart') return v ? Math.round(timeOrigin + v) : 0;
	return Math.round(timeOrigin + (v ?? 0));
};
const notMarkName = (name, what) => {
	if (legacyNames.includes(name)) throw new DOMException(`${what}: '${name}' is part of the PerformanceTiming interface, and cannot be used as a mark name.`, 'SyntaxError');
};
// The navigation entry's phases, those of its fetch and those the runtime
// marks, and the rest of its record, as a resource entry's.
const perfPhases = ['unloadEventStart', 'unloadEventEnd', 'redirectStart', 'redirectEnd', 'workerStart', 'fetchStart',
	'domainLookupStart', 'domainLookupEnd', 'connectStart', 'connectEnd', 'secureConnectionStart', 'requestStart',
	'responseStart', 'responseEnd', 'domInteractive', 'domContentLoadedEventStart', 'domContentLoadedEventEnd',
	'domComplete', 'loadEventStart', 'loadEventEnd'];
const navPhases = { initiatorType: 'navigation' };
// timingRecords holds each timing entry's record, its attributes by
// name.
const timingRecords = new WeakMap();
const rec = (e, k, or = 0) => timingRecords.get(e)?.[k] ?? or;
class PerformanceResourceTiming extends PerformanceEntry {
	constructor(t, name, type, start, duration, r) {
		if (t !== made) illegal(below(PerformanceResourceTiming, new.target));
		super(name, type, start, duration);
		timingRecords.set(this, r);
	}
	get initiatorType() { return rec(this, 'initiatorType', 'other'); }
	get nextHopProtocol() { return rec(this, 'nextHopProtocol', ''); }
	get deliveryType() { return ''; }
	get workerStart() { return rec(this, 'workerStart'); }
	get redirectStart() { return rec(this, 'redirectStart'); }
	get redirectEnd() { return rec(this, 'redirectEnd'); }
	get fetchStart() { return rec(this, 'fetchStart'); }
	get domainLookupStart() { return rec(this, 'domainLookupStart'); }
	get domainLookupEnd() { return rec(this, 'domainLookupEnd'); }
	get connectStart() { return rec(this, 'connectStart'); }
	get connectEnd() { return rec(this, 'connectEnd'); }
	get secureConnectionStart() { return rec(this, 'secureConnectionStart'); }
	get requestStart() { return rec(this, 'requestStart'); }
	get responseStart() { return rec(this, 'responseStart'); }
	get responseEnd() { return rec(this, 'responseEnd'); }
	get transferSize() { return rec(this, 'transferSize'); }
	get encodedBodySize() { return rec(this, 'encodedBodySize'); }
	get decodedBodySize() { return rec(this, 'decodedBodySize'); }
	get serverTiming() { return Object.freeze([]); }
	get responseStatus() { return rec(this, 'responseStatus'); }
	get finalResponseHeadersStart() { return rec(this, 'finalResponseHeadersStart'); }
	get firstInterimResponseStart() { return rec(this, 'firstInterimResponseStart'); }
	toJSON() { return perfJSON(this, resourceKeys, super.toJSON()); }
	get workerRouterEvaluationStart() { return 0; }
	get workerCacheLookupStart() { return 0; }
	get workerMatchedSourceType() { return ''; }
	get workerFinalSourceType() { return ''; }
	get renderBlockingStatus() { return rec(this, 'renderBlockingStatus', 'non-blocking'); }
	get contentEncoding() { return rec(this, 'contentEncoding', ''); }
}
// navKind is how the document was navigated to, as navigation timing
// names it.
const navKind = { reload: 'reload', traverse: 'back_forward' }[session.how] ?? 'navigate';
class PerformanceNavigationTiming extends PerformanceResourceTiming {
	get unloadEventStart() { return rec(this, 'unloadEventStart'); }
	get unloadEventEnd() { return rec(this, 'unloadEventEnd'); }
	get domInteractive() { return rec(this, 'domInteractive'); }
	get domContentLoadedEventStart() { return rec(this, 'domContentLoadedEventStart'); }
	get domContentLoadedEventEnd() { return rec(this, 'domContentLoadedEventEnd'); }
	get domComplete() { return rec(this, 'domComplete'); }
	get loadEventStart() { return rec(this, 'loadEventStart'); }
	get loadEventEnd() { return rec(this, 'loadEventEnd'); }
	get type() { return navKind; }
	get redirectCount() { return 0; }
	get criticalCHRestart() { return 0; }
	get activationStart() { return 0; }
	toJSON() { return perfJSON(this, navigationKeys, super.toJSON()); }
	get notRestoredReasons() { return null; }
}
// perfJSON adds to o entry e's attributes of keys, in the order Chrome's
// toJSON gives them.
const resourceKeys = ['initiatorType', 'deliveryType', 'nextHopProtocol', 'renderBlockingStatus', 'contentEncoding', 'workerStart',
	'workerRouterEvaluationStart', 'workerCacheLookupStart', 'workerMatchedSourceType', 'workerFinalSourceType', 'redirectStart',
	'redirectEnd', 'fetchStart', 'domainLookupStart', 'domainLookupEnd', 'connectStart', 'secureConnectionStart', 'connectEnd',
	'requestStart', 'responseStart', 'firstInterimResponseStart', 'finalResponseHeadersStart', 'responseEnd', 'transferSize',
	'encodedBodySize', 'decodedBodySize', 'responseStatus', 'serverTiming'];
const navigationKeys = ['unloadEventStart', 'unloadEventEnd', 'domInteractive', 'domContentLoadedEventStart', 'domContentLoadedEventEnd',
	'domComplete', 'loadEventStart', 'loadEventEnd', 'type', 'redirectCount', 'activationStart', 'criticalCHRestart', 'notRestoredReasons'];
function perfJSON(e, keys, o) {
	for (const k of keys) o[k] = k === 'serverTiming' ? [] : e[k];
	return o;
}

// timingClass is a timing entry interface, named name, of base, whose
// attributes, keys, its entries' records give, and whose toJSON adds
// those of json to the entry's.
function timingClass(name, keys, json = keys, base = PerformanceEntry) {
	const C = { [name]: class extends base {
		constructor(t, r, ...entry) {
			if (t !== made) illegal(name);
			super(...entry);
			timingRecords.set(this, r);
		}
	} }[name];
	for (const k of keys) Object.defineProperty(C.prototype, k, accessors({ get [k]() { return timingRecords.get(this)?.[k]; } }));
	if (json) {
		const toJSON = base === null ? { toJSON() { return {}; } }.toJSON : base.prototype.toJSON;
		Object.defineProperty(C.prototype, 'toJSON', { configurable: true, writable: true, value: { toJSON() {
			const o = toJSON.call(this);
			for (const k of json) {
				const v = this[k];
				o[k] = Array.isArray(v) ? [...v] : v;
			}
			return o;
		} }.toJSON });
	}
	return C;
}
// plainClass is timingClass for an interface that is not an entry.
function plainClass(name, keys, json = keys) {
	const C = { [name]: class {
		constructor(t, r) {
			if (t !== made) illegal(name);
			timingRecords.set(this, r);
		}
	} }[name];
	for (const k of keys) Object.defineProperty(C.prototype, k, accessors({ get [k]() { return timingRecords.get(this)?.[k]; } }));
	Object.defineProperty(C.prototype, 'toJSON', { configurable: true, writable: true, value: { toJSON() {
		const o = {};
		for (const k of json) o[k] = this[k];
		return o;
	} }.toJSON });
	return C;
}
const PerformancePaintTiming = timingClass('PerformancePaintTiming', [], null);
const VisibilityStateEntry = timingClass('VisibilityStateEntry', [], null);
const PerformanceEventTiming = timingClass('PerformanceEventTiming', ['processingStart', 'processingEnd', 'cancelable', 'target', 'interactionId'],
	['interactionId', 'processingStart', 'processingEnd', 'cancelable']);
const PerformanceLongTaskTiming = timingClass('PerformanceLongTaskTiming', ['attribution']);
const TaskAttributionTiming = timingClass('TaskAttributionTiming', ['containerType', 'containerSrc', 'containerId', 'containerName']);
const PerformanceLongAnimationFrameTiming = timingClass('PerformanceLongAnimationFrameTiming',
	['renderStart', 'styleAndLayoutStart', 'firstUIEventTimestamp', 'blockingDuration', 'scripts']);
const PerformanceScriptTiming = timingClass('PerformanceScriptTiming', ['invokerType', 'invoker', 'windowAttribution', 'executionStart',
	'forcedStyleAndLayoutDuration', 'pauseDuration', 'window', 'sourceURL', 'sourceFunctionName', 'sourceCharPosition'],
	['invoker', 'invokerType', 'windowAttribution', 'executionStart', 'forcedStyleAndLayoutDuration', 'pauseDuration', 'sourceURL',
	'sourceFunctionName', 'sourceCharPosition']);
const LargestContentfulPaint = timingClass('LargestContentfulPaint', ['renderTime', 'loadTime', 'size', 'id', 'url', 'element'],
	['size', 'renderTime', 'loadTime', 'id', 'url']);
const LayoutShift = timingClass('LayoutShift', ['value', 'hadRecentInput', 'lastInputTime', 'sources']);
const LayoutShiftAttribution = plainClass('LayoutShiftAttribution', ['node', 'previousRect', 'currentRect'], ['previousRect', 'currentRect']);
const PerformanceElementTiming = timingClass('PerformanceElementTiming', ['renderTime', 'loadTime', 'intersectionRect', 'identifier',
	'naturalWidth', 'naturalHeight', 'id', 'element', 'url'], ['renderTime', 'loadTime', 'intersectionRect', 'identifier', 'naturalWidth',
	'naturalHeight', 'id', 'url']);
const PerformanceServerTiming = plainClass('PerformanceServerTiming', ['name', 'duration', 'description']);

const timing = phase => {
	navPhases[phase] = api.host.now();
	if (phase === 'loadEventEnd') {
		setDuration(perfNavigation, navPhases[phase]);
		// The entry is complete, and its observers told of it again.
		perfObserve(perfNavigation);
	}
};

const timeOrigin = Date.now() - api.host.now();
const inWindow = h.workerScope() === null;
const perfNavigation = new PerformanceNavigationTiming(made, String(location.href), 'navigation', 0, 0, navPhases);

// The performance entry buffers: the most each type keeps, Infinity for
// marks and measures, and whether getEntries gives them, besides the
// navigation's and the resources'.
const perfTypes = {
	element: [150, false], event: [150, false], 'first-input': [1, true], 'largest-contentful-paint': [150, false],
	'layout-shift': [150, false], 'long-animation-frame': [200, true], longtask: [200, false], mark: [Infinity, true],
	measure: [Infinity, true], navigation: [1, true], paint: [2, true], resource: [250, true], 'visibility-state': [50, true],
};
const supportedTypes = Object.keys(perfTypes);
const perfBuffers = {};
for (const t of supportedTypes) perfBuffers[t] = [];
// The resource timing buffer, its size limit, the entries waiting for
// room, and whether its full event is on its way.
const resourceBuffer = perfBuffers.resource;
let resourceLimit = 250, resourcesFull = false;
const resourcesWaiting = [];
const perfObservers = S.perfObservers ??= new Set();
const observers = S.observers ??= new WeakMap(); // PerformanceObserver → its callback, mode, types and queue

// perfObserve queues entry e for the observers of its type.
function perfObserve(e) {
	for (const o of perfObservers) {
		const opts = observers.get(o).types.get(e.entryType);
		if (opts && !(e.entryType === 'event' && e.duration < opts.threshold)) perfNotify(o, e);
	}
}
// perfRecord queues entry e for its observers and adds it to its buffer
// if there is room.
function perfRecord(e) {
	perfObserve(e);
	const buf = perfBuffers[e.entryType];
	if (buf.length < perfTypes[e.entryType][0]) buf.push(e);
}
// perfResource queues resource entry e for its observers and adds it to
// the resource timing buffer, or once it is full, to those waiting for
// room, firing its full event.
function perfResource(e) {
	perfObserve(e);
	if (resourceBuffer.length < resourceLimit && !resourcesFull) {
		resourceBuffer.push(e);
		return;
	}
	resourcesWaiting.push(e);
	if (resourcesFull) return;
	resourcesFull = true;
	task(() => {
		while (resourcesWaiting.length) {
			const before = resourcesWaiting.length;
			if (resourceBuffer.length >= resourceLimit) api.fireNative(g.performance, new Event('resourcetimingbufferfull'));
			while (resourcesWaiting.length && resourceBuffer.length < resourceLimit) resourceBuffer.push(resourcesWaiting.shift());
			if (before <= resourcesWaiting.length) {
				resourcesWaiting.length = 0;
				break;
			}
		}
		resourcesFull = false;
	});
}

// resourced adds the entry of a resource, kind 'resource', name, which
// type fetched, blocking rendering if blocking, as a, its times then its
// protocol, coding, status and sizes, had it; of kind 'navigation', it
// gives the navigation entry a's timing.
function resourced(kind, name, type, blocking, a) {
	const r = {
		initiatorType: type, renderBlockingStatus: blocking ? 'blocking' : 'non-blocking', redirectStart: a[1], redirectEnd: a[2],
		fetchStart: a[3], domainLookupStart: a[4], domainLookupEnd: a[5], connectStart: a[6], secureConnectionStart: a[7],
		connectEnd: a[8], requestStart: a[9], firstInterimResponseStart: a[10], responseStart: a[11],
		finalResponseHeadersStart: a[11], responseEnd: a[12], nextHopProtocol: a[13], contentEncoding: a[14], responseStatus: a[15],
		transferSize: a[16], encodedBodySize: a[17], decodedBodySize: a[18],
	};
	if (kind === 'navigation') {
		Object.assign(navPhases, r);
		return;
	}
	perfResource(new PerformanceResourceTiming(made, name, 'resource', a[0], a[12] - a[0], r));
}
// painted adds the entry of the paint named name, now.
function painted(name, at) { perfRecord(new PerformancePaintTiming(made, null, name, 'paint', at, 0)); }
// contentful reports a largest contentful paint, painted at at: element
// el, in a shadow tree if shadow, size px² of it showing, and the URL of
// its image, loaded at load, or '' for text.
function contentful(el, size, url, load, at, shadow) {
	const id = H.getAttr(el, 'id') ?? '';
	const r = { renderTime: at, loadTime: load, size, id, url, get element() { return !shadow && H.connected(el) ? api.wrap(el) : null; } };
	perfRecord(new LargestContentfulPaint(made, r, '', 'largest-contentful-paint', at, 0));
}
// elementPainted reports the first paint, at at, of the text or the image
// of element el, which has an elementtiming attribute, in a shadow tree
// if shadow: rect [x, y, width, height] what of it the viewport shows,
// and for an image, w×h, from url, loaded at load.
function elementPainted(el, image, rect, w, h, url, load, at, shadow) {
	const r = {
		renderTime: at, loadTime: image ? load : 0, intersectionRect: new DOMRectReadOnly(...rect), identifier: H.getAttr(el, 'elementtiming') ?? '',
		naturalWidth: w, naturalHeight: h, id: H.getAttr(el, 'id') ?? '', url, get element() { return !shadow && H.connected(el) ? api.wrap(el) : null; },
	};
	perfRecord(new PerformanceElementTiming(made, r, image ? 'image-paint' : 'text-paint', 'element', at, 0));
}
// shifted reports a layout shift of value, in the frame rendered at at,
// within 500 ms of input if recent, the last at input, 0 for none, of
// sources, each [node, in a shadow tree, x, y, width and height before,
// then after].
function shifted(value, recent, input, at, sources) {
	const list = Object.freeze(sources.map(([n, shadow, ...b]) => new LayoutShiftAttribution(made, {
		get node() { return !shadow && H.connected(n) ? api.wrap(n) : null; },
		previousRect: new DOMRectReadOnly(b[0], b[1], b[2], b[3]), currentRect: new DOMRectReadOnly(b[4], b[5], b[6], b[7]),
	})));
	perfRecord(new LayoutShift(made, { value, hadRecentInput: recent, lastInputTime: input, sources: list }, '', 'layout-shift', at, 0));
}

// The event timing of the trusted events the page dispatches: the entries
// of those since it was last painted; the pointerdown waiting for the
// pointerup that gives it its interaction, and whether it was painted;
// the interactions of the last pointerup and keydown, and of each key
// held; and the entry first-input is of, once it is known, until it is
// reported.
const eventsWaiting = [];
let eventDown = null, eventDownPainted = false, eventUpId = 0, eventKeyId = 0;
const eventKeys = new Map();
let firstDown = null, firstFrom = null, firstDone = false;
// Interactions are numbered as Chrome numbers them, from a random start,
// 7 apart.
let interactions = 100 + Math.floor(Math.random() * 9901) - 7;
const interaction = () => interactions += 7;
// eventTimed notes the dispatch of a trusted event of type at target,
// cancelable or not, stamped stamp, whose listeners ran from start to end,
// of the key code or click detail.
function eventTimed(type, target, cancelable, stamp, start, end, code, detail) {
	const counts = api.eventCounts;
	if (counts.has(type)) counts.set(type, counts.get(type) + 1);
	const r = { processingStart: start, processingEnd: end, cancelable, target: api.wrap(target), interactionId: 0 };
	const e = new PerformanceEventTiming(made, r, type, 'event', stamp || start, 0);
	const report = d => {
		if (eventDownPainted) eventReport(d);
		eventDown = null;
	};
	if (!firstDone && !firstFrom) {
		if (type === 'pointerdown') firstDown = e;
		else if (type === 'pointerup' && firstDown) firstFrom = firstDown;
		else if (type === 'pointercancel') firstDown = null;
		else if ((type === 'mousedown' || type === 'click' || type === 'keydown') && !firstDown) firstFrom = e;
	}
	switch (type) {
	case 'pointerdown':
		if (eventDown) report(eventDown);
		eventDown = e, eventDownPainted = false;
		break;
	case 'pointerup':
		r.interactionId = eventUpId = interaction();
		if (eventDown) {
			timingRecords.get(eventDown).interactionId = eventUpId;
			report(eventDown);
		}
		break;
	case 'pointercancel':
		if (eventDown) report(eventDown);
		break;
	case 'click':
		// A click from the keyboard is of its key's interaction.
		r.interactionId = detail === 0 ? eventKeyId : eventUpId;
		break;
	case 'keydown':
		r.interactionId = eventKeyId = interaction();
		eventKeys.set(code, eventKeyId);
		break;
	case 'keypress':
		r.interactionId = eventKeyId;
		break;
	case 'keyup':
		r.interactionId = eventKeys.get(code) ?? 0;
		eventKeys.delete(code);
		break;
	}
	eventsWaiting.push(e);
}
// eventsPainted reports the entries of the events dispatched since the
// page was last painted, now, which ends their durations, but a
// pointerdown's until its pointerup.
function eventsPainted() {
	const now = api.host.now();
	for (const e of eventsWaiting.splice(0)) {
		setDuration(e, Math.round((Math.max(now, e.processingEnd) - e.startTime) / 8) * 8);
		if (e === eventDown) eventDownPainted = true;
		else eventReport(e);
	}
}
// eventReport queues event entry e for the observers its duration is long
// enough for, buffers it if it is long, and, if it is the first input's,
// adds that.
function eventReport(e) {
	if (e === firstFrom) {
		firstFrom = null;
		firstDone = true;
		perfRecord(new PerformanceEventTiming(made, { ...timingRecords.get(e) }, e.name, 'first-input', e.startTime, e.duration));
	}
	perfObserve(e);
	const buf = perfBuffers.event;
	if (e.duration >= 104 && buf.length < perfTypes.event[0]) buf.push(e);
}
// The long tasks and long animation frames: the tasks the Go side times,
// js/timing.go, and the scripts of the frame open, listed as each ran 5ms
// or more, which its entry takes if it is long.
let frameScripts = [];
function scriptTimed(type, invoker, fn, start, end, url = '', at = -1) {
	let name = '';
	const s = Array.isArray(fn) ? fn : fn ? H.funcSource(fn) : null;
	if (s) [url, name, at] = s;
	frameScripts.push(new PerformanceScriptTiming(made, {
		invokerType: type, invoker, windowAttribution: 'self', executionStart: start, forcedStyleAndLayoutDuration: 0, pauseDuration: 0,
		window: g, sourceURL: url, sourceFunctionName: name, sourceCharPosition: at,
	}, 'script', 'script', start, end - start));
}
api.onScriptTimed(scriptTimed);
const longTask = (start, duration) => {
	const attribution = new TaskAttributionTiming(made, { containerType: 'window', containerSrc: '', containerId: '', containerName: '' },
		'unknown', 'taskattribution', 0, 0);
	perfRecord(new PerformanceLongTaskTiming(made, { attribution: Object.freeze([attribution]) }, 'self', 'longtask', start, duration));
};
function longFrame(long, start, duration, renderStart, styleAndLayoutStart, firstUIEventTimestamp, blockingDuration) {
	const scripts = Object.freeze(frameScripts.filter(s => s.startTime >= start));
	frameScripts = [];
	if (long) perfRecord(new PerformanceLongAnimationFrameTiming(made, { renderStart, styleAndLayoutStart, firstUIEventTimestamp, blockingDuration, scripts },
		'long-animation-frame', 'long-animation-frame', start, duration));
}

// visibilityEntry adds the entry of the document's visibility state
// changing to hidden or not, at start.
const visibilityEntry = (hidden, start) =>
	perfRecord(new VisibilityStateEntry(made, null, hidden ? 'hidden' : 'visible', 'visibility-state', start, 0));
if (inWindow) visibilityEntry(false, 0);

// notify queues entry e for observer o, whose callback a task calls with
// the entries queued by then.
function perfNotify(o, e) {
	const s = observers.get(o);
	s.queue.push(e);
	if (s.pending) return;
	s.pending = true;
	task(() => {
		s.pending = false;
		if (!s.queue.length) return;
		const list = new PerformanceObserverEntryList(made, s.queue.splice(0));
		try {
			s.cb.call(o, list, o);
		} catch (err) {
			api.reportError(err);
		}
	});
}
const perfByTime = es => es.slice().sort((a, b) => a.startTime - b.startTime);
// perfEntries is the performance timeline, or the entries of type t in
// it, by their start time.
const perfEntries = (t = undefined) => {
	const es = [];
	if (inWindow && (t === undefined || t === 'navigation')) es.push(perfNavigation);
	for (const k of supportedTypes)
		if (k !== 'navigation' && perfTypes[k][1] && (t === undefined || t === k)) es.push(...perfBuffers[k]);
	return perfByTime(es);
};

class PerformanceObserverEntryList {
	#es;
	constructor(t, es) {
		if (t !== made) illegal('PerformanceObserverEntryList');
		this.#es = perfByTime(es);
	}
	getEntries() { return this.#es.slice(); }
	getEntriesByName(n, t = undefined) { return this.#es.filter(e => e.name === String(n) && (t === undefined || e.entryType === String(t))); }
	getEntriesByType(t) { return this.#es.filter(e => e.entryType === String(t)); }
}
class PerformanceObserver {
	constructor(cb) {
		needs('PerformanceObserver', 1, arguments.length);
		if (typeof cb !== 'function') throw new TypeError("Failed to construct 'PerformanceObserver': The callback provided as parameter 1 is not a function.");
		observers.set(this, { cb, mode: '', types: new Map(), queue: [], pending: false });
	}
	static get supportedEntryTypes() { return Object.freeze(supportedTypes.slice()); }
	disconnect() {
		perfObservers.delete(this);
		const s = observers.get(this);
		s.types.clear();
		s.queue.length = 0;
	}
	observe(opts = {}) {
		const fail = m => { throw new TypeError(`Failed to execute 'observe' on 'PerformanceObserver': ${m}`); };
		const s = observers.get(this);
		const list = opts.entryTypes !== undefined, one = opts.type !== undefined;
		if (!list && !one) fail('An observe() call must include either entryTypes or type arguments.');
		if (list && one) fail('An observe() call must not include both entryTypes and type arguments.');
		if (s.mode === '') s.mode = list ? 'list' : 'one';
		if (s.mode !== (list ? 'list' : 'one')) {
			const [who, was, now] = list ? ['PerformanceObserver', 'type', 'entryTypes'] : ['observer', 'entryTypes', 'type'];
			throw new DOMException(`Failed to execute 'observe' on 'PerformanceObserver': This ${who} has performed observe({${was}:...}, therefore it cannot perform observe({${now}:...})`, 'InvalidModificationError');
		}
		const threshold = Math.max(16, opts.durationThreshold === undefined ? 104 : +opts.durationThreshold || 0);
		if (list) {
			const types = Array.from(opts.entryTypes ?? [], String).filter(t => supportedTypes.includes(t));
			if (!types.length) return;
			s.types = new Map(types.map(t => [t, { threshold: 104 }]));
			perfObservers.add(this);
			return;
		}
		const t = String(opts.type);
		if (!supportedTypes.includes(t)) return;
		s.types.set(t, { threshold });
		perfObservers.add(this);
		if (opts.buffered) {
			const es = perfTypes[t][1] ? perfEntries(t) : perfBuffers[t];
			for (const e of es) if (!(t === 'event' && e.duration < threshold)) perfNotify(this, e);
		}
	}
	takeRecords() { return observers.get(this).queue.splice(0); }
}

// markTime is the time mark or number t names, as measure takes it.
function perfMarkTime(t, what) {
	if (typeof t === 'number') {
		if (t < 0) throw new TypeError(`Failed to execute 'measure' on 'Performance': '${what}' cannot be negative.`);
		return t;
	}
	const name = String(t);
	if (legacyNames.includes(name)) {
		const v = legacyTime(name);
		if (v === 0) throw new DOMException(`Failed to execute 'measure' on 'Performance': '${name}' is empty: either the event hasn't happened yet, or it would provide cross-origin timing information.`, 'InvalidAccessError');
		return v - legacyTime('navigationStart');
	}
	const marks = perfBuffers.mark;
	for (let i = marks.length - 1; i >= 0; i--) if (marks[i].name === name) return marks[i].startTime;
	throw new DOMException(`Failed to execute 'measure' on 'Performance': The mark '${name}' does not exist.`, 'SyntaxError');
}

// perfClear clears the marks or measures named name, or all of them.
function perfClear(type, name) {
	const buf = perfBuffers[type];
	for (let i = buf.length - 1; i >= 0; i--)
		if (name === undefined || buf[i].name === String(name)) buf.splice(i, 1);
}
// EventCounts is performance.eventCounts, a read-only map of the trusted
// events of each type the page dispatched, of the types Chrome counts.
class EventCounts {
	constructor(key) { if (key !== made) illegal('EventCounts'); }
	get size() { return api.eventCounts.size; }
	entries() { return api.eventCounts.entries(); }
	forEach(callback, thisArg = undefined) {
		if (typeof callback !== 'function') throw new TypeError("Failed to execute 'forEach' on 'EventCounts': The callback provided as parameter 1 is not a function.");
		for (const [k, v] of api.eventCounts) callback.call(thisArg, v, k, this);
	}
	get(key) { return api.eventCounts.get(String(key)); }
	has(key) { return api.eventCounts.has(String(key)); }
	keys() { return api.eventCounts.keys(); }
	values() { return api.eventCounts.values(); }
}
Object.defineProperty(EventCounts.prototype, Symbol.iterator, { configurable: true, writable: true, value: EventCounts.prototype.entries });
const eventCounts = new EventCounts(made);
iface(EventCounts);

class Performance extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('Performance');
		super();
	}
	get timeOrigin() { return timeOrigin; }
	clearMarks(name = undefined) { perfClear('mark', name); }
	clearMeasures(name = undefined) { perfClear('measure', name); }
	clearResourceTimings() { resourceBuffer.length = 0; }
	getEntries() { return perfEntries(); }
	getEntriesByName(n, t = undefined) { return perfEntries().filter(e => e.name === String(n) && (t === undefined || e.entryType === String(t))); }
	getEntriesByType(t) { return perfEntries(String(t)); }
	mark(name, opts = undefined) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'mark' on 'Performance': 1 argument required, but only 0 present.");
		name = String(name);
		notMarkName(name, "Failed to execute 'mark' on 'Performance'");
		const m = new PerformanceMark(name, opts);
		perfRecord(m);
		return m;
	}
	measure(name, start = undefined, end = undefined) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'measure' on 'Performance': 1 argument required, but only 0 present.");
		let s = 0, e = api.host.now(), detail = null;
		if (start !== null && typeof start === 'object') {
			const o = start;
			if (o.start !== undefined) s = perfMarkTime(o.start, 'start');
			if (o.end !== undefined) e = perfMarkTime(o.end, 'end');
			if (o.duration !== undefined) {
				if (o.start !== undefined) e = s + +o.duration;
				else s = e - +o.duration;
			}
			detail = o.detail === undefined ? null : g.structuredClone(o.detail);
		} else {
			if (start !== undefined) s = perfMarkTime(start, 'start');
			if (end !== undefined) e = perfMarkTime(end, 'end');
		}
		const m = new PerformanceMeasure(made, String(name), s, e - s, detail);
		perfRecord(m);
		return m;
	}
	setResourceTimingBufferSize(size) {
		needs("'setResourceTimingBufferSize' on 'Performance'", 1, arguments.length, true);
		resourceLimit = Number(size) >>> 0;
	}
	toJSON() { return { timeOrigin, timing: legacyTiming.toJSON(), navigation: legacyNavigation.toJSON() }; }
	now() { return api.host.now(); }
	get timing() { return legacyTiming; }
	get navigation() { return legacyNavigation; }
	get eventCounts() { return eventCounts; }
}
handlers(Performance.prototype, ['resourcetimingbufferfull']);

// The legacy PerformanceTiming and PerformanceNavigation, which read the
// navigation entry's phases in ms since the epoch.
class PerformanceTiming {
	constructor(key) { if (key !== made) illegal('PerformanceTiming'); }
}
for (const k of ['navigationStart', ...perfPhases.slice(0, 14), 'domLoading', ...perfPhases.slice(14)])
	if (k !== 'workerStart') Object.defineProperty(PerformanceTiming.prototype, k, accessors({ get [k]() { return legacyTime(k); } }));
Object.defineProperty(PerformanceTiming.prototype, 'toJSON', { configurable: true, writable: true, value: { toJSON() {
	const o = {};
	for (const k of legacyNames) o[k] = this[k];
	return o;
} }.toJSON });
const legacyNavKind = { reload: 1, back_forward: 2 }[navKind] ?? 0;
class PerformanceNavigation {
	constructor(key) { if (key !== made) illegal('PerformanceNavigation'); }
	get type() { return legacyNavKind; }
	get redirectCount() { return 0; }
}
for (const [k, v] of [['TYPE_NAVIGATE', 0], ['TYPE_RELOAD', 1], ['TYPE_BACK_FORWARD', 2], ['TYPE_RESERVED', 255]])
	for (const o of [PerformanceNavigation, PerformanceNavigation.prototype]) Object.defineProperty(o, k, { configurable: true, writable: true, value: v });
Object.defineProperty(PerformanceNavigation.prototype, 'toJSON', { configurable: true, writable: true, value: { toJSON() { return { type: legacyNavKind, redirectCount: 0 }; } }.toJSON });
const legacyTiming = new PerformanceTiming(made), legacyNavigation = new PerformanceNavigation(made);

for (const c of [PerformanceEntry, PerformanceMark, PerformanceMeasure, PerformanceResourceTiming, PerformanceNavigationTiming, PerformanceObserver,
	PerformanceObserverEntryList, Performance, PerformanceTiming, PerformanceNavigation, PerformancePaintTiming, VisibilityStateEntry,
	PerformanceEventTiming, PerformanceLongTaskTiming, TaskAttributionTiming, PerformanceLongAnimationFrameTiming, PerformanceScriptTiming,
	LargestContentfulPaint, LayoutShift, LayoutShiftAttribution, PerformanceElementTiming, PerformanceServerTiming]) define(c.name, c);
define('performance', new Performance(made));

// The JS heap, as Chrome's performance.memory gives it, a MemoryInfo, an
// interface without an interface object.
{
	const sizes = new WeakMap(), memoryInfo = {};
	const attrs = { totalJSHeapSize: 1, usedJSHeapSize: 2, jsHeapSizeLimit: 0 };
	for (const [k, i] of Object.entries(attrs))
		Object.defineProperty(memoryInfo, k, accessors({ get [k]() { return sizes.get(this)?.[i]; } }));
	Object.defineProperty(memoryInfo, Symbol.toStringTag, { configurable: true, value: 'MemoryInfo' });
	Object.defineProperty(Performance.prototype, 'memory', accessors({
		get memory() {
			const m = Object.create(memoryInfo);
			sizes.set(m, h.memory());
			return m;
		},
	}));
}
chromeOrder('Performance', Performance, 'timeOrigin onresourcetimingbufferfull clearMarks clearMeasures clearResourceTimings getEntries ' +
	'getEntriesByName getEntriesByType mark measure setResourceTimingBufferSize toJSON now constructor timing navigation memory eventCounts');

// ── notifications ───────────────────────────────────────────────────────

// The notifications the page makes, as Blink's Notification shows them:
// each is loading until it shows, as PrepareShow and DidLoadResources
// take it there, then showing, closing once close() asks for it, and
// closed; one that may not show fires error. They show through the
// browser's notifier, which fires their events; with none they show
// nowhere, as on a system with no notification server, firing the
// events such notifications fire, and a tag replaces a notification of
// the page's alone. A service worker registration's are persistent, as
// ServiceWorkerRegistrationNotifications shows them: the host keeps them
// for the registration (js/notify.go), and their Notification objects,
// which getNotifications and the worker's events make, fire nothing.
const notes = S.notes ??= new WeakMap();
const noteStates = new WeakMap();
const nowhere = new Map();
const persistent = Symbol();
const serviceScope = h.serviceScope();
const noteEvent = (n, st, kind) => {
	switch (kind) {
		case 'show':
			if (st.state !== 'loading') return;
			st.state = 'showing';
			break;
		case 'error':
			st.state = 'closed';
			break;
		case 'close':
			// Notification::OnClose
			if (st.state !== 'showing' && st.state !== 'closing') return;
			st.state = 'closed';
			if (nowhere.get(notes.get(n).tag) === n) nowhere.delete(notes.get(n).tag);
			break;
		case 'click':
			if (st.state === 'closed') return;
	}
	api.fireNative(n, new Event(kind));
};
// prepareShow shows notification n, as Notification::PrepareShow does,
// if its origin may show notifications.
const prepareShow = (n, st) => {
	if (notifyPermission() !== 'granted') {
		api.fireNative(n, new Event('error'));
		return;
	}
	const d = notes.get(n);
	if (!h.notifyState()[2]) {
		// NotificationEventDispatcherImpl::RegisterNonPersistentNotificationListener
		// closes the one of the tag first.
		const old = d.tag && nowhere.get(d.tag);
		if (old) noteEvent(old, noteStates.get(old), 'close');
		if (d.tag) nowhere.set(d.tag, n);
		noteEvent(n, st, 'show');
		return;
	}
	st.id = h.notifyShow(JSON.stringify(noteDesc(d)), kind => noteEvent(n, st, kind));
};
// noteActions converts the actions of NotificationOptions, as the
// bindings convert a sequence<NotificationAction>, fail starting their
// errors' messages.
const noteActions = (v, fail) => {
	if (v === undefined) return [];
	const read = fail + "Failed to read the 'actions' property from 'NotificationOptions': ";
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		throw new TypeError(read + 'The provided value cannot be converted to a sequence.');
	return Array.from(v, a => {
		if (a === null || a !== undefined && typeof a !== 'object' && typeof a !== 'function')
			throw new TypeError(read + "The provided value is not of type 'NotificationAction'.");
		a ??= {};
		const member = k => {
			const x = a[k];
			if (x === undefined) throw new TypeError(read + `Failed to read the '${k}' property from 'NotificationAction': Required member is undefined.`);
			return String(x);
		};
		const action = member('action');
		const icon = a.icon === undefined ? '' : String(a.icon);
		const placeholder = a.placeholder == null ? null : String(a.placeholder);
		const title = member('title');
		const type = a.type === undefined ? 'button' : String(a.type);
		if (type !== 'button' && type !== 'text')
			throw new TypeError(read + `Failed to read the 'type' property from 'NotificationAction': The provided value '${type}' is not a valid enum value of type NotificationActionType.`);
		return { action, icon, placeholder, title, type };
	});
};
// noteOptions converts a notification's title and options, as the
// bindings convert NotificationOptions, its members in their order.
const noteOptions = (title, o, fail) => {
	if (o !== undefined && o !== null && typeof o !== 'object' && typeof o !== 'function')
		throw new TypeError(fail + "The provided value is not of type 'NotificationOptions'.");
	o ??= {};
	const actions = noteActions(o.actions, fail);
	const { badge, body, data, dir, icon, image, lang, renotify, requireInteraction, silent, tag, timestamp, vibrate } = o;
	return {
		title: String(title), actions, badge, body: String(body ?? ''), data, dir: ['ltr', 'rtl'].includes(dir) ? dir : 'auto', icon, image,
		lang: String(lang ?? ''), renotify: !!renotify, requireInteraction: !!requireInteraction, silent: !!silent, tag: String(tag ?? ''),
		timestamp: timestamp === undefined ? Date.now() : Number(timestamp),
		vibrate: vibrate === undefined ? [] : (typeof vibrate === 'object' ? Array.from(vibrate, Number) : [Number(vibrate)]),
	};
};
// noteData is the record of the converted options o, as
// CreateNotificationData checks and makes it: its pictures' URLs
// resolved, its data cloned, its actions as many as maxActions allows.
const noteData = (o, fail) => {
	if (o.renotify && !o.tag) throw new TypeError(fail + 'Notifications which set the renotify flag must specify a non-empty tag.');
	if (o.silent && o.vibrate.length) throw new TypeError(fail + 'Silent notifications must not specify vibration patterns.');
	const at = u => u === undefined || u === '' ? '' : new g.URL(String(u), here().href).href;
	let data = null;
	if (o.data !== undefined && o.data !== null) {
		try {
			data = clone(o.data);
		} catch (e) {
			throw e instanceof DOMException && e.name === 'DataCloneError' ? new DOMException(fail + e.message, 'DataCloneError') : e;
		}
	}
	const actions = [];
	for (const a of o.actions.slice(0, Notification.maxActions)) {
		if (a.placeholder !== null && a.type === 'button') throw new TypeError(fail + 'Notifications of type "button" cannot specify a placeholder.');
		actions.push(Object.freeze({ ...a, icon: at(a.icon) }));
	}
	return {
		title: o.title, dir: o.dir, lang: o.lang, body: o.body, tag: o.tag, icon: at(o.icon), badge: at(o.badge), image: at(o.image), data,
		vibrate: Object.freeze(o.vibrate), timestamp: o.timestamp, renotify: o.renotify, silent: o.silent,
		requireInteraction: o.requireInteraction, actions: Object.freeze(actions),
	};
};
// noteDesc is what the host is told of record d.
const noteDesc = d => ({ title: d.title, body: d.body, dir: d.dir, lang: d.lang, tag: d.tag, icon: d.icon, badge: d.badge, image: d.image,
	silent: d.silent, requireInteraction: d.requireInteraction, timestamp: d.timestamp, renotify: d.renotify, vibrate: d.vibrate, actions: d.actions });
class Notification extends EventTarget {
	constructor(title, options = undefined) {
		if (title === persistent) {
			super();
			notes.set(this, options.data);
			noteStates.set(this, { state: 'persistent', id: options.id });
			return;
		}
		argsNeeded('Notification', 'constructor', 1, arguments.length);
		const fail = "Failed to construct 'Notification': ";
		const o = noteOptions(title, options, fail);
		if (serviceScope) throw new TypeError(fail + 'Illegal constructor.');
		if (o.actions.length) throw new TypeError(fail + 'Actions are only supported for persistent notifications shown using ServiceWorkerRegistration.showNotification().');
		const d = noteData(o, fail);
		super();
		notes.set(this, d);
		const st = { state: 'loading', id: 0 };
		noteStates.set(this, st);
		task(() => prepareShow(this, st));
	}
	static get permission() { return notifyPermission(); }
	static get maxActions() { return 2; }
	// NotificationManager::RequestPermission: the user is asked while the
	// permission is default, headless Chrome denying it, each status of it
	// told what they decided before the promise settles.
	static requestPermission(callback = undefined) {
		const done = state => {
			if (typeof callback === 'function') callback(state);
			return state;
		};
		const state = notifyPermission();
		if (state !== 'default') return new Promise(resolve => task(() => resolve(done(state))));
		return new Promise(resolve => h.notifyAsk(s => {
			for (const status of notifyStatuses) permissionChanged(status, s === 'default' ? 'prompt' : s);
			resolve(done(s));
		}));
	}
	close() {
		const st = noteStates.get(this);
		if (st?.state === 'persistent') {
			h.notifyPersistClose(st.id);
			return;
		}
		if (st?.state !== 'showing') return;
		st.state = 'closing';
		if (st.id) h.notifyClose(st.id);
		else task(() => noteEvent(this, st, 'close'));
	}
}
// The notification area of a window, which asks; workers have none.
if (h.workerScope() !== null) delete Notification.requestPermission;
for (const k of ['title', 'dir', 'lang', 'body', 'tag', 'icon', 'badge', 'image', 'data', 'vibrate', 'timestamp', 'renotify',
	'silent', 'requireInteraction', 'actions'])
	Object.defineProperty(Notification.prototype, k, accessors({ get [k]() { return notes.get(this)?.[k]; } }));
handlers(Notification.prototype, ['click', 'show', 'error', 'close']);
iface(Notification);
// persistentNotes are what a service worker registration's
// showNotification and getNotifications, and its worker's notification
// events, do with the notifications the host keeps (js/serviceworker.js).
api.persistentNotes = {
	// show is ServiceWorkerRegistrationNotifications::showNotification of
	// the registration of id reg, whose active worker is active, with
	// the call's arguments args.
	show(reg, active, args) {
		const fail = "Failed to execute 'showNotification' on 'ServiceWorkerRegistration': ";
		try {
			argsNeeded('ServiceWorkerRegistration', 'showNotification', 1, args.length);
			const o = noteOptions(args[0], args[1], fail);
			if (!active) throw new TypeError(fail + 'No active registration available on the ServiceWorkerRegistration.');
			if (notifyPermission() !== 'granted') throw new TypeError(fail + 'No notification permission has been granted for this origin.');
			const d = noteData(o, fail);
			return new Promise(resolve => h.notifyPersist(reg, JSON.stringify(noteDesc(d)), o.data ?? null, () => resolve()));
		} catch (e) {
			return Promise.reject(e);
		}
	},
	list(reg, options) {
		const tag = options?.tag === undefined ? '' : String(options.tag);
		const kept = h.notifyList(reg, tag);
		return Promise.resolve().then(() => kept.map(([id, desc, data]) => this.made(id, desc, data)));
	},
	// made is the Notification object of the kept notification id.
	made(id, desc, data) {
		const d = JSON.parse(desc);
		d.vibrate = Object.freeze(d.vibrate);
		d.actions = Object.freeze(d.actions.map(a => Object.freeze(a)));
		d.data = data ?? null;
		return new Notification(persistent, { id, data: d });
	},
};

// ── window.chrome ───────────────────────────────────────────────────────

// window.chrome, which Chrome gives every page: chrome.loadTimes and
// chrome.csi, its old navigation timing, read from the page's, and
// chrome.app, for an installed app, which the page is not.
{
	const nav = perfNavigation;
	const reached = k => Object.hasOwn(navPhases, k);
	const at = k => reached(k) ? (timeOrigin + navPhases[k]) / 1000 : 0;
	const navType = () => ({ reload: 'Reload', back_forward: 'BackForward' })[nav.type] ?? 'Other';
	const loadTimes = native(function () {
		const proto = nav.nextHopProtocol;
		const alpn = proto === 'h2' || proto === 'h3' || proto === 'http/1.1' && here().protocol === 'https:';
		return {
			requestTime: timeOrigin / 1000, startLoadTime: timeOrigin / 1000, commitLoadTime: at('responseStart') || timeOrigin / 1000,
			finishDocumentLoadTime: at('domContentLoadedEventEnd'), finishLoadTime: at('loadEventEnd'), firstPaintTime: 0,
			firstPaintAfterLoadTime: 0, navigationType: navType(), wasFetchedViaSpdy: proto === 'h2' || proto === 'h3',
			wasNpnNegotiated: alpn, npnNegotiatedProtocol: alpn ? proto : 'unknown', wasAlternateProtocolAvailable: false,
			connectionInfo: proto || 'http/1.1',
		};
	});
	const csi = native(function () {
		return {
			startE: Math.floor(timeOrigin), onloadT: reached('domContentLoadedEventEnd') ? Math.floor(timeOrigin + navPhases.domContentLoadedEventEnd) : 0,
			pageT: api.host.now(), tran: { reload: 16, back_forward: 6 }[nav.type] ?? 15,
		};
	});
	const invocation = name => { throw new TypeError(`Error in invocation of app.${name}(): `); };
	const app = {
		isInstalled: false,
		getDetails: native(function getDetails() { if (arguments.length) invocation('getDetails'); return null; }),
		getIsInstalled: native(function getIsInstalled() { if (arguments.length) invocation('getIsInstalled'); return false; }),
		installState: native(function installState() {
			const callback = arguments[0];
			if (typeof callback === 'function') task(() => callback('not_installed'));
		}),
		runningState: native(function runningState() { if (arguments.length) invocation('runningState'); return 'cannot_run'; }),
		InstallState: { DISABLED: 'disabled', INSTALLED: 'installed', NOT_INSTALLED: 'not_installed' },
		RunningState: { CANNOT_RUN: 'cannot_run', READY_TO_RUN: 'ready_to_run', RUNNING: 'running' },
	};
	Object.defineProperty(g, 'chrome', { writable: true, enumerable: true, configurable: false, value: { loadTimes, csi, app } });
}

// ── fonts ───────────────────────────────────────────────────────────────

// The document's font faces are the page's: those of the @font-face rules
// of its style sheets, and those scripts make, by ids. A FontFace keeps
// its face's status as the page last told it, and the document's
// FontFaceSet the loads in its faces as Blink's does: a loading event as
// the first starts, loadingdone and loadingerror once none is left after
// a layout, and ready then.
const faceStatuses = ['unloaded', 'loading', 'loaded', 'error'];
const faceDescriptors = ['style', 'weight', 'stretch', 'unicodeRange', 'variant', 'featureSettings', 'variationSettings', 'display',
	'ascentOverride', 'descentOverride', 'lineGapOverride', 'sizeAdjust'];
const faceRecs = new WeakMap();
const faceRec = f => faceRecs.get(f) ?? (() => { throw new TypeError('Illegal invocation'); })();
// cssFaces is the FontFaces of the rules, and madeFaces those scripts
// made, held weakly, by id.
const cssFaces = new Map();
const madeFaces = new Map();
const faceGone = typeof FinalizationRegistry === 'function' ? new FinalizationRegistry(id => {
	madeFaces.delete(id);
	H.dropFace(id);
}) : null;
class FontFace {
	constructor(family, source, descriptors = undefined) {
		if (family === made) {
			faceRecs.set(this, source);
			return;
		}
		needs('FontFace', 2, arguments.length);
		family = String(family);
		if (descriptors != null && typeof descriptors !== 'object' && typeof descriptors !== 'function')
			throw new TypeError("Failed to construct 'FontFace': The provided value is not of type 'FontFaceDescriptors'.");
		const d = descriptors ?? {};
		const given = {};
		for (const k of ['ascentOverride', 'descentOverride', 'display', 'featureSettings', 'lineGapOverride', 'sizeAdjust', 'stretch',
			'style', 'unicodeRange', 'variant', 'variationSettings', 'weight']) {
			const v = d[k];
			if (v !== undefined) given[k] = String(v);
		}
		const defaults = ['normal', 'normal', 'normal', 'U+0-10FFFF', 'normal', 'normal', 'normal', 'auto', 'normal', 'normal', 'normal', '100%'];
		const texts = faceDescriptors.map((k, i) => given[k] ?? defaults[i]);
		const data = source instanceof ArrayBuffer || ArrayBuffer.isView(source);
		const [id, st, name, msg, ...desc] = H.newFace(family, data ? source : String(source), texts);
		faceRecs.set(this, { id, css: false, family, desc, status: faceStatuses[st],
			error: name ? new DOMException(msg, name) : null, loaded: null, callbacks: [] });
		madeFaces.set(id, new WeakRef(this));
		faceGone?.register(this, id);
	}
	get family() { return faceRec(this).family; }
	set family(v) {
		const r = faceRec(this);
		r.family = String(v);
		H.setFaceFamily(r.id, r.family);
	}
	get status() {
		const r = faceRec(this);
		syncFaces();
		return r.status;
	}
	get loaded() {
		faceRec(this);
		return statusPromise(this);
	}
	load() {
		const r = faceRec(this);
		syncFaces();
		if (r.status === 'unloaded') beginLoad(this);
		return statusPromise(this);
	}
}
// The members of FontFace.prototype in Chrome's order.
const faceMembers = {};
for (const [i, k] of faceDescriptors.entries()) {
	faceMembers[k] = {
		get [k]() { return faceRec(this).desc[i]; },
		set [k](v) {
			const r = faceRec(this);
			const s = H.setFaceDescriptor(r.id, i, String(v));
			if (s === null) throw new DOMException(`Failed to set the '${k}' property on 'FontFace': Failed to set '${v}' as a property value.`, 'SyntaxError');
			r.desc[i] = s;
		},
	};
}
for (const k of ['family', 'style', 'weight', 'stretch', 'unicodeRange', 'variant', 'featureSettings', 'display', 'ascentOverride',
	'descentOverride', 'lineGapOverride', 'sizeAdjust', 'status', 'loaded', 'load', 'variationSettings']) {
	const d = faceMembers[k] ? Object.getOwnPropertyDescriptor(faceMembers[k], k) : Object.getOwnPropertyDescriptor(FontFace.prototype, k);
	delete FontFace.prototype[k];
	Object.defineProperty(FontFace.prototype, k, { ...d, enumerable: true });
}

// statusPromise is face f's loaded promise.
function statusPromise(f) {
	const r = faceRecs.get(f);
	if (!r.loaded) {
		let resolve, reject;
		const promise = new Promise((y, n) => { resolve = y; reject = n; });
		r.loaded = { promise, resolve, reject };
		if (r.status === 'loaded') resolve(f);
		else if (r.status === 'error') reject(r.error);
	}
	return r.loaded.promise;
}

// beginLoad loads face f's font.
function beginLoad(f) {
	H.loadFace(faceRecs.get(f).id);
	syncFaces();
}

// addCallback has face f tell cb once its font is loaded or failed to.
function addCallback(f, cb) {
	const r = faceRecs.get(f);
	if (r.status === 'loaded') cb.loaded(f);
	else if (r.status === 'error') cb.error(f);
	else r.callbacks.push(cb);
}

// setStatus sets the status of face f to st, as Blink's CSSFontFace does:
// one the document's faces have starting to load starts a load of the
// document's FontFaceSet, and one settled settles its loaded promise and
// tells those waiting, each from a task.
function setStatus(f, st) {
	const r = faceRecs.get(f);
	if (r.status === st) return;
	r.status = st;
	if (st === 'loading') {
		if (r.css || FontFaceSet.hasMade(docFonts, f)) FontFaceSet.beginLoading(docFonts, f);
		return;
	}
	if (st === 'error') r.error ??= new DOMException('A network error occurred.', 'NetworkError');
	if (r.loaded) {
		const l = r.loaded;
		task(() => st === 'loaded' ? l.resolve(f) : l.reject(r.error));
	}
	task(() => {
		const cbs = r.callbacks;
		r.callbacks = [];
		for (const cb of cbs) st === 'loaded' ? cb.loaded(f) : cb.error(f);
	});
}

// faceOf is the FontFace of face id, made for a rule's if it is not yet,
// with status st.
function faceOf(id, st = 0) {
	const f = cssFaces.get(id) ?? madeFaces.get(id)?.deref();
	if (f || madeFaces.has(id)) return f;
	for (const [k, family, status, ...desc] of H.cssFaces()) {
		if (k === id) return cssFace(k, family, st, desc);
	}
	return undefined;
}
function cssFace(id, family, st, desc) {
	let f = cssFaces.get(id);
	if (!f) {
		f = new FontFace(made, { id, css: true, family, desc, status: faceStatuses[st], error: null, loaded: null, callbacks: [] });
		cssFaces.set(id, f);
	}
	return f;
}

// syncFaces takes the changes of the faces' statuses the page has.
function syncFaces() {
	const c = H.faceChanges();
	for (let i = 0; i < c.length; i += 2) {
		const f = faceOf(c[i]);
		if (f) setStatus(f, faceStatuses[c[i + 1]]);
	}
}

// cssList is the FontFaces of the rules of the document's style sheets.
function cssList() {
	syncFaces();
	return H.cssFaces().map(([id, family, st, ...desc]) => cssFace(id, family, st, desc));
}

class FontFaceSetLoadEvent extends Event {
	#faces;
	constructor(type, init) {
		needs('FontFaceSetLoadEvent', 1, arguments.length);
		super(type, init);
		this.#faces = Object.freeze(Array.from(init?.fontfaces ?? []));
	}
	get fontfaces() { return this.#faces; }
}

// readyProperty is a FontFaceSet's ready promise, pending until resolved.
function readyProperty() {
	let resolve;
	const promise = new Promise(y => { resolve = y; });
	const p = { pending: true, promise, resolve: v => { p.pending = false; resolve(v); } };
	return p;
}

// A FontFaceSet is the document's, whose faces are the page's, or another
// document's, whose faces scripts add only, and which loads none.
class FontFaceSet extends EventTarget {
	#doc; #made = new Set(); #loading = new Set(); #loadedFonts = []; #failedFonts = [];
	#isLoading = false; #fireLoading = false; #queued = false; #ready = readyProperty(); #cb;
	constructor(key, doc) {
		if (key !== made) illegal('FontFaceSet');
		super();
		this.#doc = doc;
		this.#cb = { loaded: f => this.#notify(f, this.#loadedFonts), error: f => this.#notify(f, this.#failedFonts) };
		if (!doc) this.#ready.resolve(this);
	}
	get status() {
		if (this.#doc) syncFaces();
		return this.#isLoading ? 'loading' : 'loaded';
	}
	get ready() {
		if (this.#doc) {
			syncFaces();
			if (!this.#ready.pending) {
				H.layOut();
				syncFaces();
			}
		}
		return this.#ready.promise;
	}
	get size() { return (this.#doc ? cssList().length : 0) + this.#made.size; }
	#faces() { return [...(this.#doc ? cssList() : []), ...this.#made]; }
	#cssHas(f) { return this.#doc && faceRecs.get(f)?.css && cssList().includes(f); }
	static hasMade(s, f) { return s.#made.has(f); }
	add(f) {
		if (!(f instanceof FontFace)) throw new TypeError("Failed to execute 'add' on 'FontFaceSet': parameter 1 is not of type 'FontFace'.");
		if (this.#made.has(f) || this.#cssHas(f)) return this;
		this.#made.add(f);
		if (!this.#doc) return this;
		H.addFace(faceRecs.get(f).id);
		syncFaces();
		if (faceRecs.get(f).status === 'loading') FontFaceSet.beginLoading(this, f);
		return this;
	}
	delete(f) {
		if (!(f instanceof FontFace)) throw new TypeError("Failed to execute 'delete' on 'FontFaceSet': parameter 1 is not of type 'FontFace'.");
		if (!this.#made.delete(f)) return false;
		if (this.#doc) {
			H.deleteFace(faceRecs.get(f).id);
			if (faceRecs.get(f).status === 'loading') this.#removeLoading(f);
		}
		return true;
	}
	has(f) {
		if (!(f instanceof FontFace)) throw new TypeError("Failed to execute 'has' on 'FontFaceSet': parameter 1 is not of type 'FontFace'.");
		return this.#made.has(f) || !!this.#cssHas(f);
	}
	clear() {
		const faces = [...this.#made];
		this.#made.clear();
		if (!this.#doc) return;
		for (const f of faces) {
			H.deleteFace(faceRecs.get(f).id);
			if (faceRecs.get(f).status === 'loading') this.#removeLoading(f);
		}
	}
	forEach(cb, self) {
		for (const f of this.#faces()) cb.call(self, f, f, this);
	}
	values() { return new FontFaceSetIterator(made, this.#faces(), false); }
	keys() { return new FontFaceSetIterator(made, this.#faces(), false); }
	entries() { return new FontFaceSetIterator(made, this.#faces(), true); }
	check(font, text = ' ') {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'check' on 'FontFaceSet': 1 argument required, but only 0 present.");
		font = String(font);
		if (!this.#doc) return false;
		syncFaces();
		const ok = H.checkFaces(font, String(text));
		if (ok === null) throw new DOMException(`Failed to execute 'check' on 'FontFaceSet': Could not resolve '${font}' as a font.`, 'SyntaxError');
		return ok;
	}
	load(font, text = ' ') {
		if (arguments.length === 0) return Promise.reject(new TypeError("Failed to execute 'load' on 'FontFaceSet': 1 argument required, but only 0 present."));
		font = String(font);
		text = String(text);
		if (!this.#doc) return Promise.resolve([]);
		syncFaces();
		const ids = H.matchFaces(font, text);
		if (ids === null) return Promise.reject(new DOMException(`Could not resolve '${font}' as a font.`, 'SyntaxError'));
		const list = ids.map(id => faceOf(id)).filter(Boolean);
		return new Promise((resolve, reject) => {
			let left = list.length, failed = false;
			if (!left) {
				resolve(list);
				return;
			}
			const cb = {
				loaded() {
					if (--left === 0 && !failed) resolve(list);
				},
				error(f) {
					left--;
					if (!failed) {
						failed = true;
						reject(faceRecs.get(f).error);
					}
				},
			};
			for (const f of list) {
				if (faceRecs.get(f).status === 'unloaded') beginLoad(f);
				addCallback(f, cb);
			}
		});
	}
	// beginLoading notes face f of set s starting to load.
	static beginLoading(s, f) {
		if (!s.#isLoading) {
			s.#isLoading = s.#fireLoading = true;
			if (!s.#ready.pending) s.#ready = readyProperty();
			s.#soon();
		}
		s.#loading.add(f);
		addCallback(f, s.#cb);
		s.#watch();
	}
	#notify(f, into) {
		into.push(f);
		this.#removeLoading(f);
	}
	#removeLoading(f) {
		this.#loading.delete(f);
		if (!this.#loading.size) this.#soon();
	}
	#soon() {
		if (this.#queued) return;
		this.#queued = true;
		task(() => {
			this.#queued = false;
			if (this.#fireLoading) {
				this.#fireLoading = false;
				api.fireNative(this, new FontFaceSetLoadEvent('loading'));
			}
			this.#doneIfPossible();
		});
	}
	#signalReady() { return !this.#loading.size && (this.#isLoading || this.#ready.pending); }
	#doneIfPossible() {
		if (!this.#signalReady()) return;
		H.layOut();
		syncFaces();
		if (this.#fireLoading || !this.#signalReady()) return;
		if (this.#isLoading) {
			const done = new FontFaceSetLoadEvent('loadingdone', { fontfaces: this.#loadedFonts });
			const error = this.#failedFonts.length ? new FontFaceSetLoadEvent('loadingerror', { fontfaces: this.#failedFonts }) : null;
			this.#loadedFonts = [];
			this.#failedFonts = [];
			this.#isLoading = false;
			api.fireNative(this, done);
			if (error) api.fireNative(this, error);
		}
		if (this.#ready.pending) this.#ready.resolve(this);
		this.#watch();
	}
	#watch() { H.fontWatch(this.#ready.pending || this.#isLoading); }
	// laidOut notes a layout of the document of set s, once it loaded.
	static laidOut(s) {
		if (Object.hasOwn(navPhases, 'loadEventEnd') && s.#signalReady()) s.#soon();
	}
}
handlers(FontFaceSet.prototype, ['loading', 'loadingdone', 'loadingerror']);
// FontFaceSet has no interface object: its prototype has no constructor,
// its members in Chrome's order.
{
	const p = FontFaceSet.prototype;
	const ds = Object.getOwnPropertyDescriptors(p);
	for (const k of Reflect.ownKeys(p)) delete p[k];
	for (const k of ['onloading', 'onloadingdone', 'onloadingerror', 'ready', 'status', 'size', 'check', 'load', 'add', 'clear', 'delete',
		'entries', 'forEach', 'has', 'keys', 'values'])
		Object.defineProperty(p, k, { ...ds[k], enumerable: true });
	for (const k of Object.keys(ds)) if (!(k in p) && k !== 'constructor') Object.defineProperty(p, k, ds[k]);
	Object.defineProperty(p, Symbol.iterator, { configurable: true, writable: true, value: p.values });
	Object.defineProperty(p, Symbol.toStringTag, { configurable: true, value: 'FontFaceSet' });
}
// FontFaceSetIterator iterates the faces a FontFaceSet had when asked, or
// pairs of each.
class FontFaceSetIterator {
	#list; #i = 0; #pairs;
	constructor(key, list, pairs) {
		if (key !== made) illegal('FontFaceSetIterator');
		this.#list = list;
		this.#pairs = pairs;
	}
	next() {
		if (this.#i >= this.#list.length) return { value: undefined, done: true };
		const f = this.#list[this.#i++];
		return { value: this.#pairs ? [f, f] : f, done: false };
	}
}
Object.setPrototypeOf(FontFaceSetIterator.prototype, Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())));
delete FontFaceSetIterator.prototype.constructor;
Object.defineProperty(FontFaceSetIterator.prototype, 'next', { enumerable: true });
Object.defineProperty(FontFaceSetIterator.prototype, Symbol.toStringTag, { configurable: true, value: 'FontFaceSet Iterator' });
const docFonts = new FontFaceSet(made, true);
function fontsChanged() { syncFaces(); }
function fontsLaidOut() {
	syncFaces();
	FontFaceSet.laidOut(docFonts);
}
const fontSets = S.fontSets ??= new WeakMap();
Object.defineProperty(g.Document.prototype, 'fonts', accessors({
	get fonts() {
		if (this === document) return docFonts;
		let s = fontSets.get(this);
		if (!s) fontSets.set(this, s = new FontFaceSet(made, false));
		return s;
	},
}));
define('FontFace', FontFace);
define('FontFaceSetLoadEvent', FontFaceSetLoadEvent);

// ── fetch ───────────────────────────────────────────────────────────────

class ProgressEvent extends Event {
	#computable; #loaded; #total;
	constructor(type, init) {
		needs('ProgressEvent', 1, arguments.length);
		super(type, init);
		this.#computable = !!init?.lengthComputable;
		this.#loaded = +init?.loaded || 0;
		this.#total = +init?.total || 0;
	}
	get lengthComputable() { return this.#computable; }
	get loaded() { return this.#loaded; }
	get total() { return this.#total; }
}
define('ProgressEvent', ProgressEvent);

const methods = ['DELETE', 'GET', 'HEAD', 'OPTIONS', 'POST', 'PUT'];
function method(m) {
	m = String(m);
	if (!/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(m)) throw new TypeError(`'${m}' is not a valid HTTP method.`);
	const u = m.toUpperCase();
	if (u === 'CONNECT' || u === 'TRACE' || u === 'TRACK') throw new TypeError(`'${m}' HTTP method is unsupported.`);
	return methods.includes(u) ? u : m;
}

// bodyOf is body's bytes and the content type it implies, as a Response
// made of it has them.
async function bodyOf(body) {
	if (body == null) return { bytes: null, type: null };
	const r = new g.Response(body);
	return { bytes: await r.arrayBuffer(), type: r.headers.get('content-type') };
}

// bodyNow is bodyOf of a body a synchronous request sends, which a string,
// URLSearchParams or bytes can be.
function bodyNow(body) {
	if (body == null) return { bytes: null, type: null };
	if (body instanceof ArrayBuffer) return { bytes: body.slice(0), type: null };
	if (ArrayBuffer.isView(body))
		return { bytes: body.buffer.slice(body.byteOffset, body.byteOffset + body.byteLength), type: null };
	if (body instanceof g.URLSearchParams)
		return { bytes: new g.TextEncoder().encode(String(body)).buffer, type: 'application/x-www-form-urlencoded;charset=UTF-8' };
	return { bytes: new g.TextEncoder().encode(String(body)).buffer, type: 'text/plain;charset=UTF-8' };
}

const requests = S.requests ??= new WeakMap();
api.requestRecord = r => requests.get(r);

// requestBody is the body of request r, read as a response's.
function requestBody(r) {
	const q = requests.get(r);
	return new g.Response(q.body, { headers: q.headers });
}
// referrerPolicies are the values of ReferrerPolicy, which a Request's
// referrerPolicy takes.
const referrerPolicies = ['', 'no-referrer', 'no-referrer-when-downgrade', 'same-origin', 'origin', 'strict-origin',
	'origin-when-cross-origin', 'strict-origin-when-cross-origin', 'unsafe-url'];

// requestInits are the members of RequestInit as Chrome knows them: a
// Request made from another with any of them present starts over from
// the document's referrer and its referrer policy.
const requestInits = ['method', 'headers', 'body', 'referrer', 'referrerPolicy', 'mode', 'targetAddressSpace', 'credentials',
	'cache', 'redirect', 'integrity', 'keepalive', 'priority', 'signal', 'duplex', 'privateToken', 'retryOptions'];

// requestFrom is what fails as a Request is constructed, in its errors:
// the constructor, or fetch, which makes one.
let requestFrom = "Failed to construct 'Request'";
class Request {
	constructor(input, init) {
		needs('Request', 1, arguments.length);
		init = init ?? {};
		const from = input instanceof Request ? requests.get(input) : null;
		const url = from ? from.url : new g.URL(String(input), h.base());
		if (url.username || url.password)
			throw new TypeError(`${requestFrom}: Request cannot be constructed from a URL that includes credentials: ${url.href}`);
		const m = init.method !== undefined ? method(init.method) : from?.method ?? 'GET';
		const body = init.body !== undefined ? init.body : from?.body ?? null;
		if (body != null && (m === 'GET' || m === 'HEAD'))
			throw new TypeError(`${requestFrom}: Request with GET/HEAD method cannot have body.`);
		const mode = init.mode ?? from?.mode ?? 'cors';
		if (mode === 'no-cors' && !['GET', 'HEAD', 'POST'].includes(m))
			throw new TypeError(`${requestFrom}: '${m}' is unsupported in no-cors mode.`);
		const cache = init.cache ?? from?.cache ?? 'default';
		if (cache === 'only-if-cached' && mode !== 'same-origin')
			throw new TypeError(`${requestFrom}: 'only-if-cached' can be set only with 'same-origin' mode`);
		const kept = from && !requestInits.some(k => init[k] !== undefined) ? from : null;
		const referrerPolicy = init.referrerPolicy !== undefined ? String(init.referrerPolicy) : kept?.referrerPolicy ?? '';
		if (!referrerPolicies.includes(referrerPolicy))
			throw new TypeError(`${requestFrom}: Failed to read the 'referrerPolicy' property from 'RequestInit': The provided value '${referrerPolicy}' is not a valid enum value of type ReferrerPolicy.`);
		// A referrer is about:client, the document, none, or a URL of the
		// document's origin, as the Fetch standard's Request constructor
		// has it.
		let referrer = kept?.referrer ?? 'about:client';
		if (init.referrer !== undefined) {
			referrer = String(init.referrer);
			if (referrer !== '') {
				let r;
				try {
					r = new g.URL(referrer, h.base());
				} catch {
					throw new TypeError(`${requestFrom}: Referrer '${referrer}' is not a valid URL.`);
				}
				referrer = r.href === 'about:client' || r.origin !== here().origin ? 'about:client' : r.href;
			}
		}
		requests.set(this, {
			url, method: m, body,
			headers: new g.Headers(init.headers ?? from?.headers),
			signal: init.signal ?? from?.signal ?? new api.AbortController().signal,
			mode,
			credentials: init.credentials ?? from?.credentials ?? 'same-origin',
			cache,
			redirect: init.redirect ?? from?.redirect ?? 'follow',
			referrer, referrerPolicy,
			integrity: init.integrity ?? from?.integrity ?? '',
			keepalive: !!(init.keepalive ?? from?.keepalive),
		});
	}
	get url() { return requests.get(this).url.href; }
	get method() { return requests.get(this).method; }
	get headers() { return requests.get(this).headers; }
	get signal() { return requests.get(this).signal; }
	get bodyUsed() { return false; }
	get body() { return null; }
	clone() { return new Request(this); }
	text() { return requestBody(this).text(); }
	json() { return requestBody(this).json(); }
	arrayBuffer() { return requestBody(this).arrayBuffer(); }
	blob() { return requestBody(this).blob(); }
	formData() { return requestBody(this).formData(); }
}
for (const k of ['mode', 'credentials', 'cache', 'redirect', 'referrer', 'referrerPolicy', 'integrity', 'keepalive', 'destination'])
	Object.defineProperty(Request.prototype, k, accessors({ get [k]() { return requests.get(this)[k] ?? ''; } }));
define('Request', Request);

// send makes the request through the host, for the API initiator names:
// a response record, or a string, why there is none. With done, the
// response comes in a task, done called with it, the page running on
// meanwhile, as it does for an asynchronous request.
function send(m, url, headers, bytes, type, mode, credentials, initiator, done, cache = 'default', referrer, policy) {
	const pairs = [];
	for (const [k, v] of headers) pairs.push([k, v]);
	if (type && !pairs.some(([k]) => k.toLowerCase() === 'content-type')) pairs.push(['content-type', type]);
	if (done) return h.fetchAsync(m, url, pairs, bytes, mode ?? 'cors', credentials ?? 'same-origin', initiator, done, cache, referrer, policy);
	return h.fetch(m, url, pairs, bytes, mode ?? 'cors', credentials ?? 'same-origin', initiator, cache, referrer, policy);
}

function response(res, req) {
	const empty = res.type === 'opaque' || req.method === 'HEAD' || [101, 103, 204, 205, 304].includes(res.status);
	load('fetch');
	const urls = res.type === 'opaque' ? [] : res.url !== req.url.href ? [req.url.href, res.url] : [res.url];
	return shared.response(res, empty ? null : res.body, res.url, urls);
}

define('fetch', { fetch(input, init = undefined) {
	return new Promise((resolve, reject) => {
		let req;
		requestFrom = `Failed to execute 'fetch' on '${scope === null ? 'Window' : 'WorkerGlobalScope'}'`;
		try {
			req = requests.get(new Request(input, init));
		} finally {
			requestFrom = "Failed to construct 'Request'";
		}
		const signal = req.signal;
		if (signal.aborted) throw signal.reason;
		// The request has the document's referrer policy as it is now.
		const policy = req.referrerPolicy || h.referrerPolicy();
		let done = false;
		const abort = () => {
			if (!done) {
				done = true;
				reject(signal.reason);
			}
		};
		signal.addEventListener('abort', abort);
		const take = res => {
			if (done) return;
			done = true;
			signal.removeEventListener('abort', abort);
			if (typeof res === 'string' || res.type !== 'opaque' && (res.status < 200 || res.status > 599)) reject(new TypeError('Failed to fetch'));
			else resolve(response(res, req));
		};
		bodyOf(req.body).then(({ bytes, type }) => {
			if (done) return;
			if (typeof req.body?.pipeTo === 'function') task(() => take('a stream body'));
			else send(req.method, req.url.href, req.headers, bytes, type, req.mode, req.credentials, 'fetch', take, req.cache, req.referrer, policy);
		}, e => {
			done = true;
			reject(e);
		});
	});
} }.fetch);

// ── FileReader ──────────────────────────────────────────────────────────

// readerState is each FileReader's: its readyState, result and error,
// and the read it is on, which abort leaves behind.
const readerState = S.readerState ??= new WeakMap();

class FileReader extends EventTarget {
	constructor() {
		super();
		readerState.set(this, { state: 0, result: null, error: null, read: 0 });
	}
	get readyState() { return readerState.get(this).state; }
	get result() { return readerState.get(this).result; }
	get error() { return readerState.get(this).error; }
	readAsArrayBuffer(blob) { read(this, 'readAsArrayBuffer', blob, b => b.slice().buffer); }
	readAsBinaryString(blob) { read(this, 'readAsBinaryString', blob, latin1); }
	readAsText(blob, label = undefined) { read(this, 'readAsText', blob, b => decodeText(b, label)); }
	readAsDataURL(blob) {
		read(this, 'readAsDataURL', blob, (b, type) => `data:${type || 'application/octet-stream'};base64,${b.toBase64()}`);
	}
	abort() {
		const s = readerState.get(this);
		if (s.state !== 1) {
			s.result = null;
			return;
		}
		s.state = 2;
		s.result = null;
		s.read++;
		api.fireTrusted(this, new ProgressEvent('abort'));
		if (s.state !== 1) api.fireTrusted(this, new ProgressEvent('loadend'));
	}
}
for (const [k, v] of [['EMPTY', 0], ['LOADING', 1], ['DONE', 2]]) {
	Object.defineProperty(FileReader, k, { enumerable: true, value: v });
	Object.defineProperty(FileReader.prototype, k, { enumerable: true, value: v });
}
handlers(FileReader.prototype, ['loadstart', 'progress', 'load', 'abort', 'error', 'loadend']);
Object.defineProperty(FileReader.prototype, Symbol.toStringTag, { configurable: true, value: 'FileReader' });
define('FileReader', FileReader);

// read has reader read blob, as method does, into what out makes of its
// bytes and type: loadstart in a task, then progress, load and loadend in
// the next, unless it is aborted.
function read(reader, method, blob, out) {
	if (!(blob instanceof g.Blob)) throw new TypeError(`Failed to execute '${method}' on 'FileReader': parameter 1 is not of type 'Blob'.`);
	const s = readerState.get(reader);
	if (s.state === 1) throw new DOMException(`Failed to execute '${method}' on 'FileReader': The object is already busy reading Blobs.`, 'InvalidStateError');
	const bytes = shared.blobBytes(blob), type = blob.type, n = bytes.length;
	const id = ++s.read;
	s.state = 1;
	s.result = null;
	s.error = null;
	const progress = (type, loaded) => new ProgressEvent(type, { lengthComputable: true, loaded, total: n });
	task(() => {
		if (s.read !== id) return;
		api.fireNative(reader, progress('loadstart', 0));
		task(() => {
			if (s.read !== id) return;
			api.fireNative(reader, progress('progress', n));
			if (s.read !== id) return;
			s.state = 2;
			s.result = out(bytes, type);
			api.fireNative(reader, progress('load', n));
			if (s.state !== 1) api.fireNative(reader, progress('loadend', n));
		});
	});
}

const latin1 = b => {
	let out = '';
	for (let i = 0; i < b.length; i += 8192) out += String.fromCharCode.apply(null, b.subarray(i, i + 8192));
	return out;
};

// decodeText decodes b as readAsText does: by its byte order mark if it
// has one, else by the encoding label names, else as UTF-8.
function decodeText(b, label) {
	let enc = 'utf-8';
	if (b[0] === 0xef && b[1] === 0xbb && b[2] === 0xbf) enc = 'utf-8';
	else if (b[0] === 0xff && b[1] === 0xfe) enc = 'utf-16le';
	else if (b[0] === 0xfe && b[1] === 0xff) enc = 'utf-16be';
	else if (label !== undefined) {
		try {
			return new g.TextDecoder(String(label)).decode(b);
		} catch {}
	}
	return new g.TextDecoder(enc).decode(b);
}

// ── XMLHttpRequest ──────────────────────────────────────────────────────


class XMLHttpRequestEventTarget extends EventTarget {
	constructor() {
		const n = below(XMLHttpRequestEventTarget, new.target);
		if (n !== 'XMLHttpRequest') illegal(n);
		super();
	}
}
handlers(XMLHttpRequestEventTarget.prototype, ['loadstart', 'progress', 'abort', 'error', 'load', 'timeout', 'loadend']);
class XMLHttpRequestUpload extends XMLHttpRequestEventTarget {}

const xhrs = S.xhrs ??= new WeakMap();
const types = ['', 'arraybuffer', 'blob', 'document', 'json', 'text'];

// xhrTo moves XMLHttpRequest x to state, telling its listeners with fire.
function xhrTo(x, state, fire = api.fireTrusted) {
	xhrs.get(x).state = state;
	fire(x, new Event('readystatechange'));
}
// xhrRun sends XMLHttpRequest x's request with body bytes of type type
// and takes in the response: an asynchronous request's in a task as it
// comes, if x was not opened again or aborted meanwhile.
function xhrRun(x, bytes, type) {
	const s = xhrs.get(x);
	const args = [s.method, s.url.href, s.headers, bytes, type, 'cors', s.credentials ? 'include' : 'same-origin', 'xmlhttprequest'];
	if (!s.async) {
		xhrTake(x, send(...args));
		return;
	}
	const gen = s.gen;
	if (s.timeout) setTimer(() => {
		if (gen !== s.gen) return;
		s.gen++;
		s.failed = true;
		xhrTo(x, 4, api.fireNative);
		api.fireNative(x, new ProgressEvent('timeout'));
		api.fireNative(x, new ProgressEvent('loadend'));
	}, s.timeout, [], false);
	send(...args, res => { if (gen === s.gen) xhrTake(x, res); });
}
// xhrTake takes in res, the response to XMLHttpRequest x's request, or
// why there is none.
function xhrTake(x, res) {
	const s = xhrs.get(x);
	// An asynchronous request's events come from tasks, with no script
	// running below them.
	const fire = s.async ? api.fireNative : api.fireTrusted;
	if (typeof res === 'string') {
		s.failed = true;
		xhrTo(x, 4, fire);
		if (s.async) {
			fire(x, new ProgressEvent('error'));
			fire(x, new ProgressEvent('loadend'));
		}
		return;
	}
	s.res = res;
	const n = res.body.byteLength;
	if (s.async) {
		xhrTo(x, 2, fire);
		xhrTo(x, 3, fire);
		fire(x, new ProgressEvent('progress', { lengthComputable: true, loaded: n, total: n }));
	}
	xhrTo(x, 4, fire);
	fire(x, new ProgressEvent('load', { lengthComputable: true, loaded: n, total: n }));
	fire(x, new ProgressEvent('loadend', { lengthComputable: true, loaded: n, total: n }));
}
class XMLHttpRequest extends XMLHttpRequestEventTarget {
	constructor() {
		super();
		xhrs.set(this, {
			state: 0, method: 'GET', url: null, async: true, headers: [], res: null, failed: false,
			sent: false, gen: 0, type: '', timeout: 0, credentials: false, mime: null,
			upload: Object.create(XMLHttpRequestUpload.prototype),
		});
	}
	get readyState() { return xhrs.get(this).state; }
	get upload() { return xhrs.get(this).upload; }
	get timeout() { return xhrs.get(this).timeout; }
	set timeout(v) { xhrs.get(this).timeout = v >>> 0; }
	get withCredentials() { return xhrs.get(this).credentials; }
	set withCredentials(v) { xhrs.get(this).credentials = !!v; }
	get responseType() { return xhrs.get(this).type; }
	set responseType(v) {
		const s = xhrs.get(this);
		if (s.state === 3 || s.state === 4)
			throw new DOMException("Failed to set the 'responseType' property on 'XMLHttpRequest': The response type cannot be set if the object's state is LOADING or DONE.", 'InvalidStateError');
		if (types.includes(String(v))) s.type = String(v);
	}
	open(m, url, async = undefined, user = undefined, password = undefined) {
		const s = xhrs.get(this);
		if (arguments.length < 2) throw new TypeError("Failed to execute 'open' on 'XMLHttpRequest': 2 arguments required.");
		s.method = method(m);
		s.url = new g.URL(String(url), h.base());
		s.async = arguments.length < 3 ? true : !!async;
		s.headers = [];
		s.res = null;
		s.failed = s.sent = false;
		s.gen++;
		xhrTo(this, 1);
	}
	setRequestHeader(k, v) {
		const s = xhrs.get(this);
		if (s.state !== 1 || s.sent)
			throw new DOMException("Failed to execute 'setRequestHeader' on 'XMLHttpRequest': The object's state must be OPENED.", 'InvalidStateError');
		s.headers.push([String(k), String(v)]);
	}
	overrideMimeType(m) { xhrs.get(this).mime = String(m); }
	send(body = undefined) {
		const s = xhrs.get(this);
		if (s.state !== 1 || s.sent)
			throw new DOMException("Failed to execute 'send' on 'XMLHttpRequest': The object's state must be OPENED.", 'InvalidStateError');
		if (s.method === 'GET' || s.method === 'HEAD') body = null;
		s.sent = true;
		const gen = s.gen;
		if (!s.async) {
			const { bytes, type } = bodyNow(body);
			xhrRun(this, bytes, type);
			if (s.failed) throw new DOMException(`Failed to execute 'send' on 'XMLHttpRequest': Failed to load '${s.url.href}'.`, 'NetworkError');
			return;
		}
		api.fireTrusted(this, new ProgressEvent('loadstart'));
		bodyOf(body).then(({ bytes, type }) => {
			if (gen === s.gen) xhrRun(this, bytes, type);
		});
	}
	abort() {
		const s = xhrs.get(this);
		s.gen++;
		if (s.state === 1 && s.sent || s.state === 2 || s.state === 3) {
			s.failed = true;
			s.res = null;
			xhrTo(this, 4);
			api.fireTrusted(this, new ProgressEvent('abort'));
			api.fireTrusted(this, new ProgressEvent('loadend'));
		}
		if (s.state === 4) s.state = 0;
		s.sent = false;
	}
	get status() {
		const s = xhrs.get(this);
		return s.res && !s.failed ? s.res.status : 0;
	}
	get statusText() {
		const s = xhrs.get(this);
		return s.res && !s.failed ? s.res.statusText : '';
	}
	get responseURL() {
		const s = xhrs.get(this);
		return s.res ? s.res.url.replace(/#.*$/, '') : '';
	}
	getResponseHeader(k) {
		const s = xhrs.get(this);
		if (!s.res || s.failed) return null;
		k = String(k).toLowerCase();
		const vs = s.res.headers.filter(([n]) => n === k).map(([, v]) => v);
		return vs.length ? vs.join(', ') : null;
	}
	getAllResponseHeaders() {
		const s = xhrs.get(this);
		if (!s.res || s.failed) return '';
		const all = new Map();
		for (const [k, v] of s.res.headers) all.set(k, all.has(k) ? all.get(k) + ', ' + v : v);
		return [...all.keys()].sort().map(k => `${k}: ${all.get(k)}\r\n`).join('');
	}
	get responseText() {
		const s = xhrs.get(this);
		if (s.type !== '' && s.type !== 'text')
			throw new DOMException(`Failed to read the 'responseText' property from 'XMLHttpRequest': The value is only accessible if the object's 'responseType' is '' or 'text' (was '${s.type}').`, 'InvalidStateError');
		if (!s.res || s.failed || s.state < 3) return '';
		return new g.TextDecoder().decode(s.res.body);
	}
	get responseXML() { return null; }
	get response() {
		const s = xhrs.get(this);
		if (s.type === '' || s.type === 'text') return this.responseText;
		if (!s.res || s.failed || s.state !== 4) return null;
		switch (s.type) {
		case 'arraybuffer': return s.res.body.slice(0);
		case 'blob': return new g.Blob([s.res.body], { type: s.mime ?? this.getResponseHeader('content-type') ?? '' });
		case 'json':
			try {
				return JSON.parse(new g.TextDecoder().decode(s.res.body));
			} catch (e) {
				return null;
			}
		}
		return null;
	}
}
handlers(XMLHttpRequest.prototype, ['readystatechange']);
for (const [i, k] of ['UNSENT', 'OPENED', 'HEADERS_RECEIVED', 'LOADING', 'DONE'].entries()) {
	Object.defineProperty(XMLHttpRequest, k, { value: i, enumerable: true });
	Object.defineProperty(XMLHttpRequest.prototype, k, { value: i, enumerable: true });
}
define('XMLHttpRequestEventTarget', XMLHttpRequestEventTarget);
define('XMLHttpRequestUpload', XMLHttpRequestUpload);
define('XMLHttpRequest', XMLHttpRequest);

// ── elements' URLs ──────────────────────────────────────────────────────

// resolved is attribute value v as a URL against the document's base, or
// v itself when it is not one.
function resolved(v) {
	try {
		return new g.URL(v, h.base()).href;
	} catch (e) {
		return v;
	}
}

// The URL attributes of the interfaces that have them, resolved.
for (const [p, cs] of [
	['href', [g.HTMLAnchorElement, g.HTMLAreaElement, g.HTMLBaseElement, g.HTMLLinkElement]],
	['src', [g.HTMLMediaElement, g.HTMLEmbedElement, g.HTMLFrameElement, g.HTMLIFrameElement, g.HTMLImageElement, g.HTMLInputElement, g.HTMLScriptElement, g.HTMLSourceElement, g.HTMLTrackElement]],
	['longDesc', [g.HTMLFrameElement, g.HTMLIFrameElement, g.HTMLImageElement]],
	['lowsrc', [g.HTMLImageElement]],
	['codeBase', [g.HTMLObjectElement]],
	['data', [g.HTMLObjectElement]],
	['action', [g.HTMLFormElement]],
	['formAction', [g.HTMLButtonElement, g.HTMLInputElement]],
	['poster', [g.HTMLVideoElement]],
	['cite', [g.HTMLQuoteElement, g.HTMLModElement]],
])
	for (const c of cs)
		Object.defineProperty(c.prototype, p, accessors({
			get [p]() {
				const v = this.getAttribute(p.toLowerCase());
				if (v === null) return p === 'action' || p === 'formAction' ? document.URL : '';
				return resolved(v);
			},
			set [p](v) { this.setAttribute(p.toLowerCase(), String(v)); },
		}));

const urlParts = ['protocol', 'username', 'password', 'host', 'hostname', 'port', 'pathname', 'search', 'hash'];
for (const c of [g.HTMLAnchorElement, g.HTMLAreaElement]) {
	const proto = c.prototype;
	const parsed = el => {
		try {
			return el.hasAttribute('href') ? new g.URL(el.getAttribute('href'), h.base()) : null;
		} catch (e) {
			return null;
		}
	};
	Object.defineProperty(proto, 'origin', accessors({ get origin() { return parsed(this)?.origin ?? ''; } }));
	for (const k of urlParts)
		Object.defineProperty(proto, k, accessors({
			get [k]() {
				const u = parsed(this);
				return u ? u[k] : k === 'protocol' ? ':' : '';
			},
			set [k](v) {
				const u = parsed(this);
				if (!u) return;
				u[k] = v;
				this.setAttribute('href', u.href);
			},
		}));
	defineAll(proto, { toString() { return this.href; } });
}

// ── canvas ──────────────────────────────────────────────────────────────

defineAll(g.HTMLCanvasElement.prototype, {
	getContext(type, attrs = undefined) {
		if (arguments.length < 1) throw new TypeError("Failed to execute 'getContext' on 'HTMLCanvasElement': 1 argument required, but only 0 present.");
		return load('canvas').getContext(this, String(type), attrs);
	},
	captureStream() { return load('media').captureStream(this, arguments); },
	toDataURL(type = undefined, quality = undefined) { return load('canvas').toDataURL(this, type, quality); },
	transferControlToOffscreen() { return load('canvas').transferControl(this); },
	toBlob(cb, type = undefined, quality = undefined) {
		if (typeof cb !== 'function') throw new TypeError("Failed to execute 'toBlob' on 'HTMLCanvasElement': The callback provided as parameter 1 is not a function.");
		const url = load('canvas').toDataURL(this, type, quality, 'toBlob');
		task(() => {
			if (url === 'data:,') return cb(null);
			const [head, b64] = url.split(',');
			const bin = atob(b64);
			const bytes = new Uint8Array(bin.length);
			for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
			cb(new g.Blob([bytes], { type: head.slice(5, head.indexOf(';')) }));
		});
	},
});
for (const [p, d] of [['width', 300], ['height', 150]])
	Object.defineProperty(g.HTMLCanvasElement.prototype, p, accessors({
		get [p]() {
			const v = parseInt(this.getAttribute(p), 10);
			return v >= 0 ? v : d;
		},
		set [p](v) {
			if (modules.has('canvas') && load('canvas').placeheld(this))
				throw new DOMException(`Failed to set the '${p}' property on 'HTMLCanvasElement': Cannot resize canvas after call to transferControlToOffscreen().`, 'InvalidStateError');
			this.setAttribute(p, String(v >>> 0));
		},
	}));
for (const k of 'width height captureStream getContext toBlob toDataURL transferControlToOffscreen'.split(' ')) {
	const d = Object.getOwnPropertyDescriptor(g.HTMLCanvasElement.prototype, k);
	delete g.HTMLCanvasElement.prototype[k];
	Object.defineProperty(g.HTMLCanvasElement.prototype, k, d);
}

// ── observers ───────────────────────────────────────────────────────────

const H = api.host;
const { wrap, peek, weak, deref, ref, reportError, DOMRect, Element } = api;
const HTML = 'http://www.w3.org/1999/xhtml';
const internal = Symbol();

// readOnly gives class c's prototype getters for fields keys of what its
// instances keep in map.
function readOnly(c, map, keys) {
	for (const k of keys)
		Object.defineProperty(c.prototype, k, accessors({ get [k]() { return map.get(this)[k]; } }));
}

function deliver(o, cb, list) {
	try {
		cb.call(o, list, o);
	} catch (e) {
		reportError(e);
	}
}
// deliverTimed is deliver for observers whose callbacks the rendering
// calls, as scripts of the frame invoker names, their microtasks run as
// each returns.
function deliverTimed(o, cb, list, invoker) {
	const start = H.scriptBegins();
	deliver(o, cb, list);
	H.checkpoint();
	const end = H.scriptEnds(start);
	if (end >= 0) scriptTimed('user-callback', invoker, cb, start, end);
}

const records = S.records ??= new WeakMap();
class MutationRecord {
	constructor(key, r) {
		if (key !== internal) illegal('MutationRecord');
		records.set(this, r);
	}
}
readOnly(MutationRecord, records, ['type', 'target', 'addedNodes', 'removedNodes', 'previousSibling', 'nextSibling',
	'attributeName', 'attributeNamespace', 'oldValue']);

const registered = S.registered ??= new WeakMap(); // node object → Map of observer → options
const mutations = S.mutations ??= new WeakMap();  // observer → its callback, records and targets
let observing = 0;
let pending = [];

class MutationObserver {
	constructor(cb) {
		needs('MutationObserver', 1, arguments.length);
		if (typeof cb !== 'function')
			throw new TypeError("Failed to construct 'MutationObserver': parameter 1 is not of type 'Function'.");
		mutations.set(this, { cb, queue: [], targets: new Set() });
	}
	observe(target, o = {}) {
		const fail = m => { throw new TypeError("Failed to execute 'observe' on 'MutationObserver': " + m); };
		if (!(target instanceof api.Node)) fail("parameter 1 is not of type 'Node'.");
		let { childList, attributes, characterData, subtree, attributeOldValue, characterDataOldValue, attributeFilter } = Object(o);
		if (attributes === undefined && (attributeOldValue !== undefined || attributeFilter !== undefined)) attributes = true;
		if (characterData === undefined && characterDataOldValue !== undefined) characterData = true;
		if (!childList && !attributes && !characterData)
			fail("The options object must set at least one of 'attributes', 'characterData', or 'childList' to true.");
		if (attributeOldValue && !attributes)
			fail("The options object may only set 'attributeOldValue' to true when 'attributes' is true or not present.");
		if (attributeFilter !== undefined && !attributes)
			fail("The options object may only set 'attributeFilter' when 'attributes' is true or not present.");
		if (characterDataOldValue && !characterData)
			fail("The options object may only set 'characterDataOldValue' to true when 'characterData' is true or not present.");
		const opt = {
			childList: !!childList, attributes: !!attributes, characterData: !!characterData, subtree: !!subtree,
			attributeOldValue: !!attributeOldValue, characterDataOldValue: !!characterDataOldValue,
			attributeFilter: attributeFilter === undefined ? null : Array.from(attributeFilter, String),
		};
		let m = registered.get(target);
		if (!m) registered.set(target, m = new Map());
		if (!m.has(this)) {
			observing++;
			mutations.get(this).targets.add(weak(target));
		}
		m.set(this, opt);
	}
	disconnect() {
		const s = mutations.get(this);
		for (const w of s.targets) {
			const t = deref(w);
			if (t && registered.get(t)?.delete(this)) observing--;
		}
		s.targets.clear();
		s.queue = [];
	}
	takeRecords() {
		const s = mutations.get(this);
		const q = s.queue;
		s.queue = [];
		return q;
	}
}

// interested is the observers a mutation of type to node n, of attribute
// name, is for, each with the old value it wants or null, or null if none.
function interested(n, type, name, old, ns = null) {
	let found = null;
	for (let a = n, self = true; a; a = H.parent(a), self = false) {
		const o = peek(a);
		const m = o && registered.get(o);
		if (!m) continue;
		for (const [mo, opt] of m) {
			if (!self && !opt.subtree || !opt[type]) continue;
			if (type === 'attributes' && opt.attributeFilter && (ns !== null || !opt.attributeFilter.includes(name))) continue;
			found ??= new Map();
			if (type === 'attributes' ? opt.attributeOldValue : type === 'characterData' && opt.characterDataOldValue)
				found.set(mo, old);
			else if (!found.has(mo)) found.set(mo, null);
		}
	}
	return found;
}

const none = { addedNodes: [], removedNodes: [], previousSibling: null, nextSibling: null, attributeName: null, attributeNamespace: null };

function record(found, r) {
	if (!pending.length) Promise.resolve().then(notify);
	r = { ...none, ...r };
	for (const [mo, old] of found) {
		mutations.get(mo).queue.push(new MutationRecord(internal, { ...r, oldValue: old }));
		if (!pending.includes(mo)) pending.push(mo);
	}
}

function notify() {
	const list = pending;
	pending = [];
	for (const mo of list) {
		const s = mutations.get(mo);
		const q = s.queue;
		s.queue = [];
		if (q.length) deliver(mo, s.cb, q);
	}
}

const childList = (target, added, removed, prev, next) => ({
	type: 'childList', target: wrap(target), addedNodes: added.map(wrap), removedNodes: removed.map(wrap),
	previousSibling: wrap(prev), nextSibling: wrap(next),
});
const kids = n => H.children(n, false);
const attrName = (n, name) => H.ns(n) === HTML ? name.toLowerCase() : name;

// leaving is the nodes inserting c inserts, and what records their leaving
// where they are, which inserting them does first, if one is wanted.
function leaving(c) {
	if (H.type(c) === 11) {
		const ks = kids(c);
		const f = ks.length && interested(c, 'childList');
		return [ks, f && (() => record(f, childList(c, [], ks, 0, 0)))];
	}
	const p = H.parent(c);
	const f = p && interested(p, 'childList');
	if (!f) return [[c], null];
	const prev = H.prev(c), next = H.next(c);
	return [[c], () => record(f, childList(p, [], [c], prev, next))];
}

const { insert, remove, replace, setText, setInnerHTML, setAttr, removeAttr, setAttrNS, removeAttrNS } = H;
// attrChange records, if wanted, the change to element n's attribute
// local in namespace ns, empty for none, that change makes.
function attrChange(n, ns, local, change) {
	const old = H.getAttrNS(n, ns, local);
	ns ||= null;
	const f = interested(n, 'attributes', local, old, ns);
	change();
	if (f) record(f, { type: 'attributes', target: wrap(n), attributeName: local, attributeNamespace: ns });
}
Object.assign(H, {
	insert(p, c, before) {
		if (!observing) return insert(p, c, before);
		const [ks, left] = leaving(c);
		const f = interested(p, 'childList');
		insert(p, c, before);
		if (left) left();
		if (f && ks.length) record(f, childList(p, ks, [], H.prev(ks[0]), H.next(ks[ks.length - 1])));
	},
	remove(p, c) {
		const f = observing && interested(p, 'childList');
		if (!f) return remove(p, c);
		const prev = H.prev(c), next = H.next(c);
		remove(p, c);
		record(f, childList(p, [], [c], prev, next));
	},
	replace(p, c, old) {
		if (!observing) return replace(p, c, old);
		const f = interested(p, 'childList');
		let prev = H.prev(old), next = H.next(old);
		if (prev === c) prev = H.prev(c);
		if (next === c) next = H.next(c);
		const [ks, left] = c === old ? [[c], null] : leaving(c);
		replace(p, c, old);
		if (left) left();
		if (f) record(f, childList(p, ks, [old], prev, next));
	},
	setText(n, s) {
		if (!observing) return setText(n, s);
		const t = H.type(n);
		if (t === 3 || t === 4 || t === 7 || t === 8) {
			const f = interested(n, 'characterData', null, H.text(n));
			setText(n, s);
			if (f) record(f, { type: 'characterData', target: wrap(n) });
			return;
		}
		const f = interested(n, 'childList');
		if (!f) return setText(n, s);
		const removed = kids(n);
		setText(n, s);
		const added = kids(n);
		if (removed.length || added.length) record(f, childList(n, added, removed, 0, 0));
	},
	setInnerHTML(n, s, run, shadows) {
		if (!observing) return setInnerHTML(n, s, run, shadows);
		const t = H.local(n) === 'template' && H.ns(n) === HTML ? H.content(n) : n;
		const f = interested(t, 'childList');
		if (!f) return setInnerHTML(n, s, run, shadows);
		const removed = kids(t);
		setInnerHTML(n, s, run, shadows);
		const added = kids(t);
		if (removed.length || added.length) record(f, childList(t, added, removed, 0, 0));
	},
	setAttr(n, name, v) {
		if (!observing) return setAttr(n, name, v);
		const at = H.attrAt(n, name);
		attrChange(n, at?.[0] ?? '', at ? at[2] : attrName(n, name), () => setAttr(n, name, v));
	},
	removeAttr(n, name) {
		const at = observing && H.attrAt(n, name);
		if (!at) return removeAttr(n, name);
		attrChange(n, at[0] ?? '', at[2], () => removeAttr(n, name));
	},
	setAttrNS(n, ns, prefix, local, v) {
		if (!observing) return setAttrNS(n, ns, prefix, local, v);
		attrChange(n, ns, local, () => setAttrNS(n, ns, prefix, local, v));
	},
	removeAttrNS(n, ns, local) {
		if (!observing || H.getAttrNS(n, ns, local) === null) return removeAttrNS(n, ns, local);
		attrChange(n, ns, local, () => removeAttrNS(n, ns, local));
	},
});

define('MutationObserver', MutationObserver);
define('WebKitMutationObserver', MutationObserver);
define('MutationRecord', MutationRecord);

// ── images ──────────────────────────────────────────────────────────────

// An image element loads when its src or srcset changes, the parser makes
// it with one, or it leaves a template's contents for an element:
// its load or error event fires as a task once it is decoded, waiting for
// its file if it is on its way, and its natural size is the decoded
// image's. Its current URL is the one it loads, from when it starts to,
// resolved against the base URL then: till then the page knows it is
// pending.
const images = S.images ??= new WeakMap();
const imagePoll = 30;
// whenArrived runs fn, waiting for a resource on its way, once as soon as
// the browser has one it was fetching, or imagePoll later if it says none.
const arrivalWaits = new Map();
function whenArrived(fn) {
	const id = setTimer(() => { arrivalWaits.delete(id); fn(); }, imagePoll, [], false);
	arrivalWaits.set(id, fn);
}
function resourcesArrived() {
	for (const [id, fn] of arrivalWaits) {
		clearTimer(id);
		task(fn);
	}
	arrivalWaits.clear();
}
// delaying are the image elements and style sheet links on their way, of
// the documents of all the page's windows, which delay the load event of
// the document, as the HTML standard has them do, and so of the documents
// of the windows above it. own asks of this window's document alone.
const delaying = S.delaying ??= new Set();
api.onLoadDelay(own => own ? [...delaying].some(el => el.ownerDocument === document) : delaying.size > 0);
const imageURL = el => el.hasAttribute('src') || el.hasAttribute('srcset') ? H.imageURL(api.ref(el)) : '';
const imageSize = el => {
	let st = images.get(el);
	if (!st) images.set(el, st = { size: undefined, pending: false, url: imageURL(el) });
	if (st.size === undefined) {
		const size = el.hasAttribute('src') || el.hasAttribute('srcset') ? h.cvImageSize('image', api.ref(el)) : null;
		if (size === 'pending') return null;
		st.size = size;
	}
	return st.size;
};
function imageChanged(el) {
	const st = { size: undefined, pending: true, url: '' };
	images.set(el, st);
	delaying.add(el);
	H.imagePending(api.ref(el), true);
	let resolved = false;
	const settle = () => {
		if (images.get(el) !== st) return;
		st.url ||= imageURL(el);
		if (!resolved) {
			resolved = true;
			H.imagePending(api.ref(el), false);
		}
		if (!el.hasAttribute('src') && !el.hasAttribute('srcset')) {
			st.pending = false;
			delaying.delete(el);
			h.undelayed();
			return;
		}
		const size = imageSize(el);
		if (st.size === undefined) {
			whenArrived(settle);
			return;
		}
		st.pending = false;
		delaying.delete(el);
		api.fireNative(el, new Event(size ? 'load' : 'error'));
		h.undelayed();
	};
	task(settle);
}
api.onFiles((input, files) => H.setFiles(api.ref(input), files.map(f => [f.name, f.type, shared.blobBytes(f), f.lastModified, f.webkitRelativePath])));
api.setFileOf(([name, type, data, modified, path]) => {
	const f = new (load('blob').File)([data], name, { type, lastModified: modified });
	if (path) shared.relativePath(f, path);
	return f;
});
api.onFaceValue((el, entries, list, vec) => H.setFormValue(api.ref(el),
	entries && entries.map(([k, v]) => typeof v === 'string' ? [k, v] : [k, v.name, v.type, shared.blobBytes(v), v.lastModified]), list, vec));
// Media elements are told of the source elements put in them and taken
// out, and of their own leaving the document, which pauses them.
{
	const { insert, remove, replace, setInnerHTML } = H;
	const isLocal = (r, ...names) => H.type(r) === 1 && H.ns(r) === HTML && names.includes(H.local(r));
	const isMedia = r => isLocal(r, 'video', 'audio');
	const put = (p, c) => {
		const ks = H.type(c) === 11 ? H.children(c, false) : [c];
		return () => {
			if (isMedia(p))
				for (const k of ks) {
					if (isLocal(k, 'source')) load('playback').members.sourceAdded(wrap(p), wrap(k));
					else if (isLocal(k, 'track')) trackAdded(k);
				}
			if (!modules.has('playback')) return;
			const m = load('playback').members;
			for (const k of ks) if (isMedia(k) && m.known(wrap(k)) && H.connected(k)) m.connected(wrap(k));
		};
	};
	const trackAdded = k => {
		load('tracks');
		shared.trackMembers.inserted(wrap(k));
	};
	const taken = (p, c) => {
		if (!modules.has('playback')) return;
		const m = load('playback').members;
		if (isMedia(p) && isLocal(c, 'source')) m.sourceRemoved(wrap(p), wrap(c));
		if (isMedia(p) && isLocal(c, 'track') && modules.has('tracks')) shared.trackMembers.taken(wrap(p), wrap(c));
		m.removed();
	};
	Object.assign(H, {
		insert(p, c, before) {
			const after = put(p, c);
			const from = H.parent(c);
			if (from) taken(from, c);
			insert(p, c, before);
			after();
		},
		remove(p, c) {
			taken(p, c);
			remove(p, c);
		},
		replace(p, c, old) {
			const after = put(p, c);
			taken(p, old);
			replace(p, c, old);
			after();
		},
		setInnerHTML(n, v, run, shadows) {
			const media = isMedia(n);
			if (media && modules.has('playback')) for (const k of H.children(n, false)) taken(n, k);
			setInnerHTML(n, v, run, shadows);
			if (media)
				for (const k of H.children(n, false)) {
					if (isLocal(k, 'source')) load('playback').members.sourceAdded(wrap(n), wrap(k));
					else if (isLocal(k, 'track')) trackAdded(k);
				}
		},
	});
}
shared.delaying = delaying;
api.onMedia(el => load('playback').members.parsed(el));
api.onImage(el => {
	if (!images.has(el) && (el.hasAttribute('src') || el.hasAttribute('srcset'))) imageChanged(el);
});
// A style sheet link loads when it is put in the document or its href or
// rel changes: its load or error event fires as a task once the sheet is
// fetched, and its sheet is there as soon as it is.
const links = S.links ??= new WeakMap();
function linkChanged(el) {
	const st = { loaded: false, sheet: null };
	links.set(el, st);
	delaying.add(el);
	const settle = () => {
		if (links.get(el) !== st) return;
		if (!H.connected(api.ref(el))) {
			delaying.delete(el);
			return void h.undelayed();
		}
		const r = H.linkSheet(api.ref(el));
		if (r === 'pending') return whenArrived(settle);
		delaying.delete(el);
		if (r !== null) {
			st.loaded = r;
			api.fireNative(el, new Event(r ? 'load' : 'error'));
		}
		h.undelayed();
	};
	task(settle);
}
api.onLink(el => { linkChanged(el); hintChanged(el); });

// A link hint fetches what it names as it is put in the document or its
// href or rel changes (Blink's PreloadHelper), a prefetch once the
// window's load event has fired; none delays that event, as Blink's
// Resource::ShouldBlockLoadEvent has it. Its load or error event fires as
// a task once it is fetched. A few seconds after the load event, each
// preload no fetch used is warned of.
const hints = S.hints ??= new WeakMap();
function hintChanged(el) {
	const hint = H.linkHint(api.ref(el));
	if (!hint) return void hints.delete(el);
	const st = {};
	hints.set(el, st);
	if (hint === 'preload') watchPreloads();
	if (hint === 'failed') return void task(() => { if (hints.get(el) === st) api.fireNative(el, new Event('error')); });
	const settle = () => {
		if (hints.get(el) !== st || !H.connected(api.ref(el))) return;
		const r = H.fetchHint(api.ref(el), hint);
		if (r === 'pending') return whenArrived(settle);
		api.fireNative(el, new Event(r ? 'load' : 'error'));
	};
	if (hint !== 'prefetch' || g.document.readyState === 'complete') task(settle);
	else g.addEventListener('load', () => task(settle), { once: true });
}
// watchPreloads has the preloads no fetch used warned of 3 s after the
// window's load event, once a page has a link preload.
let preloadsWatched = false, loadedAt = -1;
g.addEventListener('load', () => {
	loadedAt = g.performance.now();
	if (preloadsWatched) warnUnused(3000);
}, { once: true });
function watchPreloads() {
	if (preloadsWatched) return;
	preloadsWatched = true;
	if (loadedAt >= 0) warnUnused(Math.max(0, 3000 - (g.performance.now() - loadedAt)));
}
function warnUnused(after) {
	setTimer(() => {
		for (const u of H.unusedPreloads().split('\0')) {
			if (u) H.console('warn', `The resource ${u} was preloaded using link preload but not used within a few seconds from the window's load event. Please make sure it has an appropriate \`as\` value and it is preloaded intentionally.`);
		}
	}, after, [], false);
}
Object.defineProperty(g.HTMLLinkElement.prototype, 'sheet', accessors({
	get sheet() {
		const st = links.get(this);
		if (!st || !H.connected(api.ref(this))) return null;
		st.loaded ||= H.linkSheet(api.ref(this)) === true;
		return st.loaded ? ownSheet(this) : null;
	},
}));

// The sheets of the document's <style> elements and loaded style sheet
// links, which document.styleSheets lists in tree order. An element's
// sheet is made again, as Chrome makes it, when its text or href changes
// or it leaves the document with its rules changed; the old one keeps
// its rules and loses its owner. sheetSources has the source each sheet
// was made from, as the Go side numbers it, and so the sheets not
// constructed.
const sheetOwners = S.sheetOwners ??= new WeakMap(); // sheet → its <style> or <link>
const ownSheets = S.ownSheets ??= new WeakMap(); // <style> or <link> → its sheet
const sheetSources = S.sheetSources ??= new WeakMap();
const sheetDisabled = S.sheetDisabled ??= new WeakMap();
const constructedIn = S.constructedIn ??= new WeakMap(); // constructed sheet → its document

function ownSheet(el) {
	const src = H.sheetSource(api.ref(el));
	let s = ownSheets.get(el);
	if (!s || sheetSources.get(s) !== src) {
		if (s) sheetOwners.delete(s);
		s = new g.CSSStyleSheet();
		constructedIn.delete(s);
		ownSheets.set(el, s);
		sheetOwners.set(s, el);
		sheetSources.set(s, src);
	}
	return s;
}
const cssStyle = el => {
	const t = el.getAttribute('type');
	return t === null || t.trim() === '' || t.trim().toLowerCase() === 'text/css';
};
for (const c of [g.HTMLStyleElement, g.SVGStyleElement]) {
	if (!c) continue;
	Object.defineProperty(c.prototype, 'sheet', accessors({ get sheet() { return this.isConnected && cssStyle(this) ? ownSheet(this) : null; } }));
	Object.defineProperty(c.prototype, 'disabled', accessors({
		get disabled() { return this.sheet?.disabled ?? false; },
		set disabled(v) {
			const s = this.sheet;
			if (s) s.disabled = v;
		},
	}));
}

// mediaQueries is the queries of media query list text, each as Chrome
// serializes it.
function mediaQueries(text) {
	const out = [];
	let depth = 0, start = 0;
	for (let i = 0; i <= text.length; i++) {
		const c = text[i];
		if (c === '(') depth++;
		else if (c === ')') depth--;
		else if (i === text.length || c === ',' && depth <= 0) {
			out.push(text.slice(start, i));
			start = i + 1;
		}
	}
	return out.map(q => q.replace(/\/\*[\s\S]*?\*\//g, ' ').replace(/\s+/g, ' ').trim().toLowerCase()
		.replace(/\(\s*/g, '(').replace(/\s*\)/g, ')').replace(/\s*:\s*/g, ': ')
		.replace(/(: )([+-]?(?:\d+\.?\d*|\.\d+))(?=[a-z%]*\))/g, (_, p, n) => p + Number(n))).filter(Boolean);
}
// A MediaList is the queries of a media attribute or rule; changed, if
// given, is told of each change scripts make to them.
const mediaItems = S.mediaItems ??= new WeakMap(); // MediaList → {items, changed}
const mediaOf = l => mediaItems.get(l) ?? (() => { throw new TypeError('Illegal invocation'); })();
function setMedia(l, items) {
	const m = mediaItems.get(l);
	for (let i = items.length; i < m.items.length; i++) delete l[i];
	m.items = items;
	items.forEach((q, i) => Object.defineProperty(l, i, { enumerable: true, configurable: true, value: q }));
}
class MediaList {
	constructor(t, text, changed = undefined) {
		if (t !== made) illegal('MediaList');
		mediaItems.set(this, { items: [], changed });
		setMedia(this, mediaQueries(text));
	}
	get mediaText() { return mediaOf(this).items.join(', '); }
	set mediaText(v) {
		setMedia(this, mediaQueries(v === null ? '' : String(v)));
		mediaOf(this).changed?.();
	}
	get length() { return mediaOf(this).items.length; }
	item(i) { return mediaOf(this).items[i >>> 0] ?? null; }
	appendMedium(m) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'appendMedium' on 'MediaList': 1 argument required, but only 0 present.");
		const q = mediaQueries(String(m));
		if (q.length !== 1 || mediaOf(this).items.includes(q[0])) return;
		setMedia(this, [...mediaOf(this).items, q[0]]);
		mediaOf(this).changed?.();
	}
	deleteMedium(m) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'deleteMedium' on 'MediaList': 1 argument required, but only 0 present.");
		const q = mediaQueries(String(m));
		const i = q.length === 1 ? mediaOf(this).items.indexOf(q[0]) : -1;
		if (i < 0) throw new DOMException(`Failed to execute 'deleteMedium' on 'MediaList': Failed to delete '${m}'.`, 'NotFoundError');
		setMedia(this, mediaOf(this).items.filter((_, j) => j !== i));
		mediaOf(this).changed?.();
	}
	toString() { return this.mediaText; }
}
const ownerMedia = S.ownerMedia ??= new WeakMap(); // sheet → its MediaList
defineAll(g.StyleSheet.prototype, {
	get ownerNode() {
		const o = sheetOwners.get(this);
		return o && o.isConnected && H.sheetSource(api.ref(o)) === sheetSources.get(this) ? o : null;
	},
	get href() {
		const o = sheetOwners.get(this);
		return o?.localName === 'link' ? H.sheetURL(api.ref(o)) || o.href : load('cssom').hrefOf(this);
	},
	get title() { return sheetOwners.get(this)?.getAttribute('title') ?? null; },
	get media() {
		let m = ownerMedia.get(this);
		if (!m) {
			const o = sheetOwners.get(this);
			if (!o) return load('cssom').mediaOf(this);
			ownerMedia.set(this, m = new MediaList(made, o.getAttribute('media') ?? ''));
		}
		return m;
	},
	get parentStyleSheet() { return load('cssom').parentOf(this); },
	get disabled() { return sheetDisabled.get(this) ?? false; },
	set disabled(v) { load('cssom').setDisabled(this, !!v); },
});
defineAll(g.CSSStyleSheet.prototype, {
	get ownerRule() { return load('cssom').ownerRuleOf(this); },
	get cssRules() { return load('cssom').cssRules(this, 'cssRules'); },
	get rules() { return load('cssom').cssRules(this, 'rules'); },
	insertRule(rule, index = 0) { return load('cssom').insertRule(this, arguments); },
	deleteRule(index) { return load('cssom').deleteRule(this, arguments); },
	addRule(selector = undefined, style = undefined, index = undefined) { return load('cssom').addRule(this, arguments); },
	removeRule(index = undefined) { return load('cssom').deleteRule(this, [index ?? 0], 'removeRule'); },
	replace(text) { return load('cssom').replace(this, arguments); },
	replaceSync(text) { return load('cssom').replaceSync(this, arguments); },
});
// A document's or shadow root's styleSheets is the same StyleSheetList
// while it lives, as Chrome keeps it, its sheets those it has as of when
// it was last asked for.
let setSheets;
class StyleSheetList {
	#n = 0;
	static {
		setSheets = (l, sheets) => {
			for (let i = sheets.length; i < l.#n; i++) delete l[i];
			sheets.forEach((s, i) => Object.defineProperty(l, i, { enumerable: true, configurable: true, value: s }));
			l.#n = sheets.length;
		};
	}
	constructor(t) { if (t !== made) illegal('StyleSheetList'); }
	get length() { return this.#n; }
	item(i) { return this[i >>> 0] ?? null; }
}
const sheetLists = new WeakMap();
const styleSheets = {
	get styleSheets() {
		const out = [];
		for (const el of this.querySelectorAll('style, link')) {
			const s = el.sheet;
			if (s) out.push(s);
		}
		let l = sheetLists.get(this);
		if (!l) sheetLists.set(this, l = new StyleSheetList(made));
		setSheets(l, out);
		return l;
	},
};
for (const c of [MediaList, StyleSheetList])
	Object.defineProperty(c.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
for (const C of [g.Document, g.ShadowRoot]) Object.defineProperty(C.prototype, 'styleSheets', accessors(styleSheets));
define('StyleSheetList', StyleSheetList);
define('MediaList', MediaList);
shared.cssom = { made, sheetOwners, sheetSources, sheetDisabled, MediaList, mediaQueries };

// A document's or shadow root's adoptedStyleSheets is an observable array:
// what a script puts in it, as a whole or an index at a time, must be a
// sheet constructed for its document, and the page is given its sheets by
// the numbers sheetIds gives them.
const sheetIds = S.sheetIds ??= new WeakMap();
const adoptedLists = S.adoptedLists ??= new WeakMap(); // document or shadow root → its array
const isSheet = v => constructedIn.has(v) || sheetOwners.has(v) || sheetSources.has(v);
function adoptable(o, v, pre) {
	if (!isSheet(v)) throw new TypeError(`${pre}Failed to convert value to 'CSSStyleSheet'.`);
	const d = constructedIn.get(v);
	if (d === undefined) throw new DOMException(`${pre}Can't adopt non-constructed stylesheets.`, 'NotAllowedError');
	if (d !== (o.nodeType === 9 ? o : o.ownerDocument)) throw new DOMException(`${pre}Sharing constructed stylesheets in multiple documents is not allowed`, 'NotAllowedError');
}
const arrayIndex = k => {
	if (typeof k !== 'string') return -1;
	const n = +k >>> 0;
	return String(n) === k && n !== 4294967295 ? n : -1;
};
function adoptedOf(o) {
	let a = adoptedLists.get(o);
	if (a) return a;
	const list = [];
	const sync = () => {
		const ids = list.map(s => {
			let id = sheetIds.get(s);
			if (id === undefined) sheetIds.set(s, id = S.sheetSeq = (S.sheetSeq ?? 0) + 1);
			return id;
		});
		for (const id of H.adoptedSet(api.ref(o), ids.join(',')))
			load('cssom').pushConstructed(list[ids.indexOf(id)]);
	};
	const setIndex = (i, v) => {
		if (i > list.length) return false;
		adoptable(o, v, '');
		list[i] = v;
		sync();
		return true;
	};
	const setLength = v => {
		const n = v >>> 0;
		if (n !== +v) throw new RangeError('Invalid array length');
		if (n > list.length) return false;
		if (n < list.length) {
			list.length = n;
			sync();
		}
		return true;
	};
	const accessor = d => 'get' in d || 'set' in d;
	const proxy = new Proxy(list, {
		set(t, k, v, r) {
			if (k === 'length') return setLength(v);
			const i = arrayIndex(k);
			return i < 0 ? Reflect.set(t, k, v, r) : setIndex(i, v);
		},
		defineProperty(t, k, d) {
			if (k === 'length') {
				if (accessor(d) || d.configurable || d.enumerable || d.writable === false) return false;
				return 'value' in d ? setLength(d.value) : true;
			}
			const i = arrayIndex(k);
			if (i < 0) return Reflect.defineProperty(t, k, d);
			if (accessor(d) || d.configurable === false || d.enumerable === false || d.writable === false) return false;
			return 'value' in d ? setIndex(i, d.value) : true;
		},
		deleteProperty(t, k) {
			if (k === 'length') return false;
			const i = arrayIndex(k);
			if (i < 0) return Reflect.deleteProperty(t, k);
			if (i !== list.length - 1) return false;
			list.length--;
			sync();
			return true;
		},
	});
	adoptedLists.set(o, a = { proxy, list, sync });
	return a;
}
for (const [C, iface] of [[g.Document, 'Document'], [g.ShadowRoot, 'ShadowRoot']])
	Object.defineProperty(C.prototype, 'adoptedStyleSheets', accessors({
		get adoptedStyleSheets() { return adoptedOf(this).proxy; },
		set adoptedStyleSheets(v) {
			const pre = `Failed to set the 'adoptedStyleSheets' property on '${iface}': `;
			if (v === null || typeof v !== 'object' && typeof v !== 'function' || v[Symbol.iterator] == null)
				throw new TypeError(`${pre}The provided value cannot be converted to a sequence.`);
			const items = [];
			for (const s of v) {
				if (!isSheet(s)) throw new TypeError(`${pre}Failed to convert value to 'CSSStyleSheet'.`);
				items.push(s);
			}
			for (const s of items) adoptable(this, s, pre);
			const a = adoptedOf(this);
			a.list.length = 0;
			a.list.push(...items);
			a.sync();
		},
	}));
for (const c of [g.HTMLLinkElement, g.HTMLStyleElement, g.HTMLSourceElement])
	Object.defineProperty(c.prototype, 'media', accessors({
		get media() { return this.getAttribute('media') ?? ''; },
		set media(v) { this.setAttribute('media', v); },
	}));

defineAll(g.HTMLImageElement.prototype, {
	get naturalWidth() { return imageSize(this)?.[0] ?? 0; },
	get naturalHeight() { return imageSize(this)?.[1] ?? 0; },
	// An img with an empty src and no srcset is complete at once, as the
	// HTML standard's complete getter has it.
	get complete() { return !images.get(this)?.pending || !this.hasAttribute('srcset') && this.getAttribute('src') === ''; },
	get currentSrc() { return images.get(this)?.url ?? ''; },
	decode() {
		return new Promise((resolve, reject) => {
			const check = () => {
				const size = imageSize(this);
				if (images.get(this).size === undefined) return whenArrived(check);
				size ? resolve() : reject(new DOMException('The source image cannot be decoded.', 'EncodingError'));
			};
			task(check);
		});
	},
});
define('Image', function Image(width, height) {
	if (!new.target) throw new TypeError("Failed to construct 'Image': Please use the 'new' operator, this DOM object constructor cannot be called as a function.");
	const el = document.createElement('img');
	if (width !== undefined) el.setAttribute('width', String(width >>> 0));
	if (height !== undefined) el.setAttribute('height', String(height >>> 0));
	return el;
});
Object.defineProperty(g.Image, 'prototype', { value: g.HTMLImageElement.prototype, writable: false });
{
	const set = H.setAttr, remove = H.removeAttr;
	// A change of the state of an img's crossorigin attribute is one of
	// its relevant mutations, as HTMLImageElement::ParseAttribute has it.
	const corsState = v => v === null ? 0 : v.toLowerCase() === 'use-credentials' ? 2 : 1;
	const before = (n, name) => name.length === 11 && name.toLowerCase() === 'crossorigin' ? H.getAttr(n, name) : null;
	const changed = (n, name, old) => {
		if (H.ns(n) !== HTML) return;
		const local = H.local(n);
		name = name.toLowerCase();
		if (local === 'img' && (name === 'src' || name === 'srcset' || name === 'crossorigin' && corsState(old) !== corsState(H.getAttr(n, name))))
			imageChanged(wrap(n));
		else if (local === 'link' && (name === 'href' || name === 'rel') && H.connected(n)) {
			linkChanged(wrap(n));
			hintChanged(wrap(n));
		}
		else if (local === 'canvas' && (name === 'width' || name === 'height')) {
			// One drawn on by the host only, with no context of the
			// script's, is given its new size too.
			if (modules.has('canvas')) load('canvas').resized(wrap(n));
			else h.cvResize(n);
		}
		else if (local === 'track' && name === 'src' && modules.has('tracks')) shared.trackMembers.srcChanged(wrap(n));
		else if ((local === 'video' || local === 'audio') && (name === 'src' && H.getAttr(n, name) !== null || name === 'preload')) {
			const m = load('playback').members;
			if (name === 'src') m.srcChanged(wrap(n));
			else if (m.known(wrap(n))) m.preloadChanged(wrap(n));
		}
	};
	H.setAttr = (n, name, v) => {
		const old = before(n, name);
		set(n, name, v);
		changed(n, name, old);
	};
	H.removeAttr = (n, name) => {
		const old = before(n, name);
		remove(n, name);
		changed(n, name, old);
	};
}

// ── boxes ───────────────────────────────────────────────────────────────

const px = (n, p) => parseFloat(H.computed(n, p)) || 0;

function box(n) {
	const b = H.bounds(n);
	return b && { x: b[0], y: b[1], w: b[2], h: b[3] };
}

// inner is box b of element n without its borders.
function inner(n, b) {
	const l = px(n, 'border-left-width'), t = px(n, 'border-top-width');
	return {
		x: b.x + l, y: b.y + t,
		w: Math.max(0, b.w - l - px(n, 'border-right-width')),
		h: Math.max(0, b.h - t - px(n, 'border-bottom-width')),
	};
}

function overlap(a, b) {
	const x = Math.max(a.x, b.x), y = Math.max(a.y, b.y);
	const r = Math.min(a.x + a.w, b.x + b.w), btm = Math.min(a.y + a.h, b.y + b.h);
	return r < x || btm < y ? null : { x, y, w: r - x, h: btm - y };
}

const clips = n => H.computed(n, 'overflow-x') !== 'visible' || H.computed(n, 'overflow-y') !== 'visible';
const rect = b => b ? new DOMRect(b.x, b.y, b.w, b.h) : new DOMRect();

function depth(n) {
	let d = 0;
	for (let a = H.parent(n); a; a = H.parent(a)) d++;
	return d;
}

// ── intersection observers ──────────────────────────────────────────────

const intersectionEntries = S.intersectionEntries ??= new WeakMap();
class IntersectionObserverEntry {
	constructor(key, e) {
		if (key !== internal) illegal('IntersectionObserverEntry');
		intersectionEntries.set(this, e);
	}
	get isVisible() { return false; }
}
readOnly(IntersectionObserverEntry, intersectionEntries, ['time', 'rootBounds', 'boundingClientRect', 'intersectionRect',
	'isIntersecting', 'intersectionRatio', 'target']);

// margins parses the four sides of a rootMargin, each [value, percent].
function margins(s) {
	const parts = String(s).trim().split(/\s+/).filter(Boolean);
	if (!parts.length) parts.push('0px');
	const sides = parts.map(p => {
		const m = /^(-?(?:\d+\.?\d*|\.\d+))(px|%)?$/.exec(p);
		if (!m || !m[2] && +m[1] !== 0)
			throw new DOMException("Failed to construct 'IntersectionObserver': rootMargin must be specified in pixels or percent.", 'SyntaxError');
		return [+m[1], m[2] === '%'];
	});
	if (sides.length > 4)
		throw new DOMException("Failed to construct 'IntersectionObserver': Extra text found at the end of rootMargin.", 'SyntaxError');
	const [t, r = t, b = t, l = r] = sides;
	return [t, r, b, l];
}

function grow(b, m) {
	const side = ([v, pct], len) => pct ? v * len / 100 : v;
	const t = side(m[0], b.h), r = side(m[1], b.w), btm = side(m[2], b.h), l = side(m[3], b.w);
	return { x: b.x - l, y: b.y - t, w: Math.max(0, b.w + l + r), h: Math.max(0, b.h + t + btm) };
}

const intersectionObservers = S.intersectionObservers ??= new WeakMap();
const intersecting = S.intersecting ??= new Set(); // observers with targets, in the order they got them

class IntersectionObserver {
	constructor(cb, o = {}) {
		needs('IntersectionObserver', 1, arguments.length);
		if (typeof cb !== 'function')
			throw new TypeError("Failed to construct 'IntersectionObserver': parameter 1 is not of type 'Function'.");
		let { root = null, rootMargin = '0px', threshold = 0 } = Object(o);
		if (root !== null && !(root instanceof Element) && !(root instanceof api.Node && root.nodeType === 9))
			throw new TypeError("Failed to construct 'IntersectionObserver': Failed to read the 'root' property from 'IntersectionObserverInit': The provided value is not of type '(Document or Element)'.");
		const thresholds = (typeof threshold === 'object' && threshold !== null ? Array.from(threshold) : [threshold]).map(Number);
		if (thresholds.some(t => !(t >= 0 && t <= 1)))
			throw new RangeError("Failed to construct 'IntersectionObserver': Threshold values must be numbers between 0 and 1");
		thresholds.sort((a, b) => a - b);
		if (!thresholds.length) thresholds.push(0);
		intersectionObservers.set(this, { cb, root, margin: margins(rootMargin), thresholds, targets: new Set(), queue: [] });
	}
	get root() { return intersectionObservers.get(this).root; }
	get rootMargin() { return intersectionObservers.get(this).margin.map(([v, pct]) => v + (pct ? '%' : 'px')).join(' '); }
	get thresholds() { return Object.freeze([...intersectionObservers.get(this).thresholds]); }
	get delay() { return 0; }
	get trackVisibility() { return false; }
	observe(t) {
		if (!(t instanceof Element))
			throw new TypeError("Failed to execute 'observe' on 'IntersectionObserver': parameter 1 is not of type 'Element'.");
		const s = intersectionObservers.get(this);
		for (const o of s.targets) if (deref(o.w) === t) return;
		s.targets.add({ w: weak(t), index: -1 });
		intersecting.add(this);
		H.wantFrame();
	}
	unobserve(t) {
		const s = intersectionObservers.get(this);
		for (const o of s.targets) if (deref(o.w) === t) s.targets.delete(o);
		if (!s.targets.size) intersecting.delete(this);
	}
	disconnect() {
		intersectionObservers.get(this).targets.clear();
		intersecting.delete(this);
	}
	takeRecords() {
		const s = intersectionObservers.get(this);
		const q = s.queue;
		s.queue = [];
		return q;
	}
}

shared.IntersectionObserver = IntersectionObserver;
function intersections() {
	const now = H.now();
	for (const io of [...intersecting]) {
		const s = intersectionObservers.get(io);
		const root = s.root && s.root.nodeType === 1 ? ref(s.root) : 0;
		let bounds = { x: 0, y: 0, w: g.innerWidth, h: g.innerHeight };
		if (root) {
			const b = box(root);
			bounds = b && (clips(root) ? inner(root, b) : b);
		}
		if (bounds) bounds = grow(bounds, s.margin);
		for (const o of s.targets) {
			const el = deref(o.w);
			if (!el) {
				s.targets.delete(o);
				continue;
			}
			const n = ref(el);
			const b = box(n);
			let in_ = b && bounds && (root ? root !== n && H.contains(root, n) : H.connected(n)) ? b : null;
			for (let a = in_ && H.parent(n); a && a !== root && in_ && H.type(a) === 1; a = H.parent(a)) {
				const name = H.local(a);
				if (name === 'body' || name === 'html' || !clips(a)) continue;
				const ab = box(a);
				in_ = ab && overlap(in_, inner(a, ab));
			}
			if (in_) in_ = overlap(in_, bounds);
			const area = b ? b.w * b.h : 0;
			const ratio = !in_ ? 0 : area > 0 ? Math.min(1, in_.w * in_.h / area) : 1;
			let index = 0;
			if (in_) {
				index = s.thresholds.findIndex(t => t > ratio);
				if (index < 0) index = s.thresholds.length;
			}
			if (index === o.index) continue;
			o.index = index;
			s.queue.push(new IntersectionObserverEntry(internal, {
				time: now, rootBounds: bounds ? rect(bounds) : null, boundingClientRect: rect(b), intersectionRect: rect(in_),
				isIntersecting: !!in_, intersectionRatio: ratio, target: el,
			}));
		}
		if (!s.targets.size) intersecting.delete(io);
		if (s.queue.length && !notifying.size) task(notifyIntersections);
		if (s.queue.length) notifying.add(io);
	}
}

// notifying holds the observers with entries to give, which a task the
// rendering queues gives them.
const notifying = new Set();
function notifyIntersections() {
	const os = [...notifying];
	notifying.clear();
	for (const io of os) {
		const s = intersectionObservers.get(io);
		if (s.queue.length) deliverTimed(io, s.cb, io.takeRecords(), 'IntersectionObserverCallback');
	}
}

define('IntersectionObserver', IntersectionObserver);
define('IntersectionObserverEntry', IntersectionObserverEntry);

// ── resize observers ────────────────────────────────────────────────────

const sizes = S.sizes ??= new WeakMap();
class ResizeObserverSize {
	constructor(key, inline, block) {
		if (key !== internal) illegal('ResizeObserverSize');
		sizes.set(this, { inlineSize: inline, blockSize: block });
	}
}
readOnly(ResizeObserverSize, sizes, ['inlineSize', 'blockSize']);

const resizeEntries = S.resizeEntries ??= new WeakMap();
class ResizeObserverEntry {
	constructor(key, e) {
		if (key !== internal) illegal('ResizeObserverEntry');
		resizeEntries.set(this, e);
	}
}
readOnly(ResizeObserverEntry, resizeEntries, ['target', 'contentRect', 'borderBoxSize', 'contentBoxSize',
	'devicePixelContentBoxSize']);

// measure is element n's border and content box sizes and where its
// content box is in its padding box, all 0 when it has no box.
function measure(n) {
	const b = H.boxes(n);
	if (!b) return { border: [0, 0], content: [0, 0], x: 0, y: 0 };
	return { border: [b[0], b[1]], content: [b[2], b[3]], x: b[4], y: b[5] };
}

const resizeObservers = S.resizeObservers ??= new WeakMap();
const resizing = S.resizing ??= new Set();

class ResizeObserver {
	constructor(cb) {
		needs('ResizeObserver', 1, arguments.length);
		if (typeof cb !== 'function')
			throw new TypeError("Failed to construct 'ResizeObserver': parameter 1 is not of type 'Function'.");
		resizeObservers.set(this, { cb, targets: new Set() });
	}
	observe(t, o = {}) {
		if (!(t instanceof Element))
			throw new TypeError("Failed to execute 'observe' on 'ResizeObserver': parameter 1 is not of type 'Element'.");
		const { box = 'content-box' } = Object(o);
		if (!['content-box', 'border-box', 'device-pixel-content-box'].includes(box))
			throw new TypeError(`Failed to execute 'observe' on 'ResizeObserver': Failed to read the 'box' property from 'ResizeObserverOptions': The provided value '${box}' is not a valid enum value of type ResizeObserverBoxOptions.`);
		this.unobserve(t);
		resizeObservers.get(this).targets.add({ w: weak(t), box, last: [-1, -1] });
		resizing.add(this);
		H.wantFrame();
	}
	unobserve(t) {
		const s = resizeObservers.get(this);
		for (const o of s.targets) if (deref(o.w) === t) s.targets.delete(o);
		if (!s.targets.size) resizing.delete(this);
	}
	disconnect() {
		resizeObservers.get(this).targets.clear();
		resizing.delete(this);
	}
}

// resizes tells the resize observers of the boxes that changed size, again
// for those deeper than the shallowest it told of while any are left.
function resizes() {
	let shallowest = -1;
	for (;;) {
		const active = new Map();
		let skipped = false;
		for (const ro of resizing) {
			const s = resizeObservers.get(ro);
			for (const o of s.targets) {
				const el = deref(o.w);
				if (!el) {
					s.targets.delete(o);
					continue;
				}
				const n = ref(el);
				const m = measure(n);
				const size = o.box === 'border-box' ? m.border : m.content;
				if (size[0] === o.last[0] && size[1] === o.last[1]) continue;
				const d = depth(n);
				if (d <= shallowest) {
					skipped = true;
					continue;
				}
				if (!active.has(ro)) active.set(ro, []);
				active.get(ro).push({ o, el, m, size, d });
			}
		}
		if (!active.size) {
			if (skipped) reportError(new Error('ResizeObserver loop completed with undelivered notifications.'));
			return;
		}
		let next = Infinity;
		for (const [ro, list] of active) {
			const es = list.map(({ o, el, m, size, d }) => {
				o.last = size;
				next = Math.min(next, d);
				const sz = s => Object.freeze([new ResizeObserverSize(internal, s[0], s[1])]);
				return new ResizeObserverEntry(internal, {
					target: el, contentRect: new DOMRect(m.x, m.y, m.content[0], m.content[1]),
					borderBoxSize: sz(m.border), contentBoxSize: sz(m.content), devicePixelContentBoxSize: sz(m.content),
				});
			});
			deliverTimed(ro, resizeObservers.get(ro).cb, es, 'ResizeObserverCallback');
		}
		shallowest = next;
	}
}

define('ResizeObserver', ResizeObserver);

// ── CloseWatcher ────────────────────────────────────────────────────────

// closeWatchers are the CloseWatchers that are active, by the ids of
// their close watchers, which the page's close watcher manager keeps;
// scripted counts the calls of their methods running, whose events fire
// within a script.
const closeWatchers = new Map();
let scripted = 0;
const watcherIDs = new WeakMap();
const watcherID = w => {
	if (!watcherIDs.has(w)) throw new TypeError('Illegal invocation');
	return watcherIDs.get(w);
};
const watcherCall = (w, f) => {
	const id = watcherID(w);
	scripted++;
	try {
		f(id);
	} finally {
		scripted--;
	}
};
class CloseWatcher extends EventTarget {
	constructor(options = undefined) {
		const at = "Failed to construct 'CloseWatcher': ";
		if (options !== undefined && options !== null && typeof options !== 'object' && typeof options !== 'function')
			throw new TypeError(at + "The provided value is not of type 'CloseWatcherOptions'.");
		const signal = options?.signal;
		if (signal !== undefined && !(signal instanceof AbortSignal))
			throw new TypeError(at + "Failed to read the 'signal' property from 'CloseWatcherOptions': Failed to convert value to 'AbortSignal'.");
		if (!h.related(h.window(), 2)) throw new DOMException(at + 'CloseWatchers cannot be created in detached Windows.', 'InvalidStateError');
		super();
		if (signal?.aborted) {
			watcherIDs.set(this, 0);
			return;
		}
		const id = H.cwNew();
		watcherIDs.set(this, id);
		closeWatchers.set(id, this);
		signal?.addEventListener('abort', () => this.destroy(), { once: true });
	}
	requestClose() { watcherCall(this, id => id && H.cwRequestClose(id)); }
	close() { watcherCall(this, id => id && H.cwClose(id)); }
	destroy() {
		watcherCall(this, id => {
			if (!id) return;
			H.cwDestroy(id);
			closeWatchers.delete(id);
		});
	}
}
handlers(CloseWatcher.prototype, ['cancel', 'close']);
for (const k of ['oncancel', 'onclose']) {
	const d = Object.getOwnPropertyDescriptor(CloseWatcher.prototype, k);
	Object.defineProperty(CloseWatcher.prototype, k, {
		...d,
		get: { get [k]() { watcherID(this); return d.get.call(this); } }.__lookupGetter__(k),
		set: { set [k](v) { watcherID(this); d.set.call(this, v); } }.__lookupSetter__(k),
	});
}
define('CloseWatcher', CloseWatcher);
// closeWatcherEvent fires event type at CloseWatcher id, reporting
// whether it was not canceled; one closed is active no longer.
function closeWatcherEvent(id, type, cancelable) {
	const w = closeWatchers.get(id);
	if (!w) return true;
	if (type === 'close') closeWatchers.delete(id);
	const e = new Event(type, { cancelable });
	return scripted ? api.fireTrusted(w, e) : api.fireNative(w, e);
}
define('ResizeObserverEntry', ResizeObserverEntry);
define('ResizeObserverSize', ResizeObserverSize);

// ── messages ────────────────────────────────────────────────────────────

// setSource gives message event e the source s unchecked: a window or a
// port of another realm.
let setSource;
api.setMessageSource = (e, s) => setSource(e, s);
class MessageEvent extends Event {
	#data = null; #origin = ''; #lastEventId = ''; #source = null; #ports = Object.freeze([]);
	static { setSource = (e, s) => { e.#source = s; }; }
	constructor(type, init = undefined) {
		needs('MessageEvent', 1, arguments.length);
		super(type, init);
		if (init == null) return;
		const fail = what => new TypeError(`Failed to construct 'MessageEvent': Failed to read the '${what}`);
		if (init.data !== undefined) this.#data = init.data;
		if (init.lastEventId !== undefined) this.#lastEventId = String(init.lastEventId);
		if (init.origin !== undefined) this.#origin = String(init.origin);
		if (init.ports !== undefined) this.#ports = messagePorts(init.ports, fail);
		if (init.source != null) this.#source = messageSource(init.source, fail);
	}
	get data() { return this.#data; }
	get origin() { return this.#origin; }
	get lastEventId() { return this.#lastEventId; }
	get source() { return this.#source; }
	get ports() { return this.#ports; }
	get userActivation() { return null; }
	initMessageEvent(type, bubbles = false, cancelable = false, data = null, origin = '', lastEventId = '', source = null, ports = []) {
		needs("'initMessageEvent' on 'MessageEvent'", 1, arguments.length, true);
		const fail = what => new TypeError(`Failed to execute 'initMessageEvent' on 'MessageEvent': ${what === 'ports' ? 'parameter 8' : 'parameter 7'}`);
		const s = source == null ? null : messageSource(source, fail);
		const ps = messagePorts(ports, fail);
		if (api.dispatching(this)) return;
		this.initEvent(type, bubbles, cancelable);
		this.#data = data;
		this.#origin = String(origin);
		this.#lastEventId = String(lastEventId);
		this.#source = s;
		this.#ports = ps;
	}
}
// messagePorts is the frozen array of the ports of ps, which must hold
// only ports.
function messagePorts(ps, fail) {
	if (ps === null || typeof ps !== 'object' && typeof ps !== 'function' || typeof ps[Symbol.iterator] !== 'function')
		throw fail("ports' property from 'MessageEventInit': The provided value cannot be converted to a sequence.");
	const out = [...ps];
	if (out.some(p => !ports.has(p))) throw fail("ports' property from 'MessageEventInit': Failed to convert value to 'MessagePort'.");
	return Object.freeze(out);
}
function messageSource(s, fail) {
	const win = api.isWindow(s);
	if (!(s instanceof EventTarget) && !win) throw fail("source' property from 'MessageEventInit': Failed to convert value to 'EventTarget'.");
	if (!win && !ports.has(s)) throw new TypeError("Failed to construct 'MessageEvent': The optional 'source' property is neither a Window nor MessagePort.");
	return s;
}
// message is a message event, its source unchecked.
const message = init => {
	const e = new MessageEvent('message', { ...init, source: null });
	if (init.source) setSource(e, init.source);
	return e;
};

const ports = S.ports ??= new WeakMap();
// byEnd is the ports here that are ends of channels to other runtimes, by
// the end's id.
const byEnd = S.byEnd ??= new Map();

// transferOf is the transfer of a postMessage on iface, from port from,
// of a transfer or the options holding one, as its second argument a.
api.transferOf = (a, iface) => transferOf(a, iface);
api.sendAway = (msg, t, post, iface) => {
	try {
		sendAway(msg, t, post);
	} catch (e) {
		throw failedClone(e, 'postMessage', iface);
	}
};
function transferOf(a, iface, from = null) {
	if (a !== null && (typeof a === 'object' || typeof a === 'function') && typeof a[Symbol.iterator] === 'function')
		return transferList(a, 'postMessage', iface, from);
	if (a != null && typeof a !== 'object' && typeof a !== 'function')
		throw new TypeError(`Failed to execute 'postMessage' on '${iface}': The provided value is not of type 'StructuredSerializeOptions'.`);
	return transferList(a?.transfer, 'postMessage', iface, from, 'StructuredSerializeOptions');
}

// adopt is the port p becomes as it moves within this runtime: a new
// port of its channel, with the messages that waited on it, p closed.
function adopt(p) {
	const s = ports.get(p);
	const q = new MessagePort(internal);
	const t = ports.get(q);
	t.other = s.other;
	t.end = s.end;
	t.remote = s.remote;
	t.queue = s.queue.splice(0);
	if (t.other) ports.get(t.other).other = q;
	if (t.end != null) byEnd.set(t.end, q);
	s.closed = true;
	s.other = null;
	s.end = s.remote = null;
	return q;
}

// moved is the ids of the ends ports become as they move to another
// runtime, each port here then closed, its other end, if here, joined to
// it there, and what waited to be dispatched on it sent after it.
function moved(ps) {
	return ps.map(p => {
		const s = ports.get(p);
		let end = s.end;
		if (end == null) {
			const [a, b] = h.portPair();
			end = a;
			const o = s.other;
			if (o) {
				const os = ports.get(o);
				os.other = null;
				os.end = b;
				os.remote = a;
				byEnd.set(b, o);
			} else h.portClose(b);
		} else byEnd.delete(end);
		const queue = s.queue.splice(0);
		s.closed = true;
		s.other = null;
		s.end = s.remote = null;
		if (queue.length) task(() => {
			for (const [data, qs] of queue) sendAway(data, { buffers: [], ports: qs, bitmaps: [] }, (m, b, move) => h.postEnd(end, m, b, move));
		});
		return end;
	});
}

// arrived makes the ports for ends of channels that came with a message.
function arrived(ends) {
	return ends.map(([end, remote]) => {
		const p = new MessagePort(internal);
		const s = ports.get(p);
		s.end = end;
		s.remote = remote;
		byEnd.set(end, p);
		return p;
	});
}

class MessagePort extends EventTarget {
	constructor(key) {
		if (key !== internal) illegal('MessagePort');
		super();
		ports.set(this, { other: null, started: false, closed: false, queue: [], end: null, remote: null });
	}
	postMessage(msg, transfer = undefined) {
		const t = transferOf(transfer, 'MessagePort', this);
		try {
			portPost(this, msg, t);
		} catch (e) {
			throw failedClone(e, 'postMessage', 'MessagePort');
		}
	}
	start() {
		const s = ports.get(this);
		if (s.started) return;
		s.started = true;
		flush(this);
	}
	close() {
		closePort(this);
	}
}
handlers(MessagePort.prototype, ['message', 'messageerror']);
{
	const d = Object.getOwnPropertyDescriptor(MessagePort.prototype, 'onmessage');
	Object.defineProperty(MessagePort.prototype, 'onmessage', { ...accessors({
		set onmessage(f) {
			d.set.call(this, f);
			this.start();
		},
	}), get: d.get });
}

function flush(port) {
	task(() => flushNow(port));
}

// flushNow dispatches what port's queue holds, in the task that runs.
function flushNow(port) {
	const s = ports.get(port);
	if (s.closed) return;
	for (const [data, ps] of s.queue.splice(0)) {
		if (s.sink) s.sink(data);
		else api.fireNative(port, message({ data, ports: ps }));
	}
}

// The ports the platform keeps for itself, which carry transferred
// streams: channel makes a channel's two, portPost posts on one, with
// the errors of cloning unprefixed, portSink takes what one is sent, in
// place of its events, and portClose closes one.
shared.channel = () => {
	const a = new MessagePort(internal), b = new MessagePort(internal);
	ports.get(a).other = b;
	ports.get(b).other = a;
	return [a, b];
};
shared.portPost = (p, msg) => portPost(p, msg, transferList(undefined));
shared.portSink = (p, f) => {
	const s = ports.get(p);
	s.sink = f;
	s.started = true;
	flush(p);
};
shared.portClose = p => closePort(p);

// portPost posts msg on port p with transfer t.
function portPost(p, msg, t) {
	const s = ports.get(p);
	if (s.remote != null && !s.closed) {
		sendAway(msg, t, (m, b, move) => h.postPort(s.end, m, b, move));
		return;
	}
	const [data, ps] = cloneWith(msg, t);
	if (s.closed || !s.other) return;
	const o = ports.get(s.other);
	o.queue.push([data, ps]);
	if (o.started) flush(s.other);
}

function closePort(p) {
	const s = ports.get(p);
	if (s.closed) return;
	s.closed = true;
	if (s.end != null) {
		h.portClose(s.end);
		byEnd.delete(s.end);
	}
	if (s.other) ports.get(s.other).other = null;
	s.other = null;
}

class MessageChannel {
	#port1; #port2;
	constructor() {
		const a = new MessagePort(internal), b = new MessagePort(internal);
		ports.get(a).other = b;
		ports.get(b).other = a;
		this.#port1 = a;
		this.#port2 = b;
	}
	get port1() { return this.#port1; }
	get port2() { return this.#port2; }
}

const channels = S.channels ??= new Map(); // name → its open BroadcastChannels
const broadcast = S.broadcast ??= new WeakMap();

class BroadcastChannel extends EventTarget {
	constructor(name) {
		if (arguments.length === 0)
			throw new TypeError("Failed to construct 'BroadcastChannel': 1 argument required, but only 0 present.");
		super();
		name = String(name);
		broadcast.set(this, { name, closed: false });
		if (!channels.has(name)) channels.set(name, new Set());
		channels.get(name).add(this);
	}
	get name() { return broadcast.get(this).name; }
	postMessage(msg) {
		const s = broadcast.get(this);
		if (s.closed) throw new DOMException("Failed to execute 'postMessage' on 'BroadcastChannel': Channel is closed", 'InvalidStateError');
		if (s.gone) return;
		let data;
		try {
			data = clone(msg);
		} catch (e) {
			throw failedClone(e, 'postMessage', 'BroadcastChannel');
		}
		const origin = here().origin;
		for (const c of channels.get(s.name)) {
			if (c === this) continue;
			task(() => {
				const t = broadcast.get(c);
				if (!t.closed && !t.gone) api.fireNative(c, message({ data: clone(data), origin }));
			});
		}
	}
	close() {
		const s = broadcast.get(this);
		if (s.closed) return;
		s.closed = true;
		unlist(this);
	}
}
function unlist(c) {
	const s = broadcast.get(c), set = channels.get(s.name);
	if (!set?.delete(c)) return;
	if (!set.size) channels.delete(s.name);
}
handlers(BroadcastChannel.prototype, ['message', 'messageerror']);

// The message's source is the window whose code posted it, which for a
// window in this VM is not this one when it calls this window's
// postMessage.
define('postMessage', h.incumbent('postMessage', 1, function(incumbent, msg, target = '/', transfer = undefined) {
	if (arguments.length === 1)
		throw new TypeError("Failed to execute 'postMessage' on 'Window': 1 argument required, but only 0 present.");
	// An object is the options, whose transfer, not the object, is what
	// moves, even when it is an array, as WebIDL reads it.
	if (typeof target === 'object' && target !== null) {
		transfer = target.transfer;
		target = target.targetOrigin ?? '/';
	}
	// Kept past the document that replaced it in its frame, this, the
	// frame's initial about:blank window, posts to that document's, as
	// Chrome's WindowProxy goes on to the frame's new window.
	if (sameVM.get(myWin) !== g) return new WindowProxy(internal, myWin).postMessage(msg, target, transfer);
	target = String(target);
	const t = transferList(transfer, 'postMessage', 'Window');
	const origin = h.origin() || here().origin;
	if (target !== '*' && target !== '/') {
		let u;
		try {
			u = new g.URL(target);
		} catch (e) {
			throw new DOMException(`Failed to execute 'postMessage' on 'Window': Invalid target origin '${target}' in a call to 'postMessage'.`, 'SyntaxError');
		}
		if (u.origin !== origin) return;
	}
	let data, ps;
	try {
		[data, ps] = cloneWith(msg, t);
	} catch (e) {
		throw failedClone(e, 'postMessage', 'Window');
	}
	const source = incumbent !== g && [...sameVM.values()].includes(incumbent) ? incumbent : g;
	const fire = () => api.fireNative(g, message({ data, origin, source, ports: ps }));
	if (source === g) task(fire);
	else h.posted(fire);
}));

// ── workers ─────────────────────────────────────────────────────────────

const workers = S.workers ??= new Map(); // id → the Worker objects of the workers started here

class Worker extends EventTarget {
	constructor(u, opts = {}) {
		if (!new.target) throw new TypeError("Failed to construct 'Worker': Please use the 'new' operator, this DOM object constructor cannot be called as a function.");
		if (arguments.length === 0) throw new TypeError("Failed to construct 'Worker': 1 argument required, but only 0 present.");
		super();
		const fail = m => `Failed to construct 'Worker': ${m}`;
		u = String(u);
		if (opts !== undefined && opts !== null && typeof opts !== 'object' && typeof opts !== 'function')
			throw new TypeError(fail("The provided value is not of type 'WorkerOptions'."));
		const option = (k, type, allowed, dflt) => {
			const v = opts?.[k];
			if (v === undefined) return dflt;
			const s = String(v);
			if (allowed && !allowed.includes(s))
				throw new TypeError(fail(`Failed to read the '${k}' property from 'WorkerOptions': The provided value '${s}' is not a valid enum value of type ${type}.`));
			return s;
		};
		const credentials = option('credentials', 'RequestCredentials', ['omit', 'same-origin', 'include'], 'same-origin');
		const name = option('name', '', null, '');
		const module = option('type', 'WorkerType', ['classic', 'module'], 'classic') === 'module';
		let to;
		try {
			to = new g.URL(u, here().href);
		} catch (e) {
			throw new DOMException(fail(`'${u}' is not a valid URL.`), 'SyntaxError');
		}
		// A worker written in Go (js/goworker.go) is one at go:<name>.
		const id = to.protocol === 'go:' ? h.goWorker(to.pathname, name) : null;
		if (id !== null) {
			this.#id = id;
			this.#go = true;
			workers.set(id, this);
			return;
		}
		const origin = h.origin() || here().origin;
		if (to.protocol !== 'data:' && to.origin !== origin)
			throw new DOMException(fail(`Script at '${to.href}' cannot be accessed from origin '${origin}'.`), 'SecurityError');
		this.#id = h.worker(to.href, module, name, module ? credentials : 'same-origin');
		workers.set(this.#id, this);
	}
	#id;
	#go = false;
	postMessage(msg, transfer = undefined) {
		const t = transferOf(transfer, 'Worker');
		try {
			if (this.#go) {
				// Go takes data: what moves with a message stays here.
				if (t.ports.length || t.streams.length || t.bitmaps.length || t.canvases.length)
					throw cloneError('A Go worker takes no MessagePort, stream, ImageBitmap or OffscreenCanvas.');
				sendAway(msg, t, (m, b) => h.postGo(this.#id, m, b));
			} else sendAway(msg, t, (m, b, move) => h.postWorker(this.#id, m, b, move));
		} catch (e) {
			throw failedClone(e, 'postMessage', 'Worker');
		}
	}
	terminate() {
		h.terminate(this.#id);
		workers.delete(this.#id);
	}
}
handlers(Worker.prototype, ['message', 'error']);
define('Worker', Worker);

class SharedWorker extends EventTarget {
	constructor(u, opts = undefined) {
		if (!new.target) throw new TypeError("Failed to construct 'SharedWorker': Please use the 'new' operator, this DOM object constructor cannot be called as a function.");
		if (arguments.length === 0) throw new TypeError("Failed to construct 'SharedWorker': 1 argument required, but only 0 present.");
		super();
		const fail = m => `Failed to construct 'SharedWorker': ${m}`;
		u = String(u);
		let name = '', module = false, credentials = 'same-origin';
		if (typeof opts === 'object' && opts !== null || typeof opts === 'function') {
			if (opts.name !== undefined) name = String(opts.name);
			const type = opts.type === undefined ? 'classic' : String(opts.type);
			if (type !== 'classic' && type !== 'module')
				throw new TypeError(fail(`Failed to read the 'type' property from 'WorkerOptions': The provided value '${type}' is not a valid enum value of type WorkerType.`));
			module = type === 'module';
			if (opts.credentials !== undefined) {
				credentials = String(opts.credentials);
				if (!['omit', 'same-origin', 'include'].includes(credentials))
					throw new TypeError(fail(`Failed to read the 'credentials' property from 'WorkerOptions': The provided value '${credentials}' is not a valid enum value of type RequestCredentials.`));
			}
		} else if (opts !== undefined) name = String(opts);
		let to;
		try {
			to = new g.URL(u, here().href);
		} catch (e) {
			throw new DOMException(fail(`'${u}' is not a valid URL.`), 'SyntaxError');
		}
		const origin = h.origin() || here().origin;
		if (to.protocol !== 'data:' && to.origin !== origin)
			throw new DOMException(fail(`Script at '${to.href}' cannot be accessed from origin '${origin}'.`), 'SecurityError');
		const [here_, there, started] = h.sharedWorker(to.href, module, name, module ? credentials : 'same-origin');
		sharedByEnd.set(here_, this);
		this.#port = arrived([[here_, there]])[0];
	}
	#port;
	get port() { return this.#port; }
}
handlers(SharedWorker.prototype, ['error']);
const sharedByEnd = new Map(); // the end of its channel → a SharedWorker object
define('SharedWorker', SharedWorker);

// ── Go's view of values (js/bindings.go) ────────────────────────────────

// goKind is the kind of object v, by js/bindings.go's numbers, and an id
// of it, the same for one object each time: id * 32 + kind.
const goIds = new WeakMap();
let goNext = 0;
const { isArray } = Array, { isView } = ArrayBuffer, { getPrototypeOf, prototype: ObjectProto } = Object;
const typedTag = Object.getOwnPropertyDescriptor(getPrototypeOf(Int8Array.prototype), Symbol.toStringTag).get;
const typedKinds = { Int8Array: 7, Uint8Array: 8, Uint8ClampedArray: 9, Int16Array: 10, Uint16Array: 11, Int32Array: 12,
	Uint32Array: 13, Float32Array: 14, Float64Array: 15, BigInt64Array: 16, BigUint64Array: 17, Float16Array: 18 };
const brand = (fn, v) => {
	try {
		Reflect.apply(fn, v, []);
		return true;
	} catch {
		return false;
	}
};
const dateTime = Date.prototype.getTime, mapSize = Object.getOwnPropertyDescriptor(Map.prototype, 'size').get,
	setSize = Object.getOwnPropertyDescriptor(Set.prototype, 'size').get,
	bufferLength = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
const unboxers = [Number.prototype.valueOf, String.prototype.valueOf, Boolean.prototype.valueOf, BigInt.prototype.valueOf];
const mapEntries = Map.prototype.entries, setValues = Set.prototype.values, NativeMap = Map, NativeUint8Array = Uint8Array,
	ErrorProto = Error.prototype, RegExpProto = RegExp.prototype, isPrototypeOf = Object.prototype.isPrototypeOf;
function goKind(v) {
	let id = goIds.get(v);
	if (id === undefined) goIds.set(v, id = ++goNext);
	return id * 32 + kindOf(v);
}
function kindOf(v) {
	if (isArray(v)) return 1;
	const p = getPrototypeOf(v);
	if (p === ObjectProto || p === null) return 0;
	if (isView(v)) return typedKinds[Reflect.apply(typedTag, v, [])] ?? 6;
	if (brand(dateTime, v)) return 2;
	if (brand(mapSize, v)) return 3;
	if (brand(setSize, v)) return 4;
	if (brand(bufferLength, v)) return 5;
	if (Reflect.apply(isPrototypeOf, ErrorProto, [v])) return 19;
	if (Reflect.apply(isPrototypeOf, RegExpProto, [v])) return 20;
	if (unboxers.some(fn => brand(fn, v))) return 21;
	return 31;
}
// goEntries are the entries of Map v, keys and values in turn, or the
// values of Set or Float16Array v.
function goEntries(v) {
	if (brand(mapSize, v)) return [...Reflect.apply(mapEntries, v, [])].flat();
	if (brand(setSize, v)) return [...Reflect.apply(setValues, v, [])];
	return Array.from(v);
}
// goUnbox is the primitive Number, String, Boolean or BigInt object v
// holds, or Date v's time.
function goUnbox(v) {
	if (brand(dateTime, v)) return Reflect.apply(dateTime, v, []);
	for (const fn of unboxers) {
		try {
			return Reflect.apply(fn, v, []);
		} catch {}
	}
}
const goBytes = ab => new NativeUint8Array(ab);
const goMap = es => {
	const m = new NativeMap();
	for (let i = 0; i + 1 < es.length; i += 2) m.set(es[i], es[i + 1]);
	return m;
};

// workerFailed fires error at the Worker of worker id, or if shared the
// SharedWorker whose channel's end id is: an ErrorEvent of what its
// script threw and did not handle, or with no fault, an Event, its script
// having failed to load.
function workerFailed(id, fault, shared) {
	const w = shared ? sharedByEnd.get(id) : workers.get(id);
	if (!w) return;
	if (shared && !fault) sharedByEnd.delete(id);
	const ev = fault
		? new g.ErrorEvent('error', { message: fault[0], filename: fault[1], lineno: fault[2], colno: fault[3], error: null, cancelable: true })
		: new Event('error', { cancelable: true });
	api.fireNative(w, ev);
}

// ── other windows ───────────────────────────────────────────────────────

const scope = h.workerScope(); // a worker's name, or null in a window

// A window of another document, a frame's or the page's a frame is in, is
// a proxy that only takes messages, as one of another origin is.
const proxies = S.proxies ??= new Map(); // window id → its proxy
const myWin = h.window();
// sameVM are the global objects of the windows whose realms are this
// one's VM's, by id: this window's, its frames' of about:blank and theirs.
const sameVM = S.sameVM ??= new Map();
sameVM.set(myWin, g);

class WindowProxy {
	constructor(key, id) {
		if (key !== internal) illegal('WindowProxy');
		this.#win = id;
	}
	#win;
	postMessage(msg, target = '/', transfer) {
		if (arguments.length === 0)
			throw new TypeError("Failed to execute 'postMessage' on 'Window': 1 argument required, but only 0 present.");
		if (typeof target === 'object' && target !== null) {
			transfer = target.transfer;
			target = target.targetOrigin ?? '/';
		}
		target = String(target);
		if (target === '/') target = h.origin() || here().origin;
		else if (target !== '*') {
			try {
				target = new g.URL(target).origin;
			} catch (e) {
				throw new DOMException(`Failed to execute 'postMessage' on 'Window': Invalid target origin '${target}' in a call to 'postMessage'.`, 'SyntaxError');
			}
		}
		const t = transferList(transfer, 'postMessage', 'Window');
		try {
			sendAway(msg, t, (m, b, move) => h.postWindow(this.#win, m, target, b, move));
		} catch (e) {
			throw failedClone(e, 'postMessage', 'Window');
		}
	}
	get window() { return windowOf(this.#win); }
	get self() { return windowOf(this.#win); }
	get frames() { return windowOf(this.#win); }
	get parent() { return windowOf(h.related(this.#win, 0)) ?? windowOf(this.#win); }
	get top() { return windowOf(h.related(this.#win, 1)) ?? windowOf(this.#win); }
	get opener() { return windowOf(h.related(this.#win, 4)); }
	get closed() { return !h.related(this.#win, 2); }
	get length() { return h.related(this.#win, 3); }
	// The window's location, of which another origin's window may only
	// set href or replace it.
	#location;
	get location() {
		if (this.#location) return this.#location;
		const id = this.#win, go = u => h.navigateWindow(id, new g.URL(String(u), h.base()).href);
		const l = { replace(u) { go(u); }, set href(u) { go(u); }, toString() { return ''; } };
		return this.#location = new Proxy(l, crossOrigin(id, 'Location', l, ['href', 'replace'], k => k === 'replace', (k, own) => own === false ? undefined : l[k], k => k === 'href'));
	}
	set location(u) { h.navigateWindow(this.#win, new g.URL(String(u), h.base()).href); }
	focus() {}
	blur() {}
	close() { h.closeWindow(this.#win); }
	get [Symbol.toStringTag]() { return 'Window'; }
}

// childOf is the window of window id's frame named or numbered key, or
// undefined.
function childOf(id, key) {
	if (typeof key !== 'string' || key === '') return undefined;
	return windowOf(h.childWindow(id, key)) ?? undefined;
}

// crossWindow are the members of a window that a window of another origin
// may read, as the HTML Standard's CrossOriginProperties and Chrome's
// V8Window have them, in the order Chrome lists them.
const crossWindow = ['window', 'self', 'location', 'closed', 'frames', 'length', 'top', 'opener', 'parent', 'blur', 'close', 'focus', 'postMessage'];
const crossUndefined = new Set(['then', Symbol.toStringTag, Symbol.hasInstance, Symbol.isConcatSpreadable]);

// crossOrigin is the proxy handler that keeps a window of another origin
// than this one's, window id, from what the window may not read of t, of
// interface iface: names are the members it has for such a window, those
// read says it may read, by get, which also gives child windows by name,
// those set says it may set, as Chrome's BindingSecurity has it, and it
// throws Chrome's SecurityError for the others. While window id is of
// this origin, or has no document yet, t answers.
function crossOrigin(id, iface, t, names, read, get, set) {
	const cross = () => {
		const o = h.related(id, 5);
		return o !== '' && (o === 'null' || o !== g.origin);
	};
	const blocked = () => `Blocked a frame with origin "${g.origin}" from accessing a cross-origin frame.`;
	const fail = (verb, k) => new DOMException(`Failed to ${verb} a named property ${typeof k === 'symbol' ? '' : `'${k}' `}${verb === 'read' ? 'from' : 'on'} '${iface}': ${blocked()}`, 'SecurityError');
	const plain = () => new DOMException(blocked(), 'SecurityError');
	const keys = () => [...(iface === 'Window' ? Array.from({ length: h.related(id, 3) }, (_, i) => String(i)) : []), ...names, 'then'];
	return {
		get(o, k) {
			if (!cross()) return get(k, true);
			if (names.includes(k) && read(k)) return get(k);
			if (crossUndefined.has(k)) return undefined;
			const v = typeof k === 'string' ? get(k, false) : undefined;
			if (v !== undefined) return v;
			throw fail('read', k);
		},
		set(o, k, v) {
			if (cross() && !set(k)) throw fail('set', k);
			if (k in t) Reflect.set(t, k, v, t);
			return true;
		},
		has(o, k) {
			if (!cross()) return k in t || get(k, true) !== undefined;
			throw plain();
		},
		getPrototypeOf() { return cross() ? null : Reflect.getPrototypeOf(t); },
		ownKeys() { return cross() ? keys() : Reflect.ownKeys(t); },
		getOwnPropertyDescriptor(o, k) {
			if (!cross()) return Reflect.getOwnPropertyDescriptor(t, k);
			if (!keys().includes(k)) throw plain();
			if (!read(k)) return { configurable: true, enumerable: false, get: undefined, set: v => { t[k] = v; } };
			return { configurable: true, enumerable: /^\d+$/.test(k), writable: false, value: k === 'then' ? undefined : this.get(o, k) };
		},
		defineProperty(o, k, d) {
			if (!cross()) return Reflect.defineProperty(t, k, d);
			throw plain();
		},
		deleteProperty(o, k) {
			if (!cross()) return Reflect.deleteProperty(t, k);
			throw plain();
		},
	};
}

// windowOf is the window whose id is id: this one, another's proxy, which
// finds its frames by name and number as a window does, or null for
// none.
function windowOf(id) {
	if (!id) return null;
	if (id === myWin) return g;
	const w = sameVM.get(id);
	if (w) return w;
	let p = proxies.get(id);
	if (!p) {
		const w = new WindowProxy(internal, id), bound = new Map();
		// get is member k of the window, its child window k if it has
		// none or own is not set, or undefined.
		const get = (k, own) => {
			if (own !== false && (own === undefined || k in w)) {
				const v = Reflect.get(w, k, w);
				if (typeof v !== 'function') return v;
				if (!bound.has(k)) bound.set(k, v.bind(w));
				return bound.get(k);
			}
			return childOf(id, k);
		};
		p = new Proxy(w, crossOrigin(id, 'Window', w, crossWindow, () => true, get, k => k === 'location'));
		proxies.set(id, p);
	}
	return p;
}

if (scope === null) {
	const parent = h.related(myWin, 0);
	if (parent) {
		defineAll(g, {
			get parent() { const p = h.related(myWin, 0); return p ? windowOf(p) : null; },
			get top() { return h.related(myWin, 0) ? windowOf(h.related(myWin, 1)) : null; },
		});
	}
	if (!('name' in g)) Object.defineProperty(g, 'name', { configurable: true, enumerable: true, writable: true, value: h.frameName() });
	if (!parent) defineAll(g, { get opener() { return windowOf(h.opener()); } });
	Object.defineProperty(g, 'length', accessors({ get length() { return h.related(myWin, 3); } }));

	const frame = h.frameElement();
	if (frame) {
		defineAll(g, {
			get frameElement() { return !h.related(myWin, 2) ? null : typeof frame === 'object' ? frame : api.wrap(frame); },
			get closed() { return !h.related(myWin, 2); },
		});
	}

	// An object's are those of the frame it shows a PDF in.
	for (const c of [g.HTMLIFrameElement, g.HTMLObjectElement]) defineAll(c.prototype, {
		get contentWindow() { return windowOf(h.frameWindow(api.ref(this))); },
		get contentDocument() {
			const d = h.frameDocument(api.ref(this));
			return typeof d === 'object' ? d : api.wrap(d);
		},
	});
}

// named are the properties the window has for its frames, by number and
// by name, as it has them now; renamed gives it those of keys.
let named = [];
function renamed(keys) {
	for (const k of named) if (!keys.includes(k)) delete g[k];
	for (const k of keys) {
		if (named.includes(k) || k in g) continue;
		Object.defineProperty(g, k, { ...accessors({ get [k]() { return childOf(myWin, k); } }), enumerable: false });
	}
	named = keys.filter(k => named.includes(k) || Object.getOwnPropertyDescriptor(g, k)?.get);
}

// receive dispatches what another runtime posted here: to the global
// object, a Worker object, an end of a channel, or that end's other end
// closing.
function receive(kind, to, sent, origin, target, arrived) {
	const [data, n] = sent ?? [];
	const ps = arrived.slice(0, n);
	switch (kind) {
	case 0: {
		if (target !== '' && target !== '*' && target !== (h.origin() || here().origin)) return;
		api.fireNative(g, message({ data, origin: scope === null ? origin : '', source: windowOf(to), ports: ps }));
		break;
	}
	case 1:
		const w = workers.get(to);
		if (w) api.fireNative(w, message({ data, ports: ps }));
		break;
	case 2: {
		const p = byEnd.get(to);
		if (!p) return;
		const s = ports.get(p);
		s.queue.push([data, ps]);
		if (s.started) flushNow(p);
		break;
	}
	case 3: {
		// The other end closed: what it sent before still comes.
		const p = byEnd.get(to);
		if (p) ports.get(p).remote = null;
		break;
	}
	case 5: {
		const e = new MessageEvent('connect', { data: null, ports: ps });
		setSource(e, ps[0]);
		api.fireNative(g, e);
		break;
	}
	}
}

// A worker's global scope is the window's, less what a worker lacks.
if (scope !== null) {
	for (const k of ['window', 'document', 'top', 'parent', 'frames', 'opener', 'frameElement', 'alert', 'confirm',
		'prompt', 'print', 'localStorage', 'sessionStorage', 'history', 'customElements', 'getSelection', 'screen',
		'Window', 'Document', 'HTMLDocument', 'XMLDocument', 'Element', 'HTMLElement', 'Node', 'Text', 'Comment', 'DocumentFragment',
		'DOMParser', 'XMLSerializer', 'MutationObserver', 'ResizeObserver', 'IntersectionObserver',
		'scrollTo', 'scrollBy', 'scroll', 'moveTo', 'resizeTo', 'open', 'close', 'focus', 'blur', 'stop',
		'getComputedStyle', 'matchMedia', 'innerWidth', 'innerHeight', 'outerWidth', 'outerHeight',
		'scrollX', 'scrollY', 'pageXOffset', 'pageYOffset', 'devicePixelRatio', 'visualViewport', 'screenX', 'screenY',
		'screenLeft', 'screenTop', 'Screen', 'ScreenOrientation', 'chrome', 'PluginArray', 'MimeTypeArray', 'Plugin', 'MimeType',
		'UserActivation', 'Clipboard', 'location', 'name', 'status', 'closed', 'length', 'origin', 'moveBy', 'resizeBy',
		'captureEvents', 'releaseEvents', 'find', 'webkitRequestAnimationFrame', 'webkitCancelAnimationFrame', 'locationbar',
		'menubar', 'personalbar', 'scrollbars', 'statusbar', 'toolbar', 'external', 'clientInformation', 'styleMedia',
		'originAgentCluster', 'credentialless', 'offscreenBuffering', 'event', 'BarProp', 'External', 'VisualViewport',
		'MediaSession', 'MediaMetadata', 'ChapterInformation', 'MediaKeySystemAccess', 'MediaKeys', 'MediaKeySession',
		'MediaKeyStatusMap', 'MediaKeyMessageEvent', 'MediaEncryptedEvent', 'MediaDevices', 'MediaDeviceInfo', 'InputDeviceInfo',
		'MediaStream', 'MediaStreamTrack', 'MediaStreamTrackEvent', 'MediaStreamEvent', 'OverconstrainedError', 'CloseWatcher',
		'CanvasCaptureMediaStreamTrack', 'MediaStreamTrackAudioStats',
		'PaymentRequest', 'PaymentRequestUpdateEvent', 'PaymentMethodChangeEvent', 'PaymentAddress', 'PaymentResponse', 'PaymentManager',
		'ProcessingInstruction', 'MediaError', 'TrackEvent', 'TextTrack', 'TextTrackList', 'TextTrackCue', 'TextTrackCueList', 'VTTCue']) {
		try { delete g[k]; } catch (e) {}
	}
	const workerHandlers = new Set(['onerror', 'onlanguagechange', 'onoffline', 'ononline', 'onrejectionhandled',
		'onunhandledrejection', 'onmessage', 'onmessageerror']);
	for (const k of Object.getOwnPropertyNames(g)) if (k.startsWith('on') && !workerHandlers.has(k)) delete g[k];
	class WorkerGlobalScope extends EventTarget {
		constructor() { illegal('WorkerGlobalScope'); }
	}
	class DedicatedWorkerGlobalScope extends WorkerGlobalScope {}
	class SharedWorkerGlobalScope extends WorkerGlobalScope {}
	class ServiceWorkerGlobalScope extends WorkerGlobalScope {}
	const shared = h.sharedScope();
	const service = h.serviceScope();
	const Scope = service ? ServiceWorkerGlobalScope : shared ? SharedWorkerGlobalScope : DedicatedWorkerGlobalScope;
	Object.setPrototypeOf(g, Scope.prototype);
	delete g[Symbol.toStringTag];
	const loc = here();
	class WorkerLocation {
		get href() { return loc.href; }
		get origin() { return loc.origin; }
		get protocol() { return loc.protocol; }
		get host() { return loc.host; }
		get hostname() { return loc.hostname; }
		get port() { return loc.port; }
		get pathname() { return loc.pathname; }
		get search() { return loc.search; }
		get hash() { return loc.hash; }
		toString() { return loc.href; }
	}
	const location = new WorkerLocation();
	Object.defineProperties(g, {
		WorkerGlobalScope: { configurable: true, writable: true, value: WorkerGlobalScope },
		[Scope.name]: { configurable: true, writable: true, value: Scope },
		WorkerLocation: { configurable: true, writable: true, value: WorkerLocation },
	});
	if (!service) Object.defineProperty(g, 'name', { configurable: true, enumerable: true, writable: true, value: scope });
	defineAll(g, {
		get self() { return g; },
		get location() { return location; },
		get origin() { return loc.origin; },
	});
	if (service) {
		delete g.postMessage;
		const sw = load('serviceworker');
		for (const k of ['ExtendableEvent', 'InstallEvent', 'FetchEvent', 'ExtendableMessageEvent', 'NotificationEvent', 'Client', 'WindowClient', 'Clients'])
			Object.defineProperty(g, k, { configurable: true, writable: true, value: sw[k] });
		const { clients, registration, serviceWorker, skipWaiting } = sw.scope;
		defineAll(g, {
			get clients() { return clients; },
			get registration() { return registration; },
			get serviceWorker() { return serviceWorker; },
		});
		defineAll(g, { skipWaiting }, false);
		handlers(g, ['install', 'activate', 'fetch', 'notificationclick', 'notificationclose']);
	} else if (shared) {
		delete g.onmessage;
		delete g.onmessageerror;
		delete g.postMessage;
		handlers(g, ['connect']);
	} else defineAll(g, {
		postMessage(msg, transfer = undefined) {
			const t = transferOf(transfer, 'DedicatedWorkerGlobalScope');
			try {
				sendAway(msg, t, (m, b, move) => h.postOwner(m, b, move));
			} catch (e) {
				throw failedClone(e, 'postMessage', 'DedicatedWorkerGlobalScope');
			}
		},
	}, false);
	defineAll(g, { importScripts(...urls) { h.importScripts(...urls.map(String)); } }, false);
	if (!service) defineAll(g, { close() {} }, false);
}

define('MessageEvent', MessageEvent);
define('MessagePort', MessagePort);
define('MessageChannel', MessageChannel);
define('BroadcastChannel', BroadcastChannel);

// ── what each frame tells ───────────────────────────────────────────────

let viewport = h.viewport();

// resized fires resize at the window and its visual viewport if the
// viewport's size changed, as the frame's resize steps do.
function resized() {
	const v = h.viewport();
	if (v !== viewport) {
		viewport = v;
		api.fireNative(g, new Event('resize'));
		api.fireNative(visualViewport, new Event('resize'));
	}
}

function tick() {
	resized();
	for (const l of watched) mediaChanged(l);
	resizes();
	intersections();
}

let hidden = false;
defineAll(api.Document.prototype, {
	get visibilityState() { return hidden ? 'hidden' : 'visible'; },
	get hidden() { return hidden; },
	get webkitVisibilityState() { return hidden ? 'hidden' : 'visible'; },
	get webkitHidden() { return hidden; },
	get prerendering() { return false; },
	get wasDiscarded() { return false; },
});

// The Fullscreen API, as Chrome has it: requests the host
// (js/fullscreen.go) grants as the browser answers, ahead of the tasks
// waiting, when the element can be shown and the user's activation allows
// it, its events queued for the next frame; exitFullscreen and the user's
// Escape key take it back.
{
	const notActive = () => new TypeError("Failed to execute 'exitFullscreen' on 'Document': Document not active");
	const readOptions = v => {
		if (v === undefined || v === null) return;
		const failed = "Failed to execute 'requestFullscreen' on 'Element': ";
		if (typeof v !== 'object' && typeof v !== 'function') throw new TypeError(failed + "The provided value is not of type 'FullscreenOptions'.");
		const ui = v.navigationUI;
		if (ui !== undefined) {
			const s = String(ui);
			if (s !== 'auto' && s !== 'show' && s !== 'hide')
				throw new TypeError(failed + `Failed to read the 'navigationUI' property from 'FullscreenOptions': The provided value '${s}' is not a valid enum value of type FullscreenNavigationUI.`);
		}
		if (v.screen !== undefined && !(v.screen instanceof g.Screen))
			throw new TypeError(failed + "Failed to read the 'screen' property from 'FullscreenOptions': Failed to convert value to 'Screen'.");
	};
	// within is element n of the document as tree root sees it: n, or
	// the host of the shadow tree it is in that is in root's, if any.
	const within = (n, root) => {
		while (n) {
			const r = n.getRootNode();
			if (r === root) return n;
			if (!(r instanceof g.ShadowRoot)) return null;
			n = r.host;
		}
		return null;
	};
	const shown = () => api.wrap(h.fsElement());
	const element = doc => doc === document ? within(shown(), doc) : null;
	const prefixedRequest = function () {
		h.fsRequest(api.ref(this), true, () => {});
	};
	defineAll(api.Element.prototype, {
		requestFullscreen(options = undefined) {
			if (!(this instanceof api.Element))
				return Promise.reject(new TypeError("Failed to execute 'requestFullscreen' on 'Element': Illegal invocation"));
			const id = api.ref(this);
			try {
				readOptions(options);
			} catch (e) {
				return Promise.reject(e);
			}
			return new Promise((resolve, reject) => {
				const why = h.fsRequest(id, false, why => why ? reject(new TypeError(why)) : resolve());
				if (why) reject(new TypeError(why));
			});
		},
		webkitRequestFullScreen: { webkitRequestFullScreen() { prefixedRequest.call(this); } }.webkitRequestFullScreen,
		webkitRequestFullscreen: { webkitRequestFullscreen() { prefixedRequest.call(this); } }.webkitRequestFullscreen,
	});
	const prefixedExit = function () {
		if (this === document) h.fsExit(() => {});
	};
	const props = {
		get fullscreenEnabled() { return this === document && h.fsEnabled(); },
		get fullscreen() { return this === document && !!shown(); },
		get webkitIsFullScreen() { return this === document && !!shown(); },
		get webkitCurrentFullScreenElement() { return element(this); },
		get webkitFullscreenEnabled() { return this === document && h.fsEnabled(); },
		get webkitFullscreenElement() { return element(this); },
		get fullscreenElement() { return element(this); },
		exitFullscreen() {
			if (this !== document) return Promise.reject(notActive());
			return new Promise((resolve, reject) => {
				if (!h.fsExit(() => resolve())) reject(notActive());
			});
		},
		webkitCancelFullScreen: { webkitCancelFullScreen() { prefixedExit.call(this); } }.webkitCancelFullScreen,
		webkitExitFullscreen: { webkitExitFullscreen() { prefixedExit.call(this); } }.webkitExitFullscreen,
	};
	// The document's members in Chrome's order, its event handlers among
	// them.
	const P = api.Document.prototype;
	for (const k of ['fullscreenEnabled', 'fullscreen', 'onfullscreenchange', 'onfullscreenerror', 'webkitIsFullScreen',
		'webkitCurrentFullScreenElement', 'webkitFullscreenEnabled', 'webkitFullscreenElement', 'onwebkitfullscreenchange',
		'onwebkitfullscreenerror', 'fullscreenElement', 'exitFullscreen', 'webkitCancelFullScreen', 'webkitExitFullscreen']) {
		const d = Object.getOwnPropertyDescriptor(props, k) ?? Object.getOwnPropertyDescriptor(P, k);
		delete P[k];
		Object.defineProperty(P, k, { ...d, enumerable: true });
	}
	defineAll(g.ShadowRoot.prototype, {
		get fullscreenElement() {
			const host = this.host;
			return host && host.isConnected ? within(shown(), this) : null;
		},
	});
}

function visibility(now) {
	if (now !== hidden) {
		hidden = now;
		visibilityEntry(now, api.host.now());
		api.fireNative(document, new Event('visibilitychange', { bubbles: true }));
	}
}

// The window's members as Chrome has them: its operations enumerable; its
// attributes accessors, a script that sets a [Replaceable] one replacing
// it, and document, location, top and window, [LegacyUnforgeable], not
// configurable.
if (scope === null) {
	const getter = k => {
		const d = Object.getOwnPropertyDescriptor(g, k), get = d.get;
		if (get?.name === 'get ' + k) return get;
		const v = d.value;
		return accessors({ get [k]() { return get ? get.call(this) : v; } }).get;
	};
	for (const k of ['crypto', 'customElements', 'history', 'isSecureContext', 'localStorage', 'sessionStorage', 'navigator', 'frameElement'])
		if (Object.hasOwn(g, k)) Object.defineProperty(g, k, { configurable: true, enumerable: true, get: getter(k) });
	for (const k of ['devicePixelRatio', 'frames', 'innerHeight', 'innerWidth', 'length', 'opener', 'pageXOffset', 'pageYOffset',
		'parent', 'performance', 'scrollX', 'scrollY', 'self'])
		if (Object.hasOwn(g, k)) replaceable(k, getter(k));
	for (const k of ['document', 'window', 'top']) Object.defineProperty(g, k, { configurable: false, enumerable: true, get: getter(k) });
	Object.defineProperty(g, 'location', { configurable: false, enumerable: true });
	if (h.related(h.window(), 0)) {
		let name = String(g.name ?? '');
		Object.defineProperty(g, 'name', accessors({ get name() { return name; }, set name(v) { name = String(v); } }));
	} else Object.defineProperty(g, 'name', accessors({ get name() { return h.tabName(); }, set name(v) { h.setTabName(String(v)); } }));
	for (const k of ['alert', 'atob', 'blur', 'btoa', 'cancelAnimationFrame', 'cancelIdleCallback', 'clearInterval', 'clearTimeout',
		'confirm', 'createImageBitmap', 'fetch', 'focus', 'getComputedStyle', 'getSelection', 'matchMedia', 'postMessage', 'prompt', 'queueMicrotask',
		'reportError', 'requestAnimationFrame', 'requestIdleCallback', 'scroll', 'scrollBy', 'scrollTo', 'setInterval', 'setTimeout',
		'structuredClone'])
		if (Object.hasOwn(g, k)) Object.defineProperty(g, k, { enumerable: true });
}

// ── trusted types ───────────────────────────────────────────────────────

// trusted holds the type and text of each value of Trusted Types, eval
// taking a TrustedScript's through the Go side, and the factory of each
// window its default policy.
const trusted = S.trusted ??= new WeakMap();
const factories = S.factories ??= new WeakMap();
const policies = S.policies ??= new WeakMap();
const trustedOf = (o, type) => {
	const t = trusted.get(o);
	if (t?.type !== type) throw new TypeError('Illegal invocation');
	return t.text;
};
// TrustedHTML, TrustedScript and TrustedScriptURL are what a policy
// makes, a TrustedScript code-like, as Blink makes it, so that eval
// compiles its text.
class TrustedHTML {
	constructor() { illegal('TrustedHTML'); }
	toJSON() { return trustedOf(this, 'TrustedHTML'); }
	toString() { return trustedOf(this, 'TrustedHTML'); }
}
class TrustedScript {
	constructor() { illegal('TrustedScript'); }
	toJSON() { return trustedOf(this, 'TrustedScript'); }
	toString() { return trustedOf(this, 'TrustedScript'); }
}
class TrustedScriptURL {
	constructor() { illegal('TrustedScriptURL'); }
	toJSON() { return trustedOf(this, 'TrustedScriptURL'); }
	toString() { return trustedOf(this, 'TrustedScriptURL'); }
}
const trustedTypes = { TrustedHTML, TrustedScript, TrustedScriptURL };
const makeTrusted = (type, text) => {
	const p = trustedTypes[type].prototype;
	const o = type === 'TrustedScript' ? h.codeLike(p) : Object.create(p);
	trusted.set(o, { type, text });
	return o;
};
// classCall is the message of the TypeError a class called without new
// throws when it is an interface, as Chrome's bindings throw it, or
// undefined for a script's, which throws the language's.
const classCall = C => {
	if (!toString.call(C).endsWith('{ [native code] }')) return undefined;
	const name = nameOf(C);
	return constructors.has(name) ? `Failed to construct '${name}': Please use the 'new' operator, this DOM object constructor cannot be called as a function.` : 'Illegal constructor';
};
// trustedText is the text of TrustedScript o, which eval compiles.
const trustedText = o => {
	const t = trusted.get(o);
	return t?.type === 'TrustedScript' ? t.text : undefined;
};

const policyOps = { createHTML: 'TrustedHTML', createScript: 'TrustedScript', createScriptURL: 'TrustedScriptURL' };
function policyCreate(p, op, args) {
	const s = policies.get(p);
	if (s === undefined) throw new TypeError('Illegal invocation');
	if (args.length === 0) throw new TypeError(`Failed to execute '${op}' on 'TrustedTypePolicy': 1 argument required, but only 0 present.`);
	const input = String(args[0]);
	const fn = s.options[op];
	if (fn === undefined)
		throw new TypeError(`Failed to execute '${op}' on 'TrustedTypePolicy': Policy ${s.name}'s TrustedTypePolicyOptions did not specify a '${op}' member.`);
	const v = Reflect.apply(fn, undefined, [input, ...Array.prototype.slice.call(args, 1)]);
	return makeTrusted(policyOps[op], v == null ? '' : String(v));
}
class TrustedTypePolicy {
	constructor(key, name, options) {
		if (key !== made) illegal('TrustedTypePolicy');
		policies.set(this, { name, options });
	}
	get name() {
		const s = policies.get(this);
		if (s === undefined) throw new TypeError('Illegal invocation');
		return s.name;
	}
	createHTML(input, ...args) { return policyCreate(this, 'createHTML', arguments); }
	createScript(input, ...args) { return policyCreate(this, 'createScript', arguments); }
	createScriptURL(input, ...args) { return policyCreate(this, 'createScriptURL', arguments); }
}

// eventHandlerNames are the event handler content attributes Chrome's
// getTypeMapping lists, which take a TrustedScript.
const eventHandlerNames = new Set((
	'abort abortpayment activate active addsourcebuffer addstream addtrack advertisementreceived ' +
	'afterprint animationend animationiteration animationstart appinstalled audioend audioprocess ' +
	'audiostart auxclick backgroundfetchabort backgroundfetchclick backgroundfetchfail ' +
	'backgroundfetchsuccess beforecopy beforecut beforeinput beforeinstallprompt beforematch beforepaste ' +
	'beforeprint beforetoggle beforeunload beforexrselect begin blocked blur boundary bufferedamountlow ' +
	'cancel canmakepayment canplay canplaythrough capturedmousechange capturehandlechange change ' +
	'characterboundsupdate characteristicvaluechanged chargingchange chargingtimechange click ' +
	'clipboardchange close closing command complete compositionend compositionstart configurationchange ' +
	'connect connecting connectionavailable connectionstatechange contentdelete ' +
	'contentvisibilityautostatechange contextlost contextmenu contextrestored controllerchange ' +
	'cookiechange copy cuechange currententrychange currentscreenchange cut dataavailable datachannel ' +
	'dblclick dequeue devicechange devicemotion deviceorientation deviceorientationabsolute ' +
	'dischargingtimechange disconnect dismiss dispose downloadprogress drag dragend dragenter dragleave ' +
	'dragover dragstart drop durationchange emptied encrypted end ended enter enterpictureinpicture error ' +
	'exit fencedtreeclick fetch finish focus formdata frameratechange freeze fullscreenchange ' +
	'fullscreenerror gamepadconnected gamepaddisconnected gatheringstatechange gattserverdisconnected ' +
	'geometrychange gotpointercapture hashchange hdrheadroomchange icecandidate icecandidateerror ' +
	'iceconnectionstatechange icegatheringstatechange inactive input inputreport inputsourceschange ' +
	'install interfacerequest invalid jobstatechange keydown keypress keystatuseschange keyup ' +
	'languagechange leavepictureinpicture levelchange load loadeddata loadedmetadata loadend loading ' +
	'loadingdone loadingerror loadstart location lostpointercapture managedconfigurationchange mark ' +
	'message messageerror midimessage mousedown mouseenter mouseleave mousemove mouseout mouseover ' +
	'mouseup mousewheel move mute navigate navigateerror navigatesuccess negotiationneeded nomatch ' +
	'notificationclick notificationclose offline online open orientationchange overscroll pagehide ' +
	'pagereveal pageshow pageswap paste pause payerdetailchange paymentmethodchange paymentrequest ' +
	'periodicsync play playing pointercancel pointerdown pointerenter pointerleave pointerlockchange ' +
	'pointerlockerror pointermove pointerout pointerover pointerrawupdate pointerup popstate ' +
	'prerenderingchange prioritychange processorerror progress promptaction promptdismiss push ' +
	'pushsubscriptionchange quotaoverflow ratechange reading readingerror readystatechange redraw ' +
	'reflectionchange rejectionhandled release remove removesourcebuffer removestream removetrack repeat ' +
	'reset resize resolve resourcetimingbufferfull result resume rtctransform screenschange scroll ' +
	'scrollend scrollsnapchange scrollsnapchanging search securitypolicyviolation seeked seeking select ' +
	'selectedcandidatepairchange selectend selectionchange selectstart shippingaddresschange ' +
	'shippingoptionchange show signalingstatechange sinkchange slotchange soundend soundstart sourceclose ' +
	'sourceended sourceopen speechend speechstart squeeze squeezeend squeezestart stalled start ' +
	'statechange stop storage submit success suspend sync terminate textformatupdate textupdate timeout ' +
	'timeupdate timezonechange toggle tonechange touchcancel touchend touchmove touchstart track ' +
	'transitioncancel transitionend transitionrun transitionstart typechange uncapturederror ' +
	'unhandledrejection unload unmute update updateend updatefound updatestart upgradeneeded ' +
	'validationstatuschange versionchange visibilitychange visibilitymaskchange voiceschanged ' +
	'volumechange waiting waitingforkey webkitanimationend webkitanimationiteration webkitanimationstart ' +
	'webkitfullscreenchange webkitfullscreenerror webkittransitionend wheel write writeend writestart ' +
	'zoomlevelchange'
).split(' ').map(n => 'on' + n));
const HTML_NS = 'http://www.w3.org/1999/xhtml';
// trustedAttributes and trustedProperties are the attributes and
// properties of HTML elements that take a value of Trusted Types, as
// Chrome's getTypeMapping has them, '*' those of every element.
const trustedAttributes = {
	embed: { src: 'TrustedScriptURL' }, iframe: { srcdoc: 'TrustedHTML' },
	object: { codebase: 'TrustedScriptURL', data: 'TrustedScriptURL' }, script: { src: 'TrustedScriptURL' },
};
const trustedProperties = {
	embed: { src: 'TrustedScriptURL' }, iframe: { srcdoc: 'TrustedHTML' },
	object: { codeBase: 'TrustedScriptURL', data: 'TrustedScriptURL' },
	script: { innerText: 'TrustedScript', src: 'TrustedScriptURL', text: 'TrustedScript', textContent: 'TrustedScript' },
	'*': { innerHTML: 'TrustedHTML', outerHTML: 'TrustedHTML' },
};
const factoryCall = (f, op, n, args) => {
	const s = factories.get(f);
	if (s === undefined) throw new TypeError('Illegal invocation');
	if (args.length < n)
		throw new TypeError(`Failed to execute '${op}' on 'TrustedTypePolicyFactory': ${n} argument${n > 1 ? 's' : ''} required, but only ${args.length} present.`);
	return s;
};
const isHTMLNamespace = ns => ns == null || ns === '' || String(ns) === HTML_NS;
class TrustedTypePolicyFactory {
	constructor(key) {
		if (key !== made) illegal('TrustedTypePolicyFactory');
		factories.set(this, { defaultPolicy: null, emptyHTML: null, emptyScript: null });
	}
	get emptyHTML() {
		const s = factoryCall(this, 'emptyHTML', 0, []);
		return s.emptyHTML ??= makeTrusted('TrustedHTML', '');
	}
	get emptyScript() {
		const s = factoryCall(this, 'emptyScript', 0, []);
		return s.emptyScript ??= makeTrusted('TrustedScript', '');
	}
	get defaultPolicy() { return factoryCall(this, 'defaultPolicy', 0, []).defaultPolicy; }
	createPolicy(policyName, policyOptions = undefined) {
		const s = factoryCall(this, 'createPolicy', 1, arguments);
		const name = String(policyName);
		const options = {};
		if (policyOptions != null) {
			if (typeof policyOptions !== 'object' && typeof policyOptions !== 'function')
				throw new TypeError("Failed to execute 'createPolicy' on 'TrustedTypePolicyFactory': The provided value is not of type 'TrustedTypePolicyOptions'.");
			for (const k of Object.keys(policyOps)) {
				const fn = policyOptions[k];
				if (fn === undefined) continue;
				if (typeof fn !== 'function')
					throw new TypeError(`Failed to execute 'createPolicy' on 'TrustedTypePolicyFactory': Failed to read the '${k}' property from 'TrustedTypePolicyOptions': The given value is not a function.`);
				options[k] = fn;
			}
		}
		if (name === 'default' && s.defaultPolicy !== null)
			throw new TypeError(`Failed to execute 'createPolicy' on 'TrustedTypePolicyFactory': Policy with name "default" already exists.`);
		const p = new TrustedTypePolicy(made, name, options);
		if (name === 'default') s.defaultPolicy = p;
		return p;
	}
	getAttributeType(tagName, attribute, elementNs = '', attrNs = '') {
		factoryCall(this, 'getAttributeType', 2, arguments);
		const tag = String(tagName).toLowerCase(), attr = String(attribute).toLowerCase();
		if (attrNs != null && attrNs !== '') return null;
		if (eventHandlerNames.has(attr)) return 'TrustedScript';
		if (!isHTMLNamespace(elementNs)) return null;
		return Object.hasOwn(trustedAttributes, tag) && Object.hasOwn(trustedAttributes[tag], attr) ? trustedAttributes[tag][attr] : null;
	}
	getPropertyType(tagName, property, elementNs = '') {
		factoryCall(this, 'getPropertyType', 2, arguments);
		const tag = String(tagName).toLowerCase(), prop = String(property);
		if (Object.hasOwn(trustedProperties['*'], prop)) return trustedProperties['*'][prop];
		if (!isHTMLNamespace(elementNs)) return null;
		return Object.hasOwn(trustedProperties, tag) && tag !== '*' && Object.hasOwn(trustedProperties[tag], prop) ? trustedProperties[tag][prop] : null;
	}
	getTypeMapping(ns = '') {
		factoryCall(this, 'getTypeMapping', 0, arguments);
		if (String(ns) !== '' && String(ns) !== HTML_NS) return null;
		const map = {};
		for (const tag of Object.keys(trustedAttributes))
			map[tag] = { attributes: { ...trustedAttributes[tag] }, properties: { ...trustedProperties[tag] } };
		const attributes = {};
		for (const n of eventHandlerNames) attributes[n] = 'TrustedScript';
		map['*'] = { attributes, properties: { ...trustedProperties['*'] } };
		return map;
	}
	isHTML(value) { factoryCall(this, 'isHTML', 1, arguments); return trusted.get(value)?.type === 'TrustedHTML'; }
	isScript(value) { factoryCall(this, 'isScript', 1, arguments); return trusted.get(value)?.type === 'TrustedScript'; }
	isScriptURL(value) { factoryCall(this, 'isScriptURL', 1, arguments); return trusted.get(value)?.type === 'TrustedScriptURL'; }
}
for (const C of [TrustedHTML, TrustedScript, TrustedScriptURL, TrustedTypePolicy, TrustedTypePolicyFactory]) define(C.name, C);
{
	const factory = new TrustedTypePolicyFactory(made);
	Object.defineProperty(g, 'trustedTypes', { ...accessors({ get trustedTypes() { return factory; } }), enumerable: true });
}

if (scope === null) mediaElementMembers();

api.svgOrder();

// Every interface the platform gives the global object, but those of
// modules not yet loaded, which load shapes.
{
	const lazy = new Set(h.platform.map(([name]) => name));
	for (const k of Object.getOwnPropertyNames(g)) {
		if (api.builtins.has(k) || lazy.has(k)) continue;
		const d = Object.getOwnPropertyDescriptor(g, k);
		if ('value' in d) shape(k, d.value);
	}
}

// relocate follows the document to the URL document.open gave it, which
// its session history entry takes.
function relocate() {
	url = null;
	entries[current].url = h.url();
}

api.interfacesMade();
// formdata fires the formdata event of the form whose handle is form as
// it submits, at entries list, as the user's own action if user is set,
// giving back the entries its listeners leave.
function formdata(form, list, user) {
	load('fetch');
	return shared.formdata(api.wrap(form), list, user ? api.fireNative : api.fireTrusted);
}

// historyAt is the document's own entries of the session history and
// which is current, as JSON, the current one where the document is
// scrolled to now, and their classic and navigation API states; go
// traverses them to entry i, as the browser's back and forward buttons do,
// which the user does.
const historyAt = () => {
	const at = [g.scrollX, g.scrollY];
	const list = entries.map((e, i) => ({ url: e.url, key: e.key, id: e.id, scroll: i === current ? at : e.scroll, restoration: e.restoration, initiator: e.initiator,
		referrer: e.referrer, post: e.post }));
	return [JSON.stringify({ at: current, entries: list }), entries.map(e => [e.state, e.navState])];
};
const go = (i, user) => traverse(i, { user });
// prune drops the entries ahead of the current one, as a frame's new
// entry drops them.
const prune = () => {
	entries.splice(current + 1);
	after.splice(0);
};
const indicate = () => {
	if (here().href.includes('#')) scrollToFragment(here().hash.slice(1), false);
};

// follow navigates the window as the element with handle source, a link
// or the submitter of a form that gets, sends it to u; post as the
// submitter of a form that posts sends it, its submission id, with the
// entry list entries, as JSON. A form's navigation is planned, to start in
// a task of its own, in place of any it planned before.
const formOf = el => el?.localName === 'form' ? el : el?.form ?? null;
function follow(u, source) {
	const el = source == null ? null : api.wrap(source);
	const form = formOf(el);
	if (form) plan(form, () => navigate(u, false, { source: el }));
	else navigate(u, false, { source: el });
}
function post(u, id, list, source) {
	const el = source == null ? null : api.wrap(source);
	plan(formOf(el), () => navigate(u, false, { source: el, form: { id, entries: JSON.parse(list) } }), () => h.post(id, null));
}
const planned = new WeakMap();
function plan(form, go, drop = () => {}) {
	planned.get(form)?.drop();
	const p = { drop };
	if (form) planned.set(form, p);
	task(() => {
		if (form && planned.get(form) !== p) return;
		planned.delete(form);
		go();
	});
}

// A document that replaced the initial about:blank window of its frame
// keeps that window, as the HTML Standard's navigation keeps the Window
// of a document of the same origin replacing the initial about:blank
// one: what scripts gave the old window's global, the own properties the
// platform did not, its event handlers and its listeners, in their order,
// are this one's.
const platformKeys = S.platformKeys ??= new WeakMap();
if (scope === null && h.initialWindow()) platformKeys.set(g, new Set(Reflect.ownKeys(g)));
if (scope === null) {
	// The old window's tables are its page's, which a document in a realm
	// of its own does not share.
	const [old, T] = h.adopting() ?? [];
	const platform = old && T.platformKeys?.get(old);
	if (platform) {
		for (const k of Reflect.ownKeys(old)) {
			const d = platform.has(k) || Object.hasOwn(g, k) ? undefined : Reflect.getOwnPropertyDescriptor(old, k);
			if (d) Object.defineProperty(g, k, d);
		}
		for (const l of T.lists.get(old) ?? []) {
			const fn = T.handlerFns.get(l.cb);
			if (fn) g['on' + l.type] = fn;
			else g.addEventListener(l.type, l.cb, { capture: l.capture, once: l.once, passive: l.passive });
		}
	}
}

// The document of Chrome's PDF viewer runs the viewer.
if (h.pdfViewer?.()) load('pdfviewer');

const captureFrames = () => shared.captureFrames?.();
const videoFrames = () => shared.videoFrames?.();
const videoCallbacks = at => shared.videoCallbacks?.(at);
return { closeWatcherEvent, clockDate, tick, captureFrames, videoFrames, videoCallbacks, resized, visibility, resourced, painted, contentful, elementPainted, shifted, fontsChanged, fontsLaidOut, resourcesArrived, eventTimed, eventsPainted, longTask, longFrame, scriptTimed, receive, workerFailed, goKind, goEntries, goUnbox, goBytes, goMap, arrive: arrived, serialize, revive, cloneError, objectPrototype: Object.prototype, renamed, timing, relocate, trustedText, classCall, formdata, animations, navigate: follow, post,
	historyAt, go, prune, indicate, refresh, loaded };
})
