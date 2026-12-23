package host

import "github.com/samyfodil/avrid/js"

// SystemClipboard is the system's clipboard, Clipboard's, for
// browser.Options.Clipboard: the text, HTML and images pages copy go to
// other programs, and what those copy pastes in the pages, the files a
// file manager copies too.
func SystemClipboard() *js.Clipboard { return js.NewSystemClipboard(systemClipboard{}) }

type systemClipboard struct{}

func (systemClipboard) Read() ([]js.ClipboardItem, []string, error) {
	clip, err := sysClipboard()
	d := clip.data()
	items := make([]js.ClipboardItem, len(d.Items))
	for i, it := range d.Items {
		items[i] = js.ClipboardItem{Type: it.Type, Data: []byte(it.Data)}
	}
	return items, d.Files, err
}

func (systemClipboard) Write(items []js.ClipboardItem) error {
	d := DragData{Items: make([]DragItem, len(items))}
	for i, it := range items {
		d.Items[i] = DragItem{Type: it.Type, Data: string(it.Data)}
	}
	return setSysClipboard(clipOf(d))
}
