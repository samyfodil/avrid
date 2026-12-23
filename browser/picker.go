package browser

import (
	"context"
	"errors"

	"github.com/samyfodil/avrid/window"
)

// FilePicker shows the system's dialogs for a page to have the user pick
// files, as a file input's picker, or choose where to save one. Each
// method returns once the dialog is closed, with nothing, not an error,
// if the user chose nothing; ctx ends with the tab.
type FilePicker interface {
	OpenFiles(ctx context.Context, d window.FileDialog) ([]string, error)
	SaveFile(ctx context.Context, d window.FileDialog) (string, error)
}

// windowPicker is a window that shows the system's dialogs as its own,
// as host.Window does.
type windowPicker interface {
	OpenFiles(d window.FileDialog) ([]string, error)
	SaveFile(d window.FileDialog) (string, error)
}

// errNoPicker is a dialog with nothing to show it.
var errNoPicker = errors.New("browser: nothing shows file dialogs")

// picker is the tab's FilePicker: Options.Picker, else its window where
// the window shows dialogs, else nil.
func (b *Tab) picker() FilePicker {
	if b.opt.Picker != nil {
		return b.opt.Picker
	}
	if w, ok := b.win.(windowPicker); ok {
		return windowFilePicker{w}
	}
	return nil
}

// windowFilePicker is a FilePicker of a window's dialogs.
type windowFilePicker struct{ w windowPicker }

func (p windowFilePicker) OpenFiles(_ context.Context, d window.FileDialog) ([]string, error) {
	return p.w.OpenFiles(d)
}

func (p windowFilePicker) SaveFile(_ context.Context, d window.FileDialog) (string, error) {
	return p.w.SaveFile(d)
}

// acceptDialog is the dialog of a file input whose accept attribute is
// accept, for one file or, if multiple, several.
func acceptDialog(accept string, multiple bool) window.FileDialog {
	return window.FileDialog{Filters: []window.FileFilter{{Types: accept}}, Multiple: multiple}
}

// OpenFiles and SaveFile show the window's dialogs, as it shows them.
func (r *relay) OpenFiles(d window.FileDialog) ([]string, error) {
	if w, ok := r.Window.(windowPicker); ok {
		return w.OpenFiles(d)
	}
	return nil, errNoPicker
}

func (r *relay) SaveFile(d window.FileDialog) (string, error) {
	if w, ok := r.Window.(windowPicker); ok {
		return w.SaveFile(d)
	}
	return "", errNoPicker
}
