//go:build linux

package host

import (
	"errors"
	"sync/atomic"
	"time"
	"unicode/utf16"
)

// xdndOut is the window's drag out of it by XDND, as its source: the
// phase it is in, and the messages the event reader passes on to the
// goroutine that runs it.
type xdndOut struct {
	// phase is 0 with no drag out, dragging while the button is held,
	// and dropped from its release until the target is done with it.
	phase atomic.Int32
	msgs  chan [32]byte
	atoms struct {
		move, link, actionList, targets, netscape uint32
	}
}

const (
	outDragging = 1 + iota
	outDropped
)

// x11Offer is the data a drag out offers by its targets' atoms, as
// Chrome's X11 exchange data provider sets it.
func (w *x11Window) x11Offer(o offer) (map[uint32][]byte, []uint32, error) {
	data := map[uint32][]byte{}
	var types []uint32
	put := func(name string, b []byte) error {
		a, err := w.atom(name)
		if err != nil {
			return err
		}
		if _, ok := data[a]; !ok {
			types = append(types, a)
		}
		data[a] = b
		return nil
	}
	var err error
	if o.hasText {
		for _, t := range []string{"text/plain", "TEXT", "STRING", "UTF8_STRING"} {
			err = errors.Join(err, put(t, []byte(o.text)))
		}
	}
	if o.url != "" {
		err = errors.Join(err, put("text/x-moz-url", utf16LE(o.url+"\n"+o.title)),
			put("_NETSCAPE_URL", []byte(o.url+"\n"+o.title)))
	}
	if o.hasHTML {
		err = errors.Join(err, put("text/html", append([]byte{0xff, 0xfe}, utf16LE(o.html)...)))
	}
	if len(o.files) > 0 {
		err = errors.Join(err, put("text/uri-list", []byte(fileURLs(o.files, "\n"))))
	}
	return data, types, err
}

// utf16LE is s as little-endian UTF-16.
func utf16LE(s string) []byte {
	us := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(us))
	for i, u := range us {
		le.PutUint16(b[2*i:], u)
	}
	return b
}

// dragOut starts dragging o out of the window as XDND's source, for the
// operations ops allows.
func (w *x11Window) dragOut(o offer, ops int) error {
	d, out := &w.dnd, &w.out
	if !d.ready.Load() {
		return ErrUnsupported
	}
	if ops == 0 {
		return errors.New("window: a drag out that allows nothing")
	}
	if !out.phase.CompareAndSwap(0, outDragging) {
		return errDragging
	}
	fail := func(err error) error {
		out.phase.Store(0)
		return err
	}
	a := &out.atoms
	for name, p := range map[string]*uint32{"XdndActionMove": &a.move, "XdndActionLink": &a.link, "XdndActionList": &a.actionList,
		"TARGETS": &a.targets} {
		v, err := w.atom(name)
		if err != nil {
			return fail(err)
		}
		*p = v
	}
	data, types, err := w.x11Offer(o)
	if err != nil {
		return fail(err)
	}
	var actions []uint32
	for _, op := range []int{opCopy, opMove, opLink} {
		if ops&op != 0 {
			actions = append(actions, w.xdndAction(op))
		}
	}
	if err := w.send(request(22, 0, u32s(w.win, d.selection, 0)), // SetSelectionOwner
		changeProperty(w.win, d.typeList, 4, 32, u32s(types...)), changeProperty(w.win, a.actionList, 4, 32, u32s(actions...))); err != nil {
		return fail(err)
	}
	goSafe(func() { w.dragOutLoop(data, types, actions[0]) })
	return nil
}

// xdndAction is the XDND action of drag operation op.
func (w *x11Window) xdndAction(op int) uint32 {
	switch op {
	case opMove:
		return w.out.atoms.move
	case opLink:
		return w.out.atoms.link
	}
	return w.dnd.actionCopy
}

// outMessage reports whether event pkt is the drag out's, passing it on
// to dragOutLoop if it is: while the button is held, the pointer's
// moves, the main button's release and Escape, and then the target's
// messages and requests for the drag's data.
func (w *x11Window) outMessage(pkt []byte) bool {
	out := &w.out
	phase := out.phase.Load()
	if phase == 0 {
		return false
	}
	switch code := pkt[0] & 0x7f; code {
	case 2:
		if key, _ := w.keys.lookup(pkt[1], le.Uint16(pkt[28:])); phase != outDragging || key != "Escape" {
			return false
		}
	case 4, 6:
		if phase != outDragging {
			return false
		}
	case 5:
		if phase != outDragging || pkt[1] != 1 {
			return false
		}
	case 30:
		if le.Uint32(pkt[16:]) != w.dnd.selection {
			return false
		}
	case 33:
		if t := le.Uint32(pkt[8:]); t != w.dnd.status && t != w.dnd.finished {
			return false
		}
	default:
		return false
	}
	select {
	case out.msgs <- [32]byte(pkt):
	default:
	}
	return true
}

// dragOutLoop runs the drag out as XDND has its source do: over each
// window that takes drops it sends XdndEnter, then XdndPosition as the
// pointer moves, waiting for each XdndStatus; at the button's release
// XdndDrop if the window took the drag, else XdndLeave; and it answers
// the target's requests for the data meanwhile. It ends with DragEnd
// once XdndFinished comes, or the target is long in sending it.
func (w *x11Window) dragOutLoop(data map[uint32][]byte, types []uint32, action uint32) {
	d, out := &w.dnd, &w.out
	var target, version, picked uint32
	var accepted, waiting, moved, released bool
	var root uint32
	send := func(typ uint32, l ...uint32) {
		ev := make([]byte, 32)
		ev[0], ev[1] = 33, 32
		le.PutUint32(ev[4:], target)
		le.PutUint32(ev[8:], typ)
		copy(ev[12:], u32s(append([]uint32{w.win}, l...)...))
		w.send(request(25, 0, u32s(target, 0), ev))
	}
	position := func() {
		send(d.position, 0, root, 0, action)
		waiting, moved = true, false
	}
	over := func(rx, ry int16) {
		root = uint32(uint16(rx))<<16 | uint32(uint16(ry))
		t, v := w.xdndTarget()
		if t != target {
			if target != 0 {
				send(d.leave, 0)
			}
			target, version, accepted, picked, waiting = t, v, false, 0, false
			if target != 0 {
				more := uint32(0)
				if len(types) > 3 {
					more = 1
				}
				ts := append(types[:min(len(types), 3):min(len(types), 3)], 0, 0, 0)
				send(d.enter, version<<24|more, ts[0], ts[1], ts[2])
			}
		}
		if target == 0 {
			return
		}
		if waiting {
			moved = true
			return
		}
		position()
	}
	end := func(effect string) {
		out.phase.Store(0)
		w.event(Event{Kind: DragEnd, Effect: effect})
	}
	// release ends the drag at the button's release: a drop where the
	// target took it, else a leave.
	release := func() bool {
		if target == 0 || !accepted {
			if target != 0 {
				send(d.leave, 0)
			}
			end("none")
			return true
		}
		send(d.drop, 0, 0)
		return false
	}
	if rep, err := w.call(request(38, 0, u32s(w.root))); err == nil { // QueryPointer
		over(int16(le.Uint16(rep[16:])), int16(le.Uint16(rep[18:])))
	}
	var timeout <-chan time.Time
	for {
		var m [32]byte
		var ok bool
		select {
		case m, ok = <-out.msgs:
			if !ok {
				out.phase.Store(0)
				return
			}
		case <-timeout:
			end(w.effectOfAction(picked, accepted))
			return
		}
		switch m[0] & 0x7f {
		case 2:
			if target != 0 {
				send(d.leave, 0)
			}
			end("none")
			return
		case 6:
			over(int16(le.Uint16(m[20:])), int16(le.Uint16(m[22:])))
		case 5:
			// The target's answer to the last position decides, as XDND
			// has the source wait for it.
			out.phase.Store(outDropped)
			timeout = time.After(10 * time.Second)
			if waiting {
				released = true
				continue
			}
			if release() {
				return
			}
		case 30:
			w.answerOut(m, data, types)
		case 33:
			l := func(i int) uint32 { return le.Uint32(m[12+4*i:]) }
			if l(0) != target {
				continue
			}
			switch le.Uint32(m[8:]) {
			case d.status:
				accepted, waiting = l(1)&1 != 0, false
				if accepted {
					picked = l(4)
					if version < 2 {
						picked = d.actionCopy
					}
				}
				if released {
					released = false
					if release() {
						return
					}
				} else if moved && out.phase.Load() == outDragging {
					position()
				}
			case d.finished:
				if version >= 5 {
					accepted, picked = l(1)&1 != 0, l(2)
				}
				end(w.effectOfAction(picked, accepted))
				return
			}
		}
	}
}

// effectOfAction is the effect of a drop whose target took it with
// XDND action a.
func (w *x11Window) effectOfAction(a uint32, accepted bool) string {
	switch {
	case !accepted:
		return "none"
	case a == w.out.atoms.move:
		return "move"
	case a == w.out.atoms.link:
		return "link"
	}
	return "copy"
}

// xdndTarget is the window under the pointer that takes drops, and the
// version of XDND it speaks, 0 if there is none: the first down from the
// root, through the window manager's frames, that says it is XdndAware.
func (w *x11Window) xdndTarget() (win, version uint32) {
	at := w.root
	for range 16 {
		rep, err := w.call(request(38, 0, u32s(at))) // QueryPointer
		if err != nil {
			return 0, 0
		}
		child := le.Uint32(rep[12:])
		if child == 0 {
			return 0, 0
		}
		if rep, err := w.call(request(20, 0, u32s(child, w.dnd.aware, 4, 0, 1))); err == nil && rep[1] == 32 && le.Uint32(rep[16:]) == 1 {
			if v := le.Uint32(rep[32:]); v >= 3 {
				return child, min(v, xdndVersion)
			}
			return 0, 0
		}
		at = child
	}
	return 0, 0
}

// answerOut answers the SelectionRequest m for the drag's data, putting
// it on the requestor's property, or refusing it with no property where
// the drag has none of the type asked, or more than one request holds.
func (w *x11Window) answerOut(m [32]byte, data map[uint32][]byte, types []uint32) {
	tm, requestor, target, prop := le.Uint32(m[4:]), le.Uint32(m[12:]), le.Uint32(m[20:]), le.Uint32(m[24:])
	if prop == 0 {
		prop = target
	}
	var reqs [][]byte
	if b, ok := data[target]; ok && len(b) <= w.clipChunk() {
		reqs = append(reqs, changeProperty(requestor, prop, target, 8, b))
	} else if target == w.out.atoms.targets {
		reqs = append(reqs, changeProperty(requestor, prop, 4, 32, u32s(append([]uint32{w.out.atoms.targets}, types...)...)))
	} else {
		prop = 0
	}
	ev := make([]byte, 32)
	ev[0] = 31
	copy(ev[4:], u32s(tm, requestor, w.dnd.selection, target, prop))
	reqs = append(reqs, request(25, 0, u32s(requestor, 0), ev))
	w.send(reqs...)
}
