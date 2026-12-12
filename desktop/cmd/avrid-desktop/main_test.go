package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samyfodil/avrid/desktop/internal/gen"
)

// TestPrune checks that generate removes the modules it wrote before for
// types no longer bound, and nothing else.
func TestPrune(t *testing.T) {
	out := t.TempDir()
	files := map[string]string{
		"Kept.js":         gen.Header + "kept",
		"Gone.js":         gen.Header + "gone",
		"Gone.d.ts":       gen.Header + "gone",
		"main/Old.js":     gen.Header + "old",
		"mine.js":         "the app's own",
		"notes/readme.md": gen.Header,
	}
	for name, src := range files {
		p := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := prune(out, map[string]string{"Kept.js": ""}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"Kept.js": true, "Gone.js": false, "Gone.d.ts": false, "main": false, "mine.js": true, "notes/readme.md": true} {
		_, err := os.Stat(filepath.Join(out, filepath.FromSlash(name)))
		if got := err == nil; got != want {
			t.Errorf("%s there: %v, want %v", name, got, want)
		}
	}
}
