package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestSameOriginFrameChrome reads a frame's window and document of the
// page's origin, its scripts' globals and its parent's, as Chrome 143 has
// a page do (zz_loc/same-origin-frame.mjs), but for moving nodes between
// the two documents.
func TestSameOriginFrameChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/" {
			w.Write([]byte(`<title>top</title><script>var topVar = 1; function topFn(x) { return "top got " + x; }</script><iframe id=f name=x src="/child?a=1#h"></iframe>`))
			return
		}
		w.Write([]byte(`<title>child</title><p id=p>child text</p><iframe name=inner></iframe><script>var childVar = 2; function childFn(x) { return "child got " + x; } window.seenParent = String(parent.topVar) + " " + parent.document.title + " " + parent.topFn("c");</script>`))
	}))
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{}, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.WaitForFunction(ctx, "frames[0] && frames[0].document && frames[0].document.readyState === 'complete'", nil); err != nil {
		t.Fatal(err)
	}
	v, err := p.Evaluate(ctx, `(() => {
  const w = frames[0], f = document.getElementById('f'), o = [];
  const t = (n, fn) => { try { const v = fn(); o.push(n + ' = ' + (typeof v === 'function' ? 'function' : typeof v === 'object' && v !== null ? Object.prototype.toString.call(v) : String(v))); } catch (e) { o.push(n + ' ! ' + e.name + ': ' + e.message); } };
  t('w === f.contentWindow', () => w === f.contentWindow);
  t('contentDocument === w.document', () => f.contentDocument === w.document);
  t('title', () => w.document.title);
  t('text', () => w.document.getElementById('p').textContent);
  t('href', () => w.location.href);
  t('hash', () => w.location.hash);
  t('search', () => w.location.search);
  t('origin', () => w.origin);
  t('name', () => w.name);
  t('childVar', () => w.childVar);
  t('childFn', () => w.childFn('t'));
  t('seenParent', () => w.seenParent);
  t('w.parent === window', () => w.parent === window);
  t('w.top === window', () => w.top === window);
  t('w.frameElement === f', () => w.frameElement === f);
  t('w.inner', () => w.inner);
  t('w.inner.parent === w', () => w.inner.parent === w);
  t('w.length', () => w.length);
  t('instanceof', () => w.document.body instanceof HTMLElement);
  t('w.HTMLElement === HTMLElement', () => w.HTMLElement === HTMLElement);
  t('node ownerDocument', () => w.document.getElementById('p').ownerDocument === w.document);
  t('toString', () => Object.prototype.toString.call(w));
  t('w.localStorage', () => w.localStorage === localStorage);
  t('set var', () => { w.childVar = 5; return w.eval('childVar'); });
  t('postMessage source', () => typeof w.postMessage);
  t('getComputedStyle', () => w.getComputedStyle(w.document.body).display);
  t('w.document.defaultView === w', () => w.document.defaultView === w);
  return o.join('\n');
})()`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal(v, &got); err != nil {
		t.Fatal(err)
	}
	got = strings.ReplaceAll(got, srv.URL, "BASE")
	want := `w === f.contentWindow = true
contentDocument === w.document = true
title = child
text = child text
href = BASE/child?a=1#h
hash = #h
search = ?a=1
origin = BASE
name = x
childVar = 2
childFn = child got t
seenParent = 1 top top got c
w.parent === window = true
w.top === window = true
w.frameElement === f = true
w.inner = [object Window]
w.inner.parent === w = true
w.length = 1
instanceof = false
w.HTMLElement === HTMLElement = false
node ownerDocument = true
toString = [object Window]
w.localStorage = false
set var = 5
postMessage source = function
getComputedStyle = block
w.document.defaultView === w = true`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
