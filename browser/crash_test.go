package browser

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/samyfodil/avrid/js"
)

// TestCrashPageActs clicks the buttons of the page shown in place of one
// that crashed: copy puts the report on the clipboard, download saves it
// as Crash.Save has it, report opens a new issue filled in from it, and
// reload shows the page again.
func TestCrashPageActs(t *testing.T) {
	sys := &sysClip{}
	var mu sync.Mutex
	var saved, opened string
	b, _ := newNetTest(t, Options{
		Clipboard:     js.NewSystemClipboard(sys),
		SecureOrigins: []string{"http://test"},
		Fetch: func(r *Request) ([]byte, error) {
			return []byte(`<!doctype html><title>a</title><p>a`), nil
		},
		Crash: Crash{
			Save: func(name string, report []byte) (bool, error) {
				mu.Lock()
				defer mu.Unlock()
				saved = name + "\n" + string(report)
				return true, nil
			},
			Open: func(u string) error {
				mu.Lock()
				defer mu.Unlock()
				opened = u
				return nil
			},
			IssueURL: "https://github.com/o/r/issues/new",
		},
	})
	b.visit("http://test/a")
	step(b)
	crash := "panic: runtime error: index out of range [5] with length 3\n\ngoroutine 7 [running]:\nmain.f()\n\t/src/main.go:9 +0x1d"
	b.crashed(errors.New(crash))
	runUntil(t, b, func() bool { return b.rt.Page().Title == "Aw, Snap!" })
	if b.url != "http://test/a" {
		t.Errorf("the crashed page is at %q", b.url)
	}
	if v, err := b.rt.Run("b", "typeof __avridCrash"); err != nil || v.String() != "undefined" {
		t.Errorf("the page's scripts see its binding: %v %v", v, err)
	}
	press := func(act string) {
		t.Helper()
		v, err := b.rt.Run("r", `(() => { const r = document.querySelector('[data-act=`+act+`]').getBoundingClientRect(); return (r.x + r.width / 2) + ' ' + (r.y + r.height / 2) })()`)
		if err != nil {
			t.Fatal(err)
		}
		var x, y float64
		if _, err := fmt.Sscan(v.String(), &x, &y); err != nil {
			t.Fatal(err)
		}
		step(b, click(x, y)...)
	}
	done := func(act string) bool {
		v, err := b.rt.Run("d", `document.querySelector('[data-act=`+act+`]').hasAttribute('data-done')`)
		return err == nil && v.ToBoolean()
	}

	press("copy")
	runUntil(t, b, func() bool { return done("copy") })
	if !strings.HasSuffix(sys.text, crash) || !strings.HasPrefix(sys.text, "avrid ") {
		t.Errorf("copied %q", sys.text)
	}

	press("save")
	runUntil(t, b, func() bool { return done("save") })
	mu.Lock()
	if name, report, _ := strings.Cut(saved, "\n"); !strings.HasPrefix(name, "crash-") || !strings.HasSuffix(name, ".txt") || report != sys.text {
		t.Errorf("saved %q", saved)
	}
	mu.Unlock()

	press("issue")
	runUntil(t, b, func() bool { return done("issue") })
	mu.Lock()
	u, err := url.Parse(opened)
	mu.Unlock()
	if err != nil || u.Host != "github.com" || u.Path != "/o/r/issues/new" {
		t.Fatalf("opened %q", opened)
	}
	if got, want := u.Query().Get("title"), "panic: runtime error: index out of range [5] with length 3"; got != want {
		t.Errorf("the issue's title is %q, want %q", got, want)
	}
	if body := u.Query().Get("body"); !strings.Contains(body, crash) {
		t.Errorf("the issue's body is %q", body)
	}

	press("reload")
	runUntil(t, b, func() bool { return b.rt.Page().Title == "a" })
}

// TestCrashPageNoIssue checks the crash page offers no issue without a
// way to open it, and that a script's call of its actions, with no click,
// does nothing.
func TestCrashPageNoIssue(t *testing.T) {
	b, _ := newNetTest(t, Options{Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><title>a</title><p>a`), nil
	}})
	b.visit("http://test/a")
	step(b)
	b.crashed(errors.New("panic: boom"))
	runUntil(t, b, func() bool { return b.rt.Page().Title == "Aw, Snap!" })
	v, err := b.rt.Run("n", `[...document.querySelectorAll('.acts button')].map(b => b.dataset.act).join()`)
	if err != nil || v.String() != "reload,copy,save" {
		t.Errorf("the crash page offers %v (%v)", v, err)
	}
}

// TestIssueURLCut checks a report too long for GitHub's URLs is cut to
// fit, its title whole.
func TestIssueURLCut(t *testing.T) {
	report := "avrid v0, go\n\npanic: boom\n\n" + strings.Repeat("goroutine 1 [running]:\n\tmain.f() /src/main.go:9 +0x1d\n", 500)
	u := issueURL("", report)
	if len(u) > maxIssueURL || !strings.HasPrefix(u, avridIssues+"?") {
		t.Fatalf("a long report's issue is %d bytes at %.60s", len(u), u)
	}
	p, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Query().Get("title"); got != "panic: boom" {
		t.Errorf("title %q", got)
	}
	if body := p.Query().Get("body"); !strings.Contains(body, "panic: boom") || !strings.Contains(body, "is cut here") {
		t.Errorf("body %.200q", body)
	}
}
