//go:build !linux && !darwin && !windows

package host

func showNotification(Notification, func(NotificationEvent)) error { return ErrUnsupported }

func closeNotification(string) error { return nil }

func notificationsAllowed() error { return ErrUnsupported }
