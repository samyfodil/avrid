# Scripts

Package `js` runs a page's scripts on a [warp](https://github.com/samyfodil/warp) runtime over a
live `page.Page`. Scripts and Go drive the same document and the same events: a listener a script
adds is a page listener, so input Go gives the page reaches it, and Go sees what scripts dispatch.

## How it is put together

| Part | What it holds |
| --- | --- |
| `js/js.go` | The `Runtime`: opening a document, running its parser-inserted, deferred, async and module scripts, the clock, timers, tasks and animation frames. |
| `js/prelude.js` | The DOM scripts see, written in JavaScript over the host functions `h`, which only its closure holds: a script can neither reach them nor name a node by its handle. |
| `js/web.js`, `js/web/*.js` | The web platform beyond the DOM: one file per area (streams, fetch's classes, IndexedDB, the CSSOM, animations, canvas, WebGL, WebGPU, WebAssembly, navigation and others). |
| `js/host.go`, `js/webhost.go` and the other `.go` files | The Go side of those APIs: the host functions, and what has to be Go (URL parsing, cryptography, storage, cookies, compression, canvas drawing, WebAssembly on wazy). |
| `js/agent.go` | The identity the page sees: Chrome's user agent, brands and client hints. |
| `js/group.go` | A window and the workers it starts, which message each other. |
| `js/frames.go`, `js/blank.go`, `js/held.go` | Frames: documents in frames, and `about:blank` frames as realms in the same runtime, as is a frame's initial `about:blank` window while its first document is on its way, which a document of its origin takes over; their realms are collected once their frames are gone and no script reaches them: a window that closes lets go of what its objects hold in the tables the windows of a VM share (`closed` in `web.js`, called by the prelude's `forgetWindow`). |
| `js/timing.go` | The performance timeline: navigation, resource, paint, largest contentful paint, element, layout shift, event and long animation frame entries. |

warp also calls Go that is no host function: interceptors (every one is a `heldInterceptor`,
`js/held.go`), the serializer's delegates, the module host, getters of named properties, the code
generation and class call callbacks, and interrupt callbacks. Each recovers what it panics with at
its own boundary (`Runtime.caught`) and ends as a host function's panic does: an exception it
panicked with is thrown on, any other error, such as `pagemem.ErrOutOfMemory`, ends the script
uncaught, and anything else is a fault in Go code, which also fails the runtime. A panic that unwound warp's
frames to a host function's boundary would leave its collector running where Go code holds the
only reference to what a builtin works on.

The JavaScript files are embedded in the binary and run when a runtime starts. The prelude and
`web.js` are compiled once per process and kept in warp's compile cache, in `avrid/js` in the
user's cache directory (`os.UserCacheDir`), so that the next process of the same build loads them
instead of compiling them again. warp reaches that directory through a file system of its own that
holds nothing else (`cacheFS`); pages' runtimes have none, and their scripts are not kept.

A page's scripts compile off its goroutine as they arrive, as Chrome streams a script to V8 to
compile on a background thread: the browser compiles each module script it fetches, and each
classic script of 30 KB or more (`js.Scripts`, Blink's `ScriptStreamer` threshold), before the
page is told it came, and the page takes the compiled script rather than compiling it again,
unless its source differs. Smaller and inline scripts compile on the page's goroutine as they run.

## The event loop

A runtime has its own clock. `Advance` moves it: timers due by then fire in order, tasks run, and
microtasks run after each. `Frame` runs the animation frame steps at the clock's time (animations,
resize and intersection observers, `requestAnimationFrame` callbacks, a render). `Pass` lets time
go by that the page spent busy, so timers due meanwhile run late, once, as Chrome runs them.

The browser drives the clock with real time. Tests drive it with the time they want to pass,
which makes timers, animations and performance entries deterministic.

A task of a page's scripts runs for at most `Options.Timeout` (5 s in the browser) before warp
interrupts it. `Runtime.Interrupt`, from any goroutine, stops the script running in the page or a
frame in it the same way, even in a loop that never calls out; the page goes on to its next task.
With none running, the next task fails instead.

## Workers and messaging

A window and the dedicated workers it starts form a group that runs on one goroutine, each in a
runtime of its own. What one posts is serialized as `structuredClone` serializes it and waits in
the other's inbox until that one runs its tasks. `MessageChannel`, `BroadcastChannel` and
transferable streams go through the same inboxes. A worker's runtime is made on a goroutine of its
own while its script loads, as Chrome starts a worker's thread, so `new Worker` returns at once and
the window goes on; the worker runs in the group once it has booted. One ended while it boots, by
`terminate()` or a script that failed to load, is closed by the runtime that started it, on its
goroutine, once it has booted.

`new Worker('go:<name>')` starts a Go worker instead (`Options.Workers`, [browser.md](browser.md)):
the `Worker` is the same object to the script, its messages are structured cloned to Go data and
back, and it runs on a goroutine of its own rather than in the group.

## Network and storage

Scripts reach the network only through the host's `Options.Fetch`, `Options.Stream` and
`Options.Socket`, which the browser implements ([browser.md](browser.md)): `fetch`, XHR,
`sendBeacon`, `EventSource`, `WebSocket`, module and worker scripts all go through it, with the
browser's cookies, headers and caches.

Storage is kept per origin by `js.Origins`, shared by the pages, frames and workers of one
browser: `localStorage` and `sessionStorage`, IndexedDB, the Cache API, the origin private file
system and Web Locks. Cookies are in a `cookies.Jar` the browser shares with its network.

## Matching Chrome's shapes

Scripts look at the platform as much as they use it: which globals exist, the properties and
their order on each prototype, `length` and `name` of functions, `Symbol.toStringTag`, how
functions print, and the exact text of error messages. avrid gives them Chrome's:

- `js/testdata/platform/*.js` log the shapes of every interface and of objects with unforgeable
  members; `TestPlatformChrome` compares the log with what Chrome logged (the `.chrome` files).
- An interface avrid does not implement yet is absent, never a stub that pretends to work, so
  feature detection takes the path it takes in a browser without it. [status.md](status.md)
  lists the missing ones.
- Error messages are Chrome's, word for word (for example
  `Failed to execute 'attachInternals' on 'HTMLElement': ...`).

## Adding an API

1. Read the specification and how Chrome implements it (Blink's IDL and its C++), and write a
   test page that exercises it and records what it sees in `window.result()` or the console.
2. Run the page in Chrome 143 and keep what it gives as the test's expectation
   ([testing.md](testing.md)).
3. Write the JavaScript side in the area's file under `js/web/` (or `web.js`), with the
   interface's members in Chrome's order and its errors in Chrome's words. Put in Go only what
   has to be Go, as host functions.
4. Run the platform shape tests: a new interface changes the global's shape, and the `.chrome`
   files say what it must become.
