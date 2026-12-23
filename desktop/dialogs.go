package desktop

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/js"
)

// MessageKind is what a MessageDialog tells, which its icon shows, and
// for a QuestionMessage its buttons.
type MessageKind = host.MessageKind

const (
	InfoMessage     = host.InfoMessage
	WarningMessage  = host.WarningMessage
	ErrorMessage    = host.ErrorMessage
	QuestionMessage = host.QuestionMessage
)

// FileDialog is what a dialog for opening files or a folder, or for
// saving a file, offers: its title, the folder it starts in, the name it
// suggests, the kinds of files it offers, by a file input's accept
// types, and whether it picks several or folders.
type (
	FileDialog = host.FileDialog
	FileFilter = host.FileFilter
)

// OpenFiles shows the system's dialog for the user to pick files, or
// folders, as d says, in front of the app's first window, and returns
// their paths, none if they picked none. It and the other dialogs return
// once the user closes them, so the page's goroutine, which bound methods
// and OnDomReady run on, would wait for them: show them from a goroutine
// of the program's, or from the page with the runtime's.
func (a *App) OpenFiles(d FileDialog) ([]string, error) { return a.main.OpenFiles(d) }

// SaveFile has the user choose where to save a file, as d says, in front
// of the app's first window, and returns the path, "" if they chose
// none; the user agreed to replace a file there.
func (a *App) SaveFile(d FileDialog) (string, error) { return a.main.SaveFile(d) }

// OpenFiles is App.OpenFiles, the dialog in front of w.
func (w *Window) OpenFiles(d FileDialog) ([]string, error) { return w.dialogs().OpenFiles(d) }

// SaveFile is App.SaveFile, the dialog in front of w.
func (w *Window) SaveFile(d FileDialog) (string, error) { return w.dialogs().SaveFile(d) }

// fileDialogs shows the system's file dialogs.
type fileDialogs interface {
	OpenFiles(FileDialog) ([]string, error)
	SaveFile(FileDialog) (string, error)
}

// windowPicker shows the dialogs of a window's file inputs, in front of
// it.
type windowPicker struct{ w *Window }

func (p windowPicker) OpenFiles(_ context.Context, d FileDialog) ([]string, error) {
	return p.w.OpenFiles(d)
}

func (p windowPicker) SaveFile(_ context.Context, d FileDialog) (string, error) {
	return p.w.SaveFile(d)
}

// hostDialogs are the system's dialogs of no window.
type hostDialogs struct{}

func (hostDialogs) OpenFiles(d FileDialog) ([]string, error) { return host.OpenFiles(d) }
func (hostDialogs) SaveFile(d FileDialog) (string, error)    { return host.SaveFile(d) }

// dialogs are those of the window's, where it is open and shows them.
func (w *Window) dialogs() fileDialogs {
	w.app.mu.Lock()
	f := w.frame
	w.app.mu.Unlock()
	if f != nil {
		if d, ok := f.Window.(fileDialogs); ok {
			return d
		}
	}
	return hostDialogs{}
}

// OpenFileDialog shows the system's dialog for the user to pick a file of
// the types accept names, as a file input's accept attribute does
// ("image/*,.pdf", "" for any), and returns its path, "" if they picked
// none, as OpenFiles does.
func (a *App) OpenFileDialog(accept string) (string, error) {
	paths, err := a.OpenFiles(acceptDialog(accept, false))
	if len(paths) == 0 {
		return "", err
	}
	return paths[0], err
}

// OpenMultipleFilesDialog is OpenFileDialog for any number of files.
func (a *App) OpenMultipleFilesDialog(accept string) ([]string, error) {
	return a.OpenFiles(acceptDialog(accept, true))
}

// OpenDirectoryDialog has the user pick a folder and returns its path,
// "" if they picked none.
func (a *App) OpenDirectoryDialog() (string, error) {
	paths, err := a.OpenFiles(FileDialog{Directory: true})
	if len(paths) == 0 {
		return "", err
	}
	return paths[0], err
}

// SaveFileDialog has the user choose where to save a file, suggesting
// name, as SaveFile does.
func (a *App) SaveFileDialog(name string) (string, error) { return a.SaveFile(FileDialog{Name: name}) }

// acceptDialog is the dialog for files of the types accept names, one
// or, if multiple, several.
func acceptDialog(accept string, multiple bool) FileDialog {
	return FileDialog{Filters: []FileFilter{{Types: accept}}, Multiple: multiple}
}

// pageDialog is a file dialog as the runtime asks for one, in JSON.
type pageDialog struct {
	Title, Folder, Name string
	Filters             []struct{ Name, Types string }
	Multiple, Directory bool
}

// fileDialog is the dialog the runtime asks for in JSON s.
func fileDialog(s string) (FileDialog, error) {
	var p pageDialog
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return FileDialog{}, js.TypeError("a file dialog's options: %v", err)
	}
	d := FileDialog{Title: p.Title, Folder: p.Folder, Name: p.Name, Multiple: p.Multiple, Directory: p.Directory}
	for _, f := range p.Filters {
		d.Filters = append(d.Filters, FileFilter{Name: f.Name, Types: f.Types})
	}
	return d, nil
}

// MessageDialog tells the user text, titled title, with an OK button, OK
// and Cancel if cancel, or Yes and No for a QuestionMessage, and returns
// whether they chose OK or Yes.
func (a *App) MessageDialog(kind MessageKind, title, text string, cancel bool) (bool, error) {
	return host.Message(kind, title, text, cancel)
}

// OpenURL opens u, an http or https URL, in the person's default browser,
// and returns once the system took it; other schemes are refused.
func (a *App) OpenURL(u string) error { return host.OpenURL(u) }

// showDialog has the app's dialog goroutine show a dialog for the page,
// which waits for it as a promise, settled with what show gives: one
// goroutine for all of them, which shows them one after the other, as
// the user answers.
func (a *App) showDialog(c *js.Call, show func() (any, error)) *js.Pending {
	p := c.Pending()
	a.dialogs.Do(func() {
		go func() {
			for {
				select {
				case fn := <-a.dialogJobs:
					fn()
				case <-a.done:
					return
				}
			}
		}()
	})
	job := func() {
		v, err := show()
		if err != nil {
			p.Reject(err)
			return
		}
		p.Resolve(v)
	}
	select {
	case a.dialogJobs <- job:
	case <-a.done:
	}
	return p
}

// dialogOps are the runtime's dialogs, and its OpenURL, which may wait
// for the system's bus for seconds.
func (a *App) dialogOps(w *Window) map[string]js.Func {
	return map[string]js.Func{
		opPrefix + "openFile": func(c *js.Call) (any, error) {
			d, err := fileDialog(c.Arg(0).String())
			if err != nil {
				return nil, err
			}
			return a.showDialog(c, func() (any, error) {
				paths, err := w.OpenFiles(d)
				switch {
				case err != nil:
					return nil, err
				case d.Multiple:
					return append([]string{}, paths...), nil
				case len(paths) == 0:
					return "", nil
				}
				return paths[0], nil
			}), nil
		},
		opPrefix + "saveFile": func(c *js.Call) (any, error) {
			d, err := fileDialog(c.Arg(0).String())
			if err != nil {
				return nil, err
			}
			return a.showDialog(c, func() (any, error) { return w.SaveFile(d) }), nil
		},
		opPrefix + "message": func(c *js.Call) (any, error) {
			kind, ok := map[string]MessageKind{"info": InfoMessage, "warning": WarningMessage, "error": ErrorMessage, "question": QuestionMessage}[c.Arg(0).String()]
			if !ok {
				p := c.Pending()
				p.Reject(js.TypeError("no message dialog of type %q: info, warning, error or question", c.Arg(0).String()))
				return p, nil
			}
			title, text, cancel := c.Arg(1).String(), c.Arg(2).String(), c.Arg(3).Bool()
			return a.showDialog(c, func() (any, error) { return host.Message(kind, title, text, cancel) }), nil
		},
		opPrefix + "openURL": func(c *js.Call) (any, error) {
			u, p := c.Arg(0).String(), c.Pending()
			go func() {
				if err := host.OpenURL(u); err != nil {
					p.Reject(err)
					return
				}
				p.Resolve(nil)
			}()
			return p, nil
		},
	}
}

// pageDialog answers the page's alert, confirm, prompt and beforeunload
// with the system's dialogs, titled as the window is.
func (w *Window) pageDialog(kind, message, text string) (string, bool) {
	a, title := w.app, w.Title()
	var ok bool
	var err error
	switch kind {
	case "alert":
		_, err = host.Message(InfoMessage, title, message, false)
		ok = true
	case "confirm":
		ok, err = host.Message(InfoMessage, title, message, true)
	case "prompt":
		text, ok, err = host.Prompt(title, message, text)
	case "beforeunload":
		ok, err = host.Message(WarningMessage, "Leave site?", "Changes that you made may not be saved.", true)
	}
	if err != nil {
		a.report(fmt.Errorf("desktop: %s dialog: %w", kind, err))
	}
	return text, ok
}
