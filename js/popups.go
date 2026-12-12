package js

import (
	"slices"
	"strings"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// A browser that shows more than one page lets a page's script open a new
// top-level window, a popup, as window.open, and a link or form whose
// target no window has, do. The popup and the window that opened it, its
// opener, are then in one browsing context group: they find each other's
// tabs by name, post each other messages, navigate and close each other.
// Each tab runs on its own goroutine, so a window of another tab is, here,
// a proxy that only takes messages, as one of another origin is.

// TabHost is what a host that shows more than one page does for the
// scripts of its tabs. Its funcs may be called on any goroutine.
type TabHost struct {
	// Open shows t, a new tab a script of another opened, and has it go
	// where l says, or stay on about:blank for an empty URL.
	Open func(t *Tab, l TabLoad)
	// Navigate has the tab go where l says.
	Navigate func(l TabLoad)
	// Close closes the tab.
	Close func()
}

// TabLoad is where a window of another tab sends a tab: to URL, from the
// document at Referrer by referrer policy Policy, posting Body of content
// type Type if Type is not empty.
type TabLoad struct {
	URL, Referrer, Policy string
	Type                  string
	Body                  []byte
}

// tabWindow is what a Tab has of its top-level window.
type tabWindow struct {
	group *tabGroup
	host  TabHost
	// name is the window's name, opener the window that opened it, if
	// it has one, openedBy its tab even without, and opened whether a
	// script did, which may then close it.
	name     string
	opener   winRef
	openedBy *Tab
	opened   bool
	closed   bool
	// shown is the runtime of the document the tab shows, nil before
	// it shows one.
	shown *Runtime
}

// A tabGroup is a browsing context group: a tab and the popups it, or
// they, opened with an opener.
type tabGroup struct {
	mu   sync.Mutex
	tabs []*Tab
}

// winRef is a window of a tab: its top-level window for grp nil, else
// window win of group grp, a frame's, while the tab shows grp's page.
type winRef struct {
	tab *Tab
	grp *group
	win int
}

// SetHost has the tab's scripts ask h for what TabHost does.
func (t *Tab) SetHost(h TabHost) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.host = h
}

// Show has the tab's top-level window be r's, which the host shows.
func (t *Tab) Show(r *Runtime) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.shown = r
}

// End marks the tab closed, as its host closes it: the proxies of its
// window report it closed, and its group no longer finds it by name.
func (t *Tab) End() {
	t.mu.Lock()
	t.closed = true
	g := t.group
	t.mu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tabs = slices.DeleteFunc(g.tabs, func(x *Tab) bool { return x == t })
}

// Opener is the tab whose script opened this one, nil if none did.
func (t *Tab) Opener() *Tab {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.openedBy
}

// Name is the name of the tab's top-level window.
func (t *Tab) Name() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.name
}

func (t *Tab) state() (shown *Runtime, closed bool, host TabHost) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shown, t.closed, t.host
}

// named is the tab of the group whose window has name, nil if none has.
func (g *tabGroup) named(name string) *Tab {
	g.mu.Lock()
	tabs := slices.Clone(g.tabs)
	g.mu.Unlock()
	for _, t := range tabs {
		t.mu.Lock()
		ok := !t.closed && t.name == name
		t.mu.Unlock()
		if ok {
			return t
		}
	}
	return nil
}

// popup makes a tab for a window this tab's window from opens, named
// name, with no opener if noopener, which is then in a group of its own,
// its sessionStorage a copy of this tab's if not.
func (t *Tab) popup(name string, from winRef, noopener bool) *Tab {
	n := &Tab{session: map[string]*Storage{}}
	n.name, n.opened, n.openedBy = name, true, t
	if noopener {
		n.group = &tabGroup{tabs: []*Tab{n}}
		return n
	}
	n.opener = from
	t.mu.Lock()
	for o, s := range t.session {
		n.session[o] = s.clone()
	}
	n.group = t.group
	t.mu.Unlock()
	n.group.mu.Lock()
	n.group.tabs = append(n.group.tabs, n)
	n.group.mu.Unlock()
	return n
}

// clone is a copy of the area.
func (s *Storage) clone() *Storage {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := NewStorage()
	c.keys, c.size = slices.Clone(s.keys), s.size
	for k, v := range s.vals {
		c.vals[k] = v
	}
	return c
}

// close closes the tab as a script asks, if a script opened it: its
// window is closed from now on, and the host closes it.
func (t *Tab) close() {
	t.mu.Lock()
	if t.closed || !t.opened {
		t.mu.Unlock()
		return
	}
	host := t.host
	t.mu.Unlock()
	t.End()
	if host.Close != nil {
		host.Close()
	}
}

// ref is the window of this runtime as another tab's scripts have it.
func (r *Runtime) ref() winRef {
	if r.parent == nil {
		return winRef{tab: r.opt.Tab}
	}
	return winRef{tab: r.opt.Tab, grp: r.grp, win: r.win}
}

// remoteID is the id the windows of this runtime's group have for window
// w of another tab, or of this one.
func (r *Runtime) remoteID(w winRef) int {
	if w.tab == r.opt.Tab {
		switch w.grp {
		case nil:
			return r.grp.topWin(r.win)
		case r.grp:
			return w.win
		}
	}
	if id, ok := r.grp.remoteIDs[w]; ok {
		return id
	}
	id := r.grp.id()
	if r.grp.remotes == nil {
		r.grp.remotes, r.grp.remoteIDs = map[int]winRef{}, map[winRef]int{}
	}
	r.grp.remotes[id], r.grp.remoteIDs[w] = w, id
	return id
}

// openerID is the id here of the opener of tab t's window, 0 for none.
func (r *Runtime) openerID(t *Tab) int {
	t.mu.Lock()
	o := t.opener
	t.mu.Unlock()
	if o.tab == nil {
		return 0
	}
	return r.remoteID(o)
}

// remoteOpen reports whether window w of another tab is still open: its
// tab is, and shows the page of the frame w is of.
func remoteOpen(w winRef) bool {
	shown, closed, _ := w.tab.state()
	return !closed && (w.grp == nil || shown != nil && shown.grp == w.grp)
}

// openWindow opens u, an absolute URL or empty for about:blank, in the
// window named name, as window.open does: a frame of the page, or the
// top-level window of a tab of this one's group, that has the name, or a
// new one, a popup, for _blank or a name none has. It is the id of the
// window, 0 for none: for a popup opened with noopener, and when there is
// no tab to open.
func (r *Runtime) openWindow(u, name string, noopener, noreferrer bool) int {
	policy := r.page.ReferrerPolicy()
	if noreferrer {
		policy, noopener = "no-referrer", true
	}
	if !strings.EqualFold(name, "_blank") {
		if n, ok := r.top().frameNamed(name); ok {
			if u != "" {
				r.goWindow(n, u, policy)
			}
			if n.rt != nil {
				return n.rt.win
			}
			return n.parent.frameWindowOf(n.el)
		}
	}
	if t := r.namedTab(name); t != nil {
		if u != "" {
			r.loadTab(t, TabLoad{URL: u, Policy: policy})
		}
		if noopener {
			return 0
		}
		return r.remoteID(winRef{tab: t})
	}
	t := r.openTab(name, TabLoad{URL: u, Policy: policy}, noopener)
	if t == nil || noopener {
		return 0
	}
	return r.remoteID(winRef{tab: t})
}

// namedTab is the tab of this one's group whose window has name, nil for
// none and for _blank.
func (r *Runtime) namedTab(name string) *Tab {
	if name == "" || strings.EqualFold(name, "_blank") {
		return nil
	}
	return r.opt.Tab.group.named(name)
}

// canOpen reports whether the host opens popups.
func (r *Runtime) canOpen() bool {
	_, _, host := r.opt.Tab.state()
	return host.Open != nil
}

// openTab opens a popup named name, "" for _blank, that goes where l
// says from this window's document, nil if the host opens none.
func (r *Runtime) openTab(name string, l TabLoad, noopener bool) *Tab {
	_, _, host := r.opt.Tab.state()
	if host.Open == nil {
		return nil
	}
	if strings.EqualFold(name, "_blank") {
		name = ""
	}
	t := r.opt.Tab.popup(name, r.ref(), noopener)
	l.Referrer = r.page.URL()
	host.Open(t, l)
	return t
}

// loadTab has tab t go where l says from this window's document.
func (r *Runtime) loadTab(t *Tab, l TabLoad) {
	_, closed, host := t.state()
	if closed || host.Navigate == nil {
		return
	}
	l.Referrer = r.page.URL()
	host.Navigate(l)
}

// goWindow navigates window n of this one's page to u.
func (r *Runtime) goWindow(n navigable, u, policy string) {
	if n.rt == nil {
		n.parent.navigateFrame(n.el, u, nil, policy)
		return
	}
	was := n.rt.navPolicy
	n.rt.navPolicy = policy
	n.rt.call(n.rt.goTo, n.rt.val(u), n.rt.val(nil))
	n.rt.navPolicy = was
}

// postRemote posts v to window w of another tab, as postMessage does: on
// that tab's goroutine, from the window there that is this one.
func (r *Runtime) postRemote(w winRef, v wjs.Value, target string, buffers, move wjs.Value) error {
	data, abs, err := r.serialize(v, buffers)
	if err != nil {
		return err
	}
	if !move.IsUndefined() {
		ends, err := move.Call(wjs.Value{})
		if err != nil {
			return err
		}
		var ports []int
		if err := r.vm.ExportTo(ends, &ports); err != nil {
			return err
		}
		for _, p := range ports {
			r.closePort(p)
		}
	}
	moved := make([][]byte, len(abs))
	for i, ab := range abs {
		b, _ := r.vm.Bytes(ab)
		moved[i] = slices.Clone(b)
	}
	shown, closed, _ := w.tab.state()
	if closed || shown == nil {
		return nil
	}
	from, origin := r.ref(), r.origin()
	shown.toMail(func() {
		to := shown
		if w.grp != nil {
			if shown.grp != w.grp || w.grp.wins[w.win] == nil {
				return
			}
			to = w.grp.wins[w.win]
		}
		to.inbox = append(to.inbox, delivery{kind: toGlobal, to: to.remoteID(from), data: data, buffers: moved, origin: origin, target: target})
	})
	return nil
}

// popupHost adds to web.js's host what windows do with the windows of
// other tabs.
func (r *Runtime) popupHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	set("openWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(r.openWindow(c.Argument(0).String(), c.Argument(1).String(), c.Argument(2).ToBoolean(), c.Argument(3).ToBoolean())), nil
	})
	set("opener", func(wjs.FunctionCall) (wjs.Value, error) {
		if r.parent != nil {
			return r.val(0), nil
		}
		return r.val(r.openerID(r.opt.Tab)), nil
	})
	set("tabName", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.opt.Tab.Name()), nil })
	set("setTabName", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.opt.Tab.mu.Lock()
		r.opt.Tab.name = c.Argument(0).String()
		r.opt.Tab.mu.Unlock()
		return undef, nil
	})
	// navigateWindow navigates window 0 to URL 1, as setting its location
	// does.
	set("navigateWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, err := c.Argument(0).ToNumber()
		if err != nil {
			return undef, err
		}
		id, u := int(f), c.Argument(1).String()
		if w, ok := r.grp.remotes[id]; ok {
			if w.grp == nil {
				r.loadTab(w.tab, TabLoad{URL: u, Policy: r.page.ReferrerPolicy()})
			}
			return undef, nil
		}
		if rt := r.grp.wins[id]; rt != nil {
			r.goWindow(navigable{rt: rt}, u, r.page.ReferrerPolicy())
		}
		return undef, nil
	})
	// closeWindow closes window 0, as its close does: a top-level window a
	// script opened.
	set("closeWindow", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, err := c.Argument(0).ToNumber()
		if err != nil {
			return undef, err
		}
		id := int(f)
		if w, ok := r.grp.remotes[id]; ok {
			if w.grp == nil {
				w.tab.close()
			}
			return undef, nil
		}
		if id == r.win && r.parent == nil {
			r.opt.Tab.mu.Lock()
			opened := r.opt.Tab.opened
			r.opt.Tab.mu.Unlock()
			if !opened {
				if r.opt.Console != nil {
					r.opt.Console("warn", "Scripts may close only the windows that were opened by them.")
				}
				return undef, nil
			}
			r.opt.Tab.close()
		}
		return undef, nil
	})
}
