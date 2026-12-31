package browser

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/internal/resample"
	"github.com/samyfodil/avrid/window"
)

// mockNotifier records what it is asked to show, and fires its events
// as the test asks.
type mockNotifier struct {
	mu     sync.Mutex
	shown  []window.Notification
	events map[string]func(window.NotificationEvent)
	closed []string
	asked  []string
	fail   bool
}

func (m *mockNotifier) Show(_ context.Context, n window.Notification, events func(window.NotificationEvent)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("no server")
	}
	m.shown = append(m.shown, n)
	if m.events == nil {
		m.events = map[string]func(window.NotificationEvent){}
	}
	m.events[n.ID] = events
	return nil
}

func (m *mockNotifier) Close(_ context.Context, id string) error {
	m.mu.Lock()
	m.closed = append(m.closed, id)
	fn := m.events[id]
	m.mu.Unlock()
	// As a notification server says it closed.
	if fn != nil {
		fn(window.NotificationClose)
	}
	return nil
}

func (m *mockNotifier) RequestPermission(_ context.Context, origin string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, origin)
	return "granted", nil
}

// fire fires e on the last notification shown with title.
func (m *mockNotifier) fire(t *testing.T, title string, e window.NotificationEvent) {
	t.Helper()
	m.mu.Lock()
	var fn func(window.NotificationEvent)
	for _, n := range slices.Backward(m.shown) {
		if n.Title == title {
			fn = m.events[n.ID]
			break
		}
	}
	m.mu.Unlock()
	if fn == nil {
		t.Fatalf("no notification %q shown", title)
	}
	fn(e)
}

func (m *mockNotifier) last(t *testing.T) window.Notification {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.shown) == 0 {
		t.Fatal("nothing shown")
	}
	return m.shown[len(m.shown)-1]
}

// TestNotifications checks the notifications pages show through their
// context's Notifier: the permission asked of it, what each is shown
// with, its icon loaded and scaled down to fit 320×320 and its origin's
// and tag's ID, and its events in the order Chrome 143 fires them for
// the same steps on a notification server, the next of a tag closing the
// one before, in another page too, a click activating the page, a close
// from the page or the system, and an error where it cannot show.
func TestNotifications(t *testing.T) {
	var icon bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for i := range img.Pix {
		img.Pix[i] = []byte{255, 0, 0, 255}[i%4]
	}
	png.Encode(&icon, img)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.png" {
			time.Sleep(300 * time.Millisecond)
		}
		if r.URL.Path == "/icon.png" || r.URL.Path == "/slow.png" {
			w.Header().Set("Content-Type", "image/png")
			w.Write(icon.Bytes())
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<script>
window.log = [];
window.watch = n => { for (const t of ['show', 'error', 'close', 'click']) n.addEventListener(t, () => log.push(n.title + ':' + t + (t === 'click' ? ':' + navigator.userActivation.isActive : ''))); return n; };
window.until = async s => { for (let i = 0; i < 500 && !log.includes(s); i++) await new Promise(r => setTimeout(r, 10)); return log.join(' '); };
</script>`))
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	nf := &mockNotifier{}
	c, err := b.NewContext(ContextOptions{Notifier: nf})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	open := func() *Page {
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := open()
	origin := strings.TrimSuffix(srv.URL, "/")
	if got := eval(t, p, `(async () => [Notification.permission, await Notification.requestPermission(), Notification.permission])()`); got != `["default","granted","granted"]` {
		t.Errorf("permission %s", got)
	}
	if !slices.Equal(nf.asked, []string{origin}) {
		t.Errorf("asked %v", nf.asked)
	}

	if got := eval(t, p, `watch(new Notification('a', { body: 'b', icon: 'icon.png', silent: true, requireInteraction: true, tag: 't', timestamp: 1000 })); until('a:show')`); got != `"a:show"` {
		t.Errorf("a: %s", got)
	}
	n := nf.last(t)
	if n.ID != origin+"#t:t" || n.Title != "a" || n.Body != "b" || n.Origin != origin || !n.Silent || !n.RequireInteraction ||
		n.Dir != "auto" || !n.Timestamp.Equal(time.UnixMilli(1000)) || n.Badge != nil || n.Image != nil {
		t.Errorf("shown %+v", n)
	}
	if n.Icon == nil || n.Icon.Rect.Dx() != 320 || n.Icon.Rect.Dy() != 160 || n.Icon.NRGBAAt(5, 5) != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("icon %v", n.Icon)
	}

	// A tag's next notification closes the one before it shows, in
	// another page of the context too.
	q := open()
	if got := eval(t, q, `watch(new Notification('a2', { tag: 't' })); until('a2:show')`); got != `"a2:show"` {
		t.Errorf("a2: %s", got)
	}
	if got := eval(t, p, `until('a:close')`); got != `"a:show a:close"` {
		t.Errorf("a after a2: %s", got)
	}
	if n := nf.last(t); n.ID != origin+"#t:t" {
		t.Errorf("a2's ID %q", n.ID)
	}

	nf.fire(t, "a2", window.NotificationClick)
	if got := eval(t, q, `until('a2:click:true')`); got != `"a2:show a2:click:true"` {
		t.Errorf("a2 clicked: %s", got)
	}
	nf.fire(t, "a2", window.NotificationClose)
	nf.fire(t, "a2", window.NotificationClick)
	if got := eval(t, q, `until('a2:close')`); got != `"a2:show a2:click:true a2:close"` {
		t.Errorf("a2 closed: %s", got)
	}

	if got := eval(t, p, `window.c = watch(new Notification('c')); until('c:show')`); got != `"a:show a:close c:show"` {
		t.Errorf("c: %s", got)
	}
	cid := nf.last(t).ID
	if !strings.HasPrefix(cid, origin+"#n:") {
		t.Errorf("c's ID %q", cid)
	}
	if got := eval(t, p, `c.close(); c.close(); until('c:close')`); got != `"a:show a:close c:show c:close"` {
		t.Errorf("c closed: %s", got)
	}
	nf.mu.Lock()
	closed := slices.Clone(nf.closed)
	nf.mu.Unlock()
	if !slices.Equal(closed, []string{cid}) {
		t.Errorf("closed %v, want %s", closed, cid)
	}

	// Two of a tag made at once show in the order they were made, as
	// Chrome 143 shows them, though the first's icon loads last.
	if got := eval(t, p, `log.length = 0; watch(new Notification('s1', { tag: 's', icon: 'slow.png' })); watch(new Notification('s2', { tag: 's' })); until('s2:show')`); got != `"s1:show s1:close s2:show"` {
		t.Errorf("s1 and s2: %s", got)
	}

	nf.mu.Lock()
	nf.fail = true
	nf.mu.Unlock()
	if got := eval(t, p, `watch(new Notification('e')); until('e:error')`); !strings.HasSuffix(got, ` e:error"`) {
		t.Errorf("e: %s", got)
	}
}

// notifyingWindow is a window that shows notifications, as host.Window
// does.
type notifyingWindow struct {
	*headless
	m *mockNotifier
}

func (w notifyingWindow) ShowNotification(n window.Notification, events func(window.NotificationEvent)) error {
	return w.m.Show(context.Background(), n, events)
}

func (w notifyingWindow) CloseNotification(id string) error {
	return w.m.Close(context.Background(), id)
}

func (w notifyingWindow) RequestNotificationPermission(origin string) (string, error) {
	return w.m.RequestPermission(context.Background(), origin)
}

// TestWindowNotifier checks a tab with no Notifier shows notifications in
// its window, where the window shows them, as Run relays it too, and
// with neither has none.
func TestWindowNotifier(t *testing.T) {
	m := &mockNotifier{}
	w := notifyingWindow{&headless{w: 100, h: 100}, m}
	b, err := New(w, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, win := range []Window{w, &relay{Window: w}} {
		b.win = win
		nf := b.notifier()
		if nf == nil {
			t.Fatalf("%T: no notifier", win)
		}
		if state, err := nf.RequestPermission(context.Background(), "https://x.test"); err != nil || state != "granted" {
			t.Errorf("%T: asked %q %v", win, state, err)
		}
	}
	b.win = &headless{w: 100, h: 100}
	if nf := b.notifier(); nf != nil {
		t.Errorf("a headless window's notifier %T", nf)
	}
	own := &mockNotifier{}
	b.opt.Notifier = own
	if nf := b.notifier(); nf != Notifier(own) {
		t.Errorf("Options.Notifier not taken: %T", nf)
	}
}

// TestPersistentNotifications checks a service worker registration's
// notifications through the context's Notifier, as Chrome 143 shows them
// on a notification server of the test's own: under the ID of the
// origin and tag, with their buttons and the buttons' icons, scaled to
// fit 128×128; a click on a button reaching the worker's
// notificationclick with its action, after the page that showed it
// closed, where the worker opens a page of the context, told of as
// Context.OnPage tells, an SVG icon drawn to fill its box; and a click on a page's notification once the
// page is gone opening a page of its origin and closing it, as
// NonPersistentNotificationHandler does.
func TestPersistentNotifications(t *testing.T) {
	var icon bytes.Buffer
	png.Encode(&icon, image.NewNRGBA(image.Rect(0, 0, 256, 128)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(icon.Bytes())
		case "/b.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1"><rect width="2" height="1" fill="red"/></svg>`))
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`self.oninstall = () => self.skipWaiting();
self.onnotificationclick = e => e.waitUntil(clients.openWindow('/opened.html?' + e.action));`))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<title>` + r.URL.Path + `</title><script>
window.ready = navigator.serviceWorker.register('/sw.js').then(() => navigator.serviceWorker.ready);
</script>`))
		}
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	nf := &mockNotifier{}
	c, err := b.NewContext(ContextOptions{Notifier: nf, Permissions: []string{"notifications"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	origin := strings.TrimSuffix(srv.URL, "/")
	if got := eval(t, p, `ready.then(r => r.showNotification('p', { tag: 't', actions: [{ action: 'a', title: 'A', icon: '/a.png' }, { action: 'b', title: 'B', icon: '/b.svg' }] })).then(() => 'shown')`); got != `"shown"` {
		t.Fatalf("showNotification: %s", got)
	}
	n := nf.last(t)
	if n.ID != "p#"+origin+"#1t" || len(n.Actions) != 2 || n.Actions[0].Title != "A" || n.Actions[1].Title != "B" || n.Actions[1].Icon == nil || n.Actions[1].Icon.Rect.Dx() != 128 ||
		n.Actions[0].Icon == nil || n.Actions[0].Icon.Rect.Dx() != 128 || n.Actions[0].Icon.Rect.Dy() != 64 {
		t.Errorf("shown %+v", n)
	}
	if got := eval(t, p, `watch = new Notification('np'); new Promise(r => watch.onshow = () => r('np shown'))`); got != `"np shown"` {
		t.Fatalf("np: %s", got)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	opened, err := c.ExpectPage(ctx, func() error {
		nf.fire(t, "p", window.NotificationActionClick(1))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := opened.URL(ctx); got != srv.URL+"/opened.html?b" {
		t.Errorf("opened %s", got)
	}

	gone, err := c.ExpectPage(ctx, func() error {
		nf.fire(t, "np", window.NotificationClick)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := gone.URL(ctx); got != srv.URL+"/" {
		t.Errorf("np's click opened %s", got)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		nf.mu.Lock()
		closed := slices.Contains(nf.closed, nf.shown[1].ID)
		nf.mu.Unlock()
		if closed {
			return
		}
	}
	t.Error("np not closed after its page was gone")
}

// TestSVGNotificationIcon checks an SVG icon drawn as Chrome 143 draws a
// notification's, to fill 320×320, then scaled to fit 200×100 as Chrome
// hands it to a notification server, against the picture Chrome handed
// one.
func TestSVGNotificationIcon(t *testing.T) {
	src, err := os.ReadFile("testdata/notify/icon.svg")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/notify/icon.chrome.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	chrome, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	want := image.NewNRGBA(chrome.Bounds())
	draw.Draw(want, want.Rect, chrome, image.Point{}, draw.Src)
	img := svgPicture(src, noteIconSize)
	if img == nil || img.Rect.Size() != noteIconSize {
		t.Fatalf("drawn %v", img)
	}
	got := resample.Unpremultiplied(resample.Resize(resample.Premultiplied(img), resample.Lanczos3, 100, 100))
	for i := range got.Pix {
		if d := int(got.Pix[i]) - int(want.Pix[i]); d > 2 || d < -2 {
			t.Fatalf("at %d,%d: %v, want %v", i/4%100, i/4/100, got.Pix[i&^3:][:4], want.Pix[i&^3:][:4])
		}
	}
}
