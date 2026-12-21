package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestOpaqueOriginChrome reads what a data: URL frame and the page shown
// for a document that failed to load, both of an opaque origin, have of
// their URL, origin, cookies and storage, as Chrome 143 has them
// (zz_loc/opaque-origin.mjs).
func TestOpaqueOriginChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/close") {
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				c.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/b" {
			w.Write([]byte(`<title>ok</title><iframe name=d src="data:text/html;charset=utf-8,<title>t%C3%A9</title><script>parent.postMessage(document.title + ' ' + document.characterSet + ' ' + document.contentType + ' ' + document.referrer, '*')</script>"></iframe><script>onmessage = e => { window.got = e.data + ' origin=' + e.origin }</script>`))
			return
		}
		w.Write([]byte(`<title>ok</title><iframe name=d src="data:text/html,<p>d"></iframe>`))
	}))
	defer srv.Close()
	const probe = `(() => { const o = [];
 const t = (n, f) => { try { const v = f(); o.push(n + ' = ' + (typeof v === 'object' && v !== null ? Object.prototype.toString.call(v) : String(v))); } catch (e) { o.push(n + ' ! ' + e.name + ': ' + e.message); } };
 t('origin', () => origin); t('location.origin', () => location.origin); t('href', () => location.href); t('URL', () => document.URL); t('domain', () => document.domain);
 t('cookie', () => document.cookie); t('setcookie', () => { document.cookie = 'a=1'; return 'ok'; });
 t('localStorage', () => localStorage); t('sessionStorage', () => sessionStorage);
 t('indexedDB.open', () => indexedDB.open('x')); t('caches', () => typeof caches);
 t('referrer', () => document.referrer); t('isSecureContext', () => isSecureContext); t('title', () => document.title);
 t('history.length', () => history.length); t('navigation.entries', () => navigation.entries().length);
 t('baseURI', () => document.baseURI);
 return o.join('\n'); })()`
	p := newAutomatedOn(t, ContextOptions{}, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out []string
	str := func(v json.RawMessage, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return "(" + string(v) + ")"
		}
		return s
	}
	if _, err := p.Goto(ctx, srv.URL+"/a", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	out = append(out, "== data frame", str(p.Frame(FrameOptions{Name: "d"}).Evaluate(ctx, probe, nil)))
	if _, err := p.Goto(ctx, srv.URL+"/close1", GotoOptions{}); err == nil {
		t.Fatal("the page with no response loaded")
	}
	out = append(out, "== error page", str(p.Evaluate(ctx, probe, nil)))
	u, err := p.URL(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, "page url "+u)
	// A data: frame is fetched with no request, and its document, decoded
	// by its charset, is of another origin (zz_loc/opaque-origin-frame.mjs).
	var requests []string
	p.OnRequest(func(r *Request) { requests = append(requests, "request "+r.URL) })
	if _, err := p.Goto(ctx, srv.URL+"/b", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.WaitForFunction(ctx, "window.got !== undefined", nil); err != nil {
		t.Fatal(err)
	}
	fs, err := p.Frames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	line := "frames"
	for _, f := range fs {
		line += " " + f.Name + ":" + f.URL[:min(25, len(f.URL))]
	}
	out = append(out, requests...)
	out = append(out, line,
		"got "+str(p.Evaluate(ctx, "window.got", nil)),
		"entries "+str(p.Evaluate(ctx, "performance.getEntriesByType('resource').map(e => e.name.slice(0, 25) + ' ' + e.initiatorType).join(',')", nil)),
		"contentDocument "+str(p.Evaluate(ctx, "String(document.querySelector('iframe').contentDocument)", nil)))
	got := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).ReplaceAllString(strings.Join(out, "\n"), "BASE")
	want := `== data frame
origin = null
location.origin = null
href = data:text/html,<p>d
URL = data:text/html,<p>d
domain = 
cookie ! SecurityError: Failed to read the 'cookie' property from 'Document': Cookies are disabled inside 'data:' URLs.
setcookie ! SecurityError: Failed to set the 'cookie' property on 'Document': Cookies are disabled inside 'data:' URLs.
localStorage ! SecurityError: Failed to read the 'localStorage' property from 'Window': Storage is disabled inside 'data:' URLs.
sessionStorage ! SecurityError: Failed to read the 'sessionStorage' property from 'Window': Storage is disabled inside 'data:' URLs.
indexedDB.open ! SecurityError: Failed to execute 'open' on 'IDBFactory': access to the Indexed Database API is denied in this context.
caches = undefined
referrer = BASE/
isSecureContext = false
title = 
history.length = 2
navigation.entries = 0
baseURI = data:text/html,<p>d
== error page
origin = null
location.origin = null
href = chrome-error://chromewebdata/
URL = chrome-error://chromewebdata/
domain = 
cookie ! SecurityError: Failed to read the 'cookie' property from 'Document': Access is denied for this document.
setcookie ! SecurityError: Failed to set the 'cookie' property on 'Document': Access is denied for this document.
localStorage ! SecurityError: Failed to read the 'localStorage' property from 'Window': Access is denied for this document.
sessionStorage ! SecurityError: Failed to read the 'sessionStorage' property from 'Window': Access is denied for this document.
indexedDB.open ! SecurityError: Failed to execute 'open' on 'IDBFactory': access to the Indexed Database API is denied in this context.
caches = undefined
referrer = 
isSecureContext = false
title = 127.0.0.1
history.length = 3
navigation.entries = 0
baseURI = chrome-error://chromewebdata/
page url chrome-error://chromewebdata/
request BASE/b
frames :BASE/b d:data:text/html;charset=ut
got té UTF-8 text/html BASE/ origin=null
entries BASE/fa other
contentDocument null`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
