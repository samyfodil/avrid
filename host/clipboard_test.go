package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clipper is the clipboard as a program has it.
type clipper interface {
	clipboard() (clipData, error)
	setClipboard(clipData) error
}

// sysClip is the clipboard as this program has it, the package's.
type sysClip struct{}

func (sysClip) clipboard() (clipData, error)  { return sysClipboard() }
func (sysClip) setClipboard(c clipData) error { return setSysClipboard(c) }

// checkClipboard has program a copy text, with HTML, then a text of a
// mebibyte, an image with text, an image of a mebibyte alone and files,
// and program b paste each, then b copy and a paste. focus, if
// not nil, gives a program the user's attention before it copies or
// pastes, as the user acting in it does. What the clipboard held before
// is put back after, on a machine someone may use.
func checkClipboard(t *testing.T, a, b clipper, focus func(clipper)) {
	t.Helper()
	if focus == nil {
		focus = func(clipper) {}
	}
	focus(a)
	if was, err := a.clipboard(); err == nil && !was.same(clipData{}) {
		t.Cleanup(func() { a.setClipboard(was) })
	}
	big := strings.Repeat("0123456789abcdé\n", 1<<16) + "end"
	png := "\x89PNG\r\n\x1a\n"
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "a b.txt"), filepath.Join(dir, "é.png")}
	for _, f := range files {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []clipData{
		{Text: "copied é\nnext line", HTML: "<b>copied</b> é"}, {Text: big},
		{Text: "a picture", PNG: []byte(png + "small")}, {PNG: []byte(png + big)}, {Files: files},
	} {
		focus(a)
		if err := a.setClipboard(c); err != nil {
			t.Fatal(err)
		}
		if got, err := a.clipboard(); err != nil || !sameClip(got, c) {
			t.Errorf("the copier reads %s (%v), want %s", clipSummary(got), err, clipSummary(c))
		}
		focus(b)
		got, err := b.clipboard()
		if err != nil {
			t.Fatal(err)
		}
		if !sameClip(got, c) {
			t.Errorf("pasted %s, want %s", clipSummary(got), clipSummary(c))
		}
	}
	focus(b)
	back := clipData{Text: "copied back"}
	if err := b.setClipboard(back); err != nil {
		t.Fatal(err)
	}
	focus(a)
	if got, err := a.clipboard(); err != nil || !got.same(back) {
		t.Errorf("pasted back %d bytes and %q (%v), want %q", len(got.Text), got.HTML, err, back)
	}
}

// clipSummary is what c holds, as a test says it.
func clipSummary(c clipData) string {
	text := fmt.Sprintf("%q", c.Text)
	if len(c.Text) > 100 {
		text = fmt.Sprintf("%d bytes of text", len(c.Text))
	}
	return fmt.Sprintf("%s, HTML %q, %d bytes of PNG, files %q", text, c.HTML, len(c.PNG), c.Files)
}

// sameClip reports whether a and b hold the same, their files the same
// files, which macOS gives back with their names decomposed.
func sameClip(a, b clipData) bool {
	if len(a.Files) != len(b.Files) {
		return false
	}
	for i := range a.Files {
		sa, err := os.Stat(a.Files[i])
		if err != nil {
			return false
		}
		sb, err := os.Stat(b.Files[i])
		if err != nil || !os.SameFile(sa, sb) {
			return false
		}
	}
	a.Files, b.Files = nil, nil
	return a.same(b)
}
