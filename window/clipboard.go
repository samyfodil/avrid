package window

import (
	"errors"
	"time"
)

// Clip is text on the system's clipboard: plain, and as HTML where the
// program that put it there gave that too.
type Clip struct{ Text, HTML string }

// Clipboard is the text on the system's clipboard, an empty Clip if it
// holds none.
func (w *Window) Clipboard() (Clip, error) { return w.b.clipboard() }

// SetClipboard puts c on the system's clipboard, for this program and
// others to paste. On X11 and Wayland the window holds it there, as
// programs do on them, until another takes the clipboard or the window
// closes.
//
// Clipboard and SetClipboard, unlike the window's other methods, may be
// called from any goroutine.
func (w *Window) SetClipboard(c Clip) error { return w.b.setClipboard(c) }

// clipWait is how long reading the clipboard waits for the program that
// holds it.
const clipWait = 2 * time.Second

var errClipTimeout = errors.New("window: the program holding the clipboard did not give it")
