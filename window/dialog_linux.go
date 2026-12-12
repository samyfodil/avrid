//go:build linux

package window

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// dialog runs zenity with zargs, or kdialog with kargs if the system has
// no zenity, and returns what it wrote and whether the user accepted.
func dialog(zargs, kargs []string) (string, bool, error) {
	var cmd *exec.Cmd
	if p, err := exec.LookPath("zenity"); err == nil {
		cmd = exec.Command(p, zargs...)
	} else if p, err := exec.LookPath("kdialog"); err == nil {
		cmd = exec.Command(p, kargs...)
	} else {
		return "", false, errors.New("window: no dialogs: neither zenity nor kdialog is installed")
	}
	out, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("window: dialog: %w", err)
	}
	return strings.TrimSuffix(string(out), "\n"), true, nil
}

func message(kind MessageKind, title, text string, cancel bool) (bool, error) {
	z := []string{"--info", "--title=" + title, "--text=" + text, "--no-markup"}
	k := []string{"--title", title, "--msgbox", text}
	switch {
	case kind == QuestionMessage:
		z[0], k[2] = "--question", "--yesno"
	case cancel:
		z = append(z, "--ok-label=OK", "--cancel-label=Cancel")
		z[0] = "--question"
		k = append(k, "--yes-label", "OK", "--no-label", "Cancel")
		k[2] = "--yesno"
		if kind != InfoMessage {
			k[2] = "--warningyesno"
		}
	case kind == WarningMessage:
		z[0], k[2] = "--warning", "--sorry"
	case kind == ErrorMessage:
		z[0], k[2] = "--error", "--error"
	}
	_, ok, err := dialog(z, k)
	return ok, err
}

func prompt(title, text, value string) (string, bool, error) {
	return dialog([]string{"--entry", "--title=" + title, "--text=" + text, "--entry-text=" + value},
		[]string{"--title", title, "--inputbox", text, value})
}

func saveFile(name string) (string, error) {
	start := name
	if dir, err := os.UserHomeDir(); err == nil && !filepath.IsAbs(name) {
		start = filepath.Join(dir, name)
	}
	path, _, err := dialog([]string{"--file-selection", "--title=Save", "--save", "--confirm-overwrite", "--filename=" + start},
		[]string{"--title", "Save", "--getsavefilename", start})
	return path, err
}

func pickFolder() (string, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		dir = "."
	}
	path, _, err := dialog([]string{"--file-selection", "--title=Open", "--directory"},
		[]string{"--title", "Open", "--getexistingdirectory", dir})
	return path, err
}
