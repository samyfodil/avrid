package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDialogsLinux checks what the dialogs ask zenity, and kdialog where
// there is no zenity, and what they make of the answers.
func TestDialogsLinux(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	// The tools write their arguments to log and answer with $ANSWER, or
	// exit 1, a cancel, if it is empty.
	script := fmt.Sprintf("#!/bin/sh\nfor a in \"$@\"; do echo \"$a\"; done > %s\n[ -z \"$ANSWER\" ] && exit 1\necho \"$ANSWER\"\n", log)
	t.Setenv("PATH", dir)
	t.Setenv("HOME", "/home/u")
	// No desktop portal answers: the dialogs fall back to the tools.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "no-bus"))
	tool := func(name string) {
		os.Remove(filepath.Join(dir, "zenity"))
		os.Remove(filepath.Join(dir, "kdialog"))
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	args := func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(strings.TrimSuffix(string(b), "\n"), "\n", " ")
	}
	// msg shows a message, as the cases' other dialogs are shown.
	msg := func(kind MessageKind, title, text string, cancel bool) func() (string, bool, error) {
		return func() (string, bool, error) {
			ok, err := Message(kind, title, text, cancel)
			return "", ok, err
		}
	}
	// open picks files, as the cases' other dialogs are shown.
	open := func(d FileDialog) func() (string, bool, error) {
		return func() (string, bool, error) {
			paths, err := OpenFiles(d)
			return strings.Join(paths, "|"), true, err
		}
	}
	type result struct {
		s  string
		ok bool
	}
	for _, c := range []struct {
		tool, answer string
		run          func() (string, bool, error)
		args         string
		want         result
	}{
		{"zenity", "", msg(InfoMessage, "T", "<b>hi</b>", false),
			"--info --title=T --text=<b>hi</b> --no-markup", result{"", false}},
		{"zenity", "x", msg(WarningMessage, "T", "w", false),
			"--warning --title=T --text=w --no-markup", result{"", true}},
		{"zenity", "x", msg(ErrorMessage, "T", "e", false),
			"--error --title=T --text=e --no-markup", result{"", true}},
		{"zenity", "x", msg(QuestionMessage, "T", "q?", false),
			"--question --title=T --text=q? --no-markup", result{"", true}},
		{"zenity", "", msg(InfoMessage, "T", "sure?", true),
			"--question --title=T --text=sure? --no-markup --ok-label=OK --cancel-label=Cancel", result{"", false}},
		{"zenity", "typed", func() (string, bool, error) { return Prompt("T", "name?", "bob") },
			"--entry --title=T --text=name? --entry-text=bob", result{"typed", true}},
		{"zenity", "/home/u/out.txt", func() (string, bool, error) { p, err := SaveFile(FileDialog{Name: "out.txt"}); return p, true, err },
			"--file-selection --title=Save --save --confirm-overwrite --filename=/home/u/out.txt", result{"/home/u/out.txt", true}},
		{"zenity", "", func() (string, bool, error) { p, err := PickFolder(); return p, true, err },
			"--file-selection --title=Open --directory", result{"", true}},
		{"zenity", "/srv/x/a.md", open(FileDialog{Title: "Pick", Folder: "/srv/x/", Filters: []FileFilter{{Name: "Pics", Types: ".png"}, {Types: "*/*"}, {Types: ".md,.txt"}}}),
			"--file-selection --title=Pick --filename=/srv/x/ --file-filter=Pics | *.png *.PNG --file-filter=Accepted files | *.md *.MD *.txt *.TXT --file-filter=All files | *",
			result{"/srv/x/a.md", true}},
		{"zenity", "/a\n/b", open(FileDialog{Directory: true, Multiple: true, Filters: []FileFilter{{Types: ".png"}}}),
			"--file-selection --title=Open --directory --multiple --separator= ", result{"/a|/b", true}},
		{"zenity", "/srv/a.md", func() (string, bool, error) {
			p, err := SaveFile(FileDialog{Title: "Export", Folder: "/srv", Name: "a.md", Filters: []FileFilter{{Types: ".md"}}})
			return p, true, err
		}, "--file-selection --title=Export --save --confirm-overwrite --filename=/srv/a.md --file-filter=Accepted files | *.md *.MD --file-filter=All files | *",
			result{"/srv/a.md", true}},
		{"kdialog", "/srv/x/a.png", open(FileDialog{Title: "Pick", Folder: "/srv/x", Filters: []FileFilter{{Name: "Pics", Types: ".png"}, {Types: ".md"}}}),
			"--title Pick --getopenfilename /srv/x/ *.png *.PNG|Pics *.md *.MD|Accepted files", result{"/srv/x/a.png", true}},
		{"kdialog", "/home/u/a\n/home/u/b", open(FileDialog{Directory: true, Multiple: true}),
			"--title Open --getexistingdirectory --multiple --separate-output /home/u", result{"/home/u/a|/home/u/b", true}},
		{"kdialog", "x", msg(WarningMessage, "T", "w", false),
			"--title T --sorry w", result{"", true}},
		{"kdialog", "", msg(WarningMessage, "T", "sure?", true),
			"--title T --warningyesno sure? --yes-label OK --no-label Cancel", result{"", false}},
		{"kdialog", "x", msg(QuestionMessage, "T", "q?", false),
			"--title T --yesno q?", result{"", true}},
		{"kdialog", "typed", func() (string, bool, error) { return Prompt("T", "name?", "bob") },
			"--title T --inputbox name? bob", result{"typed", true}},
		{"kdialog", "/tmp/a", func() (string, bool, error) { p, err := SaveFile(FileDialog{Name: "/tmp/a"}); return p, true, err },
			"--title Save --getsavefilename /tmp/a", result{"/tmp/a", true}},
		{"kdialog", "/home/u/d", func() (string, bool, error) { p, err := PickFolder(); return p, true, err },
			"--title Open --getexistingdirectory /home/u", result{"/home/u/d", true}},
	} {
		tool(c.tool)
		t.Setenv("ANSWER", c.answer)
		s, ok, err := c.run()
		if err != nil {
			t.Errorf("%s %s: %v", c.tool, c.args, err)
			continue
		}
		if got := args(); got != c.args {
			t.Errorf("%s asked %q, want %q", c.tool, got, c.args)
		}
		if (result{s, ok}) != c.want {
			t.Errorf("%s %s: %q %v, want %q %v", c.tool, c.args, s, ok, c.want.s, c.want.ok)
		}
	}
	os.Remove(filepath.Join(dir, "kdialog"))
	if _, err := Message(InfoMessage, "", "", false); err == nil || !strings.Contains(err.Error(), "neither zenity nor kdialog") {
		t.Errorf("with neither: %v", err)
	}
}
