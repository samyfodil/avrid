package browser

import (
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
)

// picked is what the user picked in a file dialog for input in of the
// page rt runs.
type picked struct {
	rt    *js.Runtime
	in    page.Node
	files []page.File
}

// pickFiles has the user pick files for file input in of the page rt
// runs, in Options.PickFiles's dialog, which runs while the page does.
func (b *Browser) pickFiles(rt *js.Runtime, in page.Node, accept string, multiple bool) {
	b.picking = true
	panics.Go(func() {
		paths, err := b.opt.PickFiles(accept, multiple)
		if err != nil && b.opt.Console != nil {
			b.opt.Console("error", "file dialog: "+err.Error())
		}
		b.picked <- picked{rt, in, readFiles(paths)}
	}, func(err error) {
		if b.opt.Console != nil {
			b.opt.Console("error", "file dialog: "+err.Error())
		}
		b.picked <- picked{rt, in, nil}
	})
}

// readFiles reads the files at paths for a page, skipping those it
// cannot read.
func readFiles(paths []string) []page.File {
	var files []page.File
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		files = append(files, page.File{Name: filepath.Base(p), Type: fileType(p), Data: data, Modified: st.ModTime()})
	}
	return files
}

// draggedFiles are the files at paths as a drag over a page shows them,
// by name and type, before they are dropped and read.
func draggedFiles(paths []string) []page.File {
	var files []page.File
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			files = append(files, page.File{Name: filepath.Base(p), Type: fileType(p)})
		}
	}
	return files
}

// fileType is the MIME type of the file at p by its extension, without
// parameters, as File.type has it; "" if it is not known.
func fileType(p string) string {
	t := mime.TypeByExtension(strings.ToLower(filepath.Ext(p)))
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = t[:i]
	}
	return strings.ToLower(strings.TrimSpace(t))
}

// gotFiles gives the page the files the user picked, if it is still the
// one shown.
func (b *Browser) gotFiles() {
	select {
	case pk := <-b.picked:
		b.picking = false
		if pk.rt == b.rt {
			pk.in.SetFiles(pk.files, true)
		}
	default:
	}
}
