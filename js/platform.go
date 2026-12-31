package js

import (
	"cmp"
	crand "crypto/rand"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/warp/hostos"
	wjs "github.com/samyfodil/warp/js"
)

//go:embed web.js
var webJS string

//go:embed web/*.js
var modulesFS embed.FS

// platformSources are the scripts the platform's functions come from.
var platformSources = sync.OnceValue(func() []string {
	out := []string{prelude, webJS}
	files, _ := fs.Glob(modulesFS, "web/*.js")
	for _, f := range files {
		b, _ := modulesFS.ReadFile(f)
		out = append(out, string(b))
	}
	return out
})

// platformCache keeps the prelude and web.js compiled, in warp's compile
// cache in the user's cache directory, so that a process after the first
// of a build loads them rather than compiling them. Pages' scripts are
// not kept. It is nil where the directory cannot be made.
var platformCache = sync.OnceValue(func() *wjs.CompileCache {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	dir = filepath.Join(dir, "avrid", "js")
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	rt, err := wjs.New(wjs.WithHost(&hostos.Host{FS: cacheFS{hostos.Real().FS, dir, exe}, Env: hostos.NoHost{}, Proc: cacheProc{exe: exe}}))
	if err != nil {
		return nil
	}
	defer rt.Close()
	c, err := rt.OpenCompileCache(dir)
	if err != nil {
		return nil
	}
	return c
})

// runPlatform runs the platform script src, named name, in vm.
func runPlatform(vm *wjs.Runtime, name, src string) (wjs.Value, error) {
	return vm.RunScriptFrom(wjs.Value{}, src, wjs.ScriptOrigin{Name: name, CompileCache: platformCache()})
}

// cacheFS is base as far as the compile cache needs it: the files in dir,
// a look at or the making of the directories above it, and a look at the
// executable, which tells builds apart.
type cacheFS struct {
	base     hostos.Fs
	dir, exe string
}

func (c cacheFS) in(name string) bool {
	rel, err := filepath.Rel(c.dir, name)
	return err == nil && filepath.IsLocal(rel)
}

func (c cacheFS) above(name string) bool {
	rel, err := filepath.Rel(name, c.dir)
	return err == nil && filepath.IsLocal(rel)
}

func denied(op, name string) error { return &fs.PathError{Op: op, Path: name, Err: fs.ErrPermission} }

func (c cacheFS) Open(name string) (hostos.File, error) {
	if !c.in(name) {
		return nil, denied("open", name)
	}
	return c.base.Open(name)
}

func (c cacheFS) OpenFile(name string, flag int, perm fs.FileMode) (hostos.File, error) {
	if !c.in(name) {
		return nil, denied("open", name)
	}
	return c.base.OpenFile(name, flag, perm)
}

func (c cacheFS) Mkdir(name string, perm fs.FileMode) error {
	if !c.in(name) && !c.above(name) {
		return denied("mkdir", name)
	}
	return c.base.Mkdir(name, perm)
}

func (c cacheFS) Remove(name string) error {
	if !c.in(name) {
		return denied("remove", name)
	}
	return c.base.Remove(name)
}

func (c cacheFS) Rename(oldname, newname string) error {
	if !c.in(oldname) || !c.in(newname) {
		return denied("rename", newname)
	}
	return c.base.Rename(oldname, newname)
}

func (c cacheFS) Stat(name string) (fs.FileInfo, error) {
	if !c.in(name) && !c.above(name) && name != c.exe {
		return nil, denied("stat", name)
	}
	return c.base.Stat(name)
}

func (c cacheFS) Chmod(name string, _ fs.FileMode) error { return denied("chmod", name) }

func (c cacheFS) Chtimes(name string, _, _ time.Time) error { return denied("chtimes", name) }

// cacheProc gives the compile cache the executable and entropy, for the
// secret its units are sealed with.
type cacheProc struct {
	entropy
	exe string
}

func (p cacheProc) Args() []string { return []string{p.exe} }

func (p cacheProc) Executable() (string, error) { return p.exe, nil }

// sandbox is the host scripts run on: no files, environment, processes
// or network, only entropy.
func sandbox() *hostos.Host {
	return &hostos.Host{FS: hostos.NoHost{}, Env: hostos.NoHost{}, Proc: entropy{}}
}

type entropy struct{ hostos.NoHost }

func (entropy) ReadEntropy(p []byte) error {
	_, err := crand.Read(p)
	return err
}

// platform are the web platform's interfaces web.js has in a module of
// its own, which a page's global object loads the first time a script
// reads one, by the module that has them.
var platform = []struct {
	module string
	names  []string
}{
	{"url", []string{"URL", "URLSearchParams", "webkitURL"}},
	{"encoding", []string{"TextEncoder", "TextDecoder", "TextEncoderStream", "TextDecoderStream"}},
	{"streams", []string{"ReadableStream", "ReadableStreamDefaultReader", "ReadableStreamBYOBReader",
		"ReadableStreamBYOBRequest", "ReadableByteStreamController", "ReadableStreamDefaultController",
		"TransformStream", "TransformStreamDefaultController", "WritableStream", "WritableStreamDefaultWriter",
		"WritableStreamDefaultController", "ByteLengthQueuingStrategy", "CountQueuingStrategy"}},
	{"blob", []string{"Blob", "File"}},
	{"cssom", []string{"CSSRule", "CSSRuleList", "CSSGroupingRule", "CSSConditionRule", "CSSMediaRule", "CSSSupportsRule",
		"CSSContainerRule", "CSSLayerBlockRule", "CSSScopeRule", "CSSStartingStyleRule", "CSSFunctionRule", "CSSStyleRule",
		"CSSNestedDeclarations", "CSSPageRule", "CSSMarginRule", "CSSFontFaceRule", "CSSPositionTryRule", "CSSFunctionDeclarations",
		"CSSPropertyRule", "CSSCounterStyleRule", "CSSFontPaletteValuesRule", "CSSFontFeatureValuesRule", "CSSViewTransitionRule",
		"CSSLayerStatementRule", "CSSNamespaceRule", "CSSImportRule", "CSSKeyframeRule", "CSSKeyframesRule"}},
	{"fetch", []string{"Headers", "Response", "FormData"}},
	{"subtle", []string{"CryptoKey", "SubtleCrypto"}},
	{"compression", []string{"CompressionStream", "DecompressionStream"}},
	{"events", []string{"BeforeUnloadEvent", "ClipboardEvent", "CloseEvent", "CommandEvent", "CompositionEvent", "FormDataEvent",
		"PageTransitionEvent", "PageRevealEvent", "PageSwapEvent", "StorageEvent", "ToggleEvent", "TouchEvent", "Touch", "TouchList",
		"TextEvent", "SecurityPolicyViolationEvent", "AnimationPlaybackEvent", "TrackEvent", "SnapEvent", "InterestEvent",
		"GamepadEvent", "BlobEvent", "DeviceMotionEvent", "DeviceMotionEventAcceleration", "DeviceMotionEventRotationRate",
		"DeviceOrientationEvent", "MediaKeyMessageEvent", "MediaEncryptedEvent", "MediaStreamTrackEvent", "MediaStreamEvent",
		"CookieChangeEvent"}},
	{"wasm", []string{"WebAssembly"}},
	{"websocket", []string{"WebSocket", "WebSocketStream", "WebSocketError"}},
	{"eventsource", []string{"EventSource"}},
	{"animation", []string{"Animation", "AnimationEffect", "KeyframeEffect", "AnimationTimeline", "DocumentTimeline", "CSSAnimation", "CSSTransition"}},
	{"navigation", []string{"Navigation", "NavigationHistoryEntry", "NavigateEvent", "NavigationDestination", "NavigationTransition",
		"NavigationActivation", "NavigationCurrentEntryChangeEvent"}},
	{"indexeddb", []string{"IDBFactory", "IDBDatabase", "IDBTransaction", "IDBObjectStore", "IDBIndex", "IDBCursor",
		"IDBCursorWithValue", "IDBKeyRange", "IDBRequest", "IDBOpenDBRequest", "IDBVersionChangeEvent", "IDBRecord"}},
	{"cache", []string{"CacheStorage", "Cache"}},
	{"locks", []string{"LockManager", "Lock"}},
	{"urlpattern", []string{"URLPattern"}},
	{"typedom", []string{"CSSStyleValue", "CSSNumericValue", "CSSUnitValue", "CSSMathValue", "CSSMathSum", "CSSMathProduct",
		"CSSMathNegate", "CSSMathInvert", "CSSMathMin", "CSSMathMax", "CSSMathClamp", "CSSNumericArray", "CSSKeywordValue",
		"CSSUnparsedValue", "CSSVariableReferenceValue", "CSSImageValue", "CSSPositionValue", "CSSTransformValue",
		"CSSTransformComponent", "CSSTranslate", "CSSRotate", "CSSScale", "CSSSkew", "CSSSkewX", "CSSSkewY", "CSSPerspective",
		"CSSMatrixComponent", "StylePropertyMapReadOnly", "StylePropertyMap"}},
	{"svgdom", []string{"SVGLength", "SVGAngle", "SVGNumber", "SVGRect", "SVGPoint", "SVGMatrix", "SVGTransform",
		"SVGPreserveAspectRatio", "SVGLengthList", "SVGNumberList", "SVGPointList", "SVGStringList", "SVGTransformList", "SVGUnitTypes",
		"SVGAnimatedAngle", "SVGAnimatedBoolean", "SVGAnimatedEnumeration", "SVGAnimatedInteger", "SVGAnimatedLength",
		"SVGAnimatedLengthList", "SVGAnimatedNumber", "SVGAnimatedNumberList", "SVGAnimatedPreserveAspectRatio", "SVGAnimatedRect",
		"SVGAnimatedString", "SVGAnimatedTransformList"}},
	{"cookiestore", []string{"CookieStore"}},
	{"playback", []string{"MediaError", "VideoPlaybackQuality"}},
	{"tracks", []string{"TextTrack", "TextTrackList", "TextTrackCue", "TextTrackCueList", "VTTCue"}},
	{"mse", []string{"MediaSource", "SourceBuffer", "SourceBufferList"}},
	{"webaudio", []string{"BaseAudioContext", "AudioContext", "OfflineAudioContext", "AudioNode", "AudioScheduledSourceNode",
		"AudioParam", "AudioParamMap", "AudioBuffer", "AudioBufferSourceNode", "AudioDestinationNode", "AudioListener",
		"AnalyserNode", "BiquadFilterNode", "ChannelMergerNode", "ChannelSplitterNode", "ConstantSourceNode", "ConvolverNode",
		"DelayNode", "DynamicsCompressorNode", "GainNode", "IIRFilterNode", "MediaElementAudioSourceNode",
		"MediaStreamAudioDestinationNode", "MediaStreamAudioSourceNode", "OscillatorNode", "PannerNode", "PeriodicWave",
		"ScriptProcessorNode", "StereoPannerNode", "WaveShaperNode", "AudioWorklet", "AudioWorkletNode", "AudioProcessingEvent",
		"OfflineAudioCompletionEvent", "AudioSinkInfo", "Worklet"}},
	{"webrtc", []string{"RTCPeerConnection", "webkitRTCPeerConnection", "RTCSessionDescription", "RTCIceCandidate",
		"RTCDataChannel", "RTCRtpSender", "RTCRtpReceiver", "RTCRtpTransceiver", "RTCDtlsTransport", "RTCIceTransport",
		"RTCSctpTransport", "RTCCertificate", "RTCStatsReport", "RTCError", "RTCErrorEvent", "RTCTrackEvent",
		"RTCDataChannelEvent", "RTCPeerConnectionIceEvent", "RTCPeerConnectionIceErrorEvent", "RTCDTMFSender",
		"RTCDTMFToneChangeEvent", "RTCEncodedAudioFrame", "RTCEncodedVideoFrame", "RTCRtpScriptTransform"}},
	{"payment", []string{"PaymentRequest", "PaymentRequestUpdateEvent", "PaymentMethodChangeEvent", "PaymentAddress",
		"PaymentResponse", "PaymentManager"}},
	{"serviceworker", []string{"ServiceWorker", "ServiceWorkerContainer", "ServiceWorkerRegistration", "NavigationPreloadManager"}},
	{"storage", []string{"StorageManager", "FileSystemHandle", "FileSystemFileHandle", "FileSystemDirectoryHandle",
		"FileSystemWritableFileStream", "FileSystemSyncAccessHandle"}},
	{"media", []string{"MediaSession", "MediaMetadata", "ChapterInformation", "MediaCapabilities", "MediaKeySystemAccess",
		"MediaKeys", "MediaKeySession", "MediaKeyStatusMap", "MediaDevices", "MediaDeviceInfo", "InputDeviceInfo", "MediaStream",
		"MediaStreamTrack", "CanvasCaptureMediaStreamTrack", "MediaStreamTrackAudioStats", "OverconstrainedError"}},
	{"canvas", []string{"CanvasRenderingContext2D", "Path2D", "CanvasGradient", "CanvasPattern", "ImageData", "TextMetrics",
		"DOMMatrix", "DOMMatrixReadOnly", "ImageBitmap", "ImageBitmapRenderingContext", "WebKitCSSMatrix", "OffscreenCanvas",
		"OffscreenCanvasRenderingContext2D"}},
	{"webgl", []string{"WebGLRenderingContext", "WebGL2RenderingContext", "WebGLVertexArrayObject", "WebGLSampler",
		"WebGLQuery", "WebGLSync", "WebGLTransformFeedback", "WebGLBuffer", "WebGLShader", "WebGLProgram", "WebGLTexture",
		"WebGLUniformLocation", "WebGLActiveInfo", "WebGLShaderPrecisionFormat", "WebGLFramebuffer", "WebGLRenderbuffer",
		"WebGLContextEvent", "WebGLObject"}},
	{"webgpu", []string{"GPU", "GPUAdapter", "GPUAdapterInfo", "GPUDevice", "GPUQueue", "GPUBuffer", "GPUTexture", "GPUTextureView",
		"GPUSampler", "GPUShaderModule", "GPUBindGroupLayout", "GPUPipelineLayout", "GPUBindGroup", "GPURenderPipeline",
		"GPUComputePipeline", "GPUCommandEncoder", "GPURenderPassEncoder", "GPUComputePassEncoder", "GPUQuerySet",
		"GPURenderBundleEncoder", "GPURenderBundle", "GPUCommandBuffer", "GPUCanvasContext", "GPUSupportedLimits",
		"GPUSupportedFeatures", "GPUBufferUsage", "GPUTextureUsage", "GPUShaderStage", "GPUMapMode", "GPUColorWrite",
		"GPUCompilationInfo", "GPUCompilationMessage", "GPUError", "GPUValidationError", "GPUOutOfMemoryError",
		"GPUInternalError", "GPUDeviceLostInfo", "GPUUncapturedErrorEvent", "WGSLLanguageFeatures"}},
}

// web gives the page's global object g the web platform beyond the DOM:
// warp's interfaces, and web.js's, which api, what the prelude shares,
// builds on.
func (r *Runtime) web(g, api wjs.Value) error {
	fn, err := runPlatform(r.vm, "avrid:web", webJS)
	if err != nil {
		return fmt.Errorf("js: web: %w", err)
	}
	r.webObj = r.webHost()
	out, err := fn.Call(wjs.Value{}, r.webObj, g, api)
	if err != nil {
		return fmt.Errorf("js: web: %w", err)
	}
	if r.tick, err = out.Get("tick"); err != nil {
		return err
	}
	if r.captureFrames, err = out.Get("captureFrames"); err != nil {
		return err
	}
	if r.videoFrames, err = out.Get("videoFrames"); err != nil {
		return err
	}
	if r.videoCallbacks, err = out.Get("videoCallbacks"); err != nil {
		return err
	}
	clockDate, err := out.Get("clockDate")
	if err != nil {
		return err
	}
	r.clockDates = append(r.clockDates, clockDate.Keep())
	if r.resized, err = out.Get("resized"); err != nil {
		return err
	}
	if r.visibility, err = out.Get("visibility"); err != nil {
		return err
	}
	if r.resourced, err = out.Get("resourced"); err != nil {
		return err
	}
	if r.painted, err = out.Get("painted"); err != nil {
		return err
	}
	if r.eventTimer, err = out.Get("eventTimed"); err != nil {
		return err
	}
	if r.eventsPainted, err = out.Get("eventsPainted"); err != nil {
		return err
	}
	if r.contentful, err = out.Get("contentful"); err != nil {
		return err
	}
	if r.elementPainted, err = out.Get("elementPainted"); err != nil {
		return err
	}
	if r.layoutShifted, err = out.Get("shifted"); err != nil {
		return err
	}
	if r.fontsChanged, err = out.Get("fontsChanged"); err != nil {
		return err
	}
	if r.fontsLaidOut, err = out.Get("fontsLaidOut"); err != nil {
		return err
	}
	if r.resourcesArrived, err = out.Get("resourcesArrived"); err != nil {
		return err
	}
	// The document's FontFaceSet is ready after a layout once it loaded.
	r.fontWatch = true
	for name, v := range map[string]*wjs.Value{"longTask": &r.longTask, "longFrame": &r.longFrame, "scriptTimed": &r.scriptTimed} {
		if *v, err = out.Get(name); err != nil {
			return err
		}
	}
	if r.animations, err = out.Get("animations"); err != nil {
		return err
	}
	watcherEvent, err := out.Get("closeWatcherEvent")
	if err != nil {
		return err
	}
	r.page.SetCloseWatcherEvents(func(id int, typ string, cancelable bool) bool {
		return r.call(watcherEvent, r.val(id), r.val(typ), r.val(cancelable)).ToBoolean()
	})
	for name, v := range map[string]*wjs.Value{"navigate": &r.goTo, "historyAt": &r.historyAt, "go": &r.goHistory, "prune": &r.prune, "indicate": &r.indicate, "post": &r.goPost, "refresh": &r.refresh, "loaded": &r.loadedHook} {
		if *v, err = out.Get(name); err != nil {
			return err
		}
	}
	if r.formdata, err = out.Get("formdata"); err != nil {
		return err
	}
	r.page.OnFormData(r.firedFormData)
	r.page.OnFaceReset(r.resetFace)
	r.page.OnFaceRestore(r.restoreFace)
	if r.deliver, err = out.Get("receive"); err != nil {
		return err
	}
	if r.workerFailed, err = out.Get("workerFailed"); err != nil {
		return err
	}
	for name, v := range map[string]*wjs.Value{"goKind": &r.goHooks.kind, "goEntries": &r.goHooks.entries, "goUnbox": &r.goHooks.unbox,
		"goBytes": &r.goHooks.bytes, "goMap": &r.goHooks.mapOf} {
		if *v, err = out.Get(name); err != nil {
			return err
		}
	}
	for name, v := range map[string]*wjs.Value{"serialize": &r.cloning.serialize, "revive": &r.cloning.revive, "cloneError": &r.cloning.fail,
		"arrive": &r.cloning.arrive, "objectPrototype": &r.cloning.plain} {
		if *v, err = out.Get(name); err != nil {
			return err
		}
	}
	if r.timing, err = out.Get("timing"); err != nil {
		return err
	}
	if r.trustedText, err = out.Get("trustedText"); err != nil {
		return err
	}
	if r.classCall, err = out.Get("classCall"); err != nil {
		return err
	}
	r.hookVM()
	r.renamed, err = out.Get("renamed")
	return err
}

// hookVM has the VM call r's code generation and class call callbacks, as
// it calls those of the last window set up in it; a frame's window that
// closes gives them back to the VM's own.
func (r *Runtime) hookVM() {
	r.vm.SetModifyCodeGenerationFromStringsCallback(r.codeGeneration)
	r.vm.SetClassCallCallback(r.classCalled)
	r.vmRuntime().hooked = r
}

// classCalled is the class call callback of the page's VM: the platform's
// interfaces, called without new, throw what Chrome's throw.
func (r *Runtime) classCalled(class wjs.Value) (err error) {
	defer r.caught("class call callback", &err)
	msg, err := r.classCall.Call(wjs.Value{}, class)
	if err != nil || !msg.IsString() {
		return err
	}
	return r.vm.ThrowTypeError("%s", msg.String())
}

// webHost is what web.js calls on the Go side.
func (r *Runtime) webHost() wjs.Value {
	h, err := r.vm.NewObject()
	if err != nil {
		panic(err)
	}
	set := func(name string, fn func(c wjs.FunctionCall) (wjs.Value, error)) {
		f, err := r.vm.NewLentFunction(name, r.lend(name, fn))
		if err == nil {
			err = h.Set(name, f)
		}
		if err != nil {
			panic(err)
		}
	}
	r.clockHost(set)
	r.notifyHost(set)
	r.persistHost(set)
	set("agent", func(c wjs.FunctionCall) (wjs.Value, error) {
		ua, langs := r.opt.UserAgent, r.opt.Languages
		if ua == "" {
			ua = UserAgent
		}
		if len(langs) == 0 {
			langs = Languages()
		}
		return r.vm.ToValue(append([]string{ua, Platform()}, langs...))
	})
	set("secure", func(c wjs.FunctionCall) (wjs.Value, error) { return r.vm.ToValue(r.secure()) })
	set("print", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.print()
		return wjs.Value{}, nil
	})
	set("codeLike", r.codeLike)
	set("device", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.vm.ToValue([]float64{float64(runtime.NumCPU()), DeviceMemory()})
	})
	set("screen", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := r.page.Screen()
		return r.vm.ToValue([]int{s.Size.X, s.Size.Y, s.Avail.Min.X, s.Avail.Min.Y, s.Avail.Dx(), s.Avail.Dy(),
			s.Window.Min.X, s.Window.Min.Y, s.Window.Dx(), s.Window.Dy()})
	})
	set("granted", func(c wjs.FunctionCall) (wjs.Value, error) { return r.vm.ToValue(r.opt.Permissions) })
	set("activation", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.vm.ToValue([]bool{r.page.UserActivated(), r.page.UserActive()})
	})
	set("showPicker", func(c wjs.FunctionCall) (wjs.Value, error) {
		ref, err := c.Argument(0).ToNumber()
		if err != nil {
			return wjs.Value{}, err
		}
		r.anyNode(uint32(ref)).ShowPicker()
		return wjs.Value{}, nil
	})
	// memory is the heap as performance.memory gives it, its sizes in
	// Chrome's buckets, read again at most every 20 minutes.
	set("memory", func(c wjs.FunctionCall) (wjs.Value, error) {
		if now := time.Now(); r.memAt.IsZero() || now.Sub(r.memAt) >= 20*time.Minute {
			st := r.vm.HeapStatistics()
			r.memAt = now
			r.mem = [3]int{st.HeapSizeLimit, quantizeMemory(st.TotalHeapSize + st.ExternalMemory), quantizeMemory(st.UsedHeapSize + st.ExternalMemory)}
		}
		return r.vm.ToValue(r.mem[:])
	})
	set("network", func(c wjs.FunctionCall) (wjs.Value, error) {
		host := ""
		if u, err := url.Parse(r.page.URL()); err == nil {
			host = u.Hostname()
		}
		ect, rtt, downlink := NetworkQuality(host)
		return r.vm.ToValue([]string{ect, strconv.Itoa(rtt), strconv.FormatFloat(downlink, 'f', -1, 64)})
	})
	set("uaData", func(c wjs.FunctionCall) (wjs.Value, error) {
		_, version := PlatformVersion()
		out := []string{UAPlatform(), version, Arch(), Bitness(), ChromeFullVersion}
		for _, b := range append(Brands(false), Brands(true)...) {
			out = append(out, b.Brand, b.Version)
		}
		return r.vm.ToValue(out)
	})
	set("random", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, err := c.Argument(0).ToNumber()
		if err != nil {
			return wjs.Value{}, err
		}
		b := make([]byte, int(n))
		if _, err := crand.Read(b); err != nil {
			return wjs.Value{}, err
		}
		return r.vm.NewArrayBuffer(b)
	})
	set("platformSource", func(c wjs.FunctionCall) (wjs.Value, error) {
		src := c.Argument(0).String()
		for _, s := range platformSources() {
			if strings.Contains(s, src) {
				return r.val(true), nil
			}
		}
		return r.val(false), nil
	})
	// clone is argument 0 cloned, with the ArrayBuffers of argument 1
	// transferred.
	set("clone", func(c wjs.FunctionCall) (wjs.Value, error) {
		data, buffers, err := r.serialize(c.Argument(0), c.Argument(1))
		if err != nil {
			return wjs.Value{}, err
		}
		return r.deserialize(data, buffers, wjs.Value{})
	})
	// bufferState is whether argument 0 is an ArrayBuffer, not shared, that
	// can be transferred: 0 if not one, 1 if it can, 2 if detached and 3
	// if it cannot be detached.
	set("bufferState", func(c wjs.FunctionCall) (wjs.Value, error) {
		v := c.Argument(0)
		switch {
		case r.vm.InternalClass(v) != "ArrayBuffer" || r.vm.IsSharedArrayBuffer(v):
			return r.val(0), nil
		case r.vm.WasDetached(v):
			return r.val(2), nil
		case !r.vm.IsDetachable(v):
			return r.val(3), nil
		}
		return r.val(1), nil
	})
	var pairs []wjs.Value
	for _, m := range platform {
		for _, name := range m.names {
			pairs = append(pairs, r.val([]string{name, m.module}))
		}
	}
	a, err := r.vm.NewArray(pairs...)
	if err == nil {
		err = h.Set("platform", a)
	}
	if err != nil {
		panic(err)
	}
	set("module", func(c wjs.FunctionCall) (wjs.Value, error) {
		name := c.Argument(0).String()
		src, err := modulesFS.ReadFile("web/" + name + ".js")
		if err != nil {
			return wjs.Value{}, err
		}
		return r.vm.RunScript("avrid:"+name, string(src))
	})
	r.platformHost(set)
	r.clipboardHost(set)
	r.messageHost(set)
	r.swHost(set)
	r.mediaHost(set)
	r.tracksHost(set)
	r.mseHost(set)
	r.webAudioHost(set)
	r.webRTCHost(set)
	r.paymentHost(set)
	r.frameHost(set)
	r.popupHost(set)
	r.canvasHost(set)
	r.pdfHost(set)
	r.offscreenHost(set)
	r.blobHost(set)
	r.webglHost(set)
	r.webgpuHost(set)
	r.idbHost(set)
	r.cacheHost(set)
	r.lockHost(set)
	r.opfsHost(set)
	r.pickHost(set)
	p := r.page
	set("url", func(wjs.FunctionCall) (wjs.Value, error) {
		if u := p.DocumentURL(); u != "" {
			return r.val(u), nil
		}
		return r.val("about:blank"), nil
	})
	set("cookie", func(wjs.FunctionCall) (wjs.Value, error) {
		u, a, ok := r.cookieAccess()
		if !ok {
			return r.val(""), nil
		}
		return r.val(cookies.Line(r.opt.Cookies.Cookies(u, a))), nil
	})
	set("setCookie", func(c wjs.FunctionCall) (wjs.Value, error) {
		if u, a, ok := r.cookieAccess(); ok {
			r.opt.Cookies.SetLine(u, c.Argument(0).String(), a, time.Time{})
		}
		return wjs.Value{}, nil
	})
	set("setURL", func(c wjs.FunctionCall) (wjs.Value, error) {
		u := c.Argument(0).String()
		p.SetURL(u)
		push := c.Argument(1).ToBoolean()
		if r.opt.URLChanged != nil {
			r.opt.URLChanged(u, push)
		}
		i, _ := c.Argument(2).ToNumber()
		r.committed(push, int(i))
		return wjs.Value{}, nil
	})
	set("sessionLength", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.sessionLength()), nil })
	set("sessionGo", func(c wjs.FunctionCall) (wjs.Value, error) {
		d, _ := c.Argument(0).ToNumber()
		return r.val(r.sessionGo(int(d), r)), nil
	})
	set("history", r.historyJSON)
	set("historyState", r.historyState)
	// undelayed is called as an image or style sheet that delayed the load
	// event is done.
	set("undelayed", func(wjs.FunctionCall) (wjs.Value, error) {
		r.loadDue = r.loaded && !r.fired
		return wjs.Value{}, nil
	})
	set("traverse", func(c wjs.FunctionCall) (wjs.Value, error) {
		if d, _ := c.Argument(0).ToNumber(); r.opt.Traverse != nil && d != 0 {
			r.opt.Traverse(int(d))
		}
		return wjs.Value{}, nil
	})
	set("referrerPolicy", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.page.ReferrerPolicy()), nil })
	set("navigate", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.opt.Navigate != nil {
			how := Push
			if v := c.Argument(1); !v.IsUndefined() {
				how = Handling(v.String())
			}
			r.opt.Navigate(c.Argument(0).String(), how, cmp.Or(r.navPolicy, r.page.ReferrerPolicy()))
		}
		return wjs.Value{}, nil
	})
	// posted fires a message a window of another realm of the VM posted
	// in a task, after what the window posted before, as the inbox has
	// what windows of other VMs posted.
	set("posted", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.posted = append(r.posted, c.Argument(0).Keep())
		r.queueTask(r.firePosted)
		return wjs.Value{}, nil
	})
	set("post", func(c wjs.FunctionCall) (wjs.Value, error) {
		id, _ := c.Argument(0).ToNumber()
		u := ""
		if v := c.Argument(1); !v.IsNull() && !v.IsUndefined() {
			u = v.String()
		}
		r.sendPost(int(id), u)
		return wjs.Value{}, nil
	})
	set("capturing", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.capturing = c.Argument(0).ToBoolean()
		return wjs.Value{}, nil
	})
	set("wantFrame", func(wjs.FunctionCall) (wjs.Value, error) {
		r.wantRAF = true
		return wjs.Value{}, nil
	})
	// wantAnimationFrame asks for the next frame to update the animations
	// of scripts, and timelineTime is the time of the task or frame
	// running, in milliseconds, as the document's timeline has it.
	set("wantAnimationFrame", func(wjs.FunctionCall) (wjs.Value, error) {
		r.wantAnim = true
		return wjs.Value{}, nil
	})
	set("timelineTime", func(wjs.FunctionCall) (wjs.Value, error) {
		return r.val(float64(r.timeline()) / float64(time.Millisecond)), nil
	})
	set("media", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(p.MatchMedia(c.Argument(0).String())), nil
	})
	set("viewport", func(wjs.FunctionCall) (wjs.Value, error) {
		w, h := p.Viewport()
		return r.val(fmt.Sprint(w, "x", h)), nil
	})
	r.storageHost(set)
	r.cookieHost(set)
	r.socketHost(set)
	r.streamHost(set)
	r.fullscreenHost(set)
	r.timingHost(set)
	set("fetch", r.fetchHost)
	set("fetchAsync", r.fetchAsync)
	set("base", func(wjs.FunctionCall) (wjs.Value, error) {
		if u := p.BaseURL(); u != "" {
			return r.val(u), nil
		}
		return r.val("about:blank"), nil
	})
	// origin is a window's origin when its URL does not give it, as an
	// about:blank frame's or a sandboxed one's does not, else "".
	set("origin", func(wjs.FunctionCall) (wjs.Value, error) {
		if r.sandboxed("allow-same-origin") {
			return r.val("null"), nil
		}
		if p.DocumentURL() != p.URL() {
			return r.val(r.origin()), nil
		}
		return r.val(""), nil
	})
	// sandboxed is why the window's document is of an opaque origin, which
	// keeps it from storage and cookies, "" if it is not: see
	// Runtime.opaque.
	set("sandboxed", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.opaque()), nil })
	// frameElement is the iframe whose window this is, of the page's
	// origin, 0 for none: for a window in its parent's VM, the parent's
	// object for it.
	set("frameElement", func(wjs.FunctionCall) (wjs.Value, error) {
		if p := r.parent; p != nil && r.guestOf != nil && p.vmRuntime() == r.vmRuntime() {
			if fd := p.frameByWin(r.win); fd != nil {
				return p.Value(fd.el)
			}
		}
		return r.val(0), nil
	})
	// incumbent is a function named 0, of length 1, that calls function 2
	// with the global object of the context whose code called it before
	// its own arguments, as a Blink binding knows the window that called
	// it, which web.js's own function, running in its own window's
	// realm, would not. Its functions are those of a template, each
	// carrying function 2 on itself, so that none pins what the realm of
	// the window it is for holds.
	set("incumbent", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.incumbents == nil {
			l := r.held(nil, func(c wjs.FunctionCall) (wjs.Value, error) {
				g, err := r.vm.IncumbentGlobal()
				if err != nil {
					return wjs.Value{}, err
				}
				return c.Data.Call(c.This, append([]wjs.Value{g}, c.Arguments...)...)
			}, nil)
			tmpl, err := r.vm.NewFunctionTemplate("", 0, l.body("incumbent"))
			if err != nil {
				return wjs.Value{}, err
			}
			r.incumbents = tmpl
		}
		f, err := r.incumbents.New(c.Argument(2))
		if err == nil {
			err = f.DefineDataProperty("length", c.Argument(1), false, false, true)
		}
		if err == nil {
			err = f.DefineDataProperty("name", c.Argument(0), false, false, true)
		}
		return f, err
	})
	return h
}

// cloneHooks are web.js's functions for cloning: serialize gives what a
// platform object is written as, or undefined for an object that is not
// one, revive makes one from it, with the ports a message brought, fail
// is the DataCloneError of a message, arrive makes the ports for the
// ends of channels a message brought, and plain is Object.prototype,
// whose objects are not platform objects.
type cloneHooks struct {
	serialize, revive, fail, arrive, plain wjs.Value
}

// cloner writes the objects of the platform that are serializable as
// what web.js gives for them, and refuses the others.
type cloner struct {
	wjs.SerializerDelegateDefaults
	r *Runtime
	// o is the object IsHostObject last took for a platform object, and
	// data what it is written as.
	o, data wjs.Value
}

func (*cloner) HasCustomHostObject() bool { return true }

func (c *cloner) ThrowDataCloneError(_ *wjs.ValueSerializer, message string) (err error) {
	defer c.r.caught("serializer delegate", &err)
	e, err := c.r.cloning.fail.Call(wjs.Value{}, c.r.val(message))
	if err != nil {
		return err
	}
	return c.r.vm.Throw(e)
}

func (c *cloner) IsHostObject(_ *wjs.ValueSerializer, o wjs.Value) (host bool, err error) {
	defer c.r.caught("serializer delegate", &err)
	p, err := o.Prototype()
	if err != nil {
		return false, err
	}
	if p.IsNull() || p.SameAs(c.r.cloning.plain) {
		return false, nil
	}
	data, err := c.r.cloning.serialize.Call(wjs.Value{}, o)
	if err != nil || data.IsUndefined() {
		return false, err
	}
	c.o, c.data = o, data
	return true, nil
}

func (c *cloner) WriteHostObject(s *wjs.ValueSerializer, o wjs.Value) (err error) {
	defer c.r.caught("serializer delegate", &err)
	if !o.SameAs(c.o) {
		host, err := c.IsHostObject(s, o)
		if err != nil {
			return err
		}
		if !host {
			return c.SerializerDelegateDefaults.WriteHostObject(s, o)
		}
	}
	data := c.data
	c.o, c.data = wjs.Value{}, wjs.Value{}
	return s.WriteValue(data)
}

// reviver reads the platform objects a cloner wrote, with the ports a
// message brought.
type reviver struct {
	wjs.DeserializerDelegateDefaults
	r     *Runtime
	ports wjs.Value
}

func (v *reviver) ReadHostObject(d *wjs.ValueDeserializer) (o wjs.Value, err error) {
	defer v.r.caught("deserializer delegate", &err)
	data, err := d.ReadValue()
	if err != nil {
		return wjs.Value{}, err
	}
	return v.r.cloning.revive.Call(wjs.Value{}, data, v.ports)
}

// serialize writes v, with the ArrayBuffers of the array buffers
// transferred: detached once v is written, and given back as the new
// ArrayBuffers that took their bytes.
func (r *Runtime) serialize(v, buffers wjs.Value) ([]byte, []wjs.Value, error) {
	var abs []wjs.Value
	if !buffers.IsUndefined() {
		l, err := buffers.Get("length")
		if err != nil {
			return nil, nil, err
		}
		n, err := l.ToInteger()
		if err != nil {
			return nil, nil, err
		}
		for i := range int(n) {
			ab, err := buffers.Get(strconv.Itoa(i))
			if err != nil {
				return nil, nil, err
			}
			abs = append(abs, ab)
		}
	}
	s := r.vm.NewValueSerializer(&cloner{r: r})
	s.WriteHeader()
	for i, ab := range abs {
		s.TransferArrayBuffer(uint32(i), ab)
	}
	if err := s.WriteValue(v); err != nil {
		return nil, nil, err
	}
	for i, ab := range abs {
		moved, err := r.vm.TransferArrayBuffer(ab)
		if err != nil {
			return nil, nil, err
		}
		abs[i] = moved
	}
	return s.Release(), abs, nil
}

// deserialize reads what serialize wrote, with the ArrayBuffers it
// transferred and the ports the message brought.
func (r *Runtime) deserialize(data []byte, buffers []wjs.Value, ports wjs.Value) (wjs.Value, error) {
	d := r.vm.NewValueDeserializer(data, &reviver{r: r, ports: ports})
	for i, ab := range buffers {
		d.TransferArrayBuffer(uint32(i), ab)
	}
	if err := d.ReadHeader(); err != nil {
		return wjs.Value{}, err
	}
	return d.ReadValue()
}

// trustworthy reports whether u is potentially trustworthy, or of one of
// Options.SecureOrigins.
func (r *Runtime) trustworthy(u *url.URL) bool {
	return Trustworthy(u) || slices.Contains(r.opt.SecureOrigins, u.Scheme+"://"+u.Host)
}

// secure reports whether the runtime's global is a secure context, as
// HTML has it: its URL potentially trustworthy, and those of the
// documents its frame is in. A document at about: or blob: has its
// creator's origin, a data: one an opaque origin.
func (r *Runtime) secure() bool {
	for w := r; w != nil; {
		u, err := url.Parse(w.page.URL())
		if err != nil {
			return false
		}
		switch u.Scheme {
		case "about", "":
		case "blob":
			if inner, err := url.Parse(u.Opaque); err != nil || !r.trustworthy(inner) {
				return false
			}
		default:
			if !r.trustworthy(u) {
				return false
			}
		}
		if w.grp == nil || w.grp.parents[w.win] == 0 {
			break
		}
		parent := w.grp.parents[w.win]
		w = w.grp.wins[parent]
	}
	return true
}
