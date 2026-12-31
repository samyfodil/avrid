package browser

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/internal/resample"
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
// the page that showed it last, or the registration it was shown for;
// and the last to be shown, which the next waits for.
type notices struct {
	mu    sync.Mutex
	shown map[string]*notice
	last  chan struct{}
}

// A notice is a notification a page shows: the call that hands its
// events to the page's goroutine, nil for a registration's.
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

// queue makes the next notification to show the last, returning the
// one before, nil if none, which it waits for, and done, which it
// closes once shown: they show in the order they were made, as the
// messages of Blink's NotificationManager come, whichever loads its
// pictures first.
func (ns *notices) queue() (prev, done chan struct{}) {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	prev, done = ns.last, make(chan struct{})
	ns.last = done
	return prev, done
}

// The sizes Chrome scales a notification's pictures down to fit, its
// kNotificationMaxIconSizePx, kNotificationMaxBadgeSizePx,
// kNotificationMaxImageWidthPx and HeightPx and
// kNotificationMaxActionIconSizePx.
var (
	noteIconSize   = image.Pt(320, 320)
	noteBadgeSize  = image.Pt(96, 96)
	noteImageSize  = image.Pt(1800, 900)
	noteActionSize = image.Pt(128, 128)
)

// untilStopped is a context done once stop closes or it is cancelled.
func untilStopped(stop chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if stop != nil {
		go func() {
			select {
			case <-stop:
			case <-ctx.Done():
			}
			cancel()
		}()
	}
	return ctx, cancel
}

// notify shows the notification n a page's script made through the tab's
// Notifier, as js.Options.Notify has it: it loads its pictures, as
// Blink's NotificationResourcesLoader does, then hands it to the
// Notifier under an ID of its origin and tag, or of its own if it has
// none, as NotificationIdGenerator names it, the one shown with that ID
// before closing first, as RegisterNonPersistentNotificationListener
// closes it. A click once the page that made it is gone opens a page of
// its origin and closes it, as NonPersistentNotificationHandler's
// DidDispatchClickEvent does.
func (b *Tab) notify(nf Notifier) func(js.Notification, func(string) bool) func() {
	ns, open := b.notices(), b.opt.openWindow
	return func(n js.Notification, event func(string) bool) func() {
		token := "t:" + n.Tag
		if n.Tag == "" {
			var r [16]byte
			rand.Read(r[:])
			token = "n:" + hex.EncodeToString(r[:])
		}
		id := n.Origin + "#" + token
		no := &notice{}
		stop := b.stop
		ctx, cancel := untilStopped(stop)
		gone := func() {
			if !ns.drop(id, no) {
				return
			}
			cancel()
			if open != nil {
				open(n.Origin+"/", func(bool) {})
			}
			panics.Go(func() {
				if err := nf.Close(context.Background(), id); err != nil {
					b.logError(fmt.Errorf("notification: %w", err))
				}
			}, b.logError)
		}
		// Events go to the page's goroutine; once closed, the page's
		// runtime has nothing more of it.
		no.event = func(kind string) {
			select {
			case <-stop:
				if kind == "click" {
					gone()
				}
				return
			default:
			}
			b.call(func() {
				if !event(kind) && kind == "click" {
					gone()
				}
			})
		}
		events := func(e window.NotificationEvent) {
			switch {
			case e.Click():
				if ns.is(id, no) {
					no.event("click")
				}
			case e == window.NotificationClose:
				if ns.drop(id, no) {
					no.event("close")
					cancel()
				}
			}
		}
		pics := b.notePictures(n, b.url, b.referrerPolicy())
		prev, done := ns.queue()
		panics.Go(func() {
			defer close(done)
			wn := b.loadNotePictures(n, pics)
			wn.ID = id
			if prev != nil {
				select {
				case <-prev:
				case <-ctx.Done():
				}
			}
			if ctx.Err() != nil {
				return
			}
			if old := ns.take(id, no); old != nil && old.event != nil {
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

// notifyPersistent shows the notification n a service worker
// registration shows through the tab's Notifier, as
// js.Options.NotifyPersistent has it: as notify does a page's, under the
// ID js names it by, but outliving the tab, its events going to js on
// the Notifier's goroutine, the one of its ID shown before giving its
// place without closing, and a click reporting the button clicked, as
// PersistentNotificationHandler takes them.
func (b *Tab) notifyPersistent(nf Notifier) func(js.Notification, func(error), func(string, int)) func() {
	ns := b.notices()
	return func(n js.Notification, done func(error), event func(string, int)) func() {
		id := n.ID
		no := &notice{}
		ctx, cancel := untilStopped(nil)
		events := func(e window.NotificationEvent) {
			switch {
			case e.Click():
				if ns.is(id, no) {
					event("click", e.Action())
				}
			case e == window.NotificationClose:
				if ns.drop(id, no) {
					event("close", -1)
					cancel()
				}
			}
		}
		// A worker has no page of its own to refer from: its pictures
		// are fetched with the origin as their referrer.
		pics := b.notePictures(n, n.Origin+"/", "")
		prev, shown := ns.queue()
		fail := func(err error) {
			ns.drop(id, no)
			cancel()
			b.logError(fmt.Errorf("notification: %w", err))
			done(err)
		}
		panics.Go(func() {
			defer close(shown)
			wn := b.loadNotePictures(n, pics)
			if prev != nil {
				<-prev
			}
			ns.take(id, no)
			if err := nf.Show(ctx, wn, events); err != nil {
				fail(err)
				return
			}
			done(nil)
		}, fail)
		return func() {
			if !ns.drop(id, no) {
				return
			}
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

// referrerPolicy is the referrer policy of the tab's document, on the
// tab's goroutine.
func (b *Tab) referrerPolicy() string {
	if b.rt == nil {
		return ""
	}
	return b.rt.Page().ReferrerPolicy()
}

// notePictures are the requests for the pictures of n, its icon, badge,
// image and its actions' icons, nil for each it has none of: images', as
// NotificationResourcesLoader::Start makes them, referred from referrer
// by policy.
func (b *Tab) notePictures(n js.Notification, referrer, policy string) []*Request {
	us := []string{n.Icon, n.Badge, n.Image}
	for _, a := range n.Actions {
		us = append(us, a.Icon)
	}
	rs := make([]*Request, len(us))
	for i, u := range us {
		if u != "" {
			rs[i] = &Request{URL: u, Kind: page.KindImage, Dest: "image", Mode: "no-cors", Credentials: "include", Referrer: referrer,
				ReferrerPolicy: policy, Timing: new(page.Timing), initiator: "other"}
		}
	}
	return rs
}

// loadNotePictures is n as the Notifier is handed it, with the pictures
// pics ask for loaded, each scaled to fit its size.
func (b *Tab) loadNotePictures(n js.Notification, pics []*Request) window.Notification {
	wn := window.Notification{ID: n.ID, Title: n.Title, Body: n.Body, Dir: n.Dir, Lang: n.Lang, Origin: n.Origin,
		Silent: n.Silent, RequireInteraction: n.RequireInteraction, Timestamp: time.UnixMilli(int64(n.Timestamp))}
	wn.Icon = b.loadNotePicture(pics[0], noteIconSize)
	wn.Badge = b.loadNotePicture(pics[1], noteBadgeSize)
	wn.Image = b.loadNotePicture(pics[2], noteImageSize)
	for i, a := range n.Actions {
		wn.Actions = append(wn.Actions, window.NotificationAction{Title: a.Title, Icon: b.loadNotePicture(pics[3+i], noteActionSize)})
	}
	return wn
}

// errNotePicture is a notification's picture that failed to load.
var errNotePicture = errors.New("browser: no picture")

// loadNotePicture fetches and decodes the picture r asks for, scaled down
// to fit max, as ThreadedIconLoader's DecodeAndResizeImage does, or an
// SVG one drawn to fill it, as DecodeSVGOnMainThread draws it; nil if
// there is none or it fails, as Chrome then shows the notification
// without it.
func (b *Tab) loadNotePicture(r *Request, fit image.Point) *image.NRGBA {
	if r == nil {
		return nil
	}
	var body []byte
	var typ string
	var err error
	if len(r.URL) >= 5 && strings.EqualFold(r.URL[:5], "data:") {
		body, typ = dataURLBody(r.URL)
	} else {
		body, err = b.gate.fetch(r)
		if err == nil && (r.got == nil || r.got.Status/100 != 2) {
			err = errNotePicture
		}
		if err == nil {
			typ, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(r.got.Header.Get("Content-Type"))), ";")
		}
	}
	if err != nil {
		return nil
	}
	if strings.TrimSpace(typ) == "image/svg+xml" {
		return svgPicture(body, fit)
	}
	if imgdec.Type(body) == "" {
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

// svgPicture is the SVG image src drawn in a box of size, as
// WebImage::DecodeSVG draws it with the box its container: as an image
// element of that size shows it, loading nothing else, as an SVG image
// loads nothing.
func svgPicture(src []byte, size image.Point) *image.NRGBA {
	doc := fmt.Sprintf(`<!doctype html><style>html,body{margin:0;background:transparent}img{display:block;width:%dpx;height:%dpx}</style><img src="data:image/svg+xml;base64,%s">`,
		size.X, size.Y, base64.StdEncoding.EncodeToString(src))
	p, err := page.Open([]byte(doc), page.Options{Width: size.X, Height: size.Y, MaxMemory: 64 << 20,
		Resources: func(string, page.Kind) ([]byte, error) { return nil, errNotePicture }})
	if err != nil {
		return nil
	}
	defer p.Close()
	p.SetTransparent(true)
	if err := p.Render(); err != nil {
		return nil
	}
	img := p.Image()
	if img.Rect.Dx() < size.X || img.Rect.Dy() < size.Y {
		return nil
	}
	return resample.Unpremultiplied(img.SubImage(image.Rect(0, 0, size.X, size.Y)).(*image.RGBA))
}

// fitPicture is img scaled down to fit in fit, keeping its shape, as
// DecodeAndResizeImage scales it, with skia::ImageOperations' RESIZE_GOOD,
// which is Hamming-1.
func fitPicture(img *image.NRGBA, fit image.Point) *image.NRGBA {
	w, h, ok := resample.Fit(img.Rect.Dx(), img.Rect.Dy(), fit.X, fit.Y)
	if !ok {
		return img
	}
	return resample.Unpremultiplied(resample.Resize(resample.Premultiplied(img), resample.Hamming1, w, h))
}
