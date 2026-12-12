package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samyfodil/avrid/desktop"
	"github.com/samyfodil/avrid/desktop/internal/gen"
)

// TestBindings checks that desktop_gen.go and frontend/bindings are what
// go generate writes for the app as it is, and that the app binds its
// Greeter with them.
func TestBindings(t *testing.T) {
	g, err := gen.Generate(gen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(g.GoFile); err != nil || string(got) != string(g.Go) {
		t.Errorf("%s is not what go generate writes: run it", filepath.Base(g.GoFile))
	}
	for name, want := range g.Modules {
		got, err := os.ReadFile(filepath.Join("frontend", "bindings", filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("frontend/bindings/%s is not what go generate writes: run it", name)
		}
	}
	if _, err := desktop.New(options("")); err != nil {
		t.Error(err)
	}
}
