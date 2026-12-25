//go:build linux && (amd64 || arm64)

package host

import (
	"errors"
	"fmt"
	"image"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// wlWindow is a window on a Wayland compositor, an xdg toplevel showing
// shared memory buffers.
type wlWindow struct {
	conn   *net.UnixConn
	writes sync.Mutex
	ids    atomic.Uint32
	events chan Event
	wakes  chan struct{}

	// What the reader and the main goroutine share.
	mu         sync.Mutex
	dead       bool
	err        error
	globals    map[string]wlGlobal
	callbacks  map[uint32]chan struct{}
	buffers    map[uint32]*wlBuffer
	w, h       int
	pendW      int
	pendH      int
	pendHidden bool
	hidden     bool
	configured bool
	serial     uint32
	cursor     string
	mods       Mods
	px, py     float64
	axis       [2]float64
	precise    bool
	steps      [2]int32
	xkb        *xkbKeymap
	repeatGen  int
	rate       int
	delay      int

	registry, compositor, shm, wmBase, seat, decorations, shapes, icons uint32
	seatVersion                                                         uint32
	surface, xdgSurface, toplevel                                       uint32
	// deco is the toplevel's decoration, to destroy before it.
	deco                           uint32
	pointer, keyboard, shapeDevice uint32
	dataManager                    uint32
	// exporter is the compositor's zxdg_exporter_v2, export the
	// toplevel exported with it for other programs' dialogs to be of.
	exporter uint32
	export   struct {
		id     uint32
		handle string
	}
	dnd  wlDnd
	out  wlDragOut
	clip wlClip
	// input is the serial of the last input the window had, which the
	// compositor asks of one that takes the selection; press is that of
	// the main button's press while it is held, which a move asks.
	input, press uint32
	// maxShown is the compositor showing the window maximized, pendMax
	// it saying so in the configure to come.
	maxShown, pendMax bool

	// fullOn is the window asked to be fullscreen, fullShown the
	// compositor showing it so, pendFull it saying so in the configure
	// to come, and windowed its size before.
	fullOn, fullShown, pendFull bool
	windowed                    [2]int
}

type wlGlobal struct{ name, version uint32 }

type wlBuffer struct {
	id         uint32
	w, h       int
	data       []byte
	busy, gone bool
}

// wlArgs reads the arguments of an event.
type wlArgs []byte

func (a *wlArgs) u32() uint32 {
	if len(*a) < 4 {
		return 0
	}
	v := le.Uint32(*a)
	*a = (*a)[4:]
	return v
}

func (a *wlArgs) fixed() float64 { return float64(int32(a.u32())) / 256 }

func (a *wlArgs) bytes() []byte {
	n := int(a.u32())
	if n > len(*a) {
		n = len(*a)
	}
	b := (*a)[:n]
	*a = (*a)[min((n+3)&^3, len(*a)):]
	return b
}

func (a *wlArgs) str() string {
	b := a.bytes()
	if len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return string(b)
}

func openWayland(opt Options) (*wlWindow, error) {
	title, width, height := opt.Title, opt.Width, opt.Height
	path := os.Getenv("WAYLAND_DISPLAY")
	if path == "" {
		path = "wayland-0"
	}
	if !filepath.IsAbs(path) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, errors.New("window: XDG_RUNTIME_DIR is not set")
		}
		path = filepath.Join(dir, path)
	}
	if err := loadXKB(); err != nil {
		return nil, err
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	w := &wlWindow{conn: conn, events: make(chan Event, 256), wakes: make(chan struct{}, 1), globals: map[string]wlGlobal{},
		callbacks: map[uint32]chan struct{}{}, buffers: map[uint32]*wlBuffer{}, w: width, h: height,
		rate: 25, delay: 600}
	w.ids.Store(1)
	goSafe(w.read)
	w.registry = w.newID()
	if err := w.send(1, 1, -1, w.registry); err != nil {
		conn.Close()
		return nil, err
	}
	if err := w.roundtrip(); err != nil {
		conn.Close()
		return nil, err
	}
	// The reader reads the objects' ids.
	w.mu.Lock()
	g := w.globals
	bind := func(iface string, upTo uint32, required bool) (id, version uint32, err error) {
		gl, ok := g[iface]
		if !ok {
			if required {
				return 0, 0, errors.New("window: the compositor has no " + iface)
			}
			return 0, 0, nil
		}
		id, version = w.newID(), min(gl.version, upTo)
		return id, version, w.send(w.registry, 0, -1, gl.name, iface, version, id)
	}
	var errs [9]error
	w.compositor, _, errs[0] = bind("wl_compositor", 4, true)
	w.shm, _, errs[1] = bind("wl_shm", 1, true)
	w.wmBase, _, errs[2] = bind("xdg_wm_base", 6, true)
	w.seat, w.seatVersion, errs[3] = bind("wl_seat", 5, false)
	w.decorations, _, errs[4] = bind("zxdg_decoration_manager_v1", 1, false)
	w.shapes, _, errs[5] = bind("wp_cursor_shape_manager_v1", 1, false)
	w.dataManager, w.dnd.version, errs[6] = bind("wl_data_device_manager", 3, false)
	w.icons, _, errs[7] = bind("xdg_toplevel_icon_manager_v1", 1, false)
	w.exporter, _, errs[8] = bind("zxdg_exporter_v2", 1, false)
	if errs[6] == nil && w.dataManager != 0 && w.seat != 0 {
		w.dnd.device = w.newID()
		errs[6] = w.send(w.dataManager, 1, -1, w.dnd.device, w.seat)
	}
	if err := errors.Join(errs[:]...); err != nil {
		w.mu.Unlock()
		conn.Close()
		return nil, err
	}
	w.surface, w.xdgSurface, w.toplevel = w.newID(), w.newID(), w.newID()
	err = errors.Join(
		w.send(w.compositor, 0, -1, w.surface),
		w.send(w.wmBase, 2, -1, w.xdgSurface, w.surface),
		w.send(w.xdgSurface, 1, -1, w.toplevel),
		w.send(w.toplevel, 2, -1, title),
		w.send(w.toplevel, 3, -1, "avrid"),
	)
	if err == nil && w.decorations != 0 {
		w.deco = w.newID()
		// Decorations drawn by the compositor, or, frameless, by the
		// window, which draws none.
		mode := uint32(2)
		if opt.Frameless {
			mode = 1
		}
		err = errors.Join(w.send(w.decorations, 1, -1, w.deco, w.toplevel), w.send(w.deco, 1, -1, mode))
	}
	w.mu.Unlock()
	if err == nil {
		err = w.send(w.surface, 6, -1)
	}
	if err == nil {
		err = w.roundtrip()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return w, nil
}

// newID is the id of a new object. The compositor takes new ids only in
// the order they are made, so a caller holds mu from making one to
// sending the request that has it, as the event reader does.
func (w *wlWindow) newID() uint32 { return w.ids.Add(1) }

// send sends request op to object obj with args, and fd if it is not -1.
func (w *wlWindow) send(obj uint32, op uint16, fd int, args ...any) error {
	b := make([]byte, 8, 64)
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			b = le.AppendUint32(b, v)
		case int:
			b = le.AppendUint32(b, uint32(int32(v)))
		case string:
			b = le.AppendUint32(b, uint32(len(v)+1))
			b = append(b, v...)
			b = append(b, 0)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		default:
			panic(fmt.Sprintf("window: wayland argument %T", a))
		}
	}
	le.PutUint32(b, obj)
	le.PutUint32(b[4:], uint32(len(b))<<16|uint32(op))
	w.writes.Lock()
	defer w.writes.Unlock()
	if fd >= 0 {
		_, _, err := w.conn.WriteMsgUnix(b, unix.UnixRights(fd), nil)
		return err
	}
	_, err := w.conn.Write(b)
	return err
}

// roundtrip waits for the compositor to handle the requests sent so far.
func (w *wlWindow) roundtrip() error {
	done := make(chan struct{})
	w.mu.Lock()
	id := w.newID()
	w.callbacks[id] = done
	err := w.send(1, 0, -1, id)
	w.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.err != nil {
			return w.err
		}
		return errors.New("window: the compositor does not answer")
	}
}

// read reads the compositor's events until the connection closes.
func (w *wlWindow) read() {
	var fds []int
	data := make([]byte, 0, 8192)
	in, oob := make([]byte, 8192), make([]byte, unix.CmsgSpace(4*28))
	var out []Event
	defer func() {
		w.mu.Lock()
		w.dead = true
		close(w.events)
		w.mu.Unlock()
		for _, fd := range fds {
			unix.Close(fd)
		}
	}()
	for {
		if len(w.events) > 0 {
			stirred()
		}
		n, oobn, _, _, err := w.conn.ReadMsgUnix(in, oob)
		if err != nil {
			return
		}
		if oobn > 0 {
			msgs, _ := unix.ParseSocketControlMessage(oob[:oobn])
			for i := range msgs {
				if f, err := unix.ParseUnixRights(&msgs[i]); err == nil {
					fds = append(fds, f...)
				}
			}
		}
		data = append(data, in[:n]...)
		for len(data) >= 8 {
			size := int(le.Uint32(data[4:]) >> 16)
			if size < 8 {
				return
			}
			if len(data) < size {
				break
			}
			obj, op := le.Uint32(data), uint16(le.Uint32(data[4:]))
			w.mu.Lock()
			out, fds = w.event(obj, op, wlArgs(data[8:size]), fds, out[:0])
			stop := w.err != nil
			w.mu.Unlock()
			for _, e := range out {
				w.events <- e
			}
			if stop {
				fmt.Fprintln(os.Stderr, w.err)
				return
			}
			data = data[size:]
		}
		data = append(data[:0:0], data...)
	}
}

// event handles event op of object obj, adding the window's events to
// out. It takes the descriptors it is sent from fds and returns the rest.
func (w *wlWindow) event(obj uint32, op uint16, a wlArgs, fds []int, out []Event) ([]Event, []int) {
	if done, ok := w.callbacks[obj]; ok {
		delete(w.callbacks, obj)
		close(done)
		return out, fds
	}
	if b, ok := w.buffers[obj]; ok {
		b.busy = false
		if b.gone {
			w.dropBuffer(b)
		}
		return out, fds
	}
	if _, ok := w.dnd.offers[obj]; ok {
		if op == 0 {
			w.dnd.offers[obj] = append(w.dnd.offers[obj], a.str())
		}
		return out, fds
	}
	if _, ok := w.clip.sources[obj]; ok {
		return out, w.sourceEvent(obj, op, a, fds)
	}
	if obj != 0 && obj == w.out.source {
		return w.outEvent(op, a, fds, out)
	}
	if obj != 0 && obj == w.export.id {
		if op == 0 { // handle
			w.export.handle = a.str()
		}
		return out, fds
	}
	switch obj {
	case 1:
		if op == 0 {
			id, code, msg := a.u32(), a.u32(), a.str()
			w.err = fmt.Errorf("window: wayland error %d on object %d: %s", code, id, msg)
		}
	case w.registry:
		if op == 0 {
			name, iface, version := a.u32(), a.str(), a.u32()
			w.globals[iface] = wlGlobal{name, version}
		}
	case w.wmBase:
		w.send(w.wmBase, 3, -1, a.u32())
	case w.toplevel:
		switch op {
		case 0:
			w.pendW, w.pendH = int(int32(a.u32())), int(int32(a.u32()))
			// The suspended state, 9, is the window not seen at all;
			// 2 is it fullscreen, 1 maximized.
			states := a.bytes()
			w.pendHidden, w.pendFull, w.pendMax = false, false, false
			for i := 0; i+4 <= len(states); i += 4 {
				st := le.Uint32(states[i:])
				w.pendHidden = w.pendHidden || st == 9
				w.pendFull = w.pendFull || st == 2
				w.pendMax = w.pendMax || st == 1
			}
		case 1:
			out = append(out, Event{Kind: Close})
		}
	case w.xdgSurface:
		w.send(w.xdgSurface, 4, -1, a.u32())
		w.maxShown = w.pendMax
		if !w.configured {
			w.configured = true
			out = append(out, Event{Kind: Expose})
		}
		switch {
		case w.pendFull && w.fullOn:
			w.fullShown = true
		case !w.pendFull && w.fullShown:
			// Out of fullscreen, a size of 0 leaves it to the window,
			// which takes the one it had.
			w.fullShown = false
			if w.fullOn {
				w.fullOn = false
				out = append(out, Event{Kind: Windowed})
			}
			if w.pendW <= 0 || w.pendH <= 0 {
				w.pendW, w.pendH = w.windowed[0], w.windowed[1]
			}
		}
		if w.pendW > 0 && w.pendH > 0 && (w.pendW != w.w || w.pendH != w.h) {
			w.w, w.h = w.pendW, w.pendH
			out = append(out, Event{Kind: Resize, Width: w.w, Height: w.h}, Event{Kind: Expose})
		}
		if w.pendHidden != w.hidden {
			w.hidden = w.pendHidden
			if w.hidden {
				out = append(out, Event{Kind: Hidden})
			} else {
				out = append(out, Event{Kind: Visible})
			}
		}
	case w.seat:
		if op == 0 {
			caps := a.u32()
			if caps&1 != 0 && w.pointer == 0 {
				w.pointer = w.newID()
				w.send(w.seat, 0, -1, w.pointer)
				if w.shapes != 0 {
					w.shapeDevice = w.newID()
					w.send(w.shapes, 1, -1, w.shapeDevice, w.pointer)
				}
			}
			if caps&2 != 0 && w.keyboard == 0 {
				w.keyboard = w.newID()
				w.send(w.seat, 1, -1, w.keyboard)
			}
			// A device going away leaves its object inert: let it go, for
			// another to be taken when one comes.
			if caps&1 == 0 && w.pointer != 0 {
				if w.shapeDevice != 0 {
					w.send(w.shapeDevice, 0, -1)
					w.shapeDevice = 0
				}
				if w.seatVersion >= 3 {
					w.send(w.pointer, 1, -1)
				}
				w.pointer, w.serial, w.press = 0, 0, 0
			}
			if caps&2 == 0 && w.keyboard != 0 {
				if w.seatVersion >= 3 {
					w.send(w.keyboard, 1, -1)
				}
				w.keyboard = 0
				w.repeatGen++
			}
		}
	case w.pointer:
		out = w.pointerEvent(op, a, out)
	case w.dnd.device:
		out = w.dndEvent(op, a, out)
	case w.keyboard:
		out, fds = w.keyboardEvent(op, a, fds, out)
	}
	return out, fds
}

func (w *wlWindow) pointerEvent(op uint16, a wlArgs, out []Event) []Event {
	switch op {
	case 0:
		w.serial = a.u32()
		w.input = w.serial
		wlUse(w)
		a.u32()
		w.px, w.py = a.fixed(), a.fixed()
		w.setShape()
		out = append(out, Event{Kind: MouseMove, X: w.px, Y: w.py, Mods: w.mods})
	case 1:
		out = append(out, Event{Kind: MouseLeave})
	case 2:
		a.u32()
		w.px, w.py = a.fixed(), a.fixed()
		out = append(out, Event{Kind: MouseMove, X: w.px, Y: w.py, Mods: w.mods})
	case 3:
		w.input = a.u32()
		wlUse(w)
		a.u32()
		button, state := a.u32(), a.u32()
		b, ok := map[uint32]int{0x110: 0, 0x111: 2, 0x112: 1, 0x113: 3, 0x114: 4}[button]
		if !ok {
			break
		}
		k := MouseUp
		if state == 1 {
			k = MouseDown
		}
		if b == 0 {
			w.press = 0
			if state == 1 {
				w.press = w.input
			}
		}
		out = append(out, Event{Kind: k, X: w.px, Y: w.py, Button: b, Mods: w.mods})
	case 4:
		a.u32()
		axis, v := a.u32(), a.fixed()
		if axis < 2 {
			w.axis[1-axis] += v
		}
		if w.seatVersion < 5 {
			out = w.wheel(out)
		}
	case 5:
		out = w.wheel(out)
	case 6:
		// A finger on a touchpad, or a continuous source, scrolls by
		// exact px.
		s := a.u32()
		w.precise = s == 1 || s == 2
	case 8:
		axis, steps := a.u32(), int32(a.u32())
		if axis < 2 {
			w.steps[1-axis] += steps
		}
	}
	return out
}

// wheel adds the wheel turns of a pointer frame.
func (w *wlWindow) wheel(out []Event) []Event {
	d := w.axis
	for i, s := range w.steps {
		switch {
		case s != 0:
			// Chrome on Wayland scrolls 120 px a wheel notch.
			d[i] = 120 * float64(s)
		case !w.precise:
			// A wheel's turn without its notches, which compositors
			// count 10 a notch.
			d[i] *= 12
		}
	}
	precise := w.precise
	w.axis, w.steps, w.precise = [2]float64{}, [2]int32{}, false
	if d == [2]float64{} {
		return out
	}
	return append(out, Event{Kind: Wheel, X: w.px, Y: w.py, DX: d[0], DY: d[1], Precise: precise, Mods: w.mods})
}

func (w *wlWindow) keyboardEvent(op uint16, a wlArgs, fds []int, out []Event) ([]Event, []int) {
	switch op {
	case 0:
		format, size := a.u32(), a.u32()
		if len(fds) == 0 {
			break
		}
		fd := fds[0]
		fds = fds[1:]
		if format == 1 {
			if m, err := unix.Mmap(fd, 0, int(size), unix.PROT_READ, unix.MAP_PRIVATE); err == nil {
				if k := newXKBKeymap(m); k != nil {
					if w.xkb != nil {
						w.xkb.free()
					}
					w.xkb = k
				}
				unix.Munmap(m)
			}
		}
		unix.Close(fd)
	case 1:
		w.input = a.u32()
		wlUse(w)
		out = append(out, Event{Kind: Focus})
	case 2:
		w.repeatGen++
		out = append(out, Event{Kind: Blur})
	case 3:
		w.input = a.u32()
		wlUse(w)
		a.u32()
		key, state := a.u32(), a.u32()
		if w.xkb == nil {
			break
		}
		code := ""
		if int(key) < len(evdevCodes) {
			code = evdevCodes[key]
		}
		name := w.xkb.key(key)
		e := Event{Kind: KeyUp, Key: name, Code: code, Mods: modsAfter(w.mods, name, state == 1)}
		w.repeatGen++
		if state == 1 {
			e.Kind = KeyDown
			if w.rate > 0 && w.xkb.repeats(key) {
				w.repeat(w.repeatGen, e, time.Duration(w.delay)*time.Millisecond)
			}
		}
		out = append(out, e)
	case 4:
		a.u32()
		dep, lat, lock, group := a.u32(), a.u32(), a.u32(), a.u32()
		if w.xkb != nil {
			w.mods = w.xkb.update(dep, lat, lock, group)
		}
	case 5:
		w.rate, w.delay = int(int32(a.u32())), int(int32(a.u32()))
	}
	return out, fds
}

// repeat sends key event e again after wait, and on at the repeat rate,
// until another key event or the keyboard leaving.
func (w *wlWindow) repeat(gen int, e Event, wait time.Duration) {
	time.AfterFunc(wait, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.dead || gen != w.repeatGen {
			return
		}
		select {
		case w.events <- e:
			stirred()
		default:
		}
		w.repeat(gen, e, time.Second/time.Duration(max(w.rate, 1)))
	})
}

// wlShapes are the cursor shape protocol's shapes, by CSS keyword.
var wlShapes = map[string]uint32{
	"default": 1, "context-menu": 2, "help": 3, "pointer": 4, "progress": 5, "wait": 6, "cell": 7,
	"crosshair": 8, "text": 9, "vertical-text": 10, "alias": 11, "copy": 12, "move": 13, "no-drop": 14,
	"not-allowed": 15, "grab": 16, "grabbing": 17, "e-resize": 18, "n-resize": 19, "ne-resize": 20,
	"nw-resize": 21, "s-resize": 22, "se-resize": 23, "sw-resize": 24, "w-resize": 25, "ew-resize": 26,
	"ns-resize": 27, "nesw-resize": 28, "nwse-resize": 29, "col-resize": 30, "row-resize": 31,
	"all-scroll": 32, "zoom-in": 33, "zoom-out": 34,
}

func (w *wlWindow) setShape() {
	if w.shapeDevice == 0 || w.serial == 0 {
		return
	}
	shape, ok := wlShapes[w.cursor]
	if !ok {
		shape = 1
	}
	w.send(w.shapeDevice, 1, -1, w.serial, shape)
}

func (w *wlWindow) poll(timeout time.Duration, into []Event) []Event {
	return pollChan(w.events, w.wakes, timeout, into)
}

func (w *wlWindow) show(img *image.RGBA, at image.Point) error {
	w.mu.Lock()
	if w.err != nil || w.dead {
		defer w.mu.Unlock()
		if w.err != nil {
			return w.err
		}
		return errors.New("window: the compositor went away")
	}
	ww, wh := w.w, w.h
	if !w.configured || ww <= 0 || wh <= 0 {
		w.mu.Unlock()
		return nil
	}
	var b *wlBuffer
	for _, c := range w.buffers {
		if c.w != ww || c.h != wh {
			if c.busy {
				c.gone = true
			} else {
				w.dropBuffer(c)
			}
		} else if !c.busy && b == nil {
			b = c
		}
	}
	if b == nil {
		var err error
		if b, err = w.newBuffer(ww, wh); err != nil {
			w.mu.Unlock()
			return err
		}
	}
	b.busy = true
	w.mu.Unlock()

	dst := b.data
	for i := range dst {
		dst[i] = 0xff
	}
	r := image.Rect(at.X, at.Y, at.X+ww, at.Y+wh).Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)]
		d := dst[4*((y-at.Y)*ww+r.Min.X-at.X):]
		for i := 0; i < len(src); i += 4 {
			d[i], d[i+1], d[i+2] = src[i+2], src[i+1], src[i]
		}
	}
	return errors.Join(
		w.send(w.surface, 1, -1, b.id, 0, 0),
		w.send(w.surface, 2, -1, 0, 0, ww, wh),
		w.send(w.surface, 6, -1),
	)
}

// newBuffer makes a width×height XRGB buffer in shared memory.
func (w *wlWindow) newBuffer(width, height int) (*wlBuffer, error) {
	pool, data, err := w.newPool(4 * width * height)
	if err != nil {
		return nil, err
	}
	id := w.newID()
	err = errors.Join(
		w.send(pool, 0, -1, id, 0, width, height, 4*width, uint32(1)),
		w.send(pool, 1, -1),
	)
	if err != nil {
		unix.Munmap(data)
		return nil, err
	}
	b := &wlBuffer{id: id, w: width, h: height, data: data}
	w.buffers[id] = b
	return b, nil
}

// newPool makes a wl_shm_pool of size bytes of shared memory, mapped at
// data.
func (w *wlWindow) newPool(size int) (pool uint32, data []byte, err error) {
	fd, err := unix.MemfdCreate("avrid", unix.MFD_CLOEXEC)
	if err != nil {
		return 0, nil, err
	}
	defer unix.Close(fd)
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		return 0, nil, err
	}
	if data, err = unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED); err != nil {
		return 0, nil, err
	}
	pool = w.newID()
	if err := w.send(w.shm, 0, fd, pool, size); err != nil {
		unix.Munmap(data)
		return 0, nil, err
	}
	return pool, data, nil
}

// setIcon gives the toplevel an icon of img at each of iconSizes, through
// xdg-toplevel-icon-v1, which keeps it once the icon and its buffers are
// gone, or its default one for nil. The icon is the surface's state, so
// the surface is committed for it to take effect.
func (w *wlWindow) setIcon(img *image.NRGBA) error {
	if w.icons == 0 {
		return nil
	}
	if img == nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		return errors.Join(w.send(w.icons, 2, -1, w.toplevel, uint32(0)), w.send(w.surface, 6, -1))
	}
	size := 0
	for _, s := range iconSizes {
		size += 4 * s * s
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	pool, data, err := w.newPool(size)
	if err != nil {
		return err
	}
	defer unix.Munmap(data)
	icon := w.newID()
	errs := []error{w.send(w.icons, 1, -1, icon)}
	var bufs [len(iconSizes)]uint32
	off := 0
	for i, s := range iconSizes {
		argbPremultiplied(data[off:], scaleIcon(img, s, s).Pix)
		bufs[i] = w.newID()
		errs = append(errs,
			w.send(pool, 0, -1, bufs[i], off, s, s, 4*s, uint32(0)), // ARGB8888
			w.send(icon, 2, -1, bufs[i], 1))
		off += 4 * s * s
	}
	errs = append(errs, w.send(pool, 1, -1), w.send(w.icons, 2, -1, w.toplevel, icon), w.send(icon, 0, -1))
	for _, b := range bufs {
		errs = append(errs, w.send(b, 0, -1))
	}
	errs = append(errs, w.send(w.surface, 6, -1))
	return errors.Join(errs...)
}

// argbPremultiplied puts src's non-premultiplied RGBA pixels in dst as
// wl_shm's ARGB8888, premultiplied and little-endian.
func argbPremultiplied(dst, src []byte) {
	for i := 0; i < len(src); i += 4 {
		a := uint32(src[i+3])
		dst[i] = uint8((uint32(src[i+2])*a + 127) / 255)
		dst[i+1] = uint8((uint32(src[i+1])*a + 127) / 255)
		dst[i+2] = uint8((uint32(src[i])*a + 127) / 255)
		dst[i+3] = uint8(a)
	}
}

func (w *wlWindow) dropBuffer(b *wlBuffer) {
	delete(w.buffers, b.id)
	w.send(b.id, 0, -1)
	unix.Munmap(b.data)
}

// dialogOwner is the window as the desktop portal takes a dialog's: the
// handle of its toplevel exported with xdg_foreign, "" where the
// compositor exports none.
func (w *wlWindow) dialogOwner() string {
	w.mu.Lock()
	if w.exporter == 0 {
		w.mu.Unlock()
		return ""
	}
	if w.export.id == 0 {
		w.export.id = w.newID()
		w.send(w.exporter, 1, -1, w.export.id, w.surface) // export_toplevel
	}
	h := w.export.handle
	w.mu.Unlock()
	if h == "" {
		if w.roundtrip() != nil {
			return ""
		}
		w.mu.Lock()
		h = w.export.handle
		w.mu.Unlock()
	}
	if h == "" {
		return ""
	}
	return "wayland:" + h
}

func (w *wlWindow) setTitle(title string) error { return w.send(w.toplevel, 2, -1, title) }

// setFullscreen asks the compositor to show the window fullscreen, on the
// output it chooses, or to show it as it was.
func (w *wlWindow) setMenu([]MenuItem) error { return nil }

func (w *wlWindow) do(role Role) error {
	switch role {
	case Minimize:
		return w.send(w.toplevel, 13, -1)
	case Maximize:
		w.mu.Lock()
		shown := w.maxShown
		w.mu.Unlock()
		if shown {
			return w.send(w.toplevel, 10, -1)
		}
		return w.send(w.toplevel, 9, -1)
	}
	return nil
}

// drag asks the compositor to move the window, or resize it from edge,
// whose bits are xdg_toplevel's, as the pointer moves: for the press of
// the main button while it is held, doing nothing with none.
func (w *wlWindow) drag(edge Edge) error {
	w.mu.Lock()
	seat, press := w.seat, w.press
	w.mu.Unlock()
	if seat == 0 || press == 0 {
		return nil
	}
	if edge == 0 {
		return w.send(w.toplevel, 5, -1, seat, press)
	}
	return w.send(w.toplevel, 6, -1, seat, press, uint32(edge))
}

func (w *wlWindow) setFullscreen(on bool) error {
	w.mu.Lock()
	if on == w.fullOn {
		w.mu.Unlock()
		return nil
	}
	w.fullOn = on
	if on && !w.fullShown {
		w.windowed = [2]int{w.w, w.h}
	}
	w.mu.Unlock()
	if on {
		return w.send(w.toplevel, 11, -1, uint32(0))
	}
	return w.send(w.toplevel, 12, -1)
}

func (w *wlWindow) setCursor(c string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c != w.cursor {
		w.cursor = c
		w.setShape()
	}
	return nil
}

func (w *wlWindow) size() (width, height int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w, w.h
}

// queue queues e for poll, as the event reader does, unless the window
// is gone; it is called with mu held.
func (w *wlWindow) queue(e ...Event) {
	for _, e := range e {
		if w.dead {
			return
		}
		select {
		case w.events <- e:
			stirred()
		default:
		}
	}
}

// setSize takes the size, which a floating window chooses, unless the
// compositor gave it one, fullscreen.
func (w *wlWindow) setSize(width, height int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fullOn || w.fullShown {
		w.windowed = [2]int{width, height}
		return nil
	}
	if width != w.w || height != w.h {
		w.w, w.h = width, height
		w.queue(Event{Kind: Resize, Width: width, Height: height}, Event{Kind: Expose})
	}
	return nil
}

// setSizeLimits asks for them as of the next commit, which the Expose it
// queues brings.
func (w *wlWindow) setSizeLimits(min, max [2]int) error {
	if err := w.send(w.toplevel, 8, -1, min[0], min[1]); err != nil {
		return err
	}
	if err := w.send(w.toplevel, 7, -1, max[0], max[1]); err != nil {
		return err
	}
	w.mu.Lock()
	w.queue(Event{Kind: Expose})
	w.mu.Unlock()
	return nil
}

func (w *wlWindow) position() (x, y int, err error) { return 0, 0, ErrUnsupported }
func (w *wlWindow) setPosition(x, y int) error      { return ErrUnsupported }
func (w *wlWindow) center() error                   { return ErrUnsupported }

func (w *wlWindow) wake() {
	wakeChan(w.wakes)
	stirred()
}

func (w *wlWindow) close() error {
	wlClosing(w)
	if w.deco != 0 {
		w.send(w.deco, 0, -1)
	}
	w.send(w.toplevel, 0, -1)
	w.send(w.xdgSurface, 0, -1)
	w.send(w.surface, 0, -1)
	return w.conn.Close()
}
