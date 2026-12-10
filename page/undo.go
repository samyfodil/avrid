package page

import (
	"math"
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
// of editing host n, the step its scripts keep as id. typing is the kind
// of typing that goes on in it while it is open: "insert", "delete" or
// "forwardDelete".
type undoStep struct {
	n             Node
	id            int
	before, after fieldState
	typing        string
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
	if key && !s.n.Dispatch(&Event{Type: "beforeinput", Bubbles: true, Cancelable: true, Trusted: true, InputType: typ}) {
		return true
	}
	if n = len(*from); n == 0 || (*from)[n-1] != s {
		return true
	}
	*from = (*from)[:n-1]
	s.typing = ""
	*to = append(*to, s)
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
	from, to := s.after, s.before
	if redo {
		from, to = s.before, s.after
	}
	t := s.n
	if !t.IsConnected() || t.Value() != from.v {
		return
	}
	p.noteEdit(t)
	if p.doc.EditValue(t.ref(), []byte(to.v)) {
		p.attrChanged(t.ref(), "value")
	}
	sel := p.selOf(t)
	sel.start, sel.end, sel.back, sel.goal, sel.reveal = to.start, to.end, to.back, math.NaN(), true
	p.selMoved(sel)
	t.Focus()
}

// historyKey reports whether key with modifiers m undoes or redoes, as
// Chrome binds them on Linux and Windows: Control+Z undoes, and
// Control+Shift+Z and Control+Y redo.
func historyKey(key string, m Mods) (redo, ok bool) {
	switch {
	case m == Mods{Ctrl: true} && (key == "z" || key == "Z"):
		return false, true
	case m == Mods{Ctrl: true, Shift: true} && (key == "z" || key == "Z"), m == Mods{Ctrl: true} && (key == "y" || key == "Y"):
		return true, true
	}
	return false, false
}
