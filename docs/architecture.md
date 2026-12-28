# Architecture

avrid is a web browser engine written in Go: an HTML parser, the CSS cascade, layout, a
rasterizer and a compositor, a JavaScript environment with the DOM and the web platform's APIs,
and a browser shell in a native window. JavaScript runs on
[warp](https://github.com/samyfodil/warp) and WebAssembly on
[wazy](https://github.com/samyfodil/wazy); everything else is written here.

## Pipeline

```text
bytes ─ charset ─▶ html ─▶ DOM ─ css, style ─▶ styles ─ layout ─▶ display list ─ paint ─▶ tiles ─ compose ─▶ frame
                         (document arena)  (style arena)       (frame arena)          (page memory)        (CPU or GPU)
                            ▲
                            └── js: scripts read and change the document, the page renders again
```

A page's data lives in its own linear memory, in arenas grouped by lifetime
([page-memory.md](page-memory.md)). Each stage reads the previous one's records and writes its
own; none of them keeps per-page data on the Go heap.

1. **Decode.** `charset` sniffs and decodes the bytes to UTF-8 (the Encoding Standard).
2. **Parse.** `html` runs the HTML standard's tokenizer and tree construction into `dom` records.
   Scripts can pause it and `document.write` into it.
3. **Style.** `css` parses the style sheets into records, `style` runs the cascade and computes an
   interned, fixed-size style record for every element.
4. **Lay out.** `layout` turns styled boxes into a display list: positioned rectangles, glyphs,
   images, clips, effects and layers, in tree order, with the runs to paint in paint order. Fonts
   come from `font`, which reads, shapes, hints and rasterizes them into a glyph cache.
5. **Paint.** `paint` rasterizes the display list in parallel bands with the `kern` kernels;
   `scan` fills paths as Skia does; images come decoded from `imgdec`.
6. **Composite.** Layers (scrolled content, fixed and sticky boxes, transformed and animated
   ones) are drawn into a frame by `compose` on the CPU, or by `gpu` on a WebGPU device,
   to the same pixels.

## Packages

| Package | Role |
| --- | --- |
| `pagemem` | A page's linear memory and the arenas in it. |
| `panics` | A panic on one of avrid's goroutines made an error for the page's goroutine. |
| `kern` | Assembly kernels for amd64 and arm64, each with a pure-Go reference ([assembly.md](assembly.md)). |
| `charset` | The encodings of the Encoding Standard, decoded to UTF-8. |
| `inflate`, `brotli`, `zstd` | zlib/DEFLATE, Brotli and Zstandard decoders, for PNG, WOFF, WOFF2 and HTTP content codings. |
| `html` | The HTML parsing algorithm, into `dom`. |
| `dom` | The document tree as 48-byte node records in page memory, and the DOM's operations on it. |
| `css` | CSS syntax, selectors and media queries, as records in page memory. |
| `style` | The cascade and computed values. |
| `bidi` | Unicode bidirectional character types. |
| `font` | TrueType, OpenType (glyf, CFF, CFF2), WOFF and WOFF2: parsing, variations, shaping, hinting and the glyph cache. |
| `layout` | Block, inline, float, flex, grid, table, multi-column, positioned, MathML and SVG layout, into a display list. |
| `scan` | Path filling, stroking and dashing as Skia's CPU rasterizer does them. |
| `paint` | Banded parallel rasterization of the display list. |
| `compose` | The CPU compositor. |
| `imgdec` | PNG, JPEG, GIF and WebP decoders writing premultiplied RGBA into page memory, and the frames of animated GIF, APNG and WebP images. |
| `canvas` | The canvas 2D context. |
| `media` | The audio and video files and Media Source byte streams pages play, demuxed as Chrome reads them. |
| `vp8` | The VP8 decoder, as libvpx decodes: video streams' key and inter frames, and the key frames of lossy WebP. |
| `mp3` | The MPEG audio decoder, as FFmpeg's fixed-point decoder decodes: layers I, II and III into Chrome's 16-bit samples. |
| `vorbis` | The Vorbis decoder, as Chrome's FFmpeg decodes on x86-64 with AVX2 and FMA3: every sample of Vorbis in Ogg and WebM, bit for bit on any CPU. |
| `video` | A video track's player: which frame shows for a time, as Chrome's renderer picks it, decoded from its key frame, and its picture converted as Chrome converts it. |
| `audio` | Web Audio's graphs, nodes and `AudioParam` timelines, rendered sample for sample as Chrome renders them. |
| `gpu` | WebGL and WebGPU for scripts, and the GPU compositor, on a WebGPU device. |
| `decimal` | Decimal arithmetic for form controls, as Blink does it. |
| `page` | One document end to end: loading, rendering, input, focus, scrolling, frames, timing. |
| `js` | Scripts: the DOM and the web platform's APIs over a page, on warp ([scripts.md](scripts.md)). |
| `cookies` | The cookie jar, as Chrome keeps it. |
| `websocket` | The WebSocket protocol and permessage-deflate. |
| `window` | The input events and native handles of a window that shows a page, with no native code: what a `browser.Window` reports. |
| `browser` | The browser: contexts and pages that programs drive, in process or each context in a child process ([automation.md](automation.md)), navigation, the network, history, and the window's event loop, with what a tab shows above its page left to a `Chrome` ([browser.md](browser.md)). |
| `proto`, `gen` | The service a context's child process serves (`proto/avrid/browser/v1`), and the Go `buf generate` makes of it with protoc-gen-go, vtprotobuf and connect-go. |
| `cmd/avrid-render` | An HTML file to a PNG. |
| `host` (module `github.com/samyfodil/avrid/host`) | The native host, with no cgo: windows and input on X11 and Wayland, AppKit and Win32, the system's dialogs, clipboard, menus and tray; `host/viewer`, a page in a window with a toolbar, driven through the Page API, for a person to review what avrid renders; and `host/cmd/avrid`, which runs it. A program that never opens a native window, an agent's, uses the core module alone and links none of it. |
| `desktop` (module `github.com/samyfodil/avrid/desktop`) | Desktop apps of a Go program and a web frontend in a window, with `cmd/avrid-desktop` to generate their glue, run them against a development server and build them ([desktop/README.md](../desktop/README.md)). |

## Three ways to use a page

- **`page.Load`** renders a document once: parse, style, lay out and paint into the page's
  framebuffer. `cmd/avrid-render` is this.
- **`page.Open`** keeps the document live. Go reads and changes it, gives it input (mouse, keys,
  wheel, focus), scrolls it, and `Render` draws what changed. A page with no scripts is driven
  from Go alone.
- **`js.Open`** adds scripts: a warp runtime with the DOM, events, timers, animation frames and
  the rest of the window's APIs over a live page. The browser is this in a window.

## Concurrency

A page and its script runtime are not safe for concurrent use: one goroutine drives them. In the
browser that is the page's goroutine, which runs loading, scripts and their clock, style, layout
and paint. Beside it, as Chrome's compositor thread runs beside its main thread, the window's
goroutine takes input, queues it for the page's goroutine, shows the frames it hands over, and
scrolls the last frame as the wheel turns, so scrolling does not wait for a busy page. Workers a
page starts run on the page's goroutine, each in a runtime of its own, and message each other
through inboxes.

Work that blocks runs on other goroutines and comes back to the page's as a task: network
requests, WebSocket and EventSource reads, file dialogs and the loading of the next page.
Painting fans out to a process-wide pool of workers for the bands of a frame. Nothing calls into
a page or its runtime from any goroutine but the one that drives it; code that needs to (a test
harness, a probe) hands the call to that goroutine.

## Time

A script runtime has its own clock, moved by `Advance`: timers fire in order as it passes them,
and `Frame` runs the animation frame callbacks at its time. The browser advances it by the time
that went by; a test advances it by what it wants to have passed, so tests of timers, animations
and performance entries are deterministic.

## Where behaviour is described

Package and type documentation, and the comments on the functions that implement a behaviour,
are the reference for what each part does and which spec section or Chrome function it follows.
These documents describe the design and the rules; when a change alters a contract described
here, it updates the document too.
