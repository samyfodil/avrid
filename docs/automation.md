# Automation

avrid is a headless engine first: a program drives its pages, as Playwright drives Chrome's. The
window in `cmd/avrid` is there to review what it renders.

```go
b, _ := browser.Launch(browser.LaunchOptions{})
defer b.Close()
c, _ := b.NewContext(browser.ContextOptions{Width: 1280, Height: 720})
p, _ := c.NewPage()
r, err := p.Goto(ctx, "https://example.com/", browser.GotoOptions{WaitUntil: browser.WaitLoad})
title, _ := p.Title(ctx)
v, err := p.Evaluate(ctx, "x => document.querySelectorAll(x).length", "a")
png, _ := p.Screenshot(ctx)
```

## Structure

- A **context** holds pages that share a cookie jar and storage (`localStorage`, IndexedDB and the
  rest of an origin's), and no others. Its options apply to each of its pages: the viewport,
  user agent, languages, color scheme, page-memory limit, script timeout, `file:` policy and the
  navigation hook.
- A **page** is a `Tab` with no window, made with `Options.Bare`: no toolbar, and no key is the
  browser's own. It runs on its own goroutine, as a tab in a window does, and is focused and
  shown, so its timers, animation frames and rendering run as they would on screen.
- Every method of a browser, context or page is safe for concurrent use. A call is a closure
  sent to the page's goroutine, which runs it between two steps of the page. A call that waits,
  for a page to load or a promise to settle, leaves a condition that the goroutine looks at after
  each step; it never blocks the goroutine.

## Calls

| Call | Does |
| --- | --- |
| `Goto`, `Reload`, `Back`, `Forward` | Navigate, then wait for `commit`, `domcontentloaded`, `load` (the default) or `networkidle`: no request of the page in flight for 500 ms, counted at the gate. A WebSocket counts during its handshake; an open EventSource keeps counting, so a page that streams never goes idle. They return the document's final URL, status and headers. |
| `Evaluate` | Runs a function, called with an argument passed as JSON, or a script, whose value it takes, as Playwright's `evaluate` takes them. A promise is awaited; the result comes back as JSON, and what the script throws as a `*js.Thrown` with its message and stack. |
| `Title`, `URL` | The document's title, as `document.title` gives it, and its URL. |
| `Snapshot` | The accessibility tree as text: a line per node that matters, with its role, name, states and a ref (`e12`) that names the element to the calls that act on one, its text after a colon and a link's URL under it. Elements with no role of their own stand aside for what they hold, unless they can be focused, are named or show the pointer. |
| `Text` | `innerText` of the document, or of the element a ref names. |
| `Screenshot` | The viewport as a PNG. |
| `OnConsole`, `OnError`, `OnDialog` | Handlers for console messages, errors the page does not catch, and `alert`, `confirm` and `prompt`. With no dialog handler each dialog is dismissed, as Chrome dismisses them with no one to answer. Handlers run on the page's goroutine, which waits for them, so they must not call the page's methods. |

## The accessibility tree and refs

`page/ax.go` computes each element's role, name and states as Chrome does: the role from the
`role` attribute's first valid token or HTML-AAM's mapping, the name by Accessible Name
Computation 1.2 (`aria-labelledby`, `aria-label`, labels, `alt`, captions, legends, values, the
text as laid out, `title`, `placeholder`), and checked, disabled, expanded, selected, pressed,
level and focused. It leaves out what is not rendered, hidden by `visibility`, `aria-hidden` or
`inert`, inside a closed `details`, or presentational. `TestAX` compares each element of the
pages in `page/testdata/ax` with Chrome 143's tree from CDP's `Accessibility.getFullAXTree`.

A ref names an element of the document the snapshot was taken of. Refs come from a counter that
only grows, an element keeps its ref from one snapshot to the next, and a call on a ref whose
element left the document, or whose page went to another, fails with `ErrStaleRef`.

## Navigation hook

`ContextOptions.Navigation` is asked before each navigation to another document, whatever starts
it: `Goto`, a link, a form, `location`, history, a `<meta>` refresh or a `Refresh` header. It is
asked again before each redirect of the document. A navigation it refuses leaves the page where
it was, with its session history, and the call that started it returns the hook's error.

## Timeouts and hangs

Navigation calls are bounded by `NavigationTimeout` and the others by `ActionTimeout` (30 s
each by default), and every call by its context. `Evaluate` is bounded only by its context, and
ending the context stops the script if it is running (warp's `RunContext`). A script of the
page's own is bounded by the script timeout.

A page whose goroutine takes no step for the script timeout plus 10 s after a call's context
ends is dead: that call and every later one fail with `ErrHung`. Its goroutine is left as it is,
since Go code stuck in a loop cannot be stopped, and it keeps its memory. A child process, the
other way to run pages, does not have this problem.
