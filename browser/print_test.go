package browser

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPrintOption checks that a page's window.print() reaches
// Options.Print once its load event is done.
func TestPrintOption(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><script>print(); print()</script>`)
	}))
	defer srv.Close()
	printed := 0
	b, _ := newNetTest(t, Options{Print: func() { printed++ }})
	b.visit(srv.URL + "/")
	step(b)
	if printed != 1 {
		t.Errorf("printed %d times, want once", printed)
	}
}
