package js

import (
	"time"

	wjs "github.com/samyfodil/warp/js"
)

// A FakeTime is the time a page's Date reads in place of the system's, as
// Playwright's clock fakes it: Wall, in ms since the epoch, which runs on
// with the page's clock, or stands still if Fixed.
type FakeTime struct {
	Wall  float64
	Fixed bool
}

// clockState is how a program controls a page's time. A frozen clock
// moves only as the program, driving it, moves it, not with the system's,
// the time that goes by bringing only the page's own tasks closer; a held
// one fires no timers of scripts nor animation frames. fake, if set, is
// the time Date reads, wall at the page's clock at.
type clockState struct {
	frozen, held, driving bool
	fake                  *FakeTime
	at                    float64
}

// tasksPass brings the page's own tasks waiting on the clock d closer, as
// time goes by while it is frozen.
func (r *Runtime) tasksPass(d time.Duration) {
	if d <= 0 {
		return
	}
	q := &r.timers
	moved := false
	for i := range q.h {
		if !q.h[i].user {
			q.h[i].due -= d
			moved = true
		}
	}
	if moved {
		q.fix()
	}
	if r.reduceAt != 0 {
		r.reduceAt -= d
	}
}

// SetTime has Date read t from now on in the page and its frames, as
// Playwright's clock's setSystemTime, or setFixedTime if t is Fixed, has
// it; workers keep the system's.
func (r *Runtime) SetTime(t FakeTime) {
	if r.outside() {
		r.in(func() error {
			r.SetTime(t)
			return nil
		})
		return
	}
	defer r.guard()
	r.setTime(t)
}

func (r *Runtime) setTime(t FakeTime) {
	if r.outside() {
		r.in(func() error {
			r.setTime(t)
			return nil
		})
		return
	}
	first := r.clock.fake == nil
	r.clock.fake, r.clock.at = &t, r.ms()
	if first {
		for _, fn := range r.clockDates {
			r.call(fn)
		}
	}
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.setTime(t)
		}
	}
}

// Time is the time Date reads, if SetTime faked it.
func (r *Runtime) Time() (FakeTime, bool) {
	f := r.clock.fake
	if f == nil {
		return FakeTime{}, false
	}
	if f.Fixed {
		return *f, true
	}
	return FakeTime{Wall: f.Wall + r.ms() - r.clock.at}, true
}

// wallNow is the time Date reads, in ms since the epoch.
func (r *Runtime) wallNow() float64 {
	if t, ok := r.Time(); ok {
		return t.Wall
	}
	return float64(time.Now().UnixMicro()) / 1000
}

// Pause stops the page's clock, and its frames': from then on it moves
// only as RunFor and FastForward move it, and the timers of scripts and
// animation frames wait for them, as Playwright's clock pauses. The time
// that went by since the clock last moved goes by first.
func (r *Runtime) Pause() {
	defer r.guard()
	if !r.clock.frozen {
		r.Pass(0)
	}
	r.setClock(true, true, false)
	r.alignFrames()
}

// alignFrames has the frames' Date read the page's time, as Playwright's
// one clock has every frame read, rather than each its own, read a moment
// apart from the page's, which once paused could stand a part of a
// millisecond behind.
func (r *Runtime) alignFrames() {
	t, ok := r.Time()
	if !ok {
		return
	}
	for _, fd := range r.frames {
		if c := fd.rt; c != nil {
			c.clock.fake, c.clock.at = &FakeTime{Wall: t.Wall, Fixed: t.Fixed}, c.ms()
			c.alignFrames()
		}
	}
}

// Resume has the page's clock follow the system's again from where it is.
func (r *Runtime) Resume() {
	defer r.guard()
	r.setClock(false, false, false)
}

// Paused reports whether the page's clock is paused.
func (r *Runtime) Paused() bool { return r.clock.held }

func (r *Runtime) setClock(frozen, held, driving bool) {
	if r.outside() {
		r.in(func() error {
			r.setClock(frozen, held, driving)
			return nil
		})
		return
	}
	if r.clock.frozen && !frozen {
		r.stampClock()
	}
	r.clock.frozen, r.clock.held, r.clock.driving = frozen, held, driving
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.setClock(frozen, held, driving)
		}
	}
}

// RunFor moves the page's clock on by d as a program does, firing the
// timers due on the way in the order they are due, and rendering a frame,
// with its animation frames, at each multiple of frame it passes that one
// is wanted at, as Playwright's clock's runFor does. A paused clock stays
// paused; another runs on with the system's from its new time.
func (r *Runtime) RunFor(d, frame time.Duration) error {
	if r.outside() {
		return r.in(func() error { return r.RunFor(d, frame) })
	}
	defer r.guard()
	return r.ahead(func() error {
		for left := max(d, 0); left > 0; {
			step := min(left, frame-r.now%frame)
			r.Advance(step)
			left -= step
			if r.now%frame == 0 && r.WantsFrame() {
				if err := r.Frame(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// FastForward moves the page's clock on by d as a program does, the
// timers due meanwhile firing once each at its new time, then renders a
// frame, as Playwright's clock's fastForward does.
func (r *Runtime) FastForward(d time.Duration) error {
	if r.outside() {
		return r.in(func() error { return r.FastForward(d) })
	}
	defer r.guard()
	return r.fastForward(d, nil)
}

// PauseAt pauses the page's clock, as Pause does, and moves it on to
// wall, as FastForward does, Date then reading wall itself rather than
// the sum of its time and the time gone by, which, a float, can fall a
// part of a millisecond short and floor to the one before. A fixed time
// stays as it is.
func (r *Runtime) PauseAt(wall float64) error {
	r.Pause()
	defer r.guard()
	t, ok := r.Time()
	d := wall - t.Wall
	if !ok || d <= 0 {
		return nil
	}
	var land *FakeTime
	if !t.Fixed {
		land = &FakeTime{Wall: wall}
	}
	return r.fastForward(time.Duration(d*float64(time.Millisecond)), land)
}

// fastForward is FastForward, Date reading land, if set, once the time
// has passed.
func (r *Runtime) fastForward(d time.Duration, land *FakeTime) error {
	return r.ahead(func() error {
		r.Pass(d)
		if land != nil {
			r.setTime(*land)
		}
		r.Advance(0)
		if r.WantsFrame() {
			return r.Frame()
		}
		return nil
	})
}

// ahead runs move with the clock frozen and the timers free, then puts
// the clock back as it was.
func (r *Runtime) ahead(move func() error) error {
	frozen, held := r.clock.frozen, r.clock.held
	if !frozen {
		r.Pass(0)
	}
	r.setClock(true, false, true)
	defer r.setClock(frozen, held, false)
	return move()
}

// startClock sets the clock of a page as its options have it, or a
// frame's as its parent's is; a worker keeps the system's.
func (r *Runtime) startClock() {
	if r.isWorker {
		return
	}
	if p := r.parent; p != nil {
		r.clock.frozen, r.clock.held, r.clock.driving = p.clock.frozen, p.clock.held, p.clock.driving
		if t, ok := p.Time(); ok {
			r.clock.fake, r.clock.at = &t, r.ms()
		}
		return
	}
	r.clock.frozen, r.clock.held = r.opt.Paused, r.opt.Paused
	if t := r.opt.Time; t != nil {
		c := *t
		r.clock.fake, r.clock.at = &c, r.ms()
	}
}

// clockHost gives web.js's host h what it reads the page's time with.
func (r *Runtime) clockHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	set("wallNow", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.wallNow()), nil })
	set("fakeClock", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.clock.fake != nil), nil })
}
