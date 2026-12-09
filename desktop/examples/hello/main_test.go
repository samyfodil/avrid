package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/samyfodil/avrid/desktop"
)

// TestBindings checks that the bindings in frontend/bindings are those
// go generate writes for the app as it is.
func TestBindings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(desktop.BindingsEnv, dir)
	if err := desktop.Run(options("")); err != nil {
		t.Fatal(err)
	}
	seen := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		want, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		got, err := os.ReadFile(filepath.Join("frontend", "bindings", rel))
		if err != nil || string(got) != string(want) {
			t.Errorf("frontend/bindings/%s is not what go generate writes: run it", rel)
		}
		seen++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Error("no bindings written")
	}
}
