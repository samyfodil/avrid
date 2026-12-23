package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDialogs checks the runtime's dialogs and the page's own, through a
// zenity that answers with $ANSWER, or cancels if it is empty, and says
// what it was asked in $DIR/args.
func TestDialogs(t *testing.T) {
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nfor a in \"$@\"; do echo \"$a\"; done > %s/args\n[ -z \"$ANSWER\" ] && exit 1\nprintf '%%s\\n' \"$ANSWER\"\n", dir)
	if err := os.WriteFile(filepath.Join(dir, "zenity"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("HOME", "/home/u")
	// No desktop portal answers, for the dialogs to be zenity's.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "no-bus"))
	a, err := New(Options{Title: "App", Assets: frontend})
	if err != nil {
		t.Fatal(err)
	}
	w := newFakeWindow()
	done := make(chan error, 1)
	go func() { done <- a.run(w, true) }()
	defer func() {
		a.Quit()
		<-done
	}()
	eval := func(src string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for {
			a.mu.Lock()
			b := a.main.tab
			a.mu.Unlock()
			if b != nil {
				v, err := b.Evaluate(ctx, src, nil)
				if err != nil {
					t.Fatal(err)
				}
				return string(v)
			}
			time.Sleep(time.Millisecond)
		}
	}
	for deadline := time.Now().Add(10 * time.Second); eval(`typeof runtime`) != `"object"`; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the runtime did not load")
		}
	}
	for _, c := range []struct{ answer, src, want, args string }{
		{"/a/b.png", `runtime.OpenFileDialog('image/png')`, `"/a/b.png"`,
			"--file-selection --title=Open --file-filter=Accepted files | *.png *.PNG --file-filter=All files | *"},
		{"", `runtime.OpenFileDialog()`, `""`, "--file-selection --title=Open"},
		{"/a\n/b c", `runtime.OpenMultipleFilesDialog()`, `["/a","/b c"]`, "--file-selection --title=Open --multiple --separator=\n"},
		{"", `runtime.OpenMultipleFilesDialog()`, `[]`, "--file-selection --title=Open --multiple --separator=\n"},
		{"/d", `runtime.OpenDirectoryDialog()`, `"/d"`, "--file-selection --title=Open --directory"},
		{"/home/u/x.txt", `runtime.SaveFileDialog('x.txt')`, `"/home/u/x.txt"`,
			"--file-selection --title=Save --save --confirm-overwrite --filename=/home/u/x.txt"},
		{"y", `runtime.MessageDialog({type: 'question', title: 'T', message: 'q?'})`, `true`, "--question --title=T --text=q? --no-markup"},
		{"", `runtime.MessageDialog({type: 'warning', message: 'w', cancel: true})`, `false`,
			"--question --title= --text=w --no-markup --ok-label=OK --cancel-label=Cancel"},
		{"", `runtime.MessageDialog({type: 'nope'}).catch(e => e.name + ': ' + e.message)`,
			`"TypeError: no message dialog of type \"nope\": info, warning, error or question"`, ""},
		// The page's own, which wait for the user.
		{"y", `confirm('sure?')`, `true`, "--question --title=App --text=sure? --no-markup --ok-label=OK --cancel-label=Cancel"},
		{"", `confirm('sure?')`, `false`, "--question --title=App --text=sure? --no-markup --ok-label=OK --cancel-label=Cancel"},
		{"typed", `prompt('name?', 'bob')`, `"typed"`, "--entry --title=App --text=name? --entry-text=bob"},
		{"", `prompt('name?')`, `null`, "--entry --title=App --text=name? --entry-text="},
		{"y", `alert('hi')`, "", "--info --title=App --text=hi --no-markup"},
	} {
		os.Remove(filepath.Join(dir, "args"))
		t.Setenv("ANSWER", c.answer)
		if got := eval(c.src); got != c.want {
			t.Errorf("%s: %s, want %s", c.src, got, c.want)
		}
		args, _ := os.ReadFile(filepath.Join(dir, "args"))
		if got := strings.ReplaceAll(strings.TrimSuffix(string(args), "\n"), "\n", " "); got != strings.ReplaceAll(c.args, "\n", " ") {
			t.Errorf("%s asked zenity %q, want %q", c.src, got, c.args)
		}
	}
}
