package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFrames checks frames against what Playwright 1.58 gives in Chrome
// 143 for the same pages: frames listed, found by name and URL, entered
// by frame locators, and read, acted on and waited for inside, nested
// too. Playwright lists frames in the order they were made, avrid in
// tree order; the frames are the same.
func TestFrames(t *testing.T) {
	timeout := 3 * time.Second
	if underRace {
		timeout = 15 * time.Second
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600, ActionTimeout: timeout, NavigationTimeout: timeout}, map[string]string{
		"/": `<body style="margin:0"><iframe name=one src="/inner" style="position:absolute;left:100px;top:50px;width:300px;height:200px;border:0"></iframe>
<iframe id=two style="position:absolute;left:100px;top:300px;width:300px;height:100px;border:5px solid;padding:7px"></iframe>
<iframe id=three srcdoc="<p>srcdoc</p>"></iframe>
<iframe src="/named" name=four></iframe>
<script>const d = two.contentDocument; d.body.innerHTML = '<button id=b2>blank</button>';</script>`,
		"/inner":  `<body style="margin:0"><button id=b1 style="margin:10px" onclick="document.title='clicked '+event.clientX+','+event.clientY">inner</button><iframe src="/deep" name=deep></iframe>`,
		"/deep":   `<p id=d>deep</p>`,
		"/named":  `<script>window.name = 'renamed'</script><p>named</p>`,
		"/two":    `<iframe src="/a"></iframe><iframe src="/b"></iframe><div id=d>x</div>`,
		"/a":      `<p>a</p>`,
		"/b":      `<p>b</p><p>b2</p>`,
		"/keys":   `<body style="margin:0"><input id=top><iframe name=one src="/keyed" style="position:absolute;left:100px;top:50px;width:300px;height:200px;border:0"></iframe>`,
		"/keyed":  `<body style="margin:0"><input id=i onkeydown="document.title += event.key"><a id=go href="/keyed2">go</a><script>window.later = 0; setTimeout(() => window.later = 5, 100)</script>`,
		"/keyed2": `<p id=p2>two</p>`,
	})
	ctx := context.Background()
	short := func() context.Context {
		c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		t.Cleanup(cancel)
		return c
	}
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	b1 := p.FrameLocator("iframe[name=one]").Locator("#b1")
	if err := b1.WaitFor(ctx, Attached); err != nil {
		t.Fatal(err)
	}
	if err := p.Frame(FrameOptions{Name: "deep"}).Locator("#d").WaitFor(ctx, Attached); err != nil {
		t.Fatal(err)
	}

	fs, err := p.Frames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, fmt.Sprintf("%q %s %d", f.Name, strings.Replace(f.URL, srv.URL, "B", 1), f.Parent))
	}
	if g, want := strings.Join(got, "\n"), `"" B/ -1
"one" B/inner 0
"deep" B/deep 1
"two" about:blank 0
"three" about:srcdoc 0
"four" B/named 0`; g != want {
		t.Errorf("frames:\n%s\nwant:\n%s", g, want)
	}
	if v, err := fs[2].Frame.Locator("#d").TextContent(ctx); err != nil || v != "deep" {
		t.Errorf("the listed frame deep has %q %v", v, err)
	}

	for _, c := range []struct {
		opt   FrameOptions
		found bool
	}{
		{FrameOptions{Name: "one"}, true},
		{FrameOptions{Name: "two"}, true},
		{FrameOptions{Name: "four"}, true},
		{FrameOptions{Name: "renamed"}, false},
		{FrameOptions{Name: "deep"}, true},
		{FrameOptions{URL: URLRegexp(regexp.MustCompile(`inner`))}, true},
		{FrameOptions{URL: Glob("**/deep")}, true},
		{FrameOptions{URL: Glob(srv.URL + "/deep")}, true},
		{FrameOptions{Name: "one", URL: Glob("**/deep")}, false},
	} {
		n, err := p.Frame(c.opt).Locator("body").Count(ctx)
		if err != nil || (n == 1) != c.found {
			t.Errorf("Frame(%+v) has %d bodies %v, want it found %v", c.opt, n, err, c.found)
		}
	}

	if err := b1.Click(ctx); err != nil {
		t.Fatal(err)
	}
	one := p.Frame(FrameOptions{Name: "one"})
	if v, err := one.Title(ctx); err != nil || v != "clicked 32,20" {
		t.Errorf("the title in one after a click: %q %v", v, err)
	}
	if v, err := p.Title(ctx); err != nil || v != "" {
		t.Errorf("the page's title after a click in one: %q %v", v, err)
	}
	if v, err := one.Evaluate(ctx, "() => location.pathname", nil); err != nil || string(v) != `"/inner"` {
		t.Errorf("one evaluates %s %v", v, err)
	}
	if v, err := one.URL(ctx); err != nil || v != srv.URL+"/inner" {
		t.Errorf("one is at %s %v", v, err)
	}
	if v, err := one.Name(ctx); err != nil || v != "one" {
		t.Errorf("one is named %q %v", v, err)
	}
	if v, err := b1.TextContent(ctx); err != nil || v != "inner" {
		t.Errorf("b1's text %q %v", v, err)
	}
	if v, err := p.FrameLocator("iframe[name=one]").FrameLocator("iframe").Locator("#d").TextContent(ctx); err != nil || v != "deep" {
		t.Errorf("#d of the frame in one: %q %v", v, err)
	}
	if b, ok, err := b1.BoundingBox(ctx); err != nil || !ok || b != (Box{110, 60, 45.640625, 21}) {
		t.Errorf("b1's box %+v %v %v", b, ok, err)
	}
	if v, err := p.FrameLocator("#two").Locator("#b2").TextContent(ctx); err != nil || v != "blank" {
		t.Errorf("#b2 of the about:blank frame: %q %v", v, err)
	}
	if n, err := p.Locator("#two").ContentFrame().Locator("#b2").Count(ctx); err != nil || n != 1 {
		t.Errorf("ContentFrame finds %d %v", n, err)
	}
	if v, _, err := p.FrameLocator("#two").Owner().Attribute(ctx, "id"); err != nil || v != "two" {
		t.Errorf("the owner of #two's frame: %q %v", v, err)
	}
	if n, err := p.Locator("#b1").Count(ctx); err != nil || n != 0 {
		t.Errorf("the page's locator finds %d in its frames %v", n, err)
	}
	two := p.Frame(FrameOptions{Name: "two"})
	if v, err := two.Evaluate(ctx, "() => document.body.innerHTML", nil); err != nil || string(v) != `"<button id=\"b2\">blank</button>"` {
		t.Errorf("two evaluates %s %v", v, err)
	}
	if v, err := two.Name(ctx); err != nil || v != "two" {
		t.Errorf("two is named %q %v", v, err)
	}
	if _, err := p.FrameLocator("iframe").Locator("p").TextContent(short()); !errors.Is(err, ErrStrict) {
		t.Errorf("a frame locator of four iframes: %v", err)
	}
	snap, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := regexp.MustCompile(`(?m)^  - button "inner"[^\n]* \[ref=(e\d+)\]$`).FindStringSubmatch(snap)
	if ref == nil || !regexp.MustCompile(`(?m)^- iframe \[ref=e\d+\]:\n  - button "inner"`).MatchString(snap) ||
		!regexp.MustCompile(`(?m)^  - iframe \[ref=e\d+\]:\n    - paragraph \[ref=e\d+\]: deep$`).MatchString(snap) {
		t.Fatalf("the snapshot does not show the frames' content:\n%s", snap)
	}
	if _, err := p.Evaluate(ctx, "() => document.title = ''", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Click(ctx, ref[1]); err != nil {
		t.Fatal(err)
	}
	if v, err := one.Title(ctx); err != nil || v != "clicked 32,20" {
		t.Errorf("the title in one after a click by ref: %q %v", v, err)
	}
	if _, err := p.Evaluate(ctx, "() => document.querySelector('iframe[name=one]').remove()", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := one.Evaluate(short(), "() => 1", nil); err == nil {
		t.Error("a removed frame evaluates")
	}
	if err := p.Click(ctx, ref[1]); !errors.Is(err, ErrStaleRef) {
		t.Errorf("a click by the ref of a removed frame's button: %v", err)
	}

	if _, err := p.Goto(ctx, srv.URL+"/two", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		l    *Locator
		n    int
	}{
		{"count", p.FrameLocator("iframe").Locator("p"), 1},
		{"last", p.Locator("iframe").Last().ContentFrame().Locator("p"), 2},
		{"none", p.FrameLocator("#nope").Locator("p"), 0},
	} {
		if err := p.Locator("iframe").Last().ContentFrame().Locator("p").First().WaitFor(ctx, Attached); err != nil {
			t.Fatal(err)
		}
		if n, err := c.l.Count(ctx); err != nil || n != c.n {
			t.Errorf("%s: %d %v, want %d", c.name, n, err, c.n)
		}
	}
	if _, err := p.FrameLocator("iframe").Locator("p").IsVisible(ctx); !errors.Is(err, ErrStrict) {
		t.Errorf("IsVisible through two iframes: %v", err)
	}
	if _, err := p.Locator("iframe").Last().ContentFrame().Locator("p").TextContent(short()); !errors.Is(err, ErrStrict) {
		t.Errorf("TextContent of two: %v", err)
	}
	if _, err := p.FrameLocator("#d").Locator("p").Count(ctx); err == nil || !strings.Contains(err.Error(), "not an iframe") {
		t.Errorf("a frame locator of a div: %v", err)
	}
	if _, err := p.FrameLocator("#nope").Locator("p").TextContent(short()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a frame locator of nothing: %v", err)
	}

	if _, err := p.Goto(ctx, srv.URL+"/keys", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	f := p.FrameLocator("iframe")
	keyed := p.Frame(FrameOptions{Name: "one"})
	if err := f.Locator("#i").Fill(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := f.Locator("#i").Press(ctx, "!"); err != nil {
		t.Fatal(err)
	}
	if v, err := f.Locator("#i").InputValue(ctx); err != nil || v != "hello!" {
		t.Errorf("the frame's input after fill and press: %q %v", v, err)
	}
	if v, err := keyed.Title(ctx); err != nil || v != "!" {
		t.Errorf("the frame's title after fill and press: %q %v", v, err)
	}
	if err := p.Locator("#top").Fill(ctx, "top"); err != nil {
		t.Fatal(err)
	}
	if err := p.Locator("#top").Press(ctx, "?"); err != nil {
		t.Fatal(err)
	}
	if v, err := p.Locator("#top").InputValue(ctx); err != nil || v != "top?" {
		t.Errorf("the page's input after fill and press: %q %v", v, err)
	}
	if v, err := f.Locator("#i").InputValue(ctx); err != nil || v != "hello!" {
		t.Errorf("the frame's input after the page's fill and press: %q %v", v, err)
	}
	if v, err := p.Evaluate(ctx, "() => document.activeElement.id", nil); err != nil || string(v) != `"top"` {
		t.Errorf("the page's active element %s %v", v, err)
	}
	if v, err := keyed.WaitForFunction(ctx, "() => window.later", nil); err != nil || string(v) != "5" {
		t.Errorf("WaitForFunction in the frame: %s %v", v, err)
	}
	if err := f.Locator("#go").Click(ctx); err != nil {
		t.Fatal(err)
	}
	if err := keyed.WaitForURL(ctx, Glob("**/keyed2"), GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if v, err := keyed.URL(ctx); err != nil || v != srv.URL+"/keyed2" {
		t.Errorf("the frame is at %s %v", v, err)
	}
	if v, err := f.Locator("#p2").TextContent(ctx); err != nil || v != "two" {
		t.Errorf("#p2 in the frame: %q %v", v, err)
	}
	if v, err := p.URL(ctx); err != nil || v != srv.URL+"/keys" {
		t.Errorf("the page is at %s %v", v, err)
	}
	if v, err := keyed.Text(ctx); err != nil || v != "two" {
		t.Errorf("the frame's text %q %v", v, err)
	}
	if err := keyed.WaitForSelector(ctx, "#p2", Visible); err != nil {
		t.Errorf("WaitForSelector in the frame: %v", err)
	}
}

// TestFrameReferrerChrome loads frames from URLs of the page's origin
// and another's, and from srcdoc, with and without referrer policies, and
// checks the Referer each frame's request carries and each document's
// referrer against Chrome 143's: the page's URL without its fragment or
// its origin, by the frame's policy and where the frame goes.
func TestFrameReferrerChrome(t *testing.T) {
	top, err := os.ReadFile("testdata/frameref/top.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/frameref/frameref.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var mu sync.Mutex
	var sent []string
	var other string
	serve := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if r.URL.Path == "/top" {
				w.Write(bytes.ReplaceAll(top, []byte("http://u.test"), []byte(other)))
				return
			}
			if r.URL.Path == "/favicon.ico" {
				http.NotFound(w, r)
				return
			}
			mu.Lock()
			sent = append(sent, "Referer "+name+r.URL.Path+" "+r.Referer())
			mu.Unlock()
			fmt.Fprintf(w, "<script>parent.postMessage('%s%s ' + document.referrer, '*')</script>", name, r.URL.Path)
		}))
	}
	t1, u1 := serve("t.test"), serve("u.test")
	defer t1.Close()
	defer u1.Close()
	other = u1.URL
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, t1.URL+"/top?q=2#frag", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	docs := 0
	for _, l := range lines {
		if !strings.HasPrefix(l, "Referer ") {
			docs++
		}
	}
	var got []string
	for range 100 {
		if got = strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"); len(got) >= docs {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	got = append(got, sent...)
	mu.Unlock()
	for i, l := range got {
		got[i] = strings.ReplaceAll(strings.ReplaceAll(l, t1.URL, "http://t.test"), u1.URL, "http://u.test")
	}
	slices.Sort(got)
	compareSteps(t, lines, got)
}

// TestSrcdocChrome loads iframes' srcdoc as Chrome does: a document at
// about:srcdoc, of its parent's origin and base URL, whose scripts run
// and whose load events and messages come in Chrome's order, again when
// the srcdoc changes; and a program finds, clicks and measures what is
// in it, as Playwright 1.58 does in Chrome 143 (zz_loc/srcdoc).
func TestSrcdocChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/srcdoc/srcdoc.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/srcdoc/srcdoc.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	btn := p.FrameLocator("#c").Locator("#b")
	if err := btn.Click(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := btn.TextContent(ctx); err != nil || got != "clicked true" {
		t.Errorf("clicked: %q %v", got, err)
	}
	if box, ok, err := btn.BoundingBox(ctx); err != nil || !ok || box.X != 8 || box.Y != 128 || box.Height != 21 {
		t.Errorf("box: %+v %v %v", box, ok, err)
	}
	if u, err := p.Frame(FrameOptions{Name: "c"}).URL(ctx); err != nil || u != "about:srcdoc" {
		t.Errorf("frame URL: %q %v", u, err)
	}
	got := evalString(t, p, "() => run()", nil)
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(got, "\n"))
}

// TestSrcdocPaintChrome screenshots srcdoc frames, a transparent one over
// the page's background and an opaque one, against Chrome 143's: the
// transparent one's text is LCD antialiased over the page as Chrome
// paints a frame of the page's origin in the page's layer.
func TestSrcdocPaintChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/srcdoc/paint.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/srcdoc/paint.png")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 400, Height: 260})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := p.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	w, err := png.Decode(bytes.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	if d := differ(rgba(g), rgba(w)); d != "" {
		t.Error(d)
	}
}

// TestBlankFramePaintChrome screenshots about:blank frames that scripts
// fill, written, built through their DOM, in quirks mode, in design mode,
// with a style sheet and an image they link to by the page's base URL,
// and resized after: each painted over the page as Chrome 143 paints it
// with scroll bars shown, the frame its content overflows with its own.
func TestBlankFramePaintChrome(t *testing.T) {
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 400, Height: 320})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, name := range []string{"blank", "linked"} {
		html, err := os.ReadFile("testdata/blankpaint/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/blankpaint/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
			u := r.Request().URL
			if strings.HasSuffix(u, "t.test/") {
				r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
				return
			}
			b, err := os.ReadFile("testdata/blankpaint/" + u[strings.LastIndexByte(u, '/')+1:])
			if err != nil {
				r.Fulfill(FulfillOptions{Status: 404})
				return
			}
			typ := "image/png"
			if strings.HasSuffix(u, ".css") {
				typ = "text/css"
			}
			r.Fulfill(FulfillOptions{ContentType: typ, Body: b})
		}); err != nil {
			t.Fatal(err)
		}
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		got, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(got))
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(want))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", name, d)
		}
		if err := c.UnrouteAll(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// TestBlankFrameLoadChrome writes a document that links to a style sheet
// and an image, both slow to come, into an about:blank frame, and checks
// the order of the events against Chrome 143's: the document is complete
// once closed, but the frame's window and iframe load, then the page's,
// only once the sheet and the image have.
func TestBlankFrameLoadChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/frameload/frameload.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/frameload/frameload.want")
	if err != nil {
		t.Fatal(err)
	}
	img, err := os.ReadFile("testdata/blankpaint/sq.png")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err = c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		u := r.Request().URL
		if strings.HasSuffix(u, "/") {
			r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
			return
		}
		time.Sleep(300 * time.Millisecond)
		if strings.HasSuffix(u, ".css") {
			r.Fulfill(FulfillOptions{ContentType: "text/css", Body: []byte("p { color: red }")})
			return
		}
		r.Fulfill(FulfillOptions{ContentType: "image/png", Body: img})
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got := evalString(t, p, "() => log.join('\\n')", nil)
	if w := strings.TrimSuffix(string(want), "\n"); got != w {
		t.Errorf("got\n%s\nwant\n%s", got, w)
	}
}

// TestBlankFrameSelectionChrome paints the caret and a selected word in an
// editing host in the document of an about:blank frame, the caret in the
// frame in design mode, and the caret moved down a line by ArrowDown,
// pixel for pixel against Chrome 143.
func TestBlankFrameSelectionChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/blanksel/sel.html")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 330, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"caret", "range", "design", "down", "pagedesign"} {
		if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Evaluate(ctx, "n => sel(n)", name); err != nil {
			t.Fatal(err)
		}
		if name == "down" {
			if err := p.Keyboard().Press(ctx, "ArrowDown"); err != nil {
				t.Fatal(err)
			}
		}
		got, err := p.Screenshot(ctx, ScreenshotOptions{Caret: true})
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/blanksel/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		g, err := png.Decode(bytes.NewReader(got))
		if err != nil {
			t.Fatal(err)
		}
		w, err := png.Decode(bytes.NewReader(want))
		if err != nil {
			t.Fatal(err)
		}
		if d := differ(rgba(g), rgba(w)); d != "" {
			t.Errorf("%s: %s", name, d)
		}
	}
}

// TestBlankFrameBaseChrome writes a base element and a style sheet, an
// image and a link in the document of an about:blank frame, and checks its
// base URL, theirs and what they load against Chrome 143's: the frame's
// base element, not the page's base URL, is what they resolve against,
// then and once another is put before it.
func TestBlankFrameBaseChrome(t *testing.T) {
	top, err := os.ReadFile("testdata/framebase/top.html")
	if err != nil {
		t.Fatal(err)
	}
	img, err := os.ReadFile("testdata/blanksel/caret.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framebase/framebase.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var mu sync.Mutex
	var asked []string
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		path := strings.TrimPrefix(r.Request().URL, "http://t.test")
		if strings.HasPrefix(path, "/top") {
			r.Fulfill(FulfillOptions{ContentType: "text/html", Body: top})
			return
		}
		mu.Lock()
		asked = append(asked, "asked "+path)
		mu.Unlock()
		switch {
		case strings.HasSuffix(path, ".css"):
			r.Fulfill(FulfillOptions{ContentType: "text/css", Body: []byte("p { color: rgb(1, 2, 3) }")})
		case strings.HasSuffix(path, ".png"):
			r.Fulfill(FulfillOptions{ContentType: "image/png", Body: img})
		default:
			r.Fulfill(FulfillOptions{Status: 404})
		}
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/top?q=2#frag", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	got := strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n")
	mu.Lock()
	slices.Sort(asked)
	got = append(got, asked...)
	mu.Unlock()
	got = append(got, strings.Split(evalString(t, p, "() => late()", nil), "\n")...)
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestBlankFrameNavigateChrome follows a link and submits a form in the
// document of an about:blank frame, which has a base element of its own,
// and checks the page's URL, the document the frame then shows, its
// referrer and the page's frames against Chrome 143's: the frame, not the
// page, goes to the URL resolved against the frame's base, and stays there
// though its iframe has no src.
func TestBlankFrameNavigateChrome(t *testing.T) {
	top, err := os.ReadFile("testdata/blanknav/top.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blanknav/blanknav.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 400, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		u, err := url.Parse(r.Request().URL)
		if err != nil || u.Path == "/top" {
			r.Fulfill(FulfillOptions{ContentType: "text/html", Body: top})
			return
		}
		at := u.Path
		if u.RawQuery != "" {
			at += "?" + u.RawQuery
		}
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: []byte(`<body style="margin:0;background:rgb(0,200,0)"><script>parent.postMessage('` + at + ` ' + document.referrer, '*')</script>`)})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, how := range []string{"click", "submit"} {
		if _, err := p.Goto(ctx, "http://t.test/top", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if how == "click" {
			err = p.Mouse().Click(ctx, 20, 20, MouseOptions{})
		} else {
			_, err = p.Evaluate(ctx, "() => f.contentDocument.getElementById('fm').submit()", nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.WaitForFunction(ctx, "() => log.length > 0", nil); err != nil {
			t.Fatal(err)
		}
		at, err := p.URL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var urls []string
		for range 50 {
			fs, err := p.Frames(ctx)
			if err != nil {
				t.Fatal(err)
			}
			urls = urls[:0]
			for _, f := range fs {
				urls = append(urls, f.URL)
			}
			if len(urls) == 2 && urls[1] != "" && urls[1] != "about:blank" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		got = append(got, how+": "+at+" | "+evalString(t, p, "() => log.join(', ')", nil)+" | "+strings.Join(urls, " "))
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestBlankFrameTargetChrome follows links in the document of an
// about:blank frame with a <base target> of its own, and one the page
// has, and submits a form of the page with no action and a <base href>,
// and checks the URLs of the page and its frames after against Chrome
// 143's: a frame document's links take its own base target, not the
// page's, and a form with no action goes to its document's URL.
func TestBlankFrameTargetChrome(t *testing.T) {
	top, err := os.ReadFile("testdata/blanknav/target.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blanknav/target.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 400, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		if u, err := url.Parse(r.Request().URL); err == nil && u.Path != "/top" {
			r.Fulfill(FulfillOptions{ContentType: "text/html", Body: []byte(`<body style="margin:0;background:rgb(0,200,0)">landed`)})
			return
		}
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: top})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	wantLines := strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	var got []string
	for i, cs := range []string{"frametop", "pagebase", "emptyaction"} {
		if _, err := p.Goto(ctx, "http://t.test/top?case="+cs+"#frag", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if cs == "emptyaction" {
			_, err = p.Evaluate(ctx, "() => pf.submit()", nil)
		} else {
			err = p.Mouse().Click(ctx, 20, 20, MouseOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
		var line string
		for end := time.Now().Add(10 * time.Second); ; {
			fs, err := p.Frames(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var urls []string
			for _, f := range fs {
				urls = append(urls, f.URL)
			}
			line = cs + ": " + strings.Join(urls, " ")
			if line == wantLines[i] || time.Now().After(end) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		got = append(got, line)
	}
	compareSteps(t, wantLines, got)
}

// TestFrameSrcRemovedChrome removes the src of an iframe, sets it again
// and then empties it, and checks the iframe's load events, the
// about:blank document it shows, the page's frames and the screenshots
// against Chrome 143's: an iframe left without a src or srcdoc navigates
// to about:blank, whose load event follows in a task.
func TestFrameSrcRemovedChrome(t *testing.T) {
	top, err := os.ReadFile("testdata/srcremove/top.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/srcremove/srcremove.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 300, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		if strings.HasSuffix(r.Request().URL, "/top") {
			r.Fulfill(FulfillOptions{ContentType: "text/html", Body: top})
			return
		}
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: []byte(`<body style="margin:0;background:rgb(0,200,0)">child`)})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.WaitForFunction(ctx, "() => log.length > 0", nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"remove", "back", "empty"} {
		if _, err := p.Evaluate(ctx, "s => step(s)", s); err != nil {
			t.Fatal(err)
		}
		if _, err := p.WaitForFunction(ctx, "() => log[log.length - 1].startsWith('load')", nil); err != nil {
			t.Fatal(err)
		}
		fs, err := p.Frames(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var urls []string
		for _, f := range fs {
			urls = append(urls, f.URL)
		}
		if _, err := p.Evaluate(ctx, "u => log.push('frames ' + u)", strings.Join(urls, " ")); err != nil {
			t.Fatal(err)
		}
		shot := s
		if s == "empty" {
			shot = "remove"
		}
		shotIs(t, p, "testdata/srcremove/"+shot+".png")
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"))
}

// TestBlankFrameNestedChrome writes an about:blank frame into the
// document of another, and checks its window's place among the windows,
// its layout, style, screenshot and a click in it, then scrolls an element
// of it into view through both frames, and the wheel over it, against
// Chrome 143: each frame's document is laid out and painted in its frame,
// and the mouse's events and scrolls go through both.
func TestBlankFrameNestedChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/nested/top.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/nested/nested.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 150}, map[string]string{"/top": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval := func(src string) {
		t.Helper()
		if _, err := p.Evaluate(ctx, src, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	wheel := func(dy float64) {
		t.Helper()
		if err := p.Mouse().Wheel(ctx, 0, dy); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	shotIs(t, p, "testdata/nested/nested.png")
	if err := p.Mouse().Click(ctx, 15, 30, MouseOptions{}); err != nil {
		t.Fatal(err)
	}
	eval("() => deep()")
	shotIs(t, p, "testdata/nested/siv.png")
	eval("() => { g.contentWindow.scrollTo(0, 0); f.contentWindow.scrollTo(0, 0); }")
	eval("() => state('reset')")
	if err := p.Mouse().Move(ctx, 20, 38, MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	wheel(30)
	eval("() => state('wheel')")
	wheel(400)
	eval("() => state('chain')")
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"))
}

// TestBlankFrameCSSOMChrome changes the style sheets of the document of
// an about:blank frame through the CSSOM, inserting, changing and
// deleting rules, disabling a sheet and adopting a constructed one, and
// checks computed styles and the screenshot against Chrome 143's: the
// frame is styled and painted by what the CSSOM made of its sheets.
func TestBlankFrameCSSOMChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/framecssom/top.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framecssom/framecssom.want")
	if err != nil {
		t.Fatal(err)
	}
	shot, err := os.ReadFile("testdata/framecssom/framecssom.png")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 300, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, w := evalString(t, p, "() => log.join('\\n')", nil), strings.TrimRight(string(want), "\n"); got != w {
		t.Errorf("computed styles %q, want %q", got, w)
	}
	got, err := p.Screenshot(ctx, ScreenshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	g, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	w, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		t.Fatal(err)
	}
	if d := differ(rgba(g), rgba(w)); d != "" {
		t.Error(d)
	}
}

// TestBlankFrameScrollChrome scrolls the viewport of the document of an
// about:blank frame, taller than the frame, with its window's scrollTo and
// the wheel, to its end and past, and checks the screenshots, its scroll
// position, scroll events, client rects, hit tests and a click against
// Chrome 143's with scroll bars shown: the frame scrolls its document
// under its fixed box and its scroll bar, and the page does not scroll.
func TestBlankFrameScrollChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/framescroll/top.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framescroll/framescroll.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 150}, map[string]string{"/top": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	shot := func(name string) {
		t.Helper()
		shotIs(t, p, "testdata/framescroll/"+name+".png")
	}
	eval := func(src string) {
		t.Helper()
		if _, err := p.Evaluate(ctx, src, nil); err != nil {
			t.Fatal(err)
		}
	}
	wheel := func(dy float64) {
		t.Helper()
		if err := p.Mouse().Wheel(ctx, 0, dy); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	shot("scrolled")
	if err := p.Mouse().Click(ctx, 50, 30, MouseOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.Mouse().Move(ctx, 100, 50, MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	wheel(40)
	eval("() => state('wheel')")
	wheel(400)
	eval("() => state('end')")
	shot("end")
	wheel(100)
	eval("() => log.push('page ' + scrollY)")
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"))
}

// TestBlankFrameBoxScrollChrome scrolls a box whose overflow is auto in
// the document of an about:blank frame by its scrollTop, the wheel and
// scrollIntoView, and checks its sizes, client rects, hit tests, scroll
// events and screenshots against Chrome 143's: it shows its scroll bar,
// and the frame does not scroll.
func TestBlankFrameBoxScrollChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/framescroll/box.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framescroll/box.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 150}, map[string]string{"/top": string(html)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval := func(src string) {
		t.Helper()
		if _, err := p.Evaluate(ctx, src, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	shotIs(t, p, "testdata/framescroll/boxset.png")
	if err := p.Mouse().Move(ctx, 50, 40, MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.Mouse().Wheel(ctx, 0, 40); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	eval("() => state('wheel')")
	eval("() => d.getElementById('t').scrollIntoView()")
	eval("() => state('siv')")
	shotIs(t, p, "testdata/framescroll/boxsiv.png")
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"))
}

// shotIs checks a screenshot of page p against the PNG file want.
func shotIs(t *testing.T, p *Page, want string) {
	t.Helper()
	w, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Screenshot(context.Background(), ScreenshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gi, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	wi, err := png.Decode(bytes.NewReader(w))
	if err != nil {
		t.Fatal(err)
	}
	if d := differ(rgba(gi), rgba(wi)); d != "" {
		t.Errorf("%s: %s", want, d)
	}
}

// TestBlankFrameScrollIntoViewChrome scrolls elements of the document
// of an about:blank frame into view with scrollIntoView and
// scrollIntoViewIfNeeded, aligned each way, and checks where the frame and
// the page are scrolled to against Chrome 143: the frame for the element,
// then the page for the element where the frame shows it.
func TestBlankFrameScrollIntoViewChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/framescroll/intoview.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framescroll/intoview.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 300, Height: 150}, map[string]string{"/top": string(html)})
	if _, err := p.Goto(context.Background(), srv.URL+"/top", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(evalString(t, p, "() => log.join('\\n')", nil), "\n"))
}

// TestBlankFrameClickChrome clicks and double clicks in the text of an
// editing host in the document of an about:blank frame, and in the frame
// in design mode, then types, and checks the content, the frame's
// selection and where focus is against Chrome 143's: the caret goes where
// the mouse is in the frame.
func TestBlankFrameClickChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/blanksel/sel.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blanksel/click.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 330, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, cs := range []struct {
		name, setup string
		x, y        float64
		clicks      int
	}{{"click", "", 60, 25, 1}, {"click2", "", 45, 50, 1}, {"design", "d.designMode = 'on'", 60, 50, 1}, {"dblclick", "", 80, 25, 2}} {
		if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if cs.setup != "" {
			if _, err := p.Evaluate(ctx, "s => (0, eval)(s)", cs.setup); err != nil {
				t.Fatal(err)
			}
		}
		// Chrome's oracle double clicks twice.
		for range cs.clicks {
			if err := p.Mouse().Click(ctx, cs.x, cs.y, MouseOptions{ClickCount: cs.clicks}); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.Keyboard().Type(ctx, "Z"); err != nil {
			t.Fatal(err)
		}
		got = append(got, cs.name+": "+evalString(t, p, "() => { const s = d.getSelection(); return e.innerHTML + ' | ' + (s.anchorNode?.nodeName ?? 'none') + ':' + s.anchorOffset + ' | ' + d.activeElement?.nodeName + ' ' + document.activeElement?.nodeName; }", nil))
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}

// TestBlankFrameGeometryChrome measures, hit tests and clicks what is in
// the document of an about:blank frame against Chrome 143: boxes are in
// the frame's viewport, which the page's scroll does not move, the frame
// is hit at its own points, and a click lands on its button with client
// coordinates in the frame.
func TestBlankFrameGeometryChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/blankgeom/geom.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blankgeom/geom.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	btn := p.FrameLocator("#f").Locator("#b")
	if err := btn.Click(ctx); err != nil {
		t.Fatal(err)
	}
	box, ok, err := btn.BoundingBox(ctx)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got := evalString(t, p, "() => run()", nil) + fmt.Sprintf("\nbox %v,%v,%v,%v", box.X, box.Y, box.Width, box.Height)
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(got, "\n"))
	snap, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := regexp.MustCompile(`(?m)^- iframe \[ref=e\d+\]:\n  - heading "Title" \[level=1\] \[ref=e\d+\]\n  - paragraph \[ref=e\d+\]: Some red words here\n  - button "Press" \[focused\] \[ref=(e\d+)\]$`).FindStringSubmatch(snap)
	if ref == nil {
		t.Fatalf("the snapshot does not show the frame's document:\n%s", snap)
	}
	if err := p.Click(ctx, ref[1]); err != nil {
		t.Fatal(err)
	}
	if n, err := p.FrameLocator("#f").GetByRole("button", RoleOptions{Name: Exact("Press")}).Count(ctx); err != nil || n != 1 {
		t.Errorf("buttons named Press: %d %v", n, err)
	}
	if got := evalString(t, p, "() => f.contentWindow.clicks.join('; ')", nil); got != "down b; b 61 89 true true; down b; b 61 89 true true" {
		t.Errorf("clicks: %q", got)
	}
	// What is hovered and active in each document, as Chrome has them
	// with the mouse over the frame's button, held and released.
	states := "() => [':hover', ':active'].map(s => [document, d].map(doc => [...doc.querySelectorAll(s)].map(e => e.tagName).join('>')).join(' ')).join(' | ') + ' ' + getComputedStyle(d.getElementById('b')).color"
	m := p.Mouse()
	for i, want := range []string{
		"HTML>BODY>IFRAME HTML>BODY>BUTTON |   rgb(0, 128, 0)",
		"HTML>BODY>IFRAME HTML>BODY>BUTTON | HTML>BODY>IFRAME HTML>BODY>BUTTON rgb(0, 128, 0)",
		"HTML>BODY>IFRAME HTML>BODY>BUTTON |   rgb(0, 128, 0)",
	} {
		switch i {
		case 1:
			err = m.Down(ctx, MouseOptions{})
		case 2:
			err = m.Up(ctx, MouseOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := evalString(t, p, states, nil); got != want {
			t.Errorf("states %d: %q, want %q", i, got, want)
		}
	}
}

// TestBlankFrameCrossingChrome moves the mouse into the document of an
// about:blank frame and out against Chrome 143: the page's boundary
// events end at the iframe, and the frame's document has its own, with
// no related target in the page, after the page's going in and before
// them going out.
func TestBlankFrameCrossingChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/blankgeom/cross.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blankgeom/cross.want")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Route(ctx, Glob("http://t.test/**"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	}); err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, "http://t.test/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, pt := range [][2]float64{{30, 20}, {70, 80}, {60, 70}, {30, 20}} {
		if err := p.Mouse().Move(ctx, pt[0], pt[1]); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("== %v,%v", pt[0], pt[1]), evalString(t, p, "() => run()", nil))
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(strings.Join(got, "\n"), "\n"))
}

// TestFrameFixedBox screenshots a frame whose page has a box fixed in its
// viewport, which the page draws apart from the rest: it shows over the
// frame's content, as Chrome shows it, scrolled or not.
func TestFrameFixedBox(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 500, Height: 400}, map[string]string{
		"/": `<!doctype html><body style="margin:0"><iframe id=f style="border:0;width:400px;height:300px" srcdoc="<body style='margin:0;height:900px'>` +
			`<div style='position:fixed;left:50px;top:50px;width:100px;height:100px;background:red'></div>` +
			`<div style='position:absolute;left:200px;top:50px;width:100px;height:100px;background:blue'></div>"></iframe>`,
	})
	defer srv.Close()
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	at := func(x, y int) [3]uint8 {
		t.Helper()
		b, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r, g, bl, _ := img.At(x, y).RGBA()
		return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)}
	}
	if got := at(100, 100); got != [3]uint8{255, 0, 0} {
		t.Errorf("fixed box at %v, want red", got)
	}
	if _, err := p.FrameLocator("#f").Evaluate(ctx, `scrollTo(0, 40)`, nil); err != nil {
		t.Fatal(err)
	}
	if got := at(100, 60); got != [3]uint8{255, 0, 0} {
		t.Errorf("fixed box scrolled at %v, want red", got)
	}
	if got := at(250, 130); got != [3]uint8{255, 255, 255} {
		t.Errorf("scrolled away from the blue box: %v", got)
	}
}
