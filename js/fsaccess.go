package js

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// A Pick is a File System Access picker a page's script asks for, with
// showOpenFilePicker, showSaveFilePicker or showDirectoryPicker, as
// Chrome 143's file system chooser takes it.
type Pick struct {
	// Save picks where to save a file; Directory a folder, which Write
	// asks to write in too; else files, several if Multiple.
	Save, Directory, Multiple, Write bool
	// Types are the kinds of files offered, the first chosen, and all
	// files after them unless NoAllFiles.
	Types      []PickType
	NoAllFiles bool
	// Name is the name a save picker suggests, made safe as Chrome makes
	// it.
	Name string
	// Folder is where the picker starts: the folder of a handle the page
	// named, or the one last picked for its id; else WellKnown names
	// one, "desktop", "documents", "downloads", "music", "pictures" or
	// "videos", or is "" for where the last picker of the page's origin
	// was.
	Folder, WellKnown string
}

// A PickType is a kind of files a picker offers: Description is what it
// calls them, and Accept their MIME types and extensions, ".txt", as a
// file input's accept attribute names them.
type PickType struct {
	Description string
	Accept      []string
}

// ErrPickIntercepted is what Options.Pick gives for a picker a program
// takes in place of the user, as Chrome's DevTools interception does,
// which fails it.
var ErrPickIntercepted = errors.New("js: the file picker is intercepted")

// An fsGrant is a file or folder the user picked for the page: its path,
// and whether the page may read it, and write it.
type fsGrant struct {
	path        string
	dir         bool
	read, write bool
}

// A nativeOpen is a picked file a writable stream has open: what it
// writes, from pos, which takes the file's place as it closes.
type nativeOpen struct {
	path string
	lock *opfsLock
	swap []byte
	pos  int64
}

// nativeFS is what a runtime keeps of the files and folders its pages
// were given: the grants, by id less one, a grant's id by its path, the
// files open, by negative ids, and whether a picker is showing.
type nativeFS struct {
	grants  []*fsGrant
	byPath  map[string]int
	open    map[int]*nativeOpen
	next    int
	picking bool
}

func (r *Runtime) nativeFS() *nativeFS {
	if r.nfs == nil {
		r.nfs = &nativeFS{byPath: map[string]int{}, open: map[int]*nativeOpen{}}
	}
	return r.nfs
}

// grant is the id of the grant of path, made if it is new, with read and
// write as well as what it had.
func (f *nativeFS) grant(path string, dir, write bool) int {
	if id, ok := f.byPath[path]; ok {
		g := f.grants[id-1]
		g.dir, g.write = dir, g.write || write
		return id
	}
	f.grants = append(f.grants, &fsGrant{path: path, dir: dir, read: true, write: write})
	f.byPath[path] = len(f.grants)
	return len(f.grants)
}

// nativeLocks are the locks of writable streams on files picked, by path,
// which all the browser's pages share.
var nativeLocks = struct {
	sync.Mutex
	m map[string][]*opfsLock
}{m: map[string][]*opfsLock{}}

// native is the grant and the path on disk of a handle's path, the
// grant's id after a NUL and the names under it, joined by "/"; ok is
// false for a path of the private file system.
func (r *Runtime) native(path string) (g *fsGrant, real string, ok bool) {
	if !strings.HasPrefix(path, "\x00") {
		return nil, "", false
	}
	names := strings.Split(path[1:], "/")
	id, err := strconv.Atoi(names[0])
	f := r.nativeFS()
	if err != nil || id < 1 || id > len(f.grants) {
		return nil, "", true
	}
	g = f.grants[id-1]
	real = g.path
	for _, n := range names[1:] {
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") {
			return nil, "", true
		}
		real = filepath.Join(real, n)
	}
	return g, real, true
}

// writable reports whether the page may write where g grants, asking for
// it as Chrome does: a page the user lately acted on gets it, as if they
// allowed it.
func (r *Runtime) writable(g *fsGrant) bool {
	if !g.write && r.page.UserActive() {
		g.write = true
	}
	return g.write
}

// lockedPath reports whether a writable stream holds a lock on a file at
// or under path.
func lockedPath(path string) bool {
	nativeLocks.Lock()
	defer nativeLocks.Unlock()
	for p, ls := range nativeLocks.m {
		if len(ls) > 0 && (p == path || strings.HasPrefix(p, path+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

func (r *Runtime) nativeGet(g *fsGrant, dir, name string, isDir, create bool) string {
	if g == nil {
		return "notfound"
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "notfound"
	}
	if strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return "notfound"
	}
	p := filepath.Join(dir, name)
	st, err := os.Stat(p)
	switch {
	case err == nil && st.IsDir() != isDir:
		return "mismatch"
	case err == nil:
		return ""
	case !errors.Is(err, fs.ErrNotExist) || !create:
		return "notfound"
	case !r.writable(g):
		return "denied"
	case isDir:
		err = os.Mkdir(p, 0o777)
	default:
		var f *os.File
		if f, err = os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o666); err == nil {
			err = f.Close()
		}
	}
	if err != nil {
		return "notfound"
	}
	return ""
}

// nativeList is the entries of folder dir, [name, dir] in the order the
// system reads them, as Chrome lists a folder picked, links followed.
func nativeList(dir string) (string, bool) {
	f, err := os.Open(dir)
	if err != nil {
		return "", false
	}
	ents, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return "", false
	}
	list := make([][2]any, 0, len(ents))
	for _, e := range ents {
		st, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		list = append(list, [2]any{e.Name(), st.IsDir()})
	}
	b, err := json.Marshal(list)
	return string(b), err == nil
}

func (r *Runtime) nativeRemove(g *fsGrant, path string, recursive bool) string {
	st, err := os.Lstat(path)
	switch {
	case g == nil || err != nil:
		return "notfound"
	case !r.writable(g):
		return "denied"
	case lockedPath(path):
		return "locked"
	}
	if st.IsDir() {
		if recursive {
			err = os.RemoveAll(path)
		} else {
			err = os.Remove(path)
			if err != nil {
				if ents, rerr := os.ReadDir(path); rerr == nil && len(ents) > 0 {
					return "invalid"
				}
			}
		}
	} else {
		err = os.Remove(path)
	}
	if err != nil {
		return "notfound"
	}
	return ""
}

// nativeMove moves the file at path, of grant g, to name in folder dir,
// of grant to, the grant itself if the file is what it grants.
func (r *Runtime) nativeMove(g *fsGrant, path string, to *fsGrant, dir, name string) string {
	st, err := os.Stat(path)
	switch {
	case g == nil || to == nil || err != nil || st.IsDir():
		return "notfound"
	case !r.writable(g) || !r.writable(to):
		return "denied"
	case lockedPath(path):
		return "locked"
	}
	dst := filepath.Join(dir, name)
	if dst == path {
		return ""
	}
	if st, err := os.Stat(dst); err == nil {
		if st.IsDir() {
			return "invalid"
		}
		if lockedPath(dst) {
			return "locked"
		}
	}
	if err := os.Rename(path, dst); err != nil {
		return "notfound"
	}
	if g.path == path {
		f := r.nativeFS()
		id := f.byPath[path]
		delete(f.byPath, path)
		g.path = dst
		f.byPath[dst] = id
	}
	return ""
}

func (r *Runtime) nativeOpen(g *fsGrant, path, kind string, keep bool) (int, string) {
	st, err := os.Stat(path)
	switch {
	case g == nil || err != nil:
		return 0, "notfound"
	case st.IsDir():
		return 0, "mismatch"
	case !r.writable(g):
		return 0, "denied"
	}
	l := &opfsLock{rt: r, kind: kind}
	nativeLocks.Lock()
	for _, h := range nativeLocks.m[path] {
		if h.kind != kind || !h.shared() || !l.shared() {
			nativeLocks.Unlock()
			return 0, "locked"
		}
	}
	nativeLocks.m[path] = append(nativeLocks.m[path], l)
	nativeLocks.Unlock()
	op := &nativeOpen{path: path, lock: l}
	if keep {
		op.swap, _ = os.ReadFile(path)
	}
	f := r.nativeFS()
	f.next--
	f.open[f.next] = op
	return f.next, ""
}

func nativeUnlock(op *nativeOpen) {
	nativeLocks.Lock()
	defer nativeLocks.Unlock()
	ls := nativeLocks.m[op.path]
	for i, l := range ls {
		if l == op.lock {
			ls = append(ls[:i], ls[i+1:]...)
			break
		}
	}
	if len(ls) == 0 {
		delete(nativeLocks.m, op.path)
	} else {
		nativeLocks.m[op.path] = ls
	}
}

// nativeClose closes the file id has open, its writes taking the file's
// place if commit, as Chrome's swap file does, and is why not.
func (r *Runtime) nativeClose(id int, commit bool) string {
	f := r.nativeFS()
	op := f.open[id]
	if op == nil {
		return ""
	}
	delete(f.open, id)
	nativeUnlock(op)
	if !commit {
		return ""
	}
	swap := op.path + ".crswap"
	mode := os.FileMode(0o666)
	if st, err := os.Stat(op.path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.WriteFile(swap, op.swap, mode); err != nil {
		os.Remove(swap)
		return "notfound"
	}
	if err := os.Rename(swap, op.path); err != nil {
		os.Remove(swap)
		return "notfound"
	}
	return ""
}

// nativeCloseAll lets go of the locks the runtime's writable streams on
// files picked hold, as it closes.
func (r *Runtime) nativeCloseAll() {
	if r.nfs == nil {
		return
	}
	for id, op := range r.nfs.open {
		delete(r.nfs.open, id)
		nativeUnlock(op)
	}
}

// nativeFile is the bytes of the file at path and when it last changed,
// or why not.
func (r *Runtime) nativeFile(g *fsGrant, path string) (wjs.Value, error) {
	st, err := os.Stat(path)
	switch {
	case g == nil || err != nil:
		return r.val("notfound"), nil
	case st.IsDir():
		return r.val("mismatch"), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return r.val("notfound"), nil
	}
	b, err := r.vm.NewArrayBuffer(data)
	if err != nil {
		return wjs.Value{}, err
	}
	return r.vm.NewArray(b, r.val(st.ModTime().UnixMilli()))
}

// safeName is a save picker's suggested name as Chrome makes it safe:
// "%" and what a file name cannot hold made "_", spaces and dots trimmed
// from its ends, and an extension the shell runs, as
// FileSystemChooser::IsShellIntegratedExtension names them, made
// ".download".
func safeName(name string) string {
	name = strings.Map(func(c rune) rune {
		if c == '%' || c == '/' || c == '\\' || c < 0x20 || c == 0x7f {
			return '_'
		}
		return c
	}, name)
	name = strings.Trim(name, " .")
	if name == "" {
		return ""
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		ext := strings.ToLower(name[i+1:])
		if ext == "lnk" || ext == "local" || ext == "scf" || ext == "url" || ext != "" && ext[0] == '{' && ext[len(ext)-1] == '}' {
			name = name[:i] + ".download"
		}
	}
	return name
}

// pickHost gives the page the File System Access pickers and the host
// functions their handles use beside those of the private file system.
func (r *Runtime) pickHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	// fsCrossOrigin reports whether the window is in a frame of an origin
	// not that of the page it is in.
	set("fsCrossOrigin", func(wjs.FunctionCall) (wjs.Value, error) {
		top := r
		for top.parent != nil {
			top = top.parent
		}
		return r.val(top != r && top.origin() != r.origin()), nil
	})
	// fsPick(options, settle) shows a picker of options, JSON, and calls
	// settle with [[id, name, dir], ...] for what was picked, or with why
	// not: "abort", "intercepted", "active", "activation" or "failed".
	set("fsPick", func(c wjs.FunctionCall) (wjs.Value, error) {
		var o struct {
			Kind              string
			Multiple, Write   bool
			Types             []PickType
			NoAllFiles        bool
			Name, ID, StartIn string
			Handle            string
		}
		if err := json.Unmarshal([]byte(c.Argument(0).String()), &o); err != nil {
			return undef, err
		}
		settle := c.Argument(1).Keep()
		answer := func(v any) {
			if _, err := settle.Call(undef, r.val(v)); err != nil {
				r.report(err)
			}
		}
		f := r.nativeFS()
		switch {
		case f.picking:
			answer("active")
			return undef, nil
		case !r.page.ConsumeUserActivation():
			answer("activation")
			return undef, nil
		}
		p := Pick{Save: o.Kind == "save", Directory: o.Kind == "directory", Multiple: o.Multiple, Write: o.Write,
			Types: o.Types, NoAllFiles: o.NoAllFiles, Name: safeName(o.Name), WellKnown: o.StartIn}
		if o.Handle != "" {
			if _, path, _ := r.native(o.Handle); path != "" {
				if st, err := os.Stat(path); err == nil && !st.IsDir() {
					path = filepath.Dir(path)
				}
				p.Folder = path
			}
		}
		origin := r.origin()
		if p.Folder == "" && o.ID != "" {
			p.Folder = r.opt.Origins.lastPicked(origin, o.ID)
		}
		if p.Folder == "" && p.WellKnown == "" {
			p.Folder = r.opt.Origins.lastPicked(origin, "")
		}
		if r.opt.Pick == nil {
			answer("abort")
			return undef, nil
		}
		f.picking = true
		r.opt.Pick(p, func(paths []string, err error) {
			f.picking = false
			if r.closed.Load() {
				return
			}
			switch {
			case errors.Is(err, ErrPickIntercepted):
				answer("intercepted")
				return
			case err != nil:
				r.report(err)
				answer("abort")
				return
			case len(paths) == 0:
				answer("abort")
				return
			}
			var out [][3]any
			for _, path := range paths {
				path, err := filepath.Abs(path)
				if err != nil {
					continue
				}
				if p.Save {
					f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o666)
					if err != nil {
						answer("failed")
						return
					}
					f.Close()
				}
				st, err := os.Stat(path)
				if err != nil || st.IsDir() != p.Directory {
					continue
				}
				id := r.nativeFS().grant(path, p.Directory, p.Save || p.Write)
				out = append(out, [3]any{id, filepath.Base(path), p.Directory})
			}
			if len(out) == 0 {
				answer("abort")
				return
			}
			last := paths[0]
			if !p.Directory {
				last = filepath.Dir(last)
			}
			r.opt.Origins.setLastPicked(origin, o.ID, last)
			b, err := json.Marshal(out)
			if err != nil {
				answer("failed")
				return
			}
			answer(string(b))
		})
		return undef, nil
	})
	// fsPermission(path, mode, request) is the permission the page has, of
	// mode "read" or "readwrite", to what the handle at path names:
	// "granted" or "prompt", or with request, asked for as the user grants
	// it, "activation" if the user did not lately act.
	set("fsPermission", func(c wjs.FunctionCall) (wjs.Value, error) {
		g, _, native := r.native(c.Argument(0).String())
		if !native {
			return r.val("granted"), nil
		}
		if g == nil {
			return r.val("prompt"), nil
		}
		write := c.Argument(1).String() == "readwrite"
		if !write || g.write {
			return r.val("granted"), nil
		}
		if !c.Argument(2).ToBoolean() {
			return r.val("prompt"), nil
		}
		if !r.page.UserActive() {
			return r.val("activation"), nil
		}
		g.write = true
		return r.val("granted"), nil
	})
}

// lastPicked is the folder a picker of origin's with id last picked in.
func (o *Origins) lastPicked(origin, id string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.picked[origin+"\x00"+id]
}

func (o *Origins) setLastPicked(origin, id, dir string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.picked == nil {
		o.picked = map[string]string{}
	}
	o.picked[origin+"\x00"+id] = dir
	if id != "" {
		o.picked[origin+"\x00"] = dir
	}
}
