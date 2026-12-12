package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestEvaluateValuesChrome evaluates in a page each script of
// testdata/evalvalues.want and checks the JSON Evaluate gives against
// the JSON of what Playwright 1.58's evaluate gives in Chrome 143
// (zz_loc/evalvalues.mjs), with a reference back to an object it is in
// as null and a BigInt as its number.
func TestEvaluateValuesChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/evalvalues.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<p id=a>x</p>`)
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimRight(string(want), "\n"), "\n") {
		src := l[:strings.LastIndex(l, " => ")]
		v, err := p.Evaluate(ctx, src, nil)
		s := string(v)
		switch {
		case err != nil:
			s = "THROWS " + err.Error()
		case v == nil:
			s = "<undefined>"
		}
		got = append(got, src+" => "+s)
	}
	compareLines(t, "evalvalues", strings.Join(got, "\n"))
}
