package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// recordDrag is a Dragger that keeps what it is given and answers effect.
type recordDrag struct {
	mu      sync.Mutex
	data    []window.DragData
	allowed []string
	effect  string
}

func (r *recordDrag) StartDrag(_ context.Context, d window.DragData, allowed string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data, r.allowed = append(r.data, d), append(r.allowed, allowed)
	return r.effect, nil
}

// TestDragOut takes a drag of the page out of it with the mouse: the
// context's Dragger gets what it carries, and the page's dragend the
// effect it answers.
func TestDragOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<body style="margin:0"><div id=s draggable=true style="width:100px;height:50px">drag</div><script>
const log = [];
const s = document.getElementById('s');
s.addEventListener('dragstart', e => { e.dataTransfer.setData('text/plain', 'hi'); e.dataTransfer.setData('text/html', '<b>hi</b>'); e.dataTransfer.effectAllowed = 'copyMove'; });
for (const t of ['dragleave', 'dragend', 'mouseup']) s.addEventListener(t, e => log.push(t + ' ' + (e.dataTransfer ? e.dataTransfer.dropEffect : '')));
</script>`))
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	dr := &recordDrag{effect: "move"}
	c, err := b.NewContext(ContextOptions{Drag: dr})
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
	m := p.Mouse()
	must(t, m.Move(ctx, 50, 25))
	must(t, m.Down(ctx))
	must(t, m.Move(ctx, 50, 40))
	must(t, m.Move(ctx, -5, 40))
	must(t, m.Up(ctx))
	var got []string
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		v, err := p.Evaluate(ctx, "() => log", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(v, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) >= 2 || time.Now().After(end) {
			break
		}
	}
	if want := []string{"dragleave none", "dragend move"}; !reflect.DeepEqual(got, want) {
		t.Errorf("page logged %q, want %q", got, want)
	}
	dr.mu.Lock()
	defer dr.mu.Unlock()
	want := []window.DragData{{Items: []window.DragItem{{Type: "text/plain", Data: "hi"}, {Type: "text/html", Data: "<b>hi</b>"}}}}
	if !reflect.DeepEqual(dr.data, want) || !reflect.DeepEqual(dr.allowed, []string{"copyMove"}) {
		t.Errorf("Dragger got %+v %q, want %+v copyMove", dr.data, dr.allowed, want)
	}
}
