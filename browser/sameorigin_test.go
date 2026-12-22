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
// a page do (zz_loc/same-origin-frame.mjs).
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

// TestCrossDocumentNodesChrome moves and copies nodes between a page's
// document and that of a frame of its origin, and calls each realm's DOM
// methods on the other's nodes, as Chrome 143 does
// (zz_loc/cross-doc-nodes.mjs).
func TestCrossDocumentNodesChrome(t *testing.T) {
	frameProbe(t, `<title>top</title><p id=tp class=a>top <b>bold</b></p><input id=ti><iframe id=f src="/child"></iframe>`,
		`<title>child</title><p id=cp title=t>child <i>it</i></p><input id=ci><template id=tm><span>in template</span></template><div id=host></div><script>document.getElementById("host").attachShadow({mode:"open"}).innerHTML = "<em>shadow</em>"</script>`,
		`(() => {
  const w = frames[0], d = w.document, o = [];
  const t = (n, fn) => { try { const v = fn(); o.push(n + ' = ' + (typeof v === 'function' ? 'function' : typeof v === 'object' && v !== null ? Object.prototype.toString.call(v) : String(v))); } catch (e) { o.push(n + ' ! ' + e.name + ': ' + e.message); } };
  const cp = d.getElementById('cp'), ci = d.getElementById('ci'), tp = document.getElementById('tp');
  let clicks = '';
  cp.addEventListener('click', e => { clicks += 'cp:' + (e.currentTarget === cp) + ' '; });
  document.addEventListener('click', e => { clicks += 'doc:' + (e.target === cp) + ' '; });
  d.addEventListener('click', () => { clicks += 'framedoc '; });
  cp.expando = 'kept';
  ci.value = 'typed';
  t('getAttribute via page', () => Element.prototype.getAttribute.call(cp, 'title'));
  t('textContent via page', () => Object.getOwnPropertyDescriptor(Node.prototype, 'textContent').get.call(cp));
  t('contains via page', () => Node.prototype.contains.call(d.body, cp));
  t('page contains frame node', () => document.body.contains(cp));
  t('frame contains page node', () => d.body.contains(tp));
  t('compare', () => cp.compareDocumentPosition(tp) & 1);
  t('querySelector via page', () => Document.prototype.querySelector.call(d, 'i').textContent);
  t('isSameNode', () => document.body.isSameNode(d.body));
  t('page append', () => { document.body.appendChild(cp); return document.body.lastChild === cp; });
  t('ownerDocument', () => cp.ownerDocument === document);
  t('removed from frame', () => d.getElementById('cp'));
  t('found in page', () => document.getElementById('cp') === cp);
  t('page instanceof', () => cp instanceof HTMLParagraphElement);
  t('frame instanceof', () => cp instanceof w.HTMLParagraphElement);
  t('expando', () => cp.expando);
  t('child kept', () => cp.firstElementChild.tagName + ' ' + cp.textContent + ' ' + cp.getAttribute('title'));
  t('child owner', () => cp.firstElementChild.ownerDocument === document);
  t('click', () => { cp.click(); return clicks; });
  t('closest', () => cp.closest('body') === document.body);
  t('parentNode', () => cp.parentNode === document.body);
  t('input moved', () => { document.body.appendChild(ci); return ci.value + ' ' + (ci.ownerDocument === document); });
  t('frame append', () => { d.body.appendChild(tp); return d.body.lastChild === tp && tp.ownerDocument === d; });
  t('frame finds', () => d.getElementById('tp') === tp && document.getElementById('tp'));
  t('frame tp instanceof', () => (tp instanceof HTMLParagraphElement) + ' ' + (tp instanceof w.HTMLParagraphElement));
  t('frame tp html', () => tp.outerHTML);
  t('back again', () => { document.body.insertBefore(tp, document.body.firstChild); return document.body.firstChild === tp && tp.ownerDocument === document; });
  t('import', () => { const n = document.importNode(d.getElementById('host'), true); return [n.ownerDocument === document, n instanceof HTMLDivElement, n.shadowRoot, d.getElementById('host').isConnected].join(' '); });
  t('import template', () => { const n = document.importNode(d.getElementById('tm'), true); return n.content.firstChild.outerHTML; });
  t('adopt', () => { const h = d.getElementById('host'); const n = document.adoptNode(h); return [n === h, h.ownerDocument === document, h.parentNode, d.getElementById('host'), h.shadowRoot.innerHTML, h.shadowRoot.ownerDocument === document].join(' '); });
  t('adopt template', () => { const tm = d.getElementById('tm'); document.adoptNode(tm); return (tm.ownerDocument === document) + ' ' + tm.content.firstChild.outerHTML; });
  t('replaceChild', () => { const x = d.createElement('u'); x.textContent = 'u'; document.body.replaceChild(x, document.getElementById('ti')); return document.body.contains(x) + ' ' + x.ownerDocument.title; });
  t('append()', () => { const x = d.createElement('s'); const y = d.createTextNode('txt'); document.body.append(x, y); return (document.body.lastChild === y) + ' ' + (x.ownerDocument === document) + ' ' + (y.ownerDocument === document); });
  t('fragment', () => { const fr = d.createDocumentFragment(); fr.appendChild(d.createElement('q')); document.body.appendChild(fr); return document.body.lastChild.tagName + ' ' + fr.childNodes.length + ' ' + (fr.ownerDocument === d); });
  t('range insert', () => { const r = document.createRange(); r.selectNodeContents(document.body); r.collapse(false); const x = d.createElement('mark'); r.insertNode(x); return x.ownerDocument === document; });
  t('append document', () => { try { document.body.appendChild(d); } catch (e) { return e.name; } });
  t('append html', () => d.body.appendChild(document.documentElement.cloneNode()).tagName);
  t('page body', () => [...document.body.children].map(e => e.tagName).join(','));
  t('frame body', () => [...d.body.children].map(e => e.tagName).join(','));
  return o.join('\n');
})()`,
		`getAttribute via page = t
textContent via page = child it
contains via page = true
page contains frame node = false
frame contains page node = false
compare = 1
querySelector via page = it
isSameNode = false
page append = true
ownerDocument = true
removed from frame = null
found in page = true
page instanceof = false
frame instanceof = true
expando = kept
child kept = I child it t
child owner = true
click = cp:true doc:true 
closest = true
parentNode = true
input moved = typed true
frame append = true
frame finds = null
frame tp instanceof = true false
frame tp html = <p id="tp" class="a">top <b>bold</b></p>
back again = true
import = true true  true
import template = <span>in template</span>
adopt = true true   <em>shadow</em> true
adopt template = true <span>in template</span>
replaceChild = true top
append() = true true true
fragment = Q 0 true
range insert = true
append document = HierarchyRequestError
append html = HTML
page body = P,U,IFRAME,P,INPUT,S,Q,MARK
frame body = SCRIPT,HTML`)
}

// TestMoveCanvasTemplateChrome moves canvases with their contexts between
// a page's document and a frame's, and reads the documents that own
// templates' contents, as Chrome 143 does (zz_loc/move-canvas-template.mjs).
func TestMoveCanvasTemplateChrome(t *testing.T) {
	frameProbe(t, `<title>top</title><template id=t1><p id=in>x <b>y</b></p></template><template id=t2></template><canvas id=pc width=20 height=10></canvas><iframe id=f src="/child"></iframe>`,
		`<title>child</title><canvas id=cc width=20 height=10></canvas><template id=ft><i>z</i></template>`,
		`(() => {
  const w = frames[0], d = w.document, o = [];
  const t = (n, fn) => { try { const v = fn(); o.push(n + ' = ' + (typeof v === 'function' ? 'function' : typeof v === 'object' && v !== null ? Object.prototype.toString.call(v) : String(v))); } catch (e) { o.push(n + ' ! ' + e.name + ': ' + e.message); } };
  const px = (c, x, y) => Array.from(c.getContext('2d').getImageData(x, y, 1, 1).data).join(',');
  const cc = d.getElementById('cc'), ctx = cc.getContext('2d');
  ctx.fillStyle = 'rgb(255, 0, 0)';
  ctx.fillRect(0, 0, 20, 10);
  ctx.save();
  ctx.beginPath(); ctx.rect(0, 0, 10, 10); ctx.clip();
  ctx.fillStyle = 'rgb(0, 0, 255)';
  ctx.font = 'bold 12px serif';
  ctx.lineWidth = 3;
  ctx.translate(1, 0);
  t('frame canvas to page', () => { document.body.appendChild(cc); return cc.ownerDocument === document; });
  t('same context', () => cc.getContext('2d') === ctx);
  t('pixel kept', () => px(cc, 15, 5));
  t('state kept', () => [ctx.fillStyle, ctx.font, ctx.lineWidth, ctx.getTransform().e].join(' '));
  t('clip kept', () => { ctx.fillRect(-1, 0, 20, 10); return px(cc, 5, 5) + ' ' + px(cc, 15, 5); });
  t('restore', () => { ctx.restore(); ctx.fillRect(0, 0, 20, 10); return [ctx.fillStyle, ctx.font, ctx.lineWidth, px(cc, 15, 5)].join(' '); });
  t('toDataURL', () => cc.toDataURL().length > 50);
  const pc = document.getElementById('pc'), pctx = pc.getContext('2d');
  pctx.fillStyle = '#00ff00'; pctx.fillRect(0, 0, 5, 5);
  t('page canvas to frame', () => { d.body.appendChild(pc); return [pc.getContext('2d') === pctx, px(pc, 2, 2), px(pc, 8, 8), pctx.fillStyle].join(' '); });
  const t1 = document.getElementById('t1'), t2 = document.getElementById('t2');
  const inert = t1.content.ownerDocument;
  t('inert not document', () => inert !== document);
  t('inert shared', () => t2.content.ownerDocument === inert);
  t('inert kind', () => [Object.prototype.toString.call(inert), inert.defaultView, inert.URL, inert.documentElement, inert.body, inert.readyState, inert.contentType, inert.compatMode].join(' '));
  t('inert instanceof', () => (inert instanceof Document) + ' ' + (inert instanceof HTMLDocument));
  t('parsed child owner', () => t1.content.firstChild.ownerDocument === inert && t1.content.firstChild.firstElementChild.ownerDocument === inert);
  t('created template', () => document.createElement('template').content.ownerDocument === inert);
  t('content of content', () => t1.content.ownerDocument.ownerDocument);
  t('inert create', () => { const x = inert.createElement('div'); return (x.ownerDocument === inert) + ' ' + (x instanceof HTMLDivElement); });
  t('inert template', () => inert.createElement('template').content.ownerDocument === inert);
  t('clone content', () => { const c = t1.content.cloneNode(true); return c.ownerDocument === inert; });
  t('import content', () => document.importNode(t1.content, true).ownerDocument === document);
  t('append content', () => { const n = t1.content.firstChild; document.body.appendChild(t1.content.cloneNode(true)); return document.getElementById('in').ownerDocument === document && n.ownerDocument === inert; });
  t('move into content', () => { const x = document.createElement('span'); t2.content.appendChild(x); return x.ownerDocument === inert; });
  t('innerHTML', () => { t2.innerHTML = '<u>q</u>'; return t2.content.firstChild.ownerDocument === inert && t2.content.firstChild.tagName; });
  t('frame inert', () => { const fi = d.getElementById('ft').content.ownerDocument; return [fi !== d, fi !== inert, fi.defaultView].join(' '); });
  t('parser inert', () => { const pd = new DOMParser().parseFromString('<template id=x><a></a></template>', 'text/html'); const ti = pd.getElementById('x').content.ownerDocument; return [ti !== pd, ti !== inert, pd.defaultView].join(' '); });
  t('baseURI', () => t1.content.firstChild.baseURI);
  t('inert getElementById', () => inert.getElementById('in'));
  return o.join('\n');
})()`,
		`frame canvas to page = true
same context = true
pixel kept = 255,0,0,255
state kept = #0000ff bold 12px serif 3 1
clip kept = 0,0,255,255 255,0,0,255
restore = #ff0000 10px sans-serif 1 255,0,0,255
toDataURL = true
page canvas to frame = true 0,255,0,255 0,0,0,0 #00ff00
inert not document = true
inert shared = true
inert kind = [object HTMLDocument]  about:blank   complete text/html CSS1Compat
inert instanceof = true true
parsed child owner = true
created template = true
content of content = null
inert create = true true
inert template = true
clone content = true
import content = true
append content = true
move into content = true
innerHTML = U
frame inert = true true 
parser inert = true true 
baseURI = about:blank
inert getElementById = null`)
}

// frameProbe serves page top at / with a frame of child at /child, and
// compares what script gives once the frame loaded with want.
func frameProbe(t *testing.T, top, child, script, want string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/" {
			w.Write([]byte(top))
			return
		}
		w.Write([]byte(child))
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
	v, err := p.Evaluate(ctx, script, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal(v, &got); err != nil {
		t.Fatal(err)
	}
	if got = strings.ReplaceAll(got, srv.URL, "BASE"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
