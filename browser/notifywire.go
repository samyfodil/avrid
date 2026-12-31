package browser

import (
	"context"
	"errors"
	"image"
	"sync"
	"time"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/window"
)

// askedNotifier shows the pages' notifications by asking the parent,
// whose context's Notifier shows them, and hands the events the parent
// reports for each to its callback, by the key it asked with.
type askedNotifier struct {
	s *server

	mu     sync.Mutex
	key    uint64
	events map[uint64]func(window.NotificationEvent)
}

func (n *askedNotifier) Show(_ context.Context, no window.Notification, events func(window.NotificationEvent)) error {
	n.mu.Lock()
	n.key++
	key := n.key
	if n.events == nil {
		n.events = map[uint64]func(window.NotificationEvent){}
	}
	n.events[key] = events
	n.mu.Unlock()
	a := n.s.ask(0, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_NotificationShow{NotificationShow: &browserv1.NotificationShow{
		Key: key, Id: no.ID, Title: no.Title, Body: no.Body, Dir: no.Dir, Lang: no.Lang, Origin: no.Origin,
		Icon: pictureWire(no.Icon), Badge: pictureWire(no.Badge), Image: pictureWire(no.Image),
		Silent: no.Silent, RequireInteraction: no.RequireInteraction, Timestamp: no.Timestamp.UnixMilli(), Actions: buttonsWire(no.Actions)}}})
	err := ErrClosed
	if a != nil {
		err = nil
		if e := a.GetNotificationShow().GetError(); e != "" {
			err = errors.New(e)
		}
	}
	if err != nil {
		n.mu.Lock()
		delete(n.events, key)
		n.mu.Unlock()
	}
	return err
}

func (n *askedNotifier) Close(_ context.Context, id string) error {
	n.s.tell(&browserv1.EventsResponse{Event: &browserv1.EventsResponse_NotificationClose{NotificationClose: &browserv1.NotificationClose{Id: id}}})
	return nil
}

func (n *askedNotifier) RequestPermission(_ context.Context, origin string) (string, error) {
	a := n.s.ask(0, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_NotificationPermission{
		NotificationPermission: &browserv1.NotificationPermission{Origin: origin}}})
	if a == nil {
		return "", ErrClosed
	}
	pa := a.GetNotificationPermission()
	if e := pa.GetError(); e != "" {
		return pa.GetState(), errors.New(e)
	}
	return pa.GetState(), nil
}

// NotificationEvent hands what the parent reports of a notification to
// the page that showed it.
func (s *server) NotificationEvent(ctx context.Context, req *connect.Request[browserv1.NotificationEventRequest]) (*connect.Response[browserv1.NotificationEventResponse], error) {
	_, end := s.begin(ctx, "NotificationEvent", req.Header())
	defer end()
	if n := s.notes; n != nil {
		e := window.NotificationEvent(req.Msg.Kind)
		n.mu.Lock()
		fn := n.events[req.Msg.Key]
		if e == window.NotificationClose {
			delete(n.events, req.Msg.Key)
		}
		n.mu.Unlock()
		if fn != nil {
			fn(e)
		}
	}
	return reply(s, &browserv1.NotificationEventResponse{}, nil)
}

// notification has the context's Notifier do what the child asks of it
// in ev, on a goroutine of its own.
func (ch *child) notification(ev *browserv1.EventsResponse) {
	nf := ch.opt.Notifier
	switch e := ev.Event.(type) {
	case *browserv1.EventsResponse_NotificationShow:
		m := e.NotificationShow
		no := window.Notification{ID: m.Id, Title: m.Title, Body: m.Body, Dir: m.Dir, Lang: m.Lang, Origin: m.Origin,
			Icon: pictureFromWire(m.Icon), Badge: pictureFromWire(m.Badge), Image: pictureFromWire(m.Image),
			Silent: m.Silent, RequireInteraction: m.RequireInteraction, Timestamp: time.UnixMilli(m.Timestamp), Actions: buttonsFromWire(m.Actions)}
		events := func(k window.NotificationEvent) {
			act(context.Background(), ch, nil, ch.client.NotificationEvent, &browserv1.NotificationEventRequest{Key: m.Key, Kind: int32(k)})
		}
		a := &browserv1.NotificationShowAnswer{}
		if err := nf.Show(context.Background(), no, events); err != nil {
			a.Error = err.Error()
		}
		ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_NotificationShow{NotificationShow: a}})
	case *browserv1.EventsResponse_NotificationClose:
		nf.Close(context.Background(), e.NotificationClose.Id)
	case *browserv1.EventsResponse_NotificationPermission:
		a := &browserv1.NotificationPermissionAnswer{}
		state, err := nf.RequestPermission(context.Background(), e.NotificationPermission.Origin)
		a.State = state
		if err != nil {
			a.Error = err.Error()
		}
		ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_NotificationPermission{NotificationPermission: a}})
	}
}

func buttonsWire(as []window.NotificationAction) []*browserv1.NotificationButton {
	var out []*browserv1.NotificationButton
	for _, a := range as {
		out = append(out, &browserv1.NotificationButton{Title: a.Title, Icon: pictureWire(a.Icon)})
	}
	return out
}

func buttonsFromWire(bs []*browserv1.NotificationButton) []window.NotificationAction {
	var out []window.NotificationAction
	for _, b := range bs {
		out = append(out, window.NotificationAction{Title: b.Title, Icon: pictureFromWire(b.Icon)})
	}
	return out
}

func pictureWire(img *image.NRGBA) *browserv1.Picture {
	if img == nil {
		return nil
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	p := &browserv1.Picture{Width: int32(w), Height: int32(h), Pix: make([]byte, 4*w*h)}
	for y := range h {
		copy(p.Pix[4*w*y:4*w*(y+1)], img.Pix[img.PixOffset(img.Rect.Min.X, img.Rect.Min.Y+y):])
	}
	return p
}

func pictureFromWire(p *browserv1.Picture) *image.NRGBA {
	if p == nil || p.Width <= 0 || p.Height <= 0 || int64(len(p.Pix)) != 4*int64(p.Width)*int64(p.Height) {
		return nil
	}
	return &image.NRGBA{Pix: p.Pix, Stride: 4 * int(p.Width), Rect: image.Rect(0, 0, int(p.Width), int(p.Height))}
}
