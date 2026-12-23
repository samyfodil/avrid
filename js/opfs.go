package js

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	wjs "github.com/samyfodil/warp/js"
)

// An opfsEntry is a file or directory of an origin's private file system:
// a directory's entries by name, or a file's bytes, when it last changed
// and the locks its writable streams and access handles hold.
type opfsEntry struct {
	kids     map[string]*opfsEntry
	data     []byte
	modified int64
	locks    []*opfsLock
}

func (e *opfsEntry) dir() bool { return e.kids != nil }

// size is how many bytes of files e holds.
func (e *opfsEntry) size() int64 {
	n := int64(len(e.data))
	for _, k := range e.kids {
		n += k.size()
	}
	return n
}

// locked reports whether a file in e is locked.
func (e *opfsEntry) locked() bool {
	if len(e.locks) > 0 {
		return true
	}
	for _, k := range e.kids {
		if k.locked() {
			return true
		}
	}
	return false
}

// An opfsLock is a lock on a file of runtime rt, of a kind: a writable
// stream's, "siloed" or "exclusive", or an access handle's, "readwrite",
// "read-only" or "readwrite-unsafe". Locks of the same kind, but for
// "exclusive" and "readwrite", may be held together.
type opfsLock struct {
	rt   *Runtime
	kind string
}

func (l *opfsLock) shared() bool { return l.kind != "exclusive" && l.kind != "readwrite" }

// An opfsOrigin is an origin's private file system, which its pages,
// frames and workers share while the browser runs.
type opfsOrigin struct {
	mu   sync.Mutex
	root *opfsEntry
}

func newOPFS() *opfsOrigin { return &opfsOrigin{root: &opfsEntry{kids: map[string]*opfsEntry{}}} }

func (o *Origins) opfsOrigin(origin string) *opfsOrigin {
	o.mu.Lock()
	defer o.mu.Unlock()
	f := o.opfs[origin]
	if f == nil {
		f = newOPFS()
		o.opfs[origin] = f
	}
	return f
}

// find is the entry at path, its names joined by "/", or nil.
func (o *opfsOrigin) find(path string) *opfsEntry {
	e := o.root
	if path == "" {
		return e
	}
	for name := range strings.SplitSeq(path, "/") {
		if !e.dir() {
			return nil
		}
		if e = e.kids[name]; e == nil {
			return nil
		}
	}
	return e
}

// split is path's parent and its last name.
func split(path string) (string, string) {
	i := strings.LastIndexByte(path, '/')
	if i < 0 {
		return "", path
	}
	return path[:i], path[i+1:]
}

// An opfsOpen is a file a runtime has open: a writable stream's, which
// writes to swap from pos until it closes, or an access handle's, which
// writes to the file itself.
type opfsOpen struct {
	file *opfsEntry
	lock *opfsLock
	swap []byte
	pos  int64
	sync bool
}

// opfsRuntime is what a runtime keeps of its origin's private file system:
// the origin's, and the files its scripts have open, by id.
type opfsRuntime struct {
	origin *opfsOrigin
	open   map[int]*opfsOpen
	next   int
}

func (r *Runtime) privateFS() *opfsRuntime {
	if r.opfs == nil {
		r.opfs = &opfsRuntime{open: map[int]*opfsOpen{}}
		if o := r.origin(); o != "null" {
			r.opfs.origin = r.opt.Origins.opfsOrigin(o)
		} else {
			r.opfs.origin = newOPFS()
		}
	}
	return r.opfs
}

// opfsClose lets go of the locks of the files the runtime's scripts have
// open, as it closes.
func (r *Runtime) opfsClose() {
	f := r.opfs
	if f == nil {
		return
	}
	r.opfs = nil
	f.origin.mu.Lock()
	defer f.origin.mu.Unlock()
	for _, op := range f.open {
		unlock(op)
	}
}

func unlock(op *opfsOpen) {
	op.file.locks = slices.DeleteFunc(op.file.locks, func(l *opfsLock) bool { return l == op.lock })
}

// quotaBytes is an origin's storage quota: as Chrome's, 60% of the size
// of the disk that holds the browser's profile, of 256 GB if unknown.
var quotaBytes = sync.OnceValue(func() int64 {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir, _ = os.UserHomeDir()
	}
	size := diskSize(dir)
	if size == 0 {
		size = 256e9
	}
	return int64(size * 6 / 10)
})

// usage is what origin's storage takes, bytes, by the names estimate
// gives them: the Cache API's caches, its private file system and
// IndexedDB's databases, which have each what they keep, opaque
// responses with the padding Chrome gives them.
func (o *Origins) usage(origin string) map[string]int64 {
	o.mu.Lock()
	idb, caches, fs := o.idb[origin], o.caches[origin], o.opfs[origin]
	o.mu.Unlock()
	u := map[string]int64{}
	if idb != nil {
		idb.mu.Lock()
		for name, db := range idb.dbs {
			n := int64(len(name))
			for sname, s := range db.stores {
				n += int64(len(sname))
				for _, rec := range s.records {
					n += int64(len(rec.key) + len(rec.value))
				}
				for _, ix := range s.indexes {
					for _, e := range ix.entries {
						n += int64(len(e.key) + len(e.primary))
					}
				}
			}
			u["indexedDB"] += n
		}
		idb.mu.Unlock()
	}
	if caches != nil {
		caches.mu.Lock()
		for name, c := range caches.caches {
			n := int64(len(name))
			for _, e := range c.entries {
				n += int64(len(e.URL)+len(e.body)) + e.pad
				for _, h := range e.Headers {
					n += int64(len(h[0]) + len(h[1]))
				}
			}
			u["caches"] += n
		}
		caches.mu.Unlock()
	}
	if fs != nil {
		fs.mu.Lock()
		if n := fs.root.size(); n > 0 {
			u["fileSystem"] = n
		}
		fs.mu.Unlock()
	}
	return u
}

func (r *Runtime) opfsHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	num := func(c wjs.FunctionCall, i int) int64 {
		n, _ := c.Argument(i).ToNumber()
		return int64(n)
	}
	// locked runs fn with the origin's file system locked.
	locked := func(name string, fn func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error)) {
		set(name, func(c wjs.FunctionCall) (wjs.Value, error) {
			o := r.privateFS().origin
			o.mu.Lock()
			defer o.mu.Unlock()
			return fn(c, o)
		})
	}
	// storageEstimate is the origin's quota and usage as JSON, or undefined
	// for an opaque origin, which has no storage to estimate.
	set("storageEstimate", func(wjs.FunctionCall) (wjs.Value, error) {
		o := r.origin()
		if o == "null" {
			return undef, nil
		}
		u := r.opt.Origins.usage(o)
		var total int64
		for _, n := range u {
			total += n
		}
		b, err := json.Marshal(map[string]any{"quota": quotaBytes(), "usage": total, "usageDetails": u})
		if err != nil {
			return undef, err
		}
		return r.val(string(b)), nil
	})
	set("storageQuota", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(quotaBytes()), nil })
	// opfsGet(path, name, dir, create) finds, or with create makes, the
	// file, or the directory if dir, name in the directory at path, and is
	// "" or why not: "notfound" or "mismatch".
	locked("opfsGet", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if g, path, ok := r.native(str(c, 0)); ok {
			return r.val(r.nativeGet(g, path, str(c, 1), c.Argument(2).ToBoolean(), c.Argument(3).ToBoolean())), nil
		}
		d, name, dir := o.find(str(c, 0)), str(c, 1), c.Argument(2).ToBoolean()
		if d == nil || !d.dir() {
			return r.val("notfound"), nil
		}
		switch e := d.kids[name]; {
		case e == nil && !c.Argument(3).ToBoolean():
			return r.val("notfound"), nil
		case e == nil && dir:
			d.kids[name] = &opfsEntry{kids: map[string]*opfsEntry{}}
		case e == nil:
			d.kids[name] = &opfsEntry{modified: time.Now().UnixMilli()}
		case e.dir() != dir:
			return r.val("mismatch"), nil
		}
		return r.val(""), nil
	})
	// opfsList is the entries of the directory at path, [name, dir] in
	// the descending order of their names' bytes, Chrome's, as JSON, or
	// undefined if it is gone.
	locked("opfsList", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if g, path, ok := r.native(str(c, 0)); ok {
			if l, ok := nativeList(path); g != nil && ok {
				return r.val(l), nil
			}
			return undef, nil
		}
		d := o.find(str(c, 0))
		if d == nil || !d.dir() {
			return undef, nil
		}
		names := make([]string, 0, len(d.kids))
		for name := range d.kids {
			names = append(names, name)
		}
		slices.Sort(names)
		slices.Reverse(names)
		list := make([][2]any, len(names))
		for i, name := range names {
			list[i] = [2]any{name, d.kids[name].dir()}
		}
		b, err := json.Marshal(list)
		if err != nil {
			return undef, err
		}
		return r.val(string(b)), nil
	})
	// opfsRemove(path, recursive) removes the entry at path, the root's
	// entries for the root, and is "" or why not: "notfound", "invalid"
	// for a directory with entries unless recursive, or "locked".
	locked("opfsRemove", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		path, recursive := str(c, 0), c.Argument(1).ToBoolean()
		if g, real, ok := r.native(path); ok {
			return r.val(r.nativeRemove(g, real, recursive)), nil
		}
		e := o.find(path)
		switch {
		case e == nil:
			return r.val("notfound"), nil
		case e.dir() && len(e.kids) > 0 && !recursive:
			return r.val("invalid"), nil
		case e.locked():
			return r.val("locked"), nil
		case path == "":
			clear(e.kids)
		default:
			parent, name := split(path)
			delete(o.find(parent).kids, name)
		}
		return r.val(""), nil
	})
	// opfsMove(path, dir, name) moves the file at path to name in the
	// directory at dir, in place of a file there, and is "" or why not:
	// "notfound", "invalid" for a directory of that name, or "locked".
	locked("opfsMove", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if g, real, ok := r.native(str(c, 0)); ok {
			to, dir, native := r.native(str(c, 1))
			if str(c, 1) == "" {
				// A file picked, renamed where it is.
				to, dir, native = g, filepath.Dir(real), true
			}
			if !native {
				return r.val("notfound"), nil
			}
			if strings.ContainsAny(str(c, 2), "/\\\x00") {
				return r.val("notfound"), nil
			}
			return r.val(r.nativeMove(g, real, to, dir, str(c, 2))), nil
		}
		path, to, name := str(c, 0), o.find(str(c, 1)), str(c, 2)
		e := o.find(path)
		switch {
		case e == nil || e.dir() || to == nil || !to.dir():
			return r.val("notfound"), nil
		case e.locked():
			return r.val("locked"), nil
		}
		if old := to.kids[name]; old != nil && old != e {
			if old.dir() {
				return r.val("invalid"), nil
			}
			if old.locked() {
				return r.val("locked"), nil
			}
		}
		parent, from := split(path)
		delete(o.find(parent).kids, from)
		to.kids[name] = e
		return r.val(""), nil
	})
	// opfsFile is the bytes of the file at path and when it last changed,
	// or why not: "notfound" or "mismatch".
	locked("opfsFile", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if g, path, ok := r.native(str(c, 0)); ok {
			return r.nativeFile(g, path)
		}
		e := o.find(str(c, 0))
		switch {
		case e == nil:
			return r.val("notfound"), nil
		case e.dir():
			return r.val("mismatch"), nil
		}
		b, err := r.vm.NewArrayBuffer(slices.Clone(e.data))
		if err != nil {
			return undef, err
		}
		return r.vm.NewArray(b, r.val(e.modified))
	})
	// opfsOpen(path, kind, keep) opens the file at path for a writable
	// stream of a kind, its swap a copy of the file if keep, or an access
	// handle, and is its id or why not: "notfound", "mismatch" or "locked".
	locked("opfsOpen", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if g, path, ok := r.native(str(c, 0)); ok {
			id, why := r.nativeOpen(g, path, str(c, 1), c.Argument(2).ToBoolean())
			if why != "" {
				return r.val(why), nil
			}
			return r.val(id), nil
		}
		e, kind := o.find(str(c, 0)), str(c, 1)
		switch {
		case e == nil:
			return r.val("notfound"), nil
		case e.dir():
			return r.val("mismatch"), nil
		}
		l := &opfsLock{rt: r, kind: kind}
		for _, h := range e.locks {
			if h.kind != kind || !h.shared() || !l.shared() {
				return r.val("locked"), nil
			}
		}
		e.locks = append(e.locks, l)
		op := &opfsOpen{file: e, lock: l, sync: kind != "siloed" && kind != "exclusive"}
		if !op.sync && c.Argument(2).ToBoolean() {
			op.swap = slices.Clone(e.data)
		}
		f := r.privateFS()
		f.next++
		f.open[f.next] = op
		return r.val(f.next), nil
	})
	open := func(c wjs.FunctionCall) *opfsOpen { return r.privateFS().open[int(num(c, 0))] }
	// A writable stream of a file picked has a negative id.
	nativeOf := func(c wjs.FunctionCall) *nativeOpen {
		if id := int(num(c, 0)); id < 0 {
			if n := r.nativeFS().open[id]; n != nil {
				return n
			}
			return &nativeOpen{}
		}
		return nil
	}
	// opfsWrite(id, bytes, at) writes bytes at at, or for a writable
	// stream at its position for at -1, and is how many it wrote or
	// "quota" if the file would outgrow the quota.
	locked("opfsWrite", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if n := nativeOf(c); n != nil {
			b, _ := r.vm.Bytes(c.Argument(1))
			at := num(c, 2)
			if at < 0 {
				at = n.pos
			}
			if at+int64(len(b)) > quotaBytes() {
				return r.val("quota"), nil
			}
			if end := int(at) + len(b); end > len(n.swap) {
				n.swap = append(n.swap, make([]byte, end-len(n.swap))...)
			}
			copy(n.swap[at:], b)
			n.pos = at + int64(len(b))
			return r.val(len(b)), nil
		}
		op := open(c)
		if op == nil {
			return undef, nil
		}
		b, _ := r.vm.Bytes(c.Argument(1))
		at := num(c, 2)
		if at < 0 {
			at = op.pos
		}
		if at+int64(len(b)) > quotaBytes() {
			return r.val("quota"), nil
		}
		data := &op.swap
		if op.sync {
			data = &op.file.data
		}
		if end := int(at) + len(b); end > len(*data) {
			*data = append(*data, make([]byte, end-len(*data))...)
		}
		copy((*data)[at:], b)
		op.pos = at + int64(len(b))
		if op.sync {
			op.file.modified = time.Now().UnixMilli()
		}
		return r.val(len(b)), nil
	})
	// opfsRead(id, at, n) is up to n bytes of an access handle's file
	// from at.
	locked("opfsRead", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		op := open(c)
		if op == nil {
			return undef, nil
		}
		at, n, data := num(c, 1), num(c, 2), op.file.data
		if at >= int64(len(data)) {
			return r.vm.NewArrayBuffer(nil)
		}
		return r.vm.NewArrayBuffer(slices.Clone(data[at:min(int64(len(data)), at+n)]))
	})
	// opfsSeek(id, at) moves a writable stream's position to at.
	locked("opfsSeek", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if n := nativeOf(c); n != nil {
			n.pos = num(c, 1)
			return undef, nil
		}
		if op := open(c); op != nil {
			op.pos = num(c, 1)
		}
		return undef, nil
	})
	// opfsTruncate(id, size) cuts the file a writable stream or access
	// handle has to size, or fills it out with zeros, and is "quota" if
	// it would outgrow the quota.
	locked("opfsTruncate", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if n := nativeOf(c); n != nil {
			size := num(c, 1)
			if size > quotaBytes() {
				return r.val("quota"), nil
			}
			if int(size) <= len(n.swap) {
				n.swap = n.swap[:size]
			} else {
				n.swap = append(n.swap, make([]byte, int(size)-len(n.swap))...)
			}
			n.pos = min(n.pos, size)
			return undef, nil
		}
		op := open(c)
		if op == nil {
			return undef, nil
		}
		size := num(c, 1)
		if size > quotaBytes() {
			return r.val("quota"), nil
		}
		data := &op.swap
		if op.sync {
			data = &op.file.data
			op.file.modified = time.Now().UnixMilli()
		}
		if int(size) <= len(*data) {
			*data = (*data)[:size]
		} else {
			*data = append(*data, make([]byte, int(size)-len(*data))...)
		}
		op.pos = min(op.pos, size)
		return undef, nil
	})
	// opfsSize is the size of the file an access handle has.
	locked("opfsSize", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if op := open(c); op != nil {
			return r.val(len(op.file.data)), nil
		}
		return r.val(0), nil
	})
	// opfsClose(id, commit) closes what id has open, a writable stream's
	// swap taking the file's place if commit.
	locked("opfsClose", func(c wjs.FunctionCall, o *opfsOrigin) (wjs.Value, error) {
		if id := int(num(c, 0)); id < 0 {
			if why := r.nativeClose(id, c.Argument(1).ToBoolean()); why != "" {
				return r.val(why), nil
			}
			return undef, nil
		}
		f := r.privateFS()
		id := int(num(c, 0))
		op := f.open[id]
		if op == nil {
			return undef, nil
		}
		delete(f.open, id)
		unlock(op)
		if !op.sync && c.Argument(1).ToBoolean() {
			op.file.data, op.file.modified = op.swap, time.Now().UnixMilli()
		}
		return undef, nil
	})
}
