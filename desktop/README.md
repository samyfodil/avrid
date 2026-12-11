# desktop

Package `desktop` makes a desktop app of a Go program and a web frontend: the frontend's HTML,
CSS and JavaScript run in a native window that avrid renders, the Go program serves them, and the
page calls the program's Go methods and exchanges events with it. It is the shape of Wails or
Electron, on avrid: no system webview, no cgo, one Go binary.

```go
//go:embed all:frontend
var frontend embed.FS

type Greeter struct{}

func (g *Greeter) Greet(name string) (string, error) {
	if name == "" {
		return "", errors.New("who is there?")
	}
	return "Hello, " + name + "!", nil
}

func main() {
	assets, _ := fs.Sub(frontend, "frontend")
	err := desktop.Run(desktop.Options{
		Title:  "Hello",
		Assets: assets,
		Bind:   []any{&Greeter{}},
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

```js
const text = await window.go.main.Greeter.Greet('Ada');   // "Hello, Ada!"
await window.go.main.Greeter.Greet('').catch(e => e.message); // "who is there?"
```

`examples/hello` is a complete app: `go run ./examples/hello` (from this directory).

The module is its own (`github.com/samyfodil/avrid/desktop`), so avrid's own tests and
dependencies stay as they are. Its tests run with no display and no network:
`GOWORK=off go test ./...`.

## API

| | |
| --- | --- |
| `Run(Options) error` | `New` and `App.Run`. |
| `New(Options) (*App, error)` | Checks the options and the values to bind. |
| `(*App).Run() error` | Opens the window, shows the frontend, runs until the window closes or `Quit`. Call it once, from `main`'s goroutine (macOS and Windows deliver window events to the thread that made the window). |
| `(*App).Quit()` | Closes the window, ending `Run`. |
| `(*App).SetTitle(string)` | Sets the window's title. The page's `<title>` does not. |
| `(*App).Emit(name, data any) error` | Sends an event, `data` as JSON, to its listeners in the page and in Go. |
| `(*App).On(name, func(json.RawMessage)) (off func())` | Listens for an event emitted on either side. |
| `FromContext(ctx) *App` | The app, from the context of the hooks and of bound methods. |
| `Origin` | `https://app.localhost`, where the frontend is served. |
| `BindingsEnv` | `AVRID_DESKTOP_BINDINGS`: set to a directory, `Run` writes the bindings there and returns. |

Every `App` method is safe to call from any goroutine.

`Options`:

| Field | |
| --- | --- |
| `Title`, `Width`, `Height` | The window (default 1024×768). |
| `Assets fs.FS` | The frontend, `index.html` at its root. |
| `Handler http.Handler` | Answers the requests to `Origin` that `Assets` has no file for, and those of methods other than GET and HEAD: an API of the app's own, generated files. |
| `DevServer string` | The root URL of a frontend development server (Vite's, say), which serves the frontend in place of `Assets`. |
| `Bind []any` | Pointers to the values whose methods the page calls. |
| `OnStartup`, `OnDomReady`, `OnShutdown func(ctx)` | Called once the window is open (before the frontend loads), each time the frontend's document has been parsed, and once the window has closed. The context is the app's, done after `OnShutdown`. |
| `Browser browser.Options` | The options of the browser tab that shows the frontend (`Console`, `Error`, `Dialog`, `GPU`, `Dark`, `MaxMemory`, `UserAgent`, `Navigation`, …), but for `Fetch`, which is the app's, and `Bare`, which it always is. |

## The origin

The frontend is served at `https://app.localhost`, whatever serves it (`Assets`, `Handler` or the
development server):

- **https** makes the page a secure context (`crypto.subtle`, `isSecureContext`, secure cookies)
  on its own, not through the rules a browser has for `localhost`.
- **`.localhost`** is reserved (RFC 6761) and never names a machine on the network, so the
  origin cannot be a real site, and nothing the page stores is shared with one.
- It is **fixed**, so what the page keeps per origin stays the app's from one run to the next.

The window stays at `Origin`: a navigation to anywhere else, by a link, a form or a script, is
refused, unless `Options.Browser.Navigation` is set and decides instead.

A request to `Origin` is answered from `Assets` (or the development server), then from `Handler`,
and a document none of them has, other than `/`, with `index.html`, for an app that routes its
pages itself. Files get the MIME type of their extension from a table of the types a frontend is
made of, then the system's, then by sniffing: Windows' registry may give `.js` as `text/plain`,
which a module script cannot be. Requests to other origins go to the network.

## Bindings

Each value in `Bind` is a pointer to a named type. Its exported methods are, in the page,
`window.go.<package>.<Type>.<Method>(...args)`, `<package>` being the Go package's name
(`main` for a program's own types). A call returns a promise:

- The arguments are JSON, decoded into the method's parameters with `encoding/json`. A method
  may take a `context.Context` first: the app's, which `FromContext` turns into the `App`.
- A method returns nothing, a value, an error, or a value and an error. The value, as JSON, is
  what the promise resolves to; an error rejects it with an `Error` whose message is the error's.
- A panic rejects the call with `<method> panicked: <value>`, its stack printed to stderr; the
  app goes on.
- A call with too few or too many arguments, or with one that does not decode, is rejected.
- Calls run concurrently, each on a goroutine of its own, as the page's fetches do.

`New` fails on what cannot be carried as JSON: variadic methods, more than two results, channels,
funcs and complex numbers in the parameters or results or the types they hold, maps with keys
JSON cannot have, two bound values of the same type, a type with no exported methods.

### Generated modules

`avrid-desktop generate` writes ES modules and TypeScript declarations for the bound methods, for
a frontend that imports them or is typed:

```go
//go:generate go run github.com/samyfodil/avrid/desktop/cmd/avrid-desktop generate -o frontend/bindings
```

It runs the app's main package with `AVRID_DESKTOP_BINDINGS` set, so the bindings come from the
same values the app binds, by reflection. The directory gets:

| File | |
| --- | --- |
| `<package>/<Type>.js` | `export function Greet(arg1) { return window.go["main"]["Greeter"]["Greet"](arg1); }` |
| `<package>/<Type>.d.ts` | `export function Greet(arg1: string): Promise<string>;` |
| `models.d.ts` | The struct types the methods take and return, as interfaces in a namespace per package. |
| `runtime.js`, `runtime.d.ts` | The runtime's functions, below. |

Types are those of their JSON as `encoding/json` writes it: field names and `omitempty`/`omitzero`
(optional) from the `json` tags, embedded structs' fields promoted, `,string` fields as strings,
`[]byte` and `time.Time` as strings, maps as `Record<string, T>`, pointers as `T | null`, and
`any` for `json.Marshaler`s and interfaces. Parameters are named `arg1`, `arg2`, …: reflection
does not keep their names. Files of types no longer bound are not removed.

## Runtime and events

The page's runtime is at `window.runtime` (and in the generated `runtime.js`):

| | |
| --- | --- |
| `EventsOn(name, cb)`, `EventsOnce(name, cb)`, `EventsOnMultiple(name, cb, n)` | Listen; each returns a function that stops listening. `cb` gets the event's data. |
| `EventsOff(...names)` | Drops the listeners of those events. |
| `EventsEmit(name, data)` | Emits an event; resolves once Go's listeners have run. |
| `WindowSetTitle(title)` | Sets the window's title. |
| `Quit()` | Closes the window. |

Events are one bus: an event reaches every listener of its name, in the page and in Go, whichever
side emitted it. Each carries one value, as JSON. Go's listeners run on the goroutine that emits:
the caller of `Emit`, or the request of the page's `EventsEmit`. Events Go emits wait for the page
to take them, so those emitted in `OnStartup`, before the page listens, reach it once it does; at
most 1024 wait, the oldest dropped past that. An event the page had not yet said it received when
it reloaded may come to the new page again.

## How it works, and its limits

A windowed `browser.Tab` has no API yet for Go to call into its page (the automation API's
`Page.Evaluate` is for pages with no window), so the bridge is built on what a tab has,
`browser.Options.Fetch`, which answers every request it makes:

- **Injection.** Each HTML document from `Origin` gets `<script src="/__desktop/runtime.js">`
  first, after its doctype (and comments before it), so the runtime runs before the page's own
  scripts. `/__desktop/runtime.js` holds the names of the bound methods. A document in UTF-16 is
  left alone.
- **Calls and events from the page** are `POST`s to `/__desktop/call`, `/__desktop/emit`,
  `/__desktop/title`, `/__desktop/quit` and `/__desktop/ready`, refused unless the page asking is
  on `Origin`. `/__desktop/` is reserved.
- **Events from Go** reach the page through a request it keeps open (`/__desktop/events`),
  answered as soon as there are events, or empty after 20s, and asked again.
- **The window.** The app's window is a wrapper around the native one that keeps the window's
  title the app's and waits for the window's events in slices of at most 50ms, so that a title
  set or a quit asked for from Go reaches it while it has no events of its own.
- **The network.** Requests to other origins go through Go's `net/http`, not the browser's
  network: none of Chrome's headers but the user agent and `Accept`, no cookie jar, no client
  hints, no HTTP cache, no streamed responses (an `EventSource` gets its whole body at once, so a
  never-ending stream never arrives), and WebSockets open without cookies.
- **Development server.** Requests are proxied to it and the page stays at `Origin`. A
  development server's hot reload over a WebSocket has to be pointed at the server itself (Vite:
  `server.hmr.host`/`port`); this is untested.
- An idle app costs about 1.5% of a core more than an idle page: while a fetch is in flight
  (the open request for events), the page's runtime looks for its response every 10ms.
- No file dialogs, menus, tray, multiple windows, `OnBeforeClose`, or window size and position
  from Go yet.

### What avrid's core could add

- **Calling into a windowed tab's page from Go**: `Tab.Evaluate`, as `Page.Evaluate` does for
  the automation API's pages, or running a function on the page's goroutine with its
  `js.Runtime` (`js.Runtime.VM()` would then take native bindings). Events from Go would then be
  dispatched directly, with no request kept open, and calls answered without HTTP.
- **Init scripts**: a script run in every document before its own, in place of rewriting HTML;
  and **exposed bindings**: a function in the page that calls Go, in place of the `POST`s.
- **Waking the window's goroutine**: `browser.Run`'s window goroutine waits in `Poll(-1)` while
  the page is idle and nothing can wake it, so `Browser.Stop` (and a frame the page hands it)
  waits for the next native event; the 50ms slices work around it. A `Wake` on `window.Window`
  that posts an event to its own queue would end the slices.
- **The browser's network for `Fetch`'s other requests**: a `Fetch` that answers some requests
  and leaves the rest to the browser's own network, streams and WebSockets included, would give
  the app's page Chrome's network everywhere but `Origin`.
- **No polling for fetches in flight**: the runtime is woken (`Options.Wake`) as a fetch's
  response comes, so it need not also look every 10ms.
