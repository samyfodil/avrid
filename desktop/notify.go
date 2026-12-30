package desktop

import (
	"context"

	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

// systemNotifier shows the app's notifications as the system's: the
// app's own pages may show them without asking, other origins' are asked
// for.
type systemNotifier struct{}

func (systemNotifier) Show(_ context.Context, n window.Notification, events func(window.NotificationEvent)) error {
	return host.ShowNotification(n, events)
}

func (systemNotifier) Close(_ context.Context, id string) error { return host.CloseNotification(id) }

func (systemNotifier) RequestPermission(_ context.Context, origin string) (string, error) {
	if origin == Origin {
		return js.NotificationsGranted, nil
	}
	return host.RequestNotificationPermission(origin)
}
