package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// downloadServer answers the requests of testdata/download/download.html,
// as zz_loc/wf-2026-12-12/download/record.mjs answers Chrome's.
func downloadServer(page []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		send := func(typ, cd, body string) {
			if typ != "" {
				w.Header().Set("Content-Type", typ)
			}
			if cd != "" {
				w.Header().Set("Content-Disposition", cd)
			}
			w.Write([]byte(body))
		}
		switch r.URL.Path {
		case "/":
			send("text/html", "", string(page))
		case "/file.txt":
			send("text/plain", "", "file body")
		case "/attach":
			send("text/csv", `attachment; filename="report.csv"`, "a,b\n1,2\n")
		case "/star":
			send("text/plain", `attachment; filename="fallback.txt"; filename*=UTF-8''na%C3%AFve%20%E2%82%AC.txt`, "star")
		case "/dir/octet.bin":
			send("application/octet-stream", "", "octet")
		case "/x.zip":
			send("application/zip", "", "PK")
		case "/inline":
			send("text/plain", `inline; filename="shown.txt"`, "inline body")
		case "/redir":
			http.Redirect(w, r, "/attach", http.StatusFound)
		case "/bare":
			send("text/plain", "attachment", "bare")
		case "/unquoted":
			send("text/plain", "attachment; filename=unquoted.txt", "unq")
		case "/pct":
			send("text/plain", `attachment; filename="caf%C3%A9.txt"`, "pct")
		case "/slash":
			send("text/plain", `attachment; filename="../evil/x.txt"`, "slash")
		case "/dirslash/":
			send("text/plain", "attachment", "dirslash")
		case "/j.json":
			send("application/json", "", `{"a":1}`)
		case "/noext":
			send("text/plain", "", "noext")
		default:
			http.NotFound(w, r)
		}
	}
}

// TestDownloadChrome follows links with download attributes, to the
// server and to blob: and data: URLs, links and navigations answered with
// attachments and types Chrome does not show, and Goto to them, and
// compares the downloads, the names suggested for them, the bytes saved
// and the page after with Chrome's through Playwright
// (zz_loc/wf-2026-12-12/download/record.mjs).
func TestDownloadChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/download/download.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/download/download.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(downloadServer(src))
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	var mu sync.Mutex
	var got []*Download
	if err := p.OnDownload(func(d *Download) {
		mu.Lock()
		got = append(got, d)
		mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	took := func() []*Download {
		mu.Lock()
		defer mu.Unlock()
		ds := got
		got = nil
		return ds
	}
	uuid := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	var out []string
	note := func(s string) {
		out = append(out, uuid.ReplaceAllString(strings.ReplaceAll(s, srv.URL, "BASE"), "UUID"))
	}
	describe := func(d *Download) {
		bytes := "null"
		if at, err := d.Path(); err == nil {
			b, err := os.ReadFile(at)
			if err != nil {
				t.Fatal(err)
			}
			q := jsonText(string(b))
			bytes = q
		}
		failure := "null"
		if err := d.Failure(); err != nil {
			failure = err.Error()
		}
		name, _ := json.Marshal(d.SuggestedFilename())
		note(fmt.Sprintf("  download url=%s name=%s failure=%s bytes=%s page=%v", d.URL(), name, failure, bytes, d.Page() == p))
	}
	start := func() {
		t.Helper()
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		took()
	}
	// settle waits for a download, or for the page to go elsewhere, with
	// a margin well clear of the local server's answer.
	settle := func() []*Download {
		var ds []*Download
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if ds = append(ds, took()...); len(ds) > 0 || eval(t, p, "location.href") != `"`+srv.URL+`/"` {
				break
			}
		}
		if _, err := p.WaitForFunction(ctx, "() => document.readyState === 'complete'", nil); err != nil {
			t.Fatal(err)
		}
		return append(ds, took()...)
	}
	after := func() {
		note("  after " + eval(t, p, "[location.href, document.title, history.length, document.body ? document.body.innerText.slice(0, 20) : '']"))
	}
	for _, id := range []string{"attr", "named", "attach", "star", "octet", "zip", "inline", "redir", "bare", "unquoted", "pct", "slash", "dirslash",
		"attrattach", "data", "dataun", "datahtml", "blob", "blobun", "blobbin", "json", "q", "noext", "empty", "dl1"} {
		start()
		note("-- click " + id)
		if err := p.Locator("#" + id).Click(ctx); err != nil {
			t.Fatal(err)
		}
		for _, d := range settle() {
			describe(d)
		}
		after()
	}
	for _, to := range []string{"/attach", "/dir/octet.bin", "/star"} {
		start()
		note("-- location " + to)
		eval(t, p, "location.href = '"+to+"'")
		for _, d := range settle() {
			describe(d)
		}
		after()
	}
	for _, to := range []string{"/attach", "/redir", "/dir/octet.bin"} {
		start()
		note("-- goto " + to)
		if _, err := p.Goto(ctx, srv.URL+to, GotoOptions{}); errors.Is(err, ErrDownloadStarting) {
			note("  goto error Download is starting")
		} else {
			note(fmt.Sprintf("  goto %v", err))
		}
		for _, d := range settle() {
			describe(d)
		}
		after()
	}

	start()
	note("-- expect saveAs delete")
	if err := p.OnDownload(nil); err != nil {
		t.Fatal(err)
	}
	d, err := p.ExpectDownload(ctx, func() error { return p.Locator("#attach").Click(ctx) })
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "sub", "saved.csv")
	if err := d.SaveAs(to); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(to)
	if err != nil {
		t.Fatal(err)
	}
	q := jsonText(string(saved))
	note("  saved " + q)
	at, err := d.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(); err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(at)
	_, pathErr := d.Path()
	saveErr := d.SaveAs(filepath.Join(t.TempDir(), "again.csv"))
	note(fmt.Sprintf("  deleted exists=%v path=%s saveAs=%s", statErr == nil, errWord(pathErr), errWord(saveErr)))

	note("-- refuse downloads")
	r := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600, RefuseDownloads: true}, srv)
	if _, err := r.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	d, err = r.ExpectDownload(ctx, func() error { return r.Locator("#attach").Click(ctx) })
	if err != nil {
		t.Fatal(err)
	}
	_, pathErr = d.Path()
	saveErr = d.SaveAs(filepath.Join(t.TempDir(), "x"))
	note(fmt.Sprintf("  name=%s failure=%v path=%s saveAs=%s", d.SuggestedFilename(), d.Failure() != nil, errWord(pathErr), errWord(saveErr)))

	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), out)
}

// errWord is "err" for an error, "ok" for none.
func errWord(err error) string {
	if err != nil {
		return "err"
	}
	return "ok"
}

// TestDownloadName checks the names suggested for downloads against
// Chrome's (zz_loc/wf-2026-12-12/download/record2.mjs).
func TestDownloadName(t *testing.T) {
	for _, c := range []struct{ cd, suggested, url, typ, want string }{
		{"", "", "blob:http://h/0b1c", "text/html", "0b1c.html"},
		{"", "", "blob:http://h/0b1c", "image/jpeg", "0b1c.jpeg"},
		{"", "", "blob:http://h/0b1c", "application/xml", "0b1c"},
		{"", "", "blob:http://h/0b1c", "text/markdown", "0b1c"},
		{"", "", "blob:http://h/0b1c", "TEXT/PLAIN; charset=utf-8", "0b1c.txt"},
		{"", "a:b*c?.txt", "blob:http://h/0b1c", "text/plain", "a_b_c_.txt"},
		{"", "  spaced.txt  ", "blob:http://h/0b1c", "text/plain", "_ spaced.txt _"},
		{"", "~tilde.txt", "blob:http://h/0b1c", "text/plain", "_tilde.txt"},
		{"", "trail.txt.", "blob:http://h/0b1c", "text/plain", "trail.txt"},
		{"", "tab\tname.txt", "blob:http://h/0b1c", "text/plain", "tab_name.txt"},
		{"", `quote"q.txt`, "blob:http://h/0b1c", "text/plain", "quote_q.txt"},
		{"", "..", "blob:http://h/0b1c", "text/plain", "download.txt"},
		{"", "x.", "blob:http://h/0b1c", "text/plain", "x.txt"},
		{"", "pipe|lt<gt>.txt", "blob:http://h/0b1c", "text/plain", "pipe_lt_gt_.txt"},
		{`ATTACHMENT; filename="up.txt"`, "", "http://h/cd", "text/plain", "up.txt"},
		{`foo; filename="unknowntype.txt"`, "", "http://h/cd", "text/plain", "unknowntype.txt"},
		{`attachment; name="byname.txt"`, "", "http://h/cd", "text/plain", "cd.txt"},
		{`attachment; filename*=iso-8859-1'en'%A3%20rates.txt`, "", "http://h/cd", "text/plain", "£ rates.txt"},
		{`attachment; filename*="UTF-8''quoted.txt"`, "", "http://h/cd", "text/plain", "cd.txt"},
		{`attachment; filename="=?UTF-8?B?w6l0w6kudHh0?="`, "", "http://h/cd", "text/plain", "été.txt"},
		{`attachment; filename="esc\"aped.txt"`, "", "http://h/cd", "text/plain", "esc_aped.txt"},
		{`attachment; filename=""`, "", "http://h/cd", "text/plain", "cd.txt"},
		{`attachment; filename*=UTF-8''%E2%82%AC.txt; filename="later.txt"`, "", "http://h/cd", "text/plain", "€.txt"},
		{"", "", "http://h/t", "text/calendar", "t.ics"},
		{"", "", "http://h/t", "text/vcard", "t"},
	} {
		if got := downloadName(c.cd, c.suggested, c.url, c.typ); got != c.want {
			t.Errorf("downloadName(%q, %q, %q, %q) = %q, want %q", c.cd, c.suggested, c.url, c.typ, got, c.want)
		}
	}
	for _, c := range []struct {
		cd, typ  string
		body     string
		download bool
	}{
		{"inline", "text/plain", "x", false},
		{`filename="notype.txt"`, "text/plain", "x", false},
		{"", "application/pdf", "x", false},
		{"", "video/mp4", "x", false},
		{"", "image/png", "x", false},
		{"", "application/javascript", "x", false},
		{"", "text/csv", "x", true},
		{"", "application/xml", "x", false},
		{"", "application/x-foo", "x", true},
		{"", "text/calendar", "x", true},
		{"", "", "\x00\x01body", true},
		{"", "application/xhtml+xml", "x", false},
		{"", "application/ld+json", "x", false},
		{"", "text/vcard", "x", true},
		{"", "audio/mpeg", "x", false},
		{"", "image/x-foo", "x", true},
		{"", "text/x-foo", "x", false},
		{"", "application/rss+xml", "x", false},
		{"", "multipart/x-mixed-replace", "x", false},
	} {
		h := http.Header{}
		if c.cd != "" {
			h.Set("Content-Disposition", c.cd)
		}
		if c.typ != "" {
			h.Set("Content-Type", c.typ)
		}
		if got := isDownload(h, []byte(c.body)); got != c.download {
			t.Errorf("isDownload(%q, %q) = %v, want %v", c.cd, c.typ, got, c.download)
		}
	}
}

// jsonText is s as JSON.stringify writes it, < > and & as they are.
func jsonText(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// TestDownloadCancelChrome has a page download from a link and from a
// navigation answered with an attachment, each of a response that
// stalls, and from a link to one that ends: each is told of as its
// response starts, and Cancel stops those under way, as in Chrome 143
// driven by Playwright (zz_loc/download-cancel.mjs).
func TestDownloadCancelChrome(t *testing.T) {
	stall := make(chan struct{})
	defer close(stall)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<link rel=icon href="data:,"><a id=slow download href=/slow>slow</a><a id=att href=/att>att</a><a id=done download href=/done>done</a>`))
		case "/slow", "/att":
			if r.URL.Path == "/att" {
				w.Header().Set("Content-Disposition", `attachment; filename="a.bin"`)
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte(strings.Repeat("x", 4096)))
			w.(http.Flusher).Flush()
			select {
			case <-stall:
			case <-r.Context().Done():
			}
		default:
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("all"))
		}
	}))
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	var mu sync.Mutex
	var out []string
	note := func(s string) {
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	}
	p.OnRequestFailed(func(q *Request, err error) {
		note("failed " + strings.TrimPrefix(q.URL, srv.URL) + " " + err.Error())
	})
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"slow", "att", "done"} {
		d, err := p.ExpectDownload(ctx, func() error { return p.Locator("#" + id).Click(ctx) })
		if err != nil {
			t.Fatal(err)
		}
		note(id + " event name=" + d.SuggestedFilename())
		if id == "done" {
			// Playwright's cancel comes after the download of so little.
			d.Path()
		}
		if err := d.Cancel(); err != nil {
			t.Fatal(err)
		}
		failure := "null"
		if err := d.Failure(); err != nil {
			failure = err.Error()
		}
		note(id + " canceled failure=" + failure)
		_, perr := d.Path()
		serr := d.SaveAs(filepath.Join(t.TempDir(), "x"))
		note(fmt.Sprintf("%s path=%s saveAs=%s", id, errWord(perr), errWord(serr)))
		if err := d.Cancel(); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := `slow event name=slow
slow canceled failure=canceled
slow path=err saveAs=err
failed /att net::ERR_ABORTED
att event name=a.bin
att canceled failure=canceled
att path=err saveAs=err
done event name=done.txt
done canceled failure=null
done path=ok saveAs=ok`
	if g := strings.Join(out, "\n"); g != want {
		t.Errorf("got\n%s\nwant\n%s", g, want)
	}
}

// TestDownloadRequestsChrome checks what a page is told of the requests of
// its downloads, as Chrome 143 told Playwright: nothing of a link's, which
// its download manager makes and no route sees, and of a navigation that
// its response makes a download, by a header or by what it sniffs as, the
// request, which routes see, its response and its failure with
// ERR_ABORTED.
func TestDownloadRequestsChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<link rel=icon href="data:,"><a id=a href="/file.bin" download>x</a><a id=b href="/att">y</a><a id=c href="/nocto">z</a>`))
		case "/att":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", "attachment; filename=a.txt")
			w.Write([]byte("att"))
		case "/nocto":
			w.Header()["Content-Type"] = nil
			w.Write([]byte{0x50, 0x4b, 3, 4, 0, 0, 0, 0})
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("bin"))
		}
	}))
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	var mu sync.Mutex
	var out []string
	note := func(s string) {
		mu.Lock()
		out = append(out, s)
		mu.Unlock()
	}
	path := func(u string) string { return strings.TrimPrefix(u, srv.URL) }
	// A route's handler runs as the request event's listeners may, so
	// where its calls come among the events is not compared.
	var routed []string
	if err := p.Route(ctx, URLPattern{}, func(r *Route) {
		mu.Lock()
		routed = append(routed, path(r.Request().URL))
		mu.Unlock()
		r.Continue()
	}); err != nil {
		t.Fatal(err)
	}
	p.OnRequest(func(q *Request) { note(fmt.Sprintf("request %s nav=%v", path(q.URL), q.IsNavigation())) })
	p.OnRequestFailed(func(q *Request, err error) { note("failed " + path(q.URL) + " " + err.Error()) })
	p.OnRequestFinished(func(q *Request) { note("finished " + path(q.URL)) })
	p.OnResponse(func(r *Response) { note(fmt.Sprintf("response %s %d", path(r.URL), r.Status)) })
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		note("-- " + id)
		d, err := p.ExpectDownload(ctx, func() error { return p.Locator("#" + id).Click(ctx) })
		if err != nil {
			t.Fatal(err)
		}
		note("download " + path(d.URL()))
		if _, err := d.Path(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	mu.Lock()
	got := strings.Join(out, "\n") + "\nroutes " + strings.Join(routed, " ")
	mu.Unlock()
	want := `request / nav=true
response / 200
finished /
-- a
download /file.bin
-- b
request /att nav=true
response /att 200
failed /att net::ERR_ABORTED
download /att
-- c
request /nocto nav=true
response /nocto 200
failed /nocto net::ERR_ABORTED
download /nocto
routes / /att /nocto`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
