<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/logo/avrid-logo-dark.svg">
    <img alt="avrid ⴰⴱⵔⵉⴷ" src="docs/logo/avrid-logo.svg" width="440">
  </picture>
</p>

<h3 align="center">The way to the web for agents, and for web apps to the desktop.</h3>

<p align="center">
A complete browser engine, built from scratch to live inside other software,<br>
measured against Chrome down to the pixel, and shipped inside your app.
</p>

---

Most agents that browse drag a copy of Chrome behind them. Desktop apps built on a web frontend
either bundle Chromium or gamble on whatever webview the system happens to have.

**avrid is another way.** It is a whole browser that becomes part of your program: no Chromium
to download, no driver to keep alive, no system webview to fight. And it is held to Chrome:
every one of its tests checks it against Chrome 143, down to the pixel.

*Avrid* (ⴰⴱⵔⵉⴷ) is Kabyle for **the way**: a path, a road.

## Why avrid

- **Chrome is the yardstick.** Every test checks avrid against Chrome 143, to the pixel. When
  the two disagree, avrid is wrong, and it gets fixed.
- **Nothing to install.** No browser download, no driver process, no webview. The browser is in
  your binary.
- **Made for agents.** Pages arrive as the accessibility tree a model can read, with a handle on
  every element, and actions wait for the page the way Playwright's do.
- **Made for desktop apps.** Your HTML, CSS and JavaScript in a native window, on one engine on
  Linux, macOS and Windows, instead of three different webviews.
- **The real web.** Modern CSS with grid, container queries and `:has()`, ES modules,
  WebAssembly, WebGL and WebGPU, workers, IndexedDB, WebSockets. Google Search and YouTube are
  its proving ground.
- **Contained.** Each browsing context can run in a process of its own. A page that hangs or
  crashes takes down its own process, not your program.

## The way to the web, for agents

An agent has to see a page the way a person does and act on it without flaking. avrid hands it
the page as text a model understands, with the role, name and state of everything on it and a
ref for each element, and takes the agent's actions back by ref:

```go
page.Goto(ctx, "https://example.com/", browser.GotoOptions{})
tree, _ := page.Snapshot(ctx) // the page, as a model reads it
page.Click(ctx, "e12")        // act on what the snapshot named e12
shot, _ := page.Screenshot(ctx)
```

Everything an agent reaches for is there: navigation that waits for the page to settle, actions
that wait for their element to be ready, locators by role, text and label, frames, popups,
downloads and uploads, network routing, cookies and storage, and a clock the agent controls.
[The automation guide](docs/automation.md) has it all.

## The way to the desktop, for web apps

Take the frontend you already have and make it a desktop app, with windows, menus, a tray icon
and native dialogs. The page calls the app's backend directly, and the glue between the two is
generated for you:

```js
const greeting = avrid.Greeter.Greet('Ada'); // a method of the app, written in Go
```

There is no Chromium in the box and no webview underneath: the same engine draws the app on every
system. It can even skip JavaScript entirely and be HTML and CSS alone.
[The desktop guide](desktop/README.md) builds one from scratch.

## See it

Browse in a window, on Linux (X11 or Wayland), macOS or Windows:

```sh
go run ./cmd/avrid https://example.com/
```

Or render any page to an image, no window needed:

```sh
go run ./cmd/avrid-render -w 800 -o out.png testdata/sample.html
```

## Under the hood

- **Built from scratch**, from the HTML parser to the rasterizer: the CSS cascade, layout, fonts
  and text shaping, image decoders, compositing, the DOM and the web APIs.
- **Its own JavaScript engine and WebAssembly runtime**:
  [warp](https://github.com/samyfodil/warp) and [wazy](https://github.com/samyfodil/wazy).
- **No cgo.** Pure Go, so it builds for Linux, macOS and Windows, on amd64 and arm64, without a
  C toolchain.
- **Fast paths in hand-written assembly** for amd64 and arm64, and each page in a linear memory
  of its own.

[The architecture guide](docs/architecture.md) follows a page from bytes to pixels.

## Status

avrid browses real sites today, and its HTML parser passes every html5lib conformance case.
[docs/status.md](docs/status.md) tracks what works and what is still missing.

## Contributing

[docs/](docs/README.md) covers the design, the rules every change follows, and how to test
against Chrome. Contributors, human or agent, start with [AGENTS.md](AGENTS.md).

## License

avrid is licensed under the [Apache License 2.0](LICENSE). The fonts, data and test suites it
carries from other projects keep their own licenses; see [THIRD_PARTY.md](THIRD_PARTY.md).
