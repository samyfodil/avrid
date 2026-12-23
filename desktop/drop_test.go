package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/page"
)

// TestDrop drops a file and a link from another program on the window:
// OnDrop gets them with the file's path, as runtime.OnDrop's callback
// does, and the page's drop listener gets them as Chrome gives a page
// what is dropped.
func TestDrop(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := `<!doctype html><body style=margin:0><script>
const lines = [];
const done = () => { if (lines.length === 2) avrid.Probe.Report(lines.sort()); };
document.addEventListener('dragover', e => e.preventDefault());
document.addEventListener('drop', e => {
	e.preventDefault();
	const d = e.dataTransfer;
	lines.push('dom ' + JSON.stringify(d.types) + ' ' + d.getData('URL') + ' ' + [...d.files].map(f => f.name));
	done();
});
runtime.OnDrop(d => { lines.push('runtime ' + JSON.stringify(d)); done(); });
avrid.Probe.Report(['ready']);
</script>`
	var mu sync.Mutex
	var got []any
	a, w, p, stop := start(t, Options{
		Assets: fstest.MapFS{"index.html": {Data: []byte(src)}},
		OnDrop: func(ctx context.Context, x, y float64, d DragData) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, FromContext(ctx) != nil, x, y, d)
		},
	})
	defer stop()
	compare(t, report(t, p), []string{"ready"})
	// The drag reaches the page the window shows once the app's has
	// replaced the blank one it opened with.
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		shown := make(chan bool, 1)
		a.Do(func(pg *page.Page) { shown <- strings.Contains(pg.DocumentElement().InnerHTML(), "OnDrop") })
		if <-shown {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the app's page was not shown")
		}
	}
	items := []host.DragItem{{Type: "text/uri-list", Data: "https://example.com/"}}
	w.evs <- host.Event{Kind: host.DragOver, X: 10, Y: 20, Items: items, Paths: []string{file}}
	w.evs <- host.Event{Kind: host.DragOver, X: 11, Y: 21, Items: items, Paths: []string{file}}
	w.evs <- host.Event{Kind: host.Drop, X: 11, Y: 21, Items: items, Paths: []string{file}}
	lines := report(t, p)
	sort.Strings(lines)
	quoted, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	compare(t, lines, []string{
		`dom ["text/uri-list","Files"] https://example.com/ a.txt`,
		`runtime {"files":[` + string(quoted) + `],"items":[{"data":"https://example.com/","type":"text/uri-list"}],"x":11,"y":21}`,
	})
	mu.Lock()
	defer mu.Unlock()
	if want := []any{true, 11.0, 21.0, DragData{Items: items, Files: []string{file}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("OnDrop got %v, want %v", got, want)
	}
}
