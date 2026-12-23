package browser

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

// sysClip is a system's clipboard, which other programs copy to too.
type sysClip struct {
	text, html string
	files      []string
}

func (s *sysClip) Read() ([]js.ClipboardItem, []string, error) {
	var items []js.ClipboardItem
	if s.text != "" {
		items = append(items, js.ClipboardItem{Type: "text/plain", Data: []byte(s.text)})
	}
	if s.html != "" {
		items = append(items, js.ClipboardItem{Type: "text/html", Data: []byte(s.html)})
	}
	return items, s.files, nil
}

func (s *sysClip) Write(items []js.ClipboardItem) error {
	s.text, s.html, s.files = "", "", nil
	for _, it := range items {
		switch it.Type {
		case "text/plain":
			s.text = string(it.Data)
		case "text/html":
			s.html = string(it.Data)
		}
	}
	return nil
}

// TestSystemClipboardKeys copies a text field's text with the keyboard
// to a tab's clipboard that is the system's, and pastes there what
// another program copied.
func TestSystemClipboardKeys(t *testing.T) {
	sys := &sysClip{text: "before"}
	win := &fakeWindow{w: 640, h: 300}
	b, err := New(win, Options{Clipboard: js.NewSystemClipboard(sys), Fetch: func(r *Request) ([]byte, error) {
		if r.URL == "http://test/p" {
			return []byte(`<!doctype html><body style=margin:0><textarea autofocus>typed here</textarea>`), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.visit("http://test/p")
	step(b)
	cmd := window.Mods{Ctrl: true}
	if runtime.GOOS == "darwin" {
		cmd = window.Mods{Meta: true}
	}
	step(b, key("a", cmd)...)
	step(b, key("c", cmd)...)
	if sys.text != "typed here" {
		t.Errorf("copied %q to the system", sys.text)
	}
	sys.text = "from elsewhere"
	step(b, key("a", cmd)...)
	step(b, key("v", cmd)...)
	// What the field then has, copied again.
	sys.text = ""
	step(b, key("a", cmd)...)
	step(b, key("c", cmd)...)
	if sys.text != "from elsewhere" {
		t.Errorf("pasted %q", sys.text)
	}
}

// TestSystemClipboardFiles pastes files a file manager copied, with their
// names as text, in an editable element: the paste's clipboardData has
// the text and the files, read from disk, and the element takes neither
// file.
func TestSystemClipboardFiles(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.png")
	if err := os.WriteFile(a, []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("not quite"), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &sysClip{text: "a.txt\nb.png", files: []string{a, b}}
	win := &fakeWindow{w: 640, h: 300}
	tab, err := New(win, Options{Clipboard: js.NewSystemClipboard(sys), Fetch: func(r *Request) ([]byte, error) {
		if r.URL == "http://test/p" {
			return []byte(`<!doctype html><body style=margin:0><div contenteditable autofocus style="height:100px"></div>
<script>
const div = document.querySelector('div');
div.focus();
getSelection().collapse(div, 0);
let pasted = '';
document.addEventListener('paste', e => {
	const d = e.clipboardData;
	pasted = d.types.join() + '|' + [...d.items].map(i => i.kind + ' ' + i.type).join() + '|' + [...d.files].map(f => f.name + ':' + f.type + ':' + f.size).join();
});
div.addEventListener('input', () => window.got = pasted + '|' + div.textContent.includes('a.txt') + ' ' + !div.querySelector('img'));
</script>`), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tab.Close() })
	tab.visit("http://test/p")
	step(tab)
	cmd := window.Mods{Ctrl: true}
	if runtime.GOOS == "darwin" {
		cmd = window.Mods{Meta: true}
	}
	step(tab, key("v", cmd)...)
	v, err := tab.rt.Run("t", "String(window.got)")
	if want := "text/plain,Files|string text/plain,file text/plain,file image/png|a.txt:text/plain:5,b.png:image/png:9|true true"; err != nil || v.String() != want {
		t.Errorf("pasted %q (%v), want %q", v.String(), err, want)
	}
}
