# desktop

Package `desktop` makes a desktop app of a Go program and a web frontend: the frontend's HTML,
CSS and JavaScript run in a native window that avrid renders, the Go program serves them, and the
page calls the program's Go methods and exchanges events with it. It is the shape of Wails or
Electron, on avrid: no system webview, no cgo, one Go binary. The JavaScript is optional: an app
can be HTML and CSS with Go doing all the rest ([Apps in Go alone](#apps-in-go-alone)).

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
const text = window.go.main.Greeter.Greet('Ada');   // "Hello, Ada!"
try {
	window.go.main.Greeter.Greet('');
} catch (e) {
	e.message;                                         // "who is there?"
}
```

`examples/hello` is a complete app with a JavaScript frontend, `examples/todo` one with no
JavaScript at all: `go run ./examples/hello` or `go run ./examples/todo` (from this directory).

The module is its own (`github.com/samyfodil/avrid/desktop`), so avrid's own tests and
dependencies stay as they are. Its tests run with no display and no network:
`GOWORK=off go test ./...`.

## API

| | |
| --- | --- |
| `Run(Options) error` | `New` and `App.Run`. |
| `New(Options) (*App, error)` | Checks the options and the values to bind. |
| `(*App).Run() error` | Opens the window, shows the frontend, runs until the window closes or `Quit`. Call it once, from `main`'s goroutine (macOS and Windows deliver window events to the thread that made the window). |
| `(*App).RunIn(browser.Window) error` | `Run` in a window the program made, or one no one sees, as a test's. |
| `(*App).Do(func(*page.Page))` | Runs Go on the page's goroutine with the document shown: how Go changes the document from elsewhere. Calls made before the window opens run once it has. |
| `(*App).Quit()` | Closes the window, ending `Run`. |
| `(*App).SetTitle(string)` | Sets the window's title. The page's `<title>` does not. |
| `(*App).Emit(name, data any)` | Sends an event with `data` to its listeners in the page and in Go. |
| `(*App).On(name, func(data any)) (off func())` | Listens for an event emitted on either side. |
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
| `OnStartup`, `OnShutdown func(ctx)` | Called once the window is open (before the frontend loads), and once it has closed. The context is the app's, done after `OnShutdown`. |
| `OnDomReady func(ctx, *page.Page)` | Called on the page's goroutine as each of the app's documents has been parsed, before its deferred scripts and `DOMContentLoaded`, with the document to read, change and add listeners to. |
| `Browser browser.Options` | The options of the browser tab that shows the frontend (`Console`, `Error`, `Dialog`, `GPU`, `Dark`, `MaxMemory`, `UserAgent`, `Navigation`, …), but for `Fetch`, which is the app's. Its `Bindings`, `InitScripts` and `Parsed` come after the app's own. |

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
(`main` for a program's own types). A call runs the method there and then, on the page's
goroutine, and returns what it returns, as a call of a JavaScript function would:

- The arguments are converted to the method's parameters by their types: numbers, strings,
  booleans, a `Date` to a `time.Time`, an array to a slice, an object to a struct or a map, an
  element or other node to a `page.Node`, a function to a `func` that calls it, anything to
  `any` (`map[string]any`, `[]any`, `float64`, …). A missing argument, `undefined` or `null` is
  the zero value; one that does not convert throws a `TypeError`.
- A method returns nothing, a value, an error, or a value and an error. The value is converted
  back the same way, a `page.Node` to the page's own object for it; an error is thrown as an
  `Error` whose message is the error's.
- A struct's fields are named by their `js` tag, else their `json` tag, else their Go name,
  with `omitempty`/`omitzero` and embedded structs as `encoding/json` has them (`js.Fields`).
- A panic is thrown as `<method> panicked: <value>`, its stack reported as the page's errors
  are (`Browser.Error`); the app goes on.
- A method may take the app's `context.Context` first, which `FromContext` turns into the `App`,
  and then a `*js.Call`: its `Page` is the document, to read and change there and then.
- Since the page waits for the method, slow work goes to a goroutine of its own: the method
  returns a `*js.Promise` made with `Call.Promise`, which the goroutine resolves or rejects when
  it is done, and the page awaits:

```go
func (s *Store) Load(c *js.Call, id string) *js.Promise {
	p := c.Promise()
	go func() {
		doc, err := s.db.Get(id)
		if err != nil {
			p.Reject(err)
			return
		}
		p.Resolve(doc)
	}()
	return p
}
```

A function the page gives Go, like an element, belongs to the page's goroutine: Go calls it in
the method, in a listener of the page, or in what `App.Do` runs.

`New` fails on what a script cannot have: variadic methods, more than two results, channels and
complex numbers in the parameters or results or the types they hold, maps with keys other than
strings and integers, two bound values of the same type, a type with no exported methods.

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
| `<package>/<Type>.d.ts` | `export function Greet(arg1: string): string;` |
| `models.d.ts` | The struct types the methods take and return, as interfaces in a namespace per package. |
| `runtime.js`, `runtime.d.ts` | The runtime's functions, below. |

Types are those of the values a script gets, as above: struct fields named and optional as
`js.Fields` has them, `time.Time` as `Date`, slices as `T[] | null` (a nil slice is `null`), maps
as `Record<string, T> | null`, pointers as `T | null`, `page.Node` as `Node | null`, funcs as
functions, `*js.Promise` as `Promise<any>`, and interfaces as `any`. Parameters are named `arg1`, `arg2`, …: reflection
does not keep their names. Files of types no longer bound are not removed.

## Runtime and events

The page's runtime is at `window.runtime` (and in the generated `runtime.js`):

| | |
| --- | --- |
| `EventsOn(name, cb)`, `EventsOnce(name, cb)`, `EventsOnMultiple(name, cb, n)` | Listen; each returns a function that stops listening. `cb` gets the event's data. |
| `EventsOff(...names)` | Drops the listeners of those events. |
| `EventsEmit(name, data)` | Emits an event; returns once Go's listeners have run. |
| `WindowSetTitle(title)` | Sets the window's title. |
| `Quit()` | Closes the window. |

Events are one bus: an event reaches every listener of its name, in the page and in Go, whichever
side emitted it. Each carries one value: Go's listeners get what `Emit` was given as it is, and
what the page emitted as a method taking `any` gets it; the page's get Go's value converted as a
method's result is. Go's listeners run on the goroutine that emits: the caller of `Emit`, or the
page's for its `EventsEmit`. The page's goroutine hands the events Go emits to the page as soon as
its document is parsed and its scripts listen (`DOMContentLoaded`), so those emitted in
`OnStartup`, or while a document loads, wait for it; at most 1024 wait, the oldest dropped past
that.

## Apps in Go alone

An app needs no JavaScript. `OnDomReady` hands Go each document as it is parsed; Go reads and
changes it with avrid's DOM (`page.Page`, `page.Node`: `QuerySelector`, `CreateElement`,
`AppendChild`, `SetText`, `SetAttr`, `Value`, `Checked`, …) and adds the listeners its events call:

```go
OnDomReady: func(ctx context.Context, p *page.Page) {
	save, _ := p.Document().QuerySelector("#save")
	save.AddEventListener("click", func(e *page.Event) {
		store.Save()
	}, page.ListenerOptions{})
},
```

A listener, `OnDomReady` and what `App.Do` runs are called on the page's goroutine, so they may
touch the document and need no lock among themselves; the window waits while they run, so long
work goes to a goroutine of its own, which hands its result back with `App.Do`. A listener on an
element that holds others takes their events too (`e.Target`, `Closest`, `Matches`), which suits
lists Go rebuilds. Listeners belong to their document: `OnDomReady` adds them again to each one. A panic there crashes the
page, as a crashed renderer does in Chrome: the window shows avrid's crash page, `Browser.Error`
gets the panic with its stack, and the program, with its state, goes on.
`examples/todo` is such an app; its test drives it as a user would, in a window no one sees.

## How it works, and its limits

The app is a `browser.Tab` in the window, and talks to its page through what avrid's core gives a
program that runs a tab:

- **The runtime** is an init script (`browser.Options.InitScripts`): it runs first in each
  document, before the page's own scripts, and only the app's own documents (on `Origin`) set
  up `window.go` and `window.runtime`.
- **Calls and events from the page** call Go functions avrid puts on each window
  (`browser.Options.Bindings`), the bound methods and the runtime's own, which the runtime takes
  off the window before the page's scripts run. A call runs Go there and then, with the page's
  values, not copies of them in another format. Go refuses a call from any origin but `Origin`.
- **Events from Go** go to the page as Go emits them, on the page's goroutine (`Tab.Do`), once
  its document is parsed; none are asked for.
- **The window** sleeps while nothing happens: `App.SetTitle` and `Quit` wake it, and so does a
  `js.Promise` settled from another goroutine.
- **The network.** Requests to other origins go to avrid's own network (`browser.ErrNetwork`), with
  Chrome's headers, cookies, the HTTP cache, streams and WebSockets.
- **Development server.** Requests are proxied to it and the page stays at `Origin`. A
  development server's hot reload over a WebSocket has to be pointed at the server itself (Vite:
  `server.hmr.host`/`port`); this is untested.
- No file dialogs, menus, tray, multiple windows, `OnBeforeClose`, or window size and position
  from Go yet.
