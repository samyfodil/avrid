package style

import (
	"sync"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// ControlSize is the font size of form controls.
const ControlSize = 13.333333

// uaCSS is the user-agent style sheet, from the HTML standard's Rendering
// section, with the colors and control metrics Chrome draws.
const uaCSS = `
[hidden]:not([hidden=until-found i]), area, base, basefont, datalist, head, link, meta, noembed,
noframes, param, rp, script, style, template, title, source, track, frameset, frame, bgsound,
keygen { display: none }

html, body, address, blockquote, center, div, figure, figcaption, footer, form, header, hr,
legend, listing, main, p, plaintext, pre, search, xmp, details, summary, article, aside, h1, h2,
h3, h4, h5, h6, hgroup, nav, section, dir, dd, dl, dt, menu, ol, ul, optgroup, option,
fieldset, multicol { display: block }

li { display: list-item }
slot { display: contents }
body { margin: 8px }
legend { padding-inline: 2px; width: fit-content }
details > summary:first-of-type { display: list-item; list-style: disclosure-closed inside }
details[open] > summary:first-of-type { list-style-type: disclosure-open }

address { font-style: italic }
center { text-align: -webkit-center }
[dir=ltr i] { direction: ltr }
[dir=rtl i] { direction: rtl }
[dir=auto i]:dir(ltr), bdi:dir(ltr) { direction: ltr }
[dir=auto i]:dir(rtl), bdi:dir(rtl) { direction: rtl }
[dir], bdi, output { unicode-bidi: isolate }
bdo, bdo[dir] { unicode-bidi: isolate-override }
textarea[dir=auto i], pre[dir=auto i] { unicode-bidi: plaintext }
p, dl { margin-block: 1em }
:is(dir, dl, menu, ol, ul) dl { margin-block: 0 }
figure, blockquote { margin-block: 1em; margin-inline: 40px }
dd { margin-inline-start: 40px }
listing, plaintext, pre, xmp { font-family: monospace; white-space: pre; margin-block: 1em }

h1 { margin-block: 0.67em; font-size: 2em; font-weight: bold }
h2 { margin-block: 0.83em; font-size: 1.5em; font-weight: bold }
h3 { margin-block: 1em; font-size: 1.17em; font-weight: bold }
h4 { margin-block: 1.33em; font-size: 1em; font-weight: bold }
h5 { margin-block: 1.67em; font-size: 0.83em; font-weight: bold }
h6 { margin-block: 2.33em; font-size: 0.67em; font-weight: bold }

dir, menu, ol, ul { margin-block: 1em; padding-inline-start: 40px; list-style-type: disc }
ol { list-style-type: decimal }
:is(dir, menu, ol, ul) :is(dir, menu, ol, ul) { margin-block: 0 }
:is(dir, menu, ol, ul) :is(dir, menu, ul) { list-style-type: circle }
:is(dir, menu, ol, ul) :is(dir, menu, ol, ul) :is(dir, menu, ul) { list-style-type: square }

hr {
  color: gray; border: 1px inset; overflow: hidden;
  margin-block: 0.5em; margin-inline: auto;
}
fieldset {
  margin-inline: 2px; border: 2px groove ThreeDFace;
  padding-block: 0.35em 0.625em; padding-inline: 0.75em;
}
dialog:not([open]) { display: none }
dialog {
  display: block; position: absolute; inset-inline: 0; width: fit-content; height: fit-content;
  margin: auto; border: solid; padding: 1em; background-color: Canvas; color: CanvasText;
}
dialog:modal {
  overflow: auto; position: fixed; inset-block: 0;
  max-width: calc(100% - 6px - 2em); max-height: calc(100% - 6px - 2em);
}
[popover] {
  position: fixed; inset: 0; width: fit-content; height: fit-content; margin: auto; border: solid;
  padding: 0.25em; overflow: auto; color: CanvasText; background-color: Canvas;
}
[popover]:not(:popover-open):not(dialog[open]) { display: none }
dialog:popover-open { display: block }
dialog::backdrop { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.1) }
[popover]::backdrop {
  position: fixed; inset: 0; pointer-events: none !important; background-color: transparent;
}
[inert] { interactivity: inert }
:not(:root):fullscreen {
  position: fixed !important; inset: 0 !important; margin: 0 !important; box-sizing: border-box !important;
  min-width: 0 !important; max-width: none !important; min-height: 0 !important; max-height: none !important;
  width: 100% !important; height: 100% !important; transform: none !important;
  object-fit: contain; user-select: text;
}
:where(:fullscreen) { overlay: auto !important; interactivity: auto }
iframe:fullscreen { border: none !important; padding: 0 !important }
:not(:root):fullscreen::backdrop { position: fixed; inset: 0; background: black }
:root:-webkit-full-screen-ancestor { overflow: hidden !important }

:focus-visible { outline: auto 1px -webkit-focus-ring-color }
:any-link:focus-visible { outline-offset: 1px }
input:is([type=checkbox i], [type=radio i]):focus-visible { outline-offset: 2px }

b, strong { font-weight: bolder }
i, em, cite, var, dfn { font-style: italic }
u, ins { text-decoration: underline }
s, del, strike { text-decoration: line-through }
abbr[title], acronym[title] { text-decoration: dotted underline }
code, kbd, samp, tt { font-family: monospace }
small { font-size: smaller }
big { font-size: larger }
sub { vertical-align: sub; font-size: smaller }
sup { vertical-align: super; font-size: smaller }
rt { font-size: 0.5em }
nobr { white-space: nowrap }
mark { background-color: Mark; color: MarkText }
:link { color: LinkText; text-decoration: underline; cursor: pointer }
marquee { display: inline-block; text-align: initial }
/* A placeholder is a div, which Chrome's sheet isolates. */
input::placeholder, textarea::placeholder { color: #757575; unicode-bidi: isolate; pointer-events: none !important }
input::placeholder { text-overflow: inherit; line-height: initial !important; white-space: pre; overflow-wrap: normal; overflow: hidden }
q::before { content: open-quote }
q::after { content: close-quote }

table {
  display: table; box-sizing: border-box; border-spacing: 2px; text-indent: initial;
  border-color: gray;
}
caption { display: table-caption; text-align: -webkit-center }
colgroup { display: table-column-group }
col { display: table-column }
thead { display: table-header-group }
tbody { display: table-row-group }
tfoot { display: table-footer-group }
tr { display: table-row }
td, th { display: table-cell; padding: 1px; border-color: gray }
th { font-weight: bold; text-align: -internal-center }
thead, tbody, tfoot, table > tr { vertical-align: middle }
tr, td, th { vertical-align: inherit }

input, select, button, textarea, meter, progress {
  display: inline-block; font: 13.333333px Arial; text-decoration: none; text-align: start;
  white-space: normal; text-indent: 0;
}
input, select, button, textarea {
  letter-spacing: normal; word-spacing: normal; text-transform: none; text-shadow: none;
}
meter, progress { font-size: inherit; vertical-align: -0.2em }
input {
  border: 2px inset light-dark(#767676, #858585); padding: 1px 2px; background-color: Field; color: FieldText;
}
input:not([type=range i], [type=checkbox i], [type=radio i]) { overflow: clip !important }
input:is([type=checkbox i], [type=radio i], [type=file i], [type=image i], [type=hidden i]) {
  border: initial; padding: initial; background-color: initial;
}
input[type=file i] { color: inherit }
input:is([type=date i], [type=time i], [type=datetime-local i], [type=month i], [type=week i]) {
  font-family: monospace; padding: 0 0 0 1px;
}
input[type=hidden i] { display: none }
input:is([type=checkbox i], [type=radio i]) { box-sizing: border-box }
input[type=checkbox i] { margin: 3px 3px 3px 4px }
input[type=radio i] { margin: 3px 3px 0px 5px }
input[type=range i] { border: initial; padding: initial; margin: 2px; color: #9d968e }
input[type=range i]::-webkit-slider-runnable-track, input[type=range i]::-webkit-slider-thumb { box-sizing: border-box; display: block }
input:is([type=submit i], [type=reset i], [type=button i], [type=color i]), button {
  border: 2px outset ButtonBorder; background-color: ButtonFace; color: ButtonText; padding: 1px 6px;
  text-align: center; box-sizing: border-box;
}
input[type=color i] { border: 1px solid black; padding: 1px 2px }
input:disabled:not([type=checkbox i], [type=radio i], [type=range i], [type=submit i], [type=reset i],
  [type=button i], [type=color i], [type=file i], [type=image i]), textarea:disabled {
  color: light-dark(#545454, #aaaaaa); background-color: light-dark(#f8f8f8, #3b3b3b);
}
input[type=file i]:disabled { color: light-dark(#545454, #aaaaaa) }
/* Chrome's FileInputType shows the button as an input of type button. */
input[type=file i]::file-selector-button {
  display: inline-block; font: 13.333333px Arial; font-size: inherit; letter-spacing: normal; word-spacing: normal;
  text-transform: none; text-indent: 0; text-shadow: none; text-align: center; white-space: nowrap;
  overflow: clip !important; margin: 0; margin-inline-end: 4px; padding: 1px 6px; border: 2px outset ButtonBorder;
  background-color: ButtonFace; color: ButtonText; box-sizing: border-box; appearance: auto; user-select: none;
  cursor: default;
}
input[type=file i]:disabled::file-selector-button {
  background-color: light-dark(rgba(239, 239, 239, 0.3), rgba(19, 1, 1, 0.3));
  border-color: light-dark(rgba(118, 118, 118, 0.3), rgba(195, 195, 195, 0.3));
  color: light-dark(rgba(16, 16, 16, 0.3), rgba(255, 255, 255, 0.3));
}
input:is([type=submit i], [type=reset i], [type=button i], [type=color i]):disabled, button:disabled {
  color: light-dark(rgba(16, 16, 16, 0.3), rgba(255, 255, 255, 0.3)); background-color: light-dark(#eeeeee, #363636);
}
select {
  border: 1px solid light-dark(#767676, #858585); background-color: Field; color: FieldText; box-sizing: border-box;
}
select[multiple]:not([size="1"]), select[size]:not([size="0"], [size="1"], [size=""]) {
  border-radius: 2px; overflow: hidden scroll;
}
textarea {
  font-family: monospace; border: 1px solid light-dark(#767676, #858585); padding: 2px; white-space: pre-wrap;
  overflow-wrap: break-word; background-color: Field; color: FieldText;
}
textarea:disabled { border-color: light-dark(#d0d0d0, #626262) }
select:disabled {
  color: light-dark(#a6a6a6, #7c7c7c); border-color: light-dark(#e0e0e0, #4a4a4a);
  background-color: light-dark(#fafafa, #2e2e2e);
}
select[multiple]:not([size="1"]):disabled, select[size]:not([size="0"], [size="1"], [size=""]):disabled {
  opacity: 0.7; color: light-dark(GrayText, #aaa); border-color: rgba(118, 118, 118, 0.3); background-color: Field;
}
optgroup:disabled, option:disabled, select:disabled option, optgroup:disabled option { color: light-dark(GrayText, #aaa) }
select[multiple]:not([size="1"]) option:checked, select[size]:not([size="0"], [size="1"], [size=""]) option:checked {
  background-color: light-dark(#cecece, #545454); color: light-dark(#101010, #fff);
}
select[multiple]:not([size="1"]):disabled option:checked, select[size]:not([size="0"], [size="1"], [size=""]):disabled option:checked,
select[multiple]:not([size="1"]) option:checked:disabled, select[size]:not([size="0"], [size="1"], [size=""]) option:checked:disabled {
  color: light-dark(gray, #aaa);
}
select[multiple]:not([size="1"]):focus option:checked, select[size]:not([size="0"], [size="1"], [size=""]):focus option:checked {
  background-color: SelectedItem !important; color: SelectedItemText !important;
}
select[multiple]:not([size="1"]):focus option:checked:disabled, select[size]:not([size="0"], [size="1"], [size=""]):focus option:checked:disabled {
  background-color: light-dark(#c8c8c8, rgba(59, 59, 59, 0.3)) !important;
}
iframe { border: 2px inset }
video { object-fit: contain }
video, canvas, img { overflow: clip }
iframe, embed, object { overflow: clip !important }
audio:not([controls]) { display: none }
`

// svgCSS is the user-agent style sheet for SVG elements, Chrome's in
// part.
const svgCSS = `
@namespace url(http://www.w3.org/2000/svg);
svg:not(:root), symbol, image, marker, pattern { overflow: hidden }
*:not(svg), *:not(foreignObject) > svg { transform-origin: 0 0 }
`

// mathCSS is the user-agent style sheet for MathML elements, Chrome's.
const mathCSS = `
@namespace url(http://www.w3.org/1998/Math/MathML);
* { font-size: math; display: block math; writing-mode: horizontal-tb !important }
math {
  direction: ltr; text-indent: 0; letter-spacing: normal; line-height: normal; word-spacing: normal;
  font-family: math; font-size: inherit; font-style: normal; font-weight: normal; display: inline math;
  math-shift: normal; math-style: compact; math-depth: 0;
}
math[display="block" i] { display: block math; math-style: normal }
math[display="inline" i] { display: inline math; math-style: compact }
semantics > :not(:first-child), maction > :not(:first-child) { display: none }
merror { border: 1px solid red; background-color: lightYellow }
mphantom { visibility: hidden }
mi { text-transform: math-auto }
mtable { display: inline-table; math-style: compact }
mtr { display: table-row }
mtd { display: table-cell; text-align: -webkit-center; padding: 0.5ex 0.4em }
mfrac { padding-inline-start: 1px; padding-inline-end: 1px }
mfrac > * { math-depth: auto-add; math-style: compact }
mfrac > :nth-child(2) { math-shift: compact }
mroot > :not(:first-child) { math-depth: add(2); math-style: compact }
mroot, msqrt { math-shift: compact }
msub > :not(:first-child), msup > :not(:first-child), msubsup > :not(:first-child),
mmultiscripts > :not(:first-child), munder > :not(:first-child), mover > :not(:first-child),
munderover > :not(:first-child) { math-depth: add(1); math-style: compact }
munder[accentunder="true" i] > :nth-child(2), mover[accent="true" i] > :nth-child(2),
munderover[accentunder="true" i] > :nth-child(2), munderover[accent="true" i] > :nth-child(3) {
  font-size: inherit;
}
msub > :nth-child(2), msubsup > :nth-child(2), mmultiscripts > :nth-child(even),
mmultiscripts > mprescripts ~ :nth-child(odd), mover[accent="true" i] > :first-child,
munderover[accent="true" i] > :first-child { math-shift: compact }
mmultiscripts > mprescripts ~ :nth-child(even) { math-shift: inherit }
`

var (
	uaOnce  [2]sync.Once
	uaSheet [2]*css.Sheet
	uaErr   [2]error
)

// quirksCSS is what Chrome's quirks.css adds for documents in quirks mode.
const quirksCSS = `
img[align=left i] { margin-right: 3px }
img[align=right i] { margin-left: 3px }
table {
  white-space: normal; line-height: normal; font-weight: normal; font-size: medium;
  font-variant: normal; font-style: normal; text-align: start;
}
input:not([type=image i]), textarea { box-sizing: border-box }
form { margin-block-end: 1em }
li { list-style-position: inside }
li dir, li menu, li ol, li ul { list-style-position: outside }
:is(dir, menu, ol, ul) dir, :is(dir, menu, ol, ul) menu, :is(dir, menu, ol, ul) ol,
:is(dir, menu, ol, ul) ul, :is(dir, menu, ol, ul) li { list-style-position: unset }
`

// markerCSS is what of Chrome's marker.css, its sheet for every ::marker,
// applies to a ::marker.
const markerCSS = `::marker { unicode-bidi: isolate; font-variant-numeric: tabular-nums; text-transform: none }`

var (
	markerOnce  sync.Once
	markerSheet *css.Sheet
)

// markerUA is the parsed markerCSS, nil if its memory could not be had.
func markerUA() *css.Sheet {
	markerOnce.Do(func() {
		m, err := pagemem.New(1 << 20)
		if err != nil {
			return
		}
		sh := css.NewSheet(pagemem.NewArena(m), css.Media{Width: 800, Height: 600}, Props)
		sh.Add([]byte(markerCSS), "")
		sh.Finish()
		markerSheet = sh
	})
	return markerSheet
}

// UA is the parsed user-agent sheet, shared by all pages. It lives in its
// own process-wide memory.
func UA() (*css.Sheet, error) { return ua(0) }

// QuirksUA is UA for documents in quirks mode.
func QuirksUA() (*css.Sheet, error) { return ua(1) }

func ua(quirks int) (*css.Sheet, error) {
	uaOnce[quirks].Do(func() {
		m, err := pagemem.New(16 << 20)
		if err != nil {
			uaErr[quirks] = err
			return
		}
		a := pagemem.NewArena(m)
		sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
		sh.Add([]byte(uaCSS), "")
		sh.Add([]byte(uaCounterStyles), "")
		sh.Add([]byte(svgCSS), "")
		sh.Add([]byte(mathCSS), "")
		if quirks == 1 {
			sh.Add([]byte(quirksCSS), "")
		}
		sh.Finish()
		uaSheet[quirks] = sh
	})
	return uaSheet[quirks], uaErr[quirks]
}
