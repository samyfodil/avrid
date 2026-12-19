// The media APIs beyond the media elements, as Chrome has them: the Media
// Session API, navigator.mediaSession and the metadata a page gives it;
// the Media Capabilities API, navigator.mediaCapabilities, whose answer for
// each configuration it accepts is that nothing decodes or encodes it, as
// the media elements play nothing; Encrypted Media Extensions, for which
// no key system is supported, as Clear Key's need a codec that is; and
// media capture, navigator.mediaDevices, which finds no camera, microphone
// or speaker, as the browser has none, and the streams scripts make.
(function (h, g, api, shared) {
'use strict';
const { DOMException, EventTarget, needs, illegal, document, accessors, setTimer } = api;
const made = Symbol();
const failed = (iface, op) => `Failed to execute '${op}' on '${iface}': `;

// dict converts v, a dictionary of type name, as WebIDL does: the members
// of each of levels, [dictionary, members], base first, each [name,
// convert, required] in the order of their names; bad throws with what
// went wrong.
function dict(v, name, levels, bad) {
	if (v != null && typeof v !== 'object' && typeof v !== 'function') bad(`The provided value is not of type '${name}'.`);
	const out = {};
	for (const [d, members] of levels)
		for (const [k, convert, required] of members) {
			const x = v == null ? undefined : v[k];
			const inner = msg => bad(`Failed to read the '${k}' property from '${d}': ${msg}`);
			if (x !== undefined) out[k] = convert(x, inner);
			else if (required) inner('Required member is undefined.');
		}
	return out;
}
const str = v => `${v}`;
const bool = v => !!v;
const num = v => Number(v);
const finite = (v, bad) => {
	const n = Number(v);
	if (!Number.isFinite(n)) bad('The provided double value is non-finite.');
	return n;
};
const oneOf = (type, values) => (v, bad) => {
	const s = str(v);
	if (!values.includes(s)) bad(`The provided value '${s}' is not a valid enum value of type ${type}.`);
	return s;
};
const seq = item => (v, bad) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		bad('The provided value cannot be converted to a sequence.');
	return Array.from(v, x => item(x, bad));
};
const sub = (name, members) => (v, bad) => dict(v, name, [[name, members]], bad);

// ── Media Session ─────────────────────────────────────────────────────

const mediaImage = sub('MediaImage', [['sizes', str], ['src', str, true], ['type', str]]);
// images resolves the artwork a script gave, against the document's base
// URL, as bad has it fail.
const images = (list, bad) => list.map(i => {
	let src;
	try {
		src = new g.URL(i.src, document.baseURI).href;
	} catch {
		bad(`'${i.src}' can't be resolved to a valid URL.`);
	}
	return { sizes: i.sizes ?? '', src, type: i.type ?? '' };
});
const artworkOf = (list, frozen) => Object.freeze(list.map(i => frozen ? Object.freeze({ ...i }) : { ...i }));

const chapters = new WeakMap();
const chapterOf = o => chapters.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
class ChapterInformation {
	constructor(key, init) {
		if (key !== made) illegal('ChapterInformation');
		chapters.set(this, init);
	}
	get title() { return chapterOf(this).title; }
	get startTime() { return chapterOf(this).startTime; }
	get artwork() { return artworkOf(chapterOf(this).artwork, false); }
}

const metadatas = new WeakMap();
const metadataOf = o => metadatas.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
const chapterInit = sub('ChapterInformationInit', [['artwork', seq(mediaImage)], ['startTime', finite], ['title', str]]);
class MediaMetadata {
	constructor(init = undefined) {
		const bad = msg => { throw new TypeError(`Failed to construct 'MediaMetadata': ${msg}`); };
		const d = dict(init, 'MediaMetadataInit', [['MediaMetadataInit', [['album', str], ['artist', str],
			['artwork', seq(mediaImage)], ['chapterInfo', seq(chapterInit)], ['title', str]]]], bad);
		metadatas.set(this, {
			title: d.title ?? '', artist: d.artist ?? '', album: d.album ?? '',
			artwork: images(d.artwork ?? [], bad),
			chapters: Object.freeze((d.chapterInfo ?? []).map(c => new ChapterInformation(made,
				{ title: c.title ?? '', startTime: c.startTime ?? 0, artwork: images(c.artwork ?? [], bad) }))),
		});
	}
	get title() { return metadataOf(this).title; }
	set title(v) { metadataOf(this).title = str(v); }
	get artist() { return metadataOf(this).artist; }
	set artist(v) { metadataOf(this).artist = str(v); }
	get album() { return metadataOf(this).album; }
	set album(v) { metadataOf(this).album = str(v); }
	get artwork() { return artworkOf(metadataOf(this).artwork, true); }
	set artwork(v) {
		const m = metadataOf(this);
		const bad = msg => { throw new TypeError(`Failed to set the 'artwork' property on 'MediaMetadata': ${msg}`); };
		m.artwork = images(seq(mediaImage)(v, bad), bad);
	}
	get chapterInfo() { return Object.freeze([...metadataOf(this).chapters]); }
}

const actions = ['play', 'pause', 'seekbackward', 'seekforward', 'previoustrack', 'nexttrack', 'skipad', 'stop', 'seekto',
	'togglemicrophone', 'togglecamera', 'hangup', 'previousslide', 'nextslide', 'enterpictureinpicture'];
const playbackStates = ['none', 'paused', 'playing'];
const sessions = new WeakMap();
const sessionOf = o => sessions.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
class MediaSession {
	constructor(key) {
		if (key !== made) illegal('MediaSession');
		sessions.set(this, { metadata: null, playbackState: 'none', handlers: new Map(), position: null, microphone: false, camera: false });
	}
	get metadata() { return sessionOf(this).metadata; }
	set metadata(v) {
		const s = sessionOf(this);
		if (v != null && !metadatas.has(v))
			throw new TypeError("Failed to set the 'metadata' property on 'MediaSession': Failed to convert value to 'MediaMetadata'.");
		s.metadata = v ?? null;
	}
	get playbackState() { return sessionOf(this).playbackState; }
	set playbackState(v) {
		const s = sessionOf(this);
		v = str(v);
		if (playbackStates.includes(v)) s.playbackState = v;
	}
	setActionHandler(action, handler) {
		const s = sessionOf(this), f = failed('MediaSession', 'setActionHandler');
		needs("'setActionHandler' on 'MediaSession'", 2, arguments.length, true);
		action = str(action);
		if (!actions.includes(action)) throw new TypeError(`${f}The provided value '${action}' is not a valid enum value of type MediaSessionAction.`);
		if (handler != null && typeof handler !== 'function') throw new TypeError(`${f}parameter 2 is not of type 'Function'.`);
		if (handler == null) s.handlers.delete(action);
		else s.handlers.set(action, handler);
	}
	setCameraActive(active) {
		const s = sessionOf(this);
		needs("'setCameraActive' on 'MediaSession'", 1, arguments.length, true);
		s.camera = !!active;
	}
	setMicrophoneActive(active) {
		const s = sessionOf(this);
		needs("'setMicrophoneActive' on 'MediaSession'", 1, arguments.length, true);
		s.microphone = !!active;
	}
	setPositionState(state = undefined) {
		const s = sessionOf(this), f = failed('MediaSession', 'setPositionState');
		const bad = msg => { throw new TypeError(f + msg); };
		const p = dict(state, 'MediaPositionState', [['MediaPositionState', [['duration', num], ['playbackRate', finite], ['position', finite]]]], bad);
		if (p.duration === undefined && p.playbackRate === undefined && p.position === undefined) {
			s.position = null;
			return;
		}
		if (p.duration === undefined) bad('The duration must be provided.');
		if (Number.isNaN(p.duration)) bad('The provided duration cannot be NaN.');
		if (p.duration < 0) bad('The provided duration cannot be less than zero.');
		if (p.position < 0) bad('The provided position cannot be less than zero.');
		if (p.position > p.duration) bad('The provided position cannot be greater than the duration.');
		if (p.playbackRate === 0) bad('The provided playbackRate cannot be equal to zero.');
		s.position = { duration: p.duration, playbackRate: p.playbackRate ?? 1, position: p.position ?? 0 };
	}
}

// ── Media Capabilities ────────────────────────────────────────────────

const tchar = /[!#$%&'*+.^_`|~0-9A-Za-z-]/;
// contentType parses s as Blink parses a content type: its MIME type, as
// written, and the names of its parameters, or null if it is not one.
function contentType(s) {
	let i = 0;
	const space = () => { while (i < s.length && ' \t\r\n'.includes(s[i])) i++; };
	const token = () => {
		space();
		const j = i;
		while (i < s.length && tchar.test(s[i])) i++;
		return s.slice(j, i);
	};
	const take = c => (space(), s[i] === c ? (i++, true) : false);
	const type = token();
	if (!type || !take('/')) return null;
	const subtype = token();
	if (!subtype) return null;
	const names = [];
	for (space(); i < s.length; space()) {
		if (!take(';')) return null;
		const name = token().toLowerCase();
		if (!name || !take('=')) return null;
		space();
		if (s[i] === '"') {
			for (i++; i < s.length && s[i] !== '"'; i++) if (s[i] === '\\') i++;
			if (i++ >= s.length) return null;
		} else if (!token()) return null;
		if (names.includes(name)) return null;
		names.push(name);
	}
	return { mime: type + '/' + subtype, names };
}
// validType is whether s is a content type Chrome takes for a stream of
// kind ('video/' or 'audio/'): of that kind, or of an application's but
// for WebRTC, with no parameter but codecs but for WebRTC.
function validType(s, kind, webrtc) {
	const t = contentType(s);
	if (!t || !t.mime.startsWith(kind) && (webrtc || !t.mime.startsWith('application/'))) return false;
	return webrtc || t.names.length === 0 || t.names.length === 1 && t.names[0] === 'codecs';
}

const video = sub('VideoConfiguration', [['bitrate', num, true], ['colorGamut', oneOf('ColorGamut', ['srgb', 'p3', 'rec2020'])],
	['contentType', str, true], ['framerate', finite, true], ['hasAlphaChannel', bool],
	['hdrMetadataType', oneOf('HdrMetadataType', ['smpteSt2086', 'smpteSt2094-10', 'smpteSt2094-40'])], ['height', num, true],
	['scalabilityMode', str], ['spatialScalability', bool], ['transferFunction', oneOf('TransferFunction', ['srgb', 'pq', 'hlg'])],
	['width', num, true]]);
const audio = sub('AudioConfiguration', [['bitrate', num], ['channels', str], ['contentType', str, true], ['samplerate', num],
	['spatialRendering', bool]]);
const requirement = oneOf('MediaKeysRequirement', ['required', 'optional', 'not-allowed']);
const track = sub('KeySystemTrackConfiguration', [['encryptionScheme', v => v === null ? null : str(v)], ['robustness', str]]);
const keySystem = sub('MediaCapabilitiesKeySystemConfiguration', [['audio', track], ['distinctiveIdentifier', requirement],
	['initDataType', str], ['keySystem', str, true], ['persistentState', requirement], ['sessionTypes', seq(str)], ['video', track]]);
const streams = ['MediaConfiguration', [['audio', audio], ['video', video]]];

// checkStreams throws what Chrome does for configuration c with no
// stream, or one it takes for no stream of its kind.
function checkStreams(c, decode, webrtc, bad) {
	if (c.video && !validType(c.video.contentType, 'video/', webrtc) || c.video && !(c.video.framerate > 0) ||
		c.video && c.video.scalabilityMode !== undefined && (!webrtc || decode) ||
		c.video && c.video.spatialScalability !== undefined && (!webrtc || !decode))
		bad('The video configuration dictionary is not valid.');
	if (c.audio && !validType(c.audio.contentType, 'audio/', webrtc)) bad('The audio configuration dictionary is not valid.');
}
const none = () => ({ powerEfficient: false, smooth: false, supported: false, keySystemAccess: null });

const capabilities = new WeakSet();
class MediaCapabilities {
	constructor(key) {
		if (key !== made) illegal('MediaCapabilities');
		capabilities.add(this);
	}
	async decodingInfo(configuration) {
		const bad = msg => { throw new TypeError(failed('MediaCapabilities', 'decodingInfo') + msg); };
		if (!capabilities.has(this)) bad('Illegal invocation');
		needs("'decodingInfo' on 'MediaCapabilities'", 1, arguments.length, true);
		const c = dict(configuration, 'MediaDecodingConfiguration', [streams, ['MediaDecodingConfiguration', [['keySystemConfiguration', keySystem],
			['type', oneOf('MediaDecodingType', ['file', 'media-source', 'webrtc']), true]]]], bad);
		const webrtc = c.type === 'webrtc';
		if (!c.video && !c.audio) bad('The configuration dictionary has neither |video| nor |audio| specified and needs at least one of them.');
		const k = c.keySystemConfiguration;
		if (k && webrtc) bad('The keySystemConfiguration object cannot be set for webrtc MediaDecodingType.');
		if (k?.audio && !c.audio) bad('The keySystemConfiguration object contains an audio property but the root configuration has no audio configuration.');
		if (k?.video && !c.video) bad('The keySystemConfiguration object contains a video property but the root configuration has no video configuration.');
		checkStreams(c, true, webrtc, bad);
		return none();
	}
	async encodingInfo(configuration) {
		const bad = msg => { throw new TypeError(failed('MediaCapabilities', 'encodingInfo') + msg); };
		if (!capabilities.has(this)) bad('Illegal invocation');
		needs("'encodingInfo' on 'MediaCapabilities'", 1, arguments.length, true);
		const c = dict(configuration, 'MediaEncodingConfiguration', [streams, ['MediaEncodingConfiguration',
			[['type', oneOf('MediaEncodingType', ['record', 'webrtc']), true]]]], bad);
		// Chrome takes no recording's configuration.
		if (c.type === 'record') bad("The provided value 'record' is not a valid enum value of type MediaEncodingType.");
		if (!c.video && !c.audio) bad('The configuration dictionary has neither |video| nor |audio| specified and needs at least one of them.');
		checkStreams(c, false, true, bad);
		return none();
	}
}

// ── Interfaces of which no instance is made ─────────────────────────

// shell is interface name, extending Base, of which no instance is made:
// its members, in order, each [name, kind, length], kind 'get', 'attr',
// 'op' or 'promise', and then those of after, which follow its
// constructor, fail as Chrome's do for an object not of the interface.
function shell(name, Base, members, after = []) {
	const C = Base ? class extends Base { constructor() { illegal(name); } } : class { constructor() { illegal(name); } };
	Object.defineProperty(C, 'name', { value: name });
	const add = ([k, kind, length = 0]) => {
		const no = () => { throw new TypeError('Illegal invocation'); };
		let d;
		if (kind === 'get') d = accessors({ get [k]() { no(); } });
		else if (kind === 'attr') d = accessors({ get [k]() { no(); }, set [k](v) { no(); } });
		else {
			const f = kind === 'promise'
				? { [k]() { return Promise.reject(new TypeError(`${failed(name, k)}Illegal invocation`)); } }[k]
				: { [k]() { no(); } }[k];
			Object.defineProperty(f, 'length', { value: length });
			d = { configurable: true, enumerable: true, writable: true, value: f };
		}
		Object.defineProperty(C.prototype, k, d);
	};
	members.forEach(add);
	if (after.length) {
		api.shape(name, C);
		after.forEach(add);
	}
	return C;
}

// ── Encrypted Media Extensions ────────────────────────────────────────

const MediaKeySystemAccess = shell('MediaKeySystemAccess', null, [['keySystem', 'get'], ['createMediaKeys', 'promise'],
	['getConfiguration', 'op']]);
const MediaKeys = shell('MediaKeys', null, [['createSession', 'op'], ['setServerCertificate', 'promise', 1]],
	[['getStatusForPolicy', 'promise']]);
const MediaKeySession = shell('MediaKeySession', EventTarget, [['sessionId', 'get'], ['expiration', 'get'], ['closed', 'get'],
	['keyStatuses', 'get'], ['onkeystatuseschange', 'attr'], ['onmessage', 'attr'], ['close', 'promise'],
	['generateRequest', 'promise', 2], ['load', 'promise', 1], ['remove', 'promise'], ['update', 'promise', 1]]);
const MediaKeyStatusMap = shell('MediaKeyStatusMap', null, [['size', 'get'], ['get', 'op', 1], ['has', 'op', 1],
	['entries', 'op'], ['forEach', 'op', 1], ['keys', 'op'], ['values', 'op']]);
Object.defineProperty(MediaKeyStatusMap.prototype, Symbol.iterator, { configurable: true, writable: true,
	value: MediaKeyStatusMap.prototype.entries });

const mediaCapability = sub('MediaKeySystemMediaCapability', [['contentType', str],
	['encryptionScheme', v => v === null ? null : str(v)], ['robustness', str]]);
const keySystemConfiguration = sub('MediaKeySystemConfiguration', [['audioCapabilities', seq(mediaCapability)],
	['distinctiveIdentifier', requirement], ['initDataTypes', seq(str)], ['label', str], ['persistentState', requirement],
	['sessionTypes', seq(str)], ['videoCapabilities', seq(mediaCapability)]]);
// requestMediaKeySystemAccess is Navigator's: no key system is supported.
async function requestMediaKeySystemAccess(keySystem, supportedConfigurations) {
	const bad = msg => { throw new TypeError(failed('Navigator', 'requestMediaKeySystemAccess') + msg); };
	needs("'requestMediaKeySystemAccess' on 'Navigator'", 2, arguments.length, true);
	keySystem = str(keySystem);
	const configurations = seq(keySystemConfiguration)(supportedConfigurations, bad);
	if (keySystem === '') bad('The keySystem parameter is empty.');
	if (configurations.length === 0) bad('The supportedConfigurations parameter is empty.');
	throw new DOMException('Unsupported keySystem or supportedConfigurations.', 'NotSupportedError');
}

// ── Media capture and streams ─────────────────────────────────────────

// order puts the members names of C's prototype in that order, after the
// others.
const order = (C, names) => {
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(C.prototype, k);
		delete C.prototype[k];
		Object.defineProperty(C.prototype, k, d);
	}
};
const notFound = () => new DOMException('Requested device not found', 'NotFoundError');

const MediaStreamTrack = shell('MediaStreamTrack', EventTarget, [['kind', 'get'], ['id', 'get'], ['label', 'get'],
	['enabled', 'attr'], ['muted', 'get'], ['onmute', 'attr'], ['onunmute', 'attr'], ['readyState', 'get'], ['onended', 'attr'],
	['stats', 'get'], ['contentHint', 'attr'], ['applyConstraints', 'promise'], ['clone', 'op'], ['getCapabilities', 'op'],
	['getConstraints', 'op'], ['getSettings', 'op'], ['stop', 'op'], ['oncapturehandlechange', 'attr'], ['getCaptureHandle', 'op']]);
// A remote track is a receiver's: it is muted, as no media arrives, and
// ends, firing nothing, when its transceiver stops.
const tracks = new WeakMap();
const trackOf = t => tracks.get(t) ?? (() => { throw new TypeError('Illegal invocation'); })();
{
	const p = MediaStreamTrack.prototype;
	const get = (k, fn) => Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), get: { [k]() { return fn(trackOf(this)); } }[k] });
	const attr = (k, fn, set) => {
		get(k, fn);
		Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), set: { [k](v) { set(trackOf(this), v); } }[k] });
	};
	const op = (k, fn) => {
		const f = Object.defineProperty({ [k](...a) { return fn(trackOf(this), this, ...a); } }[k], 'length', { value: p[k].length });
		Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), value: f });
	};
	get('kind', t => t.kind);
	get('id', t => t.id);
	get('label', t => t.label);
	attr('enabled', t => t.enabled, (t, v) => { t.enabled = !!v; });
	get('muted', t => t.muted);
	get('readyState', t => t.state);
	attr('contentHint', t => t.hint, (t, v) => {
		const h = String(v);
		if (['', 'speech', 'speech-recognition', 'music', 'motion', 'detail', 'text'].includes(h)) t.hint = h;
	});
	op('getSettings', t => t.kind === 'audio' ? { deviceId: t.id, sampleSize: 16 } : { deviceId: t.id });
	op('getConstraints', () => ({}));
	op('getCapabilities', () => ({}));
	op('stop', t => { t.state = 'ended'; });
	op('clone', t => remoteTrack(t.kind, g.crypto.randomUUID(), t).track);
}
function remoteTrack(kind, id, from = null) {
	const track = Reflect.construct(EventTarget, [], MediaStreamTrack);
	const t = { kind, id, label: id, enabled: from?.enabled ?? true, muted: true, state: from?.state ?? 'live', hint: from?.hint ?? '' };
	tracks.set(track, t);
	return {
		track,
		end() { t.state = 'ended'; },
	};
}
shared.remoteTrack = (kind, id) => remoteTrack(kind, id);
const MediaDeviceInfo = shell('MediaDeviceInfo', null, [['deviceId', 'get'], ['kind', 'get'], ['label', 'get'], ['groupId', 'get'],
	['toJSON', 'op']]);
const InputDeviceInfo = shell('InputDeviceInfo', MediaDeviceInfo, [['getCapabilities', 'op']]);

// A MediaStream has no tracks, as there is nothing to capture them from.
const streamIds = new WeakMap();
const streamId = o => streamIds.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
const notTrack = op => new TypeError(`${failed('MediaStream', op)}parameter 1 is not of type 'MediaStreamTrack'.`);
class MediaStream extends EventTarget {
	constructor(streamOrTracks = undefined) {
		const f = "Failed to construct 'MediaStream': ";
		if (streamOrTracks !== undefined && !streamIds.has(streamOrTracks)) {
			if (streamOrTracks === null || typeof streamOrTracks !== 'object' || typeof streamOrTracks[Symbol.iterator] !== 'function')
				throw new TypeError(f + 'Overload resolution failed.');
			for (const t of streamOrTracks) throw new TypeError(f + "Failed to convert value to 'MediaStreamTrack'.");
		}
		super();
		streamIds.set(this, g.crypto.randomUUID());
	}
	get id() { return streamId(this); }
	get active() { return streamId(this), false; }
	addTrack(track) {
		streamId(this);
		needs("'addTrack' on 'MediaStream'", 1, arguments.length, true);
		throw notTrack('addTrack');
	}
	clone() { return streamId(this), new MediaStream(); }
	getAudioTracks() { return streamId(this), []; }
	getTrackById(trackId) {
		streamId(this);
		needs("'getTrackById' on 'MediaStream'", 1, arguments.length, true);
		return null;
	}
	getTracks() { return streamId(this), []; }
	getVideoTracks() { return streamId(this), []; }
	removeTrack(track) {
		streamId(this);
		needs("'removeTrack' on 'MediaStream'", 1, arguments.length, true);
		throw notTrack('removeTrack');
	}
}
api.eventHandlers(MediaStream.prototype, ['addtrack', 'removetrack', 'active', 'inactive']);
order(MediaStream, 'addTrack clone getAudioTracks getTrackById getTracks getVideoTracks removeTrack');

class OverconstrainedError extends DOMException {
	constructor(constraint, message = undefined) {
		needs('OverconstrainedError', 1, arguments.length);
		super(message, 'OverconstrainedError');
		constraints.set(this, str(constraint));
	}
	get constraint() { return constraints.get(this) ?? (() => { throw new TypeError('Illegal invocation'); })(); }
}
const constraints = new WeakMap();

const supportedConstraints = ['aspectRatio', 'autoGainControl', 'brightness', 'channelCount', 'colorTemperature', 'contrast',
	'deviceId', 'displaySurface', 'echoCancellation', 'exposureCompensation', 'exposureMode', 'exposureTime', 'facingMode',
	'focusDistance', 'focusMode', 'frameRate', 'groupId', 'height', 'iso', 'latency', 'noiseSuppression', 'pan', 'pointsOfInterest',
	'resizeMode', 'restrictOwnAudio', 'sampleRate', 'sampleSize', 'saturation', 'sharpness', 'suppressLocalAudioPlayback', 'tilt',
	'torch', 'voiceIsolation', 'whiteBalanceMode', 'width', 'zoom'];
// constraintsDict checks constraints are getUserMedia's dictionary, and
// requested that they ask for audio or video, each a boolean or, as an
// object, null too, constraints, as bad has them fail.
function constraintsDict(constraints, bad) {
	if (constraints != null && typeof constraints !== 'object' && typeof constraints !== 'function')
		bad("The provided value is not of type 'UserMediaStreamConstraints'.");
}
function requested(constraints, bad) {
	const asks = v => v !== undefined && (v === null || typeof v === 'object' || typeof v === 'function' || !!v);
	if (!asks(constraints?.audio) && !asks(constraints?.video)) bad('At least one of audio and video must be requested');
}
const devicesSet = new WeakSet();
const devicesCheck = (o, op) => {
	if (!devicesSet.has(o)) throw new TypeError(op ? `${failed('MediaDevices', op)}Illegal invocation` : 'Illegal invocation');
};
class MediaDevices extends EventTarget {
	constructor(key) {
		if (key !== made) illegal('MediaDevices');
		super();
		devicesSet.add(this);
	}
	async enumerateDevices() {
		devicesCheck(this, 'enumerateDevices');
		return [];
	}
	getSupportedConstraints() {
		devicesCheck(this);
		return Object.fromEntries(supportedConstraints.map(k => [k, true]));
	}
	async getUserMedia(constraints = undefined) {
		devicesCheck(this, 'getUserMedia');
		const bad = msg => { throw new TypeError(failed('MediaDevices', 'getUserMedia') + msg); };
		constraintsDict(constraints, bad);
		requested(constraints, bad);
		throw notFound();
	}
	async getDisplayMedia(options = undefined) {
		devicesCheck(this, 'getDisplayMedia');
		if (options != null && typeof options !== 'object' && typeof options !== 'function')
			throw new TypeError(`${failed('MediaDevices', 'getDisplayMedia')}The provided value is not of type 'DisplayMediaStreamOptions'.`);
		throw new DOMException('Permission denied by system', 'NotAllowedError');
	}
	setCaptureHandleConfig(config = undefined) {
		devicesCheck(this);
		const f = failed('MediaDevices', 'setCaptureHandleConfig');
		const c = dict(config, 'CaptureHandleConfig', [['CaptureHandleConfig', [['exposeOrigin', bool], ['handle', str],
			['permittedOrigins', seq(str)]]]], msg => { throw new TypeError(f + msg); });
		if ((c.handle ?? '').length > 1024) throw new TypeError(f + 'Handle length exceeds 1024 16-bit characters.');
		if (g.top !== g) throw new DOMException(f + 'Can only be called from the top-level document.', 'InvalidStateError');
		const origins = c.permittedOrigins ?? [];
		for (const o of origins) {
			if (o === '*') {
				if (origins.length !== 1) throw new DOMException(f + 'Wildcard only valid in isolation.', 'NotSupportedError');
				continue;
			}
			let origin = 'null';
			try {
				origin = new g.URL(o).origin;
			} catch {}
			if (origin === 'null') throw new DOMException(f + 'Invalid origin encountered.', 'NotSupportedError');
		}
	}
}
api.eventHandlers(MediaDevices.prototype, ['devicechange']);
order(MediaDevices, 'enumerateDevices getSupportedConstraints getUserMedia getDisplayMedia setCaptureHandleConfig');

// legacyGetUserMedia is Navigator's getUserMedia, or webkitGetUserMedia,
// which calls back with what getUserMedia settles with.
const legacyGetUserMedia = name => ({ [name](constraints, successCallback, errorCallback) {
	const f = failed('Navigator', name), bad = msg => { throw new TypeError(f + msg); };
	needs(`'${name}' on 'Navigator'`, 3, arguments.length, true);
	constraintsDict(constraints, bad);
	if (typeof successCallback !== 'function') bad("parameter 2 is not of type 'Function'.");
	if (typeof errorCallback !== 'function') bad("parameter 3 is not of type 'Function'.");
	requested(constraints, bad);
	setTimer(() => errorCallback(notFound()), 0, [], false);
} })[name];

return { MediaSession, MediaMetadata, ChapterInformation, MediaCapabilities, MediaKeySystemAccess, MediaKeys, MediaKeySession,
	MediaKeyStatusMap, MediaDevices, MediaDeviceInfo, InputDeviceInfo, MediaStream, MediaStreamTrack, OverconstrainedError,
	session: new MediaSession(made), capabilities: new MediaCapabilities(made), devices: new MediaDevices(made),
	requestMediaKeySystemAccess, getUserMedia: legacyGetUserMedia('getUserMedia'), webkitGetUserMedia: legacyGetUserMedia('webkitGetUserMedia'),
	isStream: v => streamIds.has(v) };
})
