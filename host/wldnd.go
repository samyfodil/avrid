//go:build linux && (amd64 || arm64)

package host

import (
	"io"
	"os"
	"slices"
	"time"
)

// wlDnd is what the window keeps of the drags other clients make over
// it, and of the selection, under its mu: the offers the compositor
// made, with the types of data they carry, the one of the drag over the
// surface, and what it carries once that is read.
type wlDnd struct {
	device, version uint32
	offers          map[uint32][]string
	offer           uint32
	selection       uint32
	gen             int
	data            dropped
	have, dropped   bool
	x, y            float64
}

// wlDndTypes are the types of data the window reads of a drag, as
// Chrome's WaylandExchangeDataProvider takes them.
var wlDndTypes = []string{"text/plain;charset=utf-8", "text/plain", "text/uri-list", "text/x-moz-url", "text/html", "text/html;charset=utf-8"}

// wlDndActionCopy is wl_data_device_manager's copy action.
const wlDndActionCopy = 1

// dndEvent handles event op of the data device, adding the window's
// events to out.
func (w *wlWindow) dndEvent(op uint16, a wlArgs, out []Event) []Event {
	d := &w.dnd
	switch op {
	case 0: // data_offer
		if d.offers == nil {
			d.offers = map[uint32][]string{}
		}
		d.offers[a.u32()] = nil
	case 1: // enter
		serial, surface := a.u32(), a.u32()
		d.x, d.y = a.fixed(), a.fixed()
		d.offer, d.data, d.have, d.dropped = a.u32(), dropped{}, false, false
		d.gen++
		if surface != w.surface {
			break
		}
		types := d.offers[d.offer]
		i := slices.IndexFunc(wlDndTypes, func(t string) bool { return slices.Contains(types, t) })
		if i < 0 {
			break
		}
		w.send(d.offer, 0, -1, serial, wlDndTypes[i])
		if d.version >= 3 {
			w.send(d.offer, 4, -1, uint32(wlDndActionCopy), uint32(wlDndActionCopy))
		}
		offer, gen := d.offer, d.gen
		goSafe(func() { w.receiveDrop(offer, slices.Clone(types), gen) })
	case 2: // leave
		if d.have && !d.dropped && !d.data.empty() {
			out = append(out, Event{Kind: DragLeave})
		}
		if !d.dropped {
			w.dropOffer(d.offer)
		}
		d.offer, d.data, d.have = 0, dropped{}, false
		d.gen++
	case 3: // motion
		a.u32()
		d.x, d.y = a.fixed(), a.fixed()
		if d.have && !d.data.empty() {
			out = append(out, d.data.event(Event{Kind: DragOver, X: d.x, Y: d.y}))
		}
	case 4: // drop
		d.dropped = true
		if d.have {
			out = w.dropped(out)
		}
	case 5: // selection
		if d.selection != 0 {
			w.dropOffer(d.selection)
		}
		d.selection = a.u32()
		w.selected(d.selection)
	}
	return out
}

// dropped ends the drop of the drag over the window, whose data is
// read: Drop if it carries any, and the offer's end.
func (w *wlWindow) dropped(out []Event) []Event {
	d := &w.dnd
	if !d.data.empty() {
		out = append(out, d.data.event(Event{Kind: Drop, X: d.x, Y: d.y}))
		if d.version >= 3 {
			w.send(d.offer, 3, -1)
		}
	}
	w.dropOffer(d.offer)
	d.offer, d.data, d.have = 0, dropped{}, false
	d.gen++
	return out
}

func (w *wlWindow) dropOffer(id uint32) {
	if _, ok := w.dnd.offers[id]; ok && id != 0 {
		delete(w.dnd.offers, id)
		w.send(id, 2, -1)
	}
}

// receiveDrop reads what offer, of types, carries, for the drag gen
// counts, and reports the drag with it.
func (w *wlWindow) receiveDrop(offer uint32, types []string, gen int) {
	data := waylandDrop(func(t string) bool { return slices.Contains(types, t) }, func(t string) []byte {
		r, wr, err := os.Pipe()
		if err != nil {
			return nil
		}
		defer r.Close()
		err = w.send(offer, 1, int(wr.Fd()), t)
		wr.Close()
		if err != nil {
			return nil
		}
		r.SetReadDeadline(time.Now().Add(2 * time.Second))
		b, err := io.ReadAll(io.LimitReader(r, dragLimit))
		if err != nil {
			return nil
		}
		return b
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	d := &w.dnd
	if d.gen != gen || w.dead {
		return
	}
	d.data, d.have = data, true
	var out []Event
	if d.dropped {
		out = w.dropped(out)
	} else if !data.empty() {
		out = append(out, data.event(Event{Kind: DragOver, X: d.x, Y: d.y}))
	}
	for _, e := range out {
		w.events <- e
	}
	stirred()
}
