# Rendering

How the stages of [architecture.md](architecture.md)'s pipeline are built. The package
documentation of each stage has the details; this page has the decisions that hold across them.

## Parsing

`html` is the HTML standard's parsing algorithm written from the spec: the whole tokenizer state
machine and tree construction with every insertion mode, foster parenting, the adoption agency,
templates, foreign content and fragment parsing. Its working state (open elements, active
formatting elements, token buffers) lives in the scratch arena.

Ordinary markup takes a fast path (`html/fast.go`): while the tokenizer is in the data state and
the tree builder in body, a cell or between table rows, one loop builds the DOM straight from the
bytes for the common tags that need no scope search, reconstruction or adoption. Anything else
falls back to the full algorithm at that token. `TestFastPath` and `FuzzFastPath` check that both
build the same tree.

## Styles

- `css` tokenizes and parses style sheets into records in page memory: rules, declarations as
  token ranges, selectors as right-to-left records, layers and conditions. `Finish` buckets the
  rules by their subject's id, else a class, else an attribute name, else the tag, else universal,
  so an element is matched only against rules it could meet.
- `style` walks the tree once. For each element it gathers the rules of its buckets, rejects
  those whose ancestor ids, classes and tags miss a counting Bloom filter of the current
  ancestors, matches the rest and cascades them: the user-agent sheet (`style/ua.go`, CSS text
  from the HTML standard's Rendering section, compiled once per process), presentational
  attributes, then author rules by layer, specificity, scope proximity and order, `style=""`, and
  the important declarations in reverse.
- A computed style is an interned, fixed-size, pointer-free record; properties few elements set
  sit in a separately interned `Ext` record, so the record the cascade copies and hashes stays
  small. Siblings with the same name and attributes share a style unless a positional selector
  matched.
- Lengths that cannot be resolved until layout (a `calc()` mixing a percentage with a length,
  `calc-size()`) are kept as small programs that layout runs against the containing block.

## Layout

`layout` turns the styled tree into a display list in the frame arena: positioned rectangles,
glyph runs, images, borders, clips, effects and layers, in tree order, with the runs to paint in
paint order (stacking contexts, as CSS 2.1 Appendix E orders them). Each formatting context is its
own file (`flow.go`, `inline.go`, `float.go`, `flex.go`, `grid.go`, `table.go`, `multicol.go`,
`position.go`, `math*.go`, `svg*.go`, ...). Layout rounds where Chrome rounds: sizes and line
heights in the 64ths of a pixel Blink keeps them in, glyph advances as HarfBuzz and Skia give
them.

Each box also keeps where layout put it, unrounded, for the scripts that measure it
(`getBoundingClientRect`, `getClientRects`, `offsetLeft` and the rest, `elementFromPoint`), as
Chrome reports its LayoutUnits. A float, inline block, or positioned, flex or table box is laid
out at the origin and moved into place by whole pixels, its glyphs and boxes by the fraction
left; a line's text boxes stand on its exact baseline while its glyphs are drawn from the
rounded one. Table rows and row groups have boxes that take no hits, as Chrome hit tests them
only through their cells. A text node has a client rect for each line, in the order its lines
are laid out, along it as long as its text in 64ths rounded up. Still measured differently from
Chrome: boxes in vertical writing modes, moved by whole pixels, and the offsets of inline boxes
in them; the third and later columns of a multi-column box, a 64th off; table columns narrowed
below their auto columns' minimum, or fixed columns widened with no auto ones, which share their
room in floats rather than in 64ths; and `ch` at fractional font sizes, a 64th off.

## Fonts

- The built-in faces are the fonts Chrome on Linux draws the generic families in (Liberation,
  DejaVu and Noto), with Noto Sans Arabic and Noto Sans Math, so that text is as wide and lines as
  tall as Chrome's. Characters a face lacks fall back as Chrome on Linux's fontconfig picks.
  Each is decompressed the first time text or a font-relative length needs it: most pages draw
  in two or three of them.
- Web fonts are fetched as Blink fetches them: once text laid out in their family needs them.
  The process-wide `font.Cache` parses each file once, deduplicated by content, up to 256 faces
  and 256 MB of font data.
- The font parser treats every file as hostile: tables are bounds-checked when parsed, outlines
  capped in size and recursion, and `FuzzParse` keeps it honest.
- Glyphs are hinted and rasterized as Chrome draws them: TrueType bytecode and the autohinter as
  Fontations runs them, coverage as Skia accumulates it, and the text gamma Skia applies.
- `font-variant-caps` turns on a face's own capitals features (`smcp`, `c2sc` and the rest), as
  Noto Sans has them. A face without them, as Liberation and DejaVu are, gets small caps made up
  as Blink makes them: the letters that change when uppercased are drawn as capitals at 0.7 the
  font size rounded to a whole pixel, and for `all-small-caps` everything else is drawn at that
  size too.
- The other font-variant longhands and `font-feature-settings` turn a face's features on and
  off as Blink asks HarfBuzz to: `font-variant-numeric` its figures, fractions, ordinals and
  slashed zero, `font-variant-position` its own superscripts and subscripts (none are made up),
  `font-variant-east-asian` its east asian forms, `historical-forms` its `hist`, and
  `font-variant-ligatures` its discretionary and historical ligatures unless letters are spaced.
  `font-feature-settings` goes after the variants but before the position, and a value above 1
  picks that alternate. `font-variant-emoji` gives emoji with no variation selector one, as
  Blink does: `text` VS15, `emoji` VS16 (so the emoji font draws digits, `#` and `*`), and
  `unicode` VS16 to those drawn as emoji by default and VS15 to the rest.
- Emoji fall back as Blink segments and falls back for them: a sequence drawn as emoji (one
  drawn so by default, a skin tone, flag, keycap, tag or ZWJ sequence, or a character followed
  by VS16) tries the family's fonts, then the emoji font (`Options.EmojiFont`, else the
  system's: Noto Color Emoji on Linux, Apple Color Emoji on macOS, Segoe UI Emoji on Windows,
  its file mapped read-only when first needed rather than copied), then the system's other
  fonts; one followed by VS15 tries text
  fonts first. A font without color glyphs lacks a sequence that asks for emoji, and one with
  them a sequence that asks for text, unless its format 14 cmap has the sequence. A cluster no
  font has is drawn in the first font. The shaper keeps each sequence one cluster, so a line
  breaks around it, never inside, and the caret steps over it.
- Color bitmap glyphs (CBLC and CBDT, or Apple's sbix PNGs) are drawn from the strike
  Fontations picks, scaled from it as Skia scales it (mip level, then bilinear at each subpixel
  step), as premultiplied pixels the text color's alpha fades but does not tint; shadows draw
  their alpha.
- A font with Apple's `morx` table and no GSUB, as Apple Color Emoji is, substitutes through its
  noncontextual, contextual and ligature subtables, as HarfBuzz runs them in GSUB's place: that
  forms Apple Color Emoji's flags, skin tones and ZWJ sequences.
- COLR version 0 glyphs are drawn as their layers' unhinted outlines, scaled from font units,
  each filled by Skia's rasterizer in its palette color over the ones before, at the whole
  pixel the glyph's subpixel position falls in (Chrome draws them at no subpixel offset).
- COLR version 1 glyphs, variable ones too, are painted as Skia paints them through Fontations:
  bounded by the glyph's clip box, else by the clips its graph sets, on a canvas scaled from
  font units, with antialiased clips, layers composited in their blend modes, and linear,
  radial, two-point conical and sweep gradients evaluated as Skia's raster pipeline evaluates
  them, the version 1 paints taking precedence over version 0 layers of the same glyph.
- A COLR layer or gradient stop in palette entry 0xFFFF takes the text color. The palette is
  the one `font-palette` picks for a web font, as Blink resolves it: `light` and `dark` the
  first palette CPAL marks for that background alone, a dashed identifier the last
  `@font-palette-values` rule of that name for the family the face was picked from (its
  base palette, then its override colors in range), palette-mix() the two palettes' colors
  mixed entry by entry. System fonts keep their first palette, as in Chrome.

## Images

Decoders in `imgdec` write premultiplied RGBA straight into page memory, with one repeated column
and row so bilinear sampling never reads past the edge; their working state lives in the scratch
arena, and the output is rolled back on error. Images over 16384 px a side, or over the pixels the
page allows, are not decoded, and no panic escapes `Decode`. An animated GIF, APNG or WebP image is
decoded as its first frame, which canvases and image bitmaps draw; once layout draws it, its frames
are drawn one after another on a record of its own as the page's clock moves while some of it shows
in the viewport, not clipped away, in the page's document or an about:blank frame's, each from the
file when it is due, so that only the frame shown and, for a frame disposed of to the previous one,
the canvas before it are held, and the commands drawing it paint again. An SVG image is parsed into
a document of its own, styled by its own sheets alone, and drawn as vectors at whatever size its
box ends up (at most 64 per page).

## Paint

`paint` cuts the frame into 32-row bands painted in parallel, every pixel through the `kern`
kernels. Paths are filled by `scan`, per 256-pixel tile as Chrome rasterizes a layer on the CPU,
so antialiased edges cover the same pixels. A live page repaints only the bands whose display
commands changed, and keeps the coverage masks and transformed layers it can reuse between frames.
