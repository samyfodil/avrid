package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"connectrpc.com/connect"
	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/page"
)

func (l *Locator) target() target { return target{loc: l} }

// Click clicks the element l finds, as Page.Click does a ref's.
func (l *Locator) Click(ctx context.Context, opts ...ClickOptions) error {
	return l.p.click(ctx, "click", l.target(), first(opts))
}

// DblClick double clicks the element l finds, as Page.DblClick does.
func (l *Locator) DblClick(ctx context.Context, opts ...ClickOptions) error {
	o := first(opts)
	o.ClickCount = 2
	return l.p.click(ctx, "double click", l.target(), o)
}

// Hover moves the mouse over the element l finds, as Page.Hover does.
func (l *Locator) Hover(ctx context.Context, opts ...HoverOptions) error {
	return l.p.hover(ctx, l.target(), first(opts))
}

// Fill puts value in the field l finds, as Page.Fill does.
func (l *Locator) Fill(ctx context.Context, value string) error {
	return l.p.fill(ctx, l.target(), value)
}

// Press presses key at the element l finds, as Page.Press does.
func (l *Locator) Press(ctx context.Context, key string, opts ...KeyOptions) error {
	return l.p.press(ctx, l.target(), key, first(opts).Delay, false)
}

// PressSequentially focuses the element l finds and types text there, as
// Keyboard.Type does.
func (l *Locator) PressSequentially(ctx context.Context, text string, opts ...KeyOptions) error {
	return l.p.press(ctx, l.target(), text, first(opts).Delay, true)
}

// Blur takes the focus from the element l finds, as its blur method does.
func (l *Locator) Blur(ctx context.Context) error {
	_, err := l.Evaluate(ctx, "e => e.blur()", nil)
	return err
}

// SelectOption selects the options of the select l finds, as
// Page.SelectOption does.
func (l *Locator) SelectOption(ctx context.Context, values ...string) ([]string, error) {
	return l.p.selectOption(ctx, l.target(), values)
}

// Check checks the checkbox or radio button l finds, as Page.Check does.
func (l *Locator) Check(ctx context.Context) error { return l.p.setChecked(ctx, l.target(), true) }

// Uncheck unchecks the checkbox l finds, as Page.Uncheck does.
func (l *Locator) Uncheck(ctx context.Context) error { return l.p.setChecked(ctx, l.target(), false) }

// ScrollIntoView scrolls the element l finds into view, as
// Page.ScrollIntoView does.
func (l *Locator) ScrollIntoView(ctx context.Context) error {
	return l.p.scrollIntoView(ctx, l.target())
}

// Text is the innerText of the element l finds, once it finds one.
func (l *Locator) Text(ctx context.Context) (string, error) { return l.p.text(ctx, l.target()) }

// A Box is an element's box in the viewport, px.
type Box struct {
	X, Y, Width, Height float64
}

// ElementState is a state WaitFor waits for.
type ElementState string

const (
	// Attached is an element found.
	Attached ElementState = "attached"
	// Detached is none found.
	Detached ElementState = "detached"
	// Visible is an element found that is visible.
	Visible ElementState = "visible"
	// Hidden is none found, or one that is not visible.
	Hidden ElementState = "hidden"
)

// Count is how many elements l finds now.
func (l *Locator) Count(ctx context.Context) (int, error) {
	res, err := l.ask(ctx, "count", "", func(t *Tab, out *browserv1.ElementResponse) (waiting, error) {
		ns, err := l.query(t)
		out.Count = int64(len(ns))
		return "", err
	})
	return int(res.GetCount()), err
}

// All is a locator for each element l finds now: its nth.
func (l *Locator) All(ctx context.Context) ([]*Locator, error) {
	n, err := l.Count(ctx)
	out := make([]*Locator, n)
	for i := range out {
		out[i] = l.Nth(i)
	}
	return out, err
}

// Attribute is attribute name of the element l finds, once it finds one,
// and whether it has it.
func (l *Locator) Attribute(ctx context.Context, name string) (string, bool, error) {
	res, err := l.on(ctx, "attribute", name, func(n page.Node, out *browserv1.ElementResponse) error {
		out.Text, out.Ok = n.Attr(name)
		return nil
	})
	return res.GetText(), res.GetOk(), err
}

// InputValue is the value of the input, text area or select l finds,
// once it finds one.
func (l *Locator) InputValue(ctx context.Context) (string, error) {
	res, err := l.on(ctx, "input value", "", func(n page.Node, out *browserv1.ElementResponse) error {
		switch n.LocalName() {
		case "input", "textarea":
			out.Text = n.ControlValue()
			return nil
		case "select":
			if o, ok := n.Page().SelectItem(n, true, 0); ok {
				out.Text = o.OptionValue()
			}
			return nil
		}
		return fmt.Errorf("browser: input value %s: not an input, a text area or a select", l)
	})
	return res.GetText(), err
}

// TextContent is the textContent of the element l finds, once it finds
// one.
func (l *Locator) TextContent(ctx context.Context) (string, error) {
	res, err := l.on(ctx, "text content", "", func(n page.Node, out *browserv1.ElementResponse) error {
		out.Text = n.Text()
		return nil
	})
	return res.GetText(), err
}

// InnerHTML is the innerHTML of the element l finds, once it finds one.
func (l *Locator) InnerHTML(ctx context.Context) (string, error) {
	res, err := l.on(ctx, "inner html", "", func(n page.Node, out *browserv1.ElementResponse) error {
		out.Text = n.InnerHTML()
		return nil
	})
	return res.GetText(), err
}

// IsVisible reports whether l finds an element now, and it is visible,
// as Playwright has it: a box of some size, with visibility visible.
func (l *Locator) IsVisible(ctx context.Context) (bool, error) {
	res, err := l.ask(ctx, "visible", "", func(t *Tab, out *browserv1.ElementResponse) (waiting, error) {
		ns, err := l.run(t, true)
		switch {
		case err != nil:
			return "", err
		case len(ns) > 1:
			return "", strict(l, ns)
		}
		out.Ok = len(ns) == 1 && shown(ns[0])
		return "", nil
	})
	return res.GetOk(), err
}

// IsHidden reports whether l finds no element now, or one that is not
// visible.
func (l *Locator) IsHidden(ctx context.Context) (bool, error) {
	v, err := l.IsVisible(ctx)
	return !v && err == nil, err
}

// IsEnabled reports whether the element l finds, once it finds one, is
// enabled: not disabled, natively or by aria-disabled.
func (l *Locator) IsEnabled(ctx context.Context) (bool, error) {
	res, err := l.on(ctx, "enabled", "", func(n page.Node, out *browserv1.ElementResponse) error {
		out.Ok = !n.AXDisabled()
		return nil
	})
	return res.GetOk(), err
}

// IsDisabled reports whether the element l finds is not enabled.
func (l *Locator) IsDisabled(ctx context.Context) (bool, error) {
	v, err := l.IsEnabled(ctx)
	return !v && err == nil, err
}

// IsEditable reports whether the element l finds, once it finds one, is
// editable as Playwright has it: enabled, and a form field without
// readonly, or of a role aria-readonly applies to without aria-readonly
// "true", or editable content. Any other element is an error.
func (l *Locator) IsEditable(ctx context.Context) (bool, error) {
	res, err := l.on(ctx, "editable", "", func(n page.Node, out *browserv1.ElementResponse) error {
		var ro bool
		switch {
		case n.LocalName() == "input" || n.LocalName() == "textarea" || n.LocalName() == "select":
			ro = n.HasAttr("readonly")
		case readonlyRoles[n.AXRole()]:
			v, _ := n.Attr("aria-readonly")
			ro = v == "true"
		case !n.IsContentEditable():
			return fmt.Errorf("browser: editable %s: not a form field, editable content, or of a role aria-readonly applies to", l)
		}
		out.Ok = !ro && !n.AXDisabled()
		return nil
	})
	return res.GetOk(), err
}

// readonlyRoles are the roles WAI-ARIA 1.2 lets aria-readonly apply to.
var readonlyRoles = map[string]bool{"checkbox": true, "combobox": true, "grid": true, "gridcell": true, "listbox": true,
	"radiogroup": true, "slider": true, "spinbutton": true, "textbox": true, "columnheader": true, "rowheader": true,
	"searchbox": true, "switch": true, "treegrid": true}

// IsChecked reports whether the checkbox or radio button l finds, once it
// finds one, is checked.
func (l *Locator) IsChecked(ctx context.Context) (bool, error) {
	res, err := l.on(ctx, "checked", "", func(n page.Node, out *browserv1.ElementResponse) error {
		c, ok := checkedState(n)
		if !ok {
			return fmt.Errorf("browser: checked %s: not a checkbox or radio button", l)
		}
		out.Ok = c
		return nil
	})
	return res.GetOk(), err
}

// Focus focuses the element l finds, once it finds one.
func (l *Locator) Focus(ctx context.Context) error {
	_, err := l.ask(ctx, "focus", "", func(t *Tab, _ *browserv1.ElementResponse) (waiting, error) {
		n, w, err := l.p.find(t, l.target())
		if w != "" || err != nil {
			return w, err
		}
		focusFrames(t, n)
		n.Focus()
		return "", nil
	})
	return err
}

// BoundingBox is the box of the element l finds, once it finds one, in
// the viewport, and false for one with no box.
func (l *Locator) BoundingBox(ctx context.Context) (Box, bool, error) {
	var sy float64
	res, err := l.ask(ctx, "bounding box", "", func(t *Tab, out *browserv1.ElementResponse) (waiting, error) {
		n, w, err := l.p.find(t, l.target())
		if w != "" || err != nil {
			return w, err
		}
		_, sy = t.rt.Page().ScrollPosition()
		if x, y, width, h, ok := n.Bounds(); ok {
			x, y = topPoint(t.rt, n, x, y)
			out.Ok, out.Box = true, []float64{x, y - sy, width, h}
		}
		return "", nil
	})
	if b := res.GetBox(); res.GetOk() && len(b) == 4 {
		return Box{b[0], b[1], b[2], b[3]}, true, err
	}
	return Box{}, false, err
}

// WaitFor waits until l finds what state says, bounded by ctx and the
// context's ActionTimeout.
func (l *Locator) WaitFor(ctx context.Context, state ElementState) error {
	switch state {
	case Attached, Detached, Visible, Hidden:
	default:
		return fmt.Errorf("browser: no element state %q", state)
	}
	_, err := l.ask(ctx, "wait for", string(state), func(t *Tab, _ *browserv1.ElementResponse) (waiting, error) {
		ns, err := l.run(t, true)
		switch {
		case err != nil:
			return "", err
		case len(ns) > 1:
			return "", strict(l, ns)
		}
		found, seen := len(ns) == 1, len(ns) == 1 && shown(ns[0])
		switch {
		case state == Attached && !found, state == Visible && !seen:
			return waiting("not " + string(state)), nil
		case state == Detached && found:
			return "still attached", nil
		case state == Hidden && seen:
			return "still visible", nil
		}
		return "", nil
	})
	return err
}

// Evaluate calls function src with the element l finds, once it finds
// one, and arg, as Page.Evaluate calls one with arg; a script that is not
// a function is evaluated alone. Its wait for the element is bounded by
// the context's ActionTimeout.
func (l *Locator) Evaluate(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	ctx, cancel := bounded(ctx, l.p.c.opt.ActionTimeout)
	defer cancel()
	return l.p.evaluate(ctx, src, arg, l.target(), false)
}

// EvaluateAll calls function src with an array of the elements l finds
// now, and arg.
func (l *Locator) EvaluateAll(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	return l.p.evaluate(ctx, src, arg, l.target(), true)
}

// on runs fn with the element l finds, once it finds one, for call query
// with name, in the child or here.
func (l *Locator) on(ctx context.Context, query, name string, fn func(n page.Node, out *browserv1.ElementResponse) error) (*browserv1.ElementResponse, error) {
	return l.ask(ctx, query, name, func(t *Tab, out *browserv1.ElementResponse) (waiting, error) {
		n, w, err := l.p.find(t, l.target())
		if w != "" || err != nil {
			return w, err
		}
		return "", fn(n, out)
	})
}

// ask runs fn on the page's goroutine after each step until it waits for
// nothing more, for call query with name, or asks the child to, bounded
// by ctx and the context's ActionTimeout.
func (l *Locator) ask(ctx context.Context, query, name string, fn func(t *Tab, out *browserv1.ElementResponse) (waiting, error)) (*browserv1.ElementResponse, error) {
	if l.err != nil {
		return nil, l.err
	}
	p := l.p
	if ch := p.c.child; ch != nil {
		return act(ctx, ch, p, ch.client.Element, &browserv1.ElementRequest{PageId: p.id, Target: l.target().wire(), Query: query, Name: name})
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	out := &browserv1.ElementResponse{}
	var why waiting
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		try := func() (bool, error) {
			*out = browserv1.ElementResponse{}
			w, err := fn(t, out)
			why = w
			return w == "" || err != nil, err
		}
		if done, err := try(); done {
			return nil, err
		}
		return try, nil
	})
	if err != nil && why != "" && ctx.Err() != nil {
		err = fmt.Errorf("browser: %s %s: %w: the element is %s", query, l, err, why)
	}
	return out, err
}

// element answers the child's Element call: Locator method query, by its
// name, of the locator w is.
func (p *Page) element(ctx context.Context, w *browserv1.Target, query, name string) (*browserv1.ElementResponse, error) {
	tg, err := fromWire(p, w)
	if err != nil {
		return nil, err
	}
	l := tg.loc
	if l == nil {
		return nil, fmt.Errorf("browser: %s of a ref", query)
	}
	out := &browserv1.ElementResponse{}
	switch query {
	case "count":
		n, err := l.Count(ctx)
		out.Count = int64(n)
		return out, err
	case "attribute":
		out.Text, out.Ok, err = l.Attribute(ctx, name)
	case "input value":
		out.Text, err = l.InputValue(ctx)
	case "text content":
		out.Text, err = l.TextContent(ctx)
	case "inner html":
		out.Text, err = l.InnerHTML(ctx)
	case "visible":
		out.Ok, err = l.IsVisible(ctx)
	case "enabled":
		out.Ok, err = l.IsEnabled(ctx)
	case "editable":
		out.Ok, err = l.IsEditable(ctx)
	case "checked":
		out.Ok, err = l.IsChecked(ctx)
	case "focus":
		err = l.Focus(ctx)
	case "bounding box":
		var b Box
		if b, out.Ok, err = l.BoundingBox(ctx); out.Ok {
			out.Box = []float64{b.X, b.Y, b.Width, b.Height}
		}
	case "wait for":
		err = l.WaitFor(ctx, ElementState(name))
	default:
		return nil, fmt.Errorf("browser: no element call %s", strconv.Quote(query))
	}
	return out, err
}

func (s *server) Element(ctx context.Context, req *connect.Request[browserv1.ElementRequest]) (*connect.Response[browserv1.ElementResponse], error) {
	var out *browserv1.ElementResponse
	err := s.on(ctx, "Element", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) (err error) {
		out, err = p.element(ctx, req.Msg.Target, req.Msg.Query, req.Msg.Name)
		return err
	})
	if out == nil {
		out = &browserv1.ElementResponse{}
	}
	return reply(s, out, err)
}
