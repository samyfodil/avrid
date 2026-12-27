package host

import (
	"errors"
	"fmt"
	"math/bits"
	"sync"
	"time"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// CoreAudio's and the audio units' selectors, scopes and flags.
const (
	caSystemObject = 1

	caScopeGlobal = 'g'<<24 | 'l'<<16 | 'o'<<8 | 'b'
	caScopeOutput = 'o'<<24 | 'u'<<16 | 't'<<8 | 'p'

	caDefaultOutputDevice = 'd'<<24 | 'O'<<16 | 'u'<<8 | 't'
	caNominalSampleRate   = 'n'<<24 | 's'<<16 | 'r'<<8 | 't'
	caBufferFrameSize     = 'f'<<24 | 's'<<16 | 'i'<<8 | 'z'
	caBufferFrameRange    = 'f'<<24 | 's'<<16 | 'z'<<8 | '#'
	caStreamConfiguration = 's'<<24 | 'l'<<16 | 'a'<<8 | 'y'
	caLatency             = 'l'<<24 | 't'<<16 | 'n'<<8 | 'c'
	caStreams             = 's'<<24 | 't'<<16 | 'm'<<8 | '#'
	caDeviceIsAlive       = 'l'<<24 | 'i'<<16 | 'v'<<8 | 'n'

	auTypeOutput     = 'a'<<24 | 'u'<<16 | 'o'<<8 | 'u'
	auSubTypeHAL     = 'a'<<24 | 'h'<<16 | 'a'<<8 | 'l'
	auManufacturerAp = 'a'<<24 | 'p'<<16 | 'p'<<8 | 'l'

	auScopeGlobal = 0
	auScopeInput  = 1
	auScopeOutput = 2

	auStreamFormat      = 8
	auLatency           = 12
	auChannelLayout     = 19
	auRenderCallback    = 23
	auCurrentDevice     = 2000
	auEnableIO          = 2003
	auErrUninitialized  = -10867
	auFormatLinearPCM   = 'l'<<24 | 'p'<<16 | 'c'<<8 | 'm'
	auFormatFloatPacked = 1 | 8

	caLayoutForTag    = 'c'<<24 | 'm'<<16 | 'p'<<8 | 'l'
	caLayoutForBitmap = 'c'<<24 | 'm'<<16 | 'p'<<8 | 'b'
	caLayoutUseDescs  = 0
	caLayoutUseBitmap = 1 << 16
	caLabelUnknown    = 0xFFFFFFFF

	caSampleTimeValid = 1
	caHostTimeValid   = 2
)

// Chrome's limits for macOS (media/base/limits.h, channel_layout.h).
const (
	crMinAudioBufferSize    = 128
	crMaxAudioBufferSize    = 4096
	crMaxConcurrentChannels = 8
	crFallbackSampleRate    = 44100
	crMinSampleRate         = 3000
	crMaxSampleRate         = 768000
	crMaxChannels           = 32
)

type caAddress struct{ selector, scope, element uint32 }

type auComponentDesc struct{ typ, subType, manufacturer, flags, flagsMask uint32 }

type caStreamFormat struct {
	sampleRate                                   float64
	formatID, formatFlags                        uint32
	bytesPerPacket, framesPerPacket              uint32
	bytesPerFrame, channelsPerFrame, bitsPerChan uint32
	reserved                                     uint32
}

type auCallback struct{ proc, refCon uintptr }

type caTimeStamp struct {
	sampleTime    float64
	hostTime      uint64
	rateScalar    float64
	wordClockTime uint64
	smpte         [24]byte
	flags         uint32
	reserved      uint32
}

type caBuffer struct {
	channels, size uint32
	data           unsafe.Pointer
}

type caBufferList struct {
	count   uint32
	buffers [1]caBuffer
}

// ca is CoreAudio and the AudioToolbox functions avrid plays audio with.
var ca struct {
	once sync.Once
	err  error

	getData     func(obj uint32, addr *caAddress, qsize uint32, q unsafe.Pointer, size *uint32, data unsafe.Pointer) int32
	getDataSize func(obj uint32, addr *caAddress, qsize uint32, q unsafe.Pointer, size *uint32) int32
	addListener func(obj uint32, addr *caAddress, proc, data uintptr) int32
	delListener func(obj uint32, addr *caAddress, proc, data uintptr) int32

	findNext     func(comp uintptr, desc *auComponentDesc) uintptr
	instanceNew  func(comp uintptr, out *uintptr) int32
	dispose      func(unit uintptr) int32
	setProperty  func(unit uintptr, id, scope, elem uint32, data unsafe.Pointer, size uint32) int32
	getProperty  func(unit uintptr, id, scope, elem uint32, data unsafe.Pointer, size *uint32) int32
	propertyInfo func(unit uintptr, id, scope, elem uint32, size *uint32, writable *uint8) int32
	initialize   func(unit uintptr) int32
	uninitialize func(unit uintptr) int32
	start        func(unit uintptr) int32
	stop         func(unit uintptr) int32
	formatInfo   func(id, ssize uint32, spec unsafe.Pointer, size *uint32) int32
	formatGet    func(id, ssize uint32, spec unsafe.Pointer, size *uint32, data unsafe.Pointer) int32

	machTime     func() uint64
	numer, denom uint64
	renderProc   uintptr
	listenerProc uintptr
	streams      sync.Map // refCon → *caStream
	mu           sync.Mutex
	nextRef      uintptr
	open         map[*caStream]struct{}
}

func loadCA() error {
	ca.once.Do(func() {
		const fw = "/System/Library/Frameworks/"
		core, err1 := cfunc.Open(fw + "CoreAudio.framework/CoreAudio")
		tb, err2 := cfunc.Open(fw + "AudioToolbox.framework/AudioToolbox")
		sys, err3 := cfunc.Open("/usr/lib/libSystem.B.dylib")
		if ca.err = errors.Join(err1, err2, err3); ca.err != nil {
			return
		}
		var timebase struct{ numer, denom uint32 }
		ca.err = bindC(func() {
			ca.getData = cfunc.Fn6[int32, uint32, *caAddress, uint32, unsafe.Pointer, *uint32, unsafe.Pointer](core, "AudioObjectGetPropertyData")
			ca.getDataSize = cfunc.Fn5[int32, uint32, *caAddress, uint32, unsafe.Pointer, *uint32](core, "AudioObjectGetPropertyDataSize")
			ca.addListener = cfunc.Fn4[int32, uint32, *caAddress, uintptr, uintptr](core, "AudioObjectAddPropertyListener")
			ca.delListener = cfunc.Fn4[int32, uint32, *caAddress, uintptr, uintptr](core, "AudioObjectRemovePropertyListener")

			ca.findNext = cfunc.Fn2[uintptr, uintptr, *auComponentDesc](tb, "AudioComponentFindNext")
			ca.instanceNew = cfunc.Fn2[int32, uintptr, *uintptr](tb, "AudioComponentInstanceNew")
			ca.dispose = cfunc.Fn1[int32, uintptr](tb, "AudioComponentInstanceDispose")
			ca.setProperty = cfunc.Fn6[int32, uintptr, uint32, uint32, uint32, unsafe.Pointer, uint32](tb, "AudioUnitSetProperty")
			ca.getProperty = cfunc.Fn6[int32, uintptr, uint32, uint32, uint32, unsafe.Pointer, *uint32](tb, "AudioUnitGetProperty")
			ca.propertyInfo = cfunc.Fn6[int32, uintptr, uint32, uint32, uint32, *uint32, *uint8](tb, "AudioUnitGetPropertyInfo")
			ca.initialize = cfunc.Fn1[int32, uintptr](tb, "AudioUnitInitialize")
			ca.uninitialize = cfunc.Fn1[int32, uintptr](tb, "AudioUnitUninitialize")
			ca.start = cfunc.Fn1[int32, uintptr](tb, "AudioOutputUnitStart")
			ca.stop = cfunc.Fn1[int32, uintptr](tb, "AudioOutputUnitStop")
			ca.formatInfo = cfunc.Fn4[int32, uint32, uint32, unsafe.Pointer, *uint32](tb, "AudioFormatGetPropertyInfo")
			ca.formatGet = cfunc.Fn5[int32, uint32, uint32, unsafe.Pointer, *uint32, unsafe.Pointer](tb, "AudioFormatGetProperty")

			ca.machTime = cfunc.Fn0[uint64](sys, "mach_absolute_time")
			cfunc.Fn1[int32, *struct{ numer, denom uint32 }](sys, "mach_timebase_info")(&timebase)

			ca.renderProc = uintptr(cfunc.Callback6(caRender))
			ca.listenerProc = uintptr(cfunc.Callback4(caListen))
		})
		if ca.err == nil && (timebase.numer == 0 || timebase.denom == 0) {
			ca.err = errors.New("audio: no mach timebase")
		}
		ca.numer, ca.denom = uint64(timebase.numer), uint64(timebase.denom)
		ca.open = map[*caStream]struct{}{}
	})
	return ca.err
}

func caError(call string, st int32) error {
	return fmt.Errorf("audio: %s: OSStatus %d", call, st)
}

// caMicros is mach host time in microseconds, as base::TimeTicks has it
// (MachTimeToMicroseconds).
func caMicros(t uint64) int64 {
	hi, lo := bits.Mul64(t, ca.numer)
	q, _ := bits.Div64(hi%(ca.denom*1000), lo, ca.denom*1000)
	return int64(q)
}

// framesToTime is AudioTimestampHelper::FramesToTime, in microseconds.
func framesToTime(frames int64, rate int) int64 { return frames * 1e6 / int64(rate) }

func caGetU32(obj uint32, selector, scope uint32) (uint32, int32) {
	var v uint32
	size := uint32(4)
	addr := caAddress{selector, scope, 0}
	st := ca.getData(obj, &addr, 0, nil, &size, unsafe.Pointer(&v))
	return v, st
}

// caDefaultOutput is core_audio_mac::GetDefaultDevice for output.
func caDefaultOutput() (uint32, error) {
	d, st := caGetU32(caSystemObject, caDefaultOutputDevice, caScopeGlobal)
	if st != 0 {
		return 0, caError("default output device", st)
	}
	if d == 0 {
		return 0, errors.New("audio: no default output device")
	}
	return d, nil
}

// caNominalRate is AudioManagerMac::HardwareSampleRateForDevice.
func caNominalRate(device uint32) int {
	var rate float64
	size := uint32(8)
	addr := caAddress{caNominalSampleRate, caScopeGlobal, 0}
	if ca.getData(device, &addr, 0, nil, &size, unsafe.Pointer(&rate)) != 0 {
		return crFallbackSampleRate
	}
	return int(rate)
}

// minBufferSize is AudioManagerMac::GetMinAudioBufferSizeMacOS.
func minBufferSize(min, rate int) int {
	switch {
	case rate <= 48000:
	case rate <= 96000:
		return 2 * crMinAudioBufferSize
	case rate <= 192000:
		return 4 * crMinAudioBufferSize
	}
	return min
}

// caPreferred is AudioManagerMac::GetPreferredOutputStreamParameters with
// no input parameters: the default output's nominal rate, the buffer
// size ChooseBufferSize picks for output, and its channels.
func caPreferred() (rate, channels, frames, minFrames, maxFrames int, err error) {
	device, err := caDefaultOutput()
	if err != nil {
		return
	}
	rate = caNominalRate(device)
	channels, ok := caOutputChannels(device)
	if !ok || channels <= 0 {
		channels = 2
	}
	return rate, channels, minBufferSize(2*crMinAudioBufferSize, rate), minBufferSize(crMinAudioBufferSize, rate), crMaxAudioBufferSize, nil
}

// caOutputChannels is GetOutputDeviceChannelsAndLayout's channel count:
// the device's total where it has more than a layout expresses, else the
// channels of the layout its output unit gives.
func caOutputChannels(device uint32) (int, bool) {
	if n, ok := caTotalChannels(device); ok && n > crMaxConcurrentChannels {
		return n, true
	}
	unit, err := newHALUnit(device)
	if err != nil {
		return 0, false
	}
	defer disposeUnit(unit)
	return caLayoutChannels(unit)
}

// caTotalChannels is GetDeviceTotalChannelCount: the channels of every
// stream in the device's output stream configuration.
func caTotalChannels(device uint32) (int, bool) {
	addr := caAddress{caStreamConfiguration, caScopeOutput, 0}
	var size uint32
	if ca.getDataSize(device, &addr, 0, nil, &size) != 0 || size < 4 {
		return 0, false
	}
	buf := make([]uint32, (size+3)/4)
	if ca.getData(device, &addr, 0, nil, &size, unsafe.Pointer(&buf[0])) != 0 {
		return 0, false
	}
	// An AudioBufferList: its count, then 16-byte AudioBuffers from byte 8
	// whose first word is their channel count.
	n := 0
	for i := 0; i < int(buf[0]); i++ {
		w := 2 + 4*i
		if w >= len(buf) {
			break
		}
		n += int(buf[w])
	}
	return n, true
}

// caLayoutChannels is the channel count GetOutputDeviceChannelsAndLayout
// takes from the layout AudioManagerApple::GetOutputDeviceChannelLayout
// reads from an output unit: one or two descriptions are that many
// channels, more are those whose label is known.
func caLayoutChannels(unit uintptr) (int, bool) {
	var size uint32
	if ca.propertyInfo(unit, auChannelLayout, auScopeOutput, 0, &size, nil) != 0 || size < 12 {
		return 0, false
	}
	layout := make([]uint32, (size+3)/4)
	if ca.getProperty(unit, auChannelLayout, auScopeOutput, 0, unsafe.Pointer(&layout[0]), &size) != 0 {
		return 0, false
	}
	if tag := layout[0]; tag != caLayoutUseDescs {
		id, spec := uint32(caLayoutForTag), unsafe.Pointer(&tag)
		if tag == caLayoutUseBitmap {
			id, spec = caLayoutForBitmap, unsafe.Pointer(&layout[1])
		}
		if ca.formatInfo(id, 4, spec, &size) != 0 || size < 12 {
			return 0, false
		}
		layout = make([]uint32, (size+3)/4)
		if ca.formatGet(id, 4, spec, &size, unsafe.Pointer(&layout[0])) != 0 {
			return 0, false
		}
	}
	descs := int(layout[2])
	if descs == 1 || descs == 2 {
		return descs, true
	}
	// AudioChannelDescriptions of 5 words from word 3, the label first.
	n := 0
	for i := 0; i < descs && 3+5*i < len(layout); i++ {
		if layout[3+5*i] != caLabelUnknown {
			n++
		}
	}
	return n, true
}

// newHALUnit is ScopedAudioUnit for an output element: a HAL output unit
// on device with output IO only.
func newHALUnit(device uint32) (uintptr, error) {
	desc := auComponentDesc{typ: auTypeOutput, subType: auSubTypeHAL, manufacturer: auManufacturerAp}
	comp := ca.findNext(0, &desc)
	if comp == 0 {
		return 0, errors.New("audio: no HAL output unit")
	}
	var unit uintptr
	if st := ca.instanceNew(comp, &unit); st != 0 {
		return 0, caError("AudioComponentInstanceNew", st)
	}
	in, out := uint32(0), uint32(1)
	if st := ca.setProperty(unit, auEnableIO, auScopeInput, 1, unsafe.Pointer(&in), 4); st != 0 {
		disposeUnit(unit)
		return 0, caError("enable input IO", st)
	}
	if st := ca.setProperty(unit, auEnableIO, auScopeOutput, 0, unsafe.Pointer(&out), 4); st != 0 {
		disposeUnit(unit)
		return 0, caError("enable output IO", st)
	}
	if st := ca.setProperty(unit, auCurrentDevice, auScopeGlobal, 0, unsafe.Pointer(&device), 4); st != 0 {
		disposeUnit(unit)
		return 0, caError("set current device", st)
	}
	return unit, nil
}

func disposeUnit(unit uintptr) {
	ca.uninitialize(unit)
	ca.dispose(unit)
}

// caHardwareLatency is core_audio_mac::GetHardwareLatency for output, in
// microseconds: the unit's latency, the device's and its first stream's.
func caHardwareLatency(unit uintptr, device uint32, rate int) int64 {
	var unitLatency float64
	size := uint32(8)
	ca.getProperty(unit, auLatency, auScopeGlobal, 0, unsafe.Pointer(&unitLatency), &size)
	var deviceFrames, streamFrames uint32
	if v, st := caGetU32(device, caLatency, caScopeOutput); st == 0 {
		deviceFrames = v
	}
	addr := caAddress{caStreams, caScopeOutput, 0}
	if ca.getDataSize(device, &addr, 0, nil, &size) == 0 && size >= 4 {
		ids := make([]uint32, size/4)
		if ca.getData(device, &addr, 0, nil, &size, unsafe.Pointer(&ids[0])) == 0 {
			if v, st := caGetU32(ids[0], caLatency, caScopeOutput); st == 0 {
				streamFrames = v
			}
		}
	}
	return int64(unitLatency*1e6) + framesToTime(int64(deviceFrames), rate) + framesToTime(int64(streamFrames), rate)
}

// caBufferRange is GetIOBufferFrameSizeRange for output.
func caBufferRange(device uint32) (min, max uint32, st int32) {
	var r struct{ min, max float64 }
	size := uint32(16)
	addr := caAddress{caBufferFrameRange, caScopeOutput, 0}
	st = ca.getData(device, &addr, 0, nil, &size, unsafe.Pointer(&r))
	return uint32(r.min), uint32(r.max), st
}

// setBufferSize is AudioManagerMac::MaybeChangeBufferSize for an output
// stream: the device's IO buffer is set to frames, within its range,
// unless it is larger than another open stream on it asked for.
func setBufferSize(s *caStream, frames int) error {
	var cur uint32
	size := uint32(4)
	if st := ca.getProperty(s.unit, caBufferFrameSize, auScopeGlobal, 0, unsafe.Pointer(&cur), &size); st != 0 {
		return caError("get buffer frame size", st)
	}
	want := uint32(frames)
	if cur == want {
		return nil
	}
	if want > cur {
		ca.mu.Lock()
		for o := range ca.open {
			if o != s && o.device == s.device && o.p.Frames < frames {
				ca.mu.Unlock()
				return nil
			}
		}
		ca.mu.Unlock()
	}
	min, max, st := caBufferRange(s.device)
	if st != 0 {
		return caError("get buffer frame size range", st)
	}
	want = clampU32(want, min, max)
	if st := ca.setProperty(s.unit, caBufferFrameSize, auScopeGlobal, 0, unsafe.Pointer(&want), 4); st != 0 {
		return caError("set buffer frame size", st)
	}
	return nil
}

func clampU32(v, lo, hi uint32) uint32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// boundedDelay is AudioOutputStream::BoundedDelay, from microseconds.
func boundedDelay(us int64) time.Duration {
	return time.Duration(min(max(us, 0), 10e6)) * time.Microsecond
}
