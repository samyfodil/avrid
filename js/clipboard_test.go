package js

import (
	"errors"
	"reflect"
	"testing"
)

// fakeSystem is a system's clipboard other programs copy to too.
type fakeSystem struct {
	text, html string
	err        error
	writes     int
}

func (s *fakeSystem) ReadText() (string, string, error) { return s.text, s.html, s.err }

func (s *fakeSystem) WriteText(text, html string) error {
	s.writes++
	s.text, s.html = text, html
	return s.err
}

// TestSystemClipboard checks that a clipboard that is the system's puts
// the text pages copy there, keeps the data of other types while the
// system holds that text, and pastes what other programs copy.
func TestSystemClipboard(t *testing.T) {
	sys := &fakeSystem{text: "from before"}
	c := NewSystemClipboard(sys)
	if got, want := c.Read(), []ClipboardItem{{"text/plain", []byte("from before")}}; !reflect.DeepEqual(got, want) {
		t.Errorf("at first: %q, want %q", got, want)
	}
	copied := []ClipboardItem{{"image/png", []byte{1, 2}}, {"text/plain", []byte("hi")}, {"text/html", []byte("<b>hi</b>")}, {"web x", []byte("x")}}
	c.Write(copied)
	if sys.text != "hi" || sys.html != "<b>hi</b>" {
		t.Errorf("the system has %q and %q", sys.text, sys.html)
	}
	if got := c.Read(); !reflect.DeepEqual(got, copied) {
		t.Errorf("after the copy: %q, want %q", got, copied)
	}
	sys.text, sys.html = "elsewhere", ""
	if got, want := c.Read(), []ClipboardItem{{"text/plain", []byte("elsewhere")}}; !reflect.DeepEqual(got, want) {
		t.Errorf("after another program copied: %q, want %q", got, want)
	}
	// An image alone leaves the system no text, as copying one does.
	c.Write([]ClipboardItem{{"image/png", []byte{3}}})
	if sys.text != "" || sys.html != "" {
		t.Errorf("the system has %q and %q after an image", sys.text, sys.html)
	}
	if got, want := c.Read(), []ClipboardItem{{"image/png", []byte{3}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("after the image: %q, want %q", got, want)
	}
	// With the system's clipboard out of reach the pages keep theirs.
	sys.err = errors.New("gone")
	c.Write([]ClipboardItem{{"text/plain", []byte("kept")}})
	sys.text = "unread"
	if got, want := c.Read(), []ClipboardItem{{"text/plain", []byte("kept")}}; !reflect.DeepEqual(got, want) {
		t.Errorf("with the system failing: %q, want %q", got, want)
	}
}
