package page

import (
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samyfodil/avrid/dom"
)

// File is a file picked for a file input. Path, if set, is where it was
// read from, which tells whether it is a file the input already has.
// RelativePath is its path from the folder picked, by that folder's name,
// as its webkitRelativePath has it, "" for a file not picked in a folder.
type File struct {
	Name, Type   string
	Data         []byte
	Modified     time.Time
	Path         string
	RelativePath string
}

// FileType is the MIME type of the file at path by its extension, without
// parameters, as File.type has it; "" if it is not known.
func FileType(path string) string {
	t := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = t[:i]
	}
	return strings.ToLower(strings.TrimSpace(t))
}

// OpenFile is the file at path named name, as a file input that a
// traversal gives back its files reads it, if it is still a regular file.
func OpenFile(path, name string) (File, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return File{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, false
	}
	return File{Name: name, Type: FileType(path), Data: data, Modified: st.ModTime(), Path: path}, true
}

// ReadFiles reads the files at paths for a page, by their names, skipping
// those it cannot read and what is not a regular file.
func ReadFiles(paths []string) []File {
	var files []File
	for _, p := range paths {
		if f, ok := OpenFile(p, filepath.Base(p)); ok {
			f.Path = ""
			files = append(files, f)
		}
	}
	return files
}

// activationLife is how long a press or a key lets a page do what only
// the user may ask for, as Chrome's transient activation lasts.
const activationLife = 5 * time.Second

// userActed notes that the user just pressed a button or a key.
func (p *Page) userActed() {
	p.activatedAt, p.activated = p.now, true
	p.userActivated()
}

// Activate gives the page the user's activation, as a press or a key
// does, for a program whose scripts act for the user, as Playwright's
// evaluate runs with a user gesture.
func (p *Page) Activate() { p.userActed() }

// userActive reports whether the user pressed a button or a key lately
// enough for the page to open what only the user may ask for.
func (p *Page) userActive() bool { return p.activated && p.now-p.activatedAt < activationLife }

// UserActive reports whether the page has the user's transient activation:
// whether they pressed a button or a key lately enough for it to do what
// only the user may ask for.
func (p *Page) UserActive() bool { return p.userActive() }

// HasBeenActive reports whether the page has had the user's activation
// at all, its sticky activation.
func (p *Page) HasBeenActive() bool { return p.activated }

// ConsumeUserActivation takes the page's transient activation, as what
// only the user may ask for does when it is granted, reporting whether
// the page had it.
func (p *Page) ConsumeUserActivation() bool {
	if !p.userActive() {
		return false
	}
	p.activatedAt = p.now - activationLife
	return true
}

// UserActivated reports whether the page has had the user's activation,
// sticky activation: whether they ever pressed a button or a key in it.
func (p *Page) UserActivated() bool { return p.activated }

// OnPickFiles sets fn to be called when the page asks for files to be
// picked for file input in, with what its accept attribute names and
// whether it takes more than one. fn reports whether a picker opened,
// whose answer the embedder gives with SetFiles; until then the page
// opens no other.
func (p *Page) OnPickFiles(fn func(in Node, accept string, multiple bool) bool) { p.onPickFiles = fn }

// IsFileInput reports whether n is an input of type file.
func (n Node) IsFileInput() bool {
	if !n.p.doc.IsHTML(n.ref(), dom.TagInput) {
		return false
	}
	t, _ := n.Attr("type")
	return strings.EqualFold(strings.TrimSpace(t), "file")
}

// ShowPicker shows file input n's picker, as its showPicker method does
// once it has checked the page may: one shows no other picker.
func (n Node) ShowPicker() {
	if n.IsFileInput() {
		n.p.pickFiles(n)
	}
}

// pickFiles asks for files to be picked for file input in, if the user
// lately acted and no picker is open.
func (p *Page) pickFiles(in Node) {
	if p.onPickFiles == nil || p.picking || !p.userActive() {
		return
	}
	accept, _ := in.Attr("accept")
	p.picking = p.onPickFiles(in, accept, in.HasAttr("multiple"))
}

// Files are the files picked for file input n, and how many times they
// were set, which tells a script whether its list is stale.
func (n Node) Files() ([]File, int) {
	f := n.p.files[n.ref()]
	return f.files, f.gen
}

type pickedFiles struct {
	files []File
	gen   int
}

// SetFiles gives file input n files. Picked, they are the answer of the
// picker OnPickFiles opened: none cancels it, firing cancel and keeping
// the files the input has, and any fire input and change, the same files
// again too, as Chrome's picker does. Set by a script, they fire nothing.
func (n Node) SetFiles(files []File, picked bool) {
	if picked {
		n.p.picking = false
	}
	if !n.IsFileInput() {
		return
	}
	if picked && len(files) == 0 {
		n.Dispatch(&Event{Type: "cancel", Bubbles: true, Trusted: true})
		return
	}
	n.setFiles(files)
	if picked {
		n.Dispatch(&Event{Type: "input", Bubbles: true, Composed: true, Trusted: true})
		n.fireChange()
	}
}

// SetFilesFromPaths gives file input n files read from their paths, as a
// program does for the user, firing input and change if they are not the
// files it has, else cancel.
func (n Node) SetFilesFromPaths(files []File) {
	if !n.IsFileInput() {
		return
	}
	if sameFiles(n.p.files[n.ref()].files, files) {
		n.Dispatch(&Event{Type: "cancel", Bubbles: true, Trusted: true})
		return
	}
	n.setFiles(files)
	n.Dispatch(&Event{Type: "input", Bubbles: true, Composed: true, Trusted: true})
	n.fireChange()
}

func (n Node) setFiles(files []File) {
	if n.p.files == nil {
		n.p.files = map[dom.Ref]pickedFiles{}
	}
	f := n.p.files[n.ref()]
	f.files = files
	f.gen++
	n.p.files[n.ref()] = f
	n.p.doc.SetHasFiles(n.ref(), len(files) > 0)
	n.p.attrChanged(n.ref(), "value")
}

// sameFiles reports whether a and b are the same files read from the same
// paths.
func sameFiles(a, b []File) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Path == "" || a[i].Path != b[i].Path {
			return false
		}
	}
	return true
}
