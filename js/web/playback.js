// Media elements' playback, as Chrome's HTMLMediaElement has it: the load
// and resource selection algorithms, which load a file whole and demux it
// in Go (js/media.go) or attach a MediaSource (js/web/mse.js), the ready
// and network states and the events that
// tell of them, play and pause with Chrome's autoplay policy, seeking,
// looping and the end of playback, the playback rate and volume, and the
// time ranges. A file's audio plays in Go (js/media_audio.go), whose clock
// gives the time as it plays; without audio, time runs with the page's
// clock.
(function (h, g, api, shared) {
'use strict';
const { DOMException, Event, setTimer, clearTimer } = api;
const H = api.host;
const made = Symbol();
const task = fn => setTimer(fn, 0, [], false);

const EMPTY = 0, IDLE = 1, LOADING = 2, NO_SOURCE = 3;
const NOTHING = 0, METADATA = 1, CURRENT = 2, FUTURE = 3, ENOUGH = 4;
const minRate = 0.0625, maxRate = 16;
const timeupdateMs = 250, progressMs = 350;
const HTML = 'http://www.w3.org/1999/xhtml';

class MediaError {
	#code; #message;
	constructor(key, code, message) {
		if (key !== made) api.illegal('MediaError');
		this.#code = code;
		this.#message = message;
	}
	get code() { return this.#code; }
	get message() { return this.#message; }
}
['MEDIA_ERR_ABORTED', 'MEDIA_ERR_NETWORK', 'MEDIA_ERR_DECODE', 'MEDIA_ERR_SRC_NOT_SUPPORTED'].forEach((k, i) => {
	Object.defineProperty(MediaError, k, { enumerable: true, value: i + 1 });
	Object.defineProperty(MediaError.prototype, k, { enumerable: true, value: i + 1 });
});

// states are each media element's, made as it is first used.
const states = new WeakMap();
const ref = el => api.ref(el);
const attr = (el, name) => H.getAttr(ref(el), name);
const isVideo = el => H.local(ref(el)) === 'video';

function state(el, byParser = false) {
	let st = states.get(el);
	if (!st) {
		st = {
			networkState: EMPTY, readyState: NOTHING, readyMax: NOTHING, error: null, paused: true, seeking: false,
			src: '', file: 0, mse: null, duration: NaN, width: 0, height: 0, hasAudio: false, hasVideo: false, opaque: false,
			// pos is the position at anchor, the clock's time it was last
			// taken at while the pipeline plays, or null while it does not.
			pos: 0, anchor: null, ended: false, pipeSeeking: false,
			defaultStart: 0, lastSeek: 0, played: [], playing: false, lastUpdate: NaN,
			volume: 1, muted: byParser && attr(el, 'muted') !== null, rate: 1, defaultRate: 1,
			events: new Set(), resolvers: [], resolveList: [], rejectList: [], resolveTask: 0, rejectTask: 0, rejectWhy: '',
			loadTimer: 0, loadState: 'waiting', next: null, current: null, deferred: false, ignorePreloadNone: false,
			progressTimer: 0, tickTimer: 0, endTimer: 0, seekTask: 0, watcher: null, gen: 0, canAutoplay: true, loadedData: false, fetched: false,
			// The text tracks: their list, the load timer's work, the
			// show poster flag, which keeps cues from changing, the tracks
			// not disabled as resource selection began, and the pipeline's
			// ready state the tracks' readiness holds readyState below.
			textTracks: null, pendingTracks: false, pendingMedia: false, poster: true, vfc: new Map(), vfcNext: 0, vfcFrom: 0, vfcCancelled: new Set(), meta: null, decoded: 0, dropped: 0, selecting: [], playerReady: NOTHING, tracksReady: true,
			// srcObject is the media provider object assigned, and stream
			// the player of a MediaStream loaded.
			srcObject: null, stream: null,
			// framed is whether the pipeline has played since the load,
			// which gives the compositor the frames a capture takes.
			framed: false,
			// net is the load of a file as it arrives, netIdle whether its
			// data source does not load, streaming whether it has no ranges
			// or length; progressAt is when progress last fired, stalled
			// whether stalled fired since.
			net: 0, netIdle: false, streaming: false, progressAt: 0, stalled: false,
			// audio is the file's audio renderer, 0 for none; audioLast
			// the last time it gave while playing, which time does not go
			// back from, as PipelineImpl::GetMediaTime keeps it; audioDone
			// whether it ended before the video; audioWait whether it
			// underflowed while playing, its clock running on to the end
			// of what it played; pitch preservesPitch.
			audio: 0, audioLast: 0, audioDone: false, audioWait: false, pitch: true,
		};
		states.set(el, st);
	}
	return st;
}

// ── events and play promises ───────────────────────────────────────

// schedule queues a task to fire event type at el, which a new load
// cancels, as Chrome's media event queue has them: cancelable events.
function schedule(el, type) {
	const st = state(el);
	const e = { type };
	st.events.add(e);
	task(() => {
		if (st.events.delete(e)) api.fireNative(el, new Event(type, { cancelable: true }));
	});
}

// queueEvent queues a task to fire event type at target for el, as
// HTMLMediaElement::ScheduleEvent does for its text tracks and cues,
// unless fire, if given, says not to by then.
function queueEvent(el, target, type, fire) {
	const st = state(el);
	const e = { type };
	st.events.add(e);
	task(() => {
		if (st.events.delete(e) && (!fire || fire())) api.fireNative(target, new Event(type));
	});
}
const tracks = () => shared.textTracks;
const marchesOn = el => {
	if (!state(el).poster) tracks()?.marchesOn(el);
};

function scheduleResolve(el) {
	const st = state(el);
	if (!st.resolvers.length) return;
	st.resolveList.push(...st.resolvers);
	st.resolvers = [];
	if (st.resolveTask) return;
	st.resolveTask = task(() => resolveScheduled(st));
}
function resolveScheduled(st) {
	st.resolveTask = 0;
	const list = st.resolveList;
	st.resolveList = [];
	for (const p of list) p.resolve();
}
const reasons = {
	pause: ' by a call to pause()', end: ' by end of playback', removed: ' because the media was removed from the document',
};
function scheduleReject(el, why) {
	const st = state(el);
	if (!st.resolvers.length) return;
	st.rejectList.push(...st.resolvers);
	st.resolvers = [];
	if (st.rejectTask) return;
	st.rejectWhy = why;
	st.rejectTask = task(() => rejectScheduled(st));
}
function rejectScheduled(st) {
	st.rejectTask = 0;
	const list = st.rejectList;
	st.rejectList = [];
	const e = () => st.rejectWhy === 'unsupported'
		? new DOMException('Failed to load because no supported source was found.', 'NotSupportedError')
		: new DOMException(`The play() request was interrupted${reasons[st.rejectWhy]}. https://goo.gl/LdLk22`, 'AbortError');
	for (const p of list) p.reject(e());
}
function rejectNow(st, name, message) {
	st.rejectList.push(...st.resolvers);
	st.resolvers = [];
	const list = st.rejectList;
	st.rejectList = [];
	for (const p of list) p.reject(new DOMException(message, name));
}
function notifyPlaying(el) {
	schedule(el, 'playing');
	scheduleResolve(el);
}

// ── time ──────────────────────────────────────────────────────────────

const now = () => H.now();

// mediaTime is where the pipeline is: the playback position.
function mediaTime(st) {
	if (st.readyState === NOTHING) return 0;
	if (st.stream) return st.stream.time;
	let t = st.pos;
	if ((st.anchor !== null || st.audioWait) && st.audio) t = st.audioLast = Math.max(st.audioLast, h.mediaAudioTime(st.audio));
	else if (st.anchor !== null) t += (now() - st.anchor) / 1000 * st.rate;
	if (st.ended && st.duration !== Infinity) return st.duration;
	return Number.isNaN(st.duration) ? t : Math.max(0, Math.min(t, st.duration));
}
// rebase takes the pipeline's position as it is now, to run on from or
// stop at.
function rebase(st) {
	st.pos = mediaTime(st);
	if (st.anchor !== null) st.anchor = now();
}
function currentTime(st) {
	if (st.defaultStart) return st.defaultStart;
	if (st.seeking) return st.lastSeek;
	return mediaTime(st);
}
function seekable(st) {
	if (st.mse) return shared.mseSeekable(st.mse);
	// WebMediaPlayerImpl::Seekable: a stream of finite duration seeks only
	// to its start.
	if (st.net) return st.readyState >= METADATA && st.file ? [[0, st.streaming && Number.isFinite(st.duration) ? 0 : st.duration]] : [];
	return st.readyState >= METADATA && st.file && Number.isFinite(st.duration) ? [[0, st.duration]] : [];
}
function addPlayed(st, a, b) {
	const out = [];
	for (const r of st.played) {
		if (r[1] < a || r[0] > b) out.push(r);
		else a = Math.min(a, r[0]), b = Math.max(b, r[1]);
	}
	out.push([a, b]);
	st.played = out.sort((x, y) => x[0] - y[0]);
}

const potentiallyPlaying = (el, st) => st.readyState >= METADATA && couldPlay(el, st);
const couldPlay = (el, st) => !st.paused && !endedPlayback(el, st, true) && !stoppedByError(st);
function endedPlayback(el, st, ignoreLoop = false) {
	if (!Number.isFinite(st.duration) || st.readyState < METADATA) return false;
	return st.ended && (ignoreLoop || attr(el, 'loop') === null || st.duration <= Number.EPSILON);
}
function stoppedByError(st) {
	if (st.readyState < METADATA || !st.error) return false;
	const t = currentTime(st);
	return !seekable(st).some(([a, b]) => t >= a && t <= b);
}

function scheduleTimeupdate(el, periodic) {
	const st = state(el);
	const t = mediaTime(st);
	const moved = Number.isNaN(st.lastUpdate) ? t !== 0 : t !== st.lastUpdate;
	if (periodic && !moved) return;
	schedule(el, 'timeupdate');
	st.lastUpdate = t;
	if (!periodic && st.tickTimer) {
		clearTimer(st.tickTimer);
		st.tickTimer = setTimer(() => tick(el), timeupdateMs, [], true);
	}
}
function tick(el) {
	if (!state(el).seeking) scheduleTimeupdate(el, true);
}

// active are the elements not paused, which leaving the document pauses.
const active = new Set();

// updatePlayState starts or stops the pipeline as the element should be
// playing or not, as HTMLMediaElement::UpdatePlayState does.
function updatePlayState(el) {
	const st = state(el);
	// A MediaSource's pipeline, or one of a file still arriving, plays only
	// while it has data.
	const should = potentiallyPlaying(el, st) && !st.pipeSeeking && (!st.mse && !st.net || st.readyState >= FUTURE);
	if (st.paused) active.delete(el);
	else active.add(el);
	if (should) {
		st.stream?.sink?.resume();
		if (st.anchor === null) {
			st.anchor = now();
			st.audioLast = st.pos;
			st.audioWait = false;
			if (st.audio) h.mediaAudioRate(st.audio, st.rate);
			st.framed = true;
			armEnd(el);
			st.poster = false;
			marchesOn(el);
			if (st.net) {
				netPlayback(st);
				netClock(st);
			}
		}
		if (!st.tickTimer) st.tickTimer = setTimer(() => tick(el), timeupdateMs, [], true);
		st.playing = true;
	} else {
		if (st.anchor !== null) {
			rebase(st);
			st.anchor = null;
			if (st.audio) h.mediaAudioRate(st.audio, 0);
			st.stream?.sink?.pause();
			netClock(st);
		} else if (st.audioWait) {
			st.pos = mediaTime(st);
			st.audioWait = false;
			h.mediaAudioRate(st.audio, 0);
			netClock(st);
		}
		clearTimer(st.endTimer);
		st.endTimer = 0;
		if (st.tickTimer) clearTimer(st.tickTimer);
		st.tickTimer = 0;
		st.playing = false;
		const t = currentTime(st);
		if (t > st.lastSeek) addPlayed(st, st.lastSeek, t);
		tracks()?.paused(el);
	}
}
// armEnd sets the timer that ends playback when the position reaches the
// duration.
function armEnd(el) {
	const st = state(el);
	clearTimer(st.endTimer);
	st.endTimer = 0;
	if (st.mse) return armBufferedEnd(el);
	// Where there is audio, playback ends as the audio heard ends, and
	// then as the video does.
	if (st.anchor === null || !Number.isFinite(st.duration) || st.rate <= 0 || st.audio && !st.audioDone) return;
	const left = (st.duration - mediaTime(st)) / st.rate * 1000;
	st.endTimer = setTimer(() => {
		st.endTimer = 0;
		if (st.anchor === null) return;
		rebase(st);
		st.anchor = null;
		st.pos = st.duration;
		st.ended = true;
		timeChanged(el);
	}, Math.max(0, left), [], false);
}

// startAudio has the file's audio renderer play the element's audio, as
// RendererImpl has the audio renderer the time source.
function startAudio(el, st) {
	const gen = st.gen;
	st.audio = h.mediaAudio(st.file, effectiveVolume(st), (ended, err) => {
		if (st.gen !== gen) return;
		if (err) {
			if (!st.error) {
				engineError(el, 3, 'PipelineStatus::PIPELINE_ERROR_DECODE: ' + err);
				pauseInternal(el, 'pause');
			}
		} else if (ended && st.anchor !== null) audioEnded(el);
	});
	st.audioDone = false;
	if (st.audio) h.mediaAudioPitch(st.audio, st.pitch);
	if (st.audio && st.sourceNode) h.mediaAudioClient(st.audio, st.sourceNodeID, st.opaque);
}
// audioEnded ends playback as the audio heard ends, as
// AudioRendererImpl::OnPlaybackEnded has the pipeline end, or once the
// video does where it runs on.
function audioEnded(el) {
	const st = state(el);
	st.audioDone = true;
	if (st.hasVideo && mediaTime(st) < st.duration) return armEnd(el);
	rebase(st);
	st.anchor = null;
	st.pos = st.duration;
	st.ended = true;
	timeChanged(el);
}

// armBufferedEnd sets the timer that stops a MediaSource's playback where
// its data runs out: at the end of the media once the MediaSource ended,
// else underflowing to HAVE_CURRENT_DATA till more comes.
function armBufferedEnd(el) {
	const st = state(el);
	if (st.anchor === null || st.rate <= 0) return;
	const t = mediaTime(st);
	const ranges = shared.mseBuffered(st.mse);
	const i = ranges.findIndex(r => r[0] <= t && t < r[1]);
	let end = i < 0 ? t : ranges[i][1];
	if (Number.isFinite(st.duration)) end = Math.min(end, st.duration);
	const last = i < 0 || i === ranges.length - 1;
	st.endTimer = setTimer(() => {
		st.endTimer = 0;
		if (st.anchor === null || !st.mse) return;
		rebase(st);
		st.anchor = null;
		st.pos = end;
		if (last && shared.mseEnded(st.mse)) {
			st.ended = true;
			timeChanged(el);
		} else setReadyState(el, CURRENT);
	}, Math.max(0, (end - t) / st.rate * 1000), [], false);
}

// mseHas is whether a MediaSource's pipeline has data at t: buffered, or
// its end reached once the MediaSource ended.
function mseHas(st, t) {
	const ranges = shared.mseBuffered(st.mse);
	if (ranges.some(r => r[0] <= t && t < r[1])) return true;
	return shared.mseEnded(st.mse) && ranges.length > 0 && t >= ranges[ranges.length - 1][1];
}

// mseUpdate is what the pipeline does as a MediaSource's data changes:
// it buffers enough to play, underflows, or finishes a seek.
function mseUpdate(el) {
	const st = state(el);
	if (!st.mse || st.readyState < METADATA) return;
	if (st.pipeSeeking) {
		if (!st.seekTask && mseHas(st, st.pos)) prerollSeek(el);
		return;
	}
	if (st.anchor !== null) rebase(st);
	const have = mseHas(st, mediaTime(st));
	if (have && st.readyState < ENOUGH) setReadyState(el, ENOUGH);
	else if (!have && st.readyState >= FUTURE && !st.ended) setReadyState(el, CURRENT);
	else armEnd(el);
}

// durationChanged is HTMLMediaElement::DurationChanged, which fires
// durationchange even from NaN to NaN.
function durationChanged(el, d) {
	const st = state(el);
	if (st.duration === d) return;
	st.duration = d;
	schedule(el, 'durationchange');
	if (st.anchor !== null) {
		rebase(st);
		armEnd(el);
	}
}

// What a MediaSource tells of the element it plays.
shared.mseElement = {
	metadata(el) {
		const st = state(el);
		if (!st.mse || st.readyState !== NOTHING) return;
		[st.width, st.height, st.hasAudio, st.hasVideo] = shared.mseMedia(st.mse);
		if (st.hasVideo) videos.add(el);
		st.duration = shared.mseDuration(st.mse);
		setReadyState(el, METADATA);
		// The renderer has data a task after the metadata.
		const gen = st.gen;
		task(() => {
			if (st.gen === gen) mseUpdate(el);
		});
	},
	duration: durationChanged,
	pipelineDuration(el) {
		const st = state(el);
		if (st.mse && st.readyState >= METADATA) durationChanged(el, shared.mseDuration(st.mse));
	},
	update: mseUpdate,
	failed(el, message) {
		const st = state(el);
		if (!st.mse) return;
		if (st.readyState === NOTHING) noneSupported(el, message);
		else engineError(el, 3, message);
	},
	hasError: el => state(el).error !== null,
	position: el => currentTime(state(el)),
};

// timeChanged is HTMLMediaElement::TimeChanged, as the pipeline reaches
// the end of the media playing.
function timeChanged(el) {
	const st = state(el);
	if (endedPlayback(el, st, true)) {
		if (attr(el, 'loop') !== null) seek(el, 0);
		else {
			scheduleTimeupdate(el, false);
			if (!st.paused) {
				st.paused = true;
				schedule(el, 'pause');
				scheduleReject(el, 'end');
			}
			schedule(el, 'ended');
		}
	}
	updatePlayState(el);
}

// ── ready and network states ─────────────────────────────────────────

// setReadyState is HTMLMediaElement::SetReadyState: the pipeline has
// ready state s, which text tracks not ready yet keep readyState from
// going past HAVE_CURRENT_DATA.
function setReadyState(el, s) {
	const st = state(el);
	st.playerReady = s;
	const wasPlaying = potentiallyPlaying(el, st);
	const old = st.readyState;
	const ready = st.selecting.every(t => tracks().ready(t));
	if (s === old && ready === st.tracksReady) return;
	st.tracksReady = ready;
	st.readyState = ready || s <= METADATA ? s : CURRENT;
	if (s > st.readyMax) st.readyMax = s;
	// HTMLMediaElement::SetReadyState asks the player again for the network
	// state, which it hid while the media was opaque.
	if (st.net && st.netIdle && old < METADATA && st.readyState >= METADATA && st.networkState === LOADING) loadingToIdle(el, h.mediaProgressed(st.net));
	// The pipeline has the frame at its time decoded by then.
	if (s >= CURRENT && (st.file || st.mse) && st.hasVideo) showFrame(el, st);
	if (st.networkState === EMPTY) return;
	s = st.readyState;
	if (st.seeking) {
		if (wasPlaying && s < FUTURE) schedule(el, 'waiting');
		if (s >= CURRENT) finishSeek(el);
	} else if (wasPlaying && s < FUTURE) {
		scheduleTimeupdate(el, false);
		schedule(el, 'waiting');
	}
	if (s >= METADATA && old < METADATA) {
		schedule(el, 'durationchange');
		if (isVideo(el)) schedule(el, 'resize');
		schedule(el, 'loadedmetadata');
		if (st.defaultStart > 0) seek(el, st.defaultStart);
		st.defaultStart = 0;
	}
	const playingNow = potentiallyPlaying(el, st);
	if (s >= CURRENT && old < CURRENT && !st.loadedData) {
		st.loadedData = true;
		schedule(el, 'loadeddata');
		setDelaying(el, false);
	}
	if (s === FUTURE && old <= CURRENT && ready) {
		schedule(el, 'canplay');
		if (playingNow) notifyPlaying(el);
	}
	if (s === ENOUGH && old < ENOUGH && ready) {
		if (old <= CURRENT) {
			schedule(el, 'canplay');
			if (playingNow) notifyPlaying(el);
		}
		if (autoplayByAttribute(el)) {
			st.paused = false;
			st.poster = false;
			marchesOn(el);
			schedule(el, 'play');
			notifyPlaying(el);
			st.canAutoplay = false;
		}
		schedule(el, 'canplaythrough');
	}
	if (st.fallback && st.readyState === ENOUGH) fallbackError(el, st);
	updatePlayState(el);
}

// fallbackError fails a video whose first frame did not decode once its
// pipeline has started, after the events reaching HAVE_ENOUGH_DATA
// queued: DecoderStream looks for a decoder to fall back to and fails
// when it finds none, logging no error of its own; the message names the
// first a decoder logged. A video whose decoder failed to initialize fails
// with DECODER_ERROR_NOT_SUPPORTED, a format error, which
// HTMLMediaElement::MediaLoadingFailed takes as no source supported.
function fallbackError(el, st) {
	st.fallback = false;
	const gen = st.gen;
	task(() => task(() => {
		if (st.error || st.gen !== gen) return;
		if (st.initFailed) noneSupported(el, 'PipelineStatus::DECODER_ERROR_NOT_SUPPORTED: ' + st.fallbackLog);
		else engineError(el, 3, 'PipelineStatus::PIPELINE_ERROR_DECODE' + (st.fallbackLog ? ': ' + st.fallbackLog : ''));
		pauseInternal(el, 'pause');
	}));
}

function setNetworkState(el, s) {
	state(el).networkState = s;
}
function loadingToIdle(el, progressed) {
	const st = state(el);
	clearTimer(st.progressTimer);
	st.progressTimer = 0;
	if (st.net ? shouldBeOpaque(el, st) : st.opaque) return;
	if (progressed) schedule(el, 'progress');
	schedule(el, 'suspend');
	st.networkState = IDLE;
}

// delaying is the set of what delays the document's load event, which
// media elements join until their first frame is there or they fail.
function setDelaying(el, on) {
	const set = shared.delaying;
	if (!set) return;
	if (on) set.add(el);
	else if (set.delete(el)) h.undelayed();
}

// ── autoplay ────────────────────────────────────────────────────────────

const activation = () => h.activation();
// gestureNeeded is AutoplayPolicy::IsGestureNeededForPlayback for
// Chrome's default policy, which needs a user activation of the document
// unless a video plays without sound.
function gestureNeeded(el) {
	if (activation()[0]) return false;
	return !mutedEligible(el);
}
const mutedEligible = el => isVideo(el) && effectiveVolume(state(el)) === 0;
const effectiveVolume = st => st.muted ? 0 : st.volume;
// autoplayByAttribute is AutoplayPolicy::RequestAutoplayByAttribute:
// whether el, with an autoplay attribute, plays now. One that may only
// autoplay muted plays as it is first seen visible, which an
// intersection observer tells of a frame later.
function autoplayByAttribute(el) {
	const st = state(el);
	if (!st.canAutoplay || !st.paused || attr(el, 'autoplay') === null) return false;
	if (gestureNeeded(el)) return false;
	if (activation()[0] || !mutedEligible(el)) return true;
	if (st.watcher) return false;
	const gen = st.gen;
	st.watcher = new shared.IntersectionObserver(entries => {
		if (st.gen !== gen) return stopWatching(st);
		if (!(entries[entries.length - 1].intersectionRatio > 0)) return;
		stopWatching(st);
		if (!st.canAutoplay || !st.paused || attr(el, 'autoplay') === null) return;
		st.paused = false;
		st.poster = false;
		marchesOn(el);
		schedule(el, 'play');
		notifyPlaying(el);
		updatePlayState(el);
	}, { threshold: [0] });
	st.watcher.observe(el);
	return false;
}
function stopWatching(st) {
	st.watcher?.disconnect();
	st.watcher = null;
}

// ── load ────────────────────────────────────────────────────────────────

function stopTimers(st) {
	clearTimer(st.progressTimer);
	clearTimer(st.tickTimer);
	st.progressTimer = st.tickTimer = 0;
}

// invokeLoad is the media element load algorithm,
// HTMLMediaElement::InvokeLoadAlgorithm.
function invokeLoad(el) {
	const st = state(el);
	stopTimers(st);
	stopWatching(st);
	clearTimer(st.loadTimer);
	st.loadTimer = 0;
	st.deferred = false;
	st.loadedData = false;
	st.loadState = 'waiting';
	st.current = null;
	st.pendingMedia = false;
	if (st.resolveTask) {
		clearTimer(st.resolveTask);
		resolveScheduled(st);
	}
	if (st.rejectTask) {
		clearTimer(st.rejectTask);
		rejectScheduled(st);
	}
	st.events.clear();
	for (const s of sources(el)) sourceErrors.get(s)?.clear();
	if (st.networkState === LOADING || st.networkState === IDLE) schedule(el, 'abort');
	resetPlayer(el);
	if (st.networkState !== EMPTY) {
		schedule(el, 'emptied');
		st.networkState = EMPTY;
		st.readyState = st.readyMax = NOTHING;
		if (!st.paused) {
			st.paused = true;
			rejectNow(st, 'AbortError', 'The play() request was interrupted by a new load request. https://goo.gl/LdLk22');
		}
		st.seeking = false;
		st.pos = 0;
		scheduleTimeupdate(el, false);
		tracks()?.readyStateReset(el);
	}
	setRate(el, st.defaultRate);
	st.error = null;
	st.canAutoplay = true;
	selectResource(el);
}

// resetPlayer forgets the file the element had, or closes the
// MediaSource it played.
function resetPlayer(el) {
	const st = state(el);
	st.gen++;
	if (st.audio) h.mediaAudioFree(st.audio);
	st.audio = 0;
	st.audioWait = false;
	if (st.file || st.net) h.mediaFree(st.file || st.net);
	st.file = st.net = 0;
	st.streaming = st.netIdle = false;
	closeSource(st);
	st.anchor = null;
	st.pos = 0;
	st.ended = st.pipeSeeking = false;
	st.meta = null;
	st.decoded = st.dropped = 0;
	clearTimer(st.endTimer);
	st.endTimer = 0;
	st.width = st.height = 0;
	st.hasAudio = st.hasVideo = false;
	st.opaque = false;
	st.playing = st.framed = st.fallback = st.failed = false;
	st.playerReady = NOTHING;
}

function closeSource(st) {
	const ms = st.mse;
	st.mse = null;
	if (ms) shared.mseDetach(ms);
	const p = st.stream;
	st.stream = null;
	if (p) {
		p.sink?.stop();
		p.unwatch();
	}
}

// selectResource is the resource selection algorithm,
// HTMLMediaElement::InvokeResourceSelectionAlgorithm.
function selectResource(el) {
	const st = state(el);
	st.networkState = NO_SOURCE;
	st.played = [];
	st.lastSeek = 0;
	st.duration = NaN;
	st.poster = true;
	setDelaying(el, true);
	scheduleNextSource(el);
}
function scheduleNextSource(el) {
	const st = state(el);
	st.pendingMedia = true;
	clearTimer(st.loadTimer);
	st.loadTimer = task(() => loadTimerFired(el));
}
// scheduleTrackLoad is HTMLMediaElement::ScheduleTextTrackResourceLoad,
// whose automatic track selection runs as the load timer fires.
function scheduleTrackLoad(el) {
	const st = state(el);
	st.pendingTracks = true;
	if (!st.loadTimer) st.loadTimer = task(() => loadTimerFired(el));
}
function loadTimerFired(el) {
	const st = state(el);
	st.loadTimer = 0;
	if (st.pendingTracks) tracks()?.select(el);
	if (st.pendingMedia) {
		if (st.loadState === 'source') loadNextSource(el);
		else {
			st.selecting = tracks()?.selecting(el) ?? [];
			selectMedia(el);
		}
	}
	st.pendingTracks = st.pendingMedia = false;
}

const isSource = r => H.type(r) === 1 && H.local(r) === 'source' && H.ns(r) === HTML;
const sources = el => H.children(ref(el), false).filter(isSource).map(api.wrap);
const nextSibling = n => api.wrap(H.next(ref(n))) ?? null;
function selectMedia(el) {
	const st = state(el);
	let mode;
	if (st.srcObject) mode = 'object';
	else if (attr(el, 'src') !== null) mode = 'attribute';
	else {
		const first = sources(el)[0];
		if (first) {
			mode = 'children';
			st.next = first;
			st.current = null;
		} else {
			st.loadState = 'waiting';
			setDelaying(el, false);
			if (st.readyState < FUTURE && st.readyMax < FUTURE) st.networkState = EMPTY;
			return;
		}
	}
	st.networkState = LOADING;
	schedule(el, 'loadstart');
	if (mode === 'object') loadStream(el, st.srcObject);
	else if (mode === 'attribute') loadFromAttribute(el);
	else loadNextSource(el);
}

// loadStream plays MediaStream stream, as WebMediaPlayerMS::Load does:
// the first video track's frames, the first of which has the player's
// metadata and enough data, and its audio, which has them at once for an
// audio element or a stream of no video. A stream of neither fails,
// which leaves the element loading. Its position is its frame's time.
function loadStream(el, stream) {
	const st = state(el);
	st.loadState = 'object';
	st.src = '';
	startProgress(el);
	const p = st.stream = { time: 0, sink: null, video: null, audio: null, first: false, unwatch: null };
	p.unwatch = shared.watchStream(stream, {
		added: () => reloadStream(el, p, stream),
		removed: () => reloadStream(el, p, stream),
		inactive: () => {
			if (st.stream === p && st.networkState === LOADING) loadingToIdle(el, true);
		},
	});
	const { audio, video } = shared.streamTracks(stream);
	if (video.length) startVideo(el, p, video[0]);
	p.audio = audio[0] ?? null;
	if (!p.video && !p.audio) {
		stopTimers(st);
		return;
	}
	if (p.audio && (!isVideo(el) || !p.video)) {
		st.duration = Infinity;
		setReadyState(el, METADATA);
		setReadyState(el, ENOUGH);
	}
}
// startVideo renders the frames of video track t for stream player p.
function startVideo(el, p, t) {
	const st = state(el);
	p.video = t;
	p.sink?.stop();
	p.sink = shared.videoSink(t, ([time, w, h]) => {
		if (st.stream !== p) return;
		const resized = w !== st.width || h !== st.height;
		st.width = w;
		st.height = h;
		p.time = time;
		if (!p.first) {
			p.first = true;
			task(() => {
				if (st.stream !== p) return;
				st.duration = Infinity;
				setReadyState(el, METADATA);
				setReadyState(el, ENOUGH);
				if (isVideo(el)) schedule(el, 'resize');
			});
		} else if (resized) task(() => {
			if (st.stream === p && isVideo(el) && st.readyState > NOTHING) schedule(el, 'resize');
		});
	});
}
// reloadStream is WebMediaPlayerMS::Reload, as stream's tracks change:
// a new first track of a kind gets a renderer of its own, none left
// takes it away.
function reloadStream(el, p, stream) {
	const st = state(el);
	if (st.stream !== p) return;
	const { audio, video } = shared.streamTracks(stream);
	// A new renderer has the network loading again.
	const loading = () => {
		if (st.networkState === IDLE || st.networkState === NO_SOURCE) startProgress(el);
		st.networkState = LOADING;
	};
	if (!video.length) {
		p.sink?.stop();
		p.sink = p.video = null;
	} else if (video[0] !== p.video) {
		loading();
		startVideo(el, p, video[0]);
	}
	if (!audio.length) p.audio = null;
	else if (audio[0] !== p.audio) {
		loading();
		p.audio = audio[0];
	}
}

function fail(el, message) {
	loadingFailed(el, 'format', 'MEDIA_ELEMENT_ERROR: ' + message);
}
function loadFromAttribute(el) {
	const st = state(el);
	st.loadState = 'attribute';
	const src = attr(el, 'src');
	if (src === '') return fail(el, 'Empty src attribute');
	let url;
	try {
		url = new g.URL(src, h.base()).href;
	} catch {
		return fail(el, 'Media load rejected by URL safety check');
	}
	loadResource(el, url);
}

// sourceErrors are the error events each source element has on their
// way, which a new load cancels.
const sourceErrors = new WeakMap();
function sourceError(s) {
	let set = sourceErrors.get(s);
	if (!set) sourceErrors.set(s, set = new Set());
	const e = {};
	set.add(e);
	task(() => {
		if (set.delete(e)) api.fireNative(s, new Event('error'));
	});
}

// nextSource is HTMLMediaElement::SelectNextSourceChild: the URL and the
// source element of the next source child that may play, from
// st.next on, firing error at those that may not if complain.
function nextSource(el, complain) {
	const st = state(el);
	if (!st.next) return null;
	const next = ref(st.next);
	let looking = true, found = null;
	for (const r of H.children(ref(el), false)) {
		if (looking && r !== next) continue;
		looking = false;
		if (!isSource(r)) continue;
		const n = api.wrap(r);
		let ok = false;
		const src = H.getAttr(r, 'src');
		let url = null;
		if (src) {
			const m = H.getAttr(r, 'media');
			if (m === null || m === '' || h.media(m)) {
				try {
					url = new g.URL(src, h.base()).href;
				} catch {}
				if (url !== null) {
					const type = H.getAttr(r, 'type') ?? '';
					ok = type === '' || h.canPlayType(type) !== '';
				}
			}
		}
		if (ok) {
			found = { url, node: n };
			break;
		}
		if (complain) sourceError(n);
	}
	if (found) {
		st.current = found.node;
		st.next = nextSibling(found.node);
	} else st.current = st.next = null;
	return found;
}
function loadNextSource(el) {
	const st = state(el);
	const found = nextSource(el, true);
	if (!found) return waitForSource(el);
	resetPlayer(el);
	st.loadState = 'source';
	loadResource(el, found.url);
}
function havePotentialSource(el) {
	const st = state(el);
	const { current, next } = st;
	const found = nextSource(el, false);
	st.current = current;
	st.next = next;
	return !!found;
}
function waitForSource(el) {
	const st = state(el);
	stopTimers(st);
	st.poster = true;
	st.loadState = 'waiting';
	st.networkState = NO_SOURCE;
	setDelaying(el, false);
}

function preloadType(el) {
	const v = attr(el, 'preload');
	if (v === null) return 'metadata';
	const p = v.toLowerCase();
	if (p === 'none') return 'none';
	if (p === 'metadata') return 'metadata';
	if (p === 'auto' || p === '') return 'auto';
	return 'metadata';
}
function effectivePreload(el) {
	if (attr(el, 'autoplay') !== null && !gestureNeeded(el)) return 'auto';
	const p = preloadType(el);
	return p === 'none' && state(el).ignorePreloadNone ? 'metadata' : p;
}

function loadResource(el, url) {
	const st = state(el);
	st.networkState = LOADING;
	st.src = url;
	const ms = shared.mediaSources?.get(url);
	if (ms) {
		// A MediaSource opens as it attaches, its URL revoked, and the
		// network stays loading for as long as it is attached.
		if (!shared.mseAttach(ms, el)) return loadingFailed(el, 'format', 'MEDIA_ELEMENT_ERROR: Unable to attach MediaSource');
		shared.mediaSources.delete(url);
		st.mse = ms;
		setDelaying(el, false);
		return;
	}
	startProgress(el);
	if (effectivePreload(el) === 'none' && !url.startsWith('blob:')) {
		loadingToIdle(el, false);
		st.deferred = true;
		return;
	}
	startLoad(el);
}
function startProgress(el) {
	const st = state(el);
	if (!st.progressTimer) st.progressAt = now();
	if (!st.progressTimer) st.progressTimer = setTimer(() => {
		if (st.net) return netProgress(el, st);
		// A stream's player has always made progress.
		if (st.networkState === LOADING && !st.opaque && (st.fetched || st.stream)) {
			st.fetched = false;
			schedule(el, 'progress');
		}
	}, progressMs, [], true);
}
// setPlayerPreload is HTMLMediaElement::SetPlayerPreload: the data source
// is told of the preload, and a load preload none held back starts.
function setPlayerPreload(el) {
	const st = state(el);
	if (st.net) h.mediaPreload(st.net, effectivePreload(el));
	if (st.deferred && effectivePreload(el) !== 'none') runDeferred(el);
}
// runDeferred starts a load preload none held back, as play or a change
// of preload ask.
function runDeferred(el) {
	const st = state(el);
	if (!st.deferred) return;
	st.deferred = false;
	setDelaying(el, true);
	st.networkState = LOADING;
	startProgress(el);
	startLoad(el);
}

function startLoad(el) {
	const st = state(el);
	const gen = st.gen;
	const cors = attr(el, 'crossorigin');
	const mode = cors === null ? '' : cors.toLowerCase() === 'use-credentials' ? 'use-credentials' : 'anonymous';
	st.fetched = false;
	st.stalled = false;
	st.net = h.mediaStream(st.src, mode, isVideo(el) ? 'video' : 'audio', effectivePreload(el), (what, a) => {
		if (st.gen === gen) netEvent(el, what, a);
	});
	if (st.net) return;
	h.mediaLoad(st.src, mode, isVideo(el) ? 'video' : 'audio', res => {
		if (st.gen !== gen) {
			if (Array.isArray(res)) h.mediaFree(res[0]);
			return;
		}
		loaded(el, res);
	});
}

// loaded takes what the load found: the network goes idle once the file
// is there, then the demuxer opens it in a task of its own, its metadata,
// then its first frame, in the next.
function loaded(el, res) {
	const st = state(el);
	if (res === 'network') return loadingFailed(el, 'network', '');
	st.fetched = true;
	if (Array.isArray(res)) st.opaque = res[6];
	loadingToIdle(el, true);
	const gen = st.gen;
	task(() => {
		if (st.gen !== gen) return;
		if (!Array.isArray(res)) {
			const msg = res === 'streams' ? 'PipelineStatus::DEMUXER_ERROR_NO_SUPPORTED_STREAMS: FFmpegDemuxer: no supported streams'
				: 'PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN: FFmpegDemuxer: open context failed';
			return loadingFailed(el, 'format', msg);
		}
		[st.file, st.duration, st.width, st.height, st.hasAudio, st.hasVideo] = res;
		if (st.hasVideo) videos.add(el);
		if (st.hasAudio) startAudio(el, st);
		setReadyState(el, METADATA);
		// A paused element whose preload is not auto suspends its pipeline
		// once it has its first frame, which WebMediaPlayerImpl reports as
		// HAVE_ENOUGH_DATA at once; one that plays has it as its renderer
		// buffers, a task later.
		if (st.pipeSeeking) return;
		if (st.paused && effectivePreload(el) !== 'auto') setReadyState(el, ENOUGH);
		else task(() => {
			if (st.gen === gen && !st.pipeSeeking) setReadyState(el, ENOUGH);
		});
	});
}

// shouldBeOpaque is HTMLMediaElement::MediaShouldBeOpaque: the element
// tells nothing of the load of media from another origin without CORS
// till it has its metadata.
const shouldBeOpaque = (el, st) => h.mediaOpaque(st.net) && st.readyState < METADATA && effectivePreload(el) !== 'none';

// netPlayback is WebMediaPlayerImpl::MaybeUpdateBufferSizesForPlayback,
// which tells the data source of the playback rate once the element had
// enough data.
function netPlayback(st) {
	if (st.net && st.readyMax >= ENOUGH) h.mediaPlayback(st.net, st.rate, st.paused);
}
// netClock tells the pipeline of a file arriving where playback is.
function netClock(st) {
	if (st.net) h.mediaClock(st.net, mediaTime(st), st.rate, st.anchor !== null);
}
// netReady is the ready state a file arriving has as its renderers have
// enough: HAVE_ENOUGH_DATA if it can play through
// (WebMediaPlayerImpl::CanPlayThrough), else HAVE_FUTURE_DATA.
function netReady(st) {
	return st.netIdle || h.mediaCanPlayThrough(st.net, currentTime(st), st.rate || 1) ? ENOUGH : FUTURE;
}
// netProgress is HTMLMediaElement::ProgressEventTimerFired for a file
// arriving: progress as it does, stalled after three seconds without.
function netProgress(el, st) {
	if (st.networkState !== LOADING || shouldBeOpaque(el, st)) return;
	const t = now();
	if (h.mediaProgressed(st.net)) {
		schedule(el, 'progress');
		st.progressAt = t;
		st.stalled = false;
	} else if (t - st.progressAt > 3000 && !st.stalled) {
		schedule(el, 'stalled');
		st.stalled = true;
		setDelaying(el, false);
	}
}
// netEvent is what the load of a file arriving tells the element.
function netEvent(el, what, a) {
	const st = state(el);
	switch (what) {
	case 'net':
		// WebMediaPlayerImpl::NotifyDownloading.
		st.netIdle = !a;
		if (!a && st.networkState === LOADING) loadingToIdle(el, h.mediaProgressed(st.net));
		else if (a && st.networkState === IDLE && !st.error) {
			st.networkState = LOADING;
			startProgress(el);
		}
		if (!a && st.readyState === FUTURE) setReadyState(el, ENOUGH);
		return;
	case 'progress':
		// WebMediaPlayerImpl::OnProgress.
		if (st.readyMax >= FUTURE && st.readyState === FUTURE && netReady(st) === ENOUGH) setReadyState(el, ENOUGH);
		return;
	case 'meta':
		st.file = st.net;
		[st.duration, st.width, st.height, st.hasAudio, st.hasVideo, st.opaque, st.streaming] = a;
		if (st.hasVideo) videos.add(el);
		if (st.hasAudio) startAudio(el, st);
		setReadyState(el, METADATA);
		return;
	case 'buffer':
		// WebMediaPlayerImpl::OnBufferingStateChange.
		if (a[0]) {
			if (st.pipeSeeking) completeSeek(el);
			else setReadyState(el, netReady(st));
			netPlayback(st);
			// A paused element that preloads metadata lets its data source
			// stop.
			if (!couldPlay(el, st) && effectivePreload(el) === 'metadata' && !st.streaming) h.mediaStopPreloading(st.net);
			return;
		}
		// Where the audio renderer underflowed, time is its clock's, which
		// runs on to the end of the audio it played.
		st.audioWait = st.anchor !== null && !!st.audio;
		if (st.anchor !== null) rebase(st);
		st.anchor = null;
		st.pos = a[1];
		setReadyState(el, CURRENT);
		netClock(st);
		return;
	case 'duration':
		return durationChanged(el, a);
	case 'error':
		switch (a) {
		case 'format':
			return loadingFailed(el, 'format', 'PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN: FFmpegDemuxer: open context failed');
		case 'streams':
			return loadingFailed(el, 'format', 'PipelineStatus::DEMUXER_ERROR_NO_SUPPORTED_STREAMS: FFmpegDemuxer: no supported streams');
		case 'read':
			return loadingFailed(el, 'network', 'PipelineStatus::PIPELINE_ERROR_READ: FFmpegDemuxer: data source error');
		}
		return loadingFailed(el, 'network', '');
	}
}

// videos are the video elements that loaded a file with video, whose
// pictures the compositor shows.
const videos = new Set();
// vsync is the interval of the frames the compositor draws, in seconds.
const vsync = 1 / 60;
// videoFrames tells Go, before a frame is drawn, what each video shows:
// with the poster flag and whether a frame is available, the time it is
// paused at, or while it plays the media times of the next two vsyncs,
// for which VideoFrameSubmitter::OnBeginFrame has the compositor pick a
// frame.
shared.videoFrames = () => {
	for (const el of videos) {
		const st = state(el);
		if (!st.file && !st.mse) {
			videos.delete(el);
			h.videoAt(ref(el), 0, 0, 0, 0, false, true);
			continue;
		}
		if (H.connected(ref(el))) showFrame(el, st);
	}
};
function showFrame(el, st) {
	const t = mediaTime(st);
	const playing = st.anchor !== null && !st.ended && st.rate > 0;
	const a = playing ? t + vsync * st.rate : t, b = playing ? t + 2 * vsync * st.rate : t;
	const r = h.videoAt(ref(el), st.file, t, a, b, st.readyMax >= CURRENT, st.poster, st.mse ? shared.mseId(st.mse) : 0);
	if (r && r[0] === 'decode') {
		// WebMediaPlayerImpl::OnError stops the pipeline, and the player
		// pauses.
		if (!st.error) {
			engineError(el, 3, 'PipelineStatus::PIPELINE_ERROR_DECODE: ' + r[1]);
			pauseInternal(el, 'pause');
		}
		return null;
	}
	if (r && (r[0] === 'fallback' || r[0] === 'init')) {
		if (!st.error && !st.fallback && !st.failed) {
			st.fallback = st.failed = true;
			st.fallbackLog = r[1];
			st.initFailed = r[0] === 'init';
			if (st.readyState === ENOUGH) fallbackError(el, st);
		}
		return null;
	}
	if (!r) return r;
	if (r[6] && (r[6] !== st.width || r[7] !== st.height)) {
		// WebMediaPlayerImpl::OnVideoNaturalSizeChange, as the frame
		// shown changes size.
		st.width = r[6];
		st.height = r[7];
		if (isVideo(el) && st.readyState > NOTHING) schedule(el, 'resize');
	}
	if (r[2] !== st.meta?.presentedFrames) {
		const at = now();
		st.meta = { presentationTime: at, expectedDisplayTime: at, width: r[0], height: r[1], mediaTime: r[3], presentedFrames: r[2], processingDuration: 0 };
	}
	st.decoded = r[4];
	st.dropped = r[5];
	return r;
}
// frameCallbacks are the video elements with video frame callbacks.
const frameCallbacks = new Set();
// videoCallbacks runs, as a frame begins, the video frame callbacks of the
// videos that presented a frame since they were asked for, as
// VideoFrameCallbackRequesterImpl::OnExecuteVideoFrameCallbacks does,
// with the metadata of the last.
shared.videoCallbacks = at => {
	for (const el of [...frameCallbacks]) {
		const st = state(el);
		if (!st.meta || st.meta.presentedFrames <= st.vfcFrom) continue;
		const cbs = st.vfc;
		st.vfc = new Map();
		frameCallbacks.delete(el);
		for (const cb of cbs.values()) {
			if (st.vfcCancelled.has(cb)) continue;
			try {
				cb.call(el, at, { ...st.meta });
			} catch (e) {
				api.reportError(e);
			}
		}
	}
};
// videoImage is video el as an image source: the size of the frame it
// shows and whether it is from another origin without CORS, or null
// before it has one, as HTMLVideoElement::GetSourceImageForCanvas has
// nothing then.
shared.videoImage = el => {
	const st = state(el);
	if (!st.file && !st.mse || !st.hasVideo || st.readyMax < CURRENT) return null;
	const s = showFrame(el, st);
	return s ? [s[0], s[1], st.opaque] : null;
};

// loadingFailed is HTMLMediaElement::MediaLoadingFailed: a failed source
// child moves on to the next, a failed src gives the element a
// MEDIA_ERR_SRC_NOT_SUPPORTED error.
function loadingFailed(el, kind, message) {
	const st = state(el);
	if (st.opaque) kind = 'network', message = '';
	stopTimers(st);
	if (st.readyState < METADATA && st.loadState === 'source') {
		if (st.current) sourceError(st.current);
		if (havePotentialSource(el)) scheduleNextSource(el);
		else waitForSource(el);
		return;
	}
	if (kind === 'network' && st.readyState >= METADATA) return engineError(el, 2, message);
	if (st.loadState === 'attribute') noneSupported(el, message || 'MEDIA_ELEMENT_ERROR: Format error');
}
function noneSupported(el, message) {
	const st = state(el);
	stopTimers(st);
	st.poster = true;
	st.loadState = 'waiting';
	st.current = null;
	st.error = new MediaError(made, 4, st.opaque ? '' : message);
	st.networkState = NO_SOURCE;
	schedule(el, 'error');
	scheduleReject(el, 'unsupported');
	closeSource(st);
	setDelaying(el, false);
}
function engineError(el, code, message) {
	const st = state(el);
	stopTimers(st);
	st.loadState = 'waiting';
	st.error = new MediaError(made, code, message);
	schedule(el, 'error');
	st.networkState = IDLE;
	setDelaying(el, false);
	st.current = null;
}

// ── seeking ───────────────────────────────────────────────────────────

function seek(el, time) {
	const st = state(el);
	if (!st.file && !st.mse || st.readyState === NOTHING) return;
	st.ignorePreloadNone = true;
	setPlayerPreload(el);
	const was = currentTime(st);
	st.seeking = true;
	time = Math.min(time, st.duration);
	const ranges = seekable(st);
	if (!ranges.length) {
		st.seeking = false;
		return;
	}
	time = Math.max(time, ranges[0][0]);
	time = Math.min(Math.max(time, ranges[0][0]), ranges[0][1]);
	if (st.playing && st.lastSeek < was) addPlayed(st, st.lastSeek, was);
	st.lastSeek = time;
	st.poster = false;
	schedule(el, 'seeking');
	// The pipeline seeks: it stops, has only metadata till the frame at
	// time is there, then plays on from it.
	if (st.anchor !== null) rebase(st);
	st.anchor = null;
	clearTimer(st.endTimer);
	st.endTimer = 0;
	st.pos = time;
	st.ended = false;
	st.pipeSeeking = true;
	st.audioWait = false;
	if (st.audio) {
		// A file arriving has its pipeline seek the audio renderer.
		if (!st.net) h.mediaAudioSeek(st.audio, time);
		st.audioLast = time;
		st.audioDone = false;
	}
	const gen = st.gen;
	if (st.readyState > METADATA) setReadyState(el, METADATA);
	clearTimer(st.seekTask);
	// A file arriving seeks once its renderers have enough at time.
	if (st.net) return h.mediaSeek(st.net, time);
	st.seekTask = task(() => {
		st.seekTask = 0;
		if (st.gen !== gen || !st.pipeSeeking || st.readyState < METADATA) return;
		// A MediaSource's seek waits for data at its time.
		if (!st.mse || mseHas(st, st.pos)) prerollSeek(el);
	});
}
// prerollSeek has the pipeline decode the frame at the seek's time. One
// of another size has WebMediaPlayerImpl::OnVideoNaturalSizeChange queue
// resize while the element still seeks, and the seek completes in a task
// after it, as Chrome's renderer prerolls before the seek completes. A
// frame the renderer prerolls that fails to decode stops the pipeline,
// and the seek never completes.
function prerollSeek(el) {
	const st = state(el);
	const w = st.width, h = st.height;
	if ((st.file || st.mse) && st.hasVideo) showFrame(el, st);
	if (st.error) return;
	if (w === st.width && h === st.height) return completeSeek(el);
	const gen = st.gen;
	st.seekTask = task(() => {
		st.seekTask = 0;
		if (st.gen === gen && st.pipeSeeking) completeSeek(el);
	});
}
function completeSeek(el) {
	const st = state(el);
	st.pipeSeeking = false;
	if (Number.isFinite(st.duration) && st.pos >= st.duration) st.ended = true;
	setReadyState(el, st.net ? netReady(st) : ENOUGH);
	if (st.ended && !st.paused) timeChanged(el);
}
function finishSeek(el) {
	const st = state(el);
	st.seeking = false;
	marchesOn(el);
	scheduleTimeupdate(el, false);
	schedule(el, 'seeked');
}

// ── play and pause ────────────────────────────────────────────────────

const autoplayMessage = "play() failed because the user didn't interact with the document first. https://goo.gl/xX8pDD";
function play(el) {
	const st = state(el);
	return new Promise((resolve, reject) => {
		const p = { resolve, reject };
		st.resolvers.push(p);
		const fail = (name, message) => {
			st.resolvers.splice(st.resolvers.indexOf(p), 1);
			reject(new DOMException(message, name));
		};
		if (!activation()[1] && gestureNeeded(el)) {
			if (!st.paused) return playInternal(el);
			return fail('NotAllowedError', autoplayMessage);
		}
		if (st.error && st.error.code === 4) return fail('NotSupportedError', 'The element has no supported sources.');
		playInternal(el);
	});
}
function playInternal(el) {
	const st = state(el);
	if (st.networkState === EMPTY) selectResource(el);
	if (endedPlayback(el, st, true)) seek(el, 0);
	if (st.paused) {
		st.paused = false;
		st.poster = false;
		marchesOn(el);
		schedule(el, 'play');
		if (st.readyState <= CURRENT) schedule(el, 'waiting');
		else notifyPlaying(el);
	} else if (st.readyState >= FUTURE) scheduleResolve(el);
	st.canAutoplay = false;
	st.ignorePreloadNone = true;
	setPlayerPreload(el);
	updatePlayState(el);
}
function pauseInternal(el, why) {
	const st = state(el);
	if (st.networkState === EMPTY) selectResource(el);
	st.canAutoplay = false;
	if (!st.paused) {
		st.paused = true;
		scheduleTimeupdate(el, false);
		schedule(el, 'pause');
		scheduleReject(el, why);
	}
	updatePlayState(el);
}

function setRate(el, rate) {
	const st = state(el);
	if (st.rate !== rate) {
		rebase(st);
		st.rate = rate;
		if (st.audio && st.anchor !== null) h.mediaAudioRate(st.audio, rate);
		schedule(el, 'ratechange');
		armEnd(el);
		netClock(st);
		netPlayback(st);
		tracks()?.rateChanged(el);
	}
}
const validRate = r => r === 0 || r >= minRate && r <= maxRate;

// volumeChanged pauses an element that may only autoplay muted as it
// starts to make sound, as AutoplayPolicy::RequestAutoplayUnmute has it.
function volumeChanged(el) {
	const st = state(el);
	schedule(el, 'volumechange');
	if (st.audio) h.mediaAudioVolume(st.audio, effectiveVolume(st));
	if (effectiveVolume(st) && !st.paused && !activation()[1] && !activation()[0] && isVideo(el)) pauseInternal(el, 'pause');
}

// ── what the element is told of ────────────────────────────────────────

// srcChanged runs as el's src attribute is set: a load.
function srcChanged(el) {
	state(el).ignorePreloadNone = false;
	invokeLoad(el);
}
// sourceAdded runs as a source element is put in el.
function sourceAdded(el, s) {
	const st = state(el);
	if (attr(el, 'src') !== null) return;
	if (st.networkState === EMPTY) {
		selectResource(el);
		st.next = s;
		return;
	}
	if (st.current && s === nextSibling(st.current)) {
		st.next = s;
		return;
	}
	if (st.next || st.loadState !== 'waiting') return;
	setDelaying(el, true);
	st.networkState = LOADING;
	st.next = s;
	scheduleNextSource(el);
}
function sourceRemoved(el, s) {
	const st = state(el);
	if (s === st.next) {
		if (st.current) st.next = nextSibling(st.current);
	} else if (s === st.current) st.current = null;
}
// connected runs as el is put in a document.
function connected(el) {
	const st = state(el);
	if (attr(el, 'src') && st.networkState === EMPTY) {
		st.ignorePreloadNone = false;
		invokeLoad(el);
	}
}
// removed runs as nodes leave a document: the elements playing that are
// no longer in one pause, in a task, if they are not back in one by then.
let removing = 0;
function removed() {
	if (!active.size || removing) return;
	removing = task(() => {
		removing = 0;
		for (const el of [...active]) if (!H.connected(ref(el))) pauseInternal(el, 'removed');
	});
}
// parsed runs as the parser makes media element el, whose muted
// attribute mutes it, or puts source element el in one.
function parsed(el) {
	const r = ref(el);
	if (H.local(r) === 'track') {
		shared.load('tracks');
		shared.trackMembers.inserted(el);
		return;
	}
	if (H.local(r) === 'source') {
		const p = H.parent(r);
		if (p && H.type(p) === 1 && H.ns(p) === HTML && (H.local(p) === 'video' || H.local(p) === 'audio')) {
			const m = api.wrap(p);
			if (states.has(m)) sourceAdded(m, el);
			else parsed(m);
		}
		return;
	}
	if (states.has(el)) return;
	const st = state(el, true);
	if (attr(el, 'src') !== null) srcChanged(el);
	else if (sources(el).length && st.networkState === EMPTY) {
		selectResource(el);
		st.next = sources(el)[0];
	}
}

const TimeRanges = list => api.timeRanges(list);
const members = {
	error: el => state(el).error,
	currentSrc: el => state(el).src,
	networkState: el => state(el).networkState,
	readyState: el => state(el).readyState,
	seeking: el => state(el).seeking,
	duration: el => state(el).duration,
	paused: el => state(el).paused,
	ended: el => {
		const st = state(el);
		return endedPlayback(el, st) && st.rate >= 0;
	},
	buffered: el => {
		const st = state(el);
		if (st.mse) return TimeRanges(shared.mseBuffered(st.mse));
		if (st.net) {
			const b = h.mediaBuffered(st.net), out = [];
			for (let i = 0; i < b.length; i += 2) out.push([b[i], b[i + 1]]);
			return TimeRanges(out);
		}
		return TimeRanges(st.file && st.readyState >= METADATA && Number.isFinite(st.duration) ? [[0, st.duration]] : []);
	},
	seekable: el => TimeRanges(seekable(state(el))),
	played: el => {
		const st = state(el);
		if (st.playing) {
			const t = currentTime(st);
			if (t > st.lastSeek) addPlayed(st, st.lastSeek, t);
		}
		return TimeRanges(st.played.map(r => [...r]));
	},
	getCurrentTime: el => currentTime(state(el)),
	setCurrentTime(el, t) {
		const st = state(el);
		if (st.readyState === NOTHING) st.defaultStart = t;
		else seek(el, t);
	},
	getVolume: el => state(el).volume,
	setVolume(el, v) {
		const st = state(el);
		if (st.volume === v) return;
		if (v < 0 || v > 1)
			throw new DOMException(`Failed to set the 'volume' property on 'HTMLMediaElement': The volume provided (${v}) is outside the range [0, 1].`, 'IndexSizeError');
		st.volume = v;
		volumeChanged(el);
	},
	getMuted: el => state(el).muted,
	setMuted(el, v) {
		const st = state(el);
		if (st.muted === v) return;
		st.muted = v;
		volumeChanged(el);
	},
	getRate: el => state(el).rate,
	setRate(el, v) {
		if (!validRate(v))
			throw new DOMException(`Failed to set the 'playbackRate' property on 'HTMLMediaElement': The provided playback rate (${v}) is not in the supported playback range.`, 'NotSupportedError');
		setRate(el, v);
		updatePlayState(el);
	},
	getDefaultRate: el => state(el).defaultRate,
	getPitch: el => state(el).pitch,
	setPitch(el, v) {
		const st = state(el);
		st.pitch = v;
		if (st.audio) h.mediaAudioPitch(st.audio, v);
	},
	setDefaultRate(el, v) {
		const st = state(el);
		if (st.defaultRate === v || !validRate(v)) return;
		st.defaultRate = v;
		schedule(el, 'ratechange');
	},
	requestFrame(el, cb) {
		const st = state(el);
		if (!st.vfc.size) {
			st.vfcFrom = st.meta?.presentedFrames ?? 0;
			st.vfcCancelled = new Set();
		}
		const id = ++st.vfcNext;
		st.vfc.set(id, cb);
		frameCallbacks.add(el);
		return id;
	},
	cancelFrame(el, id) {
		const st = state(el), cb = st.vfc.get(id);
		if (!cb) return;
		st.vfc.delete(id);
		st.vfcCancelled?.add(cb);
	},
	quality: el => {
		const st = state(el);
		return new VideoPlaybackQuality(made, g.performance.now(), st.decoded, st.dropped);
	},
	videoWidth: el => state(el).width,
	videoHeight: el => state(el).height,
	load(el) {
		state(el).ignorePreloadNone = true;
		invokeLoad(el);
	},
	play,
	pause: el => pauseInternal(el, 'pause'),
	preloadChanged: setPlayerPreload,
	srcChanged, sourceAdded, sourceRemoved, connected, removed, parsed,
	sourceNode: el => state(el).sourceNode,
	// setSourceNode is HTMLMediaElement::SetAudioSourceNode: node, the
	// host's id, takes the audio of the element's players from now on.
	setSourceNode(el, node, id) {
		const st = state(el);
		st.sourceNode = node;
		st.sourceNodeID = id;
		if (st.audio) h.mediaAudioClient(st.audio, id, st.opaque);
	},
	// captureStream is HTMLMediaElementCapture::captureStream.
	captureStream(el) {
		const st = state(el);
		if (st.src && st.opaque)
			throw new DOMException("Failed to execute 'captureStream' on 'HTMLMediaElement': Cannot capture from element with cross-origin data", 'SecurityError');
		shared.load('media');
		return shared.captureElement(el, () => ({
			src: st.src, opaque: st.opaque, stream: shared.load('media').isStream(st.srcObject) ? st.srcObject : null,
			hasVideo: st.hasVideo, hasAudio: st.hasAudio, width: st.width, height: st.height,
			frame: st.hasVideo && st.framed && st.readyState >= CURRENT ? [st.width, st.height] : null,
		}));
	},
	// srcObjectChanged runs as el's srcObject is set to o: a load.
	srcObjectChanged(el, o) {
		state(el).srcObject = o;
		invokeLoad(el);
	},
	known: el => states.has(el),
	// What text tracks ask of their media element (js/web/tracks.js).
	textTracksOf: el => state(el).textTracks,
	setTextTracks(el, l) { state(el).textTracks = l; },
	posterShown: el => state(el).poster,
	lastSeek: el => state(el).lastSeek,
	queueEvent, scheduleTrackLoad,
	// trackReadinessChanged is HTMLMediaElement::TextTrackReadyStateChanged.
	trackReadinessChanged(el, t) {
		const st = state(el);
		if (st.selecting.includes(t) && st.networkState !== EMPTY) setReadyState(el, st.playerReady);
	},
	trackRemoved(el, t) {
		const st = state(el);
		st.selecting = st.selecting.filter(x => x !== t);
	},
};

// VideoPlaybackQuality is what getVideoPlaybackQuality tells of a video's
// frames: none is ever corrupted.
class VideoPlaybackQuality {
	#time; #total; #dropped;
	constructor(key, time, total, dropped) {
		if (key !== made) api.illegal('VideoPlaybackQuality');
		this.#time = time;
		this.#total = total;
		this.#dropped = dropped;
	}
	get creationTime() { return this.#time; }
	get totalVideoFrames() { return this.#total; }
	get droppedVideoFrames() { return this.#dropped; }
	get corruptedVideoFrames() { return 0; }
}

return { MediaError, VideoPlaybackQuality, members };
})
