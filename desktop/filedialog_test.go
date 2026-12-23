package desktop

import (
	"reflect"
	"sync"
	"testing"
	"testing/fstest"
)

// dialogWindow is a fake window that shows file dialogs as its own, as
// a host.Window does, picking the folder they start in.
type dialogWindow struct {
	*fakeWindow
	mu    sync.Mutex
	asked []FileDialog
}

func (w *dialogWindow) OpenFiles(d FileDialog) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, d)
	return []string{d.Folder + "/a", d.Folder + "/b"}, nil
}

func (w *dialogWindow) SaveFile(d FileDialog) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, d)
	return d.Folder + "/" + d.Name, nil
}

// TestFileDialogs has the page show the runtime's file dialogs, with
// options and with the strings they took before, and Go App.OpenFiles:
// the window's dialogs show what they ask, and give the page what the
// user picked.
func TestFileDialogs(t *testing.T) {
	src := `<!doctype html><script>
(async () => {
	const r = [];
	r.push(await runtime.OpenFileDialog({title: 'Pick', folder: '/f', filters: [{name: 'Images', types: 'image/*'}, {types: '.txt'}]}));
	r.push(await runtime.OpenMultipleFilesDialog('.md'));
	r.push(await runtime.OpenDirectoryDialog({folder: '/d', multiple: true}));
	r.push(await runtime.OpenDirectoryDialog());
	r.push(await runtime.SaveFileDialog('n.txt'));
	r.push(await runtime.SaveFileDialog({title: 'Export', folder: '/s', name: 'x.md', filters: [{types: '.md'}]}));
	avrid.Probe.Report(r.map(v => JSON.stringify(v)));
})();
</script>`
	p := &Probe{lines: make(chan []string, 4)}
	a, err := New(Options{Assets: fstest.MapFS{"index.html": {Data: []byte(src)}}, Bind: []any{p}})
	if err != nil {
		t.Fatal(err)
	}
	w := &dialogWindow{fakeWindow: newFakeWindow()}
	done := make(chan error, 1)
	go func() { done <- a.run(w, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	compare(t, report(t, p), []string{`"/f/a"`, `["/a","/b"]`, `["/d/a","/d/b"]`, `"/a"`, `"/n.txt"`, `"/s/x.md"`})
	paths, err := a.OpenFiles(FileDialog{Folder: "/g"})
	if err != nil || !reflect.DeepEqual(paths, []string{"/g/a", "/g/b"}) {
		t.Errorf("App.OpenFiles: %q, %v", paths, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	want := []FileDialog{
		{Title: "Pick", Folder: "/f", Filters: []FileFilter{{Name: "Images", Types: "image/*"}, {Types: ".txt"}}},
		{Filters: []FileFilter{{Types: ".md"}}, Multiple: true},
		{Folder: "/d", Multiple: true, Directory: true},
		{Directory: true},
		{Name: "n.txt"},
		{Title: "Export", Folder: "/s", Name: "x.md", Filters: []FileFilter{{Types: ".md"}}},
		{Folder: "/g"},
	}
	if !reflect.DeepEqual(w.asked, want) {
		t.Errorf("asked\n%+v\nwant\n%+v", w.asked, want)
	}
}
