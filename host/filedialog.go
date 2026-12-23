package host

import "github.com/samyfodil/avrid/window"

type (
	FileDialog = window.FileDialog
	FileFilter = window.FileFilter
)

// OpenFiles shows a dialog for the user to pick files, or folders for a
// Directory dialog, one unless Multiple, and returns their paths, none if
// the user picked none. It returns once the dialog is closed.
func OpenFiles(d FileDialog) ([]string, error) {
	var none dialogParent
	return openFiles(d, none)
}

// SaveFile shows a dialog for the user to choose where to save a file,
// suggesting d.Name, and returns the path chosen, which they agreed to
// replace a file at, "" if they chose none.
func SaveFile(d FileDialog) (string, error) {
	var none dialogParent
	return saveFile(d, none)
}

// OpenFiles is the package's OpenFiles, the dialog the window's where
// the system has dialogs of windows: in front of it and keeping input
// from it while it is open.
func (w *Window) OpenFiles(d FileDialog) ([]string, error) { return openFiles(d, w.owner()) }

// SaveFile is the package's SaveFile, the dialog the window's as
// OpenFiles has it.
func (w *Window) SaveFile(d FileDialog) (string, error) { return saveFile(d, w.owner()) }

// owner is what the system's dialogs take as the window they are of: its
// HWND on Windows, its NSWindow on macOS, its handle for the desktop
// portal on Linux, none where they take none.
func (w *Window) owner() dialogParent {
	if o, ok := w.b.(interface{ dialogOwner() dialogParent }); ok {
		return o.dialogOwner()
	}
	var none dialogParent
	return none
}

// dialogFilter is a filter a dialog offers: its name and its files'
// extensions, without the dot, none for all files.
type dialogFilter struct {
	name string
	exts []string
}

// dialogFilters are the filters of d's, each of its types' extensions,
// its kinds' among them, then all files. A filter that offers all files
// is left out.
func dialogFilters(d FileDialog) []dialogFilter {
	var out []dialogFilter
	for _, ff := range d.Filters {
		f := fileFilter(ff.Types)
		if f.all() {
			continue
		}
		name := ff.Name
		if name == "" {
			name = f.name()
		}
		out = append(out, dialogFilter{name, f.allExts()})
	}
	if d.NoAllFiles && len(out) > 0 {
		return out
	}
	return append(out, dialogFilter{name: "All files"})
}

// allFiles reports whether filters fs are only that of all files.
func allFiles(fs []dialogFilter) bool { return len(fs) == 1 && fs[0].exts == nil }

// acceptDialog is the dialog a file input whose accept attribute is
// accept shows, for one file or, if multiple, several.
func acceptDialog(accept string, multiple bool) FileDialog {
	return FileDialog{Filters: []FileFilter{{Types: accept}}, Multiple: multiple}
}
