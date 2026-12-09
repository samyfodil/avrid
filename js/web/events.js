// The interfaces of events whose members their init dictionaries give,
// with Touch and TouchList, as Chrome has them.
(function (h, g, api, shared) {
'use strict';
const { needs, illegal, accessors } = api;
const key = Symbol();
const fields = new WeakMap();
const created = api.shared.createdBy ??= new WeakMap();

// The conversions of the members of init dictionaries: each takes the
// value and bad, which throws the TypeError of its member with a message.
const str = v => String(v);
const strOrNull = v => v === null ? null : String(v);
const bool = v => !!v;
const ushort = v => {
	const n = Math.trunc(Number(v));
	return Number.isFinite(n) ? (n % 65536 + 65536) % 65536 : 0;
};
const ulong = v => Number(v) >>> 0;
const long = v => Number(v) | 0;
const double = (v, bad) => {
	const n = Number(v);
	if (!Number.isFinite(n)) bad('The provided double value is non-finite.');
	return n;
};
const float = (v, bad) => Math.fround(double(v, bad));
const doubleOrNull = (v, bad) => v === null ? null : double(v, bad);
// of converts to the interface named type, C(), or null.
const of = (type, C, nullable = true) => (v, bad) => {
	if (v === null && nullable) return null;
	const c = C();
	if (typeof c !== 'function' || !(v instanceof c)) bad(`Failed to convert value to '${type}'.`);
	return v;
};
const oneOf = (values, type) => (v, bad) => {
	const s = String(v);
	if (!values.includes(s)) bad(`The provided value '${s}' is not a valid enum value of type ${type}.`);
	return s;
};

// read converts the members of dictionary dict, init, for interface name:
// each [name, convert, fallback, required], read in the order of their
// names; a fallback that is a function makes the value.
function read(name, dict, members, init) {
	const f = {};
	for (const [k, convert, fallback, required] of [...members].sort((a, b) => a[0] < b[0] ? -1 : 1)) {
		const v = init == null ? undefined : init[k];
		const bad = msg => { throw new TypeError(`Failed to construct '${name}': Failed to read the '${k}' property from '${dict}': ${msg}`); };
		if (v === undefined) {
			if (required) bad('Required member is undefined.');
			f[k] = typeof fallback === 'function' ? fallback() : fallback;
		} else f[k] = convert(v, bad);
	}
	return f;
}
const defaults = members => {
	const f = {};
	for (const [k, , fallback] of members) f[k] = typeof fallback === 'function' ? fallback() : fallback;
	return f;
};
const notDict = (name, dict, init) => {
	if (init != null && typeof init !== 'object' && typeof init !== 'function')
		throw new TypeError(`Failed to construct '${name}': The provided value is not of type '${dict}'.`);
};

// getters gives C's prototype a getter for each member, in order, and a
// setter for those set names.
function getters(C, members, set = {}) {
	for (const [k] of members) {
		const d = accessors({ get [k]() {
			const f = fields.get(this);
			if (!f || !(k in f)) throw new TypeError('Illegal invocation');
			return f[k];
		} });
		if (set[k]) d.set = accessors({ set [k](v) {
			const f = fields.get(this);
			if (!f || !(k in f)) throw new TypeError('Illegal invocation');
			f[k] = set[k](v);
		} }).set;
		Object.defineProperty(C.prototype, k, d);
	}
}

// eventInterface is the interface name of events extending Base, whose
// members its init dictionary gives. Its constructor requires argc
// arguments; one not to be constructed only document.createEvent makes.
function eventInterface(name, Base, members, { argc = 1, construct = true, base, set, methods } = {}) {
	const dict = name + 'Init';
	const C = class extends Base {
		constructor(type, init = undefined) {
			if (type === key) {
				super('');
				fields.set(this, defaults(members));
				return;
			}
			if (!construct) illegal(name);
			needs(name, argc, arguments.length);
			notDict(name, dict, init);
			super(type, base ? base(init) : init);
			fields.set(this, read(name, dict, members, init));
		}
	};
	Object.defineProperty(C, 'name', { value: name });
	getters(C, members, set);
	if (methods) for (const [k, f] of Object.entries(methods)) Object.defineProperty(C.prototype, k, { configurable: true, enumerable: true, writable: true, value: f });
	created.set(C, () => new C(key));
	return C;
}
// reinit initializes event e again, unless it is being dispatched, with
// the arguments of Base's init method and then the members in values.
const reinit = (e, Base, args, values) => {
	const f = fields.get(e);
	if (!f) throw new TypeError('Illegal invocation');
	if (e.eventPhase !== 0) return;
	if (Base === g.UIEvent) Base.prototype.initUIEvent.call(e, ...args);
	else Base.prototype.initEvent.call(e, ...args);
	Object.assign(f, values);
};

const elementOrNull = of('Element', () => g.Element);
const BeforeUnloadEvent = eventInterface('BeforeUnloadEvent', g.Event, [['returnValue', str, '']], { construct: false, set: { returnValue: str } });
const ClipboardEvent = eventInterface('ClipboardEvent', g.Event, [['clipboardData', of('DataTransfer', () => g.DataTransfer), null]]);
const CloseEvent = eventInterface('CloseEvent', g.Event, [['wasClean', bool, false], ['code', ushort, 0], ['reason', str, '']]);
const CommandEvent = eventInterface('CommandEvent', g.Event, [['source', elementOrNull, null], ['command', str, '']]);
const CompositionEvent = eventInterface('CompositionEvent', g.UIEvent, [['data', str, '']], { methods: {
	initCompositionEvent(type, bubbles = false, cancelable = false, view = null, data = '') {
		needs("'initCompositionEvent' on 'CompositionEvent'", 1, arguments.length, true);
		reinit(this, g.UIEvent, [type, bubbles, cancelable, view, 0], { data: String(data) });
	},
} });
const FormDataEvent = eventInterface('FormDataEvent', g.Event, [['formData', of('FormData', () => g.FormData, false), null, true]], { argc: 2 });
const PageTransitionEvent = eventInterface('PageTransitionEvent', g.Event, [['persisted', bool, false]]);
const PageRevealEvent = eventInterface('PageRevealEvent', g.Event, [['viewTransition', of('ViewTransition', () => g.ViewTransition), null]]);
const PageSwapEvent = eventInterface('PageSwapEvent', g.Event, [['viewTransition', of('ViewTransition', () => g.ViewTransition), null],
	['activation', of('NavigationActivation', () => g.NavigationActivation), null]]);
const StorageEvent = eventInterface('StorageEvent', g.Event, [['key', strOrNull, null], ['oldValue', strOrNull, null],
	['newValue', strOrNull, null], ['url', str, ''], ['storageArea', of('Storage', () => g.Storage), null]], { methods: {
	initStorageEvent(type, bubbles = false, cancelable = false, key = null, oldValue = null, newValue = null, url = '', storageArea = null) {
		needs("'initStorageEvent' on 'StorageEvent'", 1, arguments.length, true);
		const s = g.Storage;
		if (storageArea !== null && !(storageArea instanceof s))
			throw new TypeError("Failed to execute 'initStorageEvent' on 'StorageEvent': parameter 8 is not of type 'Storage'.");
		reinit(this, g.Event, [type, bubbles, cancelable], { key: strOrNull(key), oldValue: strOrNull(oldValue),
			newValue: strOrNull(newValue), url: String(url), storageArea });
	},
} });
const ToggleEvent = eventInterface('ToggleEvent', g.Event, [['oldState', str, ''], ['newState', str, ''], ['source', elementOrNull, null]]);

// A TouchList is a list of touches, which a TouchEvent has.
const touchLists = new WeakMap();
class TouchList {
	constructor(k, list) {
		if (k !== key) illegal('TouchList');
		touchLists.set(this, list);
		list.forEach((t, i) => Object.defineProperty(this, i, { value: t, enumerable: true, configurable: true }));
	}
	get length() {
		const l = touchLists.get(this);
		if (!l) throw new TypeError('Illegal invocation');
		return l.length;
	}
	item(index) {
		const l = touchLists.get(this);
		if (!l) throw new TypeError('Illegal invocation');
		needs("'item' on 'TouchList'", 1, arguments.length, true);
		return l[index >>> 0] ?? null;
	}
}
Object.defineProperty(TouchList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });

const touchFields = new WeakMap();
const touchMembers = [['identifier', long, 0, true], ['target', of('EventTarget', () => g.EventTarget, false), null, true],
	['screenX', double, 0], ['screenY', double, 0], ['clientX', double, 0], ['clientY', double, 0], ['pageX', double, 0],
	['pageY', double, 0], ['radiusX', float, 0], ['radiusY', float, 0], ['rotationAngle', float, 0], ['force', float, 0],
	['altitudeAngle', double, 0], ['azimuthAngle', double, 0], ['touchType', oneOf(['direct', 'stylus'], 'TouchType'), 'direct']];
// A Touch is a point of contact on a touch surface.
class Touch {
	constructor(init) {
		needs('Touch', 1, arguments.length);
		if (init === null || typeof init !== 'object' && typeof init !== 'function')
			throw new TypeError("Failed to construct 'Touch': The provided value is not of type 'TouchInit'.");
		touchFields.set(this, read('Touch', 'TouchInit', touchMembers, init));
	}
}
for (const [k] of touchMembers.slice(0, 12)) Object.defineProperty(Touch.prototype, k, accessors({ get [k]() {
	const f = touchFields.get(this);
	if (!f) throw new TypeError('Illegal invocation');
	return f[k];
} }));

const touches = (v, bad) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		bad('The provided value cannot be converted to a sequence.');
	const list = [];
	for (const t of v) {
		if (!(t instanceof Touch)) bad("Failed to convert value to 'Touch'.");
		list.push(t);
	}
	return new TouchList(key, list);
};
const noTouches = () => new TouchList(key, []);
const TouchEvent = eventInterface('TouchEvent', g.UIEvent, [['touches', touches, noTouches], ['targetTouches', touches, noTouches],
	['changedTouches', touches, noTouches], ['altKey', bool, false], ['metaKey', bool, false], ['ctrlKey', bool, false],
	['shiftKey', bool, false]]);

const TextEvent = eventInterface('TextEvent', g.UIEvent, [['data', str, '']], { construct: false, methods: {
	initTextEvent(type, bubbles = false, cancelable = false, view = null, data = undefined) {
		needs("'initTextEvent' on 'TextEvent'", 1, arguments.length, true);
		reinit(this, g.UIEvent, [type, bubbles, cancelable, view, 0], { data: String(data) });
	},
} });

const SecurityPolicyViolationEvent = eventInterface('SecurityPolicyViolationEvent', g.Event, [['documentURI', str, ''],
	['referrer', str, ''], ['blockedURI', str, ''], ['violatedDirective', str, ''], ['effectiveDirective', str, ''],
	['originalPolicy', str, ''], ['disposition', oneOf(['enforce', 'report'], 'SecurityPolicyViolationEventDisposition'), 'enforce'],
	['sourceFile', str, ''], ['statusCode', ushort, 0], ['lineNumber', ulong, 0], ['columnNumber', ulong, 0], ['sample', str, '']],
	{ base: init => ({ bubbles: true, cancelable: init == null ? false : init.cancelable, composed: true }) });

const AnimationPlaybackEvent = eventInterface('AnimationPlaybackEvent', g.Event, [['currentTime', doubleOrNull, null],
	['timelineTime', doubleOrNull, null]]);

const track = (v, bad) => {
	if (v === null) return null;
	if (!['AudioTrack', 'TextTrack', 'VideoTrack'].some(n => typeof g[n] === 'function' && v instanceof g[n]))
		bad("The provided value is not of type '(AudioTrack or TextTrack or VideoTrack)'.");
	return v;
};
const TrackEvent = eventInterface('TrackEvent', g.Event, [['track', track, null]]);
const SnapEvent = eventInterface('SnapEvent', g.Event, [['snapTargetBlock', of('Node', () => g.Node), null],
	['snapTargetInline', of('Node', () => g.Node), null]], { construct: false });
const InterestEvent = eventInterface('InterestEvent', g.Event, [['source', elementOrNull, null]]);
const GamepadEvent = eventInterface('GamepadEvent', g.Event, [['gamepad', of('Gamepad', () => g.Gamepad), null]]);
const BlobEvent = eventInterface('BlobEvent', g.Event, [['data', of('Blob', () => g.Blob, false), null, true], ['timecode', double, 0]], { argc: 2 });
const bufferLength = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
const buffer = nullable => (v, bad) => {
	if (v === null && nullable) return null;
	try {
		bufferLength.call(v);
	} catch {
		bad("Failed to convert value to 'ArrayBuffer'.");
	}
	return v;
};
const MediaKeyMessageEvent = eventInterface('MediaKeyMessageEvent', g.Event, [['messageType', oneOf(['license-request',
	'license-renewal', 'license-release', 'individualization-request'], 'MediaKeyMessageType'), null, true],
['message', buffer(false), null, true]], { argc: 2 });
const MediaEncryptedEvent = eventInterface('MediaEncryptedEvent', g.Event, [['initDataType', str, ''], ['initData', buffer(true), null]]);
const MediaStreamTrackEvent = eventInterface('MediaStreamTrackEvent', g.Event,
	[['track', of('MediaStreamTrack', () => g.MediaStreamTrack, false), null, true]], { argc: 2 });
const MediaStreamEvent = eventInterface('MediaStreamEvent', g.Event, [['stream', of('MediaStream', () => g.MediaStream), null]]);

// The parts of a device's motion: its acceleration and its rate of
// rotation.
const partFields = new WeakMap();
function motionPart(name, names) {
	const C = class {
		constructor(k, f) {
			if (k !== key) illegal(name);
			partFields.set(this, f);
		}
	};
	Object.defineProperty(C, 'name', { value: name });
	for (const n of names) Object.defineProperty(C.prototype, n, accessors({ get [n]() {
		const f = partFields.get(this);
		if (!f) throw new TypeError('Illegal invocation');
		return f[n];
	} }));
	const members = names.map(n => [n, doubleOrNull, null]);
	return [C, (v, bad, member) => new C(key, read('DeviceMotionEvent', `${name}Init`, members, v))];
}
const [DeviceMotionEventAcceleration, acceleration] = motionPart('DeviceMotionEventAcceleration', ['x', 'y', 'z']);
const [DeviceMotionEventRotationRate, rotationRate] = motionPart('DeviceMotionEventRotationRate', ['alpha', 'beta', 'gamma']);
const DeviceMotionEvent = eventInterface('DeviceMotionEvent', g.Event, [['acceleration', acceleration, null],
	['accelerationIncludingGravity', acceleration, null], ['rotationRate', rotationRate, null], ['interval', double, 0]]);
const DeviceOrientationEvent = eventInterface('DeviceOrientationEvent', g.Event, [['alpha', doubleOrNull, null],
	['beta', doubleOrNull, null], ['gamma', doubleOrNull, null], ['absolute', bool, false]]);

// A CookieChangeEvent's lists are frozen arrays of CookieListItems, each
// with only the members of the dictionary it was given.
const cookieItemMembers = [['domain', strOrNull], ['expires', doubleOrNull], ['name', str], ['partitioned', bool], ['path', str],
	['sameSite', oneOf(['strict', 'lax', 'none'], 'CookieSameSite')], ['secure', bool], ['value', str]];
const cookieItems = (v, bad) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		bad('The provided value cannot be converted to a sequence.');
	return Object.freeze(Array.from(v, item => {
		if (item != null && typeof item !== 'object' && typeof item !== 'function') bad("The provided value is not of type 'CookieListItem'.");
		const o = {};
		for (const [k, convert] of cookieItemMembers) {
			const x = item?.[k];
			if (x !== undefined) o[k] = convert(x, bad);
		}
		return o;
	}));
};
const noCookies = () => Object.freeze([]);
const CookieChangeEvent = eventInterface('CookieChangeEvent', g.Event, [['changed', cookieItems, noCookies], ['deleted', cookieItems, noCookies]]);

return { BeforeUnloadEvent, ClipboardEvent, CloseEvent, CommandEvent, CompositionEvent, FormDataEvent, PageTransitionEvent,
	PageRevealEvent, PageSwapEvent, StorageEvent, ToggleEvent, TouchEvent, Touch, TouchList, TextEvent,
	SecurityPolicyViolationEvent, AnimationPlaybackEvent, TrackEvent, SnapEvent, InterestEvent, GamepadEvent, BlobEvent,
	DeviceMotionEvent, DeviceMotionEventAcceleration, DeviceMotionEventRotationRate, DeviceOrientationEvent,
	MediaKeyMessageEvent, MediaEncryptedEvent, MediaStreamTrackEvent, MediaStreamEvent, CookieChangeEvent };
})
