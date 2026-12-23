package host

import (
	"reflect"
	"slices"
	"testing"
	"unicode/utf16"
)

// utf16Bytes is s as little-endian UTF-16.
func utf16Bytes(s string, bom bool) []byte {
	var b []byte
	if bom {
		b = append(b, 0xff, 0xfe)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

// TestDropRules checks what a drag from another program carries to a
// page, from the data of each type it offers, as Chrome 143's X11 and
// Wayland exchange data providers read them.
func TestDropRules(t *testing.T) {
	for _, c := range []struct {
		name    string
		wayland bool
		data    map[string][]byte
		want    []DragItem
		paths   []string
	}{
		{name: "x11 text", data: map[string][]byte{"STRING": []byte("caf\xe9"), "UTF8_STRING": []byte("café")},
			want: []DragItem{{Type: "text/plain", Data: "café"}}},
		{name: "x11 latin1", data: map[string][]byte{"STRING": []byte("caf\xe9")},
			want: []DragItem{{Type: "text/plain", Data: "café"}}},
		{name: "x11 files hide text", data: map[string][]byte{"text/uri-list": []byte("file:///a/b%20c\r\n"), "UTF8_STRING": []byte("/a/b c")},
			paths: []string{"/a/b c"}},
		{name: "x11 link", data: map[string][]byte{
			"text/uri-list": []byte("https://Example.com/a b\r\n"), "UTF8_STRING": []byte("https://example.com/a b"),
			"text/html": utf16Bytes("<a href=x>x</a>\x00", true)},
			want: []DragItem{{Type: "text/plain", Data: "https://example.com/a b"}, {Type: "text/uri-list", Data: "https://example.com/a%20b"}, {Type: "text/html", Data: "<a href=x>x</a>"}}},
		{name: "x11 uri-list wins over moz-url", data: map[string][]byte{
			"text/uri-list": []byte("file:///etc/hosts\r\n"), "text/x-moz-url": utf16Bytes("http://a.test/\nA", false)},
			paths: []string{"/etc/hosts"}},
		{name: "x11 moz-url", data: map[string][]byte{"text/x-moz-url": utf16Bytes("http://a.test\nA", false)},
			want: []DragItem{{Type: "text/uri-list", Data: "http://a.test/"}}},
		{name: "x11 empty html", data: map[string][]byte{"text/html": {}},
			want: []DragItem{{Type: "text/html", Data: ""}}},
		{name: "wayland text url", wayland: true, data: map[string][]byte{"text/plain;charset=utf-8": []byte("http://a.test")},
			want: []DragItem{{Type: "text/plain", Data: "http://a.test"}, {Type: "text/uri-list", Data: "http://a.test/"}}},
		{name: "wayland files", wayland: true, data: map[string][]byte{
			"text/uri-list": []byte("file:///x/y.png\r\nhttp://a.test/\r\n"), "text/plain": []byte("file:///x/y.png")},
			want: []DragItem{{Type: "text/uri-list", Data: "file:///x/y.png"}}, paths: []string{"/x/y.png"}},
		{name: "wayland moz-url needs a title", wayland: true, data: map[string][]byte{"text/x-moz-url": utf16Bytes("http://a.test/", false)}},
		{name: "wayland moz-url", wayland: true, data: map[string][]byte{"text/x-moz-url": utf16Bytes("http://a.test/\r\nA", false), "text/html": []byte("<p>")},
			want: []DragItem{{Type: "text/uri-list", Data: "http://a.test/"}, {Type: "text/html", Data: "<p>"}}},
		{name: "wayland empty html", wayland: true, data: map[string][]byte{"text/html": {}}},
	} {
		has := func(t string) bool { _, ok := c.data[t]; return ok }
		fetch := func(t string) []byte { return c.data[t] }
		var d dropped
		if c.wayland {
			d = waylandDrop(has, fetch)
		} else {
			d = x11Drop(has, fetch)
		}
		e := d.event(Event{})
		if !reflect.DeepEqual(e.Items, c.want) || !slices.Equal(e.Paths, c.paths) {
			t.Errorf("%s: %q %q, want %q %q", c.name, e.Items, e.Paths, c.want, c.paths)
		}
		if d.empty() != (len(c.want) == 0 && len(c.paths) == 0) {
			t.Errorf("%s: empty %v", c.name, d.empty())
		}
	}
}

// TestMacDropRules checks what a drag from another app carries to a page
// from its pasteboard's items, as Chrome 143 reads them on macOS.
func TestMacDropRules(t *testing.T) {
	d := macDrop([]pbItem{
		{url: "https://a.test", hasURL: true, text: "A", hasText: true},
		{text: " http://b.test/x \n", hasText: true},
		{text: "not a url", hasText: true},
		{path: "/tmp/f", file: true},
	}, "", false)
	e := d.event(Event{})
	want := []DragItem{{Type: "text/plain", Data: "A"}, {Type: "text/uri-list", Data: "https://a.test/\r\nhttp://b.test/x"}}
	if !reflect.DeepEqual(e.Items, want) || !slices.Equal(e.Paths, []string{"/tmp/f"}) {
		t.Errorf("%q %q, want %q", e.Items, e.Paths, want)
	}
}

// TestWinDropRules checks what a drag from another program carries to a
// page from the formats of its data object, as Chrome 143 reads them on
// Windows.
func TestWinDropRules(t *testing.T) {
	wide := func(s string) []byte { return append(utf16Bytes(s, false), 0, 0) }
	for _, c := range []struct {
		name    string
		formats map[string][]byte
		paths   []string
		want    []DragItem
	}{
		{name: "text url", formats: map[string][]byte{"CF_UNICODETEXT": wide("http://a.test")},
			want: []DragItem{{Type: "text/plain", Data: "http://a.test"}, {Type: "text/uri-list", Data: "http://a.test/"}}},
		{name: "url only", formats: map[string][]byte{"UniformResourceLocator": []byte("http://a.test/x\x00")},
			want: []DragItem{{Type: "text/plain", Data: "http://a.test/x"}, {Type: "text/uri-list", Data: "http://a.test/x"}}},
		{name: "shortcut", formats: map[string][]byte{"UniformResourceLocatorW": wide("http://b.test/")}, paths: []string{`C:\a\A.URL`},
			want: []DragItem{{Type: "text/plain", Data: "https://s.test/"}, {Type: "text/uri-list", Data: "https://s.test/"}}},
		{name: "cf_html offsets", formats: map[string][]byte{"HTML Format": []byte("Version:0.9\r\nStartFragment:47\r\nEndFragment:57\r\n <b>x</b> ")},
			want: []DragItem{{Type: "text/html", Data: "<b>x</b>"}}},
		{name: "cf_html comments", formats: map[string][]byte{"HTML Format": cfHTMLFor("<i>y</i>")},
			want: []DragItem{{Type: "text/html", Data: "<i>y</i>"}}},
		{name: "files", formats: map[string][]byte{}, paths: []string{`C:\x.txt`}},
	} {
		d := winDrop(func(f string) ([]byte, bool) { b, ok := c.formats[f]; return b, ok }, c.paths, func(string) string { return "https://s.test" })
		e := d.event(Event{})
		if !reflect.DeepEqual(e.Items, c.want) || !slices.Equal(e.Paths, c.paths) {
			t.Errorf("%s: %q %q, want %q", c.name, e.Items, e.Paths, c.want)
		}
	}
	if got := urlShortcut("[Other]\r\nURL=no\r\n[InternetShortcut]\r\nIconIndex=0\r\nurl = https://x.test/\r\n"); got != "https://x.test/" {
		t.Errorf("shortcut %q", got)
	}
}

// cfHTMLFor is fragment frag as a browser puts CF_HTML on a drag.
func cfHTMLFor(frag string) []byte {
	return []byte("Version:0.9\r\nStartHTML:0\r\nEndHTML:0\r\nStartFragment:0\r\nEndFragment:0\r\n<html><body>\r\n<!--StartFragment-->" + frag + "<!--EndFragment-->\r\n</body>\r\n</html>")
}
