package browser

import (
	"context"
	"strings"
	"testing"
)

// TestFirstLayoutBarChrome checks the viewport's scroll bar against
// Chrome 143, run with its scroll bars shown: a document's first layout
// leaves room for it, which the next takes away only if the content fits
// beside it, so inline blocks that fit three to a row without the bar but
// two with it keep it; once the bar is gone, as when overflow hides it for
// a while, content that fits without it does not bring it back. Each case
// gives the root's clientWidth and scrollHeight.
func TestFirstLayoutBarChrome(t *testing.T) {
	page := func(n int) string {
		return `<!doctype html><style>body{margin:8px}.s{width:96px;height:80px;border:4px solid #888;padding:6px;display:inline-block;vertical-align:top;margin:4px}</style>` +
			strings.Repeat("<div class=s></div>\n", n)
	}
	const size = `() => document.documentElement.clientWidth + ' ' + document.documentElement.scrollHeight`
	for _, c := range []struct {
		w, h, n int
		want    string
	}{
		{400, 360, 8, "385 448"},
		{400, 339, 6, "385 340"},
		{400, 360, 6, "400 360"},
		{400, 116, 3, "385 232"},
	} {
		p, srv := newAutomated(t, ContextOptions{Width: c.w, Height: c.h}, map[string]string{"/": page(c.n)})
		if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := evalString(t, p, size, nil); got != c.want {
			t.Errorf("%d boxes in %dx%d: got %s, want %s", c.n, c.w, c.h, got, c.want)
		}
		if c.n != 8 {
			continue
		}
		got := evalString(t, p, `async () => {
			const s = document.createElement('style')
			s.textContent = 'html { overflow: hidden }'
			document.head.append(s)
			document.documentElement.offsetWidth
			s.remove()
			return document.documentElement.clientWidth + ' ' + document.documentElement.scrollHeight
		}`, nil)
		if got != "400 360" {
			t.Errorf("hidden, then auto: got %s, want 400 360", got)
		}
	}
}
