package browser

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/websocket"
)

// pageServer serves testdata/name.html at /, the sockets its scripts open,
// and takes at /result what they found, which it sends to result.
func pageServer(t *testing.T, name string, result chan<- string) http.Handler {
	page, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("/result", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		select {
		case result <- string(b):
		default:
		}
	})
	// /busy.js is a script that keeps the page busy for 60ms.
	mux.HandleFunc("/busy.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, "busy(60);\n")
	})
	// /slow answers after the ms its query asks for.
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "slow "+r.URL.Query().Get("ms"))
	})
	chat := func(p string) bool { return p == "chat" }
	open := func(w http.ResponseWriter, r *http.Request, choose func(string) bool) *websocket.Conn {
		c, err := websocket.Server(w, r, choose, true)
		if err != nil {
			return nil
		}
		return c
	}
	// rest reads what comes until the socket closes.
	rest := func(c *websocket.Conn) {
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}
	mux.HandleFunc("/ws/echo", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, chat); c != nil {
			defer c.Close()
			for {
				op, b, err := c.ReadMessage()
				if err != nil {
					return
				}
				c.WriteMessage(op, b)
			}
		}
	})
	mux.HandleFunc("/ws/server-close", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, chat); c != nil {
			defer c.Close()
			c.WriteClose(4001, "server says bye")
			rest(c)
		}
	})
	mux.HandleFunc("/ws/server-close-bare", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, chat); c != nil {
			defer c.Close()
			c.WriteClose(websocket.CloseNoStatus, "")
			rest(c)
		}
	})
	mux.HandleFunc("/ws/drop", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, chat); c != nil {
			c.Close()
		}
	})
	mux.HandleFunc("/ws/reject", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusForbidden) })
	mux.HandleFunc("/ws/no-protocol", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, nil); c != nil {
			defer c.Close()
			rest(c)
		}
	})
	mux.HandleFunc("/ws/hello", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, chat); c != nil {
			defer c.Close()
			c.WriteMessage(websocket.Text, []byte("hello"))
			c.WriteMessage(websocket.Binary, []byte{1, 2, 3})
			c.WriteMessage(websocket.Text, []byte("bye"))
			rest(c)
		}
	})
	eventStreams(mux)
	mux.HandleFunc("/ws/bad-utf8", func(w http.ResponseWriter, r *http.Request) {
		if c := open(w, r, chat); c != nil {
			defer c.Close()
			c.NetConn().Write([]byte{0x81, 1, 0xff})
			rest(c)
		}
	})
	return mux
}

// pageResult runs the page at u in a browser until it sends its result.
func pageResult(t *testing.T, u string, result <-chan string) string {
	t.Helper()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(u)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		select {
		case s := <-result:
			return s
		default:
		}
		step(b)
		b.poll()
		b.rt.Advance(20 * time.Millisecond)
		if b.rt.WantsFrame() {
			if err := b.rt.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no result")
	return ""
}

// compareLines reports where got differs from testdata/name.want.
func compareLines(t *testing.T, name, got string) {
	t.Helper()
	want, err := os.ReadFile("testdata/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got, "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, a, b)
		}
	}
}

// TestWebSocket checks WebSocket against Chrome 143: its interface, the
// errors of its constructor, send and close, its messages both ways,
// text and binary, compressed, and how it opens, fails and closes, at
// either end's asking.
func TestWebSocket(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "websocket", result))
	defer srv.Close()
	got := pageResult(t, srv.URL+"/", result)
	compareLines(t, "websocket", strings.ReplaceAll(got, strings.TrimPrefix(srv.URL, "http://"), "127.0.0.1:48784"))
}

// TestWebSocketStream checks WebSocketStream and WebSocketError against
// Chrome 143: their interfaces, their errors, messages both ways through
// the streams, and how the socket opens, fails and closes, at either
// end's asking, through the streams or an abort signal.
func TestWebSocketStream(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "wsstream", result))
	defer srv.Close()
	compareLines(t, "wsstream", pageResult(t, srv.URL+"/", result))
}

// TestWebSocketHandshake checks the handshake a page's WebSocket sends,
// against the one Chrome 143 sends, header for header in its order, with
// the page's cookies, and the cookies kept from the server's answer.
func TestWebSocketHandshake(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	sent := make(chan []string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		var lines []string
		for {
			s, err := br.ReadString('\n')
			if err != nil {
				return
			}
			if s = strings.TrimRight(s, "\r\n"); s == "" {
				break
			}
			lines = append(lines, s)
		}
		sent <- lines
		var key string
		for _, s := range lines {
			if k, v, _ := strings.Cut(s, ": "); k == "Sec-WebSocket-Key" {
				key = v
			}
		}
		io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
			websocket.AcceptKey(key)+"\r\nSec-WebSocket-Protocol: superchat\r\nSet-Cookie: fromws=1; SameSite=Strict\r\nSet-Cookie: wsnone=1; SameSite=None\r\n\r\n")
		br.Read(make([]byte, 64))
		c.Write([]byte{0x88, 2, 0x03, 0xe8})
	}()
	ws := "ws://" + l.Addr().String()
	result := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/result" {
			b, _ := io.ReadAll(r.Body)
			result <- string(b)
			return
		}
		w.Header().Set("Set-Cookie", "k=v; SameSite=Lax")
		io.WriteString(w, `<!doctype html><script>
const out = [];
const ws = new WebSocket('`+ws+`/ws?x=1', ['chat', 'superchat']);
ws.onopen = () => { out.push('open ' + ws.protocol + ' ' + document.cookie); ws.close(); };
ws.onerror = e => out.push('error');
ws.onclose = e => {
	out.push('close ' + e.code + ' ' + e.wasClean + ' ' + JSON.stringify(e.reason) + ' ' + document.cookie);
	fetch('/result', { method: 'POST', body: out.join('\n') });
};
</script>`)
	}))
	defer srv.Close()
	got := pageResult(t, srv.URL+"/", result)
	if want := "open superchat k=v; fromws=1\nclose 1000 true \"\" k=v; fromws=1"; got != want {
		t.Errorf("page: %q, want %q", got, want)
	}
	lines := <-sent
	want := []string{
		"GET /ws?x=1 HTTP/1.1",
		"Host: " + l.Addr().String(),
		"Connection: Upgrade",
		"Pragma: no-cache",
		"Cache-Control: no-cache",
		"User-Agent: " + js.UserAgent,
		"Upgrade: websocket",
		"Origin: " + srv.URL,
		"Sec-WebSocket-Version: 13",
		"Accept-Encoding: gzip, deflate, br, zstd",
		"Accept-Language: " + js.AcceptLanguage(js.Languages()),
		"Cookie: k=v",
		"Sec-WebSocket-Key: *",
		"Sec-WebSocket-Extensions: permessage-deflate; client_max_window_bits",
		"Sec-WebSocket-Protocol: chat, superchat",
	}
	for i := range max(len(lines), len(want)) {
		var g, w string
		if i < len(lines) {
			g = lines[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if k, ok := strings.CutSuffix(w, "*"); ok && strings.HasPrefix(g, k) && len(g) == len(k)+24 {
			continue
		}
		if g != w {
			t.Errorf("line %d: %q, want %q", i+1, g, w)
		}
	}
}

// TestWebSocketGoingAway checks that a page's sockets close as it goes
// away, with status 1001 and no reason, as Chrome 143 closes them.
func TestWebSocketGoingAway(t *testing.T) {
	closed := make(chan string, 1)
	result := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<!doctype html><script>
const ws = new WebSocket('ws://' + location.host + '/ws');
ws.onopen = () => { location.href = '/other'; };
</script>`)
	})
	mux.HandleFunc("/other", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<!doctype html><script>fetch('/result', { method: 'POST', body: 'other' });</script>`)
	})
	mux.HandleFunc("/result", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		result <- string(b)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Server(w, r, nil, true)
		if err != nil {
			return
		}
		defer c.Close()
		_, _, err = c.ReadMessage()
		var e *websocket.CloseError
		if errors.As(err, &e) {
			closed <- fmt.Sprintf("%d %q", e.Code, e.Reason)
		} else {
			closed <- fmt.Sprint(err)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if got := pageResult(t, srv.URL+"/", result); got != "other" {
		t.Fatalf("page %q", got)
	}
	select {
	case got := <-closed:
		if got != `1001 ""` {
			t.Errorf("closed %s, want 1001", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the socket did not close")
	}
}
