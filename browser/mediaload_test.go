package browser

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// mediaServer serves media whose bytes the page lets out, to see how a
// media element loads them as they arrive: /m/<file>?id=<gate> sends what
// /allow?id=<gate>&to=<bytes> allows, range=0 answers without ranges,
// len=0 without a length, to=<url> redirects there, acao=<origin> allows
// CORS; gen<N>.wav is N seconds of silence, ramp<N>.wav N seconds that say
// where they are (rampWAV). /log is the requests since it was last asked.
type mediaServer struct {
	mu     sync.Mutex
	cond   *sync.Cond
	log    []string
	allow  map[string]int64
	result chan string
	page   []byte
	// other is the server of the page's other origin, which the log names
	// as such.
	other, self string
}

func newMediaServer(t *testing.T, name string) *mediaServer {
	page, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	s := &mediaServer{allow: map[string]int64{}, result: make(chan string, 1), page: page}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *mediaServer) logf(f string, a ...any) {
	s.mu.Lock()
	s.log = append(s.log, fmt.Sprintf(f, a...))
	s.mu.Unlock()
}

func silentWAV(secs int) []byte {
	rate, ch := 44100, 2
	n := secs * rate * ch * 2
	b := make([]byte, 44+n)
	wavHeader(b, rate, ch, n)
	return b
}

// rampWAV is secs seconds of 44.1 kHz stereo whose frame i is
// 1000 + i % 30000 on the left and 1000 + i / 30000 on the right.
func rampWAV(secs int) []byte {
	rate, ch := 44100, 2
	n := secs * rate * ch * 2
	b := make([]byte, 44+n)
	wavHeader(b, rate, ch, n)
	for i := range secs * rate {
		l, r := 1000+i%30000, 1000+i/30000
		p := 44 + 4*i
		b[p], b[p+1], b[p+2], b[p+3] = byte(l), byte(l>>8), byte(r), byte(r>>8)
	}
	return b
}

// wavHeader writes the header of n bytes of 16-bit PCM at rate in ch
// channels.
func wavHeader(b []byte, rate, ch, n int) {
	le32 := func(p int, v uint32) { b[p], b[p+1], b[p+2], b[p+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24) }
	copy(b, "RIFF")
	le32(4, uint32(36+n))
	copy(b[8:], "WAVEfmt ")
	le32(16, 16)
	b[20], b[22] = 1, byte(ch)
	le32(24, uint32(rate))
	le32(28, uint32(rate*ch*2))
	b[32], b[34] = byte(ch*2), 16
	copy(b[36:], "data")
	le32(40, uint32(n))
}

func (s *mediaServer) file(name string) []byte {
	if n, ok := strings.CutPrefix(name, "gen"); ok && strings.HasSuffix(n, ".wav") {
		secs, _ := strconv.Atoi(strings.TrimSuffix(n, ".wav"))
		return silentWAV(secs)
	}
	if n, ok := strings.CutPrefix(name, "ramp"); ok && strings.HasSuffix(n, ".wav") {
		secs, _ := strconv.Atoi(strings.TrimSuffix(n, ".wav"))
		return rampWAV(secs)
	}
	if strings.ContainsAny(name, "/\\") {
		return nil
	}
	b, err := os.ReadFile("testdata/mediaload/" + name)
	if err != nil {
		return nil
	}
	return b
}

// handler is the server of the origin named self.
func (s *mediaServer) handler(self string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(s.page)
	})
	mux.HandleFunc("/result", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		select {
		case s.result <- string(b):
		default:
		}
	})
	mux.HandleFunc("/allow", func(w http.ResponseWriter, r *http.Request) {
		to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
		s.mu.Lock()
		s.allow[r.URL.Query().Get("id")] = to
		s.cond.Broadcast()
		s.mu.Unlock()
	})
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) {
		// The requests in flight log their ends as they see them.
		time.Sleep(50 * time.Millisecond)
		s.mu.Lock()
		l := s.log
		s.log = nil
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, strings.Join(l, "\n"))
	})
	mux.HandleFunc("/m/", func(w http.ResponseWriter, r *http.Request) { s.media(w, r, self) })
	return mux
}

// origin names the origin of a request's Origin header as the log has it.
func (s *mediaServer) origin(o string) string {
	switch o {
	case "":
		return ""
	case s.self:
		return "self"
	case s.other:
		return "other"
	}
	return o
}

func (s *mediaServer) media(w http.ResponseWriter, r *http.Request, self string) {
	q := r.URL.Query()
	body := s.file(strings.TrimPrefix(r.URL.Path, "/m/"))
	hdr := r.Header.Get
	line := fmt.Sprintf("%s %s %s range=%q ae=%q accept=%q dest=%s mode=%s site=%s origin=%q", self, r.Method, r.URL.RequestURI(),
		hdr("Range"), hdr("Accept-Encoding"), hdr("Accept"), hdr("Sec-Fetch-Dest"), hdr("Sec-Fetch-Mode"), hdr("Sec-Fetch-Site"), s.origin(hdr("Origin")))
	if body == nil {
		s.logf("%s -> 404", line)
		http.NotFound(w, r)
		return
	}
	if to := q.Get("to"); to != "" {
		if strings.HasPrefix(to, "other:") {
			to = s.other + to[len("other:"):]
		}
		s.logf("%s -> 302", line)
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	if q.Get("acao") != "" {
		w.Header().Set("Access-Control-Allow-Origin", s.self)
	}
	w.Header().Set("Cache-Control", "no-store")
	start, end := int64(0), int64(len(body))
	status := http.StatusOK
	if q.Get("range") != "0" {
		w.Header().Set("Accept-Ranges", "bytes")
		if rg, ok := strings.CutPrefix(hdr("Range"), "bytes="); ok {
			a, b, _ := strings.Cut(rg, "-")
			start, _ = strconv.ParseInt(a, 10, 64)
			if b != "" {
				e, _ := strconv.ParseInt(b, 10, 64)
				end = min(e+1, end)
			}
			if start >= int64(len(body)) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(body)))
				s.logf("%s -> 416", line)
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			status = http.StatusPartialContent
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end-1, len(body)))
		}
	}
	if q.Get("len") != "0" {
		w.Header().Set("Content-Length", strconv.FormatInt(end-start, 10))
	}
	s.logf("%s -> %d", line, status)
	w.WriteHeader(status)
	id := q.Get("id")
	fl := w.(http.Flusher)
	pos := start
	ctx := r.Context()
	stop := context.AfterFunc(ctx, func() {
		s.mu.Lock()
		s.cond.Broadcast()
		s.mu.Unlock()
	})
	defer stop()
	for pos < end {
		lim := end
		if id != "" {
			s.mu.Lock()
			for s.allow[id] <= pos && ctx.Err() == nil {
				s.cond.Wait()
			}
			lim = min(end, s.allow[id])
			s.mu.Unlock()
			if ctx.Err() != nil {
				break
			}
		}
		if _, err := w.Write(body[pos:lim]); err != nil {
			break
		}
		fl.Flush()
		pos = lim
	}
	if pos < end {
		s.logf("closed %s at %d", r.URL.RequestURI(), pos)
	}
}

// startMediaServers starts the origin of mediaload.html and the other one.
func startMediaServers(t *testing.T) (*mediaServer, *httptest.Server, *httptest.Server) {
	return startMediaServersOn(t, "mediaload.html")
}

// startMediaServersOn starts the origin of testdata page and the other one.
func startMediaServersOn(t *testing.T, page string) (*mediaServer, *httptest.Server, *httptest.Server) {
	s := newMediaServer(t, page)
	a := httptest.NewUnstartedServer(s.handler("self"))
	b := httptest.NewUnstartedServer(s.handler("other"))
	a.Start()
	b.Start()
	s.self, s.other = a.URL, b.URL
	return s, a, b
}

// TestMediaLoad checks how audio and video elements load media as it
// arrives against Chrome 143 on the same server: the range requests, the
// events and states the page sees as the bytes come, seeks past them, and
// servers without ranges or a length.
func TestMediaLoad(t *testing.T) {
	s, a, o := startMediaServers(t)
	defer a.Close()
	defer o.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	u, want := a.URL+"/?other="+o.URL, "mediaload"
	if v := os.Getenv("ONLY"); v != "" {
		u, want = u+"&only="+v, "zz_mediaload_"+v
	}
	b.visit(u)
	// The page's clock runs a few times as fast as the network's, which
	// sends what the page lets it at once.
	for end := time.Now().Add(180 * time.Second); time.Now().Before(end); {
		select {
		case got := <-s.result:
			compareLines(t, want, got)
			return
		default:
		}
		step(b)
		b.poll()
		if b.rt.WantsFrame() {
			if err := b.rt.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		b.rt.Advance(4 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no result")
}
