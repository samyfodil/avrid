//go:build darwin

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDialogsDarwin checks that the dialogs' AppleScript compiles, what
// they show, and what they make of the answers, through an osascript that
// compiles the script and answers with $ANSWER, or cancels if it is
// empty.
func TestDialogsDarwin(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "argv")
	script := fmt.Sprintf(`#!/bin/sh
set -e
lines=""
while [ "$1" != "--" ]; do lines="$lines
$2"; shift 2; done
shift
printf '%%s\n' "$lines" > %[1]s.applescript
/usr/bin/osacompile -o %[1]s.scpt %[1]s.applescript
for a in "$@"; do echo "$a"; done > %[1]s
[ -z "$ANSWER" ] && { echo "execution error: User canceled. (-128)" >&2; exit 1; }
echo "$ANSWER"
`, log)
	if err := os.WriteFile(filepath.Join(dir, "osascript"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	argv := func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(strings.TrimSuffix(string(b), "\n"), "\n", "|")
	}
	// msg shows a message, as the cases' other dialogs are shown.
	msg := func(kind MessageKind, title, text string, cancel bool) func() (string, bool, error) {
		return func() (string, bool, error) {
			ok, err := Message(kind, title, text, cancel)
			return "", ok, err
		}
	}
	type result struct {
		s  string
		ok bool
	}
	for _, c := range []struct {
		answer string
		run    func() (string, bool, error)
		argv   string
		want   result
	}{
		{"OK", msg(InfoMessage, "T", `say "hi"`, false),
			`T|say "hi"`, result{"", true}},
		{"No", msg(QuestionMessage, "T", "q?", false),
			"T|q?", result{"", false}},
		{"", msg(WarningMessage, "", "sure?", true),
			"sure?|", result{"", false}},
		{"typed", func() (string, bool, error) { return Prompt("T", "name?", "bob") },
			"T|name?|bob", result{"typed", true}},
		{"/Users/u/out.txt", func() (string, bool, error) { p, err := SaveFile(FileDialog{Name: "out.txt"}); return p, true, err },
			"Save||out.txt", result{"/Users/u/out.txt", true}},
		{"/srv/out.txt", func() (string, bool, error) {
			p, err := SaveFile(FileDialog{Title: "Export", Folder: "/srv", Name: "out.txt"})
			return p, true, err
		}, "Export|/srv|out.txt", result{"/srv/out.txt", true}},
		{"/Users/u/d/", func() (string, bool, error) { p, err := PickFolder(); return p, true, err },
			"Open|", result{"/Users/u/d", true}},
		{"/a/b.png\n/c.md", func() (string, bool, error) {
			paths, err := OpenFiles(FileDialog{Title: "Pick", Folder: "/a", Multiple: true, Filters: []FileFilter{{Types: "image/*"}, {Types: ".md"}}})
			return strings.Join(paths, "+"), true, err
		}, "Pick|/a", result{"/a/b.png+/c.md", true}},
		{"/a/\n/b/", func() (string, bool, error) {
			paths, err := OpenFiles(FileDialog{Directory: true, Multiple: true})
			return strings.Join(paths, "+"), true, err
		}, "Open|", result{"/a+/b", true}},
	} {
		t.Setenv("ANSWER", c.answer)
		s, ok, err := c.run()
		if err != nil {
			t.Errorf("%s: %v", c.argv, err)
			continue
		}
		if got := argv(); got != c.argv {
			t.Errorf("argv %q, want %q", got, c.argv)
		}
		if (result{s, ok}) != c.want {
			t.Errorf("%s: %q %v, want %q %v", c.argv, s, ok, c.want.s, c.want.ok)
		}
	}
}
