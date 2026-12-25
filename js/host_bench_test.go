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
