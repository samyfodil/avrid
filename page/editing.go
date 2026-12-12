package page

import (
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// The content a contenteditable attribute makes editable, unlike a text
// field's value, is edited by the page's scripts (js/prelude.js), as the
// document's selection is theirs; the page has them do what the user
// does.

// OnEdit sets fn to edit the content of editing host n as op says, on the
// document's selection: an edit of the input type op, inserting data for
// insertText, which fires input at n if it changed the content;
// "insertLines", which inserts data as insertText does a line at a time,
// a paragraph between, firing input for each; "historyUndo" and
// "historyRedo", which undo and redo the step of n numbered data, firing
// input, and "historyForget", which forgets it; "fieldSelected", which has
// the document's selection be that of text field n, which took focus;
// "focus", which puts the caret at n's start unless the
// selection is in n; "selectAll", which selects all of n; "select", which
// selects what is in n itself, an editable element in a host; "move",
// which moves the caret as key data does, extending the selection if
// data ends in "+shift"; "press", for a press of the main button on n,
// any node, at point data, "x y" in px of the viewport, then 1 with Shift
// or 0, then the clicks in a row, which selects there as Chrome does and
// reports whether a drag may go on to select; "drag", which moves the
// focus of a selection that press began to point data; and "release",
// which ends it at point data over n. fn reports whether an edit changed
// the content, or for "press" what it reports. It fires input as each
// listener's microtasks run when it returns, as for an event the page
// dispatches.
func (p *Page) OnEdit(fn func(n Node, op, data string) bool) { p.onEdit = fn }

// EditingHost is the element whose content, with n, is editable by its
// contenteditable attribute or its document's design mode: the farthest
// from n of the editable elements it is in or is, but no farther than
// the body, as in Chrome, if it is in one and is not a text field.
func (n Node) EditingHost() Node {
	if !n.node() {
		return Node{}
	}
	e := n
	if e.Type() != ElementNode {
		e = e.Parent()
	}
	if e.IsZero() || n.IsTextField() || !e.IsContentEditable() {
		return Node{}
	}
	for p := e.Parent(); !p.IsZero() && p.Type() == ElementNode && !n.p.doc.IsHTML(e.ref(), dom.TagBody) && p.IsContentEditable(); p = p.Parent() {
		e = p
	}
	return e
}

// plainOnly reports whether editing host h takes plain text alone, its
// line breaks as characters.
func (h Node) plainOnly() bool {
	v, _ := h.Attr("contenteditable")
	return strings.EqualFold(strings.TrimSpace(v), "plaintext-only")
}

// Select selects all of text field n's value, or what is in editable
// element n, as a program does before it replaces it, reporting whether
// a text field's selection changed.
func (n Node) Select() bool {
	switch {
	case n.IsTextField():
		return n.SetSelection(0, len(n.Value()), false)
	case n.p.onEdit != nil && !n.EditingHost().IsZero() && !n.p.doc.IsHTML(n.ref(), dom.TagInput):
		n.p.onEdit(n, "select", "")
	}
	return false
}

// editKey does what key, pressed at t in editing host h, does there:
// moves the caret, selects all, or edits as the input type it stands
// for, as Chrome does.
func (p *Page) editKey(t, h Node, key, code string, repeat bool, m Mods) {
	typ, text := "", ""
	switch {
	case key == "ArrowLeft" || key == "ArrowRight" || key == "ArrowUp" || key == "ArrowDown" || key == "Home" || key == "End":
		if m.Shift {
			key += "+shift"
		}
		p.onEdit(h, "move", key)
		return
	case (key == "a" || key == "A") && (m.Ctrl || m.Meta):
		p.onEdit(h, "selectAll", "")
		return
	case formatKeys[key] != "" && command(m) == Mods{Ctrl: true}:
		if h.plainOnly() {
			return
		}
		typ = formatKeys[key]
	case utf8.RuneCountInString(key) == 1 && !m.Ctrl && !m.Meta:
		typ, text = "insertText", key
	case key == "Enter":
		typ = "insertParagraph"
		if m.Shift || h.plainOnly() {
			typ = "insertLineBreak"
		}
	case key == "Backspace":
		typ = "deleteContentBackward"
	case key == "Delete":
		typ = "deleteContentForward"
	default:
		return
	}
	if (text != "" || key == "Enter") && !t.Dispatch(&Event{Type: "keypress", Bubbles: true, Cancelable: true, Trusted: true, Key: key, Code: code, Repeat: repeat, Mods: m}) {
		return
	}
	if p.beforeEdit(h, typ, text) {
		p.onEdit(h, typ, text)
	}
}

// formatKeys are the input types of the keys that style text with Ctrl,
// as Chrome binds them on Linux and Windows.
var formatKeys = map[string]string{"b": "formatBold", "i": "formatItalic", "u": "formatUnderline"}

// beforeEdit fires beforeinput at editing host h for an edit of type typ
// inserting data, reporting whether it was not canceled.
func (p *Page) beforeEdit(h Node, typ, data string) bool {
	return h.Dispatch(&Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: typ, InputData: data})
}

// insertEdit puts s in place of the selection in editing host h, as
// InsertText does in a text area: a paragraph for each line break, even
// where h takes plain text, as Chrome makes one, each part with its input
// event.
func (p *Page) insertEdit(h Node, s string) {
	if p.beforeEdit(h, "insertText", s) {
		p.onEdit(h, "insertLines", s)
	}
}

// pressEdit selects as the main button's press, its clicks-th in a row,
// at x, y on node n does, with Shift if extend, and reports whether the
// press may go on to select as the mouse drags.
func (p *Page) pressEdit(n Node, x, y float64, extend bool, clicks int) bool {
	shift := " 0 "
	if extend {
		shift = " 1 "
	}
	return p.onEdit(n, "press", editPoint(n, x, y)+shift+strconv.Itoa(clicks))
}

// editPoint is page point (x, y) in the client coordinates of the
// document n is in, as its editing takes points: from the corner of its
// viewport, the page's or an about:blank frame's.
func editPoint(n Node, x, y float64) string {
	ox, oy := n.ClientOrigin()
	x, y = x-ox, y-oy
	return strconv.FormatFloat(x, 'g', -1, 64) + " " + strconv.FormatFloat(y, 'g', -1, 64)
}

// DragSelection has the main button's press in the selection drag it, if
// the mouse moves far enough: from node n, carrying html and text as its
// markup and text, the selection in editing host host, if it is not
// zero.
func (n Node) DragSelection(html, text string, host Node) {
	p := n.p
	if !p.events.dragFrom.IsZero() || p.events.held&1 == 0 {
		return
	}
	p.events.dragFrom, p.events.dragData, p.events.dragHost = n, [][2]string{{"text/html", html}, {"text/plain", text}}, host
}

// DeleteDragged takes the selection of the text field the drag in
// progress is from out of it, as dropping it elsewhere moves it.
func (p *Page) DeleteDragged() {
	if d := p.events.drag; d != nil && d.fromSel && d.src.IsTextField() {
		d.src.ClipboardEdit("deleteByDrag", "", false)
	}
}

// dropEdit makes the edit of dropping drag d at (x, y) on t, which takes
// it, as Chrome concludes an edit drag: textInput, which can cancel it,
// at a text field t, then if move, the selection dragged taken from
// where it was, then the text d carries, if it carries any, put at the
// point, selected; in content, what the page's scripts make of it.
func (p *Page) dropEdit(d *dragging, t Node, x, y float64, move bool) {
	if p.onEdit == nil {
		return
	}
	defer p.beginDrop(t)()
	if !t.IsTextField() {
		p.onEdit(t, "drop", editPoint(t, x, y)+" "+strconv.Itoa(boolInt(move))+" "+strconv.Itoa(boolInt(d.src.IsTextField())))
		return
	}
	text := d.data.Data("text/plain")
	if !p.onEdit(t, "textInput", text) || text == "" {
		return
	}
	at := -1
	switch {
	case move && d.src.IsTextField():
		if d.src == t {
			at, _ = p.fieldOffsetAt(t, x, y)
		}
		a, b, _ := d.src.Selection()
		d.src.ClipboardEdit("deleteByDrag", "", false)
		if at >= b {
			at -= b - a
		}
	case move && !d.host.IsZero():
		p.onEdit(d.host, "dragDelete", "")
	}
	if at < 0 {
		p.setFocus(t, false)
		o, ok := p.fieldOffsetAt(t, x, y)
		if !ok {
			return
		}
		at = o
	}
	if !t.IsConnected() || !t.editable() {
		return
	}
	p.selectField(t, at, at)
	if !t.Dispatch(&Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: "insertFromDrop", InputData: text}) || !t.IsConnected() {
		return
	}
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	if !p.doc.IsHTML(t.ref(), dom.TagTextarea) {
		text = strings.ReplaceAll(text, "\n", " ")
	}
	in, ok := p.replace(t, text, 0, true)
	if !ok {
		return
	}
	p.selectField(t, at, at+len(in))
	t.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: "insertFromDrop", InputData: in})
}

// BoxLevel is what element n's box is to editing, as Chrome has it: 2 if
// it is block-level or a table's part, a block, 1 if it is inline-level
// or display: contents, 0 if n is not rendered, and -1 if n is not in the
// page for its style to say.
func (n Node) BoxLevel() int {
	if m, ok := n.viewed(); ok {
		var out int
		m.p.in(func() { out = m.BoxLevel() })
		return out
	}
	if !n.inPage() || !n.p.doc.IsElement(n.ref()) || !n.p.styleNow() {
		return -1
	}
	s := n.p.renderedStyle(n.ref())
	switch {
	case s == nil || s.Display == style.DisplayNone:
		return 0
	case s.Display.BlockLevel() || s.Display.TablePart():
		return 2
	}
	return 1
}

// clipboardKey is the clipboard's op that key with modifiers m does, as
// Chrome binds them: Control+C and Control+Insert copy, Control+X and
// Shift+Delete cut, Control+V and Shift+Insert paste, and Control+Shift+V
// pastes plain text, Command for Control on macOS.
func clipboardKey(key string, m Mods) string {
	m = command(m)
	ctrl, shift := m == Mods{Ctrl: true}, m == Mods{Shift: true}
	switch {
	case ctrl && (key == "c" || key == "C" || key == "Insert"):
		return "copy"
	case ctrl && (key == "x" || key == "X"), shift && key == "Delete":
		return "cut"
	case ctrl && (key == "v" || key == "V"), shift && key == "Insert":
		return "paste"
	case m == Mods{Ctrl: true, Shift: true} && (key == "v" || key == "V"):
		return "pastePlain"
	}
	return ""
}

// ClipboardEdit makes the edit of text field n that a cut or a paste
// asks, of input type typ: deleteByCut deleting the selection, or
// insertFromPaste putting text data in its place, its line breaks as the
// field takes them and as much of it as the field's maxlength lets in,
// each a step of its own in the history. Unless quiet, as for
// execCommand, beforeinput fires first, which can cancel it; input fires
// after. It reports whether n is a field the user can edit.
func (n Node) ClipboardEdit(typ, data string, quiet bool) bool {
	if !n.IsTextField() || !n.editable() {
		return false
	}
	p := n.p
	if !quiet {
		d := data
		if typ != "insertFromPaste" {
			d = ""
		}
		if !n.Dispatch(&Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: typ, InputData: d}) {
			return true
		}
	}
	text := ""
	if typ == "insertFromPaste" {
		text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(data)
		if !p.doc.IsHTML(n.ref(), dom.TagTextarea) {
			text = strings.ReplaceAll(text, "\n", " ")
		}
	}
	text, ok := p.replace(n, text, 0, true)
	if ok || typ == "insertFromPaste" {
		n.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: typ, InputData: text})
	}
	return true
}

// ExecEdit makes the edit of input type typ, inserting data, that
// document.execCommand asks of text field n, which it reports whether it
// takes: with no beforeinput, and input if the value changed.
func (n Node) ExecEdit(typ, data string) bool {
	if !n.IsTextField() || !n.editable() {
		return false
	}
	p := n.p
	text, del := data, 0
	switch typ {
	case "insertText":
	case "deleteContentBackward":
		text, del = "", -1
	case "deleteContentForward":
		text, del = "", 1
	case "insertLineBreak", "insertParagraph":
		if !p.doc.IsHTML(n.ref(), dom.TagTextarea) {
			return true
		}
		text = "\n"
	default:
		return false
	}
	if p.edit(n, text, del) {
		if typ != "insertText" {
			data = ""
		}
		n.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: typ, InputData: data})
	}
	return true
}

// command is m with Command and Control swapped on macOS, where Chrome
// binds to Command the editing commands it binds to Control elsewhere.
func command(m Mods) Mods {
	if runtime.GOOS == "darwin" {
		m.Ctrl, m.Meta = m.Meta, m.Ctrl
	}
	return m
}
