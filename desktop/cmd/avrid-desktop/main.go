// Command avrid-desktop is the tool of desktop apps built with package
// desktop.
//
//	avrid-desktop generate [-o frontend/bindings] [-tags tags] [package]
//
// generate writes the JavaScript and TypeScript bindings of the Go values
// an app binds: it runs the app's main package, by default the one in the
// current directory, with desktop.BindingsEnv set to the output directory,
// which has its Run write them there rather than open a window. An app
// runs it from a go:generate line:
//
//	//go:generate go run github.com/samyfodil/avrid/desktop/cmd/avrid-desktop generate
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/samyfodil/avrid/desktop"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "generate" {
		fmt.Fprintln(os.Stderr, "usage: avrid-desktop generate [-o dir] [-tags tags] [package]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	out := fs.String("o", "frontend/bindings", "directory to write the bindings to")
	tags := fs.String("tags", "", "build tags to build the app with")
	fs.Parse(os.Args[2:])
	pkg := "."
	if fs.NArg() == 1 {
		pkg = fs.Arg(0)
	} else if fs.NArg() > 1 {
		fs.Usage()
		os.Exit(2)
	}
	if err := generate(*out, *tags, pkg); err != nil {
		fmt.Fprintln(os.Stderr, "avrid-desktop:", err)
		os.Exit(1)
	}
}

func generate(out, tags, pkg string) error {
	dir, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	began := time.Now().Add(-time.Second)
	args := []string{"run"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Env = append(os.Environ(), desktop.BindingsEnv+"="+dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go run %s: %w", pkg, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "runtime.js")); err != nil || st.ModTime().Before(began) {
		return fmt.Errorf("%s wrote no bindings: does its main call desktop's Run?", pkg)
	}
	return nil
}
