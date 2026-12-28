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
const task = fn => setTimer(fn, 0, [], false);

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
const CanvasCaptureMediaStreamTrack = shell('CanvasCaptureMediaStreamTrack', MediaStreamTrack, [['canvas', 'get'],
	['requestFrame', 'op']]);
// A track's state: its kind, id, label, enabled, muted and ready states,
// content hint, constraints, the source it and its clones take media from
// and the streams it is in. A source is a receiver's, which is muted as
// no media arrives; a canvas's, as HTMLCanvasElementCapture makes it, of
// the size the canvas had then and the frame rate asked for; or a
// MediaStreamAudioDestinationNode's.
const tracks = new WeakMap();
const trackOf = t => tracks.get(t) ?? (() => { throw new TypeError('Illegal invocation'); })();
const isTrack = v => tracks.has(v);
// A track is an object of a component, which the tracks of a stream a
// media element plays and captures share: its id, enabled state and
// content hint are the component's, its other state each track's own.
function newTrack(kind, source, label, from = null) {
	// A canvas track's clone is live while its source is, which stops as
	// its last track ends.
	let state = from?.state ?? 'live';
	if (source.type === 'canvas' && from) state = source.live > 0 ? 'live' : 'ended';
	const comp = { id: g.crypto.randomUUID(), enabled: from?.comp.enabled ?? true, hint: from?.comp.hint ?? '', live: state === 'live', tracks: new Set() };
	if (comp.live) source.live = (source.live ?? 0) + 1;
	const C = source.type === 'canvas' ? CanvasCaptureMediaStreamTrack : MediaStreamTrack;
	return trackObject(C, kind, source, label, comp, state, from?.muted ?? source.type === 'remote');
}
function trackObject(C, kind, source, label, comp, state, muted) {
	const track = Reflect.construct(EventTarget, [], C);
	const t = { obj: track, kind, comp, label, source, streams: new Set(), stats: null, constraints: {}, muted, state };
	tracks.set(track, t);
	comp.tracks.add(t);
	(source.tracks ??= new Set()).add(t);
	return track;
}
// shareTrack is another track of track's component, as
// MediaStream::Create makes of a descriptor's.
function shareTrack(track) {
	const t = trackOf(track);
	return trackObject(MediaStreamTrack, t.kind, t.source, t.label, t.comp, t.state, t.muted);
}
// ended ends track t, as MediaStreamTrackImpl::stopTrack does: its
// component stops, ending the other tracks of it, which fire ended, and
// the source with it as its last.
function ended(t) {
	if (t.state === 'ended') return;
	t.state = 'ended';
	propagate(t);
	if (!t.comp.live) return;
	t.comp.live = false;
	t.source.audio?.stop(t.comp);
	for (const x of t.comp.tracks) sourceEnded(x);
	if (--t.source.live === 0) uncapture(t.source);
}
// propagate tells track t's sinks and streams that it ended, as
// MediaStreamTrackImpl::PropagateTrackEnded does.
function propagate(t) {
	for (const k of [...t.sinks ?? []]) k.ended();
	for (const s of [...t.streams]) trackEnded(s);
}
// sourceEnded ends track t as its source stops, which fires ended.
function sourceEnded(t) {
	if (t.state === 'ended') return;
	t.state = 'ended';
	api.fireNative(t.obj, new Event('ended'));
	propagate(t);
}
// An audio track's stats count no frames, as none are delivered.
const statNames = ['deliveredFrames', 'deliveredFramesDuration', 'totalFrames', 'totalFramesDuration', 'latency', 'averageLatency',
	'minimumLatency', 'maximumLatency'];
const MediaStreamTrackAudioStats = shell('MediaStreamTrackAudioStats', null, [...statNames.map(k => [k, 'get']), ['resetLatency', 'op'],
	['toJSON', 'op']]);
const audioStats = new WeakSet();
{
	const p = MediaStreamTrackAudioStats.prototype;
	const stats = o => {
		if (!audioStats.has(o)) throw new TypeError('Illegal invocation');
	};
	for (const k of statNames) Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), get: { [k]() { return stats(this), 0; } }[k] });
	const op = (k, fn) => Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), value: { [k]() { stats(this); return fn(this); } }[k] });
	op('resetLatency', () => {});
	op('toJSON', o => Object.fromEntries(statNames.map(k => [k, o[k]])));
}
const hints = { audio: ['', 'speech', 'music'], video: ['', 'motion', 'detail', 'text'] };
{
	const p = MediaStreamTrack.prototype;
	const get = (k, fn) => Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), get: { [k]() { return fn(trackOf(this)); } }[k] });
	const attr = (k, fn, set) => {
		get(k, fn);
		Object.defineProperty(p, k, { ...Object.getOwnPropertyDescriptor(p, k), set: { [k](v) { set(trackOf(this), v); } }[k] });
	};
	const op = (k, fn, P = p) => {
		const f = Object.defineProperty({ [k](...a) { return fn(trackOf(this), this, ...a); } }[k], 'length', { value: P[k].length });
		Object.defineProperty(P, k, { ...Object.getOwnPropertyDescriptor(P, k), value: f });
	};
	get('kind', t => t.kind);
	get('id', t => t.comp.id);
	get('label', t => t.label);
	attr('enabled', t => t.comp.enabled, (t, v) => {
		t.comp.enabled = !!v;
		t.source.audio?.enabled(t.comp);
	});
	get('muted', t => t.muted);
	get('readyState', t => t.state);
	attr('contentHint', t => t.comp.hint, (t, v) => {
		const h = String(v);
		if (hints[t.kind].includes(h)) t.comp.hint = h;
	});
	get('stats', t => {
		if (t.kind !== 'audio') return null;
		if (!t.stats) audioStats.add(t.stats = Reflect.construct(Object, [], MediaStreamTrackAudioStats));
		return t.stats;
	});
	api.eventHandlers(p, ['mute', 'unmute', 'ended', 'capturehandlechange']);
	op('getSettings', t => {
		const s = t.source;
		switch (s.type) {
		case 'canvas':
		case 'element':
			if (t.kind === 'audio') return { deviceId: s.deviceId, sampleSize: 16 };
			if (t.state === 'ended') return { deviceId: s.deviceId };
			return { aspectRatio: s.w / s.h, deviceId: s.deviceId, frameRate: s.rate, height: s.h, resizeMode: 'none', width: s.w };
		case 'webaudio':
			return { channelCount: 2, deviceId: s.deviceId, latency: 0.01, sampleRate: s.sampleRate, sampleSize: 16 };
		}
		return t.kind === 'audio' ? { deviceId: t.comp.id, sampleSize: 16 } : { deviceId: t.comp.id, resizeMode: 'none' };
	});
	op('getConstraints', t => structuredClone(t.constraints));
	op('getCapabilities', t => {
		const s = t.source;
		if (t.kind === 'audio' && s.type === 'element') return { autoGainControl: [false], deviceId: s.deviceId, echoCancellation: [false],
			noiseSuppression: [false], sampleSize: { max: 16, min: 16 }, voiceIsolation: [false] };
		switch (s.type) {
		case 'canvas':
		case 'element':
			return { aspectRatio: { max: s.w, min: 1 / s.h }, deviceId: s.deviceId, facingMode: [], frameRate: { max: s.rate, min: 0 },
				height: { max: s.h, min: 1 }, resizeMode: ['none', 'crop-and-scale'], width: { max: s.w, min: 1 } };
		case 'webaudio':
			return { autoGainControl: [false], deviceId: s.deviceId, echoCancellation: [false], noiseSuppression: [false],
				sampleSize: { max: 16, min: 16 }, voiceIsolation: [false] };
		case 'remote':
			if (t.kind === 'video') return { deviceId: t.comp.id, facingMode: [], resizeMode: ['none', 'crop-and-scale'] };
			return { autoGainControl: [false], deviceId: t.comp.id, echoCancellation: [false], noiseSuppression: [false],
				sampleSize: { max: 16, min: 16 }, voiceIsolation: [false] };
		}
		return {};
	});
	// applyConstraints keeps the constraints a script gives, but does not
	// apply them to what a track's source gives.
	op('applyConstraints', (t, self, constraints = undefined) => {
		if (constraints != null && typeof constraints !== 'object' && typeof constraints !== 'function')
			return Promise.reject(new TypeError(failed('MediaStreamTrack', 'applyConstraints') + "The provided value is not of type 'MediaTrackConstraints'."));
		t.constraints = constraints == null ? {} : { ...constraints };
		return Promise.resolve();
	});
	op('stop', t => ended(t));
	op('clone', t => newTrack(t.kind, t.source, t.label, t));
	op('getCaptureHandle', () => null);
	const canvasTrack = t => {
		if (t.source.type !== 'canvas') throw new TypeError('Illegal invocation');
		return t.source;
	};
	const C = CanvasCaptureMediaStreamTrack.prototype;
	Object.defineProperty(C, 'canvas', { ...Object.getOwnPropertyDescriptor(C, 'canvas'), get: { canvas() { return canvasTrack(trackOf(this)).canvas; } }.canvas });
	op('requestFrame', t => { canvasTrack(t).requested = true; }, C);
}
// remoteTrack is the track of a receiver of kind with id, whose end ends
// it as its source stops, firing ended.
function remoteTrack(kind, id) {
	const track = newTrack(kind, { type: 'remote' }, id);
	const t = trackOf(track);
	t.comp.id = id;
	return { track, end() { sourceEnded(t); } };
}
shared.remoteTrack = (kind, id) => remoteTrack(kind, id);
// The tracks and streams of a peer connection: what kind a track is, its
// id, whether a value is a stream, its id and tracks, and a remote one.
shared.trackKind = v => tracks.get(v)?.kind ?? null;
shared.trackId = v => trackOf(v).comp.id;
shared.isStream = v => streamStates.has(v);
shared.streamId = o => streamOf(o).id;
shared.remoteStream = id => {
	const o = newStream([]);
	streamOf(o).id = id;
	return o;
};
// streamAdd and streamRemove add track to stream o and take it away,
// firing addtrack and removetrack at once, as
// MediaStream::AddTrackAndFireEvents and RemoveTrackAndFireEvents do with
// kImmediately.
shared.streamAdd = (o, track) => {
	const s = streamOf(o), t = trackOf(track);
	if (s.audio.includes(track) || s.video.includes(track)) return;
	(t.kind === 'audio' ? s.audio : s.video).push(track);
	t.streams.add(o);
	const active = !s.active && t.state !== 'ended';
	if (active) s.active = true;
	api.fireNative(o, new g.MediaStreamTrackEvent('addtrack', { track }));
	if (active) api.fireNative(o, new Event('active'));
};
shared.streamRemove = (o, track) => {
	const s = streamOf(o), t = trackOf(track), from = t.kind === 'audio' ? s.audio : s.video;
	const i = from.indexOf(track);
	if (i < 0) return;
	from.splice(i, 1);
	t.streams.delete(o);
	const inactive = s.active && allEnded(s);
	if (inactive) s.active = false;
	api.fireNative(o, new g.MediaStreamTrackEvent('removetrack', { track }));
	if (inactive) api.fireNative(o, new Event('inactive'));
};
// webAudioTrack is the audio track of a MediaStreamAudioDestinationNode
// of a context of sampleRate.
const webAudioTrack = (sampleRate, audio) => newTrack('audio', { type: 'webaudio', deviceId: 'WebAudio-' + g.crypto.randomUUID(), sampleRate, audio },
	'MediaStreamAudioDestinationNode');
// captureStream is HTMLCanvasElementCapture::captureStream: a stream of a
// track of canvas, at frameRate frames a second if given, else at those
// it is drawn, from a frame captured as it starts.
function captureStream(canvas, args) {
	const pre = failed('HTMLCanvasElement', 'captureStream');
	let rate = 60, given = args.length > 0 && args[0] !== undefined;
	if (given) {
		rate = Number(args[0]);
		if (!Number.isFinite(rate)) throw new TypeError(pre + 'The provided double value is non-finite.');
		if (rate < 0) throw new DOMException(pre + 'Given frame rate is not supported.', 'NotSupportedError');
	}
	if (shared.taintedCanvas?.(canvas)) throw new DOMException(pre + 'Canvas is not origin-clean.', 'SecurityError');
	const bytes = g.crypto.getRandomValues(new Uint8Array(64));
	const deviceId = g.btoa(String.fromCharCode(...bytes));
	// A canvas drawn on before gives its frame first.
	const [draws] = h.cvDraws(api.ref(canvas));
	const source = { type: 'canvas', canvas, w: canvas.width, h: canvas.height, rate, given, deviceId, requested: true, live: 0,
		draws: draws > 0 ? draws - 1 : 0, first: null, last: null, timer: 0 };
	const stream = newStream([newTrack('video', source, deviceId)]);
	capturing.add(source);
	h.capturing(true);
	// A frame rate asks for a frame that often, as TimedCanvasDrawListener
	// does.
	if (given && rate > 0) source.timer = setTimer(() => { source.requested = true; }, 1000 / rate, [], true);
	return stream;
}

// ── Frames ────────────────────────────────────────────────────────────

// capturing are the canvas sources with tracks live, whose canvases give
// a frame as a task that drew on them ends: each draw for a source of no
// frame rate, those asked for else. A frame is [time, width, height],
// its time in seconds from the source's first.
const capturing = new Set();
function uncapture(source) {
	if (!capturing.delete(source)) return;
	if (source.timer) api.clearTimer(source.timer);
	if (!capturing.size) h.capturing(false);
}
shared.captureFrames = () => {
	for (const s of capturing) {
		const [draws] = h.cvDraws(api.ref(s.canvas));
		if (draws === s.draws) continue;
		s.draws = draws;
		if (s.given && !s.requested) continue;
		s.requested = false;
		const t = api.host.now() / 1000;
		s.first ??= t;
		s.last = [t - s.first, s.canvas.width, s.canvas.height];
		for (const x of s.tracks) if (x.state === 'live') for (const k of x.sinks ?? []) k.frame(s.last);
	}
};
// videoSink is a MediaStreamVideoRendererSink of track: it tells frame of
// the frames its track gives, from the last one its source captured, and
// gives a black one, of no time, as the track ends, or at once if it has
// ended or is disabled. Paused, it drops them.
shared.videoSink = (track, frame) => {
	const t = trackOf(track);
	let size = null, on = true, paused = false;
	const k = {
		frame(f) {
			if (!on || paused) return;
			size = [f[1], f[2]];
			frame(f);
		},
		ended() {
			task(() => k.frame([0, ...size ?? [2, 2]]));
		},
		stop() {
			on = false;
			t.sinks.delete(k);
		},
		pause() { paused = true; },
		resume() { paused = false; },
	};
	(t.sinks ??= new Set()).add(k);
	if (t.source.type === 'element') elementFrames(t.source);
	if (t.state === 'ended' || !t.comp.enabled) k.ended();
	else if (t.source.last) {
		const last = t.source.last;
		task(() => k.frame(last));
	}
	return k;
};
// watchStream tells w of stream's tracks added and removed and of it
// going inactive, as WebMediaStreamObserver is.
shared.watchStream = (stream, w) => {
	const s = streamOf(stream);
	s.watchers.add(w);
	return () => s.watchers.delete(w);
};
shared.streamTracks = stream => {
	const s = streamOf(stream);
	return { audio: [...s.audio], video: [...s.video], active: s.active };
};
shared.webAudioStream = (sampleRate, audio) => newStream([webAudioTrack(sampleRate, audio)]);
// webAudioTrackOf is the host's id of the audio track a
// MediaStreamAudioSourceNode takes from track, 0 where none carries its
// audio here.
shared.webAudioTrackOf = track => {
	const t = trackOf(track);
	return t.source.audio?.track(t.comp) ?? 0;
};

// ── Capture from media elements ──────────────────────────────────────

// addTrackEvents adds track to stream o, firing addtrack, and active if it
// was not, as MediaStream::AddTrackByComponentAndFireEvents does.
function addTrackEvents(o, track) {
	const s = streamOf(o), t = trackOf(track);
	(t.kind === 'audio' ? s.audio : s.video).push(track);
	t.streams.add(o);
	schedule(o, new g.MediaStreamTrackEvent('addtrack', { track }));
	if (!s.active && t.state !== 'ended') {
		s.active = true;
		schedule(o, new Event('active'));
	}
	for (const w of s.watchers) w.added?.(track);
}
// removeTrackEvents is MediaStream::RemoveTrackByComponentAndFireEvents.
function removeTrackEvents(o, track) {
	const s = streamOf(o), t = trackOf(track), from = t.kind === 'audio' ? s.audio : s.video;
	const i = from.indexOf(track);
	if (i < 0) return;
	from.splice(i, 1);
	t.streams.delete(o);
	schedule(o, new g.MediaStreamTrackEvent('removetrack', { track }));
	if (s.active && allEnded(s)) {
		s.active = false;
		schedule(o, new Event('inactive'));
	}
	for (const w of s.watchers) w.removed?.(track);
}
// sharedStream is a stream of the id of stream and new tracks of its
// tracks' components, as MediaStream::Create makes of its descriptor.
function sharedStream(stream) {
	const s = streamOf(stream);
	const o = newStream([...s.audio, ...s.video].map(shareTrack));
	streamOf(o).id = s.id;
	return o;
}
// elementTracks adds to stream o the tracks of the media of element el,
// which m tells of: its video's, then its audio's, as the
// HtmlVideoElementCapturerSource and HtmlAudioElementCapturerSource of a
// WebMediaPlayer are, the video at 30 frames a second.
function elementTracks(o, el, info, m) {
	const add = (kind, w, h) => {
		const deviceId = g.crypto.randomUUID();
		const start = api.host.now() / 1000;
		addTrackEvents(o, newTrack(kind, { type: 'element', el, deviceId, w, h, rate: 30, m, timer: 0, start }, deviceId));
	};
	if (info.hasVideo) add('video', info.width, info.height);
	if (info.hasAudio) add('audio');
}
// stopSources stops the sources of stream o's tracks, muting and ending
// them, as a cross-origin element's capture does.
function stopSources(sources) {
	for (const src of sources)
		for (const t of src.tracks ?? []) {
			if (!t.muted) {
				t.muted = true;
				api.fireNative(t.obj, new Event('mute'));
			}
			if (t.comp.live) {
				t.comp.live = false;
				if (--src.live === 0) uncapture(src);
			}
			sourceEnded(t);
		}
}
// captureElement is HTMLMediaElementCapture::captureStream of el, whose
// media m tells of: a stream of new tracks of the components of the
// stream it plays, or of its media's, which a listener of its
// loadedmetadata and ended events keeps up with what it loads.
shared.captureElement = (el, m) => {
	const o = newStream([]);
	const sources = new Set();
	const updateSources = () => {
		for (const t of streamOf(o).audio.concat(streamOf(o).video)) sources.add(trackOf(t).source);
		if (m().src && m().opaque) stopSources(sources);
	};
	const listener = e => {
		const info = m();
		const s = streamOf(o);
		if (e.type === 'ended') {
			const list = [...s.audio, ...s.video];
			for (const t of list) ended(trackOf(t));
			for (const t of list) removeTrackEvents(o, t);
			return;
		}
		if (info.stream) {
			for (const t of [...s.audio, ...s.video]) {
				ended(trackOf(t));
				removeTrackEvents(o, t);
			}
			const from = streamOf(info.stream);
			for (const t of [...from.audio, ...from.video]) addTrackEvents(o, shareTrack(t));
		} else elementTracks(o, el, info, m);
		updateSources();
	};
	EventTarget.prototype.addEventListener.call(el, 'loadedmetadata', listener);
	EventTarget.prototype.addEventListener.call(el, 'ended', listener);
	const info = m();
	if (info.stream) return sharedStream(info.stream);
	elementTracks(o, el, info, m);
	updateSources();
	return o;
};
// elementFrames sends the frames of an element's video source to its
// tracks' sinks, the element's current frame 30 times a second while it
// has one, as HtmlVideoElementCapturerSource::sendNewFrame does, as long
// as one is.
function elementFrames(src) {
	if (src.timer) return;
	const sinks = () => [...src.tracks].filter(t => t.state === 'live' && t.sinks?.size);
	src.timer = setTimer(() => {
		const live = sinks();
		if (!live.length) {
			api.clearTimer(src.timer);
			src.timer = 0;
			return;
		}
		const f = src.m().frame;
		if (!f) return;
		const now = api.host.now() / 1000;
		for (const t of live) for (const k of t.sinks) k.frame([now - src.start, f[0], f[1]]);
	}, 1000 / src.rate, [], true);
}

const MediaDeviceInfo = shell('MediaDeviceInfo', null, [['deviceId', 'get'], ['kind', 'get'], ['label', 'get'], ['groupId', 'get'],
	['toJSON', 'op']]);
const InputDeviceInfo = shell('InputDeviceInfo', MediaDeviceInfo, [['getCapabilities', 'op']]);

const notTrack = op => new TypeError(`${failed('MediaStream', op)}parameter 1 is not of type 'MediaStreamTrack'.`);
// A stream's state: its id, audio and video tracks, whether it is active,
// the events it has waiting to fire and those told of its tracks
// changing, as MediaStream is.
const streamStates = new WeakMap();
const streamOf = o => streamStates.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
const allEnded = s => [...s.audio, ...s.video].every(x => trackOf(x).state === 'ended');
function newStream(list) {
	return Reflect.construct(MediaStream, [list]);
}
// schedule fires event e at stream o in a task, with the others waiting,
// as MediaStream::ScheduleDispatchEvent does.
function schedule(o, e) {
	const s = streamOf(o);
	s.events.push(e);
	if (s.events.length > 1) return;
	setTimer(() => {
		const es = s.events.splice(0);
		for (const x of es) api.fireNative(o, x);
	}, 0, [], false);
}
// trackEnded is MediaStream::TrackEnded.
function trackEnded(o) {
	const s = streamOf(o);
	if (!s.active || !allEnded(s)) return;
	s.active = false;
	schedule(o, new Event('inactive'));
	for (const w of s.watchers) w.inactive?.();
}
class MediaStream extends EventTarget {
	constructor(streamOrTracks = undefined) {
		const f = "Failed to construct 'MediaStream': ";
		let list = [];
		if (streamStates.has(streamOrTracks)) {
			const s = streamStates.get(streamOrTracks);
			list = [...s.audio, ...s.video];
		} else if (streamOrTracks !== undefined) {
			if (streamOrTracks === null || typeof streamOrTracks !== 'object' || typeof streamOrTracks[Symbol.iterator] !== 'function')
				throw new TypeError(f + 'Overload resolution failed.');
			for (const t of streamOrTracks) {
				if (!isTrack(t)) throw new TypeError(f + "Failed to convert value to 'MediaStreamTrack'.");
				list.push(t);
			}
		}
		super();
		const s = { id: g.crypto.randomUUID(), audio: [], video: [], active: false, events: [], watchers: new Set() };
		streamStates.set(this, s);
		for (const t of list) {
			const x = trackOf(t), into = x.kind === 'audio' ? s.audio : s.video;
			if (into.includes(t)) continue;
			into.push(t);
			x.streams.add(this);
		}
		s.active = !allEnded(s);
	}
	get id() { return streamOf(this).id; }
	get active() { return streamOf(this).active; }
	addTrack(track) {
		const s = streamOf(this);
		needs("'addTrack' on 'MediaStream'", 1, arguments.length, true);
		if (!isTrack(track)) throw notTrack('addTrack');
		const t = trackOf(track);
		if ([...s.audio, ...s.video].some(x => trackOf(x).comp === t.comp)) return;
		(t.kind === 'audio' ? s.audio : s.video).push(track);
		t.streams.add(this);
		if (!s.active && t.state !== 'ended') {
			s.active = true;
			schedule(this, new Event('active'));
		}
		for (const w of s.watchers) w.added?.(track);
	}
	clone() {
		const s = streamOf(this);
		return newStream([...s.audio, ...s.video].map(t => t.clone()));
	}
	getAudioTracks() { return [...streamOf(this).audio]; }
	getTrackById(trackId) {
		const s = streamOf(this);
		needs("'getTrackById' on 'MediaStream'", 1, arguments.length, true);
		const id = String(trackId);
		return [...s.audio, ...s.video].find(t => trackOf(t).comp.id === id) ?? null;
	}
	getTracks() {
		const s = streamOf(this);
		return [...s.audio, ...s.video];
	}
	getVideoTracks() { return [...streamOf(this).video]; }
	removeTrack(track) {
		const s = streamOf(this);
		needs("'removeTrack' on 'MediaStream'", 1, arguments.length, true);
		if (!isTrack(track)) throw notTrack('removeTrack');
		const t = trackOf(track), from = t.kind === 'audio' ? s.audio : s.video;
		const i = from.indexOf(track);
		if (i < 0) return;
		from.splice(i, 1);
		t.streams.delete(this);
		if (s.active && allEnded(s)) {
			s.active = false;
			schedule(this, new Event('inactive'));
		}
		for (const w of s.watchers) w.removed?.(track);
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
	MediaKeyStatusMap, MediaDevices, MediaDeviceInfo, InputDeviceInfo, MediaStream, MediaStreamTrack, CanvasCaptureMediaStreamTrack,
	MediaStreamTrackAudioStats, OverconstrainedError, captureStream,
	session: new MediaSession(made), capabilities: new MediaCapabilities(made), devices: new MediaDevices(made),
	requestMediaKeySystemAccess, getUserMedia: legacyGetUserMedia('getUserMedia'), webkitGetUserMedia: legacyGetUserMedia('webkitGetUserMedia'),
	isStream: v => streamStates.has(v) };
})
