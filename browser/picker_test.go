package browser

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// fakePicker picks paths in each dialog it is asked to show, keeping
// what it was asked.
type fakePicker struct {
	paths []string
	asked chan window.FileDialog
}

func (p *fakePicker) OpenFiles(_ context.Context, d window.FileDialog) ([]string, error) {
	p.asked <- d
	return p.paths, nil
}

func (p *fakePicker) SaveFile(context.Context, window.FileDialog) (string, error) {
	return "", nil
}

// TestPicker clicks a file input: Options.Picker is asked for files of
// the types its accept attribute names, and the input gets those picked.
func TestPicker(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	pk := &fakePicker{paths: []string{file, filepath.Join(t.TempDir(), "gone.txt")}, asked: make(chan window.FileDialog, 1)}
	b, err := NewHeadless(200, 100, Options{Picker: pk, Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><body style=margin:0><input type=file accept=".txt,image/*" multiple style="display:block;width:200px;height:100px">
<script>
const i = document.querySelector('input');
i.onchange = () => document.title = [...i.files].map(f => f.name + ' ' + f.size).join();
document.title = 'ready';
</script>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := b.win.(*headless)
	done := make(chan error, 1)
	go func() { done <- b.Run("http://test/") }()
	defer func() {
		b.Stop()
		<-done
		b.Close()
	}()
	title := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			h.mu.Lock()
			got := h.title
			h.mu.Unlock()
			if got == want {
				return
			}
		}
		t.Fatalf("title %q, want %q", h.title, want)
	}
	title("ready")
	for _, k := range []window.Kind{window.MouseMove, window.MouseDown, window.MouseUp} {
		h.send(window.Event{Kind: k, X: 30, Y: 40})
	}
	select {
	case d := <-pk.asked:
		if want := (window.FileDialog{Filters: []window.FileFilter{{Types: ".txt,image/*"}}, Multiple: true}); !reflect.DeepEqual(d, want) {
			t.Errorf("asked %+v, want %+v", d, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the picker was not asked")
	}
	title("a.txt 2")
}

// TestPickerFolder clicks a file input with webkitdirectory: the picker
// is asked for a folder, whose files the input gets, by their paths from
// it.
func TestPickerFolder(t *testing.T) {
	top := folderTree(t)
	pk := &fakePicker{paths: []string{top}, asked: make(chan window.FileDialog, 1)}
	b, err := NewHeadless(200, 100, Options{Picker: pk, Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><body style=margin:0><input type=file webkitdirectory accept=".txt" style="display:block;width:200px;height:100px">
<script>
const i = document.querySelector('input');
i.onchange = () => document.title = [...i.files].map(f => f.webkitRelativePath).join();
document.title = 'ready';
</script>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := b.win.(*headless)
	done := make(chan error, 1)
	go func() { done <- b.Run("http://test/") }()
	defer func() {
		b.Stop()
		<-done
		b.Close()
	}()
	title := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			h.mu.Lock()
			got := h.title
			h.mu.Unlock()
			if got == want {
				return
			}
		}
		t.Fatalf("title %q, want %q", h.title, want)
	}
	title("ready")
	for _, k := range []window.Kind{window.MouseMove, window.MouseDown, window.MouseUp} {
		h.send(window.Event{Kind: k, X: 30, Y: 40})
	}
	select {
	case d := <-pk.asked:
		if want := (window.FileDialog{Title: "Select Folder to Upload", Directory: true}); !reflect.DeepEqual(d, want) {
			t.Errorf("asked %+v, want %+v", d, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the picker was not asked")
	}
	title("top/m.txt,top/sub/s.json,top/sub/deep/d.txt")
}
