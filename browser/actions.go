package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// A check is a condition an element meets before an action on it, as
// Playwright's actionability checks name them.
type check uint8

const (
	// visible: a box of some size, with visibility visible.
	visible check = 1 << iota
	// stable: the same box across a frame.
	stable
	// enabled: not disabled, natively or by aria-disabled.
	enabled
	// editable: enabled and not read-only.
	editable
	// pointer: the element at the point to act at is it, or in it.
	pointer
	// forced: with pointer, the element is scrolled into view and acted
	// at without the check.
	forced
	// label: an element in a label that is not a control itself stands
	// for the label's control, as Playwright's follow-label retargeting
	// has it.
	label
)

// waiting is what an element waits for before an action: what it is not
// yet, for the error of an action that times out.
type waiting string

// act waits, checking after each step of the page, until the element tg
// is meets checks, scrolled into view first if it takes the pointer,
// then runs fn with it and the point to act at, in the viewport. fn may
// have it wait longer, or fail. A navigation that what fn did starts is
// waited for until it commits, as Playwright waits for one an action
// starts. The action is bounded by ctx and the context's ActionTimeout.
func (p *Page) act(ctx context.Context, name string, tg target, checks check, at *Point, fn func(t *Tab, n page.Node, x, y float64) (waiting, error)) error {
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var why atomic.Pointer[waiting]
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		var last [4]float64
		var since time.Time
		var l *loading
		try := func() (bool, error) {
			if l != nil {
				return committed(t, l)
			}
			wait := func(w waiting) (bool, error) {
				why.Store(&w)
				return false, nil
			}
			n, w, err := p.find(t, tg)
			if err != nil {
				return true, err
			}
			if w != "" {
				return wait(w)
			}
			if checks&label != 0 {
				n = followLabel(n)
			}
			pg := t.rt.Page()
			if checks&visible != 0 && !shown(n) {
				return wait("not visible")
			}
			if checks&(enabled|editable) != 0 && n.AXDisabled() {
				return wait("not enabled")
			}
			if checks&editable != 0 && readOnly(n) {
				return wait("not editable")
			}
			var hops []page.Node
			if !n.IsZero() {
				hops, _ = frameHops(t.rt, n)
			}
			if checks&pointer != 0 {
				n.ScrollIntoView(page.ScrollCenterIfNeeded, page.ScrollCenterIfNeeded)
				for i := len(hops) - 1; i >= 0; i-- {
					hops[i].ScrollIntoView(page.ScrollCenterIfNeeded, page.ScrollCenterIfNeeded)
				}
			}
			var x, y float64
			if !n.IsZero() {
				if at != nil {
					ox, oy, _ := n.Page().PaddingOrigin(n)
					x, y = ox+at.X, oy+at.Y
				} else {
					x, y = point(n)
				}
				x, y = topPoint(t.rt, n, x, y)
			}
			if checks&stable != 0 {
				bx, by, bw, bh, _ := n.Bounds()
				now := mono.Now()
				if b := [4]float64{bx, by, bw, bh}; b != last || since.IsZero() {
					last, since = b, now
					return wait("not stable")
				}
				if now.Sub(since) < frameEvery {
					return wait("not stable")
				}
			}
			sx, sy := pg.ScrollPosition()
			if checks&pointer != 0 && checks&forced == 0 {
				if hit := pg.ElementAtDeep(x, y); !within(hit, n) {
					return wait(waiting(describe(hit) + " intercepts pointer events"))
				}
			}
			before := t.loading
			w, err = fn(t, n, hundredths(x-sx), hundredths(y-sy))
			if w != "" && err == nil {
				return wait(w)
			}
			t.act()
			if err != nil || t.loading == before || t.loading == nil {
				return true, err
			}
			l = t.loading
			return committed(t, l)
		}
		if done, err := try(); done {
			return nil, err
		}
		return try, nil
	})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		if w := why.Load(); w != nil {
			return fmt.Errorf("browser: %s %s: %w: the element is %s", name, tg, err, *w)
		}
	}
	return err
}

// followLabel is the control of the label element n is in, if n is not a
// control or a link itself, else n.
func followLabel(n page.Node) page.Node {
	if n.IsZero() || n.IsContentEditable() {
		return n
	}
	if ok, _ := n.Matches("a, input, textarea, button, select, [role=link], [role=button], [role=checkbox], [role=switch], [role=radio]"); ok {
		return n
	}
	if l, _ := n.Closest("label"); !l.IsZero() {
		if c := l.LabelControl(); !c.IsZero() {
			return c
		}
	}
	return n
}

// hundredths is v cut to hundredths of a px, as Playwright cuts the point
// it acts at (roundPoint in its server's dom.ts), which events in Chrome
// then have, as floats.
func hundredths(v float64) float64 { return math.Trunc(v*100) / 100 }

// committed reports whether navigation l has committed or ended.
func committed(t *Tab, l *loading) (bool, error) {
	return l.rt != nil || l.err != nil || t.loading != l, nil
}

// shown reports whether element n is visible as Playwright has it: with
// visibility visible and a box of some width and height, or for one with
// display contents, a child that is.
func shown(n page.Node) bool {
	if n.ComputedStyle("display") == "contents" {
		for c := n.FirstChild(); !c.IsZero(); c = c.NextSibling() {
			if c.Type() == page.ElementNode && shown(c) {
				return true
			}
		}
		return false
	}
	_, _, w, h, ok := n.Bounds()
	return ok && w > 0 && h > 0 && n.ComputedStyle("visibility") == "visible"
}

// readOnly reports whether element n takes no text: a read-only input or
// text area, or another element with aria-readonly, or one that is none
// of these nor editable content.
func readOnly(n page.Node) bool {
	switch n.LocalName() {
	case "input", "textarea", "select":
		_, ok := n.Attr("readonly")
		return ok && n.LocalName() != "select"
	}
	if v, ok := n.Attr("aria-readonly"); ok {
		return strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return !n.IsContentEditable()
}

// point is where an action on element n acts, in px of the page: the
// center of the first of its boxes, as much of it as shows in the
// viewport.
func point(n page.Node) (x, y float64) {
	sx, sy := n.DocumentScroll()
	vw, vh := n.DocumentViewport()
	r := [4]float64{}
	for _, b := range n.Rects() {
		if b[2]*b[3] >= 1 {
			r = b
			break
		}
	}
	if r[2]*r[3] < 1 {
		r[0], r[1], r[2], r[3], _ = n.Bounds()
	}
	left, top := max(r[0], sx), max(r[1], sy)
	right, bottom := min(r[0]+r[2], sx+float64(vw)), min(r[1]+r[3], sy+float64(vh))
	if right <= left || bottom <= top {
		return r[0] + r[2]/2, r[1] + r[3]/2
	}
	return (left + right) / 2, (top + bottom) / 2
}

// within reports whether hit is n or in it, across the boundaries of
// shadow trees.
func within(hit, n page.Node) bool {
	for h := hit; !h.IsZero(); {
		if h == n {
			return true
		}
		if up := h.Parent(); !up.IsZero() {
			h = up
		} else {
			h = h.Host()
		}
	}
	return false
}

// describe names element n for an error: its tag, id and classes.
func describe(n page.Node) string {
	if n.IsZero() {
		return "nothing"
	}
	s := "<" + n.LocalName()
	if v, ok := n.Attr("id"); ok {
		s += " id=" + strconv.Quote(v)
	}
	if v, ok := n.Attr("class"); ok {
		s += " class=" + strconv.Quote(v)
	}
	return s + ">"
}

// Click clicks the element ref names with the main mouse button, as a
// user moving the mouse to it and pressing the button does, once it is
// visible, stable, enabled and not covered, scrolling it into view. The
// options change the button, the number of clicks, where it clicks, and
// what it waits for, as Playwright's do.
func (p *Page) Click(ctx context.Context, ref string, opts ...ClickOptions) error {
	return p.click(ctx, "click", target{ref: ref}, first(opts))
}

// DblClick double clicks the element ref names, as Click clicks it.
func (p *Page) DblClick(ctx context.Context, ref string, opts ...ClickOptions) error {
	o := first(opts)
	o.ClickCount = 2
	return p.click(ctx, "double click", target{ref: ref}, o)
}

func (p *Page) click(ctx context.Context, name string, tg target, o ClickOptions) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.Click, &browserv1.ClickRequest{PageId: p.id, Target: tg.wire(), Options: pointerOptions(o)})
		return err
	}
	checks := visible | stable | enabled | pointer
	if o.Force {
		checks = pointer | forced
	}
	count := max(o.ClickCount, 1)
	var restore func()
	err := p.act(ctx, name, tg, checks, o.Position, func(t *Tab, _ page.Node, x, y float64) (waiting, error) {
		if o.Trial {
			return "", nil
		}
		restore = t.holdMods(o.Modifiers)
		t.mouseTo(x, y, 1)
		if o.Delay > 0 {
			t.mouseButton(window.MouseDown, o.Button, 1)
			return "", nil
		}
		for c := 1; c <= count; c++ {
			t.mouseButton(window.MouseDown, o.Button, c)
			t.mouseButton(window.MouseUp, o.Button, c)
		}
		restore()
		return "", nil
	})
	if err != nil || o.Trial || o.Delay <= 0 {
		return err
	}
	return p.restOfClicks(ctx, o.Button, count, o.Delay, func(*Tab) { restore() })
}

// pointerOptions are o as the child process takes them.
func pointerOptions(o ClickOptions) *browserv1.PointerOptions {
	w := &browserv1.PointerOptions{Button: int32(o.Button), ClickCount: int32(o.ClickCount), DelayNs: int64(o.Delay),
		Modifiers: uint32(o.Modifiers), Force: o.Force, Trial: o.Trial}
	if o.Position != nil {
		w.Positioned, w.X, w.Y = true, o.Position.X, o.Position.Y
	}
	return w
}

// clickOptions are the ClickOptions w gives.
func clickOptions(w *browserv1.PointerOptions) ClickOptions {
	o := ClickOptions{Button: MouseButton(w.GetButton()), ClickCount: int(w.GetClickCount()), Delay: time.Duration(w.GetDelayNs()),
		Modifiers: Modifiers(w.GetModifiers()), Force: w.GetForce(), Trial: w.GetTrial()}
	if w.GetPositioned() {
		o.Position = &Point{w.GetX(), w.GetY()}
	}
	return o
}

// Hover moves the mouse over the element ref names once it is visible,
// stable and not covered, scrolling it into view.
func (p *Page) Hover(ctx context.Context, ref string, opts ...HoverOptions) error {
	return p.hover(ctx, target{ref: ref}, first(opts))
}

func (p *Page) hover(ctx context.Context, tg target, o HoverOptions) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.Hover, &browserv1.HoverRequest{PageId: p.id, Target: tg.wire(),
			Options: pointerOptions(ClickOptions{Modifiers: o.Modifiers, Position: o.Position, Force: o.Force, Trial: o.Trial})})
		return err
	}
	checks := visible | stable | pointer
	if o.Force {
		checks = pointer | forced
	}
	return p.act(ctx, "hover", tg, checks, o.Position, func(t *Tab, _ page.Node, x, y float64) (waiting, error) {
		if o.Trial {
			return "", nil
		}
		restore := t.holdMods(o.Modifiers)
		t.mouseTo(x, y, 1)
		restore()
		return "", nil
	})
}

// Fill puts value in the input or text area ref names in place of what
// is in it, once it is visible, enabled and editable: it focuses it and
// selects all of it, then commits value as an input method commits text,
// or with value empty, presses Delete, as Playwright fills a field. A
// date, time, color or range input gets value set, then input and change
// events, as Playwright sets them; other input types without text are
// refused.
func (p *Page) Fill(ctx context.Context, ref, value string) error {
	return p.fill(ctx, target{ref: ref}, value)
}

func (p *Page) fill(ctx context.Context, tg target, value string) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.Fill, &browserv1.FillRequest{PageId: p.id, Target: tg.wire(), Value: value})
		return err
	}
	return p.act(ctx, "fill", tg, visible|editable|label, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
		switch n.LocalName() {
		case "textarea":
		case "input":
			switch typ := n.InputType(); typ {
			case "color", "date", "time", "datetime-local", "month", "range", "week":
				// These Playwright sets the value of rather than typing it.
				value = strings.TrimSpace(value)
				if typ == "color" {
					value = strings.ToLower(value)
				}
				focusFrames(t, n)
				n.Focus()
				n.SetValue(value)
				if n.ControlValue() != value {
					return "", fmt.Errorf("browser: fill %s: malformed value %q", tg, value)
				}
				n.Dispatch(&page.Event{Type: "input", Bubbles: true, Composed: true})
				n.Dispatch(&page.Event{Type: "change", Bubbles: true})
				return "", nil
			case "number":
				value = strings.TrimSpace(value)
				if _, err := strconv.ParseFloat(value, 64); err != nil && value != "" {
					return "", fmt.Errorf("browser: fill %s: %q is not a number", tg, value)
				}
			}
			if !n.IsTextField() {
				return "", fmt.Errorf("browser: fill %s: an input of type %q cannot be filled", tg, n.InputType())
			}
		default:
			if !n.IsContentEditable() {
				return "", fmt.Errorf("browser: fill %s: not an input, a text area or editable content", tg)
			}
		}
		focusFrames(t, n)
		if n.IsTextField() {
			n.Focus()
			n.Select()
		} else {
			n.Select()
			n.Focus()
		}
		if value == "" {
			t.press(press{key: keys["Delete"]})
			return "", nil
		}
		t.rt.Page().InsertText(value)
		return "", nil
	})
}

// Press presses key, with the modifiers its name gives held, at the
// element ref names, focusing it first, or at what has focus if ref is
// empty: "Enter", "a", "KeyA", "Control+A", "Shift+ArrowLeft". The key
// events go through the browser as a user's would, so a key that scrolls
// the page scrolls it.
func (p *Page) Press(ctx context.Context, ref, key string, opts ...KeyOptions) error {
	return p.press(ctx, target{ref: ref}, key, first(opts).Delay, false)
}

// press presses key at the element tg finds, or each key that types key
// in turn if sequentially, each held for delay.
func (p *Page) press(ctx context.Context, tg target, key string, delay time.Duration, sequentially bool) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.Press, &browserv1.PressRequest{PageId: p.id, Target: tg.wire(), Key: key,
			DelayNs: int64(delay), Sequentially: sequentially})
		return err
	}
	ks := typed(key)
	if !sequentially {
		k, err := parsePress(key)
		if err != nil {
			return err
		}
		ks = []press{k}
	}
	err := p.act(ctx, "press", tg, 0, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
		if !n.IsZero() {
			focusFrames(t, n)
			if n.Page().ActiveElement() != n {
				n.Focus()
			}
		}
		if delay <= 0 {
			for _, k := range ks {
				t.press(k)
			}
		}
		return "", nil
	})
	if err != nil || delay <= 0 {
		return err
	}
	return p.pressKeys(ctx, ks, delay)
}

// SelectOption selects the options of the select ref names whose value
// or label is one of values, and no others, once it is visible and
// enabled and has such options, as a user's choice of them does, and
// returns the values of the options it selected. A select without
// multiple takes one value.
func (p *Page) SelectOption(ctx context.Context, ref string, values ...string) ([]string, error) {
	return p.selectOption(ctx, target{ref: ref}, values)
}

func (p *Page) selectOption(ctx context.Context, tg target, values []string) ([]string, error) {
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.SelectOption, &browserv1.SelectOptionRequest{PageId: p.id, Target: tg.wire(), Values: values})
		return res.GetValues(), err
	}
	var chose []string
	err := p.act(ctx, "select option", tg, visible|enabled|label, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
		if n.LocalName() != "select" {
			return "", fmt.Errorf("browser: select option %s: not a select", tg)
		}
		if _, multiple := n.Attr("multiple"); !multiple && len(values) > 1 {
			return "", fmt.Errorf("browser: select option %s: a select without multiple takes one value, not %d", tg, len(values))
		}
		pg := n.Page()
		var opts []page.Node
		for _, v := range values {
			var o page.Node
			for i := range pg.SelectLength(n, false) {
				c, _ := pg.SelectItem(n, false, i)
				if c.OptionValue() == v || c.OptionLabel() == v {
					o = c
					break
				}
			}
			switch {
			case o.IsZero():
				return waiting(fmt.Sprintf("without an option %q", v)), nil
			case o.Disabled():
				return "", fmt.Errorf("browser: select option %s: the option %q is disabled", tg, v)
			}
			opts = append(opts, o)
		}
		n.Choose(opts)
		chose = chose[:0]
		for i := range pg.SelectLength(n, true) {
			c, _ := pg.SelectItem(n, true, i)
			chose = append(chose, c.OptionValue())
		}
		return "", nil
	})
	return chose, err
}

// Check checks the checkbox or radio button ref names by clicking it, if
// it is not checked, and fails if the click leaves it unchecked.
func (p *Page) Check(ctx context.Context, ref string) error {
	return p.setChecked(ctx, target{ref: ref}, true)
}

// Uncheck unchecks the checkbox ref names by clicking it, if it is
// checked, and fails if the click leaves it checked.
func (p *Page) Uncheck(ctx context.Context, ref string) error {
	return p.setChecked(ctx, target{ref: ref}, false)
}

func (p *Page) setChecked(ctx context.Context, tg target, on bool) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.SetChecked, &browserv1.SetCheckedRequest{PageId: p.id, Target: tg.wire(), Checked: on})
		return err
	}
	state := func() (checked bool, err error) {
		err = p.act(ctx, "check", tg, 0, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
			c, ok := checkedState(n)
			if !ok {
				return "", fmt.Errorf("browser: check %s: not a checkbox or radio button", tg)
			}
			checked = c
			return "", nil
		})
		return checked, err
	}
	was, err := state()
	if err != nil || was == on {
		return err
	}
	if err := p.click(ctx, "click", tg, ClickOptions{}); err != nil {
		return err
	}
	now, err := state()
	if err == nil && now != on {
		err = fmt.Errorf("browser: check %s: clicking it did not change its state", tg)
	}
	return err
}

// checkedState is whether element n is checked, and whether it is a
// checkbox or radio button, natively or by its role.
func checkedState(n page.Node) (checked, ok bool) {
	if n.LocalName() == "input" {
		switch n.InputType() {
		case "checkbox", "radio":
			return n.Checked(), true
		}
	}
	x, in := n.AX()
	switch x.Role {
	case "checkbox", "radio", "switch", "menuitemcheckbox", "menuitemradio":
		return x.Checked == "true", in
	}
	return false, false
}

// ScrollIntoView scrolls the element ref names into view, if it is not
// all in view, once it is stable.
func (p *Page) ScrollIntoView(ctx context.Context, ref string) error {
	return p.scrollIntoView(ctx, target{ref: ref})
}

func (p *Page) scrollIntoView(ctx context.Context, tg target) error {
	if ch := p.c.child; ch != nil {
		_, err := act(ctx, ch, p, ch.client.ScrollIntoView, &browserv1.ScrollIntoViewRequest{PageId: p.id, Target: tg.wire()})
		return err
	}
	return p.act(ctx, "scroll into view", tg, stable, nil, func(_ *Tab, n page.Node, _, _ float64) (waiting, error) {
		n.ScrollIntoView(page.ScrollCenterIfNeeded, page.ScrollCenterIfNeeded)
		return "", nil
	})
}
