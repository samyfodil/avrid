package media

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Demuxer is a MediaSource's demuxer, Chrome's ChunkDemuxer: its source
// buffers, what they parsed and buffered, and the media's duration.
type Demuxer struct {
	buffers  []*SourceBuffer
	duration Time    // NoTime until one is known
	user     float64 // the duration a script set, -1 if none
	state    int
	status   string // the pipeline status of an error
	message  string // the first error logged
	gen      int    // counts the changes to what the buffers hold
}

const (
	dmxInitializing = iota
	dmxInitialized
	dmxEnded
	dmxError
)

// NewDemuxer is a demuxer with no source buffers yet.
func NewDemuxer() *Demuxer { return &Demuxer{duration: NoTime, user: -1} }

// Memory limits of a source buffer's tracks, kSourceBufferAudioMemoryLimit
// and kSourceBufferVideoMemoryLimit.
const (
	audioLimit = 12 << 20
	videoLimit = 150 << 20
)

// SourceBuffer is a SourceBuffer's demuxing: Chrome's SourceBufferState
// with its stream parser and frame processor.
type SourceBuffer struct {
	d      *Demuxer
	parser mseParser
	gen    bool // the byte stream format generates timestamps
	codecs []Codec

	tracks    map[int]*mseTrack
	order     []int
	gotInit   bool
	firstInit bool

	sequence             bool
	groupStart, groupEnd Time
	notifyAll            bool
	offset               Time
	winStart, winEnd     Time
	parsingMedia         bool
	result               AppendResult
	videoW, videoH       int
	videoCodec           Codec
	videoColor           Color
	videoAlpha           bool
	hasAudio, hasVideo   bool
	removed              bool
}

// AppendResult is what an append did.
type AppendResult struct {
	// OK is false for a byte stream that failed to parse, which errs the
	// demuxer.
	OK bool
	// Active is whether the buffer got its first initialization segment,
	// which makes it active.
	Active bool
	// Initialized is whether the demuxer got the last initialization
	// segment it waited for, which gives the element its metadata.
	Initialized bool
	// Duration is whether the duration grew.
	Duration bool
}

// Add is a source buffer for type t, which IsTypeSupported allows.
func (d *Demuxer) Add(t string) *SourceBuffer {
	sb := &SourceBuffer{d: d, tracks: map[int]*mseTrack{}, groupStart: NoTime, winEnd: infinite, notifyAll: true}
	sb.setType(t)
	sb.sequence = sb.gen
	d.buffers = append(d.buffers, sb)
	return sb
}

func (sb *SourceBuffer) setType(t string) {
	typ, codecs := contentType(t)
	typ = strings.ToLower(typ)
	sb.gen = false
	sb.codecs = nil
	ps, _ := parseCodecs(typ, SplitCodecs(codecs))
	if codecs != "" {
		for _, p := range ps {
			sb.codecs = append(sb.codecs, family(p.codec))
		}
	}
	switch typ {
	case "video/webm", "audio/webm":
		sb.parser = newWebMStream()
	case "video/mp4", "audio/mp4":
		sb.parser = &mp4Stream{}
	case "audio/mpeg":
		sb.parser, sb.gen = &mpaStream{}, true
	case "audio/aac":
		sb.parser, sb.gen = &mpaStream{adts: true}, true
	case "video/mp2t":
		sb.parser = newTSStream(SplitCodecs(codecs))
	default:
		sb.parser = noParser{}
	}
}

// family is the codec Chrome's decoder configs name c as: AAC is one.
func family(c Codec) Codec {
	switch c {
	case MPEG2AAC, MPEG4XHEAAC:
		return MPEG4AAC
	}
	return c
}

type noParser struct{}

func (noParser) parse([]byte, mseSink) bool { return false }
func (noParser) flush()                     {}

// Remove forgets sb, which removeSourceBuffer took off its MediaSource.
func (d *Demuxer) Remove(sb *SourceBuffer) {
	d.gen++
	for i, b := range d.buffers {
		if b == sb {
			d.buffers = append(d.buffers[:i], d.buffers[i+1:]...)
			break
		}
	}
	sb.removed = true
	if d.state == dmxInitializing {
		d.initDone()
	}
}

func (d *Demuxer) logError(msg string) {
	if d.message == "" {
		d.message = msg
	}
}

func (d *Demuxer) fail(status string) {
	d.state = dmxError
	if d.status == "" {
		d.status = status
	}
}

// Error is the pipeline status of the demuxer's error and its message as
// the element shows it, "" if it has none.
func (d *Demuxer) Error() string {
	if d.status == "" {
		return ""
	}
	return "PipelineStatus::" + d.status + ": " + d.message
}

// Initialized is whether every source buffer got an initialization
// segment, which the element's metadata waits for.
func (d *Demuxer) Initialized() bool { return d.state == dmxInitialized || d.state == dmxEnded }

// Duration is ChunkDemuxer::GetDuration, in seconds: NaN before one is
// known.
func (d *Demuxer) Duration() float64 {
	switch {
	case d.duration == NoTime:
		return math.NaN()
	case d.user >= 0:
		return d.user
	case d.duration == infinite:
		return math.Inf(1)
	}
	return d.duration.Seconds()
}

func (d *Demuxer) update(t Time) {
	d.user = -1
	d.duration = t
}

// SetDuration is ChunkDemuxer::SetDuration, which a script's setting the
// MediaSource's duration does.
func (d *Demuxer) SetDuration(s float64) {
	if s == d.Duration() {
		return
	}
	var t Time
	switch {
	case math.IsInf(s, 1):
		t = infinite
	case s < 1e-6:
		t = 1
	case s > float64(infinite-1)/1e6:
		t = infinite - 1
	default:
		t = Time(s * 1e6)
	}
	d.user, d.duration = s, t
	for _, sb := range d.buffers {
		for _, id := range sb.order {
			tr := sb.tracks[id]
			if t != infinite {
				tr.stream.remove(t, infinite, false)
			}
		}
	}
}

// MarkEndOfStream is ChunkDemuxer::MarkEndOfStream with no error: false
// if the demuxer was not initialized yet, which is an error.
func (d *Demuxer) MarkEndOfStream() bool {
	switch d.state {
	case dmxError:
		return true
	case dmxInitializing:
		d.logError("MediaSource endOfStream before demuxer initialization completes (before HAVE_METADATA) is treated as an error. This may also occur as consequence of other MediaSource errors before HAVE_METADATA.")
		d.fail("DEMUXER_ERROR_COULD_NOT_OPEN")
		return false
	}
	d.state = dmxEnded
	var most Time
	for _, sb := range d.buffers {
		for _, id := range sb.order {
			most = max(most, sb.tracks[id].stream.bufferedEnd())
		}
	}
	if most != 0 && (most < d.duration || d.user >= 0 && most.Seconds() < d.user) {
		d.update(most)
	}
	return true
}

// MarkError is endOfStream("decode") or ("network"): the demuxer errs.
func (d *Demuxer) MarkError(network bool) {
	if d.state == dmxError {
		return
	}
	if d.state == dmxInitializing {
		d.logError("MediaSource endOfStream before demuxer initialization completes (before HAVE_METADATA) is treated as an error. This may also occur as consequence of other MediaSource errors before HAVE_METADATA.")
		d.fail("DEMUXER_ERROR_COULD_NOT_OPEN")
		return
	}
	if network {
		d.fail("CHUNK_DEMUXER_ERROR_EOS_STATUS_NETWORK_ERROR")
	} else {
		d.fail("CHUNK_DEMUXER_ERROR_EOS_STATUS_DECODE_ERROR")
	}
}

// UnmarkEndOfStream reopens an ended demuxer to more data.
func (d *Demuxer) UnmarkEndOfStream() {
	if d.state == dmxEnded {
		d.state = dmxInitialized
	}
}

// Ended is whether the demuxer has all its data.
func (d *Demuxer) Ended() bool { return d.state == dmxEnded }

// initDone is the end of ChunkDemuxer::OnSourceInitDone: once every buffer
// has its initialization segment, the demuxer is initialized.
func (d *Demuxer) initDone() bool {
	if d.state != dmxInitializing || len(d.buffers) == 0 {
		return false
	}
	for _, sb := range d.buffers {
		if !sb.firstInit {
			return false
		}
	}
	if d.duration == NoTime {
		d.duration = infinite
	}
	d.state = dmxInitialized
	return true
}

// Media is what the element shows of the media: its video's size, and
// whether it has audio and video.
func (d *Demuxer) Media() (w, h int, audio, video bool) {
	for _, sb := range d.buffers {
		if sb.hasVideo && !video {
			w, h, video = sb.videoW, sb.videoH, true
		}
		audio = audio || sb.hasAudio
	}
	return
}

// GenerateTimestamps is whether the buffer's byte stream format has no
// timestamps of its own, so it only takes the sequence mode.
func (sb *SourceBuffer) GenerateTimestamps() bool { return sb.gen }

// ChangeType is changeType(t): the buffer parses t from the next
// initialization segment on.
func (sb *SourceBuffer) ChangeType(t string) {
	sb.parser.flush()
	sb.setType(t)
	if sb.gen {
		sb.sequence = true
	}
}

// Sequence is whether the buffer is in the sequence mode.
func (sb *SourceBuffer) Sequence() bool { return sb.sequence }

// SetSequence is FrameProcessor::SetSequenceMode.
func (sb *SourceBuffer) SetSequence(on bool) {
	if on {
		sb.groupStart = sb.groupEnd
	} else if sb.sequence {
		sb.notifyAll = true
	}
	sb.sequence = on
}

// secs is base::Seconds: seconds as microseconds, truncated.
func secs(s float64) Time {
	if math.IsInf(s, 1) {
		return infinite
	}
	return Time(s * 1e6)
}

// Offset is the timestampOffset, in seconds.
func (sb *SourceBuffer) Offset() float64 { return sb.offset.Seconds() }

// SetOffset sets the timestampOffset, which in the sequence mode starts
// the next coded frame group.
func (sb *SourceBuffer) SetOffset(s float64) {
	sb.offset = secs(s)
	if sb.sequence {
		sb.groupStart = sb.offset
	}
}

// SetWindow sets the append window, [start, end) in seconds.
func (sb *SourceBuffer) SetWindow(start, end float64) {
	sb.winStart, sb.winEnd = secs(start), secs(end)
}

// Abort is SourceBufferState::ResetParserState: what was half parsed goes.
func (sb *SourceBuffer) Abort() {
	sb.d.gen++
	sb.parser.flush()
	sb.resetFrames()
	sb.parsingMedia = false
}

// resetFrames is FrameProcessor::Reset.
func (sb *SourceBuffer) resetFrames() {
	for _, id := range sb.order {
		sb.tracks[id].reset()
	}
	if !sb.sequence {
		sb.notifyAll = true
		return
	}
	sb.groupStart = sb.groupEnd
}

// Evict is EvictCodedFrames: whether n more bytes fit, after freeing what
// it can of what was played, the position at pos seconds.
func (sb *SourceBuffer) Evict(pos float64, n int) bool {
	sb.d.gen++
	ok := true
	for _, id := range sb.order {
		t := sb.tracks[id]
		limit := audioLimit
		if t.kind == Video {
			limit = videoLimit
		}
		share := n
		if len(sb.order) > 1 {
			share = n / len(sb.order)
		}
		if !t.stream.evict(secs(pos), share, limit) {
			ok = false
		}
	}
	return ok
}

// Append is RunSegmentParserLoop over b, newly appended.
func (sb *SourceBuffer) Append(b []byte) AppendResult {
	d := sb.d
	d.gen++
	sb.result = AppendResult{OK: true}
	if d.state == dmxError || d.state == dmxEnded {
		sb.result.OK = false
		return sb.result
	}
	if !sb.parser.parse(b, sb) {
		d.logError(fmt.Sprintf("RunSegmentParserLoop: stream parsing failed. append_window_start=%s append_window_end=%s",
			secondsF(sb.winStart), secondsF(sb.winEnd)))
		d.fail("CHUNK_DEMUXER_ERROR_APPEND_FAILED")
		sb.result.OK = false
	}
	return sb.result
}

// secondsF prints t in seconds as a C++ stream does a double.
func secondsF(t Time) string {
	if t == infinite {
		return "inf"
	}
	return strconv.FormatFloat(t.Seconds(), 'g', 6, 64)
}

func (sb *SourceBuffer) logError(msg string) { sb.d.logError(msg) }

// initSegment is SourceBufferState::OnNewConfigs and the demuxer's
// OnSourceInitDone.
func (sb *SourceBuffer) initSegment(tracks []mseTrackInfo, dur Time) bool {
	d := sb.d
	if !sb.firstInit {
		left := append([]Codec(nil), sb.codecs...)
		for _, t := range tracks {
			if len(sb.codecs) > 0 {
				i := indexCodec(left, family(t.codec))
				if i < 0 {
					kind := "Video"
					if t.kind == Audio {
						kind = "Audio"
					}
					sb.logError(kind + " stream codec " + codecName(t.codec) + " doesn't match SourceBuffer codecs.")
					return false
				}
				left = append(left[:i], left[i+1:]...)
			}
			sb.tracks[t.id] = newMseTrack(t.kind)
			sb.order = append(sb.order, t.id)
			if t.kind == Video {
				sb.hasVideo, sb.videoW, sb.videoH, sb.videoCodec, sb.videoColor, sb.videoAlpha = true, t.width, t.height, t.codec, t.color, t.alpha
			} else {
				sb.hasAudio = true
			}
		}
		for _, c := range left {
			kind := "video"
			if isAudioCodec(c) {
				kind = "audio"
			}
			sb.logError("Initialization segment misses expected " + kind + " track.")
			return false
		}
		if len(sb.tracks) == 0 {
			d.fail("DEMUXER_ERROR_COULD_NOT_OPEN")
			return false
		}
	} else {
		if len(tracks) != len(sb.order) {
			sb.logError("Incorrect number of tracks in the initialization segment.")
			return false
		}
		ids := map[int]*mseTrack{}
		var order []int
		for i, t := range tracks {
			tr := sb.tracks[t.id]
			if tr == nil {
				tr = sb.tracks[sb.order[i]]
			}
			if tr == nil || tr.kind != t.kind {
				sb.logError("Got unexpected track track_id=" + strconv.Itoa(t.id))
				return false
			}
			ids[t.id] = tr
			order = append(order, t.id)
		}
		sb.tracks, sb.order = ids, order
		return true
	}
	sb.firstInit = true
	sb.result.Active = true
	if d.state == dmxInitializing {
		if dur != 0 && d.duration == NoTime {
			d.update(dur)
		}
		if d.initDone() {
			sb.result.Initialized = true
		}
	}
	return true
}

func indexCodec(cs []Codec, c Codec) int {
	for i, x := range cs {
		if x == c {
			return i
		}
	}
	return -1
}

func isAudioCodec(c Codec) bool {
	switch c {
	case H264, HEVC, VP8, VP9, Theora, DolbyVision, AV1:
		return false
	}
	return true
}

// codecName is GetCodecName.
func codecName(c Codec) string {
	switch c {
	case H264:
		return "h264"
	case HEVC:
		return "hevc"
	case VP8:
		return "vp8"
	case VP9:
		return "vp9"
	case AV1:
		return "av1"
	case Theora:
		return "theora"
	case MPEG4AAC, MPEG2AAC, MPEG4XHEAAC:
		return "aac"
	case MP3:
		return "mp3"
	case Opus:
		return "opus"
	case Vorbis:
		return "vorbis"
	case FLAC:
		return "flac"
	}
	return "unknown"
}

func (sb *SourceBuffer) newSegment() {
	sb.parsingMedia = true
}

func (sb *SourceBuffer) endSegment() {
	sb.parsingMedia = false
}

// frames is SourceBufferState::OnNewBuffers: FrameProcessor::ProcessFrames
// over fs, in decode order.
func (sb *SourceBuffer) frames(fs []codedFrame) bool {
	if !sb.firstInit {
		return false
	}
	before := sb.offset
	predicted := before
	if sb.gen {
		end := NoTime
		last := map[int]Time{}
		for _, f := range fs {
			last[f.track] = f.pts + f.dur
		}
		for _, e := range last {
			if end == NoTime || e < end {
				end = e
			}
		}
		if end != NoTime {
			predicted += end
		}
	}
	for _, f := range fs {
		if len(f.data) == 0 {
			continue
		}
		if !sb.process(f) {
			sb.flush()
			return false
		}
	}
	sb.flush()
	if sb.groupEnd > sb.d.duration {
		sb.d.update(sb.groupEnd)
		sb.result.Duration = true
	}
	if sb.gen && before == sb.offset {
		sb.offset = predicted
	}
	return true
}

func (sb *SourceBuffer) flush() {
	for _, id := range sb.order {
		sb.tracks[id].flush()
	}
}

func (sb *SourceBuffer) needRAPAll() {
	for _, id := range sb.order {
		sb.tracks[id].needRAP = true
	}
}

// process is FrameProcessor::ProcessFrame.
func (sb *SourceBuffer) process(f codedFrame) bool {
	for {
		pts, dts, dur := f.pts, f.dts, f.dur
		t := sb.tracks[f.track]
		if t == nil {
			sb.logError(fmt.Sprintf("Unknown track with type %s, frame processor track id %d, and parser track id %d", kindName(t), f.track, f.track))
			return false
		}
		if t.kind == Audio {
			f.key = true
		}
		if dur == NoTime || dur < 0 {
			sb.logError(fmt.Sprintf("Unknown duration for %s frame at PTS %dus", kindName(t), pts))
			return false
		}
		if sb.sequence && sb.groupStart != NoTime {
			sb.offset = sb.groupStart - pts
			sb.groupEnd = sb.groupStart
			sb.needRAPAll()
			sb.notifyAll = true
			sb.groupStart = NoTime
		}
		pts += sb.offset
		dts += sb.offset
		if t.lastDTS != NoTime {
			delta := dts - t.lastDTS
			if delta < 0 || delta > 2*t.lastDur {
				if !sb.sequence {
					sb.groupEnd = pts
				}
				sb.resetFrames()
				continue
			}
		}
		end := pts + dur
		if t.kind == Audio && sb.trim(&pts, &dts, &dur) {
			end = pts + dur
		}
		if pts < sb.winStart || end > sb.winEnd {
			t.needRAP = true
			return true
		}
		if t.needRAP {
			if !f.key {
				return true
			}
			t.needRAP = false
		}
		signal := sb.notifyAll || t.lastProcessedDTS != NoTime && t.lastProcessedDTS > dts ||
			t.pendingGroupStartPTS != NoTime && t.pendingGroupStartPTS > pts
		if f.key {
			if t.highestPTS != NoTime && t.highestPTS > pts {
				signal = true
				t.highestPTS = NoTime
			}
			signal = signal || t.highestPTS != NoTime && t.highestPTS+dur < pts
		}
		if signal {
			sb.flush()
			if sb.notifyAll {
				for _, id := range sb.order {
					sb.tracks[id].groupStart(dts, pts)
				}
				sb.notifyAll = false
			} else {
				udts := dts
				if t.lastProcessedDTS != NoTime && t.lastProcessedDTS < dts {
					udts = t.lastProcessedDTS
				}
				upts := t.pendingGroupStartPTS
				if upts == NoTime && t.highestPTS != NoTime && t.highestPTS < pts {
					upts = t.highestPTS
				}
				if upts == NoTime || upts > pts {
					upts = pts
				}
				t.groupStart(udts, upts)
			}
		}
		t.pendingGroupStartPTS = NoTime
		t.lastProcessedDTS = dts
		t.processed = append(t.processed, sbFrame{pts: pts, dts: dts, dur: dur, key: f.key, est: f.est, data: f.data, alpha: f.alpha})
		t.lastDTS, t.lastDur = dts, dur
		if t.highestPTS == NoTime || end > t.highestPTS {
			t.highestPTS = end
		}
		if end > sb.groupEnd {
			sb.groupEnd = end
		}
		return true
	}
}

func kindName(t *mseTrack) string {
	if t != nil && t.kind == Audio {
		return "audio"
	}
	return "video"
}

// trim is HandlePartialAppendWindowTrimming without the preroll: an audio
// frame partly outside the append window keeps the part inside.
func (sb *SourceBuffer) trim(pts, dts, dur *Time) bool {
	end := *pts + *dur
	if *pts < sb.winStart && end <= sb.winStart || *pts >= sb.winEnd {
		return false
	}
	done := false
	if *pts < sb.winStart {
		delta := sb.winStart - *pts
		*pts = sb.winStart
		*dts += delta
		*dur = end - sb.winStart
		done = true
	}
	if end > sb.winEnd {
		*dur = sb.winEnd - *pts
		done = true
	}
	return done
}

// Remove is remove(start, end) in seconds: SourceBufferStream::Remove on
// each track.
func (sb *SourceBuffer) Remove(start, end float64) {
	sb.d.gen++
	dur := sb.d.duration
	if dur == NoTime {
		dur = infinite
	}
	for _, id := range sb.order {
		sb.tracks[id].stream.removeRange(secs(start), secs(end), dur)
	}
}

// Highest is the highest presentation timestamp buffered, in seconds.
func (sb *SourceBuffer) Highest() float64 {
	var h Time
	for _, id := range sb.order {
		h = max(h, sb.tracks[id].stream.highest())
	}
	return h.Seconds()
}

// Buffered is SourceBufferState::GetBufferedRanges in seconds: the ranges
// every track has.
func (sb *SourceBuffer) Buffered() []float64 { return seconds(sb.buffered()) }

func (sb *SourceBuffer) buffered() [][2]Time {
	dur := sb.d.duration
	if dur == NoTime {
		dur = infinite
	}
	var lists [][][2]Time
	for _, id := range sb.order {
		rs := sb.tracks[id].stream.buffered()
		if len(rs) > 0 {
			rs = intersect(rs, [][2]Time{{rs[0][0], dur}})
		}
		lists = append(lists, rs)
	}
	return intersectAll(lists, sb.d.state == dmxEnded)
}

// Ranges is MediaSource::BufferedInternal in seconds: the ranges every one
// of active has, each one's last running on to the highest end when ended.
func Ranges(active []*SourceBuffer, ended bool) []float64 {
	var lists [][][2]Time
	for _, sb := range active {
		lists = append(lists, sb.buffered())
	}
	return seconds(intersectAll(lists, ended))
}

// seconds is rs flattened to seconds, start and end of each in turn.
func seconds(rs [][2]Time) []float64 {
	f := make([]float64, 0, 2*len(rs))
	for _, r := range rs {
		f = append(f, r[0].Seconds(), r[1].Seconds())
	}
	return f
}

// Parsing is whether the buffer is in the middle of a media segment.
func (sb *SourceBuffer) Parsing() bool { return sb.parsingMedia }

// intersectAll is ComputeRangesIntersection: the ranges in every list,
// each list's last range running on to the highest end when ended.
func intersectAll(lists [][][2]Time, ended bool) [][2]Time {
	var high Time
	for _, l := range lists {
		if len(l) > 0 {
			high = max(high, l[len(l)-1][1])
		}
	}
	if high == 0 {
		return nil
	}
	out := [][2]Time{{0, high}}
	for _, l := range lists {
		if ended && len(l) > 0 {
			l = addRange(append([][2]Time(nil), l...), l[len(l)-1][0], high)
		}
		out = intersect(out, l)
	}
	return out
}

// intersect is Ranges::IntersectionWith.
func intersect(a, b [][2]Time) [][2]Time {
	var out [][2]Time
	for _, x := range a {
		for _, y := range b {
			s, e := max(x[0], y[0]), min(x[1], y[1])
			if s < e {
				out = append(out, [2]Time{s, e})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// Video is the video track the source buffers hold, in a File of its
// own: the frames of its buffered ranges in decode order, which change
// when gen does. It is nil if none holds video.
func (d *Demuxer) Video() (f *File, gen int) {
	for _, sb := range d.buffers {
		if !sb.hasVideo {
			continue
		}
		for _, id := range sb.order {
			t := sb.tracks[id]
			if t.kind != Video {
				continue
			}
			f = &File{Tracks: []Track{{Kind: Video, Codec: sb.videoCodec, Width: sb.videoW, Height: sb.videoH, Color: sb.videoColor, Alpha: sb.videoAlpha}}}
			for _, r := range t.stream.ranges {
				for _, fr := range r.frames {
					f.Frames = append(f.Frames, Frame{PTS: fr.pts, DTS: fr.dts, Dur: fr.dur, Key: fr.key, Data: fr.data, Alpha: fr.alpha})
				}
			}
			return f, d.gen
		}
	}
	return nil, d.gen
}
