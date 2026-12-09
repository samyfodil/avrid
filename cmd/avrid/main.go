// Command avrid is a web browser: a page and its scripts in a window, with
// a toolbar to go back, forward and to other addresses.
//
//	avrid [-w 1280 -h 800] [-ua agent] [-gpu auto|on|off] [file.html|https://example.com/]
//
// It composites frames on a GPU where there is one and the window lets it
// draw there, as browser.Options.GPU has it; -gpu on, or AVRID_COMPOSITOR=on,
// lets it composite on a WebGPU device that runs on the CPU too, and -gpu off
// composites on the CPU.
//
// With AVRID_FRAMES set to a file's path, it writes a line of timings for
// each frame shown there, as browser.Options.Frames has them.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/window"
)

func main() {
	width := flag.Int("w", 1280, "window width in px")
	height := flag.Int("h", 800, "window height in px")
	mem := flag.Int("mem", 1024, "page memory limit in MiB")
	verbose := flag.Bool("v", false, "print what scripts log")
	ua := flag.String("ua", "", "user agent string to send and show scripts (default Chrome's)")
	mode := os.Getenv("AVRID_COMPOSITOR")
	if mode == "" {
		mode = "auto"
	}
	gpuFlag := flag.String("gpu", mode, "where to composite frames: auto, on (any WebGPU device) or off (the CPU)")
	scheme := flag.String("scheme", "auto", "color scheme pages see: auto (the system's), light or dark")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: avrid [flags] [file.html|url]")
		flag.PrintDefaults()
	}
	flag.Parse()
	modes := map[string]browser.GPUMode{"auto": browser.GPUAuto, "on": browser.GPUOn, "off": browser.GPUOff}
	useGPU, ok := modes[*gpuFlag]
	if *scheme != "auto" && *scheme != "light" && *scheme != "dark" {
		ok = false
	}
	if !ok || flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	dark := *scheme == "dark" || *scheme == "auto" && window.Dark()
	if err := run(*width, *height, *mem<<20, *verbose, *ua, useGPU, dark); err != nil {
		fmt.Fprintln(os.Stderr, "avrid:", err)
		os.Exit(1)
	}
}

func run(width, height, mem int, verbose bool, ua string, useGPU browser.GPUMode, dark bool) error {
	win, err := window.Open("avrid", width, height)
	if err != nil {
		return err
	}
	defer win.Close()
	opt := browser.Options{
		MaxMemory: mem,
		UserAgent: ua,
		GPU:       useGPU,
		Dark:      dark,
		PickFiles: window.PickFiles,
		Console: func(level, msg string) {
			if verbose || level == "error" {
				fmt.Fprintf(os.Stderr, "%s: %s\n", level, msg)
			}
		},
	}
	if path := os.Getenv("AVRID_FRAMES"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		defer f.Close()
		opt.Frames = f
	}
	for i, name := range []string{"NotoSansCJK-Regular.ttc", "NotoSansCJK-Bold.ttc"} {
		if f, err := os.ReadFile("/usr/share/fonts/opentype/noto/" + name); err == nil {
			opt.CJKFonts[i] = f
		}
	}
	b, err := browser.New(win, opt)
	if err != nil {
		return err
	}
	defer b.Close()
	u := ""
	if flag.NArg() == 1 {
		u = browser.URL(flag.Arg(0))
	}
	return b.Run(u)
}
