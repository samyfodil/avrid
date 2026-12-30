package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/window"
)

// A Notifier shows the notifications a tab's pages show, as a system's
// notification server does, and asks the user whether an origin's pages
// may show them, as Chrome's permission prompt does.
//
// Show shows n, taking the place of the one shown with its ID if that
// is still shown, and returns once it is shown; events is called, on any
// goroutine, each time the user clicks it and once it closes, by the
// user, the system, the page or Close. Close closes the notification of
// an ID, if it is shown. RequestPermission returns what the user
// decided for origin: js.NotificationsGranted, js.NotificationsDenied,
// or js.NotificationsDefault if they decided nothing; an error leaves it
// default. Each runs on a goroutine of its own, the page going on
// meanwhile; ctx is done if the tab closes first. An error goes to
// Options.Error.
type Notifier interface {
	Show(ctx context.Context, n window.Notification, events func(window.NotificationEvent)) error
	Close(ctx context.Context, id string) error
	RequestPermission(ctx context.Context, origin string) (string, error)
}

// windowNotifier is a window that shows the system's notifications, as
// host.Window does.
type windowNotifier interface {
	ShowNotification(n window.Notification, events func(window.NotificationEvent)) error
	CloseNotification(id string) error
	RequestNotificationPermission(origin string) (string, error)
}

// notifier is the tab's Notifier: Options.Notifier, else its window
// where the window shows notifications, else nil. The window's methods
// need not run on its goroutine, so the relay Run puts in its place is
// looked through.
func (b *Tab) notifier() Notifier {
	if b.opt.Notifier != nil {
		return b.opt.Notifier
	}
	w := b.win
	if r, ok := w.(*relay); ok {
		w = r.Window
	}
	if wn, ok := w.(windowNotifier); ok {
		return windowNotifications{wn}
	}
	return nil
}

// windowNotifications is a Notifier of a window's notifications.
type windowNotifications struct{ w windowNotifier }

func (n windowNotifications) Show(_ context.Context, no window.Notification, events func(window.NotificationEvent)) error {
	return n.w.ShowNotification(no, events)
}

func (n windowNotifications) Close(_ context.Context, id string) error {
	return n.w.CloseNotification(id)
}

func (n windowNotifications) RequestPermission(_ context.Context, origin string) (string, error) {
	return n.w.RequestNotificationPermission(origin)
}

// notices are the notifications the pages of a context, or of tabs that
// share their storage, show: as Chrome's NotificationEventDispatcherImpl
// keeps them for a profile, by their IDs, the events of each going to
// the page that showed it last.
type notices struct {
	mu    sync.Mutex
	shown map[string]*notice
}

// A notice is a notification a page shows: the call that hands its
// events to the page's goroutine.
type notice struct {
	event func(string)
}

// take makes no the notification shown with id, returning the one it
// takes the place of, if any.
func (ns *notices) take(id string, no *notice) *notice {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	if ns.shown == nil {
		ns.shown = map[string]*notice{}
	}
	old := ns.shown[id]
	ns.shown[id] = no
	return old
}

// drop forgets no, if it is still what id shows, reporting whether it
// was.
func (ns *notices) drop(id string, no *notice) bool {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	if ns.shown[id] != no {
		return false
	}
	delete(ns.shown, id)
	return true
}

// is reports whether no is what id shows.
func (ns *notices) is(id string, no *notice) bool {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	return ns.shown[id] == no
}

// The sizes Chrome scales a notification's pictures down to fit, its
// kNotificationMaxIconSizePx, kNotificationMaxBadgeSizePx and
// kNotificationMaxImageWidthPx and HeightPx.
var (
	noteIconSize  = image.Pt(320, 320)
	noteBadgeSize = image.Pt(96, 96)
	noteImageSize = image.Pt(1800, 900)
)

// notify shows the notification n a page's script made through the tab's
// Notifier, as js.Options.Notify has it: it loads its pictures, as
// Blink's NotificationResourcesLoader does, then hands it to the
// Notifier under an ID of its origin and tag, or of its own if it has
// none, as NotificationIdGenerator names it, the one shown with that ID
// before closing first, as RegisterNonPersistentNotificationListener
// closes it.
func (b *Tab) notify(nf Notifier) func(js.Notification, func(string)) func() {
	return func(n js.Notification, event func(string)) func() {
		token := "t:" + n.Tag
		if n.Tag == "" {
			var r [16]byte
			rand.Read(r[:])
			token = "n:" + hex.EncodeToString(r[:])
		}
		id := n.Origin + "#" + token
		ns := b.notices()
		no := &notice{}
		// Events go to the page's goroutine; once closed, the page's
		// runtime has nothing more of it.
		no.event = func(kind string) { b.call(func() { event(kind) }) }
		ctx, cancel := context.WithCancel(context.Background())
		stop := b.stop
		go func() {
			select {
			case <-stop:
			case <-ctx.Done():
			}
			cancel()
		}()
		var pics [3]*Request
		for i, u := range []string{n.Icon, n.Badge, n.Image} {
			pics[i] = b.notePicture(u)
		}
		events := func(e window.NotificationEvent) {
			switch e {
			case window.NotificationClick:
				if ns.is(id, no) {
					no.event("click")
				}
			case window.NotificationClose:
				if ns.drop(id, no) {
					no.event("close")
					cancel()
				}
			}
		}
		// The tab's notifications are shown in the order they were made,
		// as the messages of Blink's NotificationManager come, whichever
		// loads its pictures first.
		prev, done := b.noteOrder, make(chan struct{})
		b.noteOrder = done
		panics.Go(func() {
			defer close(done)
			wn := window.Notification{ID: id, Title: n.Title, Body: n.Body, Dir: n.Dir, Lang: n.Lang, Origin: n.Origin,
				Silent: n.Silent, RequireInteraction: n.RequireInteraction, Timestamp: time.UnixMilli(int64(n.Timestamp))}
			for i, dst := range []**image.NRGBA{&wn.Icon, &wn.Badge, &wn.Image} {
				*dst = b.loadNotePicture(pics[i], []image.Point{noteIconSize, noteBadgeSize, noteImageSize}[i])
			}
			if prev != nil {
				select {
				case <-prev:
				case <-ctx.Done():
				}
			}
			if ctx.Err() != nil {
				return
			}
			if old := ns.take(id, no); old != nil {
				old.event("close")
			}
			if err := nf.Show(ctx, wn, events); err != nil {
				if ns.drop(id, no) {
					no.event("error")
				}
				cancel()
				b.logError(fmt.Errorf("notification: %w", err))
				return
			}
			if ns.is(id, no) {
				no.event("show")
			}
		}, func(err error) {
			if ns.drop(id, no) {
				no.event("error")
			}
			cancel()
			b.logError(fmt.Errorf("notification: %w", err))
		})
		// BlinkNotificationServiceImpl::CloseNonPersistentNotification
		// closes it and fires its close event without waiting for the
		// system to say it closed.
		return func() {
			if !ns.drop(id, no) {
				return
			}
			no.event("close")
			panics.Go(func() {
				defer cancel()
				if err := nf.Close(context.Background(), id); err != nil {
					b.logError(fmt.Errorf("notification: %w", err))
				}
			}, b.logError)
		}
	}
}

// notices are the notifications of the tab's context.
func (b *Tab) notices() *notices {
	if b.opt.notices == nil {
		b.opt.notices = &notices{}
	}
	return b.opt.notices
}

// notifyPermission asks the tab's Notifier whether origin may show
// notifications, as js.Options.NotifyPermission has it.
func (b *Tab) notifyPermission(nf Notifier) func(string, func(string)) {
	return func(origin string, done func(string)) {
		ctx, cancel := context.WithCancel(context.Background())
		stop := b.stop
		go func() {
			select {
			case <-stop:
			case <-ctx.Done():
			}
			cancel()
		}()
		panics.Go(func() {
			defer cancel()
			state, err := nf.RequestPermission(ctx, origin)
			if err != nil {
				b.logError(fmt.Errorf("notification permission: %w", err))
			}
			switch state {
			case js.NotificationsGranted, js.NotificationsDenied:
			default:
				state = js.NotificationsDefault
			}
			b.call(func() { done(state) })
		}, func(err error) {
			b.logError(fmt.Errorf("notification permission: %w", err))
			b.call(func() { done(js.NotificationsDefault) })
		})
	}
}

// notePicture is the request for a notification's picture at u, on the
// page's goroutine, nil for none: an image's, as
// NotificationResourcesLoader::LoadIcon makes it.
func (b *Tab) notePicture(u string) *Request {
	if u == "" {
		return nil
	}
	r := &Request{URL: u, Kind: page.KindImage, Dest: "image", Mode: "no-cors", Credentials: "include", Referrer: b.url,
		Timing: new(page.Timing), initiator: "other"}
	if b.rt != nil {
		r.ReferrerPolicy = b.rt.Page().ReferrerPolicy()
	}
	return r
}

// errNotePicture is a notification's picture that failed to load.
var errNotePicture = errors.New("browser: no picture")

// loadNotePicture fetches and decodes the picture r asks for, scaled down
// to fit max, as ThreadedIconLoader's DecodeAndResizeImage does; nil if
// there is none or it fails, as Chrome then shows the notification
// without it. SVG pictures are not drawn.
func (b *Tab) loadNotePicture(r *Request, fit image.Point) *image.NRGBA {
	if r == nil {
		return nil
	}
	var body []byte
	var err error
	if len(r.URL) >= 5 && strings.EqualFold(r.URL[:5], "data:") {
		body, _ = dataURLBody(r.URL)
	} else {
		body, err = b.gate.fetch(r)
		if err == nil && (r.got == nil || r.got.Status/100 != 2) {
			err = errNotePicture
		}
	}
	if err != nil || imgdec.Type(body) == "" {
		return nil
	}
	m, err := pagemem.New(64 << 20)
	if err != nil {
		return nil
	}
	defer m.Close()
	img, err := imgdec.DecodeStraight(body, pagemem.NewArena(m), pagemem.NewArena(m), 1<<22)
	if err != nil || img.W == 0 || img.H == 0 {
		return nil
	}
	w, h := int(img.W), int(img.H)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	src := m.Slice(img.Pix, uint32(img.Stride()*h))
	for y := range h {
		copy(out.Pix[y*out.Stride:y*out.Stride+4*w], src[y*img.Stride():])
	}
	return fitPicture(out, fit)
}

// fitPicture is img scaled down to fit in fit, keeping its shape, as
// DecodeAndResizeImage sizes it; each pixel the average of those it
// covers, weighted by their alpha, where Chrome resamples with
// skia::ImageOperations' RESIZE_GOOD.
func fitPicture(img *image.NRGBA, fit image.Point) *image.NRGBA {
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	scale := min(float64(fit.X)/float64(sw), float64(fit.Y)/float64(sh))
	if scale >= 1 {
		return img
	}
	w := min(max(int(scale*float64(sw)), 1), fit.X)
	h := min(max(int(scale*float64(sh)), 1), fit.Y)
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0 := y * sh / h
		y1 := max((y+1)*sh/h, y0+1)
		for x := range w {
			x0 := x * sw / w
			x1 := max((x+1)*sw/w, x0+1)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				p := img.Pix[img.PixOffset(x0, sy):]
				for range x1 - x0 {
					al := uint64(p[3])
					r, g, bl, a, n = r+uint64(p[0])*al, g+uint64(p[1])*al, bl+uint64(p[2])*al, a+al, n+1
					p = p[4:]
				}
			}
			o := dst.PixOffset(x, y)
			if a > 0 {
				dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2] = uint8(r/a), uint8(g/a), uint8(bl/a)
			}
			dst.Pix[o+3] = uint8(a / n)
		}
	}
	return dst
}
