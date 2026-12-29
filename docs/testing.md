# Testing

```sh
go test ./...                     # everything that needs no display
(cd host && go test ./...)        # the native host and the viewer, a module of their own
(cd desktop && go test ./...)     # desktop apps, a module of their own
go test ./page -run TestWPT -v    # the CSS and MathML reftests
go test ./html -run HTML5Lib -v   # the HTML parsing conformance suites
```

avrid needs the Go version in `go.mod` and nothing else: no cgo, no system libraries, no network.
Test servers run on `127.0.0.1` inside the tests. The whole suite takes several minutes; `js`,
`browser` and `page` are the long packages.

Continuous integration (`.github/workflows/ci.yml`) runs on every pull request and every push to
`main`: `gofmt`, `go vet` for each platform avrid builds for, a tidy `go.mod`, the whole suite on
Linux (amd64 and arm64), macOS and Windows, and the race detector over the packages listed below,
in three jobs: `browser`, its tests in child processes (`TestInChild`), and the rest. A test that
fails is run again alone, once or twice, and passes as flaky if it then passes: the tests that time
a page against Chrome run in real time. Tests whose references depend on the system skip where it
differs: those with emoji need the Noto Color Emoji Ubuntu 24.04 ships (the Linux runners install
it), and those that press editing keys skip on macOS, where Chrome binds them to Command. Skia
blends some modes and draws COLR gradients with the CPU's estimate of a reciprocal, whose last bits
differ between Intel, AMD and Arm: on a CPU that does not give the Intel estimate the references
were made with (`internal/refcpu`), the color-dodge, color-burn and luminosity hashes are not
compared, nor the boxes `TestMixBlendModeChrome` blends in the modes that use the estimate, and
COLR glyphs may be a level off anywhere. On Windows the test of a fault on a paint
worker skips: Windows pushes a fault's context on the goroutine's stack, and on GitHub's runners it
overruns the 4 KiB Go keeps below a small one, which Go 1.27.5 then crashes on.

## Expectations come from Chrome

A test checks what avrid does against what Chrome 143 does with the same input. That is what
makes a test worth having: it pins down the behaviour pages depend on, not the behaviour avrid
happened to have.

- **Values.** A test page records what it observes (in `window.result()`, or on the console) and
  the test compares it with what Chrome gave for the same page: the `.want` files beside the
  pages under `js/testdata` and `browser/testdata`, the `.chrome` files of the platform shape
  tests, or the expected values in the test itself, whose comment says they are Chrome 143's.
- **Pixels.** Rendering tests compare pixels exactly, either with Chrome's (the pixels the test
  expects, sampled from Chrome's render) or with `testdata/render/golden`, avrid's renders of the
  pages in `testdata/render`, kept to catch changes. A change that alters a golden image is
  checked against Chrome before `go test ./page -run TestGolden -update` rewrites it. The WPT
  reftests compare a test with its reference ([css-parity.md](css-parity.md)).
- **Never fit the expectation to the code.** If avrid and Chrome disagree, avrid is wrong until
  shown otherwise. Where Chrome itself fails a test or is inconsistent, the test says so and
  checks what Chrome does.

### Getting Chrome's answer

Use Chrome 143 stable on desktop, headless or not, with:

- a fresh profile (`--user-data-dir` in a new temporary directory) for each run, since Chrome's
  font and HTTP caches carry over between pages;
- an 800×600 viewport at a device pixel ratio of 1, the size the tests use unless they say
  otherwise;
- the page served over HTTP from `127.0.0.1`, as the tests serve it: some behaviour (cookies,
  client hints, Fetch Metadata) depends on the origin being potentially trustworthy;
- the same steps the test takes (clicks, keys, waits), for example through the DevTools protocol.

Pixel comparisons use Chrome on Linux, whose default fonts are the ones avrid bundles.

## Kinds of tests

| Kind | Where | Notes |
| --- | --- | --- |
| Unit tests | next to the code | Plain Go tests. |
| Conformance | `html` (html5lib-tests), `page` (WPT reftests) | Results and known failures in [html-parity.md](html-parity.md) and [css-parity.md](css-parity.md); `-wpt.update` rewrites `testdata/wpt/expectations.txt`, `-wpt.out=DIR` writes the images of failures. |
| Golden renders | `page`, `testdata/render` | Exact pixels; `-update` rewrites them. |
| Script behaviour | `js`, `js/testdata` | Pages run on the runtime's clock, compared with Chrome's `.want`. |
| Browser behaviour | `browser`, `browser/testdata` | The network, headers, cookies, navigation and timing, against local servers. |
| The viewer | `host/viewer` | The toolbar driven with a fake window's input, end to end through the Page API; its state is read on the page's goroutine from a console handler, which runs there. |
| Fuzzing | parsers, decoders, kernels | `go test ./font -fuzz FuzzParse`; inputs that fail are kept under `testdata/fuzz` as regression cases. |
| Windows | `host` | Open real windows only when asked: `AVRID_X11_TEST`, `AVRID_WAYLAND_TEST`, `AVRID_COCOA_TEST`, `AVRID_WIN32_TEST`. |
| Races | every package with goroutines | `go test -race ./browser ./js ./page ./paint ./panics` finds no race and passes. Under the detector's slowdown the tests that compare timings with Chrome's (`TestLCP`, `TestLongTasks`, `TestEventTiming` and the like) check only that the page ran and reported, the pages that wait for something wait longer (`TestWorkers`, `TestFullscreen`, `TestFrameHistoryChrome`, `TestReferrerPolicyChrome`), and the ones that count allocations are skipped. |
| Crashes | `panics`, `browser/panic_test.go`, depth tests | A panic `recover` can catch, on any of avrid's goroutines, becomes an error or a crash page; parsers keep to Chrome's depth limits (`TestParserDepth`) and take time in proportion to their input however deep it nests (`TestDeepNesting`). |
| Child processes | `browser/child_test.go` | `TestInChild` runs the automation tests again with each context in a child process (the test binary run again, through `TestMain`); `TestChildCrashes` and `TestChildHangs` make a child die of a fatal error and stop answering, and check the parent carries on. |

## Rules

- **Time is the runtime's.** Script tests advance the runtime's clock (`Runtime.Advance`) instead
  of sleeping; a test that waits on wall-clock time is flaky on a loaded machine. Where a real
  server is involved, the test gives it a margin well clear of the delays it measures.
- **No display of your own.** Window tests open windows; run them under Xvfb, a headless Wayland
  compositor or a virtual machine, not on the screen you are working on.
- **Scratch stays local.** Probes and experiments go in files named `zz_*` (`zz_probe_test.go`,
  `testdata/zz_page.html`), which git ignores; they are never committed.
- **Benchmarks are paired.** A performance claim compares two builds on the same idle machine,
  run alternately, and reports both.
