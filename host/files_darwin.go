//go:build darwin

package host

import (
	"strconv"
	"strings"
)

// dialogParent is the NSWindow a dialog is a sheet on.
type dialogParent = uintptr

// kindUTIs are the uniform type identifiers of the files of each kind.
var kindUTIs = map[string]string{"image": "public.image", "video": "public.movie", "audio": "public.audio"}

// chooseArgs are the parameters for d of AppleScript's choose commands:
// the prompt, item 1 of argv, the folder it starts in, item 2, and for
// files the types of d's filters, all of which it offers at once.
func chooseArgs(d FileDialog, title string) (string, []string) {
	if d.Title != "" {
		title = d.Title
	}
	params := " with prompt (item 1 of argv)"
	argv := []string{title, d.Folder}
	if d.Folder != "" {
		params += " default location (POSIX file (item 2 of argv))"
	}
	return params, argv
}

// openFiles shows the system's open panel as a sheet on window owner, or
// with no window through osascript, offering the types of all of d's
// filters, as AppleScript has one list of them.
func openFiles(d FileDialog, owner uintptr) ([]string, error) {
	if owner != 0 {
		return sheetDialog(false, d, owner)
	}
	choose, argv := chooseArgs(d, "Open")
	if d.Directory {
		choose = "choose folder" + choose
	} else {
		choose = "choose file" + choose
		var types []string
		for _, ff := range d.Filters {
			f := fileFilter(ff.Types)
			if f.all() {
				continue
			}
			for _, k := range f.kinds {
				types = append(types, strconv.Quote(kindUTIs[k]))
			}
			for _, e := range f.exts {
				types = append(types, strconv.Quote(e))
			}
		}
		if len(types) > 0 {
			choose += " of type {" + strings.Join(types, ", ") + "}"
		}
	}
	if d.Multiple {
		choose += " with multiple selections allowed"
	}
	out, _, err := osascript([]string{
		"set picked to (" + choose + ")",
		"if class of picked is not list then set picked to {picked}",
		`set out to ""`,
		"repeat with f in picked",
		"set out to out & POSIX path of f & linefeed",
		"end repeat",
		"out",
	}, argv...)
	var paths []string
	for p := range strings.SplitSeq(out, "\n") {
		if p != "" {
			if d.Directory && p != "/" {
				p = strings.TrimSuffix(p, "/")
			}
			paths = append(paths, p)
		}
	}
	return paths, err
}

func saveFile(d FileDialog, owner uintptr) (string, error) {
	if owner != 0 {
		paths, err := sheetDialog(true, d, owner)
		if len(paths) == 0 {
			return "", err
		}
		return paths[0], err
	}
	choose, argv := chooseArgs(d, "Save")
	path, _, err := osascript([]string{`POSIX path of (choose file name` + choose + ` default name (item 3 of argv))`}, append(argv, d.Name)...)
	return path, err
}
