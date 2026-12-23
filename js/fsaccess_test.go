package js

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestFilePickers checks showOpenFilePicker, showSaveFilePicker and
// showDirectoryPicker as Chrome 143 has them: what the host is asked to
// show, the errors of their options, of a page the user did not act on
// and of a cancel, and the handles of what was picked, which read and
// write the files on disk.
func TestFilePickers(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := write("a.txt", "alpha")
	write("top/m.txt", "mid")
	write("top/sub/s.txt", "deep")
	saved := write("out.txt", "old")

	var asked []Pick
	var give []string
	l := &logger{t: t}
	opt := l.opt()
	opt.Pick = func(p Pick, done func([]string, error)) {
		asked = append(asked, p)
		done(give, nil)
	}
	r, err := Open([]byte(`<script>
		window.log = (...a) => console.log(...a);
		window.fail = e => console.log(e.name + ': ' + e.message);
	</script>`), page.Options{Width: 100, Height: 100, BaseURL: "https://x.test/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	run := func(active bool, paths []string, src string) string {
		t.Helper()
		give = paths
		l.out = nil
		if active {
			r.page.Activate()
		}
		if _, err := r.Run("t.js", `(async () => {`+src+`})().catch(fail)`); err != nil {
			t.Fatal(err)
		}
		for range 10 {
			r.Advance(time.Millisecond)
		}
		return strings.Join(l.out, "|")
	}

	if got := run(false, nil, `await showOpenFilePicker();`); got != "log: SecurityError: Failed to execute 'showOpenFilePicker' on 'Window': Must be handling a user gesture to show a file picker." {
		t.Errorf("no gesture: %q", got)
	}
	for src, want := range map[string]string{
		`showOpenFilePicker({types:[{accept:{'text':['.txt']}}]})`:     "TypeError: Failed to execute 'showOpenFilePicker' on 'Window': Invalid type: text",
		`showOpenFilePicker({types:[{accept:{'text/plain':'.t*t'}}]})`: "TypeError: Failed to execute 'showOpenFilePicker' on 'Window': Extension '.t*t' contains invalid characters.",
		`showSaveFilePicker({types:[{accept:{'a/b':'x'}}]})`:           "TypeError: Failed to execute 'showSaveFilePicker' on 'Window': Extension 'x' must start with '.'.",
		`showOpenFilePicker({excludeAcceptAllOption:true})`:            "TypeError: Failed to execute 'showOpenFilePicker' on 'Window': Need at least one accepted type",
		`showOpenFilePicker({id:'a b'})`:                               "TypeError: Failed to execute 'showOpenFilePicker' on 'Window': ID 'a b' contains invalid characters.",
		`showOpenFilePicker({startIn:'home'})`:                         "TypeError: Failed to execute 'showOpenFilePicker' on 'Window': Failed to read the 'startIn' property from 'FilePickerOptions': The provided value 'home' is not a valid enum value of type WellKnownDirectory.",
		`showDirectoryPicker({mode:'write'})`:                          "TypeError: Failed to execute 'showDirectoryPicker' on 'Window': Failed to read the 'mode' property from 'DirectoryPickerOptions': The provided value 'write' is not a valid enum value of type FileSystemPermissionMode.",
		`showOpenFilePicker(5)`:                                        "TypeError: Failed to execute 'showOpenFilePicker' on 'Window': The provided value is not of type 'OpenFilePickerOptions'.",
		`showOpenFilePicker()`:                                         "AbortError: Failed to execute 'showOpenFilePicker' on 'Window': The user aborted a request.",
	} {
		if got := run(true, nil, `await `+src+`;`); got != strings.TrimSuffix("log: "+want, "log: ") {
			t.Errorf("%s: %q, want %q", src, got, want)
		}
	}
	if got := run(true, nil, `log((await Promise.allSettled([showOpenFilePicker(), showOpenFilePicker()])).map(x => x.reason.name + ': ' + x.reason.message).join(' / '));`); got != "log: AbortError: Failed to execute 'showOpenFilePicker' on 'Window': The user aborted a request. / NotAllowedError: Failed to execute 'showOpenFilePicker' on 'Window': User activation is required to show a file picker." {
		t.Errorf("twice in a gesture: %q", got)
	}
	if got := run(false, nil, `log(showOpenFilePicker.length, showOpenFilePicker.name, Object.getOwnPropertyDescriptor(window, 'showDirectoryPicker').enumerable, String(showSaveFilePicker));`); got != "log: 0 showOpenFilePicker true function showSaveFilePicker() { [native code] }" {
		t.Errorf("functions: %q", got)
	}

	asked = nil
	got := run(true, []string{a}, `
		const [f] = await showOpenFilePicker({ id: 'docs', types: [{ description: ' Text  files ', accept: { 'text/plain': ['.txt', '.text'] } }] });
		const file = await f.getFile();
		log(f.kind, f.name, file.name, file.type, await file.text(), await f.queryPermission(), await f.queryPermission({ mode: 'readwrite' }));
		await showOpenFilePicker().catch(fail);`)
	if got != "log: file a.txt a.txt text/plain alpha granted prompt|log: SecurityError: Failed to execute 'showOpenFilePicker' on 'Window': Must be handling a user gesture to show a file picker." {
		t.Errorf("open: %q", got)
	}
	if len(asked) != 1 || asked[0].Save || asked[0].Directory || asked[0].Multiple || len(asked[0].Types) != 1 ||
		!slices.Equal(asked[0].Types[0].Accept, []string{"text/plain", ".txt", ".text"}) {
		t.Errorf("open asked %+v", asked)
	}

	asked = nil
	if got := run(true, []string{dir}, `
		window.d = await showDirectoryPicker({ id: 'docs' });
		const names = [];
		for await (const [n, h] of d) names.push(n + ':' + h.kind);
		log(d.name, names.sort().join(','), await (await (await d.getDirectoryHandle('top')).getFileHandle('m.txt')).getFile().then(f => f.text()));
		const s = await (await d.getDirectoryHandle('top')).getDirectoryHandle('sub');
		log((await d.resolve(await s.getFileHandle('s.txt'))).join('/'));
		await d.getFileHandle('m.txt').catch(fail);
		await d.getDirectoryHandle('a.txt').catch(fail);`); got != "log: "+filepath.Base(dir)+" a.txt:file,out.txt:file,top:directory "+"mid|log: top/sub/s.txt|log: NotFoundError: A requested file or directory could not be found at the time an operation was processed.|log: TypeMismatchError: The path supplied exists, but was not an entry of requested type." {
		t.Errorf("directory: %q", got)
	}
	if len(asked) != 1 || !asked[0].Directory || asked[0].Folder != dir {
		t.Errorf("directory asked %+v, want it to start in %s, where docs last picked", asked, dir)
	}

	if got := run(true, nil, `
		const n = await d.getFileHandle('new.txt', { create: true });
		const w = await n.createWritable();
		await w.write('fresh');
		await w.close();
		log(await (await n.getFile()).text(), await n.queryPermission({ mode: 'readwrite' }));
		await d.removeEntry('new.txt');
		await n.getFile().catch(fail);`); got != "log: fresh granted|log: NotFoundError: A requested file or directory could not be found at the time an operation was processed." {
		t.Errorf("write in folder: %q", got)
	}

	asked = nil
	if got := run(true, []string{saved}, `
		const f = await showSaveFilePicker({ suggestedName: '50%.lnk', startIn: 'downloads' });
		log(f.name, (await f.getFile()).size, await f.queryPermission({ mode: 'readwrite' }));
		const w = await f.createWritable();
		await w.write('new');
		log((await f.getFile()).size);
		await w.close();
		log(await (await f.getFile()).text());`); got != "log: out.txt 0 granted|log: 0|log: new" {
		t.Errorf("save: %q", got)
	}
	if len(asked) != 1 || !asked[0].Save || asked[0].Name != "50_.download" || asked[0].WellKnown != "downloads" {
		t.Errorf("save asked %+v", asked)
	}
	if b, _ := os.ReadFile(saved); string(b) != "new" {
		t.Errorf("saved file holds %q", b)
	}
	if _, err := os.Stat(saved + ".crswap"); !os.IsNotExist(err) {
		t.Errorf("swap file left: %v", err)
	}

	if got := run(true, []string{a}, `
		window.x = (await showOpenFilePicker())[0];`); got != "" {
		t.Errorf("pick a again: %q", got)
	}
	if got := run(true, []string{a}, `
		const [y] = await showOpenFilePicker();
		log(await x.isSameEntry(y), await x.isSameEntry(d));
		await x.move('b.txt').catch(fail);`); got != "log: true false|log: NotAllowedError: The request is not allowed by the user agent or the platform in the current context." {
		t.Errorf("same entry and move without activation: %q", got)
	}
	if got := run(true, nil, `
		await x.move('b.txt');
		log(x.name, await (await x.getFile()).text());`); got != "log: b.txt alpha" {
		t.Errorf("move: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Errorf("moved file: %v", err)
	}
}
