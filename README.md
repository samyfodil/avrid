# avrid

avrid is a web browser engine written in Go, with no cgo. It parses HTML, runs the CSS cascade,
lays out and paints pages, runs their scripts with the DOM and the web platform's APIs, and shows
them in a native window on Linux (X11 or Wayland), macOS and Windows. It aims to behave exactly
as Chrome does, down to the pixel, and its tests check it against Chrome 143.

JavaScript runs on [warp](https://github.com/samyfodil/warp) and WebAssembly on
[wazy](https://github.com/samyfodil/wazy), both pure Go. A page lives in a linear memory of its
own, like a WebAssembly memory, and the hot loops are hand-written assembly for amd64 and arm64.

## Try it

```sh
go run ./cmd/avrid https://example.com/
```

The toolbar goes back, forward and reloads; Ctrl+L (Command+L on macOS) types an address. On
Linux the browser uses Wayland when the session has no X server, or when `AVRID_WINDOW=wayland`;
`AVRID_WINDOW=x11` forces X11. `go run ./cmd/avrid -h` lists its flags.

To render an HTML file to a PNG without a window:

```sh
go run ./cmd/avrid-render -w 800 -o out.png testdata/sample.html
```

## Desktop apps

The `desktop` module makes a desktop app of a Go program and a web frontend, in the shape of
Wails or Electron: the frontend runs in a native window that avrid renders, with no system
webview, and calls the program's Go methods through glue `go generate` writes. It has more
windows, menus, a tray icon and the system's dialogs, and an app may be HTML and CSS with no
JavaScript at all. See [desktop/README.md](desktop/README.md).

## Status

avrid browses real sites, and its HTML parser passes every html5lib conformance case. See
[docs/status.md](docs/status.md) for what works and the known gaps.

## Documentation

[docs/](docs/README.md) covers the design, the rules every change follows, and how to test
against Chrome. Contributors, human or agent, start with [AGENTS.md](AGENTS.md).

## License

avrid is licensed under the [Apache License 2.0](LICENSE). The fonts, data and test suites it
carries from other projects keep their own licenses; see [THIRD_PARTY.md](THIRD_PARTY.md).
