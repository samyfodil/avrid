package js

import (
	"encoding/json"

	wjs "github.com/samyfodil/warp/js"
)

// A Notification is a notification a page's script made with new
// Notification, to show once its origin may: its options as Blink's
// CreateNotificationData keeps them, its pictures' URLs resolved against
// the document's, and the origin and tag Chrome names it by.
type Notification struct {
	Title, Body, Dir, Lang, Tag string
	Icon, Badge, Image          string
	Silent, RequireInteraction  bool
	// Timestamp is in ms since the Unix epoch.
	Timestamp float64
	Origin    string
}

// Notification permission states, as Notification.permission names them.
const (
	NotificationsGranted = "granted"
	NotificationsDenied  = "denied"
	NotificationsDefault = "default"
)

// notifyPermission is what the user decided for origin's notifications,
// "" if nothing yet.
func (o *Origins) notifyPermission(origin string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.notify[origin]
}

func (o *Origins) setNotifyPermission(origin, state string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.notify == nil {
		o.notify = map[string]string{}
	}
	o.notify[origin] = state
}

// crossOriginToTop reports whether the runtime's document is in a frame
// of an origin other than its top's, as LocalFrame's
// IsCrossOriginToOutermostMainFrame has it.
func (r *Runtime) crossOriginToTop() bool {
	top := r
	for top.parent != nil {
		top = top.parent
	}
	return top != r && top.origin() != r.origin()
}

// notifyHost adds the host functions of the Notification API.
func (r *Runtime) notifyHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	// notifyState() is the permission the user decided on for the
	// document's origin, "" if none, whether its frame is of another
	// origin than its top's, and whether something shows notifications.
	set("notifyState", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val([]any{r.opt.Origins.notifyPermission(r.origin()), r.crossOriginToTop(), r.opt.Notify != nil}), nil
	})
	// notifyAsk(settle) asks the user whether the document's origin may
	// show notifications, as NotificationManager::RequestPermission does,
	// calling settle with what they decided. With nothing to ask, it is
	// denied, as headless Chrome denies it; a frame of another origin than
	// its top's is denied without asking, as
	// NotificationPermissionContext refuses it.
	set("notifyAsk", func(c wjs.FunctionCall) (wjs.Value, error) {
		settle := c.Argument(0).Keep()
		origins, origin := r.opt.Origins, r.origin()
		answer := func(state string) {
			if r.closed.Load() {
				return
			}
			if state != NotificationsDefault {
				origins.setNotifyPermission(origin, state)
			}
			if _, err := settle.Call(undef, r.val(state)); err != nil {
				r.report(err)
			}
		}
		if r.opt.NotifyPermission == nil || r.crossOriginToTop() {
			r.queueTask(func() { answer(NotificationsDenied) })
			return undef, nil
		}
		r.opt.NotifyPermission(origin, answer)
		return undef, nil
	})
	// notifyShow(options, event) shows the notification options, JSON,
	// describes, calling event with "show", "error", "click" and "close"
	// as they happen; it returns the number notifyClose closes it by.
	set("notifyShow", func(c wjs.FunctionCall) (wjs.Value, error) {
		var n Notification
		if err := json.Unmarshal([]byte(c.Argument(0).String()), &n); err != nil {
			return undef, err
		}
		n.Origin = r.origin()
		cb := c.Argument(1).Keep()
		if r.notes == nil {
			r.notes = map[int]func(){}
		}
		r.noteSeq++
		id := r.noteSeq
		closeIt := r.opt.Notify(n, func(kind string) {
			if r.closed.Load() {
				return
			}
			switch kind {
			case "click":
				r.page.Activate()
			case "close", "error":
				delete(r.notes, id)
			}
			if _, err := cb.Call(undef, r.val(kind)); err != nil {
				r.report(err)
			}
		})
		r.notes[id] = closeIt
		return r.val(id), nil
	})
	set("notifyClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		id, err := c.Argument(0).ToInteger()
		if err != nil {
			return undef, err
		}
		if fn := r.notes[int(id)]; fn != nil {
			fn()
		}
		return undef, nil
	})
}
