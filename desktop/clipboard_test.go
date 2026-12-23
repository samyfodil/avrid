package desktop

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/page"
)

// TestClipboard puts data on the clipboard an app's windows share, in a
// window of the program's own, reads it back, and reads what a page
// copied with the keyboard.
func TestClipboard(t *testing.T) {
	const src = `<!doctype html><textarea autofocus>from the page</textarea>
<script>
const t = document.querySelector('textarea');
t.focus();
t.select();
avrid.Probe.Report(['ready']);
</script>`
	p := &Probe{lines: make(chan []string, 4)}
	a, err := New(Options{Assets: fstest.MapFS{"index.html": {Data: []byte(src)}}, Bind: []any{p}})
	if err != nil {
		t.Fatal(err)
	}
	w := newFakeWindow()
	done := make(chan error, 1)
	go func() { done <- a.run(w, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	compare(t, report(t, p), []string{"ready"})
	d := DragData{Items: []host.DragItem{{Type: "text/plain", Data: "from Go"}, {Type: "image/png", Data: "\x89PNG"}}}
	if err := a.SetClipboard(d); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Clipboard(); err != nil || !reflect.DeepEqual(got, d) {
		t.Errorf("read %+v (%v), want %+v", got, err, d)
	}
	cmd := host.Mods{Ctrl: true}
	if runtime.GOOS == "darwin" {
		cmd = host.Mods{Meta: true}
	}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		shown := make(chan bool, 1)
		a.Do(func(pg *page.Page) { shown <- strings.Contains(pg.DocumentElement().InnerHTML(), "textarea") })
		if <-shown {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the app's page was not shown")
		}
	}
	w.evs <- host.Event{Kind: host.KeyDown, Key: "c", Mods: cmd}
	w.evs <- host.Event{Kind: host.KeyUp, Key: "c", Mods: cmd}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got, err := a.ClipboardText(); err == nil && got == "from the page" {
			break
		}
		if time.Now().After(end) {
			got, err := a.ClipboardText()
			t.Fatalf("the page copied %q (%v)", got, err)
		}
	}
	if err := a.SetClipboardText("text alone"); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Clipboard(); err != nil || !reflect.DeepEqual(got, DragData{Items: []host.DragItem{{Type: "text/plain", Data: "text alone"}}}) {
		t.Errorf("after SetClipboardText: %+v (%v)", got, err)
	}
}
