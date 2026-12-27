package media

import "sort"

// sbFrame is a coded frame in a track buffer, at the times the frame
// processor gave it.
type sbFrame struct {
	pts, dts, dur Time
	key, est      bool
	data          []byte
	alpha         []byte
}

// sbRange is a run of frames a track buffer holds with no gap, in decode
// order, as Chrome's SourceBufferRange keeps them.
type sbRange struct {
	start  Time // the start the range was made with, NoTime for its first frame's
	frames []sbFrame
	hi     int // the frame with the highest timestamp
}

func (r *sbRange) startTS() Time {
	if r.start != NoTime {
		return r.start
	}
	return r.frames[0].pts
}

func (r *sbRange) endTS() Time { return r.frames[r.hi].pts }

// bufferedEnd is SourceBufferRange::GetBufferedEndTimestamp.
func (r *sbRange) bufferedEnd() Time {
	d := r.frames[r.hi].dur
	if d == 0 {
		d = 1
	}
	return r.endTS() + d
}

// updateHi is SourceBufferRange::UpdateEndTime over all the frames.
func (r *sbRange) updateHi() {
	r.hi = 0
	for i, f := range r.frames {
		h := r.frames[r.hi]
		if h.pts < f.pts || h.pts == f.pts && h.dur <= f.dur {
			r.hi = i
		}
	}
}

func (r *sbRange) appendFrames(fs []sbFrame) {
	for _, f := range fs {
		r.frames = append(r.frames, f)
		h := r.frames[r.hi]
		if len(r.frames) == 1 || h.pts < f.pts || h.pts == f.pts && h.dur <= f.dur {
			r.hi = len(r.frames) - 1
		}
	}
}

// keyAt is the index of the first key frame at or after ts (after it if
// skip), -1 if none.
func (r *sbRange) keyAt(ts Time, skip bool) int {
	for i, f := range r.frames {
		if f.key && (f.pts > ts || !skip && f.pts == ts) {
			return i
		}
	}
	return -1
}

// keyAtOrBefore is GetFirstKeyframeAtOrBefore: the last key frame at or
// before ts, or the first if ts is before them all.
func (r *sbRange) keyAtOrBefore(ts Time) int {
	k := -1
	for i, f := range r.frames {
		if !f.key {
			continue
		}
		if f.pts > ts {
			if k < 0 {
				return i
			}
			break
		}
		k = i
	}
	return k
}

// indexAt is GetBufferIndexAt.
func (r *sbRange) indexAt(ts Time, skip bool) int {
	k := r.keyAtOrBefore(ts)
	if k < 0 {
		return len(r.frames)
	}
	i := k
	for i < len(r.frames) && (i == k || !r.frames[i].key) {
		if f := r.frames[i]; f.pts > ts || !skip && f.pts == ts {
			break
		}
		i++
	}
	return i
}

// split is SourceBufferRange::SplitRange: the frames from the first key
// frame at or after ts on, taken off into a range of their own.
func (r *sbRange) split(ts Time) *sbRange {
	k := r.keyAt(ts, false)
	if k < 0 {
		return nil
	}
	n := &sbRange{start: max(ts, r.startTS()), frames: append([]sbFrame(nil), r.frames[k:]...)}
	r.frames = r.frames[:k]
	n.updateHi()
	if len(r.frames) > 0 {
		r.updateHi()
	}
	return n
}

// truncate is SourceBufferRange::TruncateAt: whether nothing is left.
func (r *sbRange) truncate(ts Time, exclusive bool) bool {
	i := r.indexAt(ts, exclusive)
	if i == len(r.frames) {
		return len(r.frames) == 0
	}
	r.frames = r.frames[:i]
	if len(r.frames) > 0 {
		r.updateHi()
	}
	return len(r.frames) == 0
}

// highestAtOrBefore is FindHighestBufferedTimestampAtOrBefore.
func (r *sbRange) highestAtOrBefore(ts Time) Time {
	first := r.keyAt(-1<<62, false)
	if first < 0 || r.frames[first].pts > ts {
		return r.startTS()
	}
	if r.frames[first].pts == ts {
		return ts
	}
	k := r.keyAtOrBefore(ts)
	res := r.frames[k].pts
	for i := k + 1; i < len(r.frames) && r.frames[i].pts <= ts; i++ {
		res = max(res, r.frames[i].pts)
	}
	return res
}

// nextKey is SourceBufferRange::NextKeyframeTimestamp.
func (r *sbRange) nextKey(ts Time) Time {
	if ts < r.startTS() || ts >= r.bufferedEnd() {
		return NoTime
	}
	k := r.keyAt(ts, false)
	if k < 0 {
		return NoTime
	}
	if k == r.keyAt(-1<<62, false) && r.start != NoTime && ts > r.start && ts < r.frames[k].pts {
		return ts
	}
	return r.frames[k].pts
}

func (r *sbRange) keyBefore(ts Time) Time {
	if ts < r.startTS() || ts >= r.bufferedEnd() {
		return NoTime
	}
	k := r.keyAtOrBefore(ts)
	if k < 0 {
		return NoTime
	}
	return r.frames[k].pts
}

func (r *sbRange) size() int {
	n := 0
	for _, f := range r.frames {
		n += len(f.data)
	}
	return n
}

// trackStream is one track's buffer, Chrome's SourceBufferStream: its
// ranges and where the next frames go.
type trackStream struct {
	ranges  []*sbRange
	maxDist Time

	groupStart Time
	newGroup   bool
	next       *sbRange

	lastTS, lastDur, lastDTS Time
	lastKey                  bool
	highestInSeq, endInSeq   Time
}

func newTrackStream() *trackStream {
	s := &trackStream{maxDist: 1000, groupStart: NoTime}
	s.resetLast()
	return s
}

func (s *trackStream) resetLast() {
	s.lastTS, s.lastDur, s.lastDTS = NoTime, NoTime, NoTime
	s.lastKey = false
	s.highestInSeq, s.endInSeq = NoTime, NoTime
}

func (s *trackStream) fudge() Time { return 2 * s.maxDist }

// nextInPresentation is SourceBufferRange::IsNextInPresentationSequence.
func (s *trackStream) nextInPresentation(r *sbRange, ts Time) bool {
	h := r.endTS()
	return h == ts || h < ts && ts <= h+s.fudge()
}

func (s *trackStream) nextInDecode(r *sbRange, dts Time) bool {
	e := r.frames[len(r.frames)-1].dts
	return e == dts || e < dts && dts <= e+s.fudge()
}

func (s *trackStream) belongs(r *sbRange, ts Time) bool {
	return s.nextInPresentation(r, ts) || r.startTS() <= ts && ts <= r.endTS()
}

func (s *trackStream) find(ts Time) *sbRange {
	if ts == NoTime {
		return nil
	}
	for _, r := range s.ranges {
		if s.belongs(r, ts) {
			return r
		}
	}
	return nil
}

func (s *trackStream) index(r *sbRange) int {
	for i, x := range s.ranges {
		if x == r {
			return i
		}
	}
	return -1
}

// groupStarted is SourceBufferStream::OnStartOfCodedFrameGroup.
func (s *trackStream) groupStarted(pts Time) {
	s.groupStart, s.newGroup = pts, true
	s.next = s.find(pts)
	if s.next == nil || !s.adjacentToSeq(pts) {
		s.resetLast()
		if s.next != nil {
			if adj := s.next.highestAtOrBefore(pts); adj < pts {
				s.groupStart = adj + 1
			}
		}
	}
}

func (s *trackStream) adjacentToSeq(ts Time) bool {
	return s.highestInSeq != NoTime && s.highestInSeq < ts && ts <= s.highestInSeq+s.fudge()
}

// canAppend is SourceBufferRange::CanAppendBuffersToEnd.
func (s *trackStream) canAppend(r *sbRange, fs []sbFrame, groupStart Time) bool {
	if groupStart == NoTime {
		if fs[0].key {
			return s.nextInPresentation(r, fs[0].pts) || s.afterEstimate(r, fs, groupStart)
		}
		return s.nextInDecode(r, fs[0].dts)
	}
	return s.nextInPresentation(r, groupStart) || s.afterEstimate(r, fs, groupStart)
}

func (s *trackStream) afterEstimate(r *sbRange, fs []sbFrame, groupStart Time) bool {
	if len(r.frames) == 0 || !r.frames[len(r.frames)-1].est || !fs[0].key {
		return false
	}
	if groupStart == NoTime {
		return r.bufferedEnd() == fs[0].pts
	}
	return r.bufferedEnd() == groupStart
}

// nextStart is NextRangeStartTimeForAppendRangeToEnd.
func nextStart(r, n *sbRange) Time {
	end := r.endTS()
	if n.frames[0].pts < end {
		return NoTime
	}
	if st := n.startTS(); st >= end {
		return st
	}
	return end
}

func (s *trackStream) mergeNext(i int) {
	if i < 0 || i+1 >= len(s.ranges) {
		return
	}
	r, n := s.ranges[i], s.ranges[i+1]
	if !s.canAppend(r, n.frames, nextStart(r, n)) {
		return
	}
	r.appendFrames(n.frames)
	if s.next == n {
		s.next = r
	}
	s.ranges = append(s.ranges[:i+1], s.ranges[i+2:]...)
}

func (s *trackStream) mergeAll() {
	for i := 0; i < len(s.ranges); {
		n := len(s.ranges)
		s.mergeNext(i)
		if n == len(s.ranges) {
			i++
		}
	}
}

func (s *trackStream) add(r *sbRange) *sbRange {
	st := r.startTS()
	i := sort.Search(len(s.ranges), func(i int) bool { return s.ranges[i].startTS() > st })
	s.ranges = append(s.ranges, nil)
	copy(s.ranges[i+1:], s.ranges[i:])
	s.ranges[i] = r
	return r
}

// appendFrames is SourceBufferStream::Append.
func (s *trackStream) appendFrames(fs []sbFrame) {
	if len(fs) == 0 {
		return
	}
	changed := false
	prev := s.lastDTS
	for _, f := range fs {
		d := f.dur
		if prev != NoTime {
			d = max(f.dts-prev, d)
		}
		if d > s.maxDist {
			s.maxDist, changed = d, true
		}
		prev = f.dts
	}
	if changed {
		s.mergeAll()
	}
	s.prepare(fs)
	if s.next != nil {
		s.next.appendFrames(fs)
	} else {
		start := fs[0].pts
		if s.newGroup {
			start = min(s.groupStart, start)
		} else {
			k := 0
			for k < len(fs) && !fs[k].key {
				k++
			}
			if k == len(fs) {
				last := fs[len(fs)-1]
				s.lastTS, s.lastDur, s.lastKey, s.lastDTS = last.pts, last.dur, last.key, last.dts
				return
			}
			fs = fs[k:]
			start = fs[0].pts
		}
		r := &sbRange{start: start}
		r.appendFrames(fs)
		s.next = s.add(r)
	}
	last := fs[len(fs)-1]
	s.lastTS, s.lastDur, s.lastKey, s.lastDTS = last.pts, last.dur, last.key, last.dts
	s.highestInSeq, s.endInSeq = s.next.endTS(), s.next.bufferedEnd()
	s.newGroup = false
	i := s.index(s.next)
	s.mergeNext(i)
	if i = s.index(s.next); i > 0 {
		s.mergeNext(i - 1)
	}
}

// interval is GetTimestampInterval.
func interval(fs []sbFrame) (start, end Time) {
	start, end = fs[0].pts, fs[0].pts
	for _, f := range fs {
		start = min(start, f.pts)
		t := f.pts + 1
		if f.dur > 0 && !f.est {
			t = f.pts + f.dur
		}
		end = max(end, t)
	}
	return
}

// prepare is PrepareRangesForNextAppend: what the new frames overlap goes.
func (s *trackStream) prepare(fs []sbFrame) {
	start, end := interval(fs)
	if s.highestInSeq != NoTime && s.highestInSeq < start {
		s.remove(s.highestInSeq, start, true)
	}
	if s.highestInSeq != NoTime && start < s.highestInSeq {
		start = s.endInSeq
	}
	if s.newGroup {
		start = min(s.groupStart, start)
	}
	if start >= end {
		if s.next == nil {
			return
		}
		n := s.next.split(start)
		if n == nil {
			return
		}
		i := s.index(s.next)
		s.ranges = append(s.ranges, nil)
		copy(s.ranges[i+2:], s.ranges[i+1:])
		s.ranges[i+1] = n
		return
	}
	exclude := s.highestInSeq == fs[0].pts
	s.remove(start, end, exclude)
}

func (s *trackStream) potentialNext() Time {
	if s.highestInSeq != NoTime {
		return s.highestInSeq
	}
	if s.newGroup {
		return s.groupStart
	}
	return NoTime
}

// remove is SourceBufferStream::RemoveInternal.
func (s *trackStream) remove(start, end Time, exclude bool) {
	if !s.newGroup && s.next != nil && s.lastTS != NoTime {
		gopEnd := s.highestInSeq
		gopStart := s.next.keyBefore(gopEnd)
		if (!exclude && start == gopEnd || start < gopEnd) && end > gopStart {
			s.next = nil
			s.resetLast()
		}
	}
	for i := 0; i < len(s.ranges); {
		r := s.ranges[i]
		if r.startTS() >= end {
			break
		}
		if n := r.split(end); n != nil {
			s.ranges = append(s.ranges, nil)
			copy(s.ranges[i+2:], s.ranges[i+1:])
			s.ranges[i+1] = n
			if s.next == r {
				if p := s.potentialNext(); p != NoTime && s.belongs(n, p) {
					s.next = n
				}
			}
		}
		if r.truncate(start, exclude) {
			if s.next == r {
				s.next = nil
			}
			s.ranges = append(s.ranges[:i], s.ranges[i+1:]...)
			continue
		}
		if s.next == r {
			if p := s.potentialNext(); !s.belongs(r, p) {
				s.next = s.find(p)
			}
		}
		i++
	}
}

// removeRange is SourceBufferStream::Remove: [start, end) and the frames
// that depend on them, up to the next key frame.
func (s *trackStream) removeRange(start, end, duration Time) {
	stop := duration
	if k := s.keyAfter(end); k != NoTime {
		stop = k
	} else if end < stop {
		stop = end
	}
	s.remove(start, stop, false)
}

func (s *trackStream) keyAfter(ts Time) Time {
	if r := s.find(ts); r != nil {
		return r.nextKey(ts)
	}
	return NoTime
}

// buffered is the stream's buffered ranges, merged as Ranges::Add does.
func (s *trackStream) buffered() [][2]Time {
	var out [][2]Time
	for _, r := range s.ranges {
		out = addRange(out, r.startTS(), r.bufferedEnd())
	}
	return out
}

func addRange(rs [][2]Time, a, b Time) [][2]Time {
	if a >= b {
		return rs
	}
	var out [][2]Time
	for _, r := range rs {
		if r[1] < a || r[0] > b {
			out = append(out, r)
			continue
		}
		a, b = min(a, r[0]), max(b, r[1])
	}
	out = append(out, [2]Time{a, b})
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

func (s *trackStream) bufferedEnd() Time {
	if len(s.ranges) == 0 {
		return 0
	}
	return s.ranges[len(s.ranges)-1].bufferedEnd()
}

func (s *trackStream) highest() Time {
	if len(s.ranges) == 0 {
		return 0
	}
	return s.ranges[len(s.ranges)-1].endTS()
}

func (s *trackStream) size() int {
	n := 0
	for _, r := range s.ranges {
		n += r.size()
	}
	return n
}

// evict is SourceBufferStream::EvictCodedFrames, roughly: it frees whole
// ranges before the playback position, then the oldest frames before it,
// until the new data fits under limit.
func (s *trackStream) evict(at Time, add, limit int) bool {
	size := s.size()
	if size+add <= limit {
		return true
	}
	for len(s.ranges) > 0 && size+add > limit {
		r := s.ranges[0]
		if r.bufferedEnd() <= at {
			size -= r.size()
			if s.next == r {
				s.next = nil
				s.resetLast()
			}
			s.ranges = s.ranges[1:]
			continue
		}
		k := r.keyAt(r.frames[0].pts, true)
		if k < 0 || r.frames[k].pts > at {
			break
		}
		for _, f := range r.frames[:k] {
			size -= len(f.data)
		}
		r.frames = r.frames[k:]
		r.start = NoTime
		r.updateHi()
	}
	return size+add <= limit
}

// mseTrack is FrameProcessor's MseTrackBuffer: one track's state as
// frames are processed, and the stream they go to.
type mseTrack struct {
	kind                 Kind
	stream               *trackStream
	lastDTS, lastDur     Time
	highestPTS           Time
	needRAP              bool
	lastProcessedDTS     Time
	pendingGroupStartPTS Time
	processed            []sbFrame
}

func newMseTrack(k Kind) *mseTrack {
	t := &mseTrack{kind: k, stream: newTrackStream(), lastProcessedDTS: NoTime, pendingGroupStartPTS: NoTime}
	t.reset()
	return t
}

func (t *mseTrack) reset() {
	t.lastDTS, t.lastDur, t.highestPTS = NoTime, NoTime, NoTime
	t.needRAP = true
}

func (t *mseTrack) groupStart(dts, pts Time) {
	t.lastProcessedDTS = dts
	t.pendingGroupStartPTS = pts
	t.stream.groupStarted(pts)
}

func (t *mseTrack) flush() {
	if len(t.processed) == 0 {
		return
	}
	t.stream.appendFrames(t.processed)
	t.processed = nil
}
