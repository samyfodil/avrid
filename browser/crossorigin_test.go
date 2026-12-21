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

// TestCrossOriginWindowChrome reads what a page may of the window of its
// frame of another origin, and what it may not, as Chrome 143 has it
// (zz_loc/cross-origin-window.mjs).
func TestCrossOriginWindowChrome(t *testing.T) {
	var other string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/" {
			w.Write([]byte(`<iframe name=x src="` + other + `/child"></iframe>`))
			return
		}
		w.Write([]byte(`<iframe name=inner></iframe><p>child`))
	}))
	defer srv.Close()
	other = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	p := newAutomatedOn(t, ContextOptions{}, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.WaitForFunction(ctx, "frames[0] && frames[0].length === 1", nil); err != nil {
		t.Fatal(err)
	}
	v, err := p.Evaluate(ctx, `(() => {
  const w = frames[0], o = [];
  const t = (n, f) => { try { const v = f(); o.push(n + ' = ' + (typeof v === 'function' ? 'function' : typeof v === 'object' && v !== null ? Object.prototype.toString.call(v) : String(v))); } catch (e) { o.push(n + ' ! ' + e.name + ': ' + e.message); } };
  for (const k of ['document', 'name', 'origin', 'localStorage', 'foo', 'inner', '0', 'length', 'closed', 'window', 'self', 'frames', 'top', 'parent', 'opener', 'location', 'postMessage', 'focus', 'blur', 'close', 'then', 'alert'])
    t('w.' + k, () => w[k]);
  t('w.location.href', () => w.location.href);
  t('w.location.toString', () => w.location.toString());
  t('String(w.location)', () => String(w.location));
  t('w.location.replace', () => w.location.replace);
  t('w.location.reload', () => w.location.reload);
  t('w.location.host', () => w.location.host);
  t('set w.name', () => { w.name = 'z'; return 'ok'; });
  t('set w.foo', () => { w.foo = 1; return 'ok'; });
  t('w.toString', () => String(w));
  t('Object.keys(w)', () => Object.keys(w).join(','));
  t('Object.keys(w.location)', () => Object.keys(w.location).join(','));
  t('Object.getOwnPropertyNames(w)', () => Object.getOwnPropertyNames(w).join(','));
  t('Object.getOwnPropertyNames(w.location)', () => Object.getOwnPropertyNames(w.location).join(','));
  t('"document" in w', () => 'document' in w);
  t('"inner" in w', () => 'inner' in w);
  t('Object.getPrototypeOf(w)', () => Object.getPrototypeOf(w));
  t('Object.prototype.toString.call(w)', () => Object.prototype.toString.call(w));
  t('typeof w', () => typeof w);
  t('w === frames[0]', () => w === frames[0]);
  t('w.location === w.location', () => w.location === w.location);
  t('w[0] === w.inner', () => w[0] === w.inner);
  t('defineProperty', () => { Object.defineProperty(w, 'q', { value: 1 }); return 'ok'; });
  t('delete w.name', () => delete w.name);
  t('iframe.contentDocument', () => document.querySelector('iframe').contentDocument);
  t('iframe.contentWindow === w', () => document.querySelector('iframe').contentWindow === w);
  return o.join('\n');
})()`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal(v, &got); err != nil {
		t.Fatal(err)
	}
	got = strings.ReplaceAll(strings.ReplaceAll(got, srv.URL, "BASE"), other, "OTHER")
	want := `w.document ! SecurityError: Failed to read a named property 'document' from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.name ! SecurityError: Failed to read a named property 'name' from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.origin ! SecurityError: Failed to read a named property 'origin' from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.localStorage ! SecurityError: Failed to read a named property 'localStorage' from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.foo ! SecurityError: Failed to read a named property 'foo' from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.inner = [object Object]
w.0 = [object Object]
w.length = 1
w.closed = false
w.window = [object Object]
w.self = [object Object]
w.frames = [object Object]
w.top = [object Window]
w.parent = [object Window]
w.opener = null
w.location = [object Object]
w.postMessage = function
w.focus = function
w.blur = function
w.close = function
w.then = undefined
w.alert ! SecurityError: Failed to read a named property 'alert' from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.location.href ! SecurityError: Failed to read a named property 'href' from 'Location': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.location.toString ! SecurityError: Failed to read a named property 'toString' from 'Location': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
String(w.location) ! SecurityError: Failed to read a named property from 'Location': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.location.replace = function
w.location.reload ! SecurityError: Failed to read a named property 'reload' from 'Location': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.location.host ! SecurityError: Failed to read a named property 'host' from 'Location': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
set w.name ! SecurityError: Failed to set a named property 'name' on 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
set w.foo ! SecurityError: Failed to set a named property 'foo' on 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
w.toString ! SecurityError: Failed to read a named property from 'Window': Blocked a frame with origin "BASE" from accessing a cross-origin frame.
Object.keys(w) = 0
Object.keys(w.location) = 
Object.getOwnPropertyNames(w) = 0,window,self,location,closed,frames,length,top,opener,parent,blur,close,focus,postMessage,then
Object.getOwnPropertyNames(w.location) = href,replace,then
"document" in w ! SecurityError: Blocked a frame with origin "BASE" from accessing a cross-origin frame.
"inner" in w ! SecurityError: Blocked a frame with origin "BASE" from accessing a cross-origin frame.
Object.getPrototypeOf(w) = null
Object.prototype.toString.call(w) = [object Object]
typeof w = object
w === frames[0] = true
w.location === w.location = true
w[0] === w.inner = true
defineProperty ! SecurityError: Blocked a frame with origin "BASE" from accessing a cross-origin frame.
delete w.name ! SecurityError: Blocked a frame with origin "BASE" from accessing a cross-origin frame.
iframe.contentDocument = null
iframe.contentWindow === w = true`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
