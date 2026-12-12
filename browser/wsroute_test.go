package browser

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/websocket"
)

// TestRouteWebSocketChrome routes a page's WebSockets and its context's:
// mocked, passed through, with the messages each way rewritten, closed by
// the page, the server or the route, with codes and reasons, closed by
// the page as they open, in text and binary, a frame's and a worker's,
// as the page goes away, and for documents loaded before and after a
// route was set up, as testdata/wsroute.want has Chrome 143 do the same
// through Playwright 1.58: zz_loc/wsroute/wsroute.mjs, with
// zz_loc/wsroute/srv the server below.
func TestRouteWebSocketChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/wsroute.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	logs := map[string][]string{}
	logf := func(path, format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logs[path] = append(logs[path], fmt.Sprintf(format, args...))
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			w.Header().Set("Content-Type", "text/html")
			w.Write(page)
			return
		}
		path := r.URL.Path
		if path == "/refused" {
			logf(path, "refused")
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		if path == "/early" {
			time.Sleep(300 * time.Millisecond)
		}
		c, err := websocket.Server(w, r, func(p string) bool { return p == "p2" }, true)
		if err != nil {
			return
		}
		defer c.Close()
		logf(path, "open protocol=%q", c.Protocol)
		c.WriteMessage(websocket.Text, []byte("hello "+path))
		for {
			op, b, err := c.ReadMessage()
			if err != nil {
				var ce *websocket.CloseError
				if errors.As(err, &ce) {
					logf(path, "close %d %q clean=%v", ce.Code, ce.Reason, ce.Clean)
				} else {
					logf(path, "end %v", err)
				}
				return
			}
			if op == websocket.Text {
				logf(path, "text %s", b)
				if string(b) == "close-me" {
					c.WriteClose(4001, "server bye")
					continue
				}
				c.WriteMessage(websocket.Text, append([]byte("echo "), b...))
			} else {
				logf(path, "binary %s", hex.EncodeToString(b))
				c.WriteMessage(websocket.Binary, append(b, 0xff))
			}
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	host := l.Addr().String()
	base := "http://" + host

	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	routeLogs := map[string][]string{}
	r := func(name, s string) {
		mu.Lock()
		defer mu.Unlock()
		routeLogs[name] = append(routeLogs[name], strings.ReplaceAll(s, host, "HOST"))
	}
	format := func(m WebSocketMessage) string {
		if m.Binary {
			return "binary " + hex.EncodeToString(m.Data)
		}
		return "text " + string(m.Data)
	}
	closed := func(code int, reason string) string { return strconv.Itoa(code) + " " + strconv.Quote(reason) }
	route := func(on interface {
		RouteWebSocket(context.Context, URLPattern, func(*WebSocketRoute)) error
	}, pattern URLPattern, handler func(*WebSocketRoute)) {
		t.Helper()
		if err := on.RouteWebSocket(ctx, pattern, handler); err != nil {
			t.Fatal(err)
		}
	}
	connect := func(ws *WebSocketRoute) *WebSocketRoute {
		s, err := ws.ConnectToServer()
		if err != nil {
			t.Error(err)
		}
		return s
	}
	route(c, Glob("**/ctx*"), func(ws *WebSocketRoute) {
		r("ctx", "context route "+ws.URL())
		connect(ws)
	})
	route(p, Glob("**/mock"), func(ws *WebSocketRoute) {
		r("mock", "handler "+ws.URL())
		ws.OnMessage(func(m WebSocketMessage) {
			r("mock", "page sent "+format(m))
			if !m.Binary && string(m.Data) == "ping" {
				ws.SendText("pong")
			} else if m.Binary {
				ws.Send(WebSocketMessage{Data: append(m.Data, 0xfe), Binary: true})
			}
		})
	})
	route(p, Glob("**/mockclose"), func(ws *WebSocketRoute) {
		ws.SendText("welcome")
		ws.Send(WebSocketMessage{Data: []byte{1, 2}, Binary: true})
		ws.OnMessage(func(m WebSocketMessage) {
			r("mockclose", "page sent "+format(m))
			if string(m.Data) == "bye" {
				ws.Close(4002, "route bye")
			}
		})
	})
	route(p, Glob("**/mocknocode"), func(ws *WebSocketRoute) {
		ws.OnMessage(func(m WebSocketMessage) {
			r("mocknocode", "page sent "+format(m))
			ws.Close(0, "")
		})
	})
	route(p, Glob("**/mockonclose"), func(ws *WebSocketRoute) {
		ws.OnClose(func(code int, reason string) { r("mockonclose", "page closed "+closed(code, reason)) })
	})
	route(p, Glob("**/pass"), func(ws *WebSocketRoute) { connect(ws) })
	route(p, Glob("**/rewrite"), func(ws *WebSocketRoute) {
		s := connect(ws)
		r("rewrite", "server url "+s.URL())
		ws.OnMessage(func(m WebSocketMessage) {
			r("rewrite", "page sent "+format(m))
			if !m.Binary && string(m.Data) != "close-me" {
				m.Data = append([]byte("to-server "), m.Data...)
			}
			s.Send(m)
		})
		s.OnMessage(func(m WebSocketMessage) {
			r("rewrite", "server sent "+format(m))
			if !m.Binary {
				m.Data = append([]byte("to-page "), m.Data...)
			}
			ws.Send(m)
		})
	})
	route(p, Glob("**/serverclose"), func(ws *WebSocketRoute) {
		s := connect(ws)
		s.OnClose(func(code int, reason string) {
			r("serverclose", "server closed "+closed(code, reason))
			ws.Close(4500, "replaced")
		})
	})
	route(p, Glob("**/pageclose"), func(ws *WebSocketRoute) {
		s := connect(ws)
		ws.OnClose(func(code int, reason string) {
			r("pageclose", "page closed "+closed(code, reason))
			s.Close(4600, "route closes")
		})
	})
	route(p, Glob("**/ctxpage"), func(ws *WebSocketRoute) {
		r("ctx", "page route "+ws.URL())
		ws.SendText("from page route")
	})
	route(p, URLRegexp(regexp.MustCompile(`/refused$`)), func(ws *WebSocketRoute) { connect(ws) })
	route(p, Glob("**/early"), func(ws *WebSocketRoute) {
		s := connect(ws)
		s.SendText("early to server")
		ws.SendText("early to page")
	})
	route(p, Glob("**/slow"), func(ws *WebSocketRoute) {
		ws.OnClose(func(code int, reason string) { r("slow", "page closed "+closed(code, reason)) })
		time.Sleep(300 * time.Millisecond)
	})
	route(p, Glob("**/slowc"), func(ws *WebSocketRoute) { time.Sleep(300 * time.Millisecond) })
	route(p, Glob("**/fmock"), func(ws *WebSocketRoute) {
		r("frame", "routed "+ws.URL())
		ws.SendText("mocked")
	})
	route(p, Glob("**/wmock"), func(ws *WebSocketRoute) {
		r("worker", "routed "+ws.URL())
		ws.SendText("mocked")
	})
	route(p, Glob("**/nav"), func(ws *WebSocketRoute) {
		s := connect(ws)
		ws.OnClose(func(code int, reason string) { r("nav", "page closed "+closed(code, reason)) })
		s.OnClose(func(code int, reason string) { r("nav", "server closed "+closed(code, reason)) })
	})
	if _, err := p.Goto(ctx, base+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	route(p, Glob("**/late*"), func(ws *WebSocketRoute) {
		name := "late"
		if strings.HasSuffix(ws.URL(), "2") {
			name = "late2"
		}
		r(name, "routed "+ws.URL())
		ws.SendText("mocked")
	})
	var out []string
	printed := map[string]int{}
	scenarios := []struct {
		name  string
		paths []string
	}{{"late", []string{"/late"}}, {"mock", []string{"/mock"}}, {"mockclose", []string{"/mockclose"}}, {"mocknocode", []string{"/mocknocode"}},
		{"mockonclose", []string{"/mockonclose"}}, {"pass", []string{"/pass"}}, {"rewrite", []string{"/rewrite"}},
		{"serverclose", []string{"/serverclose"}}, {"pageclose", []string{"/pageclose"}}, {"ctx", []string{"/ctxa", "/ctxpage"}},
		{"plain", []string{"/plain"}}, {"refused", []string{"/refused"}}, {"early", []string{"/early"}}, {"slow", []string{"/slow"}},
		{"slowc", []string{"/slowc"}}, {"frame", []string{"/fmock"}}, {"worker", []string{"/wmock"}},
		{"nav", []string{"/nav"}}, {"late2", []string{"/late2"}}}
	for _, sc := range scenarios {
		out = append(out, "== "+sc.name)
		call := sc.name + "()"
		switch {
		case strings.HasPrefix(sc.name, "late"):
			call = "late('" + sc.paths[0] + "')"
		case strings.HasPrefix(sc.name, "slow"):
			call = "connecting('" + sc.paths[0] + "')"
		}
		v, err := p.Evaluate(ctx, call, nil)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		if err := json.Unmarshal(v, &lines); err != nil {
			t.Fatalf("%s: %s", sc.name, v)
		}
		if sc.name == "nav" {
			if _, err := p.Goto(ctx, base+"/?after", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(300 * time.Millisecond)
		for _, l := range lines {
			out = append(out, "page: "+l)
		}
		mu.Lock()
		for _, l := range routeLogs[sc.name] {
			out = append(out, "route: "+l)
		}
		printed[sc.name] = len(routeLogs[sc.name])
		for _, path := range sc.paths {
			for _, l := range logs[path] {
				out = append(out, "server "+path+": "+l)
			}
		}
		mu.Unlock()
	}
	time.Sleep(300 * time.Millisecond)
	out = append(out, "== after")
	mu.Lock()
	for _, sc := range scenarios {
		for _, l := range routeLogs[sc.name][printed[sc.name]:] {
			out = append(out, "route "+sc.name+": "+l)
		}
	}
	mu.Unlock()

	// A document loaded before any route stood in for WebSockets keeps
	// its own; the next one has them routed.
	out = append(out, "== fresh")
	c2, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := c2.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Goto(ctx, base+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	route(p2, Glob("**/fresh*"), func(ws *WebSocketRoute) {
		r("fresh", "routed "+ws.URL())
		ws.SendText("mocked")
	})
	for i, path := range []string{"/fresh", "/fresh2"} {
		if i == 1 {
			if _, err := p2.Reload(ctx, GotoOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		v, err := p2.Evaluate(ctx, "late('"+path+"')", nil)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		if err := json.Unmarshal(v, &lines); err != nil {
			t.Fatalf("%s: %s", path, v)
		}
		for _, l := range lines {
			out = append(out, "page: "+l)
		}
	}
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	for _, l := range routeLogs["fresh"] {
		out = append(out, "route: "+l)
	}
	for _, path := range []string{"/fresh", "/fresh2"} {
		for _, l := range logs[path] {
			out = append(out, "server "+path+": "+l)
		}
	}
	mu.Unlock()
	compareLines(t, "wsroute", strings.Join(out, "\n"))
}

// TestRouteWebSocketLeave has a document go away with routed WebSockets
// still open, mocked, connected to the server and passed through, and
// checks that what ran them ends with it.
func TestRouteWebSocketLeave(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!doctype html><p>x"))
			return
		}
		c, err := websocket.Server(w, r, nil, true)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	host := l.Addr().String()
	base := "http://" + host

	stacks := func(sub string) int {
		var b bytes.Buffer
		pprof.Lookup("goroutine").WriteTo(&b, 2)
		n := 0
		for _, g := range strings.Split(b.String(), "\n\n") {
			if strings.Contains(g, sub) {
				n++
			}
		}
		return n
	}
	held := func() int { return stacks("(*mockSocket).ReadMessage") + stacks("(*Runtime).runSocket") }
	before := held()

	b, err := Launch(LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.RouteWebSocket(ctx, Glob("**/mock"), func(*WebSocketRoute) {}); err != nil {
		t.Fatal(err)
	}
	if err := p.RouteWebSocket(ctx, Glob("**/conn"), func(ws *WebSocketRoute) {
		if _, err := ws.ConnectToServer(); err != nil {
			t.Error(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := p.Goto(ctx, base+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/mock", "/conn", "/pass"} {
			v, err := p.Evaluate(ctx, `new Promise(r => { const w = new WebSocket('ws://`+host+path+`'); w.onopen = () => r(w.readyState); w.onclose = () => r(w.readyState); })`, nil)
			if err != nil {
				t.Fatal(err)
			}
			if string(v) != "1" {
				t.Fatalf("%s: readyState %s", path, v)
			}
		}
	}
	if _, err := p.Goto(ctx, base+"/?end", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for held() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines still run sockets of documents that went away", held()-before)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
