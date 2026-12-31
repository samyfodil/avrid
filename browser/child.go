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
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/gen/avrid/browser/v1/browserv1connect"
	"github.com/samyfodil/avrid/window"
)

// ErrProcessEnded is the error of the calls on a context whose process
// ended: it crashed, or was killed.
var ErrProcessEnded = errors.New("browser: the context's process ended")

// childSlack is how long past a page's hang time a call on a child waits
// for its answer before the child counts as hung.
var childSlack = 2 * time.Second

// A child is the process a context runs in, and the parent's end of it.
type child struct {
	opt    ContextOptions
	cmd    *exec.Cmd
	stdin  io.Closer
	client browserv1connect.ContextServiceClient
	// hang is how long a page of the child may take no step after a call's
	// context ends.
	hang time.Duration
	// exited is closed once the process has ended, and err is then how.
	exited chan struct{}
	err    error
	stderr tail
	killed atomic.Pointer[error]

	calls  atomic.Uint64
	sendMu sync.Mutex
	events *connect.BidiStreamForClient[browserv1.EventsRequest, browserv1.EventsResponse]
	stop   context.CancelFunc

	// ctx is the context the child runs.
	ctx *Context

	mu    sync.Mutex
	pages map[uint64]*Page
	// ids are the requests of the pages, by the child's numbers.
	ids netIDs
	// refusals are the errors the hook refused navigations with, by
	// question, for the calls the refusals fail, the last refusalsKept of
	// them in order: a refusal no call takes, of a navigation the page
	// started, is dropped in time.
	refusals map[uint64]error
	order    []uint64
	// sockets are the routes of the child's WebSockets, by its number.
	sockets map[uint64]*socketRouting
	// taken counts the events received and handled, and more is closed
	// when it next grows; lost is closed once no more can come.
	taken uint64
	more  chan struct{}
	lost  chan struct{}
}

const refusalsKept = 64

// startChild starts a process for a context with options opt, as lo says.
func startChild(lo LaunchOptions, opt ContextOptions) (*child, error) {
	prog := lo.Program
	if prog == "" {
		var err error
		if prog, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp("", "avrid-")
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, "s")
	ch := &child{opt: opt, exited: make(chan struct{}), pages: map[uint64]*Page{}, refusals: map[uint64]error{},
		hang: hangFor(opt.ScriptTimeout), more: make(chan struct{}), lost: make(chan struct{})}
	ch.cmd = exec.Command(prog, lo.Args...)
	ch.cmd.Env = append(os.Environ(), childEnv+"="+sock)
	ch.cmd.Stderr = &ch.stderr
	stdin, err := ch.cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	ch.stdin = stdin
	if err := ch.cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	go func() {
		ch.err = ch.cmd.Wait()
		close(ch.exited)
		os.RemoveAll(dir)
		ch.mu.Lock()
		pages := ch.pages
		ch.pages = map[uint64]*Page{}
		ch.mu.Unlock()
		for _, p := range pages {
			p.kill(ch.ended())
		}
	}()
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	tr := &http.Transport{Protocols: protocols, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}
	ch.client = browserv1connect.NewContextServiceClient(&http.Client{Transport: tr}, "http://avrid", connect.WithCodec(vtCodec{}))
	if err := ch.open(); err != nil {
		ch.kill(err)
		<-ch.exited
		return nil, err
	}
	return ch, nil
}

// open waits for the child to serve, gives it the context's options and
// opens the stream of its events.
func (ch *child) open() error {
	o := ch.opt
	req := &browserv1.OpenRequest{Width: int32(o.Width), Height: int32(o.Height), UserAgent: o.UserAgent, Languages: o.Languages,
		Dark: o.Dark, MaxMemory: int64(o.MaxMemory), ScriptTimeout: int64(o.ScriptTimeout), Files: int32(o.Files),
		CjkRegular: o.CJKFonts[0], CjkBold: o.CJKFonts[1], EmojiFont: o.EmojiFont, Navigation: o.Navigation != nil, Fetch: o.Fetch != nil,
		Drag: o.Drag != nil, Notifier: o.Notifier != nil, NavigationTimeout: int64(o.NavigationTimeout), ActionTimeout: int64(o.ActionTimeout), HangMargin: int64(hangMargin),
		TestIdAttribute: o.TestIDAttribute, StorageState: stateWire(o.StorageState), Permissions: o.Permissions}
	if c := o.HTTPCredentials; c != nil {
		req.HttpCredentials = &browserv1.HTTPCredentials{Username: c.Username, Password: c.Password, Origin: c.Origin}
	}
	if x := o.Proxy; x != nil {
		req.Proxy = &browserv1.ProxyOptions{Server: x.Server, Bypass: x.Bypass, Username: x.Username, Password: x.Password}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for {
		_, err := ch.client.Open(ctx, connect.NewRequest(req))
		if err == nil {
			break
		}
		if connect.CodeOf(err) != connect.CodeUnavailable {
			return fmt.Errorf("browser: starting the context's process: %w", err)
		}
		select {
		case <-ch.exited:
			return ch.ended()
		case <-ctx.Done():
			return fmt.Errorf("browser: starting the context's process: %w", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	sctx, stop := context.WithCancel(context.Background())
	ch.stop = stop
	ch.events = ch.client.Events(sctx)
	if err := ch.events.Send(nil); err != nil {
		stop()
		return err
	}
	go ch.receive()
	return nil
}

// receive takes the child's events, answering its questions.
func (ch *child) receive() {
	defer close(ch.lost)
	for {
		ev, err := ch.events.Receive()
		if err != nil {
			return
		}
		ch.mu.Lock()
		p := ch.pages[ev.PageId]
		ch.mu.Unlock()
		ch.handle(p, ev)
		ch.mu.Lock()
		ch.taken++
		close(ch.more)
		ch.more = make(chan struct{})
		ch.mu.Unlock()
	}
}

// caught waits until the events the child sent before the answer to a
// call, n by the answer's header h, have been handled.
func (ch *child) caught(h http.Header) {
	n, err := strconv.ParseUint(h.Get(eventsHeader), 10, 64)
	if err != nil {
		return
	}
	for {
		ch.mu.Lock()
		taken, more := ch.taken, ch.more
		ch.mu.Unlock()
		if taken >= n {
			return
		}
		select {
		case <-more:
		case <-ch.lost:
			return
		}
	}
}

// handle handles event ev of page p, nil if it is closed: a console
// message or an error at once, a question on a goroutine of its own.
func (ch *child) handle(p *Page, ev *browserv1.EventsResponse) {
	switch e := ev.Event.(type) {
	case *browserv1.EventsResponse_Console:
		if p != nil {
			p.consoled(e.Console.Level, e.Console.Text)
		}
	case *browserv1.EventsResponse_Error:
		if p != nil {
			p.failed(errors.New(e.Error.Message))
		}
	case *browserv1.EventsResponse_Dialog:
		go func() {
			a := &browserv1.DialogAnswer{}
			if p != nil {
				a.Text, a.Accept = p.asked(e.Dialog.Kind, e.Dialog.Message, e.Dialog.Default)
			}
			ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_Dialog{Dialog: a}})
		}()
	case *browserv1.EventsResponse_Navigation:
		go func() {
			a := &browserv1.NavigationAnswer{}
			n := e.Navigation
			if err := ch.opt.Navigation(Navigation{URL: n.Url, From: n.From, Redirect: n.Redirect}); err != nil {
				a.Refused, a.Error = true, err.Error()
				ch.mu.Lock()
				ch.refusals[ev.QuestionId] = err
				if ch.order = append(ch.order, ev.QuestionId); len(ch.order) > refusalsKept {
					delete(ch.refusals, ch.order[0])
					ch.order = ch.order[1:]
				}
				ch.mu.Unlock()
			}
			ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_Navigation{Navigation: a}})
		}()
	case *browserv1.EventsResponse_DragOut:
		go func() {
			d := window.DragData{Files: e.DragOut.Files}
			for _, it := range e.DragOut.Items {
				d.Items = append(d.Items, window.DragItem{Type: it.Type, Data: it.Data})
			}
			a := &browserv1.DragOutAnswer{}
			effect, err := ch.opt.Drag.StartDrag(context.Background(), d, e.DragOut.Allowed)
			if err != nil {
				a.Effect, a.Error = "none", err.Error()
			} else {
				a.Effect = effect
			}
			ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_DragOut{DragOut: a}})
		}()
	case *browserv1.EventsResponse_NotificationShow, *browserv1.EventsResponse_NotificationClose, *browserv1.EventsResponse_NotificationPermission:
		go ch.notification(ev)
	case *browserv1.EventsResponse_Route:
		go ch.routed(p, ev, e.Route)
	case *browserv1.EventsResponse_Net:
		ch.netEvent(p, e.Net)
	case *browserv1.EventsResponse_WebSocketRouted:
		ch.socketRouted(p, e.WebSocketRouted)
	case *browserv1.EventsResponse_WebSocketEvent:
		ch.socketEvent(e.WebSocketEvent)
	case *browserv1.EventsResponse_Download:
		if p != nil {
			ch.download(p, e.Download)
		}
	case *browserv1.EventsResponse_PageOpened:
		ch.popup(p, e.PageOpened)
	case *browserv1.EventsResponse_PageClosed:
		if p != nil {
			ch.shut(p)
		}
	case *browserv1.EventsResponse_FileChooser:
		if p != nil {
			p.choosers.tell(&FileChooser{p: p, ref: e.FileChooser.Ref, multiple: e.FileChooser.Multiple})
		}
	case *browserv1.EventsResponse_Fetch:
		go func() {
			r := fromFetch(e.Fetch)
			a := &browserv1.FetchAnswer{}
			body, err := ch.opt.Fetch(r)
			if err != nil {
				a.Failed, a.Error = true, err.Error()
			}
			a.Body = body
			if r.Reply != nil {
				a.Reply = &browserv1.Reply{Status: int32(r.Reply.Status), Header: toHeaders(r.Reply.Header), Url: r.Reply.URL, Referrer: r.Reply.Referrer}
			}
			ch.answer(&browserv1.EventsRequest{QuestionId: ev.QuestionId, Answer: &browserv1.EventsRequest_Fetch{Fetch: a}})
		}()
	}
}

func (ch *child) answer(a *browserv1.EventsRequest) {
	ch.sendMu.Lock()
	defer ch.sendMu.Unlock()
	ch.events.Send(a)
}

// refused is the error the hook refused the navigation it was asked about
// in question id with, nil if none.
func (ch *child) refused(id uint64) error {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	err := ch.refusals[id]
	delete(ch.refusals, id)
	return err
}

// kill kills the child for reason, which the calls on it then fail with.
func (ch *child) kill(reason error) {
	if ch.killed.CompareAndSwap(nil, &reason) {
		ch.cmd.Process.Kill()
	}
}

// ended is the error of the calls on the child once it has ended.
func (ch *child) ended() error {
	if r := ch.killed.Load(); r != nil {
		return fmt.Errorf("%w: %w", ErrProcessEnded, *r)
	}
	return fmt.Errorf("%w: %v%s", ErrProcessEnded, ch.err, ch.stderr.last())
}

// close closes the child's context and ends the process, killing it if it
// does not end in time.
func (ch *child) close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case <-ch.exited:
	default:
		ch.client.Close(ctx, connect.NewRequest(&browserv1.CloseRequest{}))
	}
	ch.stdin.Close()
	if ch.stop != nil {
		ch.stop()
	}
	select {
	case <-ch.exited:
	case <-ctx.Done():
		ch.kill(ErrClosed)
		<-ch.exited
	}
	return nil
}

// call makes call fn to the child with msg, for page p if not nil, under
// ctx: the child bounds the call by ctx's deadline and cancels it when
// ctx is canceled, and the call fails with ErrHung, the child killed, if
// its answer does not come within the page's hang time and childSlack of
// ctx ending.
func call[Req, Res any](ctx context.Context, ch *child, p *Page, fn func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) (*Res, error) {
	if p != nil {
		select {
		case <-p.dead:
			return nil, p.err
		default:
		}
	}
	id := ch.calls.Add(1)
	req := connect.NewRequest(msg)
	req.Header().Set(callHeader, strconv.FormatUint(id, 10))
	if d, ok := ctx.Deadline(); ok {
		req.Header().Set(deadlineHeader, strconv.FormatInt(d.UnixNano(), 10))
	}
	cctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	type result struct {
		res *connect.Response[Res]
		err error
	}
	done := make(chan result, 1)
	go func() {
		r, err := fn(cctx, req)
		done <- result{r, err}
	}()
	ctxDone := ctx.Done()
	var hard <-chan time.Time
	for {
		select {
		case r := <-done:
			if r.err == nil {
				ch.caught(r.res.Header())
				return r.res.Msg, nil
			}
			var ce *connect.Error
			if errors.As(r.err, &ce) {
				ch.caught(ce.Meta())
			}
			err, answered := failed(r.err, ch.refused)
			if !answered {
				// The connection failing first, the process may be
				// ending.
				select {
				case <-ch.exited:
					return nil, ch.ended()
				case <-time.After(time.Second):
				}
			}
			return nil, err
		case <-ch.exited:
			return nil, ch.ended()
		case <-ctxDone:
			ctxDone = nil
			if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
				go func() {
					cctx, cancel := context.WithTimeout(context.Background(), childSlack)
					defer cancel()
					ch.client.Cancel(cctx, connect.NewRequest(&browserv1.CancelRequest{CallId: id}))
				}()
			}
			hard = time.After(ch.hang + childSlack)
		case <-hard:
			ch.kill(ErrHung)
			<-ch.exited
			return nil, ch.ended()
		}
	}
}

// tail keeps the start and the end of what a child writes to its stderr,
// which say how it ended if it crashed: Go writes the fatal error first,
// then the stacks.
type tail struct {
	mu        sync.Mutex
	head, end []byte
	cut       bool
}

const tailSize = 2048

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(b)
	if k := min(tailSize-len(t.head), len(b)); k > 0 {
		t.head, b = append(t.head, b[:k]...), b[k:]
	}
	t.end = append(t.end, b...)
	if len(t.end) > tailSize {
		t.end, t.cut = append(t.end[:0], t.end[len(t.end)-tailSize:]...), true
	}
	return n, nil
}

// last is what was written, after a colon and a line break, or "".
func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.head) == 0 {
		return ""
	}
	s := ":\n" + string(t.head)
	if t.cut {
		s += "\n…\n"
	}
	return s + string(t.end)
}

// The calls of a page in a child, which its methods make in place of
// running on a tab.

func (ch *child) newPage(c *Context) (*Page, error) {
	ctx, cancel := bounded(context.Background(), 0)
	defer cancel()
	res, err := call(ctx, ch, nil, ch.client.NewPage, &browserv1.NewPageRequest{})
	if err != nil {
		return nil, err
	}
	return ch.page(c, res.PageId), nil
}

// page is the page of context c numbered id in the child.
func (ch *child) page(c *Context, id uint64) *Page {
	p := &Page{c: c, id: id, ended: make(chan struct{}), dead: make(chan struct{})}
	p.net.on = func(on bool) error { return ch.watch(p, on) }
	p.choosers.on = func(on bool) error {
		_, err := act(context.Background(), ch, p, ch.client.WatchFileChooser, &browserv1.WatchFileChooserRequest{PageId: p.id, On: on})
		return err
	}
	p.downloads.on = func(on bool) error {
		_, err := act(context.Background(), ch, p, ch.client.WatchDownloads, &browserv1.WatchDownloadsRequest{PageId: p.id, On: on})
		return err
	}
	ch.mu.Lock()
	ch.pages[p.id] = p
	ch.mu.Unlock()
	return p
}

// popup takes in what the child tells of popup m that a script of page
// opener opened, or of a page the context opened with no opener: the
// page, as it opens, and that it shows its first page, which the
// opener's and the context's watchers are told of.
func (ch *child) popup(opener *Page, m *browserv1.PageOpened) {
	c := ch.ctx
	if opener != nil {
		c = opener.c
	}
	if c == nil {
		return
	}
	if !m.Shown {
		p := ch.page(c, m.PageId)
		p.opener = opener
		c.mu.Lock()
		c.add(p)
		c.mu.Unlock()
		return
	}
	ch.mu.Lock()
	p := ch.pages[m.PageId]
	ch.mu.Unlock()
	if p != nil {
		if opener != nil {
			opener.popups.tell(p)
		}
		c.opened.tell(p)
	}
}

// download takes in event e of a download of page p in the child: as it
// starts, a Download whose Cancel the child does, which ends as the child
// says it did, or as the page does.
func (ch *child) download(p *Page, e *browserv1.Download) {
	if e.Ended {
		d := p.keptDownload(e.Id)
		if d == nil {
			return
		}
		p.dropDownload(e.Id)
		var err error
		if e.Failure != "" {
			err = errors.New(e.Failure)
		}
		d.end(e.Body, err)
		return
	}
	id := e.Id
	d := newDownload(p, e.Url, e.Name, func() {
		act(context.Background(), ch, p, ch.client.CancelDownload, &browserv1.CancelDownloadRequest{PageId: p.id, Id: id})
	})
	p.dlMu.Lock()
	if p.dlKept == nil {
		p.dlKept = map[uint64]*Download{}
	}
	p.dlKept[id] = d
	p.dlMu.Unlock()
	go func() {
		select {
		case <-d.done:
		case <-p.dead:
			d.end(nil, p.err)
		}
	}()
	p.downloads.tell(d)
}

// shut takes in that page p closed in the child, as its script closed it.
func (ch *child) shut(p *Page) {
	ch.mu.Lock()
	_, open := ch.pages[p.id]
	delete(ch.pages, p.id)
	ch.mu.Unlock()
	if !open {
		return
	}
	p.kill(ErrClosed)
	p.c.forget(p)
	p.closes.tell(p)
}

func (ch *child) closePage(p *Page) error {
	ch.mu.Lock()
	_, open := ch.pages[p.id]
	delete(ch.pages, p.id)
	ch.mu.Unlock()
	var err error
	if open {
		ctx, cancel := context.WithTimeout(context.Background(), ch.hang+childSlack)
		defer cancel()
		_, err = call(ctx, ch, p, ch.client.ClosePage, &browserv1.ClosePageRequest{PageId: p.id})
	}
	p.kill(ErrClosed)
	if errors.Is(err, ErrClosed) {
		err = nil
	}
	return err
}

func (ch *child) navigate(ctx context.Context, p *Page, kind browserv1.NavigateKind, u string, opt GotoOptions) (*Response, error) {
	ctx, cancel := bounded(ctx, ch.opt.NavigationTimeout)
	defer cancel()
	res, err := call(ctx, ch, p, ch.client.Navigate, &browserv1.NavigateRequest{PageId: p.id, Kind: kind, Url: u, WaitUntil: string(opt.WaitUntil)})
	if err != nil || res.Response == nil {
		return nil, err
	}
	r := res.Response
	return &Response{URL: r.Url, Status: int(r.Status), StatusText: r.StatusText, Header: fromHeaders(r.Header)}, nil
}

func (ch *child) frameGoto(ctx context.Context, p *Page, tg target, u string, opt GotoOptions) (*Response, error) {
	if tg.loc != nil && tg.loc.err != nil {
		return nil, tg.loc.err
	}
	ctx, cancel := bounded(ctx, ch.opt.NavigationTimeout)
	defer cancel()
	res, err := call(ctx, ch, p, ch.client.Navigate, &browserv1.NavigateRequest{PageId: p.id, Kind: browserv1.NavigateKind_NAVIGATE_KIND_FRAME_GOTO,
		Url: u, WaitUntil: string(opt.WaitUntil), Target: tg.wire()})
	if err != nil || res.Response == nil {
		return nil, err
	}
	r := res.Response
	return &Response{URL: r.Url, Status: int(r.Status), StatusText: r.StatusText, Header: fromHeaders(r.Header)}, nil
}

func (ch *child) evaluate(ctx context.Context, p *Page, src string, arg any, tg target, all bool) (json.RawMessage, error) {
	req := &browserv1.EvaluateRequest{PageId: p.id, Source: src, All: all}
	if !tg.none() {
		if tg.loc != nil && tg.loc.err != nil {
			return nil, tg.loc.err
		}
		req.Target = tg.wire()
	}
	if arg != nil {
		var err error
		if req.Arg, err = json.Marshal(arg); err != nil {
			return nil, err
		}
	}
	res, err := call(ctx, ch, p, ch.client.Evaluate, req)
	if err != nil {
		return nil, err
	}
	return res.Result, nil
}

// act makes call fn of page p to the child, bounded by the context's
// ActionTimeout as the methods of a page in process are.
func act[Req, Res any](ctx context.Context, ch *child, p *Page, fn func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) (*Res, error) {
	ctx, cancel := bounded(ctx, ch.opt.ActionTimeout)
	defer cancel()
	return call(ctx, ch, p, fn, msg)
}
