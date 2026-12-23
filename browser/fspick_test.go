package browser

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// savePicker saves to path in each save dialog, and opens paths in each
// open dialog, keeping what it was asked.
type savePicker struct {
	path  string
	paths []string
	asked chan window.FileDialog
}

func (p *savePicker) OpenFiles(_ context.Context, d window.FileDialog) ([]string, error) {
	p.asked <- d
	return p.paths, nil
}

func (p *savePicker) SaveFile(_ context.Context, d window.FileDialog) (string, error) {
	p.asked <- d
	return p.path, nil
}

// TestFSPicker clicks buttons whose pages show File System Access
// pickers: the tab's picker shows Chrome's dialogs for them, and the
// page's handles write and read the files picked.
func TestFSPicker(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.txt")
	if err := os.WriteFile(out, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	pk := &savePicker{path: out, paths: []string{out}, asked: make(chan window.FileDialog, 1)}
	var watched atomic.Bool
	b, err := NewHeadless(200, 100, Options{Picker: pk, chooserOn: watched.Load, Fetch: func(r *Request) ([]byte, error) {
		return []byte(`<!doctype html><body style=margin:0><button style="display:block;width:200px;height:50px">save</button><button style="display:block;width:200px;height:50px">open</button>
<script>
const [save, open] = document.querySelectorAll('button');
save.onclick = async () => {
	try {
		const f = await showSaveFilePicker({ suggestedName: 'notes.txt', types: [{ description: 'Plain   text', accept: { 'text/plain': ['.txt'] } }], excludeAcceptAllOption: true });
		const w = await f.createWritable();
		await w.write('saved');
		await w.close();
		document.title = 'saved ' + f.name;
	} catch (e) { document.title = e.name + ': ' + e.message; }
};
open.onclick = async () => {
	try {
		const [f] = await showOpenFilePicker({ id: 'notes' });
		document.title = 'read ' + await (await f.getFile()).text();
	} catch (e) { document.title = e.name + ': ' + e.message; }
};
document.title = 'ready';
</script>`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := b.win.(*headless)
	done := make(chan error, 1)
	go func() { done <- b.Run("http://localhost/") }()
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
	click := func(y float64) {
		for _, k := range []window.Kind{window.MouseMove, window.MouseDown, window.MouseUp} {
			h.send(window.Event{Kind: k, X: 30, Y: y})
		}
	}
	asked := func(want window.FileDialog) {
		t.Helper()
		select {
		case d := <-pk.asked:
			if !reflect.DeepEqual(d, want) {
				t.Errorf("asked %+v, want %+v", d, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the picker was not asked")
		}
	}
	title("ready")
	click(20)
	asked(window.FileDialog{Title: "Warning: this site can see edits you make", Name: "notes.txt", NoAllFiles: true,
		Filters: []window.FileFilter{{Name: "Plain text", Types: "text/plain,.txt"}}})
	title("saved out.txt")
	if b, _ := os.ReadFile(out); string(b) != "saved" {
		t.Errorf("file holds %q", b)
	}
	click(70)
	asked(window.FileDialog{Title: "Select a file this site can read", Folder: dir})
	title("read saved")
	watched.Store(true)
	click(70)
	title("AbortError: Failed to execute 'showOpenFilePicker' on 'Window': Intercepted by Page.setInterceptFileChooserDialog().")
	if len(pk.asked) != 0 {
		t.Error("the picker was asked while a program watches for choosers")
	}
}
