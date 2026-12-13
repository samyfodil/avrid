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
// Clipboard and SetClipboard may be called from any goroutine.
func Clipboard() (Clip, error) { return sysClipboard() }

// SetClipboard puts c on the system's clipboard, for this program and
// others to paste.
func SetClipboard(c Clip) error { return setSysClipboard(c) }

// clipWait is how long reading the clipboard waits for the program that
// holds it.
const clipWait = 2 * time.Second

var errClipTimeout = errors.New("window: the program holding the clipboard did not give it")
