package js

import (
	"errors"
	"reflect"
	"testing"
)

// fakeSystem is a system's clipboard other programs copy to too.
type fakeSystem struct {
	text, html string
	png        []byte
	files      []string
	err        error
	writes     int
}

func (s *fakeSystem) Read() ([]ClipboardItem, []string, error) {
	var items []ClipboardItem
	for _, it := range []ClipboardItem{{"text/plain", []byte(s.text)}, {"text/html", []byte(s.html)}, {"image/png", s.png}} {
		if len(it.Data) > 0 {
			items = append(items, it)
		}
	}
	return items, s.files, s.err
}

func (s *fakeSystem) Write(items []ClipboardItem) error {
	s.writes++
	s.text, s.html, s.png, s.files = "", "", nil, nil
	for _, it := range items {
		switch it.Type {
		case "text/plain":
			s.text = string(it.Data)
		case "text/html":
			s.html = string(it.Data)
		case "image/png":
			s.png = it.Data
		}
	}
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
	sys.text, sys.html, sys.png = "elsewhere", "", nil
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
	// Another program copies an image, then a file manager files.
	sys.png = []byte{9}
	if got, want := c.Read(), []ClipboardItem{{"image/png", []byte{9}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("after another program's image: %q, want %q", got, want)
	}
	sys.png, sys.text, sys.files = nil, "a.txt", []string{"/x/a.txt"}
	if got, files := c.read(); !reflect.DeepEqual(got, []ClipboardItem{{"text/plain", []byte("a.txt")}}) || !reflect.DeepEqual(files, sys.files) {
		t.Errorf("after files were copied: %q and %q", got, files)
	}
	c.Write([]ClipboardItem{{"text/plain", []byte("over")}})
	if _, files := c.read(); files != nil || sys.files != nil {
		t.Errorf("a copy left files %q, the system %q", files, sys.files)
	}
	// With the system's clipboard out of reach the pages keep theirs.
	sys.err = errors.New("gone")
	c.Write([]ClipboardItem{{"text/plain", []byte("kept")}})
	sys.text = "unread"
	if got, want := c.Read(), []ClipboardItem{{"text/plain", []byte("kept")}}; !reflect.DeepEqual(got, want) {
		t.Errorf("with the system failing: %q, want %q", got, want)
	}
}
