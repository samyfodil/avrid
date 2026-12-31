package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/gen/avrid/browser/v1/browserv1connect"
	"github.com/samyfodil/avrid/window"
)

// childEnv names the environment variable that marks a process as a
// context's child: the path of the socket it serves on.
const childEnv = "AVRID_BROWSER_CHILD"

// Serve runs a browser context for the parent process that started this
// one as a context's process, with LaunchOptions.Process, and exits once
// the parent closes it or is gone. In any other process it returns at
// once. A program that launches a browser with LaunchOptions.Process
// calls it first thing in main, since the context's process is the
// program run again.
func Serve() {
	sock := os.Getenv(childEnv)
	if sock == "" {
		return
	}
	os.Unsetenv(childEnv)
	if err := serve(sock); err != nil {
		fmt.Fprintln(os.Stderr, "avrid child:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// serveHook, if not nil, runs at the start of each call the child takes,
// with the call's name, for the tests to make a child hang or crash.
var serveHook func(name string)

func serve(sock string) error {
	l, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	s := &server{pages: map[uint64]*Page{}, calls: map[uint64]context.CancelCauseFunc{},
		questions: map[uint64]chan *browserv1.EventsRequest{}, asking: map[uint64]*Route{}, events: make(chan *browserv1.EventsResponse, 256), quit: make(chan struct{})}
	mux := http.NewServeMux()
	mux.Handle(browserv1connect.NewContextServiceHandler(s, connect.WithCodec(vtCodec{})))
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{Handler: mux, Protocols: protocols}
	// The parent holds the other end of stdin: it closes it to end the
	// child, and it closes when the parent is gone, however it went.
	go func() {
		io.Copy(io.Discard, os.Stdin)
		s.stop()
	}()
	go func() {
		<-s.quit
		srv.Close()
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// server is a context's child: its context, pages and the calls under
// way, and the events for the parent.
type server struct {
	browserv1connect.UnimplementedContextServiceHandler

	mu    sync.Mutex
	b     *Browser
	c     *Context
	pages map[uint64]*Page
	page  uint64
	calls map[uint64]context.CancelCauseFunc
	// questions are the answers awaited, by question, and asking the
	// routes whose requests they ask the parent's handlers about, which
	// RouteFetch fetches.
	questions map[uint64]chan *browserv1.EventsRequest
	question  uint64
	asking    map[uint64]*Route
	// sockets are the WebSockets the parent's routes stand in for, by
	// number, socket the last number given.
	sockets map[uint64]*mockSocket
	socket  uint64
	// notes shows the pages' notifications through the parent's
	// Notifier, if it has one.
	notes *askedNotifier

	net serverNet

	events chan *browserv1.EventsResponse
	// sent counts the events put on events.
	sent atomic.Uint64
	quit chan struct{}
	once sync.Once
}

func (s *server) stop() {
	s.once.Do(func() {
		s.mu.Lock()
		b := s.b
		s.mu.Unlock()
		if b != nil {
			b.Close()
		}
		close(s.quit)
	})
}

// begin starts call name with the headers h of its request: ctx with the
// deadline the parent's has, which Cancel cancels; end ends it.
func (s *server) begin(ctx context.Context, name string, h http.Header) (_ context.Context, end func()) {
	if serveHook != nil {
		serveHook(name)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stop := func() {}
	if ns, err := strconv.ParseInt(h.Get(deadlineHeader), 10, 64); err == nil {
		ctx, stop = context.WithDeadline(ctx, time.Unix(0, ns))
	}
	id, _ := strconv.ParseUint(h.Get(callHeader), 10, 64)
	s.mu.Lock()
	s.calls[id] = cancel
	s.mu.Unlock()
	return ctx, func() {
		s.mu.Lock()
		delete(s.calls, id)
		s.mu.Unlock()
		stop()
		cancel(nil)
	}
}

// ask sends the parent question ev about page id, 0 for the context, and
// waits for the answer, nil if the parent is gone first.
func (s *server) ask(id uint64, ev *browserv1.EventsResponse) *browserv1.EventsRequest {
	return s.askAbout(id, ev, nil)
}

// askAbout is ask for a question about route rt's request, which RouteFetch
// fetches while it is asked.
func (s *server) askAbout(id uint64, ev *browserv1.EventsResponse, rt *Route) *browserv1.EventsRequest {
	ch := make(chan *browserv1.EventsRequest, 1)
	s.mu.Lock()
	s.question++
	ev.PageId, ev.QuestionId = id, s.question
	s.questions[ev.QuestionId] = ch
	if rt != nil {
		s.asking[ev.QuestionId] = rt
		defer func(q uint64) {
			s.mu.Lock()
			delete(s.asking, q)
			s.mu.Unlock()
		}(ev.QuestionId)
	}
	s.mu.Unlock()
	select {
	case s.events <- ev:
		s.sent.Add(1)
	case <-s.quit:
		return nil
	}
	select {
	case a := <-ch:
		return a
	case <-s.quit:
		return nil
	}
}

func (s *server) tell(ev *browserv1.EventsResponse) {
	select {
	case s.events <- ev:
		s.sent.Add(1)
	case <-s.quit:
	}
}

// reply is the answer to a call, msg or err, with the number of events
// sent before it.
func reply[T any](s *server, msg *T, err error) (*connect.Response[T], error) {
	n := strconv.FormatUint(s.sent.Load(), 10)
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) {
			ce.Meta().Set(eventsHeader, n)
		}
		return nil, err
	}
	r := connect.NewResponse(msg)
	r.Header().Set(eventsHeader, n)
	return r, nil
}

func (s *server) Open(ctx context.Context, req *connect.Request[browserv1.OpenRequest]) (*connect.Response[browserv1.OpenResponse], error) {
	_, end := s.begin(ctx, "Open", req.Header())
	defer end()
	m := req.Msg
	if m.HangMargin > 0 {
		hangMargin = time.Duration(m.HangMargin)
	}
	opt := ContextOptions{Width: int(m.Width), Height: int(m.Height), UserAgent: m.UserAgent, Languages: m.Languages,
		Dark: m.Dark, MaxMemory: int(m.MaxMemory), ScriptTimeout: time.Duration(m.ScriptTimeout), Files: FileAccess(m.Files),
		CJKFonts: [2][]byte{m.CjkRegular, m.CjkBold}, EmojiFont: m.EmojiFont, NavigationTimeout: time.Duration(m.NavigationTimeout),
		ActionTimeout: time.Duration(m.ActionTimeout), TestIDAttribute: m.TestIdAttribute, StorageState: stateFromWire(m.StorageState),
		Permissions: m.Permissions}
	if c := m.HttpCredentials; c != nil {
		opt.HTTPCredentials = &HTTPCredentials{Username: c.Username, Password: c.Password, Origin: c.Origin}
	}
	if x := m.Proxy; x != nil {
		opt.Proxy = &Proxy{Server: x.Server, Bypass: x.Bypass, Username: x.Username, Password: x.Password}
	}
	if m.Navigation {
		opt.Navigation = func(n Navigation) error {
			a := s.ask(0, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_Navigation{
				Navigation: &browserv1.Navigation{Url: n.URL, From: n.From, Redirect: n.Redirect}}})
			if a == nil {
				return ErrClosed
			}
			if na := a.GetNavigation(); na != nil && na.Refused {
				return &hookRefusal{a.QuestionId, na.Error}
			}
			return nil
		}
	}
	if m.Drag {
		opt.Drag = askedDrag{s}
	}
	if m.Notifier {
		s.notes = &askedNotifier{s: s}
		opt.Notifier = s.notes
	}
	if m.Fetch {
		opt.Fetch = func(r *Request) ([]byte, error) {
			a := s.ask(0, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_Fetch{Fetch: toFetch(r)}})
			if a == nil {
				return nil, ErrClosed
			}
			fa := a.GetFetch()
			if fa == nil || fa.Failed {
				return nil, errors.New(fa.GetError())
			}
			if r.Reply != nil && fa.Reply != nil {
				*r.Reply = Reply{Status: int(fa.Reply.Status), Header: fromHeaders(fa.Reply.Header), URL: fa.Reply.Url, Referrer: fa.Reply.Referrer}
			}
			return fa.Body, nil
		}
	}
	b, err := Launch(LaunchOptions{})
	if err != nil {
		return nil, failure(err)
	}
	c, err := b.NewContext(opt)
	if err != nil {
		return nil, failure(err)
	}
	c.popped = s.popped
	c.windowShown = func(p *Page) {
		if id := s.idOf(p); id != 0 {
			s.tell(&browserv1.EventsResponse{Event: &browserv1.EventsResponse_PageOpened{PageOpened: &browserv1.PageOpened{PageId: id, Shown: true}}})
		}
	}
	s.mu.Lock()
	s.b, s.c = b, c
	s.mu.Unlock()
	return reply(s, &browserv1.OpenResponse{}, nil)
}

func (s *server) Events(ctx context.Context, st *connect.BidiStream[browserv1.EventsRequest, browserv1.EventsResponse]) error {
	go func() {
		for {
			a, err := st.Receive()
			if err != nil {
				return
			}
			s.mu.Lock()
			ch := s.questions[a.QuestionId]
			delete(s.questions, a.QuestionId)
			s.mu.Unlock()
			if ch != nil {
				ch <- a
			}
		}
	}()
	for {
		select {
		case ev := <-s.events:
			if err := st.Send(ev); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		case <-s.quit:
			return nil
		}
	}
}

func (s *server) Cancel(ctx context.Context, req *connect.Request[browserv1.CancelRequest]) (*connect.Response[browserv1.CancelResponse], error) {
	s.mu.Lock()
	cancel := s.calls[req.Msg.CallId]
	s.mu.Unlock()
	if cancel != nil {
		cancel(context.Canceled)
	}
	return reply(s, &browserv1.CancelResponse{}, nil)
}

func (s *server) Close(ctx context.Context, req *connect.Request[browserv1.CloseRequest]) (*connect.Response[browserv1.CloseResponse], error) {
	go s.stop()
	return reply(s, &browserv1.CloseResponse{}, nil)
}

func (s *server) NewPage(ctx context.Context, req *connect.Request[browserv1.NewPageRequest]) (*connect.Response[browserv1.NewPageResponse], error) {
	_, end := s.begin(ctx, "NewPage", req.Header())
	defer end()
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	if c == nil {
		return nil, failure(ErrClosed)
	}
	p, err := c.NewPage()
	if err != nil {
		return nil, failure(err)
	}
	return reply(s, &browserv1.NewPageResponse{PageId: s.adopt(p)}, nil)
}

// adopt numbers page p, a new one, and has the parent told of its events.
func (s *server) adopt(p *Page) uint64 {
	s.mu.Lock()
	s.page++
	id := s.page
	s.pages[id] = p
	s.mu.Unlock()
	s.forward(id, p)
	p.OnPopup(func(q *Page) {
		if qid := s.idOf(q); qid != 0 {
			s.tell(&browserv1.EventsResponse{PageId: id, Event: &browserv1.EventsResponse_PageOpened{PageOpened: &browserv1.PageOpened{PageId: qid, Shown: true}}})
		}
	})
	p.OnClose(func(*Page) {
		s.tell(&browserv1.EventsResponse{PageId: id, Event: &browserv1.EventsResponse_PageClosed{PageClosed: &browserv1.PageClosed{}}})
	})
	p.OnConsole(func(m ConsoleMessage) {
		s.tell(&browserv1.EventsResponse{PageId: id, Event: &browserv1.EventsResponse_Console{
			Console: &browserv1.ConsoleMessage{Level: m.Level, Text: m.Text}}})
	})
	p.OnError(func(err error) {
		s.tell(&browserv1.EventsResponse{PageId: id, Event: &browserv1.EventsResponse_Error{Error: &browserv1.PageError{Message: err.Error()}}})
	})
	p.OnDialog(func(d Dialog) (bool, string) {
		a := s.ask(id, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_Dialog{
			Dialog: &browserv1.Dialog{Kind: d.Kind, Message: d.Message, Default: d.Default}}})
		da := a.GetDialog()
		return da.GetAccept(), da.GetText()
	})
	return id
}

// idOf is the number of page p, 0 for none.
func (s *server) idOf(p *Page) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, q := range s.pages {
		if q == p {
			return id
		}
	}
	return 0
}

// popped has the parent told of popup p, which a script of page opener
// opened, as it opens.
func (s *server) popped(opener, p *Page) {
	oid, id := s.idOf(opener), s.adopt(p)
	s.tell(&browserv1.EventsResponse{PageId: oid, Event: &browserv1.EventsResponse_PageOpened{PageOpened: &browserv1.PageOpened{PageId: id}}})
}

// on runs call name on the page id names, with the context and the end of
// begin.
func (s *server) on(ctx context.Context, name string, h http.Header, id uint64, fn func(ctx context.Context, p *Page) error) error {
	ctx, end := s.begin(ctx, name, h)
	defer end()
	s.mu.Lock()
	p := s.pages[id]
	s.mu.Unlock()
	if p == nil {
		return failure(ErrClosed)
	}
	if err := fn(ctx, p); err != nil {
		return failure(err)
	}
	return nil
}

// onTarget is on for a call that acts on target w.
func (s *server) onTarget(ctx context.Context, name string, h http.Header, id uint64, w *browserv1.Target, fn func(ctx context.Context, p *Page, tg target) error) error {
	return s.on(ctx, name, h, id, func(ctx context.Context, p *Page) error {
		tg, err := fromWire(p, w)
		if err != nil {
			return err
		}
		return fn(ctx, p, tg)
	})
}

func (s *server) WaitForURL(ctx context.Context, req *connect.Request[browserv1.WaitForURLRequest]) (*connect.Response[browserv1.WaitForURLResponse], error) {
	err := s.on(ctx, "WaitForURL", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) error {
		pattern, err := patternFromWire(req.Msg.Glob, req.Msg.Regexp)
		if err != nil {
			return err
		}
		var tg target
		if w := req.Msg.Target; w != nil {
			if tg, err = fromWire(p, w); err != nil {
				return err
			}
		}
		return p.waitForURL(ctx, tg, pattern, GotoOptions{WaitUntil: WaitUntil(req.Msg.WaitUntil)})
	})
	return reply(s, &browserv1.WaitForURLResponse{}, err)
}

func (s *server) Frames(ctx context.Context, req *connect.Request[browserv1.FramesRequest]) (*connect.Response[browserv1.FramesResponse], error) {
	out := &browserv1.FramesResponse{}
	err := s.on(ctx, "Frames", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) error {
		fs, err := p.frames(ctx)
		for _, f := range fs {
			out.Frames = append(out.Frames, &browserv1.FrameInfo{Name: f.Name, Url: f.URL, Parent: int32(f.Parent), Nth: int32(f.nth)})
		}
		return err
	})
	return reply(s, out, err)
}

func (s *server) ClosePage(ctx context.Context, req *connect.Request[browserv1.ClosePageRequest]) (*connect.Response[browserv1.ClosePageResponse], error) {
	err := s.on(ctx, "ClosePage", req.Header(), req.Msg.PageId, func(_ context.Context, p *Page) error {
		s.mu.Lock()
		delete(s.pages, req.Msg.PageId)
		s.mu.Unlock()
		s.net.mu.Lock()
		delete(s.net.pages, req.Msg.PageId)
		s.net.mu.Unlock()
		return p.Close()
	})
	return reply(s, &browserv1.ClosePageResponse{}, err)
}

func (s *server) Navigate(ctx context.Context, req *connect.Request[browserv1.NavigateRequest]) (*connect.Response[browserv1.NavigateResponse], error) {
	m := req.Msg
	out := &browserv1.NavigateResponse{}
	err := s.on(ctx, "Navigate", req.Header(), m.PageId, func(ctx context.Context, p *Page) error {
		opt := GotoOptions{WaitUntil: WaitUntil(m.WaitUntil)}
		var r *Response
		var err error
		switch m.Kind {
		case browserv1.NavigateKind_NAVIGATE_KIND_GOTO:
			r, err = p.Goto(ctx, m.Url, opt)
		case browserv1.NavigateKind_NAVIGATE_KIND_RELOAD:
			r, err = p.Reload(ctx, opt)
		case browserv1.NavigateKind_NAVIGATE_KIND_BACK:
			r, err = p.Back(ctx, opt)
		case browserv1.NavigateKind_NAVIGATE_KIND_FORWARD:
			r, err = p.Forward(ctx, opt)
		case browserv1.NavigateKind_NAVIGATE_KIND_FRAME_GOTO:
			if m.Target == nil {
				return errors.New("browser: a frame's Goto needs its frame")
			}
			tg, terr := fromWire(p, m.Target)
			if terr != nil {
				return terr
			}
			r, err = p.frameGoto(ctx, tg, m.Url, opt)
		default:
			return fmt.Errorf("browser: no such navigation: %v", m.Kind)
		}
		if r != nil {
			out.Response = &browserv1.Reply{Status: int32(r.Status), Header: toHeaders(r.Header), Url: r.URL, StatusText: r.StatusText}
		}
		return err
	})
	return reply(s, out, err)
}

func (s *server) Evaluate(ctx context.Context, req *connect.Request[browserv1.EvaluateRequest]) (*connect.Response[browserv1.EvaluateResponse], error) {
	out := &browserv1.EvaluateResponse{}
	err := s.on(ctx, "Evaluate", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) error {
		var arg any
		if len(req.Msg.Arg) > 0 {
			arg = json.RawMessage(req.Msg.Arg)
		}
		var tg target
		if w := req.Msg.Target; w != nil {
			var err error
			if tg, err = fromWire(p, w); err != nil {
				return err
			}
		}
		if req.Msg.Poll {
			v, err := p.waitForFunction(ctx, tg, req.Msg.Source, arg)
			out.Result = v
			return err
		}
		v, err := p.evaluate(ctx, req.Msg.Source, arg, tg, req.Msg.All)
		out.Result = v
		return err
	})
	return reply(s, out, err)
}

func (s *server) Title(ctx context.Context, req *connect.Request[browserv1.TitleRequest]) (*connect.Response[browserv1.TitleResponse], error) {
	out := &browserv1.TitleResponse{}
	err := s.on(ctx, "Title", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) (err error) {
		out.Title, err = p.Title(ctx)
		return err
	})
	return reply(s, out, err)
}

func (s *server) URL(ctx context.Context, req *connect.Request[browserv1.URLRequest]) (*connect.Response[browserv1.URLResponse], error) {
	out := &browserv1.URLResponse{}
	err := s.on(ctx, "URL", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) (err error) {
		out.Url, err = p.URL(ctx)
		return err
	})
	return reply(s, out, err)
}

func (s *server) Screenshot(ctx context.Context, req *connect.Request[browserv1.ScreenshotRequest]) (*connect.Response[browserv1.ScreenshotResponse], error) {
	out := &browserv1.ScreenshotResponse{}
	m := req.Msg
	err := s.on(ctx, "Screenshot", req.Header(), m.PageId, func(ctx context.Context, p *Page) (err error) {
		o, err := screenshotOptions(p, m.Options)
		if err != nil {
			return err
		}
		if m.Target == nil {
			out.Image, err = p.Screenshot(ctx, o)
			return err
		}
		tg, err := fromWire(p, m.Target)
		if err != nil {
			return err
		}
		out.Image, err = p.elementShot(ctx, tg, o.ImageOptions)
		return err
	})
	return reply(s, out, err)
}

func (s *server) Snapshot(ctx context.Context, req *connect.Request[browserv1.SnapshotRequest]) (*connect.Response[browserv1.SnapshotResponse], error) {
	out := &browserv1.SnapshotResponse{}
	err := s.on(ctx, "Snapshot", req.Header(), req.Msg.PageId, func(ctx context.Context, p *Page) (err error) {
		out.Text, err = p.Snapshot(ctx)
		return err
	})
	return reply(s, out, err)
}

func (s *server) Text(ctx context.Context, req *connect.Request[browserv1.TextRequest]) (*connect.Response[browserv1.TextResponse], error) {
	out := &browserv1.TextResponse{}
	err := s.onTarget(ctx, "Text", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) (err error) {
		out.Text, err = p.text(ctx, tg)
		return err
	})
	return reply(s, out, err)
}

func (s *server) Click(ctx context.Context, req *connect.Request[browserv1.ClickRequest]) (*connect.Response[browserv1.ClickResponse], error) {
	err := s.onTarget(ctx, "Click", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) error {
		o := clickOptions(req.Msg.GetOptions())
		name := "click"
		if o.ClickCount == 2 {
			name = "double click"
		}
		return p.click(ctx, name, tg, o)
	})
	return reply(s, &browserv1.ClickResponse{}, err)
}

func (s *server) Hover(ctx context.Context, req *connect.Request[browserv1.HoverRequest]) (*connect.Response[browserv1.HoverResponse], error) {
	err := s.onTarget(ctx, "Hover", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) error {
		o := clickOptions(req.Msg.GetOptions())
		return p.hover(ctx, tg, HoverOptions{Modifiers: o.Modifiers, Position: o.Position, Force: o.Force, Trial: o.Trial})
	})
	return reply(s, &browserv1.HoverResponse{}, err)
}

func (s *server) Fill(ctx context.Context, req *connect.Request[browserv1.FillRequest]) (*connect.Response[browserv1.FillResponse], error) {
	err := s.onTarget(ctx, "Fill", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) error {
		return p.fill(ctx, tg, req.Msg.Value)
	})
	return reply(s, &browserv1.FillResponse{}, err)
}

func (s *server) Press(ctx context.Context, req *connect.Request[browserv1.PressRequest]) (*connect.Response[browserv1.PressResponse], error) {
	err := s.onTarget(ctx, "Press", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) error {
		return p.press(ctx, tg, req.Msg.Key, time.Duration(req.Msg.DelayNs), req.Msg.Sequentially)
	})
	return reply(s, &browserv1.PressResponse{}, err)
}

func (s *server) Mouse(ctx context.Context, req *connect.Request[browserv1.MouseRequest]) (*connect.Response[browserv1.MouseResponse], error) {
	m := req.Msg
	err := s.on(ctx, "Mouse", req.Header(), m.PageId, func(ctx context.Context, p *Page) error {
		return p.mouse(ctx, mouseCall{kind: m.Kind, x: m.X, y: m.Y, steps: int(m.Steps), button: MouseButton(m.Button),
			clicks: int(m.ClickCount), delay: time.Duration(m.DelayNs)})
	})
	return reply(s, &browserv1.MouseResponse{}, err)
}

func (s *server) Keyboard(ctx context.Context, req *connect.Request[browserv1.KeyboardRequest]) (*connect.Response[browserv1.KeyboardResponse], error) {
	m := req.Msg
	err := s.on(ctx, "Keyboard", req.Header(), m.PageId, func(ctx context.Context, p *Page) error {
		return p.keyboard(ctx, m.Kind, m.Key, time.Duration(m.DelayNs))
	})
	return reply(s, &browserv1.KeyboardResponse{}, err)
}

func (s *server) SelectOption(ctx context.Context, req *connect.Request[browserv1.SelectOptionRequest]) (*connect.Response[browserv1.SelectOptionResponse], error) {
	out := &browserv1.SelectOptionResponse{}
	err := s.onTarget(ctx, "SelectOption", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) (err error) {
		out.Values, err = p.selectOption(ctx, tg, req.Msg.Values)
		return err
	})
	return reply(s, out, err)
}

func (s *server) SetChecked(ctx context.Context, req *connect.Request[browserv1.SetCheckedRequest]) (*connect.Response[browserv1.SetCheckedResponse], error) {
	err := s.onTarget(ctx, "SetChecked", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) error {
		return p.setChecked(ctx, tg, req.Msg.Checked)
	})
	return reply(s, &browserv1.SetCheckedResponse{}, err)
}

func (s *server) ScrollIntoView(ctx context.Context, req *connect.Request[browserv1.ScrollIntoViewRequest]) (*connect.Response[browserv1.ScrollIntoViewResponse], error) {
	err := s.onTarget(ctx, "ScrollIntoView", req.Header(), req.Msg.PageId, req.Msg.Target, func(ctx context.Context, p *Page, tg target) error {
		return p.scrollIntoView(ctx, tg)
	})
	return reply(s, &browserv1.ScrollIntoViewResponse{}, err)
}

func (s *server) AddInitScript(ctx context.Context, req *connect.Request[browserv1.AddInitScriptRequest]) (*connect.Response[browserv1.AddInitScriptResponse], error) {
	m := req.Msg
	if m.PageId != 0 {
		err := s.on(ctx, "AddInitScript", req.Header(), m.PageId, func(ctx context.Context, p *Page) error {
			return p.AddInitScript(ctx, m.Source)
		})
		return reply(s, &browserv1.AddInitScriptResponse{}, err)
	}
	err := s.onContext(ctx, "AddInitScript", req.Header(), func(ctx context.Context, c *Context) error {
		return c.AddInitScript(ctx, m.Source)
	})
	return reply(s, &browserv1.AddInitScriptResponse{}, err)
}

// onContext runs fn with the context the server holds.
func (s *server) onContext(ctx context.Context, name string, h http.Header, fn func(ctx context.Context, c *Context) error) error {
	ctx, end := s.begin(ctx, name, h)
	defer end()
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	if c == nil {
		return failure(ErrClosed)
	}
	if err := fn(ctx, c); err != nil {
		return failure(err)
	}
	return nil
}

func (s *server) Cookies(ctx context.Context, req *connect.Request[browserv1.CookiesRequest]) (*connect.Response[browserv1.CookiesResponse], error) {
	out := &browserv1.CookiesResponse{}
	err := s.onContext(ctx, "Cookies", req.Header(), func(ctx context.Context, c *Context) error {
		cs, err := c.Cookies(ctx, req.Msg.Urls...)
		out.Cookies = cookiesWire(cs)
		return err
	})
	return reply(s, out, err)
}

func (s *server) AddCookies(ctx context.Context, req *connect.Request[browserv1.AddCookiesRequest]) (*connect.Response[browserv1.AddCookiesResponse], error) {
	err := s.onContext(ctx, "AddCookies", req.Header(), func(ctx context.Context, c *Context) error {
		return c.AddCookies(ctx, cookiesFromWire(req.Msg.Cookies))
	})
	return reply(s, &browserv1.AddCookiesResponse{}, err)
}

func (s *server) ClearCookies(ctx context.Context, req *connect.Request[browserv1.ClearCookiesRequest]) (*connect.Response[browserv1.ClearCookiesResponse], error) {
	m := req.Msg
	err := s.onContext(ctx, "ClearCookies", req.Header(), func(ctx context.Context, c *Context) error {
		return c.ClearCookies(ctx, ClearCookiesOptions{Name: m.Name, Domain: m.Domain, Path: m.Path})
	})
	return reply(s, &browserv1.ClearCookiesResponse{}, err)
}

func (s *server) StorageState(ctx context.Context, req *connect.Request[browserv1.StorageStateRequest]) (*connect.Response[browserv1.StorageStateResponse], error) {
	out := &browserv1.StorageStateResponse{}
	err := s.onContext(ctx, "StorageState", req.Header(), func(ctx context.Context, c *Context) error {
		st, err := c.StorageState(ctx, StorageStateOptions{IndexedDB: req.Msg.IndexedDb})
		out.State = stateWire(st)
		return err
	})
	return reply(s, out, err)
}

// askedDrag takes drags out of the pages by asking the parent, whose
// context's Dragger takes them.
type askedDrag struct{ s *server }

func (d askedDrag) StartDrag(_ context.Context, data window.DragData, allowed string) (string, error) {
	q := &browserv1.DragOut{Files: data.Files, Allowed: allowed}
	for _, it := range data.Items {
		q.Items = append(q.Items, &browserv1.DragItem{Type: it.Type, Data: it.Data})
	}
	a := d.s.ask(0, &browserv1.EventsResponse{Event: &browserv1.EventsResponse_DragOut{DragOut: q}})
	if a == nil {
		return "", ErrClosed
	}
	da := a.GetDragOut()
	if da == nil {
		return "none", nil
	}
	if da.Error != "" {
		return "", errors.New(da.Error)
	}
	return da.Effect, nil
}
