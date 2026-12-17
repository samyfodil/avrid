package page

import (
	"errors"
	"slices"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// layered is the state of a dialog or popover element: a dialog's return
// value, the value and source of the close a script or a button requested,
// and whether such a request enables its close watcher; the mode a popover
// was opened in, "" while hidden, the element that showed it, and whether
// it is being shown or hidden; for both the element focused before they
// were shown and their close watcher; and whether an element shown
// fullscreen was asked for with the prefixed API.
type layered struct {
	returnValue  string
	closeValue   string
	closeSet     bool
	closeSource  dom.Ref
	requestClose bool
	mode         string
	invoker      dom.Ref
	busy         bool
	prevFocus    dom.Ref
	watcher      *closeWatcher
	prefixed     bool
}

// A closeWatcher closes a dialog or a popover on a close request, as the
// Escape key makes, or is a script's CloseWatcher, by its id: HTML's close
// watchers.
type closeWatcher struct {
	el         dom.Ref
	dialog     bool
	cancelling bool
	script     int
}

// closeWatchers is a window's close watcher manager: the groups of close
// watchers, one more allowed for each user activation that follows one
// being made, past the first.
type closeWatchers struct {
	groups     [][]*closeWatcher
	extra      int
	noNewGroup bool
	// scripts are the scripts' CloseWatchers by id, and fire fires their
	// cancel and close events, cancel reporting whether it was not
	// canceled.
	scripts map[int]*closeWatcher
	last    int
	fire    func(id int, typ string, cancelable bool) bool
}

// topLayer is the page's dialog and popover state: by element, the showing
// auto and hint popovers and the open dialogs, in the order they opened,
// the popover and the dialog the main button was pressed in, the close
// watchers, the elements and lists of elements scripts set attributes
// naming elements to, such as commandFor, popoverTarget and the ARIA
// relationships, and the events queued for the next frame.
type topLayer struct {
	byRef             map[dom.Ref]*layered
	auto, hint        []dom.Ref
	dialogs           []dom.Ref
	popoverDown       dom.Ref
	dialogDown        dom.Ref
	watchers          closeWatchers
	activations, used int
	explicit          map[attrElement]dom.Ref
	explicitLists     map[attrElement][]dom.Ref
	frameEvents       []frameEvent
	// forced is the popover whose popover attribute is being removed,
	// which is hidden as if it still had it.
	forced dom.Ref
}

type attrElement struct {
	el   dom.Ref
	attr string
}

// frameEvent is event e queued to be fired at element r, or at r's
// document if orDoc is set and r has left it.
type frameEvent struct {
	r     dom.Ref
	e     *Event
	orDoc bool
}

func (p *Page) layer(r dom.Ref) *layered {
	ls := &p.toplayer
	if ls.byRef == nil {
		ls.byRef = map[dom.Ref]*layered{}
	}
	l := ls.byRef[r]
	if l == nil {
		l = &layered{}
		ls.byRef[r] = l
	}
	return l
}

func invalidState(msg string) error { return errors.New("InvalidStateError: " + msg) }

// addTopLayer puts l's element in the top layer, or sets how it is there.
func (p *Page) addTopLayer(l dom.Layered) {
	p.doc.AddTopLayer(l)
	p.attrChanged(l.Ref, "popover")
}

// removeTopLayer takes element r out of the top layer.
func (p *Page) removeTopLayer(r dom.Ref) {
	if _, ok := p.doc.Layer(r); ok {
		p.doc.RemoveTopLayer(r)
		p.attrChanged(r, "popover")
	}
}

// isModal reports whether dialog r is shown modally.
func (p *Page) isModal(r dom.Ref) bool {
	l, ok := p.doc.Layer(r)
	return ok && l.Modal
}

// popoverShowing reports whether popover r is showing.
func (p *Page) popoverShowing(r dom.Ref) bool {
	l, ok := p.doc.Layer(r)
	return ok && l.Popover
}

// popoverType is the state of element r's popover attribute: "auto",
// "hint" or "manual", or "" without one.
func (p *Page) popoverType(r dom.Ref) string {
	if !p.doc.IsElement(r) || p.doc.NS(r) != dom.NSHTML {
		return ""
	}
	v, ok := p.doc.Attr(r, "popover")
	if !ok {
		if r == p.toplayer.forced {
			return "manual"
		}
		return ""
	}
	switch strings.ToLower(string(v)) {
	case "", "auto":
		return "auto"
	case "hint":
		return "hint"
	}
	return "manual"
}

// flatParent is r's parent, or its shadow root's host.
func (p *Page) flatParent(r dom.Ref) dom.Ref {
	if pr := p.doc.Parent(r); pr != 0 {
		if h := p.doc.ShadowHost(pr); h != 0 {
			return h
		}
		return pr
	}
	return p.doc.ShadowHost(r)
}

// userActivated tells the close watchers of a user activation.
func (p *Page) userActivated() {
	ls := &p.toplayer
	ls.activations++
	if !ls.watchers.noNewGroup {
		ls.watchers.extra++
		ls.watchers.noNewGroup = true
	}
}

// establish makes a close watcher for element el.
func (p *Page) establish(el dom.Ref, dialog bool) *closeWatcher {
	m := &p.toplayer.watchers
	w := &closeWatcher{el: el, dialog: dialog}
	if len(m.groups) < 1+m.extra {
		m.groups = append(m.groups, []*closeWatcher{w})
	} else {
		last := len(m.groups) - 1
		m.groups[last] = append(m.groups[last], w)
	}
	m.noNewGroup = false
	return w
}

// destroy takes close watcher w out of its group, reporting whether it was
// active.
func (p *Page) destroy(w *closeWatcher) bool {
	m := &p.toplayer.watchers
	for i, g := range m.groups {
		if k := slices.Index(g, w); k >= 0 {
			g = slices.Delete(g, k, k+1)
			if len(g) == 0 {
				m.groups = slices.Delete(m.groups, i, i+1)
			} else {
				m.groups[i] = g
			}
			return true
		}
	}
	return false
}

func (p *Page) watcherEnabled(w *closeWatcher) bool {
	if !w.dialog || w.script != 0 {
		return true
	}
	return p.layer(w.el).requestClose || p.closedBy(w.el) != "none"
}

// requestCloseWatcher asks close watcher w to close, firing cancel at its
// dialog, cancelable unless needHistory is set and the user has not acted
// since a cancel last stopped a close or made more groups than they
// allowed. It reports false if cancel was canceled.
func (p *Page) requestCloseWatcher(w *closeWatcher, needHistory bool) bool {
	m := &p.toplayer.watchers
	if !slices.ContainsFunc(m.groups, func(g []*closeWatcher) bool { return slices.Contains(g, w) }) ||
		!p.watcherEnabled(w) || w.cancelling {
		return true
	}
	ls := &p.toplayer
	can := !needHistory || len(m.groups) < 1+m.extra && ls.activations > ls.used
	ok := true
	if w.dialog || w.script != 0 {
		w.cancelling = true
		if w.script != 0 {
			ok = m.fire(w.script, "cancel", can)
		} else {
			ok = p.node(w.el).Dispatch(&Event{Type: "cancel", Cancelable: can, Trusted: true})
		}
		w.cancelling = false
	}
	if !ok {
		ls.used = ls.activations
		return false
	}
	if !p.destroy(w) {
		return true
	}
	if w.script != 0 {
		delete(m.scripts, w.script)
		m.fire(w.script, "close", false)
	} else if w.dialog {
		l := p.layer(w.el)
		p.closeDialog(w.el, l.closeValue, l.closeSet, p.node(l.closeSource))
	} else {
		p.hidePopover(w.el, true, true, false, Node{}, "")
	}
	return true
}

// SetCloseWatcherEvents has fire fire the cancel and close events of the
// scripts' CloseWatchers, by id, cancel reporting whether it was not
// canceled.
func (p *Page) SetCloseWatcherEvents(fire func(id int, typ string, cancelable bool) bool) {
	p.toplayer.watchers.fire = fire
}

// NewCloseWatcher establishes the close watcher of a script's
// CloseWatcher, known by the id it gives.
func (p *Page) NewCloseWatcher() int {
	m := &p.toplayer.watchers
	m.last++
	w := p.establish(0, false)
	w.script = m.last
	if m.scripts == nil {
		m.scripts = map[int]*closeWatcher{}
	}
	m.scripts[w.script] = w
	return w.script
}

// RequestCloseWatcher is CloseWatcher id's requestClose: cancel, which
// may be canceled, then close.
func (p *Page) RequestCloseWatcher(id int) {
	if w := p.toplayer.watchers.scripts[id]; w != nil {
		p.requestCloseWatcher(w, false)
	}
}

// CloseCloseWatcher is CloseWatcher id's close: close, without cancel.
func (p *Page) CloseCloseWatcher(id int) {
	m := &p.toplayer.watchers
	if w := m.scripts[id]; w != nil && p.destroy(w) {
		delete(m.scripts, id)
		m.fire(id, "close", false)
	}
}

// DestroyCloseWatcher is CloseWatcher id's destroy: it is no longer one.
func (p *Page) DestroyCloseWatcher(id int) {
	m := &p.toplayer.watchers
	if w := m.scripts[id]; w != nil {
		p.destroy(w)
		delete(m.scripts, id)
	}
}

// closeRequest runs the close watchers of the last group, as the Escape key
// does, reporting whether one was enabled.
func (p *Page) closeRequest() bool {
	m := &p.toplayer.watchers
	done := false
	if len(m.groups) > 0 {
		g := slices.Clone(m.groups[len(m.groups)-1])
		for i := len(g) - 1; i >= 0; i-- {
			if p.watcherEnabled(g[i]) {
				done = true
			}
			if !p.requestCloseWatcher(g[i], true) {
				break
			}
		}
	}
	// Chrome takes back a group it allowed only when the request reached
	// an enabled watcher.
	if done && m.extra > 0 {
		m.extra--
	}
	return done
}

// closedBy is dialog r's computed closed-by state: its closedby attribute,
// else "closerequest" shown modally and "none" otherwise.
func (p *Page) closedBy(r dom.Ref) string {
	v, _ := p.doc.Attr(r, "closedby")
	switch s := strings.ToLower(string(v)); s {
	case "any", "closerequest", "none":
		return s
	}
	if p.isModal(r) {
		return "closerequest"
	}
	return "none"
}

// ClosedBy is dialog n's closedBy: how the user can close it.
func (n Node) ClosedBy() string { return n.p.closedBy(n.ref()) }

// ReturnValue is dialog n's return value.
func (n Node) ReturnValue() string {
	if l := n.p.toplayer.byRef[n.ref()]; l != nil {
		return l.returnValue
	}
	return ""
}

// SetReturnValue sets dialog n's return value.
func (n Node) SetReturnValue(v string) { n.p.layer(n.ref()).returnValue = v }

// ShowDialog shows dialog n, not modally.
func (n Node) ShowDialog() error {
	p, r := n.p, n.ref()
	if n.HasAttr("open") {
		if !p.isModal(r) {
			return nil
		}
		return invalidState("Failed to execute 'show' on 'HTMLDialogElement': The dialog is already open as a modal dialog, and therefore cannot be opened as a non-modal dialog.")
	}
	if !n.Dispatch(&Event{Type: "beforetoggle", Cancelable: true, Trusted: true, OldState: "closed", NewState: "open"}) || n.HasAttr("open") {
		return nil
	}
	p.queueToggle(r, "closed", "open", Node{})
	n.SetAttr("open", "")
	p.dialogOpened(r)
	return nil
}

// ShowModal shows dialog n modally, from button source if not zero.
func (n Node) ShowModal(source Node) error {
	p, r := n.p, n.ref()
	if n.HasAttr("open") {
		if p.isModal(r) {
			return nil
		}
		return invalidState("Failed to execute 'showModal' on 'HTMLDialogElement': The dialog is already open as a non-modal dialog, and therefore cannot be opened as a modal dialog.")
	}
	if !p.connected(r) {
		return invalidState("Failed to execute 'showModal' on 'HTMLDialogElement': The element is not in a Document.")
	}
	if p.popoverShowing(r) {
		return invalidState("Failed to execute 'showModal' on 'HTMLDialogElement': The dialog is already open as a Popover, and therefore cannot be opened as a modal dialog.")
	}
	if !n.Dispatch(&Event{Type: "beforetoggle", Cancelable: true, Trusted: true, OldState: "closed", NewState: "open", RelatedTarget: source}) ||
		n.HasAttr("open") || !p.connected(r) || p.popoverShowing(r) {
		return nil
	}
	p.queueToggle(r, "closed", "open", source)
	n.SetAttr("open", "")
	p.addTopLayer(dom.Layered{Ref: r, Modal: true})
	p.dialogOpened(r)
	return nil
}

// dialogOpened finishes showing dialog r: it lists it, gives it a close
// watcher, hides the popovers it is not in and focuses it.
func (p *Page) dialogOpened(r dom.Ref) {
	ls := &p.toplayer
	if !slices.Contains(ls.dialogs, r) {
		ls.dialogs = append(ls.dialogs, r)
	}
	l := p.layer(r)
	if l.watcher != nil {
		p.destroy(l.watcher)
	}
	l.watcher = p.establish(r, true)
	l.prevFocus = p.Focused().ref()
	until := p.topmostPopoverAncestor(r, ls.hint, 0, false)
	if until == 0 {
		until = p.topmostPopoverAncestor(r, ls.auto, 0, false)
	}
	p.hideAllPopoversUntil(until, false, true)
	p.dialogFocus(r)
}

// CloseDialog closes dialog n, setting its return value to value if set.
func (n Node) CloseDialog(value string, set bool) { n.p.closeDialog(n.ref(), value, set, Node{}) }

func (p *Page) closeDialog(r dom.Ref, value string, set bool, source Node) {
	n := p.node(r)
	if !n.HasAttr("open") {
		return
	}
	n.Dispatch(&Event{Type: "beforetoggle", Trusted: true, OldState: "open", NewState: "closed", RelatedTarget: source})
	if !n.HasAttr("open") {
		return
	}
	p.queueToggle(r, "open", "closed", source)
	n.RemoveAttr("open")
	modal := p.isModal(r)
	if modal {
		p.removeTopLayer(r)
	}
	ls := &p.toplayer
	if i := slices.Index(ls.dialogs, r); i >= 0 {
		ls.dialogs = slices.Delete(ls.dialogs, i, i+1)
	}
	l := p.layer(r)
	if set {
		l.returnValue = value
	}
	l.closeValue, l.closeSet, l.closeSource = "", false, 0
	if l.watcher != nil {
		p.destroy(l.watcher)
		l.watcher = nil
	}
	if prev := l.prevFocus; prev != 0 {
		l.prevFocus = 0
		if modal || p.within(p.Focused().ref(), r) {
			p.restoreFocus(prev)
		}
	}
	ls.frameEvents = append(ls.frameEvents, frameEvent{r: r, e: &Event{Type: "close", Trusted: true}})
}

// RequestClose asks dialog n to close, firing cancel at it first, and
// setting its return value to value if set.
func (n Node) RequestClose(value string, set bool) {
	n.p.requestCloseDialog(n.ref(), value, set, Node{})
}

func (p *Page) requestCloseDialog(r dom.Ref, value string, set bool, source Node) {
	if !p.node(r).HasAttr("open") {
		return
	}
	l := p.layer(r)
	if l.watcher == nil {
		if p.node(r).Dispatch(&Event{Type: "cancel", Cancelable: true, Trusted: true}) {
			p.closeDialog(r, value, set, source)
		}
		return
	}
	l.requestClose = true
	l.closeValue, l.closeSet, l.closeSource = value, set, source.ref()
	p.requestCloseWatcher(l.watcher, false)
	l.requestClose = false
	l.closeValue, l.closeSet, l.closeSource = "", false, 0
}

// FrameEventsQueued reports whether events are queued for the next frame.
func (p *Page) FrameEventsQueued() bool { return len(p.toplayer.frameEvents) > 0 }

// FireFrameEvents fires the events queued for the frame being made:
// dialogs' close events, the Fullscreen API's, and the select events of
// text fields whose selection a script set.
func (p *Page) FireFrameEvents() {
	for len(p.toplayer.frameEvents) > 0 {
		evs := p.toplayer.frameEvents
		p.toplayer.frameEvents = nil
		for _, f := range evs {
			n := p.node(f.r)
			if f.orDoc && !p.connected(f.r) {
				n = p.node(p.doc.Root)
			}
			n.Dispatch(f.e)
		}
	}
}

// dialogFocus focuses dialog r, or the control in it that takes the focus:
// its first one with autofocus, else its first one the Tab key reaches.
func (p *Page) dialogFocus(r dom.Ref) {
	c := r
	if !p.node(r).HasAttr("autofocus") {
		if f := p.focusDelegate(r, true); f != 0 {
			c = f
		}
	}
	p.focusingSteps(c)
}

// popoverFocus focuses the control in popover r that has autofocus, or r
// if it has it.
func (p *Page) popoverFocus(r dom.Ref) {
	if p.doc.IsHTML(r, dom.TagDialog) {
		p.dialogFocus(r)
		return
	}
	c := r
	if !p.node(r).HasAttr("autofocus") {
		c = p.focusDelegate(r, false)
	}
	if c != 0 {
		p.focusingSteps(c)
	}
}

// focusDelegate is the element in r that takes focus for it: its first
// focusable one with autofocus, else if tabbable its first one the Tab key
// reaches.
func (p *Page) focusDelegate(r dom.Ref, tabbable bool) dom.Ref {
	d := p.doc
	for n := nextWithin(d, r, r); n != 0; n = nextWithin(d, n, r) {
		if d.IsElement(n) && d.NS(n) != dom.NSNone && css.Focusable(d, n) {
			if _, ok := d.Attr(n, "autofocus"); ok {
				return n
			}
		}
	}
	if !tabbable {
		return 0
	}
	for n := nextWithin(d, r, r); n != 0; n = nextWithin(d, n, r) {
		if d.IsElement(n) && css.Focusable(d, n) {
			if v, ok := d.Attr(n, "tabindex"); !ok || !strings.HasPrefix(strings.TrimSpace(string(v)), "-") {
				return n
			}
		}
	}
	return 0
}

// focusingSteps focuses element r if it can take focus.
func (p *Page) focusingSteps(r dom.Ref) {
	if p.doc.IsElement(r) {
		p.node(r).Focus()
	}
}

// restoreFocus focuses element r, focused before a dialog or popover
// took focus, without scrolling the viewport.
func (p *Page) restoreFocus(r dom.Ref) {
	if p.doc.IsElement(r) {
		p.node(r).FocusInPlace()
	}
}

// checkPopover reports whether r is a popover showing, or hidden for
// showing, returning the error method names if throw is set and r is not
// one or cannot be shown.
func (p *Page) checkPopover(r dom.Ref, showing, throw bool, method string) (bool, error) {
	if p.popoverType(r) == "" {
		if !throw {
			return false, nil
		}
		msg := "NotSupportedError: Failed to execute '" + method + "' on 'HTMLElement': Not supported on elements that are not popovers."
		if showing {
			msg += ` This might have been the result of the "beforetoggle" event handler changing the state of this popover.`
		}
		return false, errors.New(msg)
	}
	if p.popoverShowing(r) != showing {
		return false, nil
	}
	if !p.connected(r) {
		if throw {
			return false, invalidState("Failed to execute '" + method + "' on 'HTMLElement': Invalid on disconnected popover elements.")
		}
		return false, nil
	}
	if !showing && p.doc.IsHTML(r, dom.TagDialog) && (p.node(r).HasAttr("open") || p.isModal(r)) {
		if throw {
			return false, invalidState("Failed to execute '" + method + "' on 'HTMLElement': The dialog is already open as a dialog, and therefore cannot be opened as a popover.")
		}
		return false, nil
	}
	if l, _ := p.doc.Layer(r); !showing && l.Fullscreen {
		if throw {
			return false, invalidState("Failed to execute '" + method + "' on 'HTMLElement': This element is already in fullscreen mode, and therefore cannot be opened as a popover.")
		}
		return false, nil
	}
	return true, nil
}

// ShowPopover shows popover n, from source if not zero.
func (n Node) ShowPopover(source Node) error {
	return n.p.showPopover(n.ref(), true, source, "showPopover")
}

// HidePopover hides popover n.
func (n Node) HidePopover() error {
	return n.p.hidePopover(n.ref(), true, true, true, Node{}, "hidePopover")
}

// TogglePopover shows popover n, from source if not zero, or hides it:
// force, if not 0, says which, 1 to show and -1 to hide. It reports
// whether it shows.
func (n Node) TogglePopover(force int, source Node) (bool, error) {
	p, r := n.p, n.ref()
	var err error
	switch showing := p.popoverShowing(r); {
	case showing && force <= 0:
		err = p.hidePopover(r, true, true, true, Node{}, "togglePopover")
	case force >= 0:
		err = p.showPopover(r, true, source, "togglePopover")
	default:
		_, err = p.checkPopover(r, showing, true, "togglePopover")
	}
	return p.popoverShowing(r), err
}

func (p *Page) popoverList(hint bool) []dom.Ref {
	if hint {
		return p.toplayer.hint
	}
	return p.toplayer.auto
}

func (p *Page) showPopover(r dom.Ref, throw bool, source Node, method string) error {
	if ok, err := p.checkPopover(r, false, throw, method); !ok {
		return err
	}
	l := p.layer(r)
	nested := l.busy
	fire := !nested
	l.busy = true
	defer func() {
		if !nested {
			l.busy = false
		}
	}()
	n := p.node(r)
	if !n.Dispatch(&Event{Type: "beforetoggle", Cancelable: true, Trusted: true, OldState: "closed", NewState: "open", RelatedTarget: source}) {
		return nil
	}
	if ok, err := p.checkPopover(r, false, throw, method); !ok {
		return err
	}
	ls := &p.toplayer
	orig := p.popoverType(r)
	switch orig {
	case "auto":
		p.closePopoverList(true, false, fire)
		p.hideAllPopoversUntil(p.topmostPopoverAncestor(r, ls.auto, source.ref(), true), false, fire)
	case "hint":
		if a := p.topmostPopoverAncestor(r, ls.hint, source.ref(), true); a != 0 {
			p.hidePopoverStackUntil(a, true, false, fire)
		} else {
			p.closePopoverList(true, false, fire)
		}
	}
	if orig == "auto" || orig == "hint" {
		if p.popoverType(r) != orig {
			if throw {
				return invalidState("Failed to execute '" + method + "' on 'HTMLElement': The popover attribute was changed while hiding other popovers.")
			}
			return nil
		}
		if ok, err := p.checkPopover(r, false, throw, method); !ok {
			return err
		}
	}
	restore := len(ls.auto) == 0 && len(ls.hint) == 0
	switch orig {
	case "auto":
		ls.auto = append(ls.auto, r)
	case "hint":
		ls.hint = append(ls.hint, r)
	}
	l.mode = orig
	if orig != "manual" {
		l.watcher = p.establish(r, false)
	}
	l.prevFocus = 0
	focused := p.Focused().ref()
	p.addTopLayer(dom.Layered{Ref: r, Popover: true})
	l.invoker = source.ref()
	p.popoverFocus(r)
	if restore && p.popoverType(r) != "" {
		l.prevFocus = focused
	}
	p.queueToggle(r, "closed", "open", source)
	return nil
}

func (p *Page) hidePopover(r dom.Ref, focusPrev, fire, throw bool, source Node, method string) error {
	if ok, err := p.checkPopover(r, true, throw, method); !ok {
		return err
	}
	l := p.layer(r)
	nested := l.busy
	l.busy = true
	defer func() {
		if !nested {
			l.busy = false
		}
	}()
	if nested {
		fire = false
	}
	ls := &p.toplayer
	if l.mode == "auto" || l.mode == "hint" {
		p.hideAllPopoversUntil(r, focusPrev, fire)
		if ok, err := p.checkPopover(r, true, throw, method); !ok {
			return err
		}
	}
	top := len(ls.auto) > 0 && ls.auto[len(ls.auto)-1] == r
	l.invoker = 0
	if fire {
		p.node(r).Dispatch(&Event{Type: "beforetoggle", Trusted: true, OldState: "open", NewState: "closed", RelatedTarget: source})
		if top && (len(ls.auto) == 0 || ls.auto[len(ls.auto)-1] != r) {
			p.hideAllPopoversUntil(r, focusPrev, false)
		}
		if ok, err := p.checkPopover(r, true, throw, method); !ok {
			return err
		}
	}
	p.unshow(r)
	if fire {
		p.queueToggle(r, "open", "closed", source)
	}
	if prev := l.prevFocus; prev != 0 {
		l.prevFocus = 0
		if focusPrev && p.within(p.Focused().ref(), r) {
			p.restoreFocus(prev)
		}
	}
	return nil
}

// unshow takes popover r out of the top layer and the lists of showing
// popovers, and drops its close watcher.
func (p *Page) unshow(r dom.Ref) {
	ls := &p.toplayer
	p.removeTopLayer(r)
	ls.auto = slices.DeleteFunc(ls.auto, func(x dom.Ref) bool { return x == r })
	ls.hint = slices.DeleteFunc(ls.hint, func(x dom.Ref) bool { return x == r })
	if l := ls.byRef[r]; l != nil {
		l.mode = ""
		if l.watcher != nil {
			p.destroy(l.watcher)
			l.watcher = nil
		}
	}
}

// closePopoverList hides the showing hint popovers, or auto ones, from the
// last shown.
func (p *Page) closePopoverList(hint, focusPrev, fire bool) {
	for {
		l := p.popoverList(hint)
		if len(l) == 0 {
			return
		}
		top := l[len(l)-1]
		p.hidePopover(top, focusPrev, fire, false, Node{}, "")
		if l := p.popoverList(hint); len(l) > 0 && l[len(l)-1] == top {
			p.unshow(top)
		}
	}
}

// hideAllPopoversUntil hides the showing popovers above popover end, or
// with end 0 all of them.
func (p *Page) hideAllPopoversUntil(end dom.Ref, focusPrev, fire bool) {
	ls := &p.toplayer
	if end == 0 {
		p.closePopoverList(true, focusPrev, fire)
		p.closePopoverList(false, focusPrev, fire)
		return
	}
	if !p.popoverShowing(end) {
		return
	}
	if slices.Contains(ls.hint, end) {
		p.hidePopoverStackUntil(end, true, focusPrev, fire)
		return
	}
	p.closePopoverList(true, focusPrev, fire)
	if slices.Contains(ls.auto, end) {
		p.hidePopoverStackUntil(end, false, focusPrev, fire)
	}
}

// hidePopoverStackUntil hides the popovers of a list above end in it, or all
// of them if end is not in it.
func (p *Page) hidePopoverStackUntil(end dom.Ref, hint, focusPrev, fire bool) {
	for {
		var last dom.Ref
		found := false
		for _, x := range p.popoverList(hint) {
			if x == end {
				found = true
			} else if found {
				last = x
				break
			}
		}
		if !found {
			p.closePopoverList(hint, focusPrev, fire)
			return
		}
		for last != 0 && p.popoverShowing(last) && len(p.popoverList(hint)) > 0 {
			l := p.popoverList(hint)
			top := l[len(l)-1]
			p.hidePopover(top, focusPrev, fire, false, Node{}, "")
			if l := p.popoverList(hint); len(l) > 0 && l[len(l)-1] == top {
				p.unshow(top)
			}
		}
		l := p.popoverList(hint)
		if !slices.Contains(l, end) || l[len(l)-1] == end {
			return
		}
		fire = false
	}
}

// topmostPopoverAncestor is the popover of list that r, shown from invoker,
// is nested in, by the tree or by its invoker: the last of those shown.
func (p *Page) topmostPopoverAncestor(r dom.Ref, list []dom.Ref, invoker dom.Ref, isPopover bool) dom.Ref {
	pos := func(x dom.Ref) int {
		if i := slices.Index(list, x); i >= 0 {
			return i
		}
		if isPopover && x == r {
			return len(list)
		}
		return -1
	}
	var top dom.Ref
	check := func(c dom.Ref) {
		if c == 0 {
			return
		}
		var a dom.Ref
		for ok := false; !ok; {
			a = p.nearestOpenPopover(c)
			if a == 0 || pos(a) < 0 {
				return
			}
			ok = !isPopover || p.popoverType(r) == "hint" || p.popoverType(a) == "auto"
			if !ok {
				c = p.flatParent(a)
			}
		}
		if top == 0 || pos(top) < pos(a) {
			top = a
		}
	}
	check(p.flatParent(r))
	check(invoker)
	return top
}

// nearestOpenPopover is the showing auto or hint popover r is in, or is.
func (p *Page) nearestOpenPopover(r dom.Ref) dom.Ref {
	for c := r; c != 0; c = p.flatParent(c) {
		if t := p.popoverType(c); (t == "auto" || t == "hint") && p.popoverShowing(c) {
			return c
		}
	}
	return 0
}

// stackPosition is popover r's place among the showing auto and hint
// popovers, from 1, or 0.
func (p *Page) stackPosition(r dom.Ref) int {
	ls := &p.toplayer
	if i := slices.Index(ls.hint, r); i >= 0 {
		return i + len(ls.auto) + 1
	}
	if i := slices.Index(ls.auto, r); i >= 0 {
		return i + 1
	}
	return 0
}

// lightDismiss closes the popovers and the dialog that a press of the
// main button outside them closes, as the press at t goes down, or up.
func (p *Page) lightDismiss(t Node, x, y float64, up bool) {
	ls := &p.toplayer
	r := t.ref()
	if len(ls.auto)+len(ls.hint) > 0 {
		a := p.nearestOpenPopover(r)
		var target dom.Ref
		for c := r; c != 0 && target == 0; c = p.flatParent(c) {
			for _, attr := range []string{"popovertarget", "commandfor"} {
				if el := p.invokerTarget(c, attr); el != 0 {
					if ty := p.popoverType(el); (ty == "auto" || ty == "hint") && p.popoverShowing(el) {
						target = el
						break
					}
				}
			}
		}
		if p.stackPosition(target) >= p.stackPosition(a) {
			a = target
		}
		if !up {
			ls.popoverDown = a
		} else {
			same := a == ls.popoverDown
			ls.popoverDown = 0
			if same {
				p.hideAllPopoversUntil(a, false, true)
			}
		}
	}
	if len(ls.dialogs) > 0 {
		var a dom.Ref
		if !(p.doc.IsHTML(r, dom.TagDialog) && p.node(r).HasAttr("open") && p.isModal(r) && !t.borderBoxHas(x, y)) {
			for c := r; c != 0; c = p.flatParent(c) {
				if p.doc.IsHTML(c, dom.TagDialog) && p.node(c).HasAttr("open") {
					a = c
					break
				}
			}
		}
		if !up {
			ls.dialogDown = a
			return
		}
		same := a == ls.dialogDown
		ls.dialogDown = 0
		if !same || len(ls.dialogs) == 0 {
			return
		}
		top := ls.dialogs[len(ls.dialogs)-1]
		if top == a || p.closedBy(top) != "any" {
			return
		}
		if w := p.layer(top).watcher; w != nil {
			p.requestCloseWatcher(w, false)
		}
	}
}

// borderBoxHas reports whether point (x, y) is in element n's border box.
func (n Node) borderBoxHas(x, y float64) bool {
	bx, by, w, h, ok := n.Bounds()
	if !ok {
		return false
	}
	sx, sy := n.p.ScrollPosition()
	x, y = x+sx, y+sy
	return x >= bx && x < bx+w && y >= by && y < by+h
}

// isButton reports whether n is a button: a button element, or an input
// that is a button.
func (n Node) isButton() bool {
	d := n.p.doc
	if d.IsHTML(n.ref(), dom.TagButton) {
		return true
	}
	if d.IsHTML(n.ref(), dom.TagInput) {
		switch n.InputType() {
		case "submit", "reset", "button", "image":
			return true
		}
	}
	return false
}

// invokerTarget is the element button r names by attr, popovertarget or
// commandfor, if it is a button that can invoke it: not disabled, nor a
// submit button of a form, and of popovertarget a popover.
func (p *Page) invokerTarget(r dom.Ref, attr string) dom.Ref {
	d := p.doc
	if !d.IsElement(r) {
		return 0
	}
	b := p.node(r)
	if attr == "commandfor" && !d.IsHTML(r, dom.TagButton) || !b.isButton() || css.Disabled(d, r) {
		return 0
	}
	if attr == "popovertarget" && b.IsSubmitButton() && !b.FormOwner().IsZero() {
		return 0
	}
	el := b.AttrElement(attr).ref()
	if attr == "popovertarget" && p.popoverType(el) == "" {
		return 0
	}
	return el
}

// AttrElement is the element n's attribute attr names by id in its tree,
// or that a script set it to, if that is in its tree or one around it.
func (n Node) AttrElement(attr string) Node {
	if n.Type() != ElementNode {
		return Node{}
	}
	p, r := n.p, n.ref()
	if el, ok := p.toplayer.explicit[attrElement{r, attr}]; ok {
		if el != 0 && p.inTreeAround(el, r) {
			return p.node(el)
		}
		return Node{}
	}
	id, ok := n.Attr(attr)
	if !ok || id == "" {
		return Node{}
	}
	return p.node(p.byIDInTree(r, id))
}

// AttrElements is the elements n's attribute attr names by their ids in
// its tree, or that a script set it to, those in its tree or one around
// it, and false if it has neither.
func (n Node) AttrElements(attr string) ([]Node, bool) {
	if n.Type() != ElementNode {
		return nil, false
	}
	p, r := n.p, n.ref()
	var out []Node
	if els, ok := p.toplayer.explicitLists[attrElement{r, attr}]; ok {
		for _, el := range els {
			if p.inTreeAround(el, r) {
				out = append(out, p.node(el))
			}
		}
		return out, true
	}
	ids, ok := n.Attr(attr)
	if !ok {
		return nil, false
	}
	for _, id := range strings.Fields(ids) {
		if el := p.byIDInTree(r, id); el != 0 {
			out = append(out, p.node(el))
		}
	}
	return out, true
}

// byIDInTree is the first element of id in the tree of r, a document or
// shadow tree, 0 if none or if r is in neither.
func (p *Page) byIDInTree(r dom.Ref, id string) dom.Ref {
	root := r
	for up := p.doc.Parent(root); up != 0; up = p.doc.Parent(up) {
		root = up
	}
	if root == p.doc.Root {
		return p.ElementByID(id).ref()
	}
	if p.doc.ShadowHost(root) == 0 {
		return 0
	}
	d := p.doc
	for c := nextWithin(d, root, root); c != 0; c = nextWithin(d, c, root) {
		if d.IsElement(c) {
			if v, ok := d.Attr(c, "id"); ok && string(v) == id {
				return c
			}
		}
	}
	return 0
}

// inTreeAround reports whether el is in the tree of r or of one of the
// shadow hosts around r.
func (p *Page) inTreeAround(el, r dom.Ref) bool {
	root := func(x dom.Ref) dom.Ref {
		for up := p.doc.Parent(x); up != 0; up = p.doc.Parent(up) {
			x = up
		}
		return x
	}
	want := root(el)
	for t := root(r); t != 0; t = root(p.doc.ShadowHost(t)) {
		if t == want {
			return true
		}
		if p.doc.ShadowHost(t) == 0 {
			break
		}
	}
	return false
}

// SetAttrElement sets element n's attribute attr to name el, as a script
// setting popoverTargetElement, commandForElement or an ARIA relationship
// does: empty, or removed for the zero Node.
func (n Node) SetAttrElement(attr string, el Node) {
	if n.Type() != ElementNode {
		return
	}
	p := n.p
	if el.IsZero() {
		n.RemoveAttr(attr)
		return
	}
	n.SetAttr(attr, "")
	if p.toplayer.explicit == nil {
		p.toplayer.explicit = map[attrElement]dom.Ref{}
	}
	p.toplayer.explicit[attrElement{n.ref(), attr}] = el.ref()
}

// SetAttrElements sets element n's attribute attr to name els, as a script
// setting a list of ARIA relationships does: empty, or removed if not
// set.
func (n Node) SetAttrElements(attr string, els []Node, set bool) {
	if n.Type() != ElementNode {
		return
	}
	p := n.p
	if !set {
		n.RemoveAttr(attr)
		return
	}
	n.SetAttr(attr, "")
	if p.toplayer.explicitLists == nil {
		p.toplayer.explicitLists = map[attrElement][]dom.Ref{}
	}
	refs := make([]dom.Ref, len(els))
	for i, el := range els {
		refs[i] = el.ref()
	}
	p.toplayer.explicitLists[attrElement{n.ref(), attr}] = refs
}

// layerAttr runs as element r's attribute name changes, popover from state
// old: a script's element for it is dropped, and a popover showing whose
// state changes is hidden.
func (p *Page) layerAttr(r dom.Ref, name, old string) {
	delete(p.toplayer.explicit, attrElement{r, name})
	delete(p.toplayer.explicitLists, attrElement{r, name})
	switch name {
	case "popover":
		if now := p.popoverType(r); now != old && p.popoverShowing(r) {
			if now == "" {
				p.toplayer.forced = r
				defer func() { p.toplayer.forced = 0 }()
			}
			p.hidePopover(r, true, true, false, Node{}, "")
		}
	}
}

// buttonActivated runs the command of button b, clicked at t, on the
// element its commandfor names, or shows or hides the popover its
// popovertarget names. It reports whether b had either to run.
func (p *Page) buttonActivated(b, t Node) bool {
	r := b.ref()
	if css.Disabled(p.doc, r) {
		return false
	}
	if p.doc.IsHTML(r, dom.TagButton) && !b.FormOwner().IsZero() {
		if v, _ := b.Attr("type"); !slices.Contains([]string{"submit", "reset", "button"}, strings.ToLower(strings.TrimSpace(v))) {
			return true
		}
	}
	if target := p.invokerTarget(r, "commandfor"); target != 0 {
		p.runCommand(b, target)
		return true
	}
	pop := p.invokerTarget(r, "popovertarget")
	if pop == 0 {
		return false
	}
	if p.within(t.ref(), pop) && pop != r && p.within(pop, r) {
		return true
	}
	action := PopoverTargetAction(b)
	showing := p.popoverShowing(pop)
	switch {
	case action == "show" && showing, action == "hide" && !showing:
	case showing:
		p.hidePopover(pop, true, true, false, b, "")
	default:
		if ok, _ := p.checkPopover(pop, false, false, ""); ok {
			p.showPopover(pop, false, b, "")
		}
	}
	return true
}

// PopoverTargetAction is what button b's popovertargetaction says it does
// to its popover: "toggle", "show" or "hide".
func PopoverTargetAction(b Node) string {
	v, _ := b.Attr("popovertargetaction")
	switch v = strings.ToLower(v); v {
	case "show", "hide":
		return v
	}
	return "toggle"
}

// Command is button b's command, as its command attribute names it: one
// of those HTML defines, lower-cased, one starting with "--", or "".
func Command(b Node) string {
	v, _ := b.Attr("command")
	if strings.HasPrefix(v, "--") {
		return v
	}
	switch l := strings.ToLower(v); l {
	case "toggle-popover", "show-popover", "hide-popover", "close", "request-close", "show-modal":
		return l
	}
	return ""
}

// runCommand fires a command event from button b at target with b's
// command and, unless it is canceled, runs it.
func (p *Page) runCommand(b Node, target dom.Ref) {
	cmd := Command(b)
	if cmd == "" {
		return
	}
	custom := strings.HasPrefix(cmd, "--")
	dialog := p.doc.IsHTML(target, dom.TagDialog)
	if p.popoverType(target) == "" && !custom && !(dialog && (cmd == "close" || cmd == "request-close" || cmd == "show-modal")) {
		return
	}
	t := p.node(target)
	if !t.Dispatch(&Event{Type: "command", Cancelable: true, Trusted: true, RelatedTarget: b, Name: cmd}) || !p.connected(target) || custom {
		return
	}
	switch cmd {
	case "hide-popover":
		if ok, _ := p.checkPopover(target, true, false, ""); ok {
			p.hidePopover(target, true, true, false, b, "")
		}
	case "toggle-popover":
		if ok, _ := p.checkPopover(target, false, false, ""); ok {
			p.showPopover(target, false, b, "")
		} else if ok, _ := p.checkPopover(target, true, false, ""); ok {
			p.hidePopover(target, true, true, false, b, "")
		}
	case "show-popover":
		if ok, _ := p.checkPopover(target, false, false, ""); ok {
			p.showPopover(target, false, b, "")
		}
	default:
		if !dialog || p.popoverShowing(target) {
			return
		}
		value, set := b.Attr("value")
		open := t.HasAttr("open")
		switch {
		case cmd == "close" && open:
			p.closeDialog(target, value, set, b)
		case cmd == "request-close" && open:
			p.requestCloseDialog(target, value, set, b)
		case cmd == "show-modal" && !open:
			t.ShowModal(b)
		}
	}
}

// layersLeaving runs as the subtree at c leaves the tree: the popovers in
// it are hidden without events, and its dialogs lose their close watchers
// and leave the top layer.
func (p *Page) layersLeaving(c dom.Ref) {
	p.fullscreenLeaving(c)
	ls := &p.toplayer
	if len(p.doc.TopLayer) == 0 && len(ls.dialogs) == 0 {
		return
	}
	for _, l := range slices.Clone(p.doc.TopLayer) {
		if l.Popover && p.within(l.Ref, c) && p.popoverShowing(l.Ref) {
			p.hidePopover(l.Ref, false, false, false, Node{}, "")
			if p.popoverShowing(l.Ref) {
				p.unshow(l.Ref)
			}
		}
	}
	for _, r := range slices.Clone(ls.dialogs) {
		if !p.within(r, c) {
			continue
		}
		if l := ls.byRef[r]; l != nil && l.watcher != nil {
			p.destroy(l.watcher)
			l.watcher = nil
		}
		ls.dialogs = slices.DeleteFunc(ls.dialogs, func(x dom.Ref) bool { return x == r })
	}
	for _, l := range slices.Clone(p.doc.TopLayer) {
		if l.Modal && p.within(l.Ref, c) {
			p.removeTopLayer(l.Ref)
		}
	}
}

// submitDialog closes the dialog form f is in, as a form whose method is
// dialog submits, with the value of its submitter s if it has one.
func (p *Page) submitDialog(f, s Node) {
	var d dom.Ref
	for c := f.ref(); c != 0; c = p.doc.Parent(c) {
		if p.doc.IsHTML(c, dom.TagDialog) {
			d = c
			break
		}
	}
	if d == 0 {
		return
	}
	value, set := "", false
	if !s.IsZero() && !p.doc.IsHTML(s.ref(), dom.TagForm) {
		value, set = s.Attr("value")
	}
	p.closeDialog(d, value, set, Node{})
}

// forwardLayers moves the refs of the dialog and popover state to where
// compaction moved their nodes, dropping those of nodes it freed.
func (p *Page) forwardLayers(fwd func(dom.Ref) dom.Ref) {
	ls := &p.toplayer
	list := func(rs []dom.Ref) []dom.Ref {
		out := rs[:0]
		for _, r := range rs {
			if r = fwd(r); r != 0 {
				out = append(out, r)
			}
		}
		return out
	}
	ls.auto, ls.hint, ls.dialogs = list(ls.auto), list(ls.hint), list(ls.dialogs)
	ls.popoverDown, ls.dialogDown, ls.forced = fwd(ls.popoverDown), fwd(ls.dialogDown), fwd(ls.forced)
	if len(ls.byRef) > 0 {
		byRef := make(map[dom.Ref]*layered, len(ls.byRef))
		for r, l := range ls.byRef {
			if r = fwd(r); r != 0 {
				l.closeSource, l.invoker, l.prevFocus = fwd(l.closeSource), fwd(l.invoker), fwd(l.prevFocus)
				byRef[r] = l
			}
		}
		ls.byRef = byRef
	}
	for _, g := range ls.watchers.groups {
		for _, w := range g {
			w.el = fwd(w.el)
		}
	}
	if len(ls.explicit) > 0 {
		explicit := make(map[attrElement]dom.Ref, len(ls.explicit))
		for k, el := range ls.explicit {
			if k.el = fwd(k.el); k.el != 0 {
				explicit[k] = fwd(el)
			}
		}
		ls.explicit = explicit
	}
	for i := range ls.frameEvents {
		ls.frameEvents[i].r = fwd(ls.frameEvents[i].r)
	}
}
