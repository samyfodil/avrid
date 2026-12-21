package browser

import (
	"slices"
	"sync"
	"testing"

	"github.com/samyfodil/avrid/page"
)

func TestPreload(t *testing.T) {
	var mu sync.Mutex
	got := map[string]page.Kind{}
	fetch := func(u string, kind page.Kind, _ asker) ([]byte, error) {
		mu.Lock()
		got[u] = kind
		mu.Unlock()
		if u == "https://a.example/css/site.css" {
			return []byte(`@import "base.css"; @import url(print.css) print; @font-face{font-family:F;src:url("../f/x.woff2") format("woff2"),url(y.ttf)}
@font-face{font-family:G;src:url(gr.woff2);unicode-range:U+0370-03FF} @font-face{font-family:G;unicode-range:U+0000-00FF,U+0131;src:url(la.woff2)}
.hero{background:url(hero.png)} .s{content:"z.woff"}`), nil
		}
		return nil, nil
	}
	r := newResources(func(u string, kind page.Kind, a asker, _ func()) ([]byte, page.Timing, error) {
		b, err := fetch(u, kind, a)
		return b, page.Timing{}, err
	}, nil)
	preload([]byte(`<link rel=stylesheet href=css/site.css><script src=/app.js></script><img src=logo.png><script src="data:text/javascript,1"></script>`), "https://a.example/index.html", "", r)
	for _, u := range []string{"https://a.example/css/site.css", "https://a.example/app.js", "https://a.example/css/base.css"} {
		if _, err := r.get(u, page.KindScript); err != nil {
			t.Fatal(u, err)
		}
	}
	r.mu.Lock()
	for len(r.pending) > 0 {
		r.came.Wait()
	}
	r.mu.Unlock()
	var us []string
	for u := range got {
		us = append(us, u)
	}
	slices.Sort(us)
	want := []string{"https://a.example/app.js", "https://a.example/css/base.css", "https://a.example/css/la.woff2", "https://a.example/css/print.css",
		"https://a.example/css/site.css", "https://a.example/css/y.ttf", "https://a.example/f/x.woff2", "https://a.example/logo.png"}
	if !slices.Equal(us, want) {
		t.Errorf("fetched %q, want %q", us, want)
	}
	if got["https://a.example/f/x.woff2"] != page.KindFont || got["https://a.example/logo.png"] != page.KindImage {
		t.Errorf("fetched as %v", got)
	}
}
