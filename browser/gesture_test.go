package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestEvaluateGestureChrome checks that a script Evaluate runs has the
// user's activation, as under Playwright, which a page's own script at
// load has not: a click on a file input opens a picker, as showPicker
// does on one, which also asks Chrome's questions of other inputs and a
// select, against Chrome 143 under Playwright 1.58
// (zz_loc/gesture/gesture2.mjs).
func TestEvaluateGestureChrome(t *testing.T) {
	const html = `<!doctype html><input type=file id=f><input type=file id=g multiple><input id=t type=date><select id=s><option>a</select><input id=c type=color><input type=file id=d disabled>
<script>window.log = [];
for (const id of ['f', 'g']) { const e = document.getElementById(id); e.oncancel = () => log.push(id + ' cancel'); e.onchange = () => log.push(id + ' change'); }
try { document.getElementById('f').showPicker(); log.push('load ok'); } catch (e) { log.push('load ' + e.name + ': ' + e.message); }
log.push('load active ' + navigator.userActivation.isActive + ' ' + navigator.userActivation.hasBeenActive);</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, html)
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
	choosers := make(chan bool, 8)
	if err := p.OnFileChooser(func(fc *FileChooser) { choosers <- fc.IsMultiple() }); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	var out []string
	// opened notes the choosers the page opened, which come on a goroutine
	// of their own, waiting a while for want of them.
	opened := func(want int) {
		for i := 0; i < want; i++ {
			select {
			case m := <-choosers:
				out = append(out, "filechooser "+map[bool]string{true: "true", false: "false"}[m])
			case <-time.After(5 * time.Second):
				return
			}
		}
	}
	eval := func(src string, arg any) string {
		v, err := p.Evaluate(ctx, src, arg)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	out = append(out, "evaluate "+eval("() => [navigator.userActivation.isActive, navigator.userActivation.hasBeenActive]", nil))
	out = append(out, "click "+eval("() => { document.getElementById('f').click(); return 1; }", nil))
	opened(1)
	for _, id := range []string{"g", "t", "s", "c", "d", "f"} {
		out = append(out, "showPicker "+id+" "+strings.Trim(eval("id => { try { document.getElementById(id).showPicker(); return 'ok'; } catch (e) { return e.name + ': ' + e.message; } }", id), `"`))
		if id == "g" || id == "f" {
			opened(1)
		}
	}
	out = append(out, "log "+eval("() => log", nil))
	select {
	case m := <-choosers:
		t.Errorf("a file chooser (multiple %v) that Chrome does not open", m)
	default:
	}
	want, err := os.ReadFile("testdata/upload/gesture.want")
	if err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), out)
}
