# desktop

Package `desktop` makes a desktop app of a Go program and a web frontend: the frontend's HTML,
CSS and JavaScript run in a native window that avrid renders, the Go program serves them, and the
page calls the program's Go methods and exchanges events with it. It is the shape of Wails or
Electron, on avrid: no system webview, no cgo, one Go binary. The JavaScript is optional: an app
can be HTML and CSS with Go doing all the rest ([Apps in Go alone](#apps-in-go-alone)).

```go
//go:generate go run github.com/samyfodil/avrid/desktop/cmd/avrid-desktop generate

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
const text = avrid.Greeter.Greet('Ada');   // "Hello, Ada!"
try {
	avrid.Greeter.Greet('');
} catch (e) {
	e.message;                                         // "who is there?"
}
```

`examples/hello` is a complete app with a JavaScript frontend, `examples/todo` one with no
JavaScript at all: `go run ./examples/hello` or `go run ./examples/todo` (from this directory).

It is a package of avrid's module, so an app requires `github.com/samyfodil/avrid` and imports
`github.com/samyfodil/avrid/desktop`. Its tests run with no display and no network:
`go test ./desktop/...`.

## API

| | |
| --- | --- |
| `Run(Options) error` | `New` and `App.Run`. |
| `New(Options) (*App, error)` | Checks the options and the values to bind. |
| `(*App).Run() error` | Opens the first window, shows the frontend, runs until that window closes or `Quit`. Call it once, from `main`'s goroutine (macOS and Windows deliver window events to the thread that made the window). |
| `(*App).RunIn(browser.Window) error` | `Run` in a window the program made, or one no one sees, as a test's. |
| `(*App).Do(func(*page.Page))` | Runs Go on the page's goroutine with the document shown: how Go changes the document from elsewhere. Calls made before the window opens run once it has. |
| `(*App).DoJS(func(*js.Runtime))` | `Do` with the document's warp runtime (`github.com/samyfodil/warp/js`): CPU profiles (`StartCPUProfile`, `StopCPUProfile`, whose `WriteJSON` writes a `.cpuprofile`), heap snapshots (`WriteHeapSnapshot`, a `.heapsnapshot`) and heap statistics, as DevTools' Performance and Memory panels show them. The runtime is the top-level document's, and another after the window goes to another page. |
| `(*App).Quit()` | Closes the app's windows, ending `Run`. |
| `(*App).NewWindow(WindowOptions) *Window` | Opens another window, showing the frontend's page at `URL`; see [Windows](#windows). |
| `(*App).Window() *Window` | The first window, which the `App`'s own window methods act on. |
| `(*App).SetTitle(string)` | Sets the window's title. The page's `<title>` does not. |
| `(*App).SetSize(w, h)`, `Size() (w, h)` | Asks for the window's size, px, within its bounds; the size it has. |
| `(*App).SetMinSize(w, h)`, `SetMaxSize(w, h)` | Bound the size the user can give the window, 0 for no bound. |
| `(*App).OpenFiles(FileDialog)`, `SaveFile(FileDialog)` | The system's dialog, in front of the first window, to pick files or folders, or where to save a file, replacing one the user agreed to: its `Title`, the `Folder` it starts in, the `Name` it suggests, the `Filters` it offers, each a `Name` and `Types` as a file input's accept attribute has them (`"image/*,.pdf"`), and whether it takes `Multiple` or picks a `Directory`. `(*Window).OpenFiles` and `SaveFile` show them in front of that window. |
| `(*App).OpenFileDialog(accept)`, `OpenMultipleFilesDialog(accept)`, `OpenDirectoryDialog()`, `SaveFileDialog(name)` | `OpenFiles` and `SaveFile` of files of the types `accept` names, of a folder and of a name to suggest. |
| `(*App).MessageDialog(kind, title, text, cancel)` | Tells the user `text` (`InfoMessage`, `WarningMessage`, `ErrorMessage`) with OK, or OK and Cancel, or asks a `QuestionMessage`, Yes or No; whether they chose OK or Yes. The dialogs return once the user closes them: show them from a goroutine of the program's, as the page's would wait for them, or from the page with the runtime's. |
| `(*App).OpenURL(url)` | Opens an `http` or `https` URL in the person's default browser (macOS's `NSWorkspace`, Windows' `ShellExecute`, Linux's desktop portal or `xdg-open`); returns once the system took it. Other schemes are refused. |
| `(*App).SetPosition(x, y)`, `Position() (x, y, ok)`, `Center()` | Move the window, its frame's top left corner from the main screen's; where it is. Wayland tells programs no positions and does not move them: `ok` is false there. |
| `(*App).Minimize()` | Minimizes the window. |
| `(*App).ToggleMaximize()` | Maximizes the window, or gives it back the size and place it had. |
| `(*App).StartMove()`, `StartResize(edge)` | Called from a `mousedown` listener of the main button, on the title bar or border a `Frameless` window's page draws: the system moves the window, or resizes it from `edge` (`EdgeTop`, `EdgeBottom\|EdgeRight`, …), as the pointer moves, the button held. The page gets the button's `mouseup` at once. CSS `app-region` is not read. |
| `(*App).SetMenu([]MenuItem)` | Gives the app's windows a menu bar, `nil` none; see [Menus](#menus). |
| `(*App).NewTray(TrayOptions) *Tray`, `Tray() *Tray` | Shows an icon in the system's tray; the one `Options.Tray` shows. See [Tray](#tray). |
| `(*App).Emit(name, data any)` | Sends an event with `data` to its listeners in the page and in Go. |
| `(*App).On(name, func(data any)) (off func())` | Listens for an event emitted on either side. |
| `FromContext(ctx) *App` | The app, from the context of the hooks and of bound methods. |
| `WindowFromContext(ctx) *Window` | The window whose page a bound method's call, `OnDomReady` or `OnBeforeClose` is of. |
| `Origin` | `https://app.localhost`, where the frontend is served. |

Every `App` method is safe to call from any goroutine.

`Options`:

| Field | |
| --- | --- |
| `Title`, `Width`, `Height` | The window (default 1024×768). |
| `Icon []byte` | The windows' icon, a PNG, JPEG or GIF file. See [Icon](#icon). |
| `MinWidth`, `MinHeight`, `MaxWidth`, `MaxHeight` | Bound the size the user can give the window (0: no bound). |
| `Frameless bool` | Opens the window with no title bar or borders of the system's, the page filling it: the page draws its own, which call `StartMove` and `StartResize`. macOS keeps the rounded corners, shadow and edge resizing; Windows the snapping and edge resizing, but no shadow or menu bar; on Linux it has what the window manager or compositor gives an undecorated window. `WindowOptions` has it too. |
| `Assets fs.FS` | The frontend, `index.html` at its root. |
| `Handler http.Handler` | Answers the requests to `Origin` that `Assets` has no file for, and those of methods other than GET and HEAD: an API of the app's own, generated files. |
| `DevServer string` | The root URL of a frontend development server (Vite's, say), which serves the frontend in place of `Assets`, its WebSockets to `Origin` too; `AVRID_DEV_SERVER` if empty. |
| `Bind []any` | Pointers to the values whose methods the page calls, through the glue `go generate` writes for their types. |
| `OnStartup`, `OnShutdown func(ctx)` | Called once the window is open (before the frontend loads), and once it has closed. The context is the app's, done after `OnShutdown`. |
| `OnDomReady func(ctx, *page.Page)` | Called on the page's goroutine as each of the app's documents has been parsed, before its deferred scripts and `DOMContentLoaded`, with the document to read, change and add listeners to. |
| `OnBeforeClose func(ctx) (prevent bool)` | Called on the page's goroutine as the user asks to close the first window, with its close button, the system's shortcut or the menus' Close or Quit, the window going on meanwhile; the window stays open if it returns true. `Quit` closes it without asking. |
| `OnDrop func(ctx, x, y, DragData)` | Called on the page's goroutine as the user drops data from another program on the first window, at (x, y) in it: the paths of the files, and the text, link and HTML as the page's `dataTransfer` has them. The page gets the drop as well; `WindowOptions.OnDrop` is the same for other windows. A page's own drag that leaves a window goes to the program it is dropped on, as Chrome's does. |
| `OnPrint func(ctx)` | Called on the page's goroutine as the frontend calls `window.print()`, between its `beforeprint` and `afterprint` events. avrid lays out no pages for a printer: the app prints by its own means, a screenshot of the window or a document of its own. `WindowOptions.OnPrint` is the same for other windows. |
| `Menu []MenuItem` | The windows' menu bar: `nil` gives macOS's App, Edit and Window menus there and none elsewhere, an empty one none. |
| `Tray *TrayOptions` | An icon to show in the system's tray as the app starts. |
| `Browser browser.Options` | The options of the browser tab that shows the frontend (`Console`, `Error`, `Dialog`, `GPU`, `Dark`, `MaxMemory`, `UserAgent`, `Navigation`, …), but for `Fetch`, which is the app's. Its `Bindings`, `InitScripts` and `Parsed` come after the app's own. |

## Windows

`NewWindow` opens another window, which shows the frontend's page at `WindowOptions.URL` (a path,
`/` if empty), with the same bound methods and runtime. A `*Window` has the `App`'s window methods:
`SetTitle`, `Title`, `SetSize`, `Size`, `SetMinSize`, `SetMaxSize`, `SetPosition`, `Position`,
`Center`, `Minimize`, `ToggleMaximize`, `StartMove`, `StartResize`, `Do` and `DoJS`, and `Close`, which closes it without asking its `OnBeforeClose`. Closing a window
closes it alone; closing the first quits the app, closing the others. One asked for before `Run`
opens once the first has, and one asked for once the app has quit opens none.

```go
settings := app.NewWindow(desktop.WindowOptions{
	Title: "Settings", Width: 480, Height: 360, URL: "/settings.html",
	OnBeforeClose: func(ctx context.Context) bool { return !saved() },
})
settings.SetTitle("Settings: unsaved")
```

The events Go emits go to every window's page, and those a page emits to the other windows' pages
too, besides Go. The runtime's window functions act on the page's own window; `WindowClose()`
closes it. All the windows run on the goroutine `Run` was called on, which waits for the events of
all of them; each window's page runs on a goroutine of its own, and the windows share their
cookies, storage and HTTP cache, as a browser's do.

## The origin

The frontend is served at `https://app.localhost`, whatever serves it (`Assets`, `Handler` or the
development server):

- **https** makes the page a secure context (`crypto.subtle`, `isSecureContext`, secure cookies)
  on its own, not through the rules a browser has for `localhost`.
- **`.localhost`** is reserved (RFC 6761) and never names a machine on the network, so the
  origin cannot be a real site, and nothing the page stores is shared with one.
- It is **fixed**, so what the page keeps per origin stays the app's from one run to the next.

The window stays at `Origin`: a navigation to anywhere else, by a link, a form or a script, is
refused, unless `Options.Browser.Navigation` is set and decides instead. A hook that hands the
links it refuses to `OpenURL` opens them in the person's browser.

A request to `Origin` is answered from `Assets` (or the development server), then from `Handler`,
and a document none of them has, other than `/`, with `index.html`, for an app that routes its
pages itself. Files get the MIME type of their extension from a table of the types a frontend is
made of, then the system's, then by sniffing: Windows' registry may give `.js` as `text/plain`,
which a module script cannot be. Requests to other origins go to the network.

## Bindings

Each value in `Bind` is a pointer to a named type. Its exported methods are in the page where its
package is in the Go tree: `avrid.Greeter.Greet('Ada')` for a type of the package at the root,
`avrid.store.Store.Load('a1')` for one of `./store`, `avrid.internal.db.Conn` for one of
`./internal/db`. The root is the directory of the app's `avrid.json` (below), or else its
module's; a type of a package outside it is at its import path. A call runs the method there and
then, on the page's goroutine, and returns what it returns, as a call of a JavaScript function
would.

`avrid-desktop generate` writes the glue between the two: `desktop_gen.go`, Go code next to the
app's that converts each argument to its parameter's type and each result back, typed, with no
reflection when the app runs. It reads the app's package with `go/types`, finds the values its
code puts in `Bind` (`-type T,U` names more), and is run from a `go:generate` line, as above;
`New` fails for a bound value whose type has no glue. Run it again when a bound method's
signature changes: `go generate ./...`.

- The arguments are converted to the method's parameters by their types: numbers (a whole one
  for an integer type, in its range), strings, booleans, a `Date` to a `time.Time`, a bigint
  to a `*big.Int`, an `ArrayBuffer` or a typed array to a `[]byte`, an array to a slice, an
  object to a struct or a map, an element or other node to a `page.Node`, a function to a
  `func` that calls it, an `Error` to an `error`, anything to `any` (`map[string]any`, `[]any`,
  `float64`, …, as `js.Value.Data` has it) and to `js.Value` as it is. A missing argument,
  `undefined` or `null` is the zero value; one of the wrong kind throws a `TypeError`
  (`avrid.Calc.Add: argument 1: string is not a number`).
- A method returns nothing, a value, an error, or a value and an error. The value is converted
  back the same way, a `page.Node` to the page's own object for it, a `[]byte` to a
  `Uint8Array`, a nil slice, map or pointer to `null`; an error is thrown as an `Error` whose
  message is the error's.
- A struct's fields are named by their `js` tag, else their `json` tag, else their Go name,
  in their order, with `omitempty`/`omitzero` and embedded structs as `encoding/json` has them.
  The glue makes each struct of the app's package that a method returns a `js.Valuer`, so it
  converts the same way when the app emits it as an event's data.
- A panic is thrown as `<method> panicked: <value>`, its stack reported as the page's errors
  are (`Browser.Error`); the app goes on.
- A method may take the app's `context.Context` first, which `FromContext` turns into the `App`,
  and then a `*js.Call`: its `Page` is the document, to read and change there and then.
- Since the page waits for the method, work that takes long is answered later: the method
  returns a `js.Promise[T]` made with `js.NewPromise`, a promise the page awaits, and the
  goroutine that does the work, one the app runs already, resolves it with a `T` or rejects it
  when it is done. avrid starts no goroutine for it; the page's goroutine settles the promise as
  its main loop runs. The glue converts the `T` as it would a result, and the module types the
  method's result `Promise<T>`; `Call.Pending`'s untyped `*js.Pending` is `Promise<any>`:

```go
func (s *Store) Load(c *js.Call, id string) js.Promise[*Doc] {
	p := js.NewPromise[*Doc](c)
	s.jobs <- job{id: id, done: p} // the store's goroutine calls p.Resolve(doc) or p.Reject(err)
	return p
}
```

```js
const doc = await avrid.Store.Load('a1');
```

A function the page gives Go, like an element, belongs to the page's goroutine: Go calls it in
the method, in a listener of the page, or in what `App.Do` runs.

`go generate` fails on what a script cannot have: variadic methods, more than two results,
channels and complex numbers in the parameters or results or the types they hold, maps with keys
other than strings and integers, generic types, a type with no exported methods. `New` fails on
two bound values of the same type.

### avrid.json

The nearest `avrid.json`, in the package's directory or its parents up to the module's root,
configures `avrid-desktop generate`, and its directory is the root of the bindings. It is JSON,
its paths from its directory:

```json
{
	"bindings": "frontend/bindings",
	"tags": ["prod"],
	"frontend": {
		"dir": "frontend",
		"dev": "npm run dev",
		"url": "http://localhost:5173",
		"build": "npm run build"
	}
}
```

| Field | |
| --- | --- |
| `bindings` | Where the generated modules go: `frontend/bindings` if it is not given, none if `""`. `-o` overrides it. |
| `tags` | The build tags the packages load, build and run with. `-tags` overrides them for `generate`. |
| `frontend.dir` | The frontend's directory, where its commands run: `frontend` if it is not given. |
| `frontend.dev` | The command that runs its development server: `npm run dev` if it is not given. |
| `frontend.url` | Where that server serves it: `http://localhost:5173`, Vite's, if it is not given. |
| `frontend.build` | The command that builds it for release: `npm run build` if it is not given. |

A field it does not know, a misspelt one, is an error. Without an `avrid.json`, the module's root
is the root and the modules go to `frontend/bindings` in the package's directory. An app whose
`main` package is in `cmd/app` has its own types at `avrid.cmd.app.<Type>` with an `avrid.json`
at the module's root, or at `avrid.<Type>` with one in `cmd/app`, its other packages then at their
import paths: keeping the bound types in a package of their own, at the root or under it, reads
best.

### Developing and building

`avrid-desktop dev [dir]` runs the app with its frontend from the development server, Vite's by
default:

1. It writes the bindings, as `generate` does.
2. It runs `frontend.dev` in `frontend.dir`.
3. Once `frontend.url` answers, it runs the app, `go run .`, with `AVRID_DEV_SERVER` set to that
   URL. `New` takes it as `Options.DevServer` when the app sets none.
4. When the app exits, Ctrl-C included, it stops the server and what the server started.

The page stays at `Origin`: the requests go to the server, and so do the WebSockets the page opens
to `Origin`. Vite's hot module replacement works as in a browser, with no `server.hmr` setting: a
CSS change applies in place, and a change no module accepts reloads the page. A change to the Go
code needs `dev` run again.

`avrid-desktop build [-o file] [dir]` writes the bindings, runs `frontend.build`, and then
`go build`, the app embedding what the frontend's build wrote. `generate` loads a package whose
`go:embed` files are not there yet, as on a fresh checkout, since the frontend's build needs the
bindings first.

### Generated modules

`avrid-desktop generate` also writes ES modules and TypeScript declarations for the bound
methods, for a frontend that imports them or is typed, by their packages' paths from the root:

| File | |
| --- | --- |
| `<path>/<Type>.js` | `export function Load(id) { return window.avrid["store"]["Store"]["Load"](id); }` |
| `<path>/<Type>.d.ts` | `export function Load(id: string): Promise<Doc \| null>;` |
| `<path>/models.d.ts` | The struct types of the package at `<path>` that the methods take and return, as interfaces named as in Go (`Doc`); another package's declarations import them as a namespace (`import type * as store from '../store/models'`, `store.Doc`). |
| `runtime.js`, `runtime.d.ts` | The runtime's functions, below. |

A type of the package at the root has no `<path>`: `Greeter.js`, `models.d.ts`.

Types are those of the values a script gets, as above: struct fields named and optional as the
glue has them, `time.Time` as `Date`, `[]byte` as `Uint8Array | null`, other slices as
`T[] | null`, maps as `Record<string, T> | null`, pointers as `T | null`, `page.Node` as
`Node | null`, funcs as typed functions, `js.Promise[T]` as `Promise<T>`, `*js.Pending` as
`Promise<any>`, and interfaces as `any`. Parameters keep their Go names. The modules it wrote
before for types no longer bound are removed, and only those: a file it did not write stays.

## Runtime and events

The page's runtime is at `window.runtime` (and in the generated `runtime.js`):

| | |
| --- | --- |
| `EventsOn(name, cb)`, `EventsOnce(name, cb)`, `EventsOnMultiple(name, cb, n)` | Listen; each returns a function that stops listening. `cb` gets the event's data. |
| `EventsOff(...names)` | Drops the listeners of those events. |
| `EventsEmit(name, data)` | Emits an event; returns once Go's listeners have run. |
| `WindowSetTitle(title)` | Sets the window's title. |
| `WindowSetSize(w, h)`, `WindowGetSize()` | Asks for the window's size; a promise of `{w, h}`. |
| `WindowSetMinSize(w, h)`, `WindowSetMaxSize(w, h)` | Bound the size the user can give the window, 0 for no bound. |
| `WindowSetPosition(x, y)`, `WindowGetPosition()`, `WindowCenter()` | Move the window; a promise of `{x, y}`, `null` where it is not known. |
| `WindowClose()` | Closes the page's window: the app's first quits the app. |
| `WindowMinimize()` | Minimizes the page's window. |
| `WindowToggleMaximize()` | Maximizes the page's window, or gives it back the size and place it had. |
| `WindowStartMove()`, `WindowStartResize(edge)` | From a `mousedown` listener of the main button, on the title bar or border a frameless window draws itself, have the system move the window, or resize it from `edge` (`top`, `bottom-right` and the like), as the pointer moves. |
| `OpenFileDialog(options)`, `OpenMultipleFilesDialog(options)`, `OpenDirectoryDialog(options)`, `SaveFileDialog(options)` | The system's dialogs, in front of the page's window, as the `Window`'s: a promise of the path, `""` if the user chose none, or of the paths. `options` are `{title, folder, filters: [{name, types}]}`, with `name` for a save dialog and `multiple` for a folder one, or a string: the accept types of a file dialog, the name a save one suggests. |
| `MessageDialog({type, title, message, cancel})` | A message, `type` `info`, `warning`, `error` or `question`: a promise of whether the user chose OK or Yes. |
| `OpenURL(url)` | Opens an `http` or `https` URL in the person's browser, as the `App`'s: a promise settled once the system took it. |
| `OnDrop(callback)` | Calls `callback({x, y, items, files})` as the user drops data from another program on the window: `files` the paths of the files, `items` the `{type, data}` of the text, link and HTML. Returns the function that stops it. |
| `Quit()` | Closes the app's windows. |

Events are one bus: an event reaches every listener of its name, in the pages and in Go, whichever
side emitted it. Each carries one value: Go's listeners get what `Emit` was given as it is, and
what the page emitted as a method taking `any` gets it; the page's get Go's value converted as a
method's result is, by glue `go generate` writes for the types of the data the app's code passes
to `Emit` (a `map[string]int`, a struct), copied as it is emitted. Go's listeners run on the goroutine that emits: the caller of `Emit`, or the
page's for its `EventsEmit`. The page's goroutine hands the events Go emits to the page as soon as
its document is parsed and its scripts listen (`DOMContentLoaded`), so those emitted in
`OnStartup`, or while a document loads or takes the place of the one before, wait for it; at most
1024 wait, the oldest dropped past that.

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

## Menus

`Options.Menu`, and `SetMenu` later, give the app's windows a menu bar: each `MenuItem` of it is a
menu, its `Label` the title and its `Items` the menu's. An item is a command, a submenu (it has
`Items`), or a separator; it can be `Disabled` or `Checked`. `Key` is its shortcut, modifiers and a
key joined by `+` (`CmdOrCtrl+S`, `Shift+F5`, `Alt+Plus`), `CmdOrCtrl` being Cmd on macOS and Ctrl
elsewhere; an `&` in a label marks its access key on Windows. Choosing a command, from the menu or
with its shortcut, calls its `Action` on the page's goroutine of the window it was chosen in, with
that window's context: `WindowFromContext(ctx)` is the window, and `Emit` reaches the frontend.

```go
desktop.Run(desktop.Options{
	Title: "Notes",
	Menu: []desktop.MenuItem{
		desktop.AppMenu(),
		{Label: "&File", Items: []desktop.MenuItem{
			{Label: "&New Window", Key: "CmdOrCtrl+N", Action: func(ctx context.Context) {
				desktop.FromContext(ctx).NewWindow(desktop.WindowOptions{Title: "Notes"})
			}},
			{Label: "&Save", Key: "CmdOrCtrl+S", Action: func(ctx context.Context) {
				desktop.FromContext(ctx).Emit("save", nil)
			}},
			{Separator: true},
			{Label: "Close", Role: desktop.CloseWindow},
		}},
		desktop.EditMenu(),
		desktop.WindowMenu(),
	},
})
```

A `Role` makes an item a standard one, which needs no `Action` and has the system's shortcut if it
has no `Key`: `Undo`, `Redo`, `Cut`, `Copy`, `Paste` and `SelectAll` act on the page as their keys
do; `Minimize` and `Maximize` (macOS's Zoom); `CloseWindow` and `Quit`, which ask `OnBeforeClose` as the close button does;
macOS's `Hide`, `HideOthers` and `ShowAll`. `AppMenu(items...)` is macOS's application menu, which
the system titles with the app's name (put it first); `EditMenu()` and `WindowMenu()` are the
standard Edit and Window menus.

## Icon

`Options.Icon`, a PNG, JPEG or GIF file, square, is the icon of each window the app opens, scaled
to the system's sizes, where an app would otherwise show a generic one. Windows shows it in the
windows' title bars, the taskbar and the window switcher, and X11's window managers and panels
show it as `_NET_WM_ICON`. On macOS it is the app's icon, in the Dock, while the app runs. A
Wayland compositor shows it only if it has the `xdg-toplevel-icon-v1` protocol;
others show none. An icon the app cannot decode is reported, as its other errors are.

```go
//go:embed icon.png
var icon []byte

err := desktop.Run(desktop.Options{Title: "Notes", Icon: icon, Assets: assets})
```

## Tray

`Options.Tray`, and `NewTray` later, show an icon in the system's tray: its `Icon` a PNG, JPEG or
GIF file, scaled to the system's size, its `Tooltip`, and a `Menu` of `MenuItem`s, which shows as
the user right-clicks the icon on Windows and Linux and clicks it on macOS. `OnClick` is called as
the user clicks it, but on macOS while it has a menu. Its items' `Action`s and `OnClick` run on the
first window's page's goroutine, with its context; `CloseWindow` and `Quit` ask to close that
window, as its close button does, and the other roles do nothing in a tray's menu. A `*Tray`'s
`SetIcon`, `SetTooltip`, `SetMenu` and `Close` change it from any goroutine; the icons go as the
app quits.

```go
//go:embed icon.png
var icon []byte

app, err := desktop.New(desktop.Options{
	Title: "Notes",
	Tray: &desktop.TrayOptions{Icon: icon, Tooltip: "Notes", Menu: []desktop.MenuItem{
		{Label: "Show", Action: func(ctx context.Context) { desktop.FromContext(ctx).Center() }},
		{Separator: true},
		// Quit, not the Quit role, which would ask OnBeforeClose.
		{Label: "Quit", Action: func(ctx context.Context) { desktop.FromContext(ctx).Quit() }},
	}},
	// The close button leaves the app in the tray.
	OnBeforeClose: func(ctx context.Context) bool {
		desktop.FromContext(ctx).Minimize()
		return true
	},
})
```

## How it works, and its limits

The app is a `browser.Tab` in the window, and talks to its page through what avrid's core gives a
program that runs a tab:

- **The runtime** is an init script (`browser.Options.InitScripts`): it runs first in each
  document, before the page's own scripts, and only the app's own documents (on `Origin`) set
  up `window.avrid` and `window.runtime`.
- **Calls and events from the page** call Go functions avrid puts on each window
  (`browser.Options.Bindings`), the bound methods and the runtime's own, which the runtime takes
  off the window before the page's scripts run. A call runs Go there and then, with the page's
  values, not copies of them in another format. Go refuses a call from any origin but `Origin`.
- **Events from Go** go to the page as Go emits them, on the page's goroutine (`Tab.Do`), once
  its document is parsed; none are asked for.
- **The window** sleeps while nothing happens: `App.SetTitle` and `Quit` wake it, and so does a
  promise settled from another goroutine.
- **The network.** Requests to other origins go to avrid's own network (`browser.ErrNetwork`), with
  Chrome's headers, cookies, the HTTP cache, streams and WebSockets.
- **Development server.** Requests and WebSockets to `Origin` go to it, and the page stays at
  `Origin`; `dev` does not rebuild the Go code as it changes.
- **The window's size and position** are what the window system makes of what the app asks: a
  window manager may choose another size, and Wayland's compositors place windows themselves.
  Sizes and positions are in px, points on macOS, with no scaling for high-DPI screens yet. No
  maximize from Go yet.
- **Dialogs** are the system's: zenity's or kdialog's on Linux, AppKit's through `osascript` on
  macOS, the shell's on Windows. The file dialogs are their windows': owned by them on Windows,
  sheets on them on macOS, which allows all of a dialog's file types at once, and on Linux the
  desktop's own through xdg-desktop-portal, zenity's or kdialog's where no portal answers. The page's file inputs, `alert`, `confirm` and `prompt` use them
  in an app's own window, where `Browser` does not answer them; the page waits for them, as for a
  browser's. Windows has no dialog for a line of text: `prompt` gives `null` there. The runtime's
  dialogs leave the page running, one goroutine of the app's showing them in turn.
- **Menus** are AppKit's menu bar on macOS, which shows the menu of the window that has the
  keyboard, and the window's own menu bar on Windows. Linux shows no menu bar yet; the items'
  shortcuts work there all the same, as avrid matches them itself on every system.
- **The clipboard** is the system's in an app's own window: the text, HTML and PNG images the page
  copies and cuts go there, for other programs to paste, and the page pastes what they copy, the
  files a file manager copied too, as a paste's files (`host.SystemClipboard`), its windows
  sharing it. On X11 the copy outlives the app, handed to the clipboard manager as the app ends,
  where one runs. Data of other types the page copies stays in the app. `navigator.clipboard.read`
  and `readText` still need the `clipboard-read` permission (`Browser.Permissions`), as in a
  browser. Go reads and writes it with `App.Clipboard` and `App.SetClipboard`, as a `DragData`,
  and `App.ClipboardText` and `App.SetClipboardText`.
- **The tray** is the notification area on Windows, a status item of the menu bar on macOS, and a
  StatusNotifierItem on Linux, over D-Bus, which KDE's panel shows, and GNOME's with the
  AppIndicator extension; with no tray to show the icon in, the app reports so, as it reports its
  other errors.
- **Notifications** a page makes with `new Notification` are the system's: the desktop's
  notification server on Linux, a balloon of a notification-area icon on Windows, shown as a
  toast, and the user notification center on macOS, which shows those of an app bundle. The app's
  own pages are allowed them as they ask with `Notification.requestPermission`; other origins'
  are asked of the user. `Options.Notifier` shows them the app's own way instead.
