package browser

import (
	"context"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/window"
)

// picked is what the user picked in a file dialog for input in of the
// page rt runs.
type picked struct {
	rt    *js.Runtime
	in    page.Node
	files []page.File
}

// pickFiles has the user pick files for file input in of the page rt
// runs, in pk's dialog, which runs while the page does: a folder, if dir,
// whose files the input takes, as one with webkitdirectory does.
func (b *Tab) pickFiles(pk FilePicker, rt *js.Runtime, in page.Node, accept string, multiple, dir bool) {
	b.picking = true
	ctx, cancel := context.WithCancel(context.Background())
	stop := b.stop
	go func() {
		select {
		case <-stop:
		case <-ctx.Done():
		}
		cancel()
	}()
	panics.Go(func() {
		defer cancel()
		d := acceptDialog(accept, multiple)
		if dir {
			d = window.FileDialog{Title: "Select Folder to Upload", Directory: true}
		}
		paths, err := pk.OpenFiles(ctx, d)
		if err != nil {
			b.logError(fmt.Errorf("file dialog: %w", err))
		}
		files := readFiles(paths)
		if dir {
			files = nil
			if len(paths) > 0 {
				files = folderFiles(paths[0])
			}
		}
		b.picked <- picked{rt, in, files}
	}, func(err error) {
		b.logError(fmt.Errorf("file dialog: %w", err))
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

// folderFiles are the files under folder dir, each with its path from
// dir's parent, as Chrome lists a folder picked for an input with
// webkitdirectory: by net::DirectoryLister's NO_SORT_RECURSIVE listing, a
// folder's entries in the order the system reads them, then the folder
// found last of those not yet listed, links followed and a folder listed
// once; then, as FileChooserImpl's RemoveSymlinks, without the links and
// what is in a linked folder, so that a folder listed first through a link
// is not there at all. What cannot be read is left out, and of what is not
// a folder all but regular files, which a pipe, say, would not end.
func folderFiles(dir string) []page.File {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	root := filepath.Dir(dir)
	cut := len(root)
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		cut++
	}
	if root == dir {
		cut = 0
	}
	seen := map[string]bool{}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		seen[real] = true
	}
	type folder struct {
		path   string
		linked bool
	}
	var files []page.File
	pending := []folder{{dir, false}}
	for len(pending) > 0 {
		d := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		f, err := os.Open(d.path)
		if err != nil {
			continue
		}
		ents, _ := f.ReadDir(-1)
		f.Close()
		for _, e := range ents {
			p := filepath.Join(d.path, e.Name())
			st, err := os.Stat(p)
			if err != nil {
				continue
			}
			linked := d.linked || e.Type()&fs.ModeSymlink != 0
			if st.IsDir() {
				if real, err := filepath.EvalSymlinks(p); err == nil && !seen[real] {
					seen[real] = true
					pending = append(pending, folder{p, linked})
				}
				continue
			}
			if linked || !st.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			files = append(files, page.File{Name: e.Name(), Type: fileType(p), Data: data, Modified: st.ModTime(), Path: p,
				RelativePath: filepath.ToSlash(p[cut:])})
		}
	}
	return files
}

// dragItems are the items of a drag from another program, as a page
// takes them.
func dragItems(items []window.DragItem) []page.DragItem {
	out := make([]page.DragItem, len(items))
	for i, it := range items {
		out[i] = page.DragItem(it)
	}
	return out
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
// openFile is the file at path named name, as a file input that a
// traversal gives back its files reads it, if it is still a regular file.
func openFile(path, name string) (page.File, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return page.File{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return page.File{}, false
	}
	return page.File{Name: name, Type: fileType(path), Data: data, Modified: st.ModTime(), Path: path}, true
}

func fileType(p string) string {
	t := mime.TypeByExtension(strings.ToLower(filepath.Ext(p)))
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = t[:i]
	}
	return strings.ToLower(strings.TrimSpace(t))
}

// gotFiles gives the page the files the user picked, if it is still the
// one shown.
func (b *Tab) gotFiles() {
	select {
	case pk := <-b.picked:
		b.picking = false
		if pk.rt == b.rt {
			pk.in.SetFiles(pk.files, true)
		}
	default:
	}
}
