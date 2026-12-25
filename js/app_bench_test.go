package js

import (
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// appScript is the work of a script-driven page: a list built from data,
// read back for its layout, restyled, its rows clicked and its parts
// animated frame by frame, as an app's framework does.
const appScript = `
const list = document.getElementById('list');
function build() {
	list.textContent = '';
	const frag = document.createDocumentFragment();
	for (let i = 0; i < 300; i++) {
		const li = document.createElement('li');
		li.className = 'row' + (i % 3 ? '' : ' alt');
		li.dataset.id = i;
		const b = document.createElement('b');
		b.textContent = 'Item ' + i;
		const s = document.createElement('span');
		s.textContent = ' some text that wraps when the row is narrow ' + i;
		li.append(b, s);
		li.addEventListener('click', e => e.currentTarget.classList.toggle('on'));
		frag.appendChild(li);
	}
	list.appendChild(frag);
}
build();
let h = 0;
for (const li of list.children) h += li.getBoundingClientRect().height + li.offsetTop * 0;
window.tick = 0;
function frame() {
	tick++;
	const rows = list.children;
	for (let i = tick % 10; i < rows.length; i += 10) {
		rows[i].style.transform = 'translateX(' + (tick % 20) + 'px)';
		rows[i].click();
	}
	if (tick % 4 == 0) { const r = rows[tick % rows.length]; r.firstChild.textContent = 'Item ' + tick; getComputedStyle(r).color; }
	if (tick % 16 == 0) build();
	requestAnimationFrame(frame);
}
requestAnimationFrame(frame);
`

// BenchmarkApp runs frames of a page a script drives, appScript's.
func BenchmarkApp(b *testing.B) {
	asShipped(b)
	src := `<!doctype html><style>body{margin:0;font:14px sans-serif}.row{padding:4px;border-bottom:1px solid #ccc}.alt{background:#eef}.on{color:red}</style><ul id=list></ul><script>` + appScript + `</script>`
	r, err := Open([]byte(src), page.Options{Width: 800, Height: 600}, Options{})
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			b.Fatal(err)
		}
	}
}
