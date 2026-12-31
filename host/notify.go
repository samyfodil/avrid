package host

import (
	"image"

	"github.com/samyfodil/avrid/internal/resample"
	"github.com/samyfodil/avrid/window"
)

// A notification and what the user does with it are package window's,
// which the browser hands its pages' notifications as.
type (
	Notification       = window.Notification
	NotificationAction = window.NotificationAction
	NotificationEvent  = window.NotificationEvent
)

const (
	NotificationClick = window.NotificationClick
	NotificationClose = window.NotificationClose
)

// NotificationActionClick is the user clicking the button of
// Notification.Actions[i].
func NotificationActionClick(i int) NotificationEvent { return window.NotificationActionClick(i) }

// Notification permission states, as js names them.
const (
	notifyGranted = "granted"
	notifyDenied  = "denied"
	notifyDefault = "default"
)

// ShowNotification shows n as the system's notification, in place of the
// one shown with its ID if that is still shown, and calls events, on a
// goroutine of the package's, as the user clicks it and once it closes:
// on Linux through the desktop's notification server
// (org.freedesktop.Notifications), on Windows as a toast, or a balloon
// of an icon in the notification area where there are none, and on macOS
// through the user notification center, which shows those of a program in an app bundle. A
// notification asked to be silent makes no sound; the others make the
// system's, as Chrome's do. It fails where the system shows none.
func ShowNotification(n Notification, events func(NotificationEvent)) error {
	return showNotification(n, events)
}

// CloseNotification closes the notification shown with id, if it is
// still shown.
func CloseNotification(id string) error { return closeNotification(id) }

// RequestNotificationPermission asks the user whether the pages of
// origin may show notifications, as Chrome's prompt does, with a question
// dialog: "granted" if they answer yes, "denied" if no. Where the system
// itself asks, as macOS does of a program once, its answer counts too.
func RequestNotificationPermission(origin string) (string, error) {
	if err := notificationsAllowed(); err != nil {
		return notifyDenied, err
	}
	yes, err := Message(QuestionMessage, "Notifications", origin+" wants to show notifications.", false)
	if err != nil {
		return notifyDefault, err
	}
	if yes {
		return notifyGranted, nil
	}
	return notifyDenied, nil
}

// ShowNotification, CloseNotification and RequestNotificationPermission
// are the package's, for the window's pages, as a browser.Window that
// shows notifications has them.
func (w *Window) ShowNotification(n Notification, events func(NotificationEvent)) error {
	return ShowNotification(n, events)
}

func (w *Window) CloseNotification(id string) error { return CloseNotification(id) }

func (w *Window) RequestNotificationPermission(origin string) (string, error) {
	return RequestNotificationPermission(origin)
}

// fitImage is img scaled down to fit in w×h, keeping its shape, as
// Chrome's ResizeImageToFdoMaxSize scales it, with Lanczos-3.
func fitImage(img *image.NRGBA, w, h int) *image.NRGBA {
	fw, fh, ok := resample.Fit(img.Rect.Dx(), img.Rect.Dy(), w, h)
	if !ok {
		return img
	}
	return resample.Unpremultiplied(resample.Resize(resample.Premultiplied(img), resample.Lanczos3, fw, fh))
}
