//go:build darwin

package window

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// kindUTIs are the uniform type identifiers of the files of each kind.
var kindUTIs = map[string]string{"image": "public.image", "video": "public.movie", "audio": "public.audio"}

// pickFiles shows the system's open panel through osascript.
func pickFiles(f filter, multiple bool) ([]string, error) {
	choose := `choose file with prompt "Open"`
	if !f.all() {
		var types []string
		for _, k := range f.kinds {
			types = append(types, strconv.Quote(kindUTIs[k]))
		}
		for _, e := range f.exts {
			types = append(types, strconv.Quote(e))
		}
		choose += " of type {" + strings.Join(types, ", ") + "}"
	}
	if multiple {
		choose += " with multiple selections allowed"
	}
	script := []string{
		"activate",
		"set picked to (" + choose + ")",
		"if class of picked is not list then set picked to {picked}",
		`set out to ""`,
		"repeat with f in picked",
		"set out to out & POSIX path of f & linefeed",
		"end repeat",
		"out",
	}
	var args []string
	for _, l := range script {
		args = append(args, "-e", l)
	}
	out, err := exec.Command("osascript", args...).Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && strings.Contains(string(exit.Stderr), "-128") {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("window: file dialog: %w", err)
	}
	var paths []string
	for p := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}
