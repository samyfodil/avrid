// Command avrid-desktop is the tool of desktop apps built with package
// desktop.
//
//	avrid-desktop generate [-o dir] [-tags tags] [-type T,U] [-test] [dir]
//
// generate writes the bindings of the Go values the app's package, in
// dir or the current directory, binds: desktop_gen.go, Go glue next to
// the package's files that converts the page's values to the bound
// methods' parameters and their results back, with no reflection when
// the app runs; and the JavaScript modules and TypeScript declarations
// of the methods, removing those it wrote before for types no longer
// bound. It finds the values in the desktop.Options.Bind of the
// package's code; -type names more of its types to bind, and -test binds
// the values its tests bind too, the glue then going in
// desktop_gen_test.go. An app runs it from a go:generate line:
//
//	//go:generate go run github.com/samyfodil/avrid/desktop/cmd/avrid-desktop generate
//
// The nearest avrid.json, in dir or its parents up to the module's root,
// configures it. Its directory is the root of the bindings: a type of a
// package there is avrid.<Type> in the page, one of a package at path
// under it avrid.<path, dotted>.<Type>, and its modules are at
// <path>/<Type>.js. Without one, the module's root is. The file is JSON,
// its paths from its directory:
//
//	{
//		"bindings": "frontend/bindings",
//		"tags": ["prod"]
//	}
//
// bindings is the directory the modules go to, none if it is "", and
// tags the build tags the packages load with. -o and -tags override them;
// -o is from dir.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/samyfodil/avrid/desktop/internal/gen"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "generate" {
		fmt.Fprintln(os.Stderr, "usage: avrid-desktop generate [-o dir] [-tags tags] [-type T,U] [-test] [dir]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	out := fs.String("o", "", "directory to write the JavaScript and TypeScript bindings to, none if empty (default: avrid.json's bindings, else frontend/bindings)")
	tags := fs.String("tags", "", "build tags to load the package with")
	names := fs.String("type", "", "comma-separated names of more of the package's types to bind")
	tests := fs.Bool("test", false, "bind the values the package's tests bind too")
	fs.Parse(os.Args[2:])
	o := gen.Options{Tags: *tags, Tests: *tests}
	if *names != "" {
		o.Types = strings.Split(*names, ",")
	}
	switch fs.NArg() {
	case 0:
	case 1:
		o.Dir = fs.Arg(0)
	default:
		fs.Usage()
		os.Exit(2)
	}
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == "o" })
	if err := generate(o, *out, set); err != nil {
		fmt.Fprintln(os.Stderr, "avrid-desktop:", err)
		os.Exit(1)
	}
}

// generate writes the bindings, the modules to out if set says it is
// given, else where the avrid.json says.
func generate(o gen.Options, out string, set bool) error {
	g, err := gen.Generate(o)
	if err != nil {
		return err
	}
	for _, w := range g.Warnings {
		fmt.Fprintln(os.Stderr, "avrid-desktop:", w)
	}
	if err := os.WriteFile(g.GoFile, g.Go, 0o644); err != nil {
		return err
	}
	if !set {
		out = g.Bindings
	} else if out != "" && o.Dir != "" && !filepath.IsAbs(out) {
		out = filepath.Join(o.Dir, out)
	}
	if out == "" {
		return nil
	}
	for name, src := range g.Modules {
		p := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			return err
		}
	}
	return prune(out, g.Modules)
}

// prune removes from out the modules an earlier run wrote that are not
// among keep, those of types no longer bound, and the directories they
// leave empty.
func prune(out string, keep map[string]string) error {
	var dirs []string
	err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(out, p)
		if err != nil {
			return err
		}
		if _, ok := keep[filepath.ToSlash(rel)]; ok || !strings.HasSuffix(p, ".js") && !strings.HasSuffix(p, ".d.ts") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil || !bytes.HasPrefix(src, []byte(gen.Header)) {
			return err
		}
		dirs = append(dirs, filepath.Dir(p))
		return os.Remove(p)
	})
	for _, d := range dirs {
		for d != out && os.Remove(d) == nil { // only empty ones go
			d = filepath.Dir(d)
		}
	}
	return err
}
