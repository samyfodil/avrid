package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickFilesZenity(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script := fmt.Sprintf("#!/bin/sh\nfor a in \"$@\"; do echo \"$a\"; done > %s\n[ -n \"$CANCEL\" ] && exit 1\nprintf '/a/b c.png\\n/d.txt\\n'\n", log)
	if err := os.WriteFile(filepath.Join(dir, "zenity"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	// No desktop portal answers: the dialogs fall back to the tools.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "no-bus"))
	paths, err := PickFiles("image/png,.txt", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(paths, "|"); got != "/a/b c.png|/d.txt" {
		t.Errorf("paths %q", got)
	}
	args, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "--file-selection\n--title=Open\n--multiple\n--separator=\n\n--file-filter=Accepted files | *.png *.PNG *.txt *.TXT\n--file-filter=All files | *\n"
	if string(args) != want {
		t.Errorf("args %q, want %q", args, want)
	}
	t.Setenv("CANCEL", "1")
	if paths, err := PickFiles("", false); err != nil || paths != nil {
		t.Errorf("canceled: %q %v", paths, err)
	}
}
