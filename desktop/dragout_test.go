package desktop

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/page"
)

// dragWindow is a fake window that takes drags out of it as a
// host.Window does.
type dragWindow struct {
	*fakeWindow
	drags chan host.DragData
}

func (w *dragWindow) StartDrag(d host.DragData, allowed string) error {
	w.drags <- d
	return nil
}

// TestDragOut drags a page's text out of the app's window: the window
// system gets it, and the page's dragend the effect the drop had.
func TestDragOut(t *testing.T) {
	src := `<!doctype html><body style=margin:0><div id=s draggable=true style=height:50px>hi</div><script>
s.addEventListener('dragstart', e => { e.dataTransfer.setData('text/plain', 'hi'); e.dataTransfer.effectAllowed = 'copy'; });
s.addEventListener('dragend', e => avrid.Probe.Report(['dragend ' + e.dataTransfer.dropEffect]));
avrid.Probe.Report(['ready']);
</script>`
	p := &Probe{lines: make(chan []string, 4)}
	a, err := New(Options{Assets: fstest.MapFS{"index.html": {Data: []byte(src)}}, Bind: []any{p}})
	if err != nil {
		t.Fatal(err)
	}
	w := &dragWindow{newFakeWindow(), make(chan host.DragData, 1)}
	done := make(chan error, 1)
	go func() { done <- a.run(w, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	compare(t, report(t, p), []string{"ready"})
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		shown := make(chan bool, 1)
		a.Do(func(pg *page.Page) { shown <- strings.Contains(pg.DocumentElement().InnerHTML(), "dragend") })
		if <-shown {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the app's page was not shown")
		}
	}
	for _, e := range []host.Event{{Kind: host.MouseMove, X: 20, Y: 20}, {Kind: host.MouseDown, X: 20, Y: 20}, {Kind: host.MouseMove, X: 20, Y: 35},
		{Kind: host.MouseMove, X: -5, Y: 35}} {
		w.evs <- e
	}
	select {
	case d := <-w.drags:
		if want := (host.DragData{Items: []host.DragItem{{Type: "text/plain", Data: "hi"}}}); !reflect.DeepEqual(d, want) {
			t.Errorf("dragged out %+v, want %+v", d, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("nothing was dragged out")
	}
	w.evs <- host.Event{Kind: host.MouseUp, X: -5, Y: 35}
	w.evs <- host.Event{Kind: host.DragEnd, Effect: "copy"}
	compare(t, report(t, p), []string{"dragend copy"})
}
