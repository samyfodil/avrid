# AGENTS.md

Guidance for coding agents (and humans) working in this repository. The details are in
[`docs/`](docs/README.md); this page is what must not be missed.

## What this is

avrid is a web browser engine in pure Go: the HTML parser, the CSS cascade, layout, a rasterizer
and compositor, the DOM and web APIs for scripts, and a browser in a native window on Linux, macOS
and Windows. JavaScript runs on [warp](https://github.com/samyfodil/warp) and WebAssembly on
[wazy](https://github.com/samyfodil/wazy). Its goal is to behave exactly as Chrome 143 does, down
to the pixel.

Read [docs/principles.md](docs/principles.md) and [docs/architecture.md](docs/architecture.md)
before changing anything, [docs/testing.md](docs/testing.md) before writing a test, and
[docs/contributing.md](docs/contributing.md) before committing.

## Where things are

| Path | What it is |
| --- | --- |
| `html`, `dom`, `charset` | Parsing into the document tree, in page memory. |
| `css`, `style` | Style sheets and the cascade. |
| `layout`, `font`, `bidi` | Layout into a display list; fonts, shaping and glyphs. |
| `paint`, `scan`, `kern`, `compose`, `gpu` | Rasterization, path filling, the assembly kernels, compositing. |
| `canvas` | The canvas 2D context. |
| `imgdec`, `inflate`, `brotli`, `zstd` | Image decoders and decompressors. |
| `pagemem` | A page's linear memory and arenas. |
| `panics` | A panic on one of avrid's goroutines made an error for the page's goroutine. |
| `page` | One document end to end: render, input, focus, scrolling, frames, timing. |
| `js` | The script runtime: `prelude.js` (the DOM), `web.js` and `web/*.js` (the other APIs), Go host functions. |
| `decimal` | Decimal arithmetic for form controls, as Blink does it. |
| `browser`, `cookies`, `websocket`, `window` | The browser, its network, and the input and handles of the window it shows a page in. |
| `proto`, `gen` | The service of a browser context's child process, and the Go `buf generate` makes of it. |
| `cmd/avrid-render` | HTML to PNG. |
| `host` (own module) | Native windows, dialogs, clipboard, menus and tray; `host/viewer` and `host/cmd/avrid`, the viewer. |
| `desktop` (own module) | Desktop apps on `host`. |
| `testdata` | html5lib-tests, web-platform-tests, render pages and their golden images, image corpora. |

## Rules

1. **Chrome 143 is the oracle.** Every expectation in a test is what Chrome 143 gives for the same
   input. If avrid and Chrome disagree, avrid is wrong. Never change an expectation to match
   avrid's output; never write one from what you think Chrome does without checking.
2. **No site-specific code.** No checks on hosts, URLs, frameworks or script contents. A site that
   breaks shows a platform gap: fix the platform, and test it with a small page of your own.
3. **Ground it.** Follow the spec, and Chromium's source where the spec leaves room. Name the spec
   section or the Chromium function in a comment where the behaviour comes from.
4. **Page data lives in page memory** as pointer-free records addressed by `Ref`. Go code that
   keeps a node across anything that may run scripts or collect the document holds a handle, not
   a `Ref` ([docs/page-memory.md](docs/page-memory.md)).
5. **One goroutine drives a page and its runtime.** Never call into a `page.Page` or `js.Runtime`
   from another goroutine, a test harness or a probe included; hand the call to the goroutine that
   drives it.
6. **Assembly is hand-written, chunked, leaf-only, and has a pure-Go reference** that fuzz tests
   hold it to byte for byte ([docs/assembly.md](docs/assembly.md)).
7. **Pure Go.** No cgo. No new dependency without a reason that holds up.
8. **Measure.** A performance or memory claim comes with before and after numbers from the same
   idle machine. Do not tune the Go collector (`GOGC`, `GOMEMLIMIT`) as a fix; allocate less.
9. **Engine bugs go upstream.** A JavaScript engine bug is fixed in warp, a WebAssembly one in
   wazy, not worked around here.
10. **Content is hostile.** Check lengths and offsets before use, bound sizes and recursion, never
    let a panic escape a decoder, and fuzz parsers and decoders.

## Working in the tree

- `go test ./...` runs everything that needs no display; `js`, `browser` and `page` are the long
  packages. Window tests open real windows only with `AVRID_X11_TEST`, `AVRID_WAYLAND_TEST`,
  `AVRID_COCOA_TEST` or `AVRID_WIN32_TEST` set; run those under Xvfb, a headless compositor or a
  VM, never on the display someone is using.
- Script tests move the runtime's clock (`Runtime.Advance`) instead of sleeping.
- Scratch files are named `zz_*` (probes, experiment pages) and are ignored by git. Notes about
  your machines or sessions go in `docs/local-*` or `CLAUDE.local.md`, also ignored. None of them
  is ever committed.
- Generated files are regenerated with `go generate` or their generator, never edited by hand
  (`charset/tables.go`, `charset/index.bin`, `html/entities_table.go`, `layout/casetables.go`,
  `font/ucd_tables.go`, `font/autohint_tables.go`). `gen/` is `buf generate` from `proto/`, with
  protoc-gen-go, protoc-gen-go-vtproto and protoc-gen-connect-go (`buf.gen.yaml`); the wire is
  never encoded by hand.
- Chromium and the libraries it draws with (Skia, HarfBuzz, Fontations, FreeType, libjpeg-turbo,
  libwebp) are oracles: read them and compare against them, but write avrid's own code; never copy
  theirs in. Fonts, data and test suites taken from other projects keep their licenses and are
  listed in [THIRD_PARTY.md](THIRD_PARTY.md).

## Style

- The smallest correct diff. No refactors, renames or reformatting the change does not need.
- Minimal comments: good code says what it does. Write a short one where the code cannot say why,
  or which spec or Chrome behaviour it follows.
- Don't write `_ =` to discard a return value; call the function. Handle an error that matters.
- `gofmt` the files you touched.
- A commit message is one sentence in the imperative saying what avrid does now, what it did
  before, and what checks it: "Give pages X as Chrome has them, …, rather than Y, with tests
  checking them against Chrome 143's".

## Before you finish

- The tests you touched and the packages they cover pass, and `go vet` is clean on them.
- A change to a contract a document in `docs/` describes updates that document.
- A gap closed or found updates [docs/status.md](docs/status.md).
