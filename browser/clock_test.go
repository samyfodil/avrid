package browser

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestClockChrome drives a context's clock through each of its calls,
// pausing it, running it on, fixing and setting its time, across a
// navigation and into a new page, and compares what the pages' scripts
// see with what they see under Playwright 1.58's clock in Chrome 143
// (zz_loc/clock/clock.mjs).
func TestClockChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><p>clock</p><script>window.log = []; window.rafs = 0;</script>`)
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
	base := srv.URL + "/"
	if _, err := p.Goto(ctx, base, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var out []string
	eval := func(p *Page, src string, arg any) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, arg)
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
		return string(v)
	}
	state := func(name string) {
		t.Helper()
		out = append(out, name+" "+eval(p, `() => JSON.stringify({ log: log.splice(0), rafs, now: new Date().toISOString(), perf: Math.round(performance.now() - (window.p0 ?? performance.now())) })`, nil))
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	utc := func(y int, mo time.Month, d, h int) time.Time { return time.Date(y, mo, d, h, 0, 0, 0, time.UTC) }
	k := p.Clock()
	t0 := utc(2024, 2, 2, 8)
	must(k.Install(ctx, ClockOptions{Time: t0}))
	out = append(out, "installed "+eval(p, "t0 => Math.abs(Date.now() - t0) < 2000", t0.UnixMilli()))
	must(k.PauseAt(ctx, utc(2024, 2, 2, 10)))
	out = append(out, "paused "+eval(p, `() => [Date.now(), new Date().toISOString(), typeof Date(), Date().length > 20, new Date(0).toISOString(), Date.UTC(2020, 0, 1), Date.parse('2020-01-01T00:00:00Z'), Date.length, String(Date).includes('[native code]'), new Date() instanceof Date, new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', dateStyle: 'full', timeStyle: 'long' }).format() === new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', dateStyle: 'full', timeStyle: 'long' }).format(Date.UTC(2024, 1, 2, 10)), new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', year: 'numeric' }).formatToParts()[0].value].join('|')`, nil))
	eval(p, `() => {
  window.p0 = performance.now();
  setTimeout(() => log.push('timeout100 ' + new Date().toISOString()), 100);
  setTimeout(() => log.push('timeout0 ' + new Date().toISOString()), 0);
  window.iv = setInterval(() => log.push('interval ' + new Date().toISOString()), 1000);
  requestAnimationFrame(function f() { rafs++; requestAnimationFrame(f); });
  Promise.resolve().then(() => log.push('microtask'));
  fetch(location.href).then(() => log.push('fetched'));
  const ch = new MessageChannel(); ch.port1.onmessage = () => log.push('message'); ch.port2.postMessage(1);
}`, nil)
	time.Sleep(400 * time.Millisecond)
	state("waited")
	must(k.RunFor(ctx, 2000*time.Millisecond))
	state("runFor 2000")
	must(k.FastForward(ctx, 5000*time.Millisecond))
	state("fastForward 5000")
	must(k.SetSystemTime(ctx, utc(2030, 1, 1, 0)))
	state("setSystemTime")
	must(k.RunFor(ctx, 1008*time.Millisecond))
	state("runFor 1008")
	must(k.SetFixedTime(ctx, utc(2031, 1, 1, 0)))
	must(k.RunFor(ctx, 1008*time.Millisecond))
	state("fixed runFor 1008")
	must(k.Resume(ctx))
	time.Sleep(300 * time.Millisecond)
	out = append(out, "resumed fixed "+eval(p, "() => Date.now() === Date.UTC(2031, 0, 1)", nil))
	must(k.SetSystemTime(ctx, utc(2032, 1, 1, 0)))
	time.Sleep(300 * time.Millisecond)
	out = append(out, "running "+eval(p, "() => { const d = Date.now() - Date.UTC(2032, 0, 1); return d >= 250 && d < 2000; }", nil))
	eval(p, "() => clearInterval(iv)", nil)
	must(k.PauseAt(ctx, utc(2033, 1, 1, 0)))
	if _, err := p.Goto(ctx, base, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	out = append(out, "navigated "+eval(p, "() => [new Date().toISOString(), Date.isFake === true].join('|')", nil))
	eval(p, "() => setTimeout(() => log.push('nav timeout ' + new Date().toISOString()), 50)", nil)
	time.Sleep(300 * time.Millisecond)
	state("nav waited")
	must(k.RunFor(ctx, 50*time.Millisecond))
	state("nav runFor 50")
	p2, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Goto(ctx, base, GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	out = append(out, "new page "+eval(p2, "() => new Date().toISOString()", nil))
	if err := k.PauseAt(ctx, utc(2032, 1, 1, 0)); err != nil {
		out = append(out, "past err")
	} else {
		out = append(out, "past ok")
	}
	want, err := os.ReadFile("testdata/clock/clock.want")
	if err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), out)
}

// TestClockAnimationsChrome checks that CSS animations and transitions,
// and those of scripts, run on the system's time, the clock paused or
// not, and stand while a program moves the clock, as the document's
// timeline does, as under Playwright 1.58's clock in Chrome 143
// (zz_loc/clockanim/anim.mjs, testdata/clock/anim.want).
func TestClockAnimationsChrome(t *testing.T) {
	html, err := os.ReadFile("testdata/clock/anim.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/clock/anim.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write(html)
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
	at := func(s int) time.Time { return time.Date(2024, 1, 1, 0, 0, s, 0, time.UTC) }
	if err := c.Clock().Install(ctx, ClockOptions{Time: at(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.Clock().PauseAt(ctx, at(10)); err != nil {
		t.Fatal(err)
	}
	var out []string
	eval := func(src string, arg any) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, arg)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	step := func(name string, lo, hi int, perf [2]int) {
		t.Helper()
		out = append(out, name+" "+eval("([lo, hi, perf]) => window.step(lo, hi, perf)", []any{lo, hi, perf}))
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// The clock paused soon after the page loaded, later under the race
	// detector.
	small := 500
	if underRace {
		small = 3000
	}
	out = append(out, "paused "+eval("small => window.first(small)", small))
	eval("() => window.start()", nil)
	time.Sleep(time.Second)
	step("waited 1s", 700, 2500, [2]int{0, 0})
	must(c.Clock().RunFor(ctx, 2*time.Second))
	step("runFor 2s", 0, 300, [2]int{2000, 2000})
	time.Sleep(time.Second)
	step("waited 1s more", 700, 2500, [2]int{0, 0})
	must(c.Clock().FastForward(ctx, 5*time.Second))
	step("fastForward 5s", 0, 300, [2]int{5000, 5000})
	must(c.Clock().Resume(ctx))
	time.Sleep(500 * time.Millisecond)
	step("resumed 0.5s", 300, 2000, [2]int{300, 2000})
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), out)
}

// TestClockFrames checks that a page's frames, one with a document of its
// own, one about:blank and one made while the clock is paused, read the
// page's clock and wait for it.
func TestClockFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/frame" {
			io.WriteString(w, `<p>frame</p><script>window.log = [];</script>`)
			return
		}
		io.WriteString(w, `<iframe id=a src=/frame></iframe><iframe id=b></iframe><script>frames[1].log = [];</script>`)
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
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	if err := p.Clock().Install(ctx, ClockOptions{Time: at}); err != nil {
		t.Fatal(err)
	}
	if err := p.Clock().PauseAt(ctx, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Evaluate(ctx, `() => new Promise(resolve => {
  const f = document.createElement('iframe');
  f.id = 'c';
  f.src = '/frame';
  f.onload = resolve;
  document.body.append(f);
})`, nil); err != nil {
		t.Fatal(err)
	}
	frames := []string{"#a", "#b", "#c"}
	read := func(src string) []string {
		t.Helper()
		var out []string
		for _, sel := range frames {
			v, err := p.FrameLocator(sel).Evaluate(ctx, src, nil)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(v))
		}
		return out
	}
	now := `"2025-06-01T13:00:00.000Z"`
	if got := read("() => new Date().toISOString()"); strings.Join(got, " ") != strings.Repeat(now+" ", 2)+now {
		t.Errorf("the frames' time once paused: %s", got)
	}
	read("() => { setTimeout(() => log.push(new Date().toISOString()), 100); }")
	time.Sleep(300 * time.Millisecond)
	if got := read("() => log.length"); strings.Join(got, " ") != "0 0 0" {
		t.Errorf("timers fired in the frames while paused: %s", got)
	}
	if err := p.Clock().RunFor(ctx, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ran := `["2025-06-01T13:00:00.100Z"]`
	if got := read("() => log"); strings.Join(got, " ") != strings.Repeat(ran+" ", 2)+ran {
		t.Errorf("the frames' timers once the clock ran on: %s", got)
	}
}
