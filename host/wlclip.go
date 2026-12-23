//go:build linux && (amd64 || arm64)

package host

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// wlClip is the window's part in the compositor's selection, under its
// mu: the data sources it set the selection to that the compositor has
// yet to cancel, with the text each offers, and source, the one that is
// the selection, if one is.
type wlClip struct {
	sources map[uint32]clipData
	source  uint32
}

// wlWindows are the open windows, the one the user last acted in last:
// the compositor gives the selection to the window the user acts in, and
// takes it from one only with the serial of input it was given.
var wlWindows struct {
	sync.Mutex
	open []*wlWindow
}

// wlOpened adds a window just opened, first, as no one acted in it yet.
func wlOpened(w *wlWindow) {
	wlWindows.Lock()
	wlWindows.open = slices.Insert(wlWindows.open, 0, w)
	wlWindows.Unlock()
}

// wlUse moves w last, as the user acts in it.
func wlUse(w *wlWindow) {
	ws := &wlWindows
	ws.Lock()
	defer ws.Unlock()
	if n := len(ws.open); n > 0 && ws.open[n-1] != w {
		if i := slices.Index(ws.open, w); i >= 0 {
			ws.open = append(slices.Delete(ws.open, i, i+1), w)
		}
	}
}

// wlOpen is the open windows, the one the user last acted in last.
func wlOpen() []*wlWindow {
	wlWindows.Lock()
	defer wlWindows.Unlock()
	return slices.Clone(wlWindows.open)
}

// wlClosing takes w out of the open windows. What it holds on the
// clipboard, if it does, the program keeps: the compositor takes the
// selection from a window only with the serial of input newer than the
// one the selection was set with, so the next of the program's windows
// the keyboard comes to takes it over, unless another program took the
// clipboard meanwhile.
func wlClosing(w *wlWindow) {
	wlWindows.Lock()
	i := slices.Index(wlWindows.open, w)
	if i >= 0 {
		wlWindows.open = slices.Delete(wlWindows.open, i, i+1)
	}
	left := len(wlWindows.open)
	wlWindows.Unlock()
	clip, held := w.held()
	if i < 0 || !held || left == 0 {
		return
	}
	wlOrphan.Lock()
	wlOrphan.clip = &clip
	wlOrphan.Unlock()
	// The selection ends with the source, before the keyboard leaves the
	// window, for no window to be given it as it goes.
	w.mu.Lock()
	w.send(w.clip.source, 1, -1)
	delete(w.clip.sources, w.clip.source)
	w.clip.source = 0
	w.mu.Unlock()
}

// wlOrphan is what a window that closed held on the clipboard, for
// another of the program's to take over.
var wlOrphan struct {
	sync.Mutex
	clip *clipData
}

// orphan is what a window that closed held on the clipboard, if no one
// has taken it over yet.
func orphan() *clipData {
	wlOrphan.Lock()
	defer wlOrphan.Unlock()
	return wlOrphan.clip
}

// selected notes the selection the compositor gives the window with the
// keyboard: another program's, while what a window that closed held
// waits to be taken over, which it then never is, but not the program's
// own, a window that closes giving it as the keyboard leaves; none, and
// the window
// takes that over, with the serial of the input that brought the
// keyboard, newer than the one the selection was set with.
func (w *wlWindow) selected(offer uint32) {
	if orphan() == nil || !slices.Contains(wlOpen(), w) {
		return
	}
	if offer != 0 {
		if !slices.Contains(w.dnd.offers[offer], wlOwn) {
			wlOrphan.Lock()
			wlOrphan.clip = nil
			wlOrphan.Unlock()
		}
		return
	}
	goSafe(func() {
		w.mu.Lock()
		empty := w.dnd.selection == 0
		w.mu.Unlock()
		clip := orphan()
		if clip == nil || !empty {
			return
		}
		w.setClipboard(*clip)
		wlOrphan.Lock()
		if wlOrphan.clip == clip {
			wlOrphan.clip = nil
		}
		wlOrphan.Unlock()
	})
}

// held is the clipboard w holds, if it does.
func (w *wlWindow) held() (clipData, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.clip.sources[w.clip.source], w.clip.source != 0
}

// wlClipboard is the clipboard, read through the window the user last
// acted in, unless one of the program's holds it, reporting whether any
// window is open on Wayland.
func wlClipboard() (clipData, bool, error) {
	open := wlOpen()
	if len(open) == 0 {
		return clipData{}, false, nil
	}
	for _, w := range open {
		if clip, held := w.held(); held {
			return clip, true, nil
		}
	}
	if clip := orphan(); clip != nil {
		return *clip, true, nil
	}
	clip, err := open[len(open)-1].clipboard()
	return clip, true, err
}

// wlSetClipboard puts clip on the clipboard through the window the user
// last acted in, reporting whether any window is open on Wayland.
func wlSetClipboard(clip clipData) (bool, error) {
	open := wlOpen()
	if len(open) == 0 {
		return false, nil
	}
	wlOrphan.Lock()
	wlOrphan.clip = nil
	wlOrphan.Unlock()
	return true, open[len(open)-1].setClipboard(clip)
}

// wlOwn is the type of data that the program's data sources offer besides
// their text, which no other program's do: an offer of it is of the
// program's own data, from another of its windows.
var wlOwn = fmt.Sprintf("application/x-avrid-clipboard-%d-%d", os.Getpid(), time.Now().UnixNano())

// wlTextTypes are the types of text the window offers and takes, the
// first it finds of them.
var wlTextTypes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

func (w *wlWindow) setClipboard(clip clipData) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dataManager == 0 || w.dnd.device == 0 {
		return ErrUnsupported
	}
	c := &w.clip
	if c.sources == nil {
		c.sources = map[uint32]clipData{}
	}
	src := w.newID()
	if err := w.send(w.dataManager, 0, -1, src); err != nil {
		return err
	}
	c.sources[src], c.source = clip, src
	var types []string
	if clip.hasText() {
		types = append(types, wlTextTypes...)
	}
	if clip.HTML != "" {
		types = append(types, "text/html")
	}
	if len(clip.PNG) > 0 {
		types = append(types, "image/png")
	}
	if len(clip.Files) > 0 {
		types = append(types, "text/uri-list", "x-special/gnome-copied-files")
	}
	types = append(types, wlOwn)
	for _, t := range types {
		w.send(src, 0, -1, t)
	}
	// The compositor takes the selection from a window the user acts in,
	// the serial of whose last input it is given.
	return w.send(w.dnd.device, 1, -1, src, w.input)
}

func (w *wlWindow) clipboard() (clipData, error) {
	w.mu.Lock()
	if w.dnd.device == 0 {
		w.mu.Unlock()
		return clipData{}, ErrUnsupported
	}
	if w.clip.source != 0 {
		defer w.mu.Unlock()
		return w.clip.sources[w.clip.source], nil
	}
	offer := w.dnd.selection
	types := w.dnd.offers[offer]
	w.mu.Unlock()
	var clip clipData
	if offer == 0 {
		return clip, nil
	}
	for _, t := range wlTextTypes {
		if slices.Contains(types, t) {
			b, err := w.receive(offer, t)
			if err != nil {
				return clipData{}, err
			}
			clip.Text = string(b)
			break
		}
	}
	if slices.Contains(types, "text/html") {
		if b, err := w.receive(offer, "text/html"); err == nil {
			clip.HTML = string(b)
		}
	}
	if slices.Contains(types, "image/png") {
		if b, err := w.receive(offer, "image/png"); err == nil {
			clip.PNG = b
		}
	}
	if slices.Contains(types, "text/uri-list") {
		if b, err := w.receive(offer, "text/uri-list"); err == nil {
			clip.Files = uriPaths(string(b))
		}
	}
	return clip, nil
}

// receive reads the data of type typ of offer, the selection, unless
// another has taken its place.
func (w *wlWindow) receive(offer uint32, typ string) ([]byte, error) {
	r, wr, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	w.mu.Lock()
	if w.dnd.selection != offer {
		w.mu.Unlock()
		wr.Close()
		return nil, nil
	}
	err = w.send(offer, 1, int(wr.Fd()), typ)
	w.mu.Unlock()
	wr.Close()
	if err != nil {
		return nil, err
	}
	r.SetReadDeadline(time.Now().Add(clipWait))
	b, err := io.ReadAll(io.LimitReader(r, clipLimit+1))
	switch {
	case os.IsTimeout(err):
		return nil, errClipTimeout
	case len(b) > clipLimit:
		return nil, errClipTooBig
	}
	return b, err
}

// sourceEvent handles event op of data source src, taking the descriptor
// a send event comes with from fds and returning the rest.
func (w *wlWindow) sourceEvent(src uint32, op uint16, a wlArgs, fds []int) []int {
	c := &w.clip
	switch op {
	case 1: // send
		typ := a.str()
		if len(fds) == 0 {
			break
		}
		f := os.NewFile(uintptr(fds[0]), "clipboard")
		fds = fds[1:]
		clip := c.sources[src]
		var data string
		switch {
		case strings.HasPrefix(typ, "text/html"):
			data = clip.HTML
		case typ == "image/png":
			data = string(clip.PNG)
		case typ == "text/uri-list":
			data = fileURLs(clip.Files, "\r\n")
		case typ == "x-special/gnome-copied-files":
			data = "copy\n" + fileURLs(clip.Files, "\n")
		case slices.Contains(wlTextTypes, typ):
			data = clip.Text
		}
		// The program pasting reads it as the window writes it, which
		// takes as long as it takes: not on the reader's goroutine.
		goSafe(func() {
			f.WriteString(data)
			f.Close()
		})
	case 2: // cancelled
		delete(c.sources, src)
		if c.source == src {
			c.source = 0
		}
		w.send(src, 1, -1)
	}
	return fds
}
