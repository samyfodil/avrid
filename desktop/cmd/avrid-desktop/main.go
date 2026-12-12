// Command avrid-desktop is the tool of desktop apps built with package
// desktop.
//
//	avrid-desktop generate [-o frontend/bindings] [-tags tags] [-type T,U] [-test] [dir]
//
// generate writes the bindings of the Go values the app's package, in
// dir or the current directory, binds: desktop_gen.go, Go glue next to
// the package's files that converts the page's values to the bound
// methods' parameters and their results back, with no reflection when
// the app runs; and to the -o directory, unless it is empty, the
// JavaScript modules and TypeScript declarations of the methods. It
// finds the values in the desktop.Options.Bind of the package's code;
// -type names more of its types to bind, and -test binds the values its
// tests bind too, the glue then going in desktop_gen_test.go. An app
// runs it from a go:generate line:
//
//	//go:generate go run github.com/samyfodil/avrid/desktop/cmd/avrid-desktop generate
package main

import (
	"flag"
	"fmt"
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
	out := fs.String("o", "frontend/bindings", "directory to write the JavaScript and TypeScript bindings to, none if empty")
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
	if err := generate(o, *out); err != nil {
		fmt.Fprintln(os.Stderr, "avrid-desktop:", err)
		os.Exit(1)
	}
}

func generate(o gen.Options, out string) error {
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
	if out == "" {
		return nil
	}
	if o.Dir != "" && !filepath.IsAbs(out) {
		out = filepath.Join(o.Dir, out)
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
	return nil
}
