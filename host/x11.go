//go:build linux

package host

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// x11Window is a top-level window on the X server, shown through
// PutImage.
type x11Window struct {
	conn net.Conn
	// mu orders the requests the caller's goroutine and the event reader
	// send.
	mu      sync.Mutex
	seq     uint16
	idBase  uint32
	idMask  uint32
	idNext  uint32
	maxReq  int // the longest request, bytes
	root    uint32
	depth   uint8
	shift   [3]uint8 // where red, green and blue go in a pixel
	lsb     bool     // the server's image byte order
	win, gc uint32
	atoms   map[string]uint32
	keys    keymap
	cursors map[string]uint32
	font    uint32
	cursor  string
	// xlib is the Display* of an Xlib connection a GPU draws through.
	xlib unsafe.Pointer

	// w and h are the window's size, which the event reader keeps up to
	// date, under mu.
	w, h   int
	del    atomic.Uint32 // WM_DELETE_WINDOW
	events chan Event
	wakes  chan struct{}
	// evClosed is set, under evMu, once events is closed, for the
	// goroutines that send on it besides the event reader.
	evMu     sync.Mutex
	evClosed bool
	dnd      xdnd
	out      xdndOut
	clip     xclip
	// replies takes the reply (or error) to the request the caller waits
	// on, waiting 1<<16 and its sequence number, the event reader passing
	// it on.
	replies chan []byte
	waiting atomic.Uint32
	calls   sync.Mutex
	buf     []byte
	closed  bool
	// netState is _NET_WM_STATE, whose changes the event reader looks
	// at for the window leaving fullscreen; netFull and netSupported are
	// _NET_WM_STATE_FULLSCREEN and _NET_SUPPORTED, set before it.
	netState              atomic.Uint32
	netFull, netSupported uint32
	fs                    x11Fullscreen
	// extents is _NET_FRAME_EXTENTS, the sizes of the frame the window
	// manager puts around the window, a change to which moves it too.
	extents atomic.Uint32
	// moving is a look at where the window is pending, and at its
	// last, which looks take in turn.
	moving atomic.Bool
	at     struct {
		sync.Mutex
		x, y  int
		known bool
	}
}

// x11Fullscreen is the window's fullscreen: asked for, shown by the
// window manager, and, with no window manager to ask, the geometry it
// had before it covered the screen itself.
type x11Fullscreen struct {
	mu        sync.Mutex
	on, shown bool
	saved     []uint32
}

// openX11 makes a window with opt on the X server $DISPLAY names and
// shows it.
func openX11(opt Options) (*x11Window, error) {
	w, err := dialX11()
	if err != nil {
		return nil, err
	}
	w.w, w.h = opt.Width, opt.Height
	if err := w.create(opt.Title, opt.Frameless); err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

// openX11Helper connects to the X server and makes the window holding the
// program's clipboard, as GLFW's helper window does: input only, never
// shown, taking no events but its properties' changes.
func openX11Helper() (*x11Window, error) {
	w, err := dialX11()
	if err != nil {
		return nil, err
	}
	w.win = w.newID()
	geom := make([]byte, 12)
	le.PutUint16(geom[4:], 1)
	le.PutUint16(geom[6:], 1)
	le.PutUint16(geom[10:], 2) // InputOnly
	if err := w.send(request(1, 0, u32s(w.win, w.root), geom, u32s(0, 1<<11, evProperty))); err != nil {
		w.close()
		return nil, err
	}
	if err := w.initClip(); err != nil {
		w.close()
		return nil, err
	}
	goSafe(w.clipLoop)
	return w, nil
}

// dialX11 connects to the X server $DISPLAY names and starts reading
// what it sends.
func dialX11() (*x11Window, error) {
	disp := os.Getenv("DISPLAY")
	if disp == "" {
		return nil, ErrUnsupported
	}
	host, num, err := parseDisplay(disp)
	if err != nil {
		return nil, err
	}
	var c net.Conn
	if host == "" || host == "unix" {
		c, err = net.Dial("unix", "/tmp/.X11-unix/X"+num)
	} else {
		n, _ := strconv.Atoi(num)
		c, err = net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(6000+n)))
	}
	if err != nil {
		return nil, fmt.Errorf("window: connecting to %s: %w", disp, err)
	}
	w := &x11Window{conn: c, events: make(chan Event, 256), wakes: make(chan struct{}, 1), replies: make(chan []byte, 1),
		atoms: map[string]uint32{}, cursors: map[string]uint32{}, dnd: xdnd{msgs: make(chan [32]byte, 64)},
		out: xdndOut{msgs: make(chan [32]byte, 256)}}
	if err := w.setup(host, num); err != nil {
		c.Close()
		return nil, err
	}
	goSafe(w.read)
	return w, nil
}

// parseDisplay splits a DISPLAY value, "host:number.screen", into its host
// and display number.
func parseDisplay(d string) (host, num string, err error) {
	i := strings.LastIndexByte(d, ':')
	if i < 0 {
		return "", "", fmt.Errorf("window: bad DISPLAY %q", d)
	}
	host, num = d[:i], d[i+1:]
	if j := strings.IndexByte(num, '.'); j >= 0 {
		num = num[:j]
	}
	if _, err := strconv.Atoi(num); err != nil {
		return "", "", fmt.Errorf("window: bad DISPLAY %q", d)
	}
	return host, num, nil
}

// cookie is the MIT-MAGIC-COOKIE-1 the Xauthority file holds for display
// num on host, or none.
func cookie(host, num string) (name string, data []byte) {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		path = filepath.Join(os.Getenv("HOME"), ".Xauthority")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", nil
	}
	local := host == "" || host == "unix"
	if local {
		host, _ = os.Hostname()
	}
	field := func() []byte {
		if len(b) < 2 {
			b = nil
			return nil
		}
		n := int(binary.BigEndian.Uint16(b))
		if len(b) < 2+n {
			b = nil
			return nil
		}
		f := b[2 : 2+n]
		b = b[2+n:]
		return f
	}
	for len(b) >= 2 {
		family := binary.BigEndian.Uint16(b)
		b = b[2:]
		addr, n, nm, d := field(), field(), field(), field()
		if b == nil {
			break
		}
		if string(nm) != "MIT-MAGIC-COOKIE-1" || len(n) > 0 && string(n) != num {
			continue
		}
		if family == 65535 || family == 256 && local && string(addr) == host || string(addr) == host {
			return string(nm), d
		}
	}
	return "", nil
}

func pad4(n int) int { return (n + 3) &^ 3 }

// setup sends the connection setup and reads what the server says about
// itself: its root window and the visual windows take from it.
func (w *x11Window) setup(host, num string) error {
	name, data := cookie(host, num)
	req := make([]byte, 12+pad4(len(name))+pad4(len(data)))
	req[0] = 'l'
	le.PutUint16(req[2:], 11)
	le.PutUint16(req[6:], uint16(len(name)))
	le.PutUint16(req[8:], uint16(len(data)))
	copy(req[12:], name)
	copy(req[12+pad4(len(name)):], data)
	if _, err := w.conn.Write(req); err != nil {
		return err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(w.conn, head); err != nil {
		return fmt.Errorf("window: X setup: %w", err)
	}
	body := make([]byte, 4*int(le.Uint16(head[6:])))
	if _, err := io.ReadFull(w.conn, body); err != nil {
		return fmt.Errorf("window: X setup: %w", err)
	}
	if head[0] != 1 {
		n := min(int(head[1]), len(body))
		return fmt.Errorf("window: the X server refused the connection: %s", body[:n])
	}
	if len(body) < 32 {
		return errors.New("window: short X setup reply")
	}
	w.idBase, w.idMask = le.Uint32(body[4:]), le.Uint32(body[8:])
	vendor := int(le.Uint16(body[16:]))
	w.maxReq = 4 * int(le.Uint16(body[18:]))
	screens, formats := int(body[20]), int(body[21])
	w.lsb = body[22] == 0
	w.keys.min, w.keys.max = body[26], body[27]
	at := 32 + pad4(vendor)
	bpp := map[uint8]uint8{}
	for range formats {
		if at+8 > len(body) {
			return errors.New("window: short X setup reply")
		}
		bpp[body[at]] = body[at+1]
		at += 8
	}
	if screens < 1 || at+40 > len(body) {
		return errors.New("window: the X server has no screen")
	}
	s := body[at:]
	w.root = le.Uint32(s)
	visual := le.Uint32(s[32:])
	w.depth = s[38]
	if bpp[w.depth] != 32 {
		return fmt.Errorf("window: root depth %d is not 32 bits a pixel", w.depth)
	}
	at = 40
	for range int(s[39]) {
		if at+8 > len(s) {
			break
		}
		nv := int(le.Uint16(s[at+2:]))
		for v := range nv {
			o := s[at+8+24*v:]
			if le.Uint32(o) == visual {
				for i, m := range []uint32{le.Uint32(o[8:]), le.Uint32(o[12:]), le.Uint32(o[16:])} {
					for m != 0 && m&1 == 0 {
						m >>= 1
						w.shift[i]++
					}
				}
			}
		}
		at += 8 + 24*nv
	}
	return nil
}

var le = binary.LittleEndian

func (w *x11Window) newID() uint32 {
	inc := w.idMask & -w.idMask
	id := w.idBase | w.idNext&w.idMask
	w.idNext += inc
	return id
}

// request is a request of opcode op with data byte d and body, its length
// filled in.
func request(op, d uint8, body ...[]byte) []byte {
	n := 4
	for _, b := range body {
		n += pad4(len(b))
	}
	r := make([]byte, 4, n)
	r[0], r[1] = op, d
	le.PutUint16(r[2:], uint16(n/4))
	for _, b := range body {
		r = append(r, b...)
		r = append(r, make([]byte, pad4(len(b))-len(b))...)
	}
	return r
}

func u32s(v ...uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		le.PutUint32(b[4*i:], x)
	}
	return b
}

// send sends requests, without waiting.
func (w *x11Window) send(reqs ...[]byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sendLocked(reqs...)
}

func (w *x11Window) sendLocked(reqs ...[]byte) error {
	if w.closed {
		return net.ErrClosed
	}
	for _, r := range reqs {
		w.seq++
		if _, err := w.conn.Write(r); err != nil {
			return err
		}
	}
	return nil
}

// call sends request r and waits for its reply. Its callers take turns.
func (w *x11Window) call(r []byte) ([]byte, error) {
	w.calls.Lock()
	defer w.calls.Unlock()
	defer w.waiting.Store(0)
	w.mu.Lock()
	w.waiting.Store(1<<16 | uint32(w.seq+1))
	err := w.sendLocked(r)
	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	rep, ok := <-w.replies
	if !ok {
		return nil, net.ErrClosed
	}
	if rep[0] == 0 {
		return nil, fmt.Errorf("window: X error %d for request %d", rep[1], r[0])
	}
	return rep, nil
}

func (w *x11Window) atom(name string) (uint32, error) {
	if a, ok := w.atoms[name]; ok {
		return a, nil
	}
	body := make([]byte, 4, 4+len(name))
	le.PutUint16(body, uint16(len(name)))
	rep, err := w.call(request(16, 0, append(body, name...)))
	if err != nil {
		return 0, err
	}
	a := le.Uint32(rep[8:])
	w.atoms[name] = a
	return a, nil
}

const (
	evKeyPress      = 1 << 0
	evKeyRelease    = 1 << 1
	evButtonPress   = 1 << 2
	evButtonRelease = 1 << 3
	evLeave         = 1 << 5
	evPointerMotion = 1 << 6
	evExposure      = 1 << 15
	evStructure     = 1 << 17
	evFocus         = 1 << 21
	evProperty      = 1 << 22
)

// create makes the window, its graphics context and properties, reads the
// keyboard mapping and maps the window: if frameless, with Motif's
// _MOTIF_WM_HINTS asking for no decorations, which window managers take.
func (w *x11Window) create(title string, frameless bool) error {
	if err := w.keys.load(w); err != nil {
		return err
	}
	w.win, w.gc = w.newID(), w.newID()
	mask := uint32(evKeyPress | evKeyRelease | evButtonPress | evButtonRelease | evLeave | evPointerMotion | evExposure | evStructure | evFocus | evProperty)
	geom := make([]byte, 12)
	le.PutUint16(geom[4:], uint16(w.w))
	le.PutUint16(geom[6:], uint16(w.h))
	le.PutUint16(geom[10:], 1) // InputOutput
	// Background pixel white, bit gravity north west, the events.
	create := request(1, 0, u32s(w.win, w.root), geom, u32s(0, 1<<1|1<<4|1<<11, 0xffffff, 1, mask))
	gc := request(55, 0, u32s(w.gc, w.win, 1<<16, 0))
	if err := w.send(create, gc); err != nil {
		return err
	}
	protocols, err := w.atom("WM_PROTOCOLS")
	if err != nil {
		return err
	}
	del, err := w.atom("WM_DELETE_WINDOW")
	if err != nil {
		return err
	}
	w.del.Store(del)
	if err := w.property(protocols, 4, 32, u32s(del)); err != nil {
		return err
	}
	if err := w.property(67, 31, 8, []byte("avrid\x00Avrid\x00")); err != nil { // WM_CLASS
		return err
	}
	if err := w.setTitle(title); err != nil {
		return err
	}
	if err := w.initDnd(); err != nil {
		return err
	}
	if w.netFull, err = w.atom("_NET_WM_STATE_FULLSCREEN"); err != nil {
		return err
	}
	if w.netSupported, err = w.atom("_NET_SUPPORTED"); err != nil {
		return err
	}
	state, err := w.atom("_NET_WM_STATE")
	if err != nil {
		return err
	}
	w.netState.Store(state)
	extents, err := w.atom("_NET_FRAME_EXTENTS")
	if err != nil {
		return err
	}
	w.extents.Store(extents)
	if frameless {
		motif, err := w.atom("_MOTIF_WM_HINTS")
		if err != nil {
			return err
		}
		// MWM_HINTS_DECORATIONS, with none.
		if err := w.property(motif, motif, 32, u32s(2, 0, 0, 0, 0)); err != nil {
			return err
		}
	}
	return w.send(request(8, 0, u32s(w.win)))
}

// property sets property prop of the window to data of type typ, in
// units of format bits.
func (w *x11Window) property(prop, typ uint32, format uint8, data []byte) error {
	head := u32s(w.win, prop, typ, uint32(format), uint32(len(data)*8/int(format)))
	return w.send(request(18, 0, head, data))
}

// dialogOwner is the window as the desktop portal takes a dialog's.
func (w *x11Window) dialogOwner() string { return fmt.Sprintf("x11:%x", w.win) }

func (w *x11Window) setTitle(title string) error {
	utf8, err := w.atom("UTF8_STRING")
	if err != nil {
		return err
	}
	name, err := w.atom("_NET_WM_NAME")
	if err != nil {
		return err
	}
	if err := w.property(name, utf8, 8, []byte(title)); err != nil {
		return err
	}
	return w.property(39, 31, 8, []byte(title)) // WM_NAME, STRING
}

// iconSizes are the sizes, px, of the square icons a window is given on
// Linux.
var iconSizes = [...]int{16, 32, 48, 64, 128}

// setIcon sets _NET_WM_ICON to img at each of iconSizes that fit in a
// request, or deletes it for nil.
func (w *x11Window) setIcon(img *image.NRGBA) error {
	prop, err := w.atom("_NET_WM_ICON")
	if err != nil {
		return err
	}
	if img == nil {
		return w.send(request(19, 0, u32s(w.win, prop))) // DeleteProperty
	}
	return w.property(prop, 6, 32, netWMIcon(img, w.maxReq-24)) // CARDINAL
}

// netWMIcon is _NET_WM_ICON's data, at most limit bytes: for each of
// iconSizes in turn while they fit, its width and height and its pixels,
// row by row, each a CARDINAL of its alpha, red, green and blue from the
// top byte down.
func netWMIcon(img *image.NRGBA, limit int) []byte {
	sizes, n := iconSizes[:], 0
	for i, s := range sizes {
		if n+4*(2+s*s) > limit {
			sizes = sizes[:i]
			break
		}
		n += 4 * (2 + s*s)
	}
	b := make([]byte, 0, n)
	for _, s := range sizes {
		b = le.AppendUint32(b, uint32(s))
		b = le.AppendUint32(b, uint32(s))
		p := scaleIcon(img, s, s).Pix
		for i := 0; i < len(p); i += 4 {
			b = le.AppendUint32(b, uint32(p[i+3])<<24|uint32(p[i])<<16|uint32(p[i+1])<<8|uint32(p[i+2]))
		}
	}
	return b
}

// setFullscreen asks the window manager to show the window fullscreen,
// as _NET_WM_STATE_FULLSCREEN, or, with no window manager that does, moves
// it over the whole screen itself.
func (w *x11Window) setFullscreen(on bool) error {
	w.fs.mu.Lock()
	defer w.fs.mu.Unlock()
	if on == w.fs.on {
		return nil
	}
	atoms, err := w.atoms32(w.root, w.netSupported, 4)
	if err != nil {
		return err
	}
	w.fs.on, w.fs.shown = on, false
	if !slices.Contains(atoms, w.netFull) {
		return w.coverScreen(on)
	}
	action := uint32(0)
	if on {
		action = 1
	}
	ev := make([]byte, 32)
	ev[0], ev[1] = 33, 32
	le.PutUint32(ev[4:], w.win)
	le.PutUint32(ev[8:], w.netState.Load())
	copy(ev[12:], u32s(action, w.netFull, 0, 1))
	const redirect = 1<<19 | 1<<20
	return w.send(request(25, 0, u32s(w.root, redirect), ev))
}

func (w *x11Window) setMenu([]MenuItem) error { return nil }

// do minimizes the window, as ICCCM has a client ask the window manager
// to: a WM_CHANGE_STATE message to the root, to IconicState; or toggles
// it maximized.
func (w *x11Window) do(role Role) error {
	if role == Maximize {
		return w.toggleMaximized()
	}
	if role != Minimize {
		return nil
	}
	state, err := w.atom("WM_CHANGE_STATE")
	if err != nil {
		return err
	}
	ev := make([]byte, 32)
	ev[0], ev[1] = 33, 32
	le.PutUint32(ev[4:], w.win)
	le.PutUint32(ev[8:], state)
	copy(ev[12:], u32s(3))
	const redirect = 1<<19 | 1<<20
	return w.send(request(25, 0, u32s(w.root, redirect), ev))
}

// toggleMaximized asks the window manager to toggle the window's
// _NET_WM_STATE_MAXIMIZED_VERT and _HORZ.
func (w *x11Window) toggleMaximized() error {
	vert, err := w.atom("_NET_WM_STATE_MAXIMIZED_VERT")
	if err != nil {
		return err
	}
	horz, err := w.atom("_NET_WM_STATE_MAXIMIZED_HORZ")
	if err != nil {
		return err
	}
	ev := make([]byte, 32)
	ev[0], ev[1] = 33, 32
	le.PutUint32(ev[4:], w.win)
	le.PutUint32(ev[8:], w.netState.Load())
	copy(ev[12:], u32s(2, vert, horz, 1)) // _NET_WM_STATE_TOGGLE, from an application
	const redirect = 1<<19 | 1<<20
	return w.send(request(25, 0, u32s(w.root, redirect), ev))
}

// moveResizeDirs are _NET_WM_MOVERESIZE's directions, by edge.
var moveResizeDirs = map[Edge]uint32{
	EdgeTop | EdgeLeft: 0, EdgeTop: 1, EdgeTop | EdgeRight: 2, EdgeRight: 3, EdgeBottom | EdgeRight: 4,
	EdgeBottom: 5, EdgeBottom | EdgeLeft: 6, EdgeLeft: 7, 0: 8,
}

// drag asks the window manager to move or resize the window as the
// pointer moves, with a _NET_WM_MOVERESIZE message to the root, once the
// window has let go of the pointer its button press grabbed.
func (w *x11Window) drag(edge Edge) error {
	atoms, err := w.atoms32(w.root, w.netSupported, 4)
	if err != nil {
		return err
	}
	moveResize, err := w.atom("_NET_WM_MOVERESIZE")
	if err != nil {
		return err
	}
	if !slices.Contains(atoms, moveResize) {
		return ErrUnsupported
	}
	ptr, err := w.call(request(38, 0, u32s(w.win))) // QueryPointer
	if err != nil {
		return err
	}
	if le.Uint16(ptr[24:])&(1<<8) == 0 { // Button1Mask
		return nil
	}
	x, y := uint32(int32(int16(le.Uint16(ptr[16:])))), uint32(int32(int16(le.Uint16(ptr[18:]))))
	ev := make([]byte, 32)
	ev[0], ev[1] = 33, 32
	le.PutUint32(ev[4:], w.win)
	le.PutUint32(ev[8:], moveResize)
	copy(ev[12:], u32s(x, y, moveResizeDirs[edge], 1, 1))
	const redirect = 1<<19 | 1<<20
	return w.send(request(27, 0, u32s(0)), request(25, 0, u32s(w.root, redirect), ev)) // UngrabPointer, SendEvent
}

// coverScreen moves the window over the whole screen, above the others,
// or back where it was.
func (w *x11Window) coverScreen(on bool) error {
	const xywh, stack = 1 | 2 | 4 | 8, 64
	if !on {
		if w.fs.saved == nil {
			return nil
		}
		g := w.fs.saved
		w.fs.saved = nil
		return w.send(request(12, 0, u32s(w.win, xywh), u32s(g...)))
	}
	win, err := w.call(request(14, 0, u32s(w.win)))
	if err != nil {
		return err
	}
	root, err := w.call(request(14, 0, u32s(w.root)))
	if err != nil {
		return err
	}
	w.fs.saved = []uint32{uint32(int32(int16(le.Uint16(win[12:])))), uint32(int32(int16(le.Uint16(win[14:])))),
		uint32(le.Uint16(win[16:])), uint32(le.Uint16(win[18:]))}
	return w.send(request(12, 0, u32s(w.win, xywh|stack), u32s(0, 0, uint32(le.Uint16(root[16:])), uint32(le.Uint16(root[18:])), 0)))
}

// atoms32 is property prop of window win, a list of 32-bit values of
// type typ, or none.
func (w *x11Window) atoms32(win, prop, typ uint32) ([]uint32, error) {
	rep, err := w.call(request(20, 0, u32s(win, prop, typ, 0, 1024)))
	if err != nil {
		return nil, err
	}
	if rep[1] != 32 {
		return nil, nil
	}
	n := min(int(le.Uint32(rep[16:])), (len(rep)-32)/4)
	v := make([]uint32, n)
	for i := range v {
		v[i] = le.Uint32(rep[32+4*i:])
	}
	return v, nil
}

// stateChanged reads the window's _NET_WM_STATE again as it changes and
// reports the window manager taking it out of fullscreen.
func (w *x11Window) stateChanged() {
	w.fs.mu.Lock()
	defer w.fs.mu.Unlock()
	if !w.fs.on {
		return
	}
	states, err := w.atoms32(w.win, w.netState.Load(), 4)
	if err != nil {
		return
	}
	switch has := slices.Contains(states, w.netFull); {
	case has:
		w.fs.shown = true
	case w.fs.shown:
		w.fs.on, w.fs.shown = false, false
		w.event(Event{Kind: Windowed})
	}
}

func (w *x11Window) poll(timeout time.Duration, into []Event) []Event {
	return pollChan(w.events, w.wakes, timeout, into)
}

func (w *x11Window) size() (width, height int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w, w.h
}

// configure is ConfigureWindow with the values mask names.
func (w *x11Window) configure(mask uint32, values ...int) error {
	v := make([]uint32, len(values))
	for i, n := range values {
		v[i] = uint32(int32(n))
	}
	return w.send(request(12, 0, u32s(w.win, mask), u32s(v...)))
}

func (w *x11Window) setSize(width, height int) error { return w.configure(4|8, width, height) }

// setSizeLimits sets WM_NORMAL_HINTS' minimum and maximum sizes.
func (w *x11Window) setSizeLimits(min, max [2]int) error {
	const pMinSize, pMaxSize, most = 1 << 4, 1 << 5, 1<<15 - 1
	h := make([]uint32, 18)
	if min != [2]int{} {
		h[0] |= pMinSize
		h[5], h[6] = uint32(min[0]), uint32(min[1])
	}
	if max != [2]int{} {
		h[0] |= pMaxSize
		h[7], h[8] = most, most
		if max[0] > 0 {
			h[7] = uint32(max[0])
		}
		if max[1] > 0 {
			h[8] = uint32(max[1])
		}
	}
	return w.property(40, 41, 32, u32s(h...)) // WM_NORMAL_HINTS, WM_SIZE_HINTS
}

// frame is the sizes of the window manager's frame around the window:
// left, right, top and bottom, none with no window manager.
func (w *x11Window) frame() ([4]int, error) {
	var f [4]int
	v, err := w.atoms32(w.win, w.extents.Load(), 6) // CARDINAL
	if err != nil || len(v) < 4 {
		return f, err
	}
	for i := range f {
		f[i] = int(v[i])
	}
	return f, nil
}

// position is where the window's frame is, as where its own top left
// corner is on the root window less the frame's left and top.
func (w *x11Window) position() (x, y int, err error) {
	rep, err := w.call(request(40, 0, u32s(w.win, w.root, 0))) // TranslateCoordinates
	if err != nil {
		return 0, 0, err
	}
	f, err := w.frame()
	if err != nil {
		return 0, 0, err
	}
	return int(int16(le.Uint16(rep[12:]))) - f[0], int(int16(le.Uint16(rep[14:]))) - f[2], nil
}

// setPosition moves the window, whose gravity is north west, so that a
// window manager puts its frame's top left corner at (x, y).
func (w *x11Window) setPosition(x, y int) error { return w.configure(1|2, x, y) }

// center moves the window to the middle of the root window.
func (w *x11Window) center() error {
	root, err := w.call(request(14, 0, u32s(w.root))) // GetGeometry
	if err != nil {
		return err
	}
	f, err := w.frame()
	if err != nil {
		return err
	}
	ww, wh := w.size()
	ow, oh := ww+f[0]+f[1], wh+f[2]+f[3]
	return w.setPosition((int(le.Uint16(root[16:]))-ow)/2, (int(le.Uint16(root[18:]))-oh)/2)
}

// moved looks, off the event reader, which has to read the replies, at
// where the window is, and reports a Move if it moved; one look is
// pending at a time.
func (w *x11Window) moved() {
	if !w.moving.CompareAndSwap(false, true) {
		return
	}
	goSafe(func() {
		w.at.Lock()
		defer w.at.Unlock()
		w.moving.Store(false)
		x, y, err := w.position()
		if err != nil || w.at.known && x == w.at.x && y == w.at.y {
			return
		}
		w.at.x, w.at.y, w.at.known = x, y, true
		w.event(Event{Kind: Move, X: float64(x), Y: float64(y)})
	})
}

func (w *x11Window) show(img *image.RGBA, at image.Point) error {
	ww, wh := w.size()
	r := image.Rect(at.X, at.Y, at.X+ww, at.Y+wh).Intersect(img.Rect)
	// Clear what img leaves uncovered, right of it and below.
	if right, below := r.Max.X-at.X, r.Max.Y-at.Y; right < ww || below < wh || r.Empty() {
		if r.Empty() {
			right, below = 0, 0
		}
		clear := func(x, y, cw, ch int) error {
			if cw <= 0 || ch <= 0 {
				return nil
			}
			g := make([]byte, 8)
			le.PutUint16(g, uint16(x))
			le.PutUint16(g[2:], uint16(y))
			le.PutUint16(g[4:], uint16(cw))
			le.PutUint16(g[6:], uint16(ch))
			return w.send(request(61, 0, u32s(w.win), g))
		}
		if err := clear(right, 0, ww-right, wh); err != nil {
			return err
		}
		if err := clear(0, below, right, wh-below); err != nil {
			return err
		}
	}
	if r.Empty() {
		return nil
	}
	cw := r.Dx()
	rows := max((w.maxReq-24)/(4*cw), 1)
	for y0 := r.Min.Y; y0 < r.Max.Y; y0 += rows {
		n := min(rows, r.Max.Y-y0)
		size := 4 * cw * n
		if cap(w.buf) < 24+size {
			w.buf = make([]byte, 24+size)
		}
		b := w.buf[:24+size]
		b[0], b[1] = 72, 2 // PutImage, ZPixmap
		le.PutUint16(b[2:], uint16((24+size)/4))
		le.PutUint32(b[4:], w.win)
		le.PutUint32(b[8:], w.gc)
		le.PutUint16(b[12:], uint16(cw))
		le.PutUint16(b[14:], uint16(n))
		le.PutUint16(b[16:], uint16(r.Min.X-at.X))
		le.PutUint16(b[18:], uint16(y0-at.Y))
		b[20], b[21] = 0, w.depth
		b[22], b[23] = 0, 0
		w.pixels(b[24:], img, r.Min.X, y0, cw, n)
		if err := w.send(b); err != nil {
			return err
		}
	}
	return nil
}

// pixels converts the w×n pixels of img at (x, y) into the server's pixel
// format in out.
func (w *x11Window) pixels(out []byte, img *image.RGBA, x, y, cw, n int) {
	rs, gs, bs := w.shift[0], w.shift[1], w.shift[2]
	std := w.lsb && rs == 16 && gs == 8 && bs == 0
	for j := range n {
		src := img.Pix[img.PixOffset(x, y+j):][:4*cw]
		dst := out[4*cw*j:][:4*cw]
		if std {
			for i := 0; i < len(src); i += 4 {
				dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0
			}
			continue
		}
		for i := 0; i < len(src); i += 4 {
			p := uint32(src[i])<<rs | uint32(src[i+1])<<gs | uint32(src[i+2])<<bs
			if w.lsb {
				le.PutUint32(dst[i:], p)
			} else {
				binary.BigEndian.PutUint32(dst[i:], p)
			}
		}
	}
}

// cursorGlyphs are the X cursor font glyphs shown for CSS cursor keywords.
var cursorGlyphs = map[string]uint16{
	"default": 68, "pointer": 60, "text": 152, "vertical-text": 152, "move": 52, "all-scroll": 52,
	"crosshair": 34, "wait": 150, "progress": 150, "help": 92, "not-allowed": 0, "no-drop": 0,
	"grab": 58, "grabbing": 58, "col-resize": 108, "ew-resize": 108, "e-resize": 108, "w-resize": 108,
	"row-resize": 116, "ns-resize": 116, "n-resize": 116, "s-resize": 116, "copy": 68, "alias": 68,
	"cell": 34, "nwse-resize": 14, "nw-resize": 134, "se-resize": 14, "nesw-resize": 12, "ne-resize": 136,
	"sw-resize": 12, "zoom-in": 68, "zoom-out": 68, "context-menu": 68,
}

// setCursor shows one of the X cursor font's shapes, or the arrow for a
// keyword it has none for.
func (w *x11Window) setCursor(c string) error {
	if c == w.cursor {
		return nil
	}
	w.cursor = c
	id, ok := w.cursors[c]
	if !ok {
		if w.font == 0 {
			w.font = w.newID()
			name := "cursor"
			body := make([]byte, 4, 4+len(name))
			le.PutUint16(body, uint16(len(name)))
			if err := w.send(request(45, 0, u32s(w.font), append(body, name...))); err != nil {
				return err
			}
		}
		g, known := cursorGlyphs[c]
		if !known {
			g = 68
		}
		id = w.newID()
		glyphs := make([]byte, 16)
		le.PutUint16(glyphs, g)
		le.PutUint16(glyphs[2:], g+1)
		le.PutUint16(glyphs[10:], 0xffff)
		le.PutUint16(glyphs[12:], 0xffff)
		le.PutUint16(glyphs[14:], 0xffff)
		if err := w.send(request(94, 0, u32s(id, w.font, w.font), glyphs)); err != nil {
			return err
		}
		w.cursors[c] = id
	}
	return w.send(request(2, 0, u32s(w.win, 1<<14, id)))
}

func (w *x11Window) wake() {
	wakeChan(w.wakes)
	stirred()
}

func (w *x11Window) close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	if w.win != 0 {
		w.sendLocked(request(4, 0, u32s(w.win)))
	}
	w.closed = true
	w.closeXlib()
	w.mu.Unlock()
	return w.conn.Close()
}

// read reads what the server sends: replies go to the caller waiting on
// them, events out as Events.
func (w *x11Window) read() {
	defer func() {
		w.evMu.Lock()
		w.evClosed = true
		close(w.events)
		w.evMu.Unlock()
		if w.dnd.msgs != nil {
			close(w.dnd.msgs)
		}
		if w.out.msgs != nil {
			close(w.out.msgs)
		}
		if w.clip.asked != nil {
			close(w.clip.asked)
		}
	}()
	defer close(w.replies)
	pkt := make([]byte, 32)
	var lastX, lastY float64
	for {
		if len(w.events) > 0 {
			stirred()
		}
		if _, err := io.ReadFull(w.conn, pkt); err != nil {
			return
		}
		if pkt[0]&0x7f >= 2 && w.outMessage(pkt) {
			continue
		}
		switch code := pkt[0] & 0x7f; code {
		case 0:
			// An error for a request no one waits on is dropped.
			if 1<<16|uint32(le.Uint16(pkt[2:])) == w.waiting.Load() {
				w.replies <- append([]byte(nil), pkt...)
			}
		case 1:
			rep := append([]byte(nil), pkt...)
			if extra := 4 * int(le.Uint32(pkt[4:])); extra > 0 {
				more := make([]byte, extra)
				if _, err := io.ReadFull(w.conn, more); err != nil {
					return
				}
				rep = append(rep, more...)
			}
			w.replies <- rep
		case 2, 3:
			key, kcode := w.keys.lookup(pkt[1], le.Uint16(pkt[28:]))
			e := Event{Kind: KeyDown, Key: key, Code: kcode, Mods: mods(le.Uint16(pkt[28:]))}
			if code == 3 {
				e.Kind = KeyUp
			}
			e.Mods = modsAfter(e.Mods, key, code == 2)
			w.events <- e
		case 4, 5:
			x, y := float64(int16(le.Uint16(pkt[24:]))), float64(int16(le.Uint16(pkt[26:])))
			m := mods(le.Uint16(pkt[28:]))
			switch b := pkt[1]; {
			case b >= 4 && b <= 7:
				if code == 4 {
					// Chrome on X11 scrolls 120 px a wheel notch.
					d := [4][2]float64{{0, -120}, {0, 120}, {-120, 0}, {120, 0}}[b-4]
					w.events <- Event{Kind: Wheel, X: x, Y: y, DX: d[0], DY: d[1], Mods: m}
				}
			default:
				kind := MouseDown
				if code == 5 {
					kind = MouseUp
				}
				w.events <- Event{Kind: kind, X: x, Y: y, Button: domButton(b), Mods: m}
			}
		case 6:
			x, y := float64(int16(le.Uint16(pkt[24:]))), float64(int16(le.Uint16(pkt[26:])))
			if x != lastX || y != lastY {
				lastX, lastY = x, y
				w.events <- Event{Kind: MouseMove, X: x, Y: y, Mods: mods(le.Uint16(pkt[28:]))}
			}
		case 8:
			w.events <- Event{Kind: MouseLeave}
		case 9, 10:
			// Grabs and ungrabs while the window keeps the focus are
			// not changes to it.
			if mode := pkt[8]; mode == 0 || mode == 3 {
				if code == 9 {
					w.events <- Event{Kind: Focus}
				} else {
					w.events <- Event{Kind: Blur}
				}
			}
		case 12:
			if le.Uint16(pkt[16:]) == 0 {
				w.events <- Event{Kind: Expose}
			}
		case 17:
			// The window was destroyed under us.
			w.events <- Event{Kind: Closed}
		case 18:
			// Window managers unmap the windows they minimize.
			w.events <- Event{Kind: Hidden}
		case 19:
			w.events <- Event{Kind: Visible}
		case 22:
			nw, nh := int(le.Uint16(pkt[20:])), int(le.Uint16(pkt[22:]))
			w.mu.Lock()
			changed := nw != w.w || nh != w.h
			w.w, w.h = nw, nh
			w.mu.Unlock()
			if changed {
				w.events <- Event{Kind: Resize, Width: nw, Height: nh}
			}
			w.moved()
		case 28:
			if w.clipEvent(pkt) || le.Uint32(pkt[4:]) != w.win {
				break
			}
			switch le.Uint32(pkt[8:]) {
			case w.netState.Load():
				goSafe(w.stateChanged)
			case w.extents.Load():
				w.moved()
			}
		case 29, 30:
			w.clipEvent(pkt)
		case 31, 33:
			if w.dndMessage(pkt) || w.clipEvent(pkt) {
				continue
			}
			if code == 33 && le.Uint32(pkt[12:]) == w.del.Load() {
				w.events <- Event{Kind: Close}
			}
		case 34:
			// The keyboard mapping changed: read it again, off this
			// goroutine, which has to read the reply.
			goSafe(func() { w.keys.load(w) })
		}
	}
}

// domButton is X button b numbered as the DOM numbers mouse buttons.
func domButton(b uint8) int {
	switch b {
	case 1:
		return 0
	case 2:
		return 1
	case 3:
		return 2
	case 8:
		return 3
	case 9:
		return 4
	}
	return int(b) - 1
}

func mods(state uint16) Mods {
	return Mods{Shift: state&1 != 0, Ctrl: state&4 != 0, Alt: state&8 != 0, Meta: state&64 != 0}
}

// modsAfter is m, the modifiers held before a key event, with the
// modifier key key itself pressed or released, as the DOM reports them.
func modsAfter(m Mods, key string, down bool) Mods {
	switch key {
	case "Shift":
		m.Shift = down
	case "Control":
		m.Ctrl = down
	case "Alt":
		m.Alt = down
	case "Meta":
		m.Meta = down
	}
	return m
}
