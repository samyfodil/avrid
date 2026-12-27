package media

import (
	"encoding/binary"
	"fmt"
)

// codedFrame is a frame a Media Source byte stream parser gives the frame
// processor; track is the parser's ID for its track.
type codedFrame struct {
	track         int
	kind          Kind
	pts, dts, dur Time
	key, est      bool
	data          []byte
	alpha         []byte
}

// rec709 is VideoColorSpace::REC709, the color space Chrome's MP4 and
// MPEG-2 TS stream parsers give H.264 configs.
var rec709 = Color{Primaries: 1, Transfer: 1, Matrix: 1, Range: 1}

// known is whether VideoColorSpace knows primaries or transfer v and it
// is specified.
func known(v uint8) bool { return v != 0 && v != 2 && v != 3 && v < 23 }

// mseTrackInfo is a track an initialization segment describes.
type mseTrackInfo struct {
	id            int
	kind          Kind
	codec         Codec
	width, height int
	rate          int
	color         Color
	alpha         bool
}

// mseSink is what a byte stream parser tells of what it parses:
// SourceBufferState's callbacks.
type mseSink interface {
	initSegment(tracks []mseTrackInfo, dur Time) bool
	newSegment()
	endSegment()
	frames(fs []codedFrame) bool
	logError(msg string)
}

// mseParser is a Media Source byte stream parser, StreamParser.
type mseParser interface {
	// parse parses what of its bytes it can, b added; false is a stream
	// it cannot parse.
	parse(b []byte, s mseSink) bool
	// flush drops bytes not parsed yet and any partial state.
	flush()
}

// infinite is kInfiniteDuration, a duration with no end.
const infinite Time = 1<<63 - 1

// ── WebM ────────────────────────────────────────────────────────────────

// webmTrackState is WebMClusterParser::Track: the frames of a track in
// the cluster being parsed.
type webmTrackState struct {
	num        int
	kind       Kind
	codec      Codec
	defaultDur Time
	missing    *codedFrame
	maxDur     Time
	queued     []codedFrame
}

func (t *webmTrackState) add(f codedFrame) bool {
	if t.missing != nil {
		m := *t.missing
		t.missing = nil
		m.dur = f.pts - m.pts
		if !t.queue(m) {
			return false
		}
	}
	if f.dur == NoTime {
		t.missing = &f
		return true
	}
	return t.queue(f)
}

func (t *webmTrackState) queue(f codedFrame) bool {
	if f.dur < 0 || f.dur == NoTime {
		return false
	}
	if f.dur > 0 && (t.maxDur == NoTime || f.dur > t.maxDur) {
		t.maxDur = f.dur
	}
	t.queued = append(t.queued, f)
	return true
}

// estimate is ApplyDurationEstimateIfNeeded, at a cluster's end.
func (t *webmTrackState) estimate() {
	if t.missing == nil {
		return
	}
	f := *t.missing
	t.missing = nil
	switch {
	case t.maxDur != NoTime:
		f.dur = t.maxDur
	case t.kind == Audio:
		f.dur = 23000
	default:
		f.dur = 63000
	}
	f.est = true
	t.queued = append(t.queued, f)
}

// webmStream is WebMStreamParser with its WebMClusterParser.
type webmStream struct {
	buf      []byte
	clusters bool // parsing a cluster
	tracks   []*webmTrackState
	ignored  map[int]bool
	scale    int64
	gotInit  bool

	clusterLeft int64 // bytes left in the cluster, unknownSize if not known
	clusterTC   int64
	lastBlockTC int64
	hasBlockTC  bool
	hadBlock    bool
}

func newWebMStream() *webmStream { return &webmStream{scale: 1000000} }

func (p *webmStream) flush() {
	p.buf = nil
	p.clusters = false
	for _, t := range p.tracks {
		t.missing, t.queued = nil, nil
	}
}

func (p *webmStream) parse(b []byte, s mseSink) bool {
	p.buf = append(p.buf, b...)
	off := 0
	for off < len(p.buf) {
		was := p.clusters
		var n int
		if p.clusters {
			n = p.cluster(p.buf[off:], s)
		} else {
			n = p.headers(p.buf[off:], s)
		}
		if n < 0 {
			return false
		}
		if n == 0 && was == p.clusters {
			break
		}
		off += n
	}
	p.buf = append(p.buf[:0], p.buf[off:]...)
	return true
}

// headers is WebMStreamParser::ParseInfoAndTracks.
func (p *webmStream) headers(b []byte, s mseSink) int {
	id, size, n := ebmlHeader(b)
	if n <= 0 {
		return n
	}
	whole := size >= 0 && int64(len(b)-n) >= size
	switch id {
	case idEBML, 0x114D9B74, 0xEC, 0xBF, 0x1C53BB6B, 0x1043A770, 0x1254C367, 0x1941A469:
		if size < 0 {
			return -1
		}
		if !whole {
			return 0
		}
		return n + int(size)
	case idCluster:
		if !p.gotInit {
			s.logError("Found Cluster element before Info.")
			return -1
		}
		p.clusters = true
		p.clusterLeft = unknownSize
		p.clusterTC = -1
		p.hasBlockTC, p.hadBlock = false, false
		if size != unknownSize {
			p.clusterLeft = size
		}
		s.newSegment()
		return n
	case idSegment:
		return n
	case idInfo:
	default:
		s.logError(fmt.Sprintf("Unexpected element ID 0x%x", id))
		return -1
	}
	if !whole {
		return 0
	}
	info := b[n : n+int(size)]
	rest := b[n+int(size):]
	tid, tsize, tn := ebmlHeader(rest)
	if tn <= 0 {
		return tn
	}
	if tid != idTracks {
		return -1
	}
	if tsize < 0 {
		return -1
	}
	if int64(len(rest)-tn) < tsize {
		return 0
	}
	wp := newWebMParser()
	wp.info(info)
	wp.readTracks(rest[tn : tn+int(tsize)])
	if wp.err {
		return -1
	}
	p.scale = wp.scale
	dur := infinite
	if wp.duration > 0 {
		dur = Time(wp.duration * float64(wp.scale) / 1000)
	}
	var infos []mseTrackInfo
	p.tracks, p.ignored = nil, map[int]bool{}
	var audio, video bool
	for _, t := range wp.tracks {
		if t.Kind != Audio && t.Kind != Video || t.Number > 127 {
			p.ignored[t.Number] = true
			continue
		}
		if t.Kind == Audio && audio || t.Kind == Video && video {
			p.ignored[t.Number] = true
			continue
		}
		switch {
		case t.Kind == Audio && t.Codec != Opus && t.Codec != Vorbis:
			s.logError("Unsupported audio codec_id " + webmCodecName(t.Codec))
			return -1
		case t.Kind == Video && t.Codec != VP8 && t.Codec != VP9 && t.Codec != AV1:
			s.logError("Unsupported video codec_id " + webmCodecName(t.Codec))
			return -1
		}
		audio = audio || t.Kind == Audio
		video = video || t.Kind == Video
		def := NoTime
		if t.duration > 0 {
			def = t.duration
		}
		p.tracks = append(p.tracks, &webmTrackState{num: t.Number, kind: t.Kind, codec: t.Codec, defaultDur: def, maxDur: NoTime})
		c := t.Color
		switch {
		case c == (Color{}):
			// WebMVideoClient takes BT.709 for a track with no Colour.
			c = rec709
		case c.Range == 0 || c.Range > 3:
			// WebMColourParser gives a Range it does not know
			// RangeID::INVALID, with which the config has no color space.
			c = Color{Primaries: 2, Transfer: 2, Matrix: 2}
		}
		infos = append(infos, mseTrackInfo{id: t.Number, kind: t.Kind, codec: t.Codec, width: t.Width, height: t.Height, rate: t.Rate, color: c, alpha: t.alphaMode == 1})
	}
	if !s.initSegment(infos, dur) {
		return -1
	}
	p.gotInit = true
	return n + int(size) + tn + int(tsize)
}

func webmCodecName(c Codec) string {
	for _, id := range []string{"V_VP8", "V_VP9", "V_AV1", "V_MPEG4/ISO/AVC", "V_MPEGH/ISO/HEVC", "V_THEORA", "A_OPUS", "A_VORBIS", "A_FLAC", "A_AAC", "A_MPEG/L3", "A_AC3", "A_EAC3"} {
		if webmCodec(id) == c {
			return id
		}
	}
	return ""
}

func (p *webmStream) track(num int) *webmTrackState {
	for _, t := range p.tracks {
		if t.num == num {
			return t
		}
	}
	return nil
}

// cluster parses the next element of the cluster being parsed, or ends
// it: WebMStreamParser::ParseCluster.
func (p *webmStream) cluster(b []byte, s mseSink) int {
	id, size, n := ebmlHeader(b)
	if n <= 0 {
		return n
	}
	switch id {
	case idTimecode, idSimpleBlock, idBlockGroup, 0xA7, 0xAB, 0xBF, 0xEC, 0x5854:
	default:
		if p.clusterLeft == unknownSize {
			return p.endCluster(s)
		}
	}
	if size < 0 {
		return -1
	}
	if p.clusterLeft != unknownSize && int64(n)+size > p.clusterLeft {
		return -1
	}
	if int64(len(b)-n) < size {
		return 0
	}
	d := b[n : n+int(size)]
	ok := true
	switch id {
	case idTimecode:
		p.clusterTC = int64(ebmlUint(d))
	case idSimpleBlock:
		ok = p.block(d, true, -1, false, nil, s)
	case idBlockGroup:
		ok = p.group(d, s)
	}
	if !ok {
		return -1
	}
	if p.clusterLeft != unknownSize {
		p.clusterLeft -= int64(n) + size
		if p.clusterLeft == 0 {
			if p.endCluster(s) < 0 {
				return -1
			}
			return n + int(size)
		}
	}
	if !p.emit(false, s) {
		return -1
	}
	return n + int(size)
}

func (p *webmStream) endCluster(s mseSink) int {
	if !p.hadBlock && p.clusterTC < 0 {
		return -1
	}
	if !p.emit(true, s) {
		return -1
	}
	p.clusters = false
	p.hasBlockTC = false
	s.endSegment()
	return 0
}

// emit hands on the frames ready: all of them at a cluster's end, else
// those before the first one still waiting for its duration
// (UpdateReadyBuffers).
func (p *webmStream) emit(ended bool, s mseSink) bool {
	bound := infinite
	if ended {
		for _, t := range p.tracks {
			t.estimate()
		}
	} else {
		for _, t := range p.tracks {
			if t.missing != nil {
				bound = min(bound, t.missing.dts)
			}
		}
	}
	var out []codedFrame
	for _, t := range p.tracks {
		i := 0
		for i < len(t.queued) && t.queued[i].dts < bound {
			i++
		}
		out = append(out, t.queued[:i]...)
		t.queued = append(t.queued[:0], t.queued[i:]...)
	}
	if len(out) == 0 {
		return true
	}
	return s.frames(mergeFrames(out))
}

// mergeFrames orders frames of several tracks by decode time, keeping each
// track's order, as MergeBufferQueues does: audio first of frames at the
// same time.
func mergeFrames(fs []codedFrame) []codedFrame {
	out := make([]codedFrame, 0, len(fs))
	byTrack := map[int][]codedFrame{}
	var order []int
	for _, f := range fs {
		if _, ok := byTrack[f.track]; !ok {
			order = append(order, f.track)
		}
		byTrack[f.track] = append(byTrack[f.track], f)
	}
	for len(out) < len(fs) {
		best := -1
		for _, id := range order {
			q := byTrack[id]
			if len(q) == 0 {
				continue
			}
			if b := byTrack[best]; best < 0 || q[0].dts < b[0].dts || q[0].dts == b[0].dts && q[0].kind == Audio && b[0].kind != Audio {
				best = id
			}
		}
		out = append(out, byTrack[best][0])
		byTrack[best] = byTrack[best][1:]
	}
	return out
}

func (p *webmStream) group(d []byte, s mseSink) bool {
	var block, alpha []byte
	dur := int64(-1)
	ref, bad := false, false
	ebmlEach(d, func(id uint32, v []byte) {
		switch id {
		case idBlock:
			block = v
		case idBlockAdditions:
			// WebMClusterParser keeps the BlockAddID read before the
			// BlockAdditional, none by default, and takes one
			// BlockAdditional only; ID 1 is alpha.
			addID, seen := int64(-1), false
			alpha = nil
			ebmlEach(v, func(id uint32, v []byte) {
				if id != idBlockMore {
					return
				}
				ebmlEach(v, func(id uint32, v []byte) {
					switch id {
					case idBlockAddID:
						addID = int64(ebmlUint(v))
					case idBlockAdditional:
						if seen {
							bad = true
						}
						seen = true
						if addID == 1 && len(v) > 0 {
							alpha = v
						}
					}
				})
			})
		case idBlockDuration:
			dur = int64(ebmlUint(v))
		case idReferenceBlock:
			ref = true
		}
	})
	if block == nil {
		return false
	}
	if bad {
		s.logError("More than 1 BlockAdditional in a BlockGroup is not supported.")
		return false
	}
	return p.block(block, false, dur, ref, alpha, s)
}

// block is WebMClusterParser::ParseBlock and OnBlock.
func (p *webmStream) block(b []byte, simple bool, dur int64, ref bool, alpha []byte, s mseSink) bool {
	if len(b) < 4 {
		return false
	}
	if b[0]&0x80 == 0 {
		s.logError("TrackNumber over 127 not supported")
		return false
	}
	num := int(b[0] & 0x7F)
	tc := int64(int16(binary.BigEndian.Uint16(b[1:])))
	flags := b[3]
	if l := flags >> 1 & 3; l != 0 {
		s.logError(fmt.Sprintf("Lacing %d is not supported yet.", l))
		return false
	}
	key := !ref
	if simple {
		key = flags&0x80 != 0
	}
	if p.clusterTC < 0 {
		s.logError("Got a block before cluster timecode.")
		return false
	}
	if p.hasBlockTC && tc < p.lastBlockTC {
		s.logError("Got a block with a timecode before the previous block.")
		return false
	}
	t := p.track(num)
	if t == nil {
		if p.ignored[num] {
			return true
		}
		return false
	}
	p.lastBlockTC, p.hasBlockTC, p.hadBlock = tc, true, true
	ts := Time((p.clusterTC + tc) * p.scale / 1000)
	data := append([]byte(nil), b[4:]...)
	f := codedFrame{track: num, kind: t.kind, pts: ts, dts: ts, key: key, data: data, dur: t.defaultDur}
	if alpha != nil {
		f.alpha = append([]byte(nil), alpha...)
	}
	if t.kind == Audio && t.codec == Opus {
		if d := opusDuration(data); d != NoTime {
			f.dur = d
		} else if dur >= 0 {
			f.dur = Time(dur * p.scale / 1000)
		}
	} else if dur >= 0 {
		f.dur = Time(dur * p.scale / 1000)
	}
	return t.add(f)
}

// opusFrameUs are the durations of Opus frames by TOC configuration.
var opusFrameUs = [32]int64{
	10000, 20000, 40000, 60000, 10000, 20000, 40000, 60000, 10000, 20000, 40000, 60000,
	10000, 20000, 10000, 20000,
	2500, 5000, 10000, 20000, 2500, 5000, 10000, 20000, 2500, 5000, 10000, 20000, 2500, 5000, 10000, 20000,
}

// opusDuration is WebMClusterParser::ReadOpusDuration: a packet's
// duration from its TOC byte.
func opusDuration(d []byte) Time {
	if len(d) < 1 {
		return NoTime
	}
	n := 0
	switch d[0] & 3 {
	case 0:
		n = 1
	case 1, 2:
		n = 2
	case 3:
		if len(d) < 2 || d[1]&0x3F == 0 {
			return NoTime
		}
		n = int(d[1] & 0x3F)
	}
	return Time(opusFrameUs[d[0]>>3] * int64(n))
}

// ── MP4 ───────────────────────────────────────────────────────────────

type mp4StreamTrack struct {
	info                      mseTrackInfo
	timescale                 int64
	edit                      int64
	defDur, defSize, defFlags uint32
	next                      int64
	avcC                      []byte // an H.264 track's configuration record
}

// mp4Sample is a sample a movie fragment holds, at its offset in the
// stream.
type mp4Sample struct {
	codedFrame
	off, size int64
}

// mp4Stream is MP4StreamParser: a movie box, then movie fragments and the
// media data their samples are in.
type mp4Stream struct {
	buf     []byte
	pos     int64 // the stream offset buf starts at
	tracks  []*mp4StreamTrack
	gotMoov bool
	skip    int64 // bytes of an mdat still to skip
	samples []mp4Sample
	fragEnd int64
}

func (p *mp4Stream) flush() {
	p.pos += int64(len(p.buf))
	p.buf = nil
	p.skip = 0
	p.samples = nil
}

func (p *mp4Stream) parse(b []byte, s mseSink) bool {
	p.buf = append(p.buf, b...)
	for {
		if p.samples != nil {
			if p.pos+int64(len(p.buf)) < p.fragEnd {
				return true
			}
			if !p.emitFragment(s) {
				return false
			}
			continue
		}
		if p.skip > 0 {
			n := min(p.skip, int64(len(p.buf)))
			p.consume(int(n))
			p.skip -= n
			if p.skip > 0 {
				return true
			}
		}
		if len(p.buf) < 8 {
			return true
		}
		size := int64(binary.BigEndian.Uint32(p.buf))
		typ := string(p.buf[4:8])
		hdr := int64(8)
		if size == 1 {
			if len(p.buf) < 16 {
				return true
			}
			size, hdr = int64(binary.BigEndian.Uint64(p.buf[8:])), 16
		}
		if size == 0 && typ == "mdat" {
			size = infiniteSize
		}
		if size < hdr {
			s.logError("Invalid box size")
			return false
		}
		if typ == "mdat" {
			p.consume(int(hdr))
			p.skip = size - hdr
			continue
		}
		if int64(len(p.buf)) < size {
			return true
		}
		data := p.buf[hdr:size]
		switch typ {
		case "moov":
			if !p.moov(data, s) {
				return false
			}
		case "moof":
			if !p.gotMoov {
				s.logError("Movie fragment before movie box")
				return false
			}
			if !p.moof(data, p.pos, s) {
				return false
			}
		case "ftyp", "styp", "sidx", "ssix", "free", "skip", "pdin", "uuid", "emsg", "prft", "mfra", "meta", "udta":
		default:
			s.logError("Unexpected box " + typ)
			return false
		}
		p.consume(int(size))
	}
}

const infiniteSize = 1 << 62

func (p *mp4Stream) consume(n int) {
	p.buf = p.buf[n:]
	p.pos += int64(n)
}

// moov is MP4StreamParser::ParseMoov: the initialization segment.
func (p *mp4Stream) moov(data []byte, s mseSink) bool {
	mp := &mp4Parser{}
	mp.moov(data)
	if !mp.fragmented {
		s.logError("Detected unfragmented MP4. Media Source Extensions require ISO BMFF moov to contain mvex to indicate that Movie Fragments are to be expected.")
		return false
	}
	var fragDur int64
	var mvhdVer byte
	boxes(data, 0, func(x box) bool {
		if x.typ == "mvhd" && len(x.data) > 0 {
			mvhdVer = x.data[0]
		}
		if x.typ == "mvex" {
			if d := child(x.data, "mehd"); len(d) >= 8 {
				if d[0] == 1 && len(d) >= 12 {
					fragDur = int64(binary.BigEndian.Uint64(d[4:]))
				} else {
					fragDur = int64(binary.BigEndian.Uint32(d[4:]))
				}
			}
		}
		return true
	})
	var infos []mseTrackInfo
	p.tracks = nil
	for _, t := range mp.tracks {
		if !t.ok || t.Kind != Audio && t.Kind != Video {
			continue
		}
		st := &mp4StreamTrack{timescale: t.timescale, defDur: t.defDur, defSize: t.defSize, defFlags: t.defFlags}
		if len(t.edits) > 0 && t.edits[0].media >= 0 {
			st.edit = t.edits[0].media
		}
		st.info = mseTrackInfo{id: int(t.id), kind: t.Kind, codec: t.Codec, width: t.Width, height: t.Height, rate: t.Rate}
		if t.Codec == H264 {
			st.avcC = t.Private
			// MP4StreamParser gives an H.264 config BT.709 without a colr
			// box, which avrid does not read.
			st.info.color = rec709
		}
		if t.Codec == VP9 || t.Codec == AV1 {
			// MP4StreamParser keeps BT.709 unless the sample entry
			// specifies primaries, transfer and matrix.
			st.info.color = rec709
			if c := t.mseColor; known(c.Primaries) && known(c.Transfer) && c.Matrix != 2 && c.Matrix != 3 && c.Matrix <= 14 {
				st.info.color = c
			}
		}
		p.tracks = append(p.tracks, st)
		infos = append(infos, st.info)
	}
	dur := infinite
	switch {
	case fragDur > 0 && mp.movieScale > 0:
		dur = timeFromRational(fragDur, mp.movieScale)
	case mp.movieDur > 0 && mp.movieScale > 0 && (mvhdVer == 0 && mp.movieDur != 1<<32-1 || mvhdVer == 1 && mp.movieDur != -1):
		dur = timeFromRational(mp.movieDur, mp.movieScale)
	}
	if !s.initSegment(infos, dur) {
		return false
	}
	p.gotMoov = true
	return true
}

// timeFromRational is TimeDeltaFromRational, which rounds toward zero.
func timeFromRational(n, d int64) Time {
	if d <= 0 {
		return NoTime
	}
	return Time(n/d*1000000 + n%d*1000000/d)
}

func (p *mp4Stream) track(id uint32) *mp4StreamTrack {
	for _, t := range p.tracks {
		if uint32(t.info.id) == id {
			return t
		}
	}
	return nil
}

// moof reads a movie fragment's runs, whose samples go on once all their
// bytes are there.
func (p *mp4Stream) moof(data []byte, start int64, s mseSink) bool {
	var samples []mp4Sample
	end := start
	ok := true
	base := start
	boxes(data, 0, func(x box) bool {
		if x.typ != "traf" {
			return true
		}
		var t *mp4StreamTrack
		var defDur, defSize, defFlags uint32
		decode := int64(-1)
		boxes(x.data, 0, func(y box) bool {
			r := &rd{b: y.data}
			switch y.typ {
			case "tfhd":
				flags := uint32(r.u8())<<24 | uint32(r.u8())<<16 | uint32(r.u16())
				t = p.track(r.u32())
				if t == nil {
					ok = false
					return false
				}
				defDur, defSize, defFlags = t.defDur, t.defSize, t.defFlags
				switch {
				case flags&tfhdBaseOffset != 0:
					base = int64(r.u64())
				default:
					base = start
				}
				if flags&tfhdDescIndex != 0 {
					r.skip(4)
				}
				if flags&tfhdDefDur != 0 {
					defDur = r.u32()
				}
				if flags&tfhdDefSize != 0 {
					defSize = r.u32()
				}
				if flags&tfhdDefFlags != 0 {
					defFlags = r.u32()
				}
			case "tfdt":
				if r.u8() == 1 {
					r.skip(3)
					decode = int64(r.u64())
				} else {
					r.skip(3)
					decode = int64(r.u32())
				}
			case "trun":
				if t == nil {
					ok = false
					return false
				}
				if decode >= 0 {
					t.next, decode = decode, -1
				}
				v := r.u8()
				flags := uint32(r.u8())<<16 | uint32(r.u16())
				n := int(r.u32())
				off := base
				if flags&trunDataOffset != 0 {
					off = base + int64(int32(r.u32()))
				}
				first := defFlags
				if flags&trunFirstFlags != 0 {
					first = r.u32()
				}
				n = min(n, len(y.data))
				for i := 0; i < n; i++ {
					dur, size, sf := defDur, defSize, defFlags
					if i == 0 {
						sf = first
					}
					var cts int64
					if flags&trunDur != 0 {
						dur = r.u32()
					}
					if flags&trunSize != 0 {
						size = r.u32()
					}
					if flags&trunFlags != 0 {
						sf = r.u32()
					}
					if flags&trunCTS != 0 {
						if v == 0 {
							cts = int64(r.u32())
						} else {
							cts = int64(int32(r.u32()))
						}
					}
					if r.short {
						ok = false
						return false
					}
					key := t.info.kind == Audio || sf&sampleNonSync == 0
					f := codedFrame{track: t.info.id, kind: t.info.kind, key: key,
						dts: timeFromRational(t.next, t.timescale),
						pts: timeFromRational(t.next+cts-t.edit, t.timescale),
						dur: timeFromRational(int64(dur), t.timescale)}
					samples = append(samples, mp4Sample{codedFrame: f, off: off, size: int64(size)})
					off += int64(size)
					end = max(end, off)
					t.next += int64(dur)
				}
				base = off
			}
			return true
		})
		return ok
	})
	if !ok {
		return false
	}
	s.newSegment()
	p.samples = samples
	if p.samples == nil {
		p.samples = []mp4Sample{}
	}
	p.fragEnd = end
	return true
}

// emitFragment hands on the samples of the fragment just read, all of
// whose bytes are there.
func (p *mp4Stream) emitFragment(s mseSink) bool {
	var out []codedFrame
	for _, sm := range p.samples {
		a, b := sm.off-p.pos, sm.off-p.pos+sm.size
		if a < 0 || b > int64(len(p.buf)) || a > b {
			s.logError("Sample data outside the buffer")
			return false
		}
		if t := p.track(uint32(sm.track)); t != nil && t.avcC != nil {
			d, key, ok := avcAnnexB(p.buf[a:b], t.avcC, sm.key)
			if !ok {
				s.logError("Failed to prepare video sample for decode")
				return false
			}
			sm.data, sm.key = d, key
		} else {
			sm.data = append([]byte(nil), p.buf[a:b]...)
		}
		out = append(out, sm.codedFrame)
	}
	p.samples = nil
	if len(out) > 0 && !s.frames(mergeFrames(out)) {
		return false
	}
	s.endSegment()
	return true
}

// ── MPEG audio ─────────────────────────────────────────────────────────

// mpaStream is MPEGAudioStreamParserBase, for MP3 (MPEG1AudioStreamParser)
// or ADTS (ADTSStreamParser): every frame a coded frame, timed by the
// samples before it.
type mpaStream struct {
	adts     bool
	buf      []byte
	rate     int
	channels int
	base     Time
	frames   int64
	inSeg    bool
}

func (p *mpaStream) flush() {
	p.buf = nil
}

func (p *mpaStream) parse(b []byte, s mseSink) bool {
	p.buf = append(p.buf, b...)
	var out []codedFrame
	send := func(end bool) bool {
		if len(out) > 0 {
			if !p.inSeg {
				p.inSeg = true
				s.newSegment()
			}
			if !s.frames(out) {
				return false
			}
			out = nil
			if end {
				p.inSeg = false
				s.endSegment()
			}
			p.base, p.frames = 0, 0
		}
		return true
	}
	off := 0
	for len(p.buf)-off >= 4 {
		d := p.buf[off:]
		code := binary.BigEndian.Uint32(d)
		mask := uint32(0xFFE00000)
		if p.adts {
			mask = 0xFFF00000
		}
		n := 0
		switch {
		case code&mask == mask:
			var ok bool
			n, ok = p.frame(d, &out, s)
			if !ok {
				return false
			}
		case code == 0x49435920: // "ICY "
			if n = icyEnd(d); n < 0 {
				return false
			}
		case code&0xFFFFFF00 == 0x54414700: // "TAG"
			if len(d) < 128 {
				n = 0
			} else {
				n = 128
			}
		case code&0xFFFFFF00 == 0x49443300: // "ID3"
			if len(d) < 10 {
				n = 0
			} else if e := id3v2End(d); e > len(d) {
				n = 0
			} else {
				n = e
			}
			if n > 0 && !send(true) {
				return false
			}
		default:
			n = 1
			for n < len(d) && d[n] != 0xFF {
				n++
			}
		}
		if n == 0 {
			break
		}
		off += n
	}
	p.buf = append(p.buf[:0], p.buf[off:]...)
	return send(true)
}

func icyEnd(d []byte) int {
	for i := 0; i+3 < len(d); i++ {
		if d[i] == '\r' && d[i+1] == '\n' && d[i+2] == '\r' && d[i+3] == '\n' {
			return i + 4
		}
	}
	if len(d) > 4096 {
		return -1
	}
	return 0
}

// frame reads the frame at d: its length, 0 if it is not all there yet.
func (p *mpaStream) frame(d []byte, out *[]codedFrame, s mseSink) (int, bool) {
	var size, rate, channels, samples int
	meta := false
	if p.adts {
		a, ok := parseADTS(d, 0)
		if !ok {
			return 0, false
		}
		size, rate, channels, samples = a.size, a.rate, a.channels, a.samples
	} else {
		h, _ := be32(d, 0)
		m, ok := parseMPA(h)
		if !ok {
			return 0, false
		}
		size, rate, channels, samples = m.size, m.rate, m.channels, m.samples()
		if m.layer == 3 {
			idx := 32
			switch {
			case m.lsf && m.channels == 1:
				idx = 9
			case m.lsf:
				idx = 17
			case m.channels == 1:
				idx = 17
			}
			if size >= 4+idx+4 {
				if len(d) < 4+idx+4 {
					return 0, true
				}
				if tag := string(d[4+idx : 8+idx]); tag == "Xing" || tag == "Info" {
					meta = true
				}
			}
		}
	}
	if len(d) < size {
		return 0, true
	}
	if p.rate != 0 && (p.rate != rate || p.channels != channels) {
		p.rate = 0
	}
	if p.rate == 0 {
		p.rate, p.channels = rate, channels
		codec := MP3
		if p.adts {
			codec = MPEG4AAC
		}
		if !s.initSegment([]mseTrackInfo{{id: 1, kind: Audio, codec: codec, rate: rate}}, infinite) {
			return 0, false
		}
	}
	if meta {
		return size, true
	}
	ts := p.stamp(p.frames)
	end := p.stamp(p.frames + int64(samples))
	*out = append(*out, codedFrame{track: 1, kind: Audio, pts: ts, dts: ts, dur: end - ts, key: true, data: append([]byte(nil), d[:size]...)})
	p.frames += int64(samples)
	return size, true
}

// stamp is AudioTimestampHelper::GetTimestamp, which truncates.
func (p *mpaStream) stamp(frames int64) Time {
	return p.base + Time(float64(frames)*(1e6/float64(p.rate)))
}
