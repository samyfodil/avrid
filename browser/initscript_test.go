package browser

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// TestInitScripts checks that init scripts of the context and the page run
// first in each document, frames and about:blank frames too, in the order
// they were added, that one that throws is reported without stopping the
// others, and that one added to a loaded page runs in the documents made
// after, against what Chrome 143 gives through Playwright 1.58.
func TestInitScripts(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{
		"/init":  `<script>order.push('page ' + document.readyState)</script><iframe src="/inner"></iframe><iframe id=bl></iframe>`,
		"/inner": `<script>order.push('inner page')</script>`,
		"/two":   `<script>order.push('two')</script>`,
	})
	ctx := context.Background()
	var mu sync.Mutex
	var errs []string
	p.OnError(func(err error) {
		mu.Lock()
		defer mu.Unlock()
		errs = append(errs, err.Error())
	})
	for _, add := range []func() error{
		func() error {
			return p.Context().AddInitScript(ctx, `window.order = ["ctx " + document.readyState + " " + !!document.documentElement + " " + location.href.replace(/http:\/\/[^/]+/, "")]`)
		},
		func() error {
			return p.AddInitScript(ctx, `(a => { window.order.push('arg ' + JSON.stringify(a)); })({"x":1})`)
		},
		func() error { return p.AddInitScript(ctx, `throw new Error("boom")`) },
		func() error { return p.AddInitScript(ctx, `window.order.push("string")`) },
	} {
		if err := add(); err != nil {
			t.Fatal(err)
		}
	}
	order := func(f *Frame, src string) string {
		t.Helper()
		v, err := f.Evaluate(ctx, "() => JSON.stringify("+src+")", nil)
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
	if _, err := p.Goto(ctx, srv.URL+"/init", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	main := p.MainFrame()
	if err := p.Frame(FrameOptions{URL: Glob("**/inner")}).Locator("body").WaitFor(ctx, Attached); err != nil {
		t.Fatal(err)
	}
	check("main", order(main, "order"), `["ctx loading false /init","arg {\"x\":1}","string","page loading"]`)
	check("inner", order(p.Frame(FrameOptions{URL: Glob("**/inner")}), "window.order"), `["ctx loading false /inner","arg {\"x\":1}","string","inner page"]`)
	check("blank", order(main, "bl.contentWindow.order"), `["ctx loading false about:blank","arg {\"x\":1}","string"]`)
	if err := p.AddInitScript(ctx, `window.order.push("late")`); err != nil {
		t.Fatal(err)
	}
	check("main after late", order(main, "order"), `["ctx loading false /init","arg {\"x\":1}","string","page loading"]`)
	check("dyn blank", order(main, "(() => { const f = document.createElement('iframe'); document.body.append(f); return f.contentWindow.order; })()"),
		`["ctx loading false about:blank","arg {\"x\":1}","string","late"]`)
	if _, err := p.Goto(ctx, srv.URL+"/two", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	check("two", order(main, "order"), `["ctx loading false /two","arg {\"x\":1}","string","late","two"]`)
	if _, err := p.Reload(ctx, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	check("reload", order(main, "order"), `["ctx loading false /two","arg {\"x\":1}","string","late","two"]`)
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 6 || !strings.Contains(strings.Join(errs, "|"), "boom") {
		t.Errorf("errors: %q, want boom from each of the 6 documents", errs)
	}
}
