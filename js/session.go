package js

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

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
// load it again with; id identifies the document in its entries.
type session struct {
	steps []step
	at    int
	after int
	docs  int
	left  map[int][]Entry
	id    uint64
}

// docIDs numbers the top-level documents of the entries of session
// histories.
var docIDs atomic.Uint64

// ownIndex numbers the entries of a document's own steps has, in order,
// by the number each had.
func ownIndex(steps []Entry) map[int]int {
	var olds []int
	for _, e := range steps {
		olds = append(olds, e.Own)
	}
	slices.Sort(olds)
	m := map[int]int{}
	for _, o := range slices.Compact(olds) {
		m[o] = len(m)
	}
	return m
}

// ownSteps is h with the entries of its document's own that its steps
// have as Own, at the one it loads as, for a document a traversal loads
// again with more than the one entry.
func ownSteps(h History) History {
	if len(h.Own) > 0 || len(h.Steps) == 0 || len(h.Steps) == 1 && len(h.Steps[0].Frames) == 0 {
		return h
	}
	idx := ownIndex(h.Steps)
	own := make([]Entry, len(idx))
	set := make([]bool, len(idx))
	for k, e := range h.Steps {
		if i := idx[e.Own]; !set[i] || k == h.StepAt {
			own[i], set[i] = e, true
		}
	}
	h.Own, h.OwnAt = own, idx[h.Steps[h.StepAt].Own]
	return h
}

// step is a step of the joint session history: the index of the
// top-level document's own entry at it, and the entry of each frame, by
// its path, which framePath gives, unique in the page, as Chrome names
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

// scriptedFrames numbers the frames scripts make, for their paths.
var scriptedFrames atomic.Uint64

// framePath is the path of frame element el of r's document in the
// session history: its name, if no other frame of the page has it, else
// its place among the document's iframes, with a number after it if
// another frame has that path, as Chrome makes its frames' names unique.
// That of an iframe a script put in the document, as those of a
// document document.open made all are, is a number no other has, as
// Chrome names a frame made while a script runs
// (UniqueNameHelper::GenerateNameForNewChildFrame): a document a
// traversal loads again, whose scripts make it again, loads its src in it
// rather than the entry it was at.
func (r *Runtime) framePath(el page.Node) string {
	if el.Flags()&flagScripted != 0 || r.reopened {
		return r.atPath + "/*" + strconv.FormatUint(scriptedFrames.Add(1), 10)
	}
	names, paths := map[string]bool{}, map[string]bool{}
	note := func(rt *Runtime) {
		for _, fd := range rt.frames {
			names[fd.path[strings.LastIndexByte(fd.path, '/')+1:]] = true
			paths[fd.path] = true
		}
	}
	r.top().eachDoc(note)
	note(r)
	if name, _ := el.Attr("name"); name != "" && name != "_blank" && !names[name] && !paths[r.atPath+"/"+name] {
		return r.atPath + "/" + name
	}
	els, _ := r.page.Document().QuerySelectorAll("iframe")
	path := r.atPath + "/#" + strconv.Itoa(slices.Index(els, el))
	for k := 0; paths[path]; k++ {
		path = r.atPath + "/#" + strconv.Itoa(slices.Index(els, el)) + "~" + strconv.Itoa(k)
	}
	return path
}

// byScript marks iframes els as put in the document by a script.
func byScript(els []page.Node) {
	for _, el := range els {
		el.SetFlags(el.Flags() | flagScripted)
	}
}

// scripting runs run, a script the parser runs, marking the iframes put
// in the document meanwhile, by document.write too, as a script's.
func (r *Runtime) scripting(run func()) {
	was, _ := r.page.Document().QuerySelectorAll("iframe")
	run()
	now, _ := r.page.Document().QuerySelectorAll("iframe")
	for _, el := range now {
		if !slices.Contains(was, el) {
			byScript([]page.Node{el})
		}
	}
}

// joint is the joint session history of the top-level window r is in.
func (r *Runtime) joint() *session {
	t := r.top()
	if t.sess == nil {
		t.sess = &session{steps: []step{{}}, after: len(t.opt.History.After), id: docIDs.Add(1)}
		if h := t.opt.History; len(h.Own) > 0 && len(h.Steps) > 0 {
			t.sess.restore(h)
		}
	}
	return t.sess
}

// restore gives j the steps of h, of a document a traversal loads again,
// and the entries of its frames' documents, which its frames load again.
func (j *session) restore(h History) {
	idx := ownIndex(h.Steps)
	j.steps, j.at, j.left = make([]step, len(h.Steps)), h.StepAt, map[int][]Entry{}
	for k, e := range h.Steps {
		s := step{top: idx[e.Own]}
		for path, f := range e.Frames {
			s.frames = with(s.frames, path, frameEntry{doc: f.Doc, i: f.At}, true)
			j.left[f.Doc] = f.Own
			j.docs = max(j.docs, f.Doc)
		}
		j.steps[k] = s
	}
}

// history is the session history of top-level window r's document, its
// own entries own at at, as History gives it.
func (r *Runtime) history(at int, own []Entry) (int, []Entry) {
	j := r.joint()
	if len(own) == 0 {
		return at, own
	}
	live := map[int][]Entry{}
	entries := make([]Entry, len(j.steps))
	for k, s := range j.steps {
		e := own[min(s.top, len(own)-1)]
		e.Doc, e.Own = j.id, s.top
		for path, f := range s.frames {
			if e.Frames == nil {
				e.Frames = map[string]FrameEntry{}
			}
			e.Frames[path] = FrameEntry{Doc: f.doc, Own: r.frameOwn(path, f.doc, live), At: f.i}
		}
		entries[k] = e
	}
	return j.at, entries
}

// frameOwn is the entries of its own of the document doc of the frame
// at path: those it has now if the frame shows it, else those it had,
// live keeping those found.
func (r *Runtime) frameOwn(path string, doc int, live map[int][]Entry) []Entry {
	if own, ok := live[doc]; ok {
		return own
	}
	own := r.joint().left[doc]
	if _, fd := r.frameAt(path); fd != nil && fd.rt != nil && fd.rt.doc == doc {
		_, own = fd.rt.ownHistory()
	}
	live[doc] = own
	return own
}

// pushStep makes s the step after the current one, as by's new entry
// does, nil for a frame's new document: the steps after it go, and with
// them the entries of later documents and those of each document, by's
// but, that only they had; for a frame's, the browser is told, as the
// page's own tell it.
func (r *Runtime) pushStep(s step, by *Runtime) {
	t, j := r.top(), r.joint()
	j.steps = append(j.steps[:j.at+1], s)
	j.at++
	j.after = 0
	kept := map[int]int{}
	for _, s := range j.steps {
		for _, f := range s.frames {
			kept[f.doc] = max(kept[f.doc], f.i+1)
		}
	}
	for doc, own := range j.left {
		if n := kept[doc]; n == 0 {
			delete(j.left, doc)
		} else if n < len(own) {
			j.left[doc] = own[:n]
		}
	}
	t.eachDoc(func(rt *Runtime) {
		if rt != by && !rt.prune.IsUndefined() {
			rt.call(rt.prune)
		}
	})
	if by != t && t.opt.URLChanged != nil {
		t.opt.URLChanged(t.page.URL(), true)
	}
}

// eachDoc calls f with r and the window of each document its frames
// show, theirs too.
func (r *Runtime) eachDoc(f func(*Runtime)) {
	f(r)
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.eachDoc(f)
		}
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
			r.pushStep(step{top: i, frames: cur.frames}, r)
		case cur.top != i:
			j.seek(func(s step) bool { return s.top == i })
		}
		return
	}
	at := frameEntry{doc: r.doc, i: i}
	if push {
		r.pushStep(step{top: cur.top, frames: with(cur.frames, r.atPath, at, true)}, r)
		return
	}
	if f, ok := cur.frames[r.atPath]; ok && f.doc == r.doc && f.i == i {
		return
	}
	if !j.seek(func(s step) bool { f, ok := s.frames[r.atPath]; return ok && f.doc == r.doc && f.i == i }) {
		j.steps[j.at].frames = with(cur.frames, r.atPath, at, true)
	}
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
		r.pushStep(step{top: cur.top, frames: with(cur.frames, fd.path, at, false)}, nil)
		return at.doc
	}
	// The entry it takes the place of is that of the other steps that have
	// it too, as Chrome's steps share a frame's entry until it changes.
	if was, ok := cur.frames[fd.path]; ok {
		for k, s := range j.steps {
			if f, ok := s.frames[fd.path]; ok && f == was && k != j.at {
				j.steps[k].frames = with(s.frames, fd.path, at, true)
			}
		}
	}
	j.steps[j.at].frames = with(cur.frames, fd.path, at, false)
	return at.doc
}

// frameSession is the entries of the documents other than doc, of origin
// origin, that the frame at path was at in the joint session history
// next to doc's own, before and after them, nearest last and first: the
// entries the navigation API lists with the document's own, as Chrome's
// NavigationControllerImpl::PopulateSingleNavigationApiHistoryEntryVector
// gathers them, up to one of another origin.
func (r *Runtime) frameSession(path string, doc int, origin string) (before, after []Entry) {
	if origin == "null" {
		return nil, nil
	}
	j := r.joint()
	run := func(d int) []Entry {
		var es []Entry
		last := frameEntry{doc: doc, i: -1}
		for k := j.at + d; k >= 0 && k < len(j.steps); k += d {
			f, ok := j.steps[k].frames[path]
			if !ok {
				break
			}
			if f == last || f.doc == doc {
				last = f
				continue
			}
			last = f
			own := j.left[f.doc]
			if f.i >= len(own) || urlOrigin(own[f.i].URL) != origin {
				break
			}
			es = append(es, own[f.i])
		}
		return es
	}
	before, after = run(-1), run(1)
	slices.Reverse(before)
	return before, after
}

// traverseFrame goes delta entries of other documents from those of its
// document's own through the session history of the frame r's document
// is in, to the nearest step that has the entry, as the navigation API
// goes to one it lists.
func (r *Runtime) traverseFrame(delta int) {
	j, d := r.joint(), 1
	if delta < 0 {
		d, delta = -1, -delta
	}
	last := frameEntry{doc: r.doc, i: -1}
	for k := j.at + d; k >= 0 && k < len(j.steps); k += d {
		f, ok := j.steps[k].frames[r.atPath]
		if !ok {
			return
		}
		if f == last || f.doc == r.doc {
			last = f
			continue
		}
		last = f
		if delta--; delta == 0 {
			r.top().travel(k, nil, false)
			return
		}
	}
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
// their entries rather than their src, as in Chrome. Those of a page
// reloaded load their src.
func (r *Runtime) restoring(fd *frameDoc) *frameEntry {
	if r.parent == nil && r.opt.History.How == Reload {
		return nil
	}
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
		own, _ := t.travel(to, caller, false)
		return own
	}
}

// travel takes the joint session history of r's document to step to,
// each window whose entry differs there going to it: within its
// document, in a task of its own, or by loading the entry's document in
// its frame again, as Chrome does with no back/forward cache. A frame
// that has gone stays gone. The index of the entry of caller's document
// it goes to comes back, for it to traverse to itself, or -1, and
// whether any window goes to another entry.
func (r *Runtime) travel(to int, caller *Runtime, user bool) (own int, moved bool) {
	j := r.sess
	from, s := j.steps[j.at], j.steps[to]
	j.at = to
	own = -1
	goTo := func(rt *Runtime, i int) {
		moved = true
		if rt == caller {
			own = i
			return
		}
		rt.queueTask(func() { rt.call(rt.goHistory, rt.val(i), rt.val(user)) })
	}
	if s.top != from.top {
		goTo(r, s.top)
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
		owner, fd := r.frameAt(path)
		switch {
		case fd == nil:
		case fd.rt != nil && fd.ready == nil && fd.rt.doc == f.doc:
			// A frame made after the step left, which has no entry there,
			// stays if it is at the entry already.
			if _, ok := from.frames[path]; !ok {
				if at, _ := fd.rt.ownHistory(); at == f.i {
					continue
				}
			}
			goTo(fd.rt, f.i)
		default:
			moved = true
			owner.reloadFrame(fd, f)
			reloaded = append(reloaded, path)
		}
	}
	return own, moved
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
		var post *posted
		if t := r.opt.Tab; t != nil && h.Entry.Post != 0 {
			if typ, body, ok := t.Posted(h.Entry.Post); ok {
				post = &posted{typ: typ, body: body, id: h.Entry.Post}
			}
		}
		r.loadFrame(fd, h.Entry.URL, post, r.framePolicy(fd.el))
	}
}
