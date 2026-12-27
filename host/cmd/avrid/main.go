// Command avrid is a web browser: a page and its scripts in a window, with
// a toolbar to go back, forward and to other addresses.
//
//	avrid [-w 1280 -h 800] [-ua agent] [-gpu auto|on|off] [-hwvideo auto|on|off] [-mute-audio] [file.html|https://example.com/]
//
// It drives the page through the browser's Page API, as package viewer
// does for any program. It composites frames on a GPU where there is one
// and the window lets it draw there, as browser.Options.GPU has it; -gpu on, or AVRID_COMPOSITOR=on,
// lets it composite on a WebGPU device that runs on the CPU too, and -gpu off
// composites on the CPU.
//
// It decodes video on the machine's hardware decoder (VA-API, VideoToolbox
// or Media Foundation) where there is one, as browser.Options.HWVideo has
// it: -hwvideo auto, the default, takes it for videos 360 lines high or
// more, as Chrome does; on for every video it decodes; off, or Chrome's
// --disable-accelerated-video-decode, decodes in software. A video the
// hardware fails goes on in software.
//
// It plays pages' audio on the system's default output (PulseAudio or
// PipeWire, CoreAudio or WASAPI), as browser.Options.MuteAudio has it;
// -mute-audio, Chrome's switch, plays it to nothing.
//
// With AVRID_FRAMES set to a file's path, it writes a line of timings for
// each frame shown there, as browser.Options.Frames has them.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/samyfodil/avrid/audio"
	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/host/viewer"
	"github.com/samyfodil/avrid/video"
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
	hwFlag := flag.String("hwvideo", "auto", "where to decode video: auto (on hardware where there is a decoder, for videos 360 lines high or more, as Chrome does), on (hardware for every video it decodes) or off (software)")
	noHW := flag.Bool("disable-accelerated-video-decode", false, "Chrome's switch: -hwvideo off")
	mute := flag.Bool("mute-audio", false, "play pages' audio to nothing, as Chrome's switch does")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: avrid [flags] [file.html|url]")
		flag.PrintDefaults()
	}
	flag.Parse()
	modes := map[string]browser.GPUMode{"auto": browser.GPUAuto, "on": browser.GPUOn, "off": browser.GPUOff}
	useGPU, ok := modes[*gpuFlag]
	hwModes := map[string]video.HWMode{"auto": video.HWAuto, "on": video.HWOn, "off": video.HWOff}
	hw, hwOK := hwModes[*hwFlag]
	ok = ok && hwOK
	if *noHW {
		hw = video.HWOff
	}
	if *scheme != "auto" && *scheme != "light" && *scheme != "dark" {
		ok = false
	}
	if !ok || flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	dark := *scheme == "dark" || *scheme == "auto" && host.Dark()
	if hw != video.HWOff {
		video.SetAccelerator(host.VideoAccelerator())
	}
	audio.SetDevice(host.AudioDevice())
	if err := run(*width, *height, *mem<<20, *verbose, *ua, useGPU, hw, *mute, dark); err != nil {
		fmt.Fprintln(os.Stderr, "avrid:", err)
		os.Exit(1)
	}
}

func run(width, height, mem int, verbose bool, ua string, useGPU browser.GPUMode, hw video.HWMode, mute, dark bool) error {
	b, err := browser.Launch(browser.LaunchOptions{})
	if err != nil {
		return err
	}
	defer b.Close()
	copt := browser.ContextOptions{MaxMemory: mem, UserAgent: ua, Dark: dark}
	for i, name := range []string{"NotoSansCJK-Regular.ttc", "NotoSansCJK-Bold.ttc"} {
		if f, err := os.ReadFile("/usr/share/fonts/opentype/noto/" + name); err == nil {
			copt.CJKFonts[i] = f
		}
	}
	c, err := b.NewContext(copt)
	if err != nil {
		return err
	}
	opt := viewer.Options{Width: width, Height: height, GPU: useGPU, HWVideo: hw, MuteAudio: mute, CJKFonts: copt.CJKFonts}
	if path := os.Getenv("AVRID_FRAMES"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		defer f.Close()
		opt.Frames = f
	}
	v, err := viewer.Open(c, opt)
	if err != nil {
		return err
	}
	p := v.Page()
	p.OnConsole(func(m browser.ConsoleMessage) {
		if verbose || m.Level == "error" {
			fmt.Fprintf(os.Stderr, "%s: %s\n", m.Level, m.Text)
		}
	})
	if flag.NArg() == 1 {
		u := browser.URL(flag.Arg(0))
		go p.Goto(context.Background(), u, browser.GotoOptions{})
	}
	return v.Run()
}
