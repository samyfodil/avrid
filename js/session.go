package js

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/page"
)

// The session history of a top-level window is joint, as HTML's
// traversable navigable and Chrome's NavigationController have it: each of
// its steps holds an entry of the window's own document and one of each
// of its frames', and a frame's navigations after its first load make
// steps of their own, which history.length counts in each of the
// documents and history.go in any of them traverses, taking each window
// whose entry differs at the step gone to there.

// session is the joint session history of a top-level window's
// document: its steps, the one it is at, how many entries of later
// documents follow them, the count of the frames' documents it numbers,
// and the entries of their own each had when it was left, by number, to
// load it again with.
type session struct {
	steps []step
	at    int
	after int
	docs  int
	left  map[int][]Entry
}

// step is a step of the joint session history: the index of the
// top-level document's own entry at it, and the entry of each frame, by
// its path: those of the frames it is in, then its own name, or its
// place among its document's iframes if it has none, as Chrome names
// frames uniquely to find them again in a document loaded again.
type step struct {
	top    int
	frames map[string]frameEntry
}

// frameEntry is a frame's entry at a step: its document, by its number in
// the session, and the index of the document's own entry. A document a
// traversal loads again keeps the number, as Chrome keeps its document
// sequence number, and the entries of its own.
type frameEntry struct{ doc, i int }

// with is frames, which steps share, with frame at e, and none of the
// frames in its document unless keep is set.
func with(frames map[string]frameEntry, frame string, e frameEntry, keep bool) map[string]frameEntry {
	m := maps.Clone(frames)
	if m == nil {
		m = map[string]frameEntry{}
	}
	if !keep {
		maps.DeleteFunc(m, func(k string, _ frameEntry) bool { return strings.HasPrefix(k, frame+"/") })
	}
	m[frame] = e
	return m
}

// framePath is the path of frame element el of r's document in the
// session history.
func (r *Runtime) framePath(el page.Node) string {
	name, _ := el.Attr("name")
	if name == "" {
		els, _ := r.page.Document().QuerySelectorAll("iframe")
		name = "#" + strconv.Itoa(slices.Index(els, el))
	}
	return r.atPath + "/" + name
}

// joint is the joint session history of the top-level window r is in.
func (r *Runtime) joint() *session {
	t := r.top()
	if t.sess == nil {
		t.sess = &session{steps: []step{{}}, after: len(t.opt.History.After)}
	}
	return t.sess
}

// pushStep makes s the step after the current one, dropping those after
// it and the entries of later documents, as a new navigation does; for a
// frame's, the browser is told, as the page's own tell it.
func (r *Runtime) pushStep(s step, frame bool) {
	t, j := r.top(), r.joint()
	j.steps = append(j.steps[:j.at+1], s)
	j.at++
	j.after = 0
	for doc := range j.left {
		if !j.has(doc) {
			delete(j.left, doc)
		}
	}
	if frame && t.opt.URLChanged != nil {
		t.opt.URLChanged(t.page.URL(), true)
	}
}

// committed keeps the joint session history in step with the document's
// own entries as it commits entry i of them: a new step for one pushed,
// else, for one traversed to outside the joint history, the step nearest
// the current one that has it.
func (r *Runtime) committed(push bool, i int) {
	j := r.joint()
	cur := j.steps[j.at]
	if r.parent == nil {
		switch {
		case push:
			r.pushStep(step{top: i, frames: cur.frames}, false)
		case cur.top != i:
			j.seek(func(s step) bool { return s.top == i })
		}
		return
	}
	at := frameEntry{doc: r.doc, i: i}
	if push {
		r.pushStep(step{top: cur.top, frames: with(cur.frames, r.atPath, at, true)}, true)
		return
	}
	if f, ok := cur.frames[r.atPath]; ok && f.doc == r.doc && f.i == i {
		return
	}
	if !j.seek(func(s step) bool { f, ok := s.frames[r.atPath]; return ok && f.doc == r.doc && f.i == i }) {
		j.steps[j.at].frames = with(cur.frames, r.atPath, at, true)
	}
}

// has reports whether a step has a frame at an entry of document doc.
func (j *session) has(doc int) bool {
	for _, s := range j.steps {
		for _, f := range s.frames {
			if f.doc == doc {
				return true
			}
		}
	}
	return false
}

// seek moves to the step nearest the current one that match holds for,
// reporting whether there is one.
func (j *session) seek(match func(step) bool) bool {
	for d := 1; d < len(j.steps); d++ {
		for _, k := range [2]int{j.at - d, j.at + d} {
			if k >= 0 && k < len(j.steps) && match(j.steps[k]) {
				j.at = k
				return true
			}
		}
	}
	return false
}

// frameArrived takes the document that frame fd of r's document now
// shows into the joint session history, as how has it: a new step, in
// place of the frame's entry at the current one, or as the entry
// traversed to, travel. It gives the document's number. The entries of
// the frames of the document it leaves go, but for a traversal, whose
// step has those the document's frames load.
func (r *Runtime) frameArrived(fd *frameDoc, how Handling, travel *frameEntry) int {
	if travel != nil {
		return travel.doc
	}
	j := r.joint()
	j.docs++
	at := frameEntry{doc: j.docs}
	cur := j.steps[j.at]
	if how == Push {
		r.pushStep(step{top: cur.top, frames: with(cur.frames, fd.path, at, false)}, true)
	} else {
		j.steps[j.at].frames = with(cur.frames, fd.path, at, false)
	}
	return at.doc
}

// leftFrame keeps the entries of its own the document frame fd shows
// has, as it is left, and those of its frames', to load them again with.
func (r *Runtime) leftFrame(fd *frameDoc) {
	if fd.rt == nil || fd.rt.doc == 0 {
		return
	}
	j := r.joint()
	if j.left == nil {
		j.left = map[int][]Entry{}
	}
	_, j.left[fd.rt.doc] = fd.rt.ownHistory()
	for _, sub := range fd.rt.frames {
		fd.rt.leftFrame(sub)
	}
}

// restoring is the entry of the session history frame fd, which has no
// document yet, is at in the current step, if that is one of a document
// left: as a document loaded by a traversal makes its frames, which load
// their entries rather than their src, as in Chrome.
func (r *Runtime) restoring(fd *frameDoc) *frameEntry {
	j := r.joint()
	f, ok := j.steps[j.at].frames[fd.path]
	if _, left := r.leftAs(f); !ok || !left {
		return nil
	}
	return &f
}

// leftAs is the session history a frame's document is loaded again with
// as a traversal to f loads it: the entries of its own it had, at f's.
func (r *Runtime) leftAs(f frameEntry) (History, bool) {
	own := r.joint().left[f.doc]
	if f.i >= len(own) {
		return History{}, false
	}
	return History{Own: own, OwnAt: f.i, Entry: own[f.i], How: Traverse}, true
}

// sessionLength is the length of the session history r's document is in,
// as history.length gives it.
func (r *Runtime) sessionLength() int {
	j := r.joint()
	return len(r.top().opt.History.Before) + len(j.steps) + j.after
}

// sessionGo goes delta steps through the joint session history from the
// document of caller, nil for a window of r's that has no entries of its
// own, as history.go(delta) does, giving the index of the entry of its
// own document it goes to, for it to traverse to itself, or -1. Beyond
// the steps of the top-level document, the browser goes to another.
func (r *Runtime) sessionGo(delta int, caller *Runtime) int {
	t, j := r.top(), r.joint()
	switch to := j.at + delta; {
	case to < 0:
		if t.opt.Traverse != nil {
			t.opt.Traverse(to)
		}
		return -1
	case to >= len(j.steps):
		if t.opt.Traverse != nil {
			t.opt.Traverse(to - len(j.steps) + 1)
		}
		return -1
	default:
		return t.travel(to, caller, false)
	}
}

// travel takes the joint session history of t's document to step to,
// each window whose entry differs there going to it: within its
// document, in a task of its own, or by loading the entry's document in
// its frame again, as Chrome does with no back/forward cache. A frame
// that has gone stays gone. The index of the entry of caller's document
// it goes to comes back, for it to traverse to itself, or -1.
func (t *Runtime) travel(to int, caller *Runtime, user bool) int {
	j := t.sess
	from, s := j.steps[j.at], j.steps[to]
	j.at = to
	own := -1
	goTo := func(rt *Runtime, i int) {
		if rt == caller {
			own = i
			return
		}
		rt.queueTask(func() { rt.call(rt.goHistory, rt.val(i), rt.val(user)) })
	}
	if s.top != from.top {
		goTo(t, s.top)
	}
	// A frame's path comes after those of the frames it is in, whose
	// documents, loaded again, load their frames' entries themselves.
	var reloaded []string
	for _, path := range slices.Sorted(maps.Keys(s.frames)) {
		f := s.frames[path]
		if was, ok := from.frames[path]; ok && was.doc == f.doc && was.i == f.i ||
			slices.ContainsFunc(reloaded, func(p string) bool { return strings.HasPrefix(path, p+"/") }) {
			continue
		}
		owner, fd := t.frameAt(path)
		switch {
		case fd == nil:
		case fd.rt != nil && fd.ready == nil && fd.rt.doc == f.doc:
			goTo(fd.rt, f.i)
		default:
			owner.reloadFrame(fd, f)
			reloaded = append(reloaded, path)
		}
	}
	return own
}

// frameAt is the frame at path, of r's document or its frames', and the
// runtime of the document it is in.
func (r *Runtime) frameAt(path string) (*Runtime, *frameDoc) {
	for _, fd := range r.frames {
		if fd.path == path {
			return r, fd
		}
		if fd.rt != nil && strings.HasPrefix(path, fd.path+"/") {
			return fd.rt.frameAt(path)
		}
	}
	return nil, nil
}

// reloadFrame loads in frame fd the document of its entry f again, as a
// traversal of the session history does: from the HTTP cache, fresh or
// not, with the state the entry kept.
func (r *Runtime) reloadFrame(fd *frameDoc, f frameEntry) {
	if h, ok := r.leftAs(f); ok {
		fd.travel = &f
		r.loadFrame(fd, h.Entry.URL, nil)
	}
}
