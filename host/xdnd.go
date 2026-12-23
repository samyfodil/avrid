//go:build linux

package host

import (
	"slices"
	"sync/atomic"
	"time"
)

// xdnd is what the window keeps of the XDND protocol, by which other
// programs drag data over it: the atoms it speaks, and the messages
// and selection replies the event reader passes on, which a goroutine
// of its own answers, as they need round trips.
type xdnd struct {
	xdndAtoms
	msgs chan [32]byte
	// ready is set once the atoms are, for the event reader.
	ready atomic.Bool
}

type xdndAtoms struct {
	aware, enter, position, status, leave, drop, finished, selection, typeList, actionCopy, data uint32
	// types are the atoms of dndTypes.
	types map[string]uint32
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
		"XdndTypeList": &d.typeList, "XdndActionCopy": &d.actionCopy, "AVRID_DROP": &d.data,
	} {
		v, err := w.atom(name)
		if err != nil {
			return err
		}
		*a = v
	}
	d.types = map[string]uint32{}
	for _, name := range dndTypes {
		v, err := w.atom(name)
		if err != nil {
			return err
		}
		d.types[name] = v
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

// dndTypes are the types of data the window reads of a drag.
var dndTypes = []string{"text/uri-list", "UTF8_STRING", "STRING", "TEXT", "text/plain", "text/plain;charset=utf-8", "text/x-moz-url", "text/html"}

// dndLoop answers the messages of drags over the window, as XDND has a
// target do, and reports what they carry as events.
func (w *x11Window) dndLoop() {
	d := &w.dnd
	var source uint32
	var types []uint32
	var data *dropped
	var x, y float64
	var pending [][32]byte
	next := func() ([32]byte, bool) {
		if len(pending) > 0 {
			m := pending[0]
			pending = pending[1:]
			return m, true
		}
		m, ok := <-d.msgs
		return m, ok
	}
	// fetch asks the source for its data of type t as of time tm, and
	// waits for it, keeping the messages that come meanwhile for later.
	fetch := func(t string, tm uint32) []byte {
		if w.send(request(24, 0, u32s(w.win, d.selection, d.types[t], d.data, tm))) != nil {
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
					pending = append(pending, m)
					continue
				}
				if le.Uint32(m[20:]) == 0 {
					return nil
				}
				rep, err := w.call(request(20, 1, u32s(w.win, d.data, 0, 0, dragLimit/4)))
				if err != nil || rep[1] != 8 {
					return nil
				}
				n := int(le.Uint32(rep[16:]))
				return rep[32 : 32+n]
			case <-timeout:
				return nil
			}
		}
	}
	read := func(tm uint32) *dropped {
		dd := x11Drop(func(t string) bool { return slices.Contains(types, d.types[t]) }, func(t string) []byte { return fetch(t, tm) })
		return &dd
	}
	reply := func(typ uint32, data ...uint32) {
		ev := make([]byte, 32)
		ev[0], ev[1] = 33, 32
		le.PutUint32(ev[4:], source)
		le.PutUint32(ev[8:], typ)
		copy(ev[12:], u32s(data...))
		w.send(request(25, 0, u32s(source, 0), ev))
	}
	for {
		m, ok := next()
		if !ok {
			return
		}
		if m[0]&0x7f != 33 {
			continue
		}
		l := func(i int) uint32 { return le.Uint32(m[12+4*i:]) }
		switch le.Uint32(m[8:]) {
		case d.enter:
			source, data = l(0), nil
			types = []uint32{l(2), l(3), l(4)}
			if l(1)&1 != 0 {
				if rep, err := w.call(request(20, 0, u32s(source, d.typeList, 4, 0, 1024))); err == nil && rep[1] == 32 {
					types = types[:0]
					for i := range int(le.Uint32(rep[16:])) {
						types = append(types, le.Uint32(rep[32+4*i:]))
					}
				}
			}
		case d.position:
			if l(0) != source {
				continue
			}
			if data == nil {
				data = read(l(3))
			}
			rx, ry := int16(l(2)>>16), int16(l(2))
			if rep, err := w.call(request(40, 0, u32s(w.root, w.win), []byte{byte(rx), byte(uint16(rx) >> 8), byte(ry), byte(uint16(ry) >> 8)})); err == nil {
				x, y = float64(int16(le.Uint16(rep[12:]))), float64(int16(le.Uint16(rep[14:])))
			}
			if data.empty() {
				reply(d.status, w.win, 0, 0, 0, 0)
				continue
			}
			reply(d.status, w.win, 1|2, 0, 0, d.actionCopy)
			w.event(data.event(Event{Kind: DragOver, X: x, Y: y}))
		case d.leave:
			if l(0) == source && data != nil && !data.empty() {
				w.event(Event{Kind: DragLeave})
			}
			source, data = 0, nil
		case d.drop:
			if l(0) != source {
				continue
			}
			if data == nil {
				data = read(l(2))
			}
			if !data.empty() {
				w.event(data.event(Event{Kind: Drop, X: x, Y: y}))
				reply(d.finished, w.win, 1, d.actionCopy)
			} else {
				reply(d.finished, w.win, 0, 0)
			}
			source, data = 0, nil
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
