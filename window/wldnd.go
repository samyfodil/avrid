//go:build linux && (amd64 || arm64)

package window

import (
	"io"
	"os"
	"slices"
	"time"
)

// wlDnd is what the window keeps of the drags other clients make over
// it, and of the selection, under its mu: the offers the compositor
// made, with the types of data they carry, the one of the drag over the
// surface, and the paths of the files it carries once they are read.
type wlDnd struct {
	device, version uint32
	offers          map[uint32][]string
	offer           uint32
	selection       uint32
	gen             int
	paths           []string
	have, dropped   bool
	x, y            float64
}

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
		d.offer, d.paths, d.have, d.dropped = a.u32(), nil, false, false
		d.gen++
		if surface != w.surface || !slices.Contains(d.offers[d.offer], "text/uri-list") {
			break
		}
		w.send(d.offer, 0, -1, serial, "text/uri-list")
		if d.version >= 3 {
			w.send(d.offer, 4, -1, uint32(wlDndActionCopy), uint32(wlDndActionCopy))
		}
		goSafe(func() { w.receivePaths(d.offer, d.gen) })
	case 2: // leave
		if d.have && !d.dropped {
			out = append(out, Event{Kind: DragLeave})
		}
		if !d.dropped {
			w.dropOffer(d.offer)
		}
		d.offer, d.paths, d.have = 0, nil, false
		d.gen++
	case 3: // motion
		a.u32()
		d.x, d.y = a.fixed(), a.fixed()
		if d.have && len(d.paths) > 0 {
			out = append(out, Event{Kind: DragOver, X: d.x, Y: d.y, Paths: d.paths})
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

// dropped ends the drop of the drag over the window, whose paths are
// read: Drop if it carries files, and the offer's end.
func (w *wlWindow) dropped(out []Event) []Event {
	d := &w.dnd
	if len(d.paths) > 0 {
		out = append(out, Event{Kind: Drop, X: d.x, Y: d.y, Paths: d.paths})
		if d.version >= 3 {
			w.send(d.offer, 3, -1)
		}
	}
	w.dropOffer(d.offer)
	d.offer, d.paths, d.have = 0, nil, false
	d.gen++
	return out
}

func (w *wlWindow) dropOffer(id uint32) {
	if _, ok := w.dnd.offers[id]; ok && id != 0 {
		delete(w.dnd.offers, id)
		w.send(id, 2, -1)
	}
}

// receivePaths reads the paths of the files offer carries, for the drag
// gen counts, and reports the drag with them.
func (w *wlWindow) receivePaths(offer uint32, gen int) {
	var paths []string
	if r, wr, err := os.Pipe(); err == nil {
		err = w.send(offer, 1, int(wr.Fd()), "text/uri-list")
		wr.Close()
		if err == nil {
			r.SetReadDeadline(time.Now().Add(2 * time.Second))
			if b, err := io.ReadAll(io.LimitReader(r, 1<<20)); err == nil {
				paths = uriPaths(string(b))
			}
		}
		r.Close()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	d := &w.dnd
	if d.gen != gen || w.dead {
		return
	}
	d.paths, d.have = paths, true
	var out []Event
	if d.dropped {
		out = w.dropped(out)
	} else if len(paths) > 0 {
		out = append(out, Event{Kind: DragOver, X: d.x, Y: d.y, Paths: paths})
	}
	for _, e := range out {
		w.events <- e
	}
	stirred()
}
