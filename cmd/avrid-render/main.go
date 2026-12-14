// Command avrid-render renders an HTML file to a PNG.
//
//	avrid-render -w 800 -o out.png page.html
package main

import (
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/samyfodil/avrid/page"
)

func main() {
	width := flag.Int("w", 800, "viewport width in px")
	out := flag.String("o", "out.png", "output PNG")
	mem := flag.Int("mem", 512, "page memory limit in MiB")
	stats := flag.Bool("stats", false, "print timings to stderr")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: avrid-render [flags] file.html|-")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *out, *width, *mem, *stats); err != nil {
		fmt.Fprintln(os.Stderr, "avrid-render:", err)
		os.Exit(1)
	}
}

func run(in, out string, width, memMiB int, stats bool) error {
	var src []byte
	var err error
	if in == "-" {
		src, err = io.ReadAll(os.Stdin)
	} else {
		src, err = os.ReadFile(in)
	}
	if err != nil {
		return err
	}
	opt := page.Options{Width: width, MaxMemory: memMiB << 20, Resources: readFile}
	// The CJK fonts Chrome on Linux falls back to, where the system has them.
	for i, name := range []string{"NotoSansCJK-Regular.ttc", "NotoSansCJK-Bold.ttc"} {
		if b, err := os.ReadFile("/usr/share/fonts/opentype/noto/" + name); err == nil {
			opt.CJKFonts[i] = b
		}
	}
	if in != "-" {
		if abs, err := filepath.Abs(in); err == nil {
			// On Windows, the drive follows a slash: file:///C:/x.
			opt.BaseURL = (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/")}).String()
		}
	}
	res, err := page.Load(src, opt)
	if err != nil {
		return err
	}
	defer res.Close()
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := png.Encode(f, res.Image()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if stats {
		s := res.Stats
		fmt.Fprintf(os.Stderr, "%q %dx%d: parse %v, style %v, images %v, layout %v, paint %v; %d nodes, %d styles, %d commands, %d KiB page memory\n",
			res.Title, res.Image().Rect.Dx(), res.Image().Rect.Dy(), s.Parse, s.Style, s.Images, s.Layout, s.Paint,
			s.Nodes, s.Styles, s.Commands, s.PageBytes>>10)
	}
	return nil
}

// readFile loads file: URLs, the only subresources the command fetches.
func readFile(u string, _ page.Kind) ([]byte, error) {
	p, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	if p.Scheme != "file" {
		return nil, errors.New("only file: URLs are loaded")
	}
	path := p.Path
	if len(path) > 2 && path[0] == '/' && filepath.VolumeName(path[1:]) != "" {
		path = path[1:]
	}
	return os.ReadFile(filepath.FromSlash(path))
}
