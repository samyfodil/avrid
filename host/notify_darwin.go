//go:build darwin

package host

import (
	"errors"
	"fmt"
	"image/png"
	"os"
	"sync"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// macOS shows a program's notifications through its user notification
// center (UNUserNotificationCenter), which has one only for a program in
// an app bundle, with a bundle identifier: a plain executable shows none.
// The center asks the user once whether the program may show them.
// Each is of a category whose dismissal the center reports, as Chrome's
// mac notifications have it, so that a close by the user fires close.

// errNoBundle is notifications asked of a program not in an app bundle.
var errNoBundle = fmt.Errorf("%w: macOS shows notifications only of a program in an app bundle", ErrUnsupported)

var unNotes struct {
	once    sync.Once
	err     error
	center  uintptr
	allowed bool

	mu     sync.Mutex
	events map[string]func(NotificationEvent)
}

const (
	unCategory      = "avrid.notification"
	unDefaultAction = "com.apple.UNNotificationDefaultActionIdentifier"
	unDismissAction = "com.apple.UNNotificationDismissActionIdentifier"
)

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
			n.events = map[string]func(NotificationEvent){}
			d := cocoa.allocClass(class("NSObject"), &cstring("AvridNotificationDelegate")[0], 0)
			if d != 0 {
				cocoa.addMethod(d, sel("userNotificationCenter:willPresentNotification:withCompletionHandler:"), cfunc.Callback5(unWillPresent), &cstring("v@:@@@?")[0])
				cocoa.addMethod(d, sel("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:"), cfunc.Callback5(unDidReceive), &cstring("v@:@@@?")[0])
				cocoa.registerClass(d)
			}
			send(n.center, "setDelegate:", send(class("AvridNotificationDelegate"), "new"))
			const customDismissAction = 1
			empty := send(class("NSArray"), "array")
			cat := send(class("UNNotificationCategory"), "categoryWithIdentifier:actions:intentIdentifiers:options:",
				nsString(unCategory), empty, empty, customDismissAction)
			send(n.center, "setNotificationCategories:", send(class("NSSet"), "setWithObject:", cat))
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

// unDidReceive takes the user's answer to a notification: clicking it,
// which also takes it away, or dismissing it.
func unDidReceive(self, cmd, center, response, handler uintptr) uintptr {
	id := goString(send(send(send(response, "notification"), "request"), "identifier"))
	action := goString(send(response, "actionIdentifier"))
	n := &unNotes
	n.mu.Lock()
	fn := n.events[id]
	if fn != nil && (action == unDefaultAction || action == unDismissAction) {
		delete(n.events, id)
	}
	n.mu.Unlock()
	if fn != nil {
		switch action {
		case unDefaultAction:
			fn(NotificationClick)
			fn(NotificationClose)
		case unDismissAction:
			fn(NotificationClose)
		}
	}
	callBlock(handler, 0)
	return 0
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
	send(content, "setCategoryIdentifier:", nsString(unCategory))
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
