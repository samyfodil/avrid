package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"connectrpc.com/connect"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// An InputFile is a file for a file input: the file at Path, or else one
// named Name of type MimeType holding Buffer, as Playwright's FilePayload
// is, modified at LastModified, or when it is set if that is zero.
type InputFile struct {
	Path         string
	Name         string
	MimeType     string
	Buffer       []byte
	LastModified time.Time
}

// SetInputFiles gives the file input ref names files, as Playwright's
// setInputFiles does: files read from their paths as a user picking them
// would, firing input and change if they are not the files it has, and
// files given whole as a script would, firing input and change that are
// not trusted. A label stands for its control. It waits for the element
// to be there, not to be visible. None clears the input.
func (p *Page) SetInputFiles(ctx context.Context, ref string, files ...InputFile) error {
	return p.setInputFiles(ctx, target{ref: ref}, files)
}

// SetInputFiles gives the file input l finds files, as Page.SetInputFiles
// does.
func (l *Locator) SetInputFiles(ctx context.Context, files ...InputFile) error {
	return l.p.setInputFiles(ctx, l.target(), files)
}

func (p *Page) setInputFiles(ctx context.Context, tg target, in []InputFile) error {
	files, fromPaths, err := inputFiles(in)
	if err != nil {
		return fmt.Errorf("browser: set input files %s: %w", tg, err)
	}
	if ch := p.c.child; ch != nil {
		ws := make([]*browserv1.InputFile, len(files))
		for i, f := range files {
			ws[i] = &browserv1.InputFile{Name: f.Name, MimeType: f.Type, Data: f.Data, LastModifiedMs: f.Modified.UnixMilli(), Path: f.Path}
		}
		_, err := act(ctx, ch, p, ch.client.SetInputFiles, &browserv1.SetInputFilesRequest{PageId: p.id, Target: tg.wire(), Files: ws, FromPaths: fromPaths})
		return err
	}
	return p.giveFiles(ctx, tg, files, fromPaths)
}

func (p *Page) giveFiles(ctx context.Context, tg target, files []page.File, fromPaths bool) error {
	return p.act(ctx, "set input files", tg, label, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
		if n.LocalName() != "input" {
			return "", fmt.Errorf("browser: set input files %s: not an input", tg)
		}
		if !n.IsFileInput() {
			return "", fmt.Errorf("browser: set input files %s: not a file input", tg)
		}
		if !n.HasAttr("multiple") && len(files) > 1 {
			return "", fmt.Errorf("browser: set input files %s: an input without multiple takes one file, not %d", tg, len(files))
		}
		if fromPaths {
			n.SetFilesFromPaths(files)
			return "", nil
		}
		n.SetFiles(files, false)
		n.Dispatch(&page.Event{Type: "input", Bubbles: true, Composed: true})
		n.Dispatch(&page.Event{Type: "change", Bubbles: true})
		return "", nil
	})
}

// DropFiles drags files from outside the page onto the element ref names
// and drops them there, as a user dragging them in from another program
// does, once it is visible, stable and takes pointer events there: it
// fires dragenter and dragover, then dragover and drop if the page or a
// file input there takes them, which a file input does as files picked
// for it, if it is not disabled and takes more than one or there is one,
// as Chrome does with files dragged in by its DevTools protocol.
func (p *Page) DropFiles(ctx context.Context, ref string, files ...InputFile) error {
	return p.dropFiles(ctx, target{ref: ref}, files)
}

// DropFiles drops files on the element l finds, as Page.DropFiles does.
func (l *Locator) DropFiles(ctx context.Context, files ...InputFile) error {
	return l.p.dropFiles(ctx, l.target(), files)
}

func (p *Page) dropFiles(ctx context.Context, tg target, in []InputFile) error {
	files, _, err := inputFiles(in)
	if err != nil {
		return fmt.Errorf("browser: drop files %s: %w", tg, err)
	}
	if ch := p.c.child; ch != nil {
		ws := make([]*browserv1.InputFile, len(files))
		for i, f := range files {
			ws[i] = &browserv1.InputFile{Name: f.Name, MimeType: f.Type, Data: f.Data, LastModifiedMs: f.Modified.UnixMilli(), Path: f.Path}
		}
		_, err := act(ctx, ch, p, ch.client.DropFiles, &browserv1.DropFilesRequest{PageId: p.id, Target: tg.wire(), Files: ws})
		return err
	}
	return p.dropGiven(ctx, tg, files)
}

func (p *Page) dropGiven(ctx context.Context, tg target, files []page.File) error {
	if len(files) == 0 {
		return fmt.Errorf("browser: drop files %s: no files", tg)
	}
	return p.act(ctx, "drop files", tg, visible|stable|pointer, nil, func(t *Tab, _ page.Node, x, y float64) (waiting, error) {
		pg := t.rt.Page()
		px, py := t.pagePoint(x, y)
		m := page.Mods(t.in.mods)
		pg.DragFiles(px, py, files, m)
		pg.DragFiles(px, py, files, m)
		pg.DropFiles(px, py, files, m)
		return "", nil
	})
}

func (s *server) DropFiles(ctx context.Context, req *connect.Request[browserv1.DropFilesRequest]) (*connect.Response[browserv1.DropFilesResponse], error) {
	m := req.Msg
	err := s.onTarget(ctx, "DropFiles", req.Header(), m.PageId, m.Target, func(ctx context.Context, p *Page, tg target) error {
		files := make([]page.File, len(m.Files))
		for i, f := range m.Files {
			files[i] = page.File{Name: f.Name, Type: f.MimeType, Data: f.Data, Modified: time.UnixMilli(f.LastModifiedMs), Path: f.Path}
		}
		return p.dropGiven(ctx, tg, files)
	})
	return reply(s, &browserv1.DropFilesResponse{}, err)
}

// inputFiles are the files of in for a page, read from their paths if
// they have them, which they all do or none does.
func inputFiles(in []InputFile) (_ []page.File, fromPaths bool, _ error) {
	files := make([]page.File, 0, len(in))
	now := time.Now()
	for i, f := range in {
		if (f.Path != "") != (in[0].Path != "") {
			return nil, false, errors.New("files given by path and whole together")
		}
		if f.Path == "" {
			mod := f.LastModified
			if mod.IsZero() {
				mod = now
			}
			files = append(files, page.File{Name: f.Name, Type: f.MimeType, Data: f.Buffer, Modified: mod})
			continue
		}
		abs, err := filepath.Abs(f.Path)
		if err != nil {
			return nil, false, err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return nil, false, err
		}
		if !st.Mode().IsRegular() {
			return nil, false, fmt.Errorf("file %d, %s, is not a regular file", i, f.Path)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, false, err
		}
		files = append(files, page.File{Name: filepath.Base(abs), Type: fileType(abs), Data: data, Modified: st.ModTime(), Path: abs})
	}
	return files, len(in) > 0 && in[0].Path != "", nil
}

// A FileChooser is a file picker a page opened for a file input, which
// Page.OnFileChooser takes in place of a user, as Playwright's is.
type FileChooser struct {
	p        *Page
	ref      string
	multiple bool
}

// Page is the page that opened the picker.
func (f *FileChooser) Page() *Page { return f.p }

// Element is the ref of the file input the picker is for.
func (f *FileChooser) Element() string { return f.ref }

// IsMultiple reports whether the input takes more than one file.
func (f *FileChooser) IsMultiple() bool { return f.multiple }

// SetFiles gives the input files, as Page.SetInputFiles does.
func (f *FileChooser) SetFiles(ctx context.Context, files ...InputFile) error {
	return f.p.SetInputFiles(ctx, f.ref, files...)
}

// OnFileChooser has fn told of each file picker the page opens, on a
// goroutine of the page's choosers, in place of the picker: while it is
// set, no picker shows and the input gets no files until fn gives them.
// Without it a picker closes at once, as headless Chrome's does, unless
// Options.PickFiles shows one. Nil stops it.
func (p *Page) OnFileChooser(fn func(*FileChooser)) error {
	return p.choosers.set("chooser", fn)
}

// ExpectFileChooser runs do, if not nil, and is the first file picker the
// page opens from before it runs, as Playwright's waitForEvent of
// filechooser is; bounded by ctx and the context's ActionTimeout.
func (p *Page) ExpectFileChooser(ctx context.Context, do func() error) (*FileChooser, error) {
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	got := make(chan *FileChooser, 1)
	stop, err := p.choosers.waiter(func(f *FileChooser) {
		select {
		case got <- f:
		default:
		}
	})
	defer stop()
	if err != nil {
		return nil, err
	}
	if do != nil {
		if err := do(); err != nil {
			return nil, err
		}
	}
	select {
	case f := <-got:
		return f, nil
	case <-p.dead:
		return nil, p.err
	case <-ctx.Done():
		return nil, fmt.Errorf("browser: waiting for a file chooser: %w", ctx.Err())
	}
}

// fileChooser tells the page's choosers of the picker it opens for file
// input in, of the document of rt, if any watch, reporting whether they
// do. It runs on the page's goroutine.
func (p *Page) fileChooser(rt *js.Runtime, in page.Node, multiple bool) bool {
	if !p.choosers.active() {
		return false
	}
	p.refs.forDocument(rt)
	p.choosers.tell(&FileChooser{p: p, ref: p.refs.refOf(in), multiple: multiple})
	return true
}

func (s *server) SetInputFiles(ctx context.Context, req *connect.Request[browserv1.SetInputFilesRequest]) (*connect.Response[browserv1.SetInputFilesResponse], error) {
	m := req.Msg
	err := s.onTarget(ctx, "SetInputFiles", req.Header(), m.PageId, m.Target, func(ctx context.Context, p *Page, tg target) error {
		files := make([]page.File, len(m.Files))
		for i, f := range m.Files {
			files[i] = page.File{Name: f.Name, Type: f.MimeType, Data: f.Data, Modified: time.UnixMilli(f.LastModifiedMs), Path: f.Path}
		}
		return p.giveFiles(ctx, tg, files, m.FromPaths)
	})
	return reply(s, &browserv1.SetInputFilesResponse{}, err)
}

func (s *server) WatchFileChooser(ctx context.Context, req *connect.Request[browserv1.WatchFileChooserRequest]) (*connect.Response[browserv1.WatchFileChooserResponse], error) {
	m := req.Msg
	err := s.on(ctx, "WatchFileChooser", req.Header(), m.PageId, func(_ context.Context, p *Page) error {
		if !m.On {
			p.choosers.setInline(nil)
			return nil
		}
		p.choosers.setInline(func(f *FileChooser) {
			s.tell(&browserv1.EventsResponse{PageId: m.PageId, Event: &browserv1.EventsResponse_FileChooser{
				FileChooser: &browserv1.FileChooser{Ref: f.ref, Multiple: f.multiple}}})
		})
		return nil
	})
	return reply(s, &browserv1.WatchFileChooserResponse{}, err)
}
