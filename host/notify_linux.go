//go:build linux

package host

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	fdoNotifyName  = "org.freedesktop.Notifications"
	fdoNotifyPath  = "/org/freedesktop/Notifications"
	fdoNotifyIface = "org.freedesktop.Notifications"
)

// fdoNotifier shows notifications through the session's notification
// server, as Chrome's NotificationPlatformBridgeLinux does: over one
// connection, made as the first is shown and made again once it breaks,
// with what the server can do, and the notifications shown, by their IDs
// and the server's.
type fdoNotifier struct {
	mu     sync.Mutex
	c      *dbusConn
	caps   []string
	server string
	byID   map[string]*fdoNote
	byFdo  map[uint32]*fdoNote
}

// An fdoNote is a notification shown: its IDs, how many buttons it has,
// and what its events go to.
type fdoNote struct {
	id      string
	fdo     uint32
	buttons int
	events  func(NotificationEvent)
}

var fdoNotes = &fdoNotifier{byID: map[string]*fdoNote{}, byFdo: map[uint32]*fdoNote{}}

// conn is the connection to the server, made if there is none, n.mu
// held.
func (n *fdoNotifier) conn() (*dbusConn, error) {
	if n.c != nil {
		return n.c, nil
	}
	var c *dbusConn
	c, err := dialSessionBus(func(m *dbusMsg) { n.signal(c, m) })
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	for _, member := range []string{"ActionInvoked", "NotificationClosed"} {
		rule := "type='signal',interface='" + fdoNotifyIface + "',member='" + member + "',path='" + fdoNotifyPath + "'"
		if _, err := c.call(busName, busPath, busIface, "AddMatch", "s", rule); err != nil {
			c.close()
			return nil, err
		}
	}
	r, err := c.call(fdoNotifyName, fdoNotifyPath, fdoNotifyIface, "GetCapabilities", "")
	if err != nil {
		c.close()
		return nil, fmt.Errorf("%w: no notification server: %v", ErrUnsupported, err)
	}
	n.caps = nil
	if len(r.body) > 0 {
		caps, _ := r.body[0].([]any)
		for _, s := range caps {
			if s, ok := s.(string); ok {
				n.caps = append(n.caps, s)
			}
		}
	}
	n.server = ""
	if r, err := c.call(fdoNotifyName, fdoNotifyPath, fdoNotifyIface, "GetServerInformation", ""); err == nil && len(r.body) > 0 {
		n.server, _ = r.body[0].(string)
	}
	n.c = c
	return c, nil
}

// broke forgets the connection c, which failed, and the notifications
// shown through it, n.mu held.
func (n *fdoNotifier) broke(c *dbusConn) {
	if n.c != c {
		return
	}
	c.close()
	n.c = nil
	clear(n.byID)
	clear(n.byFdo)
}

// signal takes the server's signals: the default action invoked, which
// is a click, a button's, which is a click of that action, as
// OnActionInvoked takes them, and a notification closed, which is then
// forgotten.
func (n *fdoNotifier) signal(c *dbusConn, m *dbusMsg) {
	if m.typ != 4 || m.iface != fdoNotifyIface || m.path != fdoNotifyPath || len(m.body) < 2 {
		return
	}
	id, ok := m.body[0].(uint32)
	if !ok {
		return
	}
	n.mu.Lock()
	no := n.byFdo[id]
	if n.c != c {
		no = nil
	}
	var click NotificationEvent
	switch m.member {
	case "ActionInvoked":
		key, _ := m.body[1].(string)
		if key == "default" {
			click = NotificationClick
		} else if i, err := strconv.Atoi(key); err == nil && no != nil && i >= 0 && i < no.buttons {
			click = NotificationActionClick(i)
		} else {
			no = nil
		}
	case "NotificationClosed":
		if no != nil {
			delete(n.byFdo, id)
			delete(n.byID, no.id)
		}
	default:
		no = nil
	}
	n.mu.Unlock()
	switch {
	case no == nil:
	case click != 0:
		no.events(click)
	default:
		no.events(NotificationClose)
	}
}

// escapeMarkup escapes what body markup takes as such, as Chrome's
// EscapeUnsafeCharacters does.
func escapeMarkup(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// notifyArgs are the arguments of Notify for no, taking the place of the
// notification replaces, 0 for none, as Chrome's
// NotificationPlatformBridgeLinuxImpl::DisplayOnTaskRunner makes them:
// the origin above the body, unless the server shows it from the
// x-kde-origin-name hint, a button of each action, named by its index,
// then the default action, the urgency critical for a
// notification that stays unless the server is Plasma, which keeps it
// with no timeout, sounds suppressed for a silent one, and the icon,
// scaled to fit 200×100, as image-data where Chrome writes it to a file.
func (n *fdoNotifier) notifyArgs(no Notification, replaces uint32) []any {
	has := func(c string) bool { return slices.Contains(n.caps, c) }
	markup := has("body-markup")
	origin := no.SourceText()
	var body strings.Builder
	if has("body") {
		if !has("x-kde-origin-name") && origin != "" {
			if markup {
				origin = escapeMarkup(origin)
			}
			body.WriteString(origin + "\n\n")
		}
		msg := no.Body
		if markup {
			msg = escapeMarkup(msg)
		}
		if msg != "" {
			body.WriteString(msg + "\n")
		}
	}
	var actions []any
	if has("actions") {
		for i, a := range no.Actions {
			actions = append(actions, strconv.Itoa(i), a.Title)
		}
		actions = append(actions, "default", "Activate")
	}
	urgency := byte(1)
	if no.RequireInteraction && n.server != "Plasma" {
		urgency = 2
	}
	hint := func(k, sig string, v any) []any { return []any{k, dbusVariant{sig, v}} }
	hints := []any{hint("urgency", "y", urgency)}
	if no.Silent {
		hints = append(hints, hint("suppress-sound", "b", true))
	}
	if no.Icon != nil {
		img := fitImage(iconImage(no.Icon), 200, 100)
		w, h := img.Rect.Dx(), img.Rect.Dy()
		hints = append(hints, hint("image-data", "(iiibiiay)", []any{int32(w), int32(h), int32(img.Stride), true, int32(8), int32(4), img.Pix}))
	}
	if has("x-kde-origin-name") && origin != "" {
		hints = append(hints, hint("x-kde-origin-name", "s", origin))
	}
	timeout := int32(25000)
	switch {
	case no.RequireInteraction:
		timeout = 0
	case has("persistence"):
		timeout = -1
	}
	return []any{filepath.Base(os.Args[0]), replaces, "", no.Title, strings.TrimRight(body.String(), "\n"), actions, hints, timeout}
}

func showNotification(no Notification, events func(NotificationEvent)) error {
	n := fdoNotes
	n.mu.Lock()
	c, err := n.conn()
	if err != nil {
		n.mu.Unlock()
		return err
	}
	var replaces uint32
	if old := n.byID[no.ID]; old != nil {
		replaces = old.fdo
		delete(n.byFdo, old.fdo)
	}
	args := n.notifyArgs(no, replaces)
	n.mu.Unlock()
	r, err := c.call(fdoNotifyName, fdoNotifyPath, fdoNotifyIface, "Notify", "susssasa{sv}i", args...)
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		if errors.Is(err, net.ErrClosed) {
			n.broke(c)
		}
		return err
	}
	id, ok := uint32(0), len(r.body) > 0
	if ok {
		id, ok = r.body[0].(uint32)
	}
	if !ok {
		return errors.New("host: Notify gave no notification")
	}
	if n.c != c {
		return nil
	}
	note := &fdoNote{id: no.ID, fdo: id, buttons: len(no.Actions), events: events}
	n.byID[no.ID], n.byFdo[id] = note, note
	return nil
}

func closeNotification(id string) error {
	n := fdoNotes
	n.mu.Lock()
	no := n.byID[id]
	c := n.c
	n.mu.Unlock()
	if no == nil || c == nil {
		return nil
	}
	_, err := c.call(fdoNotifyName, fdoNotifyPath, fdoNotifyIface, "CloseNotification", "u", no.fdo)
	return err
}

func notificationsAllowed() error { return nil }
