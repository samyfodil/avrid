package browser

import (
	"context"
	"encoding/json"
	"io"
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

const uploadPage = `<!doctype html>
<input type=file id=one><input type=file id=many multiple accept="image/*"><label for=one id=lab>Pick</label><input id=text><div id=plain>x</div>
<label id=tlab>Name <input id=named></label><label id=slab>Pick one <select id=sel><option>a<option>b</select></label>
<script>
window.log = [];
for (const id of ['one', 'many']) {
  const el = document.getElementById(id);
  for (const t of ['input', 'change', 'cancel', 'click']) el.addEventListener(t, e => log.push(t + ' ' + id + ' bubbles=' + e.bubbles + ' composed=' + e.composed + ' trusted=' + e.isTrusted + ' files=' + [...el.files].map(f => f.name + ':' + f.type + ':' + f.size).join('|') + ' value=' + el.value));
}
document.addEventListener('change', e => log.push('doc change ' + e.target.id));
</script>`

// TestUploadChrome sets files on file inputs, by path and whole, directly
// and through file choosers, and compares the events the page sees with
// Chrome's under Playwright 1.58 (zz_loc/upload/upload.mjs). A picker no
// one takes closes as Chrome's does with its FilePickerEventsFix, which
// Chrome 143 does not have yet: it fires cancel and keeps the files.
func TestUploadChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, uploadPage)
	}))
	defer srv.Close()
	x := filepath.Join(t.TempDir(), "x.png")
	if err := os.WriteFile(x, []byte("PNGDATA"), 0o600); err != nil {
		t.Fatal(err)
	}
	mod := time.UnixMilli(1767323045000)
	if err := os.Chtimes(x, mod, mod); err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval := func(src string) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	var out []string
	step := func(name string, fn func() error) {
		t.Helper()
		r := "ok"
		if err := fn(); err != nil {
			r = "err"
			t.Logf("%s: %v", name, err)
		}
		var lines []string
		if err := json.Unmarshal([]byte(eval("() => log.splice(0)")), &lines); err != nil {
			t.Fatal(err)
		}
		out = append(out, "-- "+name+": "+r)
		out = append(out, lines...)
	}
	set := func(sel string, files ...InputFile) func() error {
		return func() error { return p.Locator(sel).SetInputFiles(ctx, files...) }
	}
	a := InputFile{Name: "a.txt", MimeType: "text/plain", Buffer: []byte("hello")}
	bf := InputFile{Name: "b.png", MimeType: "image/png", Buffer: []byte("xy")}
	step("one a", set("#one", a))
	step("one a again", set("#one", a))
	step("many a b", set("#many", a, bf))
	step("one two", set("#one", a, bf))
	step("one none", set("#one"))
	step("one none again", set("#one"))
	step("one path", set("#one", InputFile{Path: x}))
	out = append(out, "content "+eval("async () => { const f = document.getElementById('one').files[0]; return [await f.text(), f.lastModified]; }"))
	step("one path again", set("#one", InputFile{Path: x}))
	step("label", set("#lab", bf))
	out = append(out, "buffer lastModified "+eval("() => Math.abs(document.getElementById('one').files[0].lastModified - Date.now()) < 60000"))
	step("div", set("#plain", a))
	step("hidden", func() error {
		eval("() => document.getElementById('many').style.display = 'none'")
		err := p.Locator("#many").SetInputFiles(ctx, a)
		eval("() => document.getElementById('many').style.display = ''")
		return err
	})
	step("fill label", func() error { return p.Locator("#tlab").Fill(ctx, "typed") })
	step("select label", func() error {
		_, err := p.Locator("#slab").SelectOption(ctx, "b")
		return err
	})
	out = append(out, "values "+eval("() => [document.getElementById('named').value, document.getElementById('sel').value]"))
	chooser := func(click string, files ...[]InputFile) func() error {
		return func() error {
			fc, err := p.ExpectFileChooser(ctx, func() error { return p.Locator(click).Click(ctx) })
			if err != nil {
				return err
			}
			id, err := p.Locator("aria-ref="+fc.Element()).Evaluate(ctx, "e => e.id", nil)
			if err != nil {
				return err
			}
			out = append(out, "chooser "+map[bool]string{true: "true", false: "false"}[fc.IsMultiple()]+" "+strings.Trim(string(id), `"`))
			for i, fs := range files {
				if err := fc.SetFiles(ctx, fs...); err != nil {
					if i < len(files)-1 {
						out = append(out, "chooser err")
						continue
					}
					return err
				}
			}
			return nil
		}
	}
	step("chooser many", chooser("#many", []InputFile{a}))
	step("chooser label", chooser("#lab", []InputFile{a, bf}, nil))
	want, err := os.ReadFile("testdata/upload/upload.want")
	if err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), out)

	out = out[:0]
	step("click no listener", func() error { return p.Locator("#many").Click(ctx) })
	step("click no listener empty", func() error { return p.Locator("#one").Click(ctx) })
	compareSteps(t, []string{
		"-- click no listener: ok",
		`click many bubbles=true composed=true trusted=true files=a.txt:text/plain:5 value=C:\fakepath\a.txt`,
		`cancel many bubbles=true composed=false trusted=true files=a.txt:text/plain:5 value=C:\fakepath\a.txt`,
		"-- click no listener empty: ok",
		`click one bubbles=true composed=true trusted=true files= value=`,
		`cancel one bubbles=true composed=false trusted=true files= value=`,
	}, out)

	for _, c := range []struct {
		name, sel string
		files     []InputFile
		want      string
	}{
		// Playwright returns without an error and sets nothing.
		{"a text input", "#text", []InputFile{a}, "not a file input"},
		{"paths and buffers", "#many", []InputFile{a, {Path: x}}, "files given by path and whole together"},
		{"a missing file", "#one", []InputFile{{Path: x + ".gone"}}, "no such file"},
		{"a directory", "#one", []InputFile{{Path: filepath.Dir(x)}}, "does not support directories"},
	} {
		if err := p.Locator(c.sel).SetInputFiles(ctx, c.files...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("files for %s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}

func compareSteps(t *testing.T, want, got []string) {
	t.Helper()
	for i := range max(len(got), len(want)) {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, g, w)
		}
	}
}

// TestDropFilesChrome drops files on file inputs and on elements, and
// compares the events the page sees with Chrome's for files its DevTools
// protocol drags in (zz_loc/filedrop/api.mjs).
func TestDropFilesChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/dropfiles/dropfiles.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/dropfiles/dropfiles.want")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write(src)
	}))
	defer srv.Close()
	dir := t.TempDir()
	a, bf := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.png")
	if err := os.WriteFile(a, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bf, []byte("xy"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval := func(src string) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	var out []string
	step := func(name, sel string, paths ...string) {
		t.Helper()
		files := make([]InputFile, len(paths))
		for i, f := range paths {
			files[i] = InputFile{Path: f}
		}
		if err := p.Locator(sel).DropFiles(ctx, files...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var lines []string
		if err := json.Unmarshal([]byte(eval("() => log.splice(0)")), &lines); err != nil {
			t.Fatal(err)
		}
		out = append(out, "-- "+name)
		out = append(out, lines...)
	}
	step("one a", "#one", a)
	step("one a again", "#one", a)
	step("many a b", "#many", a, bf)
	step("one two", "#one", a, bf)
	step("disabled", "#dis", a)
	step("zone a b", "#zone", a, bf)
	step("plain", "#plain", a)
	var names string
	if err := json.Unmarshal([]byte(eval("() => ['one', 'many'].map(id => [...document.getElementById(id).files].map(f => f.name).join('|')).join(' ')")), &names); err != nil {
		t.Fatal(err)
	}
	out = append(out, "files "+names)
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), out)

	// Files given whole reach the page with their data.
	eval("() => document.getElementById('zone').addEventListener('drop', async e => log.push(await e.dataTransfer.files[0].text()))")
	if err := p.Locator("#zone").DropFiles(ctx, InputFile{Name: "w.txt", MimeType: "text/plain", Buffer: []byte("whole")}); err != nil {
		t.Fatal(err)
	}
	if got := eval("() => log.splice(0).at(-1)"); got != `"whole"` {
		t.Errorf("whole file: got %s", got)
	}
	if err := p.Locator("#zone").DropFiles(ctx); err == nil {
		t.Error("no files: no error")
	}

	// Text from another program goes into a textarea at the point, as
	// Chrome puts text dragged in by its DevTools protocol.
	eval("() => { const t = document.createElement('textarea'); t.id = 'ta'; document.body.prepend(t); t.addEventListener('input', e => log.push(e.inputType + ' ' + t.value)); }")
	if err := p.Locator("#ta").Drop(ctx, []DragItem{{Type: "text/plain", Data: "dropped"}}); err != nil {
		t.Fatal(err)
	}
	if got := eval("() => log.splice(0).at(-1)"); got != `"insertFromDrop dropped"` {
		t.Errorf("text dropped on a textarea: got %s", got)
	}
	if err := p.Locator("#ta").Drop(ctx, nil); err == nil {
		t.Error("nothing to drop: no error")
	}
}

// folderTree makes a folder top for an upload whose listing is the same
// whatever order the system reads folders in, as Chrome 143 lists it: a
// file, then a folder's, then its folder's, the links and what is in a
// linked folder left out.
func folderTree(t *testing.T) string {
	dir := t.TempDir()
	top := filepath.Join(dir, "top")
	for name, data := range map[string]string{"top/m.txt": "mm", "top/sub/s.json": "{}", "top/sub/deep/d.txt": "ddd", "out/o.txt": "o"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Windows may not let the test make links; the listing is the same.
	if err := os.Symlink("m.txt", filepath.Join(top, "link.txt")); err != nil {
		t.Log("no links:", err)
		return top
	}
	if err := os.Symlink(filepath.Join(dir, "out"), filepath.Join(top, "outdir")); err != nil {
		t.Fatal(err)
	}
	return top
}

// TestUploadFolder sets a folder on an input with webkitdirectory, as
// Playwright does and Chrome 143 lists it (zz_loc/dirprobe/dirprobe.mjs): its files,
// with their paths from it, which forms and FormData send as their names;
// set again, the same files cancel. A folder on an input without
// webkitdirectory, files on one with it, and a folder with files are
// refused, as Playwright refuses them.
func TestUploadFolder(t *testing.T) {
	var mu sync.Mutex
	var names []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			for _, m := range regexp.MustCompile(`filename="([^"]*)"`).FindAllStringSubmatch(string(body), -1) {
				names = append(names, r.URL.Path+" "+m[1])
			}
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><form method=post enctype=multipart/form-data action=/form><input type=file webkitdirectory id=dir name=f></form><input type=file id=plain multiple>
<script>
window.log = [];
for (const t of ['input', 'change', 'cancel']) dir.addEventListener(t, e => log.push(t + ' trusted=' + e.isTrusted));
</script>`)
	}))
	defer srv.Close()
	top := folderTree(t)
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	eval := func(src string) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	if err := p.Locator("#dir").SetInputFiles(ctx, InputFile{Path: top}); err != nil {
		t.Fatal(err)
	}
	want := `{"log":["input trusted=true","change trusted=true"],"files":[["m.txt","top/m.txt","text/plain",2],["s.json","top/sub/s.json","application/json",2],["d.txt","top/sub/deep/d.txt","text/plain",3]],"clone":"top/m.txt"}`
	if got := eval(`({log, files: [...dir.files].map(f => [f.name, f.webkitRelativePath, f.type, f.size]), clone: structuredClone(dir.files[0]).webkitRelativePath})`); got != want {
		t.Errorf("a folder:\n%s\nwant\n%s", got, want)
	}
	if err := p.Locator("#dir").SetInputFiles(ctx, InputFile{Path: top}); err != nil {
		t.Fatal(err)
	}
	if got, want := eval(`log.slice(2)`), `["cancel trusted=true"]`; got != want {
		t.Errorf("the folder again: %s, want %s", got, want)
	}
	if err := p.Locator("#plain").SetInputFiles(ctx, InputFile{Path: top}); err == nil || !strings.Contains(err.Error(), "does not support directories") {
		t.Errorf("a folder on an input without webkitdirectory: %v", err)
	}
	if err := p.Locator("#dir").SetInputFiles(ctx, InputFile{Path: top}, InputFile{Path: filepath.Join(top, "m.txt")}); err == nil {
		t.Error("a folder with a file")
	}
	if err := p.Locator("#dir").SetInputFiles(ctx, InputFile{Path: filepath.Join(top, "m.txt")}); err == nil || !strings.Contains(err.Error(), "takes the path of a folder") {
		t.Errorf("a file on an input with webkitdirectory: %v", err)
	}
	eval(`(async () => { const fd = new FormData(); fd.append('a', dir.files[1]); fd.append('b', dir.files[1], 'renamed'); await fetch('/fetch', { method: 'POST', body: fd }); })()`)
	eval(`document.forms[0].submit()`)
	want = "/fetch top/sub/s.json|/fetch renamed|/form top/m.txt|/form top/sub/s.json|/form top/sub/deep/d.txt"
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		got := strings.Join(names, "|")
		mu.Unlock()
		if got == want {
			return
		}
	}
	t.Errorf("file names sent %q, want %q", strings.Join(names, "|"), want)
}
