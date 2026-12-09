# Assembly

The hot loops (pixel blending, rasterization, image decoding, text scanning) are hand-written Go
assembly for amd64 and arm64 in package `kern`, with no JIT and no generated assembly. Everything
else is Go.

## Rules

1. **Bounded work per call.** Go cannot preempt assembly, so a long call holds up every
   stop-the-world pause. Exported kernels split their work into chunks (4096 elements, 64 KiB for
   scans) and loop in Go between calls.
2. **Leaf functions only.** `NOSPLIT`, no frame, never calling Go.
3. **No Go pointers written.** Kernels write page memory or plain byte slices.
4. **Parallel across goroutines, not inside a call.** Paint splits the canvas into 32-row bands
   handed to a pool of workers; each band's kernel calls are short, so the collector keeps
   running. A framebuffer larger than the caches is painted band by band in a per-worker buffer
   that stays in cache and is streamed out with `kern.Stream`, whose stores bypass the cache
   (`MOVNTDQ`, `STNP`).
5. **A pure-Go reference for every kernel.** The reference defines the exact result, down to the
   order of floating-point additions. It is the fallback on other architectures, and fuzz tests
   hold each assembly version to it byte for byte.

## Exactness

A kernel gives the same bytes on every architecture and on every CPU feature level, because the
pixels have to match Chrome's. Kernels work in integers or in a fixed floating-point order, round
where Chrome rounds (in Skia's blitters, libjpeg-turbo's IDCT and color conversion, libwebp's
upsampling), and say in their comments which. Where a wider instruction set helps
(AVX2 for `Fill`, SSE4.1 for `ColorMatrix`), the kernel checks for it at init through
`golang.org/x/sys/cpu`, and the tests run every path.

## Adding a kernel

- Write the Go reference first, with its doc comment stating exactly what it computes.
- Add the amd64 and arm64 versions behind it, chunked as above, and a `Fuzz` test comparing each
  with the reference. Keep the corpus entries fuzzing finds under `kern/testdata/fuzz`.
- Add a benchmark against the reference, and show the numbers in the change's description.
- Other architectures run the reference, through the `_other.go` files.
