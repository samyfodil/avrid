# Automation

avrid is a headless engine first: a program drives its pages, as Playwright drives Chrome's. The
window in `host/cmd/avrid` is there to review what it renders, and drives its page through the same
calls ([In a window](#in-a-window)).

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
- A **page** is a `Tab` with no window and no chrome, so no key is the browser's own. It runs on
  its own goroutine, as a tab in a window does, and is focused and shown, so its timers,
  animation frames and rendering run as they would on screen.
- Every method of a browser, context or page is safe for concurrent use. A call is a closure
  sent to the page's goroutine, which runs it between two steps of the page. A call that waits,
  for a page to load or a promise to settle, leaves a condition that the goroutine looks at after
  each step; it never blocks the goroutine.

## Calls

| Call | Does |
| --- | --- |
| `Goto`, `Reload`, `Back`, `Forward` | Navigate, then wait for `commit`, `domcontentloaded`, `load` (the default) or `networkidle`: no request of the page in flight for 500 ms, counted at the gate. A WebSocket counts during its handshake; an open EventSource keeps counting, so a page that streams never goes idle. They return the document's final URL, status and headers. |
| `Evaluate` | Runs a function, called with an argument passed as JSON, or a script, whose value it takes, as Playwright's `evaluate` takes them. A promise is awaited; the result comes back as JSON, that of the value Playwright's `evaluate` gives: a window, a document and a node are `"ref: <Window>"`, `"ref: <Document>"` and `"ref: <Node>"`, an object is its own enumerable properties, its getters run and a `toJSON` method of its own `{}`, an error is its name, a date and a URL their strings, and a typed array an object of its indices. Of what JSON cannot hold, a reference back to an object the value is in is `null` and a `BigInt` its number. What the script throws comes back as a `*js.Thrown` with its message and stack. The script runs with a user gesture, as under Playwright: its window and those it is in have the user's activation. |
| `Title`, `URL` | The document's title, as `document.title` gives it, and its URL. |
| `Content`, `SetContent` | The document's markup, its doctype then its root element's, as Playwright's `content` gives it; and HTML put in the document in place of what it holds, as `document.open`, `write` and `close` put it, the document keeping its URL, its window and the window's globals, then waiting as `Goto` does. `TestDocumentOpenChrome` checks both, and scripts opening, writing and closing a loaded document, against Chrome 143 through Playwright 1.58. |
| `Snapshot` | The accessibility tree as text: a line per node that matters, with its role, name, states and a ref (`e12`) that names the element to the calls that act on one, its text after a colon and a link's URL under it. Elements with no role of their own stand aside for what they hold, unless they can be focused, are named or show the pointer. |
| `Text` | `innerText` of the document, or of the element a ref names. |
| `Click`, `DblClick`, `Hover`, `Fill`, `Press`, `SelectOption`, `Check`, `Uncheck`, `ScrollIntoView`, `SetInputFiles`, `DropFiles`, `Drop` | Act on the element a ref names once it is ready, as described under [Actions](#actions). |
| `OnFileChooser`, `ExpectFileChooser` | Take the file pickers a page opens, as described under [Files](#files). |
| `OnPopup`, `ExpectPopup`, `Opener`, `OnClose`, `IsClosed`; `Pages`, `OnPage`, `ExpectPage` (on a `Context`) | Popups: a page a script opens, by `window.open` or a link or form whose target is `_blank` or a name no window has, is a new page of the context, told of once it shows its first page, as Playwright's `popup` and `page` events are. The popup and its opener post each other messages, find each other by name, set each other's `location` and close each other; `_blank` links and forms, `noopener` and `noreferrer` give it no `opener`, as in Chrome, though `Opener` still names the page that opened it. A window closes by script only if a script opened it. Each page runs on its own goroutine, so a popup's window is to its opener what a window of another origin is, even of the same origin: no synchronous access to its document. `TestPopupChrome` checks this against Chrome. |
| `OnDownload`, `ExpectDownload` | Downloads: a link with a `download` attribute to its own origin or to a `blob:` or `data:` URL, and a navigation answered with an attachment or with a type Chrome does not show, give a `Download` and leave the page as it was; `Goto` to one fails with `ErrDownloadStarting`, as Playwright's goto does. `SuggestedFilename` is Chrome's name for it, from `Content-Disposition`, the attribute or the URL. A download is told of as its response starts; `Path`, `SaveAs` and `Failure` wait for it to end, and `Cancel` stops one under way, which then fails with `ErrDownloadCanceled` ("canceled"). `Path` and `SaveAs` write the file, held in memory until then, to a directory of the context that is removed when the context closes. `ContextOptions.RefuseDownloads` makes downloads fail. A link's download is the download manager's: no route sees it and no network event tells of it. A navigation that becomes a download is a request the routes see, whose response is told of and which then fails with `net::ERR_ABORTED`. `TestDownloadChrome`, `TestDownloadCancelChrome` and `TestDownloadRequestsChrome` check this against Chrome. |
| `Clock` (on a `Context` or a `Page`) | The pages' time, as described under [Clock](#clock). |
| `Mouse`, `Keyboard` | The page's mouse and keyboard, for input at a point or to what has focus, as described under [Input](#input). |
| `AddInitScript` | Adds a script run first in each document the page, or each page of a `Context`, loads from then on, as described under [Init scripts](#init-scripts). |
| `Cookies`, `AddCookies`, `ClearCookies`, `StorageState` (on a `Context`) | The context's cookies and localStorage, as described under [Cookies and storage state](#cookies-and-storage-state). |
| `Clipboard`, `SetClipboard` (on a `Context`) | What the clipboard its pages share holds, as `ClipboardItem`s of a type and data each, and what to have it hold alone, the first of each type, as another program copying would: what the pages then paste and read. |
| `Route`, `Unroute`, `UnrouteAll`, `SetExtraHTTPHeaders`, `OnRequest`, `OnResponse`, `OnRequestFinished`, `OnRequestFailed` (on a `Page` or a `Context`), `ExpectRequest`, `ExpectResponse` | Routes, extra headers and request events, as described under [Network](#network). |
| `Locator`, `GetByRole`, `GetByText`, `GetByLabel`, `GetByPlaceholder`, `GetByAltText`, `GetByTitle`, `GetByTestID` | Make a `*Locator`, which finds elements anew each time it is used, as described under [Locators](#locators). |
| `WaitForSelector` | Waits until the first element a selector finds is visible or attached, or until there is none or the first is hidden, as Playwright's `waitForSelector` does. |
| `WaitForFunction` | Calls a function at each animation frame of the page until what it gives is truthy, and returns that, settled, as JSON; a script that is not a function is evaluated anew each time. It starts again in each document the page goes to, and what it throws ends it. |
| `WaitForURL` | Waits until the page is at a URL a `URLPattern` matches, by a navigation of its document or within it, and has loaded as far as `WaitUntil` says. |
| `MainFrame`, `Frame`, `FrameLocator`, `Frames` | Address the page's frames, as described under [Frames](#frames). |
| `Screenshot` | The viewport, the full page or a clip of either, or with a `Locator` an element, as a PNG or a JPEG, as described under [Screenshots](#screenshots). |
| `OnConsole`, `OnError`, `OnDialog` | Handlers for console messages, errors the page does not catch, and `alert`, `confirm`, `prompt` and `beforeunload` dialogs. With no dialog handler each dialog is dismissed, as Chrome dismisses them with no one to answer, except that a `beforeunload` one is accepted so that the page goes where it was sent. Handlers run on the page's goroutine, which waits for them, so they must not call the page's methods. |

## The accessibility tree and refs

`page/ax.go` computes each element's role, name and states as Chrome does: the role from the
`role` attribute's first valid token or HTML-AAM's mapping, the name by Accessible Name
Computation 1.2 (`aria-labelledby`, `aria-label`, labels, `alt`, captions, legends, values, the
text as laid out, `title`, `placeholder`), and checked, disabled, expanded, selected, pressed,
level and focused. The role and ARIA values a custom element's `ElementInternals` set count where
the element has no such attribute of its own, and form-associated custom elements are named by
their labels. It leaves out what is not rendered, hidden by `visibility`, `aria-hidden` or
`inert`, inside a closed `details`, or presentational. `TestAX` compares each element of the
pages in `page/testdata/ax` with Chrome 143's tree from CDP's `Accessibility.getFullAXTree`.

A ref names an element of the document the snapshot was taken of, or of a frame in it: the
snapshot takes in, under each iframe, the tree of the document it shows from a URL, as
Playwright MCP's does. Refs come from a counter that only grows, an element keeps its ref from
one snapshot to the next, and a call on a ref whose element left the document, or whose page or
frame went to another, fails with `ErrStaleRef`.

## Actions

An action waits for its element as Playwright's actionability checks have it, checking again
after each step of the page, and fails once its timeout passes, naming what it was waiting for
("the element is not visible", "`<div id="cover">` intercepts pointer events").

| Action | Waits until the element is | Then |
| --- | --- | --- |
| `Click`, `DblClick`, `Check`, `Uncheck` | visible, stable, enabled, and not covered at the point to click | moves the mouse there and presses and releases the button, as many times as the click count says, 2 for `DblClick`. `Check` and `Uncheck` click only to change the state, and fail if the click leaves it as it was. |
| `Hover` | visible, stable, not covered | moves the mouse there. |
| `Fill` | visible, enabled, editable | focuses the field, selects all of it and commits the value as an input method commits text (`beforeinput`, then `input`), or for an empty value presses Delete. A date, time, color or range input it sets the value of, then fires `input` and `change`, as Playwright does. Editable content it selects, then focuses, as Playwright does, and edits as described under [Editing](#editing). |
| `SelectOption` | visible, enabled, with an option of each value or label | selects those options as a user's choice does: `input` and `change` fire if that changed the selection. |
| `SetInputFiles` | (no checks) | gives a file input files, as described under [Files](#files). |
| `DropFiles`, `Drop` | visible, stable, not covered | drags files, or data, in from outside the page and drops them there, as described under [Files](#files). |
| `Press` | (no checks) | focuses the element, then presses the key with the modifiers held: `Enter`, `a`, `KeyA`, `Control+A`, `Shift+ArrowLeft`, `ControlOrMeta+C`. A `Locator`'s `PressSequentially` types text there instead, as `Keyboard.Type` does. |
| `ScrollIntoView` | stable | scrolls it into view if it is not all in view. |

The point to act at is the center of the element's first box, or of as much of it as shows,
scrolled into view first. Scrolling an element into view, for an action, `scrollIntoView` or a
URL's fragment, brings in its box grown by its `scroll-margin`, and into what each box around it
and the viewport show less their `scroll-padding`, the root element's for the viewport, as Chrome
does; only vertically (`TestScrollMarginChrome`). Stable means the same box across a frame; enabled means not disabled
natively or by `aria-disabled`; editable means not read-only. Mouse and key input goes through
the tab as a user's input does, so a key that scrolls the page scrolls it and the page sees
user activation.

`ClickOptions` and `HoverOptions` are Playwright's: the button, the click count, a delay to hold
the button and wait between clicks, modifiers pressed around the click as keys (Alt, Control,
Meta, Shift, in that order, then released in the same order), a position from the corner of the
element's padding box, `Force` to skip the waits and the check that nothing covers the point, and
`Trial` to wait and scroll but not click. A `Locator` has `Focus` and `Blur` too.

An action that starts a navigation returns once the navigation commits, so the snapshot after a
click on a link is of the new document.

`Fill`, `SelectOption` and `SetInputFiles` on an element in a label that is not a control itself,
the label too, act on the label's control, as Playwright's do.

## Files

`SetInputFiles` gives a file input files as Playwright's `setInputFiles` does. An `InputFile`
with a `Path` is read from there, named by its base name, typed by its extension and dated by
its modification time, and the input fires trusted `input` and `change` if those are not the files
it has, `cancel` if they are, as Chrome does for a file picked. One given whole, by `Name`,
`MimeType` and `Buffer`, is dated `LastModified` or now, and the input takes it as a script would,
firing `input` and `change` that are not trusted, even for the same files. No files clear the
input. An input without `multiple` takes one file. On a text input avrid fails where Playwright
sets nothing and says nothing.

An input with `webkitdirectory` takes a folder, given alone by its `Path`, as Playwright's does, and
refuses files; others refuse folders. It gets the files under the folder as Chrome 143 lists them
for a folder picked (`FileSelectHelper` over `net::DirectoryLister`): a folder's files in the order
the system reads them, then those of the folder found last of the ones not yet listed, a folder
listed once, and without links or what is in a linked folder, as `FileChooserImpl`'s
`RemoveSymlinks` drops them. Each has its path from the folder's parent as its `webkitRelativePath`
(`top/sub/a.txt`), which a form or `FormData` sends as its file name, and which `structuredClone`
keeps. The same folder again fires `cancel`. A picker for such an input asks for a folder, titled
"Select Folder to Upload"; Chrome's prompt to confirm the upload is not shown.

A page asks for files when the user clicks a file input or its label. With `OnFileChooser` set,
or while `ExpectFileChooser` waits, the page shows no picker: the handler gets a `FileChooser`
whose `Element` is the input's ref, which `aria-ref=` locators find, whose `IsMultiple` says
whether it takes more than one file, and whose `SetFiles` gives it files as `SetInputFiles` does.
Without one a picker closes at once, as headless Chrome's does: the input fires `cancel` and
keeps its files, as Chrome does with its `FilePickerEventsFix`, which Chrome 143 does not have
yet; Chrome 143 clears them, firing `input` and `change`. In a window, `Options.Picker`, or the
window where it shows dialogs, as a `host.Window` does, shows the program's own picker instead, and a file the user picks fires `input` and `change` even if
the input had it. A script `Evaluate` runs has the user's activation, as under Playwright, so its
click on a file input, or `showPicker` on one, opens a picker; `showPicker` on a date or color
input or a select makes Chrome's checks and shows nothing, as headless Chrome shows nothing, and a
page's own script without the user's activation is refused it. `TestUploadChrome` and
`TestEvaluateGestureChrome` check all of this against Chrome 143 through Playwright 1.58, in process
and in a child process.

`DropFiles` drags files onto an element from outside the page, as a user dragging them in from
another program does, and drops them there: `dragenter` and `dragover`, then `dragover` and
`drop` where the page takes them, by canceling `dragover`, or a file input does. A file input
takes them as files picked for it, firing trusted `input` and `change`, or `cancel` for the files
it has, unless `drop` is canceled; one that is disabled, or without `multiple` for more than one
file, gets `dragleave` in place of `drop`, and `accept` keeps no file out. Content that does not
take them gets no `drop`. The `InputFile`s are those of `SetInputFiles`. `TestDropFilesChrome`
checks this against Chrome 143 with files its DevTools protocol drags in.

`Drop` drags data in the same way, with or without files: `DragItem`s of `text/plain`,
`text/uri-list` and `text/html`, which the page's `dataTransfer` lists in that order before
`Files`, as Chrome does. A text field, or content the page edits, that the drop is not canceled
on takes the text where it is dropped, as `insertFromDrop`.

A drag the page starts that the mouse takes out of the viewport leaves the page, as it leaves
Chrome's window for another program: the element under the mouse gets `dragleave`, and the
drag goes to `ContextOptions.Drag`, a `Dragger` whose `StartDrag` gets its `text/plain`,
`text/uri-list` and `text/html` data, the paths of its files and its `effectAllowed`, and
returns the effect the drop had. The source then gets `dragend` with that `dropEffect`, or
`none` if `StartDrag` failed. Without a `Dragger` the drag stays in the page, unless the tab's
window takes it, as a `host.Window` does: it hands it to the window system.

## Input

`Mouse` and `Keyboard` are Playwright's `page.mouse` and `page.keyboard`. The mouse is where
the last call or action left it, at first the viewport's corner, its points CSS px in the
viewport: `Move` (in `Steps` moves), `Down`, `Up`, `Click`, `DblClick` and `Wheel`. The keyboard's
keys go to what has focus, and the modifiers it holds are held for the mouse's events and for
actions: `Down` (a key held again repeats), `Up`, `Press`, `Type`, which presses the key of each
character on a US keyboard and inserts the others as an input method would, `"\n"` and `"\r"`
pressing Enter, and `InsertText`, which fires `beforeinput` and `input` and no key events.

The page then does what Chrome does with that input:

- Presses count as Chrome counts them, the count in the `detail` of `mousedown`, `mouseup`,
  `click` and `auxclick`. A click ends the press it is of, so a second button released while the
  first was held makes no click. `dblclick` follows the second click of the main button.
- A press of the right button fires `contextmenu` after `mousedown`; a press of any button
  focuses what it is on.
- A double click in a text field selects the word there, a triple click all of it, and `select`
  fires once the button is released, or as a key changes the selection (`Shift+ArrowLeft`,
  `Control+A`).
- `wheel` goes to the element at the mouse, with `deltaX`, `deltaY` and the legacy
  `wheelDelta`s; it can be canceled only if a listener on its path is not passive, which
  listeners on the window, document, `html` and `body` are unless they say otherwise, and a
  canceled one does not scroll. Otherwise it scrolls the innermost box it can, then the page,
  but goes no further than a box it scrolls whose `overscroll-behavior` along its axis is
  `contain` or `none` (`TestOverscrollBehaviorChrome`).
- A scroll the keys ask for eases over 150ms, as Chrome's does; the wheel scrolls at once, as
  Chrome's Input domain has it. Each scroll ends with `scrollend` once it is still, after its
  `scroll` events, at the document for the viewport and at a box for its own, and none for one
  that goes nowhere (`TestScrollEndChrome`). The scroll and `scrollend` events of scrolls in one
  frame fire in the order the scrolls came (`TestScrollEventOrderChrome`).
- A script's scroll with `behavior: 'smooth'`, or `auto` where `scroll-behavior` is `smooth` (the
  root element's for the viewport, not the body's), glides from the next frame along Chrome's
  desktop curve, over √distance/60 s up to 1.5 s; so do `scrollIntoView` and fragment scrolls.
  Another smooth scroll starts again from where it is, one to the same place changes nothing, and
  an instant scroll, the wheel or the keys stop it. An unknown `behavior` or `scrollIntoView`
  alignment scrolls nothing (`TestSmoothScrollChrome`).
- Key events carry Chrome's `keyCode`, `charCode`, `which` and `location`, and `repeat` for a key
  pressed again while held.
- The arrows, `PageUp`, `PageDown`, `Home`, `End` and Space scroll unless the `keydown` (for Space
  the `keypress`) is canceled: the first box around the focused element, or around the node last
  clicked if nothing has focus, that can move, then the frame's viewport, then the page's, a line
  40px and a page 87.5% of what scrolls. Shift and Meta keep them from scrolling, and Control
  all but `Home` and `End`; Alt turns the arrows up and down into pages, as Chrome maps keys
  that the operating system does not take first. Text fields keep the keys that move their caret,
  a field of one line letting the page have `PageUp` and `PageDown`; editable content keeps them
  all, a `select` too, a radio button its arrows, a range all but Space, and what Space clicks
  keeps Space (`TestKeyScrollChrome`, `TestKeyScrollFramesChrome`).
- A list box (a `select` multiple, unless of size 1, or of a size over 1) takes the arrows,
  `PageUp`, `PageDown`, `Home` and `End` as Blink's `ListBoxSelectType` does: they move where its
  selection ends and select the options from its anchor there, alone, with Shift keeping the
  anchor, in a `select` multiple with Control moving without selecting, Control with Space
  toggling that option and ringing it while the selection is not contiguous. Letters typed
  within a second of each other select the next option whose label starts with them, a letter
  typed over and over the next option starting with it, and Enter clicks its form's default
  button. A press on an option selects it so, dragging on from it selects on, and a press on
  the list box, its scroll bar too, focuses it and shows its focus ring. It fires `input` and
  `change` when the options selected change, at the key or the release, and scrolls to show
  where its selection ends, as it does a task after a script selects an option
  (`TestListBoxKeysChrome`, `TestListBoxMouseChrome`, `TestListBoxDragChrome`,
  `TestListBoxRingChrome`, `TestListBoxTypeChrome`, `TestListBoxEnterChrome`,
  `TestListBoxScriptChrome`).

In a window the viewer counts presses as Chrome does: the same button within 500 ms and 2 px of
the last press, up to 3. Words in a text field are runs of letters, digits and underscores with
an apostrophe or full stop between two of them and a comma between digits; Chrome's ICU word
breaks differ for some scripts. A double click outside a text field selects nothing yet, as the
page has no document selection. The wheel scrolls an inner scroller by whole pixels; Chrome
keeps fractions.

`TestInputChrome` drives `browser/testdata/input/input.html` through clicks of each kind and
option, the mouse and the keyboard, and checks each event the page receives and its state after
each step against Chrome 143 sent the same input by Playwright 1.58. `TestClickOptions` checks
`Trial` and `Force`.

## Editing

Content a `contenteditable` attribute makes editable, and all of a document whose `designMode`
is `on`, is edited at the document's selection as Chrome edits it, from keys, `Fill`,
`InsertText` and `document.execCommand`:

- Text goes in at the caret in place of what is selected. Backspace and Delete delete the
  character before or after it, and at the edge of a line or a paragraph join it to the one
  before or after. Enter ends the paragraph: it splits its block, or puts the rest of a line of
  the host's own in a `<div>`, and at a paragraph's start puts an empty one before it.
  Shift+Enter puts a `<br>`. A host that is `plaintext-only` takes line breaks as `"\n"` text
  of their own, and keeps white space whatever its style says, as Chrome makes `white-space`
  `pre-wrap` there, or `pre` where it does not wrap. An empty block keeps a `<br>`, which the
  next text takes the place of.
- A block is what its `display` makes one, block-level or a table's part, as in Chrome: a
  `<span>` with `display: block` splits on Enter, and a `<div>` with `display: inline` or
  `contents` is split as inline content is. What is not rendered, `display: none`, the caret
  steps over and a delete next to it takes with what it deletes; an element that is not
  editable, `contenteditable="false"`, it steps over whole and a delete takes whole.
- In design mode the body is the editing host, which edits' events go to. Content in a frame
  with no `src` is edited as the page's is: its window's `focus()`, or focusing an element in
  it, gives it the keys, with the frame's `<iframe>` the page's `activeElement`, and its
  window's focus puts the caret at the start of a body that is editable; undo and redo take
  its steps in the page's one history, as Chrome's do.
- Where white-space collapses spaces, those at a text's ends, and every other one of a run, are
  no-break spaces, as Chrome rebalances them after each edit.
- Each edit fires a trusted, cancelable `beforeinput`, then `input`, at the host, the microtasks
  an edit queues, as a MutationObserver's records, running after each listener, of Chrome's
  input types: `insertText`, `insertParagraph`, `insertLineBreak`, `deleteContentBackward`,
  `deleteContentForward`. Text with line breaks makes a paragraph of each line, `input` firing
  for each line and each paragraph between.
- Control+A selects all of the host. ArrowLeft and ArrowRight move the caret a character, over
  an image or another atom, a line's or a block's edge in one step, to the place Chrome's
  positions take: after an atom rather than at the start of the text after it, at the end of
  the text before an inline element's rather than at its start. An inline block with a size
  and nothing in it has a place of its own, inside it, apart from those before and after it,
  where the caret stops, the line's ends take it and what is typed goes in; Delete before it
  or Backspace in it removes it, and Backspace after it or Delete in it does nothing, as in
  Chrome. Home and End move it to the
  ends of the line layout has it on, End at a wrap to the end of the line before it, past its
  spaces. ArrowUp and ArrowDown move it to the line above or below, the nearest place to the x
  the first of them started from, before an atom there, and past the first or last line to the
  host's start or end. With Shift they
  extend the selection, whose start then moves on and end back past what does not show, as
  Chrome adjusts them. None of the keys that scroll the page scrolls it while a host has focus.
- A press of the mouse puts the caret where layout has it, in any content, as Chrome does: in the
  text under the point, between the characters nearest it, or else on the line the point is on,
  or the start of the line below it, or the end of the line above, before or after the atom
  nearest the point as it is on the atom's left or right half, and before or after a block
  whose editability differs from what it is in. The caret goes at the end of the text before
  that place, if nothing shows between them, as Chrome's positions do; with Shift, the
  selection's focus goes there. `document.caretPositionFromPoint` and `caretRangeFromPoint`
  answer from layout the same way.
- Focusing a host puts the caret at its start unless the selection is in it, and a script that
  puts the selection in a host focuses it. An empty host is a line tall, its baseline the
  font's in the middle of that line, and the margins above it collapse with those below it,
  as Chrome lays it out.
- The document's selection is painted as Chrome paints it: each text fragment's highlight, in
  Chrome's #3367d1 and the line box tall, is filled before its text, from where the caret goes
  before its first selected character to after its last, in whole pixels; its selected glyphs are
  white, and a fragment selected whole is drawn white without a clip. A line's end is highlighted
  a space wide where the selection goes on past it to more that shows: a `<br>`, the space a line
  wraps at, or the end of a block. A collapsed selection in the focused host draws the caret,
  1 px wide, as high as its font, in `caret-color`, after the host's lines, centered on its place
  but at the start of a line, and after the last word of a wrapped line when a move left it there;
  beside an atom, as high as the line, at the atom's left edge before it and inside its right
  edge after it; in an empty host, in the middle of its line, at its start past the indent, or
  in its middle or at its end as `text-align` has it. Chrome composites the caret, a text
  field's too, and draws grayscale the text it then paints in a layer over it: in a chunk of
  paint, a box with a layer of its own or what an overflow clip holds being one apart, that
  reaches the caret or such a layer, as a focus ring does, or that such a layer takes in without
  growing too sparse, unless the text is on an opaque background there; the rest stays LCD
  antialiased on the page. avrid splits chunks at those boxes and clips only, where Chrome also
  splits them at other changes of transform, clip or effect.
- `execCommand` does `insertText`, `delete`, `forwardDelete`, `insertParagraph`,
  `insertLineBreak` and `selectAll`, in the host the selection is in or in the focused text
  field, firing `input` but not `beforeinput`. `queryCommandSupported` and
  `queryCommandEnabled` answer as Chrome does.
- Edits are undone as Chrome undoes them. Text fields and hosts share the document's history
  of steps, up to 1000: each edit is one, but typing goes on in the step it started until the
  selection is set, by the user or a script, even where it was, focus moves, or another step
  comes, text and line breaks joining any typing and Backspace or Delete only a run of the
  same. Control+Z undoes the last step, and Control+Shift+Z or Control+Y redoes the last
  undone, wherever focus is, firing a cancelable `beforeinput`, then `input`, of input type
  `historyUndo` or `historyRedo` at the
  field or host the step was in; `execCommand('undo')` and `redo` do the same, firing `input`
  alone. Undoing puts back the nodes, text and attributes the step changed, the same nodes in
  place, and the selection before it, focusing its field or host; redoing makes them again with
  the selection after. A command that fires `input` makes a step even where it changes nothing,
  and a new step forgets those undone. `queryCommandEnabled('undo')` and `redo` say whether
  there is a step.
- While a text field holds the selection, from taking focus, from a script setting its selection
  while it has focus, or from `select()`, which focuses it, `getSelection()` is a caret before
  the field, of type `Caret` or `Range` and the text of the field's selection, until the
  document's selection moves, as in Chrome.
- The selection fires Chrome's events. `selectionchange` fires at the document, or at a text
  field holding the selection or whose own selection changed, as a task once for all the
  changes until it runs: a script's, the user's, or an edit of the text the selection is in, but
  not a node joining or leaving the tree, which moves the selection without one. `selectstart`
  fires where the user starts to select: at the text or element a mouse press is on outside a
  text field, at the caret for Shift with a key that moves it, and at the host, the body or the
  field for Control+A and `selectAll`; canceling it leaves the selection as it was. A script
  setting a text field's selection fires `select` with the next frame, and Control+A in a
  field fires it at once. A mouse press over a text field, and `caretRangeFromPoint` there,
  put the caret before the field, and beside one, before or after it.
- The mouse selects outside text fields as in Chrome:
  - A press puts the caret where it is, after the first of a run of spaces that collapse.
  - A drag moves the selection's focus with the mouse.
  - A double click selects the word there, as `Intl.Segmenter` breaks words, without the space
    after it. A triple click selects the paragraph, with the line break that ends it.
  - A drag after a double or triple click goes on by words or paragraphs. A click with Shift
    extends the selection by the granularity that made it.
  - A selection that starts in an editing host stays in it and focuses it. One that starts
    outside a host does not go into one.
  - A press on a link, on an image, even in editable content, on a control other than a text
    field, or on content that `user-select: none` keeps from being selected starts no
    selection. A selection's ends pass
    over such content, and its text is not painted as selected.
  - A press inside a range leaves the range as it is. Dragging from there drags the selection,
    with its markup and text, and releasing where it was pressed clears it, or in editable
    content puts the caret there. A dragged link carries its markup as well as its address.
- A drop on editable content or a text field is Chrome's. Unless `dragover` or `drop` is
  canceled, it fires `textInput`, then for a move `beforeinput` and `input` `deleteByDrag`
  where the selection was, then `beforeinput` and `input` `insertFromDrop` where it lands.
  Dragging the selection of the focused content or text field moves it, unless Control is
  held; any other drag copies. What goes in, then selected, is the drag's markup, else a link
  to its URL, else its text; a text field or a `plaintext-only` host takes only text. Text
  copied into rich content gets the spaces around it that Chrome's smart replace adds. A drop
  is one step of the history, its move and what went in, between fields and hosts alike.
  Undoing it fires `beforeinput` where the selection was before it, if that was a field or a
  host, and none if it was other content, then `input` there and where it went in, and puts
  that selection back; redoing selects what went in.
- A text field that has focus while the document's selection is elsewhere, as a script or
  undoing a drop from other content leaves it, reads its selection as 0 to 0 and takes nothing
  typed, as in Chrome, until its selection is set or it is focused again. It then shows neither
  caret nor highlight, and the document's selection is painted.
- A dragged image carries the address of the link it is in or its own, its markup and its
  file. The file reaches the page's `dragstart`, `drag` and `dragend` but not what it is
  dropped on, as in Chrome driven by Playwright, whose drags carry no file data. A script
  cannot read the file of an image from another origin loaded without `crossorigin`.
- Formatting is Chrome's. `bold`, `italic`, `underline`, `strikethrough`, `subscript` and
  `superscript` wrap the selected text in `<b>`, `<i>`, `<u>`, `<strike>`, `<sub>` and `<sup>`,
  or with `styleWithCSS` in a `<span>` with a style attribute, merged with the same element
  beside it; where all of the selected text has the style they take it off, splitting the
  element at the selection's ends and giving the style to the rest of what it held.
  `foreColor`, `fontName` and `fontSize` make `<font>` attributes (`fontSize` takes 1 to 7, or
  a number added to or taken from 3), `backColor` and `hiliteColor` a `background-color`.
  At a caret a style is what the next text typed takes, until the caret moves. `createLink`,
  `unlink` and `removeFormat` add and take away links and styles; `insertImage` and
  `insertHorizontalRule` put content at the caret, and `insertHTML` puts markup in place of
  the selection as Chrome's paste does: out of the inline styles around the caret, splitting
  them, its first line joining the line the caret is on and its last the rest of that line,
  where lists, tables, quotes and rules stay whole, its style sheets and scripts left out and
  its comments kept where Chrome keeps them;
  `formatBlock`, `insertOrderedList`, `insertUnorderedList`, `indent`, `outdent` and the
  `justify` commands work on the paragraphs the selection is in, as blocks of one line and
  lines of the rest, a table cell holding its own as the host does. The list commands and
  `outdent` take paragraphs out of lists one at a time as Chrome does: an item of a list in a
  list leaves as an item of its own beside it, and the selection comes back by where it was in
  the text; `formatBlock` puts a list item in a list of its own in the block. `transpose`, `unselect`, `useCSS` and `defaultParagraphSeparator` do as
  Chrome does. Each fires Chrome's input event, or none where Chrome fires none, and
  Control+B, Control+I and Control+U fire `beforeinput` and `input` for bold, italic and
  underline, but nothing in a `plaintext-only` host. `queryCommandState`, `queryCommandValue`
  and `queryCommandIndeterm` answer from computed style, or the style set at the caret.
- Copy, cut and paste are Chrome's, from Control+C, X and V, Control+Insert, Shift+Delete and
  Shift+Insert, Control+Shift+V pasting only text, and from `execCommand('copy')` and `cut` while
  the user's activation lasts (`paste` returns false). `copy`, `cut` and `paste` fire at the
  focused field or the selection with a `clipboardData` that a copy listener may fill and cancel
  to put that on the clipboard; then cut and paste fire `beforeinput` and `input`
  (`deleteByCut`, `insertFromPaste`), each its own undo step. Copying puts the selection's text
  on the clipboard as Chrome's text iterator takes it: a line break before and after each block,
  two after a paragraph, each text field's value on a line of its own, an image's alt text,
  text before `text-transform`, and none of what `user-select: none` keeps from being selected.
  `getSelection().toString()` gives the text the same way, but transformed, without the fields,
  the images or the unselectable text left out. From content, copying also puts the markup with
  the style it shows in; pasting into
  content puts that markup, its style where it changes nothing left out, else an image, else the
  text, its lines paragraphs as Chrome makes them, its tabs in spans that keep them, as it is
  where white space keeps line breaks, and with the style of where it goes as Chrome matches
  it: after styled elements the caret is at the end of, in elements that give the text their
  style, a run that starts with a tab in a span of the white space there, and in the middle of
  bold or colored text, the caret left at its end as Chrome leaves it. A text field takes the
  text with its line breaks as it takes them, no more than its `maxlength` lets in. The pages
  of a context share one clipboard, which `navigator.clipboard` and `ClipboardItem` read and
  write as Chrome's do: text, markup, PNG and SVG images and `web ` types, in Chrome's order,
  read only with the `clipboard-read` permission. The context's `Clipboard` and `SetClipboard`
  read and set it from Go.

Differences from Chrome:

- A double click selects a word as `Intl.Segmenter` breaks words, so in Chinese or Japanese it
  selects one character, where Chrome's dictionary finds the word.
- Control+B, Control+I and Control+U, the keys that undo and redo and those of the clipboard
  are Linux's and Windows' keys, which macOS's Command+B and the rest are not.
- `insertHTML` drops the comments of markup with blocks in it, which Chrome keeps, and those
  that end markup going into the middle of a block's line, where Chrome splits the block and
  reports failure. A block that goes into a link goes out of it, where Chrome makes it an
  inline block in a link of its own inside the link, and the caret after text that markup came
  down to in a table cell is after it, where Chrome's is in the text before it.
- Plain text pasted where white space is `nowrap` keeps `white-space` whole in the style
  attributes it gets, where Chrome writes `white-space-collapse`; lines of it pasted into bold
  text leave one line break where Chrome leaves two, and a tab pasted into the middle of a span
  that colors text goes in other elements than Chrome's.
- The records a MutationObserver gets of an edit and of its undo are of avrid's own changes,
  one node at a time, not of the steps Chrome makes an edit of and undoes in reverse: Chrome
  splits text by putting the text before the split in a node of its own, and goes through
  spans and placeholders it takes away again, so its records differ in number and order.
- A frame with no `src` is not laid out, so in it a mouse press puts no caret, ArrowUp,
  ArrowDown, Home and End do not move it, its selection is not painted, text is taken to show
  where white space does not collapse it away, and an element focused in it keeps focus when
  it is hidden.
- Chrome paints the glyphs of a text that are not selected whole, before the selection's
  translucent highlight, which they then show through; avrid clips them out of the highlight's
  whole pixels, so a glyph reaching across a fractional edge can differ in that column. The caret
  does not blink, and the selection keeps its colors when the window loses focus, where Chrome
  greys it.

`TestEditChrome`, `TestEditSpacesChrome`, `TestEditPlainChrome` and `TestEditCommandsChrome` check
the events, content, selection and focus after each step against Chrome 143 driven by
Playwright 1.58, in process and in a child process. `TestCaretChrome` checks the client rects
of ranges in text, `caretPositionFromPoint` and `caretRangeFromPoint` over a grid of points, and
where clicks put the caret, `TestEditLinesChrome` the selection after each move by lines, and
`TestImageCaretChrome` and `TestInlineBlockCaretChrome` the moves, clicks and edits around
images and inline blocks, the same way.
`TestSelectionPaintChrome` checks selections and carets pixel for pixel against Chrome's
screenshots with the caret shown, but for the columns of fractional edges.

## Init scripts

`AddInitScript` on a `Page` or a `Context` adds a script that runs first in each document the
page loads from then on, as Playwright's `addInitScript` does: as the window is made, before any
of the document's scripts, while it is empty and loading, in the order the scripts were added,
the context's first. They run in frames too, about:blank ones as they are made, and in each
frame made later in the current document, but not again in the current document. One that
throws is reported to `OnError` and the others still run. The script runs as a classic script;
for a function, its source must call it. `TestInitScripts` checks all of that against Chrome.

## Cookies and storage state

A `Context`'s `Cookies`, `AddCookies` and `ClearCookies` are Playwright's `cookies`,
`addCookies` and `clearCookies`, with its `Cookie` and its checks: a cookie to add needs a URL,
or a domain and a path; a domain without a leading dot is for that host alone; `expires` is in
seconds since the Unix epoch, -1 for a session cookie. Cookies are listed as Chrome lists them,
the longest paths first, then the oldest, and one with no `SameSite` reads as `Lax`. A cookie
Chrome would not keep, such as one with `SameSite` `None` that is not `Secure`, is dropped
without an error, as Chrome drops it. Expiry is capped at 400 days, as Chrome caps it.

`StorageState` is the context's cookies and the localStorage of each origin that has any, in
Playwright's JSON shape, so `encoding/json` saves it and loads it, and a Playwright file loads.
`ContextOptions.StorageState` starts a context with one. `TestCookiesChrome` checks all of that
against Chrome 143 through Playwright 1.58.

With `StorageStateOptions.IndexedDB`, as with Playwright's `indexedDB` option, the state also has
each origin's IndexedDB databases, and the origins that have only those: each store's key path,
generator and indexes, and its records in key order. A key or value that holds only plain objects,
arrays, strings, numbers, booleans and null is kept as JSON, and any other in the serialization
Playwright's `evaluate` uses, so dates, `BigInt`s, typed arrays, `undefined`, `NaN` and shared or
cyclic references come back, while what that serialization does not know, such as a `Map`, an
`ArrayBuffer` or a `DataView`, comes back as an empty object. Playwright's quirks are kept: a plain
value that is falsy, such as `0` or `""`, is left out, and comes back as `undefined`; a falsy key
is left out too, so restoring its record gives it a generated key in a store with a key generator,
and in one without fails, failing `NewContext`, as Playwright's restore does. The
databases are read and made by a script in an empty page of the origin, as Playwright reads and
makes them, through the same IndexedDB the context's pages use. `TestIndexedDBStateChrome` checks
the state, what a context started from it reads back, and a context started from the file
Playwright wrote from Chrome, against Chrome 143 through Playwright 1.58.

## Clock

`Context.Clock`, which `Page.Clock` is too, is Playwright's clock, on the runtime's own clock
rather than on timers a script fakes. Until a call installs it, pages read the system's time.
`Install` has their `Date` read its time, from the time given or now, running on with the
system's. `PauseAt` moves it on to a time, the timers due before then firing once each, and pauses
it: from then on it moves only as the program moves it, and the timers of scripts
(`setTimeout`, `setInterval`, `requestIdleCallback`) and animation frames wait, while the rest of
the page, its network, messages, promises and its own tasks, runs on. `RunFor` moves it on, firing
the timers due on the way in order and an animation frame at each 16 ms; `FastForward` moves it
on with the timers due meanwhile firing once each; `Resume` has it run on with the system's again;
`SetSystemTime` sets the time `Date` reads, firing nothing; `SetFixedTime` has `Date` read one time
as timers keep firing. A call before `Install` installs it at the system's time, so `PauseAt`
cannot go back. A document a page loads, a new page and a frame, `about:blank` too, start from the
context's clock, as Playwright's clock replays its calls in each. `performance.now` and event
times follow it, standing still while it is paused. Workers keep the system's time, as under
Playwright, and so does the document's timeline, which CSS animations and transitions and the
animations of scripts run on: they play on while the clock is paused and stand while a program
moves it, as in Chrome under Playwright.

The `Date` scripts see is a function of avrid's, as Playwright's is a function of its own, but
named `Date`, and `new` with a subclass makes an instance of the subclass, which Playwright's does
not. `Intl.DateTimeFormat`'s `format` and `formatToParts` format the clock's time when given none.
Playwright's clock puts an object of its own in place of `performance`, whose `now` counts from the
clock's install, whose `timeOrigin` is the clock's time then, whose entries are empty and whose
`mark` and `measure` do nothing, and has an event's `timeStamp` read the time when it is first read;
avrid keeps the page's `performance`, its `now` and entries counting from the document's start,
and stamps an event when it is made. `TestClockChrome` checks each call against Playwright 1.58's
clock in Chrome 143, in process and in a child process, `TestClockFrames` the frames and
`TestClockAnimationsChrome` the animations.

## Network

Every request a page makes passes the request gate, which is where a page's and its context's
routes, extra headers and request events sit, so documents, subresources, `fetch`,
`XMLHttpRequest` and `EventSource` all take them. Each is Playwright's:

- `Route` has a handler answer the requests whose URL matches a `URLPattern`. Routes added last
  come first, a page's before its context's. The handler calls `Abort` with one of Playwright's
  error codes, `Fulfill` with a status, headers and a body (a 3xx with a `Location` redirects as
  a server's would), `Continue` with a changed URL, method, headers or body, or `Fallback` to hand
  the request, changed, to the route before. A redirect is not routed. A handler that returns
  without answering falls back, where Playwright's would leave the request waiting. The handler
  runs on the goroutine fetching the request, which for a synchronous `XMLHttpRequest` is the
  page's own, so it should not call the page's methods.
- `Route.Fetch` sends the route's request, changed as `Continue` would change it, and gives back
  the response, whatever its status, without answering the route, as `route.fetch` does. It goes
  with the context's cookies and takes those the response sets, follows redirects, and is not
  seen by the page, its request events or CORS. `Fulfill` with `FulfillOptions.Response` answers
  with that response, its status, headers and body each kept where the options do not set them.
  `TestRouteFetchChrome` checks this against Chrome 143 through Playwright 1.58.
- `SetExtraHTTPHeaders` adds headers to each request, a page's over its context's.
- `OnRequest`, `OnResponse`, `OnRequestFinished` and `OnRequestFailed` are told of each request,
  each redirect it follows, each response, a redirect's too, and how each ends, in order, on a
  goroutine of their own, so a slow handler holds up no request. A response with an error status
  finishes, as in Chrome. `Request` gives `ResourceType`, `IsNavigation` and `RedirectedFrom`, and
  a `Response` the request and its body. `ExpectRequest` and `ExpectResponse` run an action and
  wait for the first request or response whose URL matches, as `waitForRequest` and
  `waitForResponse` do.
- A request that fails as Chrome would name it fails with a `NetError`: `net::ERR_FAILED` for an
  aborted route, `net::ERR_NAME_NOT_RESOLVED`, `net::ERR_CONNECTION_REFUSED` and so on.
- `ContextOptions.HTTPCredentials` answer a server's Basic challenge once, then go unasked to
  the URLs of the same directory, as Chrome caches them. With an `Origin` that is not the
  server's, the request fails with `net::ERR_INVALID_AUTH_CREDENTIALS`, as under Playwright.
  Without credentials avrid shows the 401's page, where Chrome under Playwright fails a document
  with that error and leaves a `fetch` waiting.
- `ContextOptions.Permissions` gives the pages permissions beyond those Chrome gives unasked, as
  Playwright's `permissions` does: `clipboard-read` lets their scripts read the clipboard, and
  `navigator.permissions` and `Notification.permission` answer `granted` for each;
  `notifications` lets them show notifications without asking.
- `ContextOptions.Notifier` shows the pages' notifications and their service workers', and
  answers their `requestPermission`, as `Options.Notifier` does, in a child process too. A page
  a worker opens with `clients.openWindow`, or a click on a notification whose page is gone,
  comes to `OnPage` and `ExpectPage` with no opener. Without one,
  notifications of a page `NewWindowPage` shows go to its window where it shows the system's,
  and else show nowhere, firing their events as headless Chrome's do; a permission asked for is
  denied.
- `ContextOptions.Proxy` sends the context's requests through an HTTP or SOCKS5 proxy, loopback
  addresses too, as Playwright has Chrome do, but for the hosts its `Bypass` rules name. A proxy
  that asks for credentials in a 407 gets them, and from then on unasked; without them the
  request fails with `net::ERR_INVALID_AUTH_CREDENTIALS`. The `CONNECT` of an https tunnel sends
  them unasked; a WebSocket's answers the 407, where Chrome under Playwright fails the socket.

`Request.Header` holds the headers the page set and the extra headers, not the ones the network
adds itself (`User-Agent`, `Accept`, `Referer`, client hints) that Playwright's `headers()` also
lists. `TestRoutingChrome` checks all of the above against Chrome 143 through Playwright 1.58, in
process and in a child process.

`RouteWebSocket`, on a page or a context, has a handler stand in for the WebSockets a page's
documents open to URLs that match a `URLPattern`, as Playwright's `routeWebSocket` does: the route
added last that matches, a page's before its context's, handles a socket, and no other does. As
under Playwright, whose mock of `WebSocket` is an init script, only the documents loaded while a
route was set up on the page or its context have their sockets routed, by the routes there are
when a socket opens; one no route matches there passes through to the server. Workers' sockets
are not routed. The handler gets a `WebSocketRoute`, the page's side of the socket, with its
`URL`:

- Until the handler calls `ConnectToServer`, the socket is a mock: it opens once the handler
  returns, or as the route first sends it a message, with the first subprotocol the page asked for
  and no extensions, and what the page sends goes to the `OnMessage` handler, if any. A close of
  the page's before it opens goes to the route as any other does.
- `ConnectToServer` opens the socket to the server as the page would have, with its cookies, and
  is the server's side of the route. The page's socket opens with the server's, with its
  subprotocol and extensions, unless the route sent the page a message first. From then each
  side's messages go to the other, and a close at either end closes the other with its code and
  reason, unless an `OnMessage` or `OnClose` handler on that side takes them; a server that
  refuses the handshake fails the page's socket.
- `Send` and `SendText` send to that side, and `Close` closes it with a code and reason, 0 for
  none, which the page sees as code 0, as under Playwright; `OnClose` is told the code the page
  or the server closed with, 0 for none. The page's socket throws on a send once it is closing,
  and its `bufferedAmount` stays 0, as Playwright's mock has them. Once both sides have closed,
  what the route does to them is lost.
- What `OnMessage` and `OnClose` are told of runs one at a time, in order, on a goroutine of the
  socket's, from when the route's handler returns, where Playwright's run while an async handler
  awaits. As the page's document goes away, the socket
  to the server closes with 1001, and both sides' `OnClose` handlers of each socket the document
  routed, closed or not, are told code 0, as Playwright tells them.

`TestRouteWebSocketChrome` checks this against Chrome 143 through Playwright 1.58, in process and
in a child process: mocked sockets, passing through, messages rewritten each way, text and binary,
closes by the page, the server and the route with codes and reasons, the page's as its socket
opens, a refused server, a frame's socket and a worker's, the document going away, and documents
loaded before and after a route was set up. `TestRouteWebSocketLeave` checks that a document going
away with routed sockets still open, mocked, connected or passed through, leaves nothing of them
running.

avrid enforces CORS on a page's http and https requests as Chrome does. While any route is set up
it does as Playwright has Chrome do: a request that needs a preflight is let through without one
reaching the routes or the server, and `Route.Fulfill` of a cross-origin request that carries an
`Origin` adds `Access-Control-Allow-Origin` with that origin and allows credentials, unless the
route sets the header itself. A response CORS blocks fails the request, and the page's console
gets Chrome's lines for it. `TestCORSChrome` checks `fetch`, `XMLHttpRequest`,
`EventSource` and elements' loads, through redirects and with routes, against Chrome 143 through
Playwright 1.58, in process and in a child process. A context's pages share the answers to
preflights, as Chrome's profile does: kept by the origin asking, the URL and the sites of the
top-level document and of the frame asking, for their `Access-Control-Max-Age` (5 seconds without
one, 2 hours at most), none for a URL of 1024 bytes or more, and dropped once one has expired or
does not allow a request; `TestPreflightCacheChrome` checks which requests Chrome 143 asks again.

A context's pages share an HTTP cache, kept in memory as Chrome keeps the one of a Playwright
context: responses to GET requests, by the sites of the top-level document and of the frame that
asked and by URL, 50 MB at most and an eighth of that for one response. A fresh response is used
again, fresh by its `max-age`, its `Expires`, or a tenth of its age when it came since its
`Last-Modified`, and a stale one revalidated if it has an `ETag` or a `Last-Modified`, as Chrome
reckons them; `fetch` takes its cache modes, and a POST, PUT, DELETE or PATCH that succeeds makes
what was kept for its URL go. Back and Forward load the page, and what it asks for until its load
event has fired, from the cache whether fresh or not, and Reload has the page revalidated. While
any route is set up, requests skip what is kept and send `Cache-Control: no-cache` and
`Pragma: no-cache`, and what comes back is kept, as Playwright has Chrome do. `TestHTTPCacheChrome`
checks this against Chrome 143 through Playwright 1.58, in process and in a child process.

A document's base URL is that of its first `<base href>` as the document is now, or its URL:
`baseURI`, the URLs of its links, images, scripts and forms, and what it loads from then on,
`fetch` and `XMLHttpRequest` too, follow a base element put in, changed or taken out, and a URL
`history.pushState` pushes. A base element's `href` resolves against the document's URL as it was
when a base element last changed, which a URL pushed since does not change, and one that resolves
to a `data:` or `javascript:` URL gives the document's URL instead. What the document loaded before
stays as Chrome keeps it: an image until its source is set again, even to what it was, a style
sheet link until its `href` or `rel` changes or it is put in the document again, a style element's
sheet, the rules the CSSOM adds to it too, until its text is set, even to what it was, which makes
a new sheet without those rules, and a style attribute until it, or a declaration with a `url()` in
it, is set again, even to what it was; of a document being parsed, what came before its base
element, and of what one call puts in, as `innerHTML` does, the style attributes and the style
sheets before its base element. An image whose source a script sets, or that it has the parser
make, resolves its URL once the script is done, as in Chrome. A constructed style sheet's rules
resolve against its document's base URL as it was when the sheet was constructed. A `url()` of a
fragment alone stays a reference within the document, whatever the sheet. The same goes for the
document of an about:blank frame, whose base URL changes with base elements of its own.
`TestBaseChrome` checks this against Chrome 143 through Playwright 1.58, in process and in a
child process. Differences from Chrome:

- A `<base href>` that is no URL leaves the document's URL as its base URL, where Chrome's is
  then `about:blank` and relative URLs stay as they are.
- An image resolves its URL in a task after the script that set its source, where Chrome
  resolves it once that script is done: a task run in between that changes the base URL changes
  what it loads.

## Screenshots

`Screenshot` takes what Playwright's `screenshot` takes:

- the viewport, with its scroll bar, which the first layout of a document with a body leaves room
  for, as Chrome's does, and the layouts after it take away or put back as the content fits beside
  it or overflows, so content that overflows only once the bar takes its room keeps it
  (`TestFirstLayoutBarChrome`); and its horizontal bar where the content is wider than it, as
  wide as the boxes and lines laid out reach, moved by their offsets and transforms, but not
  empty ones, those a box clips or fixed ones, and as tall as what they reach down, past what a
  later box's negative margin pulls back and where transforms move or turn them, both bars gone
  where the content would fit without them, as Blink decides (`TestViewportOverflowChrome`). It scrolls across as Chrome's does, by
  scripts, the wheel (turned down with Shift held, but on macOS), the keys, the bar, clicks,
  fragments and `scrollIntoView` (`TestViewportScrollAcrossChrome`). The page's canvas is as wide
  as what it scrolls across, up to half of `MaxMemory`; content past that shows blank. A
  right-to-left viewport (body's direction, or the root's without a body) scrolls across what
  reaches past its left edge instead, `scrollX` from 0 down, `scrollIntoView`'s inline start at
  its right, as a right-to-left scroll container's is, staying as far from where it starts as
  the content reaching left grows or shrinks. Reading `scrollX` or `scrollY` lays the page out
  first, as Blink does;
- with `FullPage`, the whole document, as wide as its `scrollWidth` and as tall as its
  `scrollHeight` measured first, up to `MaxHeight` (16384 px unless set): the page as it shows
  it scrolled where it is, laid out again without its scroll bars, as Chrome lays it out to take
  it, so boxes fixed to the right edge and content as wide as the viewport are 15 px wider than
  the page shows them, its fixed and sticky boxes where the viewport puts them;
- with `Clip`, a part of either, trimmed to it, its size cut to whole px as Playwright cuts it and
  its corner rounded as Chrome rounds it;
- with a `Locator`, the element once it is visible, scrolled into view if it is not, the part of
  the page its box covers, widened to whole px.

A screenshot of the viewport draws a frame first if the page changed since the last one, as
Chrome draws one for it. The caret of a focused text field or editable content is hidden unless
`Caret` is set, as Playwright hides it. A
`JPEG` is encoded at `Quality` (80 unless set) by Go's encoder, so its bytes differ from Chrome's
though the pixels it encodes are the same.

`Mask` covers what its locators find as Playwright's `mask` does: it puts Playwright's glass
pane, a fixed element with a closed shadow root, last in each document that holds some of it,
with a box of `MaskColor` (`#F0F` unless set) at each one's bounding client rect, and takes it
away after. `Style` is put last in each document and its open shadow roots while the shot is
taken. `OmitBackground` takes a PNG with no white under the page, as Playwright has Chrome's
default background made transparent: what the page has no background of its own under is
transparent, and its text grayscale antialiased there, as it is in Chrome; the PNG holds its
colors unpremultiplied as Chrome's encoder rounds them (`TestScreenshotOptionsChrome`). A JPEG
keeps the white. `DisableAnimations` runs Playwright's own steps over what `getAnimations` lists,
CSS animations and transitions with those of scripts: those that end are finished, the others
cancelled while the shot is taken and played again from the start after. A full-page shot shows what boxes fixed in the viewport
draw past its edges, such as a mask's boxes over what is below it or what the page is scrolled
past, as Chrome's shot beyond the viewport does: above and left of it as far as the page is
scrolled.

`TestScreenshotsChrome` checks each kind pixel for pixel against Chrome 143 through Playwright
1.58. Playwright runs headless Chrome with `--hide-scrollbars`; avrid keeps the 15 px scroll
bars of Chrome on Linux, so the test runs Chrome with them shown. They are Fluent's light ones, or
its dark ones on a box whose used `color-scheme` is dark (the root's, for the viewport's), as
`TestDarkScrollBarsChrome` checks, or in the colors `scrollbar-color` gives them, as
`TestScrollbarColorChrome` checks, their thumbs filled as cc fills them, in a bitmap of their own,
in runs, and blended over the track. These differences remain:

- For a full-page shot, Chrome fires `resize` at the page, and leaves its scroll bars hidden
  after it: a shot of the viewport taken next shows none. avrid fires none and shows its bars
  again.
- What fixed boxes that hold a transformed box, a backdrop filter or a rounded clip draw above
  or left of the viewport does not show in a full-page shot.
- A thumb at its least length, 32 pixels long or less, is a level off Chrome's where its round
  ends meet its long sides: Skia fills such a small shape in a mask, as avrid does, but Chrome's
  thumb shows the coverage of a longer one there.

## Locators

A `*Locator` describes how to find elements, as Playwright's locators do, and finds them anew
each time a call uses it, so it outlives the document it was made on. Its actions (`Click`,
`Fill` and the rest of [Actions](#actions)) and the calls that read one element wait until it
finds one; if it finds more, they fail at once with `ErrStrict`, as Playwright's strict mode
has it. `Count`, `All`, `IsVisible`, `IsHidden` and `EvaluateAll` look once, at what it finds
now. `WaitFor` waits until it finds an element attached, visible, none, or none visible.

| Locator | Finds |
| --- | --- |
| `Locator(selector)` | A CSS selector, or Playwright's `text=`, `id=`, `data-testid=`, `nth=`, `visible=`, `aria-ref=` and `xpath=` parts, joined by `>>`; a part that starts with `//` or `..` is XPath. `aria-ref=` finds the element a ref names. CSS and text pierce open shadow roots: elements in tree order, each shadow root's after its host's light tree. XPath does not pierce them; an expression that starts with `/` finds inside the element the parts before found, as in Playwright, and only the elements it selects are found, in document order. |
| `GetByText` | The smallest elements whose text matches: their text nodes' text, but for `script`, `style` and `noscript`, an input button's value, with zero-width spaces and soft hyphens dropped and white space collapsed. `Contains` matches any case, `Exact` the whole text, `Regexp` a Go regular expression. |
| `GetByRole` | Elements of an ARIA role, by Chrome's tree, with `RoleOptions` for the name and the checked, disabled, expanded, pressed and selected states and the level; hidden ones only with `IncludeHidden`. |
| `GetByLabel` | Elements named by `aria-labelledby`, else `aria-label`, else, for form controls, by their `label` elements. |
| `GetByPlaceholder`, `GetByAltText`, `GetByTitle`, `GetByTestID` | Elements by those attributes; the test id attribute is `ContextOptions.TestIDAttribute`, `data-testid` if empty. |
| `Nth`, `First`, `Last`, `Filter` | One of what it finds, or those with or without a text or a descendant another locator finds, or visible or not. |

| Call | Gives |
| --- | --- |
| `Attribute`, `TextContent`, `InnerHTML`, `Text`, `InputValue` | An attribute and whether there is one, `textContent`, `innerHTML`, `innerText`, and the value of an input, text area or select. |
| `IsVisible`, `IsEnabled`, `IsEditable`, `IsChecked` | Playwright's states: a box with some size and `visibility: visible`; not disabled natively or by `aria-disabled`; a field without `readonly`, an element of a role `aria-readonly` applies to without it, or editable content, and enabled; checked. |
| `BoundingBox`, `Focus`, `Evaluate`, `EvaluateAll` | The element's box in the viewport, as CDP's `DOM.getBoxModel` gives it; focus; a function called with the element, or an array of them, then the argument. |

A `URLPattern` is a `Glob`, matched against the whole URL, its fragment too, or a `URLRegexp`,
matched anywhere in it. In a glob `*` matches any run of characters but `/`, `**` any run,
`{a,b}` either, and `\` makes the next character plain; `?` and `[` are plain. The scheme and
host of a glob that is an absolute URL are taken in lower case and its path as at least `/`.
`TestURLPattern` checks globs against Playwright 1.58's answers.

`TestLocators` checks what each locator of `browser/testdata/locators` finds, and in what order,
against what Playwright 1.58 finds in Chrome 143; `TestLocatorRoles` checks the role each
element is found by, and `TestLocatorCalls` each call's answers.

`TestActionsChrome` checks the events a page receives from each action against those Chrome
143 fires for the input Playwright sends it through CDP for the same action. Differences from
Playwright:

- `SelectOption` fires `input` and `change` as Chrome does for a user's choice, only when the
  selection changes, and trusted; Playwright fires them from a script every time.
- `Fill` fires no `select` event, which Playwright's `select()` call fires in Chrome some time
  later.
- `Fill` refuses inputs that take no text (date, color, file and the like), which Playwright
  fills; a gap for later.

An action's point is cut to hundredths of a pixel, as Playwright cuts it. The events it
dispatches have their coordinates as Chrome gives them: a float for the point, whole numbers
for a `MouseEvent` and for a click, `auxclick` or `contextmenu`, fractions for other pointer
events, and the offset from the target's padding edge. `TestEventCoordinates` checks them, and
those of events scripts make, against Chrome's. As in Blink, an inline's offset is from its
containing block, or from the anonymous block its line is in, less its own border, and under a
transform the offset is in the target box's own coordinates. `layerX` and `layerY` are the point
less the corner of the box of the paint layer the target is in: positioned, transformed,
translucent, filtered, contained or isolated boxes and flex or grid items with a z-index make
one, scrolling boxes do not. `TestLayerXYChrome` checks both on clicks against Chrome's.

## Frames

A `*Frame` is a frame of the page, its own document or an iframe's, found anew each time it is
used, as a locator finds its element:

- `MainFrame` is the page's own;
- `Frame(FrameOptions{Name, URL})` is the first frame, in tree order and nested ones after the
  frame they are in, whose name (its iframe's `name`, or else `id`) and URL match;
- `FrameLocator(selector)` and `Locator.ContentFrame` are the frame of the iframe a locator
  finds. For a call on one element that must be one iframe (`ErrStrict` otherwise); `Count` and
  the other calls on all take the first. A locator that finds an element that is not an iframe
  fails.
- `Frames` lists the frames, the page's first, in tree order, with their names, URLs, the frame
  each is in and a `*Frame` for each. Playwright lists them in the order they were made.

A frame has the page's locators and `GetBy` calls, which find inside its document, and every
call on them; `Evaluate`, `WaitForFunction`, `WaitForSelector` and `WaitForURL` run in its
window; `Text`, `Title`, `URL` and `Name` read it; `Owner` is the locator of its iframe. A
page's own locators do not find inside its frames. Actions in a frame scroll it and the iframe
into view, act at the point in the page's viewport, and give the keys to the frame.

What a frame is:

- One shown from a URL has a document and a runtime of its own. A frame of another origin is not
  the page's scripts' to reach, but it is a program's to automate, as in Playwright. A frame's
  window is there as soon as a script asks for it, as in Chrome, its document on its way. Its
  request carries, and its document has as its referrer, the page's URL or origin by the frame's
  `referrerpolicy`, else the page's referrer policy, strict-origin-when-cross-origin if neither
  has one (`TestFrameReferrerChrome`, `TestReferrerPolicyChrome`).
  An iframe left with neither `src` nor `srcdoc` goes to `about:blank`, and its load event follows
  in a task (`TestFrameSrcRemovedChrome`).
- One that shows `about:blank`, as an iframe without a `src` does, has a window in the page's
  runtime, made when a script or a call first reaches it. What scripts write or build in its
  document is laid out and painted as Chrome paints it, in its mode, with its style sheets, at
  the frame's size, and screenshots show it (`TestBlankFramePaintChrome`). Its boxes, client
  rects, offsets, used styles and `innerText` are its layout's, in the frame's viewport;
  `elementFromPoint` hits in it, the mouse's events and actions go to its elements with client
  coordinates in the frame, and the snapshot takes it in under its iframe
  (`TestBlankFrameGeometryChrome`). Its style sheets and images delay its load event and the
  page's (`TestBlankFrameLoadChrome`). The mouse places the caret in it by its layout, which
  paints its caret and selection, and the keys move the caret by its lines
  (`TestBlankFrameClickChrome`, `TestBlankFrameSelectionChrome`). A `<base>` of its own is what
  its URLs and what it loads from then on resolve against (`TestBlankFrameBaseChrome`); without
  one, the page's base URL when the document was made, whatever the page's is after
  (`TestBaseChrome`). Its links and forms navigate the frame, which then shows that document
  though its iframe has no `src` (`TestBlankFrameNavigateChrome`), unless its own
  `<base target>`, not the page's, names another; a form with no action, there or in the page,
  goes to its document's URL (`TestBlankFrameTargetChrome`). What the CSSOM makes of its sheets
  styles it (`TestBlankFrameCSSOMChrome`). Taller than its frame, it scrolls under the frame's
  scroll bar, by `scrollTo` and the wheel, which goes on to the page once it can scroll no further,
  with scroll events at its document (`TestBlankFrameScrollChrome`); `scrollIntoView` scrolls
  the frame, then the page (`TestBlankFrameScrollIntoViewChrome`). Boxes in it that scroll
  their overflow scroll as the page's do, with their scroll bars (`TestBlankFrameBoxScrollChrome`).
  An about:blank frame in its document is one of its window's frames, laid out, painted, hit
  and scrolled through both, as in Chrome (`TestBlankFrameNestedChrome`).
- One that shows its `srcdoc` has a document and a runtime of its own too, at `about:srcdoc`, with
  its page's origin, base URL, cookies and referrer policy, and the page's origin as its
  referrer, or by the frame's `referrerpolicy` its URL or none, as in Chrome; one sandboxed
  without `allow-same-origin` has an opaque origin. Its scripts run, its load event comes before
  the page's, after what it posted before the task its own load event fired in, and a new
  `srcdoc` loads it again, as in Chrome. As with a frame shown from a URL of the page's origin,
  the page's scripts and its own reach each other only with `postMessage`, where Chrome lets
  them reach into each other's documents. `TestSrcdocChrome` checks this against Chrome 143.

`Frame.Goto` sends a frame to a URL as `Goto` sends a page: as the user's navigation, with no
Referer, `Sec-Fetch-Site: none` and `Sec-Fetch-User`, its element keeping its `src`. It waits as
`Goto` does and returns the response its document came from, after redirects, or none for a URL
that differs from the frame's only in a fragment, which stays in its document; the main frame's
is the page's. A frame whose document cannot be fetched shows the page that says so, and its
element has its load event, as in Chrome. `TestFrameGotoChrome` checks this against Playwright
1.58 in Chrome 143. `TestFrames` checks all of this against Playwright 1.58 in Chrome 143.

A page and its frames share one session history, as in Chrome. A frame's navigations after its
first document has loaded make entries of it: links, `location`, a new `src`, forms,
`history.pushState` and fragments, which a new `src` that differs only in its fragment goes to
in the frame's document. `location.replace`, a navigation to the frame's own URL, its first
document and any navigation started before its document's load event has fired take the place
of its entry instead, while one that follows a `location.replace` still on its way makes one,
and a document that navigates its frame before it has loaded gives the frame element no load
event. `history.length` in the page and in each frame counts every entry. `history.back()`,
`forward()` and `go(n)`, from any of the documents, and `Back` and `Forward` go through them
all, taking each document whose entry differs there: within its document, with `popstate` and
`hashchange`, or for a frame whose document has gone, loading the document again from the HTTP
cache with the entries of its own and the states it had, so that its other entries are within
that document again, and its frames at their entries rather than their `src`. Frames are found
again by their paths, unique in the page as Chrome's unique names are: after those of the frames
they are in, their names, unless another frame of the page has the name, else their places among
their documents' iframes, with a number after them if another frame has that path, so that two
frames of one name, or a frame added after an earlier one went, each keep their own entries. A
frame a script makes, by `document.write` too, has a path no other has, as Chrome names a frame
made while a script runs: a page gone back to, whose script makes it again, loads its `src` in it.
A page gone back or forward to from another takes back its entries in the same way, its own and its
frames'. A new entry, from the page or any of its frames, drops those ahead of it, from
`history.length` and from the `navigation.entries()` of the page and of each frame, and from the
entries a frame's document loaded again takes back. A removed frame's entries stay, and going to
them moves through the history without showing anything else, as in Chrome, and `Back` and
`Forward` to them give no `Response`. As Playwright's do, `Back` and `Forward` to an entry only a
frame's navigation made wait for the page to navigate, which it does not, until they time out. A
frame's `navigation.entries()` has, with those of its own document, the frame's entries of its
other documents next to them, up to one of another origin. A frame that shows about:blank makes
no entries with `history.pushState` or fragments. `TestFrameHistoryChrome` checks this against
Playwright 1.58 in Chrome 143.

Each hop of a redirected request has the Referer its referrer policy gives from the one the hop
before carried, its page's URL for the first, to the hop's URL, as in Chrome
(`TestRedirectReferrerChrome`), so a redirect to another origin and back sends the origin; a
redirect's `Referrer-Policy` header sets the policy of the hops after it, which never brings back
what an earlier hop left out; a document's `document.referrer` is then the Referer of its last hop,
by the navigation's own policy again, as in Chrome. A document's referrer policy is the
last one its `Referrer-Policy` header names that Chrome knows, none if a token it does not know has
a character other than a letter or a hyphen, until a `<meta name=referrer>` sets another: as the
parser or a script puts one in the document, or changes its name or content, one token, the legacy
keywords too; taking it out leaves the policy. A srcdoc frame has its parent's. What the document
fetches goes by it, or by the `referrerpolicy` of an image, a script, a style sheet link, a frame
or a link followed, at the top or in a frame; a link's `rel=noreferrer` sends none, and leaves
`document.referrer` empty, where a form's, as in Chrome, does nothing. The preload scanner reads
both. A style sheet's own requests, its imports, fonts and images, have its URL as their referrer,
by the policy its own `Referrer-Policy` header gives it, else the default one. A module a module
script's graph imports, statically or with `import()`, has the URL of the module that imports it as
its referrer, the document for an inline one, and the script's `referrerpolicy`. `fetch` and
`Request` take `referrerPolicy` and `referrer`, with Chrome's errors, and give them back, a
`Request` made from another with options starting them over as Chrome does; `fetch`
takes the document's policy as it is called, and an image a script makes the one it has once the
script is done. A header or `<meta name=referrer>` that sets no policy logs Chrome's error to the
console. `TestReferrerPolicyChrome` checks all of this against Chrome 143 through Playwright 1.58.
The referrer policy of workers, and of what they fetch, is not checked yet.

## Back, forward and reload

avrid has no back/forward cache: `Back` and `Forward` load the page again, as Chrome does under
Playwright, which turns its cache off, and avrid restores what Chrome restores. The page, and
what it asks for until its load event has fired, come from the HTTP cache whether fresh or not.
`history.state` and the navigation API's state come back. The page takes back the entries of
its own around the one gone to, and its frames' entries, so that going on to those stays within
its document, with `popstate`, as Chrome, which keeps the document's sequence number, does
(`TestFrameHistoryChrome`). The scroll position is restored at the first layout that can reach it, or as far as the page goes once it has loaded, unless the user
scrolled first or `history.scrollRestoration` is `manual`. Once the page is parsed, a task gives
its form controls back what they held, kept by form and by each control's name and type as
Chrome keeps them, with no events: not passwords, hidden or file inputs, nor controls
autocomplete is off for, nor those disabled, read-only or changed by the user meanwhile.
Form-associated custom elements get back the value and the state they gave themselves, as Blink
keeps them (a file a script made comes back an empty file of a name Blink misreads), through
`formStateRestoreCallback`: those a definition upgrades as they are, the others with the
controls once the page is parsed. A
reload restores the states and the scroll position but not the form, and has the page
revalidated; the page takes back its entries, as one gone back to does, but its frames load
their `src`, their new documents taking the place of the entries they were at in every step
that had them, as Chrome's steps share a frame's entry. Going back and the user's reload send the entry's referrer again and reckon
Sec-Fetch-Site from the origin of the page that made the entry; a page that reloads itself is
its own referrer. A page `NewPage` makes starts at an `about:blank` that is an entry of its own,
as Playwright's pages do; a window's first page takes its blank one's place. `TestBackChrome` and
`TestBackReferrerChrome` check this against Chrome 143 through Playwright 1.58, in process and in
a child process.

## Navigation hook

`ContextOptions.Navigation` is asked before each navigation to another document, whatever starts
it: `Goto`, a link, a form, `location`, history, a `<meta>` refresh or a `Refresh` header. It is
asked again before each redirect of the document. A navigation it refuses leaves the page where
it was, with its session history, and the call that started it returns the hook's error.

## Leaving a page

Before each navigation to another document the page and its frames get `beforeunload`, and when
the new document commits, or the page closes, `pagehide`, `visibilitychange` and `unload`, in
Chrome's order (`TestUnload`). A page that cancels `beforeunload`, returns a value from
`onbeforeunload` or sets `returnValue` asks to stay; as in Chrome, it gets a dialog only if the
user has acted on it. A dialog declined leaves the page where it is, and the navigation's call
fails with `ErrStayed`.

## In a window

`Context.NewWindowPage(win, WindowOptions)` makes a page that a window shows: its viewport is the
window's size less its chrome's, and its input is the window's. `Page.Run` runs it on the calling
goroutine, which must be the one the window's events come to (the program's main one on macOS
and Windows), until the window or the page closes; its calls wait for `Run` until it starts. A
page closed before `Run` never runs, and `Run` then returns `ErrClosed`. Only a context in this
process has window pages: `NewWindowPage` fails with `ErrWindowInProcess` for one in a child
process.

`WindowOptions.Chrome` is what the page shows above it, as a browser's toolbar ([browser.md](browser.md)).
Its methods run on the page's goroutine, so they act on the page through its calls on goroutines
of their own. Package `viewer` is one: its buttons, address field and keys (Alt+Left and
Alt+Right, Command+[ and Command+] on macOS, the mouse's back and forward buttons, F5 or Ctrl+R,
Ctrl+L, Alt+D or F6, Ctrl+W or Ctrl+Q, with Command for Ctrl on macOS) call `Back`, `Forward`, `Reload`, `Goto` and `Close`, and
`viewer.Open` hands a program the page it shows to drive as any other:

```go
v, _ := viewer.Open(c, viewer.Options{Width: 1280, Height: 800})
go v.Page().Goto(ctx, "https://example.com/", browser.GotoOptions{})
v.Run() // on the main goroutine
```

## In a child process

With `LaunchOptions.Process`, each context runs in a process of its own, for the failures `recover`
cannot catch in process: Go's fatal errors (a stack overflowing, concurrent map writes, running
out of memory) and pages that hang. The API is the same, and the automation tests run both ways
(`TestInChild`).

- The process is the program run again, with a marker in its environment; the program calls
  `browser.Serve()` first thing in `main`, which serves the context if the marker is there and
  otherwise returns at once. `LaunchOptions.Program` and `Args` name another program instead.
- The parent and the child talk HTTP/2 without TLS over a Unix socket in a temporary directory,
  on Linux, macOS and Windows alike, with ConnectRPC: the service is
  `proto/avrid/browser/v1/context.proto`, and `buf generate` writes its Go into `gen/` with
  vtprotobuf's marshaling. Each call of the API is one unary call; one stream carries console
  messages, page errors, dialogs, the questions of the navigation and `Fetch` hooks and what the
  pages and servers of routed WebSockets do out, and the answers back; what a WebSocket's route
  does to it is a unary call. A locator goes to the child as its steps, with its selectors and regular
  expressions as text, which the child parses again.
- The handlers and hooks run in the parent, on goroutines of the parent's. A dialog or a hook's
  question holds the page until it is answered, as in process. Console messages and errors do
  not, but each answer says how many events the child sent before it, and the call returns once
  the parent has handled them: the handlers have seen what a call caused by the time it returns,
  as in process.
- A call carries its context's deadline, and a cancel when its context is canceled, so the page
  in the child sees what it would in process and the errors come back the same: `errors.Is` finds
  `ErrStaleRef`, `ErrStrict`, `ErrStayed`, `ErrHung`, `context.DeadlineExceeded` and the navigation hook's
  own error, and a script's exception is a `*js.Thrown`.
- The parent kills a child whose answer to a call has not come within the page's hang time and
  2 s of the call's context ending, and when its context closes and the child does not end in
  5 s. The calls on a context whose child ended fail with `ErrProcessEnded`, which says how it
  ended and the start and end of what it wrote to stderr; the program and its other contexts
  carry on. A child ends when its parent closes its stdin, or is gone.

## Timeouts and hangs

Navigation calls are bounded by `NavigationTimeout` and the others by `ActionTimeout` (30 s
each by default), and every call by its context. `Evaluate` is bounded only by its context, and
ending the context stops the script if it is running (warp's `RunContext`). A script of the
page's own runs as long as it takes, as in Chrome, unless the context sets a script timeout; a
navigation stops one that keeps the page from it for 500 ms, and closing the page one that keeps
it from ending ([browser.md](browser.md#scripts-that-run-long)).

A call whose context ends while the page is busy in a script fails with the context's error, and
the page lives on: the page's goroutine counts a step at the script's next safe point. A page
whose goroutine takes no step for the script timeout, if one is set, plus 10 s after a call's
context ends is stuck outside its scripts, and dead: that call and every later one fail with
`ErrHung`. Its goroutine is left as it is,
since Go code stuck in a loop cannot be stopped, and it keeps its memory. In a child process the
memory goes with the process when its context closes.
