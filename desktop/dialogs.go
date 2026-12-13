package desktop

import (
	"fmt"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

// MessageKind is what a MessageDialog tells, which its icon shows, and
// for a QuestionMessage its buttons.
type MessageKind = window.MessageKind

const (
	InfoMessage     = window.InfoMessage
	WarningMessage  = window.WarningMessage
	ErrorMessage    = window.ErrorMessage
	QuestionMessage = window.QuestionMessage
)

// OpenFileDialog shows the system's dialog for the user to pick a file of
// the types accept names, as a file input's accept attribute does
// ("image/*,.pdf", "" for any), and returns its path, "" if they picked
// none. It and the other dialogs return once the user closes them, so
// the page's goroutine, which bound methods and OnDomReady run on, would
// wait for them, the window too: show them from a goroutine of the
// program's, or from the page with the runtime's.
func (a *App) OpenFileDialog(accept string) (string, error) {
	paths, err := window.PickFiles(accept, false)
	if len(paths) == 0 {
		return "", err
	}
	return paths[0], err
}

// OpenMultipleFilesDialog is OpenFileDialog for any number of files.
func (a *App) OpenMultipleFilesDialog(accept string) ([]string, error) {
	return window.PickFiles(accept, true)
}

// OpenDirectoryDialog has the user pick a folder and returns its path,
// "" if they picked none.
func (a *App) OpenDirectoryDialog() (string, error) { return window.PickFolder() }

// SaveFileDialog has the user choose where to save a file, suggesting
// name, and returns the path, "" if they chose none; the user agreed to
// replace a file there.
func (a *App) SaveFileDialog(name string) (string, error) { return window.SaveFile(name) }

// MessageDialog tells the user text, titled title, with an OK button, OK
// and Cancel if cancel, or Yes and No for a QuestionMessage, and returns
// whether they chose OK or Yes.
func (a *App) MessageDialog(kind MessageKind, title, text string, cancel bool) (bool, error) {
	return window.Message(kind, title, text, cancel)
}

// OpenURL opens u, an http or https URL, in the person's default browser,
// and returns once the system took it; other schemes are refused.
func (a *App) OpenURL(u string) error { return window.OpenURL(u) }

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
func (a *App) dialogOps() map[string]js.Func {
	return map[string]js.Func{
		opPrefix + "openFile": func(c *js.Call) (any, error) {
			accept, multiple := c.Arg(0).String(), c.Arg(1).Bool()
			return a.showDialog(c, func() (any, error) {
				paths, err := window.PickFiles(accept, multiple)
				switch {
				case err != nil:
					return nil, err
				case multiple:
					return append([]string{}, paths...), nil
				case len(paths) == 0:
					return "", nil
				}
				return paths[0], nil
			}), nil
		},
		opPrefix + "openDirectory": func(c *js.Call) (any, error) {
			return a.showDialog(c, func() (any, error) { return window.PickFolder() }), nil
		},
		opPrefix + "saveFile": func(c *js.Call) (any, error) {
			name := c.Arg(0).String()
			return a.showDialog(c, func() (any, error) { return window.SaveFile(name) }), nil
		},
		opPrefix + "message": func(c *js.Call) (any, error) {
			kind, ok := map[string]MessageKind{"info": InfoMessage, "warning": WarningMessage, "error": ErrorMessage, "question": QuestionMessage}[c.Arg(0).String()]
			if !ok {
				p := c.Pending()
				p.Reject(js.TypeError("no message dialog of type %q: info, warning, error or question", c.Arg(0).String()))
				return p, nil
			}
			title, text, cancel := c.Arg(1).String(), c.Arg(2).String(), c.Arg(3).Bool()
			return a.showDialog(c, func() (any, error) { return window.Message(kind, title, text, cancel) }), nil
		},
		opPrefix + "openURL": func(c *js.Call) (any, error) {
			u, p := c.Arg(0).String(), c.Pending()
			go func() {
				if err := window.OpenURL(u); err != nil {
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
		_, err = window.Message(InfoMessage, title, message, false)
		ok = true
	case "confirm":
		ok, err = window.Message(InfoMessage, title, message, true)
	case "prompt":
		text, ok, err = window.Prompt(title, message, text)
	case "beforeunload":
		ok, err = window.Message(WarningMessage, "Leave site?", "Changes that you made may not be saved.", true)
	}
	if err != nil {
		a.report(fmt.Errorf("desktop: %s dialog: %w", kind, err))
	}
	return text, ok
}
