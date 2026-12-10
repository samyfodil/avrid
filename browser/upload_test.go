package browser

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		{"a directory", "#one", []InputFile{{Path: filepath.Dir(x)}}, "is not a regular file"},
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
