# Page memory

Each page owns one `pagemem.Memory`: a range of address space reserved up front and committed in
64 KiB pages by `Grow`, the same model as a WebAssembly memory. Everything the page owns lives in
it and is addressed by `uint32` offsets (`Ref`; 0 is null).

## Rules

- **No Go pointers inside.** The Go collector never scans page memory, and assembly can write it
  without write barriers. Records are fixed-size and pointer-free; growable arrays are
  `pagemem.Vec[T]` of such records. Styles, text and nodes are referred to by `Ref`, never by a
  Go pointer or slice kept past the call that made it.
- **The base never moves.** `Grow` commits more of the reservation, so kernels running on other
  goroutines stay valid across a grow.
- **One arena per lifetime.** Data is grouped by how long it lives, each group in an arena that
  takes whole page runs from the memory: the document (nodes, names, text, attributes, decoded
  images), the computed styles, the author style sheet, the frame (the display list), and
  `scratch`, which holds a stage's working state and is reset after the stage (the parser's
  stacks and token buffers, the cascade's matched rules and caches, layout's inline items, paint's
  per-band command index). `Reset` returns an arena's runs; `Trim` gives the physical pages back
  to the OS.
- **The limit is the page's limit.** An allocation past it panics with `pagemem.ErrOutOfMemory`;
  the page's entry points recover it and fail that page only. A live page that ran out of memory
  returns the error from every later `Render`.
- **The page's image is its memory.** `Page.Image()` points at the framebuffer in page memory
  until `Close`; nothing is copied to the Go heap.

## The allocator

- Its bookkeeping lives in the memory: each page run starts with a 16-byte header; arena runs are
  chained through it, and free runs form a sorted, merged free list through it.
- **Only zero what isn't already zero.** Pages untouched since they were committed, or discarded
  by `Trim`, are known to be zero, so `Alloc` skips clearing them; `AllocUninit` skips it for
  memory the caller overwrites (the framebuffer).
- Pages are committed in batches (at least 1 MiB, growing with the page) so a growing page does
  not pay one `mprotect` per refill.

## Recycling

`Close` hands the memory to a small process-wide pool, and the next page reuses it rather than
mapping fresh pages, which the kernel would fault in and zero one 4 KiB page at a time.
`Recycle` keeps the first 32 MiB resident and marks the pages above it, up to the highest one
written since the last recycle, `MADV_FREE`: the OS takes them only under memory pressure, and
until then they are reused with no fault. Recycled pages are treated as dirty, so arenas zero
them as they hand them out. A memory the pool has no room for is unmapped.

## Live pages

A page kept live (`page.Open`) is changed by scripts and input and rendered again. Nodes that
leave the document leave garbage in the document arena, so the page collects it: `Collect`
copies the live document into a spare arena and swaps the two, and Go code that holds nodes
holds them through handles that survive the move. Code that keeps a `Ref` across anything that
may run scripts or collect must go through a handle instead.

The document of an about:blank frame is the page's, in its arena; its view, which the page lays
out again in place of the last one each time it restyles, takes its own arenas and coverage masks
from the page's memory and gives all of them back as it closes. A frame that shows a document of
its own is a page of its own, with its own memory, closed as the frame leaves the document.

## What a page's memory grows with

The canvas, as wide and tall as the page scrolls across, and what the page draws. A transformed
box is drawn onto the canvas where it can be, its rectangles cut to what the clips around it
show; one drawn through a layer has the layer cut to what those clips show of it, and a
transformed box's content makes the page as tall as its matrix puts it, as Chrome's
`scrollHeight` has it. An SVG fill, stroke or hairline painted in a color, over 16384 pixels, is
filled into a mask that the shape gives back once it is painted, and kept in bands of about 16
rows, each cut to the rows and columns it covers: a thin line across a large box takes about what
it covers. In a transformed box its bands wait, empty, for lowering, which fills the shape under
the transform into a mask it gives back the same way and cuts into the bands; drawn in a layer
instead, it is filled there. Painted with a gradient or pattern, or through a clip path or
filter, it still takes a mask as large as its box ([status.md](status.md)).

## The Go heap

Rendering a page without scripts allocates a small, constant amount of Go heap whatever the size
of the page or the number and size of its images; `TestGoHeapIndependentOfPageSize` and
`TestGoHeapIndependentOfImages` hold it to that. A page with scripts also has the JavaScript
engine's heap, which warp keeps in its own arena.

Glyph masks are shared by all pages, so they live in a second linear memory owned by the
process-wide `font.Cache`, with its own scratch arena for the glyph being rasterized. The built-in
fonts' files are decompressed into a third, each the first time a page needs it.
