//go:build linux

package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// globs are the patterns of the files with exts, in either case.
func globs(exts []string) []string {
	var gs []string
	for _, e := range exts {
		gs = append(gs, "*."+e, "*."+strings.ToUpper(e))
	}
	return gs
}

// dialogArgs are the arguments for d's filters and starting point of
// zenity and of kdialog, which starts at start, a folder or a path.
func dialogArgs(d FileDialog, start string) (z, k []string) {
	if start != "" {
		z = append(z, "--filename="+start)
	}
	k = append(k, start)
	if d.Directory {
		return z, k
	}
	fs := dialogFilters(d)
	if allFiles(fs) {
		return z, k
	}
	var kf []string
	for _, f := range fs {
		if f.exts == nil {
			z = append(z, "--file-filter="+f.name+" | *")
			continue
		}
		g := strings.Join(globs(f.exts), " ")
		z = append(z, "--file-filter="+f.name+" | "+g)
		kf = append(kf, g+"|"+f.name)
	}
	return z, append(k, strings.Join(kf, "\n"))
}

// home is the user's home folder, the folder dialogs start in.
func home() string {
	if dir, err := os.UserHomeDir(); err == nil {
		return dir
	}
	return "."
}

// dialogParent is a dialog's window as the desktop portal takes one.
type dialogParent = string

// openFiles shows the desktop's file dialog through xdg-desktop-portal,
// or where no portal answers GNOME's through zenity, or KDE's through
// kdialog, whichever the system has.
func openFiles(d FileDialog, parent string) ([]string, error) {
	if paths, err := portalFiles(false, d, parent); !errors.Is(err, errNoPortal) {
		return paths, err
	}
	title := d.Title
	if title == "" {
		title = "Open"
	}
	z := []string{"--file-selection", "--title=" + title}
	k := []string{"--title", title, "--getopenfilename"}
	if d.Directory {
		z = append(z, "--directory")
		k[2] = "--getexistingdirectory"
	}
	if d.Multiple {
		z = append(z, "--multiple", "--separator=\n")
		k = append(k, "--multiple", "--separate-output")
	}
	start := ""
	if d.Folder != "" {
		start = filepath.Clean(d.Folder) + string(filepath.Separator)
	}
	za, ka := dialogArgs(d, start)
	if start == "" {
		ka[0] = home()
	}
	out, _, err := dialog(append(z, za...), append(k, ka...))
	var paths []string
	for p := range strings.SplitSeq(out, "\n") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, err
}

func saveFile(d FileDialog, parent string) (string, error) {
	if paths, err := portalFiles(true, d, parent); !errors.Is(err, errNoPortal) {
		if len(paths) == 0 {
			return "", err
		}
		return paths[0], err
	}
	title := d.Title
	if title == "" {
		title = "Save"
	}
	start := d.Name
	switch {
	case d.Folder != "" && !filepath.IsAbs(start):
		start = filepath.Join(d.Folder, start)
	case !filepath.IsAbs(start):
		start = filepath.Join(home(), start)
	}
	za, ka := dialogArgs(FileDialog{Filters: d.Filters, NoAllFiles: d.NoAllFiles}, start)
	path, _, err := dialog(append([]string{"--file-selection", "--title=" + title, "--save", "--confirm-overwrite"}, za...),
		append([]string{"--title", title, "--getsavefilename"}, ka...))
	return path, err
}
