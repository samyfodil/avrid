package browser

import (
	"context"
	"fmt"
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
// runs, in pk's dialog, which runs while the page does.
func (b *Tab) pickFiles(pk FilePicker, rt *js.Runtime, in page.Node, accept string, multiple bool) {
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
		paths, err := pk.OpenFiles(ctx, acceptDialog(accept, multiple))
		if err != nil {
			b.logError(fmt.Errorf("file dialog: %w", err))
		}
		b.picked <- picked{rt, in, readFiles(paths)}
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
