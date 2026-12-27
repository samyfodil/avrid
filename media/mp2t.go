package media

import (
	"strconv"
	"strings"
)

// ── MPEG-2 TS ───────────────────────────────────────────────────────────

const (
	tsPacketSize = 188
	tsPidPAT     = 0

	tsTypeMPEG1Audio = 0x03
	tsTypeMPEG2Audio = 0x04
	tsTypeAAC        = 0x0f
	tsTypeAVC        = 0x1b

	tsAudioTrack = 1
	tsVideoTrack = 2

	// tsMaxPerParse is StreamParser::kMaxPendingBytesPerParse: how many
	// newly appended bytes one Parse looks at.
	tsMaxPerParse = 128 * 1024
)

// tsStream is Mp2tStreamParser: one program's lowest-numbered H.264 stream
// and lowest-numbered AAC or MPEG audio stream, as Chrome's parser reads
// them for Media Source Extensions.
type tsStream struct {
	allowed     map[int]bool
	sbr         bool
	buf         []byte
	pids        map[int]*tsPid
	audioPid    int
	videoPid    int
	initialized bool
	segment     bool
	chain       []*tsQueue
	unroll      tsUnroller
	sink        mseSink
}

// tsQueue is BufferQueueWithConfig: frames under the configs they were
// parsed with.
type tsQueue struct {
	sent   bool
	audio  *tsAudioConfig
	video  *tsVideoConfig
	aq, vq []codedFrame
}

type tsAudioConfig struct {
	codec               Codec
	rate, ext, channels int
	profile             int
}

type tsVideoConfig struct {
	profile                int
	codedW, codedH         int
	visX, visY, visW, visH int
	naturalW, naturalH     int
}

// newTSStream is BuildMP2TParser for the codecs of the SourceBuffer's
// type: the stream types they name are the only ones read, and an AAC one
// of SBR or PS has its sample rate doubled.
func newTSStream(codecs []string) *tsStream {
	p := &tsStream{allowed: map[int]bool{}, pids: map[int]*tsPid{}, audioPid: -1, videoPid: -1}
	for _, id := range codecs {
		if rest, ok := strings.CutPrefix(id, "mp4a.40."); ok {
			if n, err := strconv.Atoi(rest); err == nil && (n == 5 || n == 29) {
				p.sbr = true
			}
		}
		c, ok := parseCodec("", id)
		if !ok {
			continue
		}
		switch c.codec {
		case H264:
			p.allowed[tsTypeAVC] = true
		case MPEG4AAC, MPEG2AAC:
			p.allowed[tsTypeAAC] = true
		case MP3:
			p.allowed[tsTypeMPEG1Audio] = true
			p.allowed[tsTypeMPEG2Audio] = true
		}
	}
	return p
}

// flush is Mp2tStreamParser::Flush: what the streams hold is parsed as if
// they had ended, and what of it has its configs sent goes to the sink.
func (p *tsStream) flush() {
	var pids []int
	for pid := range p.pids {
		pids = append(pids, pid)
	}
	sortInts(pids)
	for _, pid := range pids {
		p.pids[pid].flush()
	}
	p.pids = map[int]*tsPid{}
	for i, q := range p.chain {
		if !q.sent {
			p.chain = p.chain[:i]
			break
		}
	}
	if p.sink != nil {
		p.emitRemaining()
	}
	p.chain = nil
	p.segment = false
	p.buf = nil
	p.audioPid, p.videoPid = -1, -1
	p.unroll = tsUnroller{}
}

func (p *tsStream) parse(b []byte, s mseSink) bool {
	p.sink = s
	for first := true; first || len(b) > 0; first = false {
		n := min(len(b), tsMaxPerParse)
		p.buf = append(p.buf, b[:n]...)
		b = b[n:]
		if !p.parsePass() {
			return false
		}
	}
	return true
}

// parsePass is one Mp2tStreamParser::Parse over the bytes appended so far.
func (p *tsStream) parsePass() bool {
	d := p.buf
	for len(d) >= tsPacketSize {
		if k := tsSync(d); k > 0 {
			d = d[k:]
			continue
		}
		pkt, ok := parseTSPacket(d[:tsPacketSize])
		if !ok {
			d = d[1:]
			continue
		}
		pid := p.pids[pkt.pid]
		if pid == nil && pkt.pid == tsPidPAT {
			pid = &tsPid{kind: tsPidPAT, enabled: true, sec: newTSPSI(p.parsePAT)}
			p.pids[tsPidPAT] = pid
		}
		if pid != nil && !pid.push(pkt) {
			return false
		}
		d = d[tsPacketSize:]
	}
	p.buf = append(p.buf[:0], d...)
	return p.finishInit() && p.emitRemaining()
}

// tsSync is TsPacket::Sync: how many bytes come before one that starts
// a packet, and the three after it if the bytes reach them.
func tsSync(b []byte) int {
	for k := range b {
		ok := true
		for i := range 4 {
			at := k + i*tsPacketSize
			if at >= len(b) {
				break
			}
			if b[at] != 0x47 {
				ok = false
				break
			}
		}
		if ok {
			return k
		}
	}
	return len(b)
}

type tsPacket struct {
	pid     int
	start   bool
	payload []byte
}

// parseTSPacket is TsPacket::Parse.
func parseTSPacket(b []byte) (tsPacket, bool) {
	var t tsPacket
	if b[0] != 0x47 {
		return t, false
	}
	t.start = b[1]&0x40 != 0
	t.pid = int(b[1]&0x1f)<<8 | int(b[2])
	afc := b[3] >> 4 & 3
	t.payload = b[4:]
	if afc&2 == 0 {
		return t, true
	}
	n := int(t.payload[0])
	t.payload = t.payload[1:]
	if afc&1 == 0 && n != 183 || afc&1 == 1 && n > 182 {
		return t, false
	}
	if n == 0 {
		return t, true
	}
	if !tsAdaptation(t.payload[:n]) {
		return t, false
	}
	t.payload = t.payload[n:]
	return t, true
}

// tsAdaptation is TsPacket::ParseAdaptationField: whether an adaptation
// field's flags fit in it.
func tsAdaptation(f []byte) bool {
	flags := f[0]
	n := 1
	if flags&0x10 != 0 {
		n += 6
	}
	if flags&0x08 != 0 {
		n += 6
	}
	if flags&0x04 != 0 {
		n++
	}
	if flags&0x02 != 0 {
		if n >= len(f) {
			return false
		}
		n += 1 + int(f[n])
	}
	if flags&0x01 != 0 {
		if n >= len(f) {
			return false
		}
		n += 1 + int(f[n])
	}
	return n <= len(f)
}

type tsPidKind int

const (
	tsPidKindPAT tsPidKind = iota
	tsPidKindPMT
	tsPidKindAudio
	tsPidKindVideo
)

// tsPid is PidState.
type tsPid struct {
	kind    tsPidKind
	enabled bool
	sec     tsSection
}

type tsSection interface {
	push(start bool, b []byte) bool
	flush()
	reset()
}

func (s *tsPid) push(t tsPacket) bool {
	if !s.enabled {
		return true
	}
	if !s.sec.push(t.start, t.payload) {
		s.sec.reset()
		return false
	}
	return true
}

func (s *tsPid) flush() {
	s.sec.flush()
	s.sec.reset()
}

func (s *tsPid) disable() {
	if s.enabled {
		s.sec.reset()
		s.enabled = false
	}
}

// tsPSI is TsSectionPsi: a section of program specific information
// gathered from the packets of its PID.
type tsPSI struct {
	version int
	wait    bool
	discard int
	q       []byte
	parse   func(*tsBits) bool
}

func newTSPSI(parse func(*tsBits) bool) *tsPSI {
	return &tsPSI{version: -1, wait: true, parse: parse}
}

func (s *tsPSI) push(start bool, b []byte) bool {
	if s.wait && !start {
		return true
	}
	if start {
		s.resetState()
		s.wait = false
		if len(b) == 0 {
			return false
		}
		s.discard = int(b[0])
		b = b[1:]
	}
	if s.discard > 0 {
		n := min(s.discard, len(b))
		s.discard -= n
		b = b[n:]
	}
	if len(b) == 0 {
		return true
	}
	s.q = append(s.q, b...)
	if len(s.q) < 3 {
		return true
	}
	n := (int(s.q[1])<<8 | int(s.q[2])) & 0xfff
	if n >= 1021 {
		return false
	}
	if len(s.q) < n+3 {
		return true
	}
	ok := s.parse(&tsBits{b: s.q})
	if ok {
		s.resetState()
	}
	return ok
}

func (s *tsPSI) flush() {}

func (s *tsPSI) reset() {
	s.version = -1
	s.resetState()
}

func (s *tsPSI) resetState() {
	s.wait = true
	s.q = nil
	s.discard = 0
}

// tsBits is media::BitReader: bits most significant first.
type tsBits struct {
	b   []byte
	pos int
}

func (r *tsBits) avail() int { return len(r.b)*8 - r.pos }

func (r *tsBits) read(n int) (uint64, bool) {
	if n > r.avail() {
		r.pos = len(r.b) * 8
		return 0, false
	}
	var v uint64
	for range n {
		v = v<<1 | uint64(r.b[r.pos>>3]>>(7-r.pos&7)&1)
		r.pos++
	}
	return v, true
}

// fields reads fields of the bit widths given, all or none.
func (r *tsBits) fields(widths ...int) ([]uint64, bool) {
	out := make([]uint64, len(widths))
	for i, w := range widths {
		v, ok := r.read(w)
		if !ok {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

func (r *tsBits) skip(n int) bool {
	if n > r.avail() {
		return false
	}
	r.pos += n
	return true
}

// parsePAT is TsSectionPat::ParsePsiSection.
func (p *tsStream) parsePAT(r *tsBits) bool {
	h, ok := r.fields(8, 1, 1, 2, 12)
	if !ok || h[4] < 5 || h[4] > 1021 {
		return false
	}
	g, ok := r.fields(16, 2, 5, 1, 8, 8)
	if !ok {
		return false
	}
	n := int(h[4]) - 5
	if h[0] != 0 || h[1] == 0 || h[2] != 0 || n <= 0 || n%4 != 0 {
		return false
	}
	count := (n - 4) / 4
	programs, pmts := make([]int, count), make([]int, count)
	for k := range count {
		e, ok := r.fields(16, 3, 13)
		if !ok {
			return false
		}
		programs[k], pmts[k] = int(e[0]), int(e[2])
	}
	if _, ok := r.read(32); !ok {
		return false
	}
	if g[3] == 0 {
		return true
	}
	pat := p.pids[tsPidPAT]
	sec, _ := pat.sec.(*tsPSI)
	if sec != nil && sec.version == int(g[2]) {
		return true
	}
	if count > 1 {
		return false
	}
	for k := range count {
		if programs[k] != 0 {
			p.registerPMT(pmts[k])
			break
		}
	}
	if sec != nil {
		sec.version = int(g[2])
	}
	return true
}

func (p *tsStream) registerPMT(pid int) {
	for _, s := range p.pids {
		if s.kind == tsPidKindPMT {
			return
		}
	}
	p.pids[pid] = &tsPid{kind: tsPidKindPMT, enabled: true, sec: newTSPSI(p.parsePMT)}
}

// parsePMT is TsSectionPmt::ParsePsiSection.
func (p *tsStream) parsePMT(r *tsBits) bool {
	h, ok := r.fields(8, 1, 1, 2, 12)
	if !ok {
		return false
	}
	start := r.avail() / 8
	g, ok := r.fields(16, 2, 5, 1, 8, 8)
	if !ok {
		return false
	}
	if h[0] != 2 || h[1] == 0 || h[2] != 0 || h[4] > 1021 || g[4] != 0 || g[5] != 0 {
		return false
	}
	q, ok := r.fields(3, 13, 4, 12)
	if !ok || q[3] >= 1024 || !r.skip(8*int(q[3])) {
		return false
	}
	end := start - int(h[4]) + 4
	types := map[int]int{}
	var pids []int
	for r.avail() > 8*end {
		e, ok := r.fields(8, 3, 13, 4, 12)
		if !ok || !tsDescriptors(r, int(e[4])) {
			return false
		}
		pid := int(e[2])
		if _, seen := types[pid]; !seen {
			types[pid] = int(e[0])
			pids = append(pids, pid)
		}
	}
	if _, ok := r.read(32); !ok {
		return false
	}
	sortInts(pids)
	for _, pid := range pids {
		p.registerPES(pid, types[pid])
	}
	return true
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// tsDescriptors is Descriptors::Read: whether size bytes of descriptors
// read whole.
func tsDescriptors(r *tsBits, size int) bool {
	if size == 0 {
		return true
	}
	if 8*size > r.avail() {
		return false
	}
	read := 0
	for read < 8*size {
		e, ok := r.fields(8, 8)
		if !ok || !r.skip(8*int(e[1])) {
			return false
		}
		read += 16 + 8*int(e[1])
	}
	return read == 8*size
}

// registerPES is Mp2tStreamParser::RegisterPes.
func (p *tsStream) registerPES(pid, typ int) {
	if p.pids[pid] != nil || !p.allowed[typ] {
		return
	}
	var es tsES
	kind := tsPidKindAudio
	switch typ {
	case tsTypeAVC:
		kind = tsPidKindVideo
		es = newTSH264(p)
	case tsTypeAAC:
		es = &tsAudioES{s: p, adts: true}
	case tsTypeMPEG1Audio, tsTypeMPEG2Audio:
		es = &tsAudioES{s: p}
	default:
		return
	}
	p.pids[pid] = &tsPid{kind: kind, sec: &tsPES{es: es, wait: true, unroll: &p.unroll}}
	p.updateFilter()
}

// updateFilter is Mp2tStreamParser::UpdatePidFilter.
func (p *tsStream) updateFilter() {
	audio, video := -1, -1
	for pid, s := range p.pids {
		if s.kind == tsPidKindAudio && (audio < 0 || pid < audio) {
			audio = pid
		}
		if s.kind == tsPidKindVideo && (video < 0 || pid < video) {
			video = pid
		}
	}
	if audio >= 0 {
		p.pids[audio].enabled = true
		p.audioPid = audio
	}
	if video >= 0 {
		p.pids[video].enabled = true
		p.videoPid = video
	}
	for pid, s := range p.pids {
		if pid != audio && pid != video && (s.kind == tsPidKindAudio || s.kind == tsPidKindVideo) {
			s.disable()
		}
	}
}

func (p *tsStream) onVideoConfig(c *tsVideoConfig) {
	if n := len(p.chain); n > 0 && p.chain[n-1].video == nil {
		p.chain[n-1].video = c
	} else {
		q := &tsQueue{video: c}
		if n > 0 {
			q.audio = p.chain[n-1].audio
		}
		p.chain = append(p.chain, q)
	}
	for _, q := range p.chain {
		if q.video != nil {
			break
		}
		q.video = c
	}
}

func (p *tsStream) onAudioConfig(c *tsAudioConfig) {
	if n := len(p.chain); n > 0 && p.chain[n-1].audio == nil {
		p.chain[n-1].audio = c
	} else {
		q := &tsQueue{audio: c}
		if n > 0 {
			q.video = p.chain[n-1].video
		}
		p.chain = append(p.chain, q)
	}
	for _, q := range p.chain {
		if q.audio != nil {
			break
		}
		q.audio = c
	}
}

func (p *tsStream) onAudioFrame(f codedFrame) {
	if n := len(p.chain); n > 0 {
		p.chain[n-1].aq = append(p.chain[n-1].aq, f)
	}
}

func (p *tsStream) onVideoFrame(f codedFrame) {
	if n := len(p.chain); n > 0 {
		p.chain[n-1].vq = append(p.chain[n-1].vq, f)
	}
}

func tsTracks(q *tsQueue) []mseTrackInfo {
	var out []mseTrackInfo
	if a := q.audio; a != nil {
		out = append(out, mseTrackInfo{id: tsAudioTrack, kind: Audio, codec: a.codec, rate: a.ext})
	}
	if v := q.video; v != nil {
		out = append(out, mseTrackInfo{id: tsVideoTrack, kind: Video, codec: H264, width: v.naturalW, height: v.naturalH, color: rec709})
	}
	return out
}

// finishInit is Mp2tStreamParser::FinishInitializationIfNeeded.
func (p *tsStream) finishInit() bool {
	if p.initialized || len(p.chain) == 0 {
		return true
	}
	q := p.chain[0]
	if p.audioPid > 0 && q.audio == nil || p.videoPid > 0 && q.video == nil {
		return true
	}
	if !p.sink.initSegment(tsTracks(q), infinite) {
		return false
	}
	q.sent = true
	p.initialized = true
	return true
}

// emitRemaining is Mp2tStreamParser::EmitRemainingBuffers.
func (p *tsStream) emitRemaining() bool {
	if !p.initialized || len(p.chain) == 0 {
		return true
	}
	last := p.chain[len(p.chain)-1]
	if p.audioPid >= 0 && last.audio == nil || p.videoPid >= 0 && last.video == nil {
		return true
	}
	for len(p.chain) > 0 {
		if !p.segment {
			p.segment = true
			p.sink.newSegment()
		}
		q := p.chain[0]
		if !q.sent {
			if !p.sink.initSegment(tsTracks(q), infinite) {
				return false
			}
			q.sent = true
		}
		if len(q.aq) > 0 || len(q.vq) > 0 {
			fs, ok := mergeQueues(q.aq, q.vq)
			if !ok {
				p.sink.logError("Parsed buffers not in DTS sequence")
				return false
			}
			if !p.sink.frames(fs) {
				return false
			}
		}
		p.chain = p.chain[1:]
	}
	p.chain = append(p.chain, &tsQueue{sent: true, audio: last.audio, video: last.video})
	return true
}

// mergeQueues is MergeBufferQueues over an audio and a video queue: their
// frames in decode order, audio first at the same time, or false if a
// queue's frames go back in decode time.
func mergeQueues(qs ...[]codedFrame) ([]codedFrame, bool) {
	var out []codedFrame
	last := NoTime
	for {
		best := -1
		for i, q := range qs {
			if len(q) == 0 {
				continue
			}
			if last != NoTime && q[0].dts < last {
				return nil, false
			}
			if best < 0 || q[0].dts < qs[best][0].dts {
				best = i
			}
		}
		if best < 0 {
			return out, true
		}
		out = append(out, qs[best][0])
		last = qs[best][0].dts
		qs[best] = qs[best][1:]
	}
}

// tsUnroller is TimestampUnroller: 33-bit timestamps unrolled to the
// one of the three wraps nearest the last.
type tsUnroller struct {
	valid bool
	prev  int64
}

func (u *tsUnroller) unroll(t int64) int64 {
	if !u.valid {
		u.valid, u.prev = true, t
		return t
	}
	t1 := u.prev&^(1<<33-1) | t
	t0, t2 := t1-1<<33, t1+1<<33
	abs := func(x int64) int64 {
		if x < 0 {
			return -x
		}
		return x
	}
	d0, d1, d2 := abs(t0-u.prev), abs(t1-u.prev), abs(t2-u.prev)
	out, m := t0, d0
	if d1 < d0 {
		out, m = t1, d1
	}
	if d2 < m {
		out = t2
	}
	u.prev = out
	return out
}

// tsPES is TsSectionPes: the packets of an elementary stream gathered
// into PES packets for its parser.
type tsPES struct {
	es     tsES
	wait   bool
	q      []byte
	unroll *tsUnroller
}

func (s *tsPES) push(start bool, b []byte) bool {
	if s.wait && !start {
		return true
	}
	ok := true
	if start {
		if len(s.q) > 0 {
			ok = s.emit(true)
		}
		s.q, s.wait = nil, false
	}
	if len(b) > 0 {
		s.q = append(s.q, b...)
	}
	return ok && s.emit(false)
}

func (s *tsPES) flush() {
	s.emit(true)
	s.es.flush()
}

func (s *tsPES) reset() {
	s.q, s.wait = nil, true
	s.es.reset()
}

func (s *tsPES) emit(unknown bool) bool {
	if len(s.q) < 6 {
		return true
	}
	n := int(s.q[4])<<8 | int(s.q[5])
	if n == 0 && !unknown || n != 0 && len(s.q) < n+6 {
		return true
	}
	ok := s.parsePES(s.q)
	s.q, s.wait = nil, true
	return ok
}

func tsTimestamp(t uint64) (int64, bool) {
	if t&1 == 0 || t&0x10000 == 0 || t&0x100000000 == 0 {
		return 0, false
	}
	return int64(t>>33&7<<30 | t>>17&0x7fff<<15 | t>>1&0x7fff), true
}

// parsePES is TsSectionPes::ParseInternal.
func (s *tsPES) parsePES(raw []byte) bool {
	r := &tsBits{b: raw}
	h, ok := r.fields(24, 8, 16)
	if !ok || h[0] != 1 {
		return false
	}
	length := int(h[2])
	if length == 0 {
		length = r.avail() / 8
	}
	id := h[1]
	if id&0xe0 != 0xc0 && id&0xf0 != 0xe0 && id != 0xbd {
		return true
	}
	f, ok := r.fields(2, 2, 1, 1, 1, 1, 2, 1, 1, 1, 1, 1, 1, 8)
	if !ok || f[0] != 2 {
		return false
	}
	flags, hdr := f[6], int(f[13])
	start := r.avail() / 8
	size, off := length-3-hdr, 9+hdr
	if size < 0 || off+size > len(raw) {
		return false
	}
	pts, dts := NoTime, NoTime
	var ptsRaw, dtsRaw int64
	ptsOK, dtsOK := false, false
	switch flags {
	case 2:
		v, ok := r.read(40)
		if !ok || v>>36&0xf != 2 {
			return false
		}
		if ptsRaw, ptsOK = tsTimestamp(v); !ptsOK {
			return false
		}
	case 3:
		v, ok := r.read(40)
		w, ok2 := r.read(40)
		if !ok || !ok2 || v>>36&0xf != 3 {
			return false
		}
		if ptsRaw, ptsOK = tsTimestamp(v); !ptsOK || w>>36&0xf != 1 {
			return false
		}
		if dtsRaw, dtsOK = tsTimestamp(w); !dtsOK {
			return false
		}
	}
	if ptsOK {
		pts = Time(1000 * s.unroll.unroll(ptsRaw) / 90)
	}
	if dtsOK {
		dts = Time(1000 * s.unroll.unroll(dtsRaw) / 90)
	}
	if hdr-(start-r.avail()/8) < 0 {
		return false
	}
	return s.es.parse(raw[off:off+size], pts, dts)
}

// tsES is an EsParser.
type tsES interface {
	parse(b []byte, pts, dts Time) bool
	flush()
	reset()
}

type tsTiming struct {
	at       int64
	pts, dts Time
}

// esQueue is EsParser's OffsetByteQueue and timing descriptors: the bytes
// of the elementary stream not parsed yet, and the timestamps of the PES
// packets they came in.
type esQueue struct {
	q      []byte
	head   int64
	timing []tsTiming
}

func (e *esQueue) push(b []byte, pts, dts Time) bool {
	if len(b) == 0 {
		return false
	}
	if pts != NoTime {
		e.timing = append(e.timing, tsTiming{at: e.head + int64(len(e.q)), pts: pts, dts: dts})
	}
	e.q = append(e.q, b...)
	return true
}

func (e *esQueue) pop(n int) {
	e.q = e.q[n:]
	e.head += int64(n)
}

func (e *esQueue) tail() int64 { return e.head + int64(len(e.q)) }

// trim drops the bytes before pos.
func (e *esQueue) trim(pos int64) {
	if pos < e.head {
		return
	}
	if pos > e.tail() {
		e.pop(len(e.q))
		return
	}
	e.pop(int(pos - e.head))
}

func (e *esQueue) at(pos int64) []byte {
	if pos < e.head || pos > e.tail() {
		return nil
	}
	return e.q[pos-e.head:]
}

// timingAt is GetTimingDescriptor: the timestamps of the last PES packet
// that started at or before pos.
func (e *esQueue) timingAt(pos int64) tsTiming {
	t := tsTiming{pts: NoTime, dts: NoTime}
	for len(e.timing) > 0 && e.timing[0].at <= pos {
		t = e.timing[0]
		e.timing = e.timing[1:]
	}
	return t
}

func (e *esQueue) clear() {
	*e = esQueue{}
}

// tsClock is AudioTimestampHelper.
type tsClock struct {
	rate   int
	base   Time
	frames int64
}

func (c *tsClock) setBase(t Time) { c.base, c.frames = t, 0 }

func (c *tsClock) at(n int64) Time {
	return c.base + Time(float64(n)*(1e6/float64(c.rate)))
}

// tsAudioES is EsParserAdts, or EsParserMpeg1Audio if not adts: frames
// found by their headers, timed from the PES packet each starts in.
type tsAudioES struct {
	esQueue
	s     *tsStream
	adts  bool
	last  *tsAudioConfig
	clock *tsClock
}

func (a *tsAudioES) parse(b []byte, pts, dts Time) bool {
	if !a.push(b, pts, dts) {
		return false
	}
	for {
		size, samples, ok := a.find()
		if !ok {
			return true
		}
		if !a.config(a.q[:size]) {
			return false
		}
		if t := a.timingAt(a.head); t.pts != NoTime {
			a.clock.setBase(t.pts)
		}
		if a.clock.base == NoTime {
			a.pop(size)
			continue
		}
		pts := a.clock.at(a.clock.frames)
		end := a.clock.at(a.clock.frames + int64(samples))
		a.s.onAudioFrame(codedFrame{track: tsAudioTrack, kind: Audio, pts: pts, dts: pts, dur: end - pts, key: true, data: append([]byte(nil), a.q[:size]...)})
		a.clock.frames += int64(samples)
		a.pop(size)
	}
}

// find is LookForAdtsFrame or LookForMpeg1AudioFrame: the size and
// samples of the frame the queue now starts with, after what before it
// is not one.
func (a *tsAudioES) find() (size, samples int, ok bool) {
	hdr, next := 4, 1
	if a.adts {
		hdr, next = 7, 2
	}
	limit := len(a.q) - hdr
	if limit <= 0 {
		return 0, 0, false
	}
	for off := 0; off < limit; off++ {
		b := a.q[off:]
		if a.adts {
			if b[0] != 0xff || b[1]&0xf6 != 0xf0 {
				continue
			}
			size = int(b[5])>>5 | int(b[4])<<3 | int(b[3]&3)<<11
			if size < 7 {
				continue
			}
			samples = 1024
		} else {
			if b[0] != 0xff {
				continue
			}
			m, ok := parseMPA(uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]))
			if !ok {
				continue
			}
			size, samples = m.size, m.samples()
		}
		rem := len(b)
		if rem < size {
			a.pop(off)
			return 0, 0, false
		}
		if rem >= size+next {
			if a.adts && (b[size] != 0xff || b[size+1]&0xf6 != 0xf0) || !a.adts && b[size] != 0xff {
				continue
			}
		}
		a.pop(off)
		return size, samples, true
	}
	a.pop(limit)
	return 0, 0, false
}

// config is UpdateAudioConfiguration.
func (a *tsAudioES) config(frame []byte) bool {
	var c tsAudioConfig
	if a.adts {
		h, ok := parseADTS(frame, 0)
		if !ok || h.channels == 0 {
			return false
		}
		c = tsAudioConfig{codec: MPEG4AAC, rate: h.rate, ext: h.rate, channels: h.channels, profile: h.profile}
		if a.s.sbr {
			c.ext = min(2*h.rate, 48000)
		}
	} else {
		m, ok := parseMPA(uint32(frame[0])<<24 | uint32(frame[1])<<16 | uint32(frame[2])<<8 | uint32(frame[3]))
		if !ok {
			return false
		}
		c = tsAudioConfig{codec: MP3, rate: m.rate, ext: m.rate, channels: m.channels}
	}
	if a.last != nil && *a.last == c {
		return true
	}
	if a.clock != nil && a.clock.base != NoTime {
		base := a.clock.at(a.clock.frames)
		a.clock = &tsClock{rate: c.rate}
		a.clock.setBase(base)
	} else {
		a.clock = &tsClock{rate: c.rate, base: NoTime}
	}
	a.last = &c
	a.s.onAudioConfig(&c)
	return true
}

func (a *tsAudioES) flush() {}

func (a *tsAudioES) reset() {
	a.esQueue.clear()
	a.last = nil
}
