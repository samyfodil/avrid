package host

import (
	"errors"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Where toasts cannot be shown, before Windows 10, a program's
// notifications are balloons of an icon of its own in the notification
// area. The icon is there while a notification is shown, and shows one at
// a time: the next takes the place of the one before, which closes. Its
// messages come to a window of its own on a thread of its own.

var (
	getMessageW = user32.NewProc("GetMessageW")
	loadIconW   = user32.NewProc("LoadIconW")
)

// noteMessage is the message the notification area sends the icon's
// window, its lParam's low word what happened.
const noteMessage = 0x8002 // WM_APP+2

// The events of a balloon, NIN_BALLOONSHOW, NIN_BALLOONHIDE,
// NIN_BALLOONTIMEOUT and NIN_BALLOONUSERCLICK.
const (
	ninBalloonShow      = 0x402
	ninBalloonHide      = 0x403
	ninBalloonTimeout   = 0x404
	ninBalloonUserClick = 0x405
)

// A noteIcon is the icon notifications show as balloons of: its window,
// the balloon shown, whether the next it hides or times out is the one
// shown before, which a new one took the place of, and the system's icon
// it shows where a notification has none.
type noteIcon struct {
	once    sync.Once
	err     error
	hwnd    uintptr
	created uintptr

	mu      sync.Mutex
	data    notifyIconData
	added   bool
	cur     *win32Note
	waiting bool
	appIcon uintptr
}

var win32Notes noteIcon

// A win32Note is a notification shown: its ID and what its events go to.
type win32Note struct {
	id     string
	events func(NotificationEvent)
}

// startNotes makes the icon's window on a thread of its own, which takes
// its messages.
func startNotes() error {
	n := &win32Notes
	n.once.Do(func() {
		ready := make(chan error, 1)
		go func() {
			runtime.LockOSThread()
			inst, _, err := getModuleHandle.Call(0)
			if inst == 0 {
				ready <- err
				return
			}
			name := windows.StringToUTF16Ptr("avridNotify")
			wc := struct {
				size, style            uint32
				proc                   uintptr
				clsExtra, wndExtra     int32
				inst, icon, cur, brush uintptr
				menu, class            *uint16
				iconSm                 uintptr
			}{proc: syscall.NewCallback(noteProc), inst: inst, class: name}
			wc.size = uint32(unsafe.Sizeof(wc))
			if r, _, err := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
				ready <- err
				return
			}
			hwnd, _, err := createWindowEx.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, 0, inst, 0)
			if hwnd == 0 {
				ready <- err
				return
			}
			n.created, _, _ = registerWindowMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
			n.hwnd = hwnd
			ready <- nil
			var m msg
			for {
				if r, _, _ := getMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
					return
				}
				translateMessage.Call(uintptr(unsafe.Pointer(&m)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
			}
		}()
		n.err = <-ready
	})
	return n.err
}

func noteProc(hwnd, m, wParam, lParam uintptr) uintptr {
	n := &win32Notes
	switch {
	case m == noteMessage:
		var no *win32Note
		click := false
		n.mu.Lock()
		switch lParam & 0xffff {
		case ninBalloonShow:
			n.waiting = false
		case ninBalloonUserClick:
			no, click = n.cur, true
			n.closed()
		case ninBalloonHide, ninBalloonTimeout:
			if n.waiting {
				n.waiting = false
			} else {
				no = n.cur
				n.closed()
			}
		}
		n.mu.Unlock()
		if no != nil {
			if click {
				no.events(NotificationClick)
			}
			no.events(NotificationClose)
		}
		return 0
	case m == n.created && m != 0:
		n.mu.Lock()
		if n.added {
			shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&n.data)))
		}
		n.mu.Unlock()
		return 0
	}
	r, _, _ := defWindowProc.Call(hwnd, m, wParam, lParam)
	return r
}

// closed forgets the balloon shown, which went away, and takes the icon
// out of the notification area, win32Notes.mu held.
func (n *noteIcon) closed() {
	n.cur = nil
	if n.added {
		shellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&n.data)))
		n.added = false
	}
	for _, h := range []*uintptr{&n.data.icon, &n.data.balloonIcon} {
		if *h != 0 && *h != n.appIcon {
			destroyIcon.Call(*h)
		}
		*h = 0
	}
}

func copyUTF16(dst []uint16, s string) {
	clear(dst)
	u, _ := windows.UTF16FromString(s)
	if len(u) > 0 {
		u = u[:len(u)-1]
	}
	copy(dst[:len(dst)-1], u)
}

func showNotification(no Notification, events func(NotificationEvent)) error {
	if startToasts() == nil {
		return toasts.show(no, events)
	}
	return showBalloon(no, events)
}

func closeNotification(id string) error {
	if startToasts() == nil {
		return toasts.closeID(id)
	}
	return closeBalloon(id)
}

func showBalloon(no Notification, events func(NotificationEvent)) error {
	if err := startNotes(); err != nil {
		return err
	}
	n := &win32Notes
	n.mu.Lock()
	old := n.cur
	if old != nil {
		n.cur = nil
	}
	d := &n.data
	d.size, d.hwnd, d.id = uint32(unsafe.Sizeof(*d)), n.hwnd, 1
	const nifMessage, nifIcon, nifTip, nifInfo = 1, 2, 4, 0x10
	d.callbackMessage = noteMessage
	for _, h := range []*uintptr{&d.icon, &d.balloonIcon} {
		if *h != 0 && *h != n.appIcon {
			destroyIcon.Call(*h)
		}
		*h = 0
	}
	const niifUser, niifNoSound, niifLargeIcon, niifRespectQuietTime = 4, 0x10, 0x20, 0x80
	d.infoFlags = niifRespectQuietTime
	if no.Icon != nil {
		img := iconImage(no.Icon)
		d.icon, _ = win32Icon(img, smCxSmIcon)
		if d.balloonIcon, _ = win32Icon(img, smCxIcon); d.balloonIcon != 0 {
			d.infoFlags |= niifUser | niifLargeIcon
		}
	}
	if d.icon == 0 {
		// IDI_APPLICATION, which is the system's and not destroyed.
		if n.appIcon == 0 {
			n.appIcon, _, _ = loadIconW.Call(0, 32512)
		}
		d.icon = n.appIcon
	}
	if no.Silent {
		d.infoFlags |= niifNoSound
	}
	copyUTF16(d.tip[:], no.Title)
	copyUTF16(d.infoTitle[:], no.Title)
	text := no.SourceText()
	if no.Body != "" {
		text += "\n" + no.Body
	}
	if text == "" {
		text = " "
	}
	copyUTF16(d.info[:], text)
	d.flags = nifMessage | nifIcon | nifTip
	if !n.added {
		if r, _, _ := shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(d))); r == 0 {
			n.mu.Unlock()
			if old != nil {
				old.events(NotificationClose)
			}
			return errors.New("host: the system has no notification area to show notifications in")
		}
		n.added = true
		const nimSetVersion, notifyIconVersion4 = 4, 4
		d.version = notifyIconVersion4
		shellNotifyIcon.Call(nimSetVersion, uintptr(unsafe.Pointer(d)))
	}
	d.flags |= nifInfo
	r, _, err := shellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(d)))
	if r != 0 {
		n.cur = &win32Note{id: no.ID, events: events}
		n.waiting = old != nil
	}
	n.mu.Unlock()
	if old != nil {
		old.events(NotificationClose)
	}
	if r == 0 {
		return err
	}
	return nil
}

func closeBalloon(id string) error {
	n := &win32Notes
	n.mu.Lock()
	no := n.cur
	if no == nil || no.id != id {
		n.mu.Unlock()
		return nil
	}
	n.closed()
	n.mu.Unlock()
	no.events(NotificationClose)
	return nil
}

func notificationsAllowed() error { return nil }
