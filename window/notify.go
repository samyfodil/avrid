package window

import (
	"image"
	"strings"
	"time"
)

// A Notification is a notification a page shows, as the system is asked
// to show it.
type Notification struct {
	// ID names it: a notification shown with the ID of one still shown
	// takes its place, as one of a page's with the tag of another does.
	ID string
	// Title and Body are its text, Dir the direction of that text,
	// "auto", "ltr" or "rtl", and Lang its language, "" if not known.
	Title, Body string
	Dir, Lang   string
	// Origin is the origin of the page that shows it, as
	// "https://example.com", which Chrome shows with it.
	Origin string
	// Icon, Badge and Image are its pictures, nil where it has none or
	// they failed to load, scaled down to fit 320×320, 96×96 and
	// 1800×900 px as Chrome scales them.
	Icon, Badge, Image *image.NRGBA
	// Silent asks for it to make no sound, and RequireInteraction for it
	// to stay until the user acts on it.
	Silent, RequireInteraction bool
	// Timestamp is the time it is about.
	Timestamp time.Time
}

// SourceText is the notification's origin as Chrome shows it beside a
// notification: without its scheme where that is http or https, as
// url_formatter::FormatUrlForSecurityDisplay with OMIT_HTTP_AND_HTTPS.
func (n Notification) SourceText() string {
	for _, p := range []string{"https://", "http://"} {
		if strings.HasPrefix(n.Origin, p) {
			return n.Origin[len(p):]
		}
	}
	return n.Origin
}

// A NotificationEvent is what the user did with a notification.
type NotificationEvent uint8

const (
	// NotificationClick is the user clicking it.
	NotificationClick NotificationEvent = iota + 1
	// NotificationClose is it closing, whoever closed it; nothing more
	// comes for it after that.
	NotificationClose
)
