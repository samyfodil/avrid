# CSS parity

The `css` and `style` packages are checked against a subset of the CSS and MathML
reftests in web-platform-tests, vendored under `testdata/wpt` from
<https://github.com/web-platform-tests/wpt> at commit
`ac78b567f5404b6f2dc0418ea380af3946a47fca` (3-clause BSD, see `testdata/wpt/LICENSE.md`).
The subset is `css/css-cascade`, `css/css-syntax`, `css/css-values`,
`css/css-variables`, `css/selectors`, `css/CSS2/{abspos, floats, floats-clear,
positioning, visufx, zindex}`, the top level and `static-position` of
`css/css-position`, `css/css-sizing/aspect-ratio`, and the `display: flow-root`
tests of `css/css-display`, with
the shared `reference`, `support`, `images` and `fonts/ahem.css` files they use,
and the reftests without scripts of `mathml/presentation-markup` and
`mathml/relations`, with the `fonts/math` fonts they use.

Run them with `go test ./page -run TestWPT -v`. Each test and its references render
at 800x600; a test passes if it matches one of its `match` references pixel for
pixel, within its `<meta name=fuzzy>` allowance, and none of its `mismatch` ones.
`-wpt.out=DIR` writes the test, reference and difference images of failures;
`-wpt.update` rewrites `testdata/wpt/expectations.txt`, keeping reasons.

Tests that depend on layout avrid doesn't do yet (scrolling from
script) are skipped by a pattern match on their source and counted
separately. XHTML tests (`.xht`) go through the HTML parser after their CDATA
markers and `svg:` prefixes are dropped and self-closed non-void tags are
given end tags.

## Results

| Directory | Pass | Fail | Skip |
|---|---|---|---|
| CSS2/abspos | 25 | 3 | 1 (scrolling 1) |
| CSS2/floats | 114 | 9 | 0 |
| CSS2/floats-clear | 202 | 11 | 1 (scrolling 1) |
| CSS2/positioning | 514 | 6 | 0 |
| CSS2/visufx | 50 | 3 | 0 |
| CSS2/zindex | 29 | 2 | 0 |
| css-cascade | 21 | 1 | 0 |
| css-display | 3 | 1 | 0 |
| css-position | 68 | 39 | 9 (scrolling 9) |
| css-position/static-position | 26 | 10 | 0 |
| css-sizing/aspect-ratio | 251 | 18 | 0 |
| css-syntax | 1 | 0 | 0 |
| css-values | 95 | 2 | 0 |
| css-values/calc-size | 19 | 0 | 0 |
| css-variables | 171 | 0 | 0 |
| selectors | 62 | 2 | 0 |
| selectors/invalidation | 0 | 1 | 0 |
| selectors/selectors-4 | 27 | 0 | 0 |
| mathml/presentation-markup/direction | 2 | 0 | 0 |
| mathml/presentation-markup/fractions | 5 | 0 | 0 |
| mathml/presentation-markup/mpadded | 5 | 0 | 0 |
| mathml/presentation-markup/mrow | 6 | 0 | 0 |
| mathml/presentation-markup/operators | 26 | 8 | 0 |
| mathml/presentation-markup/scripts | 30 | 4 | 0 |
| mathml/presentation-markup/spaces | 5 | 0 | 0 |
| mathml/presentation-markup/tables | 7 | 0 | 0 |
| mathml/presentation-markup/tokens | 2 | 1 | 0 |
| mathml/relations/css-styling | 28 | 3 | 0 |
| mathml/relations/css-styling/out-of-flow | 1 | 0 | 0 |
| mathml/relations/css-styling/padding-border-margin | 7 | 0 | 0 |
| mathml/relations/html5-tree | 6 | 4 | 0 |
| mathml/relations/text-and-math | 3 | 0 | 0 |
| **Total** | **1811** | **128** | **11** |

Of the tests that run, 1811 of 1939 pass.

## Failing tests

By reason:

| Reason | Tests |
|---|---|
| changes the page from script, which is not run | 74 |
| Chrome fails it too: avrid renders the test and the reference as Chrome does | 16 |
| a float is not broken across columns, as the box of its height in the reference is | 8 |
| an absolute box in an inline box broken across columns, the inline box split around a block or inside another inline box, is not broken across them as in Chrome | 4 |
| Chrome places the float on the line too, beside the text before it, which the rest of the nowrap text then overlaps | 3 |
| print reftest (paged media) | 3 |
| :visited never matches (no history) | 2 |
| a percentage height inside a min-content width is not carried through aspect-ratio | 2 |
| min-height and max-height: max-content on replaced elements are not supported | 2 |
| overflow: auto never shows scroll bars | 2 |
| the MathML is in an SVG foreignObject, whose content is not drawn | 2 |
| Chrome on Linux fails it too: in Liberation Serif the line it hides fits "&nbsp;FAIL&nbsp; Text" | 1 |
| a frame is not scrolled to its URL's fragment | 1 |
| an absolutely positioned box centered at its static position is sized in its containing block, not in twice the room from the center of its static position rectangle to the nearer edge as in Chrome | 1 |
| min-width and min-height: min-content on a box with aspect-ratio act as auto | 1 |
| needs script (dynamic attribute removal) | 1 |
| the CSS 2.1 reference keeps a table narrower than its caption; CSS Tables 3 and Chrome widen it | 1 |
| the available width of an absolutely positioned box centered at its static position is not adjusted (CSS Align 3) | 1 |
| the built-in fonts have no Arabic glyphs: their wider missing-glyph boxes push a word off the first line | 1 |
| the reference aligns an inline box with vertical-align: top, supported only for atomic inlines | 1 |
| width: min-content is treated as fit-content | 1 |

Each test:

| Test | Reason |
|---|---|
| CSS2/abspos/hypothetical-box-dynamic.html | changes the page from script, which is not run |
| CSS2/abspos/remove-block-between-inline-and-abspos.html | changes the page from script, which is not run |
| CSS2/abspos/static-inside-table-cell.html | changes the page from script, which is not run |
| CSS2/floats-clear/floats-124.xht | the reference aligns an inline box with vertical-align: top, supported only for atomic inlines |
| CSS2/floats-clear/floats-clear-multicol-000.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-001.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-002.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-003.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-balancing-000.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-balancing-001.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-balancing-002.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/floats-clear-multicol-balancing-003.html | a float is not broken across columns, as the box of its height in the reference is |
| CSS2/floats-clear/margin-collapse-166.xht | changes the page from script, which is not run |
| CSS2/floats-clear/remove-block-before-self-collapsing-sibling-with-clearance.html | changes the page from script, which is not run |
| CSS2/floats/adjoining-floats-dynamic.html | changes the page from script, which is not run |
| CSS2/floats/block-in-inline-become-float.html | changes the page from script, which is not run |
| CSS2/floats/float-in-block-in-inline-001.html | changes the page from script, which is not run |
| CSS2/floats/float-nowrap-7.html | Chrome places the float on the line too, beside the text before it, which the rest of the nowrap text then overlaps |
| CSS2/floats/float-nowrap-8.html | Chrome places the float on the line too, beside the text before it, which the rest of the nowrap text then overlaps |
| CSS2/floats/float-nowrap-9.html | Chrome places the float on the line too, beside the text before it, which the rest of the nowrap text then overlaps |
| CSS2/floats/float-paint-relayout.html | changes the page from script, which is not run |
| CSS2/floats/floats-wrap-bfc-006.xht | the CSS 2.1 reference keeps a table narrower than its caption; CSS Tables 3 and Chrome widen it |
| CSS2/floats/remove-block-between-inline-and-float.html | changes the page from script, which is not run |
| CSS2/positioning/abspos-width-change-inline-container-001.html | changes the page from script, which is not run |
| CSS2/positioning/dynamic-top-change-001.xht | changes the page from script, which is not run |
| CSS2/positioning/dynamic-top-change-002.xht | changes the page from script, which is not run |
| CSS2/positioning/dynamic-top-change-003.xht | changes the page from script, which is not run |
| CSS2/positioning/dynamic-top-change-004.xht | changes the page from script, which is not run |
| CSS2/positioning/position-relative-035.xht | Chrome on Linux fails it too: in Liberation Serif the line it hides fits "&nbsp;FAIL&nbsp; Text" |
| CSS2/visufx/clip-001.xht | changes the page from script, which is not run |
| CSS2/visufx/overflow-propagation-001b.html | changes the page from script, which is not run |
| CSS2/visufx/overflow-propagation-001c.html | changes the page from script, which is not run |
| CSS2/zindex/z-index-020.html | changes the page from script, which is not run |
| CSS2/zindex/z-index-dynamic-001.xht | changes the page from script, which is not run |
| css-cascade/all-prop-initial-visited.html | :visited never matches (no history) |
| css-display/display-flow-root-dynamic.html | changes the page from script, which is not run |
| css-position/absolute-pos-box-inside-fixed-pos-box-with-changing-height.html | changes the page from script, which is not run |
| css-position/block-axis-constraint-changes-for-out-of-flow-box.html | changes the page from script, which is not run |
| css-position/change-insets-inside-strict-containment-nested.html | changes the page from script, which is not run |
| css-position/containing-block-change-button.html | changes the page from script, which is not run |
| css-position/hypothetical-dynamic-change-001.html | changes the page from script, which is not run |
| css-position/hypothetical-dynamic-change-002.html | changes the page from script, which is not run |
| css-position/hypothetical-dynamic-change-003.html | changes the page from script, which is not run |
| css-position/invalidate-opacity-negative-z-index.html | changes the page from script, which is not run |
| css-position/position-absolute-center-001.html | the available width of an absolutely positioned box centered at its static position is not adjusted (CSS Align 3) |
| css-position/position-absolute-center-002.html | an absolutely positioned box centered at its static position is sized in its containing block, not in twice the room from the center of its static position rectangle to the nearer edge as in Chrome |
| css-position/position-absolute-dynamic-auto-overflow.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-list-marker.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-relayout-001.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-relayout-002.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-relayout-004.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-relayout-005.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-relayout-006.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-relayout-007.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-flex.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-floats-001.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-floats-002.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-floats-003.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-floats-004.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-inline.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-margin-001.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-margin-002.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position-table-cell.html | changes the page from script, which is not run |
| css-position/position-absolute-dynamic-static-position.html | changes the page from script, which is not run |
| css-position/position-absolute-iframe-print-001.sub.html | print reftest (paged media) |
| css-position/position-absolute-iframe-print-002.sub.html | print reftest (paged media) |
| css-position/position-absolute-in-inline-007b.html | an absolute box in an inline box broken across columns, the inline box split around a block or inside another inline box, is not broken across them as in Chrome |
| css-position/position-absolute-in-inline-008b.html | an absolute box in an inline box broken across columns, the inline box split around a block or inside another inline box, is not broken across them as in Chrome |
| css-position/position-absolute-in-inline-009.html | an absolute box in an inline box broken across columns, the inline box split around a block or inside another inline box, is not broken across them as in Chrome |
| css-position/position-absolute-in-inline-010.html | an absolute box in an inline box broken across columns, the inline box split around a block or inside another inline box, is not broken across them as in Chrome |
| css-position/position-fixed-dynamic-transformed-sibling.html | changes the page from script, which is not run |
| css-position/position-relative-004.html | changes the page from script, which is not run |
| css-position/position-relative-005.html | changes the page from script, which is not run |
| css-position/position-relative-014.html | changes the page from script, which is not run |
| css-position/replaced-object-backdrop.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-htb-ltr.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-htb-rtl.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-slr-ltr.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-slr-rtl.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-srl-ltr.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-srl-rtl.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-vlr-ltr.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-vlr-rtl.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-vrl-ltr.html | changes the page from script, which is not run |
| css-position/static-position/top-layer-box-uses-icb-vrl-rtl.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/block-aspect-ratio-011.html | overflow: auto never shows scroll bars |
| css-sizing/aspect-ratio/block-aspect-ratio-024.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/block-aspect-ratio-028.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/block-aspect-ratio-031.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/flex-aspect-ratio-042.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/flex-aspect-ratio-056.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/grid-aspect-ratio-027.html | width: min-content is treated as fit-content |
| css-sizing/aspect-ratio/grid-aspect-ratio-041.html | a percentage height inside a min-content width is not carried through aspect-ratio |
| css-sizing/aspect-ratio/grid-aspect-ratio-043.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/intrinsic-size-006.html | a percentage height inside a min-content width is not carried through aspect-ratio |
| css-sizing/aspect-ratio/intrinsic-size-008.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/intrinsic-size-010.html | min-width and min-height: min-content on a box with aspect-ratio act as auto |
| css-sizing/aspect-ratio/replaced-element-017.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/replaced-element-022.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/replaced-element-023.html | changes the page from script, which is not run |
| css-sizing/aspect-ratio/replaced-element-047.tentative.html | min-height and max-height: max-content on replaced elements are not supported |
| css-sizing/aspect-ratio/replaced-element-048.tentative.html | min-height and max-height: max-content on replaced elements are not supported |
| css-sizing/aspect-ratio/replaced-element-dynamic-aspect-ratio.html | changes the page from script, which is not run |
| css-values/viewport-page-print.html | print reftest (paged media) |
| css-values/viewport-units-scrollbars-auto-vhw-001.html | overflow: auto never shows scroll bars |
| selectors/first-line-bidi-002.html | the built-in fonts have no Arabic glyphs: their wider missing-glyph boxes push a word off the first line |
| selectors/invalidation/any-link-attribute-removal.html | needs script (dynamic attribute removal) |
| selectors/is-where-visited.html | :visited never matches (no history) |
| mathml/presentation-markup/operators/embellished-op-1-4.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/embellished-op-1-5.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/embellished-op-5-1.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/embellished-op-5-2.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/mo-lspace-rspace-2.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/mo-lspace-rspace.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/op-dict-5.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/operators/op-dict-7.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/scripts/stretchy-mover-2a.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/scripts/stretchy-mover-3.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/scripts/stretchy-munderover-1e.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/scripts/stretchy-munderover-2g.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/presentation-markup/tokens/dynamic-mi-mozilla-409125.xhtml | changes the page from script, which is not run |
| mathml/relations/css-styling/first-line-first-letter-pseudo-elements-002.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/relations/css-styling/first-line-first-letter-pseudo-elements-003.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/relations/css-styling/table-width-3.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/relations/html5-tree/integration-point-1.html | the MathML is in an SVG foreignObject, whose content is not drawn |
| mathml/relations/html5-tree/link-color-001.html | Chrome fails it too: avrid renders the test and the reference as Chrome does |
| mathml/relations/html5-tree/required-extensions-2.html | the MathML is in an SVG foreignObject, whose content is not drawn |
| mathml/relations/html5-tree/unique-identifier-1.html | a frame is not scrolled to its URL's fragment |

## Not supported

- `::first-line` applies its font, color, spacing, decorations, text
  transform and background; an inline element inside keeps the values of
  these it sets itself, even ones relative to the first line's (an `em` font
  size counts from the block's). A `::first-letter` inside an inline element
  inherits that element's values, not the first line's. `::first-letter`
  takes one text node's letter: punctuation in one text node and the letter
  in the next start none.
- `::marker` takes `color`, the font properties, `line-height`, `content`,
  `white-space`, `letter-spacing`, `word-spacing`, `text-transform`,
  `direction` and `unicode-bidi`, as Chrome does; animations and
  `text-combine-upright` are ignored. Its `content` (strings, `counter()`,
  `counters()`, quotes; `counter(list-item)` is the item's number, other
  counters are the CSS counters, and `counters(list-item)` is the innermost
  item only) replaces the marker text; `none` drops the marker. An outside
  marker taller than the first line moves the line down. A
  `list-style-image` (a `url()` image, SVG or not, or a linear or radial
  gradient) is the marker, at its natural size or in a square half the
  marker font's ascent on a side, 7px before the content, or inside 7px
  before the text; it is empty while the image loads and gives way to
  the `list-style-type` marker when it fails. Other image functions are
  valid but draw the `list-style-type` marker. A marker that none of the
  item's lines takes stands on the first baseline of a table, flex or
  grid container in it (without moving it down when taller), or else, as
  an empty item's, at the top of its content, which grows to hold it.
  Floated list items have markers too, and an outside marker moves in
  beside a float that comes before its item, though not for the item's
  own floats.
- Text decorations are drawn in their decorating box's color, style,
  `text-decoration-thickness` and `text-underline-offset`, and stop at
  atomic inlines, floats and absolutely positioned boxes, as Chrome draws
  them; but a line takes the decorating box's font size with the text's own
  font, a wavy line can be a level off Chrome's at its faintest pixels, at
  the ends of a text fragment and where it crosses text, and so can a
  dotted line 4px thick or more. A relatively positioned inline moved by
  `top` or `left` keeps its ancestors' decorations, which Chrome does not
  draw on it.
- `@counter-style` rules (top level, in `@media` and `@supports`) with the
  cyclic, numeric, alphabetic, symbolic, additive, fixed and extends systems
  and the symbols, additive-symbols, negative, prefix, suffix, range, pad and
  fallback descriptors are used by `list-style-type`, the `type` attribute,
  `counter()`, `counters()` and `::marker`; `speak-as` is ignored and image
  symbols are empty. A string `list-style-type` is the marker's text;
  `symbols()`, which Chrome doesn't take, is not valid. The predefined styles are Chrome's, except the
  Chinese, Japanese, Korean and Ethiopic long forms (`simp-chinese-informal`
  and the like), which count in decimal. Outside markers are placed against
  the item's content edge, not a float beside its first line. Markers in
  scripts whose fallback fonts avrid measures differently from Chrome
  (Armenian, Georgian, Thai) sit up to a few pixels off.
- Frames: an iframe shows its `srcdoc` or the document its `src` loads,
  and an object or embed its document (see below) as one. The document
  is laid out at the content box's size and painted at the frame's place
  in paint order, its canvas transparent unless its color scheme is not
  the frame element's. As in Chrome, a frame of the page's origin
  (`srcdoc`, or the same scheme, host and port) is painted in the page's
  layer, its text LCD antialiased where the page's is. A frame of another
  origin (including every `file:` and `data:` URL) is composited apart,
  its text LCD antialiased only over an opaque canvas. The document of an
  about:blank frame, which scripts write or build, is laid out in its own
  mode at the frame's size and painted so, as one of the page's origin. A
  frame whose
  document is live, its scripts running, is painted so too, but one
  scrolled or with layers of its own is drawn as painted apart, over
  nothing. Frames nest eight
  deep, and a frame of a document above its own is not loaded. A
  same-origin frame's paths are cut at its own 256px raster tiles, not
  the page's, so their antialiasing can differ where they cross one.
  A frame is not scrolled to its URL's fragment.
- `<object>` and `<embed>`: as in Chrome, what one shows follows its
  `type` (lowercased, without parameters) or else the type Chrome knows
  its URL's extension by. An image type shows the image, sized as an
  `<img>`'s. A document type (text, XML, JSON, script, SVG) or a URL of no
  known type shows the document as a frame, 300×150 unless sized: an
  image it answers with as Chrome's image document, the image at the
  frame's corner, and an SVG document sized as an SVG image but drawn at
  its own size. Any other type is a plugin, which Chrome has none for:
  an object shows its fallback content (anything but white space and
  `<param>`), and otherwise, as an embed, Chrome's "This plugin is not
  supported" placeholder, its document drawn in the box. An object with
  neither `data` nor `type` shows its fallback, or a blank 300×150 box
  if it has none; one of a document type without `data` shows the blank
  box, and one of an image type without it an empty box. An object
  whose image or document is not found shows its fallback; an embed then
  shows an empty box or the error page. An embed with neither `src` nor
  `type` makes no box. To tell a missing document, an object fetches it
  as an image would, so an embed or frame loading the same missing URL
  finds it failed too. PDF shows the placeholder rather than Chrome's
  viewer, and in a placeholder that shows its message, the icon's
  antialiased edges can be a level off Chrome's, which antialiases an
  image otherwise in a document with text.
- Multi-column layout: `columns`, `column-count`, `column-width`,
  `column-gap` (`normal` is 1em), `column-rule`, `column-fill` and
  `column-span: all` on a multi-column container's children, with
  `break-before`, `break-after` and `break-inside` (`column`, `avoid`;
  page breaks don't break columns), `orphans` and `widows`. Columns are
  balanced as Chrome balances them: the content shared among them, at
  least its tallest unbreakable piece, then grown by the least space a
  column lacked until it fits, a break where orphans or an avoided break
  forbid it mended the same way; widows give way to orphans. Margins at a
  break are truncated, a spanner's collapse only with an adjacent
  spanner's, and the last baseline is the lowest of the columns'. Columns
  break between lines and boxes that are not broken inside (formatting
  context roots, tables, replaced elements), and inside a block's own
  height (`height`, `min-height`, `aspect-ratio`) anywhere above its
  bottom padding and border, which go to the next column whole, as
  Chrome's `FinishFragmentation` breaks it; balanced columns take in the
  content's overflow (`TestMulticolFragmentsChrome`). A box broken across
  columns paints each piece as Blink paints a fragment with the sides it
  includes, down to its column's bottom: its borders open and its corners
  square where it breaks, its outer shadows cut off there, its background
  images placed on the whole box less the borders of the sides the piece
  has (an image that repeats down at the fraction of a pixel the pieces
  before leave below the piece's snapped top, one that does not snapped
  from where the piece is in its column), and its outline whole around
  each piece, a box with just an outline too (`TestMulticolFragmentsChrome`
  decor, outline and bgimage). Still not as in Chrome: a
  float is not broken across columns; content after a box whose child
  overflows it keeps its place in the flow rather than starting the
  column the overflow ends in; a gradient on a broken box can be a level
  off, and so can a few pixels of the rounded corners of an outline on a
  piece after the first and of a shadow with spread; images with `space`
  or `round` repeats and SVG images are placed on the whole box from its
  snapped top; an inset shadow is not cut where the box breaks; and a
  transformed box broken across columns paints whole. An absolute box
  whose containing block is an inline box in the columns, in a positioned
  block or not, is laid out with them once they are known, placed by its
  insets, its height and its auto margins, and broken across them as the
  inline box is, with the blocks in its flow, running on into the columns
  of the last row that the content leaves empty (`TestMulticolFragmentsChrome`
  abspos). Not yet when the inline box is split around a block or begun
  inside another inline box; an absolute table, replaced or orthogonal
  box goes whole into the column its top is in, where Chrome breaks a
  table; and so do the boxes in its flow that are formatting context
  roots, tables or replaced elements, where Chrome moves one that does
  not fit to the next column and the flow after it with it. Nor does it
  run on past the last row's columns, into the overflow columns Chrome
  adds.
- 3D transforms: `translate3d()`, `translateZ()`, `scale3d()`,
  `scaleZ()`, `rotateX()`, `rotateY()`, `rotate3d()`, `matrix3d()`,
  `perspective()`, the `translate`, `rotate` (any axis) and `scale`
  properties' third values, `transform-origin`'s z, `perspective`,
  `perspective-origin` and `backface-visibility`. A box only moved and
  scaled is drawn as a 2D transform is. A box turned out of the plane, or
  seen in perspective, is drawn as Chrome composites it: its layer is
  rasterized flat, at the scale cc picks (the matrix's column lengths,
  or for perspective the unit square at its corner rounded to a whole
  scale, at least 1), with grayscale text and its paint offset rounded,
  then sampled bilinearly through the projection into the antialiased
  quad its corners project to, cut where it reaches behind the viewer.
  Boxes are seen in their parent's perspective from its place to a
  fraction of a pixel. A transformed box whose transformed parent has
  `transform-style: preserve-3d` shares its 3D space: it is drawn outside
  the parent's layer through both matrices, hidden by
  `backface-visibility` by the product, and its parent's lifted boxes are
  drawn after the parent, farthest center first, where Chrome sorts them
  in a BSP tree and splits those that intersect. Under a preserve-3d box,
  Chrome draws an untransformed child as its own quad, whose right edge
  it leaves nearly unantialiased; avrid draws it in the parent's layer.
  A box translated in z in the perspective of a parent placed more than
  half a pixel right of a whole one is drawn sharper than Chrome draws it,
  by about a tenth of a pixel at its edges.
- Declarative shadow roots (`<template shadowrootmode>`) attach to the
  elements that can host one. Their content is laid out in the flat
  tree: slots take the host's children by `slot` name, or their own
  fallback children. Style sheets inside a shadow tree apply only to it,
  with `:host`, `:host()`, `:host-context()`, `::slotted()` and `::part()`,
  and the pseudo-elements Chrome allows after the last two, such as
  `::part(x)::before`. Pseudo-classes after `::part()` drop the rule.
  In the cascade, the outer tree wins normal declarations and the inner
  tree wins `!important` ones. `display: contents` boxes an element's
  children in its place.
- CSS nesting: `@scope`, `@font-face` and other at-rules that can't nest
  are dropped inside a style rule. `@namespace` names the
  XHTML, SVG and MathML namespaces or none (any other matches no element);
  attribute selectors take no namespace prefix.
- `color-scheme` (and `<meta name=color-scheme>` on the root) picks light
  unless only dark is listed. System colors and `light-dark()` follow the
  element's scheme, the highlight colors the root's; the deprecated system
  colors are the ones Chrome maps them to, and `AccentColor` is invalid as
  in Chrome. A dark root starts white text on a #121212 canvas, and form
  controls take Chrome's dark look. Its computed value is the keywords as
  Chrome serializes them (`dark only` for `only dark`), or `normal`.
- `scrollbar-color` draws a box's scroll bars, and the root's the
  viewport's, as Chrome's Fluent bars: the track, the arrow buttons and the
  corner in the track color, the thumb and the arrows in the thumb color,
  and a thumb or an arrow the mouse is over or presses blended towards
  white or near-black until it stands out from itself and from the track,
  as Chrome does (not an arrow that cannot scroll further). `currentcolor`
  in it, as in `accent-color`, is inherited as itself and takes each
  element's color. `::-webkit-scrollbar` and its pseudo-elements are not
  supported.
- A range input with `appearance: auto` paints its track across its border
  box and its thumb in its content box, and not its background or borders, as
  Chrome's theme does. The antialiased ends of its track match Chrome's over
  white, but over other colors can be up to 33 levels off: Chrome edges the
  track with a translucent stroke.
- Animations are sampled at time 0, or on a live page at the time
  `Page.SetTime` gives (the scripts' clock under `js`), every animation
  starting at time 0 however late its element gets it: an animation's negative delay,
  fill mode, direction, iterations and timing function (cubic Béziers
  and steps) place it, as a paused one shows; Chrome's screenshot of a
  running one is taken some 40ms later. Lengths, percentages and numbers
  blend value by value, mixed units and `min()`/`max()` as `calc()`,
  colors in premultiplied sRGB, and transforms function by function
  (`none` as their identity); other values switch halfway. A keyframe
  without a property starts or ends at the element's own value, from its
  last normal declaration or a margin, padding or inset shorthand.
  Transitions never run.
- `@page` is skipped. `@property`
  registers a custom property: its value is checked against the syntax
  (data types and identifiers, with `+` and `#` multipliers, or `*`) and
  falls back to the inherited or initial value, but it is not computed:
  a length in `em` is inherited as written.
  `@container` queries the size of a container's content box from a
  previous layout: a page with container queries or container units is
  styled and laid out again, at most four more times, until the sizes
  settle. `style()` and `scroll-state()` queries are false, and font-relative
  units in a condition are relative to 16px. Size containment (`contain`,
  `container-type`) sizes a block or inline-block as if empty, plus
  `contain-intrinsic-size`; flex, grid and table containers keep their
  content height. `content-visibility: hidden` skips a box's contents,
  which are laid out for scripts but neither painted nor hit, and sizes it
  so; `auto` does while the box is more than one and a half times the
  viewport's size away from it, or from the box scrolling it, as a page
  determines after each layout a frame makes and as it scrolls, laying out
  again if one came near or left, with `contain-intrinsic-size: auto`
  taking the size last laid out and `contentvisibilityautostatechange`
  fired. Both clip the contents to the padding box and make the box a
  stacking context, a block formatting context and the containing block of
  its absolute and fixed descendants, as `contain: layout` and `paint` do;
  `paint` clips too, and an inline block with layout containment has no
  baseline of its own. `@font-face` loads TrueType and CFF fonts,
  bare, in WOFF or WOFF2, or the first of a collection. Text falls
  back per character through the family list (each family's faces by
  `unicode-range`, the last declared first), then the generic family, then
  the system's fallback fonts; web fonts are hinted by their own
  instructions, as Chrome draws them. Only the first three web families of
  a list take part, and a web font's synthetic bold italic is drawn a little
  heavier than Chrome's.
- `font-variant` and its seven longhands, `font-feature-settings` and
  `font-kerning` compute as in Chrome, and the `font` shorthand resets them.
  They turn a face's features on and off as Chrome does, and
  `font-variant-emoji` picks emoji or text presentation as Chrome does.
  `historical-forms` is the only alternates value, with no functions.
- `font-palette` (`normal`, `light`, `dark`, dashed identifiers, palette-mix())
  and `@font-palette-values` (`font-family`, `base-palette`, `override-colors`)
  compute and serialize as in Chrome, and pick the palette a web font's color
  glyphs are drawn in as Chrome does; the `font` shorthand leaves it, as in
  Chrome.
- `color()` in its predefined spaces (`srgb`, `srgb-linear`, `display-p3`,
  `a98-rgb`, `prophoto-rgb`, `rec2020`, `xyz`, `xyz-d50`, `xyz-d65`),
  `lab()`, `lch()`, `oklab()` and `oklch()` draw as in Chrome, as do
  `color-mix()`, palette-mix() and gradients in any of those spaces, and
  getComputedStyle writes such colors back in their space as Chrome does.
  A gradient stop whose hue is powerless in an `lch` or `oklch` gradient
  (chroma at most 0.02) takes its neighbors' hues as Blink gives them to
  Skia, and `hsl()`, `hwb()` and fractional `rgb()` stops keep the
  fractions Blink keeps (`TestColorSpacesChrome`). A radial gradient of no
  width or no height is filled undithered with one color, its last or, if
  it repeats, the mean of its stops, as Skia fills it. A gradient in a
  space other than sRGB or Oklab is blended in floats where rounded
  corners cut its pixels, as Skia blends it.
  Relative colors (`oklch(from red l c h)`), with math on their channels,
  compute, serialize and draw as in Chrome.
- `round()`, `mod()`, `rem()`, the trigonometric functions, `pow()`,
  `sqrt()`, `hypot()`, `log()`, `exp()` and ratios of like values
  (`calc(1em / 1px)`) compute as in Chrome, and math functions resolving to
  a number work where an integer goes, rounded as in Chrome. A math
  function's infinite or huge length clamps to 10,000,000px, where Chrome
  clamps every length to 33,554,400px.
  A percentage divided by a length (`calc(25% / 1px)`) is dropped.
- Math functions that mix percentages with lengths (`calc()`, `min()`, `max()`,
  `clamp()`, `round()`, `mod()`, `rem()`, `hypot()`) work in sizes, margins,
  paddings and insets, except on inline spans, which use their value for a
  zero percentage base. `calc()` of both
  works in background positions and sizes, gradient stops and centers, border
  radii and `text-indent`; in gradient radii it is rejected as invalid.
  `calc()` is not evaluated inside media queries.
- `calc-size()` works in `width`, `height`, `min-width` and `min-height`; in
  `max-width` and `max-height` only with a length-percentage basis. Its
  calculation takes no percentages, and grid items, tables and replaced elements
  ignore a size keyword basis's calculation.
- `attr()` substitutes as a string, a number with a unit, or a value of a
  `type()` syntax of single data types, keywords and `*` joined by `|`
  (no `+` or `#` multipliers, no namespace prefixes). In `content` it reads
  as a string with a string fallback.
- The element `autofocus` gives focus to as the page loads (the first
  focusable one) matches `:focus`, `:focus-visible` and, with its ancestors,
  `:focus-within`. It shows Chrome's focus ring for `outline: auto` (two
  2px strokes, white outside, with the theme's corners on a native control)
  and, in a text field that isn't read-only or in focused editable content, a
  1px caret in `caret-color`. Text painted after the caret is drawn
  grayscale where Chrome paints it in a layer over the caret's: in a chunk
  of paint that reaches the caret or that layer, as the focus ring does, or
  that the layer takes in without growing too sparse, unless it is on an
  opaque background there. avrid splits chunks at boxes with a layer of
  their own and at overflow clips only. `:visited`,
  `:hover`, `:active` and the other dynamic pseudo-classes never match.
- `<link>`, `@import`, images and fonts load through `Options.Resources`, which
  `data:` URLs skip: they are decoded in place.
- `position: fixed` is laid out as `absolute` against an initial containing block
  the size of the viewport. Pages render at scroll position 0, where a
  `position: sticky` block keeps its insets from its scrollport (the viewport,
  or its nearest `overflow` ancestor's padding box) as far as its parent's
  content box lets it; sticky inline boxes, replaced elements and flex items
  stay put. `overflow: scroll` takes 15px gutters from
  the content box and draws classic scroll bars (a horizontal bar's thumb fills
  its track); `overflow: auto` clips like `hidden` and draws none, even when the
  content overflows.
- A formatting context root (`overflow` other than visible, `display: flow-root`,
  a table) beside floats is fitted at its top edge only.
- `clip: rect()` applies to absolutely positioned blocks only.
- `clip-path` basic shapes (`inset()`, `rect()`, `xywh()`, `circle()`,
  `ellipse()`, `polygon()`, `path()`) and reference boxes (alone, as their
  rounded box, or as a shape's box; `fill-box`, `stroke-box` and `view-box` are
  the border box) clip block-level boxes, atomic inlines, flex items and replaced
  elements, with their descendants, through Skia's antialiased clip, under any
  transform, and around filters unless the box also rotates, scales or skews or
  has a backdrop filter (then they clip before the filters). They don't clip
  inline boxes, table cells, rows or row groups, or elements inside an SVG;
  the margin box ignores `auto` margins, and a box moved by a fractional
  `translate` keeps its clip on whole pixels. `url()` references clip only
  elements inside an SVG.
- Background images and gradients are drawn; `background-attachment: fixed`
  places a layer in the viewport, as `scroll` inside a transformed box, `local`
  positions and paints a layer in what a scroll container scrolls, as if that
  were its padding box, under its content and with it as it scrolls, and as
  `scroll` on a box that does not scroll. A layer's tiles are sized, placed,
  spaced (`space`) and rounded (`round`) in LayoutUnits as Blink's
  BackgroundImageGeometry does it; a gradient's are drawn as Skia draws
  Blink's generated image: one tile that covers the area in one piece, its
  last column and row antialiased, and tiles off whole pixels as Skia's
  picture shader repeats them; an image's spaced tiles as the picture
  shader Blink makes of the image and its spacing draws them; one image
  that covers a rounded box as Blink fills the box with a shader of the
  whole image, each run Skia's legacy blitter covers shaded from its first
  pixel; all pixel for pixel with Chrome (`TestBackgroundTilesChrome`).
  One that does not cover its rounded box, which Blink clips, is a few
  levels off at the corners, and at a few columns of an image scaled up
  six times sampling lands a sixteenth of a pixel off. An SVG image's
  `space` and `round` repeat it. `conic-gradient()` and
  `repeating-conic-gradient()` are drawn as Skia draws the sweep gradient
  Blink makes of them, rotated by their start angle and spread over the
  angles of their first and last stops, pixel for pixel with Chrome
  (`TestConicGradientChrome`), and their computed values print as Chrome's
  (`TestComputedConic`). A color hint is replaced by the stops Blink puts
  in its place, nine along the curve that mixes its two stops half and
  half at the hint, their colors mixed in the gradient's space, or in
  legacy sRGB if it names none, pixel for pixel with Chrome
  (`TestColorHintsChrome`, `TestComputedHints`); a gradient keeps as many
  of its hints as fit in 66 stops and mixes past the others evenly. A
  gradient under a transform is shaded through
  it, as Skia shades it under the canvas's matrix, and a box that the
  transform leaves a rectangle is filled as Skia fills a rectangle, pixel
  for pixel with Chrome (`TestTransformedGradientChrome`). An image
  under a transform is drawn through it as Skia draws an image under the
  canvas's matrix, which is made as Chrome's property trees make it: the
  transforms composed in floats where they keep the box upright and in
  doubles otherwise, the functions of `transform` among them, about their
  origin from the box's corner, then moved to where the box is. Its edges are antialiased, it is sampled from the
  level cc decodes for the scale the matrix draws it at, and an opacity
  whose layer draws only it is folded into it, pixel for pixel with Chrome
  but for a level at a few pixels of turned images
  (`TestTransformedImageChrome`). A background color and a border under
  a transform are drawn through the same matrix: a rectangle it keeps
  upright filled as Skia fills one, a border as wide all round that it
  keeps upright framed as Skia's AntiFrameRect frames it, with its edges
  cut to 256ths of a pixel, and the rest filled as the paths Skia strokes
  and fills, pixel for pixel with Chrome, but where an opaque border lies
  over a background along the edge of a box the transform scales, whose
  pixels can be a level off. A background of one color or a gradient,
  with rounded corners or not, is filled through the matrix from the
  box's corner, pixel for pixel with Chrome
  (`TestTransformedGradientChrome`). A background image under a transform is
  drawn through the same matrix as Skia draws a rectangle with an image
  shader: its tiles repeated as Blink's pattern repeats them, in 16.16
  coordinates of the whole image where both ways repeat and the matrix
  keeps it upright and in floats otherwise, or one tile drawn from the
  pixels its source touches, at the level cc decodes for the scale the
  matrix draws it at, pixel for pixel with Chrome
  (`TestTransformedImageChrome`). One image over a rounded box, where one
  tile covers the box, is filled as Blink fills it, with a shader of the
  whole image through the matrix: where the matrix keeps the box upright,
  each run Skia's legacy blitter covers is shaded from its first pixel, as
  the antialiased fill marks them; a few edge pixels of turned boxes are
  a level off. A gradient repeated in
  tiles under a transform is drawn as Skia draws Blink's picture shader of
  its tile: the tile into a bitmap as large as the matrix stretches it,
  rounded up, repeated through the matrix and sampled in floats, pixel
  for pixel with Chrome (`TestTransformedGradientChrome`). Tiles over a
  rounded box, which Blink clips, and an image in spaced or rounded tiles
  are still drawn into a bitmap that is then transformed, where Chrome
  samples them through the transform. Other drawing under a transform is
  mapped by its matrix moved, in floats, to map points on the page, where
  Chrome draws it from the box's corner, so at some places a transformed
  box's edge pixels are a few levels off.
  Chrome paints a `local` layer of a box only a script scrolls (`overflow:
  hidden`) with the box, before its border, so under rounded corners its edge,
  and a gradient's dither, can differ; a `local` layer under one that stays put
  paints over it. Under a translucent rounded border, the corners of a layer
  clipped to the padding box can be a few levels off. A list of layers whose
  images are all `none` is one layer, as `getComputedStyle` prints it. A
  position whose `calc()` adds a
  zero percentage to a length (`calc(10px + 0%)`) computes to the length alone,
  where Chrome prints `calc(0% + 10px)`, and a declared `calc()` is written as
  given, where Chrome puts its percentage first (`TestPositionPrintChrome`).
  `word-spacing` takes lengths, not
  percentages. `background-clip: text` (and `-webkit-background-clip`) paints
  the color and the top gradient layer through the gray coverage of the text's
  glyphs, an inline box's fragments laid side by side as `box-decoration-break:
  slice` places them; an image layer is not drawn through text.
- Flexbox: `safe` alignment aligns as `unsafe`, and baseline alignment
  (first or last) applies in rows only. Tables as flex items keep the
  width the table algorithm gives them and don't stretch. The intrinsic widths of
  a flex container are its items' contributions summed or maxed, without the
  flex fraction steps.
- Bidirectional text: a block-level box inside an inline box ends the bidi
  paragraph, so the text after it is outside the embeddings and isolates
  around it; `dir=auto` and `<bdi>` take their direction from the element's
  text but not from form control values; only the common mirrored characters
  (brackets, angle quotes, `<`, `>`, `≤`, `≥`) are drawn mirrored.
- Grid: subgrids take their parent's tracks and size them with their
  items; their line names are their own and their parent's, not those of
  grids further out. Masonry is not supported, as it is not in Chrome 145.
  Items align by their first or last baselines in the column axis only
  (in the row axis `baseline` aligns as `start`, `last baseline` as `end`).
  Absolutely positioned children take the content box's corner as
  their static position and the grid container, not a grid area, as their
  containing block; `legacy` in `justify-items` acts as `normal`; the rows'
  heights are not fed back into the column sizes.
- Inline SVG: an outer `<svg>` is a replaced element (sized by its `width`
  and `height`, or 300x150, with its `viewBox` as a ratio) whose `rect`,
  `circle`, `ellipse`, `line`, `polyline`, `polygon` and `path` shapes, in
  `g`, `a`, `switch`, `use` (of a `symbol` or any other element) and nested
  `svg`, are filled and stroked with solid colors or `linearGradient` and
  `radialGradient` paint servers (with their `href` chains, units,
  `gradientTransform` and `spreadMethod` pad or repeat; `reflect` pads, the
  focal point and `fr` are ignored, and a radial gradient under a rotation
  or skew is drawn as a circle) under any transform.
  Strokes take `stroke-dasharray` and `stroke-dashoffset` (the dashes of a
  closed path don't join where it starts). `text`, with `tspan` and `a`
  inside, is drawn as glyph outlines, filled and stroked like a path, with
  `x`, `y`, `dx` and `dy` lists, `text-anchor`, letter- and word-spacing,
  and `dominant-baseline` and `alignment-baseline` (hanging, middle,
  central, mathematical, ideographic and the text edges); `textPath` lays
  its glyphs along a `path` (with its `transform` and `startOffset`), each
  centered at its distance along the path and turned to its direction,
  though a glyph turned this way, or by a rotating transform, is not stroked
  as Chrome strokes it and its antialiasing differs slightly. There is no
  vertical or bidi text, `textLength`, `xml:space="preserve"` or text
  decoration, and a gradient's bounding box is that of each element's own
  glyphs. `clip-path: url(#id)`
  clips any element to a `clipPath`'s shapes (with `clip-rule`, its
  `transform`, `use` children and `clipPathUnits`, though
  `objectBoundingBox` only on a shape; `text` children don't clip, and
  basic shapes don't clip inside an SVG). As in Chrome, gradients
  and clip paths inside a `display: none` subtree don't exist. `pattern`
  paint servers and `filter`s are drawn. `marker-start`, `marker-mid`,
  `marker-end` and `marker` place a `marker` at a shape's vertices as
  Blink's marker data builder does (with `orient`, including `auto` and
  `auto-start-reverse`, `markerUnits`, `refX`/`refY`, `viewBox` and
  `preserveAspectRatio`), clipped without antialiasing to its viewport
  unless its `overflow` attribute is `visible` or `auto` (a CSS `overflow`
  on the marker is ignored). `mask` (the attribute or CSS `mask:
  url(#id)`, on SVG shapes and on boxes, whose user space starts at their
  border box) draws the element into a layer scaled by its mask's
  luminance, or alpha with `mask-type: alpha`, either as `mask-mode`
  overrides, in the mask's region (`maskUnits` and `maskContentUnits`,
  -10%/120% by default), clipped as Chrome clips it without antialiasing;
  a mask under a transform that does not keep pixels whole draws its
  element unmasked. As in Chrome, a box whose mask names no mask element
  is not drawn, and an SVG shape's is drawn unmasked. A `url()` naming a
  mask element among other layers, or with a position, size or repeat,
  draws the element as that layer's image, in its positioning area, which
  its position, size, repeat and clip leave as they are, as in Chrome.
  Each mask image layer has its own `mask-origin`, `mask-clip`,
  `mask-mode` and `mask-composite` (`-webkit-mask-composite`'s keywords
  other than `source-in`, `source-out` and `xor` composite as `add`), and
  a luminance mask's luminance is stored to 8 bits unless it is drawn over
  layers below (`TestMaskModeChrome`); a mask element filled with an SVG
  gradient is 1 level off in places. A declaration block keeps the `mask`
  shorthand as its longhands, and `background-position` and `mask-position`
  as their x and y, as Chrome does, and the styles take those x and y
  (`background-position-x` and `-y`, `-webkit-mask-position-x` and `-y`)
  alone, each list cycling over the layers on its own
  (`TestCSSOMMaskChrome`). A block whose x and y lists differ in length is
  written as those longhands, where Chrome writes a `background-position`
  that would read back differently. Group opacity multiplies into
  each shape's colors. A shape other than an axis-aligned rectangle or
  ellipse is rasterized into a mask of its bounding box at layout time,
  and one whose box clipped to the viewport is over 4M pixels
  is not drawn. An `<img>` of an SVG document is drawn like inline SVG,
  styled by its own sheets (one without a `viewBox` laid out at its
  natural size and scaled to the box, as Chrome draws it), and so is an
  SVG background, in at most 64 tiles and without the painting area's
  rounded corners. As in Chrome, an opacity over a single image, a
  bitmap's or an SVG image's, blends it as an image drawn with that
  alpha. An SVG `<image>`
  draws a raster image (`href` or `xlink:href`, a `data:` URL or a loaded
  resource) in its `x`, `y`, `width` and `height` box, its natural size
  when they are `auto`, fitted by `preserveAspectRatio` (meet, or slice
  cropping the image) and antialiased at its edges as Skia fills a
  rectangle; it is not drawn under a rotation, skew or flip, and an SVG
  document in an `<image>` is not drawn.
- `mix-blend-mode` (the 16 modes and `plus-lighter`) makes a box, an
  inline box or an SVG element a stacking context drawn in a layer that
  blends into the backdrop of its isolation group, the nearest stacking
  context, or the root's, as Blink's effect nodes do, and `isolation:
  isolate` starts a group; the modes Skia blends in floats use its
  estimate of a reciprocal, as on Intel CPUs. On a page with a blend,
  text in a layer Skia saves is grayscale, and so is all text when the root
  blends, as in Chrome (`TestMixBlendModeChrome`). Not done: a blend with
  a mask, a `clip-path` or a backdrop filter around it, a gradient drawn
  in a blended or faded layer under a transform (a level or two off), a
  rounded overflow clip around a blend (its edge two levels off), a
  translucent canvas color under a root blend (drawn outside the root's
  layer), and `background-blend-mode`, which is ignored.
- Rounded borders draw dashed or dotted only when all four sides share that style
  and a width; otherwise they draw solid.
- `border-image` and its longhands draw an image, or a linear, radial or conic
  gradient, in nine pieces as Blink's NinePieceImageGrid and
  NinePieceImagePainter cut and place them: slices (numbers rounded to
  whole pixels of the image, as Chrome computes them), widths from
  numbers, lengths, percentages and `auto`, scaled down to fit, outsets,
  `fill`, and `stretch`, `repeat`, `round` and `space`, each tiled piece
  drawn as Skia draws Blink's pattern shader, pixel for pixel with Chrome
  (`TestBorderImageChrome`). The borders are not drawn while the image
  loads, and are when it fails. An SVG image draws nothing, other image
  functions (`image-set()`) draw the borders, and a
  tile over 4096 pixels across, which Skia scales down, is not drawn. A
  tiled piece whose part is the whole image (slices of 0, with `fill`) is
  sampled as Chrome samples an image shader's image: from the mip level
  cc's decode cache makes, by Skia's legacy bitmap shader where it repeats
  both ways or neither. One that repeats one way only, scaled down to a
  level whose sides do not halve exactly, can be off.
- `box-shadow` and `outline` go around each piece of an inline box split across
  lines. `outline-style: auto` draws solid, and a shadow's default color is the
  element's color when the shadow is declared.
- `writing-mode` (`vertical-rl`, `vertical-lr`, `sideways-rl`, `sideways-lr`
  and the legacy keywords) and the logical properties: a box whose lines
  cross its parent's is laid out as horizontal text and drawn turned a
  quarter, as Chrome does, on the central baseline in vertical modes;
  replaced elements stand upright. `vertical-lr` stacks its lines right to
  left, as `vertical-rl` does. `text-orientation` parses but glyphs are
  always set sideways, so upright text (CJK in `mixed`, or `upright`) and
  `text-combine-upright` are not drawn as Chrome draws them. A
  `sideways-lr` glyph exactly on a quarter-pixel boundary may land a pixel
  from Chrome's. A box with an orthogonal flow inside a flex or grid
  container takes the size the container gives it, its contributions its
  stacked lines; one centered at its static position is not sized as
  Chrome sizes it.
- MathML is laid out by Blink's math layout algorithms (rows with operator
  spacing from the operator dictionary, `mfrac`, `msqrt`, `mroot`, the
  script and under/over elements with `movablelimits` and accents,
  `mmultiscripts`, `mpadded`, `mspace`, `mphantom`, `mtable` with
  `columnspan` and `rowspan`, the token elements with automatic italics
  and `mathvariant`, `math-style`, `math-depth` and `math-shift`). A
  font's OpenType MATH table gives its constants, italics corrections and
  script scales, and a stretchy operator stretches as Blink's shaper
  stretches it: to the first of its size variants that is long enough,
  or else to its glyph assembly. Without a MATH table, as in the default
  serif font, the constants are those Blink falls back to, and a stretchy
  operator stays its glyph's size, centered on what it stretches to.
  Right-to-left math (`dir=rtl`) is mirrored box by box, its stretchy
  brackets mirrored and its radical sign not, as Chrome draws it. A table
  cell's math is centered when its `text-align` is `center` and at its
  start otherwise, as in Chrome. Font families are the built-in ones and
  the page's web fonts: a font installed on the system, such as FreeSerif
  or a math font named by `font-family`, is not looked up, where Chrome
  finds it through fontconfig.
- As Blink merges them, a table column (in HTML or in an `mtable`) that
  no cell starts in and no `<col>` gives a width is merged into the one
  before it: it takes no width or spacing of its own.
