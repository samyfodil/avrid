package host

import (
	"bytes"
	"errors"
	"slices"
	"time"
)

// clipData is what the system's clipboard holds of what a page takes:
// text, as HTML too where the program that put it there gave that, a PNG
// image and the paths of files.
type clipData struct {
	Text, HTML string
	PNG        []byte
	Files      []string
}

// clipLimit bounds the data of each type the clipboard is read for.
const clipLimit = 64 << 20

// clipOf is what d carries of the types the clipboard holds: text/plain,
// text/html and image/png, the first of each, and files.
func clipOf(d DragData) clipData {
	c := clipData{Files: d.Files}
	seen := map[string]bool{}
	for _, it := range d.Items {
		if seen[it.Type] {
			continue
		}
		seen[it.Type] = true
		switch it.Type {
		case "text/plain":
			c.Text = it.Data
		case "text/html":
			c.HTML = it.Data
		case "image/png":
			c.PNG = []byte(it.Data)
		}
	}
	return c
}

// hasText reports whether c is offered as text: if it has text, or
// nothing else.
func (c clipData) hasText() bool {
	return c.Text != "" || c.HTML == "" && len(c.PNG) == 0 && len(c.Files) == 0
}

// same reports whether c and o hold the same.
func (c clipData) same(o clipData) bool {
	return c.Text == o.Text && c.HTML == o.HTML && bytes.Equal(c.PNG, o.PNG) && slices.Equal(c.Files, o.Files)
}

// data is c as a drag carries it, its types in the order Chrome's
// ClipboardOzone::GetStandardFormats lists them to a page.
func (c clipData) data() DragData {
	var d DragData
	if c.Text != "" {
		d.Items = append(d.Items, DragItem{Type: "text/plain", Data: c.Text})
	}
	if c.HTML != "" {
		d.Items = append(d.Items, DragItem{Type: "text/html", Data: c.HTML})
	}
	if len(c.PNG) > 0 {
		d.Items = append(d.Items, DragItem{Type: "image/png", Data: string(c.PNG)})
	}
	d.Files = c.Files
	return d
}

// Clipboard is what the system's clipboard holds, as a drag carries it:
// text/plain, text/html and image/png, the image as PNG's bytes, and the
// paths of files a file manager copied.
//
// The clipboard is the program's, not a window's, as GLFW's and fyne's
// are. On X11 a hidden window of the package's holds what the program
// copies, answering other programs' requests for it, until another
// program copies; as the program's last window closes, it hands it to
// the clipboard manager, if one runs, to keep once the program has gone.
// On Wayland the window the user last acted in takes it, as the
// compositor requires; as that window closes, the next of the program's
// windows the keyboard comes to takes it over, unless another program
// copied meanwhile. The clipboard needs a window opened first there.
// macOS and Windows keep it themselves, a hidden window of the package's
// being its owner on Windows, on a thread of its own.
//
// The clipboard's functions may be called from any goroutine.
func Clipboard() (DragData, error) {
	c, err := sysClipboard()
	return c.data(), err
}

// SetClipboard puts d on the system's clipboard, for this program and
// others to paste: its text/plain, text/html and image/png, a PNG image,
// and its files, as a file manager copies them.
func SetClipboard(d DragData) error { return setSysClipboard(clipOf(d)) }

// ClipboardText is the text on the system's clipboard, "" if it holds
// none.
func ClipboardText() (string, error) {
	c, err := sysClipboard()
	return c.Text, err
}

// SetClipboardText puts text alone on the system's clipboard.
func SetClipboardText(text string) error { return setSysClipboard(clipData{Text: text}) }

// clipWait is how long reading the clipboard waits for the program that
// holds it.
const clipWait = 2 * time.Second

var (
	errClipTimeout = errors.New("window: the program holding the clipboard did not give it")
	errClipTooBig  = errors.New("window: what the clipboard holds is too big to read")
)
