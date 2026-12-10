package browser

import (
	"context"
	"encoding/json"
	"testing"
)

// TestFieldSelectionChrome checks the document's selection around text
// fields against Chrome 143's under Playwright 1.58
// (zz_loc/undo/fieldsel.mjs): while a field has it, from focus, script
// setting its selection while it is focused, or select(), which focuses
// it, the selection is a caret before the field, with the field's
// selection's type and text, kept when it loses focus, until the
// document's selection moves.
func TestFieldSelectionChrome(t *testing.T) {
	ctx := context.Background()
	p, done := editPage(t, `<!doctype html><div id=e contenteditable>abc</div><p id=q>text <input id=i value=hello> more</p><textarea id=t>ta</textarea>`)
	defer done()
	var got []string
	show := func(name string) {
		got = append(got, evalString(t, p, `name => {
			const s = getSelection();
			const d = n => n ? (n.id || n.nodeName) : 'null';
			let r = '';
			if (s.rangeCount) { const g = s.getRangeAt(0); r = ' range ' + d(g.startContainer) + ':' + g.startOffset + '-' + d(g.endContainer) + ':' + g.endOffset; }
			return name + ': ' + s.type + ' ' + s.rangeCount + ' ' + d(s.anchorNode) + ':' + s.anchorOffset + ' ' + d(s.focusNode) + ':' + s.focusOffset + ' "' + s.toString() + '" ' + s.isCollapsed + r + ' active ' + d(document.activeElement);
		}`, name))
	}
	ev := func(src string) {
		t.Helper()
		if _, err := p.Evaluate(ctx, "src => (0, eval)(src)", src); err != nil {
			t.Fatal(err)
		}
	}
	show("start")
	ev("document.getElementById('i').focus()")
	show("focus field")
	ev("document.getElementById('i').setSelectionRange(1, 3)")
	show("field range")
	ev("document.getElementById('i').blur()")
	show("blur field")
	ev("{ const e = document.getElementById('e'); e.focus(); getSelection().collapse(e.firstChild, 2); }")
	show("host caret")
	ev("document.getElementById('t').focus()")
	show("focus textarea")
	ev("document.getElementById('t').select()")
	show("textarea select")
	ev("getSelection().removeAllRanges()")
	show("remove in textarea")
	ev("document.getElementById('t').setSelectionRange(0, 1)")
	show("textarea set after remove")
	ev("{ const q = document.getElementById('q'); getSelection().collapse(q.firstChild, 2); }")
	show("collapse doc while field focused")
	ev("document.getElementById('i').focus(); document.getElementById('i').setSelectionRange(2, 2)")
	if err := p.Keyboard().Type(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	show("typed in field")
	v, err := p.Evaluate(ctx, "() => { const r = document.getElementById('i').getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2]; }", nil)
	if err != nil {
		t.Fatal(err)
	}
	var xy [2]float64
	if err := json.Unmarshal(v, &xy); err != nil {
		t.Fatal(err)
	}
	if err := p.Mouse().Click(ctx, xy[0], xy[1]); err != nil {
		t.Fatal(err)
	}
	show("click field")
	ev("document.getElementById('i').select()")
	show("select() focused")
	ev("document.activeElement.blur(); document.getElementById('t').select()")
	show("select() unfocused textarea")
	ev("document.getElementById('t').setSelectionRange(1, 2)")
	show("setSelectionRange unfocused")
	compareSteps(t, []string{
		`start: None 0 null:0 null:0 "" true active BODY`,
		`focus field: Caret 1 q:1 q:1 "" true range q:1-q:1 active i`,
		`field range: Range 1 q:1 q:1 "el" true range q:1-q:1 active i`,
		`blur field: Range 1 q:1 q:1 "el" true range q:1-q:1 active BODY`,
		`host caret: Caret 1 #text:2 #text:2 "" true range #text:2-#text:2 active e`,
		`focus textarea: Caret 1 BODY:2 BODY:2 "" true range BODY:2-BODY:2 active t`,
		`textarea select: Range 1 BODY:2 BODY:2 "ta" true range BODY:2-BODY:2 active t`,
		`remove in textarea: None 0 null:0 null:0 "" true active t`,
		`textarea set after remove: Range 1 BODY:2 BODY:2 "t" true range BODY:2-BODY:2 active t`,
		`collapse doc while field focused: Caret 1 #text:2 #text:2 "" true range #text:2-#text:2 active t`,
		`typed in field: Caret 1 q:1 q:1 "" true range q:1-q:1 active i`,
		`click field: Caret 1 q:1 q:1 "" true range q:1-q:1 active i`,
		`select() focused: Range 1 q:1 q:1 "hexllo" true range q:1-q:1 active i`,
		`select() unfocused textarea: Range 1 BODY:2 BODY:2 "ta" true range BODY:2-BODY:2 active t`,
		`setSelectionRange unfocused: Range 1 BODY:2 BODY:2 "a" true range BODY:2-BODY:2 active t`,
	}, got)
}
