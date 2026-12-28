package js

import (
	"math"
	"net/http"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/video"
)

// mediaFile is a file a media element loaded, demuxed, which its element
// plays.
type mediaFile struct {
	f *media.File
	// opaque is whether it came from another origin without CORS, which
	// taints a canvas it is drawn on.
	opaque bool
	// track is the video track the element shows, -1 for none; player
	// decodes it once a picture is first asked for.
	track  int
	player *video.Player
	// gen is a MediaSource's generation of the frames f holds.
	gen int
	// shown is the frame whose picture the element shows, -1 for none,
	// and at the time it was picked for while paused; playing is whether
	// it was picked for a playing element.
	shown int
	// natW and natH are the natural size of the picture shown, 0 before
	// one is.
	natW, natH int
	at         media.Time
	playing    bool
	// presented counts the frames shown, decoded those Chrome's renderer
	// would have decoded, dropped those it would have dropped; ahead is
	// the last frame it would have decoded.
	presented, decoded, dropped, ahead int
	// net is the load of a file still arriving, whose frames demuxed the
	// player has seen; more is whether it was told more follow.
	net  *mediaNet
	seen int
	more bool
}

// maxAhead is how many frames VideoRendererImpl keeps decoded past the
// one it shows (limits::kMaxVideoFrames, less that one).
const maxAhead = 3

// videoPlayer is mf's player, made the first time it is asked for; nil if
// its video does not decode here.
func (r *Runtime) videoPlayer(mf *mediaFile) *video.Player {
	if mf.net != nil {
		mf.net.syncPlayer(mf)
	}
	if mf.player == nil && mf.track >= 0 {
		mf.player = r.page.VideoPlayer(mf.f, mf.track)
		if mf.player == nil {
			mf.track = -1
		} else if mf.net != nil {
			mf.seen, mf.more = len(mf.f.Frames), false
			mf.net.syncPlayer(mf)
		}
	}
	return mf.player
}

// mseFile is the video a MediaSource's buffers hold, nil if none.
func (r *Runtime) mseFile(id int) *mediaFile {
	d, _ := r.mse[id].(*media.Demuxer)
	mf := r.mseVideo[id]
	var f *media.File
	var gen int
	if d != nil {
		f, gen = d.Video()
	}
	if f == nil {
		if mf != nil && mf.player != nil {
			mf.player.Close()
		}
		delete(r.mseVideo, id)
		return nil
	}
	if mf == nil {
		if r.mseVideo == nil {
			r.mseVideo = map[int]*mediaFile{}
		}
		mf = &mediaFile{f: f, gen: gen, shown: -1}
		r.mseVideo[id] = mf
		r.hadVideo = true
		return mf
	}
	if mf.gen == gen {
		return mf
	}
	mf.f, mf.gen = f, gen
	if mf.player == nil || mf.player.Extend(f, 0) {
		return mf
	}
	pts := media.Time(-1)
	if mf.shown >= 0 {
		pts = mf.player.PTS(mf.shown)
	}
	mf.player.Close()
	mf.player, mf.track, mf.shown = nil, 0, -1
	if p := r.videoPlayer(mf); p != nil && pts >= 0 {
		if i := p.At(pts); i >= 0 && p.PTS(i) == pts {
			mf.shown = i
		}
	}
	return mf
}

// videoTexture is the picture video element n shows as Chrome uploads it
// to a texture, opaque RGBA w×h; nil if it shows none. The pixels stay
// valid until the next call.
func (r *Runtime) videoTexture(n page.Node) (pix []byte, w, h int) {
	mf := r.videoOf[n.Handle()]
	if mf == nil || mf.player == nil || mf.shown < 0 {
		return nil, 0, 0
	}
	pic, ok := mf.player.Picture(mf.shown)
	if !ok {
		return nil, 0, 0
	}
	size := 4 * pic.W * pic.H
	if cap(r.videoPix) < size {
		r.videoPix = make([]byte, size)
	}
	pix = r.videoPix[:size]
	video.Smooth(pic, pix, 4*pic.W)
	return pix, pic.W, pic.H
}

// naturalSize is the natural size of a w×h picture of track t: the
// track's for H.264, whose size avrid takes from the stream; else the
// picture's, scaled by the track's pixel aspect ratio, as
// VideoRendererImpl::CheckForMetadataChanges reports a frame's
// (VideoAspectRatio::GetNaturalSize).
func naturalSize(t *media.Track, w, h int) (int, int) {
	if t.Codec == media.H264 || t.CodedW <= 0 || t.CodedH <= 0 || t.Width == t.CodedW && t.Height == t.CodedH {
		if t.Codec == media.H264 {
			return t.Width, t.Height
		}
		return w, h
	}
	par := float64(t.Width*t.CodedH) / float64(t.Height*t.CodedW)
	if par > 1 {
		return int(math.Round(float64(w) * par)), h
	}
	return w, int(math.Round(float64(h) / par))
}

// secs is s seconds as a media time.
func secs(s float64) media.Time {
	if math.IsNaN(s) {
		return 0
	}
	return media.Time(math.Round(math.Max(math.Min(s, 1e12), -1e12) * 1e6))
}

// showVideo has element n show the picture of mf's video for time t,
// paused, or while it plays the frame that covers most of [a, b), as
// VideoRendererAlgorithm::Render picks; a paused element keeps the frame
// it showed as it played until it seeks.
func (r *Runtime) showVideo(n page.Node, mf *mediaFile, t, a, b media.Time, playing bool) {
	p := r.videoPlayer(mf)
	if p == nil || p.Frames() == 0 {
		return
	}
	var i int
	switch {
	case playing:
		i = p.Covering(a, b)
	case mf.shown >= 0 && (mf.playing || t == mf.at):
		mf.at, mf.playing = t, false
		return
	default:
		i = p.At(t)
	}
	mf.at, mf.playing = t, playing
	if i == mf.shown {
		return
	}
	pic, ok := p.Picture(i)
	if !ok {
		return
	}
	mf.natW, mf.natH = naturalSize(&mf.f.Tracks[mf.track], pic.W, pic.H)
	n.ShowVideoFrame(&page.VideoFrame{Y: pic.Y, U: pic.U, V: pic.V, YStride: pic.YStride, CStride: pic.CStride, W: pic.W, H: pic.H, Chroma: pic.Chroma, Depth: pic.Depth, Matrix: pic.Matrix, A: pic.A, AStride: pic.AStride})
	// A seek, or the first frame, decodes from the key frame before; a
	// video that plays on keeps maxAhead frames decoded, and drops those
	// it passes by.
	end := min(i+maxAhead, p.Frames()-1)
	if !playing || mf.shown < 0 || i < mf.shown {
		mf.decoded += end - p.KeyStart(i) + 1
	} else {
		mf.dropped += max(i-mf.shown-1, 0)
		mf.decoded += max(end-mf.ahead, 0)
	}
	mf.ahead = end
	mf.shown = i
	mf.presented++
	p.Ahead(end)
}

// mediaHost gives web.js what media elements load and play with.
func (r *Runtime) mediaHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	set("canPlayType", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(media.CanPlayTypeOn(c.Argument(0).String(), video.Platform(r.page.HWVideo())).String()), nil
	})
	// mediaLoad(url, crossorigin, kind, done) fetches the media resource
	// at url for an audio or video element, kind, with its crossorigin
	// attribute's state ("" for none), and calls done with what it
	// found: a string naming why it failed, or [id, duration in seconds
	// (Infinity if unknown), video width, video height, has audio, has
	// video, from another origin without CORS].
	set("mediaLoad", func(c wjs.FunctionCall) (wjs.Value, error) {
		u, cors, kind := c.Argument(0).String(), c.Argument(1).String(), c.Argument(2).String()
		done := c.Argument(3).Keep()
		req := &Request{Method: http.MethodGet, URL: u, Dest: kind, Mode: "no-cors", Credentials: "include"}
		switch cors {
		case "anonymous":
			req.Mode, req.Credentials = "cors", "same-origin"
		case "use-credentials":
			req.Mode, req.Credentials = "cors", "include"
		}
		deliver := func(resp *Response, err error) {
			r.call(done, r.val(r.mediaLoaded(req, kind, resp, err)))
		}
		if !r.swFetch(req, deliver) {
			r.fetchLater(req, deliver)
		}
		return wjs.Value{}, nil
	})
	set("mediaFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, _ := c.Argument(0).ToNumber()
		if n := r.mediaNets[int(f)]; n != nil {
			n.stop()
		}
		if mf := r.media[int(f)]; mf != nil && mf.player != nil {
			mf.player.Close()
			for h, m := range r.videoOf {
				if m == mf {
					delete(r.videoOf, h)
				}
			}
		}
		delete(r.media, int(f))
		return wjs.Value{}, nil
	})
	// videoAt(el, file, t, a, b, frame available, poster flag) has video
	// element el show file's picture, or MediaSource mse's, as web.js's videoFrames reports, and
	// is, if it shows one, the picture's size, the frames presented, the
	// picture's time, and the frames decoded and dropped; once a frame
	// fails to decode, ["decode", detail], or ["fallback", detail] where
	// it failed before the decoders gave a picture, the detail being the
	// MediaError message's; ["init", detail] if its decoder fails to
	// initialize.
	set("videoAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		f := func(i int) float64 {
			v, err := c.Argument(i).ToNumber()
			if err != nil {
				return math.NaN()
			}
			return v
		}
		n := r.anyNode(uint32(f(0)))
		avail, poster := c.Argument(5).ToBoolean(), c.Argument(6).ToBoolean()
		mf := r.media[int(f(1))]
		if id := int(f(7)); id > 0 {
			mf = r.mseFile(id)
		}
		if mf == nil || mf.track < 0 {
			n.SetVideoState(0, 0, poster, false)
			return wjs.Value{}, nil
		}
		t := &mf.f.Tracks[mf.track]
		// A video no decoder here plays never has a frame to show.
		avail = avail && video.PlaysOn(t, r.page.HWVideo())
		natW, natH := t.Width, t.Height
		if mf.natW > 0 {
			natW, natH = mf.natW, mf.natH
		}
		n.SetVideoState(natW, natH, poster, avail)
		if r.videoOf == nil {
			r.videoOf = map[uint32]*mediaFile{}
		}
		r.videoOf[n.Handle()] = mf
		if !avail {
			return wjs.Value{}, nil
		}
		if video.InitFails(t) {
			return r.val([]any{"init", "video decoder initialization failed with DecoderStatus::Codes::kUnsupportedConfig"}), nil
		}
		a, b := secs(f(3)), secs(f(4))
		r.showVideo(n, mf, secs(f(2)), a, b, a != b)
		if mf.player != nil && mf.player.Err() != nil {
			kind := "decode"
			if mf.player.Err() == video.ErrFirstDecode {
				kind = "fallback"
			}
			return r.val([]any{kind, mf.player.ErrMessage()}), nil
		}
		if mf.natW > 0 && (mf.natW != natW || mf.natH != natH) {
			n.SetVideoState(mf.natW, mf.natH, poster, avail)
		}
		if pix, w, h, _ := n.VideoPixels(); pix != nil && mf.shown >= 0 {
			return r.val([]any{w, h, mf.presented, mf.player.PTS(mf.shown).Seconds(), mf.decoded, mf.dropped, mf.natW, mf.natH}), nil
		}
		return wjs.Value{}, nil
	})
	r.mediaNetHost(set)
}

// mediaLoaded is what mediaLoad tells its element of resp, the response
// to req: the file's id and what the element shows of it, or why it
// failed, as Chrome's pipeline status names it.
func (r *Runtime) mediaLoaded(req *Request, kind string, resp *Response, err error) any {
	if err != nil {
		LogBlocked(r.opt.Console, err)
		return "network"
	}
	r.timed(page.Timed{URL: req.URL, Initiator: page.Initiator{Type: kind}, Timing: resp.Timing})
	if resp.Type != "opaque" && resp.Status != 0 && (resp.Status < 200 || resp.Status > 299) {
		return "network"
	}
	f, err := media.Open(resp.Body)
	if err != nil {
		return "format"
	}
	var hasAudio, hasVideo bool
	w, h, track := 0, 0, -1
	for i, t := range f.Tracks {
		if !video.ValidSize(&t) || !t.Codec.Plays() && !video.PlaysOn(&t, r.page.HWVideo()) {
			continue
		}
		switch {
		case t.Kind == media.Audio && !hasAudio:
			hasAudio = true
		case t.Kind == media.Video && !hasVideo:
			hasVideo, w, h, track = true, t.Width, t.Height, i
		}
	}
	if !hasAudio && !hasVideo {
		return "streams"
	}
	dur := math.Inf(1)
	if f.Duration != media.NoTime {
		dur = f.Duration.Seconds()
	}
	if r.media == nil {
		r.media = map[int]*mediaFile{}
	}
	r.mediaID++
	r.media[r.mediaID] = &mediaFile{f: f, opaque: resp.Type == "opaque", track: track, shown: -1}
	r.hadVideo = r.hadVideo || hasVideo
	return []any{r.mediaID, dur, w, h, hasAudio, hasVideo, resp.Type == "opaque"}
}
