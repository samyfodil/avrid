# The browser

Package `browser` is a web browser built on avrid's pages: the page a tab shows, the session
history, the network, and the window's input. What a tab shows above its page, as a browser's
toolbar, is its `Chrome`: a page of its own that the tab draws above the page, gives the mouse
over it and the keys while it has the keyboard, tells where the page is (`Location`), and offers
the keys it acts on whatever has the keyboard (`Shortcut`). Package `host/viewer` is avrid's: back,
forward and reload buttons and an address field, which drive the page through the Page API as
any program does ([automation.md](automation.md)), and Chrome's keys for them. `host/cmd/avrid` runs
it in a native window from package `host`, in a module of its own.

```sh
cd host
go run ./cmd/avrid https://example.com/
go run ./cmd/avrid -h        # flags: window size, page memory limit, user agent, GPU, color scheme, video decoding, audio
```

A `Tab` is a page in a window, with the pages visited before and after it. With no
`Options.Chrome` it shows the page alone and no key is the browser's own, for a program that shows
pages of its own in a window, as a desktop app does. `NewHeadless` makes a tab no window shows,
its input sent from Go and its last frame kept, which runs the same page loop. `Stop`, from any
goroutine, ends `Run` either way. The pages that programs drive are tabs with no window, or, made
with `Context.NewWindowPage`, in one ([automation.md](automation.md)).

A program running a tab in a window works with its page from Go, with no script of its own if it
likes:

- `Options.Parsed` is called on the page's goroutine as each document has been parsed, before its
  deferred scripts and `DOMContentLoaded`, with the `page.Page`: Go reads and changes the document
  there and adds the listeners its events call (`page.Node.AddEventListener`), a click's included.
- `Tab.Do`, from any goroutine, runs a function on the page's goroutine with the page shown, and
  wakes it to; `Tab.Evaluate` runs a script or function there, as `Page.Evaluate` does, and
  returns what it comes to. `Tab.DoJS` (and `desktop.App.DoJS`, `Window.DoJS`) runs a function
  there with the top-level document's warp runtime, for CPU profiles (`StartCPUProfile`,
  `StopCPUProfile`, whose `WriteJSON` writes a `.cpuprofile`), heap snapshots
  (`WriteHeapSnapshot`, a `.heapsnapshot`) and heap statistics, as DevTools' Performance and
  Memory panels show them.
- `Options.Bindings` are `js.Func`s each window's scripts call by name, as they call their own
  functions: the func runs there and then on the page's goroutine and its result is what the
  call returns, so Go and the page's scripts take turns on one document. There is no
  reflection (`js/bindings.go`): the `js.Call` has the arguments as `js.Value`s, which Go reads
  as it needs (`Int`, `String`, `Get`, `Index`, `Node`, `Bytes`, `Time`, `Call` for a function,
  `Data` for a copy as Go data), with the document and the window's URL and origin. A result
  is converted by a type switch: a `page.Node` comes back as the same object, a `js.Func` as a
  function, a `js.Object` as an object with its properties in order, maps and slices of the
  usual types as objects and arrays, a `js.Valuer` as what its `JSValue` is. A returned error
  is thrown (`js.TypeError` as a `TypeError`), a panic is thrown and reported.
- `js.Async` makes a `js.Func` an async function: it runs there and then and the call returns a
  promise, which its error rejects. To answer later, a func returns `Call.Pending`, or a
  `js.Promise[T]` made with `js.NewPromise` to answer with a `T`: a promise that a goroutine the
  program already runs resolves or rejects; the page's goroutine settles it as its main loop
  runs, waking for it. Neither starts a goroutine. `js.Encode` registers the conversion of a Go
  type the rules above do not cover, as a desktop app's generated glue does.
- `Options.Workers` are Go workers: `new Worker('go:<name>')` starts the `js.GoWorker` of that
  name on a goroutine of its own, as Chrome gives a worker a thread, with a `js.Port`: what the
  script posts comes out of `Port.Messages` as Go data, structured cloned, and `Port.Post` fires
  a message event at the `Worker`. `terminate()`, or the window's closing, ends its context.
- A `Fetch` answers the requests it takes and returns `ErrNetwork` for those it leaves to the
  browser's own network, which then sends them with Chrome's headers, cookies and streams.
  `Socket` does the same for WebSockets: a `js.Socket` for those it takes, `ErrNetwork` for the
  others.

`TestTabGo` checks them all in a running tab.

## Two goroutines

- **The window's goroutine** (`browser/compositor.go`) takes the window's events and queues them
  for the page, shows the frames the page hands over, and scrolls the last frame shown as the
  wheel turns, gliding as Chrome does, so scrolling never waits for a busy page. Where the page's
  last frame says something else may take the wheel (a box that scrolls that way, a frame, a
  listener that may cancel it), it hands the turn to the page, which latches it to one scroller
  and animates that the same way. macOS and Windows
  deliver events to the thread that made the window, so this is the program's main goroutine.
  While the page has nothing to do it waits for the window's events alone; the page's goroutine
  wakes it (`window.Window.Wake`) to show a frame drawn for something that came from elsewhere,
  and once it ends, so that `Stop` ends `Run`. `Windows` runs several tabs on that goroutine, as
  `Tab.Run` runs one: it waits for their windows' events in the first's `Poll` and polls the
  others with no wait, a turn of each tab's loop each time; `Tab.NewTab` makes a tab of the same
  browser, sharing its cookies, storage, clipboard, HTTP cache and answers to CORS preflights,
  as a browser's windows do.
- **The page's goroutine** (`Tab.run`) runs everything else: the next page's load, the
  scripts' clock, timers and tasks, animation frames, style, layout and paint. Between frames it
  paints the page ahead of the viewport (Chrome's interest area, 3000 rows) in short slices that
  input does not wait long for.

No panic ends the process if `recover` can catch it. Every goroutine that runs avrid's code
recovers, and has a fault at a bad address panic rather than end the process (`panics.Go`, and
paint's workers, which hand their panics to the goroutine painting); the gate fails a request
whose fetch or decoding panicked. A panic on the page's goroutine, or a fault in Go code that `js.Runtime.Failed` reports,
closes the page and shows one saying it crashed in its place (`Aw, Snap!`), as Chrome's sad tab
does; reloading loads it again. What `recover` cannot catch still ends the process: running out
of memory, a goroutine's stack overflowing, concurrent map access, and deadlock.

## Scripts that run long

A page's scripts run as long as they take, as in Chrome: no timer ends a task (`Options.ScriptTimeout`
sets one, for a program that wants it). A script that keeps the page's goroutine busy is stopped,
from another goroutine, only for what is asked of the tab (`browser/halt.go`), through warp's
`RequestInterrupt`, which runs a function at the script's next safe point (a loop's back edge, a
long builtin's poll):

- **Closing.** The window's close (`window.Close`, `Closed`), seen by the window's goroutine on
  every platform (the main thread on macOS and Windows, which get the window's events, and on
  Linux the goroutine running `Run`, which reads the X11 or Wayland connection), calls `Stop`, as `Page.Close`, Ctrl+W
  in the viewer and a desktop app's `Quit` do. The page's goroutine ends at its next step; a
  script still running 500 ms later is stopped, as Chrome closes a tab whose page has not answered
  within its unload timeout.
- **Going elsewhere.** A navigation of the Page API (`Goto`, `Back`, `Forward`, `Reload`, which
  the viewer's address field, buttons and keys make) stops a script that keeps the page's
  goroutine from it for 500 ms, and the navigation goes on, as Chrome's does from a page that does
  not answer.
- **The chrome answers meanwhile.** The chrome's page is the page's goroutine's, so while a
  script keeps that busy for 50 ms the window's goroutine has it take its input at the script's
  safe points: the clicks and keys queued for the chrome, in order up to the first the page must
  have first, and the browser's keys from anywhere, and the chrome drawn again over the frame last
  shown. The page's input waits for it.
- **Page Unresponsive.** A tab with a chrome whose page leaves its input waiting 15 s (Chrome's
  `kHungRendererDelay`) shows Chrome's Page Unresponsive dialog over it, at the script's safe
  point: Wait asks again 15 s later, Exit page stops the script and shows the `Aw, Snap!` page
  with `RESULT_CODE_HUNG` in its place, and the page taking its input closes it.

A script stopped so is not reported as an error, as Chrome's console says nothing of it. A page's
goroutine stuck in Go code (an engine bug) is not reached: only `ErrHung` in the Page API tells of
it ([automation.md](automation.md#timeouts-and-hangs)).

## Loading

A navigation fetches the document, then parses, styles, lays out and paints it as it arrives, as
Chrome paints a page while it loads. The preload scanner (`browser/preload.go`) fetches the
style sheets, scripts, images and fonts the markup names before the parser reaches them; at most a
bounded number of fetches run at once. History entries, same-document navigations (fragments,
`pushState`, the navigation API) and traversal are the browser's; the document's side of them is
in `js`.

The page's `load` event waits, as Chrome's does, for its images, style sheets, scripts, frames
and the web fonts it uses, but not for what its scripts fetch. Once it has fired, a refresh that
a `<meta http-equiv=refresh>` or the `Refresh` header asks for navigates the page: in place of its
entry if it waits a second or less, as a reload if it is to the page's own URL.

## Network

`browser/net.go` sends requests with the headers Chrome 143 sends, as the Fetch standard and
Chrome's own rules give them:

- the user agent, and `Accept` and `Accept-Language` for the kind of request;
- `Accept-Encoding: gzip, deflate, br, zstd`, decoded with `compress/flate`, `brotli` and `zstd`;
- `Referer` under the `strict-origin-when-cross-origin` policy, or the one the page sets;
- Fetch Metadata (`Sec-Fetch-Site`, `-Mode`, `-User`, `-Dest`), and User-Agent Client Hints
  (`Sec-CH-UA*`), the default ones always and those an origin asks for in `Accept-CH`
  (`browser/hints.go`);
- cookies from the `cookies` jar, with SameSite, partitioning and the prefixes as Chrome applies
  them (`browser/cookies.go`).

Pages at `file:` URLs, and the user, may load `file:` URLs; no other page may, as in Chrome: its
image fails, its link goes nowhere, and scripts fetch no `file:` URL at all. `Options.Files` lets
no one load them, or any page.

The same network serves scripts: `fetch`, XHR, beacons, streamed responses for `EventSource` and
`fetch` bodies, WebSockets (`browser/websocket.go`, package `websocket`), module and worker
scripts. A WebSocket answers the server's closing frame with its status and reason, as Chrome
does. A route of the automation API stands in for a page's WebSocket through a `js.Socket` of its
own (`browser/wsroute.go`). `browser/timing.go` times each fetch phase by phase for the resource timing entries.

Every request passes one gate (`browser/gate.go`): documents, subresources, scripts' fetches,
streams and WebSockets, and each redirect they follow. It holds the `file:` rule and counts the
requests in flight; a stream is in flight until its body is closed, a WebSocket until its
handshake is done. A response's body may not pass `Options.MaxBody` (1 GiB by default), as it
comes or decoded; a request fails after 30 seconds, and a stream if its response has not started
by then.

## Compositing

A frame is the page's layers composited: on the GPU through WebGPU (gogpu/wgpu) where the window
gives a surface for it, else on the CPU by `compose`. Both give the same pixels. A GPU that fails
falls back to the CPU and is tried again later, backing off. `-gpu` (or `AVRID_COMPOSITOR`)
chooses `auto`, `on` (any WebGPU device, a software one too) or `off`. `auto` makes no device where
the one it would get runs on the CPU, and on Linux loads no GPU driver where the system has no
device node a GPU draws through (a DRM render node, NVIDIA's, WSL's, Mali's or Adreno's).

Video decodes on the GPU's decoder where `host.VideoAccelerator` finds one (VideoToolbox on macOS,
VA-API on Linux, Media Foundation on Windows), loaded with no cgo; with none, software decodes it.
`video.SetAccelerator` makes it the process's, and `Options.HWVideo` (avrid's `-hwvideo`) chooses
`auto` (hardware for a video 360 lines high or more, as Chrome chooses), `on` or `off`, the zero
value being `auto`. avrid and desktop apps in their native windows set it; a program that sets
none, as tests do, decodes in software alone. A decoder that fails before it gives a picture
hands the video to the next, hardware to software or software to hardware, as Chrome's
DecoderStream falls back; one that fails after is the video's decode error. On VA-API, packages
h264, h265 and vp9 parse the stream and keep its pictures, as Chrome's accelerated decoders do,
leaving the hardware the slices and frames.

Audio plays on the system's default output where `host.AudioDevice` finds one (PulseAudio's
native protocol on Linux, which PipeWire serves too, CoreAudio on macOS, WASAPI on Windows), with
no cgo. `audio.SetDevice` makes it the process's; avrid and desktop apps in their native windows
set it, tests do not. Each AudioContext opens a stream of its own, at its sample rate and the buffer
size its latency hint asks, rendered on the stream's thread. With no device, with
`Options.MuteAudio` (avrid's `-mute-audio`, Chrome's `--mute-audio`), or once a device fails, a
page's audio plays to Chrome's fake output instead, driven by the page's clock: what Chrome does
with no device, at the device's format where there is one.

## Windows

Package `host` opens a native window with no cgo: on Linux the X11 or Wayland protocol over the
server's socket (Wayland when the session has no X server, or when `AVRID_WINDOW=wayland`;
`AVRID_WINDOW=x11` forces X11), with libxkbcommon loaded for Wayland's keyboard layouts; on macOS
AppKit and Core Graphics through the Objective-C runtime; on Windows the Win32 API. `Wake` ends a
`Poll` that waits for events from any goroutine: a channel on X11 and Wayland, a posted `WM_NULL`
on Windows, an application-defined event on macOS. Its tests open real windows only when asked to
([testing.md](testing.md)).

With more than one window open, a `Poll` also stops waiting as another window gets events or is
woken, so that one goroutine can wait for them all: on macOS and Windows a window's `Poll` waits
for the thread's events and hands each to the window it is for, macOS by the event's `NSWindow`,
Windows by its `HWND`, keeping those of the others for their next `Poll`; X11 and Wayland windows,
which read their events on goroutines of their own, signal a channel all `Poll`s wait on.

`Close` is the user asking to close the window, which stays open until the program closes it
(macOS goes through the window delegate's `windowShouldClose:`); `Closed` is the window gone
without that, its window system gone, say. `SetSize`, `SetMinSize` and `SetMaxSize` size and
bound the window, `Position`, `SetPosition` and `Center` place its frame, and `Move` events
report where it went. On X11 a position is the frame's: the window's own less
`_NET_FRAME_EXTENTS`. Wayland tells a program no positions, so those return `ErrUnsupported`
there. `Minimize` minimizes it: `miniaturize:`, `SW_MINIMIZE`, ICCCM's `WM_CHANGE_STATE` to
`IconicState` on X11, `set_minimized` on Wayland. `ToggleMaximize` maximizes it or puts it back:
`zoom:`, `SW_MAXIMIZE` and `SW_RESTORE`, `_NET_WM_STATE_MAXIMIZED_VERT` and `_HORZ` toggled,
`set_maximized` and `unset_maximized` as the configure's states say.

`OpenWith(Options{Frameless: true})` opens a window with no decorations of the system's. X11
sets `_MOTIF_WM_HINTS` to no decorations, which window managers take; Wayland asks
xdg-decoration for client-side ones, which the window does not draw. macOS keeps a titled,
resizable window, so that it gets the keyboard, minimizes and has its corners, shadow and edge
resizing, with `NSWindowStyleMaskFullSizeContentView`, a transparent title bar with no title or
buttons, and `movable` off, so that only the program moves it. Windows keeps
`WS_OVERLAPPEDWINDOW`, for snapping and the maximize and minimize animations, and answers
`WM_NCCALCSIZE` with the whole window as the client area (a maximized one's cut to its monitor's
work area) and `WM_NCHITTEST` with borders to resize from at its edges.

`StartMove` and `StartResize(edge)`, called on the main button's `MouseDown`, hand the drag to the
system while the button is held: X11's `_NET_WM_MOVERESIZE` to the root, once the window has let
go of the pointer (`ErrUnsupported` with no window manager that has it); Wayland's
`xdg_toplevel.move` and `resize` with the press's serial; Windows' `WM_NCLBUTTONDOWN` posted with
`HTCAPTION` or the edge's hit code, the mouse capture let go; macOS's
`performWindowDragWithEvent:` with the press's `NSEvent`, the window movable meanwhile. AppKit has
no resize to start, so a macOS window resizes itself as the button's drags come. The system takes
the pointer, so `Poll` returns the press's `MouseUp` at once and leaves out the system's, should it
give one.

`SetMenu` gives a window a menu bar: AppKit's on macOS while the window has the keyboard (an
`NSMenu` whose items' action goes to an object of the package's), the window's `HMENU` on Windows,
its client area kept the size it was; Linux shows none. Choosing an item gives a `Menu` event with
its `ID`. `Poll` matches the items' shortcuts itself, on every system, turning the `KeyDown` into
the `Menu` event and leaving out its `KeyUp`, so the keys never reach AppKit's menus, and the menus
only show them. A `Role`'s item is a standard one: Undo, Redo, Cut, Copy, Paste and Select All give
the window their keys, as if typed, for the program to act on; Minimize, Maximize, and macOS's
Hide, Hide Others and Show All, are done by the window itself.

`NewTray` shows an icon in the system's tray, with a tooltip and a menu: `Shell_NotifyIconW` on
Windows, its messages going to a window of its own that is never shown; an `NSStatusItem` on
macOS; on Linux a StatusNotifierItem, its menu a `com.canonical.dbusmenu`, over a D-Bus
connection of the package's own (`window/dbus_linux.go`), registered with the
`StatusNotifierWatcher` that the desktop's panel runs, and again as the watcher starts again. Its
`OnClick` and `OnMenu` are called during a window's `Poll` on Windows and macOS, and on the D-Bus
connection's goroutine on Linux.

`host.Clipboard` and `host.SetClipboard` read and write the system's clipboard, from any goroutine,
as a drag carries data (`DragData`): `text/plain`, `text/html` and `image/png`, the image as PNG's
bytes, and the paths of the files a file manager copies; `ClipboardText` and `SetClipboardText`
take the text alone. The clipboard is the program's, not a window's, as GLFW's and fyne's are:

- On X11 a hidden window of the package's, on a connection of its own, owns the `CLIPBOARD`
  selection while the program holds the copy, answering other programs' requests for it
  (`TARGETS`, `MULTIPLE`, the text and HTML targets, `image/png`, and `text/uri-list` and
  `x-special/gnome-copied-files` for files), in pieces (ICCCM's `INCR`) for data too big for a
  request. As the program's last window closes, it hands the copy to the clipboard manager,
  if one runs (`SAVE_TARGETS`), for it to outlive the program.
- On Wayland the window the user last acted in sets the selection of `wl_data_device`, with the
  serial of that input, as compositors require, offering the types X11's helper does. When the
  window holding the copy closes, the next of the program's windows the keyboard comes to takes it
  over, unless another program copied meanwhile. There the clipboard needs a window opened first.
- On macOS it is `NSPasteboard`: `public.png`, and a pasteboard item of each file's
  `public.file-url`. On Windows it is `CF_UNICODETEXT`, `CF_HTML`, the `PNG` format Chrome reads
  and writes, with a `CF_DIB` of the image for programs that take a bitmap and read as PNG where
  there is no `PNG`, and `CF_HDROP` for files, owned by a hidden message-only window on a thread of
  its own, so that another program copying never waits on the program's main thread.

`host.SystemClipboard` makes it a tab's (`Options.Clipboard`), through `js.NewSystemClipboard`:
the text, HTML and PNG images the pages copy go to the system, and they paste what other programs
copy, `navigator.clipboard.read` giving an image as `image/png`, and a paste the files a file
manager copied as its `clipboardData`'s files, read from disk, as Blink's
`DataObject::CreateFromClipboard` gives them, which the paste does not put in place. The data of
other types a page copies stays with the clipboard for as long as the system holds what was copied
with it. `desktop` gives its windows the system's.

`OpenFiles`, `SaveFile`, `Message` and `Prompt` show the system's dialogs and return once the user
closes them; `PickFiles` and `PickFolder` are `OpenFiles` of a file input's accept types and of a
folder. A `FileDialog` gives the title, the folder the dialog starts in, the name a save dialog
suggests, the kinds of files offered, by a file input's accept types, and whether it picks several
or folders. `Window.OpenFiles` and `Window.SaveFile` show them in front of the window: on Windows,
which owns them and keeps its input while they are open; on macOS, as sheets on it, the app running
while they are open; on Linux, as the portal's dialogs of it. On Linux they are the desktop's own,
through xdg-desktop-portal's `FileChooser` over the package's D-Bus client, which works on Wayland
and in Flatpak and Snap sandboxes, of the window by its X11 id or its toplevel exported with
`xdg_foreign`; where no portal answers they are zenity's, or kdialog's. On macOS a window's are
AppKit's `NSOpenPanel` and `NSSavePanel`, their filters' types all allowed at once, and those of no
window AppKit's through `osascript`, the text passed as the script's arguments, not quoted into it;
on Windows the shell's `IFileOpenDialog` and `IFileSaveDialog`, and `MessageBoxW`, on a thread of
their own with COM set up. Windows has no dialog for a line of text, so `Prompt` returns
`ErrUnsupported` there. A `browser.Options.Picker` shows a tab's file inputs' dialogs, a folder's
for an input with `webkitdirectory`, whose files the input gets, and those of the File System Access
pickers, `showOpenFilePicker`, `showSaveFilePicker` and `showDirectoryPicker`, with Chrome 143's
titles, types and start folders (the folder of a handle passed as `startIn`, the last one picked for
the picker's `id`, a well-known folder, the origin's last); without one, a tab whose window shows
dialogs shows them in front of it, and with neither the pickers cancel at once, as headless Chrome's
do. The handles they give read and write the files on disk (`js/fsaccess.go`): reading granted,
writing granted to a file saved or a folder picked to write in, and else to a page the user lately
acted on, as if they allowed Chrome's prompt; a writable stream's writes take the file's place as
it closes, through a `.crswap` file beside it, as Chrome's do.

A `browser.Options.Notifier` shows the notifications pages make with `new Notification`
(`browser/notify.go`): its `Show` is handed a `window.Notification`, with an ID of the page's
origin and its tag, or one of its own, its pictures loaded as an image is and scaled to fit
Chrome's sizes, and a callback for the user's clicks and its close; `Close` closes one, and
`RequestPermission` answers `Notification.requestPermission`. Without one, a tab whose window shows
the system's notifications (`ShowNotification`, `CloseNotification` and
`RequestNotificationPermission`, as `host.Window` has them) shows them there, and with neither
they show nowhere, their events fired as headless Chrome fires them, the permission asked for
denied. The events of a context's notifications go to the page that showed each, the one before
of a tag closing as the next shows, as Chrome's `NotificationEventDispatcherImpl` has it; a click
on one whose page is gone opens a page of its origin, as Chrome does. A service worker
registration's notifications, shown with `showNotification`, go through the same notifier under
IDs that begin `p#`, with their buttons (`Notification.Actions`, a click on one reported as
`NotificationActionClick(i)`); they outlive the pages, their clicks reaching the worker, which may
open a page of the context with `clients.openWindow`. `host` shows them through the desktop's notification server over D-Bus on Linux, as balloons of a
notification-area icon on Windows, and through the user notification center on macOS, for a
program in an app bundle.

## Identity

The browser identifies itself as Chrome 143 does on the platform it runs on, to servers and to
scripts alike: the user agent string, the client hints' brands and platform, `navigator` and the
headers above (`js/agent.go`). `-ua` sets another user agent string.
