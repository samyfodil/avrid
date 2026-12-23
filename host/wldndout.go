//go:build linux && (amd64 || arm64)

package host

import "os"

// wlDragOut is the window's drag out of it by its data device, as its
// source: the data of each type it offers, and the action the compositor
// last said the drop would take.
type wlDragOut struct {
	source uint32
	data   map[string][]byte
	action uint32
}

// wlOffer is the data a drag out offers by type, as Chrome's Wayland
// exchange data provider lists it: the files' URIs first, then the URL,
// the markup and last the text, which a drag of files offers none of.
func wlOffer(o offer) ([]string, map[string][]byte) {
	var types []string
	data := map[string][]byte{}
	put := func(t, v string) {
		types = append(types, t)
		data[t] = []byte(v)
	}
	if len(o.files) > 0 {
		put("text/uri-list", fileURLs(o.files, "\r\n"))
	}
	if o.url != "" {
		put("text/x-moz-url", o.url)
	}
	if o.hasHTML {
		put("text/html", o.html)
	}
	if o.hasText && len(o.files) == 0 {
		put("text/plain;charset=utf-8", o.text)
		put("text/plain", o.text)
	}
	return types, data
}

// Wayland's drag and drop actions.
const (
	wlActionCopy = 1
	wlActionMove = 2
)

// dragOut starts dragging o out of the window with a data source the
// compositor runs the drag of, for the press of the main button held.
func (w *wlWindow) dragOut(o offer, ops int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dataManager == 0 || w.dnd.device == 0 {
		return ErrUnsupported
	}
	if w.out.source != 0 {
		return errDragging
	}
	if w.press == 0 {
		return errNotHeld
	}
	types, data := wlOffer(o)
	src := w.newID()
	if err := w.send(w.dataManager, 0, -1, src); err != nil { // create_data_source
		return err
	}
	for _, t := range types {
		w.send(src, 0, -1, t) // offer
	}
	if w.dnd.version >= 3 {
		var actions uint32
		if ops&opCopy != 0 {
			actions |= wlActionCopy
		}
		if ops&opMove != 0 {
			actions |= wlActionMove
		}
		if actions == 0 {
			actions = wlActionCopy
		}
		w.send(src, 2, -1, actions) // set_actions
	}
	if err := w.send(w.dnd.device, 0, -1, src, w.surface, uint32(0), w.press); err != nil { // start_drag
		return err
	}
	w.out = wlDragOut{source: src, data: data}
	return nil
}

// outEvent handles event op of the drag out's data source, taking the
// descriptor a send event comes with from fds and returning the rest,
// adding the DragEnd that ends it to out.
func (w *wlWindow) outEvent(op uint16, a wlArgs, fds []int, out []Event) ([]Event, []int) {
	d := &w.out
	end := func(effect string) {
		w.send(d.source, 1, -1) // destroy
		*d = wlDragOut{}
		out = append(out, Event{Kind: DragEnd, Effect: effect})
	}
	switch op {
	case 1: // send
		typ := a.str()
		if len(fds) == 0 {
			break
		}
		f := os.NewFile(uintptr(fds[0]), "drag")
		fds = fds[1:]
		b := d.data[typ]
		goSafe(func() {
			f.Write(b)
			f.Close()
		})
	case 2: // cancelled
		end("none")
	case 3: // dnd_drop_performed
		if w.dnd.version < 3 {
			end("copy")
		}
	case 4: // dnd_finished
		effect := "copy"
		if d.action&wlActionMove != 0 && d.action&wlActionCopy == 0 {
			effect = "move"
		}
		end(effect)
	case 5: // action
		d.action = a.u32()
	}
	return out, fds
}
