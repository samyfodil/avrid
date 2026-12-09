package page

import (
	"strings"
	"time"

	"github.com/samyfodil/avrid/dom"
)

// File is a file picked for a file input.
type File struct {
	Name, Type string
	Data       []byte
	Modified   time.Time
}

// activationLife is how long a press or a key lets a page do what only
// the user may ask for, as Chrome's transient activation lasts.
const activationLife = 5 * time.Second

// userActed notes that the user just pressed a button or a key.
func (p *Page) userActed() {
	p.activatedAt, p.activated = p.now, true
	p.userActivated()
}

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
// whether it takes more than one; the embedder gives them with SetFiles,
// or nothing if the user picks none.
func (p *Page) OnPickFiles(fn func(in Node, accept string, multiple bool)) { p.onPickFiles = fn }

// IsFileInput reports whether n is an input of type file.
func (n Node) IsFileInput() bool {
	if !n.p.doc.IsHTML(n.ref(), dom.TagInput) {
		return false
	}
	t, _ := n.Attr("type")
	return strings.EqualFold(strings.TrimSpace(t), "file")
}

// pickFiles asks for files to be picked for file input in, if the user
// lately acted and no picker is open.
func (p *Page) pickFiles(in Node) {
	if p.onPickFiles == nil || p.picking || !p.userActive() {
		return
	}
	p.picking = true
	accept, _ := in.Attr("accept")
	p.onPickFiles(in, accept, in.HasAttr("multiple"))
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

// SetFiles gives file input n the files picked for it, firing input and
// change at it unless picked is false, as a script setting them does not.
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
	if n.p.files == nil {
		n.p.files = map[dom.Ref]pickedFiles{}
	}
	f := n.p.files[n.ref()]
	if picked && sameFiles(f.files, files) {
		return
	}
	f.files = files
	f.gen++
	n.p.files[n.ref()] = f
	n.p.doc.SetHasFiles(n.ref(), len(files) > 0)
	n.p.attrChanged(n.ref(), "value")
	if picked {
		n.Dispatch(&Event{Type: "input", Bubbles: true, Composed: true, Trusted: true})
		n.fireChange()
	}
}

// sameFiles reports whether a and b are the same files, as picking those
// already picked changes nothing.
func sameFiles(a, b []File) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || len(a[i].Data) != len(b[i].Data) || !a[i].Modified.Equal(b[i].Modified) {
			return false
		}
	}
	return true
}
