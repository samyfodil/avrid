package browser

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// editPage serves html and opens it in a new page, in process or, in the
// child suite, in a child process.
func editPage(t *testing.T, html string) (*Page, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, html)
	}))
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	return p, func() {
		b.Close()
		srv.Close()
	}
}

// evalString is what src gives evaluated in p: a string as it is,
// anything else as JSON.
// pressSettled presses key k on page p and waits out the 150ms Chrome,
// as avrid, animates a scroll of the keys over, and a frame after it.
func pressSettled(p *Page, k string) error {
	ctx := context.Background()
	if err := p.Keyboard().Press(ctx, k); err != nil {
		return err
	}
	_, err := p.Evaluate(ctx, "() => new Promise(r => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(r)), 200))", nil)
	return err
}

func evalString(t *testing.T, p *Page, src string, arg any) string {
	t.Helper()
	v, err := p.Evaluate(context.Background(), src, arg)
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	return string(v)
}

func editWant(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/edit/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// TestEditChrome edits content a contenteditable attribute makes
// editable as a program does, filling it, typing and pressing keys in it
// and running execCommand on it, and compares its events, content,
// selection and focus after each step with Chrome 143's under Playwright
// 1.58 (zz_loc/edit/edit.mjs).
func TestEditChrome(t *testing.T) {
	p, done := editPage(t, `<!doctype html><body><div id=e contenteditable></div><input id=other>
<script>
window.log = [];
const e = document.getElementById('e');
for (const t of ['beforeinput', 'input']) e.addEventListener(t, ev => log.push(t + ' ' + ev.inputType + ' ' + JSON.stringify(ev.data) + ' ' + ev.isTrusted + ' ' + ev.cancelable + ' ' + (ev.constructor.name)));
window.sel = () => { const s = getSelection(); const path = n => n === e ? 'e' : n && n.parentNode ? path(n.parentNode) + '/' + [...n.parentNode.childNodes].indexOf(n) : String(n); return s.rangeCount && e.contains(s.anchorNode) ? path(s.anchorNode) + ':' + s.anchorOffset + (s.isCollapsed ? '' : ' to ' + path(s.focusNode) + ':' + s.focusOffset) : 'outside'; };
</script>`)
	defer done()
	ctx := context.Background()
	e := p.Locator("#e")
	k := p.Keyboard()
	var out []string
	eval := func(src string) string { return evalString(t, p, src, nil) }
	step := func(name string, html *string, fn func() error) {
		t.Helper()
		if html != nil {
			evalString(t, p, `h => { e.innerHTML = h; getSelection().removeAllRanges(); document.activeElement?.blur(); log.length = 0; }`, *html)
		}
		if err := fn(); err != nil {
			out = append(out, "err "+err.Error())
		}
		v, err := p.Evaluate(ctx, `() => [...log.splice(0), 'html ' + e.innerHTML, 'sel ' + sel(), 'focus ' + (document.activeElement?.id || document.activeElement?.localName)]`, nil)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		if err := json.Unmarshal(v, &lines); err != nil {
			t.Fatal(err)
		}
		out = append(out, "-- "+name)
		out = append(out, lines...)
	}
	set := func(s string) *string { return &s }
	collapse := func(at string) func() error {
		return func() error {
			_, err := p.Evaluate(ctx, "() => getSelection().collapse("+at+")", nil)
			return err
		}
	}
	all := func(fns ...func() error) func() error {
		return func() error {
			for _, fn := range fns {
				if err := fn(); err != nil {
					return err
				}
			}
			return nil
		}
	}
	focus := func() error { return e.Focus(ctx) }
	press := func(key string) func() error { return func() error { return k.Press(ctx, key) } }
	typ := func(s string) func() error { return func() error { return k.Type(ctx, s) } }
	fill := func(s string) func() error { return func() error { return e.Fill(ctx, s) } }
	ret := func(src string) func() error {
		return func() error {
			out = append(out, "ret "+eval(src))
			return nil
		}
	}
	step("focus", set("abc"), focus)
	step("fill", set("old"), fill("new"))
	step("fill empty", set("old"), fill(""))
	step("fill paragraphs", set("<p>old</p><p>two</p>"), fill("new"))
	step("fill newline", set("old"), fill("a\nb"))
	step("type", set(""), all(focus, typ("hi")))
	step("backspace", nil, press("Backspace"))
	step("enter", nil, press("Enter"))
	step("type after enter", nil, typ("x"))
	step("shift enter", nil, press("Shift+Enter"))
	step("type after shift enter", nil, typ("y"))
	step("arrow left", nil, all(press("ArrowLeft"), typ("L")))
	step("backspace across block", nil, all(collapse("e.querySelector('div').firstChild, 0"), press("Backspace")))
	step("select all type", nil, all(press("Control+A"), typ("z")))
	step("delete forward", set("abc"), all(focus, collapse("e.firstChild, 1"), press("Delete")))
	step("enter middle", set("abc"), all(focus, collapse("e.firstChild, 1"), press("Enter")))
	step("enter in p", set("<p>abc</p>"), all(focus, collapse("e.firstChild.firstChild, 3"), press("Enter"), typ("d")))
	step("backspace all", set("a"), all(focus, collapse("e.firstChild, 1"), press("Backspace")))
	step("prevented", set("abc"), all(func() error {
		eval("() => e.addEventListener('beforeinput', ev => ev.preventDefault(), { once: true })")
		return nil
	}, focus, typ("q")))
	step("exec insertText", set("abc"), ret("() => { e.focus(); getSelection().collapse(e.firstChild, 3); return document.execCommand('insertText', false, 'de'); }"))
	step("exec delete", nil, ret("() => document.execCommand('delete')"))
	step("exec forwardDelete", nil, ret("() => { getSelection().collapse(e.firstChild, 0); return document.execCommand('forwardDelete'); }"))
	step("exec insertParagraph", nil, ret("() => document.execCommand('insertParagraph')"))
	step("exec insertLineBreak", nil, ret("() => document.execCommand('insertLineBreak')"))
	step("exec selectAll", nil, ret("() => document.execCommand('selectAll')"))
	step("exec outside", set("abc"), ret("() => { document.getElementById('other').focus(); return [document.execCommand('insertText', false, 'x'), document.getElementById('other').value].join(' '); }"))
	step("exec no focus", set("abc"), ret("() => { getSelection().collapse(e.firstChild, 1); return document.execCommand('insertText', false, 'x'); }"))
	step("query", set("abc"), ret("() => ['insertText', 'delete', 'bold', 'nope'].map(c => document.queryCommandSupported(c) + '/' + document.queryCommandEnabled(c)).join(' ')"))
	step("click type", set("abc"), all(func() error { return e.Click(ctx) }, typ("Q")))
	step("fill inner", set("<p id=inner>old</p><p>two</p>"), func() error { return p.Locator("#inner").Fill(ctx, "new") })
	step("plaintext-only", set("abc"), all(func() error {
		eval("() => e.setAttribute('contenteditable', 'plaintext-only')")
		return nil
	}, focus, collapse("e.firstChild, 3"), press("Enter"), typ("d"), func() error {
		eval("() => e.setAttribute('contenteditable', '')")
		return nil
	}))
	compareSteps(t, editWant(t, "edit.want"), strings.Split(strings.Join(out, "\n"), "\n"))
}

// TestEditSpacesChrome types and fills spaces in editable content, where
// white-space collapses them and where it keeps them, and compares the
// content with Chrome 143's (zz_loc/edit/space.mjs): Chrome makes the
// spaces at a text's ends, and every other one of a run, no-break spaces.
func TestEditSpacesChrome(t *testing.T) {
	p, done := editPage(t, `<!doctype html><body><div id=e contenteditable></div><div id=w contenteditable style="white-space: pre-wrap"></div>`)
	defer done()
	ctx := context.Background()
	k := p.Keyboard()
	var out []string
	run := func(name, id string, fn func(l *Locator) error) {
		t.Helper()
		evalString(t, p, "id => { document.getElementById(id).innerHTML = ''; }", id)
		if err := fn(p.Locator("#" + id)); err != nil {
			t.Fatalf("%s %s: %v", name, id, err)
		}
		v, err := p.Evaluate(ctx, "id => document.getElementById(id).innerHTML.replaceAll('\\u00a0', '_')", id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, name+" "+id+" "+string(v))
	}
	typed := func(keys ...string) func(l *Locator) error {
		return func(l *Locator) error {
			if err := l.Focus(ctx); err != nil {
				return err
			}
			for _, s := range keys {
				var err error
				if len(s) > 1 && s[0] == '!' {
					err = k.Press(ctx, s[1:])
				} else {
					err = k.Type(ctx, s)
				}
				if err != nil {
					return err
				}
			}
			return nil
		}
	}
	filled := func(s string) func(l *Locator) error { return func(l *Locator) error { return l.Fill(ctx, s) } }
	for _, id := range []string{"e", "w"} {
		run(`type "a b"`, id, typed("a b"))
		run(`type "a "`, id, typed("a "))
		run(`type " a"`, id, typed(" a"))
		run(`type "a  b"`, id, typed("a  b"))
		run(`type "a   b"`, id, typed("a   b"))
		run(`type "a  "`, id, typed("a  "))
		run(`fill "x y "`, id, filled("x y "))
		run(`fill " x  y"`, id, filled(" x  y"))
		run(`fill "x\ty"`, id, filled("x\ty"))
		run(`type "ab" bs`, id, typed("a b", "!Backspace"))
		run(`type "a b c" left bs`, id, typed("a b c", "!ArrowLeft", "!Backspace"))
		run(`type "a" enter " b"`, id, typed("a", "!Enter", " b"))
	}
	compareSteps(t, editWant(t, "space.want"), out)
}

// TestEditPlainChrome edits a host that takes plain text, whose line
// breaks are characters of text nodes of their own, and compares its
// nodes and selection with Chrome 143's (zz_loc/edit/pt.mjs).
func TestEditPlainChrome(t *testing.T) {
	p, done := editPage(t, `<!doctype html><body><div id=e contenteditable=plaintext-only></div>
<script>
const e = document.getElementById('e');
window.dump = () => { const s = getSelection(); const path = n => n === e ? 'e' : path(n.parentNode) + '/' + [...n.parentNode.childNodes].indexOf(n); return JSON.stringify([...e.childNodes].map(n => n.nodeType === 3 ? n.data : '<' + n.localName + '>')) + ' sel ' + (s.rangeCount && e.contains(s.anchorNode) ? path(s.anchorNode) + ':' + s.anchorOffset : 'outside'); };
</script>`)
	defer done()
	ctx := context.Background()
	e := p.Locator("#e")
	k := p.Keyboard()
	var out []string
	step := func(name string, html *string, fns ...func() error) {
		t.Helper()
		if html != nil {
			evalString(t, p, "h => { e.innerHTML = h; getSelection().removeAllRanges(); document.activeElement?.blur(); }", *html)
		}
		for _, fn := range fns {
			if err := fn(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		out = append(out, name+" "+evalString(t, p, "() => dump()", nil))
	}
	set := func(s string) *string { return &s }
	focus := func() error { return e.Focus(ctx) }
	collapse := func(o int) func() error {
		return func() error {
			_, err := p.Evaluate(ctx, "o => getSelection().collapse(e.firstChild, o)", o)
			return err
		}
	}
	press := func(key string) func() error { return func() error { return k.Press(ctx, key) } }
	typ := func(s string) func() error { return func() error { return k.Type(ctx, s) } }
	step("enter end", set("abc"), focus, collapse(3), press("Enter"))
	step("then d", nil, typ("d"))
	step("enter mid", set("abc"), focus, collapse(1), press("Enter"))
	step("shift enter end", set("abc"), focus, collapse(3), press("Shift+Enter"))
	step(`fill a\nb`, set("old"), func() error { return e.Fill(ctx, "a\nb") })
	step("type a b", set(""), focus, typ("a b "))
	step("backspace newline", set("a\nb"), focus, collapse(2), press("Backspace"))
	step("focus empty", set(""), focus)
	step("type empty", set(""), focus, typ("x"))
	step("backspace to empty", set("x"), focus, collapse(1), press("Backspace"))
	compareSteps(t, editWant(t, "plain.want"), out)
}

// TestEditCommandsChrome checks execCommand and the queries of commands
// against Chrome 143's answers (zz_loc/edit/cmds.mjs): which commands it
// takes, which are enabled with no selection, in editable content and in
// a text field, and what they do to a text field.
func TestEditCommandsChrome(t *testing.T) {
	p, done := editPage(t, `<!doctype html><div id=e contenteditable>abc</div><input id=i value=xy>`)
	defer done()
	names := strings.Fields("backColor bold contentReadOnly copy createLink cut decreaseFontSize defaultParagraphSeparator delete fontName fontSize foreColor formatBlock forwardDelete hiliteColor increaseFontSize indent insertBrOnReturn insertHorizontalRule insertHTML insertImage insertLineBreak insertOrderedList insertParagraph insertText insertUnorderedList italic justifyCenter justifyFull justifyLeft justifyNone justifyRight outdent paste pasteAndMatchStyle print redo removeFormat selectAll strikethrough styleWithCSS subscript superscript transpose underline undo unlink unselect useCSS enableObjectResizing enableInlineTableEditing enableAbsolutePositionEditor alignCenter moveForward deleteBackward selectWord findString nope INSERTTEXT")
	none := evalString(t, p, "n => JSON.stringify(n.filter(c => document.queryCommandEnabled(c)))", names)
	got := map[string]string{
		"enabled none": none,
		"supported":    evalString(t, p, "n => JSON.stringify(n.filter(c => document.queryCommandSupported(c)))", names),
		"editable":     evalString(t, p, "n => { const e = document.getElementById('e'); e.focus(); getSelection().collapse(e.firstChild, 1); return JSON.stringify(n.filter(c => document.queryCommandEnabled(c))); }", names),
		"field":        evalString(t, p, "n => { document.getElementById('i').focus(); return JSON.stringify(n.filter(c => document.queryCommandEnabled(c))); }", names),
		"exec field":   evalString(t, p, `() => { const i = document.getElementById('i'); i.focus(); i.setSelectionRange(1, 1); const out = []; i.oninput = e => out.push(e.inputType + ' ' + e.data + ' ' + e.isTrusted); i.onbeforeinput = e => out.push('before ' + e.inputType); out.push(document.execCommand('insertText', false, 'Q'), document.execCommand('delete'), document.execCommand('forwardDelete'), document.execCommand('insertParagraph'), document.execCommand('insertLineBreak'), document.execCommand('bold'), i.value); return out.join('|'); }`, nil),
		"exec newline": evalString(t, p, `() => { const e = document.getElementById('e'); e.innerHTML = 'abc'; e.focus(); getSelection().collapse(e.firstChild, 3); const out = []; e.oninput = ev => out.push(ev.inputType + ' ' + JSON.stringify(ev.data)); out.push(document.execCommand('insertText', false, 'x\ny')); out.push(e.innerHTML); return out.join('|'); }`, nil),
		"exec noarg":   evalString(t, p, "() => { try { return document.execCommand(); } catch (e) { return e.message; } }", nil),
		"state":        evalString(t, p, "() => [document.queryCommandState('bold'), document.queryCommandValue('bold'), document.queryCommandIndeterm('bold'), document.queryCommandValue('nope')].join('|')", nil),
	}
	want := map[string]string{
		"supported":    `["backColor","bold","copy","createLink","cut","defaultParagraphSeparator","delete","fontName","fontSize","foreColor","formatBlock","forwardDelete","hiliteColor","indent","insertHorizontalRule","insertHTML","insertImage","insertLineBreak","insertOrderedList","insertParagraph","insertText","insertUnorderedList","italic","justifyCenter","justifyFull","justifyLeft","justifyNone","justifyRight","outdent","pasteAndMatchStyle","print","redo","removeFormat","selectAll","strikethrough","styleWithCSS","subscript","superscript","transpose","underline","undo","unlink","unselect","useCSS","findString","INSERTTEXT"]`,
		"exec field":   "insertText Q true|deleteContentBackward null true|deleteContentForward null true|true|true|true|true|true|false|x",
		"exec newline": `insertText "x"|insertText null|insertText "y"|true|abcx<div>y</div>`,
		"exec noarg":   "Failed to execute 'execCommand' on 'Document': 1 argument required, but only 0 present.",
		"state":        "false|false|false|",
		"enabled none": `["defaultParagraphSeparator","print","selectAll","styleWithCSS","useCSS","findString"]`,
		"editable":     `["backColor","bold","createLink","defaultParagraphSeparator","delete","fontName","fontSize","foreColor","formatBlock","forwardDelete","hiliteColor","indent","insertHorizontalRule","insertHTML","insertImage","insertLineBreak","insertOrderedList","insertParagraph","insertText","insertUnorderedList","italic","justifyCenter","justifyFull","justifyLeft","justifyNone","justifyRight","outdent","print","selectAll","strikethrough","styleWithCSS","subscript","superscript","transpose","underline","unselect","useCSS","findString","INSERTTEXT"]`,
		"field":        `["defaultParagraphSeparator","delete","forwardDelete","insertHTML","insertLineBreak","insertParagraph","insertText","print","selectAll","styleWithCSS","transpose","unselect","useCSS","findString","INSERTTEXT"]`,
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s:\n got %s\nwant %s", k, got[k], w)
		}
	}
}

// TestEditKeysChrome checks that the keys that scroll a page leave it where
// it is while editable content has focus, as in Chrome 143, where Space
// still scrolls once nothing has focus.
func TestEditKeysChrome(t *testing.T) {
	p, done := editPage(t, `<!doctype html><body style="margin:0"><div id=e contenteditable style="font:16px monospace">x</div><input id=f><div style="height:3000px"></div>`)
	defer done()
	ctx := context.Background()
	show := func() string {
		return evalString(t, p, `() => JSON.stringify([scrollY, e.innerHTML, document.activeElement.id])`, nil)
	}
	if err := p.Locator("#e").Focus(ctx); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"Space", "ArrowDown", "ArrowUp", "End", "Home", "ArrowRight", "PageDown", "PageUp"} {
		if err := p.Keyboard().Press(ctx, k); err != nil {
			t.Fatal(err)
		}
		if got := show(); got != `[0,"&nbsp;x","e"]` {
			t.Errorf("after %s: got %s, Chrome gives [0,\"&nbsp;x\",\"e\"]", k, got)
		}
	}
	evalString(t, p, "() => { scrollTo(0, 0); document.activeElement.blur(); }", nil)
	if err := pressSettled(p, "Space"); err != nil {
		t.Fatal(err)
	}
	if got := show(); got != `[630,"&nbsp;x",""]` {
		t.Errorf("Space on the body: got %s, Chrome gives [630,\"&nbsp;x\",\"\"]", got)
	}
}

// TestEditBlocksChrome edits content whose blocks are blocks by their
// display, an inline-level div, a span that is a block or an element not
// rendered, as each case of testdata/blocks/blocks.json does, and compares
// the content, the selection and the input events after with Chrome 143's
// (zz_loc/cases.mjs).
func TestEditBlocksChrome(t *testing.T) {
	chromeCases(t, "testdata/blocks/blocks", nil, ContextOptions{}, "")
}

// TestEditSplitChrome presses Enter at the ends, starts and middles of
// paragraphs in inline elements, links, headings, list items and nested
// divs, then types, and types at links' edges and by white space that
// collapses away, and checks the content, the caret and the events
// against Chrome's.
func TestEditSplitChrome(t *testing.T) {
	chromeCases(t, "testdata/split/split", nil, ContextOptions{}, "")
}

// TestEditHostsChrome clicks in, focuses and types in editing hosts in
// editing hosts, in one in an element whose content is not editable, in
// the page in design mode, and in a host scrolled to, and reads elements'
// tabIndex, against Chrome's: only an editing host is focusable for being
// editable, and the mouse places the caret by the point it is at.
func TestEditHostsChrome(t *testing.T) {
	chromeCases(t, "testdata/hosts/hosts", nil, ContextOptions{}, "")
}

// TestImageCaretChrome moves the caret by characters, lines and their
// ends, clicks and edits around images, alone on their lines and among
// text, and checks the selection and content after each step against
// Chrome's.
func TestImageCaretChrome(t *testing.T) {
	chromeCases(t, "testdata/imgcaret/imgcaret", nil, ContextOptions{}, "")
}

// TestInlineBlockCaretChrome moves the caret by characters and line ends
// over inline blocks, empty and holding text, with no size, nested and
// in bold, types, deletes and clicks in them, and checks the selection
// and content after each step against Chrome's.
func TestInlineBlockCaretChrome(t *testing.T) {
	chromeCases(t, "testdata/ibcaret/ibcaret", nil, ContextOptions{}, "")
}

// TestFrameEditChrome edits the content of a frame with no src, in design
// mode or in a host, and of the page in design mode, as each case of
// testdata/frameedit/frameedit.json does, and compares the frame's
// content, its selection, the events and where focus is after with
// Chrome 143's (zz_loc/cases.mjs).
func TestFrameEditChrome(t *testing.T) {
	linuxKeys(t)
	chromeCases(t, "testdata/frameedit/frameedit", nil, ContextOptions{}, "")
}

// TestSelectionEventsChrome changes the selection of the document and of
// text fields by script, keys and the mouse, and checks the
// selectionchange, selectstart and select events Chrome fires for each.
func TestSelectionEventsChrome(t *testing.T) {
	chromeCases(t, "testdata/selevents/selevents", nil, ContextOptions{}, "")
}

// TestMouseSelectionChrome checks the selection the mouse makes outside
// text fields against Chrome's: pressing, dragging, double and triple
// clicks and their drags, Shift with a click, editing hosts, links and
// user-select: none, a press in the selection, which drags it or clears
// it, and the events each fires.
func TestMouseSelectionChrome(t *testing.T) {
	chromeCases(t, "testdata/mousesel/mousesel", nil, ContextOptions{}, "")
}

// TestEditStyleChrome compares the white space of content editable as
// plain text, which Chrome keeps whatever its style says, with Chrome's.
func TestEditStyleChrome(t *testing.T) {
	chromeCases(t, "testdata/editstyle/editstyle", nil, ContextOptions{}, "")
}

// TestDropChrome drags as each case of testdata/drop/drop.json does, the
// selection, a text field's selection and a link, onto editable content
// and text fields, then undoes and redoes some, and compares the events,
// the content, the fields, the selection and focus after with Chrome's.
func TestDropChrome(t *testing.T) {
	linuxKeys(t)
	chromeCases(t, "testdata/drop/drop", nil, ContextOptions{}, "")
}

// TestCopyTextChrome checks a selection's toString and the text copying
// it puts on the clipboard against Chrome's: across blocks and paragraphs,
// text fields, user-select: none, text-transform, a table, lists, pre,
// hidden content and images.
func TestCopyTextChrome(t *testing.T) {
	linuxKeys(t)
	chromeCases(t, "testdata/copytext/copytext", nil, ContextOptions{Permissions: []string{"clipboard-read"}}, "")
}
