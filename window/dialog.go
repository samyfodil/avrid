package window

// FileDialog is what a dialog for opening files or a folder, or for
// saving a file, is asked to offer.
type FileDialog struct {
	// Title is the dialog's title, the system's own if empty.
	Title string
	// Folder is the folder the dialog starts in.
	Folder string
	// Name is the name a save dialog suggests.
	Name string
	// Filters are the kinds of files the dialog offers, the first chosen,
	// all files after them unless NoAllFiles, or there are none.
	Filters    []FileFilter
	NoAllFiles bool
	// Multiple lets the user pick more than one.
	Multiple bool
	// Directory picks folders in place of files.
	Directory bool
}

// FileFilter is a kind of files a dialog offers: Types are their types
// as a file input's accept attribute names them, as "image/*,.png,.jpg",
// and Name what the dialog calls them, a name of their types' if empty.
type FileFilter struct {
	Name, Types string
}
