package browser

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestFormatChrome runs the commands of execCommand that style text and
// shape blocks, and asks the state and value of commands, in editable
// content as a page's script does (testdata/format/format.html), and
// compares the content, with where text is split, the selection and the
// input events after each with Chrome 143's under Playwright 1.58
// (zz_loc/format/oracle.mjs).
func TestFormatChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/format/format.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/format/format.want")
	if err != nil {
		t.Fatal(err)
	}
	p, done := editPage(t, string(src))
	defer done()
	got := evalString(t, p, "() => run()", nil)
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(got, "\n"))
}

// TestFormatDeepChrome runs the commands of execCommand that style text
// and shape blocks in tables, lists nested in lists, lists in tables and
// tables in lists (testdata/formatdeep/formatdeep.html), and compares the
// content, the selection and the input events after each with Chrome
// 143's (zz_loc/format/deep.mjs).
func TestFormatDeepChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/formatdeep/formatdeep.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/formatdeep/formatdeep.want")
	if err != nil {
		t.Fatal(err)
	}
	p, done := editPage(t, string(src))
	defer done()
	got := evalString(t, p, "() => run()", nil)
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(got, "\n"))
}

// TestFormatKeysChrome presses the keys that style text in editable
// content, and compares the events, the content and the state of bold
// after with Chrome 143's on Linux under Playwright 1.58
// (zz_loc/format/keys.mjs): Ctrl alone with b, i or u, with beforeinput
// even at a caret, where no input follows, and nothing in a host of plain
// text.
func TestFormatKeysChrome(t *testing.T) {
	linuxKeys(t)
	ctx := context.Background()
	p, done := editPage(t, `<!doctype html><div id=e contenteditable>abc</div><div id=q contenteditable=plaintext-only>abc</div>`)
	defer done()
	k := p.Keyboard()
	var got []string
	run := func(name, id string, sel [2]int, keys []string, cancel bool) {
		t.Helper()
		if _, err := p.Evaluate(ctx, `([id, sel, cancel]) => {
			const e = document.getElementById(id);
			e.textContent = 'abc';
			window.log = [];
			e.onbeforeinput = ev => { log.push('before ' + ev.inputType + ' ' + ev.data); if (cancel) ev.preventDefault(); };
			e.oninput = ev => log.push(ev.inputType + ' ' + ev.data);
			e.onkeydown = ev => log.push('keydown ' + ev.key);
			e.onkeypress = ev => log.push('keypress ' + ev.key);
			e.focus();
			getSelection().setBaseAndExtent(e.firstChild, sel[0], e.firstChild, sel[1]);
		}`, []any{id, sel, cancel}); err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if err := k.Press(ctx, key); err != nil {
				t.Fatal(err)
			}
		}
		got = append(got, name+" "+evalString(t, p, `id => log.join(', ') + ' | ' + document.getElementById(id).innerHTML + ' | ' + document.queryCommandState('bold')`, id))
	}
	run("ctrl b", "e", [2]int{1, 2}, []string{"Control+b"}, false)
	run("ctrl i", "e", [2]int{1, 2}, []string{"Control+i"}, false)
	run("ctrl u", "e", [2]int{1, 2}, []string{"Control+u"}, false)
	run("ctrl b twice", "e", [2]int{1, 2}, []string{"Control+b", "Control+b"}, false)
	run("ctrl b caret", "e", [2]int{1, 1}, []string{"Control+b", "x"}, false)
	run("ctrl b cancel", "e", [2]int{1, 2}, []string{"Control+b"}, true)
	run("ctrl b plain", "q", [2]int{1, 2}, []string{"Control+b"}, false)
	run("meta b", "e", [2]int{1, 2}, []string{"Meta+b"}, false)
	run("ctrl shift b", "e", [2]int{1, 2}, []string{"Control+Shift+B"}, false)
	compareSteps(t, []string{
		"ctrl b keydown Control, keydown b, before formatBold null, formatBold null | a<b>b</b>c | true",
		"ctrl i keydown Control, keydown i, before formatItalic null, formatItalic null | a<i>b</i>c | false",
		"ctrl u keydown Control, keydown u, before formatUnderline null, formatUnderline null | a<u>b</u>c | false",
		"ctrl b twice keydown Control, keydown b, before formatBold null, formatBold null, keydown Control, keydown b, before formatBold null, formatBold null | abc | false",
		"ctrl b caret keydown Control, keydown b, before formatBold null, keydown x, keypress x, before insertText x, insertText x | a<b>x</b>bc | true",
		"ctrl b cancel keydown Control, keydown b, before formatBold null | abc | false",
		"ctrl b plain keydown Control, keydown b | abc | false",
		"meta b keydown Meta, keydown b | abc | false",
		"ctrl shift b keydown Control, keydown Shift, keydown B | abc | false",
	}, got)
}
