package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
)

// A Clock is the clock of a context's pages, as Playwright's is. Until a
// call installs it, pages read the system's time. Installed, their Date
// reads its time, and it runs on with the system's until paused; paused,
// it moves only as RunFor, FastForward and PauseAt move it, and the
// timers of scripts and animation frames wait for it, while the rest of a
// page, its network and its messages, runs on. A call that is not Install
// installs it first at the system's time. Workers keep the system's time.
type Clock struct{ c *Context }

// Clock is the clock of the context's pages.
func (c *Context) Clock() *Clock { return &Clock{c} }

// Clock is the clock of the page's context.
func (p *Page) Clock() *Clock { return p.c.Clock() }

// ClockOptions are Install's: Time is the time the clock starts at, now
// if zero.
type ClockOptions struct {
	Time time.Time
}

// Install has the context's pages read the clock's time, from opt.Time,
// or now.
func (k *Clock) Install(ctx context.Context, opt ClockOptions) error {
	t := opt.Time
	if t.IsZero() {
		t = time.Now()
	}
	return k.do(ctx, clockInstall, unixMs(t))
}

// PauseAt moves the clock on to t, the timers due before then firing once
// each, and pauses it there. t may not be before the clock's time.
func (k *Clock) PauseAt(ctx context.Context, t time.Time) error {
	return k.do(ctx, clockPauseAt, unixMs(t))
}

// Resume has a paused clock run on with the system's from where it is.
func (k *Clock) Resume(ctx context.Context) error { return k.do(ctx, clockResume, 0) }

// RunFor moves the clock on by d, firing the timers due on the way in the
// order they are due, and an animation frame every frameEvery.
func (k *Clock) RunFor(ctx context.Context, d time.Duration) error {
	return k.do(ctx, clockRunFor, durMs(d))
}

// FastForward moves the clock on by d, the timers due meanwhile firing
// once each at its new time, as for a machine that slept.
func (k *Clock) FastForward(ctx context.Context, d time.Duration) error {
	return k.do(ctx, clockFastForward, durMs(d))
}

// SetFixedTime has Date read t from now on, as time passes and timers
// fire.
func (k *Clock) SetFixedTime(ctx context.Context, t time.Time) error {
	return k.do(ctx, clockSetFixed, unixMs(t))
}

// SetSystemTime has Date read t now, running on from there, and fires no
// timers.
func (k *Clock) SetSystemTime(ctx context.Context, t time.Time) error {
	return k.do(ctx, clockSetSystem, unixMs(t))
}

func unixMs(t time.Time) float64     { return float64(t.UnixMicro()) / 1000 }
func durMs(d time.Duration) float64  { return float64(d) / float64(time.Millisecond) }
func msDur(ms float64) time.Duration { return time.Duration(ms * float64(time.Millisecond)) }

// clockOp is a call on a clock, as the child's service names it.
type clockOp = browserv1.ClockRequest_Op

const (
	clockInstall     = browserv1.ClockRequest_OP_INSTALL
	clockPauseAt     = browserv1.ClockRequest_OP_PAUSE_AT
	clockResume      = browserv1.ClockRequest_OP_RESUME
	clockRunFor      = browserv1.ClockRequest_OP_RUN_FOR
	clockFastForward = browserv1.ClockRequest_OP_FAST_FORWARD
	clockSetFixed    = browserv1.ClockRequest_OP_SET_FIXED_TIME
	clockSetSystem   = browserv1.ClockRequest_OP_SET_SYSTEM_TIME
)

// clockState is a context's clock: once installed, the time Date reads
// at at, which runs on with the system's unless paused or fixed. Its mu is
// its own, as a page starts its first document under the context's.
type clockState struct {
	mu                       sync.Mutex
	installed, paused, fixed bool
	wall                     float64
	at                       time.Time
}

// now is the clock's time, in ms since the epoch.
func (st *clockState) now() float64 {
	if st.paused || st.fixed {
		return st.wall
	}
	return st.wall + durMs(time.Since(st.at))
}

// start is the clock a new document of the context starts with, if it is
// installed, and whether it is paused.
func (c *Context) startClock() (*js.FakeTime, bool) {
	st := &c.clock
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.installed {
		return nil, false
	}
	return &js.FakeTime{Wall: st.now(), Fixed: st.fixed}, st.paused
}

// do makes call op, with its time or length in ms v, on the context's
// clock and on its pages'.
func (k *Clock) do(ctx context.Context, op clockOp, v float64) error {
	c := k.c
	if (op == clockRunFor || op == clockFastForward) && v < 0 {
		return errors.New("browser: clock: a negative time to move on by")
	}
	c.mu.Lock()
	closed := c.closed
	ps := make([]*Page, 0, len(c.pages))
	for p := range c.pages {
		ps = append(ps, p)
	}
	c.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if ch := c.child; ch != nil {
		_, err := act(ctx, ch, nil, ch.client.Clock, &browserv1.ClockRequest{Op: op, Value: v})
		return err
	}
	st := &c.clock
	st.mu.Lock()
	if !st.installed {
		st.installed, st.wall, st.at = true, unixMs(time.Now()), time.Now()
	}
	was := st.now()
	if op == clockPauseAt && v < was {
		st.mu.Unlock()
		return fmt.Errorf("browser: clock: cannot pause at %s, before the clock's time, %s", time.UnixMilli(int64(v)).UTC().Format(time.RFC3339Nano), time.UnixMilli(int64(was)).UTC().Format(time.RFC3339Nano))
	}
	st.wall = was
	switch op {
	case clockInstall, clockSetSystem:
		st.wall, st.fixed = v, false
	case clockSetFixed:
		st.wall, st.fixed = v, true
	case clockPauseAt:
		st.paused = true
		if !st.fixed {
			st.wall = v
		}
	case clockResume:
		st.paused = false
	case clockRunFor, clockFastForward:
		if !st.fixed {
			st.wall += v
		}
	}
	st.at = time.Now()
	st.mu.Unlock()
	var errs []error
	for _, p := range ps {
		if err := p.clock(ctx, op, v, was); err != nil && !errors.Is(err, ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// clock makes call op on the clock of the page's document, whose time
// was the context's was before it, installing it there first if need be.
func (p *Page) clock(ctx context.Context, op clockOp, v, was float64) error {
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	return p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		rt := t.rt
		if rt == nil {
			return nil, nil
		}
		cur, ok := rt.Time()
		if !ok {
			cur = js.FakeTime{Wall: was}
			rt.SetTime(cur)
		}
		var err error
		switch op {
		case clockInstall, clockSetSystem:
			rt.SetTime(js.FakeTime{Wall: v})
		case clockSetFixed:
			rt.SetTime(js.FakeTime{Wall: v, Fixed: true})
		case clockPauseAt:
			rt.Pause()
			cur, _ = rt.Time()
			if d := v - cur.Wall; d > 0 {
				err = rt.FastForward(msDur(d))
			}
		case clockResume:
			rt.Resume()
		case clockRunFor:
			err = rt.RunFor(msDur(v), frameEvery)
		case clockFastForward:
			err = rt.FastForward(msDur(v))
		}
		t.act()
		return nil, err
	})
}

func (s *server) Clock(ctx context.Context, req *connect.Request[browserv1.ClockRequest]) (*connect.Response[browserv1.ClockResponse], error) {
	err := s.onContext(ctx, "Clock", req.Header(), func(ctx context.Context, c *Context) error {
		return c.Clock().do(ctx, req.Msg.Op, req.Msg.Value)
	})
	return reply(s, &browserv1.ClockResponse{}, err)
}
