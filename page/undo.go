package page

import (
	"math"
	"runtime"
	"strconv"
)

// The edits a user can undo are a page's history of steps, as Chrome
// keeps them for a document: each edit of a text field, or of content a
// contenteditable attribute makes editable, is a step, typing going on in
// the step it started until the selection is set, even where it was,
// focus moves or another step comes, up to 1000 steps. Undoing a step
// puts back what it changed and the selection before it, and redoing it
// makes the change again with the selection after it. A text field's
// step is its value and selection; an editing host's is kept by the
// page's scripts (js/prelude.js), which the page has undo and redo it by
// OnEdit.

const maxUndo = 1000

// undoStep is a step: of text field n, its state before and after it, or
// of editing host n, the step its scripts keep as id, or a drag and
// drop's onto n, which drop has, its scripts keeping its selection as
// id. typing is the kind of typing that goes on in it while it is open:
// "insert", "delete" or "forwardDelete".
type undoStep struct {
	n             Node
	id            int
	before, after fieldState
	typing        string
	drop          *dropStep
}

// dropStep is what a drag and drop changes, as Chrome makes it one step:
// the steps of its edits, in order, the field or host the selection was
// in before it, where undoing and redoing it fire beforeinput, if it was
// in one, and the one it went in, with their states, of those that are
// fields.
type dropStep struct {
	parts         []undoStep
	start, end    Node
	before, after fieldState
}

// fieldState is a text field's value and selection.
type fieldState struct {
	v          string
	start, end int
	back       bool
}

func (p *Page) fieldState(t Node) fieldState {
	s := p.selOf(t)
	return fieldState{t.Value(), s.start, s.end, s.back}
}

// typingKind is the kind of typing an edit of a text field is that
// inserts text or, by the sign of del, deletes.
func typingKind(del int) string {
	switch {
	case del < 0:
		return "delete"
	case del > 0:
		return "forwardDelete"
	}
	return "insert"
}

// typed notes an edit of text field t, of typing kind, from state before,
// as more of the step typing goes on in, if it is t's and open and the
// field is as it left it and text joins any typing and a delete one of
// the same kind, as Chrome's TypingCommand has it, or else as a step.
func (p *Page) typed(t Node, before fieldState, kind string) {
	after := p.fieldState(t)
	if n := len(p.undos); n > 0 {
		top := &p.undos[n-1]
		if top.id == 0 && top.n.ref() == t.ref() && top.typing != "" && (kind == "insert" || top.typing == kind) && top.after == before {
			top.after, top.typing = after, kind
			return
		}
	}
	p.pushUndo(undoStep{n: t, before: before, after: after, typing: kind})
}

// closeTyping ends the typing that goes on in the history's last step.
func (p *Page) closeTyping() {
	if n := len(p.undos); n > 0 {
		p.undos[n-1].typing = ""
	}
}

// PushUndo adds the step editing host n's scripts keep as id to the
// history, the steps undone since it was last added forgotten.
func (p *Page) PushUndo(n Node, id int) {
	p.pushUndo(undoStep{n: n, id: id})
}

func (p *Page) pushUndo(s undoStep) {
	if p.dropping != nil {
		p.dropping.parts = append(p.dropping.parts, s)
		return
	}
	p.forget(p.redos)
	p.redos = nil
	if len(p.undos) == maxUndo {
		p.forget(p.undos[:1])
		p.undos = append(p.undos[:0], p.undos[1:]...)
	}
	p.undos = append(p.undos, s)
}

// forget tells the scripts of the hosts of steps that the history no
// longer has them.
func (p *Page) forget(steps []undoStep) {
	for _, s := range steps {
		if s.id != 0 && p.onEdit != nil {
			p.onEdit(s.n, "historyForget", strconv.Itoa(s.id))
		}
		if s.drop != nil {
			p.forget(s.drop.parts)
		}
	}
}

// UndoTop is the id of the step of an editing host's scripts that is the
// last of the history, or 0 if the last is not one.
func (p *Page) UndoTop() int {
	if n := len(p.undos); n > 0 {
		return p.undos[n-1].id
	}
	return 0
}

// CanUndo reports whether there is a step to undo, or with redo, to redo.
func (p *Page) CanUndo(redo bool) bool {
	if redo {
		return len(p.redos) > 0
	}
	return len(p.undos) > 0
}

// History undoes the last step of the history, or with redo redoes the
// last undone, reporting whether there was one, firing input with input
// type historyUndo or historyRedo at its field or host after, as
// document.execCommand does.
func (p *Page) History(redo bool) bool { return p.history(redo, false) }

// history is History, or from a key, which fires a beforeinput that can
// cancel it first.
func (p *Page) history(redo, key bool) bool {
	from, to, typ := &p.undos, &p.redos, "historyUndo"
	if redo {
		from, to, typ = &p.redos, &p.undos, "historyRedo"
	}
	n := len(*from)
	if n == 0 {
		return false
	}
	s := (*from)[n-1]
	at := s.n
	if s.drop != nil {
		at = s.drop.start
	}
	if key && !at.IsZero() && !at.Dispatch(&Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: typ}) {
		return true
	}
	if n = len(*from); n == 0 || (*from)[n-1] != s {
		return true
	}
	*from = (*from)[:n-1]
	s.typing = ""
	*to = append(*to, s)
	if s.drop != nil {
		p.replayDrop(s, redo, typ)
		return true
	}
	if s.id != 0 {
		if p.onEdit != nil {
			p.onEdit(s.n, typ, strconv.Itoa(s.id))
		}
		return true
	}
	p.restoreField(s, redo)
	s.n.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: typ})
	return true
}

// restoreField puts text field step s's field as it was before it, or
// with redo after it, and focuses it, if its value is still what the
// step left: one a script set since keeps its value.
func (p *Page) restoreField(s undoStep, redo bool) {
	if !p.restoreValue(s, redo) {
		return
	}
	to := s.before
	if redo {
		to = s.after
	}
	p.selectIn(s.n, to)
}

// restoreValue puts the value of text field step s's field as it was
// before it, or with redo after it, if it is still what the step left,
// reporting whether it was.
func (p *Page) restoreValue(s undoStep, redo bool) bool {
	from, to := s.after, s.before
	if redo {
		from, to = s.before, s.after
	}
	t := s.n
	if !t.IsConnected() || t.Value() != from.v {
		return false
	}
	p.noteEdit(t)
	if p.doc.EditValue(t.ref(), []byte(to.v)) {
		p.attrChanged(t.ref(), "value")
	}
	return true
}

// selectIn selects in text field t as state st has it and focuses it,
// the document's selection its own.
func (p *Page) selectIn(t Node, st fieldState) {
	sel := p.selOf(t)
	sel.start, sel.end, sel.back, sel.goal, sel.reveal, sel.typed = st.start, st.end, st.back, math.NaN(), true, false
	p.selMoved(sel)
	p.holdSelection(t)
}

// holdSelection focuses text field t, the document's selection its own,
// as setting the selection in it does.
func (p *Page) holdSelection(t Node) {
	t.Focus()
	if p.onEdit != nil && p.Focused() == t {
		p.onEdit(t, "fieldSelected", "")
	}
}

// beginDrop begins the step a drag and drop onto t makes of its edits,
// from the selection where it is, returning what ends it, which adds
// the step to the history if the drop made an edit.
func (p *Page) beginDrop(t Node) func() {
	g := &dropStep{}
	s := undoStep{n: t, drop: g}
	p.dropping = g
	p.onEdit(t, "dropBegins", "")
	s.id = p.dropID
	return func() {
		p.dropping = nil
		if len(g.parts) == 0 {
			p.forget([]undoStep{s})
			return
		}
		p.onEdit(t, "dropEnds", strconv.Itoa(s.id))
		g.end = t
		if t.IsTextField() {
			g.after = p.fieldState(t)
		} else {
			g.end = t.EditingHost()
		}
		p.pushUndo(s)
	}
}

// DropBegins is told by the page's scripts, as a drag and drop begins,
// the id they keep the selection as and the field or host it is in, if
// it is in one.
func (p *Page) DropBegins(id int, start Node) {
	if g := p.dropping; g != nil {
		p.dropID, g.start = id, start
		if start.IsTextField() {
			g.before = p.fieldState(start)
		}
	}
}

// replayDrop undoes drag and drop step s, or with redo redoes it, as
// Chrome does: the steps it is made of, the selection put back where it
// was before it, or after, and input of type typ at the field or host
// it was in, then at the one it went in.
func (p *Page) replayDrop(s undoStep, redo bool, typ string) {
	g, op, sel := s.drop, "historyReplayUndo", "historySelectUndo"
	if redo {
		op, sel = "historyReplayRedo", "historySelectRedo"
	}
	for i := range g.parts {
		part := g.parts[len(g.parts)-1-i]
		if redo {
			part = g.parts[i]
		}
		if part.id != 0 {
			p.onEdit(part.n, op, strconv.Itoa(part.id))
		} else {
			p.restoreValue(part, redo)
		}
	}
	at, st := g.start, g.before
	if redo {
		at, st = g.end, g.after
	}
	switch {
	case !at.IsTextField() || !at.IsConnected():
		p.onEdit(s.n, sel, strconv.Itoa(s.id))
	case at.Value() == st.v:
		p.selectIn(at, st)
	default:
		p.holdSelection(at)
	}
	if !g.start.IsZero() {
		g.start.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: typ})
	}
	if !g.end.IsZero() && g.end != g.start {
		g.end.Dispatch(&Event{Type: "input", Bubbles: true, Trusted: true, InputType: typ})
	}
}

// historyKey reports whether key with modifiers m undoes or redoes, as
// Chrome binds them: Control+Z undoes, and Control+Shift+Z and, but on
// macOS, Control+Y redo, Command for Control on macOS.
func historyKey(key string, m Mods) (redo, ok bool) {
	m = command(m)
	switch {
	case m == Mods{Ctrl: true} && (key == "z" || key == "Z"):
		return false, true
	case m == Mods{Ctrl: true, Shift: true} && (key == "z" || key == "Z"), m == Mods{Ctrl: true} && (key == "y" || key == "Y") && runtime.GOOS != "darwin":
		return true, true
	}
	return false, false
}
