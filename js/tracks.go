package js

import (
	"net/http"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/webvtt"
)

// tracksHost gives web.js what text tracks load and show their cues with.
func (r *Runtime) tracksHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	// trackLoad(url, crossorigin, done) fetches the WebVTT file at url for
	// a track element whose media element's crossorigin attribute has
	// state crossorigin ("" for none), as TextTrackLoader does, and calls
	// done with its cues, each [id, start, end, text, vertical, line,
	// snap to lines, position, size, align], line and position NaN when
	// auto, or false if it failed to load or is no WebVTT file.
	set("trackLoad", func(c wjs.FunctionCall) (wjs.Value, error) {
		u, cors := c.Argument(0).String(), c.Argument(1).String()
		done := c.Argument(2).Keep()
		req := &Request{Method: http.MethodGet, URL: u, Dest: "track", Mode: "same-origin", Credentials: "include"}
		switch cors {
		case "anonymous":
			req.Mode, req.Credentials = "cors", "same-origin"
		case "use-credentials":
			req.Mode = "cors"
		}
		deliver := func(resp *Response, err error) {
			r.call(done, r.val(r.trackLoaded(req, resp, err)))
		}
		if !r.swFetch(req, deliver) {
			r.fetchLater(req, deliver)
		}
		return wjs.Value{}, nil
	})
	// vttTree(text) is the tree of cue text: a text as its string, an
	// element as [name, class, title, lang, ...children], an attribute
	// it has not null, and a timestamp as [null, data].
	set("vttTree", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(vttTree(webvtt.Tree(c.Argument(0).String()))), nil
	})
}

func (r *Runtime) trackLoaded(req *Request, resp *Response, err error) any {
	if err != nil {
		LogBlocked(r.opt.Console, err)
		return false
	}
	r.timed(page.Timed{URL: req.URL, Initiator: page.Initiator{Type: "track"}, Timing: resp.Timing})
	if resp.Status != 0 && (resp.Status < 200 || resp.Status > 299) {
		return false
	}
	cues, ok := webvtt.Parse(resp.Body)
	if !ok {
		return false
	}
	out := make([]any, len(cues))
	for i, c := range cues {
		out[i] = []any{c.ID, c.Start, c.End, c.Text, c.Vertical, c.Line, c.SnapToLines, c.Position, c.Size, c.Align}
	}
	return out
}

func vttTree(ns []*webvtt.Node) []any {
	out := make([]any, len(ns))
	for i, n := range ns {
		switch n.Kind {
		case webvtt.Text:
			out[i] = n.Data
		case webvtt.Timestamp:
			out[i] = []any{nil, n.Data}
		default:
			attr := func(v string, has bool) any {
				if has {
					return v
				}
				return nil
			}
			out[i] = append([]any{n.Data, attr(n.Class, n.HasClass), attr(n.Title, n.HasTitle), attr(n.Lang, n.HasLang)}, vttTree(n.Kids)...)
		}
	}
	return out
}
