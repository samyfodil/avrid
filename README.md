<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/logo/avrid-logo-dark.svg">
    <img alt="avrid ⴰⴱⵔⵉⴷ" src="docs/logo/avrid-logo.svg" width="440">
  </picture>
</p>

<h3 align="center">The way to the web for agents, and for web apps to the desktop.</h3>

<p align="center">
A complete browser engine you build into your software.<br>
Chrome's behaviour, down to the pixel, without shipping Chrome.
</p>

<p align="center">
  <img alt="Wikipedia's article on web browsers, scrolled in avrid" src="docs/media/wikipedia-scroll.gif" width="900">
  <br><sub>Wikipedia, scrolled in avrid. Each frame is avrid's own rendering, taken with its screenshot call.</sub>
</p>

---

Today, software reaches the web through Chrome. Agents drive a headless Chrome over a socket, or
rent one by the hour in somebody's cloud. Desktop apps either ship a whole copy of Chromium with
Electron, or borrow the system's webview with Tauri or Wails and live with three engines that
disagree.

**avrid is another way in.** One browser engine, built from scratch, that lives inside your
program: the HTML parser, the CSS cascade, layout, fonts, the rasterizer and compositor, the
JavaScript engine, the DOM and the web platform's APIs. No browser to install, no driver to keep
alive, no webview to fight, and every one of its tests holds it to what Chrome 143 does.

*Avrid* (ⴰⴱⵔⵉⴷ) is Kabyle for **the way**: a path, a road.

<table>
<tr>
<td width="50%" valign="top">

<b>Chrome, to the pixel.</b> Every expectation in avrid's tests is what Chrome 143 gives for the
same input. When the two disagree, avrid is wrong, and it gets fixed.

</td>
<td width="50%" valign="top">

<b>Inside your program.</b> No Chromium download, no DevTools socket, no system webview. The
browser is part of the binary you ship.

</td>
</tr>
<tr>
<td valign="top">

<b>One engine everywhere.</b> The same engine renders on Linux (X11 and Wayland), macOS and
Windows, on amd64 and arm64.

</td>
<td valign="top">

<b>Safe to point at the web.</b> A process per context if you want one, a memory cap per page,
script timeouts, hung pages caught and ended, and a hook that approves every navigation.

</td>
</tr>
</table>

## The way to the web, for agents

An agent has to see a page the way a person does, and act on it without flaking. avrid hands it
the page as text a model understands, the accessibility tree with a ref on every element, and
takes its actions back by ref:

```go
page.Goto(ctx, "https://example.com/", browser.GotoOptions{})
tree, _ := page.Snapshot(ctx)   // the page, as a model reads it
page.Click(ctx, "e12")          // act on what the snapshot called e12
shot, _ := page.Screenshot(ctx) // and see what a person would see
```

<p align="center">
  <img alt="React's TodoMVC driven by avrid: todos typed, ticked and filtered" src="docs/media/todomvc.gif" width="722">
  <br><sub>React's TodoMVC, driven through avrid's locators and keyboard: three todos typed, two ticked, the filters clicked.</sub>
</p>

- **The page as a model reads it.** `Snapshot` writes the accessibility tree in Playwright MCP's
  format, with roles, names, states and refs. avrid computes that tree as Chrome does, and its
  tests compare it with Chrome 143's own.
- **Actions that wait, as Playwright's do.** A click waits until its element is visible, stable,
  enabled and not covered, and says what it was waiting for when it gives up. Locators find
  elements by role, text, label and test id, through frames and shadow roots.
- **Guardrails built in.** A hook approves or refuses every navigation and every redirect.
  Routes block, mock or rewrite any request, WebSockets included. Each context has its own
  memory cap and script timeout.
- **Contained.** Each context can run in a process of its own, with the same API: a page that
  hangs, or brings its runtime down, ends its own process and not your agent.
- **Reproducible.** The page's clock can be paused and moved by hand, so a run with timers and
  animations plays out the same way every time.
- **The whole toolbox.** Frames, popups, downloads, uploads, dialogs, cookies and storage state,
  init scripts, HTTP credentials and proxies, and screenshots of the viewport, the full page or
  one element.

| | avrid | Headless Chrome (Playwright, Puppeteer) | Cloud browsers (Browserbase, Steel, …) | Lightpanda |
| --- | --- | --- | --- | --- |
| Lays out and paints pages, takes screenshots | Yes, as Chrome does | Yes | Yes | No |
| Where the browser runs | In your process, or a child of it | A Chrome you install, over CDP | Their servers, by the hour | A process of its own, over CDP |
| License | Apache 2.0 | BSD | A service | AGPL-3.0 |

[The automation guide](docs/automation.md) covers every call.

## The way to the desktop, for web apps

Take the frontend you already have and make it a desktop app, with windows, menus, a tray icon
and the system's dialogs. The page calls your backend in the same process and has the answer at
once, with no message to send and no promise to wait on:

```js
const greeting = avrid.Greeter.Greet('Ada'); // a Go method of your app
```

- **One engine on every system.** Electron gets that by shipping Chromium with every app. Tauri
  and Wails borrow WebView2 on Windows, WKWebView on macOS and WebKitGTK on Linux: three engines,
  each with its own bugs and its own idea of CSS. avrid draws your app itself, the same everywhere.
- **Your web tooling.** Develop against Vite's dev server with hot module replacement, and get
  ES modules and TypeScript declarations for every bound method.
- **Or no JavaScript at all.** An app can be HTML and CSS, with Go reading and changing the DOM
  and handling its events.
- **Quiet when idle.** The window does no work while nothing changes.
- **Go builds it.** No C compiler, no webview SDK, no Node.js.

| | avrid | Electron | Tauri | Wails |
| --- | --- | --- | --- | --- |
| Engine | avrid, inside the app | Chromium, shipped with the app | The system's webview | The system's webview |
| Renders the same on every system | Yes | Yes | No | No |
| Backend | Go | Node.js | Rust | Go |
| A call from the page | A function call, in process | A message to another process | A message to another process | A message to another process |
| Needs a C toolchain to build | No | No | Yes | By default, on Linux and macOS |

### Measured

The same inbox, 300 messages and one call to the backend, built as an app with each, on Linux
(Ubuntu 26.04 under Xvfb, no GPU). avrid now, and avrid the day before its startup work landed,
ran in the same rounds as the others. Medians of five runs:

| | avrid now | avrid before | Electron 45.7 | Wails 2.17 | Wails 3.1 | Tauri 2.13 |
| --- | --- | --- | --- | --- | --- | --- |
| First frame | 0.65 s | 1.43 s | **0.49 s** | 0.67 s | 1.00 s | 1.40 s |
| CPU to ready | **0.66 s** | 1.58 s | 0.81 s | 0.72 s | 1.50 s | 1.23 s |
| Memory (PSS) | **129 MiB** | 225 MiB | 274 MiB | 215 MiB | 389 MiB | 346 MiB |
| Memory (RSS) | **131 MiB** | 246 MiB | 566 MiB | 369 MiB | 569 MiB | 508 MiB |
| Processes | **1** | 1 | 6 | 3 | 3 | 3 |
| What you ship | 86 MB, 33 MB gzipped | 86 MB | 287 MB, a 124 MB download | 9.1 MB | 10.1 MB | 9.5 MB |
| What the system must have | Nothing | Nothing | Nothing | WebKitGTK, 130 MB | WebKitGTK 6, 128 MB | WebKitGTK, 130 MB |

*Ready* is the 300 messages on screen and the backend's answer in. "Now" is
[`894ae18`](https://github.com/samyfodil/avrid/commit/894ae18); "before" is
[`aaf0354`](https://github.com/samyfodil/avrid/commit/aaf0354). The first launch after an install or
an update compiles avrid's built-in scripts once and keeps them; that launch takes 1.16 s to its
first frame.

[The desktop guide](desktop/README.md) builds an app from scratch.

## Held to Chrome

Chrome 143 is avrid's oracle. A test's expectation is what Chrome gives for the same input, never
what avrid happens to do.

- Every html5lib tree-construction and tokenizer case passes: 1792 of 1792, and 7032 of 7032
  ([html-parity.md](docs/html-parity.md)).
- More than 1800 of the 1939 web-platform-tests reftests avrid runs pass
  ([css-parity.md](docs/css-parity.md)).
- PNG, JPEG, GIF and WebP decode byte for byte as Chrome decodes them.
- Fonts are hinted, shaped and rasterized as Chrome does it, variable fonts and color emoji
  included.
- The automation API's behaviour is checked against Chrome 143 driven by Playwright.

It browses real sites today, with Google Search and YouTube as its proving ground: modern CSS
with grid, subgrid, container queries, `:has()` and cascade layers; ES modules, workers and
WebAssembly; canvas, WebGL and WebGPU; IndexedDB, WebSockets, streams and Web Crypto.
[docs/status.md](docs/status.md) lists what works, and what is still missing.

<p align="center">
  <img alt="three.js's Backdrop Water example running on avrid's WebGPU" src="docs/media/threejs-water.webp" width="900">
  <br><sub>three.js's Backdrop Water example, straight from threejs.org, on avrid's WebGPU on Linux: a skinned model dancing, the water refracting it, a blur by depth. Each frame is avrid's screenshot, 40 ms of the page's clock apart.</sub>
</p>

## See it

<p align="center">
  <img alt="YouTube search results for the Djurdjura mountains of Kabylie, Algeria, rendered by avrid" src="docs/media/youtube.jpg" width="900">
  <br><sub>YouTube, rendered by avrid: its web components, its scripts and its fonts, searching for the Djurdjura of Kabylie.</sub>
</p>

Browse in a window, on Linux, macOS or Windows:

```sh
cd host && go run ./cmd/avrid https://example.com/
```

Or render any page to an image, no window needed:

```sh
go run ./cmd/avrid-render -w 800 -o out.png testdata/sample.html
```

## Under the hood

- **Built from scratch.** Every stage, from the bytes to the pixels, is avrid's own code, written
  against the specs and checked against Chrome.
- **Its own JavaScript engine and WebAssembly runtime**:
  [warp](https://github.com/samyfodil/warp) and [wazy](https://github.com/samyfodil/wazy).
- **Pure Go.** No cgo, so it builds for every system it runs on without a C toolchain.
- **Built for hostile content.** Each page lives in a linear memory of its own, every parser and
  decoder is fuzzed, and the hot loops are hand-written assembly for amd64 and arm64.

[The architecture guide](docs/architecture.md) follows a page from bytes to pixels.

## Contributing

[docs/](docs/README.md) covers the design, the rules every change follows, and how to test
against Chrome. Contributors, human or agent, start with [AGENTS.md](AGENTS.md).

## License

avrid is licensed under the [Apache License 2.0](LICENSE). The fonts, data and test suites it
carries from other projects keep their own licenses; see [THIRD_PARTY.md](THIRD_PARTY.md).
