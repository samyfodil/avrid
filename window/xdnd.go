//go:build linux

package window

import (
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// xdnd is what the window keeps of the XDND protocol, by which other
// programs drag files over it: the atoms it speaks, and the messages
// and selection replies the event reader passes on, which a goroutine
// of its own answers, as they need round trips.
type xdnd struct {
	xdndAtoms
	msgs chan [32]byte
	// ready is set once the atoms are, for the event reader.
	ready atomic.Bool
}

type xdndAtoms struct {
	aware, enter, position, status, leave, drop, finished, selection, typeList, actionCopy, uriList, data uint32
}

// xdndVersion is the version of XDND the window speaks.
const xdndVersion = 5

// initDnd interns XDND's atoms, says the window takes drops, and starts
// answering the messages of drags.
func (w *x11Window) initDnd() error {
	d := &w.dnd
	for name, a := range map[string]*uint32{
		"XdndAware": &d.aware, "XdndEnter": &d.enter, "XdndPosition": &d.position, "XdndStatus": &d.status,
		"XdndLeave": &d.leave, "XdndDrop": &d.drop, "XdndFinished": &d.finished, "XdndSelection": &d.selection,
		"XdndTypeList": &d.typeList, "XdndActionCopy": &d.actionCopy, "text/uri-list": &d.uriList,
		"AVRID_DROP": &d.data,
	} {
		v, err := w.atom(name)
		if err != nil {
			return err
		}
		*a = v
	}
	if err := w.property(d.aware, 4, 32, u32s(xdndVersion)); err != nil { // ATOM
		return err
	}
	d.ready.Store(true)
	goSafe(w.dndLoop)
	return nil
}

// dndMessage reports whether event pkt is one of XDND's, passing it on
// to dndLoop if it is.
func (w *x11Window) dndMessage(pkt []byte) bool {
	d := &w.dnd
	if !d.ready.Load() {
		return false
	}
	switch code := pkt[0] & 0x7f; {
	case code == 33:
		switch le.Uint32(pkt[8:]) {
		case d.enter, d.position, d.leave, d.drop:
		default:
			return false
		}
	case code == 31:
		if le.Uint32(pkt[12:]) != d.selection {
			return false
		}
	default:
		return false
	}
	select {
	case d.msgs <- [32]byte(pkt):
	default:
	}
	return true
}

// dndLoop answers the messages of drags over the window, as XDND has a
// target do, and reports the drags of files as events.
func (w *x11Window) dndLoop() {
	d := &w.dnd
	var source uint32
	var files bool
	var paths []string
	var fetched bool
	var x, y float64
	// fetch asks the source for the paths of what it drags, as of time
	// t, and waits for them.
	fetch := func(t uint32) []string {
		if w.send(request(24, 0, u32s(w.win, d.selection, d.uriList, d.data, t))) != nil {
			return nil
		}
		timeout := time.After(time.Second)
		for {
			select {
			case m, ok := <-d.msgs:
				if !ok {
					return nil
				}
				if m[0]&0x7f != 31 {
					continue
				}
				if le.Uint32(m[20:]) == 0 {
					return nil
				}
				rep, err := w.call(request(20, 1, u32s(w.win, d.data, 0, 0, 1<<20)))
				if err != nil || rep[1] != 8 {
					return nil
				}
				n := int(le.Uint32(rep[16:]))
				return uriPaths(string(rep[32 : 32+n]))
			case <-timeout:
				return nil
			}
		}
	}
	reply := func(typ uint32, data ...uint32) {
		ev := make([]byte, 32)
		ev[0], ev[1] = 33, 32
		le.PutUint32(ev[4:], source)
		le.PutUint32(ev[8:], typ)
		copy(ev[12:], u32s(data...))
		w.send(request(25, 0, u32s(source, 0), ev))
	}
	for m := range d.msgs {
		if m[0]&0x7f != 33 {
			continue
		}
		l := func(i int) uint32 { return le.Uint32(m[12+4*i:]) }
		switch le.Uint32(m[8:]) {
		case d.enter:
			source, paths, fetched = l(0), nil, false
			types := []uint32{l(2), l(3), l(4)}
			if l(1)&1 != 0 {
				if rep, err := w.call(request(20, 0, u32s(source, d.typeList, 4, 0, 1024))); err == nil && rep[1] == 32 {
					types = types[:0]
					for i := range int(le.Uint32(rep[16:])) {
						types = append(types, le.Uint32(rep[32+4*i:]))
					}
				}
			}
			files = slices.Contains(types, d.uriList)
		case d.position:
			if l(0) != source {
				continue
			}
			if files && !fetched {
				paths, fetched = fetch(l(3)), true
			}
			rx, ry := int16(l(2)>>16), int16(l(2))
			if rep, err := w.call(request(40, 0, u32s(w.root, w.win), []byte{byte(rx), byte(uint16(rx) >> 8), byte(ry), byte(uint16(ry) >> 8)})); err == nil {
				x, y = float64(int16(le.Uint16(rep[12:]))), float64(int16(le.Uint16(rep[14:])))
			}
			if len(paths) == 0 {
				reply(d.status, w.win, 0, 0, 0, 0)
				continue
			}
			reply(d.status, w.win, 1|2, 0, 0, d.actionCopy)
			w.event(Event{Kind: DragOver, X: x, Y: y, Paths: paths})
		case d.leave:
			if l(0) == source && len(paths) > 0 {
				w.event(Event{Kind: DragLeave})
			}
			source, paths = 0, nil
		case d.drop:
			if l(0) != source {
				continue
			}
			if files && !fetched {
				paths, fetched = fetch(l(2)), true
			}
			if len(paths) > 0 {
				w.event(Event{Kind: Drop, X: x, Y: y, Paths: paths})
				reply(d.finished, w.win, 1, d.actionCopy)
			} else {
				reply(d.finished, w.win, 0, 0)
			}
			source, paths = 0, nil
		}
	}
}

// event sends e to the window's events, unless they are closed.
func (w *x11Window) event(e Event) {
	w.evMu.Lock()
	defer w.evMu.Unlock()
	if !w.evClosed {
		w.events <- e
		stirred()
	}
}

// uriPaths are the paths of the local files of a text/uri-list.
func uriPaths(list string) []string {
	var paths []string
	for line := range strings.SplitSeq(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || u.Host != "" && u.Host != "localhost" {
			continue
		}
		paths = append(paths, u.Path)
	}
	return paths
}
