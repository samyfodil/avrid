package media

// tsH264 is EsParserH264: access units delimited by their AUD NAL units,
// read for their parameter sets and slices, and timed by EsAdapterVideo.
type tsH264 struct {
	esQueue
	s         *tsStream
	cur, next int64
	sps       map[int]*h264SPS
	pps       map[int]int
	last      *tsVideoConfig
	adapter   tsVideoAdapter
}

func newTSH264(s *tsStream) *tsH264 {
	h := &tsH264{s: s, sps: map[int]*h264SPS{}, pps: map[int]int{}}
	h.adapter.reset()
	h.adapter.emit, h.adapter.config = s.onVideoFrame, s.onVideoConfig
	return h
}

func (h *tsH264) parse(b []byte, pts, dts Time) bool {
	return h.push(b, pts, dts) && h.parseAU()
}

// h264StartCode is H264Parser::FindStartCode: the offset and size of the
// first start code in d, a four-byte one if a zero comes before it, or
// len(d) and false.
func h264StartCode(d []byte) (int, int, bool) {
	for i := 2; i < len(d); i++ {
		if d[i] != 1 {
			continue
		}
		if d[i-2] == 0 && d[i-1] == 0 {
			off, size := i-2, 3
			if off > 0 && d[off-1] == 0 {
				off--
				size++
			}
			return off, size, true
		}
	}
	return len(d), 0, false
}

// findAUD is EsParserH264::FindAUD: moves pos to the next access unit
// delimiter, or as far as start codes were looked for.
func (h *tsH264) findAUD(pos *int64) bool {
	for {
		d := h.at(*pos)
		off, size, ok := h264StartCode(d)
		*pos += int64(off)
		if !ok || off+size >= len(d) {
			return false
		}
		if d[off+size] == 9 {
			return true
		}
		*pos += int64(size)
	}
}

// parseAU is EsParserH264::ParseFromEsQueue, which parses at most one
// access unit for each PES packet.
func (h *tsH264) parseAU() bool {
	found := h.findAUD(&h.cur)
	h.trim(h.cur)
	h.next = max(h.next, h.cur)
	if !found {
		return true
	}
	h.next = max(h.next, h.cur+4)
	if !h.findAUD(&h.next) {
		return true
	}
	au := h.at(h.cur)[:h.next-h.cur]
	key, slice, ppsID := false, false, -1
	rest := au
	for {
		nalu, more, ok := nextNALU(&rest)
		if !ok {
			return false
		}
		if !more {
			break
		}
		switch nalu[0] & 31 {
		case 7:
			if !h.parseSPS(nalu[1:]) {
				return false
			}
		case 8:
			if !h.parsePPS(nalu[1:]) && h.last != nil {
				return false
			}
		case 1, 5:
			slice, key = true, nalu[0]&31 == 5
			id, ok := h.sliceHeader(nalu[1:])
			if !ok && h.last != nil {
				return false
			}
			if ok {
				ppsID = id
			}
		}
	}
	if slice && !h.emitFrame(len(au), key, ppsID) {
		return false
	}
	h.cur = h.next
	h.trim(h.cur)
	return true
}

// nextNALU is H264Parser::AdvanceToNextNALU over *rest: the next NAL unit,
// whether there was one, and false for one that is invalid.
func nextNALU(rest *[]byte) ([]byte, bool, bool) {
	s := *rest
	off, size, ok := h264StartCode(s)
	if !ok {
		*rest = nil
		return nil, false, true
	}
	s = s[off:]
	if len(s) <= size {
		*rest = nil
		return nil, false, true
	}
	n, _, found := h264StartCode(s[size:])
	if !found {
		n = len(s) - size
	}
	nalu := s[size : size+n]
	if len(nalu) == 0 {
		*rest = nil
		return nil, false, true
	}
	*rest = s[size+n:]
	if nalu[0]&0x80 != 0 {
		return nil, false, false
	}
	return nalu, true, true
}

func (h *tsH264) emitFrame(size int, key bool, ppsID int) bool {
	t := h.timingAt(h.cur)
	if t.dts == NoTime {
		t.dts = t.pts
	}
	spsID, ok := h.pps[ppsID]
	if !ok {
		if h.last != nil {
			return false
		}
	} else {
		sps := h.sps[spsID]
		if sps == nil || !h.config(sps) {
			return false
		}
	}
	data := append([]byte(nil), h.at(h.cur)[:size]...)
	return h.adapter.add(codedFrame{track: tsVideoTrack, kind: Video, pts: t.pts, dts: t.dts, dur: NoTime, key: key, data: data})
}

// config is UpdateVideoDecoderConfig.
func (h *tsH264) config(sps *h264SPS) bool {
	sw, sh := sps.sarW, sps.sarH
	if sw == 0 {
		sw = 1
	}
	if sh == 0 {
		sh = 1
	}
	cw, ch, ok := sps.codedSize()
	if !ok {
		return false
	}
	vx, vy, vw, vh, ok := sps.visibleRect()
	if !ok || vw > (1<<31-1)/sw {
		return false
	}
	nw := vw * sw / sh
	if nw == 0 {
		return false
	}
	profile := h264Profile(sps.profile)
	if profile < 0 {
		return false
	}
	c := tsVideoConfig{profile: profile, codedW: cw, codedH: ch, visX: vx, visY: vy, visW: vw, visH: vh, naturalW: nw, naturalH: vh}
	if !validVideoSize(cw, ch) || !validVideoSize(nw, vh) || vx < 0 || vy < 0 || vx+vw > cw || vy+vh > ch {
		return false
	}
	if h.last != nil && *h.last == c {
		return true
	}
	h.last = &c
	h.adapter.configChanged(&c)
	return true
}

// validVideoSize is VideoDecoderConfig's check of a size against
// media::limits.
func validVideoSize(w, h int) bool {
	const maxDimension, maxCanvas = 1<<15 - 1, 1 << 28
	return w > 0 && h > 0 && w <= maxDimension && h <= maxDimension && int64(w)*int64(h) <= maxCanvas
}

func h264Profile(idc int) int {
	switch idc {
	case 66, 77, 100, 110, 122, 244, 83, 86, 128, 118:
		return idc
	}
	return -1
}

func (h *tsH264) flush() {
	if !h.findAUD(&h.cur) {
		return
	}
	h.q = append(h.q, 0, 0, 1, 9)
	h.parseAU()
	h.adapter.flush()
}

func (h *tsH264) reset() {
	h.esQueue.clear()
	h.cur, h.next = 0, 0
	h.sps, h.pps = map[int]*h264SPS{}, map[int]int{}
	h.last = nil
	h.adapter.reset()
}

// ── H.264 parameter sets ────────────────────────────────────────────────

// h264Bits is H264BitReader: the bits of a NAL unit's payload, its
// emulation prevention bytes skipped.
type h264Bits struct {
	d    []byte
	cur  byte
	left int
	prev uint16
}

func newH264Bits(d []byte) *h264Bits { return &h264Bits{d: d, prev: 0xffff} }

func (r *h264Bits) next() bool {
	if len(r.d) == 0 {
		return false
	}
	if r.d[0] == 3 && r.prev == 0 {
		r.d = r.d[1:]
		r.prev = 0xffff
		if len(r.d) == 0 {
			return false
		}
	}
	r.cur = r.d[0]
	r.d = r.d[1:]
	r.left = 8
	r.prev = r.prev<<8 | uint16(r.cur)
	return true
}

func (r *h264Bits) bits(n int) (int, bool) {
	var v uint32
	for n > r.left {
		v |= uint32(r.cur&(1<<r.left-1)) << (n - r.left)
		n -= r.left
		if !r.next() {
			return 0, false
		}
	}
	v |= uint32(r.cur >> (r.left - n) & (1<<n - 1))
	r.left -= n
	return int(v), true
}

func (r *h264Bits) flag() (bool, bool) {
	v, ok := r.bits(1)
	return v != 0, ok
}

// ue is READ_UE_OR_RETURN, an unsigned Exp-Golomb code.
func (r *h264Bits) ue() (int, bool) {
	zeros := -1
	for b := 0; b == 0; zeros++ {
		var ok bool
		if b, ok = r.bits(1); !ok {
			return 0, false
		}
	}
	if zeros > 31 {
		return 0, false
	}
	v := uint32(1)<<zeros - 1
	if zeros == 31 {
		rest, ok := r.bits(31)
		if !ok || rest != 0 {
			return 0, false
		}
		return int(v), true
	}
	if zeros > 0 {
		rest, ok := r.bits(zeros)
		if !ok {
			return 0, false
		}
		v += uint32(rest)
	}
	return int(int32(v)), true
}

// se is READ_SE_OR_RETURN, a signed Exp-Golomb code.
func (r *h264Bits) se() (int, bool) {
	v, ok := r.ue()
	if v%2 == 0 {
		return -v / 2, ok
	}
	return v/2 + 1, ok
}

type h264SPS struct {
	profile, chromaFormat, chromaArray int
	frameMbsOnly                       bool
	widthMbs1, heightUnits1            int
	crop                               bool
	cropL, cropR, cropT, cropB         int
	sarW, sarH                         int
	maxRefFrames                       int
	bitDepth                           int
}

func (s *h264SPS) codedSize() (int, int, bool) {
	unit := 32
	if s.frameMbsOnly {
		unit = 16
	}
	if s.widthMbs1 > (1<<31-1)/16-1 || s.heightUnits1 > (1<<31-1)/unit-1 {
		return 0, 0, false
	}
	return 16 * (s.widthMbs1 + 1), unit * (s.heightUnits1 + 1), true
}

// visibleRect is H264SPS::GetVisibleRect.
func (s *h264SPS) visibleRect() (x, y, w, h int, ok bool) {
	cw, ch, ok := s.codedSize()
	if !ok {
		return 0, 0, 0, 0, false
	}
	if !s.crop {
		return 0, 0, cw, ch, true
	}
	ux, uy := 1, 1
	if s.chromaArray == 0 {
		if !s.frameMbsOnly {
			uy = 2
		}
	} else {
		ux, uy = 2, 2
		if s.chromaFormat > 2 {
			ux = 1
		}
		if s.chromaFormat > 1 {
			uy = 1
		}
		if !s.frameMbsOnly {
			uy *= 2
		}
	}
	if cw/ux < s.cropL || cw/ux < s.cropR || ch/uy < s.cropT || ch/uy < s.cropB {
		return 0, 0, 0, 0, false
	}
	l, r, t, b := ux*s.cropL, ux*s.cropR, uy*s.cropT, uy*s.cropB
	if cw-l <= r || ch-t <= b {
		return 0, 0, 0, 0, false
	}
	return l, t, cw - l - r, ch - t - b, true
}

var (
	h264SarW = [...]int{0, 1, 12, 10, 16, 40, 24, 20, 32, 80, 18, 15, 64, 160, 4, 3, 2}
	h264SarH = [...]int{0, 1, 11, 11, 11, 33, 11, 11, 11, 33, 11, 11, 33, 99, 3, 2, 1}
)

func (h *tsH264) parseSPS(d []byte) bool {
	s, id, ok := parseH264SPS(d)
	if ok {
		h.sps[id] = s
	}
	return ok
}

// parseH264SPS is H264Parser::ParseSPS, as far as it reads and checks:
// the SPS of NAL unit payload d, and its id.
func parseH264SPS(d []byte) (*h264SPS, int, bool) {
	r := newH264Bits(d)
	s := &h264SPS{chromaFormat: 1, bitDepth: 8}
	var ok bool
	ue := func(limit int) int {
		v, k := r.ue()
		if !k || limit > 0 && v >= limit {
			ok = false
		}
		return v
	}
	ok = true
	s.profile, ok = r.bits(8)
	if !ok {
		return nil, 0, false
	}
	if _, k := r.bits(16); !k {
		return nil, 0, false
	}
	id := ue(32)
	if !ok {
		return nil, 0, false
	}
	separate := false
	switch s.profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128:
		s.chromaFormat = ue(4)
		if !ok {
			return nil, 0, false
		}
		if s.chromaFormat == 3 {
			if separate, ok = r.flag(); !ok {
				return nil, 0, false
			}
		}
		s.bitDepth = ue(7) + 8
		ue(7)
		if !ok {
			return nil, 0, false
		}
		if _, k := r.flag(); !k {
			return nil, 0, false
		}
		matrix, k := r.flag()
		if !k {
			return nil, 0, false
		}
		if matrix {
			lists := 8
			if s.chromaFormat == 3 {
				lists = 12
			}
			for i := range lists {
				present, k := r.flag()
				if !k {
					return nil, 0, false
				}
				n := 64
				if i < 6 {
					n = 16
				}
				if present && !h264ScalingList(r, n) {
					return nil, 0, false
				}
			}
		}
	}
	s.chromaArray = s.chromaFormat
	if separate {
		s.chromaArray = 0
	}
	ue(13)
	poc := ue(3)
	if !ok {
		return nil, 0, false
	}
	switch poc {
	case 0:
		if ue(13); !ok {
			return nil, 0, false
		}
	case 1:
		if _, k := r.flag(); !k {
			return nil, 0, false
		}
		if _, k := r.se(); !k {
			return nil, 0, false
		}
		if _, k := r.se(); !k {
			return nil, 0, false
		}
		n := ue(255)
		if !ok {
			return nil, 0, false
		}
		sum := int64(0)
		for range n {
			v, k := r.se()
			if !k {
				return nil, 0, false
			}
			sum += int64(v)
		}
		if sum > 1<<31-1 || sum < -1<<31 {
			return nil, 0, false
		}
	}
	s.maxRefFrames = ue(0)
	if !ok {
		return nil, 0, false
	}
	if _, k := r.flag(); !k {
		return nil, 0, false
	}
	s.widthMbs1, s.heightUnits1 = ue(0), ue(0)
	if !ok {
		return nil, 0, false
	}
	if s.frameMbsOnly, ok = r.flag(); !ok {
		return nil, 0, false
	}
	if !s.frameMbsOnly {
		if _, k := r.flag(); !k {
			return nil, 0, false
		}
	}
	if _, k := r.flag(); !k {
		return nil, 0, false
	}
	if s.crop, ok = r.flag(); !ok {
		return nil, 0, false
	}
	if s.crop {
		s.cropL, s.cropR, s.cropT, s.cropB = ue(0), ue(0), ue(0), ue(0)
		if !ok {
			return nil, 0, false
		}
	}
	vui, k := r.flag()
	if !k || vui && !h264VUI(r, s) {
		return nil, 0, false
	}
	return s, id, true
}

// h264ScalingList is ParseScalingList, which only reads.
func h264ScalingList(r *h264Bits, n int) bool {
	last, next := 8, 8
	for j := range n {
		if next != 0 {
			d, ok := r.se()
			if !ok || d < -128 || d > 127 {
				return false
			}
			next = (last + d + 256) & 0xff
			if j == 0 && next == 0 {
				return true
			}
		}
		if next != 0 {
			last = next
		}
	}
	return true
}

// h264VUI is ParseVUIParameters.
func h264VUI(r *h264Bits, s *h264SPS) bool {
	fail := false
	flag := func() bool {
		v, ok := r.flag()
		fail = fail || !ok
		return v
	}
	bits := func(n int) int {
		v, ok := r.bits(n)
		fail = fail || !ok
		return v
	}
	ue := func() int {
		v, ok := r.ue()
		fail = fail || !ok
		return v
	}
	if flag() {
		idc := bits(8)
		if fail {
			return false
		}
		if idc == 255 {
			s.sarW, s.sarH = bits(16), bits(16)
		} else {
			if idc >= len(h264SarW) {
				return false
			}
			s.sarW, s.sarH = h264SarW[idc], h264SarH[idc]
		}
	}
	if flag() {
		flag()
	}
	if flag() {
		bits(3)
		flag()
		if flag() {
			bits(24)
		}
	}
	if flag() {
		ue()
		ue()
	}
	if flag() {
		bits(16)
		bits(16)
		bits(16)
		bits(16)
		flag()
	}
	if fail {
		return false
	}
	hrd := false
	for range 2 {
		if !flag() {
			continue
		}
		hrd = true
		n := ue()
		if fail || n > 31 {
			return false
		}
		bits(8)
		for range n + 1 {
			ue()
			ue()
			flag()
		}
		bits(20)
		if fail {
			return false
		}
	}
	if hrd {
		flag()
	}
	flag()
	if flag() {
		flag()
		ue()
		ue()
		ue()
		ue()
		reorder, buffering := ue(), ue()
		if fail || buffering < s.maxRefFrames || reorder < 0 || reorder > buffering {
			return false
		}
	}
	return !fail
}

// parsePPS is H264Parser::ParsePPS, as far as its checks before the
// parts of a High profile.
func (h *tsH264) parsePPS(d []byte) bool {
	r := newH264Bits(d)
	id, ok := r.ue()
	if !ok {
		return false
	}
	spsID, ok := r.ue()
	if !ok || spsID >= 32 || h.sps[spsID] == nil {
		return false
	}
	fail := false
	flag := func() { _, k := r.flag(); fail = fail || !k }
	flag()
	flag()
	groups, k := r.ue()
	if fail || !k || groups > 1 {
		return false
	}
	for range 2 {
		if v, k := r.ue(); !k || v >= 32 {
			return false
		}
	}
	flag()
	if v, k := r.bits(2); !k || v >= 3 {
		return false
	}
	for _, lim := range [][2]int{{-26, 25}, {-26, 25}, {-12, 12}} {
		v, k := r.se()
		if !k || v < lim[0] || v > lim[1] {
			return false
		}
	}
	flag()
	flag()
	flag()
	if fail {
		return false
	}
	h.pps[id] = spsID
	return true
}

// sliceHeader reads the start of a slice header as ParseSliceHeader does,
// up to its picture parameter set, which must be known.
func (h *tsH264) sliceHeader(d []byte) (int, bool) {
	r := newH264Bits(d)
	if _, ok := r.ue(); !ok {
		return 0, false
	}
	if t, ok := r.ue(); !ok || t >= 10 {
		return 0, false
	}
	id, ok := r.ue()
	if !ok {
		return 0, false
	}
	spsID, known := h.pps[id]
	if !known || h.sps[spsID] == nil {
		return 0, false
	}
	return id, true
}

// ── EsAdapterVideo ──────────────────────────────────────────────────────

const tsHistory = 5

// tsVideoAdapter is EsAdapterVideo: it holds the last frames back to give
// each the duration to the next frame in presentation order, and makes
// copies of the first key frame for the frames before it.
type tsVideoAdapter struct {
	emit       func(codedFrame)
	config     func(*tsVideoConfig)
	hasConfig  bool
	hasFrame   bool
	lastDur    Time
	configs    []tsConfigAt
	index      int
	list       []codedFrame
	emitted    []Time
	hasInitial bool
	minPTS     Time
	minDTS     Time
	discarded  int
}

type tsConfigAt struct {
	index int
	c     *tsVideoConfig
}

func (a *tsVideoAdapter) reset() {
	emit, config := a.emit, a.config
	*a = tsVideoAdapter{emit: emit, config: config, lastDur: 40000}
}

func (a *tsVideoAdapter) flush() { a.process(true) }

func (a *tsVideoAdapter) configChanged(c *tsVideoConfig) {
	a.configs = append(a.configs, tsConfigAt{a.index + len(a.list), c})
	a.hasConfig = true
	a.process(false)
}

func (a *tsVideoAdapter) add(f codedFrame) bool {
	if f.pts == NoTime {
		if a.hasFrame {
			return false
		}
		if a.hasInitial {
			a.discarded++
		}
		return true
	}
	if !a.hasInitial {
		a.minPTS, a.minDTS, a.hasInitial = f.pts, f.dts, true
	}
	a.minPTS = min(a.minPTS, f.pts)
	if !a.hasConfig || !a.hasFrame && !f.key {
		a.discarded++
		return true
	}
	a.hasFrame = true
	if a.discarded > 0 {
		a.replaceDiscarded(f)
	}
	a.list = append(a.list, f)
	a.process(false)
	return true
}

func (a *tsVideoAdapter) process(flush bool) {
	for len(a.list) > 0 && (flush || len(a.list) > tsHistory) {
		if len(a.configs) > 0 && a.configs[0].index == a.index {
			a.config(a.configs[0].c)
			a.configs = a.configs[1:]
		}
		f := a.list[0]
		a.list = a.list[1:]
		a.index++
		if f.dur == NoTime {
			if next := a.nextPTS(f.pts); next == NoTime {
				f.dur = a.lastDur
			} else {
				f.dur = next - f.pts
			}
		}
		a.emitted = append(a.emitted, f.pts)
		if len(a.emitted) > tsHistory {
			a.emitted = a.emitted[1:]
		}
		a.lastDur = f.dur
		a.emit(f)
	}
}

// nextPTS is GetNextFramePts: the earliest presentation time not before
// pts of the frames held or last emitted.
func (a *tsVideoAdapter) nextPTS(pts Time) Time {
	next := NoTime
	for _, f := range a.list {
		if f.pts >= pts && (next == NoTime || f.pts < next) {
			next = f.pts
		}
	}
	for _, t := range a.emitted {
		if t >= pts && (next == NoTime || t < next) {
			next = t
		}
	}
	return next
}

func (a *tsVideoAdapter) replaceDiscarded(f codedFrame) {
	n := Time(a.discarded)
	pts, dts := a.minPTS, a.minDTS
	dp, dd := (f.pts-pts)/n, (f.dts-dts)/n
	for range a.discarded {
		a.list = append(a.list, codedFrame{track: f.track, kind: f.kind, pts: pts, dts: dts, dur: dp, key: f.key, data: f.data})
		pts += dp
		dts += dd
	}
	a.discarded = 0
}
