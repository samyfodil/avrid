//go:build darwin

package host

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"os"
	"strings"
	"sync"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// macOS shows a program's notifications through its user notification
// center (UNUserNotificationCenter), which has one only for a program in
// an app bundle, with a bundle identifier: a plain executable shows none.
// The center asks the user once whether the program may show them.
// Each is of a category whose dismissal the center reports, as Chrome's
// mac notifications have it, so that a close by the user fires close; one
// of each set of buttons the notifications showing have, as Chrome's
// NotificationCategoryManager keeps them.

// errNoBundle is notifications asked of a program not in an app bundle.
var errNoBundle = fmt.Errorf("%w: macOS shows notifications only of a program in an app bundle", ErrUnsupported)

var unNotes unNoteState

type unNoteState struct {
	once    sync.Once
	err     error
	center  uintptr
	allowed bool

	mu     sync.Mutex
	events map[string]func(NotificationEvent)
	// cats are the categories of the buttons of the notifications
	// showing, by the buttons' titles, and how many have each; noteCats
	// the buttons of each notification of a category of its own.
	cats       map[string]*unCategoryEntry
	noteCats   map[string]string
	defaultCat uintptr
}

type unCategoryEntry struct {
	id    string
	cat   uintptr
	count int
}

const (
	unCategory      = "avrid.notification"
	unDefaultAction = "com.apple.UNNotificationDefaultActionIdentifier"
	unDismissAction = "com.apple.UNNotificationDismissActionIdentifier"
	// The identifiers of the buttons, Chrome's kNotificationButtonOne and
	// kNotificationButtonTwo.
	unButtonOne = "buttonOne"
	unButtonTwo = "buttonTwo"
	// unDismissOption is UNNotificationCategoryOptionCustomDismissAction.
	unDismissOption = 1
)

// unCategoryOf is the identifier of the category of a notification id
// with buttons as, made if no notification showing has the same buttons,
// on a pool: the default one if it has none.
func unCategoryOf(id string, as []NotificationAction) string {
	n := &unNotes
	n.mu.Lock()
	defer n.mu.Unlock()
	n.releaseCategory(id)
	if len(as) == 0 {
		return unCategory
	}
	var key strings.Builder
	for _, a := range as[:min(len(as), 2)] {
		key.WriteString(a.Title)
		key.WriteByte(0)
	}
	k := key.String()
	n.noteCats[id] = k
	if e := n.cats[k]; e != nil {
		e.count++
		return e.id
	}
	actions := send(class("NSMutableArray"), "array")
	for i, a := range as[:min(len(as), 2)] {
		ident := unButtonOne
		if i == 1 {
			ident = unButtonTwo
		}
		const none = 0
		send(actions, "addObject:", send(class("UNNotificationAction"), "actionWithIdentifier:title:options:", nsString(ident), nsString(a.Title), none))
	}
	var r [16]byte
	rand.Read(r[:])
	e := &unCategoryEntry{id: "avrid." + hex.EncodeToString(r[:]), count: 1}
	e.cat = send(send(class("UNNotificationCategory"), "categoryWithIdentifier:actions:intentIdentifiers:options:",
		nsString(e.id), actions, send(class("NSArray"), "array"), unDismissOption), "retain")
	n.cats[k] = e
	n.updateCategories()
	return e.id
}

// releaseCategory has notification id no longer hold its category, which
// goes once no notification holds it, with n.mu held.
func (n *unNoteState) releaseCategory(id string) {
	k, ok := n.noteCats[id]
	if !ok {
		return
	}
	delete(n.noteCats, id)
	e := n.cats[k]
	if e == nil {
		return
	}
	if e.count--; e.count > 0 {
		return
	}
	delete(n.cats, k)
	defer newPool().drain()
	n.updateCategories()
	send(e.cat, "release")
}

// updateCategories gives the center the categories there are, with n.mu
// held, on a pool.
func (n *unNoteState) updateCategories() {
	set := send(class("NSMutableSet"), "setWithObject:", n.defaultCat)
	for _, e := range n.cats {
		send(set, "addObject:", e.cat)
	}
	send(n.center, "setNotificationCategories:", set)
}

// startUN finds the program's user notification center, gives it a
// delegate, and asks the user whether it may show notifications, once.
func startUN() error {
	n := &unNotes
	n.once.Do(func() {
		n.err = func() error {
			if err := loadRuntime(); err != nil {
				return err
			}
			if _, err := cfunc.Open("/System/Library/Frameworks/UserNotifications.framework/UserNotifications"); err != nil {
				return fmt.Errorf("%w: %v", ErrUnsupported, err)
			}
			defer newPool().drain()
			if send(send(class("NSBundle"), "mainBundle"), "bundleIdentifier") == 0 {
				return errNoBundle
			}
			n.center = send(class("UNUserNotificationCenter"), "currentNotificationCenter")
			if n.center == 0 {
				return fmt.Errorf("%w: no user notification center", ErrUnsupported)
			}
			n.events, n.cats, n.noteCats = map[string]func(NotificationEvent){}, map[string]*unCategoryEntry{}, map[string]string{}
			d := cocoa.allocClass(class("NSObject"), &cstring("AvridNotificationDelegate")[0], 0)
			if d != 0 {
				cocoa.addMethod(d, sel("userNotificationCenter:willPresentNotification:withCompletionHandler:"), cfunc.Callback5(unWillPresent), &cstring("v@:@@@?")[0])
				cocoa.addMethod(d, sel("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:"), cfunc.Callback5(unDidReceive), &cstring("v@:@@@?")[0])
				cocoa.registerClass(d)
			}
			send(n.center, "setDelegate:", send(class("AvridNotificationDelegate"), "new"))
			empty := send(class("NSArray"), "array")
			n.defaultCat = send(send(class("UNNotificationCategory"), "categoryWithIdentifier:actions:intentIdentifiers:options:",
				nsString(unCategory), empty, empty, unDismissOption), "retain")
			n.updateCategories()
			done := make(chan bool, 1)
			blk, err := newBlock(func(granted uintptr) { done <- granted&0xff != 0 })
			if err != nil {
				return err
			}
			const alert, sound = 1 << 2, 1 << 1
			send(n.center, "requestAuthorizationWithOptions:completionHandler:", alert|sound, uintptr(unsafe.Pointer(blk)))
			n.allowed = <-done
			return nil
		}()
	})
	return n.err
}

// callBlock calls the completion handler block with arg.
func callBlock(block, arg uintptr) {
	if block == 0 {
		return
	}
	// A block's invoke function follows its isa, flags and reserved
	// fields.
	p := *(*unsafe.Pointer)(unsafe.Pointer(&block))
	invoke := *(*unsafe.Pointer)(unsafe.Add(p, 16))
	cfunc.Fn2At[cfunc.Void, uintptr, uintptr](invoke, "block")(block, arg)
}

// unWillPresent has the center show a notification while the program is
// in front too: as a banner and in the list, with its sound if it has one.
func unWillPresent(self, cmd, center, notification, handler uintptr) uintptr {
	const sound, list, banner = 1 << 1, 1 << 3, 1 << 4
	opts := uintptr(list | banner)
	if send(send(send(notification, "request"), "content"), "sound") != 0 {
		opts |= sound
	}
	callBlock(handler, opts)
	return 0
}

// unDidReceive takes the user's answer to a notification: clicking it or
// one of its buttons, which also takes it away, or dismissing it.
func unDidReceive(self, cmd, center, response, handler uintptr) uintptr {
	unRespond(goString(send(send(send(response, "notification"), "request"), "identifier")), goString(send(response, "actionIdentifier")))
	callBlock(handler, 0)
	return 0
}

// unRespond takes the user's answer action to notification id.
func unRespond(id, action string) {
	n := &unNotes
	n.mu.Lock()
	fn := n.events[id]
	click := NotificationEvent(0)
	switch action {
	case unDefaultAction:
		click = NotificationClick
	case unButtonOne:
		click = NotificationActionClick(0)
	case unButtonTwo:
		click = NotificationActionClick(1)
	case unDismissAction:
	default:
		fn = nil
	}
	if fn != nil {
		delete(n.events, id)
		n.releaseCategory(id)
	}
	n.mu.Unlock()
	if fn != nil {
		if click != 0 {
			fn(click)
		}
		fn(NotificationClose)
	}
}

func notificationsAllowed() error {
	if err := startUN(); err != nil {
		return err
	}
	if !unNotes.allowed {
		return errors.New("host: the user does not allow the program's notifications")
	}
	return nil
}

func showNotification(no Notification, events func(NotificationEvent)) error {
	if err := notificationsAllowed(); err != nil {
		return err
	}
	n := &unNotes
	var icon string
	if no.Icon != nil {
		// The center takes the attachment's file into its own store.
		if f, err := os.CreateTemp("", "avrid-notification-*.png"); err == nil {
			if png.Encode(f, no.Icon) == nil {
				icon = f.Name()
			}
			f.Close()
			if icon == "" {
				os.Remove(f.Name())
			}
		}
	}
	defer newPool().drain()
	content := send(send(class("UNMutableNotificationContent"), "alloc"), "init")
	defer send(content, "release")
	send(content, "setTitle:", nsString(no.Title))
	send(content, "setSubtitle:", nsString(no.SourceText()))
	send(content, "setBody:", nsString(no.Body))
	send(content, "setCategoryIdentifier:", nsString(unCategoryOf(no.ID, no.Actions)))
	if !no.Silent {
		send(content, "setSound:", send(class("UNNotificationSound"), "defaultSound"))
	}
	if icon != "" {
		u := send(class("NSURL"), "fileURLWithPath:", nsString(icon))
		if a := send(class("UNNotificationAttachment"), "attachmentWithIdentifier:URL:options:error:", nsString("icon"), u, 0, 0); a != 0 {
			send(content, "setAttachments:", send(class("NSArray"), "arrayWithObject:", a))
		} else {
			os.Remove(icon)
		}
	}
	req := send(class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", nsString(no.ID), content, 0)
	n.mu.Lock()
	n.events[no.ID] = events
	n.mu.Unlock()
	errs := make(chan string, 1)
	blk, err := newBlock(func(e uintptr) {
		if e == 0 {
			errs <- ""
			return
		}
		defer newPool().drain()
		errs <- goString(send(e, "localizedDescription"))
	})
	if err != nil {
		return err
	}
	send(n.center, "addNotificationRequest:withCompletionHandler:", req, uintptr(unsafe.Pointer(blk)))
	if e := <-errs; e != "" {
		n.mu.Lock()
		delete(n.events, no.ID)
		n.releaseCategory(no.ID)
		n.mu.Unlock()
		return errors.New("host: " + e)
	}
	return nil
}

func closeNotification(id string) error {
	if err := startUN(); err != nil {
		return err
	}
	n := &unNotes
	n.mu.Lock()
	fn := n.events[id]
	delete(n.events, id)
	if fn != nil {
		n.releaseCategory(id)
	}
	n.mu.Unlock()
	if fn == nil {
		return nil
	}
	func() {
		defer newPool().drain()
		ids := send(class("NSArray"), "arrayWithObject:", nsString(id))
		send(n.center, "removeDeliveredNotificationsWithIdentifiers:", ids)
		send(n.center, "removePendingNotificationRequestsWithIdentifiers:", ids)
	}()
	fn(NotificationClose)
	return nil
}
