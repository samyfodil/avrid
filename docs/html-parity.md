# HTML parser parity

The `html` package is checked against the html5lib conformance suites, vendored under
`testdata/html5lib-tests` from <https://github.com/html5lib/html5lib-tests> at commit
`9329e64694e7835d0dcff9811e22856ef6ad16f9` (2026-06-22, MIT). That is the last
commit carrying `tree-construction/`; the tree-construction tests have since moved to
web-platform-tests (`html/syntax/parsing`). Both directories are taken from the same
commit so they describe the same version of the standard.

Run them with `go test ./html -run HTML5Lib -v`.

## Results

| Suite | Passing | Run by |
|---|---|---|
| tree-construction (57 `.dat` files) | **1792 / 1792** | `TestHTML5LibTreeConstruction` |
| tokenizer (14 `.test` files, 6806 tests) | **7032 / 7032** runs | `TestHTML5LibTokenizer` |

- Tree construction covers documents and `#document-fragment` cases (HTML, SVG and
  MathML context elements). Cases marked `#script-on` run with scripting on; `#script-off`
  and unmarked cases run with it off. The DOM is serialized in the suite's `| <tag>`
  form (attributes sorted, template contents under `content`) and compared exactly.
- A tokenizer test runs once per initial state it lists, hence 7032 runs for 6806
  tests. `doubleEscaped` inputs and outputs are decoded first; lone surrogates, which
  UTF-8 cannot carry, become U+FFFD on both sides.

## Failing cases

None.

## Not checked

- **Parse errors.** The parser does not report them, so the `#errors` and
  `#new-errors` sections and the tokenizer `errors` lists are ignored.
- **`tree-construction/scripted/`** (4 cases in `adoption01.dat`, `ark.dat`,
  `webkit01.dat`): they need a script engine running `document.write` during the
  parse.
- **`tokenizer/xmlViolation.test`** (4 tests): they describe the XML-infoset coercion
  mode, which a browser parser does not use.

## Differences from the current standard

The vendored suite predates some changes to the HTML standard; the parser follows the
suite where they disagree.

- **Processing instructions.** The standard now tokenizes `<?target data?>` as a
  processing instruction. The suite (and this parser) treats `<?` as the start of a
  bogus comment.
- **Declarative shadow roots.** The parser builds a `<template shadowrootmode>` as an
  ordinary template, as the suite expects; the document then attaches it to its parent as a
  shadow root (`dom.Document.AttachShadows`).
- **Sanitizer configuration** (`setHTML`) hooks in the tree builder are not
  implemented.
- **Depth.** As Chrome does, and the standard allows, once 512 elements are open the parser
  inserts an element or a comment beside the current node rather than in it, so that no tree
  it builds is deeper; text still goes in it (`TestParserDepth`).

Other simplifications that the suite does not observe:

- Input encodings are covered under [Character encodings](#character-encodings).
- The suite runs with no script engine. In a page with scripts, package `js` pauses the
  parser at each parser-inserted script and feeds `document.write` back into it
  (`html.Stream`).
- The parser keeps the form element pointer the algorithm needs, but a control's form owner
  is found from the tree when it is asked for (`dom.Document.FormOwner`).
- Customizable `select`: when an `option` finishes parsing, its children are cloned
  into the select's `selectedcontent` elements if it is the selected option, where
  "selected" is approximated as the last option with a `selected` attribute, else the
  first one that is not disabled.

## Character encodings

`page.Load` determines the document's encoding as Chrome does
(`html.DetectEncoding`) and decodes it to UTF-8 (package `charset`) before parsing:

1. A byte order mark: UTF-8, UTF-16BE or UTF-16LE. It wins over everything else.
2. `page.Options.Charset`, the transport layer's label (an HTTP `Content-Type`
   charset), when it names an encoding.
3. A `<meta charset>`, or a `<meta http-equiv=content-type content="...charset=...">`,
   found the way Chrome's `HTMLMetaCharsetParser` finds it rather than by the standard's
   byte prescan: the input is run through the tokenizer, with `title`, `textarea`,
   `script`, `style`, `xmp`, `iframe`, `noembed`, `noframes` and `plaintext` contents
   read as text (`noscript` is not, as scripting is off for this scan), and the scan
   stops once it has seen 1024 bytes and a tag that cannot be in the head. So a meta
   after a long `<title>` or `<style>` counts, one in a comment or a script does not,
   and character references in the attribute are decoded. A label that names no
   encoding is skipped; UTF-16 becomes UTF-8 and x-user-defined windows-1252.
4. Otherwise UTF-8 if the whole input is valid UTF-8, else windows-1252.

Every encoding of the [Encoding Standard](https://encoding.spec.whatwg.org/) decodes,
with the standard's labels and error handling: UTF-8, the 28 single-byte encodings
(IBM866, ISO-8859-2 to -16, KOI8-R/U, macintosh, windows-874 and windows-1250 to
-1258, x-mac-cyrillic), GBK, gb18030, Big5, EUC-JP, ISO-2022-JP, Shift_JIS, EUC-KR,
replacement, UTF-16BE/LE and x-user-defined. `charset/internal/gencharset` generates
the label table and single-byte maps into `charset/tables.go` and the multi-byte
indexes (jis0208, jis0212, EUC-KR, gb18030, Big5; 174 KB) into `charset/index.bin`
from WHATWG's `encodings.json` and `indexes.json` (`go generate ./charset`).
UTF-8 input itself is passed through as before, invalid sequences included.

A style sheet fetched by `<link>` or `@import` is decoded by its byte order mark, else
its `@charset "..."` rule (UTF-16 labels meaning UTF-8), else the link's `charset`
attribute, else the document's encoding.

Not done:

- **Encoding detection.** For an unlabeled page that is not UTF-8, Chrome runs the
  Compact Encoding Detector, a statistical guesser trained on web pages: unlabeled
  windows-1251 Russian, Shift_JIS or GBK text is recognised as such, and even a few
  stray bytes can be read as, say, windows-1255. avrid always falls back to
  windows-1252 there, which matches Chrome for Western European text.
- An `@import`ed sheet falls back to the document's encoding rather than to the
  encoding of the sheet importing it.
- URLs are not query-encoded in the document's encoding, and forms are submitted in
  UTF-8 whatever the document's encoding.
- A `<meta charset>` found by the parser after the scan stopped does not re-decode
  the document; Chrome does not either.
