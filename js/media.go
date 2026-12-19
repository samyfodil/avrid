package js

import (
	"math"
	"net/http"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/page"
)

// mediaFile is a file a media element loaded, demuxed, which its element
// plays.
type mediaFile struct {
	f *media.File
	// opaque is whether it came from another origin without CORS, which
	// taints a canvas it is drawn on.
	opaque bool
}

// mediaHost gives web.js what media elements load and play with.
func (r *Runtime) mediaHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	set("canPlayType", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(media.CanPlayType(c.Argument(0).String()).String()), nil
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
		delete(r.media, int(f))
		return wjs.Value{}, nil
	})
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
	w, h := 0, 0
	for _, t := range f.Tracks {
		if !t.Codec.Plays() {
			continue
		}
		switch {
		case t.Kind == media.Audio && !hasAudio:
			hasAudio = true
		case t.Kind == media.Video && !hasVideo:
			hasVideo, w, h = true, t.Width, t.Height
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
	r.media[r.mediaID] = &mediaFile{f: f, opaque: resp.Type == "opaque"}
	return []any{r.mediaID, dur, w, h, hasAudio, hasVideo, resp.Type == "opaque"}
}
