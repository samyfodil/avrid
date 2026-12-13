package browser

import (
	"errors"
	"runtime"
	"testing"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

// sysClip is a system's clipboard, which other programs copy to too.
type sysClip struct{ text, html string }

func (s *sysClip) ReadText() (string, string, error) { return s.text, s.html, nil }

func (s *sysClip) WriteText(text, html string) error {
	s.text, s.html = text, html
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
