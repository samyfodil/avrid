package browser

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// eventStreams serves the event streams of testdata/eventsource.html on
// mux.
func eventStreams(mux *http.ServeMux) {
	// The event streams: a stream that echoes the headers it was asked
	// for with, ends and asks to be asked again soon, then the next with
	// the last event's ID, then no content, which ends it for good.
	mux.HandleFunc("/sse/stream", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		echo := "data: accept=" + r.Header.Get("Accept") + " cache=" + r.Header.Get("Cache-Control") + " last=" + r.Header.Get("Last-Event-ID") +
			" mode=" + r.Header.Get("Sec-Fetch-Mode") + " dest=" + r.Header.Get("Sec-Fetch-Dest") + " origin=" + r.Header.Get("Origin") + "\n\n"
		switch r.Header.Get("Last-Event-ID") {
		case "":
			h.Set("Content-Type", "text/event-stream")
			io.WriteString(w, "\xEF\xBB\xBF: a comment\n"+echo+"data: one\n\nevent: custom\ndata: two\ndata: lines\nid: 7\n\ndata:three\r\n\r\n"+
				"id\n\ndata: x\rdata: y\r\rretry: 50\ndata\n\nevent: nothing\n\nid: a\x00b\ndata: nul\n\nretry: x\nbad field\ndata: \xe9t\xe9\n\nid: last\ndata: end\n\ndata: unfinished")
		case "last":
			h.Set("Content-Type", "text/event-stream; charset=iso-8859-1")
			io.WriteString(w, echo+"id: second\ndata: again\n\n")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/sse/text", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "data: plain\n\n") })
	mux.HandleFunc("/sse/missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/sse/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/sse/held", http.StatusFound) })
	// held sends one event, then holds the stream open until the client
	// closes it.
	mux.HandleFunc("/sse/held", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: held\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
}

// TestEventSource checks EventSource against Chrome 143: its interface,
// the errors of its constructor, the request for a stream, a stream
// interpreted line by line, asked for again as it ends with the last
// event's ID, those it fails for their status, type, charset or scheme,
// a redirected one, one closed by a script, and one in a worker.
func TestEventSource(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "eventsource", result))
	defer srv.Close()
	got := pageResult(t, srv.URL+"/", result)
	compareLines(t, "eventsource", strings.ReplaceAll(got, strings.TrimPrefix(srv.URL, "http://"), "127.0.0.1:48787"))
}
