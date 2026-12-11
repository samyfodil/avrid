package browser

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestBaseChrome changes the base URL of documents after they loaded
// what they show, and checks their URLs and what they load against
// Chrome 143's (zz_loc/base): base elements put in, changed and taken
// out, a URL pushed, base elements the parser meets after part of the
// document, those of the page of an about:blank frame, base elements
// put in with what loads against them, and constructed style sheets a
// document adopts. baseURI and the URLs of links, images, scripts and
// forms follow the base URL as it is, and what loads after it changed
// loads against it, while what an image, a style sheet, a style element
// or a style attribute loaded before stays as it was until it loads
// again; an about:blank frame's document keeps the base URL its page
// had when it was made, a constructed sheet that of its document when
// it was constructed. Each step asks what loaded during it.
func TestBaseChrome(t *testing.T) {
	img, err := os.ReadFile("testdata/blanksel/caret.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, steps string }{
		{"base", "base,later,late,reset,reset2,href,removed,two,push,pushed,pushed2,text,frozen,scheme"},
		{"parse", "x"},
		{"frames", "fill,loaded,base,new,late,own,ownset"},
		{"adopted", "base,replace,new,push,opt"},
		{"same", "same,late,adj,late,node,late,early"},
		{"spa", "spa,again"},
	} {
		t.Run(c.name, func(t *testing.T) {
			html, err := os.ReadFile("testdata/base/" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile("testdata/base/" + c.name + ".want")
			if err != nil {
				t.Fatal(err)
			}
			b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			ctx := context.Background()
			bc, err := b.NewContext(ContextOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var asked []string
			if err := bc.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
				path, _, _ := strings.Cut(strings.TrimPrefix(r.Request().URL, "http://t.test"), "?")
				if path == "/dir/top" {
					r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
					return
				}
				mu.Lock()
				asked = append(asked, "asked "+path)
				mu.Unlock()
				switch {
				case strings.HasSuffix(path, "s.css"):
					r.Fulfill(FulfillOptions{ContentType: "text/css", Body: []byte("p { color: rgb(1, 2, 3) } #h { background-image: url(h.png) }")})
				case strings.HasSuffix(path, ".css"):
					r.Fulfill(FulfillOptions{ContentType: "text/css", Body: []byte("p { color: rgb(4, 5, 6) }")})
				case strings.HasSuffix(path, ".png"):
					r.Fulfill(FulfillOptions{ContentType: "image/png", Body: img})
				case strings.HasSuffix(path, ".js"):
					r.Fulfill(FulfillOptions{ContentType: "text/javascript"})
				case strings.HasSuffix(path, ".txt"):
					r.Fulfill(FulfillOptions{ContentType: "text/plain", Body: []byte("t")})
				default:
					r.Fulfill(FulfillOptions{Status: 404})
				}
			}); err != nil {
				t.Fatal(err)
			}
			p, err := bc.NewPage()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Goto(ctx, "http://t.test/dir/top", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			var got []string
			step := func(src string, arg any) {
				got = append(got, strings.Split(evalString(t, p, src, arg), "\n")...)
				time.Sleep(300 * time.Millisecond)
				mu.Lock()
				slices.Sort(asked)
				got = append(got, asked...)
				asked = nil
				mu.Unlock()
			}
			step("() => snap('load')", nil)
			for _, s := range strings.Split(c.steps, ",") {
				step("n => phase(n)", s)
			}
			compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
		})
	}
}
