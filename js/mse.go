package js

import (
	"math"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// mseHost gives js/web/mse.js the demuxers of its MediaSources, by id,
// and their source buffers', by id too.
func (r *Runtime) mseHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	num := func(c wjs.FunctionCall, i int) float64 {
		f, _ := c.Argument(i).ToNumber()
		return f
	}
	demuxer := func(c wjs.FunctionCall) *media.Demuxer {
		d, _ := r.mse[int(num(c, 0))].(*media.Demuxer)
		return d
	}
	buffer := func(c wjs.FunctionCall) *media.SourceBuffer {
		sb, _ := r.mse[int(num(c, 0))].(*media.SourceBuffer)
		return sb
	}
	keep := func(x any) int {
		if r.mse == nil {
			r.mse = map[int]any{}
		}
		r.mseID++
		r.mse[r.mseID] = x
		return r.mseID
	}
	none := wjs.Value{}
	set("mseSupported", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(media.IsTypeSupportedOn(c.Argument(0).String(), video.Platform(r.page.HWVideo()))), nil
	})
	// mseURL is a blob: URL for a MediaSource, which nothing can fetch.
	set("mseURL", func(c wjs.FunctionCall) (wjs.Value, error) {
		u := r.objectURL(nil, "")
		delete(r.blobs, u)
		return r.val(u), nil
	})
	set("mseNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(keep(media.NewDemuxer())), nil
	})
	set("mseFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		delete(r.mse, int(num(c, 0)))
		return none, nil
	})
	// mseAdd(demuxer, type) is a source buffer's id and whether its byte
	// stream generates timestamps, or nothing for a type no stream parser
	// is made for.
	set("mseAdd", func(c wjs.FunctionCall) (wjs.Value, error) {
		d := demuxer(c)
		if d == nil || !media.ParserCreatable(c.Argument(1).String()) {
			return none, nil
		}
		sb := d.Add(c.Argument(1).String())
		return r.val([]any{keep(sb), sb.GenerateTimestamps()}), nil
	})
	// mseRemove(demuxer, buffer) takes a source buffer off its demuxer.
	set("mseRemove", func(c wjs.FunctionCall) (wjs.Value, error) {
		d := demuxer(c)
		sb, _ := r.mse[int(num(c, 1))].(*media.SourceBuffer)
		if d != nil && sb != nil {
			d.Remove(sb)
		}
		delete(r.mse, int(num(c, 1)))
		return none, nil
	})
	// mseAppend(buffer, bytes) is [parsed, became active, the demuxer
	// initialized, the duration grew].
	set("mseAppend", func(c wjs.FunctionCall) (wjs.Value, error) {
		sb := buffer(c)
		b, _ := r.vm.Bytes(c.Argument(1))
		if sb == nil {
			return r.val([]any{false, false, false, false}), nil
		}
		res := sb.Append(append([]byte(nil), b...))
		return r.val([]any{res.OK, res.Active, res.Initialized, res.Duration}), nil
	})
	set("mseEvict", func(c wjs.FunctionCall) (wjs.Value, error) {
		sb := buffer(c)
		return r.val(sb == nil || sb.Evict(num(c, 1), int(num(c, 2)))), nil
	})
	set("mseAbort", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			sb.Abort()
		}
		return none, nil
	})
	set("mseBuffered", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			return r.val(sb.Buffered()), nil
		}
		return r.val([]float64{}), nil
	})
	// mseRanges(ids, ended) is the ranges every one of source buffers ids
	// has.
	set("mseRanges", func(c wjs.FunctionCall) (wjs.Value, error) {
		var active []*media.SourceBuffer
		n, _ := c.Argument(0).Get("length")
		l, _ := n.ToNumber()
		for i := 0; i < int(l); i++ {
			v, _ := c.Argument(0).GetIndex(int64(i))
			f, _ := v.ToNumber()
			if sb, ok := r.mse[int(f)].(*media.SourceBuffer); ok {
				active = append(active, sb)
			}
		}
		return r.val(media.Ranges(active, c.Argument(1).ToBoolean())), nil
	})
	set("mseHighest", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			return r.val(sb.Highest()), nil
		}
		return r.val(0), nil
	})
	set("mseParsing", func(c wjs.FunctionCall) (wjs.Value, error) {
		sb := buffer(c)
		return r.val(sb != nil && sb.Parsing()), nil
	})
	set("mseSequence", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			sb.SetSequence(c.Argument(1).ToBoolean())
		}
		return none, nil
	})
	set("mseOffset", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			return r.val(sb.Offset()), nil
		}
		return r.val(0), nil
	})
	set("mseSetOffset", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			sb.SetOffset(num(c, 1))
		}
		return none, nil
	})
	set("mseWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			sb.SetWindow(num(c, 1), num(c, 2))
		}
		return none, nil
	})
	set("mseRemoveRange", func(c wjs.FunctionCall) (wjs.Value, error) {
		if sb := buffer(c); sb != nil {
			sb.Remove(num(c, 1), num(c, 2))
		}
		return none, nil
	})
	// mseChangeType(buffer, type) is whether the new type generates
	// timestamps.
	set("mseChangeType", func(c wjs.FunctionCall) (wjs.Value, error) {
		sb := buffer(c)
		if sb == nil {
			return r.val(false), nil
		}
		sb.ChangeType(c.Argument(1).String())
		return r.val(sb.GenerateTimestamps()), nil
	})
	set("mseDuration", func(c wjs.FunctionCall) (wjs.Value, error) {
		if d := demuxer(c); d != nil {
			return r.val(d.Duration()), nil
		}
		return r.val(math.NaN()), nil
	})
	set("mseSetDuration", func(c wjs.FunctionCall) (wjs.Value, error) {
		if d := demuxer(c); d != nil {
			d.SetDuration(num(c, 1))
		}
		return none, nil
	})
	// mseEndOfStream(demuxer, error) marks the end of the stream, with
	// error "", "decode" or "network": false if that errs the demuxer.
	set("mseEndOfStream", func(c wjs.FunctionCall) (wjs.Value, error) {
		d := demuxer(c)
		if d == nil {
			return r.val(true), nil
		}
		switch c.Argument(1).String() {
		case "decode":
			d.MarkError(false)
			return r.val(false), nil
		case "network":
			d.MarkError(true)
			return r.val(false), nil
		}
		return r.val(d.MarkEndOfStream()), nil
	})
	set("mseUnmarkEndOfStream", func(c wjs.FunctionCall) (wjs.Value, error) {
		if d := demuxer(c); d != nil {
			d.UnmarkEndOfStream()
		}
		return none, nil
	})
	set("mseError", func(c wjs.FunctionCall) (wjs.Value, error) {
		if d := demuxer(c); d != nil {
			return r.val(d.Error()), nil
		}
		return r.val(""), nil
	})
	// mseMedia(demuxer) is [video width, video height, has audio, has
	// video].
	set("mseMedia", func(c wjs.FunctionCall) (wjs.Value, error) {
		d := demuxer(c)
		if d == nil {
			return r.val([]any{0, 0, false, false}), nil
		}
		w, h, a, v := d.Media()
		return r.val([]any{w, h, a, v}), nil
	})
}
