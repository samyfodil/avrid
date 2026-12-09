package browser

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/cookies"
)

// TestResponseBounds checks a response's body may not pass Options.MaxBody,
// as it comes or decoded, fetched or streamed, and a stream's response must
// start coming in time.
func TestResponseBounds(t *testing.T) {
	const max = 1000
	var bomb bytes.Buffer
	z := gzip.NewWriter(&bomb)
	z.Write(make([]byte, 100*max))
	z.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fits":
			w.Write(make([]byte, max))
		case "/big":
			w.Write(make([]byte, max+1))
		case "/bomb":
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(bomb.Bytes())
		case "/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			for range 3 {
				w.Write(make([]byte, max/2))
				w.(http.Flusher).Flush()
			}
		case "/silent":
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	n := newNetwork(&Options{MaxBody: max}, cookies.New())
	for path, want := range map[string]error{"/fits": nil, "/big": errTooLarge, "/bomb": errTooLarge} {
		body, err := n.fetch(&Request{URL: srv.URL + path})
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
		if want == nil && len(body) != max {
			t.Errorf("%s: %d bytes, want %d", path, len(body), max)
		}
	}
	s, err := n.stream(context.Background(), &Request{URL: srv.URL + "/stream"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(s.Body)
	s.Body.Close()
	if !errors.Is(err, errTooLarge) || len(got) != max {
		t.Errorf("a stream past the bound: %d bytes, %v; want %d, then %v", len(got), err, max, errTooLarge)
	}

	n.streams.Transport.(*http.Transport).ResponseHeaderTimeout = 50 * time.Millisecond
	start := time.Now()
	if _, err := n.stream(context.Background(), &Request{URL: srv.URL + "/silent"}); err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Errorf("a stream whose response never starts: %v, want a timeout", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a stream whose response never starts failed after %v", d)
	}
}
