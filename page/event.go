package page

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// Event is a DOM event: what dispatching it tells its listeners, and what
// they tell it back.
type Event struct {
	Type       string
	Bubbles    bool
	Cancelable bool
	// Composed is set for an event a script made to leave shadow trees.
	// One of input to the page, without Data, leaves them by its type.
	Composed bool
	// Trusted is set for an event from input to the page, not made by
	// the page's own code.
	Trusted bool
	// TargetDocument is set for an event fired at the window that gives
	// the document as its target, as load and pageshow do.
	TargetDocument bool

	// Target is the node the event is dispatched to, CurrentTarget the
	// one whose listener is running, in Phase.
	Target, CurrentTarget Node
	Phase                 Phase

	// A mouse event's point in the viewport, in px, its button (0 the
	// main one) and the buttons held, as the DOM numbers them; Detail is
	// a click's count. RelatedTarget is the node a mouse left or entered.
	X, Y          float64
	Button        int
	Buttons       int
	Detail        int
	RelatedTarget Node
	// A key event's key value and physical key code, as the DOM names
	// them, and whether the key repeats.
	Key, Code string
	Repeat    bool
	Mods
	// A transition or animation event's property or animation name, and
	// the seconds it had run.
	Name    string
	Elapsed float64
	// A toggle event's states before and after, "open" or "closed".
	OldState, NewState string
	// An input event's inputType and data, the text it inserts, if any.
	// One with no inputType is a plain Event, of a control the user set
	// as a whole.
	InputType, InputData string
	// A wheel event's deltas, px.
	DeltaX, DeltaY float64

	// Data is what else the event carries: a CustomEvent's detail, or the
	// event object a script made.
	Data any
	// Stamp is a trusted event's timeStamp, ms on the clock of the page's
	// scripts: when the input it is of came, which the events of one
	// input share, or when it was dispatched.
	Stamp float64

	stop, stopNow, canceled, passive bool
	path                             []Node
}

// IsComposed reports whether the event leaves shadow trees: one a
// script made to, or one of input to the page by its type.
func (e *Event) IsComposed() bool { return e.Composed || e.Data == nil && composedEvents[e.Type] }

// Path is the nodes a dispatched event goes through, from its target out
// to the window, as composedPath has them, while it is dispatched.
func (e *Event) Path() []Node { return e.path }

// Mods are the modifier keys held.
type Mods struct{ Alt, Ctrl, Meta, Shift bool }

// Phase is an event's phase, numbered as the DOM's eventPhase.
type Phase int

const (
	PhaseNone Phase = iota
	PhaseCapture
	PhaseTarget
	PhaseBubble
)

// StopPropagation stops the event at the node it is at.
func (e *Event) StopPropagation() { e.stop = true }

// StopImmediatePropagation stops the event before the next listener.
func (e *Event) StopImmediatePropagation() { e.stop, e.stopNow = true, true }

// PreventDefault cancels a cancelable event's default action, unless the
// listener running is passive.
func (e *Event) PreventDefault() {
	if e.Cancelable && !e.passive {
		e.canceled = true
	}
}

func (e *Event) DefaultPrevented() bool { return e.canceled }

// Stopped reports whether propagation was stopped.
func (e *Event) Stopped() bool { return e.stop }

// Listener handles an event.
type Listener func(*Event)

// ListenerOptions are addEventListener's options.
type ListenerOptions struct {
	Capture, Once, Passive bool
}

// ListenerID names a listener added, to remove it by.
type ListenerID uint64

type listener struct {
	id      ListenerID
	typ     string
	fn      Listener
	opt     ListenerOptions
	removed bool
}

// events is a page's listeners and input state, on the Go heap.
type events struct {
	byNode map[dom.Ref][]*listener
	// anim is set once a listener for transition or animation events
	// was added, from when their events are fired.
	anim  bool
	hover Node
	down  Node
	held  int
	// pressed is the node the mouse was last pressed on, where keys
	// scroll from while nothing has focus, and unscrolled the scroll the
	// last key asked for that nothing in the page took.
	pressed    Node
	unscrolled *keyStep
	// pointer is set once the mouse was pressed, until a key is.
	pointer bool
	// selecting is the text field the main button was pressed in, whose
	// selection the mouse drags, sliding the range input whose thumb it
	// drags, and spinning the number input whose spin button it holds,
	// at its down half if spinDown, to step again at spinNext.
	selecting, sliding, spinning Node
	spinDown                     bool
	spinNext                     holdClock
	// part is the range input whose thumb, or file input whose button,
	// the mouse is over, and partHeld the one whose thumb or button, or
	// search field whose cancel button, the main button pressed; clearing
	// is the search field whose cancel button the click being dispatched
	// pressed and released.
	part, partHeld, clearing Node
	// pressing is set while a mouse press moves focus, and pressFocus is
	// the editing host it focused, whose caret goes to its start only
	// once the press placed none in it, as in Chrome.
	pressing   bool
	pressFocus Node
	// over is the element the mouse pointer's events last went to, for
	// its boundary events; capture is the element that has captured it
	// and pending the one to have it before its next event.
	over, capture, pending Node
	// innerOver and innerHover are the elements of the document of an
	// about:blank frame the pointer's and the mouse's events last went
	// to, its own boundary events' as Chrome has them, over and hover
	// then being the frame's.
	innerOver, innerHover Node
	// noMouse is set while the buttons pressed since a canceled
	// pointerdown are held: the mouse events they would fire are not.
	noMouse bool
	// dragFrom is what the main button pressed at dragAt would drag if
	// the mouse moved far enough, with dragData, for the selection, the
	// data it carries, and dragHost the editing host it is in, if it is,
	// and drag the drag in progress. inFieldSel is set while the press
	// in a text field's selection may drag it, which a release with no
	// drag ends with the caret where it is released.
	dragFrom   Node
	dragData   [][2]string
	dragHost   Node
	inFieldSel bool
	dragAt     [2]float64
	drag       *dragging
	// docSelecting is set while the main button pressed outside a text
	// field may select by dragging.
	docSelecting bool
	// inputs is how deep the page is in its input methods, and stamp the
	// time the outermost one's input came, once one of its events took it.
	inputs int
	stamp  float64
	// clock is the clock of the page's scripts, and timed is told of the
	// dispatch of each event whose timing they see. task is told as the
	// task of an input begins and ends.
	clock func() float64
	timed func(e *Event, start float64)
	task  func(begins bool)
	// frame is the live frame the mouse is in, heldFrame the one a held
	// button was pressed in, and keyFrame the one last clicked, which has
	// the keys.
	frame, heldFrame, keyFrame *Page
	// spaceDown is the element the space bar was pressed at, which it
	// clicks as it is released.
	spaceDown Node
	// clicks is how many clicks in a row the last press of a button
	// was, which its release and click carry, until the click.
	clicks int
	// selected is the text field whose selection the mouse made a range,
	// which is told by a select event as the button is released.
	selected Node
	// keys are the keys held, by code or, for a key without one, key
	// value: a key pressed again while held repeats.
	keys map[string]bool
}

// AddEventListener adds fn as a listener for events of type typ at n.
func (n Node) AddEventListener(typ string, fn Listener, opt ListenerOptions) ListenerID {
	if n.p == nil || n.ref() == 0 || fn == nil {
		return 0
	}
	ev := &n.p.events
	if ev.byNode == nil {
		ev.byNode = map[dom.Ref][]*listener{}
	}
	c := n.p.counters()
	c.listener++
	ev.anim = ev.anim || strings.HasPrefix(typ, "transition") || strings.HasPrefix(typ, "animation")
	ev.byNode[n.ref()] = append(ev.byNode[n.ref()], &listener{id: c.listener, typ: typ, fn: fn, opt: opt})
	return c.listener
}

// RemoveEventListener removes the listener id from n.
func (n Node) RemoveEventListener(id ListenerID) {
	if n.p == nil {
		return
	}
	ls := n.p.events.byNode[n.ref()]
	for i, l := range ls {
		if l.id == id {
			l.removed = true
			n.p.events.byNode[n.ref()] = append(ls[:i:i], ls[i+1:]...)
			return
		}
	}
}

// Dispatch dispatches e at n: to the capturing listeners of n's
// ancestors, from the window down, then n's, then, if it bubbles, its
// ancestors' others, back up. It reports whether the event's default
// action was not canceled.
func (n Node) Dispatch(e *Event) bool {
	if n.p == nil || n.ref() == 0 {
		return true
	}
	p := n.p
	base := len(p.paths)
	p.paths = append(p.paths, n)
	defer func() {
		clear(p.paths[base:])
		p.paths = p.paths[:base]
	}()
	shadows := false
	if n.ref() != windowRef {
		p.ungenerate()
		d := p.doc
		shadows = d.Shadows() > 0
		if !shadows {
			for r := d.Parent(n.ref()); r != 0; r = d.Parent(r) {
				p.paths = append(p.paths, p.node(r))
			}
		} else {
			composed := e.IsComposed()
			top := p.top(n.ref())
			for r := n.ref(); ; {
				next := d.Parent(r)
				if s := d.AssignedSlot(r); s != 0 {
					next = s
				} else if next == 0 {
					if next = d.ShadowHost(r); next == 0 || !composed && r == top {
						break
					}
				}
				// The path ends where the related target, retargeted to
				// it, is the node itself (DOM, dispatch).
				if q := p.node(next); !e.RelatedTarget.IsZero() && p.retarget(e.RelatedTarget, q) == q {
					break
				}
				p.paths = append(p.paths, p.node(next))
				r = next
			}
		}
		// A document's parent is its window but for load events (DOM), so
		// that an element's load does not reach the window's listeners.
		if last := p.paths[len(p.paths)-1].ref(); e.Type != "load" {
			if last == p.doc.Root {
				p.paths = append(p.paths, p.Window())
			} else if f, ok := p.frameDocs[last]; ok {
				p.paths = append(p.paths, p.node(f.window))
			}
		}
	}
	path := p.paths[base:]
	if doc, ok := p.closedDocs[path[len(path)-1].ref()]; ok {
		return !doc
	}
	// A mouse press, release or click reaches no disabled form control
	// nor what holds it: Blink's EventPath::AdjustForDisabledFormControl
	// ends the path below the first.
	if e.Trusted && pressEvents[e.Type] {
		for i, q := range path {
			if q.ref() != windowRef && q.Type() == ElementNode && css.Disabled(p.doc, q.ref()) {
				path = path[:i]
				break
			}
		}
		if len(path) == 0 {
			return true
		}
	}
	if e.Trusted && p.events.clock != nil {
		p.stamp(e)
		if p.events.timed != nil && timedEvents[e.Type] {
			defer p.events.timed(e, p.events.clock())
		}
	}
	e.Target, e.stop, e.stopNow, e.canceled, e.path = n, false, false, false, path
	related := e.RelatedTarget
	// at sets the targets e has at path[i], reporting whether the node is
	// one of them, a shadow host its target is retargeted to.
	at := func(i int) bool {
		if !shadows {
			return i == 0
		}
		e.Target = p.retarget(n, path[i])
		if !related.IsZero() {
			e.RelatedTarget = p.retarget(related, path[i])
		}
		return e.Target == path[i]
	}
	for i := len(path) - 1; i > 0 && !e.stop; i-- {
		p.invoke(path[i], e, PhaseCapture, at(i))
	}
	if at(0); !e.stop {
		p.invoke(n, e, PhaseTarget, true)
	}
	// A shadow host the target is retargeted to has its listeners called
	// though the event does not bubble.
	for i := 1; i < len(path) && !e.stop; i++ {
		if host := at(i); e.Bubbles || host {
			p.invoke(path[i], e, PhaseBubble, host)
		}
	}
	e.Phase, e.CurrentTarget, e.path = PhaseNone, Node{}, nil
	if shadows {
		e.Target = p.retarget(n, p.Document())
		if !related.IsZero() {
			e.RelatedTarget = p.retarget(related, p.Document())
		}
	}
	return !e.canceled
}

var pressEvents = map[string]bool{"mousedown": true, "mouseup": true, "click": true, "dblclick": true}

// SetEventTiming gives the page the clock of its scripts, with which it
// stamps the trusted events it dispatches, timed, which it tells of the
// dispatch of each of the types whose timing they see as each ends, with
// the time it started, and task, which it tells as it begins and ends
// handling an input, its task.
func (p *Page) SetEventTiming(clock func() float64, timed func(e *Event, start float64), task func(begins bool)) {
	p.events.clock, p.events.timed, p.events.task = clock, timed, task
}

// inputBegins and inputEnds bracket an input method, the task of an
// input, whose events share its stamp.
func (p *Page) inputBegins() {
	if p.events.inputs == 0 {
		p.events.stamp = 0
		if p.events.task != nil {
			p.events.task(true)
		}
	}
	p.events.inputs++
}

func (p *Page) inputEnds() {
	if p.events.inputs--; p.events.inputs == 0 && p.events.task != nil {
		p.events.task(false)
	}
}

// InputEvent reports whether events of type typ are those of an input,
// of the pointer, the mouse, the keyboard, the wheel or dragging.
func InputEvent(typ string) bool { return inputEvents[typ] }

// stamp gives trusted event e its timeStamp: its input's, for an event of
// the input itself, as Chrome stamps those of one input alike, else now.
func (p *Page) stamp(e *Event) {
	if e.Stamp != 0 {
		return
	}
	ev := &p.events
	if ev.inputs > 0 && inputEvents[e.Type] {
		if ev.stamp == 0 {
			ev.stamp = ev.clock()
		}
		e.Stamp = ev.stamp
		return
	}
	e.Stamp = ev.clock()
}

// inputEvents are the types of the events of an input itself, which take
// its stamp, unlike those its default actions fire.
var inputEvents = map[string]bool{
	"pointerover": true, "pointerenter": true, "pointerout": true, "pointerleave": true, "pointermove": true, "pointerdown": true,
	"pointerup": true, "pointercancel": true, "gotpointercapture": true, "lostpointercapture": true, "mouseover": true,
	"mouseenter": true, "mouseout": true, "mouseleave": true, "mousemove": true, "mousedown": true, "mouseup": true,
	"click": true, "auxclick": true, "dblclick": true, "contextmenu": true, "keydown": true, "keypress": true, "keyup": true,
	"wheel": true, "dragstart": true, "drag": true, "dragenter": true, "dragleave": true, "dragover": true, "drop": true,
	"dragend": true,
}

// timedEvents are the types of the events whose timing scripts see, as
// Chrome times them: of the spec's, all but mouseenter and mouseleave.
var timedEvents = map[string]bool{
	"auxclick": true, "click": true, "contextmenu": true, "dblclick": true, "mousedown": true, "mouseout": true,
	"mouseover": true, "mouseup": true, "pointerover": true, "pointerenter": true, "pointerdown": true, "pointerup": true,
	"pointercancel": true, "pointerout": true, "pointerleave": true, "gotpointercapture": true, "lostpointercapture": true,
	"touchstart": true, "touchend": true, "touchcancel": true, "keydown": true, "keypress": true, "keyup": true,
	"beforeinput": true, "input": true, "compositionstart": true, "compositionupdate": true, "compositionend": true,
	"dragstart": true, "dragend": true, "dragenter": true, "dragleave": true, "dragover": true, "drop": true,
}

// composedEvents are the types of the events of input to the page that
// leave shadow trees, for their listeners outside.
var composedEvents = map[string]bool{
	"click": true, "dblclick": true, "auxclick": true, "contextmenu": true, "mousedown": true,
	"mouseup": true, "mousemove": true, "mouseover": true, "mouseout": true, "mouseenter": true,
	"mouseleave": true, "pointerdown": true, "pointerup": true, "pointermove": true,
	"pointerover": true, "pointerout": true, "pointerenter": true, "pointerleave": true,
	"pointercancel": true, "gotpointercapture": true, "lostpointercapture": true, "wheel": true, "keydown": true, "keyup": true, "keypress": true,
	"focus": true, "blur": true, "focusin": true, "focusout": true, "input": true,
	"beforeinput": true, "touchstart": true, "touchend": true, "touchmove": true,
	"touchcancel": true, "compositionstart": true, "compositionupdate": true, "compositionend": true,
	"drag": true, "dragstart": true, "dragend": true, "dragenter": true, "dragleave": true,
	"dragover": true, "drop": true,
}

// top is the root of the tree node r is in: the document, a shadow root,
// or the top of a tree out of the document.
func (p *Page) top(r dom.Ref) dom.Ref {
	for d := p.doc; d.Parent(r) != 0; {
		r = d.Parent(r)
	}
	return r
}

// retarget is node t as the listeners of node at see it: the host of the
// shadow tree it is in, outward, until one whose tree at is in, or under.
func (p *Page) retarget(t, at Node) Node {
	d := p.doc
	for {
		root := p.top(t.ref())
		host := d.ShadowHost(root)
		if host == 0 || at.ref() == windowRef {
			if host == 0 {
				return t
			}
			t = p.node(host)
			continue
		}
		for r := at.ref(); r != 0; {
			if r == root {
				return t
			}
			if pr := d.Parent(r); pr != 0 {
				r = pr
			} else {
				r = d.ShadowHost(r)
			}
		}
		t = p.node(host)
	}
}

// blocking reports whether a listener for events of type typ that is not
// passive is at n, or at a node an event composed from n goes through.
func (p *Page) blocking(n Node, typ string) bool { return p.listened(n, typ, false) }

// listened reports whether a listener for events of type typ, passive
// ones too if passive, is at n, or at a node an event composed from n
// goes through.
func (p *Page) listened(n Node, typ string, passive bool) bool {
	d := p.doc
	at := func(r dom.Ref) bool {
		for _, l := range p.events.byNode[r] {
			if l.typ == typ && !l.removed && (passive || !l.opt.Passive) {
				return true
			}
		}
		return false
	}
	for r := n.ref(); r != 0; {
		if at(r) {
			return true
		}
		next := d.Parent(r)
		if s := d.AssignedSlot(r); s != 0 {
			next = s
		} else if next == 0 {
			next = d.ShadowHost(r)
		}
		r = next
	}
	return at(windowRef)
}

func (p *Page) invoke(n Node, e *Event, phase Phase, at bool) {
	ls := p.events.byNode[n.ref()]
	if len(ls) == 0 {
		return
	}
	// The listeners as they were, while those that run add and remove
	// others.
	from := len(p.listening)
	p.listening = append(p.listening, ls...)
	ls = p.listening[from:]
	defer func() {
		clear(p.listening[from:])
		p.listening = p.listening[:from]
	}()
	e.CurrentTarget, e.Phase = n, phase
	if at {
		e.Phase = PhaseTarget
	}
	for _, l := range ls {
		if l.removed || l.typ != e.Type ||
			phase == PhaseCapture && !l.opt.Capture || phase == PhaseBubble && l.opt.Capture {
			continue
		}
		if l.opt.Once {
			n.RemoveEventListener(l.id)
		}
		e.passive = l.opt.Passive
		p.listen(l.fn, e)
		e.passive = false
		if e.stopNow {
			return
		}
	}
}

func (p *Page) listen(fn Listener, e *Event) {
	p.busy++
	defer func() { p.busy-- }()
	fn(e)
}

// Focused is the focused element, or the zero Node.
func (p *Page) Focused() Node {
	p.ungenerate()
	return p.node(p.focus.Autofocus(p.doc)).orZero()
}

func (n Node) orZero() Node {
	if n.ref() == 0 {
		return Node{}
	}
	return n
}

// ActiveElement is the DOM's activeElement: the focused element, the
// iframe whose document has focus, or the body.
func (p *Page) ActiveElement() Node { return p.ActiveIn(p.node(p.doc.Root)) }

// Focus focuses element n if it can take focus, firing blur and focusout
// at the element focused before, then focus and focusin at n, and
// scrolls it into view, centered where it is not wholly in view, as
// Chrome does.
func (n Node) Focus() {
	if n.FocusInPlace() {
		n.reveal()
	}
}

// FocusInPlace is Focus without the scrolling, as focus({preventScroll:
// true}) focuses n. It reports whether n has focus.
func (n Node) FocusInPlace() bool {
	if n.Type() != ElementNode {
		return false
	}
	if n.p.doc.ShadowInitOf(n.ref())&dom.ShadowDelegatesFocus != 0 {
		// HTML's focusing steps: a host that delegates focus keeps it
		// where it is in its shadow tree, or gives it to its delegate.
		if f := n.p.Focused(); !f.IsZero() && n.p.shadowIncludes(n.ref(), f.ref()) {
			return true
		}
		if n = n.focusDelegate(); n.IsZero() {
			return false
		}
	}
	if !n.canFocus() {
		return false
	}
	n.p.setFocus(n, !n.p.events.pointer)
	return n.p.doc.Focus == n.ref()
}

// shadowIncludes is whether n is a shadow-including inclusive descendant
// of a.
func (p *Page) shadowIncludes(a, n dom.Ref) bool {
	d := p.doc
	for n != 0 {
		if n == a {
			return true
		}
		if h := d.ShadowHost(n); h != 0 {
			n = h
		} else {
			n = d.Parent(n)
		}
	}
	return false
}

// focusDelegate is what focusing shadow host n focuses (HTML's focus
// delegate): the first element of its shadow tree with autofocus that can
// take focus, else the first that can, or the delegate of a host in it
// that delegates focus too; the zero Node for none.
func (n Node) focusDelegate() Node {
	d := n.p.doc
	root, _ := d.ShadowRoot(n.ref())
	if root == 0 {
		return Node{}
	}
	find := func(ok func(Node) Node) Node {
		for r := d.FirstChild(root); r != 0; {
			if d.Kind(r) == dom.KindElement {
				if f := ok(n.p.node(r)); !f.IsZero() {
					return f
				}
			}
			if c := d.FirstChild(r); c != 0 {
				r = c
				continue
			}
			for r != root && d.Next(r) == 0 {
				r = d.Parent(r)
			}
			if r == root {
				break
			}
			r = d.Next(r)
		}
		return Node{}
	}
	area := func(e Node) Node {
		if e.canFocus() {
			return e
		}
		if d.ShadowInitOf(e.ref())&dom.ShadowDelegatesFocus != 0 {
			return e.focusDelegate()
		}
		return Node{}
	}
	if f := find(func(e Node) Node {
		if !e.HasAttr("autofocus") {
			return Node{}
		}
		return area(e)
	}); !f.IsZero() {
		return f
	}
	return find(area)
}

// Focusable reports whether element n can take focus.
func (n Node) Focusable() bool { return n.Type() == ElementNode && css.Focusable(n.p.doc, n.ref()) }

// Blur unfocuses n if it is focused.
func (n Node) Blur() {
	if !n.IsZero() && n.p.Focused() == n {
		n.p.setFocus(Node{}, false)
	}
}

// setFocus focuses n, which shows it if visible or if n is a text field,
// as Chrome shows focus that the keyboard moved, or that moved to where
// the keyboard is used next.
func (p *Page) setFocus(n Node, visible bool) {
	if !n.IsZero() {
		p.events.keyFrame = nil
	}
	old := p.Focused()
	if !n.IsZero() {
		if p.focusFrame = p.shadowTop(n.ref()); !p.inFrame(p.focusFrame) {
			p.focusFrame = 0
		}
	}
	visible = visible || !n.IsZero() && (p.doc.IsHTML(n.ref(), dom.TagTextarea) ||
		p.doc.IsHTML(n.ref(), dom.TagInput) && textField(n) || n.HasAttr("contenteditable"))
	if old == n && (p.doc.FocusVisible == visible || n.IsZero()) {
		return
	}
	p.doc.Focus, p.doc.Focused, p.doc.FocusVisible = n.ref(), true, visible
	if old != n {
		p.closeTyping()
		if b := p.lists[old.ref()]; b != nil {
			// Blink's DispatchBlurEvent ends the type-ahead session and
			// ListBoxSelectType::DidBlur drops the selection saved.
			b.last, b.typed, b.typedAt = nil, b.typed[:0], 0
		}
	}
	p.changed()
	switch {
	case old == n || p.onEdit == nil || n.IsZero():
	case n.EditingHost() == n && p.events.pressing:
		p.events.pressFocus = n
	case n.EditingHost() == n:
		defer p.onEdit(n, "focus", "")
	case n.IsTextField():
		defer p.onEdit(n, "fieldSelected", "")
	}
	if old == n || p.doc.Blurred {
		return
	}
	if !old.IsZero() {
		p.commitEdit(old)
		if p.doc.IsHTML(old.ref(), dom.TagInput) || p.doc.IsHTML(old.ref(), dom.TagTextarea) {
			p.userBlurred(old)
		}
		old.Dispatch(&Event{Type: "blur", Trusted: true, RelatedTarget: n})
		old.Dispatch(&Event{Type: "focusout", Trusted: true, Bubbles: true, RelatedTarget: n})
	}
	if !n.IsZero() {
		n.Dispatch(&Event{Type: "focus", Trusted: true, RelatedTarget: old})
		n.Dispatch(&Event{Type: "focusin", Trusted: true, Bubbles: true, RelatedTarget: old})
	}
}

// SetWindowFocus tells the page whether its window has the keyboard. Out
// of it, as in Chrome, :focus matches nothing and focus moves without
// events; leaving it fires blur and focusout at the focused element, then
// blur at the window, and coming back focus at the window, then focus and
// focusin at the element.
func (p *Page) SetWindowFocus(focused bool) {
	if p.doc.Blurred != focused {
		return
	}
	f := p.Focused()
	p.doc.Blurred = !focused
	p.changed()
	if !focused && !f.IsZero() {
		f.Dispatch(&Event{Type: "blur", Trusted: true})
		f.Dispatch(&Event{Type: "focusout", Trusted: true, Bubbles: true})
	}
	if focused {
		p.Window().Dispatch(&Event{Type: "focus", Trusted: true})
	} else {
		p.Window().Dispatch(&Event{Type: "blur", Trusted: true})
	}
	if focused && !f.IsZero() {
		f.Dispatch(&Event{Type: "focus", Trusted: true})
		f.Dispatch(&Event{Type: "focusin", Trusted: true, Bubbles: true})
	}
}

// HideCaret draws the caret of a focused text field or editable content
// transparent, as Playwright hides it for a screenshot, or as it is if
// hide is not set.
func (p *Page) HideCaret(hide bool) {
	if p.doc.HideCaret == hide {
		return
	}
	p.doc.HideCaret = hide
	if p.doc.Focus != 0 && !p.doc.Blurred {
		p.changed()
	}
}

// HasFocus is the DOM's document.hasFocus(): whether the page's window
// has the keyboard.
func (p *Page) HasFocus() bool { return !p.doc.Blurred }

// SetTarget makes element n the one the fragment of the document's URL
// indicates, which :target matches; the zero Node for none.
func (p *Page) SetTarget(n Node) { p.setState(&p.doc.Target, n) }

// setState sets the hovered, active or target element, *at, to n.
func (p *Page) setState(at *dom.Ref, n Node) {
	r := n.orZero().ref()
	if *at == r {
		return
	}
	was := *at
	*at = r
	if at == &p.doc.Target || !p.restyleState(was, r) {
		p.changed()
	}
}

// restyleState marks for the next render the elements whose style the
// hovered or active element going from was to now may change, and none
// if no selector reads the states changed, as Blink restyles only the
// elements it marked affected by hover or active while matching
// (Element::SetHovered, SetActive). It reports whether it could: not
// where the change may also change how a form control or a frame's
// document is drawn, or where the matches kept do not say.
func (p *Page) restyleState(was, now dom.Ref) bool {
	d := p.doc
	if !p.retainStyles() || !p.rendered || p.failed != nil || p.list == nil || p.opt.frame != nil ||
		!inMainTree(d, was) || !inMainTree(d, now) || controlBetween(d, was, now) {
		return false
	}
	return p.matches.StateReaders(d, p.styleChanged)
}

// inMainTree reports whether n is 0 or in the tree of the document's
// root, its shadow trees included, not in a frame's document.
func inMainTree(d *dom.Document, n dom.Ref) bool {
	if n == 0 {
		return true
	}
	for {
		next := d.Parent(n)
		if h := d.ShadowHost(n); h != 0 {
			next = h
		}
		if next == 0 {
			return n == d.Root
		}
		n = next
	}
}

// controlBetween reports whether an element above was but not now, or
// above now but not was, in the flat tree layout climbs, is a form
// control, which layout draws hovered or pressed as Chrome's theme does.
func controlBetween(d *dom.Document, was, now dom.Ref) bool {
	var wb, nb [32]dom.Ref
	a, b := flatPath(d, was, wb[:0]), flatPath(d, now, nb[:0])
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	for _, path := range [][]dom.Ref{a, b} {
		for _, e := range path {
			if d.Kind(e) == dom.KindElement && d.NS(e) == dom.NSHTML {
				switch d.Tag(e) {
				case dom.TagInput, dom.TagButton, dom.TagSelect, dom.TagTextarea, dom.TagMeter, dom.TagProgress:
					return true
				}
			}
		}
	}
	return false
}

// flatPath appends n and its ancestors in the flat tree, flattened or
// not, to path.
func flatPath(d *dom.Document, n dom.Ref, path []dom.Ref) []dom.Ref {
	for n != 0 {
		path = append(path, n)
		if s := d.AssignedSlot(n); s != 0 {
			n = s
		} else if n = d.Parent(n); n != 0 && d.ShadowHost(n) != 0 {
			n = d.ShadowHost(n)
		}
	}
	return path
}

// dropFocus unfocuses the focused element if it is in subtree c, which
// leaves the tree, and moves the hovered and active ones out of it, to its
// parent.
func (p *Page) dropFocus(c dom.Ref) {
	d := p.doc
	for _, at := range []*dom.Ref{&d.Hover, &d.Active} {
		if p.within(*at, c) {
			*at = d.Parent(c)
		}
	}
	if p.within(d.Target, c) {
		d.Target = 0
	}
	if !d.Focused && css.Autofocus(d) == 0 {
		return
	}
	if p.within(css.Autofocus(d), c) {
		if d.Focused {
			p.setFocus(Node{}, false)
		} else {
			d.Focus, d.Focused = 0, true
		}
	}
}

// FixFocus blurs the focused element if it can no longer take focus, not
// rendered or hidden, as HTML's focus fixup does when the page renders.
// In the document of a frame's window, which is not laid out, it is only
// whether it is focusable.
func (p *Page) FixFocus() {
	if !p.doc.Focused || p.doc.Focus == 0 {
		return
	}
	f := p.node(p.doc.Focus)
	if p.doc.IsHTML(f.ref(), dom.TagArea) {
		return
	}
	if p.inFrame(p.shadowTop(f.ref())) {
		if !f.canFocus() {
			p.setFocus(Node{}, false)
		}
		return
	}
	if _, _, _, _, ok := f.Bounds(); ok && f.canFocus() && f.ComputedStyle("visibility") == "visible" {
		return
	}
	p.setFocus(Node{}, false)
}

// canFocus reports whether element n can take focus: if it is focusable,
// or is a dialog shown, and not inert.
func (n Node) canFocus() bool {
	if !css.Focusable(n.p.doc, n.ref()) && !(n.p.doc.IsHTML(n.ref(), dom.TagDialog) && (n.HasAttr("open") || n.p.popoverShowing(n.ref()))) {
		return false
	}
	return !n.inert()
}

// inert reports whether element n takes no input, as its style has it:
// with the inert attribute, styled interactivity: inert, inside such an
// element, or outside the modal dialog open.
func (n Node) inert() bool {
	p := n.p
	if !p.styledFor(n.ref()) && !p.styleNow() {
		return false
	}
	p.ungenerate()
	r := p.styleOf(n.ref())
	if r == 0 {
		return false
	}
	s := style.Get(p.mem, r)
	return s.Ext != 0 && s.X(p.mem).Paint.Flags&style.Inert != 0
}

// within reports whether node r is c or inside it.
func (p *Page) within(r, c dom.Ref) bool {
	for ; r != 0 && r != windowRef; r = p.doc.Parent(r) {
		if r == c {
			return true
		}
	}
	return false
}

// ElementAt is the element at point (x, y) of the page's canvas, in px:
// the topmost one painted there, or the root element where none is, or
// the zero Node outside both the canvas and the first screen. A changed
// document is rendered first.
func (p *Page) ElementAt(x, y float64) Node {
	n, _ := p.at(x, y)
	return n
}

// at is ElementAt(x, y), and whether a text box is there.
func (p *Page) at(x, y float64) (Node, bool) {
	if x < 0 || y < 0 || !p.layoutNow() || x >= float64(max(p.canvasWidth(), p.opt.Width)) || y >= float64(max(p.canvasHeight(), p.opt.Height)) {
		return Node{}, false
	}
	p.ungenerate()
	hit := p.hitAt(float32(x), float32(y))
	d := p.doc
	text := hit != 0 && d.Kind(hit) == dom.KindText
	for hit != 0 && !d.IsElement(hit) {
		hit = d.Parent(hit)
	}
	if hit == 0 {
		return p.DocumentElement(), false
	}
	if h := p.useHost(hit); h != hit {
		hit, text = h, false
	}
	return p.node(hit), text
}

// CursorAt is the mouse cursor a browser shows at point (x, y): the
// cursor keyword of the element there, auto taken as text over text and
// default elsewhere, or "" outside the viewport.
func (p *Page) CursorAt(x, y float64) string {
	if part, _, _ := p.barAt(x, y); p.vbar.press != 0 || part != 0 {
		return "default"
	}
	if c, _, fx, fy := p.frameAt(x, y); c != nil {
		return c.CursorAt(fx, fy)
	}
	n, text := p.at(x, y)
	if n.IsZero() {
		return ""
	}
	c := n.ComputedStyle("cursor")
	if c == "auto" {
		c = "default"
		if text || inTextField(n) {
			c = "text"
		}
	}
	return c
}

// inTextField reports whether n is a text field or in one's box, which
// Chrome shows the text cursor over all of.
func inTextField(n Node) bool {
	for ; !n.IsZero() && n.Type() == ElementNode; n = n.Parent() {
		if n.IsTextField() {
			return true
		}
	}
	return false
}

// hitter finds the box at a point of the canvas, in the spaces of the
// transformed boxes it may be in. As Chrome's, the point hits a box if the
// pixel square at it overlaps the box.
type hitter struct {
	p      *Page
	l      *layout.List
	cmds   []layout.Cmd
	spaces []hitSpace
	at     quad
	// byLo are the indices of spaces by where they start, the outer of
	// two starting together first, and encl that of the innermost space
	// each is in, or -1.
	byLo, encl []int32
	// local is the point hit in the space of the box hit, from its
	// corner.
	local [2]float64
}

// quad is a convex quadrilateral, its corners in order.
type quad [4][2]float64

// hitSpace is a transformed box's layout space, or that of a box fixed or
// sticky in the viewport that the list draws apart, shift short of where
// it is on the canvas: the
// stream records from lo to end are in it, the transformed box's own
// record rec before them, inv maps the space out (an index in spaces, or
// -1 for the canvas) to it, and at is the pixel square there once done.
type hitSpace struct {
	rec, lo, end uint32
	inv          [9]float64
	invertible   bool
	parent       int
	out          int
	at           quad
	ok, done     bool
	fixed        bool
	shift        [2]float64
}

func (p *Page) hitAt(x, y float32) dom.Ref {
	h := p.hitter(x, y)
	hit := h.runs(p.list.Order.Slice())
	p.hitSpaces = h.spaces
	if hit != 0 && p.doc.NS(hit) == dom.NSSVG && string(p.doc.Name(hit)) == "svg" && p.doc.NS(p.doc.Parent(hit)) != dom.NSSVG {
		if k := p.hitSVG(hit, h.local); k != 0 {
			hit = k
		}
	}
	return hit
}

// hitSVG is the element of the content of outer <svg> root at point at
// of its border box, 0 for none. An element of the copy a <use> element
// shows is that element.
func (p *Page) hitSVG(root dom.Ref, at [2]float64) dom.Ref {
	s := p.offsetStyle(root)
	_, _, w, h, ok := p.node(root).LayoutBounds()
	if s == nil || !ok {
		return 0
	}
	bw, _ := p.borders(root, s)
	l, t := float64(bw[3]+s.Pad[3]), float64(bw[0]+s.Pad[0])
	w -= l + float64(bw[1]+s.Pad[1])
	h -= t + float64(bw[2]+s.Pad[2])
	p.ungenerate()
	mark := p.scratch.Mark()
	defer p.scratch.Release(mark)
	p.attachUses(false)
	k := layout.NewSVGMeasure(p.doc, p.fc, &p.shaping.res, &p.scratch).HitSVG(root, float32(w), float32(h), float32(at[0]-l), float32(at[1]-t))
	p.detachUses()
	if k == 0 {
		return 0
	}
	return p.useHost(k)
}

// hitter is a hit test of the pixel square at (x, y).
func (p *Page) hitter(x, y float32) *hitter {
	l := p.list
	fx, fy := float64(x), float64(y)
	h := hitter{p: p, l: l, cmds: l.Cmds.Slice(), spaces: p.hitSpaces[:0], at: quad{{fx, fy}, {fx + 1, fy}, {fx + 1, fy + 1}, {fx, fy + 1}},
		byLo: p.hitOrder[0][:0], encl: p.hitOrder[1][:0]}
	for _, ref := range l.Spaces.Slice() {
		xf := (*layout.Xform)(p.mem.Ptr(ref))
		inv, ok := xf.HitInv()
		h.spaces = append(h.spaces, hitSpace{rec: xf.Rec, lo: xf.Rec + 1, end: xf.End, inv: inv, invertible: ok, out: -1})
	}
	nx := len(h.spaces)
	apart := func(lo, end uint32) {
		dx, dy := l.Shift(lo, p.scrollX, p.scroll)
		sx, sy := float64(dx), float64(dy)
		h.spaces = append(h.spaces, hitSpace{lo: lo, end: end, inv: [9]float64{1, 0, -sx, 0, 1, -sy, 0, 0, 1}, invertible: true, parent: -1, out: -1, fixed: true, shift: [2]float64{sx, sy}})
	}
	for _, r := range l.Fixed.Slice() {
		apart(r[0], r[1])
	}
	for _, k := range l.Stickies.Slice() {
		apart(k.Lo, k.Hi)
	}
	h.index()
	for i := range h.spaces[:nx] {
		h.spaces[i].parent = h.in(h.spaces[i].rec)
	}
	for i, ref := range l.Spaces.Slice() {
		out := h.spaces[i].parent
		// A box lifted into its parent's 3D space is drawn where the
		// parent is.
		for k := ref; out >= 0 && out < nx && (*layout.Xform)(p.mem.Ptr(k)).Lift != 0; {
			k = l.Spaces.Slice()[out]
			out = h.spaces[out].parent
		}
		h.spaces[i].out = out
	}
	return &h
}

// index sorts the spaces into byLo and finds the space each is in, the
// spaces nesting as the boxes they are of do.
func (h *hitter) index() {
	n := len(h.spaces)
	for i := range n {
		h.byLo = append(h.byLo, int32(i))
		h.encl = append(h.encl, -1)
	}
	sp := h.spaces
	slices.SortFunc(h.byLo, func(a, b int32) int {
		if c := cmp.Compare(sp[a].lo, sp[b].lo); c != 0 {
			return c
		}
		return cmp.Compare(sp[b].end, sp[a].end)
	})
	// The spaces open around the one at hand, innermost last.
	var open []int32
	for _, j := range h.byLo {
		for len(open) > 0 && sp[open[len(open)-1]].end <= sp[j].lo {
			open = open[:len(open)-1]
		}
		if len(open) > 0 {
			h.encl[j] = open[len(open)-1]
		}
		open = append(open, j)
	}
	h.p.hitOrder = [2][]int32{h.byLo, h.encl}
}

// in is the innermost space stream record i is in, or -1: of the last to
// start at or before i and the spaces it is in, the first to hold it.
func (h *hitter) in(i uint32) int {
	k, _ := slices.BinarySearchFunc(h.byLo, i+1, func(j int32, v uint32) int { return cmp.Compare(h.spaces[j].lo, v) })
	if k == 0 {
		return -1
	}
	j := h.byLo[k-1]
	for j >= 0 && i >= h.spaces[j].end {
		j = h.encl[j]
	}
	return int(j)
}

// square is the pixel square in space k, and whether all of it is in
// front of the viewer there.
func (h *hitter) square(k int) (*quad, bool) {
	if k < 0 {
		return &h.at, true
	}
	s := &h.spaces[k]
	if !s.done {
		s.done = true
		q, ok := h.square(s.out)
		if ok && s.invertible {
			m := &s.inv
			s.ok = true
			for i, c := range q {
				w := float64(m[6]*c[0]) + float64(m[7]*c[1]) + m[8]
				if !(w > 0) {
					s.ok = false
					break
				}
				s.at[i] = [2]float64{(float64(m[0]*c[0]) + float64(m[1]*c[1]) + m[2]) / w, (float64(m[3]*c[0]) + float64(m[4]*c[1]) + m[5]) / w}
			}
		}
	}
	return &s.at, s.ok
}

// overlaps reports whether the pixel square, in the space stream record
// i is in, overlaps rectangle x0, y0, x1, y1.
func (h *hitter) overlaps(i uint32, x0, y0, x1, y1 float64) bool {
	q, ok := h.square(h.in(i))
	return ok && q.overlaps(x0, y0, x1, y1)
}

// overlaps reports whether q and rectangle x0, y0, x1, y1 share some
// area, more than the error q's corners were mapped with.
func (q *quad) overlaps(x0, y0, x1, y1 float64) bool {
	const eps = 1.0 / 1024
	bx0, by0, bx1, by1 := q[0][0], q[0][1], q[0][0], q[0][1]
	straight := true
	for i, c := range q {
		bx0, by0, bx1, by1 = min(bx0, c[0]), min(by0, c[1]), max(bx1, c[0]), max(by1, c[1])
		n := q[(i+1)%4]
		straight = straight && (c[0] == n[0] || c[1] == n[1])
	}
	if !(x0 < bx1-eps && bx0 < x1-eps && y0 < by1-eps && by0 < y1-eps) {
		return false
	}
	if straight || x0 <= bx0 && y0 <= by0 && bx1 <= x1 && by1 <= y1 {
		return true
	}
	// No edge of q may have all of the rectangle outside it.
	area := 0.0
	for i, c := range q {
		n := q[(i+1)%4]
		area += float64(c[0]*n[1]) - float64(n[0]*c[1])
	}
	for i, c := range q {
		n := q[(i+1)%4]
		ex, ey := n[0]-c[0], n[1]-c[1]
		inside := false
		tol := eps * math.Hypot(ex, ey) * math.Abs(area)
		for _, r := range [4][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
			if side := float64(ex*(r[1]-c[1])) - float64(ey*(r[0]-c[0])); side*area > tol {
				inside = true
				break
			}
		}
		if !inside {
			return false
		}
	}
	return true
}

// runs is the node of the last CmdBox of runs the pixel square overlaps
// inside its clips, or 0.
func (h *hitter) runs(runs []layout.Run) dom.Ref {
	var hit dom.Ref
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			c := &h.cmds[i]
			switch c.Kind {
			case layout.CmdBox:
				if c.Color&layout.BoxNoHit != 0 || c.W <= 0 || c.H <= 0 {
					continue
				}
				g := h.l.Box(c)
				x0, y0 := float64(g[0]), float64(g[1])
				if h.overlaps(i, x0, y0, x0+float64(g[2]), y0+float64(g[3])) && h.clipped(c.Clip) {
					hit = c.Mask
					if q, ok := h.square(h.in(i)); ok {
						h.local = [2]float64{q[0][0] - x0, q[0][1] - y0}
					}
				}
			case layout.CmdXform:
				xf := (*layout.Xform)(h.p.mem.Ptr(c.Mask))
				if c.W <= 0 || c.H <= 0 || xf.MaskKind != 0 || xf.Pattern != 0 {
					continue
				}
				if k := h.runs(h.l.Sub.Slice()[xf.Lo:xf.Hi]); k != 0 {
					hit = k
				}
			}
		}
	}
	return hit
}

// clipped reports whether the pixel square overlaps the overflow clips of
// a CmdBox, clip the stream index + 1 of the innermost, each in the space
// it is in.
func (h *hitter) clipped(clip uint32) bool {
	for clip != 0 && int(clip) <= len(h.cmds) {
		c := &h.cmds[clip-1]
		if !h.overlaps(clip-1, float64(c.X), float64(c.Y), float64(c.X+c.W), float64(c.Y+c.H)) {
			return false
		}
		clip = c.Color
	}
	return true
}

// Bounds is the border box of n's box, or for an element with boxes only
// on lines, the box around what is in it there, in px of the page, as
// transforms place it: the smallest rectangle around it, as
// getBoundingClientRect gives; ok is false if n has none. A changed
// document is rendered first.
func (n Node) Bounds() (x, y, w, h float64, ok bool) {
	if m, in := n.viewed(); in {
		m.p.in(func() { x, y, w, h, ok = m.bounds(true) })
		return
	}
	return n.bounds(true)
}

// LayoutBounds is Bounds as layout places n's box, before transforms
// move it, as offsetWidth and offsetLeft see it.
func (n Node) LayoutBounds() (x, y, w, h float64, ok bool) {
	if m, in := n.viewed(); in {
		m.p.in(func() { x, y, w, h, ok = m.bounds(false) })
		return
	}
	return n.bounds(false)
}

func (n Node) bounds(placed bool) (x, y, w, h float64, ok bool) {
	var b [4]float64
	add := func(_ int, r [4]float64) {
		if !ok {
			b, ok = r, true
			return
		}
		b = [4]float64{min(b[0], r[0]), min(b[1], r[1]), max(b[2], r[2]), max(b[3], r[3])}
	}
	if !placed || !n.node() || n.p.doc.Kind(n.ref()) != dom.KindElement || n.eachBox(true, true, add) {
		if !ok {
			n.eachBox(placed, false, add)
		}
		return b[0], b[1], b[2] - b[0], b[3] - b[1], ok
	}
	if r := n.p.styleOf(n.ref()); r != 0 && style.Get(n.p.mem, r).Display == style.DisplayContents {
		return 0, 0, 0, 0, false
	}
	// An element with no box of its own is around its client rects, as
	// getBoundingClientRect is: its text's as wide as Blink sizes a text
	// fragment, and only those with an area unless none has.
	rs := n.rects()
	for _, r := range rs {
		if r[2] != 0 || r[3] != 0 {
			add(0, [4]float64{r[0], r[1], r[0] + r[2], r[1] + r[3]})
		}
	}
	if !ok && len(rs) > 0 {
		r := rs[0]
		b, ok = [4]float64{r[0], r[1], r[0] + r[2], r[1] + r[3]}, true
	}
	return b[0], b[1], b[2] - b[0], b[3] - b[1], ok
}

// Rects is the border box of each of n's boxes, as getClientRects gives
// them, in px of the page as transforms place them: one for an element's
// box, one for each line an inline box is on, and for a text node one for
// each line, around its characters' content area, the font's ascent above
// the baseline to its descent below. An element with no box of its own on
// a line has one around what is in it. A changed document is rendered
// first.
func (n Node) Rects() [][4]float64 {
	if m, ok := n.viewed(); ok {
		var out [][4]float64
		m.p.in(func() { out = m.Rects() })
		return out
	}
	if !n.node() || !n.p.layoutNow() {
		return nil
	}
	if r := n.p.styleOf(n.ref()); r != 0 && n.p.doc.Kind(n.ref()) == dom.KindElement && style.Get(n.p.mem, r).Display == style.DisplayContents {
		return nil
	}
	if out := n.rects(); out != nil {
		return out
	}
	if x, y, w, h, ok := n.bounds(true); ok {
		return [][4]float64{{x, y, w, h}}
	}
	return nil
}

// flatChildren are the children of element n in the flat tree: those of
// its shadow root if it hosts one, the nodes assigned to it if it is a slot
// with some, else its own.
func (n Node) flatChildren() []Node {
	d := n.p.doc
	var out []Node
	add := func(first dom.Ref, ok func(dom.Ref) bool) {
		for c := first; c != 0; c = d.Next(c) {
			if ok == nil || ok(c) {
				out = append(out, n.p.node(c))
			}
		}
	}
	if d.Shadows() > 0 {
		if root, _ := d.ShadowRoot(n.ref()); root != 0 {
			add(d.FirstChild(root), nil)
			return out
		}
		if d.IsHTML(n.ref(), dom.TagSlot) {
			for t := d.Parent(n.ref()); t != 0; t = d.Parent(t) {
				if host := d.ShadowHost(t); host != 0 {
					add(d.FirstChild(host), func(c dom.Ref) bool { return d.AssignedSlot(c) == n.ref() })
					break
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	add(d.FirstChild(n.ref()), nil)
	return out
}

// rects is Rects but for an element with no box of its own, an inline box
// Chrome culls as it has nothing to paint, the rects of what is in it.
func (n Node) rects() [][4]float64 {
	var out [][4]float64
	var lines []uint32
	own := n.eachBox(true, true, func(i int, r [4]float64) {
		out = append(out, r)
		lines = append(lines, n.p.list.Words.At(int(n.p.list.Cmds.At(i).Color>>2)).Line)
	})
	if !own {
		if n.p.doc.Kind(n.ref()) != dom.KindElement {
			return nil
		}
		for _, c := range n.flatChildren() {
			out = append(out, c.rects()...)
		}
		return out
	}
	// A text node's words and spaces on a line make one box, as long as
	// they are in 64ths of a pixel rounded up, as Blink sizes a text
	// fragment, and the boxes come in the order of their lines.
	text := n.p.doc.Kind(n.ref()) == dom.KindText
	var tall []bool
	if text && len(out) > 1 {
		type lineRect struct {
			line uint32
			r    [4]float64
		}
		ls := make([]lineRect, len(out))
		for i, r := range out {
			ls[i] = lineRect{lines[i], r}
		}
		slices.SortStableFunc(ls, func(a, b lineRect) int {
			return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.r[1], b.r[1]), cmp.Compare(a.r[0], b.r[0]))
		})
		out, tall = out[:1], []bool{false}
		out[0] = ls[0].r
		for i, l := range ls[1:] {
			q, r := &out[len(out)-1], l.r
			switch {
			case l.line != ls[i].line:
			case q[1] == r[1] && q[3] == r[3] && r[0] <= q[2]+0.5:
				q[2] = max(q[2], r[2])
				continue
			case q[0] == r[0] && q[2] == r[2] && r[1] <= q[3]+0.5:
				// A vertical line's.
				q[3], tall[len(tall)-1] = max(q[3], r[3]), true
				continue
			}
			out, tall = append(out, l.r), append(tall, false)
		}
	}
	for i, r := range out {
		w, h := r[2]-r[0], r[3]-r[1]
		if text {
			w = math.Ceil(w*64-1e-3) / 64
			if tall != nil && tall[i] {
				h = math.Ceil(h*64-1e-3) / 64
			}
		}
		out[i] = [4]float64{r[0], r[1], w, h}
	}
	return out
}

// eachBox calls f on the stream index and box of each of n's CmdBox
// records, x0, y0, x1 and y1, placed by transforms if placed, or if it
// has none and not ownOnly, on those of what is in it. It reports whether n has boxes of
// its own.
func (n Node) eachBox(placed, ownOnly bool, f func(int, [4]float64)) bool {
	if !n.node() || !n.p.layoutNow() {
		return false
	}
	p := n.p
	p.ungenerate()
	if r := p.styleOf(n.ref()); r != 0 && p.doc.Kind(n.ref()) == dom.KindElement && style.Get(p.mem, r).Display == style.DisplayContents {
		return false
	}
	cmds := p.list.Cmds.Slice()
	var ht *hitter
	add := func(i int) { f(i, p.boxRect(i, placed, &ht)) }
	own := false
	for _, i := range p.boxesOf(n.ref()) {
		if cmds[i].Color&layout.BoxGenerated == 0 {
			own = true
			add(int(i))
		}
	}
	if !own && !ownOnly {
		boxes := func(r dom.Ref) {
			for _, i := range p.boxesOf(r) {
				if c := &cmds[i]; c.W > 0 && c.H > 0 {
					add(int(i))
				}
			}
		}
		if p.doc.Shadows() == 0 {
			for r := n.ref(); r != 0; r = nextNode(p.doc, r, n.ref()) {
				boxes(r)
			}
			return own
		}
		// What is in it is what is in the flat tree below it.
		var walk func(m Node)
		walk = func(m Node) {
			boxes(m.ref())
			if p.doc.Kind(m.ref()) == dom.KindElement {
				for _, c := range m.flatChildren() {
					walk(c)
				}
			}
		}
		walk(n)
	}
	return own
}

// boxRect is CmdBox record i's box, x0, y0, x1, y1: as transforms place
// it if placed, else as layout did, those fixed in the viewport moved
// with its scroll, using hit test *ht, made if nil.
func (p *Page) boxRect(i int, placed bool, ht **hitter) [4]float64 {
	g := p.list.Box(p.list.Cmds.At(i))
	x0, y0 := float64(g[0]), float64(g[1])
	r := [4]float64{x0, y0, x0 + float64(g[2]), y0 + float64(g[3])}
	if placed && len(p.list.Spaces.Slice()) > 0 || p.list.Fixed.Len() > 0 || p.list.Stickies.Len() > 0 {
		if *ht == nil {
			*ht = p.placing()
		}
		if placed {
			r = (*ht).place(uint32(i), r)
		} else {
			for k := (*ht).in(uint32(i)); k >= 0; k = (*ht).spaces[k].out {
				if s := &(*ht).spaces[k]; s.fixed {
					r = [4]float64{r[0] + s.shift[0], r[1] + s.shift[1], r[2] + s.shift[0], r[3] + s.shift[1]}
				}
			}
		}
	}
	return r
}

// placing is a hit test that places boxes as the list has them, made
// once for each list and scroll rather than for each box placed.
func (p *Page) placing() *hitter {
	if p.placer != nil && p.placer.l == p.list && p.placerAt == [2]int{p.scrollX, p.scroll} {
		return p.placer
	}
	spaces, order := p.hitSpaces, p.hitOrder
	// The kept test has its own state, which later tests do not reuse.
	p.hitSpaces, p.hitOrder = nil, [2][]int32{}
	p.placer, p.placerAt = p.hitter(0, 0), [2]int{p.scrollX, p.scroll}
	p.hitSpaces, p.hitOrder = spaces, order
	return p.placer
}

// place is rectangle r, in the space stream record i is in, as the
// transforms of the spaces it is in place it on the canvas: the smallest
// rectangle around its corners there, or r as it is if one is behind the
// viewer.
func (h *hitter) place(i uint32, r [4]float64) [4]float64 { return h.placeIn(i, r, -1) }

// placeIn is place, but only by the transforms of the spaces inside space
// within: r where it is in within.
func (h *hitter) placeIn(i uint32, r [4]float64, within int) [4]float64 {
	q, ok := h.placeQuadIn(i, quad{{r[0], r[1]}, {r[2], r[1]}, {r[2], r[3]}, {r[0], r[3]}}, within)
	if !ok {
		return r
	}
	out := [4]float64{q[0][0], q[0][1], q[0][0], q[0][1]}
	for _, c := range q[1:] {
		out = [4]float64{min(out[0], c[0]), min(out[1], c[1]), max(out[2], c[0]), max(out[3], c[1])}
	}
	return out
}

// placeQuad is q, of command i, where the transforms it is under move it
// in the page, and false if one sends it behind the eye.
func (h *hitter) placeQuad(i uint32, q quad) (quad, bool) { return h.placeQuadIn(i, q, -1) }

func (h *hitter) placeQuadIn(i uint32, q quad, within int) (quad, bool) {
	for k := h.in(i); k >= 0 && k != within; k = h.spaces[k].out {
		if s := &h.spaces[k]; s.fixed {
			for j := range q {
				q[j][0] += s.shift[0]
				q[j][1] += s.shift[1]
			}
			continue
		}
		m := (*layout.Xform)(h.p.mem.Ptr(h.l.Spaces.Slice()[k])).Hit()
		for j, c := range q {
			w := float64(m[6]*c[0]) + float64(m[7]*c[1]) + m[8]
			if !(w > 0) {
				return q, false
			}
			q[j] = [2]float64{(float64(m[0]*c[0]) + float64(m[1]*c[1]) + m[2]) / w, (float64(m[3]*c[0]) + float64(m[4]*c[1]) + m[5]) / w}
		}
	}
	return q, true
}

// Corner is where the top left corner of n's border box is in the page,
// moved by the transforms it is under, as Blink maps the origin of a
// layer to find a mouse event's layerX and layerY.
func (n Node) Corner() (x, y float64, ok bool) {
	if m, in := n.viewed(); in {
		m.p.in(func() { x, y, ok = m.corner() })
		return
	}
	return n.corner()
}

func (n Node) corner() (x, y float64, ok bool) {
	q, _, ok := n.placedBox()
	return q[0][0], q[0][1], ok
}

// placedBox is n's border box, the first of its own, where the
// transforms it is under place it in the page, and its size.
func (n Node) placedBox() (q quad, size [2]float64, ok bool) {
	if !n.node() || !n.p.layoutNow() {
		return q, size, false
	}
	p := n.p
	p.ungenerate()
	cmds := p.list.Cmds.Slice()
	for _, i := range p.boxesOf(n.ref()) {
		if cmds[i].Color&layout.BoxGenerated != 0 {
			continue
		}
		g := p.list.Box(&cmds[i])
		x0, y0, x1, y1 := float64(g[0]), float64(g[1]), float64(g[0]+g[2]), float64(g[1]+g[3])
		q = quad{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}
		if len(p.list.Spaces.Slice()) > 0 || p.list.Fixed.Len() > 0 || p.list.Stickies.Len() > 0 {
			if m, ok := p.placing().placeQuad(uint32(i), q); ok {
				q = m
			}
		}
		return q, [2]float64{x1 - x0, y1 - y0}, true
	}
	return q, size, false
}

// AnonTop is how far below the top of the border box of block cb the
// anonymous block Blink wraps inline n's line in starts, as layout placed
// them: where its first line does, if cb has block-level children too.
// It looks at cb's children, but not at a shadow tree's.
func (n Node) AnonTop(cb Node) (dy float64, ok bool) {
	if m, in := n.viewed(); in {
		cm, _ := cb.viewed()
		m.p.in(func() { dy, ok = m.anonTop(cm) })
		return
	}
	return n.anonTop(cb)
}

func (n Node) anonTop(cb Node) (float64, bool) {
	p, d := n.p, n.p.doc
	if !n.node() || !cb.node() || cb.p != p || !p.layoutNow() {
		return 0, false
	}
	p.ungenerate()
	if sr, _ := d.ShadowRoot(cb.ref()); sr != 0 {
		return 0, false
	}
	under := func(c dom.Ref) bool {
		for k := n.ref(); k != 0; k = d.Parent(k) {
			if k == c {
				return true
			}
		}
		return false
	}
	blockish := func(r dom.Ref) bool {
		s := style.Of(d, r)
		return s.Display.BlockLevel() && s.Float == style.FloatNone && s.Position != style.PosAbsolute && s.Position != style.PosFixed
	}
	var run []dom.Ref
	found, split := false, false
	var walk func(parent dom.Ref) bool
	walk = func(parent dom.Ref) bool {
		for c := d.FirstChild(parent); c != 0; c = d.Next(c) {
			if d.IsElement(c) {
				if p.styleOf(c) == 0 {
					continue
				}
				if style.Of(d, c).Display == style.DisplayContents {
					if walk(c) {
						return true
					}
					continue
				}
				if blockish(c) {
					split = true
					if found {
						return true
					}
					run = run[:0]
					continue
				}
			} else if d.Kind(c) != dom.KindText {
				continue
			}
			run = append(run, c)
			if under(c) {
				found = true
			}
		}
		return false
	}
	walk(cb.ref())
	if !found || !split {
		return 0, false
	}
	cmds := p.list.Cmds.Slice()
	var box *[4]float32
	for _, i := range p.boxesOf(cb.ref()) {
		if cmds[i].Color&layout.BoxGenerated == 0 {
			g := p.list.Box(&cmds[i])
			box = &g
			break
		}
	}
	// relDY is how far the relatively positioned inlines text node k is
	// in move it down, taking percentages of cb's border box, not its
	// content box, which only a percentage inset would tell apart.
	relDY := func(k dom.Ref) float64 {
		dy := float32(0)
		for a := d.Parent(k); a != 0 && a != cb.ref() && box != nil; a = d.Parent(a) {
			if !d.IsElement(a) || p.styleOf(a) == 0 {
				continue
			}
			if s := style.Of(d, a); s.Position == style.PosRelative {
				_, y := layout.RelOffset(s, s.RTL(), box[2], style.Auto)
				dy += y
			}
		}
		return float64(dy)
	}
	top, line := 0.0, uint32(0)
	seen := false
	for _, r := range run {
		for k := r; k != 0; k = nextNode(d, k, r) {
			if d.Kind(k) != dom.KindText && !d.IsHTML(k, dom.TagBr) && !p.atomic(k) {
				continue
			}
			for _, i := range p.boxesOf(k) {
				c := &cmds[i]
				if c.Color&layout.BoxGenerated != 0 {
					continue
				}
				w := p.list.Words.At(int(c.Color >> 2))
				if w.Style == 0 || w.Off < 0 || seen && w.Line >= line {
					continue
				}
				top, line, seen = float64(p.list.Box(c)[1]+w.Top)-relDY(k), w.Line, true
			}
		}
	}
	if !seen || box == nil {
		return 0, false
	}
	return top - float64(box[1]), true
}

// Local is page point (x, y) in the coordinates of n's border box, as
// though the transforms it is under did not move it, as Blink maps a
// mouse event's point to find its offsetX and offsetY, and whether one
// does more than move it.
func (n Node) Local(x, y float64) (lx, ly float64, turned, ok bool) {
	if m, in := n.viewed(); in {
		m.p.in(func() { lx, ly, turned, ok = m.local(x, y) })
		return
	}
	return n.local(x, y)
}

func (n Node) local(x, y float64) (lx, ly float64, turned, ok bool) {
	q, size, ok := n.placedBox()
	if !ok || size[0] <= 0 || size[1] <= 0 {
		return 0, 0, false, false
	}
	ax, ay := q[1][0]-q[0][0], q[1][1]-q[0][1]
	bx, by := q[3][0]-q[0][0], q[3][1]-q[0][1]
	det := float64(ax*by) - float64(ay*bx)
	if det == 0 {
		return 0, 0, false, false
	}
	px, py := x-q[0][0], y-q[0][1]
	u, v := (float64(px*by)-float64(py*bx))/det, (float64(ax*py)-float64(ay*px))/det
	turned = ax != size[0] || ay != 0 || bx != 0 || by != size[1]
	return u * size[0], v * size[1], turned, true
}

// MouseMove moves the mouse to (x, y), as Chrome reports it: pointerout
// and pointerleave at what its pointer leaves, pointerover and
// pointerenter at what it enters, the same for the mouse, then
// pointermove and mousemove. A pointer captured has its events and the
// mouse's go to the element that captured it.
func (p *Page) MouseMove(x, y float64, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	if d := p.events.drag; d != nil {
		if !d.out {
			p.dragUpdate(x, y, m)
		}
		return
	}
	if p.barMouse(x, y, false, false) {
		p.leave(x, y, m)
		p.notePart(Node{}, x, y)
		return
	}
	if f := p.events.selecting; !f.IsZero() && p.events.held&1 != 0 && p.Focused() == f {
		p.placeCaret(f, x, y, true)
		p.mouseSelected(f)
	}
	if p.events.docSelecting && p.events.held&1 != 0 && p.onEdit != nil {
		p.onEdit(p.events.down.orZero(), "drag", editPoint(p.events.down, x, y))
	}
	if s := p.listHeld; !s.IsZero() && p.events.held&1 != 0 {
		p.listDrag(s, x, y)
	}
	if c, n, fx, fy := p.frameAt(x, y); c != nil {
		p.moveOver(p.pointerAt(n), x, y, -1, m)
		p.notePart(Node{}, x, y)
		p.intoFrame(c, m)
		c.MouseMove(fx, fy, m)
		return
	}
	p.intoFrame(nil, m)
	p.captured(x, y, -1, m)
	ht := p.targetAt(x, y)
	pt := p.pointerAt(ht)
	p.moveOver(pt, x, y, -1, m)
	p.notePart(ht, x, y)
	if !pt.IsZero() {
		pt.Dispatch(p.mouse("pointermove", x, y, -1, m, Node{}, true))
		if !p.events.noMouse && pt.Dispatch(p.mouse("mousemove", x, y, 0, m, Node{}, true)) {
			switch pt {
			case p.events.sliding:
				p.slideTo(pt, x)
			case p.events.spinning:
				p.spinMove(x, y)
			}
		}
	}
	p.dragMoved(x, y, m)
}

// moveOver moves the pointer and the mouse over t: their out, leave,
// over and enter events, the pointer's with the button of the event that
// moved it, and t hovered.
func (p *Page) moveOver(t Node, x, y float64, button int, m Mods) {
	outer, inner := t, Node{}
	if el := p.frameOf(t); el != 0 {
		outer, inner = p.node(el), t
	}
	// The boundary events of a frame's document come after the page's as
	// the mouse goes into it, and before them as it goes out.
	if inner.IsZero() {
		p.crossInner(Node{}, x, y, button, m)
	}
	p.cross("pointer", &p.events.over, outer, x, y, button, m)
	p.setState(&p.doc.Hover, t)
	p.cross("mouse", &p.events.hover, outer, x, y, 0, m)
	if !inner.IsZero() {
		p.crossInner(inner, x, y, button, m)
	}
}

// crossInner moves innerOver and innerHover to t, of the document of an
// about:blank frame, or to none: the boundary events of a document go to
// its elements, with no related target in another.
func (p *Page) crossInner(t Node, x, y float64, button int, m Mods) {
	for _, at := range []struct {
		kind   string
		n      *Node
		button int
	}{{"pointer", &p.events.innerOver, button}, {"mouse", &p.events.innerHover, 0}} {
		if old := *at.n; !old.IsZero() && !t.IsZero() && p.frameOf(old) != p.frameOf(t) {
			p.cross(at.kind, at.n, Node{}, x, y, at.button, m)
		}
		p.cross(at.kind, at.n, t, x, y, at.button, m)
	}
}

// frameOf is the iframe whose about:blank document n is in, or 0.
func (p *Page) frameOf(n Node) dom.Ref {
	if len(p.frameDocs) == 0 || n.p != p || !n.node() {
		return 0
	}
	return p.frameOwner(p.shadowTop(n.ref()))
}

// cross moves what *at is, the element the pointer's or the mouse's
// events last went to, as kind says, to t: kind's out and leave events
// at what it leaves, over and enter at what it enters.
func (p *Page) cross(kind string, at *Node, t Node, x, y float64, button int, m Mods) {
	old := *at
	if old == t {
		return
	}
	*at = t
	if !old.IsZero() {
		old.Dispatch(p.mouse(kind+"out", x, y, button, m, t, true))
		for a := old; !a.IsZero() && !a.Contains(t); a = a.Parent() {
			a.Dispatch(p.mouse(kind+"leave", x, y, button, m, t, false))
		}
	}
	if !t.IsZero() {
		t.Dispatch(p.mouse(kind+"over", x, y, button, m, old, true))
		var enter []Node
		for a := t; !a.IsZero() && !a.Contains(old); a = a.Parent() {
			enter = append(enter, a)
		}
		for i := len(enter) - 1; i >= 0; i-- {
			enter[i].Dispatch(p.mouse(kind+"enter", x, y, button, m, old, false))
		}
	}
}

// pointerAt is where the mouse pointer's events go when it is over t:
// t, or the element that captured it.
func (p *Page) pointerAt(t Node) Node {
	if c := p.events.capture; !c.IsZero() {
		return c
	}
	return t
}

// captured gives the pointer to the element pending to capture it, if
// that is not the one that has it: lostpointercapture at the one that
// had it, gotpointercapture at the one that has it now.
func (p *Page) captured(x, y float64, button int, m Mods) {
	ev := &p.events
	if !ev.pending.IsZero() && !ev.pending.inPage() {
		ev.pending = Node{}
	}
	if ev.pending == ev.capture {
		return
	}
	old := ev.capture
	ev.capture = ev.pending
	if !old.IsZero() {
		if !old.inPage() {
			old = p.Document()
		}
		old.Dispatch(p.mouse("lostpointercapture", x, y, button, m, Node{}, true))
	}
	if c := ev.capture; !c.IsZero() {
		c.Dispatch(p.mouse("gotpointercapture", x, y, button, m, Node{}, true))
	}
}

// SetPointerCapture has n capture the mouse pointer, if a button is
// held, so that its events and the mouse's go to n until it releases it
// or the buttons are released, as setPointerCapture has it.
func (n Node) SetPointerCapture() {
	if n.p == nil || n.p.events.held == 0 || !n.inPage() {
		return
	}
	n.p.events.pending = n
}

// ReleasePointerCapture has n let go of the mouse pointer if it is to
// have it.
func (n Node) ReleasePointerCapture() {
	if n.p != nil && n.p.events.pending == n {
		n.p.events.pending = Node{}
	}
}

// HasPointerCapture reports whether n is to have the mouse pointer.
func (n Node) HasPointerCapture() bool {
	return n.p != nil && !n.IsZero() && n.p.events.pending == n
}

// leave moves the mouse out of the element it is over, onto none, as over
// a scroll bar.
func (p *Page) leave(x, y float64, m Mods) {
	p.crossInner(Node{}, x, y, -1, m)
	p.cross("pointer", &p.events.over, p.pointerAt(Node{}), x, y, -1, m)
	if p.events.hover.IsZero() {
		return
	}
	p.setState(&p.doc.Hover, Node{})
	p.cross("mouse", &p.events.hover, Node{}, x, y, 0, m)
}

func (p *Page) mouse(typ string, x, y float64, button int, m Mods, related Node, bubbles bool) *Event {
	e := &Event{Type: typ, Bubbles: bubbles, Cancelable: bubbles, Trusted: true, X: x, Y: y,
		Button: button, Buttons: p.events.held, RelatedTarget: related, Mods: m}
	// mousedown and mouseup carry the press's click count as their
	// detail, as click does.
	if typ == "mousedown" || typ == "mouseup" {
		e.Detail = p.events.clicks
	}
	return e
}

// MouseDown presses mouse button (0 the main one) at (x, y), the clicks
// press in a row there (1 for one, 2 for the second of a double click):
// pointerdown, or pointermove if another button is held, then mousedown
// unless a pointerdown since the buttons were last all released was
// canceled, and unless mousedown is canceled, focus moves to the
// focusable element there and the main button places the caret in a text
// field, or selects the word there for a second click, and its line for
// a third. The secondary button then asks for the context menu, as
// Chrome does on Linux and macOS, with a contextmenu event.
func (p *Page) MouseDown(x, y float64, button, clicks int, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	if button == 0 && p.vbar.press == layout.BarNone {
		if part, box, _ := p.barAt(x, y); part != layout.BarNone {
			p.barPress(x, y, box, clicks, m)
			return
		}
	}
	if button == 0 && p.barMouse(x, y, true, false) {
		return
	}
	p.userActed()
	if c, _, fx, fy := p.frameAt(x, y); c != nil {
		if p.events.keyFrame == nil {
			p.setFocus(Node{}, false)
		}
		p.events.heldFrame, p.events.keyFrame = c, c
		c.MouseDown(fx, fy, button, clicks, m)
		return
	}
	p.events.keyFrame = nil
	p.events.clicks = max(clicks, 1)
	t := p.targetAt(x, y)
	p.events.pressed = t
	first := p.events.held == 0
	p.events.held |= buttonBit(button)
	p.events.pointer = true
	if button == 0 {
		p.setState(&p.doc.Active, t)
		p.events.partHeld = Node{}
		if p.onFileButton(t, x, y) || p.onSearchCancel(t, x, y) {
			p.events.partHeld = t
		}
	}
	p.captured(x, y, button, m)
	t = p.pointerAt(t)
	p.events.down = t
	if t.IsZero() {
		return
	}
	switch {
	case !first:
		t.Dispatch(p.mouse("pointermove", x, y, button, m, Node{}, true))
	default:
		p.lightDismiss(t, x, y, false)
		if !t.Dispatch(p.mouse("pointerdown", x, y, button, m, Node{}, true)) {
			p.events.noMouse = true
		}
	}
	slid, spun := false, false
	if p.events.noMouse || t.Dispatch(p.mouse("mousedown", x, y, button, m, Node{}, true)) {
		if button == 0 && !p.events.noMouse {
			slid = p.slidePress(t, x, y)
			spun = p.spinPress(t, x, y)
		}
		f := t
		for !f.IsZero() && (f.Type() != ElementNode || !css.Focusable(p.doc, f.ref())) {
			f = f.Parent()
		}
		p.focusFrame = 0
		p.events.pressing = true
		p.setFocus(f.orZero(), false)
		p.events.pressing = false
		if button == 0 {
			p.listPress(t, x, y, m)
		}
		// A press on nothing focusable in a frame's document gives its
		// window focus, as in Chrome.
		if doc := p.shadowTop(t.ref()); f.IsZero() && p.inFrame(doc) {
			p.FocusWindow(p.node(doc))
		}
		if button == 0 && !spun {
			p.events.dragFrom, p.events.dragData, p.events.dragAt = p.draggable(t), nil, [2]float64{x, y}
			p.events.dragHost, p.events.inFieldSel = Node{}, false
			switch {
			case f.IsTextField() && p.Focused() == f && clicks == 1 && !m.Shift && p.inFieldSelection(f, x, y):
				a, b, _ := f.Selection()
				p.events.dragFrom, p.events.dragData = f, [][2]string{{"text/plain", f.Value()[a:b]}}
				p.events.inFieldSel = true
			case f.IsTextField() && p.Focused() == f:
				p.placeCaret(f, x, y, m.Shift)
				if clicks >= 2 {
					p.selectAround(f, clicks)
				}
				// A press on a search field's cancel button drags no
				// selection.
				if p.events.partHeld != f {
					p.events.selecting = f
				}
				p.mouseSelected(f)
			case !t.IsTextField() && p.onEdit != nil && p.events.sliding.IsZero():
				p.events.docSelecting = p.pressEdit(t, x, y, m.Shift, p.events.clicks)
			}
		}
		if h := p.events.pressFocus; !h.IsZero() {
			p.events.pressFocus = Node{}
			p.onEdit(h, "focus", "")
		}
	}
	if button == 2 {
		t.Dispatch(p.mouse("contextmenu", x, y, button, m, Node{}, true))
	}
	// The thumb moved under the mouse, which in Chrome hands the pointer
	// to the range then.
	if slid {
		p.captured(x, y, button, m)
	}
}

// barPress presses the main button on a scroll bar of box, the
// viewport's for 0, as Blink's EventHandler::HandleMousePressEvent does:
// pointerdown and mousedown go to the scroller, the root element for the
// viewport; focus then moves only to a focusable element the scroller is
// in (MouseEventManager::HandleMouseFocus), unless mousedown is canceled;
// and the bar scrolls whatever the events did.
func (p *Page) barPress(x, y float64, box dom.Ref, clicks int, m Mods) {
	p.userActed()
	t := p.DocumentElement()
	if box != 0 {
		t = p.node(box)
	}
	p.events.keyFrame = nil
	p.events.clicks = max(clicks, 1)
	first := p.events.held == 0
	p.events.held |= 1
	p.events.pointer = true
	p.events.pressed, p.events.down, p.events.partHeld = Node{}, Node{}, Node{}
	if !t.IsZero() {
		if first {
			p.lightDismiss(t, x, y, false)
			if !t.Dispatch(p.mouse("pointerdown", x, y, 0, m, Node{}, true)) {
				p.events.noMouse = true
			}
		} else {
			t.Dispatch(p.mouse("pointermove", x, y, 0, m, Node{}, true))
		}
		if p.events.noMouse || t.Dispatch(p.mouse("mousedown", x, y, 0, m, Node{}, true)) {
			f := t
			for !f.IsZero() && (f.Type() != ElementNode || !css.Focusable(p.doc, f.ref())) {
				f = f.Parent()
			}
			if !f.IsZero() {
				p.events.pressing = true
				p.setFocus(f, false)
				p.events.pressing = false
			}
		}
	}
	p.barMouse(x, y, true, false)
}

// barRelease ends a press on a scroll bar: pointerup and mouseup at the
// scroller or element under the mouse, mouseup with no click count, and no
// click.
func (p *Page) barRelease(x, y float64, m Mods) {
	t := p.targetAt(x, y)
	if part, box, _ := p.barAt(x, y); part != layout.BarNone {
		t = p.DocumentElement()
		if box != 0 {
			t = p.node(box)
		}
	}
	p.events.held &^= 1
	p.events.clicks = 0
	last := p.events.held == 0
	if !t.IsZero() {
		typ := "pointermove"
		if last {
			typ = "pointerup"
		}
		t.Dispatch(p.mouse(typ, x, y, 0, m, Node{}, true))
		if !p.events.noMouse {
			t.Dispatch(p.mouse("mouseup", x, y, 0, m, Node{}, true))
		}
	}
	if last {
		p.events.noMouse = false
	}
}

func buttonBit(b int) int {
	switch b {
	case 1:
		return 4
	case 2:
		return 2
	}
	return 1 << b
}

// MouseUp releases mouse button at (x, y): mouseup, then, where the
// press and release share an element, a click at it for the main button
// and auxclick for another, with the click's default action.
func (p *Page) MouseUp(x, y float64, button int, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	if p.events.drag != nil {
		if button == 0 {
			p.events.clicks = 0
			p.events.held &^= 1
			p.setState(&p.doc.Active, Node{})
			p.events.selecting, p.events.down, p.events.noMouse = Node{}, Node{}, false
			p.events.docSelecting = false
			if !p.events.drag.out {
				p.dragEnd(x, y, m, true)
			}
		}
		return
	}
	if c := p.events.heldFrame; c != nil {
		_, _, fx, fy := p.frameAt(x, y)
		c.MouseUp(fx, fy, button, m)
		if c.events.held == 0 {
			p.events.heldFrame = nil
		}
		return
	}
	inFieldSel := false
	if button == 0 {
		inFieldSel = p.events.inFieldSel
		p.events.dragFrom, p.events.dragData, p.events.dragHost, p.events.inFieldSel = Node{}, nil, Node{}, false
	}
	if button == 0 && p.vbar.press != layout.BarNone {
		p.barMouse(x, y, false, true)
		p.barRelease(x, y, m)
		return
	}
	defer p.fireSelect()
	hit := p.targetAt(x, y)
	p.events.held &^= buttonBit(button)
	if button == 0 {
		p.setState(&p.doc.Active, Node{})
		p.events.selecting = Node{}
	}
	p.captured(x, y, button, m)
	t := p.pointerAt(hit)
	held := !p.events.capture.IsZero()
	last := p.events.held == 0
	if !t.IsZero() {
		typ := "pointermove"
		if last {
			typ = "pointerup"
			p.lightDismiss(t, x, y, true)
		}
		t.Dispatch(p.mouse(typ, x, y, button, m, Node{}, true))
		if !p.events.noMouse {
			t.Dispatch(p.mouse("mouseup", x, y, button, m, Node{}, true))
		}
	}
	if s := p.listHeld; button == 0 && !s.IsZero() {
		p.listHeld = Node{}
		if b := p.listOf(s.ref()); b != nil && len(b.last) > 0 {
			p.listChanged(s, b)
		}
	}
	if button == 0 {
		p.slideEnd()
		p.spinEnd()
	}
	if button == 0 && p.events.docSelecting {
		p.events.docSelecting = false
		p.onEdit(hit, "release", editPoint(hit, x, y))
	}
	if f := p.Focused(); inFieldSel && f.IsTextField() {
		p.placeCaret(f, x, y, false)
		p.mouseSelected(f)
	}
	if last {
		p.events.noMouse = false
		p.events.pending = Node{}
		p.captured(x, y, button, m)
	}
	if held && p.events.capture.IsZero() {
		defer p.moveOver(hit, x, y, button, m)
	}
	if t.IsZero() {
		return
	}
	c := p.events.down
	for !c.IsZero() && !c.Contains(t) {
		c = c.Parent()
	}
	p.events.down = Node{}
	if c.IsZero() {
		return
	}
	typ := "click"
	if button != 0 {
		typ = "auxclick"
	}
	clicks := p.events.clicks
	if clicks == 0 {
		return
	}
	// A click ends the press it is of, as Blink's InvalidateClick does:
	// the release of another button held with it clicks nothing.
	p.events.clicks = 0
	e := p.mouse(typ, x, y, button, m, Node{}, true)
	e.Detail = clicks
	if button != 0 {
		c.Dispatch(e)
		return
	}
	if p.events.partHeld == c && p.onSearchCancel(c, x, y) {
		p.events.clearing = c
	}
	p.activate(c, e)
	p.events.clearing = Node{}
	if clicks == 2 {
		d := p.mouse("dblclick", x, y, button, m, Node{}, true)
		d.Detail = clicks
		c.Dispatch(d)
	}
}

// Click presses and releases the main mouse button at (x, y).
func (p *Page) Click(x, y float64, m Mods) {
	p.MouseMove(x, y, m)
	p.MouseDown(x, y, 0, 1, m)
	p.MouseUp(x, y, 0, m)
}

// activate dispatches click e at t with its default action: a checkbox
// or radio button checked or unchecked first, as the DOM does, and put
// back if the click is canceled; a label's control clicked.
func (p *Page) activate(t Node, e *Event) {
	in := t
	for !in.IsZero() && !p.doc.IsHTML(in.ref(), dom.TagInput) && !p.doc.IsHTML(in.ref(), dom.TagLabel) {
		in = in.Parent()
	}
	kind := ""
	if !in.IsZero() && p.doc.IsHTML(in.ref(), dom.TagInput) && !css.Disabled(p.doc, in.ref()) {
		kind, _ = in.Attr("type")
		kind = strings.ToLower(kind)
	}
	d, r := p.doc, in.ref()
	var undo func()
	switch kind {
	case "checkbox":
		was, mixed := d.Checked(r), d.Indeterminate(r)
		in.setChecked(!was)
		d.SetIndeterminate(r, false)
		undo = func() {
			in.setChecked(was)
			d.SetIndeterminate(r, mixed)
		}
	case "radio":
		if !d.Checked(r) {
			prev := d.CheckedInGroup(r)
			in.setChecked(true)
			undo = func() {
				switch {
				case prev == 0:
					in.setChecked(false)
				case d.SameGroup(prev, r):
					p.node(prev).setChecked(true)
				}
			}
		}
	}
	if !t.Dispatch(e) {
		if undo != nil {
			undo()
		}
		return
	}
	if undo != nil {
		if kind == "checkbox" && e.Trusted {
			d.UserEdited(r)
		}
		if p.connected(r) {
			in.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true})
			in.fireChange()
		}
		return
	}
	if kind == "file" {
		p.pickFiles(in)
		return
	}
	if kind == "search" && p.events.clearing == in {
		p.clearSearch(in)
		return
	}
	if !in.IsZero() && p.doc.IsHTML(in.ref(), dom.TagLabel) {
		if c := in.labelControl(); !c.IsZero() && !c.Contains(t) {
			ce := *e
			p.activate(c, &ce)
		}
		return
	}
	for b := t; !b.IsZero() && b.Type() == ElementNode; b = b.Parent() {
		if !b.isButton() {
			continue
		}
		f := b.FormOwner()
		submit, reset := b.IsSubmitButton(), b.isResetButton()
		if !f.IsZero() && (submit || reset) {
			if !css.Disabled(p.doc, b.ref()) {
				if submit {
					p.submit(f, b, true, e.Trusted)
				} else {
					f.Reset()
				}
			}
			return
		}
		if p.buttonActivated(b, t) || submit || reset {
			return
		}
		break
	}
	if p.toggleSummary(t) {
		return
	}
	p.follow(t)
}

// OnNavigate sets fn to be called with the URL a link the user follows,
// or a form that gets, sends a navigable to, the target the link or form
// names (as HTML has it: its own, else the document's base target), and
// the link, or the form's submitter (the form itself when it has none),
// for the embedder to load in the navigable the target chooses.
func (p *Page) OnNavigate(fn func(from Node, url, target string)) { p.onNavigate = fn }

// baseTarget is the target of the first base element with one in the
// document node n is in, the page's or an about:blank frame's, the
// target of its links and forms that name none.
func (p *Page) baseTarget(n dom.Ref) string {
	doc := p.Document()
	if d := p.shadowTop(n); p.inFrame(d) {
		doc = p.node(d)
	}
	b, _ := doc.QuerySelector("base[target]")
	if b.IsZero() {
		return ""
	}
	t, _ := b.Attr("target")
	return t
}

// follow follows the link t is in, if any, to the URL its href names.
func (p *Page) follow(t Node) {
	if p.onNavigate == nil {
		return
	}
	for a := t; !a.IsZero(); a = a.Parent() {
		if a.Type() != ElementNode || !p.doc.IsHTML(a.ref(), dom.TagA) && !p.doc.IsHTML(a.ref(), dom.TagArea) {
			continue
		}
		href, ok := a.Attr("href")
		if !ok {
			return
		}
		u := strings.TrimSpace(href)
		if base := p.baseOf(a.ref()); base != nil {
			if v, err := base.Parse(u); err == nil {
				u = v.String()
			}
		}
		target, ok := a.Attr("target")
		if !ok {
			target = p.baseTarget(a.ref())
		}
		p.onNavigate(a, u, target)
		return
	}
}

// Click dispatches a click at element n with its default action, as
// HTMLElement.click() does.
func (n Node) Click() {
	if n.Type() == ElementNode {
		n.p.activate(n, &Event{Type: "click", Bubbles: true, Cancelable: true})
	}
}

// setChecked sets input n's checkedness, as a script or the user does.
func (n Node) setChecked(on bool) {
	n.p.doc.SetChecked(n.ref(), on)
	n.p.attrChanged(n.ref(), "checked")
}

// LabelControl is the control label n is for: the element its for
// attribute names, else the first input inside it.
func (n Node) LabelControl() Node { return n.labelControl() }

// labelControl is the control label n is for: the element its for
// attribute names, else the first input inside it.
func (n Node) labelControl() Node {
	if id, ok := n.Attr("for"); ok {
		return n.p.ElementByID(id)
	}
	c, _ := n.QuerySelector("input, textarea, select, button")
	return c
}

// KeyDown presses key (a DOM key value, as "a", "Enter" or "Backspace";
// code its physical key, as "KeyA") at the focused element, or the body:
// keydown, then, unless it is canceled, its default action in a text
// field: the character typed over the selection, a character or the
// selection deleted, the caret moved by the arrows, Home and End (by
// words with Ctrl, extending the selection with Shift), or all selected
// with Ctrl+A.
func (p *Page) KeyDown(key, code string, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	p.events.unscrolled = nil
	if c := p.events.keyFrame; c != nil {
		c.KeyDown(key, code, m)
		if s := c.events.unscrolled; s != nil {
			// What the frame's page cannot scroll, the boxes around
			// the frame do, as in Chrome.
			for el, f := range p.liveFrames {
				if f == c {
					p.keyScrollFrom(el, *s)
				}
			}
		}
		return
	}
	id := code
	if id == "" {
		id = key
	}
	if p.events.keys == nil {
		p.events.keys = map[string]bool{}
	}
	repeat := p.events.keys[id]
	p.events.keys[id] = true
	p.events.pointer = false
	if key != "Escape" {
		p.userActed()
	}
	if d := p.events.drag; d != nil {
		if key == "Escape" && !d.out {
			p.dragEnd(d.x, d.y, m, false)
		}
		return
	}
	t := p.keyTarget()
	if t.IsZero() {
		return
	}
	e := &Event{Type: "keydown", Bubbles: true, Cancelable: true, Trusted: true, Key: key, Code: code, Repeat: repeat, Mods: m}
	if !t.Dispatch(e) {
		return
	}
	if key == "Tab" {
		p.tab(t, m.Shift)
		return
	}
	if key == "Escape" {
		p.closeRequest()
		return
	}
	if redo, ok := historyKey(key, m); ok {
		p.history(redo, true)
		return
	}
	if op := clipboardKey(key, m); op != "" {
		if p.onEdit != nil {
			p.onEdit(t, op, "")
		}
		return
	}
	if key == "Enter" && t.isLink() {
		p.keyClick(t)
		return
	}
	if key == " " && t.clicksBySpace() {
		p.events.spaceDown = t
		p.setState(&p.doc.Active, t)
	}
	if h := t.EditingHost(); !h.IsZero() && p.onEdit != nil {
		p.editKey(t, h, key, code, repeat, m)
		return
	}
	if p.slideKey(t, key) || p.spinKey(t, key, m) || p.listKey(t, key, m) {
		return
	}
	text, del := "", 0
	switch {
	case key == "ArrowLeft" || key == "ArrowRight" || key == "ArrowUp" || key == "ArrowDown" || key == "Home" || key == "End":
		if t.IsTextField() {
			s, e, _ := t.Selection()
			p.moveCaret(t, key, m)
			p.keySelected(t, s, e)
			return
		}
		p.scrollByKey(t, key, m)
		return
	case key == "PageUp" || key == "PageDown":
		// A field of one line leaves them to the page, as in Chrome.
		if !p.doc.IsHTML(t.ref(), dom.TagTextarea) {
			p.scrollByKey(t, key, m)
		}
		return
	case (key == "a" || key == "A") && (m.Ctrl || m.Meta):
		switch {
		case t.IsTextField():
			if t.Value() == "" || !t.Dispatch(&Event{Type: "selectstart", Bubbles: true, Cancelable: true, Trusted: true}) {
				return
			}
			t.Select()
			if s, e, _ := t.Selection(); s != e {
				t.Dispatch(&Event{Type: "select", Bubbles: true, Trusted: true})
			}
			p.selectionChanged(t.ref())
		case p.onEdit != nil:
			p.onEdit(t, "selectAll", "")
		}
		return
	case utf8.RuneCountInString(key) == 1 && !m.Ctrl && !m.Meta:
		text = key
	case key == "Enter" && p.doc.IsHTML(t.ref(), dom.TagTextarea):
		text = "\n"
	case key == "Enter" && t.IsTextField():
		if t.Dispatch(&Event{Type: "keypress", Bubbles: true, Cancelable: true, Trusted: true, Key: key, Code: code, Repeat: repeat, Mods: m}) {
			// A line break a field of one line does not take, which
			// Chrome asks scripts about all the same.
			p.beforeInput(t, "insertLineBreak", "")
			p.commitEdit(t)
			p.implicitSubmit(t)
		}
		return
	case key == "Enter":
		if !t.Dispatch(&Event{Type: "keypress", Bubbles: true, Cancelable: true, Trusted: true, Key: key, Code: code, Repeat: repeat, Mods: m}) {
			return
		}
		switch {
		case t.clicksBySpace() && t.InputType() != "checkbox" && t.InputType() != "radio":
			p.keyClick(t)
		case p.doc.IsHTML(t.ref(), dom.TagInput):
			p.implicitSubmit(t)
		case p.listOf(t.ref()) != nil && !t.FormOwner().IsZero():
			// Blink's ListBoxSelectType submits implicitly, not as a
			// trigger: by the form's default button alone.
			if b := p.defaultButton(t.FormOwner()); !b.IsZero() && !css.Disabled(p.doc, b.ref()) {
				p.activate(b, &Event{Type: "click", Bubbles: true, Cancelable: true, Trusted: true})
			}
		}
		return
	case key == "Backspace":
		del = -1
	case key == "Delete":
		del = 1
	default:
		return
	}
	if text != "" && !t.Dispatch(&Event{Type: "keypress", Bubbles: true, Cancelable: true, Trusted: true, Key: key, Code: code, Repeat: repeat, Mods: m}) {
		return
	}
	if text != "" && !m.Alt && p.listType(t, text) {
		return
	}
	if key == " " && !t.IsTextField() {
		// Space pages, back with Shift, from what does not take it.
		if !m.Alt && !t.clicksBySpace() && !t.keepsKey(key) {
			p.keyScroll(t, keyStep{back: m.Shift, by: byPage})
		}
		return
	}
	if t.IsTextField() && t.selectionAway() {
		return
	}
	typ := "insertText"
	switch {
	case text == "\n":
		typ, text = "insertLineBreak", ""
	case del < 0:
		typ = "deleteContentBackward"
	case del > 0:
		typ = "deleteContentForward"
	}
	if !p.beforeInput(t, typ, text) {
		return
	}
	if typ == "insertLineBreak" {
		text = "\n"
	}
	if p.edit(t, text, del) {
		if typ == "insertLineBreak" {
			text = ""
		}
		t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: typ, InputData: text})
	}
}

// beforeInput fires beforeinput at text field t for an edit of type typ
// inserting data, if any, as Chrome does even for one that changes
// nothing, reporting whether it was not canceled.
func (p *Page) beforeInput(t Node, typ, data string) bool {
	if !t.IsTextField() || !t.editable() {
		return false
	}
	return t.Dispatch(&Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: typ, InputData: data})
}

// scrollByKey scrolls as key with modifiers m does when it goes to t,
// unless t is editable or a control that takes the key itself.
func (p *Page) scrollByKey(t Node, key string, m Mods) {
	if s, ok := scrollKey(key, m); ok && t.EditingHost().IsZero() && !t.keepsKey(key) {
		p.keyScroll(t, s)
	}
}

// keepsKey reports whether control n takes key, one that scrolls, for
// itself, as a select does them all, a radio button its arrows and a
// range all but Space.
func (n Node) keepsKey(key string) bool {
	d := n.p.doc
	switch {
	case d.IsHTML(n.ref(), dom.TagSelect):
		return true
	case d.IsHTML(n.ref(), dom.TagInput):
		switch n.InputType() {
		case "radio":
			return strings.HasPrefix(key, "Arrow")
		case "range":
			return key != " "
		}
	}
	return false
}

// tab moves focus from t to the next element in tree order that takes it
// from the keyboard, or with back, the one before, round the document.
//
// Positive tabindex values do not come first: tree order alone decides.
func (p *Page) tab(t Node, back bool) {
	p.ungenerate()
	d := p.doc
	var all []Node
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsElement(n) && css.Focusable(d, n) {
			if v, ok := d.Attr(n, "tabindex"); ok && strings.HasPrefix(strings.TrimSpace(string(v)), "-") {
				continue
			}
			all = append(all, p.node(n))
		}
	}
	for i := 0; i < len(all); i++ {
		if all[i] != t && all[i].inert() {
			all = append(all[:i], all[i+1:]...)
			i--
		}
	}
	if len(all) == 0 {
		return
	}
	i := -1
	for k, n := range all {
		if n == t {
			i = k
		}
	}
	switch {
	case back && i <= 0:
		i = len(all) - 1
	case back:
		i--
	default:
		i = (i + 1) % len(all)
	}
	p.setFocus(all[i], true)
	if f := all[i]; p.doc.Focus == f.ref() {
		f.reveal()
	}
	if f := all[i]; f.IsTextField() && !p.doc.IsHTML(f.ref(), dom.TagTextarea) {
		f.Select()
	}
}

// KeyUp releases key at the focused element, or the body: the space bar
// clicks the button, checkbox, radio button or summary it was pressed at,
// unless keyup is canceled.
func (p *Page) KeyUp(key, code string, m Mods) {
	p.inputBegins()
	defer p.inputEnds()
	if c := p.events.keyFrame; c != nil {
		c.KeyUp(key, code, m)
		return
	}
	if code != "" {
		delete(p.events.keys, code)
	} else {
		delete(p.events.keys, key)
	}
	t := p.keyTarget()
	if t.IsZero() {
		return
	}
	ok := t.Dispatch(&Event{Type: "keyup", Bubbles: true, Cancelable: true, Trusted: true, Key: key, Code: code, Mods: m})
	if key == " " && !p.events.spaceDown.IsZero() {
		down := p.events.spaceDown
		p.events.spaceDown = Node{}
		p.setState(&p.doc.Active, Node{})
		if ok && down == t {
			p.keyClick(t)
		}
	}
}

// keyClick clicks t from the keyboard, as Enter and the space bar do.
func (p *Page) keyClick(t Node) {
	p.activate(t, &Event{Type: "click", Bubbles: true, Cancelable: true, Trusted: true})
}

// isLink reports whether n is a link Enter follows: an a or area element
// with an href.
func (n Node) isLink() bool {
	d := n.p.doc
	if !d.IsHTML(n.ref(), dom.TagA) && !d.IsHTML(n.ref(), dom.TagArea) {
		return false
	}
	return n.HasAttr("href")
}

// clicksBySpace reports whether the space bar clicks n: a button, an input
// that is a button, checkbox or radio button, or a details' summary.
func (n Node) clicksBySpace() bool {
	d := n.p.doc
	switch {
	case d.IsHTML(n.ref(), dom.TagButton):
		return true
	case d.IsHTML(n.ref(), dom.TagInput):
		switch n.InputType() {
		case "submit", "reset", "button", "image", "checkbox", "radio":
			return true
		}
	}
	return css.SummaryDetails(d, n.ref()) != 0
}

// InsertText puts s in place of the selection of the focused text field,
// as an input method commits text, with no key events, as for Chrome's
// Input.insertText: beforeinput of type insertText fires for all of s,
// then, once it is all in, input for each line of it in a text area, and
// one with no data for each line break between, or in a field of one
// line, one input for s with its line breaks turned to spaces.
func (p *Page) InsertText(s string) {
	p.inputBegins()
	defer p.inputEnds()
	if c := p.events.keyFrame; c != nil {
		c.InsertText(s)
		return
	}
	t := p.keyTarget()
	if h := t.EditingHost(); !h.IsZero() && s != "" && p.onEdit != nil {
		p.insertEdit(h, s)
		return
	}
	if t.IsZero() || s == "" || !p.beforeInput(t, "insertText", s) {
		return
	}
	area := p.doc.IsHTML(t.ref(), dom.TagTextarea)
	if !area {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	if !p.edit(t, s, 0) {
		return
	}
	lines := []string{s}
	if area {
		lines = strings.Split(s, "\n")
	}
	for i, l := range lines {
		if i > 0 {
			t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: "insertText"})
		}
		if l != "" {
			t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: "insertText", InputData: l})
		}
	}
}

// Type presses and releases a key for each character of s.
func (p *Page) Type(s string) {
	for _, r := range s {
		k := string(r)
		p.KeyDown(k, "", Mods{})
		p.KeyUp(k, "", Mods{})
	}
}

func textField(t Node) bool {
	switch t.p.doc.TypeOf(t.ref()) {
	case dom.InputText, dom.InputSearch, dom.InputURL, dom.InputTel, dom.InputEmail, dom.InputPassword, dom.InputNumber:
		return true
	}
	return false
}
