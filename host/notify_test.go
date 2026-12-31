package host

import "strconv"

// eventName is e as the notification tests log it: ":click", ":close",
// or ":click" and the index of the action clicked.
func eventName(e NotificationEvent) string {
	switch {
	case e == NotificationClose:
		return ":close"
	case e.Action() >= 0:
		return ":click" + strconv.Itoa(e.Action())
	}
	return ":click"
}
