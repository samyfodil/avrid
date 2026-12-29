package js

import (
	"strconv"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// BenchmarkHostCalls is a script that walks and edits the DOM, so that
// nearly all its time is in calls from the prelude to Go.
func BenchmarkHostCalls(b *testing.B) {
	asShipped(b)
	src := "<body>"
	for i := range 100 {
		src += `<div class="c" data-i="` + strconv.Itoa(i) + `"><span>t</span></div>`
	}
	r, err := Open([]byte(src+"</body>"), page.Options{Width: 320, Height: 200}, Options{})
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	b.ResetTimer()
	for range b.N {
		if _, err := r.Run("bench", `{
let n = 0;
for (let e = document.body.firstElementChild; e; e = e.nextElementSibling) {
	n += +e.getAttribute('data-i') + e.childNodes.length;
	e.setAttribute('data-j', 'x');
	if (e.parentNode !== document.body || !e.classList.contains('c')) throw 1;
}
}`); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDispatchClosedFrame dispatches events at the page's nodes after
// an about:blank frame a script reached left the document, which closed its
// window.
func BenchmarkDispatchClosedFrame(b *testing.B) {
	asShipped(b)
	r, err := Open([]byte(`<!doctype html><body><div id=t><span></span></div><script>
const f = document.createElement('iframe');
document.body.appendChild(f);
const w = f.contentWindow;
f.contentDocument.body.textContent = 'x';
f.remove();
window.t = document.getElementById('t').firstChild;
window.ev = new Event('x', { bubbles: true });
t.addEventListener('x', () => {});
t.parentNode.addEventListener('x', () => {});
</script>`), page.Options{Width: 320, Height: 200}, Options{})
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		b.Fatal(err)
	}
	if v, err := r.Run("", "w.closed"); err != nil || !v.ToBoolean() {
		b.Fatal("the frame's window did not close", err)
	}
	for b.Loop() {
		if _, err := r.Run("bench", `for (let i = 0; i < 100; i++) if (!t.dispatchEvent(ev)) throw 1;`); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWindowNamedLookup reads properties of the window that its named
// properties object, an interceptor, is asked about: one it declines, as a
// prototype after it has the name, and one no object has.
func BenchmarkWindowNamedLookup(b *testing.B) {
	asShipped(b)
	r, err := Open([]byte(`<!doctype html><script>
function lookups() {
	let n = 0;
	for (let i = 0; i < 1000; i++) {
		if (window.addEventListener) n++;
		if (typeof window.noSuchName === 'undefined') n++;
	}
	return n;
}
</script>`), page.Options{Width: 320, Height: 200}, Options{})
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := r.Run("bench", "lookups()"); err != nil {
			b.Fatal(err)
		}
	}
}
