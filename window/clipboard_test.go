package window

import (
	"strings"
	"testing"
)

// clipper is the clipboard as a program has it.
type clipper interface {
	clipboard() (Clip, error)
	setClipboard(Clip) error
}

// sysClip is the clipboard as this program has it, the package's.
type sysClip struct{}

func (sysClip) clipboard() (Clip, error)  { return Clipboard() }
func (sysClip) setClipboard(c Clip) error { return SetClipboard(c) }

// checkClipboard has program a copy text, with HTML, then a text of a
// mebibyte, and program b paste each, then b copy and a paste. focus, if
// not nil, gives a program the user's attention before it copies or
// pastes, as the user acting in it does. What the clipboard held before
// is put back after, on a machine someone may use.
func checkClipboard(t *testing.T, a, b clipper, focus func(clipper)) {
	t.Helper()
	if focus == nil {
		focus = func(clipper) {}
	}
	focus(a)
	if was, err := a.clipboard(); err == nil && was != (Clip{}) {
		t.Cleanup(func() { a.setClipboard(was) })
	}
	big := strings.Repeat("0123456789abcdé\n", 1<<16) + "end"
	for _, c := range []Clip{{Text: "copied é\nnext line", HTML: "<b>copied</b> é"}, {Text: big}} {
		focus(a)
		if err := a.setClipboard(c); err != nil {
			t.Fatal(err)
		}
		if got, err := a.clipboard(); err != nil || got != c {
			t.Errorf("the copier reads %d bytes and %q (%v), want %d bytes and %q", len(got.Text), got.HTML, err, len(c.Text), c.HTML)
		}
		focus(b)
		got, err := b.clipboard()
		if err != nil {
			t.Fatal(err)
		}
		if got != c {
			if len(got.Text) < 100 {
				t.Errorf("pasted %q", got)
			} else {
				t.Errorf("pasted %d bytes and %q, want %d bytes and %q", len(got.Text), got.HTML, len(c.Text), c.HTML)
			}
		}
	}
	focus(b)
	back := Clip{Text: "copied back"}
	if err := b.setClipboard(back); err != nil {
		t.Fatal(err)
	}
	focus(a)
	if got, err := a.clipboard(); err != nil || got != back {
		t.Errorf("pasted back %d bytes and %q (%v), want %q", len(got.Text), got.HTML, err, back)
	}
}
