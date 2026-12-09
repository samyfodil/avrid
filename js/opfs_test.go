package js

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestOPFSShared checks that the pages of an origin that run apart share
// its private file system and the locks of its files, those of a page
// that closes let go of, and that a page of another origin has its own.
func TestOPFSShared(t *testing.T) {
	origins := NewOrigins()
	open := func(url, script string) (*Runtime, *logger) {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = origins
		r, err := Open([]byte(`<script>const root = navigator.storage.getDirectory();`+script+`</script>`), page.Options{Width: 100, Height: 100, BaseURL: url}, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r, l
	}
	advance := func(rs ...*Runtime) {
		for range 5 {
			for _, r := range rs {
				r.Advance(time.Millisecond)
			}
		}
	}
	logs := func(l *logger) string {
		s := strings.Join(l.out, "|")
		l.out = nil
		return s
	}
	a, la := open("https://x.test/a.html", `root.then(async d => {
		const w = await (await d.getFileHandle('x', { create: true })).createWritable();
		await w.write('hello');
		await w.close();
		window.held = await (await d.getFileHandle('x')).createWritable({ mode: 'exclusive' });
		console.log('held');
	});`)
	advance(a)
	if got := logs(la); got != "log: held" {
		t.Fatalf("a: %q", got)
	}
	check := `root.then(async d => {
		const f = await d.getFileHandle('x');
		console.log(await (await f.getFile()).text(), await f.createWritable({ mode: 'exclusive' }).then(w => (w.abort(), 'opened'), e => e.name));
	}, e => console.log(e.name)).catch(e => console.log(e.name));`
	b, lb := open("https://x.test/b.html", check)
	c, lc := open("https://y.test/c.html", check)
	defer c.Close()
	advance(a, b, c)
	if got := logs(lb); got != "log: hello NoModificationAllowedError" {
		t.Errorf("b while a holds the file: %q", got)
	}
	if got := logs(lc); got != "log: NotFoundError" {
		t.Errorf("another origin: %q", got)
	}
	a.Close()
	if _, err := b.Run("again", check); err != nil {
		t.Fatal(err)
	}
	advance(b)
	if got := logs(lb); got != "log: hello opened" {
		t.Errorf("b after a closes: %q", got)
	}
	b.Close()
}
