# Principles

These are the rules every change to avrid follows. They are why the code looks the way it
does; a change that breaks one is not accepted however well it works on the page it was made
for.

## Chrome is the reference

avrid aims to behave as Chrome does, down to the pixel. The web platform specifications are
the starting point. Where they leave something open (layout details, font rasterization, event
timing, error messages, serializations, limits), or where Chrome departs from them, avrid does
what **Chrome 143 on desktop** does. Pages built and tested against Chrome then work in avrid
unchanged.

- **Verified, not assumed.** Every behaviour a test checks is checked against what Chrome 143
  gives for the same page: the same pixels, the same metrics, the same strings, the same
  events in the same order ([testing.md](testing.md)).
- **Read the source.** When Chrome's behaviour is not obvious from the outside, read
  Chromium's source (Blink, Skia, HarfBuzz, Fontations, V8's messages) rather than guessing,
  and cite the file or function the behaviour comes from in a comment.
- **Cite the spec.** Code that implements a specification names the algorithm or section it
  follows.

## Fixes are generic

avrid has no code for particular sites. A site that misbehaves reveals a web-platform feature
that is missing or wrong, and that is what gets fixed, for every page that uses it.

- No checks on host names, URLs, script contents or framework names.
- No shims that make one site's code take a different path.
- A real site is a good way to find a gap. The fix comes with a small test page that shows the
  same behaviour, checked against Chrome.

## Measure

Claims about speed and memory are measurements, not estimates. Before and after numbers come
from the same machine under the same load, with the comparison against Chrome where one makes
sense (for memory, Chrome's renderer and GPU processes together). A change made for
performance shows its numbers in its description.

The Go collector is not tuned to make a number better: `GOGC` and `GOMEMLIMIT` settings are for
tests and measurements. Memory and GC time come down by allocating less.

## Pure Go

avrid is Go and Go assembly, with no cgo. Operating system interfaces are reached through
system calls, through sockets (X11 and Wayland) or by loading the system's libraries at run
time without cgo ([goffi](https://github.com/go-webgpu/goffi)). The JavaScript engine is
[warp](https://github.com/samyfodil/warp) and WebAssembly runs on
[wazy](https://github.com/samyfodil/wazy), both pure Go as well.

## A page lives in its own memory

A page's document, styles, layout and pixels live in one linear memory of its own, addressed
by 32-bit offsets and holding no Go pointers, the way a WebAssembly memory does
([page-memory.md](page-memory.md)). Rendering a page takes the same small amount of Go heap
whatever its size. Running out of a page's memory fails that page, not the process.

## Content is hostile

Every parser and decoder takes untrusted input: lengths and offsets are checked before they
are used, recursion and sizes are bounded, and no panic escapes a decoder. Parsers and
decoders have fuzz tests, and a crashing input found by fuzzing is kept as a regression case
under the package's `testdata/fuzz`.

## Hand-written assembly, never a generator

The hot loops are hand-written Go assembly for amd64 and arm64, each with a pure-Go reference
that defines its exact result. There is no JIT and no code generator for assembly. The rules
that keep assembly from blocking Go's scheduler and collector are in
[assembly.md](assembly.md).

## Engine fixes go to the engine

A JavaScript engine bug is fixed in warp, and a WebAssembly bug in wazy, not worked around in
avrid. avrid then moves to the fixed version.
