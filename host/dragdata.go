package host

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

// DragItem and DragData are package window's.
type (
	DragItem = window.DragItem
	DragData = window.DragData
)

// dragLimit bounds the data of each type a drag from another program is
// read for.
const dragLimit = 16 << 20

// dropped is what Chrome makes of a drag from another program, its
// DropData: text, a URL, HTML and files.
type dropped struct {
	text, url, html  string
	hasText, hasHTML bool
	paths            []string
}

// event fills in the items and paths of e from d, in the order
// DropDataToDragData gives a page them.
func (d dropped) event(e Event) Event {
	if d.hasText && d.text != "" {
		e.Items = append(e.Items, DragItem{Type: "text/plain", Data: d.text})
	}
	if d.url != "" {
		e.Items = append(e.Items, DragItem{Type: "text/uri-list", Data: d.url})
	}
	if d.hasHTML {
		e.Items = append(e.Items, DragItem{Type: "text/html", Data: d.html})
	}
	e.Paths = d.paths
	return e
}

// empty reports whether d carries nothing a page takes.
func (d dropped) empty() bool {
	return !(d.hasText && d.text != "") && d.url == "" && !d.hasHTML && len(d.paths) == 0
}

// webURL is s as a valid URL, GURL's spec of it, or "".
func webURL(s string) string {
	u, _ := js.CanonicalURL(s)
	return u
}

// uriList is the URIs of a text/uri-list, as ui::ParseURIList has them.
func uriList(list string) []string {
	var out []string
	for line := range strings.SplitSeq(list, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && line[0] != '#' {
			out = append(out, line)
		}
	}
	return out
}

// filePath is the path of file URL s, if it is one of a local file.
func filePath(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "file" || u.Host != "" && u.Host != "localhost" || u.Path == "" {
		return "", false
	}
	return u.Path, true
}

// uriPaths are the paths of the local files of a text/uri-list.
func uriPaths(list string) []string {
	var paths []string
	for _, s := range uriList(list) {
		if p, ok := filePath(s); ok {
			paths = append(paths, p)
		}
	}
	return paths
}

// utf16Text is b as UTF-16 in the machine's order, little-endian on the
// systems avrid runs on, without a byte order mark or a final NUL.
func utf16Text(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	if len(u) > 0 && u[0] == 0xfeff {
		u = u[1:]
	}
	if len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

// latin1 is ISO 8859-1 text b, which X11's STRING is, as UTF-8.
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// x11Drop is what a drag from another X11 program offering the types
// that has carries, its data of a type read with fetch (nil where it
// cannot be), as Chrome's XOSExchangeDataProvider reads it.
func x11Drop(has func(string) bool, fetch func(string) []byte) dropped {
	var d dropped
	var uris []string
	if has("text/uri-list") {
		if b := fetch("text/uri-list"); b != nil {
			uris = uriList(string(b))
			d.paths = uriPaths(string(b))
		}
	}
	if len(d.paths) == 0 {
		for _, t := range []string{"UTF8_STRING", "STRING", "TEXT", "text/plain", "text/plain;charset=utf-8"} {
			if !has(t) {
				continue
			}
			if b := fetch(t); b != nil {
				d.text, d.hasText = string(b), true
				if t == "STRING" || t == "TEXT" {
					d.text = latin1(b)
				}
				break
			}
		}
	}
	switch {
	case has("text/uri-list") && uris != nil:
		for _, s := range uris {
			if u := webURL(s); u != "" && !strings.HasPrefix(u, "file:") {
				d.url = u
				break
			}
		}
	case has("text/x-moz-url"):
		if b := fetch("text/x-moz-url"); b != nil {
			if lines := nonEmpty(strings.Split(utf16Text(b), "\n")); len(lines) > 0 {
				d.url = webURL(lines[0])
			}
		}
	}
	if has("text/html") {
		if b := fetch("text/html"); b != nil {
			d.html, d.hasHTML = htmlText(b), true
		}
	}
	return d
}

// htmlText is text/html data as ui::SelectionData::GetHtml reads it:
// UTF-16 after a byte order mark, else UTF-8, less a final NUL.
func htmlText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		return utf16Text(b)
	}
	return strings.TrimSuffix(string(b), "\x00")
}

// waylandDrop is what a drag from another Wayland client offering the
// types that has carries, as Chrome's WaylandExchangeDataProvider reads
// it into an OSExchangeDataProviderNonBacked.
func waylandDrop(has func(string) bool, fetch func(string) []byte) dropped {
	var d dropped
	for _, t := range []string{"text/plain", "text/plain;charset=utf-8"} {
		if has(t) {
			if b := fetch(t); len(b) > 0 {
				d.text, d.hasText = string(b), true
			}
		}
	}
	if has("text/uri-list") {
		if b := fetch("text/uri-list"); b != nil {
			for _, s := range nonEmpty(strings.FieldsFunc(string(b), func(r rune) bool { return r == '\r' || r == '\n' })) {
				if s = strings.TrimSpace(s); s == "" || s[0] == '#' || !strings.HasPrefix(webURL(s), "file:") {
					continue
				}
				if p, ok := filePath(s); ok {
					d.paths = append(d.paths, p)
				}
			}
		}
	}
	if has("text/x-moz-url") {
		if b := fetch("text/x-moz-url"); len(b) > 0 {
			lines := nonEmpty(strings.FieldsFunc(utf16Text(b), func(r rune) bool { return r == '\r' || r == '\n' }))
			if len(lines) == 2 {
				d.url = webURL(lines[0])
			}
		}
	}
	if d.url == "" && d.hasText {
		d.url = webURL(d.text)
	}
	for _, t := range []string{"text/html", "text/html;charset=utf-8"} {
		if has(t) {
			if b := fetch(t); len(b) > 0 {
				d.html, d.hasHTML = string(b), true
			}
		}
	}
	if len(d.paths) > 0 {
		d.text, d.hasText = "", false
	}
	return d
}

// nonEmpty is ss less its empty and blank strings, trimmed.
func nonEmpty(ss []string) []string {
	var out []string
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// pbItem is what Chrome reads of an item of a pasteboard dragged to a
// window on macOS: the strings of its public.url, its public.utf8-plain-
// text, and the path of its public.file-url.
type pbItem struct {
	url, text, path       string
	hasURL, hasText, file bool
}

// macDrop is what a drag from another app with pasteboard items, and
// the pasteboard's public.html, carries, as Chrome's
// PopulateDropDataFromPasteboard reads it.
func macDrop(items []pbItem, html string, hasHTML bool) dropped {
	var d dropped
	var urls []string
	for _, it := range items {
		u := ""
		switch {
		case it.hasURL:
			u = webURL(it.url)
		case it.hasText:
			u = webURL(strings.TrimSpace(it.text))
		}
		if u != "" {
			urls = append(urls, u)
		}
		if it.hasText && !d.hasText {
			d.text, d.hasText = it.text, true
		}
		if it.file && it.path != "" {
			d.paths = append(d.paths, it.path)
		}
	}
	d.url = strings.Join(urls, "\r\n")
	d.html, d.hasHTML = html, hasHTML
	return d
}

// cfFragment is the fragment of CF_HTML data b, as Chrome's CFHtmlToHtml
// takes it: between its StartFragment and EndFragment comments, else
// its offsets, trimmed; and whether it has one.
func cfFragment(b []byte) (string, bool) {
	s := string(b)
	start, end := -1, -1
	tag := -1
	if m := strings.Index(strings.ToLower(s), "<html"); m >= 0 {
		if i := strings.Index(s[m:], "<!--StartFragment"); i >= 0 {
			tag = m + i
		}
	}
	if tag < 0 {
		offset := func(key string) int {
			i := strings.Index(s, key)
			if i < 0 {
				return -1
			}
			v := strings.TrimLeft(s[i+len(key):], " \t\n\v\f\r")
			n := 0
			for n < len(v) && (v[n] >= '0' && v[n] <= '9' || n == 0 && (v[n] == '-' || v[n] == '+')) {
				n++
			}
			x, err := strconv.Atoi(v[:n])
			if err != nil {
				return 0
			}
			return x
		}
		start, end = offset("StartFragment:"), offset("EndFragment:")
	} else if gt := strings.IndexByte(s[tag:], '>'); gt >= 0 {
		start = tag + gt + 1
		if e := strings.LastIndex(s, "<!--EndFragment"); e >= 0 {
			end = strings.LastIndexByte(s[:e+1], '<')
		}
	}
	if start < 0 || end < start || end > len(s) {
		return "", false
	}
	return strings.Trim(s[start:end], " \t\n\v\f\r"), true
}

// winDrop is what a drag from another program carries, its data object
// holding format name as get gives it, and the files of its CF_HDROP,
// as Chrome's OSExchangeDataProviderWin reads it. shortcut is the URL an
// Internet shortcut file holds.
func winDrop(get func(format string) ([]byte, bool), paths []string, shortcut func(path string) string) dropped {
	var d dropped
	has := func(f string) bool { _, ok := get(f); return ok }
	wide := func(f string) (string, bool) {
		b, ok := get(f)
		if !ok {
			return "", false
		}
		s := utf16Text(b)
		if i := strings.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		return s, true
	}
	narrow := func(f string) (string, bool) {
		b, ok := get(f)
		if !ok {
			return "", false
		}
		s := string(b)
		if i := strings.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		return s, true
	}
	urlOf := func(s string) string {
		u, _, _ := strings.Cut(s, "\n")
		return webURL(u)
	}
	// GetUrl, with filenames not converted.
	var url string
	if has("text/x-moz-url") || has("UniformResourceLocatorW") || has("UniformResourceLocator") {
		switch {
		case len(paths) > 0 && strings.EqualFold(filepathExt(paths[0]), ".url") && webURL(shortcut(paths[0])) != "":
			url = webURL(shortcut(paths[0]))
		case has("text/x-moz-url") || has("UniformResourceLocatorW"):
			s, ok := wide("text/x-moz-url")
			if !ok {
				s, _ = wide("UniformResourceLocatorW")
			}
			url = urlOf(s)
		default:
			s, _ := narrow("UniformResourceLocator")
			url = urlOf(s)
		}
	}
	if s, ok := wide("CF_UNICODETEXT"); ok {
		d.text, d.hasText = s, true
	} else if s, ok := narrow("CF_TEXT"); ok {
		d.text, d.hasText = s, true
	} else if url != "" {
		d.text, d.hasText = url, true
	}
	d.url = url
	if d.url == "" && d.hasText && d.text != "" {
		d.url = webURL(d.text)
	}
	if b, ok := get("HTML Format"); ok {
		d.html, d.hasHTML = cfFragment(b)
		d.hasHTML = true
	} else if s, ok := wide("text/html"); ok {
		d.html, d.hasHTML = s, true
	}
	d.paths = paths
	return d
}

// filepathExt is the extension of Windows path p.
func filepathExt(p string) string {
	for i := len(p) - 1; i >= 0 && p[i] != '\\' && p[i] != '/'; i-- {
		if p[i] == '.' {
			return p[i:]
		}
	}
	return ""
}

// urlShortcut is the URL of the Internet shortcut src, the url key of
// its InternetShortcut section, as GetPrivateProfileStringW reads it.
func urlShortcut(src string) string {
	section := ""
	for line := range strings.SplitSeq(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && strings.EqualFold(section, "InternetShortcut") && strings.EqualFold(strings.TrimSpace(k), "url") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
