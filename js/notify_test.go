package js

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// runNotifications runs testdata/notifications/name.js at u, a page its
// report call reports to, and returns what it reported.
func runNotifications(t *testing.T, name, u string, opt Options, l *logger) string {
	t.Helper()
	src, err := os.ReadFile("testdata/notifications/" + name + ".js")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open([]byte(`<script>const report = s => console.log(s);</script><script>`+string(src)+`</script>`),
		page.Options{Width: 100, Height: 100, BaseURL: u}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 100 {
		r.Advance(10 * time.Millisecond)
	}
	return strings.Join(l.out, "|")
}

// TestNotificationsNowhere checks the events of notifications and the
// asking for their permission with nothing to show them against Chrome
// 143's, run headless on a session bus with a notification server that
// shows them: show as each shows, in the order they were made, none for
// a close() before it showed, close for one closed and for one a tag's
// next took the place of, before that one's show, and error for each in
// an insecure context; and a permission asked for denied, its statuses
// told so before the promise settles.
func TestNotificationsNowhere(t *testing.T) {
	for _, c := range []struct {
		name, url   string
		permissions []string
		want        string
	}{
		{"events", "https://x.test/", []string{"notifications"}, "perm:granted sync a:show b:show closed-a a:close c:show c:close d:show d:close e:show"},
		{"events", "http://x.test/", []string{"notifications"}, "perm:denied sync a:error b:error closed-a c:error d:error e:error"},
		{"perm", "https://x.test/", nil, "perm:default query:prompt error change:denied cb:denied req:denied:denied:denied after:denied:denied error again:denied"},
		{"perm", "https://x.test/", []string{"notifications"}, "perm:granted query:granted show cb:granted req:granted:granted:granted after:granted:granted show again:granted"},
		{"perm", "http://x.test/", nil, "perm:denied query:denied error cb:denied req:denied:denied:denied after:denied:denied error again:denied"},
	} {
		l := &logger{t: t}
		opt := l.opt()
		opt.Permissions = c.permissions
		if got := runNotifications(t, c.name, c.url, opt, l); got != "log: "+c.want {
			t.Errorf("%s at %s with %v:\n got %s\nwant %s", c.name, c.url, c.permissions, got, c.want)
		}
	}
}

// TestNotificationsAsked checks a permission the user grants, or decides
// nothing on, as NotifyPermission answers: the same steps as the denial
// Chrome gives, with what they decided, which the origin keeps.
func TestNotificationsAsked(t *testing.T) {
	for answer, want := range map[string]string{
		NotificationsGranted: "perm:default query:prompt error change:granted cb:granted req:granted:granted:granted after:granted:granted show again:granted",
		NotificationsDefault: "perm:default query:prompt error cb:default req:default:default:prompt after:prompt:prompt error again:default",
	} {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = NewOrigins()
		var asked []string
		opt.NotifyPermission = func(origin string, done func(string)) {
			asked = append(asked, origin)
			done(answer)
		}
		if got := runNotifications(t, "perm", "https://x.test/", opt, l); got != "log: "+want {
			t.Errorf("answered %s:\n got %s\nwant %s", answer, got, want)
		}
		if answer == NotificationsDefault && len(asked) != 2 || answer == NotificationsGranted && len(asked) != 1 || asked[0] != "https://x.test" {
			t.Errorf("answered %s: asked %v", answer, asked)
		}
		if got := opt.Origins.notifyPermission("https://x.test"); answer == NotificationsGranted && got != answer || answer == NotificationsDefault && got != "" {
			t.Errorf("answered %s: the origin keeps %q", answer, got)
		}
	}
}

// TestNotificationsShown checks the notifications Notify is handed and
// the events it fires on them: their options, resolved against the
// document, show, a click, which activates the page as Chrome's
// Notification::OnClick does, and close, once, after which nothing more
// fires; close() closes one only once it shows.
func TestNotificationsShown(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Permissions = []string{"notifications"}
	type shown struct {
		n      Notification
		event  func(string)
		closed int
	}
	var all []*shown
	opt.Notify = func(n Notification, event func(string)) func() {
		s := &shown{n: n, event: event}
		all = append(all, s)
		return func() { s.closed++ }
	}
	r, err := Open([]byte(`<script>
		window.log = [];
		window.watch = n => { for (const t of ['show', 'error', 'close', 'click']) n.addEventListener(t, () => log.push(n.title + ':' + t + (t === 'click' ? ':' + navigator.userActivation.isActive : ''))); return n; };
		window.a = watch(new Notification('a', { body: 'b', tag: 't', icon: 'i.png', badge: '/b.png', image: 'https://y.test/m.png', silent: true, requireInteraction: true, dir: 'rtl', lang: 'fr', timestamp: 5 }));
		a.close();
	</script>`), page.Options{Width: 100, Height: 100, BaseURL: "https://x.test/d/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(time.Millisecond)
	if len(all) != 1 {
		t.Fatalf("shown %d", len(all))
	}
	want := Notification{Title: "a", Body: "b", Dir: "rtl", Lang: "fr", Tag: "t", Icon: "https://x.test/d/i.png", Badge: "https://x.test/b.png",
		Image: "https://y.test/m.png", Silent: true, RequireInteraction: true, Timestamp: 5, Origin: "https://x.test"}
	if all[0].n != want {
		t.Errorf("shown %+v\nwant %+v", all[0].n, want)
	}
	if all[0].closed != 0 {
		t.Error("close() before it showed closed it")
	}
	ev := all[0].event
	ev("show")
	ev("click")
	if _, err := r.Run("t.js", `a.close(); a.close();`); err != nil {
		t.Fatal(err)
	}
	if all[0].closed != 1 {
		t.Errorf("closed %d times", all[0].closed)
	}
	ev("close")
	ev("click")
	ev("close")
	r.Advance(time.Millisecond)
	v, err := r.Run("t.js", `log.join(' ')`)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.String(); got != "a:show a:click:true a:close" {
		t.Errorf("events %q", got)
	}
	if _, err := r.Run("t.js", `watch(new Notification('e'))`); err != nil {
		t.Fatal(err)
	}
	r.Advance(time.Millisecond)
	all[1].event("error")
	all[1].event("show")
	if v, err := r.Run("t.js", `log.join(' ')`); err != nil || !strings.HasSuffix(v.String(), " e:error") {
		t.Errorf("error: %v %v", v, err)
	}
}
