package js

import (
	"encoding/json"
	"fmt"
	"slices"

	wjs "github.com/samyfodil/warp/js"
)

// A Notification is a notification a script made, with new Notification
// or a service worker registration's showNotification, to show once its
// origin may: its options as Blink's CreateNotificationData keeps them,
// its pictures' URLs resolved against the document's, and the origin and
// tag Chrome names it by. ID names a registration's, as
// NotificationIdGenerator's GenerateForPersistentNotification does.
type Notification struct {
	ID                          string
	Title, Body, Dir, Lang, Tag string
	Icon, Badge, Image          string
	Silent, RequireInteraction  bool
	// Timestamp is in ms since the Unix epoch.
	Timestamp float64
	Origin    string
	// Actions are a registration's notification's buttons, at most
	// Notification.maxActions.
	Actions []NotificationAction
}

// A NotificationAction is a button of a notification: the action its
// click names, its title, and its icon's URL, "" for none.
type NotificationAction struct {
	Action, Title, Icon string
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
		n.Origin, n.Actions = r.origin(), nil
		cb := c.Argument(1).Keep()
		if r.notes == nil {
			r.notes = map[int]func(){}
		}
		r.noteSeq++
		id := r.noteSeq
		closeIt := r.opt.Notify(n, func(kind string) bool {
			if r.closed.Load() {
				return false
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
			return true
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

// A swNote is a notification a service worker registration shows, as
// Chrome's NotificationDatabase keeps it until it closes: its ID, the
// registration's, the options its Notification objects read, as JSON,
// its data, serialized, whether its origin may show notifications, the
// key the registration's are listed in, and what closes it.
type swNote struct {
	id, desc string
	reg      int
	data     []byte
	granted  func() bool
	key      string
	close    func()
}

// putNote keeps n, in the place of the origin's notification of its ID,
// o.mu held.
func (o *swOrigin) putNote(n *swNote) {
	o.notes = slices.DeleteFunc(o.notes, func(x *swNote) bool { return x.id == n.id })
	i, _ := slices.BinarySearchFunc(o.notes, n.key, func(x *swNote, k string) int {
		switch {
		case x.key < k:
			return -1
		case x.key > k:
			return 1
		}
		return 0
	})
	o.notes = slices.Insert(o.notes, i, n)
}

// dropNote forgets n, reporting whether it was kept, o.mu held.
func (o *swOrigin) dropNote(n *swNote) bool {
	i := slices.Index(o.notes, n)
	if i < 0 {
		return false
	}
	o.notes = slices.Delete(o.notes, i, i+1)
	return true
}

// dropNotes forgets the notifications of reg, which ended, as
// PlatformNotificationContextImpl deletes them with it, returning what
// closes them; o.mu held.
func (o *swOrigin) dropNotes(reg *swReg) []func() {
	var closes []func()
	o.notes = slices.DeleteFunc(o.notes, func(n *swNote) bool {
		if n.reg != reg.id {
			return false
		}
		if n.close != nil {
			closes = append(closes, n.close)
		}
		return true
	})
	return closes
}

// noteEvent takes what the user did with n, on any goroutine, as
// PersistentNotificationHandler does: a click fires notificationclick at
// its registration's active worker, with the action of the button
// clicked, or closes it where its origin may no longer show
// notifications or the registration has no active worker; a close
// forgets it and fires notificationclose.
func (o *swOrigin) noteEvent(n *swNote, kind string, action int) {
	o.mu.Lock()
	if !slices.Contains(o.notes, n) {
		o.mu.Unlock()
		return
	}
	var v *swVersion
	if reg := o.reg(n.reg); reg != nil && !reg.gone {
		v = reg.active
	}
	var closeIt func()
	switch kind {
	case "click":
		if v == nil || !n.granted() {
			o.dropNote(n)
			closeIt = n.close
			break
		}
		o.dispatchNote(v, "notificationclick", n, action)
	case "close":
		o.dropNote(n)
		if v != nil {
			o.dispatchNote(v, "notificationclose", n, -1)
		}
	}
	o.mu.Unlock()
	if closeIt != nil {
		closeIt()
	}
}

// dispatchNote fires the event kind of n at worker v, starting it if it
// does not run, o.mu held.
func (o *swOrigin) dispatchNote(v *swVersion, kind string, n *swNote, action int) {
	o.run(v, func(rt *Runtime) {
		if rt.sw == nil || !rt.sw.notify.IsObject() {
			return
		}
		data := rt.val(nil)
		if n.data != nil {
			if d, err := rt.deserialize(n.data, nil, wjs.Value{}); err == nil {
				data = d
			}
		}
		rt.call(rt.sw.notify, rt.val(kind), rt.val(n.id), rt.val(n.desc), data, rt.val(action))
	})
}

// notifyGranted reports whether the runtime's origin may show
// notifications: given them, or allowed by the user.
func (r *Runtime) notifyGranted() func() bool {
	perms, origins, origin := r.opt.Permissions, r.opt.Origins, r.origin()
	return func() bool {
		return slices.Contains(perms, "notifications") || origins.notifyPermission(origin) == NotificationsGranted
	}
}

// persistHost adds the host functions of a service worker registration's
// notifications.
func (r *Runtime) persistHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) int {
		f, _ := c.Argument(i).ToNumber()
		return int(f)
	}
	// notifyPersist(reg, options, data, settle) shows the notification
	// options, JSON, describes for registration reg, with data, calling
	// settle once it shows, as NotificationManager's
	// DisplayPersistentNotification does: kept for the registration,
	// where it takes the place of the origin's of its tag, and shown
	// through Options.NotifyPersistent.
	set("notifyPersist", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.swOrigin()
		desc := c.Argument(1).String()
		var n Notification
		if err := json.Unmarshal([]byte(desc), &n); err != nil {
			return undef, err
		}
		if len(n.Actions) == 0 {
			n.Actions = nil
		}
		var data []byte
		if d := c.Argument(2); !d.IsNull() && !d.IsUndefined() {
			b, _, err := r.serialize(d, undef)
			if err != nil {
				return undef, err
			}
			data = b
		}
		settle := c.Argument(3).Keep()
		done := func(error) {
			r.toMail(func() {
				if !r.closed.Load() {
					r.call(settle)
				}
			})
		}
		if o == nil {
			done(nil)
			return undef, nil
		}
		n.Origin = r.origin()
		o.mu.Lock()
		reg := o.reg(num(c, 0))
		if reg == nil || reg.gone {
			o.mu.Unlock()
			done(nil)
			return undef, nil
		}
		key := "1" + n.Tag
		if n.Tag == "" {
			o.noteSeq++
			key = "0" + fmt.Sprintf("%020d", o.noteSeq)
		}
		n.ID = "p#" + n.Origin + "#" + key
		note := &swNote{id: n.ID, desc: desc, reg: reg.id, data: data, granted: r.notifyGranted(), key: key}
		o.putNote(note)
		o.mu.Unlock()
		if r.opt.NotifyPersistent == nil {
			done(nil)
			return undef, nil
		}
		closeIt := r.opt.NotifyPersistent(n, done, func(kind string, action int) { o.noteEvent(note, kind, action) })
		o.mu.Lock()
		note.close = closeIt
		kept := slices.Contains(o.notes, note)
		o.mu.Unlock()
		if !kept {
			closeIt()
		}
		return undef, nil
	})
	// notifyList(reg, tag) is registration reg's notifications, of tag if
	// it is not empty, as [id, options, data] each, in the order Chrome's
	// database lists them.
	set("notifyList", func(c wjs.FunctionCall) (wjs.Value, error) {
		out := []any{}
		o := r.swOrigin()
		if o == nil {
			return r.val(out), nil
		}
		id, tag := num(c, 0), c.Argument(1).String()
		o.mu.Lock()
		var notes []*swNote
		if reg := o.reg(id); reg != nil && !reg.gone {
			for _, n := range o.notes {
				if n.reg == id && (tag == "" || n.key == "1"+tag) {
					notes = append(notes, n)
				}
			}
		}
		o.mu.Unlock()
		for _, n := range notes {
			var data any
			if n.data != nil {
				if d, err := r.deserialize(n.data, nil, undef); err == nil {
					data = d
				}
			}
			out = append(out, []any{n.id, n.desc, data})
		}
		return r.val(out), nil
	})
	// notifyPersistClose(id) closes the registration's notification id,
	// as ClosePersistentNotification does, which fires no event.
	set("notifyPersistClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.swOrigin()
		if o == nil {
			return undef, nil
		}
		id := c.Argument(0).String()
		o.mu.Lock()
		var closeIt func()
		if i := slices.IndexFunc(o.notes, func(n *swNote) bool { return n.id == id }); i >= 0 {
			closeIt = o.notes[i].close
			o.notes = slices.Delete(o.notes, i, i+1)
		}
		o.mu.Unlock()
		if closeIt != nil {
			closeIt()
		}
		return undef, nil
	})
}
