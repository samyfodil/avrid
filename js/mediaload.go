package js

import (
	"math"
	"strings"
	"time"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/audio"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// mediaNet is a media element's load of a resource over HTTP: Chrome's
// MultiBufferDataSource with its reader, the BufferedDataSourceHostImpl it
// tells of the bytes there, and the pipeline that demuxes them, which
// tells the element of its metadata and of whether its renderers have
// enough to play.
type mediaNet struct {
	r    *Runtime
	id   int
	kind string
	u    *mediaURL
	rd   *mediaReader
	fire wjs.Value
	// The data source: its preload, whether it drops its reader once it
	// defers, whether the media played, whether it loads, has started and
	// streams (has no ranges or no length), whether the demuxer waits for
	// bytes, and its playback rate and bitrate.
	preload                                            int
	cancelOnDefer, played, loading, started, streaming bool
	starved, stopped, dead, seeking                    bool
	rate                                               float64
	bitrate                                            int64
	countdown                                          int
	total                                              int64
	bytes                                              spans
	progressed                                         bool
	history                                            []mediaSample
	notes                                              spans
	noted, timed, pumping, again, met, enough, playing bool
	pumpTask, noteTask, timerTask                      func()
	p                                                  *media.Progressive
	readAt                                             int64
	audio, video                                       int
	ranges                                             [2]spans
	last                                               [2]media.Time
	seen, gen, seeks                                   int
	threshold, pos, dur                                media.Time
	speed                                              float64
	since, due                                         time.Duration
	// ea is the audio renderer, which takes the audio track's frames as
	// they are demuxed, FFmpegDemuxerStream's reads: it has those of the
	// demuxer's stretch aGen up to aSeen, and was told whether more follow,
	// aMore; aFrom is where it last seeked to, and ticking whether the
	// pipeline has it tick (RendererImpl::time_ticking_).
	ea             *elementAudio
	aGen, aSeen    int
	aMore, ticking bool
	aFrom          media.Time
}

// mediaSample is an entry of the download history: the bytes downloaded
// by a time.
type mediaSample struct {
	at    time.Duration
	bytes int64
}

// mediaCanStream is whether an element loads url as it arrives, not whole:
// a URL on the web the page fetches itself, as a document a service
// worker does not control does.
func (r *Runtime) mediaCanStream(url string) bool {
	return r.opt.Stream != nil && r.opt.Clock && (strings.HasPrefix(url, "http:") || strings.HasPrefix(url, "https:")) &&
		(r.sw == nil || r.sw.ctl == nil)
}

// mediaURLFor is UrlIndex::GetByUrl: what the page has of url in CORS
// mode cors, if it may be used, or else a new one.
func (r *Runtime) mediaURLFor(url, cors string) *mediaURL {
	key := cors + " " + url
	for k, u := range r.mediaURLs {
		if u.users == 0 && (u.failed || r.now-u.used >= urlMappingTimeout) {
			u.free()
			delete(r.mediaURLs, k)
		}
	}
	if u := r.mediaURLs[key]; u != nil && u.valid() {
		return u
	}
	return &mediaURL{r: r, key: key, asked: url, url: url, cors: cors, length: -1, eos: -1, single: true}
}

// mediaIndexed is UrlIndex::TryInsert: u is what later loads of its URL
// use, if it may be and has more than what was.
func (r *Runtime) mediaIndexed(u *mediaURL) {
	o := r.mediaURLs[u.key]
	if o == u || !u.valid() {
		return
	}
	if o != nil && o.valid() && o.nextUnavailable(0) >= u.nextUnavailable(0) {
		return
	}
	if o != nil && o.users == 0 {
		o.free()
	}
	if r.mediaURLs == nil {
		r.mediaURLs = map[string]*mediaURL{}
	}
	r.mediaURLs[u.key] = u
}

// mediaOpen starts an element's load of url over HTTP.
func (r *Runtime) mediaOpen(url, cors, kind string, preload int, fire wjs.Value) int {
	r.mediaID++
	n := &mediaNet{r: r, id: r.mediaID, kind: kind, fire: fire, preload: preload, total: -1, audio: -1, video: -1,
		threshold: audioStart, dur: media.NoTime}
	n.last = [2]media.Time{media.NoTime, media.NoTime}
	n.pumpTask, n.noteTask, n.timerTask = n.pump, n.takeNotes, n.onTimer
	u := r.mediaURLFor(url, cors)
	n.u = u
	u.users++
	u.used = r.now
	u.nets = append(u.nets, n)
	if r.mediaNets == nil {
		r.mediaNets = map[int]*mediaNet{}
	}
	r.mediaNets[n.id] = n
	u.kind = kind
	n.newReader(0)
	if u.Have(0) > 0 || u.failed {
		r.queueTask(n.noteTask)
		n.noted = true
	}
	return n.id
}

// stop is MultiBufferDataSource::Stop: the element is done with the load.
func (n *mediaNet) stop() {
	if n.stopped {
		return
	}
	n.stopped = true
	n.dropReader()
	if e := n.renderer(); e != nil {
		// Its frames are the bytes the resource lets go.
		e.Stop()
		n.ea = nil
	}
	u := n.u
	u.users--
	u.used = n.r.now
	for i, o := range u.nets {
		if o == n {
			u.nets = append(u.nets[:i], u.nets[i+1:]...)
			break
		}
	}
	if u.users == 0 && (n.r.mediaURLs[u.key] != u || !u.valid()) {
		u.free()
		if n.r.mediaURLs[u.key] == u {
			delete(n.r.mediaURLs, u.key)
		}
	}
	delete(n.r.mediaNets, n.id)
}

// mediaNetClose stops the page's loads as it closes.
func (r *Runtime) mediaNetClose() {
	for _, n := range r.mediaNets {
		n.stop()
	}
	for _, u := range r.mediaURLs {
		u.free()
	}
	r.mediaNets, r.mediaURLs = nil, nil
}

func (n *mediaNet) dropReader() {
	rd := n.rd
	if rd == nil {
		return
	}
	n.rd = nil
	pos := rd.preloadPos
	n.u.dropReader(rd)
	n.u.cleanupWriters(pos)
}

func (n *mediaNet) send(kind string, a any) {
	if n.stopped {
		return
	}
	n.r.call(n.fire, n.r.val(kind), n.r.val(a))
}

// failed is a failure of the resource's load: before the data source
// started, the element's network error; after, a read error of the
// pipeline's.
func (n *mediaNet) failed() {
	if n.dead || n.stopped {
		return
	}
	n.dead = true
	n.dropReader()
	if n.met {
		n.send("error", "read")
	} else {
		n.send("error", "network")
	}
}

// progressLater is the progress callback a reader posts as blocks come.
func (n *mediaNet) progressLater(a, b int64) {
	n.notes = append(n.notes, span{a, b})
	if !n.noted {
		n.noted = true
		n.r.queueTask(n.noteTask)
	}
}

// takeNotes runs what a reader posts as blocks come: the start and the
// reads that waited for them, then MultiBufferDataSource::ProgressCallback
// for each.
func (n *mediaNet) takeNotes() {
	n.noted = false
	if !n.started && (n.u.Have(0) > 0 || n.u.failed) {
		n.start()
	}
	n.pump()
	for i := 0; i < len(n.notes); i++ {
		if n.stopped {
			return
		}
		s := n.notes[i]
		if s.b > s.a {
			n.addBytes(s.a, s.b)
		}
		if n.countdown > 0 {
			n.countdown--
		} else {
			n.updateBufferSizes()
		}
		n.updateLoading(false)
	}
	n.notes = n.notes[:0]
}

// start is MultiBufferDataSource::StartCallback, once the first block is
// there: the demuxer opens the file.
func (n *mediaNet) start() {
	n.started = true
	u := n.u
	if u.failed || u.Have(0) == 0 {
		n.failed()
		return
	}
	n.total = u.length
	n.streaming = n.total < 0 || !u.rangeOK
	if n.streaming && n.preload == preloadAuto {
		// WebMediaPlayerImpl::MultiBufferDataSourceInitialized preloads no
		// more of a stream than its metadata.
		n.preload = preloadMetadata
	}
	n.updateBufferSizes()
	n.updateLoading(true)
	// The data source posts its initialization; the demuxer opens the file
	// after.
	n.r.queueTask(func() {
		if !n.stopped && !n.dead {
			n.p = media.NewProgressive(u.b, u.length)
			n.pump()
		}
	})
}

// updateLoading is UpdateLoadingState_Locked: the element is told whether
// its data source loads, which drops its reader as it stops if it was
// asked to.
func (n *mediaNet) updateLoading(force bool) {
	is := n.rd != nil && n.rd.loading
	if !force && is == n.loading {
		return
	}
	loading := is || force
	if !loading && n.cancelOnDefer {
		if n.starved {
			return
		}
		n.dropReader()
	}
	n.loading = loading
	n.send("net", loading)
}

// updateBufferSizes is MultiBufferDataSource::UpdateBufferSizes.
func (n *mediaNet) updateBufferSizes() {
	rd := n.rd
	if rd == nil {
		return
	}
	n.countdown = sizesEvery
	bitrate := min(max(n.bitrate, 0), maxBitrate)
	if bitrate == 0 {
		bitrate = defaultBitrate
	}
	rate := min(max(n.rate, 1), maxPreloadRate)
	bps := int64(float64(bitrate) / 8 * rate)
	preload := min(max(preloadSeconds*bps, minPreload), maxPreload)
	preload += min(preload, n.u.read*slowPreloadPct/100)
	high := preload + preloadHighExtra
	if n.preload == preloadMetadata {
		high >>= metadataShift
		preload >>= metadataShift
	}
	rd.setPreload(high, preload)
}

// addBytes is BufferedDataSourceHostImpl::AddBufferedByteRange, which
// tells the player of the progress (WebMediaPlayerImpl::OnProgress).
func (n *mediaNet) addBytes(a, b int64) {
	added := n.bytes.missing(a, b)
	if added > 0 {
		n.progressed = true
	}
	n.bytes.add(a, b)
	now := n.r.now
	var sum int64
	if k := len(n.history); k > 0 {
		sum = n.history[k-1].bytes
	}
	sum += added
	if k := len(n.history); k > 1 && n.history[k-1].bytes-n.history[k-2].bytes < historyMinBytes {
		n.history[k-1] = mediaSample{now, sum}
	} else {
		n.history = append(n.history, mediaSample{now, sum})
	}
	for len(n.history) > historyMax || n.history[len(n.history)-1].at-n.history[0].at > historyWindow {
		n.history = n.history[1:]
	}
	n.send("progress", nil)
}

// downloadRate is BufferedDataSourceHostImpl::DownloadRate, in bytes a
// second: the slowest over the history's start, none till it has five.
func (n *mediaNet) downloadRate() float64 {
	h := n.history
	if len(h) < 5 {
		return 0
	}
	rate := math.Inf(1)
	for i := 0; i < min(20, len(h)-3); i++ {
		d := n.r.now - h[i].at
		if d <= 0 {
			continue
		}
		rate = min(rate, float64(h[len(h)-1].bytes-h[i].bytes)/d.Seconds())
	}
	if math.IsInf(rate, 1) {
		return 0
	}
	return rate
}

// canPlayThrough is BufferedDataSourceHostImpl::CanPlayThrough: whether
// the bytes still to come come before playback from t at rate needs them.
func (n *mediaNet) canPlayThrough(t, rate float64) bool {
	if n.p == nil || n.total <= 0 || n.p.Duration == media.NoTime || n.p.Duration <= 0 {
		return false
	}
	d := n.p.Duration.Seconds()
	if t > d {
		return true
	}
	at := max(int64(float64(n.total)*(t/d)), 0)
	left := n.bytes.missing(min(at, n.total), n.total)
	if left == 0 {
		return true
	}
	r := n.downloadRate()
	if r <= 0 {
		return false
	}
	return float64(left)/r < (d-t)/rate
}

// didProgress is WebMediaPlayerImpl::DidLoadingProgress.
func (n *mediaNet) didProgress() bool {
	p := n.progressed
	n.progressed = false
	return p
}

// stopPreloading is MultiBufferDataSource::StopPreloading: the reader is
// dropped once it stops loading.
func (n *mediaNet) stopPreloading() {
	if n.rd == nil {
		return
	}
	n.cancelOnDefer = true
	if !n.loading && !n.starved {
		n.dropReader()
	}
}

// playbackRate is MultiBufferDataSource::OnMediaPlaybackRateChanged.
func (n *mediaNet) playbackRate(rate float64) {
	if rate < 0 || rate == n.rate {
		return
	}
	n.rate = rate
	n.cancelOnDefer = false
	n.updateBufferSizes()
}

// isPlaying is MultiBufferDataSource::OnMediaIsPlaying.
func (n *mediaNet) isPlaying() {
	n.cancelOnDefer = false
	if n.played {
		return
	}
	n.played = true
	n.preload = preloadAuto
	n.updateBufferSizes()
}

func (n *mediaNet) pumpLater() {
	n.r.queueTask(n.pumpTask)
}

// pump has the pipeline go on with the bytes there: the demuxer reads on
// as far as its streams' capacity, the renderers buffer or underflow.
func (n *mediaNet) pump() {
	if n.pumping {
		n.again = true
		return
	}
	n.pumping = true
	defer func() { n.pumping = false }()
	for {
		n.again = false
		n.step()
		if !n.again || n.stopped {
			return
		}
	}
}

func (n *mediaNet) step() {
	if n.stopped || n.dead || !n.started || n.p == nil || n.seeking {
		return
	}
	p := n.p
	// The renderers have their thresholds, and say so, before the demuxer
	// reads on to its streams' capacity.
	short := n.met && !n.enough
	until := n.now() + demuxAhead + n.thresh()
	if short {
		until = n.now() + n.thresh()
	}
	pos, starved := p.Demux(n.u, until)
	n.feed()
	if short && !starved && pos >= 0 {
		if enough, _ := n.have(n.now()); !enough {
			short = false
			pos, starved = p.Demux(n.u, n.now()+demuxAhead+n.thresh())
			n.feed()
		}
	}
	n.starved = starved
	n.scan()
	if p.Err != nil {
		n.dead = true
		n.dropReader()
		if n.met {
			n.send("error", "read")
		} else {
			n.send("error", "format")
		}
		return
	}
	if pos >= 0 && (starved || pos != n.readAt) {
		n.read(pos)
	}
	if n.stopped || n.dead {
		return
	}
	if p.Ready && !n.met {
		n.metadata()
		if n.stopped || n.dead {
			return
		}
		n.again = true
	}
	if !n.met {
		return
	}
	if d := p.Duration; d != n.dur && d != media.NoTime {
		n.dur = d
		n.send("duration", d.Seconds())
	}
	n.buffering()
	if short && n.enough {
		n.again = true
	}
}

// read is MultiBufferDataSource::ReadTask's for a read at pos: a reader
// there, a new one if the last was dropped.
func (n *mediaNet) read(pos int64) {
	if pos > n.readAt {
		n.u.read += pos - n.readAt
	}
	n.readAt = pos
	if n.rd == nil {
		n.newReader(pos)
	}
	n.rd.seek(pos)
	n.updateLoading(false)
}

// scan adds the demuxer's buffered ranges the frames demuxed make, for
// each stream from one frame's time to the next's
// (FFmpegDemuxerStream::EnqueuePacket).
func (n *mediaNet) scan() {
	p := n.p
	if p.Gen != n.gen {
		n.gen, n.seen = p.Gen, 0
		n.last = [2]media.Time{media.NoTime, media.NoTime}
	}
	n.seen = min(n.seen, len(p.Frames))
	for ; n.seen < len(p.Frames); n.seen++ {
		f := &p.Frames[n.seen]
		k := -1
		switch {
		case f.Track == n.audio:
			k = 0
		case f.Track == n.video:
			k = 1
		}
		if k < 0 || f.PTS == media.NoTime {
			continue
		}
		if l := n.last[k]; l != media.NoTime && l < f.PTS && f.PTS >= 0 {
			n.ranges[k].add(int64(l), int64(f.PTS))
			n.progressed = true
		}
		n.last[k] = f.PTS
	}
}

// metadata is the pipeline's metadata: the element is told of its
// streams, as mediaLoaded does of a file fetched whole.
func (n *mediaNet) metadata() {
	n.met = true
	r, f := n.r, &n.p.File
	w, h := 0, 0
	for i, t := range f.Tracks {
		if !t.Codec.Plays() && !video.PlaysOn(&t, r.page.HWVideo()) {
			continue
		}
		switch {
		case t.Kind == media.Audio && n.audio < 0:
			n.audio = i
		case t.Kind == media.Video && n.video < 0:
			n.video, w, h = i, t.Width, t.Height
		}
	}
	if n.audio < 0 && n.video < 0 {
		n.dead = true
		n.dropReader()
		n.send("error", "streams")
		return
	}
	n.seen = 0
	n.last = [2]media.Time{media.NoTime, media.NoTime}
	n.scan()
	dur := math.Inf(1)
	if f.Duration != media.NoTime {
		dur = f.Duration.Seconds()
		n.dur = f.Duration
		// FFmpegDemuxer's bitrate: the file's bits over its duration.
		if n.total > 0 && f.Duration > 0 {
			n.bitrate = int64(float64(n.total) * 8 / dur)
		}
	}
	n.updateBufferSizes()
	if r.media == nil {
		r.media = map[int]*mediaFile{}
	}
	r.media[n.id] = &mediaFile{f: f, opaque: n.opaque(), track: n.video, shown: -1, net: n}
	r.hadVideo = r.hadVideo || n.video >= 0
	n.send("meta", []any{dur, w, h, n.audio >= 0, n.video >= 0, n.opaque(), n.streaming})
}

// opaque is whether the media came from another origin without CORS
// (WebMediaPlayerImpl::WouldTaintOrigin).
func (n *mediaNet) opaque() bool {
	return n.u.typ == "opaque" || n.u.cors == "" && !n.u.single
}

// now is where playback is: the audio renderer's time, where it plays.
func (n *mediaNet) now() media.Time {
	if !n.playing {
		return n.pos
	}
	if e := n.renderer(); e != nil {
		return media.Time(e.CurrentMediaTime() / time.Microsecond)
	}
	return n.pos + media.Time(float64((n.r.now-n.since)/time.Microsecond)*n.speed)
}

// renderer is the audio renderer, nil if there is none.
func (n *mediaNet) renderer() *audio.ElementRenderer {
	if n.ea == nil {
		return nil
	}
	return n.ea.e
}

// thresh is how much audio the audio renderer needs to have enough.
func (n *mediaNet) thresh() media.Time {
	if e := n.renderer(); e != nil {
		return media.Time(e.PlaybackThreshold() / time.Microsecond)
	}
	return n.threshold
}

// listen has ea, the renderer of the audio track made from the frames
// demuxed so far, play the frames as they are demuxed; it ticks once the
// renderers have enough.
func (n *mediaNet) listen(ea *elementAudio) {
	n.ea, n.aGen, n.aSeen, n.aMore, n.ticking, n.aFrom = ea, n.p.Gen, len(n.p.Frames), !n.p.Done, false, 0
	ea.e.SetBufferingNotify(func() {
		// AudioRendererImpl::SetBufferingState_Locked posts the change to
		// the pipeline.
		task := func() {
			if n.ea == ea && !n.stopped {
				n.pump()
			}
		}
		if !ea.fake {
			n.r.toMail(task)
		} else if n.pumping {
			n.again = true
		} else {
			n.r.queueTask(task)
		}
	})
	n.pumpLater()
}

// feed gives the audio renderer the frames demuxed since it last had
// any; a demuxer that started again where a seek had it read from gives
// them from there.
func (n *mediaNet) feed() {
	e := n.renderer()
	if e == nil {
		return
	}
	p := n.p
	switch {
	case n.aGen != p.Gen:
		if n.ticking {
			e.StopTicking()
			n.ticking, n.enough = false, false
		}
		n.aGen, n.aSeen, n.aMore = p.Gen, len(p.Frames), !p.Done
		e.SeekStream(time.Duration(n.aFrom)*time.Microsecond, p.Frames, n.aMore)
	case n.aSeen < len(p.Frames) || n.aMore != !p.Done:
		e.Append(p.Frames[n.aSeen:], !p.Done)
		n.aSeen, n.aMore = len(p.Frames), !p.Done
	}
}

// have is whether the renderers have enough to play from t, and where
// what they have runs out, math.MaxInt64 once the streams' ends are
// demuxed.
func (n *mediaNet) have(t media.Time) (bool, media.Time) {
	enough, end := true, media.Time(math.MaxInt64)
	if e := n.renderer(); e != nil {
		// The audio renderer says itself, and underflows as it plays out.
		enough = e.HaveEnough()
	} else if n.audio >= 0 {
		e, _ := n.p.Through(n.audio, t)
		if e == media.NoTime {
			e = t
		}
		if e != math.MaxInt64 && e-t < n.threshold {
			enough = false
		}
		end = min(end, e)
	}
	if n.video >= 0 {
		e, ahead := n.p.Through(n.video, t)
		if e == media.NoTime {
			e = t
		}
		if e != math.MaxInt64 && ahead < videoAhead {
			enough = false
		}
		end = min(end, e)
	}
	return enough, end
}

// buffering is the renderers' buffering state: they have enough once
// their streams hold their thresholds, and underflow as playback reaches
// the end of what they have.
func (n *mediaNet) buffering() {
	t := n.now()
	enough, end := n.have(t)
	e := n.renderer()
	switch {
	case !n.enough && enough:
		n.enough = true
		// RendererImpl::StartPlayback.
		if e != nil && !n.ticking {
			n.ticking = true
			e.StartTicking()
		}
		n.send("buffer", []any{true, 0})
	case n.enough && (e != nil && !e.HaveEnough() || n.playing && end != math.MaxInt64 && t >= end):
		n.enough = false
		switch {
		case e != nil:
			// RendererImpl::PausePlayback: time stops where the audio
			// renderer's clock is.
			if n.ticking {
				n.ticking = false
				e.StopTicking()
			}
			end = n.now()
		case n.audio >= 0:
			n.threshold = min(2*n.threshold, audioMax)
		}
		n.pos, n.playing = end, false
		n.send("buffer", []any{false, end.Seconds()})
		return
	}
	n.timed = false
	if !n.playing || n.speed <= 0 {
		return
	}
	next := media.Time(math.MaxInt64)
	if n.enough && end != math.MaxInt64 {
		next = end
	}
	if !n.starved && !n.p.Done {
		// The demuxer reads on as the streams' queues drain.
		ahead := media.Time(math.MaxInt64)
		for _, ti := range [2]int{n.audio, n.video} {
			if ti >= 0 {
				if e, _ := n.p.Through(ti, 0); e != media.NoTime {
					ahead = min(ahead, e)
				}
			}
		}
		if ahead != math.MaxInt64 {
			next = min(next, max(ahead-demuxAhead-n.threshold, t+10e3))
		}
	}
	if next == math.MaxInt64 {
		return
	}
	d := time.Duration(float64(next-t)/n.speed) * time.Microsecond
	n.timed, n.due = true, n.r.now+d
	n.r.queueTaskIn(d, n.timerTask)
}

func (n *mediaNet) onTimer() {
	if n.timed && n.r.now >= n.due {
		n.timed = false
		n.pump()
	}
}

// clock is where the element's playback is, and whether and how fast it
// moves on.
func (n *mediaNet) clock(pos media.Time, rate float64, playing bool) {
	n.pos, n.since, n.speed = pos, n.r.now, rate
	n.playing = playing && rate > 0
	n.pumpLater()
}

// seek is the pipeline's seek to t: the demuxer reads from there, and the
// renderers have nothing till they have enough there. It runs in a task
// queued after the element's seeking event, as the pipeline seeks on the
// media thread and posts its end: a step queued before does nothing.
func (n *mediaNet) seek(t media.Time) {
	n.pos, n.playing, n.enough = t, false, false
	if n.p != nil {
		n.p.Seek(t)
	}
	if e := n.renderer(); e != nil {
		// RendererImpl::Flush and StartPlayingFrom.
		if n.ticking {
			n.ticking = false
			e.StopTicking()
		}
		p := n.p
		n.aGen, n.aSeen, n.aMore, n.aFrom = p.Gen, len(p.Frames), !p.Done, t
		e.SeekStream(time.Duration(t)*time.Microsecond, p.Frames, n.aMore)
	}
	n.seeking = true
	n.seeks++
	s := n.seeks
	n.r.queueTask(func() {
		if n.seeks == s {
			n.seeking = false
			n.pump()
		}
	})
}

// buffered is WebMediaPlayerImpl::Buffered: the demuxer's ranges, and the
// bytes there as the times they would be at were the file's bitrate even.
func (n *mediaNet) buffered() []float64 {
	var out spans
	switch {
	case n.audio >= 0 && n.video >= 0:
		out = n.ranges[0].intersect(n.ranges[1])
	case n.audio >= 0:
		out = append(out, n.ranges[0]...)
	case n.video >= 0:
		out = append(out, n.ranges[1]...)
	}
	if n.p != nil && n.p.Duration != media.NoTime && n.total > 0 {
		ms := int64(n.p.Duration / 1000)
		at := func(b int64) int64 {
			// TimeForByteOffset snaps to the ends.
			switch f := float64(b) / float64(n.total); {
			case f < 0.01:
				return 0
			case f > 0.99:
				return int64(n.p.Duration)
			default:
				return int64(f*float64(ms)) * 1000
			}
		}
		for _, s := range n.bytes {
			out.add(at(s.a), at(s.b))
		}
	}
	flat := make([]float64, 0, 2*len(out))
	for _, s := range out {
		flat = append(flat, media.Time(s.a).Seconds(), media.Time(s.b).Seconds())
	}
	return flat
}

// syncPlayer gives mf's player the frames demuxed since it last had them,
// a new player for those of a new stretch.
func (n *mediaNet) syncPlayer(mf *mediaFile) {
	p := n.p
	if mf.gen != p.Gen {
		if mf.player != nil {
			mf.player.Close()
			mf.player = nil
		}
		mf.gen, mf.seen = p.Gen, 0
	}
	if mf.player == nil {
		return
	}
	if mf.seen < len(p.Frames) || mf.more != !p.Done {
		mf.player.Append(&p.File, p.Frames[min(mf.seen, len(p.Frames)):], mf.track, !p.Done)
		mf.seen, mf.more = len(p.Frames), !p.Done
	}
}

// mediaNetHost gives web.js the loads of media over HTTP.
func (r *Runtime) mediaNetHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	num := func(c wjs.FunctionCall, i int) float64 {
		v, err := c.Argument(i).ToNumber()
		if err != nil {
			return math.NaN()
		}
		return v
	}
	net := func(c wjs.FunctionCall) *mediaNet { return r.mediaNets[int(num(c, 0))] }
	// mediaStream(url, crossorigin, kind, preload, fire) starts loading
	// url as it arrives and is the load's id, 0 if it loads whole; fire
	// is called with what the load tells: net (loading), progress, meta
	// (as mediaLoad's), buffer ([enough, time it ran out at]), duration,
	// error (network, format, streams or read).
	set("mediaStream", func(c wjs.FunctionCall) (wjs.Value, error) {
		u := c.Argument(0).String()
		if !r.mediaCanStream(u) {
			return r.val(0), nil
		}
		pre := preloadMetadata
		switch c.Argument(3).String() {
		case "none":
			pre = preloadNone
		case "auto":
			pre = preloadAuto
		}
		return r.val(r.mediaOpen(u, c.Argument(1).String(), c.Argument(2).String(), pre, c.Argument(4).Keep())), nil
	})
	set("mediaNetStop", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			n.stop()
		}
		return wjs.Value{}, nil
	})
	// mediaClock(id, position, rate, playing) tells the pipeline where
	// playback is.
	set("mediaClock", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			n.clock(secs(num(c, 1)), num(c, 2), c.Argument(3).ToBoolean())
		}
		return wjs.Value{}, nil
	})
	set("mediaSeek", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			n.seek(secs(num(c, 1)))
		}
		return wjs.Value{}, nil
	})
	set("mediaPreload", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			switch c.Argument(1).String() {
			case "none":
				n.preload = preloadNone
			case "auto":
				n.preload = preloadAuto
			default:
				n.preload = preloadMetadata
			}
			n.updateBufferSizes()
		}
		return wjs.Value{}, nil
	})
	// mediaPlayback(id, rate, paused) is
	// DemuxerManager::OnDataSourcePlaybackRateChange.
	set("mediaPlayback", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			n.playbackRate(num(c, 1))
			if !c.Argument(2).ToBoolean() {
				n.isPlaying()
			}
		}
		return wjs.Value{}, nil
	})
	set("mediaStopPreloading", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			n.stopPreloading()
		}
		return wjs.Value{}, nil
	})
	set("mediaBuffered", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := net(c); n != nil {
			return r.val(n.buffered()), nil
		}
		return r.val([]float64{}), nil
	})
	set("mediaProgressed", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := net(c)
		return r.val(n != nil && n.didProgress()), nil
	})
	set("mediaCanPlayThrough", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := net(c)
		return r.val(n != nil && n.canPlayThrough(num(c, 1), num(c, 2))), nil
	})
	set("mediaOpaque", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := net(c)
		return r.val(n != nil && n.opaque()), nil
	})
}
