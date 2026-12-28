package media

import (
	"encoding/binary"
	"math"
	"sort"
)

// A Source is the bytes of a file as they arrive.
type Source interface {
	// Have is how many bytes from off on are there, one after the other.
	Have(off int64) int64
}

// Progressive demuxes a file as its bytes arrive, as FFmpegDemuxer reads
// one through its blocking data source: the header first, then frames in
// the order of their bytes, as far as the bytes there are let it and as far
// ahead of playback as it is asked to read. File holds what it has demuxed:
// the tracks once Ready, and the frames of the stretch it is reading, from
// where it last started; Gen counts those starts.
type Progressive struct {
	File
	// Ready is set once the header is read and as many frames as
	// avformat_find_stream_info reads have been, when Chrome's pipeline has
	// its metadata; Done once the last frame is demuxed.
	Ready, Done bool
	Gen         int
	// Seekable is whether Seek can start on bytes not yet there, from an
	// index, rather than only by demuxing on.
	Seekable bool
	// Err is why the file cannot be demuxed, once it is known.
	Err error

	b    []byte
	size int64
	d    progDemuxer
	// container is the duration the container gives, NoTime if none.
	container Time
	// last is each track's last frame demuxed, and count how many.
	last  []Time
	count []int
	// probing is set while a Demux that began before the metadata runs,
	// which stops at them.
	probing bool
}

type progDemuxer interface {
	// demux demuxes what it can of src until each track has frames up to
	// until, and is where it reads next, and whether it stopped for want
	// of the bytes there; pos is -1 once there is nothing more to read.
	demux(p *Progressive, src Source, until Time) (pos int64, starved bool)
	// seek has demuxing start again at the key frames before t, unless
	// the frames demuxed have them or only demuxing on gets there.
	seek(p *Progressive, t Time)
	// probe is how many frames of track i avformat_find_stream_info reads.
	probe(i int) int
}

// NewProgressive is a demuxer of the file whose bytes come into b, which
// is as long as the file, size, if known (-1 if not).
func NewProgressive(b []byte, size int64) *Progressive {
	return &Progressive{b: b, size: size, container: NoTime, File: File{Duration: NoTime}}
}

// SetSize tells the demuxer the file's size once the end of a file of
// unknown size has come.
func (p *Progressive) SetSize(n int64) { p.size = n }

// probeSize is how many bytes a format is recognized from, if the file is
// that long, as FFmpeg's av_probe_input_buffer first reads.
const probeSize = 2048

// Demux demuxes what src has of the file, until each track has frames up to
// until, and is where it reads next and whether it waits for bytes there;
// pos is -1 once it reads no more.
func (p *Progressive) Demux(src Source, until Time) (pos int64, starved bool) {
	defer func() {
		if recover() != nil {
			p.Err, pos, starved = ErrFormat, -1, false
		}
	}()
	if p.Err != nil || p.Done {
		return -1, false
	}
	p.probing = !p.Ready
	if p.d == nil {
		have := src.Have(0)
		if have < probeSize && (p.size < 0 || have < p.size) {
			return have, true
		}
		p.d = p.sniff(p.b[:have])
	}
	pos, starved = p.d.demux(p, src, until)
	if p.Err != nil {
		return -1, false
	}
	p.check()
	return pos, starved
}

// Seek has the demuxer read from the key frames before t on, as Chrome's
// pipeline seeks it, unless the frames demuxed have them or it can only get
// there by demuxing on.
func (p *Progressive) Seek(t Time) {
	if p.d != nil && p.Ready && p.Err == nil {
		p.d.seek(p, t)
	}
}

func (p *Progressive) sniff(b []byte) progDemuxer {
	switch {
	case len(b) >= 4 && b[0] == 0x1A && b[1] == 0x45 && b[2] == 0xDF && b[3] == 0xA3:
		p.Seekable, p.Container = true, "webm"
		return &webmProg{w: newWebMParser(), cues: -1, pending: NoTime, first: -1}
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		p.Seekable, p.Container = true, "wav"
		return &wavProg{}
	case len(b) >= 8 && isoBox(string(b[4:8])):
		p.Seekable, p.Container = true, "mp4"
		return &mp4Prog{m: &mp4Parser{file: p.b}}
	}
	return &wholeProg{}
}

// tracksKnown has the file's tracks be ts, and the container's duration d.
func (p *Progressive) tracksKnown(ts []Track, d Time) {
	p.Tracks, p.container = ts, d
	p.last = make([]Time, len(ts))
	p.count = make([]int, len(ts))
	for i := range p.last {
		p.last[i] = NoTime
	}
}

// demuxed counts the frames from from on, which have just been demuxed.
func (p *Progressive) demuxed(from int) {
	for i := from; i < len(p.Frames); i++ {
		f := &p.Frames[i]
		if f.Track < len(p.last) {
			p.last[f.Track] = max(p.last[f.Track], f.PTS)
			p.count[f.Track]++
		}
		// FFmpegDemuxer takes a stream's last timestamp past the duration
		// it has as the duration.
		if p.Ready && p.Duration != NoTime && f.PTS > p.Duration {
			p.Duration = f.PTS
		}
	}
}

// probed is whether the streams have the frames avformat_find_stream_info
// reads before the metadata.
func (p *Progressive) probed() bool {
	ready := true
	for i, t := range p.Tracks {
		if (t.Kind == Audio || t.Kind == Video) && p.count[i] < p.d.probe(i) {
			ready = false
		}
		if p.last[i] != NoTime && p.last[i] >= maxAnalyze {
			return true
		}
	}
	return ready
}

// stop is whether the demuxer reads no more for now: once it has probed
// the streams before the metadata, once they have frames up to until
// after.
func (p *Progressive) stop(until Time) bool {
	if p.probing {
		return p.Ready || p.Tracks != nil && p.probed()
	}
	return p.capped(until)
}

// capped is whether each track has frames up to until, so that
// FFmpegDemuxer reads no more (FFmpegDemuxerStream::HasAvailableCapacity).
func (p *Progressive) capped(until Time) bool {
	if until == NoTime || len(p.last) == 0 {
		return false
	}
	for i, t := range p.Tracks {
		if (t.Kind == Audio || t.Kind == Video) && (p.last[i] == NoTime || p.last[i] < until) {
			return false
		}
	}
	return true
}

// Analyzed limits of avformat_find_stream_info as Chrome's FFmpegDemuxer
// sets them: max_analyze_duration of 60 s, the default probesize.
const (
	maxAnalyze  Time = 60e6
	maxProbeLen      = 5000000
)

// check makes the file Ready once avformat_find_stream_info would have
// read enough of it, and finishes it once its last frame is demuxed.
func (p *Progressive) check() {
	if !p.Ready && p.Tracks != nil {
		if p.Done || p.probed() {
			p.Ready = true
			start := NoTime
			for i := range p.Frames {
				if pts := p.Frames[i].PTS; pts != NoTime && (start == NoTime || pts < start) {
					start = pts
				}
			}
			p.Start = max(start, 0)
			p.Duration = p.container
		}
	}
	if p.Done && p.Ready && p.Duration == NoTime {
		// FFmpegDemuxer::OnReadFrameDone takes the streams' last timestamps
		// at the end of a file whose duration it did not know.
		var end Time
		for _, t := range p.last {
			if t != NoTime {
				end = max(end, t)
			}
		}
		p.Duration = end
	}
}

// Through is how far track ti plays on from t with the frames demuxed: the
// end of the last of them, and how many start at or after t; end is
// math.MaxInt64 once the track's last frame is among them.
func (p *Progressive) Through(ti int, t Time) (end Time, ahead int) {
	end = NoTime
	for i := len(p.Frames) - 1; i >= 0; i-- {
		f := &p.Frames[i]
		if f.Track != ti {
			continue
		}
		if end == NoTime {
			end = f.PTS
			if f.Dur != NoTime {
				end += f.Dur
			}
		}
		if f.PTS < t || ahead >= 16 {
			break
		}
		ahead++
	}
	if p.Done {
		end = math.MaxInt64
	}
	return end, ahead
}

// Span is the time the frames demuxed cover, from the first of each track
// to the last, as FFmpegDemuxer's buffered ranges are, for the tracks of
// kind Audio and Video; ok is false if there are none.
func (p *Progressive) Span() (from, to Time, ok bool) {
	from, to = NoTime, NoTime
	for ti, t := range p.Tracks {
		if t.Kind != Audio && t.Kind != Video {
			continue
		}
		a, b := NoTime, NoTime
		for i := range p.Frames {
			if f := &p.Frames[i]; f.Track == ti {
				a = f.PTS
				break
			}
		}
		for i := len(p.Frames) - 1; i >= 0; i-- {
			if f := &p.Frames[i]; f.Track == ti {
				b = f.PTS
				break
			}
		}
		if a == NoTime {
			return 0, 0, false
		}
		if from == NoTime || a > from {
			from = a
		}
		if to == NoTime || b < to {
			to = b
		}
	}
	return from, to, from != NoTime && to > from
}

// webmProg demuxes WebM as its bytes come, its blocks as each is whole.
type webmProg struct {
	w   *webmParser
	off int64
	// segment is where the segment's data starts, cues where its Cues
	// are, from its SeekHead, -1 if not known.
	segment, cues int64
	cuePoints     []webmCue
	cuesRead      bool
	// pending is a seek waiting for the cues, NoTime if none; first is
	// where the first cluster is, -1 till known.
	pending Time
	first   int64
}

type webmCue struct {
	t   Time
	pos int64
}

// Matroska elements Progressive reads beyond webmParser's.
const (
	idSeekHead     = 0x114D9B74
	idSeek         = 0x4DBB
	idSeekID       = 0x53AB
	idSeekPosition = 0x53AC
	idCues         = 0x1C53BB6B
	idCuePoint     = 0xBB
	idCueTime      = 0xB3
	idCueTrackPos  = 0xB7
	idCueCluster   = 0xF1
)

func (d *webmProg) probe(i int) int {
	// A video track without a DefaultDuration has no frame rate, which
	// avformat_find_stream_info then estimates from 20 frames, twice that
	// for Matroska's millisecond time base.
	if t := d.w.tracks[i]; t.Kind == Video && t.duration == NoTime {
		return 40
	}
	return 1
}

func (d *webmProg) demux(p *Progressive, src Source, until Time) (int64, bool) {
	w := d.w
	for !w.err {
		if d.pending != NoTime && !d.cuesRead {
			// FFmpeg's matroska demuxer reads the Cues as it first seeks.
			have := src.Have(d.cues)
			_, size, n := ebmlHeader(p.b[d.cues : d.cues+min(have, 12)])
			if n < 0 || size < 0 || size == unknownSize {
				d.cuesRead = true
			} else if n == 0 || have < int64(n)+size {
				return d.cues + have, true
			} else {
				d.readCues(p.b[d.cues+int64(n) : d.cues+int64(n)+size])
			}
			t := d.pending
			d.pending = NoTime
			d.restart(p, t)
			continue
		}
		if p.size >= 0 && d.off >= p.size || w.segEnd != unknownSize && d.off >= w.segEnd {
			break
		}
		if p.stop(until) {
			return d.off, false
		}
		have := src.Have(d.off)
		end := min(d.off+have, int64(len(p.b)))
		at, state := d.off, w.state
		if state == webmBody {
			if id, size, n := ebmlHeader(p.b[at:end]); n > 0 && size >= 0 && size != unknownSize && at+int64(n)+size <= end {
				d.element(id, p.b[at+int64(n):at+int64(n)+size], at)
			}
		}
		from := len(w.frames)
		k := w.step(p.b[at:end], at)
		if state == webmSegment && w.state == webmBody {
			d.segment, d.first = at+int64(k), -1
		}
		if w.inCluster && d.first < 0 {
			d.first = at
		}
		if w.gotTrack && p.Tracks == nil {
			p.tracksKnown(w.tracks, d.duration())
		}
		if len(w.frames) > from {
			p.Frames = w.frames
			p.demuxed(from)
			if !p.Ready {
				p.check()
			}
		}
		if k == 0 {
			if w.err || p.size >= 0 && end >= p.size {
				break
			}
			return end, true
		}
		d.off += int64(k)
	}
	if !w.gotTrack {
		p.Err = ErrFormat
		return -1, false
	}
	w.end()
	p.Frames = w.frames
	p.Done = true
	return -1, false
}

func (d *webmProg) duration() Time {
	if d.w.duration > 0 {
		return Time(d.w.duration * float64(d.w.scale) / 1000)
	}
	return NoTime
}

// element looks at a top-level element of the segment before webmParser
// does: the SeekHead, for where the Cues are, and the Cues.
func (d *webmProg) element(id uint32, body []byte, at int64) {
	switch id {
	case idSeekHead:
		ebmlEach(body, func(id uint32, e []byte) {
			if id != idSeek {
				return
			}
			var which uint64
			pos := int64(-1)
			ebmlEach(e, func(id uint32, v []byte) {
				switch id {
				case idSeekID:
					which = ebmlUint(v)
				case idSeekPosition:
					pos = int64(ebmlUint(v))
				}
			})
			if which == idCues && pos >= 0 && d.cues < 0 {
				d.cues = d.segment + pos
			}
		})
	case idCues:
		if !d.cuesRead {
			d.cues = at
			d.readCues(body)
		}
	}
}

func (d *webmProg) readCues(b []byte) {
	d.cuesRead = true
	video := -1
	for _, t := range d.w.tracks {
		if t.Kind == Video {
			video = t.Number
			break
		}
	}
	ebmlEach(b, func(id uint32, e []byte) {
		if id != idCuePoint {
			return
		}
		c := webmCue{pos: -1}
		ebmlEach(e, func(id uint32, v []byte) {
			switch id {
			case idCueTime:
				c.t = Time(int64(ebmlUint(v)) * d.w.scale / 1000)
			case idCueTrackPos:
				track, pos := -1, int64(-1)
				ebmlEach(v, func(id uint32, v []byte) {
					switch id {
					case 0xF7:
						track = int(ebmlUint(v))
					case idCueCluster:
						pos = int64(ebmlUint(v))
					}
				})
				if pos >= 0 && (c.pos < 0 || track == video) {
					c.pos = d.segment + pos
				}
			}
		})
		if c.pos >= 0 {
			d.cuePoints = append(d.cuePoints, c)
		}
	})
	sort.SliceStable(d.cuePoints, func(i, j int) bool { return d.cuePoints[i].t < d.cuePoints[j].t })
}

func (d *webmProg) seek(p *Progressive, t Time) {
	if len(p.Frames) > 0 && t >= p.Frames[0].PTS && (p.Done || t <= p.Frames[len(p.Frames)-1].PTS) {
		return
	}
	switch {
	case d.cuesRead:
		d.restart(p, t)
	case d.cues >= 0:
		d.pending = t
	case len(p.Frames) > 0 && t < p.Frames[0].PTS && d.first >= 0:
		// Without cues the demuxer reads again from the first cluster.
		d.cuePoints, d.cuesRead = []webmCue{{0, d.first}}, true
		d.restart(p, t)
	}
}

// restart has demuxing start again at the cluster of the last cue point at
// or before t, unless that is among the clusters demuxed.
func (d *webmProg) restart(p *Progressive, t Time) {
	i := sort.Search(len(d.cuePoints), func(i int) bool { return d.cuePoints[i].t > t }) - 1
	if len(d.cuePoints) == 0 {
		return
	}
	i = max(i, 0)
	pos := d.cuePoints[i].pos
	if len(p.Frames) > 0 && p.Frames[0].PTS <= d.cuePoints[i].t && pos <= d.off && !p.Done {
		return
	}
	w := d.w
	w.frames = nil
	w.last = map[int]int{}
	w.inCluster, w.hasClusterTime, w.clusterEnd = false, false, unknownSize
	d.off = pos
	p.Frames = nil
	p.Done = false
	p.Gen++
	for k := range p.last {
		p.last[k] = NoTime
	}
}

// indexed are the frames of a file whose index gives them before their
// bytes come, in the order of their bytes; the frames demuxed are
// all[start:next].
type indexed struct {
	all         []Frame
	offs        []int64
	start, next int
}

// advance demuxes the frames whose bytes are there, until until.
func (x *indexed) advance(p *Progressive, src Source, until Time) (int64, bool) {
	from := len(p.Frames)
	defer func() {
		p.Frames = x.all[x.start:x.next:x.next]
		p.demuxed(from)
	}()
	for x.next < len(x.all) {
		if p.stop(until) {
			return x.offs[x.next], false
		}
		off, n := x.offs[x.next], int64(len(x.all[x.next].Data))
		if have := src.Have(off); have < n {
			return off + have, true
		}
		x.next++
		p.Frames = x.all[x.start:x.next:x.next]
		p.demuxed(len(p.Frames) - 1)
		from = len(p.Frames)
		if !p.Ready {
			p.check()
		}
	}
	p.Done = true
	return -1, false
}

// seekTo has demuxing start again at the key frames of each track before
// t, unless the frames demuxed already have them.
func (x *indexed) seekTo(p *Progressive, t Time) {
	first := -1
	for ti := range p.Tracks {
		k := -1
		for i := range x.all {
			f := &x.all[i]
			if f.Track == ti && f.Key && f.PTS <= t && (k < 0 || f.PTS >= x.all[k].PTS) {
				k = i
			}
		}
		if k < 0 {
			for i := range x.all {
				if x.all[i].Track == ti {
					k = i
					break
				}
			}
		}
		if k >= 0 && (first < 0 || k < first) {
			first = k
		}
	}
	if first < 0 || first >= x.start && first < x.next {
		return
	}
	x.start, x.next = first, first
	p.Frames = x.all[first:first:first]
	p.Done = false
	p.Gen++
	for k := range p.last {
		p.last[k] = NoTime
	}
}

// wavProg demuxes a WAV file: its header, then its samples as they come.
type wavProg struct {
	indexed
	off      int64
	data     int64 // where the samples start, 0 till known
	dataSize int64
}

// wavProbe is how many bytes of samples avformat_find_stream_info reads of a
// WAV file: max_ts_probe (50) packets of the 4096 bytes wav_read_packet
// reads, the demuxer giving them no timestamps.
const wavProbe = 50 * 4096

func (d *wavProg) probe(int) int {
	if len(d.all) == 0 || len(d.all[0].Data) == 0 {
		return 1
	}
	size := int64(len(d.all[0].Data))
	return max(int((min(wavProbe, d.dataSize)+size-1)/size), 1)
}

func (d *wavProg) demux(p *Progressive, src Source, until Time) (int64, bool) {
	if p.Tracks == nil {
		if d.off == 0 {
			d.off = 12
		}
		for {
			have := src.Have(d.off)
			if have < 8 {
				if p.size >= 0 && d.off+have >= p.size {
					p.Err = ErrFormat
					return -1, false
				}
				return d.off + have, true
			}
			id, size := string(p.b[d.off:d.off+4]), int64(binary.LittleEndian.Uint32(p.b[d.off+4:]))
			if id == "data" {
				d.data = d.off + 8
				end := d.data + size
				if p.size >= 0 && (end > p.size || size == 0xFFFFFFFF) {
					end = p.size
				}
				d.dataSize = end - d.data
				break
			}
			if have < 8+size {
				return d.off + have, true
			}
			d.off += 8 + size + size&1
		}
		if p.size < 0 {
			// The samples run on to an end not known: they are demuxed whole.
			p.d = &wholeProg{}
			return p.d.demux(p, src, until)
		}
		f, err := openWAV(p.b[:d.data+d.dataSize])
		if err != nil {
			p.Err = err
			return -1, false
		}
		d.all = f.Frames
		d.offs = make([]int64, len(d.all))
		for i := range d.all {
			d.offs[i] = int64(cap(p.b) - cap(d.all[i].Data))
		}
		p.tracksKnown(f.Tracks, f.Duration)
	}
	return d.advance(p, src, until)
}

func (d *wavProg) seek(p *Progressive, t Time) { d.seekTo(p, t) }

// mp4Prog demuxes an MP4 file: its boxes in turn, the movie box whole, from
// whose sample tables its frames come as their bytes do, skipping a media
// data box that comes first to the movie box after it, as FFmpeg's mov
// demuxer does; and movie fragments as each comes.
type mp4Prog struct {
	indexed
	m   *mp4Parser
	off int64
	// tracks maps the parser's tracks to the file's.
	tracks map[*mp4Track]int
	ends   []int // each parser track's frames taken
}

func (d *mp4Prog) probe(int) int { return 1 }

func (d *mp4Prog) demux(p *Progressive, src Source, until Time) (int64, bool) {
	for {
		if d.m.gotMoov && (d.next < len(d.all) || p.stop(until)) {
			pos, starved := d.advance(p, src, until)
			if pos >= 0 || d.m.gotMoov && !d.m.fragmented {
				return pos, starved
			}
			p.Done = false
		}
		if p.size >= 0 && d.off >= p.size {
			break
		}
		have := src.Have(d.off)
		if have < 8 {
			if p.size >= 0 && d.off+have >= p.size {
				break
			}
			return d.off + have, true
		}
		b := p.b[d.off:]
		size, h := int64(binary.BigEndian.Uint32(b)), int64(8)
		typ := string(b[4:8])
		switch size {
		case 1:
			if have < 16 {
				return d.off + have, true
			}
			size, h = int64(binary.BigEndian.Uint64(b[8:])), 16
		case 0:
			if p.size < 0 {
				p.Err = ErrFormat
				return -1, false
			}
			size = p.size - d.off
		}
		if size < h || p.size >= 0 && d.off+size > p.size && typ != "mdat" {
			break
		}
		switch typ {
		case "moov", "moof":
			if have < size {
				return d.off + have, true
			}
			body := p.b[d.off+h : d.off+size]
			if typ == "moov" && !d.m.gotMoov {
				d.moov(p, body)
			} else if typ == "moof" && d.m.gotMoov {
				d.moof(p, box{typ, body, int(d.off + h)})
			}
		}
		d.off += size
	}
	if !d.m.gotMoov {
		p.Err = ErrFormat
		return -1, false
	}
	if d.next < len(d.all) {
		if pos, starved := d.advance(p, src, until); pos >= 0 {
			return pos, starved
		}
	}
	if d.m.fragmented {
		// A fragmented file lasts as long as its fragments do.
		var streams Time
		for t := range d.tracks {
			streams = max(streams, d.m.trackDuration(t))
		}
		p.container = streams
		if p.Ready && (p.Duration == NoTime || streams > p.Duration) {
			p.Duration = streams
		}
	}
	p.Done = true
	return -1, false
}

func (d *mp4Prog) moov(p *Progressive, b []byte) {
	m := d.m
	m.moov(b)
	m.gotMoov = true
	var tracks []Track
	var streams Time
	d.tracks = map[*mp4Track]int{}
	for _, t := range m.tracks {
		if t.ok && t.stbl != nil {
			m.samples(t)
		}
		if !t.ok {
			continue
		}
		if t.Codec == H264 {
			t.avcSize()
		}
		d.tracks[t] = len(tracks)
		tracks = append(tracks, t.Track)
		streams = max(streams, m.trackDuration(t))
	}
	if len(tracks) == 0 {
		p.Err = ErrFormat
		return
	}
	container := streams
	if !m.fragmented && m.movieScale > 0 {
		container = max(rescale(m.movieDur, m.movieScale), streams)
	} else if m.fragmented && m.movieDur == 0 {
		container = NoTime
	}
	p.tracksKnown(tracks, container)
	d.ends = make([]int, len(m.tracks))
	d.take(p)
}

func (d *mp4Prog) moof(p *Progressive, x box) {
	d.m.moof(x)
	d.take(p)
}

// take adds the frames the parser's tracks have that it has not taken, in
// the order of their bytes.
func (d *mp4Prog) take(p *Progressive) {
	k := len(d.all)
	for j, t := range d.m.tracks {
		ti, ok := d.tracks[t]
		if !ok {
			continue
		}
		if t.Kind == Audio && d.ends[j] == 0 && len(t.frames) > 0 {
			t.trimStart()
		}
		for _, fr := range t.frames[d.ends[j]:] {
			fr.Track = ti
			d.all = append(d.all, fr)
			d.offs = append(d.offs, int64(cap(p.b)-cap(fr.Data)))
		}
		d.ends[j] = len(t.frames)
	}
	tail := byOffset{d.all[k:], d.offs[k:]}
	sort.Stable(tail)
}

type byOffset struct {
	f []Frame
	o []int64
}

func (s byOffset) Len() int           { return len(s.f) }
func (s byOffset) Less(i, j int) bool { return s.o[i] < s.o[j] }
func (s byOffset) Swap(i, j int) {
	s.f[i], s.f[j] = s.f[j], s.f[i]
	s.o[i], s.o[j] = s.o[j], s.o[i]
}

func (d *mp4Prog) seek(p *Progressive, t Time) { d.seekTo(p, t) }

// wholeProg demuxes a file in a format not read as it comes once all of it
// is there.
type wholeProg struct{}

func (wholeProg) probe(int) int { return 0 }

func (wholeProg) demux(p *Progressive, src Source, until Time) (int64, bool) {
	have := src.Have(0)
	if p.size < 0 || have < p.size {
		return have, true
	}
	f, err := Open(p.b[:p.size])
	if err != nil {
		p.Err = err
		return -1, false
	}
	p.tracksKnown(f.Tracks, f.Duration)
	p.Container = f.Container
	p.Frames = f.Frames
	p.demuxed(0)
	p.Done = true
	p.Ready = true
	p.Start, p.Duration = f.Start, f.Duration
	return -1, false
}

func (wholeProg) seek(*Progressive, Time) {}
