//go:build darwin

package window

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// osascript runs the AppleScript lines, the text they show in argv,
// which spares quoting it, and returns what they gave and whether the
// user accepted, not cancelled.
func osascript(lines []string, argv ...string) (string, bool, error) {
	args := []string{"-e", "on run argv", "-e", "activate"}
	for _, l := range lines {
		args = append(args, "-e", l)
	}
	args = append(append(args, "-e", "end run", "--"), argv...)
	out, err := exec.Command("osascript", args...).Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && strings.Contains(string(exit.Stderr), "-128") {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("window: dialog: %w", err)
	}
	return strings.TrimSuffix(string(out), "\n"), true, nil
}

func message(kind MessageKind, title, text string, cancel bool) (bool, error) {
	as := map[MessageKind]string{InfoMessage: "informational", WarningMessage: "warning", ErrorMessage: "critical", QuestionMessage: "informational"}[kind]
	buttons := `buttons {"OK"} default button "OK"`
	switch {
	case kind == QuestionMessage:
		buttons = `buttons {"No", "Yes"} default button "Yes"`
	case cancel:
		buttons = `buttons {"Cancel", "OK"} default button "OK" cancel button "Cancel"`
	}
	// An alert's title is its bold text, the message under it.
	if title == "" {
		title, text = text, ""
	}
	out, ok, err := osascript([]string{
		"set r to display alert (item 1 of argv) message (item 2 of argv) as " + as + " " + buttons,
		"button returned of r",
	}, title, text)
	return ok && (out == "OK" || out == "Yes"), err
}

func prompt(title, text, value string) (string, bool, error) {
	return osascript([]string{
		"set r to display dialog (item 2 of argv) with title (item 1 of argv) default answer (item 3 of argv)",
		"text returned of r",
	}, title, text, value)
}

func saveFile(name string) (string, error) {
	path, _, err := osascript([]string{`POSIX path of (choose file name with prompt "Save" default name (item 1 of argv))`}, name)
	return path, err
}

func pickFolder() (string, error) {
	path, _, err := osascript([]string{`POSIX path of (choose folder with prompt "Open")`})
	return strings.TrimSuffix(path, "/"), err
}
