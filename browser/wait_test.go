package browser

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/samyfodil/avrid/js"
)

// TestWaitFor checks WaitForSelector, WaitForFunction and WaitForURL
// against what Playwright 1.58's waitForSelector, waitForFunction and
// waitForURL do in Chrome 143 with the same pages.
func TestWaitFor(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{ActionTimeout: 3 * time.Second, NavigationTimeout: 3 * time.Second}, map[string]string{
		"/":          `<p class=x hidden>1</p><p class=x>2</p><p class=y>3</p><p class=y>4</p>`,
		"/b":         `<script>window.ready = "b"</script>`,
		"/start":     `<a id=a href="/next/page?q=1#h">next</a>`,
		"/next/page": `<p>next</p>`,
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	short := func() context.Context {
		c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		t.Cleanup(cancel)
		return c
	}
	for _, c := range []struct {
		sel   string
		state ElementState
		ok    bool
	}{
		{".x", Visible, false},
		{".x", Attached, true},
		{".x", Hidden, true},
		{".y", Hidden, false},
		{".y", Visible, true},
		{".none", Detached, true},
	} {
		if err := p.WaitForSelector(short(), c.sel, c.state); (err == nil) != c.ok {
			t.Errorf("WaitForSelector(%s, %s): %v, want it to wait %v", c.sel, c.state, err, !c.ok)
		}
	}

	for _, c := range []struct {
		src  string
		arg  any
		want string
	}{
		{"() => document.querySelectorAll('p').length", nil, "4"},
		{"a => a + 1", 41, "42"},
		{"1 + 1", nil, "2"},
		{"() => Promise.resolve(0)", nil, "0"},
		{"window.n = (window.n || 0) + 1, window.n > 3 && window.n", nil, "4"},
	} {
		if v, err := p.WaitForFunction(short(), c.src, c.arg); err != nil || string(v) != c.want {
			t.Errorf("WaitForFunction(%s): %s %v, want %s", c.src, v, err, c.want)
		}
	}
	if _, err := p.WaitForFunction(short(), "() => 0", nil); err == nil {
		t.Error("WaitForFunction of a falsy function did not wait")
	}
	var thrown *js.Thrown
	if _, err := p.WaitForFunction(short(), "() => { throw new Error('boom') }", nil); !errors.As(err, &thrown) || thrown.Message != "boom" {
		t.Errorf("WaitForFunction of one that throws: %v", err)
	}
	if _, err := p.Evaluate(ctx, "setTimeout(() => window.later = {v: 7}, 100)", nil); err != nil {
		t.Fatal(err)
	}
	if v, err := p.WaitForFunction(ctx, "() => window.later", nil); err != nil || string(v) != `{"v":7}` {
		t.Errorf("WaitForFunction of a later value: %s %v", v, err)
	}
	if _, err := p.Evaluate(ctx, "setTimeout(() => location = '/b', 100)", nil); err != nil {
		t.Fatal(err)
	}
	if v, err := p.WaitForFunction(ctx, "() => window.ready", nil); err != nil || string(v) != `"b"` {
		t.Errorf("WaitForFunction across a navigation: %s %v, want \"b\"", v, err)
	}

	if _, err := p.Goto(ctx, srv.URL+"/next/page?q=1#h", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pattern URLPattern
		ok      bool
	}{
		{Glob("**/next/*"), true},
		{Glob("**/next/page?q=1"), false},
		{Glob("**/next/page?q=1#h"), true},
		{Glob(srv.URL + "/next/page?q=1#h"), true},
		{URLRegexp(regexp.MustCompile(`next/page`)), true},
	} {
		if err := p.WaitForURL(short(), c.pattern, GotoOptions{}); (err == nil) != c.ok {
			t.Errorf("WaitForURL(%s): %v, want it to wait %v", c.pattern, err, !c.ok)
		}
	}
	if _, err := p.Goto(ctx, srv.URL+"/start", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Evaluate(ctx, "setTimeout(() => document.getElementById('a').click(), 100)", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitForURL(ctx, Glob("**/next/**"), GotoOptions{}); err != nil {
		t.Errorf("WaitForURL after a click: %v", err)
	}
	if u, err := p.URL(ctx); err != nil || u != srv.URL+"/next/page?q=1#h" {
		t.Errorf("at %s %v", u, err)
	}
	if _, err := p.Evaluate(ctx, "history.pushState(null, '', '/pushed')", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitForURL(ctx, Glob("**/pushed"), GotoOptions{WaitUntil: WaitNetworkIdle}); err != nil {
		t.Errorf("WaitForURL after pushState: %v", err)
	}
	if err := p.WaitForURL(ctx, Glob("**"), GotoOptions{WaitUntil: "nope"}); err == nil {
		t.Error("WaitForURL took WaitUntil nope")
	}
}
