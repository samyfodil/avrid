package browser

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/panics"
)

// A Download is a file a page downloads, as Playwright's is: from a link
// with a download attribute, or a navigation answered with an attachment
// or a type Chrome does not show, which leaves the page where it was. A
// link's is told of as its response starts, a navigation's once all of
// it has arrived.
type Download struct {
	p         *Page
	url, name string
	// done is closed as the download ends, and stop, if set, stops it
	// while it is under way.
	done chan struct{}
	stop func()

	mu sync.Mutex
	// body is the file until Path writes it to path, and both are dropped
	// by Delete; err is why it failed.
	body     []byte
	path     string
	err      error
	deleted  bool
	canceled bool
}

// ErrDownloadStarting is the error of a navigation that became a download,
// as Playwright's goto fails with "Download is starting".
var ErrDownloadStarting = errors.New("browser: Download is starting")

// ErrDownloadsRefused is the failure of each download of a context with
// ContextOptions.RefuseDownloads set.
var ErrDownloadsRefused = errors.New("browser: the context refuses downloads (ContextOptions.RefuseDownloads)")

// ErrDownloadCanceled is the failure of a download Cancel stopped, as
// Playwright's is "canceled".
var ErrDownloadCanceled = errors.New("canceled")

var errDownloadDeleted = errors.New("browser: the download was deleted")

func newDownload(p *Page, u, name string, stop func()) *Download {
	return &Download{p: p, url: u, name: name, done: make(chan struct{}), stop: stop}
}

// end ends the download with body, or err if it failed.
func (d *Download) end(body []byte, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.done:
		return
	default:
	}
	if d.canceled {
		err = ErrDownloadCanceled
	}
	if err != nil {
		body = nil
	}
	d.body, d.err = body, err
	close(d.done)
}

// Page is the page that downloaded the file.
func (d *Download) Page() *Page { return d.p }

// URL is where the file came from, at the end of redirects.
func (d *Download) URL() string { return d.url }

// SuggestedFilename is the name Chrome would give the file: the one its
// response's Content-Disposition gives, else the link's download
// attribute, else the last segment of its URL's path, else "download",
// made safe for a file system, with the extension of its MIME type if it
// has none.
func (d *Download) SuggestedFilename() string { return d.name }

// Failure is why the download failed, nil if it did not, once it has
// ended.
func (d *Download) Failure() error {
	if d.p.c.opt.RefuseDownloads {
		return ErrDownloadsRefused
	}
	<-d.done
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// Path is the file the download was saved to, in a directory of the
// context's removed when it closes, once it has ended.
func (d *Download) Path() (string, error) {
	if err := d.Failure(); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.deleted {
		return "", errDownloadDeleted
	}
	if d.path != "" {
		return d.path, nil
	}
	dir, err := d.p.c.downloadsDir()
	if err != nil {
		return "", err
	}
	var id [16]byte
	crand.Read(id[:])
	at := filepath.Join(dir, hex.EncodeToString(id[:]))
	if err := os.WriteFile(at, d.body, 0o600); err != nil {
		return "", err
	}
	d.path, d.body = at, nil
	return at, nil
}

// SaveAs copies the file to path, making the directories it is in, once
// the download has ended.
func (d *Download) SaveAs(path string) error {
	from, err := d.Path()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// Cancel stops the download if it is under way, which then fails with
// ErrDownloadCanceled, and waits for it to end; one that has ended it
// leaves as it is, as Playwright's does.
func (d *Download) Cancel() error {
	d.mu.Lock()
	select {
	case <-d.done:
		d.mu.Unlock()
		return nil
	default:
	}
	d.canceled = true
	stop := d.stop
	d.mu.Unlock()
	if stop != nil {
		stop()
	}
	<-d.done
	return nil
}

// Delete removes the file; Path and SaveAs fail after it.
func (d *Download) Delete() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deleted, d.body = true, nil
	if d.path == "" {
		return nil
	}
	return os.Remove(d.path)
}

// OnDownload has fn told of each download the page starts, on a goroutine
// of the page's downloads. Nil stops it.
func (p *Page) OnDownload(fn func(*Download)) error {
	return p.downloads.set("download", fn)
}

// ExpectDownload runs do, if not nil, and is the first download the page
// starts from before it runs, as Playwright's waitForEvent of download
// is; bounded by ctx and the context's ActionTimeout.
func (p *Page) ExpectDownload(ctx context.Context, do func() error) (*Download, error) {
	return awaitEvent(ctx, p.c.opt.ActionTimeout, &p.downloads, p.dead, func() error { return p.err }, do, "download")
}

func (s *server) WatchDownloads(ctx context.Context, req *connect.Request[browserv1.WatchDownloadsRequest]) (*connect.Response[browserv1.WatchDownloadsResponse], error) {
	m := req.Msg
	err := s.on(ctx, "WatchDownloads", req.Header(), m.PageId, func(_ context.Context, p *Page) error {
		if !m.On {
			p.downloads.setInline(nil)
			return nil
		}
		p.downloads.setInline(func(d *Download) {
			id := p.keepDownload(d)
			s.tell(&browserv1.EventsResponse{PageId: m.PageId, Event: &browserv1.EventsResponse_Download{
				Download: &browserv1.Download{Url: d.url, Name: d.name, Id: id}}})
			go func() {
				<-d.done
				p.dropDownload(id)
				d.mu.Lock()
				e := &browserv1.Download{Url: d.url, Name: d.name, Id: id, Ended: true, Body: d.body}
				if d.err != nil {
					e.Failure = d.err.Error()
				}
				d.mu.Unlock()
				s.tell(&browserv1.EventsResponse{PageId: m.PageId, Event: &browserv1.EventsResponse_Download{Download: e}})
			}()
		})
		return nil
	})
	return reply(s, &browserv1.WatchDownloadsResponse{}, err)
}

func (s *server) CancelDownload(ctx context.Context, req *connect.Request[browserv1.CancelDownloadRequest]) (*connect.Response[browserv1.CancelDownloadResponse], error) {
	m := req.Msg
	err := s.on(ctx, "CancelDownload", req.Header(), m.PageId, func(_ context.Context, p *Page) error {
		if d := p.keptDownload(m.Id); d != nil {
			return d.Cancel()
		}
		return nil
	})
	return reply(s, &browserv1.CancelDownloadResponse{}, err)
}

// keepDownload keeps d, a download under way the parent is told of, for
// CancelDownload, and is the id it goes by.
func (p *Page) keepDownload(d *Download) uint64 {
	p.dlMu.Lock()
	defer p.dlMu.Unlock()
	p.dlNext++
	if p.dlKept == nil {
		p.dlKept = map[uint64]*Download{}
	}
	p.dlKept[p.dlNext] = d
	return p.dlNext
}

func (p *Page) keptDownload(id uint64) *Download {
	p.dlMu.Lock()
	defer p.dlMu.Unlock()
	return p.dlKept[id]
}

func (p *Page) dropDownload(id uint64) {
	p.dlMu.Lock()
	defer p.dlMu.Unlock()
	delete(p.dlKept, id)
}

// downloaded tells the page's watchers of the download from u, named
// name, of body as it is read, which stop, if set, stops; it ends with
// what was read once body is, and closes body.
func (p *Page) downloaded(u, name string, body io.ReadCloser, stop func()) {
	if !p.downloads.active() {
		body.Close()
		if stop != nil {
			stop()
		}
		return
	}
	d := newDownload(p, u, name, stop)
	p.downloads.tell(d)
	panics.Go(func() {
		b, err := io.ReadAll(body)
		body.Close()
		d.end(b, err)
	}, func(err error) { d.end(nil, err) })
}

// downloadsDir is the directory the context's downloads are saved in,
// made the first time one is.
func (c *Context) downloadsDir() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "", ErrClosed
	}
	if c.downloads == "" {
		dir, err := os.MkdirTemp("", "avrid-downloads-")
		if err != nil {
			return "", err
		}
		c.downloads = dir
	}
	return c.downloads, nil
}

// isDownload reports whether Chrome downloads a document answered with
// header h and body, rather than show it: one whose Content-Disposition
// is an attachment, or whose type it does not show.
func isDownload(h http.Header, body []byte) bool {
	if attachment, _ := disposition(h.Get("Content-Disposition")); attachment {
		return true
	}
	return !shows(mimeEssence(h.Get("Content-Type")), body)
}

// mimeEssence is MIME type t less its parameters, in lower case.
func mimeEssence(t string) string {
	t, _, _ = strings.Cut(t, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

// shows reports whether Chrome shows a document of MIME type t, sniffing
// body for one with none, as Blink's MIMETypeRegistry and Chrome's
// mime_util have them.
func shows(t string, body []byte) bool {
	if t == "" {
		t = mimeEssence(http.DetectContentType(body))
	}
	switch {
	case strings.HasPrefix(t, "text/"):
		return !textNotShown[t]
	case strings.HasPrefix(t, "image/"):
		return imagesShown[t]
	case strings.HasSuffix(t, "+xml"), strings.HasSuffix(t, "+json"):
		return true
	}
	return otherShown[t]
}

// textNotShown are the text types Chrome downloads (kUnsupportedTextTypes
// in mime_util.cc).
var textNotShown = map[string]bool{
	"text/calendar": true, "text/x-calendar": true, "text/x-vcalendar": true, "text/vcalendar": true, "text/vcard": true,
	"text/x-vcard": true, "text/directory": true, "text/ldif": true, "text/qif": true, "text/x-qif": true, "text/x-csv": true,
	"text/x-vcf": true, "text/rtf": true, "text/comma-separated-values": true, "text/csv": true,
	"text/tab-separated-values": true, "text/tsv": true, "text/ofx": true, "text/vnd.sun.j2me.app-descriptor": true,
}

var imagesShown = map[string]bool{
	"image/png": true, "image/apng": true, "image/x-png": true, "image/jpeg": true, "image/jpg": true, "image/pjpeg": true,
	"image/gif": true, "image/webp": true, "image/avif": true, "image/bmp": true, "image/x-ms-bmp": true,
	"image/vnd.microsoft.icon": true, "image/x-icon": true, "image/x-xbitmap": true, "image/svg+xml": true,
}

var otherShown = map[string]bool{
	"application/json": true, "application/xml": true, "application/xhtml+xml": true, "application/javascript": true,
	"application/ecmascript": true, "application/x-javascript": true, "application/pdf": true,
	"multipart/x-mixed-replace": true, "multipart/related": true, "message/rfc822": true,
	"video/mp4": true, "video/webm": true, "video/ogg": true, "video/x-m4v": true, "audio/mp4": true, "audio/x-m4a": true,
	"audio/mpeg": true, "audio/mp3": true, "audio/ogg": true, "audio/webm": true, "audio/wav": true, "audio/x-wav": true,
	"audio/flac": true, "audio/aac": true, "application/ogg": true,
}

// downloadName is the name Chrome suggests for a download answered with
// Content-Disposition cd, of MIME type typ, from u, which a link's
// download attribute named suggested: net::GenerateFileName.
func downloadName(cd, suggested, u, typ string) string {
	_, name := disposition(cd)
	if name == "" {
		name = suggested
	}
	if name == "" {
		name = urlName(u)
	}
	// SanitizeGeneratedFileName.
	name = strings.Trim(name, ".")
	name = strings.NewReplacer("/", "_", `\`, "_").Replace(name)
	if name == "" {
		name = "download"
	}
	name = legalName(name)
	if ext := extensions[mimeEssence(typ)]; ext != "" && !strings.Contains(name, ".") {
		name += "." + ext
	}
	return name
}

// legalName is name with the characters no file name takes replaced by
// "_", and the whitespace, dots and tildes at its ends, as
// base::i18n::ReplaceIllegalCharactersInPath has it.
func legalName(name string) string {
	rs := []rune(name)
	for i, r := range rs {
		switch {
		case strings.ContainsRune(`"*/:<>?\|`, r), unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r):
			rs[i] = '_'
		case (i == 0 || i == len(rs)-1) && (unicode.IsSpace(r) || r == '.' || r == '~'):
			rs[i] = '_'
		}
	}
	return string(rs)
}

// extensions are the extensions Chrome on Linux gives a download of each
// MIME type whose name has none.
var extensions = map[string]string{
	"text/plain": "txt", "text/html": "html", "text/css": "css", "text/javascript": "js", "text/csv": "csv",
	"text/xml": "xml", "text/calendar": "ics", "application/json": "json", "application/pdf": "pdf",
	"application/zip": "zip", "application/gzip": "gz", "image/png": "png", "image/jpeg": "jpeg", "image/gif": "gif",
	"image/webp": "webp", "image/avif": "avif", "audio/mpeg": "mp3", "video/mp4": "mp4",
}

// urlName is the file name u gives: the last segment of its path,
// percent-decoded, none for a data: URL or one of only dots.
func urlName(u string) string {
	if len(u) >= 5 && strings.EqualFold(u[:5], "data:") {
		return ""
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	seg := u[strings.LastIndexByte(u, '/')+1:]
	if v, err := url.PathUnescape(seg); err == nil {
		seg = v
	}
	seg = strings.TrimSpace(latin1(seg))
	if strings.Trim(seg, ".") == "" {
		return ""
	}
	return seg
}

// latin1 is s if UTF-8, else s read as ISO-8859-1.
func latin1(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return fromLatin1(s)
}

// fromLatin1 is s read as ISO-8859-1.
func fromLatin1(s string) string {
	rs := make([]rune, len(s))
	for i := range len(s) {
		rs[i] = rune(s[i])
	}
	return string(rs)
}

// disposition is what Content-Disposition header v says: whether it is
// an attachment, which any type but inline is, and the file name it
// gives, filename* (RFC 5987) before filename, as
// net::HttpContentDisposition reads it.
func disposition(v string) (attachment bool, name string) {
	params := splitParams(v)
	if len(params) == 0 {
		return false, ""
	}
	if t := strings.TrimSpace(params[0]); t != "" && !strings.ContainsAny(t, "=\"") {
		attachment = !strings.EqualFold(t, "inline")
		params = params[1:]
	}
	var plain, ext string
	for _, p := range params {
		k, val, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		k, val = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(val)
		switch {
		case k == "filename" && plain == "":
			plain = decodeFilename(unquoteParam(val))
		case k == "filename*" && ext == "":
			ext = decodeExtValue(val)
		}
	}
	if ext != "" {
		return attachment, ext
	}
	return attachment, plain
}

// splitParams splits v at the semicolons outside quoted strings.
func splitParams(v string) []string {
	var out []string
	start, quoted := 0, false
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\':
			if quoted {
				i++
			}
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				out = append(out, v[start:i])
				start = i + 1
			}
		}
	}
	if s := v[start:]; strings.TrimSpace(s) != "" || len(out) > 0 {
		out = append(out, s)
	}
	return out
}

// unquoteParam is parameter value v less its quotes and backslash
// escapes, if quoted.
func unquoteParam(v string) string {
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		return v
	}
	var b strings.Builder
	for i := 1; i < len(v)-1; i++ {
		if v[i] == '\\' && i+1 < len(v)-1 {
			i++
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

// decodeFilename is a filename parameter's value decoded: RFC 2047
// encoded words, else percent-encoded UTF-8, else the bytes as UTF-8 or
// ISO-8859-1.
func decodeFilename(v string) string {
	if strings.Contains(v, "=?") {
		if s, err := new(mime.WordDecoder).DecodeHeader(v); err == nil {
			return s
		}
	}
	if strings.Contains(v, "%") {
		if s, err := url.PathUnescape(v); err == nil && utf8.ValidString(s) {
			return s
		}
	}
	return latin1(v)
}

// decodeExtValue is an RFC 5987 ext-value decoded, charset'language'
// then percent-encoded bytes, or "" if it is not one.
func decodeExtValue(v string) string {
	charset, rest, ok := strings.Cut(v, "'")
	if !ok {
		return ""
	}
	_, enc, ok := strings.Cut(rest, "'")
	if !ok || strings.ContainsAny(enc, "\"' ") {
		return ""
	}
	s, err := url.PathUnescape(enc)
	if err != nil {
		return ""
	}
	switch strings.ToLower(charset) {
	case "utf-8":
		if !utf8.ValidString(s) {
			return ""
		}
		return s
	case "iso-8859-1":
		return fromLatin1(s)
	}
	return ""
}
