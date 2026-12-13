//go:build linux && (amd64 || arm64)

package window

import (
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

// wlClip is the window's part in the compositor's selection, under its
// mu: the data sources it set the selection to that the compositor has
// yet to cancel, with the text each offers, and source, the one that is
// the selection, if one is.
type wlClip struct {
	sources map[uint32]Clip
	source  uint32
}

// wlTextTypes are the types of text the window offers and takes, the
// first it finds of them.
var wlTextTypes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

func (w *wlWindow) setClipboard(clip Clip) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dataManager == 0 || w.dnd.device == 0 {
		return ErrUnsupported
	}
	c := &w.clip
	if c.sources == nil {
		c.sources = map[uint32]Clip{}
	}
	src := w.newID()
	if err := w.send(w.dataManager, 0, -1, src); err != nil {
		return err
	}
	c.sources[src], c.source = clip, src
	types := wlTextTypes
	if clip.HTML != "" {
		types = append(slices.Clip(types), "text/html")
	}
	for _, t := range types {
		w.send(src, 0, -1, t)
	}
	// The compositor takes the selection from a window the user acts in,
	// the serial of whose last input it is given.
	return w.send(w.dnd.device, 1, -1, src, w.input)
}

func (w *wlWindow) clipboard() (Clip, error) {
	w.mu.Lock()
	if w.dnd.device == 0 {
		w.mu.Unlock()
		return Clip{}, ErrUnsupported
	}
	if w.clip.source != 0 {
		defer w.mu.Unlock()
		return w.clip.sources[w.clip.source], nil
	}
	offer := w.dnd.selection
	types := w.dnd.offers[offer]
	w.mu.Unlock()
	var clip Clip
	if offer == 0 {
		return clip, nil
	}
	for _, t := range wlTextTypes {
		if slices.Contains(types, t) {
			b, err := w.receive(offer, t)
			if err != nil {
				return Clip{}, err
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
	b, err := io.ReadAll(r)
	if os.IsTimeout(err) {
		return nil, errClipTimeout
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
		data := clip.Text
		if strings.HasPrefix(typ, "text/html") {
			data = clip.HTML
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
