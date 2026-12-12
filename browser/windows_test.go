package browser

import (
	"context"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestWindowsShared checks that Windows runs two tabs on one goroutine,
// which waits for their events in the first's Poll, that a frame the
// second draws then is shown, and that NewTab's tab shares the first's
// cookies and storage.
func TestWindowsShared(t *testing.T) {
	// The windows share their wakes, as a thread's windows do.
	wakes := make(chan struct{}, 1)
	wa := &wakingWindow{w: 320, h: 200, events: make(chan window.Event, 1), wakes: wakes}
	wb := &wakingWindow{w: 200, h: 100, events: make(chan window.Event, 1), wakes: wakes}
	fetch := func(r *Request) ([]byte, error) { return []byte("<body>" + r.URL), nil }
	a, err := New(wa, Options{Fetch: fetch})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := a.NewTab(wb, Options{Fetch: fetch})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var ws Windows
	ended := make(chan string, 2)
	ws.Add(a, "http://test/a", func(err error) { ended <- "a" })
	ran := make(chan struct{})
	go func() {
		ws.Run()
		close(ran)
	}()
	ws.Add(b, "http://test/b", func(err error) { ended <- "b" })
	eval := func(tab *Tab, src string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		v, err := tab.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	for tab, u := range map[*Tab]string{a: "http://test/a", b: "http://test/b"} {
		for end := time.Now().Add(10 * time.Second); eval(tab, "location.href + ' ' + document.readyState") != `"`+u+` complete"`; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("a page did not load")
			}
		}
	}
	eval(a, "localStorage.k = 'shared'; document.cookie = 'c=1'")
	if got := eval(b, "localStorage.k + ' ' + document.cookie"); got != `"shared c=1"` {
		t.Errorf("the second tab has %s of the first's storage and cookies", got)
	}

	idle := func() int {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if shows, asleep := wa.state(); shows > 0 && asleep {
				n, _ := wb.state()
				return n
			}
		}
		t.Fatal("the goroutine never waited for the windows' events alone")
		return 0
	}
	shows := idle()
	if shows == 0 {
		t.Fatal("the second window showed no frame")
	}
	b.call(func() { b.rt.Run("x", "document.body.style.background = 'red'") })
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if n, _ := wb.state(); n > shows {
			break
		}
		if time.Now().After(end) {
			t.Fatal("a frame the second tab drew while the goroutine waited in the first's Poll was not shown")
		}
	}

	b.Stop()
	if got := <-ended; got != "b" {
		t.Fatalf("%s ended, want b", got)
	}
	select {
	case <-ran:
		t.Fatal("Run returned with a tab running")
	case <-time.After(50 * time.Millisecond):
	}
	a.Stop()
	<-ended
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return once its tabs ended")
	}
}
