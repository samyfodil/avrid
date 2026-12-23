//go:build linux

package host

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// xclip is the helper window's part in X11's CLIPBOARD selection: the
// atoms of its targets, what the program holds the clipboard with,
// and the events the event reader passes on, to reading the clipboard
// (the selection's arrival and, for one sent in pieces, the pieces),
// which reads take turns at, and to the goroutine that answers other
// programs' requests for it.
type xclip struct {
	clipboard, targets, utf8, text, plain, html, incr, prop uint32
	multiple, atomPair, saveTargets, manager, null          uint32
	png, uriList, gnomeFiles                                uint32
	ready                                                   atomic.Bool
	mu                                                      sync.Mutex
	owned                                                   bool
	clip                                                    clipData
	reads                                                   sync.Mutex
	got, asked                                              chan [32]byte
}

// x11Helper is the hidden window holding the program's clipboard, opened
// as the clipboard is first used.
var x11Helper struct {
	sync.Mutex
	w *x11Window
}

// x11Clipboard is the helper window, opened again if its connection
// ended.
func x11Clipboard() (*x11Window, error) {
	h := &x11Helper
	h.Lock()
	defer h.Unlock()
	if h.w != nil {
		h.w.evMu.Lock()
		gone := h.w.evClosed
		h.w.evMu.Unlock()
		if !gone {
			return h.w, nil
		}
	}
	w, err := openX11Helper()
	if err != nil {
		return nil, err
	}
	h.w = w
	return w, nil
}

// clipChunk is the most data a piece of a selection's transfer carries,
// bytes, below the server's longest request.
func (w *x11Window) clipChunk() int { return max(w.maxReq-1024, 4096) }

// initClip interns the atoms of the clipboard.
func (w *x11Window) initClip() error {
	c := &w.clip
	for name, a := range map[string]*uint32{
		"CLIPBOARD": &c.clipboard, "TARGETS": &c.targets, "UTF8_STRING": &c.utf8, "TEXT": &c.text,
		"text/plain;charset=utf-8": &c.plain, "text/html": &c.html, "INCR": &c.incr, "AVRID_CLIP": &c.prop,
		"MULTIPLE": &c.multiple, "ATOM_PAIR": &c.atomPair, "SAVE_TARGETS": &c.saveTargets,
		"CLIPBOARD_MANAGER": &c.manager, "NULL": &c.null, "image/png": &c.png, "text/uri-list": &c.uriList,
		"x-special/gnome-copied-files": &c.gnomeFiles,
	} {
		v, err := w.atom(name)
		if err != nil {
			return err
		}
		*a = v
	}
	c.got, c.asked = make(chan [32]byte, 64), make(chan [32]byte, 64)
	c.ready.Store(true)
	return nil
}

// clipEvent reports whether event pkt is the clipboard's, passing it on
// if it is: SelectionClear, SelectionRequest and the PropertyNotify of a
// requestor to the answering goroutine, and SelectionNotify and the
// PropertyNotify of the window's own property to a read.
func (w *x11Window) clipEvent(pkt []byte) bool {
	c := &w.clip
	if !c.ready.Load() {
		return false
	}
	var to chan [32]byte
	switch pkt[0] & 0x7f {
	case 29:
		if le.Uint32(pkt[12:]) != c.clipboard {
			return false
		}
		c.mu.Lock()
		c.owned = false
		c.mu.Unlock()
		return true
	case 30:
		to = c.asked
	case 31:
		if sel := le.Uint32(pkt[12:]); sel != c.clipboard && sel != c.manager {
			return false
		}
		to = c.got
	case 28:
		if le.Uint32(pkt[4:]) != w.win {
			// A requestor taking a piece deletes its property.
			if pkt[16] != 1 {
				return false
			}
			to = c.asked
		} else if le.Uint32(pkt[8:]) == c.prop {
			to = c.got
		} else {
			return false
		}
	default:
		return false
	}
	select {
	case to <- [32]byte(pkt):
	default:
	}
	return true
}

func (w *x11Window) setClipboard(clip clipData) error {
	c := &w.clip
	if !c.ready.Load() {
		return ErrUnsupported
	}
	c.mu.Lock()
	c.clip, c.owned = clip, true
	c.mu.Unlock()
	if err := w.send(request(22, 0, u32s(w.win, c.clipboard, 0))); err != nil {
		return err
	}
	rep, err := w.call(request(23, 0, u32s(c.clipboard)))
	if err != nil {
		return err
	}
	if le.Uint32(rep[8:]) != w.win {
		c.mu.Lock()
		c.owned = false
		c.mu.Unlock()
	}
	return nil
}

func (w *x11Window) clipboard() (clipData, error) {
	c := &w.clip
	if !c.ready.Load() {
		return clipData{}, ErrUnsupported
	}
	c.reads.Lock()
	defer c.reads.Unlock()
	rep, err := w.call(request(23, 0, u32s(c.clipboard)))
	if err != nil {
		return clipData{}, err
	}
	switch owner := le.Uint32(rep[8:]); owner {
	case 0:
		return clipData{}, nil
	case w.win:
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.owned {
			return c.clip, nil
		}
	}
	var clip clipData
	targets := []uint32{c.utf8}
	if b, typ, err := w.convert(c.targets); err == nil && typ == 4 {
		targets = targets[:0]
		for i := 0; i+4 <= len(b); i += 4 {
			targets = append(targets, le.Uint32(b[i:]))
		}
	}
	for _, t := range []uint32{c.utf8, c.plain, 31} { // 31 is STRING
		if slices.Contains(targets, t) {
			b, _, err := w.convert(t)
			if err == errClipTooBig {
				break
			}
			if err != nil {
				return clipData{}, err
			}
			clip.Text = string(b)
			if t == 31 {
				clip.Text = latin1(b)
			}
			break
		}
	}
	if slices.Contains(targets, c.html) {
		if b, _, err := w.convert(c.html); err == nil {
			clip.HTML = string(b)
		}
	}
	if slices.Contains(targets, c.png) {
		if b, _, err := w.convert(c.png); err == nil {
			clip.PNG = b
		}
	}
	if slices.Contains(targets, c.uriList) {
		if b, _, err := w.convert(c.uriList); err == nil {
			clip.Files = uriPaths(string(b))
		}
	}
	return clip, nil
}

// convert asks the clipboard's owner for its selection as target and
// reads it, in pieces if the owner sends it so, with the type it has.
func (w *x11Window) convert(target uint32) ([]byte, uint32, error) {
	c := &w.clip
	for len(c.got) > 0 {
		<-c.got
	}
	if err := w.send(request(24, 0, u32s(w.win, c.clipboard, target, c.prop, 0))); err != nil {
		return nil, 0, err
	}
	timeout := time.NewTimer(clipWait)
	defer timeout.Stop()
	for {
		select {
		case m := <-c.got:
			if m[0]&0x7f != 31 || le.Uint32(m[16:]) != target {
				continue
			}
			if le.Uint32(m[20:]) == 0 {
				return nil, 0, nil
			}
			b, typ, err := w.takeProperty()
			if err != nil || typ != c.incr {
				return b, typ, err
			}
			return w.incoming(timeout)
		case <-timeout.C:
			return nil, 0, errClipTimeout
		}
	}
}

// incoming reads a selection the owner sends in pieces, each written to
// the window's property after the last is taken.
func (w *x11Window) incoming(timeout *time.Timer) ([]byte, uint32, error) {
	c := &w.clip
	var all []byte
	for {
		select {
		case m := <-c.got:
			if m[0]&0x7f != 28 || m[16] != 0 {
				continue
			}
			b, typ, err := w.takeProperty()
			if err != nil {
				return nil, 0, err
			}
			if len(b) == 0 {
				return all, typ, nil
			}
			if len(all)+len(b) > clipLimit {
				return nil, 0, errClipTooBig
			}
			all = append(all, b...)
			timeout.Reset(clipWait)
		case <-timeout.C:
			return nil, 0, errClipTimeout
		}
	}
}

// takeProperty reads the window's clipboard property, deleting it, with
// its type.
func (w *x11Window) takeProperty() ([]byte, uint32, error) {
	rep, err := w.call(request(20, 1, u32s(w.win, w.clip.prop, 0, 0, 1<<26)))
	if err != nil {
		return nil, 0, err
	}
	n := int(le.Uint32(rep[16:])) * int(rep[1]) / 8
	return append([]byte(nil), rep[32:32+n]...), le.Uint32(rep[8:]), nil
}

// clipLoop answers other programs' requests for the clipboard the helper
// holds, sending what is too big for one request in pieces, as ICCCM's
// INCR has an owner do: a piece each time the requestor takes the last.
func (w *x11Window) clipLoop() {
	c := &w.clip
	var out []*sending
	for m := range c.asked {
		if m[0]&0x7f == 28 {
			// A requestor took a piece: put the next in its place.
			if m[16] != 1 {
				continue
			}
			win, prop := le.Uint32(m[4:]), le.Uint32(m[8:])
			i := slices.IndexFunc(out, func(s *sending) bool { return s.win == win && s.prop == prop })
			if i < 0 {
				continue
			}
			s := out[i]
			n := min(len(s.data), w.clipChunk())
			w.send(changeProperty(s.win, s.prop, s.typ, 8, s.data[:n]))
			if n == 0 {
				out = slices.Delete(out, i, i+1)
				if !slices.ContainsFunc(out, func(o *sending) bool { return o.win == win }) {
					w.send(request(2, 0, u32s(s.win, 1<<11, 0)))
				}
				continue
			}
			s.data = s.data[n:]
			continue
		}
		t, requestor, selection, target, prop := le.Uint32(m[4:]), le.Uint32(m[12:]), le.Uint32(m[16:]), le.Uint32(m[20:]), le.Uint32(m[24:])
		if prop == 0 && target != c.multiple {
			prop = target
		}
		c.mu.Lock()
		clip, owned := c.clip, c.owned
		c.mu.Unlock()
		switch {
		case selection != c.clipboard || !owned || prop == 0:
			prop = 0
		case target == c.multiple:
			// The requestor's property lists pairs of a target and the
			// property to put it on, the property None where the target
			// cannot be given.
			rep, err := w.call(request(20, 0, u32s(requestor, prop, c.atomPair, 0, 1<<16)))
			if err != nil || rep[1] != 32 {
				prop = 0
				break
			}
			n := min(int(le.Uint32(rep[16:])), (len(rep)-32)/4)
			pairs := make([]uint32, n&^1)
			for i := range pairs {
				pairs[i] = le.Uint32(rep[32+4*i:])
			}
			for i := 0; i < len(pairs); i += 2 {
				if !w.answer(requestor, pairs[i+1], pairs[i], clip, &out) {
					pairs[i+1] = 0
				}
			}
			w.send(changeProperty(requestor, prop, c.atomPair, 32, u32s(pairs...)))
		case !w.answer(requestor, prop, target, clip, &out):
			prop = 0
		}
		ev := make([]byte, 32)
		ev[0] = 31
		copy(ev[4:], u32s(t, requestor, selection, target, prop))
		w.send(request(25, 0, u32s(requestor, 0), ev))
	}
}

// sending is a selection the helper sends a requestor in pieces.
type sending struct {
	win, prop, typ uint32
	data           []byte
}

// answer puts clip as target on property prop of window win, reporting
// whether it can be: a text too big for a request it starts sending in
// pieces, adding it to out.
func (w *x11Window) answer(win, prop, target uint32, clip clipData, out *[]*sending) bool {
	c := &w.clip
	var data []byte
	typ, format := target, uint8(8)
	switch {
	case prop == 0:
		return false
	case target == c.targets:
		ts := []uint32{c.targets, c.multiple, c.saveTargets}
		if clip.hasText() {
			ts = append(ts, c.utf8, c.plain, c.text, 31)
		}
		if clip.HTML != "" {
			ts = append(ts, c.html)
		}
		if len(clip.PNG) > 0 {
			ts = append(ts, c.png)
		}
		if len(clip.Files) > 0 {
			ts = append(ts, c.uriList, c.gnomeFiles)
		}
		data, typ, format = u32s(ts...), 4, 32
	case target == c.saveTargets:
		// A clipboard manager asking whether it may: yes, with nothing.
		typ, format = c.null, 32
	case (target == c.utf8 || target == c.plain || target == 31) && clip.hasText():
		data = []byte(clip.Text)
	case target == c.text && clip.hasText():
		data, typ = []byte(clip.Text), c.utf8
	case target == c.html && clip.HTML != "":
		data = []byte(clip.HTML)
	case target == c.png && len(clip.PNG) > 0:
		data = clip.PNG
	case target == c.uriList && len(clip.Files) > 0:
		data = []byte(fileURLs(clip.Files, "\r\n"))
	case target == c.gnomeFiles && len(clip.Files) > 0:
		data = []byte("copy\n" + fileURLs(clip.Files, "\n"))
	default:
		return false
	}
	if len(data) > w.clipChunk() {
		// Too big for a request: say how big, and send it in pieces as
		// the requestor takes them.
		w.send(request(2, 0, u32s(win, 1<<11, 1<<22))) // PropertyChangeMask
		w.send(changeProperty(win, prop, c.incr, 32, u32s(uint32(len(data)))))
		*out = append(*out, &sending{win: win, prop: prop, typ: typ, data: data})
		return true
	}
	w.send(changeProperty(win, prop, typ, format, data))
	return true
}

// keepClipboard hands the clipboard the helper holds to the clipboard
// manager, if one runs, to hold once the program has gone, as GLFW does
// as it ends: it asks the manager to save the targets, the manager takes
// them from the helper as any program pasting would, and says when it is
// done, at once if no manager runs.
func (w *x11Window) keepClipboard() {
	c := &w.clip
	c.mu.Lock()
	owned := c.owned
	c.mu.Unlock()
	if !owned {
		return
	}
	c.reads.Lock()
	defer c.reads.Unlock()
	for len(c.got) > 0 {
		<-c.got
	}
	if w.send(request(24, 0, u32s(w.win, c.manager, c.saveTargets, 0, 0))) != nil {
		return
	}
	timeout := time.NewTimer(clipWait)
	defer timeout.Stop()
	for {
		select {
		case m := <-c.got:
			if m[0]&0x7f == 31 && le.Uint32(m[16:]) == c.saveTargets {
				return
			}
		case <-timeout.C:
			return
		}
	}
}

// changeProperty is the request that sets property prop of window win to
// data of type typ, in units of format bits.
func changeProperty(win, prop, typ uint32, format uint8, data []byte) []byte {
	head := u32s(win, prop, typ, uint32(format), uint32(len(data)*8/int(format)))
	return request(18, 0, head, data)
}
