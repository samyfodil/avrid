package js

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/panics"
)

// A media element loads a resource over HTTP as Chrome's
// MultiBufferDataSource does: a reader at where the demuxer reads asks the
// resource's MultiBuffer for the 32 KiB blocks ahead of it, which writers,
// each a request of the bytes from a block on, fill; the demuxer reads
// the blocks there, one after the other, as they come. The bytes are kept
// in page memory, as long as the file.

const (
	mediaBlockShift = 15 // kBlockSizeShift
	mediaBlock      = 1 << mediaBlockShift

	// MultiBufferDataSource's buffer sizes.
	minPreload       = 2 << 20
	maxPreload       = 50 << 20
	metadataShift    = 6
	preloadHighExtra = 1 << 20
	defaultBitrate   = 200 * 8 << 10
	maxBitrate       = 20 * 8 << 20
	maxPreloadRate   = 25
	slowPreloadPct   = 10
	sizesEvery       = 32 // kUpdateBufferSizeFrequency
	preloadSeconds   = 10

	// MultiBuffer's reach of a writer to the reader after it and of a
	// reader to the writer after it, in blocks.
	writerReach = 5
	readerReach = 50

	// ResourceMultiBufferDataProvider's retries.
	maxRetries        = 30
	failedRetryDelay  = 250 * time.Millisecond
	retryDelayStep    = 50 * time.Millisecond
	partialRetryDelay = 25 * time.Millisecond

	// urlMappingTimeout is how long UrlData is reused after it was last
	// used (kUrlMappingTimeoutSeconds).
	urlMappingTimeout = 300 * time.Second

	// BufferedDataSourceHostImpl's download history.
	historyWindow   = 10 * time.Second
	historyMax      = 1024
	historyMinBytes = 1000

	// demuxAhead is how far ahead of where the renderer reads the demuxer
	// reads (FFmpegDemuxerStream::HasAvailableCapacity).
	demuxAhead media.Time = 2e6
	// The renderers' buffering: AudioRendererAlgorithm's starting and
	// largest playback threshold, and the frames VideoRendererImpl has
	// decoded before it has enough (limits::kMaxVideoFrames).
	audioStart media.Time = 200e3
	audioMax   media.Time = 3e6
	videoAhead            = 4
)

// Preload is MultiBufferDataSource::Preload.
const (
	preloadNone = iota
	preloadMetadata
	preloadAuto
)

// A span is the interval [a, b).
type span struct{ a, b int64 }

// spans are disjoint spans in order, merged as they touch, as Chrome's
// IntervalMap and Ranges keep them.
type spans []span

func (s *spans) add(a, b int64) {
	if a >= b {
		return
	}
	v := *s
	i := sort.Search(len(v), func(i int) bool { return v[i].b >= a })
	j := i
	for j < len(v) && v[j].a <= b {
		a, b = min(a, v[j].a), max(b, v[j].b)
		j++
	}
	if i == j {
		v = append(v, span{})
		copy(v[i+1:], v[i:])
		v[i] = span{a, b}
	} else {
		v[i] = span{a, b}
		v = append(v[:i+1], v[j:]...)
	}
	*s = v
}

// at is the span that holds x.
func (s spans) at(x int64) (span, bool) {
	i := sort.Search(len(s), func(i int) bool { return s[i].b > x })
	if i < len(s) && s[i].a <= x {
		return s[i], true
	}
	return span{}, false
}

// missing is how much of [a, b) s does not hold.
func (s spans) missing(a, b int64) int64 {
	n := b - a
	for _, v := range s {
		if lo, hi := max(v.a, a), min(v.b, b); hi > lo {
			n -= hi - lo
		}
	}
	return n
}

func (s spans) intersect(o spans) spans {
	var out spans
	for _, x := range s {
		for _, y := range o {
			if lo, hi := max(x.a, y.a), min(x.b, y.b); hi > lo {
				out = append(out, span{lo, hi})
			}
		}
	}
	return out
}

func blockOf(x int64) int64 { return x >> mediaBlockShift }

func blockCeil(x int64) int64 {
	if x > math.MaxInt64-mediaBlock {
		return math.MaxInt64>>mediaBlockShift + 1
	}
	return (x + mediaBlock - 1) >> mediaBlockShift
}

// mediaURL is what the page has of the media resource at a URL in a CORS
// mode: Chrome's UrlData, and the MultiBuffer that holds its bytes.
type mediaURL struct {
	r *Runtime
	// asked is the URL asked for, url the one its data comes from after
	// redirects.
	key, asked, url, cors string
	// kind is the element kind of the reader that last asked for data,
	// which the requests are made for.
	kind string
	// origin is the origin of the first response's URL, which every
	// other's must have without CORS (UrlData::ValidateDataOrigin), and
	// single whether the data has the origin of the URL asked for.
	origin string
	single bool
	length int64
	// rangeOK is whether the server answers range requests.
	rangeOK, failed bool
	typ             string
	arena           pagemem.Arena
	b               []byte
	// present are the blocks there, eos the block that ends the file, -1
	// till its end has come.
	present spans
	eos     int64
	writers []*mediaWriter
	readers []*mediaReader
	// users counts the elements loading from it, read the bytes readers
	// read from it, and used when it was last used.
	users int
	read  int64
	used  time.Duration
	nets  []*mediaNet
}

// Have is how many bytes from off on are there, one after the other.
func (u *mediaURL) Have(off int64) int64 {
	s, ok := u.present.at(blockOf(off))
	if !ok {
		return 0
	}
	end := min(s.b<<mediaBlockShift, int64(len(u.b)))
	if u.length >= 0 {
		end = min(end, u.length)
	}
	return max(end-off, 0)
}

func (u *mediaURL) contains(b int64) bool {
	_, ok := u.present.at(b)
	return ok
}

// nextUnavailable is the first block from b on not there.
func (u *mediaURL) nextUnavailable(b int64) int64 {
	if s, ok := u.present.at(b); ok {
		return s.b
	}
	return b
}

// fullyCached is UrlData::FullyCached.
func (u *mediaURL) fullyCached() bool {
	return u.length >= 0 && u.nextUnavailable(0)<<mediaBlockShift >= u.length
}

// valid is UrlData::Valid: whether a new load may use what is there.
func (u *mediaURL) valid() bool {
	if u.failed || !u.rangeOK && !u.fullyCached() {
		return false
	}
	return u.r.now-u.used < urlMappingTimeout
}

// setLength is UrlData::set_length.
func (u *mediaURL) setLength(n int64) {
	if n >= 0 {
		u.length = n
	}
}

// mediaUnknownReserve is the most memory kept for a file of unknown size,
// whose bytes must not move as it grows.
const mediaUnknownReserve = 64 << 20

// alloc keeps the room for the file's bytes in page memory: its length, or
// for one not known, a reserve its bytes may not outgrow.
func (u *mediaURL) alloc() bool {
	if u.b != nil {
		return true
	}
	mem := u.r.page.Memory()
	_, largest := mem.Room()
	n := u.length
	if n < 0 {
		n = min(mediaUnknownReserve, int64(largest/4))
	}
	if n <= 0 || uint64(n)+pagemem.PageSize > largest || n > math.MaxUint32-pagemem.PageSize {
		return false
	}
	u.arena.Init(mem)
	u.b = mem.Slice(u.arena.AllocUninit(uint32(n), 1), uint32(n))
	return true
}

// free gives back the memory of the bytes, the resource's last user gone.
func (u *mediaURL) free() {
	for _, w := range append([]*mediaWriter(nil), u.writers...) {
		u.kill(w)
	}
	if u.b != nil {
		u.arena.Reset()
		u.b = nil
	}
	u.present, u.eos = nil, -1
}

// addReader is MultiBuffer::AddReader: rd waits at block pos, which a
// writer there or just before it fills, or a new one.
func (u *mediaURL) addReader(pos int64, rd *mediaReader) {
	u.kind = rd.n.kind
	waited := false
	for _, o := range u.readers {
		if o != rd && o.at == pos {
			waited = true
		}
	}
	rd.at = pos
	if !u.containsReader(rd) {
		u.readers = append(u.readers, rd)
	}
	if waited || u.contains(pos) {
		return
	}
	var w *mediaWriter
	if c := u.writerAtOrBefore(pos); c != nil && c.pos > pos-writerReach {
		// No block may be there between the writer and pos, which would
		// stop the writer.
		closest := int64(-1)
		for _, s := range u.present {
			if s.b <= pos {
				closest = s.b - 1
			}
		}
		if c.pos > closest {
			w = c
		}
	}
	if w == nil {
		w = &mediaWriter{u: u, pos: pos, at: pos << mediaBlockShift}
		u.writers = append(u.writers, w)
		w.start()
	}
	w.setDeferred(false)
}

func (u *mediaURL) containsReader(rd *mediaReader) bool {
	for _, o := range u.readers {
		if o == rd {
			return true
		}
	}
	return false
}

func (u *mediaURL) removeReader(rd *mediaReader) { rd.at = -1 }

func (u *mediaURL) dropReader(rd *mediaReader) {
	rd.at = -1
	for i, o := range u.readers {
		if o == rd {
			u.readers = append(u.readers[:i], u.readers[i+1:]...)
			break
		}
	}
}

// writerAtOrBefore is the writer at the last position at or before pos,
// nil if none.
func (u *mediaURL) writerAtOrBefore(pos int64) *mediaWriter {
	var c *mediaWriter
	for _, w := range u.writers {
		if w.pos <= pos && (c == nil || w.pos > c.pos) {
			c = w
		}
	}
	return c
}

// cleanupWriters is MultiBuffer::CleanupWriters: the writers about block
// pos, which a reader left, see whether they are still wanted.
func (u *mediaURL) cleanupWriters(pos int64) {
	var ws []*mediaWriter
	for _, w := range u.writers {
		if w.pos > pos-writerReach && w.pos <= pos+readerReach {
			ws = append(ws, w)
		}
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].pos > ws[j].pos })
	for _, w := range ws {
		if !w.dead {
			u.event(w)
		}
	}
}

// collision is MultiBuffer::ProviderCollision for writer w at block pos.
func (u *mediaURL) collision(pos int64, w *mediaWriter) bool {
	for _, o := range u.writers {
		if o != w && o.pos == pos {
			return true
		}
	}
	return u.rangeOK && u.contains(pos)
}

type writerState int

const (
	writerLoad writerState = iota
	writerDefer
	writerDead
)

// suggest is MultiBuffer::SuggestProviderState for writer w at block pos:
// it loads for a reader just ahead, waits for one just behind, or goes.
func (u *mediaURL) suggest(pos int64, w *mediaWriter) writerState {
	next, prev := int64(math.MaxInt64), int64(math.MinInt64)
	for _, rd := range u.readers {
		if rd.at < 0 {
			continue
		}
		if rd.at >= pos && rd.at < next {
			next = rd.at
		}
		if rd.at <= pos-1 && rd.at > prev {
			prev = rd.at
		}
	}
	nextW, prevW := int64(math.MaxInt64), int64(math.MinInt64)
	for _, o := range u.writers {
		if o == w {
			continue
		}
		if o.pos >= pos+1 && o.pos < nextW {
			nextW = o.pos
		}
		if o.pos <= pos-1 && o.pos > prevW {
			prevW = o.pos
		}
	}
	if next != math.MaxInt64 && (next-pos <= writerReach || !u.rangeOK) && nextW > next {
		return writerLoad
	}
	if prev != math.MinInt64 && (pos-prev <= readerReach || !u.rangeOK) && prevW < prev {
		return writerDefer
	}
	return writerDead
}

// event is MultiBuffer::OnDataProviderEvent: the blocks writer w has
// whole are there, unless another writer has them, and the readers about
// them are told.
func (u *mediaURL) event(w *mediaWriter) {
	start, pos := w.pos, w.pos
	stop := false
	for !stop {
		if u.collision(pos, w) {
			stop = true
			break
		}
		b0 := pos << mediaBlockShift
		switch {
		case w.at >= b0+mediaBlock, w.at > b0 && w.eos:
		case w.eos:
			u.eos = pos
			stop = true
		default:
			goto done
		}
		pos++
	}
done:
	w.pos = pos
	var expanded span
	if pos > start {
		u.present.add(start, pos)
		expanded, _ = u.present.at(start)
		u.notify(expanded, expanded)
	} else {
		u.notify(span{start, start + 1}, span{start, start})
	}
	if stop {
		u.kill(w)
		return
	}
	if w.dead {
		return
	}
	switch u.suggest(w.pos, w) {
	case writerLoad:
		w.setDeferred(false)
	case writerDefer:
		w.setDeferred(true)
	case writerDead:
		u.kill(w)
	}
}

// notify is MultiBuffer::NotifyAvailableRange: the readers waiting in
// blocks observe are told the blocks in got are there.
func (u *mediaURL) notify(observe, got span) {
	var rs []*mediaReader
	for _, rd := range u.readers {
		if rd.at >= observe.a && rd.at < observe.b {
			rs = append(rs, rd)
		}
	}
	for _, rd := range rs {
		rd.available(got)
	}
}

// uncommitted is how many bytes the writer at block b has short of a
// whole block (MultiBuffer::UncommittedBytesAt).
func (u *mediaURL) uncommitted(b int64) int64 {
	for _, w := range u.writers {
		if w.pos == b {
			return w.at - b<<mediaBlockShift
		}
	}
	return 0
}

// kill stops writer w and its request.
func (u *mediaURL) kill(w *mediaWriter) {
	if w.dead {
		return
	}
	w.dead = true
	w.setBusy(false)
	w.timed(false)
	if w.f != nil {
		w.f.cancel()
		w.f = nil
	}
	for i, o := range u.writers {
		if o == w {
			u.writers = append(u.writers[:i], u.writers[i+1:]...)
			break
		}
	}
}

// fail is UrlData::Fail: its loads fail.
func (u *mediaURL) fail() {
	if u.failed {
		return
	}
	u.failed = true
	for _, w := range append([]*mediaWriter(nil), u.writers...) {
		u.kill(w)
	}
	for _, n := range append([]*mediaNet(nil), u.nets...) {
		n.failed()
	}
}

// mediaWriter is a request of the bytes of a resource from a block on,
// as ResourceMultiBufferDataProvider makes it.
type mediaWriter struct {
	u *mediaURL
	// pos is the block it fills next, at the byte its data goes to next,
	// discard how many of the bytes coming are before at.
	pos, at, discard int64
	// first is the URL its request asked for.
	first                     string
	eos, deferred, dead, busy bool
	retries                   int
	f                         *mediaFetch
	// timing is how its request went, for its resource timing entry.
	timing func(whole bool) page.Timing
}

// timed adds the resource timing entry of the writer's request as it
// ends, its body's size if it was read whole.
func (w *mediaWriter) timed(whole bool) {
	if w.timing != nil {
		w.u.r.timed(page.Timed{URL: w.first, Initiator: page.Initiator{Type: w.u.kind}, Timing: w.timing(whole)})
		w.timing = nil
	}
}

// mediaFetch is a writer's request while it is made. Its body comes
// through a pipe the network fills as the bytes come, deferred or not, up
// to its size, and the page drains whole when it reads, as the network
// service fills the data pipe of a URLLoader its renderer reads.
type mediaFetch struct {
	w      *mediaWriter
	cancel context.CancelFunc
	s      *Stream
	err    error
	room   chan struct{}
	mu     sync.Mutex
	// pipe[:n] has come and not been read, end is how the body ended once
	// it did; posted is set while the page is told of them. responded is
	// set once the page has the response, before which it reads none.
	pipe, tmp          []byte
	n                  int
	end                error
	posted, responded  bool
	onResponse, onData func()
}

// mediaPipeSize is the network service's data pipe for a response body
// (GetDataPipeDefaultAllocationSize, kLargerSizeIfPossible).
const mediaPipeSize = 2 << 20

// start is ResourceMultiBufferDataProvider::Start.
func (w *mediaWriter) start() {
	u, r := w.u, w.u.r
	if u.length > 0 && w.at >= u.length {
		r.queueTask(func() {
			if !w.dead {
				w.eos = true
				u.event(w)
			}
		})
		return
	}
	req := &Request{Method: http.MethodGet, URL: u.url, Dest: u.kind, Mode: "no-cors", Credentials: "include", Range: "bytes=" + strconv.FormatInt(w.at, 10) + "-"}
	switch u.cors {
	case "anonymous":
		req.Mode, req.Credentials = "cors", "same-origin"
	case "use-credentials":
		req.Mode, req.Credentials = "cors", "include"
	}
	r.client(req)
	req.Isolation = r.isolation()
	w.first = req.URL
	ctx, cancel := context.WithCancel(context.Background())
	f := &mediaFetch{w: w, cancel: cancel, room: make(chan struct{}, 1)}
	f.onResponse, f.onData = f.response, f.data
	w.f = f
	w.setBusy(!w.deferred)
	stream := r.opt.Stream
	panics.Go(func() { f.run(ctx, r, stream, req) }, r.failLater)
}

// run makes the request, on a goroutine of its own, and fills the pipe
// with the body as it comes, waiting while the pipe is full.
func (f *mediaFetch) run(ctx context.Context, r *Runtime, stream func(context.Context, *Request) (*Stream, error), req *Request) {
	defer f.cancel()
	f.err = panics.Try(func() (err error) {
		f.s, err = stream(ctx, req)
		return err
	})
	if f.err != nil {
		r.toMail(f.onResponse)
		return
	}
	defer f.s.Body.Close()
	size := int64(mediaPipeSize)
	if v, err := strconv.ParseInt(f.s.Header.Get("Content-Length"), 10, 64); err == nil && v >= 0 && v < size {
		size = max(v, 1)
	}
	f.pipe, f.tmp = make([]byte, size), make([]byte, min(size, 64<<10))
	r.toMail(f.onResponse)
	for {
		f.mu.Lock()
		room := len(f.pipe) - f.n
		f.mu.Unlock()
		if room == 0 {
			select {
			case <-f.room:
				continue
			case <-ctx.Done():
				return
			}
		}
		k, err := f.s.Body.Read(f.tmp[:min(room, len(f.tmp))])
		if ctx.Err() != nil {
			return
		}
		if k == 0 && err == nil {
			continue
		}
		f.mu.Lock()
		f.n += copy(f.pipe[f.n:], f.tmp[:k])
		f.end = err
		post := !f.posted
		f.posted = true
		f.mu.Unlock()
		if post {
			r.toMail(f.onData)
		}
		if err != nil {
			return
		}
	}
}

func (f *mediaFetch) live() bool { return f.w.f == f && !f.w.dead }

func (f *mediaFetch) response() {
	if !f.live() {
		if f.s != nil {
			f.cancel()
		}
		return
	}
	w := f.w
	if f.err != nil {
		LogBlocked(w.u.r.opt.Console, f.err)
		if ff := (*FailedFetch)(nil); errors.As(f.err, &ff) {
			w.u.r.timed(page.Timed{URL: w.first, Initiator: page.Initiator{Type: w.u.kind}, Timing: ff.Timing})
		}
		w.didFail()
		return
	}
	w.timing = f.s.Timing
	f.responded = true
	w.response(f.s)
	if f.live() {
		f.later()
	}
}

// data reads what is in the pipe, unless the writer is deferred, and then
// how the body ended, unless that deferred it: the end of a load comes
// after its body, and a deferred loader is told of neither.
func (f *mediaFetch) data() {
	f.mu.Lock()
	f.posted = false
	n := f.n
	f.mu.Unlock()
	if !f.responded || !f.live() || f.w.deferred {
		return
	}
	w := f.w
	if n > 0 {
		w.received(f.pipe[:n])
		f.mu.Lock()
		f.n = copy(f.pipe, f.pipe[n:f.n])
		f.mu.Unlock()
		select {
		case f.room <- struct{}{}:
		default:
		}
		if !f.live() || w.deferred {
			return
		}
	}
	f.mu.Lock()
	n, end := f.n, f.end
	f.mu.Unlock()
	switch {
	case n > 0:
		f.later()
	case end == io.EOF:
		w.finished()
	case end != nil:
		w.didFail()
	}
}

// later has the page read the pipe in a task to come.
func (f *mediaFetch) later() {
	f.mu.Lock()
	post := !f.posted
	f.posted = true
	f.mu.Unlock()
	if post {
		f.w.u.r.queueTask(f.onData)
	}
}

// setDeferred is ResourceMultiBufferDataProvider::SetDeferred: a deferred
// writer reads no more of its response until it is not.
func (w *mediaWriter) setDeferred(d bool) {
	w.deferred = d
	if w.f == nil {
		return
	}
	w.setBusy(!d)
	if !d {
		w.f.later()
	}
}

// setBusy counts the writer as a fetch of the page's while it loads.
func (w *mediaWriter) setBusy(b bool) {
	if b == w.busy {
		return
	}
	w.busy = b
	if b {
		w.u.r.inflight++
	} else {
		w.u.r.inflight--
	}
}

// response is ResourceMultiBufferDataProvider::DidReceiveResponse.
func (w *mediaWriter) response(s *Stream) {
	u := w.u
	if s.URL != "" && s.URL != w.first && u.cors == "" && webOrigin(s.URL) != webOrigin(w.first) {
		// WillFollowRedirect lets a request without CORS go to another
		// origin only while nothing of the resource is there.
		if len(u.present) > 0 || w.at > w.pos<<mediaBlockShift {
			u.fail()
			return
		}
	}
	status := s.Status
	if status == 0 {
		status = http.StatusOK
	}
	length := int64(-1)
	if v, err := strconv.ParseInt(s.Header.Get("Content-Length"), 10, 64); err == nil && v >= 0 {
		length = v
	}
	eof := false
	if strings.Contains(s.Header.Get("Accept-Ranges"), "bytes") {
		u.rangeOK = true
	}
	switch {
	case status == http.StatusPartialContent && w.partial(s.Header.Get("Content-Range")):
		u.rangeOK = true
	case status == http.StatusOK:
		u.setLength(length)
		w.discard = w.at
	case status == http.StatusRequestedRangeNotSatisfiable:
		eof = true
	default:
		u.fail()
		return
	}
	if u.typ == "" {
		u.typ = cmpOr(s.Type, "basic")
	}
	at := cmpOr(s.URL, w.first)
	if u.origin == "" {
		u.origin = webOrigin(at)
		u.single = u.origin == webOrigin(u.asked)
	} else if u.cors == "" && webOrigin(at) != u.origin {
		u.fail()
		return
	}
	if at != u.url {
		u.url = at
	}
	if !u.alloc() {
		u.fail()
		return
	}
	u.r.mediaIndexed(u)
	if eof {
		w.eos = true
		u.event(w)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// partial is VerifyPartialResponse: whether a 206's Content-Range starts
// at or before the bytes asked for and reaches them.
func (w *mediaWriter) partial(cr string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(cr), "bytes ")
	if !ok {
		return false
	}
	rng, size, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	a, b, ok := strings.Cut(rng, "-")
	if !ok {
		return false
	}
	first, err1 := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	last, err2 := strconv.ParseInt(strings.TrimSpace(b), 10, 64)
	if err1 != nil || err2 != nil || first < 0 || last < first {
		return false
	}
	instance := int64(-1)
	if size = strings.TrimSpace(size); size != "*" {
		v, err := strconv.ParseInt(size, 10, 64)
		if err != nil || v <= last {
			return false
		}
		instance = v
	}
	if w.u.length < 0 {
		w.u.setLength(instance)
	}
	if first > w.at || last+1 < w.at {
		return false
	}
	w.discard = w.at - first
	return true
}

// received is ResourceMultiBufferDataProvider::DidReceiveData.
func (w *mediaWriter) received(b []byte) {
	if w.discard > 0 {
		k := min(w.discard, int64(len(b)))
		b, w.discard = b[k:], w.discard-k
		if len(b) == 0 {
			return
		}
	}
	w.retries = 0
	u := w.u
	if w.at+int64(len(b)) > int64(len(u.b)) {
		if u.length >= 0 {
			b = b[:max(int64(len(u.b))-w.at, 0)]
		} else {
			u.fail()
			return
		}
	}
	copy(u.b[w.at:], b)
	w.at += int64(len(b))
	u.event(w)
}

// finished is ResourceMultiBufferDataProvider::DidFinishLoading.
func (w *mediaWriter) finished() {
	u := w.u
	w.f = nil
	w.setBusy(false)
	w.timed(true)
	if u.length >= 0 && w.at < u.length {
		if w.retries < maxRetries {
			w.retries++
			w.retry(partialRetryDelay)
			return
		}
		u.fail()
		return
	}
	u.setLength(w.at)
	for _, n := range u.nets {
		if n.p != nil {
			n.p.SetSize(u.length)
		}
	}
	w.eos = true
	u.r.mediaIndexed(u)
	u.event(w)
}

// didFail is ResourceMultiBufferDataProvider::DidFail: a request that
// failed past the first block is made again, a while later.
func (w *mediaWriter) didFail() {
	w.f = nil
	w.setBusy(false)
	w.timed(false)
	if w.retries < maxRetries && w.pos != 0 {
		w.retries++
		w.retry(failedRetryDelay + retryDelayStep*time.Duration(w.retries))
		return
	}
	w.u.fail()
}

func (w *mediaWriter) retry(d time.Duration) {
	w.u.r.queueTaskIn(d, func() {
		if !w.dead {
			w.start()
		}
	})
}

// mediaReader is a MultiBufferReader: where its data source reads, and
// the blocks ahead of it it has loaded.
type mediaReader struct {
	u *mediaURL
	n *mediaNet
	// pos is the byte it reads at and end the file's end, as far as it
	// knows; preloadPos the block it loads next, at the one it waits at
	// in its MultiBuffer, -1 for none.
	pos, end, preloadPos, at int64
	high, low                int64
	loading                  bool
}

func (n *mediaNet) newReader(pos int64) *mediaReader {
	rd := &mediaReader{u: n.u, n: n, pos: pos, end: math.MaxInt64, preloadPos: -1, at: -1}
	if n.u.length >= 0 && n.u.eos >= 0 {
		rd.end = n.u.length
	}
	n.rd = rd
	n.updateBufferSizes()
	return rd
}

// seek is MultiBufferReader::Seek.
func (rd *mediaReader) seek(pos int64) {
	if pos == rd.pos {
		return
	}
	rd.u.removeReader(rd)
	old := rd.preloadPos
	rd.preloadPos = blockOf(pos)
	rd.pos = pos
	rd.update()
	rd.u.cleanupWriters(old)
}

func (rd *mediaReader) setPreload(high, low int64) {
	rd.high, rd.low = high, low
	rd.update()
}

// update is MultiBufferReader::UpdateInternalState: the reader loads the
// blocks ahead of it up to its preload, more once it started than it
// starts again at.
func (rd *mediaReader) update() {
	eff := rd.low
	if rd.loading {
		eff = rd.high
	}
	rd.loading = false
	if rd.preloadPos == -1 {
		rd.preloadPos = blockOf(rd.pos)
	}
	u := rd.u
	u.removeReader(rd)
	rd.preloadPos = u.nextUnavailable(rd.preloadPos)
	rd.updateEnd(rd.preloadPos)
	limit := rd.pos + max(eff, 1)
	if limit < rd.pos {
		limit = math.MaxInt64
	}
	maxPreload := blockCeil(min(rd.end, limit))
	if rd.preloadPos < blockCeil(rd.end) {
		if rd.preloadPos < maxPreload {
			rd.loading = true
			u.addReader(rd.preloadPos, rd)
		} else if u.contains(rd.preloadPos - 1) {
			rd.preloadPos--
			u.addReader(rd.preloadPos, rd)
		}
	}
}

func (rd *mediaReader) updateEnd(p int64) {
	if rd.u.eos >= 0 && p-1 == rd.u.eos {
		rd.end = min(rd.end, p<<mediaBlockShift)
	}
}

// available is MultiBufferReader::NotifyAvailableRange.
func (rd *mediaReader) available(got span) {
	if got.b > got.a {
		rd.updateEnd(got.b)
	}
	rd.update()
	rd.n.progressLater(got.a<<mediaBlockShift, got.b<<mediaBlockShift+rd.u.uncommitted(got.b))
}
