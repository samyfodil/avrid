package browser

import (
	"image"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/internal/scrollcurve"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/window"
)

// mainLoop runs the window while the page, its scripts, style, layout and
// paint run on a goroutine of their own, as Chrome's compositor thread
// runs beside its main thread: it takes the window's events to the page's
// goroutine, shows the frames the page's goroutine hands it, and between
// them scrolls the frame last shown as the wheel turns, from the pixels
// the GPU keeps, so that scrolling does not wait for the page.
type mainLoop struct {
	win Window
	tab *Tab
	// done is called with what the tab ended with.
	done func(error)
	mu   sync.Mutex
	// queue is the events the page's goroutine has yet to take, each with
	// how far it scrolls the viewport; wake is signalled as events are
	// queued.
	queue []queued
	wake  chan struct{}
	// queuedAt is when the oldest event queued came, and fresh is set as
	// events come until the chrome is asked to take them (serve), which
	// serving is set while it has yet to.
	queuedAt time.Time
	fresh    bool
	serving  atomic.Bool
	// hungAsked is set once the tab was asked to show the Page
	// Unresponsive dialog for the events queued (askHung).
	hungAsked bool
	// until is when the page's goroutine, waiting for events, wakes, zero
	// while it is busy, or forever if never.
	until   time.Time
	forever bool

	// shows takes what the page's goroutine has the window's do, and
	// shown gives back what it panicked with, if it did.
	shows chan func()
	shown chan error
	exit  chan error

	// The rest is the window goroutine's. base is where the frame last
	// handed over is scrolled to, and userScrolls whether the wheel
	// scrolls the page then, maxScroll how far, and regions where the
	// page is asked about the wheel first; pos is where the wheel has
	// scrolled it to since, as the page will once it takes the events
	// queued, and scrolled where the frame last drawn is.
	base, viewH   int
	top           int
	userScrolls   bool
	maxScroll     int
	regions       []page.WheelRegion
	pos, scrolled int
	// glide is the wheel's scroll of the viewport under way, if gliding,
	// from glideAt, and gesture the turn of the wheel under way.
	glide   scrollcurve.Curve
	gliding bool
	glideAt time.Time
	gesture gesture
	// hold is set while a frame handed over is drawn that is then drawn
	// again scrolled, so that it is not presented.
	hold bool
	// resized is set from a resize until the page's goroutine has drawn
	// a frame of the new size.
	resized bool
}

// The kinds of the events the window's goroutine hands the page's for a
// turn of the wheel in place of the window's.
const (
	// wheelBegins and wheelTurn are a notch of the wheel the page
	// scrolls for, the first of a gesture and the rest.
	wheelBegins window.Kind = 200 + iota
	wheelTurn
	// wheelHeard is a notch the window's goroutine scrolls the viewport
	// for, which the page only hears.
	wheelHeard
	// glided is the viewport scrolled by DY by the glide, or at once by
	// an exact scroll, which Precise says.
	glided
	// wheelEnds ends the gesture going on.
	wheelEnds
)

// A gesture is a turn of the wheel: its notches, each within
// gestureGap of the last and gestureSlop px of the first, with the same
// keys held, and on the way the first went until one scrolled, as
// Chrome's MouseWheelPhaseHandler groups them into one scroll, which it
// latches to one target. glides says the viewport is that target, which
// the window's goroutine scrolls.
type gesture struct {
	on     bool
	last   time.Time
	x, y   float64
	mods   window.Mods
	dx, dy float64
	glides bool
}

const (
	gestureGap  = 500 * time.Millisecond
	gestureSlop = 10
)

// begins reports whether notch e, turned at t, begins a gesture rather
// than goes on with g.
func (g *gesture) begins(e window.Event, t time.Time) bool {
	if !g.on || t.Sub(g.last) >= gestureGap || e.Mods != g.mods {
		return true
	}
	if dx, dy := e.X-g.x, e.Y-g.y; dx*dx+dy*dy >= gestureSlop*gestureSlop {
		return true
	}
	way := func(a, b float64) bool { return a == 0 && b == 0 || a*b > 0 }
	return !g.glides && !(way(e.DX, g.dx) && way(e.DY, g.dy))
}

// glidesFor reports whether the window's goroutine scrolls the viewport
// for a gesture e begins, as Chrome's compositor scrolls it unless the
// page is to say what e scrolls: the viewport can scroll e's way, and e
// is a turn of the wheel up or down with no keys held that change it,
// over no region of the page's that might scroll something else that
// way.
func (m *mainLoop) glidesFor(e window.Event) bool {
	if m.resized || !m.userScrolls || m.maxScroll == 0 || e.DX != 0 || e.DY == 0 || e.Mods.Shift || e.Mods.Ctrl || e.Mods.Meta {
		return false
	}
	to := float64(m.pos)
	if m.gliding {
		to = m.glide.Target()[1]
	}
	if e.DY < 0 && to <= 0 || e.DY > 0 && to >= float64(m.maxScroll) {
		return false
	}
	// The page's regions are where it last drew them, which those that
	// scroll with it are no longer if the glide scrolled it since.
	x, y, moved := e.X, e.Y-float64(m.top), float64(m.pos-m.base)
	for _, r := range m.regions {
		if !r.Always && !(e.DY < 0 && r.Up) && !(e.DY > 0 && r.Down) {
			continue
		}
		if x >= r.X0 && x < r.X1 && (y >= r.Y0 && y < r.Y1 || y+moved >= r.Y0 && y+moved < r.Y1) {
			return false
		}
	}
	return true
}

// wheel glides the viewport by dy more at t, within how far it scrolls,
// as cc animates a notch, or moves on the target of the glide under way.
func (m *mainLoop) wheel(dy float64, t time.Time) {
	if m.gliding {
		to := m.glide.Target()[1]
		if to2 := min(max(to+dy, 0), float64(m.maxScroll)); to2 != to {
			m.glide.Retarget(t.Sub(m.glideAt), [2]float64{0, to2})
		}
		return
	}
	from := float64(m.pos)
	to := min(max(from+dy, 0), float64(m.maxScroll))
	if to != from {
		m.glide, m.glideAt, m.gliding = scrollcurve.New([2]float64{0, from}, [2]float64{0, to}), t, true
	}
}

// step queues the page's viewport scrolled to where the glide is at t,
// reporting whether it queued any.
func (m *mainLoop) step(t time.Time) bool {
	if !m.gliding {
		return false
	}
	e := t.Sub(m.glideAt)
	v := m.glide.At(e)[1]
	m.gliding = e <= m.glide.Duration()
	s := int(math.Round(v))
	if s == m.pos {
		return false
	}
	dy := float64(s - m.pos)
	m.pos = s
	m.queue = append(m.queue, queued{e: window.Event{Kind: glided, DY: dy}, dy: dy})
	return true
}

// glideTick is how often the glide steps.
const glideTick = 4 * time.Millisecond

type queued struct {
	e  window.Event
	dy float64
}

// relay is the window as the page's goroutine sees it while Run runs:
// its events come from the window's goroutine.
type relay struct {
	Window
	m *mainLoop
}

// pollBusy is how long the window goroutine waits for events while the
// page's goroutine is busy and may hand it a frame.
const pollBusy = 2 * time.Millisecond

func (r *relay) Poll(wait time.Duration) []window.Event {
	m := r.m
	m.mu.Lock()
	if len(m.queue) == 0 && wait != 0 {
		m.until, m.forever = mono.Now().Add(wait), wait < 0
		m.mu.Unlock()
		var timeout <-chan time.Time
		if wait > 0 {
			t := time.NewTimer(wait)
			defer t.Stop()
			timeout = t.C
		}
		select {
		case <-m.wake:
		case <-timeout:
		}
		m.mu.Lock()
	}
	m.until, m.forever = time.Time{}, false
	evs := make([]window.Event, len(m.queue))
	for i, q := range m.queue {
		evs[i] = q.e
	}
	m.queue = m.queue[:0]
	m.queuedAt, m.fresh, m.hungAsked = time.Time{}, false, false
	m.mu.Unlock()
	return evs
}

// SetFullscreen puts the window in fullscreen, or out of it, on the
// window's goroutine.
func (r *relay) SetFullscreen(on bool) error {
	fw, ok := r.Window.(fullscreener)
	if !ok {
		return window.ErrUnsupported
	}
	var err error
	r.m.show(func() { err = fw.SetFullscreen(on) })
	<-r.m.shown
	return err
}

// show hands fn to the window's goroutine, waking it from waiting for the
// window's events, as it waits for as long as it takes while the page's
// goroutine waits too.
func (m *mainLoop) show(fn func()) {
	m.wakeWindow()
	m.shows <- fn
}

// wakeWindow wakes the window's goroutine if it waits for the window's
// events, for a window that can be woken, as a window.Window can.
func (m *mainLoop) wakeWindow() {
	if w, ok := m.win.(interface{ Wake() }); ok {
		w.Wake()
	}
}

// StartDrag hands the page's drag to the window system on the window's
// goroutine, as its window does it.
func (r *relay) StartDrag(d window.DragData, allowed string) error {
	dw, ok := r.Window.(windowDragger)
	if !ok {
		return errNoDrag
	}
	var err error
	r.m.show(func() { err = dw.StartDrag(d, allowed) })
	<-r.m.shown
	return err
}

func (r *relay) Handle() (window.Handle, error) {
	if hw, ok := r.Window.(interface{ Handle() (window.Handle, error) }); ok {
		return hw.Handle()
	}
	return window.Handle{}, window.ErrUnsupported
}

// Run goes to the page at u, unless it is empty, and runs the browser
// until its window is closed or Stop is called.
func (b *Tab) Run(u string) error {
	if _, ok := b.win.(*headless); ok {
		return b.run(u)
	}
	var ws Windows
	var err error
	ws.Add(b, u, func(e error) { err = e })
	ws.Run()
	return err
}

// Windows runs tabs shown in windows on one goroutine, the one their
// windows' events come to, as Tab.Run runs one: the program's main one
// on macOS and Windows, which gets the events of all its windows. Its
// zero value is ready to use.
type Windows struct {
	mu    sync.Mutex
	added []*mainLoop
}

// Add has the tabs Run runs run t, going to the page at u unless it is
// empty: from its next turn if it runs, else once it is called. Its page
// starts at once. done, if not nil, is called on Run's goroutine with
// what t ended with, as Tab.Run returns it. Add is safe to call from any
// goroutine; t must be shown in a window, and run once.
func (ws *Windows) Add(t *Tab, u string, done func(error)) {
	m := &mainLoop{win: t.win, tab: t, done: done, wake: t.wake, shows: make(chan func()), shown: make(chan error), exit: make(chan error, 1)}
	t.main, t.win = m, &relay{Window: t.win, m: m}
	exit := func(err error) {
		m.exit <- err
		m.wakeWindow()
	}
	panics.Go(func() { exit(t.run(u)) }, exit)
	ws.mu.Lock()
	ws.added = append(ws.added, m)
	ws.mu.Unlock()
	m.wakeWindow()
}

// Run runs the tabs Add gives it, on the calling goroutine, until they
// have all ended: those added later wait for it to be called again. It
// waits for their windows' events in the first's Poll, which wakes for
// the others' too as window.Window's does, and polls the others with no
// wait.
func (ws *Windows) Run() {
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	var loops []*mainLoop
	for {
		ws.mu.Lock()
		loops = append(loops, ws.added...)
		ws.added = nil
		ws.mu.Unlock()
		if len(loops) == 0 {
			return
		}
		timeout := time.Duration(-1)
		for _, m := range loops {
			if t := m.timeout(); t >= 0 && (timeout < 0 || t < timeout) {
				timeout = t
			}
		}
		live := loops[:0]
		for i, m := range loops {
			wait := timeout
			if i > 0 {
				wait = 0
			}
			if over, err := m.turn(m.win.Poll(wait)); over {
				t := m.tab
				t.main, t.win = nil, m.win
				if m.done != nil {
					m.done(err)
				}
				continue
			}
			live = append(live, m)
		}
		clear(loops[len(live):])
		loops = live
	}
}

// timeout is how long the window's goroutine may wait for the window's
// events before the loop turns again, or forever if negative.
func (m *mainLoop) timeout() time.Duration {
	timeout := pollBusy
	m.mu.Lock()
	if m.forever {
		timeout = -1
	} else if !m.until.IsZero() {
		timeout = max(m.until.Sub(mono.Now()), pollBusy)
	}
	m.mu.Unlock()
	if m.pos != m.scrolled && m.tab.gpu != nil {
		timeout = pollBusy
	}
	if m.gliding && (timeout < 0 || timeout > glideTick) {
		timeout = glideTick
	}
	if g := &m.gesture; g.on {
		if d := max(g.last.Add(gestureGap).Sub(mono.Now()), 0); timeout < 0 || timeout > d {
			timeout = d
		}
	}
	return timeout
}

// turn takes the window's events evs to the page's goroutine, scrolling
// as the wheel turns, and does what that goroutine hands over, reporting
// once it has ended, and with what.
func (m *mainLoop) turn(evs []window.Event) (bool, error) {
	now := mono.Now()
	m.mu.Lock()
	queued0 := len(m.queue)
	if g := &m.gesture; g.on && now.Sub(g.last) >= gestureGap {
		m.endGesture()
	}
	for _, e := range evs {
		switch e.Kind {
		case window.Wheel:
			if e.Y >= float64(m.top) && (e.DX != 0 || e.DY != 0) {
				m.turnWheel(e, now)
				continue
			}
		case window.Resize:
			m.resized = true
			m.gliding = false
		case window.Close, window.Closed:
			m.tab.Stop()
		}
		m.queue = append(m.queue, queued{e: e})
	}
	m.step(now)
	woke := len(m.queue) > queued0
	if woke && m.queuedAt.IsZero() {
		m.queuedAt = now
	}
	m.fresh = m.fresh || woke
	busy := !m.queuedAt.IsZero() && m.until.IsZero() && !m.forever
	if busy && m.fresh && now.Sub(m.queuedAt) >= serveAfter {
		m.fresh = false
		m.serve()
	}
	if busy && !m.hungAsked && now.Sub(m.queuedAt) >= hungDelay {
		m.hungAsked = true
		m.askHung()
	}
	m.mu.Unlock()
	if woke {
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
	select {
	case fn := <-m.shows:
		err := panics.Try(func() error {
			fn()
			return nil
		})
		if err != nil {
			m.hold = false
		}
		m.shown <- err
		return false, nil
	case err := <-m.exit:
		return true, err
	default:
	}
	if m.pos != m.scrolled {
		m.tab.scrollKept()
	}
	return false, nil
}

// turnWheel takes notch e of the wheel, turned at t, to the page's
// goroutine, or glides the viewport for it, which the page then hears.
// A wheel turned by exact px scrolls at once, as Chrome scrolls one, and
// latches nothing.
func (m *mainLoop) turnWheel(e window.Event, t time.Time) {
	if e.Precise {
		if !m.glidesFor(e) {
			m.queue = append(m.queue, queued{e: e})
			return
		}
		m.gliding = false
		dy := min(max(float64(m.pos)+e.DY, 0), float64(m.maxScroll)) - float64(m.pos)
		m.pos += int(dy)
		heard := e
		heard.Kind = wheelHeard
		m.queue = append(m.queue, queued{e: heard}, queued{e: window.Event{Kind: glided, DY: dy, Precise: true}, dy: dy})
		return
	}
	g := &m.gesture
	begins := g.begins(e, t)
	if begins {
		if g.on {
			m.endGesture()
		}
		*g = gesture{on: true, x: e.X, y: e.Y, mods: e.Mods, dx: e.DX, dy: e.DY, glides: m.glidesFor(e)}
	}
	g.last = t
	switch {
	case g.glides:
		m.wheel(e.DY, t)
		e.Kind = wheelHeard
	case begins:
		e.Kind = wheelBegins
	default:
		e.Kind = wheelTurn
	}
	m.queue = append(m.queue, queued{e: e})
}

// endGesture ends the gesture going on, as Chrome's
// MouseWheelPhaseHandler does once the next notch breaks it or none has
// come for gestureGap, and tells the page.
func (m *mainLoop) endGesture() {
	m.gesture.on = false
	m.queue = append(m.queue, queued{e: window.Event{Kind: wheelEnds}})
}

// present shows the frame, on the window's goroutine while Run runs.
func (b *Tab) present() {
	m := b.main
	if m == nil {
		b.show()
		return
	}
	b.regions = b.rt.Page().WheelRegions(b.regions[:0])
	m.show(func() {
		p := b.rt.Page()
		m.regions = append(m.regions[:0], b.regions...)
		_, y := p.ScrollPosition()
		m.base, m.viewH, m.top = int(y), b.h-b.barH(), b.barH()
		m.maxScroll, m.userScrolls = p.UserScroll()
		// Where the page would be had it scrolled only as the glide had
		// it: if it is elsewhere, scrolled by a script or the keys or
		// stopped short, the glide stops there.
		m.mu.Lock()
		want := m.pos
		for _, q := range m.queue {
			want -= int(q.dy)
		}
		if want != m.base {
			m.gliding = false
			m.pos += m.base - want
		}
		m.mu.Unlock()
		m.hold = m.pos != m.base
		b.show()
		m.hold = false
		m.resized, m.scrolled = false, m.base
		if m.pos != m.base {
			if !b.scrollKept() && b.gpu != nil {
				b.gpu.Present()
			}
		}
	})
	// The page crashes if showing it panicked.
	if err := <-m.shown; err != nil {
		panic(err)
	}
}

// scrollKept draws the frame last shown scrolled by the wheel since, as
// far as the page's pixels the GPU keeps reach, which are those
// ViewportLayers painted ahead of its viewport, reporting whether it
// presented one.
func (b *Tab) scrollKept() bool {
	m, c := b.main, b.gpu
	if c == nil || len(b.layers) == 0 {
		return false
	}
	viewH, s0 := m.viewH, m.base
	var content *compose.Layer
	for i := range b.layers {
		if b.layers[i].ID&layerIDs == page.LayerContent {
			content = &b.layers[i]
		}
	}
	if content == nil || content.Src.Dy() < viewH {
		return false
	}
	s := min(max(m.pos, s0-viewH, 0), s0+viewH, content.H-viewH)
	if s == m.scrolled {
		return false
	}
	m.scrolled = s
	d := s - s0
	ls := b.kept[:0]
	for _, l := range b.layers {
		switch id := l.ID & layerIDs; {
		case id == page.LayerContent:
			l.Src = l.Src.Add(image.Pt(0, d))
		case id >= page.LayerFader && id < layerToolbar:
			// The plane's rows on the page, of which those on screen show.
			top := l.At.Y - m.top + s0 - l.Src.Min.Y
			r0, r1 := max(top, s), min(top+l.H, s+viewH)
			if r0 >= r1 {
				continue
			}
			l.Src.Min.Y, l.Src.Max.Y = r0-top, r1-top
			l.At.Y = m.top + r0 - s
		case l.Place != nil:
			src, at, ok := l.Place(d)
			if !ok {
				continue
			}
			l.Src, l.At = src, at
		}
		ls = append(ls, l)
	}
	b.kept = ls
	if err := c.Kept(ls); err != nil {
		return false
	}
	c.Present()
	return true
}

// aheadEvery is how often the rows of a page painted ahead of its
// viewport, for scrollKept, are painted again as they change.
const aheadEvery = 100 * time.Millisecond

// layerIDs are the bits of a layer's ID that say which it is, under those
// showGPU sets for the page it is of.
const layerIDs = 1<<44 - 1

// ahead uploads the rows of the page's layers that ViewportLayers painted
// ahead of its viewport, for scrollKept.
func (b *Tab) ahead(layers []compose.Layer) {
	viewH := b.h - b.barH()
	s0 := int(b.scroll)
	for i := range layers {
		l := &layers[i]
		switch id := l.ID & layerIDs; {
		case id == page.LayerContent:
			b.gpu.Upload(l, s0-viewH, s0+2*viewH)
		case id >= page.LayerFader && id < layerToolbar:
			top := l.At.Y - b.barH() + s0 - l.Src.Min.Y
			b.gpu.Upload(l, s0-viewH-top, s0+2*viewH-top)
		case l.Place != nil:
			b.gpu.Upload(l, 0, l.H)
		}
	}
}
