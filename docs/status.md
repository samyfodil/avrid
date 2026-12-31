# Status

avrid browses real sites. Google Search and YouTube are the sites used most to find what is
missing; each gap found there is fixed in the platform and tested against Chrome 143 with a page
of its own.

## What works

- **HTML.** The whole parsing algorithm, with `document.write` and parser-pausing scripts, `document.open` on a loaded document, every
  encoding of the Encoding Standard, declarative shadow roots, and customizable `select`. All
  html5lib tree-construction and tokenizer cases pass ([html-parity.md](html-parity.md)).
- **CSS.** The cascade with layers, `@scope`, container and media queries,
  `@supports`, custom properties and `@property`, Selectors Level 4 with `:has()`, and the
  CSSOM. 1809 of the 1939 web-platform-tests reftests that avrid runs pass
  ([css-parity.md](css-parity.md)).
- **Layout.** Block and inline formatting, floats, flex, grid with subgrid, tables, multi-column,
  positioned and sticky boxes, ruby, bidirectional text, writing modes, MathML and SVG, scrolling,
  transforms with perspective, filters, masks and clip paths.
- **Text.** TrueType, CFF and CFF2 fonts, WOFF and WOFF2, variable fonts, OpenType shaping,
  hinting and rasterization as Chrome does them, Chrome on Linux's default and fallback fonts,
  and the CSS Font Loading API.
- **Images.** PNG, JPEG, GIF and WebP decoded byte for byte as Chrome decodes them, and SVG
  images.
- **Scripts.** The DOM, events and input, custom elements and shadow DOM, ES modules with import
  maps and JSON modules, dedicated workers and messaging, `fetch`, XHR and streams, WebSockets
  (with `WebSocketStream`, which keeps reading while its readable is full, where Chrome waits)
  and EventSource, URLPattern, CSS Typed OM, IndexedDB, the Cache API, the origin private file
  system and the File System Access pickers, Web Locks, the Cookie Store API, canvas 2D, WebGL,
  WebGPU, WebAssembly, Web Animations, the navigation API, Trusted Types, Web Crypto and the
  performance timeline (navigation, resource, paint, largest contentful paint, element, layout
  shift, event and long animation frame entries).
- **Automation.** Contexts and pages that programs drive from Go: navigation with Playwright's
  waits, a navigation hook, `Evaluate`, an accessibility snapshot with refs, Playwright's locators
  (CSS piercing open shadow roots, text, role, label and the other `getBy` kinds, filters, strict
  mode), frames (by name, URL or frame locator, nested, with reads, actions, waits and snapshots
  inside), waits for a selector, a function and a URL, actions on refs and locators with
  Playwright's actionability checks (click and double click with Playwright's options, hover,
  fill, press, type, select, check), the mouse and keyboard with click counts, context menus,
  wheel events and selecting with the mouse as Chrome has them, init scripts, screenshots of the
  viewport, the full page, a clip or an element, as PNG or JPEG, cookies and storage state,
  request routing, events and extra headers, HTTP credentials and a proxy, file uploads and file
  choosers, a clock that pauses and runs on as Playwright's does, editing content that is
  `contenteditable`, console messages and dialogs, popups that `window.open`, links and forms
  open, with their openers, messages, names and closing as Chrome has them, downloads, in
  process or each context in a child process over ConnectRPC, and pages in a window under a
  chrome of the program's, as `host/viewer` and `host/cmd/avrid` are ([automation.md](automation.md)).
- **Desktop apps.** A Go program and a web frontend in native windows, the page calling bound Go
  methods through generated glue with typed modules, events both ways, a development server
  with hot module replacement, more windows, menus, a tray icon and the system's dialogs, on
  Linux, macOS and Windows ([desktop/README.md](../desktop/README.md)).
- **Browser.** Navigation and session history, Chrome's request headers with Fetch Metadata and
  User-Agent Client Hints, cookies as Chrome keeps them, the preload scanner, native windows on
  Linux (X11 and Wayland), macOS and Windows, and GPU compositing.

## Known gaps

### Platform APIs

`getAnimations` lists CSS animations and transitions as `CSSAnimation` and `CSSTransition`
objects, in Chrome's order, and scripts can play, pause, seek, finish, cancel and change the rate
of them. What their effects lack: `getKeyframes()` gives no keyframes (Chrome lists their properties
in the order of a Blink hash set); `setKeyframes` and a new `target` or `effect` do not change
how the page is styled. `updateTiming` restyles a CSS animation, not a transition, but not with a
`linear()` easing; and the style resolved as the animation's properties change, which Chrome times
by those properties alone, lasts until the next restyle of any element, where Chrome keeps it until
the element itself is restyled.

CSS Typed OM's `computedStyleMap()` gives a `transform` with a translation that is not linear in
the box's size, as `min(10px, 50%)` is not, as the one matrix it comes to, where Chrome gives the
list of functions, and Typed OM cannot set properties Chrome has that avrid's
styles do not (`touch-action`, `offset-rotate`, `image-rendering`, `tab-size` and
`anchor()` values among them), though it parses them.

The SVG DOM's typed interfaces are Chrome's: lengths, angles, numbers, points, rects, matrices,
transforms, `preserveAspectRatio` and their lists, each animated attribute read from and written
back to its attribute with Chrome's parsers and number formats, with `getBBox`, `getCTM`,
`getScreenCTM`, `isPointInFill`, `isPointInStroke` and the character queries of text. What they
lack: an `animVal` is always its `baseVal`, as nothing animates; text under a scaling transform is measured at its
own size, where Chrome lays it out in the font scaled; and the box of text turned by `rotate` is
off by up to a tenth of a pixel. SVG text draws in its own face only, with no fallback, so an
emoji in it draws as the face's missing glyph. A `<use>` element draws a copy of what it
references, made again when either changes and kept from scripts as Chrome's shadow tree is,
each element of it matching selectors as the element it copies. Points over SVG content hit the
shape, text or image drawn there as each `pointer-events` value has it, inside the `clipPath`
its `clip-path` names, and a container with `pointer-events: bounding-box` in its box. A
`clip-path` basic shape on an SVG element cuts what draws and what hits as Chrome's does, in its
fill, stroke or view box, except that a group's or text's stroke box is taken as its object
bounding box. An SVG element drawn through a clip path or shape whose edge crosses one of Chrome's
256px raster tiles is a level or so off near it, and a stroke drawn through a clip whose side
edges fall between pixels is a few levels off along its slanted edges. `getComputedStyle` gives
a `url()` in `clip-path`, `fill`, `stroke` and the markers only for a reference within the
document, `none` for one to another file, and leaves out a paint server's fallback of `none`.

Shared workers are shared by the pages given the same `js.Origins`, a browser context's tabs,
and run on once the page that started one closes, while another is connected, and
`MessagePort`s go to and from them as Chrome's do, as do the errors their `SharedWorker`
objects get.

Service workers register, install, activate, skip waiting, claim clients, update and
unregister as Chrome's do, with their registrations kept in `js.Origins`, each worker running on
a goroutine of its own and stopping 30 seconds after the last window of its origin closes. A
controlled page's `fetch` and asynchronous XHR, and in the browser its document and
subresources, go to the worker's fetch event first; `respondWith`, falling back to the network,
`Response.error()`, `clients.matchAll` and `get`, and messages both ways, with the
`MessagePort`s they carry, work. What they lack: a synchronous XHR, a frame's document and what
a frame loads bypass the worker; navigation preload is never enabled; `clients.openWindow` and
`focus` work only while a `notificationclick` is handled, as Chrome lets them, and `navigate` is
refused; a script unchanged for a day is not fetched past the HTTP
cache when `updateViaCache` is `all`; and a module worker's imports are fetched as it runs, not
checked at registration.
Registrations show persistent notifications with `showNotification`, which
`getNotifications` lists in Chrome's order, and a click or close reaches the worker as a
`notificationclick` or `notificationclose` `NotificationEvent`, with the `action` of the button
clicked, even after the page that showed it closed, checked against Chrome 143's log of the same
page. They have no push, background sync or background fetch.

Notifications a page makes with `new Notification` show, and fire `show`, `click`, `close` and
`error`, as Chrome 143's do, checked against Chrome run headless on a notification server of the
test's own: through a `browser.Notifier`, else the tab's window where it shows the system's, as
`host.Window` does, a tag's next notification taking the place of the one before across a
context's pages, closing it first; with neither they show nowhere, firing the same events.
`requestPermission` asks the notifier, which a `host.Window` asks with a question dialog and a
desktop app grants its own origin; with none it denies, as headless Chrome does, and the decision
is kept for the origin. `Notification` is in dedicated workers as Chrome has it, without
`requestPermission`, and in service workers only to read. A click on one whose page is gone opens
a page of its origin and closes it, as Chrome does. Pictures are scaled with skia's Hamming
filter as Chrome's are, and SVG ones drawn to fill Chrome's box for them; buttons' icons too.
What they lack: a button with a text field (`type: 'text'`) shows as a plain button, and replies
are never sent; the worker's window comes to the front only as the system lets a program raise
it.

Audio and video elements load and play as Chrome's do with `--mute-audio`. That covers the
load and resource selection algorithms with `<source>` children; ready and network states;
the events, in Chrome's order; `play()` and `pause()` with their promises and Chrome's
autoplay policy, which lets a muted video play without a user activation; seeking,
`loop` and the end of playback; the playback rate and volume; and the time ranges.
Time runs on the clock of an element's audio where it plays (below), else on the page's, and
`canPlayType` answers as Chrome on Linux does, for HEVC as the machine's hardware decoders have it.
Media from http and https loads as Chrome's MultiBufferDataSource loads it, in 32 KiB blocks:
`Range: bytes=N-` requests, a new one for a seek past what has come and none for one within it;
206, 200 and 416 answers and servers without ranges; redirects, and the origin a response without
CORS must keep across requests; and a resource kept for the next element that loads it. WebM, MP4
and WAV are demuxed as their bytes come, so an element has its metadata from the first blocks,
plays before the file has come and waits when playback catches up with the download: its audio
renderer takes the audio's packets, cut as FFmpeg cuts them, as they are demuxed and underflows
where they run out, so the element waits with its clock stopped at the end of the audio played and
plays on from the next frame once the renderer has enough again; a seek past what has come flushes
it. `buffered`, `progress`, `suspend` and `stalled`, the network and ready states, and where a load
defers, stops or goes on for `preload` none, metadata and auto, follow Chrome's data source, its
download-rate estimate and its renderers' thresholds; a file without ranges or a length is a
stream, which preloads no more than its metadata and is not seekable.
Text tracks behave as Chrome's too: `<track>` elements load WebVTT files, parsed as Chrome
parses them (no regions, which Chrome does not enable), and `addTextTrack` makes tracks;
default tracks are selected automatically, `getCueAsHTML` builds Chrome's tree, and the
cue timeline fires `enter`, `exit` and `cuechange` as playback and seeks pass the cues.
Cues are not drawn. A `MediaStream` set as `srcObject` plays as Chrome's WebMediaPlayerMS plays it:
its first video track's frames, the first of which has the element's metadata, their sizes and
times, and its audio at once. `captureStream()` gives Chrome's tracks of what an element loads, its
video's frames 30 times a second once it has played, and of a stream it plays, which share its
tracks' state.
VP8, VP9, H.264 and AV1 video, from a file or a MediaSource, are decoded as libvpx, FFmpeg's h264
decoder and dav1d decode them, bit for bit, and drawn as Chrome draws them in a screenshot, pixel for pixel: a paused or seeked element shows the frame
for its time, a playing one the frame Chrome's renderer picks for the coming display interval,
and the poster shows until a frame is available, by Chrome's rules. Frames are converted to RGB
with libyuv's matrix for the track's color space and scaled into the rectangle `object-fit` and
`object-position` give them, as Chrome's compositor scales them; `videoWidth`, `videoHeight` and
the intrinsic size come from the track. A video is an image source for `drawImage`,
`createPattern`, `createImageBitmap`, WebGL's `texImage2D` and `texSubImage2D` and WebGPU's
`copyExternalImageToTexture`. `requestVideoFrameCallback`, `getVideoPlaybackQuality` and the
`webkitDecodedFrameCount` and `webkitDroppedFrameCount` counts answer as Chrome's do, and a frame
that fails to decode gives `MEDIA_ERR_DECODE` with Chrome's message. H.264 is decoded in every form
Chrome's FFmpeg plays: Constrained Baseline to High 4:4:4 Predictive, CAVLC and CABAC, B-frames
with spatial and temporal direct prediction, weighted prediction, the 8×8 transform and scaling
matrices, several slices and reference frames, long-term references and memory management
operations, PAFF and MBAFF interlacing, 4:2:0, 4:2:2, 4:4:4 and monochrome at 8 to 12 bits, and
lossless coding; 14-bit streams fail as Chrome fails them. A damaged stream fails as Chrome's
does: its FFmpeg is built without error resilience and stops at the first error, so nothing is
concealed and the video fails with Chrome's message, as late as a frame thread gives it; a slice
cut short that decodes to its end on the bytes after it shows what Chrome shows. Frames come out
in FFmpeg's display order, held back as its `has_b_frames` holds them. Each one shows its cropped picture as Chrome
does: from the coded picture's top-left sample, a left crop FFmpeg cannot align to 32 bytes
dropped. Its colors follow the VUI's color description, else the container's, else Chrome's
guess: BT.601 below 720 lines and BT.709 from there for a file, BT.709 for a MediaSource; 10- and
12-bit, 4:2:2, 4:4:4 and GBR frames are converted as libyuv converts them for Chrome. H.264 plays
from MP4, QuickTime, 3GP and Matroska files and from fragmented MP4 and MPEG-2 TS through a
MediaSource; like Chrome, avrid plays neither MPEG-2 TS nor HLS from a `src`.
Video decodes on the GPU where the machine has a decoder for it, as Chrome's does: on
VideoToolbox on macOS (H.264, HEVC Main and Main 10, and VP9 profiles 0 and 2 and AV1 where the
Mac's hardware has them), on VA-API on Linux (H.264 Constrained Baseline, Main and High, HEVC
Main, Main Still Picture and Main 10, VP9 profiles 0 and 2, and AV1 Main without spatial layers or
super-resolution, in 4:2:0 where the driver has
their profiles, as Chrome's VaapiWrapper maps them, on a render node of any driver but NVIDIA's,
which Chrome skips too) and through Media Foundation on
Windows (H.264, and HEVC, VP9 and AV1 where Windows has decoders for them, on a D3D11 device with
the decoder profile of the stream, as Chrome's D3D11VideoDecoder asks). As Chrome's DecoderSelector
does, a video 360 lines high or more goes to the hardware and a smaller one to software; a codec
software does not decode goes to the hardware at any size. A decoder that fails before it has
given a picture hands the video to the next, hardware to software or software to hardware, which
decodes it again from its last key frame, as DecoderStream falls back; one that fails after is a
decode error, its `MediaError` message naming the first error a decoder logged, as Chrome's does
(on VA-API `VaapiVideoDecoder: error decoding stream`). The hardware's pictures are copied into
the page's memory and converted as software's are. It decodes H.264 from the pictures the h264
decoder parses, so frames come out in the same order, and those of every conformance stream it
takes match software's bit for bit. On VA-API, HEVC decodes from the pictures package h265 parses,
with the reference picture sets and output order of Chrome's H265Decoder: libx265 and VA-API
encoded clips with B-pyramids, open GOPs, RADL and RASL pictures, slices, tiles, WPP, scaling
lists, weighted prediction, 10 bits and cropped odd sizes match FFmpeg's decode bit for bit (one
with 16-sample CTBs matches FFmpeg's VA-API decode and VideoToolbox's, where FFmpeg 6.1's software
decode differs from both). VP9 decodes there from the headers package vp9 parses, as VP9Decoder hands frames to
its accelerator: 275 of libvpx's test vectors, and clips with hidden alt-ref frames, frames shown
again, tiles, segmentation and 10 bits, match software bit for bit. HEVC, which Chrome
decodes on hardware alone, plays where there is a decoder for its profile, `canPlayType` and
`isTypeSupported` answering for `hev1` and `hvc1` as Chrome does there, and elsewhere as Chrome
does on a machine without one. `browser.Options.HWVideo` and avrid's `-hwvideo` choose `auto`,
`on` (hardware at any size) or `off` (software alone, as Chrome's
`--disable-accelerated-video-decode` has it, which avrid takes too); a program that sets no
decoder, as tests do, decodes in software, so they are the same on every machine. A video with an
alpha channel decodes in software, Chrome's platform decoders taking none.

VP9 is decoded in all four profiles, 8 to 12 bits, 4:2:0, 4:2:2, 4:4:4 and GBR, with hidden alt-ref frames, references
of other sizes and streams that change size, which fire `resize` as Chrome's do; a 4:4:0 stream, or
one whose first frame fails, gives Chrome's error after the element reaches HAVE_ENOUGH_DATA. Its
colors follow the container's (WebM's Colour element, MP4's `vpcC` and `colr`) where they make a
color space, else the bitstream's, and a MediaSource's default to BT.709 as Chrome's parsers default
them; PQ and HLG frames are converted as Chrome converts them for a screenshot, without tone mapping.
VP8 and VP9 in WebM with an alpha channel (`AlphaMode` and `BlockAdditions`) decode it with a second
decoder, as VpxVideoDecoder does, and are blended over the page and on a canvas as Chrome blends
them. VP9 plays from WebM and MP4 files and from WebM and fragmented MP4 through a MediaSource.
AV1 is decoded in its three profiles, 8 to 12 bits, 4:2:0, 4:2:2, 4:4:4 and monochrome, with film
grain, super-resolution, intra block copy, scaled references, size changes and spatial and temporal
layers, as the dav1d Chrome 143 bundles decodes them: dav1d's and libaom's test vectors match bit for
bit. Its frames come out in the order dav1d's frame threads, as many as Chrome gives it, put a
stream with spatial layers in; a frame it fails gives dav1d's error in Chrome's message. Its colors
follow the sequence header's where it gives any, else the container's. AV1 plays from WebM and MP4
files and from WebM and fragmented MP4 through a MediaSource. What they lack:
- WebM, MP4 (fragmented too), Ogg, WAV, MP3, FLAC and ADTS are demuxed, with Chrome's
  durations; an Ogg stream that does not start at 0 is taken to.
- Ogg, MP3, FLAC and ADTS files, data: and blob: URLs, and the media of a page a service worker
  controls are read whole before they play.
- The bytes of a file stay in the page's memory as they come, where Chrome's cache drops blocks far
  from playback: one that does not fit fails to load, and one of unknown length stops at 64 MiB.
- An element's audio plays as Chrome's audio renderer plays it, in each codec Chrome plays: WAV's
  PCM, FLAC (in Ogg, MP4 and Matroska too), MP3, AAC, Vorbis and Opus, decoded as Chrome's
  `FFmpegAudioDecoder` decodes them, Opus as float, and AAC and Vorbis clipped to full scale as
  Chrome reads their planar float; trimmed as `AudioDiscardHelper` trims them; kept in Chrome's
  queue, which keeps the pitch at a `playbackRate` other than 1 by WSOLA and resamples without
  `preservesPitch`, sample for sample as Chrome does on x86-64 with AVX2 and FMA; and mixed with
  the page's other elements of its format on an output of Chrome's playback buffer size, faded
  in, at its volume; muted or at volume 0, on a null output. Its clock, held back by the output's
  delay, is the element's time, which the video's frames follow, and the end of the audio heard
  ends playback; given to a `MediaElementAudioSourceNode`, it plays into the graph instead, which
  then drives that clock. Audio through a MediaSource or a MediaStream plays no sound, and time
  runs on the page's clock. The decoders keep up, so the audio underflows only where a file still
  arriving runs out; and with a device the device resamples it, where Chrome resamples it to the
  device's rate itself. Stereo Opus to a mono device, which Chrome decodes without phase
  inversion, as here, is unchecked against Chrome, as is the audio after a seek but in PCM.
- An AV1 error dav1d meets in a tile, which it reports as a later picture is taken (Chrome's
  `dav1d_get_picture() failed`), is reported as the frame is sent (`dav1d_send_data() failed`).
  dav1d's low-delay mode, one frame thread, which Chrome takes for real-time streams, is not
  modelled: in it two frames of a stream with spatial layers can come out in another order.
- VA-API AV1 is unchecked: the one driver it has met, Intel's iHD 24.1.0, fails every AV1 frame,
  FFmpeg's too, and the video falls back to software.
- On VA-API a VP9 inter frame that changes size is dropped, as VP9Decoder drops it, with the
  frames after it to the next key frame, and the 76th fails the video; libvpx scales the
  references instead. libvpx's 27 test vectors that resize, or have spatial layers, differ from
  software there. No HEVC with long-term reference pictures has been decoded on VA-API: no encoder
  at hand makes them.
- Media Foundation has decoded only on a machine with no GPU, in its decoders' own software, which
  avrid uses only in tests; its GPU path, and its HEVC, VP9 and AV1, have not run.
- The hardware takes no Extended, High 10, 4:2:2, 4:4:4, monochrome or lossless H.264, none whose
  `frame_num` skips, and on macOS no interlaced H.264: those decode in software.
- The macroblocks of a damaged H.264 picture that no slice decoded are zeros, as in a buffer
  Chrome has just made; where Chrome reuses a buffer, after a seek, they keep what it held.
- An error in the fourth packet of an H.264 video, or in a later one that B-frames have decoded
  sooner, fails the video as it loads, where Chrome, which stops reading a packet earlier, fails
  it at the first seek or play.
- H.264 is decoded on one goroutine, slower than FFmpeg decodes it on one thread.
- VP9 is decoded on one goroutine, about 1.4 times slower than libvpx on one thread (on an M4,
  8-bit 1080p at 190 frames/s against 269, 10-bit 720p at 401 against 444). Its motion
  compensation, loop filter and 4×4 and 8×8 inverse DCTs run in AVX2 and NEON at every bit depth;
  its larger and ADST transforms, entropy decoding and a scaled reference's horizontal filter run
  in Go.
- AV1 is decoded on one goroutine, 3.3 to 4 times slower than dav1d on one thread (on an M4, 1080p
  at 121 frames/s against 403, 360p at 1486 against 6150). Its 8-bit motion compensation, CDEF and
  Wiener filter run in AVX2 and NEON; its entropy decoding, inverse transforms, loop filter,
  self-guided filter, film grain, warped and masked prediction, scaled references and high bit
  depths run in Go.
- Frames over 8192×4352 decode, as Chrome's do: VP8 up to 16383 samples on a side, the most its
  header codes; VP9 up to 16384; H.264 as far as FFmpeg's `av_image_check_size` and Chrome's
  32767 on a side take it (16384×16128, not 16384×16144), and a container giving a size
  `av_image_check_size` refuses fails the decoder's initialization. Their pictures count against
  the page's memory, 512 MiB by default, so a video of 9216×5760 or more in VP8 or H.264, or
  10240×6400 or more in VP9, fails with a decode error where Chrome plays it.
- An MP4 whose sample entry gives H.264 another size than its SPS shows the SPS's from its
  metadata on, where Chrome shows the sample entry's until a frame decodes; one whose SPS is
  over 32767 samples on a side, its sample entry not, has no supported streams, where Chrome
  fails it as it decodes.
- Frames are decoded on the page's goroutine as they are needed, not on a thread of their own.
- `drawImage` of a video at a size other than its own filters it otherwise than Chrome: pixels
  differ by up to 15 levels in a whole frame enlarged, 57 at the edges of a part of one enlarged,
  and 1 where it shrinks. A texture upload of one differs from Chrome's, which converts it on the
  GPU, by a level in a few channels.
- A video whose color space has the sRGB transfer, which Chrome draws as nothing, is drawn.
- A frame that fails to decode is found up to a frame later than Chrome finds it, and the decoded
  and dropped frame counts follow a model of how far Chrome's renderer reads ahead, which can
  count a frame fewer than Chrome does as a MediaSource starts.
- A `MediaSourceHandle` is no `srcObject`.
- A captured audio track's settings never learn the format of the audio, as none is rendered.

Media streams hold tracks as Chrome's do: `MediaStream` with its track lists, `active` and its
events, and the tracks of `canvas.captureStream()` and of a `MediaStreamAudioDestinationNode`, with
their settings, capabilities, clones, stats and `stop()`. What they lack:
- `getUserMedia` finds no camera or microphone, so no track captures one.
- `applyConstraints` keeps the constraints it is given without applying them to the track's
  settings.

Media Source Extensions behave as Chrome's: `MediaSource`, `SourceBuffer` and
`SourceBufferList` with Chrome's `isTypeSupported`, events and exceptions; WebM, fragmented MP4,
MP3, ADTS and MPEG-2 TS (H.264 with AAC or MP3) byte streams; the segments and sequence modes, `timestampOffset`, append windows,
`remove`, `abort`, `changeType` and `endOfStream`; the duration and buffered ranges as Chrome's
ChunkDemuxer reckons them; and an element that waits as its data runs out and ends with the
stream. What they lack:
- MPEG-2 TS streams encrypted with SAMPLE-AES, and their CAT, ECM and PSSH sections, are not
  read; neither are the High profile parts of an H.264 picture parameter set or the parts of a
  slice header after its picture parameter set, so one whose later fields Chrome finds invalid is
  taken.
- `MediaSource` in dedicated workers and `MediaSourceHandle`, though
  `canConstructInDedicatedWorker` is true.
- Eviction frees only ranges and frames before the playback position, where Chrome also frees
  ranges after it; an audio frame cut by the append window start keeps no preroll.

Web Audio renders as Chrome's does on x86-64 with AVX and FMA, sample for sample, on every CPU:
`OfflineAudioContext` with the oscillator, buffer source, constant source, gain, delay, biquad
and IIR filters, wave shaper with its oversampling, dynamics compressor, convolver, stereo and
equal-power panners, splitter, merger and analyser, and `ScriptProcessorNode`, whose
`audioprocess` events an offline context waits for and a realtime one posts, double-buffered with
Chrome's `playbackTime`; the `AudioParam` timelines, sample-accurate or by quantum; channel counts,
modes and mixing; `suspend` and `resume` with Chrome's events and their order; and Chrome's
exceptions. An `AudioContext` runs as Chrome's does: on the output device
a host sets (PulseAudio or PipeWire, CoreAudio, WASAPI), or, with none or muted, on Chrome's fake
output, 441-frame buffers at 44.1 kHz on the page's clock; its sample rate, its buffers as the
latency hint and the output have them, `baseLatency`, `outputLatency` and `getOutputTimestamp`,
`currentTime` in the quanta Chrome's destination renders a buffer ahead, the autoplay policy, which
starts it with the document's user activation or a source's start, and its states, promises and
events. A `MediaElementAudioSourceNode` takes its element's audio, which then sounds only
through the graph and runs on its pulls, at the element's volume, silent while muted or for
another origin's media, resampled to the context's rate as Chrome resamples it. A
`MediaStreamAudioDestinationNode`'s track carries its audio, in Chrome's 10 ms buffers and FIFOs, to
the `MediaStreamAudioSourceNode`s on it in any context, mixed to stereo and resampled as Chrome's
`AudioConverter` does; a disabled track carries silence. What it lacks:
- A context renders on the output's thread under one lock with the page's other graphs, so an
  `OfflineAudioContext` rendering, or a convolver taking its buffer, holds it up for a while, where
  Chrome's audio thread skips the node that is busy.
- `decodeAudioData` decodes WAV (PCM of 8 to 32 bits, 32-bit float, A-law and μ-law), FLAC, MP3
  (layers I to III, as Chrome's fixed-point FFmpeg decoder takes them), AAC (LC, Main, LTP, LD and
  ELD, with spectral band replication and parametric stereo, so HE-AAC and HE-AACv2, in MP4 and
  ADTS), Vorbis in Ogg and WebM (floors 0 and 1, residues 0 to 2, 1 to 8 channels, any rate Chrome
  takes) and Opus in Ogg, WebM and MP4 (SILK, CELT and hybrid, any frame size and packing, channel
  mapping families 0, 1 and 255, damaged packets included), to Chrome's samples, resampled as
  Chrome resamples them. AAC in Matroska and WebM is not trimmed as Chrome trims it. FLAC in Ogg,
  MP4 or WebM, and WAV of 64-bit floats, which crash Chrome's renderer, reject with an
  `EncodingError`, as do USAC (xHE-AAC) files, which Chrome's FFmpeg never decodes.
- HRTF panning renders as equal-power.
- An `AudioWorklet` runs none of its modules, so no `AudioWorkletNode` can be made.
- A `MediaStreamAudioSourceNode` on a track of `getUserMedia`, WebRTC or `captureStream()` is
  silent, as those tracks carry no audio here. Chrome's console messages for a
  `ScriptProcessorNode` and for another origin's media element are not logged.

WebRTC negotiates as Chrome's does: `RTCPeerConnection` makes Chrome's offers and answers, SDP
line for line, with its codecs, header extension ids, BUNDLE, msid, simulcast rids and data
channel sections; the signaling state machine, implicit and explicit rollback,
`negotiationneeded`, transceivers and their directions, the tracks `addTrack`, `addTransceiver`,
`replaceTrack`, `setStreams` and the legacy `addStream` send, signaled by msid as Chrome signals
them, the remote streams `track` events carry, codec negotiation, configuration and ICE
server checks, certificates (ECDSA P-256 and RSA), `getCapabilities` and Chrome's exceptions. It
gathers one host candidate on each default route, named by an mDNS `.local` host, as Chrome does
without media permission, and asks the configuration's STUN servers for its address outside: a
server reflexive candidate for each address they see, retransmitting as Chrome does and firing
`icecandidateerror` for a server that never answers. An ICE restart gathers again with new
credentials on both sides and moves to the new candidates' pair, the old one carrying the data
until then. Connections connect over UDP: ICE checks with Chrome's pacing,
nomination and states, DTLS 1.2 with the certificates checked against the SDP fingerprints, and
SCTP with data channels (DCEP, ordered or not, partial reliability, stream reset close); events
fire in Chrome's order, and `getStats` reports the transport, candidates, pair, certificates and
channels. It connects to Chrome both ways. What it lacks:
- DTLS 1.3, which Chrome speaks to itself; it falls back to 1.2 with avrid, so `getStats` shows
  the 1.2 cipher.
- No mDNS responder or resolver: a peer's `.local` candidates resolve only within the process,
  so other peers are reached through peer-reflexive candidates.
- No relay or TCP candidates. A STUN server is asked once, where
  Chrome keeps asking it, as keepalives, while the connection lives.
- No media: no SRTP, so remote tracks stay muted, as no packet reaches them. Sending a `Blob`
  throws `NotSupportedError`.

The Payment Request API checks what it is given as Chrome does: `PaymentRequest`'s dictionaries,
amounts, currencies, method identifiers, shipping options and modifiers, with Chrome's messages,
`shippingOption` and `shippingType`, the update events, and one `show()` per page load without
the user's activation. It looks for its methods' apps as Chrome's browser does, downloading the
payment method manifests of those named by URL (a `HEAD` for the `Link` header, then the manifest
and its default applications' manifests), so `show()` fails with the reason Chrome gives. What it
lacks:
- No payment apps: none is installed or installable, so `canMakePayment()` and
  `hasEnrolledInstrument()` are false and `show()` always rejects, with `NotSupportedError`, after
  the manifests; a method whose manifests would install an app fails as one with none.
- No `PaymentResponse`, `PaymentAddress` or trusted update events, as no app answers;
  `ServiceWorkerRegistration.paymentManager` is missing, and secure payment confirmation is off,
  as it is in Chrome on Linux.

Form-associated custom elements and `ElementInternals` behave as Chrome's: form owners and the
formAssociated, formDisabled and formReset callbacks, submission values of strings, files and
`FormData`, `setValidity` with its anchor, labels, custom states and `:state()`, the role, ARIA
values and labelling elements in the accessibility tree, and form state restored on going back
through formStateRestoreCallback. What they lack: a file a user picked loses its path in a kept
form state.

WebGL 2 contexts take GLSL ES 3.00 shaders, multiple render targets, integer, float, 3D and array
textures, immutable storage, sampler objects, instancing, vertex arrays, uniform blocks and arrays
of them, blits, `clearBuffer`, pixel buffers, transform feedback, stencil tests and drawing into
the faces of cube maps. A struct in a uniform block cannot hold a matrix of two rows, which keeps
the program from linking, and its matrices are read column-major even in a `row_major` block. Transform feedback captures `drawArrays` only, as WebGL
allows. Occlusion queries count draws rather than samples, and a fence is signaled once the task
that made it ends. An `antialias` drawing buffer and multisampled renderbuffers hold 4 samples,
placed and resolved as Chrome's are; on gogpu's software rasterizer resolves round to nearest, one
level off Chrome's where a pixel is half covered, and alpha to coverage is ignored.
`OES_texture_float_linear` is offered only where the GPU backend can filter 32-bit floats, which
wgpu's Vulkan, Metal and D3D12 backends do not report yet, so pages sample their float textures
nearest there. A canvas drawn rotated or skewed drops the color its drawing buffer holds at alpha
0, which Chrome adds to the page. WebGPU's occlusion queries resolve every query as having drawn, as wgpu has no occlusion
queries, and on a device without timestamp queries, as wgpu's Metal backend is, a pass's
timestamps are the times it was recorded rather than run. `copyExternalImageToTexture` copies
images, canvases, image bitmaps, image data and video. On macOS, WebGPU draws a point
list's points at sizes Metal leaves undefined, and a shader that takes the `distance` of two
scalars fails to compile: both are bugs in gogpu's translation to Metal.

`convertToBlob` and `toDataURL` encode PNG and JPEG, and give PNG for `image/webp`.

XML documents are parsed as HTML: `DOMParser` with an XML type makes no processing instructions
and ignores `xmlns` declarations, `createElementNS` knows only the HTML, SVG and MathML
namespaces, and `createElement` lowercases names in XML documents too. Attributes keep their
namespaces and prefixes as Chrome's do. XPath iterates as Chrome does, its iterators invalidated
by the same changes as Chrome's.

Editing content that is `contenteditable`, or a document in design mode, the page's or a
frame's with no `src`, covers text, paragraphs, line breaks, deleting, selecting with the keys
and the mouse, painting the selection and the caret, formatting by `execCommand` and Control+B,
I and U, undo and redo, copy, cut and paste, and drag and drop. A gap remains: a frame with no
`src` is not laid out (docs/automation.md, Editing).

`window.print()` fires `beforeprint` at the window and its frames' as Chrome does, at once, or
after the load event and `pageshow` for the calls made while the document loads, then calls the
program's hook (`browser.Options.Print`, a desktop app's `OnPrint`) and fires `afterprint`, which
headless Chrome, printing nothing, never fires. avrid lays out no pages for a printer and applies
no `@media print` rules: a program prints by its own means, a screenshot for one.

### Loading

- Web fonts load as the text that needs them is first laid out, before the first paint. There is
  no `font-display` block or swap period: text never paints in a fallback font while its font is
  on its way.
- The loader is synchronous until the first paint. Inserted module scripts and `import()` do not
  yet load fully in the background.
- DOMContentLoaded fires before the tasks queued while the document was parsed, such as the
  `error` event of a script whose `src` is empty, where Chrome runs those tasks first.
- The HTTP cache keeps no partial (206) response.
- A frame that navigated to about:blank from another document makes no entries of the session
  history with `history.pushState` or fragments, which Chrome's do; one on its initial
  about:blank document replaces its entry, as Chrome's does.
- A popup's window is, to its opener, a window of another origin even where it is of the same
  one: no script reads its document, so a popup of about:blank that its opener writes into stays
  blank. The windows of a popup's frames, and the `length` of a popup's window, are not reached
  from another page. A popup that a window of an about:blank frame opens has the frame's parent
  for its opener.
- An iframe that moves loads its document again only once the page is next laid out, where
  Chrome starts as the iframe is inserted.
- A frame's window read while its first document was on its way, its initial about:blank one, is
  not the window the frame has once the document comes, where Chrome's WindowProxy stays the same
  object: a document of the frame's origin takes over what scripts gave that window (its own
  properties, event handlers and listeners), and posting to it reaches the new document, as in
  Chrome, but a script that kept it reads the initial document through it, and the timers and
  animation frames it sets through it do not run. An iframe that had no URL and gets one starts
  with a new window rather than keeping its about:blank one.
- The window of an about:blank frame takes about 100 ms to make, where Chrome takes well under a
  millisecond: its prelude and web.js run in a realm of its own, in the task that first reaches
  the frame, and count against that task's script timeout where one is set.
- Long animation frame entries have no `resolve-promise` script entries.
- The favicons the server has none of are remembered by each process, so contexts that each run
  in a process of their own ask for them again, where Chrome asks once for the whole browser. An
  SVG favicon counts as drawn if its body has an `<svg` tag, without being parsed.
- A PDF, gone to or in a frame, object or embed, is shown in the document Chrome shows one in, of
  type `application/pdf`, whose body is an embed of that type with its own window: Chrome 143's
  viewer (`page.PDFViewer`, `page.PDFView`, `js/web/pdfviewer.js`), its toolbar, sidebar of
  thumbnails and pages laid out, zoomed and shadowed as Chrome's plugin draws them, its compact
  and hidden toolbar and sidebar at the widths and heights Chrome's styles give, the wheel, keys
  and Ctrl+wheel, text selection and copying, find, links, download and print. The print button
  and Ctrl+P hand an embedder's printer (`browser.Options.Printer`, a desktop app's `Printer`) a
  print job (`browser.PrintJob`): the title, the pages and their sizes, the pages the file asks
  to print (its `PrintPageRange`) and the viewer's turn, and each page drawn when asked, at the
  resolution and turn asked for, with the form's values and the strokes, as PDFium prints it
  (annotations flagged to print, fields untinted), on whatever goroutine asks, from a reading of
  the file of its own; without a printer they call the page's print hook. Whether Chrome prints
  a page turned as its viewer turns it is not measured (print preview does not show headless):
  the job leaves it to the printer. Chrome's find bar is the browser's; the viewer has one of its own, which
  shows the current match as a selection. The sidebar slides out and in as Chrome's does,
  remembered in the viewer's storage, with the document outline's tab when the file has one
  (Chrome 143 shows no attachments' tab), its items collapsed, going to their pages, points and
  zooms; the toolbar shows the document's own title. The more actions menu has Chrome 143's items:
  the two-page view (its pages two a row against the middle, fitting the whole width), the
  annotations shown or not, presenting the document fullscreen a page at a time (off in an
  embedded viewer), and the document properties, formatted as Chrome formats them. A file with a
  user password gets Chrome's password dialog and its "Incorrect password", and opens with its
  user or owner password. The pages' text that find and selection read is kept in page memory, 32 pages' at most.
  Forms are filled in as Chrome's plugin has PDFium fill them in: a click or Tab focuses a
  field's widget, which loses its tint (a check box, radio button, list or push button gets the
  dashed focus ring), Tab going through each page's stop and widgets in the page's Annots order
  (or by rows or columns as its Tabs says) and out of the plugin past the last; text fields
  are edited in place with the caret, the selection, the arrows, Home, End, Ctrl+A, cut, copy
  and paste, multiline fields wrapping and taking Enter, MaxLen and comb fields dropping what
  does not fit, read-only ones taking nothing, the focused field's text drawn with red and blue
  swapped as Chrome 143 draws it; check boxes and radio buttons change on a click or Space;
  combo boxes step with the arrows and drop their list from their button or Enter; list boxes
  pick with the mouse and the arrows and show a scroll bar while focused. A field's value is
  set as it loses the focus, its widgets given the appearances PDFium makes for it (the same
  CPDFSDK_AppStream layout that draws a field without an appearance), and the download button
  then offers the file "With your changes" or "Without your changes", the former written whole
  as Chrome writes it (not as an incremental update). The caret does not blink, and a field's
  JavaScript actions, formatting and calculation are not run.
  The toolbar's Draw button turns on Chrome 143's annotation mode: a pen, a highlighter and an
  eraser, with the pen's 20 colors and 5 sizes and the highlighter's 10 and 5, in a bar at the
  bottom of the page area or, from 960 pixels wide, a panel at its side; strokes drawn with the
  mouse (a pen's round, a highlighter's square at 40%), the eraser taking whole strokes, undo and
  redo from the toolbar and Ctrl+Z, Ctrl+Y and Ctrl+Shift+Z. The download then offers the file
  with the strokes, written as Chrome writes them: page content after the page's own, each
  stroke a filled outline marked `/GOOG:INKIsInker`. Not as Chrome: the strokes are the pointer's
  points, not smoothed as Chrome's ink stroke modeler smooths them; the cursor is a crosshair, not
  Chrome's brush circle; the eraser's reach (3 CSS pixels) is not measured; ink a file already
  has cannot be erased, and the thumbnails do not show the strokes.
  Not yet: Roboto (the toolbar is in Noto Sans). Pages and thumbnails are drawn on a goroutine of their own, from
  a second reading of the file into memory of its own, and copied into page memory as the view
  next paints, which waits about a frame for them and else shows them white, as Chrome's plugin
  shows a page until it has drawn it; the view keeps at most 48 MB of them. The view draws at the
  device pixel ratio, as Chrome's plugin does, but avrid's `devicePixelRatio` is always 1. An embedder can take PDFs instead (`browser.Options.PDF`, `desktop.Options.OnPDF`). Package `pdf`
  reads PDF files (cross references and their streams, object streams, incremental updates, files
  whose cross references are broken, the standard security handler's RC4, AES-128 and AES-256
  encryption opened with an empty user password or with `Limits.Password` as the owner's or the
  user's, UTF-8 or Latin-1, as PDFium checks them; a file that needs one fails with `ErrPassword`)
  and draws their pages: paths, clipping, text in the standard fonts and in the font programs
  files embed (Type 1, bare CFF and CID-keyed CFF, OpenType, TrueType with or without a `cmap`,
  glyphs picked by code, name or built-in encoding as PDFium picks them; composite fonts through
  Identity and embedded CMaps and the predefined CJK CMaps PDFium has tables for, written
  horizontally or vertically, with W2 and DW2 and the faces' vertical forms; a CJK font a file
  does not embed drawn, as Chrome on Linux draws it, in the embedder's Noto Sans CJK, in the face
  of the font's character collection, and without one in a built-in face that lacks its glyphs),
  Type 3 fonts, images
  (raw, Flate, LZW, run-length, ASCII, JPEG, CCITT fax, JBIG2 and JPEG 2000, the last decoded
  as OpenJPEG decodes it, at the resolution PDFium asks for, and converted as PDFium converts it;
  sampled at the nearest pixel or bilinearly as
  PDFium's Skia path picks; soft masks, stencil masks and color-key masks, which Chrome 143
  does not apply to CMYK images), form XObjects, blend modes, soft masks (luminosity and alpha, with
  backdrop colors and transfer functions) and transparency groups (a group's alpha and blend mode
  applying to it as a whole, isolated groups), each drawn in a layer as PDFium draws it, the
  seven shading types and shading and tiling patterns, filling and stroking (a tiling pattern's
  cell drawn once at its device size and put down at rounded steps, as PDFium tiles it);
  knockout groups are drawn as other groups, as PDFium draws them.
  Upright rectangles are filled and clipped in whole pixels as PDFium snaps them.
  Annotations are drawn from their normal appearances, form fields tinted as
  Chrome's viewer tints them. An annotation without an appearance stream gets the one PDFium
  makes: squares, circles, text markup, ink, notes and free text as CPDF_GenerateAP draws
  them, and form fields (text, comb, check box, radio button, combo box, list box and push
  button, with their borders and backgrounds) as Chrome's form filler draws them, also when the
  form asks for all of them to be remade. Their text is laid out by avrid's own, simpler layout:
  no bidirectional text, Latin line breaking, and a character the field's font lacks drawn in
  Helvetica or dropped, where PDFium picks a system font; a push button's icon is not drawn.
  A page's text (`Text`) comes
  from ToUnicode CMaps, glyph names, Unicode-coded CMaps and the characters of CIDs in the Adobe
  CJK collections, else, as PDFium gives it, the code itself, with each character's box; the
  characters come from Adobe's current tables, which differ from PDFium's older ones for a few
  percent of the Japan1 and CNS1 CIDs, mostly rare ones, and vertical lines come in content
  order, where PDFium's text orders them right to left. The Symbol font, when not embedded, is drawn in Liberation Serif's
  Greek, and ZapfDingbats in no face that has its glyphs. It draws text with grayscale
  antialiasing and unhinted, where
  Chrome's viewer draws it with subpixel antialiasing, the standard fonts in Liberation, where
  PDFium has Foxit's. CMYK is converted with PDFium's table, and ICC profiles are not applied:
  an ICCBased space draws as its alternate.
  `navigator.pdfViewerEnabled`, `navigator.plugins` and `navigator.mimeTypes` are Chrome's, its
  five PDF viewer plugins and their two types. The embed's `postMessage` does nothing and is
  listed among its own properties, which Chrome's plugin's is not. An object or embed whose
  resource is a PDF shows it as Chrome does, live in a frame of its own with the viewer, the
  object's `contentDocument` the PDF document, both with the plugin's `postMessage`, and the
  page's load event waits for it; it is loaded once laid out, and one not rendered loads
  nothing. Objects and embeds of other documents are still drawn without scripts, with no
  `contentDocument` or window of their own.
- The resources a page asks for once it is shown are fetched each on a goroutine of its own, so
  the resource timing entries of those that end together come in no set order, where Chrome's
  follow the order the document asked for them in. Their `request` events follow that order,
  but for those a route or a service worker takes, which go as they come.

### Rendering

- A hover or active change that a selector reads restyles the whole page, matching again only
  the elements whose selectors read the states that changed, and lays the page out again unless
  only transforms, opacities, corner radii, background positions and background colors of the
  same alpha changed, which it draws again from the layout it kept. Chrome restyles only those
  elements and repaints whatever else changed. A change on a form control or in a frame's
  document restyles and lays out the whole page, and so does any focus change.
- A COLR glyph's text shadow takes its coverage from the glyph in opaque black and its first
  palette, where Chrome's takes the alpha of the text color and the palette `font-palette`
  picks. `font-palette` does not animate.
- Chrome on macOS draws Apple Color Emoji through CoreText, about an eighth of an em lower than
  the sbix table places its images, where avrid draws them, and larger below 26px (a 20px
  image at 16px).
- An unhinted web font's glyphs at fractional positions are drawn at whole pixels, where Chrome
  draws them at subpixel steps.
- Arabic in Noto Sans Arabic, the font Chrome on Linux falls back to, advances as Chrome's
  does, but some tens of pixels of a word at 28px, along its letters' joins, are up to a third
  of their range off Chrome's. Arabic letters split between inline elements are shaped apart,
  in the forms they take alone, where Chrome shapes them across the boundary and joins them.
- Emoji in text presentation, lone regional indicators and lone skin tones, which Chrome draws
  in FreeSerif or Noto Sans Symbols 2 when DejaVu Sans lacks them, are drawn in color from the
  emoji font; marks after an emoji in its cluster are drawn in the first font only after a
  page's family fonts lack them.
- A color glyph under a transform is drawn into its layer at its size and the layer
  transformed, and canvas text draws color glyphs only filled with a color, source-over, no
  clip path and no shadow.
- An SVG fill or stroke painted with a gradient or pattern, or through a clip path or filter, is
  filled into a mask as large as the box around it, and a live page keeps a copy of it to move
  its layers: a 1.3px line across a 620×615 box takes about 1.5 MB, however little of the box it
  covers. One painted in a color, in a transformed box or not, is kept in bands cut to what it
  covers.
- A long SVG stroke in a scaled or turned box differs from Chrome's along its edges, by up to
  about 150 levels at some pixels for scales from 0.35 to 2, and one in a box moved by a
  fraction of a pixel, or moved and crossing Chrome's raster tiles, by a few levels.
- An SVG fill or stroke whose box is over 4M pixels is not drawn in a box with no transform, or
  one moved by whole pixels. In a box moved by a fraction of a pixel or turned, its bands are
  filled a part of their rows at a time, and its edges in the rows either side of a part's edge
  can differ by a few levels.
- A curve drawn in a layer Chrome saves, as for `opacity` over a clip, draws a pixel or two at
  its left edge a few levels off.
- A nested `<svg>` in a rotated group is clipped to the outer root's box, not to its own
  viewport.
- An SVG with `overflow: visible` whose box sits at the very corner of the space it is drawn in,
  the page's origin, draws one draw under `opacity` a level off: Chrome folds the opacity into
  it there, where it draws its content in no transform.
- A transformed layer moved to another scale is resampled rather than drawn again at that
  scale. A layer drawn through a clip steps its samples from the clip's left edge, so pixels of
  the same layer behind clips that start elsewhere can differ by a level.
- Text in a color outside sRGB, as `oklch()` and `lab()` can give, draws its antialiased edges a
  level or two off Chrome's.
- A translucent radial gradient of no width or no height inside rounded corners, over anything
  but white, draws a few of its corner pixels a level off. A gradient background with elliptical
  corners leaves out the pixel or two Chrome antialiases just past its box.
- A line that mixes directions paints its runs in logical order, where Chrome paints them left
  to right, so where the shadow of one run reaches the text of another, pixels can differ by a
  level or two.
- A text shadow whose blur is under 2/3 px on the canvas, which Skia does not blur, is drawn as
  its glyphs' gray coverage, where Chrome draws their LCD coverage without the text's gamma.
- A pill with a 1px border, a box shadow or a rounded clip around it draws a pixel or two at its
  corners a level or two off.
- A rounded box whose border does not hide the edge of its background, which Blink paints in a
  layer clipped to its corners, draws a few corner pixels a level darker than Chrome when it is
  painted with the page rather than composited. In a box fixed in the viewport, a rounded opaque
  border draws a few corner pixels a level or two off, and a translucent one of several colors
  a few up to 7 levels off.
- Text in a box or table part sticky in a scroller, where its background leaves gaps, is LCD
  antialiased, where Chrome composites it and draws it grayscale. A box fixed in the viewport of
  a frame shown live is drawn apart, its text grayscale, where Chrome paints it with the frame,
  LCD antialiased, while the frame's document fits the frame.
- Where draws overlap at the antialiased edge of a rounded overflow clip, what the clip holds is
  clipped once, as a whole, where Chrome clips each draw on its own and blends what is under them
  in again: those pixels are up to 64 levels off.
- CSS nesting writes a nested rule's parent selector out in its own (`:is(parent)`), where Chrome
  refers to the parent's, so rules nested n deep take memory growing as n²: a sheet nested about
  2000 deep runs out of page memory, one Chrome parses 5000 deep.
- `mix-blend-mode` and `isolation` are drawn as Chrome draws them, on boxes, inline boxes and SVG
  elements, except next to a mask, a `clip-path` or a backdrop filter around the same box. A
  gradient in a blended layer under a transform is a level or two off, and a translucent canvas
  color under a root blend is drawn outside the root's layer. `background-blend-mode` is drawn as
  Chrome draws it, except that a scaled image blended in a mode is a few levels off, sampled as
  Skia's legacy blitter samples it rather than in its raster pipeline, and the layers of
  `background-attachment: local` are not blended.
- The CSS `zoom` property is applied as Chrome applies it: lengths, fonts, shadows and natural
  sizes are zoomed, and the DOM reads them back unzoomed. Native controls are sized and painted at
  their zoom too, except that a text field's edge at a fractional zoom has a corner pixel or two
  off, an antialiased range thumb or progress edge at a zoom is a level off, and a checkbox, radio
  or meter bar at a fractional zoom and position can sit a pixel off. That last case is general:
  a control at a fractional position snaps its parts where it is laid out, not where it lands.
- `getComputedStyle` gives a pseudo-element's style as Chrome does, but `::highlight(name)`,
  pseudo-classes after `::part()` and the newer pseudo-elements (`::checkmark`, `::picker-icon`,
  `::scroll-marker-group`, `::column`, `::view-transition-*`) take no author rules. Highlight
  inheritance carries only color, background color, text shadow and decoration lines.
- A search field is sized as a content box, where Chrome's style sheet makes it a border box. A
  search field's cancel button keeps Chrome's size and image whatever the author's style for
  it says, but for `display: none` and `appearance: none`. A list box's options take their own
  color and background but not their font or padding, and its `<hr>`s take no author style; it
  does not scroll as the mouse drags past its edge; its type-ahead, which ignores case and accents,
  knows of the letters ICU's root collation weighs alike without a canonical decomposition only
  Latin ones, ligatures, full-width forms and Roman numerals.
  A 1px border with 2px rounded corners, as a list box has, draws its corner pixels a level off,
  and a form control at a fractional x can end a pixel short of where Chrome ends it.
- avrid marks no misspelled words, which Chrome underlines in a field the user edits. The focus
  ring of a textarea or editable whose line ends in preserved spaces past its edge stays at the
  edge, where Chrome's widens to take in the spaces.
- Canvas text and the width of a drop-down select are shaped word by word, as Blink's
  PlainTextNode shapes them when the font sets no kerning or ligatures of its own; with
  `text-rendering: optimizeLegibility` or `font-kerning: normal` Chrome shapes them whole when
  the font's GSUB or GPOS lookups name the space glyph, which avrid does not check.
- `word-break: auto-phrase` breaks Japanese as `normal` does, where Chrome breaks it between
  phrases. Arabic that `overflow-wrap` breaks inside a word breaks a letter or two before
  Chrome's, which measures the line's end in the forms the letters join in, and `text-wrap:
  balance` over `word-break: break-all` text can choose a break a glyph off Chrome's where
  kerning across it tips the balance. `text-wrap: balance` is off for a whole formatting context
  once a float is in it.
- A box in `vertical-lr` stacks its blocks and lines from its right side, as `vertical-rl` does,
  where Chrome stacks them from its left; only the root's own box is placed at the left.
- Scripts read a box in a vertical writing mode the size of its box turned: its `offsetWidth`,
  `offsetHeight`, `scrollWidth` and `scrollHeight` give its height as its width. One whose
  overflow is auto and whose content overflows it down draws its scroll bar over its content,
  where Chrome widens the box for it.
- A ruby is laid out as one box that lines do not break inside, where Chrome breaks lines in its
  bases, and the rects of a ruby, of its `rt` and of an annotation's text are those of the
  glyphs, where Chrome's span the base's line and the annotation's column.
- Animated GIF, APNG and WebP images in a frame that loads a URL or `srcdoc` stay on their first
  frame, since such a frame's document is loaded again for each paint.
- Processing instructions are parsed as bogus comments, as the html5lib suite has them
  ([html-parity.md](html-parity.md)).

### Desktop apps

Linux shows no menu bar; the menus' shortcuts work there. The tray icon has not been checked by
eye in a real panel: on Linux its D-Bus protocol is tested against a stand-in panel, and on
Windows and macOS it has not been shown in a signed-in desktop session. Sizes and positions are
not scaled for high-DPI screens. A frameless window has no shadow on Windows, nor a menu bar
there; its move from `StartMove` is tested on X11 and Wayland, but not on macOS, whose tests may
post no pointer events, or Windows, whose test machines have no desktop; CSS `app-region` is not
read, so a page's drag regions are its `mousedown` listeners calling `StartMove`.
Data dragged in from another program reaches the page as Chrome 143 reads it on each platform
(text, a link, HTML and files); dropping a link on a page that does not take it does not
navigate to it, as Chrome does. A page's drag the mouse takes out of the window goes to the
window system with the data Chrome 143 offers on each platform: as XDND's source on X11, a
data source on Wayland, a dragging session on macOS and OLE's drag loop on Windows, and the
page's `dragend` gets the effect of the drop. The drag shows no image; the window does not
draw while OLE's loop runs on Windows; and only the X11 source is tested against a real
window system, the others against a fake compositor, a session with no button held, and
the data object read back.
A file input with `webkitdirectory` takes a folder picked, or given by `SetInputFiles`, as
Chrome 143 lists it; a folder dropped on one is not listed, and a folder picked that holds no
files cancels, where Chrome would clear an input that had files.
The system's clipboard carries an image as PNG only: on macOS one another program put there as
TIFF alone is not read, and on Windows only a 24- or 32-bit `CF_DIB` is read where there is no
`PNG`. A context's `SetClipboard` cannot put files there for its pages to paste.
The File System Access pickers' handles name what was picked for the page that picked it: one
posted to a worker or another page, or kept in IndexedDB, names nothing there, and a write
Chrome would ask the user to allow is allowed to a page the user lately acted on, without a
prompt. A program watching for file choosers fails the pickers, as DevTools' interception does;
it cannot answer them.
The system's notifications are, on Linux, the desktop's notification server's
(`org.freedesktop.Notifications`), with the urgency, sound hint, timeout and body Chrome 143's
`NotificationPlatformBridgeLinux` gives, the icon as `image-data` where Chrome writes a file,
scaled with Lanczos as Chrome scales it, buttons as Chrome's actions, and no settings button;
this is tested against a server of the test's own on a private bus. On Windows they
are toasts, several at once, through WinRT, under the program's AppUserModelID or one made from its
executable's path and registered for the user, with no Start menu shortcut, as
`BuildNotificationTemplate` writes them: the origin as attribution, the icon and image as files kept
a few seconds, buttons as actions, a reminder with a Close button for `requireInteraction`, and one
shown in place of another of its ID without popping up, `renotify` not being carried. A click comes
from the toast's own event while the program runs, nothing starting the program once it has
exited, and a notification closes as its toast leaves the notification center, which is looked at
as the toast is dismissed and every ten minutes, as Chrome does. Where toasts cannot be shown, as
before Windows 10, they are balloons of a notification-area icon, one at a time. The test machines
have no desktop session, where Windows refuses toasts (`WPN_E_PLATFORM_UNAVAILABLE`): there only the
toasts' XML, which Windows' parser takes, their objects and the handlers of their events are
tested; a toast shown and clicked has not been seen. On macOS they are the user notification
center's, which only a program in an app bundle has; their pictures are attachments, buttons the
actions of a category for each set of them, as Chrome's `NotificationCategoryManager` makes, and
`requireInteraction` is the user's alert style. The center's authorization, categories and the
clicks of buttons are tested in a bundle; run in a logged-in user's session it asks the user to
allow the program's notifications, and with no one there to allow them a notification shown and
its click have not been seen.

### Memory and speed

A script-heavy page's memory is well above Chrome's renderer and GPU processes together for the
same page, most of it the JavaScript heap and what lives as long as the page does. Allocation is
being cut where it is measured.

A page that keeps replacing about:blank frames grows its script heap in two ways that are warp's:
the engine collects no realm past the 254 it numbers, so a page that makes that many frames between
two full collections keeps every one made after, each a few MiB; and a realm it collects leaves
part of its scripts' heap behind (about 0.3 MiB a frame). What avrid's own tables kept of a closed
frame's realm (its observers, media query lists, channels, listeners and the events that reached
the page from it) goes as the frame closes.

A YouTube watch page fills in its masthead icons and like, share and save buttons about four times
later than Chrome does (19 s against 5 on a lightly loaded 4-core Xeon). A fifth of the page's time
went to warp compiling every function of a script before it runs, where V8 compiles a function when
it is first called (YouTube's 8.8 MB app script takes 4 to 5 s against V8's 0.4 to 0.6 s); scripts
now compile off the page's goroutine as they arrive, but the page still waits for those it needs
next. Every layout a script forces (`clientWidth`, `offsetWidth`, `getBoundingClientRect` after a
change) styles and lays out the whole document again, where Blink redoes only what changed: about a
sixth of the page's time. Videos decode on the page's goroutine as their frames are shown.

### Tests

`TestSandboxStorage`, `TestDocumentCookie` and `TestStorageEvents` (`js`), `TestCookieStore` and
`TestEventTiming` (`browser`) and `TestGoHeapIndependentOfImages` (`page`) occasionally fail on a heavily loaded
machine, as when several packages' tests run at once, and pass when run again.
