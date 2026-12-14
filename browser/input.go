package browser

import (
	"context"
	"fmt"
	"runtime"
	"time"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/window"
)

// A MouseButton is a button of the mouse, numbered as the DOM numbers
// them.
type MouseButton int

const (
	ButtonLeft MouseButton = iota
	ButtonMiddle
	ButtonRight
)

// Modifiers are modifier keys to hold.
type Modifiers uint8

const (
	ModAlt Modifiers = 1 << iota
	ModControl
	ModMeta
	ModShift
	// ModControlOrMeta is Meta on macOS and Control elsewhere.
	ModControlOrMeta
)

// held is m as the window reports modifiers.
func (m Modifiers) held() window.Mods {
	if m&ModControlOrMeta != 0 {
		if runtime.GOOS == "darwin" {
			m |= ModMeta
		} else {
			m |= ModControl
		}
	}
	return window.Mods{Alt: m&ModAlt != 0, Ctrl: m&ModControl != 0, Meta: m&ModMeta != 0, Shift: m&ModShift != 0}
}

// A Point is a point in CSS px.
type Point struct{ X, Y float64 }

// ClickOptions change how an action clicks. The zero value clicks once
// with the left button at the middle of the element's visible part, once
// it is visible, stable, enabled and not covered.
type ClickOptions struct {
	Button MouseButton
	// ClickCount is how many clicks in a row to make, 2 for a double
	// click; 0 is 1. DblClick makes 2.
	ClickCount int
	// Delay is how long to hold the button each time, and to wait
	// between clicks.
	Delay time.Duration
	// Modifiers are pressed before the click and released after it, as
	// keys, Alt first and Shift last.
	Modifiers Modifiers
	// Position is where to click from the corner of the element's
	// padding box.
	Position *Point
	// Force clicks without waiting for the element to be visible,
	// stable, enabled and not covered.
	Force bool
	// Trial waits for all that and scrolls the element into view, but
	// does not click.
	Trial bool
}

// HoverOptions change how Hover moves the mouse, as ClickOptions change
// a click.
type HoverOptions struct {
	Modifiers Modifiers
	Position  *Point
	Force     bool
	Trial     bool
}

// MouseOptions change a press of the mouse's buttons.
type MouseOptions struct {
	Button MouseButton
	// ClickCount is how many presses in a row this is, 2 for the second
	// of a double click; 0 is 1. Mouse.Click makes this many clicks.
	ClickCount int
	// Delay is, for Mouse.Click and Mouse.DblClick, how long to hold the
	// button each time and to wait between clicks.
	Delay time.Duration
}

// MoveOptions change how the mouse moves.
type MoveOptions struct {
	// Steps is how many mouse moves to make on the way, 1 if 0.
	Steps int
}

// KeyOptions change a press of keys.
type KeyOptions struct {
	// Delay is how long to hold each key, and for typing, to wait
	// before inserting a character not on the keyboard.
	Delay time.Duration
}

func first[T any](opts []T) T {
	var o T
	if len(opts) > 0 {
		o = opts[0]
	}
	return o
}

// Mouse is the page's mouse, as Playwright's page.mouse is: it is where
// the last action on the page or call left it, at first the viewport's
// corner, its points CSS px in the viewport, and its events carry the
// modifiers the page's Keyboard holds. Its calls wait, as actions do, for
// a navigation they start to commit.
type Mouse struct{ p *Page }

// Mouse is the page's mouse.
func (p *Page) Mouse() *Mouse { return &Mouse{p} }

// Move moves the mouse to (x, y), in Steps moves along the way.
func (m *Mouse) Move(ctx context.Context, x, y float64, opts ...MoveOptions) error {
	return m.p.mouse(ctx, mouseCall{kind: browserv1.MouseRequest_KIND_MOVE, x: x, y: y, steps: first(opts).Steps})
}

// Down presses a button where the mouse is.
func (m *Mouse) Down(ctx context.Context, opts ...MouseOptions) error {
	o := first(opts)
	return m.p.mouse(ctx, mouseCall{kind: browserv1.MouseRequest_KIND_DOWN, button: o.Button, clicks: o.ClickCount})
}

// Up releases a button where the mouse is.
func (m *Mouse) Up(ctx context.Context, opts ...MouseOptions) error {
	o := first(opts)
	return m.p.mouse(ctx, mouseCall{kind: browserv1.MouseRequest_KIND_UP, button: o.Button, clicks: o.ClickCount})
}

// Click moves the mouse to (x, y) and clicks there ClickCount times.
func (m *Mouse) Click(ctx context.Context, x, y float64, opts ...MouseOptions) error {
	o := first(opts)
	return m.p.mouse(ctx, mouseCall{kind: browserv1.MouseRequest_KIND_CLICK, x: x, y: y, button: o.Button, clicks: o.ClickCount, delay: o.Delay})
}

// DblClick moves the mouse to (x, y) and double clicks there.
func (m *Mouse) DblClick(ctx context.Context, x, y float64, opts ...MouseOptions) error {
	o := first(opts)
	o.ClickCount = 2
	return m.Click(ctx, x, y, o)
}

// Wheel turns the wheel by (dx, dy) px where the mouse is: a wheel event,
// then unless it is canceled, a scroll of what is there. It does not wait
// for the scroll to end, as Playwright does not.
func (m *Mouse) Wheel(ctx context.Context, dx, dy float64) error {
	return m.p.mouse(ctx, mouseCall{kind: browserv1.MouseRequest_KIND_WHEEL, x: dx, y: dy})
}

// A mouseCall is a call on the Mouse.
type mouseCall struct {
	kind   browserv1.MouseRequest_Kind
	x, y   float64
	steps  int
	button MouseButton
	clicks int
	delay  time.Duration
}

func (p *Page) mouse(ctx context.Context, c mouseCall) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.Mouse, &browserv1.MouseRequest{PageId: p.id, Kind: c.kind, X: c.x, Y: c.y,
			Steps: int32(c.steps), Button: int32(c.button), ClickCount: int32(c.clicks), DelayNs: int64(c.delay)})
		return err
	}
	switch c.kind {
	case browserv1.MouseRequest_KIND_MOVE:
		return p.input(ctx, func(t *Tab) error { t.mouseTo(c.x, c.y, c.steps); return nil })
	case browserv1.MouseRequest_KIND_DOWN, browserv1.MouseRequest_KIND_UP:
		kind := window.MouseDown
		if c.kind == browserv1.MouseRequest_KIND_UP {
			kind = window.MouseUp
		}
		return p.input(ctx, func(t *Tab) error { t.mouseButton(kind, c.button, max(c.clicks, 1)); return nil })
	case browserv1.MouseRequest_KIND_CLICK:
		return p.clicks(ctx, c.x, c.y, c.button, max(c.clicks, 1), c.delay)
	case browserv1.MouseRequest_KIND_WHEEL:
		return p.input(ctx, func(t *Tab) error {
			t.handle(window.Event{Kind: window.Wheel, X: t.in.x, Y: t.in.y, DX: c.x, DY: c.y, Mods: t.in.mods})
			return nil
		})
	}
	return fmt.Errorf("browser: no such mouse call %v", c.kind)
}

// clicks moves the mouse to (x, y) and clicks button there count times,
// each held for delay and delay apart.
func (p *Page) clicks(ctx context.Context, x, y float64, button MouseButton, count int, delay time.Duration) error {
	if delay <= 0 {
		return p.input(ctx, func(t *Tab) error {
			t.mouseTo(x, y, 1)
			for c := 1; c <= count; c++ {
				t.mouseButton(window.MouseDown, button, c)
				t.mouseButton(window.MouseUp, button, c)
			}
			return nil
		})
	}
	err := p.input(ctx, func(t *Tab) error {
		t.mouseTo(x, y, 1)
		t.mouseButton(window.MouseDown, button, 1)
		return nil
	})
	if err != nil {
		return err
	}
	return p.restOfClicks(ctx, button, count, delay, nil)
}

// restOfClicks makes the rest of count clicks of button after the first
// press, each held for delay and delay apart, then calls done on the
// page's goroutine.
func (p *Page) restOfClicks(ctx context.Context, button MouseButton, count int, delay time.Duration, done func(t *Tab)) error {
	for c := 1; c <= count; c++ {
		if err := sleep(ctx, delay); err != nil {
			return err
		}
		if err := p.input(ctx, func(t *Tab) error {
			t.mouseButton(window.MouseUp, button, c)
			if c == count && done != nil {
				done(t)
			}
			return nil
		}); err != nil || c == count {
			return err
		}
		if err := sleep(ctx, delay); err != nil {
			return err
		}
		if err := p.input(ctx, func(t *Tab) error { t.mouseButton(window.MouseDown, button, c+1); return nil }); err != nil {
			return err
		}
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-tm.C:
		return nil
	}
}

// Keyboard is the page's keyboard, as Playwright's page.keyboard is: its
// keys go to what has focus, and the modifiers it holds are held for the
// page's Mouse and actions too. Keys are named as Page.Press names them.
// Its calls wait, as actions do, for a navigation they start to commit.
type Keyboard struct{ p *Page }

// Keyboard is the page's keyboard.
func (p *Page) Keyboard() *Keyboard { return &Keyboard{p} }

// Down presses key and holds it: a key already held repeats.
func (k *Keyboard) Down(ctx context.Context, key string) error {
	return k.p.keyboard(ctx, browserv1.KeyboardRequest_KIND_DOWN, key, 0)
}

// Up releases key.
func (k *Keyboard) Up(ctx context.Context, key string) error {
	return k.p.keyboard(ctx, browserv1.KeyboardRequest_KIND_UP, key, 0)
}

// Press presses and releases key, with the modifiers its name gives
// ("Control+A") held, holding it for Delay.
func (k *Keyboard) Press(ctx context.Context, key string, opts ...KeyOptions) error {
	return k.p.keyboard(ctx, browserv1.KeyboardRequest_KIND_PRESS, key, first(opts).Delay)
}

// Type presses the key of each character of text in turn, inserting the
// characters not on a US keyboard as an input method would; "\n" and
// "\r" press Enter.
func (k *Keyboard) Type(ctx context.Context, text string, opts ...KeyOptions) error {
	return k.p.keyboard(ctx, browserv1.KeyboardRequest_KIND_TYPE, text, first(opts).Delay)
}

// InsertText inserts text where the caret is, as an input method commits
// it: input events, without key events.
func (k *Keyboard) InsertText(ctx context.Context, text string) error {
	return k.p.keyboard(ctx, browserv1.KeyboardRequest_KIND_INSERT_TEXT, text, 0)
}

func (p *Page) keyboard(ctx context.Context, kind browserv1.KeyboardRequest_Kind, key string, delay time.Duration) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.Keyboard, &browserv1.KeyboardRequest{PageId: p.id, Kind: kind, Key: key, DelayNs: int64(delay)})
		return err
	}
	switch kind {
	case browserv1.KeyboardRequest_KIND_DOWN, browserv1.KeyboardRequest_KIND_UP:
		k, err := parsePress(key)
		if err != nil {
			return err
		}
		if len(k.mods) > 0 {
			return fmt.Errorf("browser: %q is not one key", key)
		}
		return p.input(ctx, func(t *Tab) error { t.key(k, kind == browserv1.KeyboardRequest_KIND_DOWN); return nil })
	case browserv1.KeyboardRequest_KIND_PRESS:
		k, err := parsePress(key)
		if err != nil {
			return err
		}
		return p.pressKeys(ctx, []press{k}, delay)
	case browserv1.KeyboardRequest_KIND_TYPE:
		return p.pressKeys(ctx, typed(key), delay)
	case browserv1.KeyboardRequest_KIND_INSERT_TEXT:
		return p.input(ctx, func(t *Tab) error { t.rt.Page().InsertText(key); return nil })
	}
	return fmt.Errorf("browser: no such keyboard call %v", kind)
}

// typed are the presses that type text: a key for each character on a US
// keyboard, Enter for a line break, and the others, with no key, to
// insert.
func typed(text string) []press {
	var ks []press
	for _, r := range text {
		s := string(r)
		if r == '\n' || r == '\r' {
			s = "Enter"
		}
		k, ok := keys[s]
		if !ok {
			ks = append(ks, press{insert: s})
			continue
		}
		ks = append(ks, press{key: k, shift: s == k.shifted && s != k.key})
	}
	return ks
}

// pressKeys presses each of ks in turn, each held for delay, on the page's
// goroutine.
func (p *Page) pressKeys(ctx context.Context, ks []press, delay time.Duration) error {
	if delay <= 0 {
		return p.input(ctx, func(t *Tab) error {
			for _, k := range ks {
				t.press(k)
			}
			return nil
		})
	}
	for _, k := range ks {
		if k.insert != "" {
			if err := sleep(ctx, delay); err != nil {
				return err
			}
			if err := p.input(ctx, func(t *Tab) error { t.rt.Page().InsertText(k.insert); return nil }); err != nil {
				return err
			}
			continue
		}
		if err := p.input(ctx, func(t *Tab) error {
			for _, m := range k.mods {
				t.key(press{key: keys[m]}, true)
			}
			t.key(press{key: k.key, shift: k.shift}, true)
			return nil
		}); err != nil {
			return err
		}
		if err := sleep(ctx, delay); err != nil {
			return err
		}
		if err := p.input(ctx, func(t *Tab) error {
			t.key(press{key: k.key, shift: k.shift}, false)
			for i := len(k.mods) - 1; i >= 0; i-- {
				t.key(press{key: keys[k.mods[i]]}, false)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// input is the state of the page's Mouse and Keyboard.
type input struct {
	// x and y are the mouse's point in the viewport.
	x, y float64
	// mods are the modifier keys the Keyboard holds.
	mods window.Mods
}

// mouseTo moves the mouse to (x, y) in steps moves.
func (t *Tab) mouseTo(x, y float64, steps int) {
	steps = max(steps, 1)
	fx, fy := t.in.x, t.in.y
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		t.in.x, t.in.y = fx+float64((x-fx)*f), fy+float64((y-fy)*f)
		t.handle(window.Event{Kind: window.MouseMove, X: t.in.x, Y: t.in.y, Mods: t.in.mods})
	}
}

// mouseButton presses or releases button where the mouse is, the clicks
// press in a row there.
func (t *Tab) mouseButton(kind window.Kind, button MouseButton, clicks int) {
	t.handle(window.Event{Kind: kind, X: t.in.x, Y: t.in.y, Button: int(button), Clicks: clicks, Mods: t.in.mods})
}

// key presses or releases k, a key without modifiers, its events carrying
// the modifiers held after it.
func (t *Tab) key(k press, down bool) {
	switch k.key.key {
	case "Alt":
		t.in.mods.Alt = down
	case "Control":
		t.in.mods.Ctrl = down
	case "Meta":
		t.in.mods.Meta = down
	case "Shift":
		t.in.mods.Shift = down
	}
	name := k.key.key
	if t.in.mods.Shift || k.shift {
		name = k.key.shifted
	}
	kind := window.KeyUp
	if down {
		kind = window.KeyDown
	}
	t.handle(window.Event{Kind: kind, Key: name, Code: k.key.code, Mods: t.in.mods})
}

// press presses and releases k with its modifiers, or inserts its text.
func (t *Tab) press(k press) {
	if k.insert != "" {
		t.rt.Page().InsertText(k.insert)
		return
	}
	evs, held := k.events(t.in.mods)
	for _, e := range evs {
		t.handle(e)
	}
	t.in.mods = held
}

// holdMods presses the modifier keys of m the Keyboard does not hold, and
// releases those it holds that m does not have, Alt first and Shift
// last, as Playwright does around a click, returning how to put them
// back. With m 0 it changes nothing.
func (t *Tab) holdMods(m Modifiers) (restore func()) {
	if m == 0 {
		return func() {}
	}
	was := t.in.mods
	t.setMods(m.held())
	return func() { t.setMods(was) }
}

func (t *Tab) setMods(want window.Mods) {
	for _, k := range []struct {
		name       string
		want, held bool
	}{{"Alt", want.Alt, t.in.mods.Alt}, {"Control", want.Ctrl, t.in.mods.Ctrl}, {"Meta", want.Meta, t.in.mods.Meta}, {"Shift", want.Shift, t.in.mods.Shift}} {
		if k.want != k.held {
			t.key(press{key: keys[k.name]}, k.want)
		}
	}
}

// input runs fn on the page's goroutine as input to the page, then, if
// that started a navigation, waits until it commits, as actions do.
func (p *Page) input(ctx context.Context, fn func(t *Tab) error) error {
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	return p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		before := t.loading
		err := fn(t)
		t.act()
		if err != nil || t.loading == before || t.loading == nil {
			return nil, err
		}
		l := t.loading
		if done, err := committed(t, l); done {
			return nil, err
		}
		return func() (bool, error) { return committed(t, l) }, nil
	})
}
