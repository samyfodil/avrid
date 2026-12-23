package js

import (
	"bytes"
	"slices"
	"strings"
	"sync"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// A Clipboard keeps what pages copy, as a system's clipboard does: data
// of each of the types last written, in the order written. The pages of
// a context share one.
type Clipboard struct {
	mu    sync.Mutex
	items []ClipboardItem
	// sys is the system's clipboard the clipboard is, if it is one, and
	// held and files what it last held of the types it carries, and the
	// files on it, which pages paste.
	sys   SystemClipboard
	held  []ClipboardItem
	files []string
}

// SystemClipboard is a system's clipboard, as a Clipboard can be: what it
// holds of text/plain, text/html and image/png, the image as PNG's bytes,
// and the paths of files a file manager copied there.
type SystemClipboard interface {
	Read() (items []ClipboardItem, files []string, err error)
	Write(items []ClipboardItem) error
}

// systemTypes are the types a system's clipboard carries between programs.
var systemTypes = []string{"text/plain", "text/html", "image/png"}

// ClipboardItem is data of a type on a clipboard: text/plain, text/html,
// image/png, a type a script set on a copy, or a type of the async
// clipboard API's own, whose name starts with "web ".
type ClipboardItem struct {
	Type string
	Data []byte
}

// NewClipboard makes a clipboard that holds nothing.
func NewClipboard() *Clipboard { return &Clipboard{} }

// NewSystemClipboard makes a clipboard that is sys: pages copy their text,
// HTML and PNG images to it and paste what other programs put there, files
// too. The data of other types a page copies stays with the clipboard, for
// as long as sys holds what was copied with it.
func NewSystemClipboard(sys SystemClipboard) *Clipboard { return &Clipboard{sys: sys} }

// Read is what the clipboard holds.
func (c *Clipboard) Read() []ClipboardItem {
	items, _ := c.read()
	return items
}

// read is what the clipboard holds, and the paths of the files on it.
func (c *Clipboard) read() ([]ClipboardItem, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sys != nil {
		// Another program copied something since: it is all there is.
		if items, files, err := c.sys.Read(); err == nil && (!sameItems(items, c.held) || !slices.Equal(files, c.files)) {
			c.held, c.files = nil, files
			for _, it := range items {
				if slices.Contains(systemTypes, it.Type) && len(it.Data) > 0 {
					c.held = append(c.held, ClipboardItem{it.Type, slices.Clone(it.Data)})
				}
			}
			c.items = slices.Clone(c.held)
		}
	}
	out := make([]ClipboardItem, len(c.items))
	for i, it := range c.items {
		out[i] = ClipboardItem{it.Type, slices.Clone(it.Data)}
	}
	return out, slices.Clone(c.files)
}

// sameItems reports whether a and b hold the same data of each type, in
// whatever order.
func sameItems(a, b []ClipboardItem) bool {
	if len(a) != len(b) {
		return false
	}
	for _, it := range a {
		if !slices.ContainsFunc(b, func(o ClipboardItem) bool { return o.Type == it.Type && bytes.Equal(o.Data, it.Data) }) {
			return false
		}
	}
	return true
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
	c.items, c.files = keep, nil
	if c.sys == nil {
		return
	}
	c.held = nil
	for _, it := range keep {
		if slices.Contains(systemTypes, it.Type) && len(it.Data) > 0 {
			c.held = append(c.held, it)
		}
	}
	// Failing that, the clipboard still has the items for the pages.
	c.sys.Write(c.held)
}

// clipboardHost gives the prelude and web.js the page's clipboard:
// clipRead its items, each [type, data], data a string but for an
// image's, an ArrayBuffer, and with files, for a paste, ["Files", files]
// after them, each file [name, type, data, modified] read from disk as
// Blink's DataObject::CreateFromClipboard takes the files on it; and
// clipWrite has it hold such items.
func (r *Runtime) clipboardHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	set("clipRead", func(c wjs.FunctionCall) (wjs.Value, error) {
		var vs []any
		items, paths := r.opt.Clipboard.read()
		for _, it := range items {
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
		if c.Argument(0).ToBoolean() {
			var fs []any
			for _, f := range page.ReadFiles(paths) {
				b, err := r.vm.NewArrayBuffer(f.Data)
				if err != nil {
					return wjs.Value{}, err
				}
				fs = append(fs, []any{f.Name, f.Type, b, f.Modified.UnixMilli()})
			}
			if len(fs) > 0 {
				vs = append(vs, []any{"Files", fs})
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
