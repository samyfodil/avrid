package window

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// An sniTray is a StatusNotifierItem: an object on the session's bus
// that the desktop's panel, the StatusNotifierWatcher it registers with
// hosting it, shows, its menu one of com.canonical.dbusmenu.
type sniTray struct {
	t    *Tray
	c    *dbusConn
	name string
	// ready is closed once c is set, which handle waits for.
	ready chan struct{}

	mu       sync.Mutex
	icon     *image.NRGBA
	tooltip  string
	items    []MenuItem
	revision uint32
	click    bool
}

const (
	sniPath    = "/StatusNotifierItem"
	sniIface   = "org.kde.StatusNotifierItem"
	menuPath   = "/MenuBar"
	menuIface  = "com.canonical.dbusmenu"
	propsIface = "org.freedesktop.DBus.Properties"
	watcher    = "org.kde.StatusNotifierWatcher"
)

var sniCount atomic.Int32

func newTray(t *Tray, opt TrayOptions, icon *image.NRGBA) (trayBackend, error) {
	s := &sniTray{t: t, icon: sniIcon(icon), tooltip: opt.Tooltip, items: opt.Menu, revision: 1, click: opt.OnClick != nil,
		ready: make(chan struct{})}
	c, err := dialSessionBus(s.handle)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	s.c = c
	close(s.ready)
	s.name = fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), sniCount.Add(1))
	if _, err := c.call(busName, busPath, busIface, "RequestName", "su", s.name, uint32(4)); err != nil {
		c.close()
		return nil, err
	}
	// The watcher starting again, as the panel does, forgets the items:
	// they register again.
	rule := "type='signal',sender='org.freedesktop.DBus',interface='org.freedesktop.DBus',member='NameOwnerChanged',arg0='" + watcher + "'"
	if _, err := c.call(busName, busPath, busIface, "AddMatch", "s", rule); err != nil {
		c.close()
		return nil, err
	}
	if err := s.register(); err != nil {
		c.close()
		return nil, fmt.Errorf("%w: no StatusNotifierWatcher: %v", ErrUnsupported, err)
	}
	return s, nil
}

func (s *sniTray) register() error {
	_, err := s.c.call(watcher, "/StatusNotifierWatcher", watcher, "RegisterStatusNotifierItem", "s", s.name)
	return err
}

// sniIcon is img no bigger than 128×128 px.
func sniIcon(img *image.NRGBA) *image.NRGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if m := max(w, h); m > 128 {
		w, h = max(w*128/m, 1), max(h*128/m, 1)
	}
	return scaleIcon(img, w, h)
}

func (s *sniTray) setIcon(img *image.NRGBA) error {
	s.mu.Lock()
	s.icon = sniIcon(img)
	s.mu.Unlock()
	return s.c.signal(sniPath, sniIface, "NewIcon", "")
}

func (s *sniTray) setTooltip(text string) error {
	s.mu.Lock()
	s.tooltip = text
	s.mu.Unlock()
	if err := s.c.signal(sniPath, sniIface, "NewToolTip", ""); err != nil {
		return err
	}
	return s.c.signal(sniPath, sniIface, "NewTitle", "")
}

func (s *sniTray) setMenu(items []MenuItem) error {
	s.mu.Lock()
	s.items = items
	s.revision++
	rev := s.revision
	s.mu.Unlock()
	return s.c.signal(menuPath, menuIface, "LayoutUpdated", "ui", rev, int32(0))
}

func (s *sniTray) close() error { return s.c.close() }

// handle answers the calls of the panel and the watcher.
func (s *sniTray) handle(m *dbusMsg) {
	<-s.ready
	if m.typ == 4 {
		if m.member == "NameOwnerChanged" && len(m.body) == 3 && m.body[0] == watcher && m.body[2] != "" {
			s.register()
		}
		return
	}
	arg := func(i int) any {
		if i < len(m.body) {
			return m.body[i]
		}
		return nil
	}
	switch {
	case m.iface == "org.freedesktop.DBus.Peer" && m.member == "Ping":
		s.c.reply(m, "")
	case m.iface == "org.freedesktop.DBus.Introspectable" && m.member == "Introspect":
		s.c.reply(m, "s", introspection[m.path])
	case m.iface == propsIface && (m.path == sniPath || m.path == menuPath):
		props := s.props(m.path)
		switch m.member {
		case "GetAll":
			s.c.reply(m, "a{sv}", dict(props))
		case "Get":
			name, _ := arg(1).(string)
			if v, ok := props[name]; ok {
				s.c.reply(m, "v", v)
			} else {
				s.c.replyError(m, "org.freedesktop.DBus.Error.UnknownProperty", name)
			}
		default:
			s.c.replyError(m, "org.freedesktop.DBus.Error.PropertyReadOnly", "")
		}
	case m.path == sniPath && m.iface == sniIface:
		switch m.member {
		case "Activate":
			s.c.reply(m, "")
			s.t.clicked()
		case "ContextMenu", "SecondaryActivate", "Scroll", "ProvideXdgActivationToken":
			s.c.reply(m, "")
		default:
			s.c.replyError(m, "org.freedesktop.DBus.Error.UnknownMethod", m.member)
		}
	case m.path == menuPath && m.iface == menuIface:
		s.menuCall(m, arg)
	default:
		s.c.replyError(m, "org.freedesktop.DBus.Error.UnknownMethod", m.iface+"."+m.member)
	}
}

// menuCall answers a call of com.canonical.dbusmenu, whose items' ids are
// their numbers one up, the root's 0.
func (s *sniTray) menuCall(m *dbusMsg, arg func(int) any) {
	s.mu.Lock()
	items, rev := s.items, s.revision
	s.mu.Unlock()
	names := func(v any) []string {
		var out []string
		for _, n := range asList(v) {
			if s, ok := n.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	switch m.member {
	case "GetLayout":
		parent, _ := arg(0).(int32)
		depth, _ := arg(1).(int32)
		node, ok := menuNode(items, parent, depth, names(arg(2)))
		if !ok {
			s.c.replyError(m, "org.freedesktop.DBus.Error.InvalidArgs", "no such item")
			return
		}
		s.c.reply(m, "u(ia{sv}av)", rev, node)
	case "GetGroupProperties":
		var out []any
		for _, id := range asList(arg(0)) {
			id, _ := id.(int32)
			if it, ok := menuItem(items, id); ok {
				out = append(out, []any{id, dict(itemProps(it, names(arg(1))))})
			}
		}
		s.c.reply(m, "a(ia{sv})", out)
	case "GetProperty":
		id, _ := arg(0).(int32)
		name, _ := arg(1).(string)
		it, ok := menuItem(items, id)
		v, has := itemProps(it, nil)[name]
		if !ok || !has {
			s.c.replyError(m, "org.freedesktop.DBus.Error.InvalidArgs", "no such property")
			return
		}
		s.c.reply(m, "v", v)
	case "Event":
		s.c.reply(m, "")
		if id, _ := arg(0).(int32); arg(1) == "clicked" {
			s.t.chosen(int(id) - 1)
		}
	case "EventGroup":
		s.c.reply(m, "ai", []any{})
		for _, e := range asList(arg(0)) {
			if e := asList(e); len(e) == 4 && e[1] == "clicked" {
				id, _ := e[0].(int32)
				s.t.chosen(int(id) - 1)
			}
		}
	case "AboutToShow":
		s.c.reply(m, "b", false)
	case "AboutToShowGroup":
		s.c.reply(m, "aiai", []any{}, []any{})
	default:
		s.c.replyError(m, "org.freedesktop.DBus.Error.UnknownMethod", m.member)
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// props are the properties of the object at path.
func (s *sniTray) props(path string) map[string]dbusVariant {
	if path == menuPath {
		return map[string]dbusVariant{
			"Version": {"u", uint32(3)}, "TextDirection": {"s", "ltr"}, "Status": {"s", "normal"},
			"IconThemePath": {"as", []any{}},
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w, h := s.icon.Rect.Dx(), s.icon.Rect.Dy()
	// ARGB32, in network byte order.
	argb := make([]byte, 4*w*h)
	for i := 0; i < len(argb); i += 4 {
		p := s.icon.Pix[i : i+4]
		argb[i], argb[i+1], argb[i+2], argb[i+3] = p[3], p[0], p[1], p[2]
	}
	id := filepath.Base(os.Args[0])
	title := s.tooltip
	if title == "" {
		title = id
	}
	none := []any{}
	return map[string]dbusVariant{
		"Category": {"s", "ApplicationStatus"}, "Id": {"s", id}, "Title": {"s", title},
		"Status": {"s", "Active"}, "WindowId": {"i", int32(0)},
		"IconName": {"s", ""}, "IconThemePath": {"s", ""},
		"IconPixmap":          {"a(iiay)", []any{[]any{int32(w), int32(h), argb}}},
		"OverlayIconName":     {"s", ""},
		"OverlayIconPixmap":   {"a(iiay)", none},
		"AttentionIconName":   {"s", ""},
		"AttentionIconPixmap": {"a(iiay)", none},
		"AttentionMovieName":  {"s", ""},
		"ToolTip":             {"(sa(iiay)ss)", []any{"", none, s.tooltip, ""}},
		// Without a click of its own, a click shows the menu.
		"ItemIsMenu": {"b", !s.click && len(s.items) > 0},
		"Menu":       {"o", dbusPath(menuPath)},
	}
}

// dict is props as an a{sv}, its keys in order.
func dict(props map[string]dbusVariant) []any {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]any, len(keys))
	for i, k := range keys {
		out[i] = []any{k, props[k]}
	}
	return out
}

// menuItem is the item whose id is id, the root's 0 a submenu of items.
func menuItem(items []MenuItem, id int32) (MenuItem, bool) {
	if id == 0 {
		return MenuItem{Items: items}, true
	}
	var found MenuItem
	ok := false
	walkMenu(items, 1, func(n int, it *MenuItem) {
		if int32(n) == id {
			found, ok = *it, true
		}
	})
	return found, ok
}

// menuNode is the layout of the item whose id is id, (ia{sv}av), with its
// children to depth levels down, all if -1.
func menuNode(items []MenuItem, id, depth int32, names []string) ([]any, bool) {
	it, ok := menuItem(items, id)
	if !ok {
		return nil, false
	}
	var build func(it MenuItem, id int32, depth int32) []any
	build = func(it MenuItem, id int32, depth int32) []any {
		props := itemProps(it, names)
		if id == 0 {
			props = map[string]dbusVariant{"children-display": {"s", "submenu"}}
		}
		children := []any{}
		if depth != 0 {
			next := id + 1
			for _, c := range it.Items {
				children = append(children, dbusVariant{"(ia{sv}av)", build(c, next, depth-1)})
				next += int32(countItems(c))
			}
		}
		return []any{id, dict(props), children}
	}
	return build(it, id, depth), true
}

// countItems is the number of items it and its own make.
func countItems(it MenuItem) int { return walkMenu(it.Items, 1, func(int, *MenuItem) {}) }

// itemProps are an item's properties, those named in names if any.
func itemProps(it MenuItem, names []string) map[string]dbusVariant {
	p := map[string]dbusVariant{}
	if it.Separator {
		p["type"] = dbusVariant{"s", "separator"}
	} else {
		p["label"] = dbusVariant{"s", dbusLabel(it.Label)}
		p["enabled"] = dbusVariant{"b", !it.Disabled}
		if it.Checked {
			p["toggle-type"] = dbusVariant{"s", "checkmark"}
			p["toggle-state"] = dbusVariant{"i", int32(1)}
		}
		if len(it.Items) > 0 {
			p["children-display"] = dbusVariant{"s", "submenu"}
		}
	}
	p["visible"] = dbusVariant{"b", true}
	if len(names) > 0 {
		for k := range p {
			if !slices.Contains(names, k) {
				delete(p, k)
			}
		}
	}
	return p
}

// dbusLabel is label with its access key marked by _ rather than &, a _
// of its own doubled.
func dbusLabel(label string) string {
	var b strings.Builder
	for i := 0; i < len(label); i++ {
		switch c := label[i]; {
		case c == '&' && i+1 < len(label) && label[i+1] == '&':
			b.WriteByte('&')
			i++
		case c == '&':
			b.WriteByte('_')
		case c == '_':
			b.WriteString("__")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

var introspection = map[string]string{
	sniPath: `<node><interface name="org.kde.StatusNotifierItem">` +
		`<property name="Category" type="s" access="read"/><property name="Id" type="s" access="read"/>` +
		`<property name="Title" type="s" access="read"/><property name="Status" type="s" access="read"/>` +
		`<property name="WindowId" type="i" access="read"/><property name="IconName" type="s" access="read"/>` +
		`<property name="IconThemePath" type="s" access="read"/><property name="IconPixmap" type="a(iiay)" access="read"/>` +
		`<property name="OverlayIconName" type="s" access="read"/><property name="OverlayIconPixmap" type="a(iiay)" access="read"/>` +
		`<property name="AttentionIconName" type="s" access="read"/><property name="AttentionIconPixmap" type="a(iiay)" access="read"/>` +
		`<property name="AttentionMovieName" type="s" access="read"/><property name="ToolTip" type="(sa(iiay)ss)" access="read"/>` +
		`<property name="ItemIsMenu" type="b" access="read"/><property name="Menu" type="o" access="read"/>` +
		`<method name="ContextMenu"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>` +
		`<method name="Activate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>` +
		`<method name="SecondaryActivate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>` +
		`<method name="Scroll"><arg name="delta" type="i" direction="in"/><arg name="orientation" type="s" direction="in"/></method>` +
		`<signal name="NewTitle"/><signal name="NewIcon"/><signal name="NewAttentionIcon"/><signal name="NewOverlayIcon"/>` +
		`<signal name="NewToolTip"/><signal name="NewStatus"><arg name="status" type="s"/></signal>` +
		`</interface></node>`,
	menuPath: `<node><interface name="com.canonical.dbusmenu">` +
		`<property name="Version" type="u" access="read"/><property name="TextDirection" type="s" access="read"/>` +
		`<property name="Status" type="s" access="read"/><property name="IconThemePath" type="as" access="read"/>` +
		`<method name="GetLayout"><arg type="i" name="parentId" direction="in"/><arg type="i" name="recursionDepth" direction="in"/>` +
		`<arg type="as" name="propertyNames" direction="in"/><arg type="u" name="revision" direction="out"/>` +
		`<arg type="(ia{sv}av)" name="layout" direction="out"/></method>` +
		`<method name="GetGroupProperties"><arg type="ai" name="ids" direction="in"/><arg type="as" name="propertyNames" direction="in"/>` +
		`<arg type="a(ia{sv})" name="properties" direction="out"/></method>` +
		`<method name="GetProperty"><arg type="i" name="id" direction="in"/><arg type="s" name="name" direction="in"/>` +
		`<arg type="v" name="value" direction="out"/></method>` +
		`<method name="Event"><arg type="i" name="id" direction="in"/><arg type="s" name="eventId" direction="in"/>` +
		`<arg type="v" name="data" direction="in"/><arg type="u" name="timestamp" direction="in"/></method>` +
		`<method name="EventGroup"><arg type="a(isvu)" name="events" direction="in"/><arg type="ai" name="idErrors" direction="out"/></method>` +
		`<method name="AboutToShow"><arg type="i" name="id" direction="in"/><arg type="b" name="needUpdate" direction="out"/></method>` +
		`<method name="AboutToShowGroup"><arg type="ai" name="ids" direction="in"/><arg type="ai" name="updatesNeeded" direction="out"/>` +
		`<arg type="ai" name="idErrors" direction="out"/></method>` +
		`<signal name="ItemsPropertiesUpdated"><arg type="a(ia{sv})" name="updatedProps"/><arg type="a(ias)" name="removedProps"/></signal>` +
		`<signal name="LayoutUpdated"><arg type="u" name="revision"/><arg type="i" name="parent"/></signal>` +
		`<signal name="ItemActivationRequested"><arg type="i" name="id"/><arg type="u" name="timestamp"/></signal>` +
		`</interface></node>`,
}
