package browser

import (
	"context"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

// WindowClipboard is the clipboard of the system win is a window of, for
// Options.Clipboard: the text pages copy goes to other programs, and
// what those copy pastes in the pages.
func WindowClipboard(win *window.Window) *js.Clipboard {
	return js.NewSystemClipboard(windowClipboard{win})
}

type windowClipboard struct{ w *window.Window }

func (c windowClipboard) ReadText() (string, string, error) {
	clip, err := c.w.Clipboard()
	return clip.Text, clip.HTML, err
}

func (c windowClipboard) WriteText(text, html string) error {
	return c.w.SetClipboard(window.Clip{Text: text, HTML: html})
}

// A ClipboardItem is data of a type on a context's clipboard: text/plain,
// text/html, image/png, image/svg+xml, a type a script set on a copy, or
// a type of the async clipboard API's own, whose name starts with "web ".
type ClipboardItem struct {
	Type string
	Data []byte
}

// Clipboard is what the clipboard its pages share holds: the data of each
// type last copied there, in the order it was written.
func (c *Context) Clipboard(ctx context.Context) ([]ClipboardItem, error) {
	if ch := c.child; ch != nil {
		res, err := act(ctx, ch, nil, ch.client.Clipboard, &browserv1.ClipboardRequest{})
		out := make([]ClipboardItem, len(res.GetItems()))
		for i, it := range res.GetItems() {
			out[i] = ClipboardItem{Type: it.Type, Data: it.Data}
		}
		return out, err
	}
	in := c.clip.Read()
	out := make([]ClipboardItem, len(in))
	for i, it := range in {
		out[i] = ClipboardItem(it)
	}
	return out, nil
}

// SetClipboard has the clipboard its pages share hold items alone, the
// first of each type, as another program copying them would: what the
// pages paste and read from it then.
func (c *Context) SetClipboard(ctx context.Context, items ...ClipboardItem) error {
	if ch := c.child; ch != nil {
		ws := make([]*browserv1.ClipboardItem, len(items))
		for i, it := range items {
			ws[i] = &browserv1.ClipboardItem{Type: it.Type, Data: it.Data}
		}
		_, err := act(ctx, ch, nil, ch.client.SetClipboard, &browserv1.SetClipboardRequest{Items: ws})
		return err
	}
	out := make([]js.ClipboardItem, len(items))
	for i, it := range items {
		out[i] = js.ClipboardItem(it)
	}
	c.clip.Write(out)
	return nil
}

func (s *server) Clipboard(ctx context.Context, req *connect.Request[browserv1.ClipboardRequest]) (*connect.Response[browserv1.ClipboardResponse], error) {
	out := &browserv1.ClipboardResponse{}
	err := s.onContext(ctx, "Clipboard", req.Header(), func(ctx context.Context, c *Context) error {
		items, err := c.Clipboard(ctx)
		for _, it := range items {
			out.Items = append(out.Items, &browserv1.ClipboardItem{Type: it.Type, Data: it.Data})
		}
		return err
	})
	return reply(s, out, err)
}

func (s *server) SetClipboard(ctx context.Context, req *connect.Request[browserv1.SetClipboardRequest]) (*connect.Response[browserv1.SetClipboardResponse], error) {
	err := s.onContext(ctx, "SetClipboard", req.Header(), func(ctx context.Context, c *Context) error {
		items := make([]ClipboardItem, len(req.Msg.Items))
		for i, it := range req.Msg.Items {
			items[i] = ClipboardItem{Type: it.Type, Data: it.Data}
		}
		return c.SetClipboard(ctx, items...)
	})
	return reply(s, &browserv1.SetClipboardResponse{}, err)
}
