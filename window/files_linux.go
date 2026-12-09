//go:build linux

package window

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// pickFiles shows GNOME's file dialog through zenity, or KDE's through
// kdialog, whichever the system has.
func pickFiles(f filter, multiple bool) ([]string, error) {
	var cmd *exec.Cmd
	var globs []string
	for _, e := range f.allExts() {
		globs = append(globs, "*."+e, "*."+strings.ToUpper(e))
	}
	if p, err := exec.LookPath("zenity"); err == nil {
		args := []string{"--file-selection", "--title=Open"}
		if multiple {
			args = append(args, "--multiple", "--separator=\n")
		}
		if !f.all() {
			args = append(args, "--file-filter="+f.name()+" | "+strings.Join(globs, " "), "--file-filter=All files | *")
		}
		cmd = exec.Command(p, args...)
	} else if p, err := exec.LookPath("kdialog"); err == nil {
		args := []string{"--title", "Open", "--getopenfilename"}
		if multiple {
			args = append(args, "--multiple", "--separate-output")
		}
		dir, err := os.UserHomeDir()
		if err != nil {
			dir = "."
		}
		args = append(args, dir)
		if !f.all() {
			args = append(args, strings.Join(globs, " ")+"|"+f.name())
		}
		cmd = exec.Command(p, args...)
	} else {
		return nil, fmt.Errorf("window: no file dialog: neither zenity nor kdialog is installed")
	}
	out, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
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
