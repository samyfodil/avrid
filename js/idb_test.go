package js

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestIndexedDBAcrossGroups opens a database in a page, then, while that
// page runs on a goroutine of its own, upgrades it from another page of
// the origin, as a browser does as it parses the page it goes to: the
// first page is fired versionchange and closes, and the second upgrades
// what the first stored.
func TestIndexedDBAcrossGroups(t *testing.T) {
	origins := NewOrigins()
	popt := page.Options{Width: 100, Height: 100, BaseURL: "https://x.test/"}
	open := func(src string) *Runtime {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = origins
		r, err := Open([]byte(src), popt, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	logOf := func(r *Runtime) string {
		v, err := r.Run("log", "log.join('|')")
		if err != nil {
			t.Fatal(err)
		}
		return v.String()
	}
	a := open(`<script>
var log = [];
const r = indexedDB.open('db', 1);
r.onupgradeneeded = () => r.result.createObjectStore('s').put('kept', 1);
r.onsuccess = () => {
	const db = r.result;
	db.onversionchange = e => { log.push('versionchange ' + e.oldVersion + ' ' + e.newVersion); db.close(); };
	log.push('open ' + db.version);
	setInterval(() => db.version, 1);
};
</script>`)
	defer a.Close()
	for i := 0; i < 100 && logOf(a) == ""; i++ {
		a.Advance(16 * time.Millisecond)
	}
	if got := logOf(a); got != "open 1" {
		t.Fatalf("first page: %q", got)
	}

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				a.Advance(time.Millisecond)
			}
		}
	}()
	b := open(`<script>
var log = [];
const r = indexedDB.open('db', 2);
r.onblocked = () => log.push('blocked');
r.onupgradeneeded = e => {
	log.push('upgrade ' + e.oldVersion + ' ' + e.newVersion);
	const g = r.transaction.objectStore('s').get(1);
	g.onsuccess = () => log.push('got ' + g.result);
};
r.onsuccess = () => log.push('open ' + r.result.version);
</script>`)
	defer b.Close()
	for i := 0; i < 500 && !strings.Contains(logOf(b), "open 2"); i++ {
		b.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	close(stop)
	<-done
	if got, want := logOf(b), "upgrade 1 2|got kept|open 2"; got != want {
		t.Errorf("second page: %q, want %q", got, want)
	}
	if got, want := logOf(a), "open 1|versionchange 1 2"; got != want {
		t.Errorf("first page: %q, want %q", got, want)
	}
}

// TestIndexedDBWorker checks that a worker opens the databases of its
// page's origin: what it stores, the page reads.
func TestIndexedDBWorker(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		return &Response{Body: []byte(`const r = indexedDB.open('db', 1);
r.onupgradeneeded = () => r.result.createObjectStore('s');
r.onsuccess = () => {
	const tx = r.result.transaction('s', 'readwrite');
	tx.objectStore('s').put({from: 'worker'}, 'k');
	tx.oncomplete = () => { r.result.close(); postMessage(typeof IDBKeyRange + ' ' + (self.indexedDB instanceof IDBFactory)); };
};`)}, nil
	}
	r, err := Open([]byte(`<script>
const w = new Worker('w.js');
w.onmessage = e => {
	console.log('worker', e.data);
	indexedDB.open('db').onsuccess = ev => {
		const g = ev.target.result.transaction('s').objectStore('s').get('k');
		g.onsuccess = () => console.log('page', JSON.stringify(g.result));
	};
};
</script>`), page.Options{Width: 100, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	booted(t, r)
	for range 50 {
		r.Advance(time.Millisecond)
	}
	if got, want := strings.Join(l.out, "|"), `log: worker function true|log: page {"from":"worker"}`; got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestCacheStorageShared checks that the pages of an origin share its
// caches, and a page of another origin has its own.
func TestCacheStorageShared(t *testing.T) {
	origins := NewOrigins()
	open := func(url, src string) (*Runtime, *logger) {
		l := &logger{t: t}
		opt := l.opt()
		opt.Origins = origins
		r, err := Open([]byte(src), page.Options{Width: 100, Height: 100, BaseURL: url}, opt)
		if err != nil {
			t.Fatal(err)
		}
		for range 10 {
			r.Advance(time.Millisecond)
		}
		return r, l
	}
	a, _ := open("https://x.test/a.html", `<script>caches.open('c').then(c => c.put('/k', new Response('kept')));</script>`)
	defer a.Close()
	read := `<script>caches.match('/k').then(r => r ? r.text() : 'none').then(t => console.log(t));</script>`
	b, lb := open("https://x.test/b.html", read)
	defer b.Close()
	c, lc := open("https://y.test/c.html", read)
	defer c.Close()
	if got := strings.Join(lb.out, "|"); got != "log: kept" {
		t.Errorf("same origin: %q", got)
	}
	if got := strings.Join(lc.out, "|"); got != "log: none" {
		t.Errorf("other origin: %q", got)
	}
}
