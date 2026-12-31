package js

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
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
// fires; close() closes one only once it shows; and the page's events
// reported unheard once it closed.
func TestNotificationsShown(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Permissions = []string{"notifications"}
	type shown struct {
		n      Notification
		event  func(string) bool
		closed int
	}
	var all []*shown
	opt.Notify = func(n Notification, event func(string) bool) func() {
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
	if !reflect.DeepEqual(all[0].n, want) {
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
	if !all[1].event("click") {
		t.Error("an event of an open page not heard")
	}
	r.Close()
	if all[1].event("click") {
		t.Error("an event of a closed page heard")
	}
}

// TestPersistentNotifications checks the notifications a service worker
// registration shows and what the user does with them, against what
// Chrome 143 does on a notification server of the test's own: each shown
// through NotifyPersistent under its tag's ID, the next of the tag taking
// its place without closing it; a click firing notificationclick at the
// worker with the action of the button clicked, a close notificationclose,
// after which getNotifications lists it no more; the click letting the
// worker open a window, its client resolved, null for another origin's,
// or focus one, until the event ends; close() closing it without an
// event; and a click once the origin may no longer show notifications
// closing it.
func TestPersistentNotifications(t *testing.T) {
	dir := filepath.Join("testdata", "serviceworker", "notify")
	origins := NewOrigins()
	origins.setNotifyPermission("http://127.0.0.1:8792", NotificationsGranted)
	type shown struct {
		n      Notification
		event  func(string, int)
		closed bool
	}
	var mu sync.Mutex
	var all []*shown
	var opened []*Runtime
	var logs []*logger
	var opt Options
	open := func(u string) (*Runtime, *logger) {
		l := &logger{t: t}
		o := opt
		o.Console = l.opt().Console
		r, err := Open([]byte("<!doctype html>"), page.Options{Width: 100, Height: 100, BaseURL: u}, o)
		if err != nil {
			t.Fatal(err)
		}
		return r, l
	}
	opt = Options{Origins: origins, Fetch: swServe(dir), Languages: []string{"en-US"}, Error: func(err error) { t.Errorf("script error: %v", err) },
		NotifyPersistent: func(n Notification, done func(error), event func(string, int)) func() {
			s := &shown{n: n, event: event}
			mu.Lock()
			all = append(all, s)
			mu.Unlock()
			done(nil)
			return func() {
				mu.Lock()
				s.closed = true
				mu.Unlock()
			}
		},
		OpenWindow: func(u string, done func(bool)) {
			mu.Lock()
			defer mu.Unlock()
			r, l := open(u)
			opened, logs = append(opened, r), append(logs, l)
			done(true)
		}}
	src, err := os.ReadFile(filepath.Join(dir, "clicks.html"))
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	o := opt
	o.Console = l.opt().Console
	r, err := Open(src, page.Options{Width: 100, Height: 100, BaseURL: "http://127.0.0.1:8792/clicks.html"}, o)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer func() {
		for _, o := range opened {
			o.Close()
		}
	}()
	until := func(s string) {
		t.Helper()
		for end := time.Now().Add(time.Minute); time.Now().Before(end); {
			r.Advance(5 * time.Millisecond)
			mu.Lock()
			for _, o := range opened {
				o.Advance(5 * time.Millisecond)
			}
			mu.Unlock()
			for _, o := range l.out {
				if strings.HasPrefix(o, "log: "+s) {
					return
				}
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("no %q in %q", s, l.out)
	}
	last := func(s string) string {
		for _, o := range slices.Backward(l.out) {
			if strings.HasPrefix(o, "log: "+s) {
				return strings.TrimPrefix(o, "log: ")
			}
		}
		return ""
	}
	note := func(title string) *shown {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range slices.Backward(all) {
			if s.n.Title == title {
				return s
			}
		}
		t.Fatalf("%s not shown", title)
		return nil
	}
	until("shown")
	p1 := note("p1")
	if p1.n.ID != "p#http://127.0.0.1:8792#1z" || p1.n.Origin != "http://127.0.0.1:8792" || !reflect.DeepEqual(p1.n.Actions, []NotificationAction{
		{Action: "a1", Title: "A1", Icon: "http://127.0.0.1:8792/a1.png"}, {Action: "a2", Title: "A2"}}) {
		t.Errorf("p1 shown as %+v", p1.n)
	}
	if id := note("p2").n.ID; !strings.HasPrefix(id, "p#http://127.0.0.1:8792#0") {
		t.Errorf("p2's ID %q", id)
	}

	const fields = ` null {"k":[1,2]} a1:http://127.0.0.1:8792/a1.png,a2: NotificationEvent false false true `
	p1.event("click", -1)
	until("click p1")
	if got := last("click p1"); got != "click p1 "+fields {
		t.Errorf("p1 clicked: %q", got)
	}
	p1.event("click", 1)
	until("click p1 a2")
	if got := last("click p1 a2"); got != "click p1 a2"+fields {
		t.Errorf("p1's a2 clicked: %q", got)
	}
	note("p2").event("close", -1)
	until("close p2")
	r.Run("t.js", "list()")
	until("list")
	if got := last("list"); got != "list open,openx,focus,late,denied,p1" {
		t.Errorf("after p2 closed: %q", got)
	}

	note("open").event("click", -1)
	until("click open")
	if got := last("click open"); !strings.HasSuffix(got, " opened http://127.0.0.1:8792/other.html,true,visible,WindowClient") {
		t.Errorf("open: %q", got)
	}
	note("openx").event("click", -1)
	until("click openx")
	if got := last("click openx"); !strings.HasSuffix(got, " openedx null") {
		t.Errorf("openx: %q", got)
	}
	note("focus").event("click", -1)
	until("click focus")
	if got := last("click focus"); !strings.HasSuffix(got, " focused http://127.0.0.1:8792/clicks.html true") {
		t.Errorf("focus: %q", got)
	}
	note("late").event("click", -1)
	until("late")
	if got := last("late"); got != "late InvalidAccessError: Failed to execute 'openWindow' on 'Clients': Not allowed to open a window." {
		t.Errorf("late: %q", got)
	}

	r.Run("t.js", "again()")
	until("again")
	if s := note("p1b"); s.n.ID != p1.n.ID || p1.closed {
		t.Errorf("p1b's ID %q, p1 closed %v", s.n.ID, p1.closed)
	}
	origins.setNotifyPermission("http://127.0.0.1:8792", NotificationsDenied)
	denied := note("denied")
	denied.event("click", -1)
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(time.Millisecond) {
		mu.Lock()
		c := denied.closed
		mu.Unlock()
		if c {
			break
		}
	}
	if !denied.closed {
		t.Error("a click once denied left it shown")
	}
	origins.setNotifyPermission("http://127.0.0.1:8792", NotificationsGranted)
	r.Run("t.js", "closeAll()")
	until("closed")
	if got := last("closed"); got != "closed 5" {
		t.Errorf("close(): %q", got)
	}
	for _, s := range []string{"p1b", "open", "openx", "focus", "late"} {
		if !note(s).closed {
			t.Errorf("%s not closed", s)
		}
	}
	r.Run("t.js", "list()")
	until("list ")
	if got := last("list"); got != "list " {
		t.Errorf("after close(): %q", got)
	}
	if got := last("close p"); got != "close p2 " {
		t.Errorf("close() fired %q", got)
	}
}
