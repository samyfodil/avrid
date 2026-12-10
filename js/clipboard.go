package js

import (
	"slices"
	"strings"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// A Clipboard keeps what pages copy, as a system's clipboard does: data
// of each of the types last written, in the order written. The pages of
// a context share one.
type Clipboard struct {
	mu    sync.Mutex
	items []ClipboardItem
}

// ClipboardItem is data of a type on a clipboard: text/plain, text/html,
// image/png, a type a script set on a copy, or a type of the async
// clipboard API's own, whose name starts with "web ".
type ClipboardItem struct {
	Type string
	Data []byte
}

// NewClipboard makes a clipboard that holds nothing.
func NewClipboard() *Clipboard { return &Clipboard{} }

// Read is what the clipboard holds.
func (c *Clipboard) Read() []ClipboardItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ClipboardItem, len(c.items))
	for i, it := range c.items {
		out[i] = ClipboardItem{it.Type, slices.Clone(it.Data)}
	}
	return out
}

// Write has the clipboard hold items alone, the first of each type.
func (c *Clipboard) Write(items []ClipboardItem) {
	var keep []ClipboardItem
	for _, it := range items {
		if !slices.ContainsFunc(keep, func(k ClipboardItem) bool { return k.Type == it.Type }) {
			keep = append(keep, ClipboardItem{it.Type, slices.Clone(it.Data)})
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = keep
}

// clipboardHost gives the prelude and web.js the page's clipboard:
// clipRead its items, each [type, data], data a string but for an
// image's, an ArrayBuffer; and clipWrite has it hold such items.
func (r *Runtime) clipboardHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	set("clipRead", func(c wjs.FunctionCall) (wjs.Value, error) {
		var vs []any
		for _, it := range r.opt.Clipboard.Read() {
			if strings.HasPrefix(it.Type, "image/") {
				b, err := r.vm.NewArrayBuffer(it.Data)
				if err != nil {
					return wjs.Value{}, err
				}
				vs = append(vs, []any{it.Type, b})
			} else {
				vs = append(vs, []any{it.Type, string(it.Data)})
			}
		}
		return r.vm.ToValue(vs)
	})
	set("clipWrite", func(c wjs.FunctionCall) (wjs.Value, error) {
		vs, err := r.vm.Iterate(c.Argument(0))
		if err != nil {
			return wjs.Value{}, err
		}
		items := make([]ClipboardItem, 0, len(vs))
		for _, v := range vs {
			pair, err := r.vm.Iterate(v)
			if err != nil || len(pair) != 2 {
				return wjs.Value{}, err
			}
			it := ClipboardItem{Type: pair[0].String()}
			if pair[1].IsString() {
				it.Data = []byte(pair[1].String())
			} else {
				it.Data, _ = r.vm.Bytes(pair[1])
			}
			items = append(items, it)
		}
		r.opt.Clipboard.Write(items)
		return wjs.Value{}, nil
	})
}
